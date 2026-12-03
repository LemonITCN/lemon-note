import AppKit

/// 一个工作区（docs/desktop.md §5.1）：本地仓库或服务器账号。运行时字段 state / sync / spaces 来自核心。
public struct WorkspaceInfo: Equatable {
    public var id: String
    public var kind: String          // vault | server
    public var name: String
    public var path: String
    public var url: String
    public var icon: String
    public var state: String
    public var sync: JSON
    public var cacheMode: String
    public var needsLogin: Bool
    public var hostedFrom: String
    public var raw: JSON

    init(_ j: JSON) {
        raw = j
        id = j["id"].str
        kind = j["kind"].string ?? "vault"
        name = j["name"].str
        path = j["path"].str
        url = j["url"].str
        icon = j["icon"].str
        state = j["state"].string ?? "closed"
        sync = j["sync"]
        cacheMode = j["cache_mode"].str
        // 服务器工作区带 server: {seq, state: connected|connecting|offline|auth_required, stage, user, username, error}（§4.2）
        needsLogin = j["needs_login"].boolValue || j["server"]["state"].str == "auth_required"
        hostedFrom = j["hosted_from"].str
    }

    public var isVault: Bool { kind == "vault" }
    public var isHosted: Bool { isVault && !raw["remote"].isNull && raw["remote"].isObject }
    public var displayName: String { name.isEmpty ? (isVault ? (path as NSString).lastPathComponent : (URL(string: url)?.host ?? url)) : name }
    /// 服务器连接状态（connected / connecting / offline / auth_required）
    public var serverState: String { raw["server"]["state"].str }
    /// 同步状态；服务器离线或要重新登录时以连接状态为准
    public var syncState: String {
        if !isVault, serverState == "offline" || serverState == "auth_required" { return "offline" }
        return sync["state"].string ?? (isVault ? "" : "online")
    }
    public var pending: Int { sync["pending"].intValue }
}

/// 页面元数据（页面树、面包屑、书签用；同网页版 PageMeta）。
public struct PageMeta: Equatable {
    public var id: String
    public var spaceID: String
    public var parentID: String
    public var databaseID: String
    public var kind: String
    public var title: String
    public var icon: String
    public var position: String
    public var trashed: Bool
    public var isTemplate: Bool
    public var updatedAt: Double
    public var createdAt: Double
    /// 散落文件（§6.6）：kind = file 时的附件 id / 文件名
    public var fileID: String

    public init(_ j: JSON) {
        id = j["id"].str
        spaceID = j["space_id"].str
        parentID = j["parent_id"].str
        databaseID = j["database_id"].str
        kind = j["kind"].string ?? "page"
        title = j["title"].str
        icon = j["icon"].str
        position = j["position"].str
        trashed = !(j["trashed_at"].isNull) && j["trashed_at"].intValue != 0
        isTemplate = j["is_template"].boolValue
        updatedAt = j["updated_at"].double ?? 0
        createdAt = j["created_at"].double ?? 0
        fileID = j["file_id"].str
    }

    public var isDatabase: Bool { kind == "database" }
    public var isFile: Bool { kind == "file" }
    public var displayTitle: String { title.isEmpty ? tr("common.untitled") : title }
}

/// 当前工作区的会话数据：用户、空间、已加载的页面树、书签、收件箱未读数。切换工作区时整体丢弃（§14.8）。
public final class WorkspaceSession {
    public let ws: String
    public var user: JSON = .null
    public var bootstrap: JSON = .null
    public var spaces: [JSON] = []
    public var currentSpace = ""
    public private(set) var pages: [String: PageMeta] = [:]
    public private(set) var childIndex: [String: [String]] = [:]
    private var loadedSpaces = Set<String>()
    public var favorites: [JSON] = []
    public var bookmarkGroups: [JSON] = []
    public var shared: [PageMeta] = []
    public var unread = 0
    public var expanded = Set<String>()
    public let treeChanged = Signal<Void>()
    public let pageChanged = Signal<PageMeta>()
    public let sideChanged = Signal<Void>()

    init(ws: String) {
        self.ws = ws
        expanded = Set(ClientSettings.shared.ui("expanded_\(ws)").stringArray)
    }

    public var isAdmin: Bool { user["role"].str == "admin" }
    public var userID: String { user["id"].str }

