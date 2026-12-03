import Foundation
import LemonNoteShared

/// 当前打开的云端工作区（一个服务器账号）：空间、页面树、书签、与我共享、用户目录、同步状态、实时消息分发。
/// 对应网页版 stores/workspace.ts + stores/session.ts；全部接口经核心的 `api` 方法（§4.3 由核心决定走副本还是直连服务器）。
final class Session {
    static private(set) var current: Session?
    static let switched = Signal<Session?>()

    let wsID: String
    private(set) var workspace: Workspace
    private(set) var me: UserInfo?
    private(set) var spaces: [SpaceEntry] = []
    private(set) var currentSpaceID = ""
    private(set) var pages: [String: PageMeta] = [:]
    private var loadedSpaces = Set<String>()
    private(set) var favorites: [PageMeta] = []
    /// 书签（§13.4：favorites 扩展为书签，可有分组；服务器还没给分组时为空）
    private(set) var bookmarkItems: [JSON] = []
    private(set) var bookmarkGroups: [JSON] = []
    private(set) var shared: [PageMeta] = []
    private(set) var users: [String: UserInfo] = [:]
    private(set) var userList: [UserInfo] = []
    private(set) var sync = SyncStatus.unknown
    /// 服务器连接状态（§4.2 `server.state`）
    private(set) var server: ServerState
    private(set) var unread = 0
    private(set) var recent: [String] = []
    var expanded: Set<String>

    let treeChanged = Signal<Void>()
    let sideChanged = Signal<Void>()
    let spacesChanged = Signal<Void>()
    let syncChanged = Signal<SyncStatus>()
    let serverChanged = Signal<ServerState>()
    let meChanged = Signal<Void>()
    let unreadChanged = Signal<Int>()
    private var handlers: [String: Signal<JSON>] = [:]
    private var subs: [String: Int] = [:]

    init(workspace: Workspace) {
        wsID = workspace.id
        self.workspace = workspace
        server = workspace.server
        let saved = UserDefaults.standard.stringArray(forKey: "ln.expanded.\(workspace.id)") ?? []
        expanded = Set(saved)
        currentSpaceID = UserDefaults.standard.string(forKey: "ln.space.\(workspace.id)") ?? ""
        recent = UserDefaults.standard.stringArray(forKey: "ln.recent.\(workspace.id)") ?? []
        ResourceCounter.inc("session")
    }

    deinit { ResourceCounter.dec("session") }

    static func activate(_ s: Session?) {
        current = s
        switched.emit(s)
    }

    // MARK: 接口

    /// 调用工作区的 REST 接口（就是网页版那一套，spec），返回响应体。状态 ≥ 400 由核心以错误返回。
    @discardableResult
    func api(_ method: String, _ path: String, query: JSON = .null, body: JSON = .null, via: String? = nil, timeout: Double? = nil) async throws -> JSON {
        var p: JSON = ["ws": JSON(wsID), "method": JSON(method), "path": JSON(path)]
        if !query.isNull { p["query"] = query }
        if !body.isNull { p["body"] = body }
        if let via { p["via"] = JSON(via) }
        if let timeout { p["timeout_ms"] = JSON(Int(timeout * 1000)) }
        let r = try await AppCore.shared.call("api", p)
        return r["body"]
    }

    func get(_ path: String, query: JSON = .null) async throws -> JSON { try await api("GET", path, query: query) }
    @discardableResult func post(_ path: String, _ body: JSON = [:]) async throws -> JSON { try await api("POST", path, body: body) }
    @discardableResult func put(_ path: String, _ body: JSON = [:]) async throws -> JSON { try await api("PUT", path, body: body) }
    @discardableResult func patch(_ path: String, _ body: JSON = [:]) async throws -> JSON { try await api("PATCH", path, body: body) }
    @discardableResult func del(_ path: String) async throws -> JSON { try await api("DELETE", path) }

    // MARK: 启动

    func start() async {
        AppCore.shared.on("ws.event", owner: self) { [weak self] p in
            guard let self, p["ws"].str == self.wsID else { return }
            self.handle(p["msg"])
        }
        AppCore.shared.on("sync.state", owner: self) { [weak self] p in
            guard let self, p["ws"].string == nil || p["ws"].str == self.wsID else { return }
            self.sync = SyncStatus(p)
            self.syncChanged.emit(self.sync)
        }
        AppCore.shared.on("ws.state", owner: self) { [weak self] p in
            guard let self, p["ws"].str == self.wsID else { return }
            if p["state"].str == "ready" { Task { await self.refreshAll() } }
        }
        AppCore.shared.on("server.state", owner: self) { [weak self] p in
            guard let self, p["ws"].str == self.wsID else { return }
            self.applyServerState(ServerState(p))
        }
        if let s = try? await AppCore.shared.call("sync.status", ["ws": JSON(wsID)]) {
            sync = SyncStatus(s)
            syncChanged.emit(sync)
        }
        await loadMe()
        await loadSpaces()
        async let t: Void = loadTree(currentSpaceID)
        async let s: Void = loadSide()
        async let u: Void = loadUsers()
        async let n: Void = loadUnread()
        _ = await (t, s, u, n)
    }

