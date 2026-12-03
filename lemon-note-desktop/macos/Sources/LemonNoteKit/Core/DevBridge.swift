import AppKit
import Foundation

/// 开发桥（临时，仅开发联调用）：核心（lemon-note-core）还没提供时，界面直接连一台 Lemon Note 服务器，
/// 把契约里的 RPC 方法（docs/desktop.md §4.2）翻译成服务器的 REST 接口与实时连接，让界面流程能完整走通。
/// 只在找不到核心程序、且设置了环境变量 LEMON_NOTE_DEV_SERVER 时启用；正式包永远走核心。
/// - LEMON_NOTE_DEV_SERVER=http://127.0.0.1:18686（可选 LEMON_NOTE_DEV_USER / LEMON_NOTE_DEV_PASSWORD 自动登录）
/// - 只支持「服务器工作区」；本地仓库、托管、本机 MCP 等需要核心，调用时回 not_implemented。
final class DevBridge {
    static let shared = DevBridge()

    static var isConfigured: Bool { !(ProcessInfo.processInfo.environment["LEMON_NOTE_DEV_SERVER"] ?? "").isEmpty }

    private var env: [String: String] { ProcessInfo.processInfo.environment }
    private var settings: JSON = [:]
    private var workspaces: [JSON] = []
    private var active = ""
    private var csrf: [String: String] = [:]
    private var sockets: [String: URLSessionWebSocketTask] = [:]
    private var subs: [String: Set<String>] = [:]
    private var online: [String: Bool] = [:]
    private let session: URLSession = {
        let c = URLSessionConfiguration.default
        c.httpCookieStorage = HTTPCookieStorage.shared
        c.httpCookieAcceptPolicy = .always
        c.timeoutIntervalForRequest = 60
        return URLSession(configuration: c)
    }()

    private var dir: URL {
        let d = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("LemonNoteDesktop")
        try? FileManager.default.createDirectory(at: d, withIntermediateDirectories: true)
        return d
    }
    private var stateFile: URL { dir.appendingPathComponent("dev-bridge.json") }

    private init() {
        if let d = try? Data(contentsOf: stateFile), let j = try? JSON.parse(d) {
            settings = j["settings"].isObject ? j["settings"] : [:]
            workspaces = j["workspaces"].arrayValue
            active = j["active"].str
        }
        // 环境变量里的服务器自动成为一个工作区
        if let url = env["LEMON_NOTE_DEV_SERVER"], !url.isEmpty, !workspaces.contains(where: { $0["url"].str == url }) {
            workspaces.append(["id": JSON("w_dev"), "kind": "server", "name": JSON(env["LEMON_NOTE_DEV_NAME"] ?? "Lemon Note"), "url": JSON(url), "cache_mode": "ondemand"])
        }
        if active.isEmpty || !workspaces.contains(where: { $0["id"].str == active }) { active = workspaces.first?["id"].str ?? "" }
    }

    private func persist() {
        let j: JSON = ["settings": settings, "workspaces": .array(workspaces), "active": JSON(active)]
        try? j.pretty().write(to: stateFile, atomically: true, encoding: .utf8)
    }

    private func ws(_ id: String) -> JSON? { workspaces.first { $0["id"].str == id } }
    private func base(_ id: String) throws -> URL {
        guard let w = ws(id), let u = URL(string: w["url"].str) else { throw CoreError(code: "ws_unknown", message: "ws_unknown") }
        return u
    }

    func shutdown() { for (_, s) in sockets { s.cancel(with: .goingAway, reason: nil) }; sockets.removeAll() }

    // MARK: 方法