    public func role(of space: String) -> String { spaces.first { $0["space"]["id"].str == space }?["role"].str ?? "" }
    public func spaceName(_ id: String) -> String { spaces.first { $0["space"]["id"].str == id }?["space"]["name"].str ?? "" }

    public func load() async throws {
        let b = try await API.get("/api/bootstrap")
        bootstrap = b
        user = b["user"]
        try await loadSpaces()
        try await loadTree(currentSpace)
        await loadSide()
    }

    public func loadSpaces() async throws {
        let r = try await API.get("/api/spaces")
        spaces = r["spaces"].arrayValue
        let saved = ClientSettings.shared.ui("space_\(ws)").str
        if currentSpace.isEmpty || !spaces.contains(where: { $0["space"]["id"].str == currentSpace }) {
            currentSpace = spaces.first { $0["space"]["id"].str == saved }?["space"]["id"].str ?? spaces.first?["space"]["id"].str ?? ""
        }
    }

    public func setSpace(_ id: String) {
        currentSpace = id
        ClientSettings.shared.setUI("space_\(ws)", JSON(id))
        Task { try? await loadTree(id); treeChanged.emit() }
    }

    public func loadTree(_ space: String, force: Bool = false) async throws {
        guard !space.isEmpty, force || !loadedSpaces.contains(space) else { return }
        let showFiles = ClientSettings.shared.ui("show_files").bool ?? true
        let r = try await API.get("/api/spaces/\(space)/tree", showFiles ? ["files": "1"] : [:])
        for (id, p) in pages where p.spaceID == space && p.databaseID.isEmpty { pages[id] = nil }
        for j in r["pages"].arrayValue { let m = PageMeta(j); pages[m.id] = m }
        for j in r["files"].arrayValue {
            var f = j
            f["kind"] = "file"
            if f["id"].isNull { f["id"] = f["file_id"] }
            f["space_id"] = JSON(space)
            f["parent_id"] = j["page_id"]
            f["title"] = j["name"]
            let m = PageMeta(f)
            pages["file:" + m.id] = m
        }
        loadedSpaces.insert(space)
        rebuildIndex()
        treeChanged.emit()
    }

    public func loadSide() async {
        // 书签（§13.4 / §13.7.1）：分组 + 页面 / 标题块 / 搜索 / 图谱；旧接口只列页面书签
        if let b = try? await API.get("/api/bookmarks") {
            favorites = b["items"].arrayValue
            bookmarkGroups = b["groups"].arrayValue
        } else if let f = try? await API.get("/api/favorites") {
            favorites = f["pages"].arrayValue.map { ["id": $0["id"], "kind": "page", "target": ["page_id": $0["id"]], "title": $0["title"], "meta": $0] }
            bookmarkGroups = []
        }
        if let s = try? await API.get("/api/shared-with-me") { shared = s["pages"].arrayValue.map(PageMeta.init) }
        if let n = try? await API.get("/api/notifications") { unread = n["unread"].int ?? n["items"].arrayValue.filter { $0["read_at"].isNull }.count }
        sideChanged.emit()
    }

    private func rebuildIndex() {
        var idx: [String: [String]] = [:]
        for (key, p) in pages where !p.trashed && (p.databaseID.isEmpty || p.isFile) {
            idx[p.spaceID + "|" + p.parentID, default: []].append(key)
        }
        for (k, list) in idx {
            idx[k] = list.sorted { a, b in
                let pa = pages[a]!, pb = pages[b]!
                if pa.isFile != pb.isFile { return !pa.isFile }
                if pa.position != pb.position { return pa.position < pb.position }
                return a < b
            }
        }
        childIndex = idx
    }

    public func children(space: String, parent: String) -> [PageMeta] {
        (childIndex[space + "|" + parent] ?? []).compactMap { pages[$0] }
    }

    public func hasChildren(_ id: String, space: String) -> Bool { !(childIndex[space + "|" + id] ?? []).isEmpty }

    public func meta(_ id: String) -> PageMeta? { pages[id] }

    public func upsert(_ j: JSON) {
        let m = PageMeta(j)
        guard !m.id.isEmpty else { return }
        var merged = m
        if let old = pages[m.id] {
            if j["position"].isNull { merged.position = old.position }
            if j["parent_id"].isNull && j["space_id"].isNull { merged.parentID = old.parentID; merged.spaceID = old.spaceID }
        }
        pages[m.id] = merged
        rebuildIndex()
        pageChanged.emit(merged)
        treeChanged.emit()
    }

