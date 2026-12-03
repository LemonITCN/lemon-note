import LemonNoteShared
import UIKit

/// 数据库属性（spec §8.1，网页版 lib/db.ts 的 DbProperty）。
struct DbProp {
    var raw: JSON
    var id: String { raw["id"].str }
    var name: String { raw["name"].str }
    var type: String { raw["type"].str }
    var options: [JSON] { raw["options"].arrayValue }
    var format: String { raw["format"].str }

    func option(_ id: String) -> JSON? { options.first { $0["id"].str == id } }
    var isComputed: Bool { DbProp.computed.contains(type) }

    static let computed: Set<String> = ["formula", "rollup", "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id"]
    static let types = ["text", "number", "select", "multi_select", "status", "date", "person", "files", "checkbox", "url", "email", "phone", "formula", "relation",
                        "rollup", "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id"]
    static let typeIcons: [String: String] = [
        "title": "text", "text": "text", "number": "number", "select": "select", "multi_select": "tags", "status": "status", "date": "calendar", "person": "person",
        "files": "paperclip", "checkbox": "checkbox", "url": "link", "email": "mail", "phone": "phone", "formula": "formula", "relation": "relation", "rollup": "rollup",
        "created_time": "clock", "created_by": "person", "last_edited_time": "clock", "last_edited_by": "person", "unique_id": "id",
    ]
    static let viewIcons: [String: String] = ["table": "table", "board": "board", "list": "list", "gallery": "gallery", "calendar": "calendar", "timeline": "timeline", "chart": "chart"]
    static let viewTypes = ["table", "board", "list", "gallery", "calendar", "timeline", "chart"]

    var icon: String { DbProp.typeIcons[type] ?? "text" }
}

struct DbRow {
    var raw: JSON
    var id: String { raw["id"].str }
    var title: String { raw["title"].str }
    var icon: String { raw["icon"].str }
    var props: JSON { raw["props"] }
    var computed: JSON { raw["computed"] }

    func value(_ p: DbProp) -> JSON {
        if p.type == "title" { return JSON(title) }
        if !computed[p.id].isNull { return computed[p.id] }
        return props[p.id]
    }

    func hasValue(_ p: DbProp) -> Bool {
        let v = value(p)
        switch v {
        case .null: return false
        case .string(let s): return !s.isEmpty
        case .bool(let b): return b
        case .array(let a): return !a.isEmpty
        default: return true
        }
    }
}

/// 一个数据库实例的状态与操作（网页版 components/database/useDatabase.ts）。
final class DatabaseModel {
    let dbID: String
    private(set) var page: JSON = .null
    private(set) var schema: JSON = ["properties": []]
    private(set) var views: [JSON] = []
    private(set) var role = ""
    var viewID: String
    private(set) var rows: [DbRow] = []
    private(set) var groups: [(key: String, label: String, color: String, rows: [DbRow], count: Int)]? = nil
    private(set) var total = 0
    private(set) var calcs: JSON = .null
    private(set) var loaded = false
    private(set) var error = ""
    var search = ""
    let changed = Signal<Void>()
    private var qseq = 0
    private var timer: Timer?

    init(dbID: String, viewID: String?) {
        self.dbID = dbID
        self.viewID = viewID ?? ""
        ResourceCounter.inc("db.model")
        Session.current?.on("page", owner: self) { [weak self] d in
            guard let self else { return }
            if d["meta"]["database_id"].str == self.dbID || d["meta"]["id"].str == self.dbID { self.requery(0.6) }
        }
        Session.current?.on("db", owner: self) { [weak self] d in
            guard let self, d["id"].str == self.dbID else { return }
            Task { await self.load() }
        }
    }

    deinit { ResourceCounter.dec("db.model") }

    func close() {
        timer?.invalidate()
        Session.current?.off(owner: self)
    }

    var props: [DbProp] { schema["properties"].arrayValue.map { DbProp(raw: $0) } }
    func prop(_ id: String) -> DbProp? { props.first { $0.id == id } }
    var canEdit: Bool { ["editor", "admin", "owner"].contains(role) }
    var view: JSON { views.first { $0["id"].str == viewID } ?? views.first ?? .null }
    var viewType: String { view["type"].string ?? "table" }
    var config: JSON { view["config"] }

    var visibleProps: [DbProp] {
        let all = props
        let vis = config["visible"].stringArray
        guard !vis.isEmpty else { return all }
        var list = vis.compactMap { prop($0) }
        if let t = all.first(where: { $0.type == "title" }), !list.contains(where: { $0.id == t.id }) { list.insert(t, at: 0) }
        return list
    }