    func call(_ m: String, _ p: JSON) async throws -> JSON {
        switch m {
        case "core.hello":
            for w in workspaces { await bootstrap(w["id"].str) }
            return ["version": "dev-bridge", "protocol": 1, "data_dir": JSON(dir.path), "settings": settings, "lang": JSON(settings["lang"].string ?? L10n.systemLang),
                    "timezone": JSON(TimeZone.current.identifier), "workspaces": .array(workspaces.map(runtime)), "active_ws": JSON(active)]
        case "core.strings": return [:]
        case "core.icons":
            // 读网页版的图标源文件（同一套 SVG）
            if let path = Self.repoFile("lemon-note-console/src/components/icons/icons.ts") { Icons.loadWebSource(path) }
            return [:]
        case "core.palette", "core.set_theme": return [:]
        case "core.settings.get": return settings
        case "core.settings.set":
            for (k, v) in p.object?.pairs ?? [] {
                if v.isObject, settings[k].isObject, ["layouts", "recent_pages", "shortcuts"].contains(k) {
                    var s = settings[k]
                    for (kk, vv) in v.object?.pairs ?? [] { s[kk] = vv }
                    settings[k] = s
                } else { settings[k] = v }
            }
            persist()
            return settings
        case "core.logs": return ["lines": []]
        case "core.shutdown": return [:]
        case "ws.list": return ["workspaces": .array(workspaces.map(runtime))]
        case "ws.activate":
            active = p["ws"].str
            persist()
            await bootstrap(active)
            Core.shared.emit("ws.state", ["ws": JSON(active), "state": "ready"])
            return [:]
        case "ws.add_server":
            let id = "w_" + String(UUID().uuidString.prefix(8)).lowercased()
            var url = p["url"].str.trimmingCharacters(in: .whitespaces)
            if !url.hasPrefix("http") { url = "https://" + url }
            while url.hasSuffix("/") { url.removeLast() }
            let name = URL(string: url)?.host ?? url
            workspaces.append(["id": JSON(id), "kind": "server", "name": JSON(name), "url": JSON(url), "cache_mode": p["cache_mode"].string.map { JSON($0) } ?? "ondemand",
                               "folder": p["folder"], "cache_limit_mb": p["cache_limit_mb"]])
            persist()
            return ["ws": runtime(ws(id)!), "needs_login": true]
        case "ws.update":
            if let i = workspaces.firstIndex(where: { $0["id"].str == p["ws"].str }) {
                for k in ["name", "icon", "cache_mode", "folder", "cache_limit_mb"] where !p[k].isNull { workspaces[i][k] = p[k] }
                persist()
            }
            return [:]
        case "ws.remove":
            workspaces.removeAll { $0["id"].str == p["ws"].str }
            if active == p["ws"].str { active = workspaces.first?["id"].str ?? "" }
            persist()
            return [:]
        case "ws.subscribe":
            let w = p["ws"].str
            subs[w, default: []].insert(p["channel"].str)
            send(w, ["type": "sub", "channel": p["channel"]])
            return [:]
        case "ws.unsubscribe":
            let w = p["ws"].str
            subs[w]?.remove(p["channel"].str)
            send(w, ["type": "unsub", "channel": p["channel"]])
            return [:]
        case "ws.send":
            send(p["ws"].str, ["type": p["type"], "data": p["data"]])
            return [:]
        case "ws.reveal", "ws.open_external": return [:]
        case "server.login":
            let r = try await http(p["ws"].str, "POST", "/api/auth/login", body: ["username": p["username"], "password": p["password"]])
            try check(r)
            csrf[p["ws"].str] = r["body"]["csrf"].str
            if !r["body"]["mfa_required"].boolValue { await connect(p["ws"].str) }
            return r["body"]
        case "server.mfa":
            let r = try await http(p["ws"].str, "POST", "/api/auth/mfa", body: ["code": p["code"]])
            try check(r)
            csrf[p["ws"].str] = r["body"]["csrf"].str
            await connect(p["ws"].str)
            return r["body"]
        case "server.logout":
            _ = try? await http(p["ws"].str, "POST", "/api/auth/logout", body: [:])
            csrf[p["ws"].str] = nil
            sockets[p["ws"].str]?.cancel(with: .goingAway, reason: nil)
            return [:]
        case "server.me":
            let r = try await http(p["ws"].str, "GET", "/api/auth/me")
            try check(r)
            return r["body"]
        case "api":
            return try await http(p["ws"].str, p["method"].string ?? "GET", p["path"].str, query: p["query"], body: p["body"].isNull ? nil : p["body"])
        case "api.upload": return try await upload(p)
        case "api.download": return try await download(p)
        case "md.parse":
            let r = try await http(p["ws"].string ?? active, "POST", "/api/markdown/parse", body: ["markdown": p["text"]])
            try check(r)
            return r["body"]
        case "sync.status":
            return ["state": JSON(online[p["ws"].str] == true ? "online" : "offline"), "pending": 0, "conflicts": 0]
        case "sync.issues": return ["issues": []]
        case "sync.now", "sync.pause", "sync.resume": return [:]
        case "import.start": return try await importStart(p)
        case "api.stream": return try await stream(p)
        case "api.stream.cancel":
            streams.removeValue(forKey: p["stream"].str)?.cancel()
            return [:]
        default:
            if let r = try await UIFallback.call(m, p) { return r }
            throw CoreError(code: "not_implemented", message: tr("mac.devbridge.unsupported", ["m": m]))
        }
    }