    public func remove(_ id: String) {
        pages[id] = nil
        rebuildIndex()
        treeChanged.emit()
    }

    public func setExpanded(_ id: String, _ on: Bool) {
        if on { expanded.insert(id) } else { expanded.remove(id) }
        ClientSettings.shared.setUI("expanded_\(ws)", JSON(Array(expanded.suffix(500))))
    }

    public func reveal(_ id: String) {
        var p = pages[id]
        var seen = Set<String>()
        while let x = p, !x.parentID.isEmpty, !seen.contains(x.parentID) {
            seen.insert(x.parentID)
            expanded.insert(x.parentID)
            p = pages[x.parentID]
        }
        ClientSettings.shared.setUI("expanded_\(ws)", JSON(Array(expanded.suffix(500))))
    }

    /// 页面的路径（面包屑形式，快速切换显示用）
    public func path(of id: String) -> String {
        var parts: [String] = []
        var p = pages[id]?.parentID ?? ""
        var guardN = 0
        while !p.isEmpty, let m = pages[p], guardN < 32 { parts.insert(m.displayTitle, at: 0); p = m.parentID; guardN += 1 }
        return parts.joined(separator: " / ")
    }

    public func isFavorite(_ id: String) -> Bool { favorites.contains { $0["kind"].str == "page" && ($0["target"]["page_id"].str == id || $0["meta"]["id"].str == id) } }

    // MARK: 页面操作（同网页版 stores/workspace.ts）

    @discardableResult
    public func createPage(space: String? = nil, parent: String = "", title: String = "", after: String = "", first: Bool = false, template: String = "") async throws -> PageMeta {
        let r = try await API.post("/api/pages", ["space_id": JSON(space ?? currentSpace), "parent_id": JSON(parent), "title": JSON(title),
                                                    "after_id": JSON(after), "first": JSON(first), "template_id": JSON(template)])
        upsert(r["meta"])
        if !parent.isEmpty { setExpanded(parent, true) }
        return PageMeta(r["meta"])
    }

    public func createDatabase(space: String? = nil, parent: String = "", inline: Bool = false) async throws -> JSON {
        let r = try await API.post("/api/databases", ["space_id": JSON(space ?? currentSpace), "parent_id": JSON(parent), "title": "", "inline": JSON(inline)])
        if r["page"].isObject { upsert(r["page"]) }
        try? await loadTree(space ?? currentSpace, force: true)
        return r
    }

    public func move(_ id: String, space: String = "", parent: String = "", after: String = "", first: Bool = false) async throws {
        let r = try await API.post("/api/pages/\(id)/move", ["space_id": JSON(space), "parent_id": JSON(parent), "after_id": JSON(after), "first": JSON(first)])
        upsert(r["meta"])
    }

    public func trash(_ id: String) async throws {
        _ = try await API.del("/api/pages/\(id)")
        if var p = pages[id] { p.trashed = true; pages[id] = p; rebuildIndex(); treeChanged.emit() }
    }

    @discardableResult
    public func duplicate(_ id: String) async throws -> PageMeta {
        let r = try await API.post("/api/pages/\(id)/duplicate", ["with_children": true, "suffix": ""])
        upsert(r["meta"])
        return PageMeta(r["meta"])
    }

    public func setFavorite(_ id: String, _ on: Bool) async throws {
        if on { _ = try await API.put("/api/favorites/\(id)") } else { _ = try await API.del("/api/favorites/\(id)") }
        await loadSide()
    }

    public func rename(_ id: String, _ title: String) async throws {
        let r = try await API.patch("/api/pages/\(id)", ["title": JSON(title)])
        var m = pages[id] ?? PageMeta(r["page"])
        m.title = r["page"]["title"].str
        pages[id] = m
        pageChanged.emit(m)
        treeChanged.emit()
    }
}

/// 工作区列表与当前工作区（ws.list / ws.activate / 事件）。
public final class Workspaces {
    public static let shared = Workspaces()
    public private(set) var items: [WorkspaceInfo] = []
    public private(set) var activeID = ""
    public private(set) var session: WorkspaceSession?
    public let changed = Signal<Void>()
    /// 当前工作区切换完成（新会话已加载）
    public let activated = Signal<Void>()
    /// ws.event：{type, data}（只转发当前工作区的）
    public let event = Signal<JSON>()
    public let task = Signal<JSON>()
    public let syncChanged = Signal<JSON>()
    public let externalChange = Signal<JSON>()
    private var attached = false
    /// 订阅计数（同一频道多个视图订阅时只发一次）
    private var subCount: [String: Int] = [:]