    var allRows: [DbRow] { groups.map { $0.flatMap(\.rows) } ?? rows }

    func load() async {
        guard let s = Session.current else { return }
        do {
            let r = try await s.get("/api/databases/\(dbID)")
            page = r["page"]
            schema = r["schema"]
            views = r["views"].arrayValue
            role = r["role"].str
            if !views.contains(where: { $0["id"].str == viewID }) { viewID = views.first?["id"].str ?? "" }
            error = ""
            await query()
        } catch {
            self.error = errorText(error)
            loaded = true
            changed.emit(())
        }
    }

    func query() async {
        guard let s = Session.current else { return }
        qseq += 1
        let my = qseq
        do {
            var body: JSON = ["view_id": JSON(viewID), "search": JSON(search)]
            if search.isEmpty { body.remove("search") }
            let r = try await s.post("/api/databases/\(dbID)/query", body)
            guard my == qseq else { return }
            s.seedUsers(r["users"])
            rows = r["rows"].arrayValue.map { DbRow(raw: $0) }
            if let gs = r["groups"].array {
                groups = gs.map { g in (g["key"].str, g["label"].str, g["color"].str, g["rows"].arrayValue.map { DbRow(raw: $0) }, g["count"].intValue) }
            } else {
                groups = nil
            }
            total = r["total"].intValue
            calcs = r["calcs"]
            loaded = true
            changed.emit(())
        } catch {
            self.error = errorText(error)
            loaded = true
            changed.emit(())
        }
    }

    func requery(_ delay: TimeInterval = 0.25) {
        timer?.invalidate()
        timer = Timer.scheduledTimer(withTimeInterval: delay, repeats: false) { [weak self] _ in
            MainActor.assumeIsolated { _ = Task { await self?.query() } }
        }
    }

    @discardableResult
    func addRow(_ props: JSON = [:], title: String = "", afterID: String? = nil) async -> DbRow? {
        guard let s = Session.current else { return nil }
        do {
            var body: JSON = ["title": JSON(title), "props": props]
            if let afterID { body["after_id"] = JSON(afterID) }
            let r = try await s.post("/api/databases/\(dbID)/rows", body)
            await query()
            return DbRow(raw: r["row"])
        } catch { Toast.error(error); return nil }
    }

    func setProp(_ row: DbRow, _ pid: String, _ value: JSON) async {
        guard let s = Session.current else { return }
        do {
            let key = prop(pid)?.type == "title" ? "title" : pid
            _ = try await s.patch("/api/rows/\(row.id)", ["props": .obj([(key, value)])])
            requery(0.4)
        } catch { Toast.error(error); requery(0) }
    }

    func moveRow(_ row: DbRow, afterID: String?, extra: JSON? = nil) async {
        guard let s = Session.current else { return }
        do {
            var body: JSON = ["after_id": JSON(afterID ?? ""), "first": JSON(afterID == nil)]
            if let extra { body["props"] = extra }
            _ = try await s.patch("/api/rows/\(row.id)", body)
            await query()
        } catch { Toast.error(error) }
    }

    @discardableResult
    func saveSchema(_ next: JSON) async -> Bool {
        guard let s = Session.current else { return false }
        do {
            let r = try await s.put("/api/databases/\(dbID)/schema", next)
            schema = r["schema"]
            await query()
            return true
        } catch { Toast.error(error); return false }
    }

    func updateView(_ patch: JSON, name: String? = nil, type: String? = nil) {
        guard let i = views.firstIndex(where: { $0["id"].str == view["id"].str }) else { return }
        var v = views[i]
        var cfg = v["config"].isObject ? v["config"] : [:]
        for (k, val) in patch.object?.pairs ?? [] { if val.isNull { cfg.remove(k) } else { cfg[k] = val } }
        v["config"] = cfg
        if let name { v["name"] = JSON(name) }
        if let type { v["type"] = JSON(type) }
        views[i] = v
        changed.emit(())
        requery(0)
        guard canEdit, let s = Session.current else { return }
        var body: JSON = ["config": cfg]
        if let name { body["name"] = JSON(name) }
        if let type { body["type"] = JSON(type) }
        Task { do { _ = try await s.patch("/api/views/\(v["id"].str)", body) } catch { Toast.error(error) } }
    }

    func addView(_ type: String) async {
        guard let s = Session.current else { return }
        var cfg: JSON = [:]
        if type == "board", let g = props.first(where: { $0.type == "status" }) ?? props.first(where: { $0.type == "select" }) { cfg["group_by"] = ["prop": JSON(g.id)] }
        if type == "calendar" || type == "timeline", let d = props.first(where: { $0.type == "date" }) { cfg["date_prop"] = JSON(d.id) }
        do {
            let r = try await s.post("/api/databases/\(dbID)/views", ["name": JSON(tr("db.views." + type)), "type": JSON(type), "config": cfg])
            views.append(r["view"])
            viewID = r["view"]["id"].str
            await query()
        } catch { Toast.error(error) }
    }

