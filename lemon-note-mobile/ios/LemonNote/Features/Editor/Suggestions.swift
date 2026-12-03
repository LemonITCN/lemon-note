import LemonNoteShared
import UIKit

/// 选择器的一项（斜杠菜单、提及、页面链接）。
struct SuggestionItem {
    var key: String
    var label: String
    var icon: String
    var group: String
    var sub: String?
    var kind = ""
    var id = ""
    var date: String?
    var pageIcon: String?
}

/// 斜杠菜单的清单：以核心 edit.slash_items 为准（与网页版同一份，§11）；核心没给时用网页版 slash.ts 的同一组键兜底。
enum SlashItems {
    static func fallback() -> [JSON] {
        let g = ["b": tr("editor.basic"), "m": tr("editor.media"), "d": tr("editor.diagrams"), "a": tr("editor.advanced")]
        let list: [(String, String, String, String, String)] = [
            ("text", "editor.text", "text", "b", "text paragraph zhengwen wenben"), ("h1", "editor.h1", "h1", "b", "h1 heading biaoti"),
            ("h2", "editor.h2", "h2", "b", "h2 heading biaoti"), ("h3", "editor.h3", "h3", "b", "h3 heading biaoti"),
            ("bullet", "editor.bullet", "list-bullet", "b", "bullet list ul liebiao"), ("numbered", "editor.numbered", "list-number", "b", "number ordered ol youxu"),
            ("todo", "editor.todo", "list-check", "b", "todo task check daiban"), ("toggle", "editor.toggle", "toggle", "b", "toggle details fold zhedie"),
            ("quote", "editor.quote", "quote", "b", "quote blockquote yinyong"), ("callout", "editor.callout", "callout", "b", "callout note tip biaozhu"),
            ("divider", "editor.divider", "divider", "b", "divider hr line fenge"), ("page", "editor.page", "page", "b", "page subpage yemian"),
            ("link", "editor.linkToPage", "arrow-up-right", "b", "link page lianjie"), ("table", "editor.table", "table", "a", "table biaoge"),
            ("columns2", "editor.columns", "columns", "a", "columns fenlan"), ("columns3", "editor.columns", "columns", "a", "columns fenlan"),
            ("code", "editor.code", "code", "a", "code daima"), ("math", "editor.math", "math", "a", "math equation latex gongshi"),
            ("toc", "editor.toc", "toc", "a", "toc mulu"), ("breadcrumb", "editor.breadcrumb", "arrow-right", "a", "breadcrumb"),
            ("database", "editor.database", "database", "a", "database table shujuku"), ("image", "editor.image", "image", "m", "image picture tupian"),
            ("file", "editor.file", "paperclip", "m", "file attachment wenjian"), ("video", "editor.video", "video", "m", "video shipin"),
            ("audio", "editor.audio", "audio", "m", "audio yinpin"), ("bookmark", "editor.bookmark", "bookmark", "m", "bookmark url shuqian"),
            ("embed", "editor.embed", "globe", "m", "embed iframe qianru"), ("mermaid", "editor.mermaid", "flowchart", "d", "mermaid flowchart sequence gantt liucheng"),
            ("mindmap", "editor.mindmap", "mindmap", "d", "mindmap siwei daotu"), ("whiteboard", "editor.whiteboard", "whiteboard", "d", "whiteboard excalidraw draw baiban huatu"),
            ("chart", "editor.chart", "chart", "d", "chart echarts tubiao"), ("graphviz", "editor.graphviz", "graph", "d", "graphviz dot graph"),
        ]
        return list.map { k, label, icon, grp, kw in
            ["key": JSON(k), "label": JSON(tr(label) + (k == "columns2" ? " 2" : k == "columns3" ? " 3" : "")), "icon": JSON(icon), "group": JSON(g[grp] ?? ""), "keywords": JSON(kw)]
        }
    }

    static func label(_ j: JSON) -> String {
        if let s = j["label"].string { return s }
        let n = j["name"]
        if n.isObject { return (L10n.isEnglish ? n["en"].string : n["zh-CN"].string) ?? n["zh"].str }
        return n.str
    }

    static func filter(_ all: [JSON], _ q: String) -> [SuggestionItem] {
        let ql = q.lowercased()
        return all.filter { j in
            ql.isEmpty || label(j).lowercased().contains(ql) || j["keywords"].str.lowercased().contains(ql) || j["key"].str.contains(ql)
                || (j["shortcut"].string?.contains(ql) ?? false)
        }.prefix(40).map { j in
            SuggestionItem(key: j["key"].str, label: label(j), icon: j["icon"].string ?? "text", group: j["group"].str, sub: j["shortcut"].string)
        }
    }
}

