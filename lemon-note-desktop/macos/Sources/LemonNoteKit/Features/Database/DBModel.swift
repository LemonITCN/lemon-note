import AppKit

/// 一个数据库的状态与操作（同网页版 useDatabase.ts，spec §8.1）：结构、视图、查询结果（分页）、行属性写入、视图配置。
final class DBModel {
    let id: String
    private(set) var page: JSON = .null
    private(set) var schema: [JSON] = []
    private(set) var views: [JSON] = []
    private(set) var role = ""
    var viewID = ""
    private(set) var rows: [JSON] = []
    private(set) var groups: [JSON]?
    private(set) var total = 0
    private(set) var calcs: JSON = .null
    private(set) var error = ""
    private(set) var loading = true
    var search = ""
    let changed = Signal<Void>()
    private var qseq = 0
    private var requeryTask: Task<Void, Never>?
    /// 一次取的行数（表格滚到底再取下一页）
    var pageSize = 200
    private var loadingMore = false

    init(id: String, view: String = "") {
        self.id = id
        viewID = view
        Workspaces.shared.event.on(self) { [weak self] msg in
            guard let self else { return }
            let d = msg["data"]
            switch msg["type"].str {
            case "page": if d["meta"]["database_id"].str == self.id || d["meta"]["id"].str == self.id { self.requery(600) }
            case "db": if d["id"].str == self.id { Task { await self.load() } }
            default: break
            }
        }
        ResourceCounter.shared.inc("db_model")
    }
    deinit { ResourceCounter.shared.dec("db_model") }

    func teardown() { requeryTask?.cancel(); Workspaces.shared.event.off(self) }

    var view: JSON { views.first { $0["id"].str == viewID } ?? views.first ?? .null }
    var viewType: String { view["type"].string ?? "table" }
    var config: JSON { view["config"] }
    var canEdit: Bool { roleAtLeast(role, "editor") }
    func prop(_ id: String) -> JSON? { schema.first { $0["id"].str == id } }
    var titleProp: JSON? { schema.first { $0["type"].str == "title" } }

    var visibleProps: [JSON] {
        let vis = config["visible"].stringArray
        guard !vis.isEmpty else { return schema }
        var list = vis.compactMap { prop($0) }
        if let t = titleProp, !list.contains(where: { $0["id"] == t["id"] }) { list.insert(t, at: 0) }
        return list
    }

    func width(_ pid: String) -> CGFloat {
        if let w = config["widths"][pid].double { return CGFloat(w) }
        return prop(pid)?["type"].str == "title" ? 280 : 180
    }

    var allRows: [JSON] { groups.map { $0.flatMap { $0["rows"].arrayValue } } ?? rows }
    var hasMore: Bool { groups == nil && rows.count < total }

    func load() async {
        do {
            let r = try await API.get("/api/databases/\(id)")
            page = r["page"]
            schema = r["schema"]["properties"].arrayValue
            views = r["views"].arrayValue
            role = r["role"].str
            if !views.contains(where: { $0["id"].str == viewID }) { viewID = views.first?["id"].str ?? "" }
            await query()
        } catch {
            self.error = errorText(error)
        }
        loading = false
        changed.emit()
    }

    func query() async {
        qseq += 1
        let my = qseq
        do {
            var body: JSON = ["view_id": JSON(viewID), "search": JSON(search), "limit": JSON(pageSize), "offset": 0]
            if viewType == "calendar" || viewType == "timeline" || viewType == "board" || viewType == "chart" { body["limit"] = 2000 }
            let r = try await API.post("/api/databases/\(id)/query", body)
            guard my == qseq else { return }
            for u in r["users"].arrayValue { Users.names[u["id"].str] = u["display_name"].string ?? u["username"].str }
            rows = r["rows"].arrayValue
            groups = r["groups"].array
            total = r["total"].int ?? rows.count
            calcs = r["calcs"]
            error = ""
        } catch {
            guard my == qseq else { return }
            self.error = errorText(error)
        }
        changed.emit()
    }

    /// 表格滚到底：取下一页。
    func loadMore() {
        guard hasMore, !loadingMore else { return }
        loadingMore = true
        Task {
            defer { loadingMore = false }
            let body: JSON = ["view_id": JSON(viewID), "search": JSON(search), "limit": JSON(pageSize), "offset": JSON(rows.count)]
            guard let r = try? await API.post("/api/databases/\(id)/query", body) else { return }
            rows += r["rows"].arrayValue
            total = r["total"].int ?? total
            changed.emit()
        }
    }