    func deleteView(_ id: String) async {
        guard let s = Session.current else { return }
        do {
            try await s.del("/api/views/\(id)")
            views.removeAll { $0["id"].str == id }
            if viewID == id { viewID = views.first?["id"].str ?? "" }
            await query()
        } catch { Toast.error(error) }
    }
}

/// 单元格显示（网页版 CellValue.vue）。
enum CellText {
    static func number(_ v: JSON, _ fmt: String) -> String {
        guard let n = v.double else { return v.str }
        let f = NumberFormatter()
        switch fmt {
        case "comma": f.numberStyle = .decimal; return f.string(from: NSNumber(value: n)) ?? ""
        case "percent": return String(format: "%.1f", n * 100).replacingOccurrences(of: ".0", with: "") + "%"
        case "yuan", "dollar", "euro":
            f.numberStyle = .decimal; f.minimumFractionDigits = 2; f.maximumFractionDigits = 2
            return (fmt == "yuan" ? "¥" : fmt == "dollar" ? "$" : "€") + (f.string(from: NSNumber(value: n)) ?? "")
        default:
            return n == n.rounded() && abs(n) < 1e15 ? String(Int64(n)) : String((n * 1e6).rounded() / 1e6)
        }
    }

    static func date(_ v: JSON) -> String {
        if let s = v.string { return s }
        let start = v["start"].str, end = v["end"].str
        return end.isEmpty ? start : start + " → " + end
    }

    /// 单元格的富文本（选项胶囊、勾选框、链接……）。
    static func attributed(_ row: DbRow, _ p: DbProp, font: UIFont) -> NSAttributedString {
        let v = row.value(p)
        let out = NSMutableAttributedString()
        func tag(_ name: String, _ color: String) {
            let bg = Theme.shared.blockColor((color.isEmpty ? "gray" : color) + "_background") ?? C.bgHover
            out.append(NSAttributedString(string: " \(name) ", attributes: [.font: font.withSize(font.pointSize * 0.92), .backgroundColor: bg, .foregroundColor: C.text]))
            out.append(NSAttributedString(string: " ", attributes: [.font: font]))
        }
        let plain: (String) -> Void = { out.append(NSAttributedString(string: $0, attributes: [.font: font, .foregroundColor: C.text])) }
        switch p.type {
        case "title": plain(row.title.isEmpty ? tr("common.untitled") : row.title)
        case "select", "status":
            if let o = p.option(v.str) { tag(o["name"].str, o["color"].str) }
        case "multi_select":
            for id in v.stringArray { if let o = p.option(id) { tag(o["name"].str, o["color"].str) } }
        case "number": plain(number(v, p.format))
        case "checkbox": plain(v.boolValue ? "☑" : "☐")
        case "date": plain(date(v))
        case "person": plain(v.stringArray.map { Session.current?.userName($0) ?? $0 }.joined(separator: ", "))
        case "files": for f in v.arrayValue { tag(f["name"].str, "gray") }
        case "relation":
            let titles = row.computed[p.id].arrayValue
            let ids = row.props[p.id].stringArray
            for (i, id) in ids.enumerated() { tag(titles[safe: i]?.str ?? Session.current?.pages[id]?.displayTitle ?? "…", "gray") }
        case "created_time": plain(TimeText.date(row.raw["created_at"].double ?? 0, withTime: true))
        case "last_edited_time": plain(TimeText.date(row.raw["updated_at"].double ?? 0, withTime: true))
        case "created_by": plain(Session.current?.userName(row.raw["created_by"].str) ?? "")
        case "last_edited_by": plain(Session.current?.userName(row.raw["updated_by"].str) ?? "")
        case "formula", "rollup", "unique_id":
            let c = row.computed[p.id]
            switch c {
            case .bool(let b): plain(b ? "☑" : "☐")
            case .number: plain(number(c, p.format))
            case .array(let a): plain(a.map(\.str).joined(separator: ", "))
            default: plain(c.str)
            }
        case "url", "email":
            out.append(NSAttributedString(string: v.str, attributes: [.font: font, .foregroundColor: C.text, .underlineStyle: NSUnderlineStyle.single.rawValue,
                                                                      .underlineColor: C.borderStrong]))
        default: plain(v.str)
        }
        return out
    }
}