/// `@` 提及与 `[[` 页面链接的候选（同网页版 mention.ts：今天 / 明天 / 日期、页面、用户）。
enum MentionSource {
    static func items(_ q: String) -> [SuggestionItem] {
        var out: [SuggestionItem] = []
        let ql = q.lowercased()
        let today = Date()
        for (label, d) in [(tr("ios.date.today"), today), (tr("ios.date.tomorrow"), today.addingTimeInterval(86400))] where ql.isEmpty || label.lowercased().contains(ql) {
            let key = TimeText.dayKey(d)
            out.append(SuggestionItem(key: "date", label: label, icon: "calendar", group: tr("editor.date"), sub: key, kind: "date", date: key))
        }
        if q.range(of: #"^\d{4}-\d{2}-\d{2}$"#, options: .regularExpression) != nil {
            out.append(SuggestionItem(key: "date", label: q, icon: "calendar", group: tr("editor.date"), kind: "date", date: q))
        }
        out += pages(q, limit: 8).map { p in
            SuggestionItem(key: "page", label: p.displayTitle, icon: "page", group: tr("nav.pages"), sub: Session.current?.pathText(p.id), kind: "page", id: p.id, pageIcon: p.icon)
        }
        let users = (Session.current?.userList ?? []).filter { ql.isEmpty || $0.displayName.lowercased().contains(ql) || $0.username.lowercased().contains(ql) }.prefix(5)
        out += users.map { SuggestionItem(key: "user", label: $0.displayName, icon: "user", group: tr("ios.people"), sub: "@" + $0.username, kind: "user", id: $0.id) }
        return out
    }

    static func links(_ q: String) -> [SuggestionItem] {
        var out = pages(q, limit: 15).map { p in
            SuggestionItem(key: "page", label: p.displayTitle, icon: "page", group: tr("nav.pages"), sub: Session.current?.pathText(p.id), kind: "page", id: p.id, pageIcon: p.icon)
        }
        let t = q.trimmingCharacters(in: .whitespaces)
        if !t.isEmpty {
            out.append(SuggestionItem(key: "new", label: t, icon: "plus", group: tr("nav.newPage"), sub: tr("ios.quick_switch.create", ["name": t]), kind: "new"))
        }
        return out
    }

    static func pages(_ q: String, limit: Int) -> [PageMeta] {
        guard let s = Session.current else { return [] }
        let all = s.pages.values.filter { $0.trashedAt == nil && !$0.isFile }
        if q.isEmpty { return Array(all.sorted { $0.updatedAt > $1.updatedAt }.prefix(limit)) }
        return Array(Fuzzy.filter(Array(all), query: q) { $0.title }.prefix(limit))
    }
}

/// 浮在键盘上方的候选面板（手机上相当于网页版 FloatingList）。
final class SuggestionPanel: UIView, UITableViewDataSource, UITableViewDelegate {
    var onPick: ((Int) -> Void)?
    private let table = UITableView(frame: .zero, style: .plain)
    private var items: [SuggestionItem] = []
    private(set) var selected = 0
    private var heightC: NSLayoutConstraint!

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = C.bgElev
        layer.cornerRadius = 10
        layer.borderWidth = 1
        layer.borderColor = C.border.cgColor
        layer.shadowColor = UIColor.black.cgColor
        layer.shadowOpacity = 0.15
        layer.shadowRadius = 14
        layer.shadowOffset = CGSize(width: 0, height: 4)
        table.dataSource = self
        table.delegate = self
        table.register(PageRowCell.self, forCellReuseIdentifier: "s")
        table.backgroundColor = .clear
        table.separatorStyle = .none
        table.layer.cornerRadius = 10
        table.clipsToBounds = true
        addSubview(table)
        table.pin(to: self)
        heightC = heightAnchor.constraint(equalToConstant: 200)
        heightC.priority = .defaultHigh
        heightC.isActive = true
        widthAnchor.constraint(equalToConstant: 340).withPriority(.defaultHigh).isActive = true
    }

    required init?(coder: NSCoder) { fatalError() }

    func show(_ list: [SuggestionItem]) {
        items = list
        selected = 0
        isHidden = false
        heightC.constant = list.isEmpty ? 48 : min(260, CGFloat(list.count) * 52)
        table.backgroundView = list.isEmpty ? EmptyStateView(icon: "search", text: tr("editor.noResults")) : nil
        table.reloadData()
        superview?.bringSubviewToFront(self)
    }

    func hide() { isHidden = true }

    func move(_ d: Int) {
        guard !items.isEmpty else { return }
        selected = (selected + d + items.count) % items.count
        table.reloadData()
        table.scrollToRow(at: IndexPath(row: selected, section: 0), at: .none, animated: false)
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { items.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "s", for: indexPath) as! PageRowCell
        let it = items[indexPath.row]
        c.set(icon: it.pageIcon ?? ("icon:" + it.icon), title: it.label, sub: it.sub, extra: indexPath.row == 0 || items[indexPath.row - 1].group != it.group ? it.group : nil)
        c.title.font = Theme.shared.ui(15)
        c.backgroundColor = indexPath.row == selected ? C.bgHover : .clear
        return c
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) { onPick?(indexPath.row) }
}