    func requery(_ ms: Int = 250) {
        requeryTask?.cancel()
        requeryTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(ms) * 1_000_000)
            if Task.isCancelled { return }
            await self?.query()
        }
    }

    @discardableResult
    func addRow(_ props: JSON = [:], title: String = "", after: String? = nil, first: Bool = false) async -> JSON? {
        do {
            var body: JSON = ["title": JSON(title), "props": props]
            if let after { body["after_id"] = JSON(after) }
            if first { body["first"] = true }
            let r = try await API.post("/api/databases/\(id)/rows", body)
            await query()
            return r["row"]
        } catch { Toast.error(error); return nil }
    }

    func setProp(_ rowID: String, _ pid: String, _ value: JSON) {
        updateLocal(rowID) { row in
            if self.prop(pid)?["type"].str == "title" { row["title"] = value } else { row["props"][pid] = value }
        }
        Task {
            do {
                let key = prop(pid)?["type"].str == "title" ? "title" : pid
                let r = try await API.patch("/api/rows/\(rowID)", ["props": [key: value]])
                if r["row"].isObject { updateLocal(rowID) { $0 = r["row"] } }
                requery(400)
            } catch { Toast.error(error); requery(0) }
        }
    }

    func moveRow(_ rowID: String, after: String?, extra: JSON? = nil) {
        Task {
            var body: JSON = ["after_id": JSON(after ?? ""), "first": JSON(after == nil)]
            if let extra { body["props"] = extra }
            do { try await API.patch("/api/rows/\(rowID)", body); await query() } catch { Toast.error(error) }
        }
    }

    private func updateLocal(_ rowID: String, _ fn: (inout JSON) -> Void) {
        if let i = rows.firstIndex(where: { $0["id"].str == rowID }) { fn(&rows[i]) }
        if var gs = groups {
            for gi in gs.indices {
                var rs = gs[gi]["rows"].arrayValue
                if let i = rs.firstIndex(where: { $0["id"].str == rowID }) { fn(&rs[i]); gs[gi]["rows"] = .array(rs) }
            }
            groups = gs
        }
        changed.emit()
    }

    @discardableResult
    func saveSchema(_ props: [JSON]) async -> Bool {
        do {
            let r = try await API.put("/api/databases/\(id)/schema", ["properties": .array(props)])
            schema = r["schema"]["properties"].arrayValue
            await query()
            return true
        } catch { Toast.error(error); return false }
    }

    func updateView(_ patch: [String: JSON], name: String? = nil, type: String? = nil) {
        guard let i = views.firstIndex(where: { $0["id"].str == view["id"].str }) else { return }
        var cfg = views[i]["config"].isObject ? views[i]["config"] : [:]
        for (k, v) in patch {
            if v.isNull, case .object(var o) = cfg { o[k] = nil; cfg = .object(o) } else { cfg[k] = v }
        }
        views[i]["config"] = cfg
        if let name { views[i]["name"] = JSON(name) }
        if let type { views[i]["type"] = JSON(type) }
        changed.emit()
        requery(0)
        guard canEdit else { return }
        var body: JSON = ["config": cfg]
        if let name { body["name"] = JSON(name) }
        if let type { body["type"] = JSON(type) }
        let vid = views[i]["id"].str
        Task { do { try await API.patch("/api/views/\(vid)", body) } catch { Toast.error(error) } }
    }

    func addView(_ type: String) async {
        var cfg: JSON = [:]
        if type == "board", let g = schema.first(where: { $0["type"].str == "status" }) ?? schema.first(where: { $0["type"].str == "select" }) { cfg["group_by"] = ["prop": g["id"]] }
        if type == "calendar" || type == "timeline", let d = schema.first(where: { $0["type"].str == "date" }) { cfg["date_prop"] = d["id"] }
        do {
            let r = try await API.post("/api/databases/\(id)/views", ["name": JSON(tr("db.views." + type)), "type": JSON(type), "config": cfg])
            views.append(r["view"])
            viewID = r["view"]["id"].str
            await query()
        } catch { Toast.error(error) }
    }

    func deleteView(_ vid: String) async {
        do {
            try await API.del("/api/views/\(vid)")
            views.removeAll { $0["id"].str == vid }
            if viewID == vid { viewID = views.first?["id"].str ?? "" }
            await query()
        } catch { Toast.error(error) }
    }

    func selectView(_ vid: String) {
        viewID = vid
        changed.emit()
        Task { await query() }
    }
}