    public var active: WorkspaceInfo? { items.first { $0.id == activeID } }

    func attach() {
        guard !attached else { return }
        attached = true
        let c = Core.shared
        c.on("ws.state", owner: self) { [weak self] p in self?.applyState(p) }
        c.on("ws.event", owner: self) { [weak self] p in
            guard let self, p["ws"].str == self.activeID else { return }
            self.handleEvent(p["msg"])
        }
        c.on("ws.task", owner: self) { [weak self] p in self?.task.emit(p) }
        c.on("sync.state", owner: self) { [weak self] p in
            guard let self, let i = self.items.firstIndex(where: { $0.id == p["ws"].str }) else { return }
            self.items[i].sync = p
            self.syncChanged.emit(p)
            self.changed.emit()
        }
        // 服务器连接状态（connected | connecting | offline | auth_required，带 seq，旧的丢弃）
        c.on("server.state", owner: self) { [weak self] p in
            guard let self, let i = self.items.firstIndex(where: { $0.id == p["ws"].str }) else { return }
            if let s = p["seq"].int, let old = self.items[i].raw["server"]["seq"].int, s < old { return }
            self.items[i].needsLogin = p["state"].str == "auth_required"
            self.items[i].raw["server"] = p
            self.changed.emit()
        }
        c.on("ws.external_change", owner: self) { [weak self] p in
            guard let self, p["ws"].str == self.activeID else { return }
            self.externalChange.emit(p)
        }
    }

    func load(_ list: JSON, active: String) {
        items = list.arrayValue.map(WorkspaceInfo.init)
        if activeID.isEmpty { activeID = active.isEmpty ? (items.first?.id ?? "") : active }
        changed.emit()
    }

    public func reload() async {
        if let r = try? await Core.shared.call("ws.list") {
            items = r["workspaces"].arrayValue.map(WorkspaceInfo.init)
            changed.emit()
        }
    }

    private func applyState(_ p: JSON) {
        guard let i = items.firstIndex(where: { $0.id == p["ws"].str }) else { return }
        items[i].state = p["state"].str
        changed.emit()
    }

    private func handleEvent(_ msg: JSON) {
        guard let s = session else { return }
        let data = msg["data"]
        switch msg["type"].str {
        case "page": s.upsert(data["meta"])
        case "page_removed": s.remove(data["id"].str)
        case "tree": Task { try? await s.loadTree(data["space_id"].string ?? s.currentSpace, force: true) }
        case "shares": Task { await s.loadSide(); try? await s.loadSpaces() }
        case "notifications": Task { await s.loadSide() }
        case "favorites": Task { await s.loadSide() }
        default: break
        }
        event.emit(msg)
    }

    /// 切换当前工作区：释放旧会话（视图在 activated 里整体重建），启动新引擎，加载新会话。
    public func activate(_ id: String) async throws {
        guard !id.isEmpty else { return }
        if id != activeID {
            for (ch, _) in subCount { await Self.channelCall(open: false, ws: activeID, ch) }
            subCount.removeAll()
        }
        activeID = id
        session = nil
        ResourceCounter.shared.reset(kind: "session")
        _ = try await Core.shared.call("ws.activate", ["ws": JSON(id)])
        await reload()
        let s = WorkspaceSession(ws: id)
        session = s
        ClientSettings.shared.setUI("last_ws", JSON(id))
        if active?.needsLogin != true {
            do { try await s.load() } catch let e as CoreError where e.status == 401 || e.code == "auth_required" || e.code == "unauthorized" {
                items[items.firstIndex { $0.id == id } ?? 0].needsLogin = true
            }
        }
        changed.emit()
        activated.emit()
    }

    public func subscribe(_ channel: String) {
        subCount[channel, default: 0] += 1
        let w = activeID
        if subCount[channel] == 1 { Task { await Self.channelCall(open: true, ws: w, channel) } }
    }

    public func unsubscribe(_ channel: String) {
        guard let n = subCount[channel] else { return }
        if n <= 1 {
            subCount[channel] = nil
            let w = activeID
            Task { await Self.channelCall(open: false, ws: w, channel) }
        } else { subCount[channel] = n - 1 }
    }