    private func runtime(_ w: JSON) -> JSON {
        var r = w
        r["state"] = JSON(csrf[w["id"].str] != nil ? "ready" : "closed")
        r["sync"] = ["state": JSON(online[w["id"].str] == true ? "online" : "offline"), "pending": 0, "conflicts": 0]
        r["needs_login"] = JSON(csrf[w["id"].str] == nil)
        return r
    }

    /// 读会话（Cookie 还有效时直接可用），没有登录且有环境变量口令时自动登录。
    private func bootstrap(_ id: String) async {
        guard ws(id) != nil else { return }
        if let r = try? await http(id, "GET", "/api/bootstrap"), r["body"]["user"].isObject {
            csrf[id] = r["body"]["csrf"].str
        } else if let u = env["LEMON_NOTE_DEV_USER"], let pw = env["LEMON_NOTE_DEV_PASSWORD"],
                  let r = try? await http(id, "POST", "/api/auth/login", body: ["username": JSON(u), "password": JSON(pw)]), r["status"].intValue < 300 {
            csrf[id] = r["body"]["csrf"].str
        }
        if csrf[id] != nil { await connect(id) }
    }

    static func repoFile(_ rel: String) -> String? {
        var candidates: [String] = []
        if let r = ProcessInfo.processInfo.environment["LEMON_NOTE_REPO"] { candidates.append(r) }
        // 开发运行时可执行文件在 <仓库>/lemon-note-desktop/macos/.build/... 下
        var u = URL(fileURLWithPath: CommandLine.arguments[0]).resolvingSymlinksInPath()
        for _ in 0..<8 { u.deleteLastPathComponent(); candidates.append(u.path) }
        candidates.append(FileManager.default.currentDirectoryPath)
        for c in candidates {
            let p = (c as NSString).appendingPathComponent(rel)
            if FileManager.default.fileExists(atPath: p) { return p }
        }
        return nil
    }

    // MARK: HTTP

    private func check(_ r: JSON) throws {
        let st = r["status"].intValue
        guard st >= 400 || st == 0 else { return }
        let e = r["body"]["error"]
        throw CoreError(code: e["code"].string ?? "http_\(st)", message: e["message"].str, status: st, extra: e["extra"])
    }

    func http(_ id: String, _ method: String, _ path: String, query: JSON = .null, body: JSON? = nil) async throws -> JSON {
        var comps = URLComponents(url: try base(id).appendingPathComponent(""), resolvingAgainstBaseURL: false)!
        let split = path.split(separator: "?", maxSplits: 1)
        comps.path = String(split[0])
        var items: [URLQueryItem] = []
        if split.count > 1 { items += URLComponents(string: "?" + split[1])?.queryItems ?? [] }
        for (k, v) in query.object?.pairs ?? [] { items.append(URLQueryItem(name: k, value: v.str)) }
        if !items.isEmpty { comps.queryItems = items }
        var req = URLRequest(url: comps.url!)
        req.httpMethod = method
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        if method != "GET", let t = csrf[id] { req.setValue(t, forHTTPHeaderField: "X-CSRF-Token") }
        if let b = body, method != "GET" {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = b.encodedData()
        }
        do {
            let (data, resp) = try await session.data(for: req)
            let status = (resp as? HTTPURLResponse)?.statusCode ?? 0
            let j = data.isEmpty ? JSON.null : ((try? JSON.parse(data)) ?? .null)
            setOnline(id, true)
            return ["status": JSON(status), "body": j]
        } catch {
            setOnline(id, false)
            throw CoreError(code: "server_offline", message: tr("errors.network"))
        }
    }

    private func setOnline(_ id: String, _ v: Bool) {
        guard online[id] != v else { return }
        online[id] = v
        Core.shared.emit("sync.state", ["ws": JSON(id), "state": JSON(v ? "online" : "offline"), "pending": 0, "conflicts": 0])
    }