/// 属性值的显示（同网页版 CellValue.vue）。
enum DBValue {
    static let typeIcons: [String: String] = [
        "title": "text", "text": "text", "number": "number", "select": "select", "multi_select": "tags", "status": "status", "date": "calendar", "person": "person",
        "files": "paperclip", "checkbox": "checkbox", "url": "link", "email": "mail", "phone": "phone", "formula": "formula", "relation": "relation", "rollup": "rollup",
        "created_time": "clock", "created_by": "person", "last_edited_time": "clock", "last_edited_by": "person", "unique_id": "id", "button": "button",
    ]
    static let viewIcons: [String: String] = ["table": "table", "board": "board", "list": "list", "gallery": "gallery", "calendar": "calendar", "timeline": "timeline", "chart": "chart"]
    static let propTypes = ["text", "number", "select", "multi_select", "status", "date", "person", "files", "checkbox", "url", "email", "phone", "formula", "relation", "rollup",
                            "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id"]
    static let computedTypes: Set<String> = ["formula", "rollup", "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id"]

    static func raw(_ p: JSON, _ row: JSON) -> JSON {
        p["type"].str == "title" ? row["title"] : row["props"][p["id"].str]
    }

    static func formatNumber(_ v: JSON, _ fmt: String) -> String {
        guard let n = v.double else { return v.str }
        let f = NumberFormatter()
        switch fmt {
        case "comma": f.numberStyle = .decimal; return f.string(from: NSNumber(value: n)) ?? ""
        case "percent": return String(format: "%g%%", (n * 1000).rounded() / 10)
        case "yuan", "dollar", "euro":
            f.numberStyle = .decimal; f.minimumFractionDigits = 2; f.maximumFractionDigits = 2
            return (fmt == "yuan" ? "¥" : (fmt == "dollar" ? "$" : "€")) + (f.string(from: NSNumber(value: n)) ?? "")
        default: return n == n.rounded() && abs(n) < 1e15 ? String(Int64(n)) : String((n * 1e6).rounded() / 1e6)
        }
    }

    static func dateText(_ v: JSON) -> String {
        if let s = v.string { return s }
        let s = v["start"].str
        return v["end"].str.isEmpty ? s : s + " → " + v["end"].str
    }

    /// 纯文字（搜索、复制、卡片副标题）。
    static func text(_ p: JSON, _ row: JSON) -> String {
        let v = raw(p, row)
        let opts = p["options"].arrayValue
        func optName(_ id: String) -> String { opts.first { $0["id"].str == id }?["name"].string ?? id }
        let comp = row["computed"][p["id"].str]
        switch p["type"].str {
        case "title": return row["title"].str
        case "select", "status": return v.isNull ? "" : optName(v.str)
        case "multi_select": return v.arrayValue.map { optName($0.str) }.joined(separator: ", ")
        case "number": return v.isNull ? "" : formatNumber(v, p["format"].str)
        case "checkbox": return v.boolValue ? "✓" : ""
        case "date": return v.isNull ? "" : dateText(v)
        case "person": return v.arrayValue.map { Users.name($0.str) }.joined(separator: ", ")
        case "files": return v.arrayValue.map { $0["name"].str }.joined(separator: ", ")
        case "relation": return v.arrayValue.enumerated().map { i, id in comp[i].string ?? Workspaces.shared.session?.meta(id.str)?.title ?? "…" }.joined(separator: ", ")
        case "created_time": return Fmt.time(row["created_at"].double ?? 0)
        case "last_edited_time": return Fmt.time(row["updated_at"].double ?? 0)
        case "created_by": return Users.name(row["created_by"].str)
        case "last_edited_by": return Users.name(row["updated_by"].str)
        case "formula", "rollup", "unique_id":
            if let b = comp.bool, case .bool = comp { return b ? "✓" : "" }
            if comp.isArray { return comp.arrayValue.map { $0.str }.joined(separator: ", ") }
            if comp.double != nil, case .number = comp { return formatNumber(comp, p["format"].str) }
            return comp.str
        default: return v.str
        }
    }