    /// 页面频道：核心的 page.open / page.close（云端工作区订阅块直推与在线状态）；开发桥接用 ws.subscribe。
    private static func channelCall(open: Bool, ws: String, _ channel: String) async {
        if channel.hasPrefix("page:"), Core.shared.supports("page.open") {
            _ = try? await Core.shared.call(open ? "page.open" : "page.close", ["ws": JSON(ws), "page": JSON(String(channel.dropFirst(5)))])
        } else {
            _ = try? await Core.shared.call(open ? "ws.subscribe" : "ws.unsubscribe", ["ws": JSON(ws), "channel": JSON(channel)])
        }
    }

    /// 经实时连接发消息：在线状态走核心 presence.send；其余（开发桥接）走 ws.send。
    public func send(_ type: String, _ data: JSON) {
        let w = activeID
        Task {
            if type == "presence", Core.shared.supports("presence.send") {
                _ = try? await Core.shared.call("presence.send", ["ws": JSON(w), "page": data["page"], "state": data["state"]])
            } else {
                _ = try? await Core.shared.call("ws.send", ["ws": JSON(w), "type": JSON(type), "data": data])
            }
        }
    }
}

/// 当前工作区的 REST 接口（经核心 api 方法，§4.3）。返回 body；HTTP 错误转成 CoreError。
public enum API {
    public static func call(_ method: String, _ path: String, query: [String: String] = [:], body: JSON? = nil, ws: String? = nil, via: String? = nil) async throws -> JSON {
        var p: JSON = ["ws": JSON(ws ?? Workspaces.shared.activeID), "method": JSON(method), "path": JSON(path)]
        if !query.isEmpty { p["query"] = JSON(query.mapValues { JSON($0) }) }
        if let body { p["body"] = body }
        if let via { p["via"] = JSON(via) }
        let r = try await Core.shared.call("api", p)
        let st = r["status"].intValue
        if st >= 400 {
            let e = r["body"]["error"]
            throw CoreError(code: e["code"].string ?? "http_\(st)", message: e["message"].str, status: st, extra: e["extra"])
        }
        return r["body"]
    }

    public static func get(_ path: String, _ query: [String: String] = [:]) async throws -> JSON { try await call("GET", path, query: query) }
    @discardableResult public static func post(_ path: String, _ body: JSON = [:]) async throws -> JSON { try await call("POST", path, body: body) }
    @discardableResult public static func put(_ path: String, _ body: JSON = [:]) async throws -> JSON { try await call("PUT", path, body: body) }
    @discardableResult public static func patch(_ path: String, _ body: JSON = [:]) async throws -> JSON { try await call("PATCH", path, body: body) }
    @discardableResult public static func del(_ path: String, _ body: JSON? = nil) async throws -> JSON { try await call("DELETE", path, body: body) }

    /// 上传本机文件为附件（§4.2 api.upload）。
    public static func upload(_ localPath: String, page: String = "", name: String? = nil) async throws -> JSON {
        var p: JSON = ["ws": JSON(Workspaces.shared.activeID), "local_path": JSON(localPath), "page_id": JSON(page)]
        if let name { p["name"] = JSON(name) }
        if let s = Workspaces.shared.session { p["space_id"] = JSON(s.currentSpace) }
        let r = try await Core.shared.call("api.upload", p)
        return r["file"].isObject ? r["file"] : r
    }

    /// 把附件取到本机，返回路径（原生预览用）。
    public static func download(_ fileID: String, to: String? = nil) async throws -> String {
        var p: JSON = ["ws": JSON(Workspaces.shared.activeID), "file_id": JSON(fileID)]
        if let to { p["to"] = JSON(to) }
        return try await Core.shared.call("api.download", p)["path"].str
    }

    /// lemon://file/<id> → 附件 id
    public static func fileID(_ src: String) -> String? {
        if src.hasPrefix("lemon://file/") { return String(src.dropFirst("lemon://file/".count)) }
        if src.hasPrefix("/api/files/") { return String(src.dropFirst("/api/files/".count)) }
        return nil
    }
}

/// 页面角色比较（同网页版 roleAtLeast）。
public func roleAtLeast(_ r: String, _ need: String) -> Bool {
    let rank: [String: Int] = ["": 0, "viewer": 1, "commenter": 2, "editor": 3, "admin": 4, "owner": 5]
    return (rank[r] ?? 0) >= (rank[need] ?? 0)
}