    private func upload(_ p: JSON) async throws -> JSON {
        let id = p["ws"].str
        let path = p["local_path"].str
        let name = p["name"].string ?? (path as NSString).lastPathComponent
        guard let data = FileManager.default.contents(atPath: path) else { throw CoreError(code: "io_error", message: path) }
        let boundary = "lnb" + UUID().uuidString
        var body = Data()
        func field(_ k: String, _ v: String) {
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(k)\"\r\n\r\n\(v)\r\n".utf8))
        }
        if !p["page_id"].str.isEmpty { field("page_id", p["page_id"].str) }
        if !p["space_id"].str.isEmpty { field("space_id", p["space_id"].str) }
        body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"file\"; filename=\"\(name)\"\r\nContent-Type: application/octet-stream\r\n\r\n".utf8))
        body.append(data)
        body.append(Data("\r\n--\(boundary)--\r\n".utf8))
        var req = URLRequest(url: try base(id).appendingPathComponent("api/files"))
        req.httpMethod = "POST"
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        if let t = csrf[id] { req.setValue(t, forHTTPHeaderField: "X-CSRF-Token") }
        let (d, resp) = try await session.upload(for: req, from: body)
        let j = (try? JSON.parse(d)) ?? .null
        try check(["status": JSON((resp as? HTTPURLResponse)?.statusCode ?? 0), "body": j])
        return j
    }

    private func download(_ p: JSON) async throws -> JSON {
        let id = p["ws"].str
        let fid = p["file_id"].str
        let cache = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("LemonNoteDesktop/files/\(id)/\(fid)")
        if let existing = try? FileManager.default.contentsOfDirectory(atPath: cache.path).first(where: { !$0.hasPrefix(".") }) {
            let full = cache.appendingPathComponent(existing).path
            if let to = p["to"].string { try? FileManager.default.removeItem(atPath: to); try FileManager.default.copyItem(atPath: full, toPath: to); return ["path": JSON(to)] }
            return ["path": JSON(full)]
        }
        let req = URLRequest(url: try base(id).appendingPathComponent("api/files/\(fid)"))
        let (tmp, resp) = try await session.download(for: req)
        let st = (resp as? HTTPURLResponse)?.statusCode ?? 0
        guard st < 400 else { throw CoreError(code: st == 404 ? "not_found" : "http_\(st)", message: "", status: st) }
        var name = (resp as? HTTPURLResponse)?.suggestedFilename ?? fid
        if name.isEmpty { name = fid }
        try FileManager.default.createDirectory(at: cache, withIntermediateDirectories: true)
        let dst = cache.appendingPathComponent(name)
        try? FileManager.default.removeItem(at: dst)
        try FileManager.default.moveItem(at: tmp, to: dst)
        if let to = p["to"].string { try? FileManager.default.removeItem(atPath: to); try FileManager.default.copyItem(atPath: dst.path, toPath: to); return ["path": JSON(to)] }
        return ["path": JSON(dst.path)]
    }

    /// 导入：本地文件直接上传；文件夹先压缩成 zip（服务器导入接口只收上传）。进度轮询任务接口，转成 ws.task 事件。
    private func importStart(_ p: JSON) async throws -> JSON {
        let id = p["ws"].str
        var src = p["source_path"].str
        var isDir: ObjCBool = false
        FileManager.default.fileExists(atPath: src, isDirectory: &isDir)
        if isDir.boolValue {
            let zip = NSTemporaryDirectory() + "ln-import-\(UUID().uuidString).zip"
            let pr = Process()
            pr.executableURL = URL(fileURLWithPath: "/usr/bin/ditto")
            pr.arguments = ["-c", "-k", "--keepParent", src, zip]
            try pr.run()
            pr.waitUntilExit()
            src = zip
        }
        guard let data = FileManager.default.contents(atPath: src) else { throw CoreError(code: "io_error", message: src) }
        let boundary = "lnb" + UUID().uuidString
        var body = Data()
        for (k, v) in [("kind", p["kind"].str), ("space_id", p["space_id"].str), ("parent_id", p["parent_id"].str)] {
            body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(k)\"\r\n\r\n\(v)\r\n".utf8))
        }
        body.append(Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"file\"; filename=\"\((src as NSString).lastPathComponent)\"\r\nContent-Type: application/octet-stream\r\n\r\n".utf8))
        body.append(data)
        body.append(Data("\r\n--\(boundary)--\r\n".utf8))
        var req = URLRequest(url: try base(id).appendingPathComponent("api/import"))
        req.httpMethod = "POST"
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        if let t = csrf[id] { req.setValue(t, forHTTPHeaderField: "X-CSRF-Token") }
        let (d, resp) = try await session.upload(for: req, from: body)
        let j = (try? JSON.parse(d)) ?? .null
        try check(["status": JSON((resp as? HTTPURLResponse)?.statusCode ?? 0), "body": j])
        let job = j["job"]["id"].str
        Task { @MainActor [weak self] in
            while let self {
                try? await Task.sleep(nanoseconds: 800_000_000)
                guard let r = try? await self.http(id, "GET", "/api/import/\(job)") else { break }
                let jb = r["body"]["job"]
                Core.shared.emit("ws.task", ["ws": JSON(id), "task": JSON(job), "kind": "import", "status": jb["status"], "progress": jb["progress"], "report": jb["report"]])
                if ["done", "failed"].contains(jb["status"].str) { break }
            }
        }
        return ["task": JSON(job)]
    }

    // MARK: 流式响应（SSE，智能体运行事件）

    private var streams: [String: Task<Void, Never>] = [:]

    private func stream(_ p: JSON) async throws -> JSON {
        let id = p["ws"].str
        var comps = URLComponents(url: try base(id).appendingPathComponent(""), resolvingAgainstBaseURL: false)!
        comps.path = p["path"].str
        comps.queryItems = (p["query"].object?.pairs ?? []).map { URLQueryItem(name: $0.0, value: $0.1.str) }
        var req = URLRequest(url: comps.url!)
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        req.timeoutInterval = 3600
        let sid = "s" + UUID().uuidString.prefix(8)
        let session = self.session
        streams[sid] = Task { @MainActor in
            do {
                let (bytes, _) = try await session.bytes(for: req)
                for try await line in bytes.lines {
                    if line.hasPrefix("data:") {
                        let d = String(line.dropFirst(5)).trimmingCharacters(in: .whitespaces)
                        Core.shared.emit("api.stream", ["stream": JSON(sid), "data": JSON(d)])
                    }
                }
            } catch {}
            Core.shared.emit("api.stream.end", ["stream": JSON(sid)])
            DevBridge.shared.streams[sid] = nil
        }
        return ["stream": JSON(sid)]
    }

    // MARK: 实时连接

    private func connect(_ id: String) async {
        guard sockets[id] == nil, let b = try? base(id), var c = URLComponents(url: b, resolvingAgainstBaseURL: false) else { return }
        c.scheme = c.scheme == "https" ? "wss" : "ws"
        c.path = "/api/ws"
        guard let u = c.url else { return }
        var req = URLRequest(url: u)
        if let cookies = HTTPCookieStorage.shared.cookies(for: b) {
            for (k, v) in HTTPCookie.requestHeaderFields(with: cookies) { req.setValue(v, forHTTPHeaderField: k) }
        }
        let t = session.webSocketTask(with: req)
        sockets[id] = t
        t.resume()
        for ch in subs[id] ?? [] { send(id, ["type": "sub", "channel": JSON(ch)]) }
        receive(id, t)
    }

    private func receive(_ id: String, _ t: URLSessionWebSocketTask) {
        t.receive { result in
            switch result {
            case .success(let m):
                var data: Data?
                if case .string(let s) = m { data = Data(s.utf8) } else if case .data(let d) = m { data = d }
                if let d = data, let j = try? JSON.parse(d) {
                    onMain {
                        // 网页版消息是 {type, data}；契约 ws.event 的 msg 与它相同
                        Core.shared.emit("ws.event", ["ws": JSON(id), "msg": j])
                    }
                }
                onMain { DevBridge.shared.receive(id, t) }
            case .failure:
                onMain {
                    let s = DevBridge.shared
                    if s.sockets[id] === t { s.sockets[id] = nil }
                    // 断线重连（指数退避简化为 3 秒）
                    Task { @MainActor in
                        try? await Task.sleep(nanoseconds: 3_000_000_000)
                        if s.csrf[id] != nil { await s.connect(id) }
                    }
                }
            }
        }
    }

    private func send(_ id: String, _ msg: JSON) {
        sockets[id]?.send(.string(msg.encoded())) { _ in }
    }
}