    /// 处理连接状态：seq 比已知的旧就丢弃；变成 auth_required 时通知外壳回到登录，重新连上时刷新数据。
    private func applyServerState(_ st: ServerState) {
        if st.seq > 0 && st.seq < server.seq { return }
        let prev = server.state
        server = st
        serverChanged.emit(st)
        if st.state == prev { return }
        if st.state == "auth_required" { emit("auth_required", .null) }
        if st.state == "connected" && !prev.isEmpty { Task { await self.refreshAll() } }
    }

    func refreshAll() async {
        await loadSpaces()
        for sid in loadedSpaces { await loadTree(sid, force: true) }
        await loadSide()
        await loadUnread()
    }

    func stop() {
        for page in subs.keys { AppCore.shared.rpc?.fire("page.close", ["ws": JSON(wsID), "page": JSON(page)]) }
        subs.removeAll()
        AppCore.shared.rpc?.off(owner: self)
    }

    func loadMe() async {
        if let r = try? await AppCore.shared.call("server.me", ["ws": JSON(wsID)]) {
            let u = r["user"].isObject ? r["user"] : r
            if !u["id"].str.isEmpty { me = UserInfo(u); meChanged.emit(()) }
        } else if let r = try? await get("/api/me") {
            let u = r["user"].isObject ? r["user"] : r
            if !u["id"].str.isEmpty { me = UserInfo(u); meChanged.emit(()) }
        }
    }

    func setMe(_ u: UserInfo) { me = u; meChanged.emit(()) }

    func loadSpaces() async {
        guard let r = try? await get("/api/spaces") else { return }
        spaces = r["spaces"].arrayValue.map { SpaceEntry($0) }
        if currentSpaceID.isEmpty || !spaces.contains(where: { $0.space.id == currentSpaceID }) {
            currentSpaceID = spaces.first?.space.id ?? ""
        }
        spacesChanged.emit(())
    }

    var currentSpace: SpaceEntry? { spaces.first { $0.space.id == currentSpaceID } ?? spaces.first }

    func setSpace(_ id: String) {
        currentSpaceID = id
        UserDefaults.standard.set(id, forKey: "ln.space.\(wsID)")
        spacesChanged.emit(())
        Task { await loadTree(id) }
    }

    func spaceRole(_ id: String) -> String { spaces.first { $0.space.id == id }?.role ?? "" }

    func loadTree(_ spaceID: String, force: Bool = false) async {
        guard !spaceID.isEmpty, force || !loadedSpaces.contains(spaceID) else { return }
        // 带 files=1：页面树里同时显示散落文件（§13.7）
        guard let r = try? await get("/api/spaces/\(spaceID)/tree", query: ["files": "1"]) else { return }
        for (id, p) in pages where p.spaceID == spaceID && p.databaseID == nil { pages[id] = nil }
        for j in r["pages"].arrayValue { let p = PageMeta(j); pages[p.id] = p }
        for j in r["files"].arrayValue {
            var f = j
            if f["kind"].isNull { f["kind"] = "file" }
            if f["title"].isNull { f["title"] = f["name"] }
            if f["parent_id"].isNull { f["parent_id"] = f["page_id"] }
            if f["space_id"].isNull { f["space_id"] = JSON(spaceID) }
            let p = PageMeta(f)
            pages[p.id] = p
        }
        loadedSpaces.insert(spaceID)
        treeChanged.emit(())
    }

    /// 书签（§13.4、§15.1：最终接口 /api/bookmarks，老服务器退回 /api/favorites）与与我共享。
    func loadSide() async {
        async let f = try? get("/api/bookmarks")
        async let s = try? get("/api/shared-with-me")
        let (fr0, sr) = await (f, s)
        var fr = fr0
        if fr == nil { fr = try? await get("/api/favorites") }
        if let fr {
            bookmarkItems = fr["items"].arrayValue.filter { !$0["missing"].boolValue }
            bookmarkGroups = fr["groups"].arrayValue
            if bookmarkItems.isEmpty {
                favorites = fr["pages"].arrayValue.map { PageMeta($0) }
            } else {
                favorites = bookmarkItems.filter { ($0["kind"].string ?? "page") == "page" && $0["meta"].isObject }.map { PageMeta($0["meta"]) }
            }
        }
        if let sr { shared = sr["pages"].arrayValue.map { PageMeta($0) } }
        sideChanged.emit(())
    }