    /// 在矩形里画一个属性值（标签胶囊、复选框、链接下划线），返回画到的宽度。
    @discardableResult
    static func draw(_ p: JSON, _ row: JSON, in r: NSRect, font: NSFont = Theme.font(14), wrap: Bool = false) -> CGFloat {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return 0 }
        let v = raw(p, row)
        let text = Palette.color("text")
        func tag(_ name: String, _ color: String, x: inout CGFloat, dot: Bool = false) {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5), .foregroundColor: text]
            let s = (name as NSString).size(withAttributes: a)
            let w = s.width + 14 + (dot ? 12 : 0)
            guard x + 20 < r.maxX else { return }
            let tr = NSRect(x: x, y: r.midY - 10, width: min(w, r.maxX - x), height: 20)
            (Palette.named(color + "_background") ?? Palette.color("cb-gray")).setFill()
            NSBezierPath(roundedRect: tr, xRadius: 4, yRadius: 4).fill()
            var tx = tr.minX + 7
            if dot { (Palette.named(color) ?? Palette.color("c-gray")).setFill(); NSBezierPath(ovalIn: NSRect(x: tx, y: tr.midY - 3.5, width: 7, height: 7)).fill(); tx += 12 }
            (name as NSString).draw(in: NSRect(x: tx, y: tr.midY - s.height / 2, width: tr.maxX - tx - 4, height: s.height), withAttributes: a.merging([.paragraphStyle: truncating]) { $1 })
            x += w + 5
        }
        let opts = p["options"].arrayValue
        func opt(_ id: String) -> JSON? { opts.first { $0["id"].str == id || $0["name"].str == id } }
        var x = r.minX
        switch p["type"].str {
        case "select", "status":
            if let o = opt(v.str) { tag(o["name"].str, o["color"].string ?? "gray", x: &x, dot: p["type"].str == "status") }
            return x - r.minX
        case "multi_select":
            for id in v.arrayValue { if let o = opt(id.str) { tag(o["name"].str, o["color"].string ?? "gray", x: &x) } }
            return x - r.minX
        case "checkbox":
            let b = NSRect(x: r.minX, y: r.midY - 8, width: 16, height: 16)
            let path = NSBezierPath(roundedRect: b, xRadius: 3, yRadius: 3)
            if v.boolValue { Palette.color("accent").setFill(); path.fill(); Icons.draw("check", in: b.insetBy(dx: 2, dy: 2), color: .white, ctx: ctx, lineWidth: 2.4) } else {
                Palette.color("border-strong").setStroke(); path.lineWidth = 1.4; path.stroke()
            }
            return 16
        case "files":
            for f in v.arrayValue { tag(f["name"].str, "gray", x: &x) }
            return x - r.minX
        case "formula", "rollup":
            let c = row["computed"][p["id"].str]
            if case .bool(let b) = c {
                let bb = NSRect(x: r.minX, y: r.midY - 8, width: 16, height: 16)
                let path = NSBezierPath(roundedRect: bb, xRadius: 3, yRadius: 3)
                if b { Palette.color("accent").setFill(); path.fill(); Icons.draw("check", in: bb.insetBy(dx: 2, dy: 2), color: .white, ctx: ctx, lineWidth: 2.4) } else { Palette.color("border-strong").setStroke(); path.stroke() }
                return 16
            }
        default: break
        }
        let s = Self.text(p, row)
        let isLink = ["url", "email", "relation"].contains(p["type"].str)
        var a: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: text, .paragraphStyle: wrap ? NSParagraphStyle.default : truncating]
        if isLink { a[.underlineStyle] = NSUnderlineStyle.single.rawValue; a[.underlineColor] = Palette.color("border-strong") }
        if p["type"].str == "number" || (p["type"].str == "formula" && row["computed"][p["id"].str].double != nil) {
            let w = (s as NSString).size(withAttributes: a).width
            (s as NSString).draw(at: NSPoint(x: max(r.minX, r.maxX - w), y: r.midY - font.pointSize * 0.65), withAttributes: a)
            return w
        }
        let sz = (s as NSString).size(withAttributes: a)
        (s as NSString).draw(in: NSRect(x: r.minX, y: wrap ? r.minY : r.midY - sz.height / 2, width: r.width, height: wrap ? r.height : sz.height), withAttributes: a)
        return min(r.width, sz.width)
    }
}