    func loadUsers() async {
        guard let r = try? await get("/api/users") else { return }
        userList = r["users"].arrayValue.map { UserInfo($0) }
        users = Dictionary(userList.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
    }

    func seedUsers(_ m: JSON) {
        for (_, u) in m.object?.pairs ?? [] where users[u["id"].str] == nil { users[u["id"].str] = UserInfo(u) }
    }

    func userName(_ id: String) -> String {
        if id == "system" { return "system" }
        return users[id]?.displayName ?? id
    }

    func loadUnread() async {
        guard let r = try? await get("/api/notifications", query: ["limit": 1]) else { return }
        unread = r["unread"].intValue
        unreadChanged.emit(unread)
    }

    func setUnread(_ n: Int) { unread = n; unreadChanged.emit(n) }

    // MARK: 页面树

    func upsert(_ p: PageMeta) {
        pages[p.id] = p
        if let i = favorites.firstIndex(where: { $0.id == p.id }) {
            if p.trashedAt != nil { favorites.remove(at: i) } else { favorites[i] = p }
            sideChanged.emit(())
        }
        treeChanged.emit(())
    }

    func upsert(json j: JSON) {
        var merged = pages[j["id"].str]?.raw ?? [:]
        for (k, v) in j.object?.pairs ?? [] { merged[k] = v }
        upsert(PageMeta(merged))
    }

    func children(_ spaceID: String, _ parentID: String?, includeFiles: Bool = true) -> [PageMeta] {
        pages.values.filter {
            $0.spaceID == spaceID && ($0.parentID ?? "") == (parentID ?? "") && $0.trashedAt == nil && $0.databaseID == nil && (includeFiles || !$0.isFile)
        }.sorted {
            if $0.isFile != $1.isFile { return !$0.isFile }
            return ($0.position, $0.id) < ($1.position, $1.id)
        }
    }

    func hasChildren(_ id: String) -> Bool {
        pages.values.contains { $0.parentID == id && $0.trashedAt == nil && $0.databaseID == nil }
    }

    func toggleExpanded(_ id: String, _ open: Bool? = nil) {
        let want = open ?? !expanded.contains(id)
        if want { expanded.insert(id) } else { expanded.remove(id) }
        UserDefaults.standard.set(Array(expanded.suffix(500)), forKey: "ln.expanded.\(wsID)")
        treeChanged.emit(())
    }

    func revealPath(_ id: String) {
        var p = pages[id]
        var seen = Set<String>()
        while let pid = p?.parentID, !seen.contains(pid) {
            seen.insert(pid)
            expanded.insert(pid)
            p = pages[pid]
        }
        UserDefaults.standard.set(Array(expanded.suffix(500)), forKey: "ln.expanded.\(wsID)")
    }

    /// 页面路径（面包屑文字）。
    func pathText(_ id: String) -> String {
        var names: [String] = []
        var cur = pages[id]?.parentID.flatMap { pages[$0] }
        var guardN = 0
        while let c = cur, guardN < 8 {
            names.insert(c.displayTitle, at: 0)
            cur = c.parentID.flatMap { pages[$0] }
            guardN += 1
        }
        return names.joined(separator: " / ")
    }

    func noteVisit(_ id: String) {
        recent.removeAll { $0 == id }
        recent.insert(id, at: 0)
        if recent.count > 50 { recent.removeLast(recent.count - 50) }
        UserDefaults.standard.set(recent, forKey: "ln.recent.\(wsID)")
    }

    @discardableResult
    func createPage(spaceID: String? = nil, parentID: String? = nil, title: String = "", afterID: String? = nil, first: Bool = false, templateID: String? = nil) async throws -> PageMeta {
        let r = try await post("/api/pages", ["space_id": JSON(spaceID ?? currentSpaceID), "parent_id": JSON(parentID ?? ""), "title": JSON(title),
                                              "after_id": JSON(afterID ?? ""), "first": JSON(first), "template_id": JSON(templateID ?? "")])
        let m = PageMeta(r["meta"])
        upsert(m)
        if let parentID { toggleExpanded(parentID, true) }
        return m
    }

    @discardableResult
    func createDatabase(spaceID: String? = nil, parentID: String? = nil, inline: Bool = false) async throws -> JSON {
        var body: JSON = ["space_id": JSON(spaceID ?? currentSpaceID), "title": ""]
        if let parentID { body["parent_id"] = JSON(parentID) }
        if inline { body["inline"] = true }
        let r = try await post("/api/databases", body)
        var meta = r["page"]
        if !inline { meta["parent_id"] = JSON(parentID ?? ""); upsert(PageMeta(meta)) }
        return r
    }

    @discardableResult
    func movePage(_ id: String, spaceID: String? = nil, parentID: String? = nil, afterID: String? = nil, first: Bool = false) async throws -> PageMeta {
        let r = try await post("/api/pages/\(id)/move", ["space_id": JSON(spaceID ?? ""), "parent_id": JSON(parentID ?? ""), "after_id": JSON(afterID ?? ""), "first": JSON(first)])
        let m = PageMeta(r["meta"])
        upsert(m)
        return m
    }

    func trashPage(_ id: String) async throws {
        try await del("/api/pages/\(id)")
        if var p = pages[id] { p.trashedAt = Date().timeIntervalSince1970 * 1000; upsert(p) }
    }

    @discardableResult
    func duplicatePage(_ id: String, withChildren: Bool = true) async throws -> PageMeta {
        let r = try await post("/api/pages/\(id)/duplicate", ["with_children": JSON(withChildren), "suffix": ""])
        let m = PageMeta(r["meta"])
        upsert(m)
        return m
    }

    func isFavorite(_ id: String) -> Bool { favorites.contains { $0.id == id } }

    func setFavorite(_ id: String, _ on: Bool) async throws {
        do {
            if on {
                try await post("/api/bookmarks", ["kind": "page", "target": ["page_id": JSON(id)]])
            } else {
                let bid = bookmarkItems.first { $0["kind"].str == "page" && ($0["target"]["page_id"].str == id || $0["meta"]["id"].str == id) }?["id"].string ?? id
                try await del("/api/bookmarks/\(bid)")
            }
        } catch let e as CoreError where e.status == 404 {
            if on { try await put("/api/favorites/\(id)") } else { try await del("/api/favorites/\(id)") }
        }
        await loadSide()
    }

    /// 书签一个块（页面里的标题块等，§13.4）。
    func bookmarkBlock(page: String, block: String, title: String) async throws {
        try await post("/api/bookmarks", ["kind": "block", "target": ["page_id": JSON(page), "block_id": JSON(block)], "title": JSON(title)])
        await loadSide()
    }

    // MARK: 实时消息

    /// 按消息类型订阅（blocks、page、comments、db、presence、run_event、client_tool…，内容同网页版 WebSocket 消息）。
    func on(_ type: String, owner: AnyObject, _ fn: @escaping (JSON) -> Void) {
        let s = handlers[type] ?? Signal<JSON>()
        handlers[type] = s
        s.observe(owner, fn)
    }

    func off(owner: AnyObject) { for s in handlers.values { s.remove(owner) } }

    func emit(_ type: String, _ data: JSON) { handlers[type]?.emit(data) }

    /// 实时订阅一页（§4.2 `page.open`）：云端工作区订阅这一页的块直推与在线状态；同一页被多处打开时按引用计数，最后一处关闭才 `page.close`。
    func openPage(_ page: String) {
        subs[page, default: 0] += 1
        if subs[page] == 1 { AppCore.shared.rpc?.fire("page.open", ["ws": JSON(wsID), "page": JSON(page)]) }
    }

    func closePage(_ page: String) {
        guard let n = subs[page] else { return }
        if n <= 1 {
            subs[page] = nil
            AppCore.shared.rpc?.fire("page.close", ["ws": JSON(wsID), "page": JSON(page)])
        } else {
            subs[page] = n - 1
        }
    }

    /// 发送在线状态（§4.2 `presence.send`，state 为 null 表示离开）。
    func sendPresence(page: String, state: JSON) {
        AppCore.shared.rpc?.fire("presence.send", ["ws": JSON(wsID), "page": JSON(page), "state": state])
    }

    /// 经实时连接发一条消息（§4.2 `ws.send {ws, type, data}`）：client_tool_result 等。
    func send(_ type: String, _ data: JSON) {
        AppCore.shared.rpc?.fire("ws.send", ["ws": JSON(wsID), "type": JSON(type), "data": data])
    }

    private func handle(_ msg: JSON) {
        let type = msg["type"].str
        let data = msg["data"]
        switch type {
        case "page":
            if data["meta"].isObject { upsert(json: data["meta"]) }
        case "page_removed":
            pages[data["id"].str] = nil
            treeChanged.emit(())
        case "tree":
            for p in data["pages"].arrayValue {
                if p["removed"].boolValue { pages[p["id"].str] = nil } else { upsert(json: p) }
            }
        case "shares":
            Task { await loadSide(); await loadSpaces() }
        case "notifications":
            Task { await loadUnread() }
        case "favorites", "bookmarks":
            Task { await loadSide() }
        case "spaces":
            Task { await loadSpaces() }
        case "open":
            Task { await refreshAll() }
        default:
            break
        }
        emit(type, data)
    }
}
