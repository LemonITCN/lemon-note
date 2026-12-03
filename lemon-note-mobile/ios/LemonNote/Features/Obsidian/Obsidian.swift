import LemonNoteShared
import UIKit

// MARK: - 右侧面板（§13.3）：大纲 / 反向链接 / 出链 / 标签 / 局部图谱 / 评论 / 页面信息

final class PagePanelViewController: UIViewController, UITableViewDataSource, UITableViewDelegate {
    let pageID: String
    private weak var host: PageViewController?
    private var curTab: String
    private let seg: UISegmentedControl
    private let table = UITableView(frame: .zero, style: .insetGrouped)
    private let body = UIView()
    private var links: JSON = .null
    private var tags: [JSON] = []
    private var child: UIViewController?
    static let tabs = ["outline", "backlinks", "outgoing", "tags", "graph", "comments", "info"]

    init(pageID: String, host: PageViewController, initialTab: String) {
        self.pageID = pageID
        self.host = host
        curTab = PagePanelViewController.tabs.contains(initialTab) ? initialTab : "outline"
        seg = UISegmentedControl(items: PagePanelViewController.tabs.map { Icon.image(PagePanelViewController.icon($0), size: 16) })
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError() }

    static func icon(_ t: String) -> String {
        ["outline": "toc", "backlinks": "arrow-left", "outgoing": "arrow-up-right", "tags": "hash", "graph": "graph", "comments": "comment", "info": "info"][t] ?? "info"
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        if presentingViewController != nil { navigationItem.leftBarButtonItem = closeButton() }
        for (i, t) in PagePanelViewController.tabs.enumerated() { seg.imageForSegment(at: i)?.accessibilityLabel = tr("ios.panel." + t) }
        seg.selectedSegmentIndex = PagePanelViewController.tabs.firstIndex(of: curTab) ?? 0
        seg.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            self.curTab = PagePanelViewController.tabs[self.seg.selectedSegmentIndex]
            UserDefaults.standard.set(self.curTab, forKey: "ln.panel.curTab")
            self.show()
        }, for: .valueChanged)
        table.dataSource = self
        table.delegate = self
        table.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        let s = vstack([seg, body], spacing: 8)
        view.addSubview(s)
        s.pin(to: view, insets: UIEdgeInsets(top: 8, left: 8, bottom: 0, right: 8), safe: true)
        show()
    }

    private func show() {
        title = tr("ios.panel." + curTab)
        child?.willMove(toParent: nil)
        child?.view.removeFromSuperview()
        child?.removeFromParent()
        child = nil
        table.removeFromSuperview()
        switch curTab {
        case "comments":
            let c = CommentsViewController(pageID: pageID, host: host)
            embed(c)
        case "graph":
            embed(GraphViewController(scope: "local", pageID: pageID))
        default:
            body.addSubview(table)
            table.pin(to: body)
            table.reloadData()
            Task { await loadData() }
        }
    }

    private func embed(_ vc: UIViewController) {
        addChild(vc)
        body.addSubview(vc.view)
        vc.view.pin(to: body)
        vc.didMove(toParent: self)
        child = vc
    }

    private func loadData() async {
        guard let s = Session.current else { return }
        switch curTab {
        case "backlinks", "outgoing":
            links = (try? await s.get("/api/links/\(pageID)")) ?? .null
        case "tags":
            let sid = host?.page["space_id"].string ?? s.currentSpaceID
            tags = (try? await s.get("/api/tags", query: ["space": JSON(sid)]))?["tags"].arrayValue ?? []
        default: break
        }
        table.reloadData()
    }

    private var outline: [(id: String, level: Int, text: String)] { DocModel.outline(host?.blocksForPanel ?? []) }

    func numberOfSections(in tableView: UITableView) -> Int { curTab == "backlinks" ? 2 : 1 }

    func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        if curTab == "backlinks" { return section == 0 ? tr("ios.panel.backlinks") : tr("ios.panel.unlinked") }
        return nil
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        switch curTab {
        case "outline": return outline.count
        case "backlinks": return section == 0 ? links["backlinks"].arrayValue.count : links["unlinked"].arrayValue.count
        case "outgoing": return links["outgoing"].arrayValue.count
        case "tags": return flatTags.count
        case "info": return infoRows.count
        default: return 0
        }
    }

    private var flatTags: [(String, Int, Int)] {
        var out: [(String, Int, Int)] = []
        func rec(_ list: [JSON], _ depth: Int) {
            for t in list {
                out.append((t["name"].string ?? t["tag"].str, t["count"].intValue, depth))
                rec(t["children"].arrayValue, depth + 1)
            }
        }
        rec(tags, 0)
        return out
    }

    private var infoRows: [(String, String)] {
        guard let h = host else { return [] }
        let text = (h.blocksForPanel).map { DocModel.plainText($0.data) }.joined(separator: "\n")
        let wc = DocModel.wordCount(text)
        let p = h.page
        let s = Session.current
        return [
            (tr("ios.info.words"), "\(wc.words)"),
            (tr("ios.info.chars"), "\(wc.chars)"),
            (tr("ios.info.blocks"), "\(h.blocksForPanel.count)"),
            (tr("ios.info.created"), TimeText.date(p["created_at"].double ?? 0, withTime: true) + " · " + (s?.userName(p["created_by"].str) ?? "")),
            (tr("ios.info.updated"), TimeText.date(p["updated_at"].double ?? 0, withTime: true) + " · " + (s?.userName(p["updated_by"].str) ?? "")),
            (tr("ios.info.path"), s?.pathText(pageID) ?? ""),
        ]
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        var cfg = c.defaultContentConfiguration()
        c.accessoryView = nil
        switch curTab {
        case "outline":
            let o = outline[indexPath.row]
            cfg.text = o.text.isEmpty ? tr("common.untitled") : o.text
            cfg.directionalLayoutMargins.leading = CGFloat(o.level - 1) * 16 + 12
            cfg.textProperties.font = Theme.shared.ui(14, o.level == 1 ? .semibold : .regular)
        case "backlinks":
            if indexPath.section == 0 {
                let b = links["backlinks"][indexPath.row]
                cfg.text = b["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")
                cfg.secondaryText = b["blocks"].arrayValue.map(\.["snippet"].str).filter { !$0.isEmpty }.joined(separator: "\n")
                cfg.image = Icon.image("page", size: 16)
            } else {
                let u = links["unlinked"][indexPath.row]
                cfg.text = Session.current?.pages[u["page"].str]?.displayTitle ?? u["title"].str
                cfg.secondaryText = u["snippet"].str
                let b = UIButton(type: .system)
                b.setTitle(tr("ios.panel.link_it"), for: .normal)
                b.addAction(UIAction { [weak self] _ in self?.linkUnlinked(u) }, for: .touchUpInside)
                b.sizeToFit()
                c.accessoryView = b
            }
        case "outgoing":
            let o = links["outgoing"][indexPath.row]
            let unresolved = o["unresolved"].boolValue || o["page"].str.isEmpty
            cfg.text = o["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? o["target"].str
            cfg.secondaryText = unresolved ? tr("ios.panel.unresolved") : Session.current?.pathText(o["page"].str)
            cfg.image = Icon.image(unresolved ? "page-empty" : (o["kind"].str == "file" ? "paperclip" : "page"), size: 16)
            if unresolved { cfg.textProperties.color = C.text3 }
        case "tags":
            let t = flatTags[indexPath.row]
            cfg.text = "#" + t.0
            cfg.secondaryText = "\(t.1)"
            cfg.directionalLayoutMargins.leading = CGFloat(t.2) * 16 + 12
            cfg.image = Icon.image("hash", size: 14)
        case "info":
            let r = infoRows[indexPath.row]
            cfg.text = r.0
            cfg.secondaryText = r.1
            cfg.prefersSideBySideTextAndSecondaryText = true
        default: break
        }
        c.contentConfiguration = cfg
        return c
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        switch curTab {
        case "outline": host?.scrollTo(block: outline[indexPath.row].id); closeIfSheet()
        case "backlinks":
            let j = indexPath.section == 0 ? links["backlinks"][indexPath.row] : links["unlinked"][indexPath.row]
            let block = indexPath.section == 0 ? j["blocks"][0]["id"].string : j["block"].string
            open(j["page"].str, block: block)
        case "outgoing":
            let o = links["outgoing"][indexPath.row]
            if !o["page"].str.isEmpty { open(o["page"].str, block: o["block"].string) } else { createUnresolved(o["target"].string ?? o["title"].str) }
        case "tags":
            let name = flatTags[indexPath.row].0
            let vc = TagPagesViewController(tag: name)
            if let nav = navigationController { nav.pushViewController(vc, animated: true) } else { presentSheet(vc) }
        default: break
        }
    }

    private func open(_ id: String, block: String?) {
        if presentingViewController != nil { dismiss(animated: true) { Router.open(id, block: block) } } else { Router.open(id, block: block) }
    }

    private func closeIfSheet() { if presentingViewController != nil { dismiss(animated: true) } }

    /// 未解析链接：点击新建该页面（同 Obsidian，§6.3）。
    private func createUnresolved(_ title: String) {
        guard let s = Session.current, !title.isEmpty else { return }
        Task {
            do { let m = try await s.createPage(title: title); open(m.id, block: nil) } catch { Toast.error(error) }
        }
    }

    /// 未链接提及一键「链接」（§13.2）。
    private func linkUnlinked(_ u: JSON) {
        guard let s = Session.current else { return }
        Task {
            do {
                try await s.post("/api/links/\(pageID)/link", ["page": u["page"], "block": u["block"]])
                await loadData()
            } catch { Toast.error(error) }
        }
    }
}

/// 标签下的页面（§13.2 GET /api/tags/{tag}/pages）。
final class TagPagesViewController: UITableViewController {
    private let tag: String
    private var pages: [PageMeta] = []

    init(tag: String) {
        self.tag = tag
        super.init(style: .plain)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = "#" + tag
        tableView.register(PageRowCell.self, forCellReuseIdentifier: "p")
        Task {
            guard let s = Session.current else { return }
            let r = try? await s.get("/api/tags/pages", query: ["tag": JSON(tag), "space": JSON(s.currentSpaceID)])
            pages = (r?["pages"].arrayValue ?? []).map { PageMeta($0["meta"].isObject ? $0["meta"] : $0) }
            tableView.reloadData()
        }
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { pages.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "p", for: indexPath) as! PageRowCell
        let p = pages[indexPath.row]
        c.set(icon: p.icon, kind: p.kind, title: p.displayTitle, sub: Session.current?.pathText(p.id))
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        let id = pages[indexPath.row].id
        if let p = navigationController?.presentingViewController ?? presentingViewController { p.dismiss(animated: true) { Router.open(id) } } else { Router.open(id) }
    }
}

// MARK: - 图谱（§12.9）：全库图谱与局部图谱，核心布局、界面原生绘制、平移缩放、点按打开、长按高亮邻居

final class GraphViewController: UIViewController, UIScrollViewDelegate {
    private let scope: String
    private let pageID: String?
    private let scroll = UIScrollView()
    private let canvas = GraphCanvas()
    private var data: JSON = .null
    private var filters: JSON = ["show_orphans": true, "show_attachments": false, "show_tags": false, "show_unresolved": false]
    private var depth = 1

    init(scope: String, pageID: String?) {
        self.scope = scope
        self.pageID = pageID
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        Theme.shared.renderEnvChanged.observe(self) { [weak self] in Task { await self?.load() } }
        title = scope == "all" ? tr("ios.graph.title") : tr("ios.panel.graph")
        view.backgroundColor = C.bg
        if presentingViewController != nil, navigationController?.viewControllers.first === self { navigationItem.leftBarButtonItem = closeButton() }
        let opts = UIBarButtonItem(image: Icon.image("filter", size: 18), menu: UIMenu(children: [UIDeferredMenuElement.uncached { [weak self] done in
            done(Menus.build(self?.filterMenu() ?? []).children)
        }]))
        navigationItem.rightBarButtonItem = opts
        scroll.delegate = self
        scroll.minimumZoomScale = 0.2
        scroll.maximumZoomScale = 4
        scroll.backgroundColor = C.bg
        view.addSubview(scroll)
        scroll.pin(to: view, safe: true)
        scroll.addSubview(canvas)
        canvas.onTap = { [weak self] id in
            guard let self else { return }
            if self.presentingViewController != nil || self.parent?.presentingViewController != nil {
                (self.navigationController ?? self.parent ?? self).dismiss(animated: true) { Router.open(id) }
            } else {
                Router.open(id)
            }
        }
        if scope == "local", child == nil, navigationItem.rightBarButtonItem != nil, parent is PagePanelViewController {
            let bar = hstack([UILabel(tr("ios.graph.depth"), font: Theme.shared.ui(13), color: C.text2), depthStepper(), Spacer()], spacing: 6)
            view.addSubview(bar)
            bar.translatesAutoresizingMaskIntoConstraints = false
            bar.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor, constant: 4).isActive = true
            bar.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 8).isActive = true
        }
        Task { await load() }
    }

    private var child: UIView? { nil }

    private func depthStepper() -> UIStepper {
        let s = UIStepper()
        s.minimumValue = 1
        s.maximumValue = 4
        s.value = Double(depth)
        s.addAction(UIAction { [weak self, weak s] _ in
            self?.depth = Int(s?.value ?? 1)
            Task { await self?.load() }
        }, for: .valueChanged)
        return s
    }

    private func filterMenu() -> [MenuItem] {
        var items: [MenuItem] = ["show_orphans", "show_attachments", "show_tags", "show_unresolved"].map { k in
            .item(tr("ios.graph." + k), nil, checked: filters[k].boolValue) { [weak self] in
                guard let self else { return }
                self.filters[k] = JSON(!self.filters[k].boolValue)
                Task { await self.load() }
            }
        }
        if scope == "local" {
            items.append(.sub(tr("ios.graph.depth"), "graph", (1...4).map { d in .item("\(d)", nil, checked: d == depth) { [weak self] in
                self?.depth = d
                Task { await self?.load() }
            } }))
        }
        return items
    }

    private func load() async {
        guard let s = Session.current else { return }
        // 节点颜色由核心按主题与强调色给（§12.9），所以请求带当前绘制环境
        var p: JSON = Theme.shared.renderEnv.stamp(["ws": JSON(s.wsID), "scope": JSON(scope), "filters": filters,
                                                     "size": ["w": JSON(Double(max(320, view.bounds.width))), "h": JSON(Double(max(320, view.bounds.height)))]])
        if let pageID { p["page_id"] = JSON(pageID); p["depth"] = JSON(depth) }
        do {
            data = try await AppCore.shared.call("graph.get", p, timeout: 60)
            canvas.set(data, focus: pageID)
            scroll.contentSize = canvas.bounds.size
            let fit = min(scroll.bounds.width / max(1, canvas.bounds.width), scroll.bounds.height / max(1, canvas.bounds.height))
            scroll.zoomScale = min(1, max(scroll.minimumZoomScale, fit))
            canvas.zoom = scroll.zoomScale
        } catch {
            let e = EmptyStateView(icon: "graph", text: errorText(error))
            view.addSubview(e)
            e.pin(to: view)
        }
    }

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { canvas }

    /// 缩放结束后按新比例决定哪些标题显示（label_zoom，§12.9）
    func scrollViewDidEndZooming(_ scrollView: UIScrollView, with view: UIView?, atScale scale: CGFloat) {
        canvas.zoom = scale
    }
}

final class GraphCanvas: UIView {
    private var nodes: [(id: String, title: String, kind: String, p: CGPoint, r: CGFloat, color: UIColor, labelZoom: CGFloat)] = []
    private var edges: [(Int, Int)] = []
    private var origin = CGPoint.zero
    private var highlight: Int?
    private var focus: String?
    var onTap: ((String) -> Void)?
    /// 当前缩放比例（屏幕逻辑像素 / 图谱坐标单位）；节点的 label_zoom 不大于它时才画标题
    var zoom: CGFloat = 1 {
        didSet { if oldValue != zoom { setNeedsDisplay() } }
    }

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(tap(_:))))
        addGestureRecognizer(UILongPressGestureRecognizer(target: self, action: #selector(press(_:))))
        ResourceCounter.inc("view.graph")
    }

    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.dec("view.graph") }

    func set(_ d: JSON, focus: String?) {
        self.focus = focus
        // bounds：[minX, minY, maxX, maxY]（§12.9）
        let b = d["bounds"].arrayValue.map { $0.double ?? 0 }
        var minX = b.count == 4 ? b[0] : 0, minY = b.count == 4 ? b[1] : 0
        var w = b.count == 4 ? b[2] - b[0] : 0, h = b.count == 4 ? b[3] - b[1] : 0
        let ns = d["nodes"].arrayValue
        if w <= 0 || h <= 0 {
            let xs = ns.map { $0["x"].double ?? 0 }, ys = ns.map { $0["y"].double ?? 0 }
            minX = (xs.min() ?? 0); minY = (ys.min() ?? 0)
            w = (xs.max() ?? 0) - minX; h = (ys.max() ?? 0) - minY
        }
        let pad: Double = 60
        origin = CGPoint(x: -minX + pad, y: -minY + pad)
        frame = CGRect(x: 0, y: 0, width: max(320, w + pad * 2), height: max(320, h + pad * 2))
        var index: [String: Int] = [:]
        nodes = ns.enumerated().map { i, n in
            index[n["id"].str] = i
            let kind = n["kind"].string ?? "page"
            let color = UIColor(hex: n["color"].str) ?? (kind == "tag" ? C.success : kind == "unresolved" ? C.text3 : kind == "file" ? C.warning : C.text2)
            return (n["id"].str, n["title"].str, kind, CGPoint(x: (n["x"].double ?? 0) + origin.x, y: (n["y"].double ?? 0) + origin.y), CGFloat(n["r"].double ?? 5), color,
                    CGFloat(n["label_zoom"].double ?? 0))
        }
        edges = d["edges"].arrayValue.compactMap { e in
            guard let a = index[e["a"].str], let b = index[e["b"].str] else { return nil }
            return (a, b)
        }
        setNeedsDisplay()
    }

    override func draw(_ rect: CGRect) {
        guard let ctx = UIGraphicsGetCurrentContext() else { return }
        let neighbors: Set<Int> = highlight.map { h in Set(edges.compactMap { $0.0 == h ? $0.1 : ($0.1 == h ? $0.0 : nil) }).union([h]) } ?? []
        ctx.setLineWidth(0.8)
        for (a, b) in edges {
            let on = highlight != nil && (neighbors.contains(a) && neighbors.contains(b))
            ctx.setStrokeColor((on ? C.accent : C.border).cgColor)
            ctx.move(to: nodes[a].p)
            ctx.addLine(to: nodes[b].p)
            ctx.strokePath()
        }
        let font = UIFont.systemFont(ofSize: 10)
        for (i, n) in nodes.enumerated() {
            let dim = highlight != nil && !neighbors.contains(i)
            let col = n.id == focus || highlight == i ? C.accent : n.color
            ctx.setFillColor(col.withAlphaComponent(dim ? 0.25 : 1).cgColor)
            ctx.fillEllipse(in: CGRect(x: n.p.x - n.r, y: n.p.y - n.r, width: n.r * 2, height: n.r * 2))
            // 标题显示阈值由核心给（label_zoom）；高亮的节点与它的邻居总是显示
            let showLabel = n.labelZoom <= zoom || (highlight != nil && neighbors.contains(i)) || n.id == focus
            if !dim, showLabel, rect.insetBy(dx: -80, dy: -20).contains(n.p) {
                let t = (n.kind == "tag" ? "#" : "") + (n.title.isEmpty ? tr("common.untitled") : n.title)
                let size = (t as NSString).size(withAttributes: [.font: font])
                (t as NSString).draw(at: CGPoint(x: n.p.x - size.width / 2, y: n.p.y + n.r + 2), withAttributes: [.font: font, .foregroundColor: C.text2])
            }
        }
    }

    private func nearest(_ p: CGPoint) -> Int? {
        var best: (Int, CGFloat)?
        for (i, n) in nodes.enumerated() {
            let d = hypot(n.p.x - p.x, n.p.y - p.y)
            if d < max(18, n.r + 10), d < (best?.1 ?? .infinity) { best = (i, d) }
        }
        return best?.0
    }

    @objc private func tap(_ g: UITapGestureRecognizer) {
        guard let i = nearest(g.location(in: self)) else { highlight = nil; setNeedsDisplay(); return }
        let n = nodes[i]
        if n.kind == "page" || n.kind == "file" { onTap?(n.id) } else { highlight = i; setNeedsDisplay() }
    }

    @objc private func press(_ g: UILongPressGestureRecognizer) {
        guard g.state == .began else { return }
        highlight = nearest(g.location(in: self))
        setNeedsDisplay()
    }
}

// MARK: - 日记与模板（§13.6）

enum DailyNotes {
    /// 打开今天的日记（不存在则按模板建，POST /api/daily）。
    static func openToday(offset: Int = 0) {
        guard let s = Session.current else { return }
        Task {
            do {
                var body: JSON = ["space": JSON(s.currentSpaceID), "tz": JSON(TimeZone.current.identifier)]
                if offset != 0 { body["date"] = JSON(TimeText.dayKey(Date().addingTimeInterval(Double(offset) * 86400))) }
                let r = try await s.post("/api/daily", body)
                let p = r["page"].isObject ? r["page"] : (r["meta"].isObject ? r["meta"] : r)
                s.upsert(json: p)
                Router.open(p["id"].str)
            } catch { Toast.error(error) }
        }
    }

    /// 上一篇 / 下一篇日记（相对当前页面的日期）。
    static func step(from pageID: String, by d: Int) {
        guard let s = Session.current else { return }
        Task {
            do {
                // 当前页面是日记时它的标题就是日期（按日记格式），服务器找前后最近的一篇（§15.1 direction）
                let title = s.pages[pageID]?.title ?? ""
                var body: JSON = ["space": JSON(s.pages[pageID]?.spaceID ?? s.currentSpaceID), "direction": JSON(d < 0 ? "prev" : "next"), "tz": JSON(TimeZone.current.identifier)]
                if title.range(of: #"^\d{4}-\d{2}-\d{2}$"#, options: .regularExpression) != nil { body["date"] = JSON(title) }
                let r = try await s.post("/api/daily", body)
                let p = r["page"].isObject ? r["page"] : r
                Router.open(p["id"].str)
            } catch { Toast.error(error) }
        }
    }
}

/// 模板：浏览、从模板新建页面、插入模板到当前页面（GET /api/templates、POST /api/templates/apply）。
final class TemplatePickerViewController: UITableViewController {
    enum Mode { case browse, newPage(parent: String?), insert(pageID: String) }
    private let mode: Mode
    private var templates: [PageMeta] = []
    private var paths: [String: String] = [:]

    init(mode: Mode) {
        self.mode = mode
        super.init(style: .plain)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        switch mode {
        case .browse: title = tr("ios.template.title")
        case .newPage: title = tr("ios.template.new_from")
        case .insert: title = tr("ios.template.insert")
        }
        navigationItem.leftBarButtonItem = closeButton()
        tableView.register(PageRowCell.self, forCellReuseIdentifier: "p")
        Task {
            guard let s = Session.current else { return }
            let r = try? await s.get("/api/templates", query: ["space": JSON(s.currentSpaceID)])
            templates = (r?["templates"].array ?? r?["pages"].arrayValue ?? []).map { PageMeta($0["meta"].isObject ? $0["meta"] : $0) }
            paths = Dictionary((r?["templates"].arrayValue ?? []).map { ($0["id"].str, $0["path"].str) }, uniquingKeysWith: { a, _ in a })
            tableView.backgroundView = templates.isEmpty ? EmptyStateView(icon: "template", text: tr("ios.template.empty")) : nil
            tableView.reloadData()
        }
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { templates.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "p", for: indexPath) as! PageRowCell
        let t = templates[indexPath.row]
        c.set(icon: t.icon, kind: t.kind, title: t.displayTitle, sub: paths[t.id] ?? Session.current?.pathText(t.id))
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        guard let s = Session.current else { return }
        let t = templates[indexPath.row]
        let tz = JSON(TimeZone.current.identifier)
        switch mode {
        case .browse:
            dismiss(animated: true) { Router.open(t.id) }
        case .newPage(let parent):
            Task {
                do {
                    // 从模板新建（§15.1：templates/apply 的 new_page；老服务器退回 POST /api/pages 的 template_id）
                    var id = ""
                    if let r = try? await s.post("/api/templates/apply", ["template": JSON(t.id), "tz": tz,
                                                                          "new_page": ["space_id": JSON(s.currentSpaceID), "parent_id": JSON(parent ?? ""), "title": ""]]) {
                        id = r["page"]["id"].str
                        s.upsert(json: r["page"])
                    }
                    if id.isEmpty { id = try await s.createPage(parentID: parent, templateID: t.id).id }
                    dismiss(animated: true) { Router.open(id) }
                } catch { Toast.error(error) }
            }
        case .insert(let pid):
            Task {
                do {
                    try await s.post("/api/templates/apply", ["page": JSON(pid), "template": JSON(t.id), "tz": tz])
                    dismiss(animated: true)
                    Toast.show(tr("common.done"), .success)
                } catch { Toast.error(error) }
            }
        }
    }
}

// MARK: - 命令面板（§13.5，cmd.list）

final class CommandPaletteViewController: UITableViewController, UISearchResultsUpdating {
    private var commands: [JSON] = []
    private var shown: [JSON] = []
    private let search = UISearchController(searchResultsController: nil)

    init() { super.init(style: .plain) }
    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("ios.command_palette")
        navigationItem.leftBarButtonItem = closeButton()
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        search.searchResultsUpdater = self
        search.obscuresBackgroundDuringPresentation = false
        navigationItem.searchController = search
        navigationItem.hidesSearchBarWhenScrolling = false
        Task {
            commands = ((try? await AppCore.shared.call("cmd.list"))?["commands"].arrayValue ?? []).filter { Commands.supported($0["id"].str) }
            if commands.isEmpty { commands = Commands.builtin }
            let recent = UserDefaults.standard.stringArray(forKey: "ln.cmd.recent") ?? []
            commands.sort { (recent.firstIndex(of: $0["id"].str) ?? 999) < (recent.firstIndex(of: $1["id"].str) ?? 999) }
            update("")
        }
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        search.searchBar.becomeFirstResponder()
    }

    func updateSearchResults(for searchController: UISearchController) { update(searchController.searchBar.text ?? "") }

    private func update(_ q: String) {
        shown = Fuzzy.filter(commands, query: q) { Commands.name($0) + " " + $0["category"].str + " " + $0["id"].str }
        tableView.reloadData()
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { shown.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        let cmd = shown[indexPath.row]
        var cfg = c.defaultContentConfiguration()
        cfg.text = Commands.name(cmd)
        cfg.secondaryText = cmd["category"].str
        cfg.image = Icon.image(cmd["icon"].string ?? "terminal", size: 16)
        c.contentConfiguration = cfg
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        let id = shown[indexPath.row]["id"].str
        var recent = UserDefaults.standard.stringArray(forKey: "ln.cmd.recent") ?? []
        recent.removeAll { $0 == id }
        recent.insert(id, at: 0)
        UserDefaults.standard.set(Array(recent.prefix(30)), forKey: "ln.cmd.recent")
        dismiss(animated: true) { Commands.run(id) }
    }
}

/// 命令（cmd.list 的 id；移动端只执行适用的那些）。
enum Commands {
    static let builtin: [JSON] = [
        ["id": "search", "name": JSON(tr("nav.search"))], ["id": "quick_switch", "name": JSON(tr("ios.quick_switch"))],
        ["id": "new_page", "name": JSON(tr("nav.newPage"))], ["id": "daily.today", "name": JSON(tr("ios.daily.today"))],
        ["id": "daily.prev", "name": JSON(tr("ios.daily.prev"))], ["id": "daily.next", "name": JSON(tr("ios.daily.next"))],
        ["id": "template.insert", "name": JSON(tr("ios.template.insert"))], ["id": "template.new", "name": JSON(tr("ios.template.new_from"))],
        ["id": "graph.open", "name": JSON(tr("ios.graph.title"))], ["id": "agent.toggle", "name": JSON(tr("nav.assistant"))],
        ["id": "settings.open", "name": JSON(tr("nav.settings"))], ["id": "home", "name": JSON(tr("nav.home"))], ["id": "inbox", "name": JSON(tr("inbox.title"))],
        ["id": "sync.now", "name": JSON(tr("ios.sync.now"))], ["id": "panel.toggle", "name": JSON(tr("ios.panel.title"))],
    ]

    static func name(_ c: JSON) -> String {
        if c["name"].isObject { return (L10n.isEnglish ? c["name"]["en"].string : c["name"]["zh-CN"].string) ?? c["name"]["zh"].str }
        return c["name"].string ?? c["title"].str
    }

    static func supported(_ id: String) -> Bool {
        !(id.hasPrefix("curTab.") || id.hasPrefix("split.") || id.hasPrefix("vault.") || id.hasPrefix("mcp.") || id.hasPrefix("update."))
    }

    static func run(_ id: String) {
        let cur = Router.shell?.currentPageID
        switch id {
        case "search": Router.search()
        case "quick_switch", "switcher.open": Router.shell?.present(UINavigationController(rootViewController: QuickSwitcherViewController()))
        case "new_page", "page.new": Router.newPage()
        case "daily.today", "daily.open": DailyNotes.openToday()
        case "daily.prev": if let cur { DailyNotes.step(from: cur, by: -1) }
        case "daily.next": if let cur { DailyNotes.step(from: cur, by: 1) }
        case "template.insert": if let cur { Router.host?.presentSheet(TemplatePickerViewController(mode: .insert(pageID: cur))) }
        case "template.new": Router.host?.presentSheet(TemplatePickerViewController(mode: .newPage(parent: cur)))
        case "graph.open", "graph.all": Router.shell?.present(UINavigationController(rootViewController: GraphViewController(scope: "all", pageID: nil)))
        case "agent.toggle", "agent.open": Router.agent(nil)
        case "settings.open", "settings": Router.settings()
        case "home": Router.home()
        case "inbox": Router.shell?.openInbox()
        case "sync.now": if let s = Session.current { AppCore.shared.rpc?.fire("sync.now", ["ws": JSON(s.wsID)]) }
        case "panel.toggle", "panel.outline": (Router.host as? PageViewController)?.openPanel(nil)
        default:
            if id.hasPrefix("panel.") { (Router.host as? PageViewController)?.openPanel(String(id.dropFirst(6))) }
        }
    }
}

// MARK: - 添加到聊天（引用，§9.4）

enum ChatRefs {
    static let added = Signal<JSON>()
    private(set) static var pending: [JSON] = []

    static func add(_ r: JSON) {
        pending.append(r)
        added.emit(r)
        Router.agent(true)
        Toast.show(tr("ios.chat.added"), .success)
    }

    static func take() -> [JSON] {
        defer { pending.removeAll() }
        return pending
    }
}

// MARK: - 浏览器端工具（§7.6：智能体的 ui_open、render_check 由核心转给界面）

enum ClientTools {
    private static var installed: String?

    static func install() {
        guard let s = Session.current, installed != s.wsID else { return }
        installed = s.wsID
        s.on("client_tool", owner: s) { d in handle(d) }
        s.on("agent.client_tool", owner: s) { d in handle(d) }
    }

    private static func handle(_ d: JSON) {
        guard let s = Session.current else { return }
        let callID = d["call_id"].str
        let args = d["args"]
        Task {
            var result: JSON = ["ok": true]
            switch d["tool"].str {
            case "ui_open":
                Router.open(args["page_id"].str, block: args["block_id"].string)
            case "render_check":
                // 用公共引擎实际排版检查（与桌面端同一套）
                let method = ["mermaid": "render.mermaid", "graphviz": "render.graphviz", "chart": "render.chart", "math": "render.math", "mindmap": "render.mindmap"][args["kind"].str]
                if let method {
                    var p: JSON = ["theme": "light"]
                    switch args["kind"].str {
                    case "chart": p["data"] = (try? JSON.parse(args["code"].str)) ?? .null
                    case "math": p["latex"] = args["code"]
                    case "mindmap": p["data"] = (try? JSON.parse(args["code"].str)) ?? args["code"]
                    default: p["code"] = args["code"]
                    }
                    do {
                        let r = try await AppCore.shared.call(method, p, timeout: 20)
                        if !r["error"].isNull { result = ["ok": false, "error": JSON(r["error"]["message"].string ?? r["error"].str)] }
                    } catch { result = ["ok": false, "error": JSON(errorText(error))] }
                }
            default:
                result = ["ok": false, "error": "unsupported tool"]
            }
            s.send("client_tool_result", ["call_id": JSON(callID), "result": result])
        }
    }
}

// MARK: - 同步状态与拒收列表（§8.3、§9.6）

final class SyncStatusViewController: UITableViewController {
    private var status = SyncStatus.unknown
    private var issues: [JSON] = []

    init() { super.init(style: .insetGrouped) }
    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("ios.sync.title")
        navigationItem.leftBarButtonItem = closeButton()
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        Session.current?.syncChanged.observe(self) { [weak self] st in self?.status = st; self?.tableView.reloadData() }
        Task { await load() }
    }

    private func load() async {
        guard let s = Session.current else { return }
        if let st = try? await AppCore.shared.call("sync.status", ["ws": JSON(s.wsID)]) { status = SyncStatus(st) }
        issues = (try? await AppCore.shared.call("sync.issues", ["ws": JSON(s.wsID)]))?["issues"].arrayValue ?? []
        tableView.reloadData()
    }

    override func numberOfSections(in tableView: UITableView) -> Int { 3 }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { [3, 2, max(1, issues.count)][section] }

    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? { section == 2 ? tr("ios.sync.issues") : nil }
    override func tableView(_ tableView: UITableView, titleForFooterInSection section: Int) -> String? { section == 2 ? tr("ios.sync.issues_tip") : nil }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        var cfg = c.defaultContentConfiguration()
        cfg.prefersSideBySideTextAndSecondaryText = true
        switch (indexPath.section, indexPath.row) {
        case (0, 0): cfg.text = tr("ios.sync.state"); cfg.secondaryText = tr("ios.sync.state." + status.state) + (status.error.isEmpty ? "" : " · " + status.error)
        case (0, 1): cfg.text = tr("ios.sync.pending_label"); cfg.secondaryText = "\(status.pending)"
        case (0, 2): cfg.text = tr("ios.sync.last"); cfg.secondaryText = status.lastSyncAt.map { TimeText.relative($0) } ?? "—"
        case (1, 0): cfg.text = tr("ios.sync.now"); cfg.image = Icon.image("refresh", size: 16); cfg.textProperties.color = C.accent
        case (1, 1):
            let paused = status.state == "paused"
            cfg.text = paused ? tr("ios.sync.resume") : tr("ios.sync.pause"); cfg.image = Icon.image(paused ? "refresh" : "stop", size: 16); cfg.textProperties.color = C.accent
        default:
            if issues.isEmpty { cfg.text = tr("common.none"); cfg.textProperties.color = C.text3; break }
            let it = issues[indexPath.row]
            cfg.text = it["title"].string ?? it["summary"].string ?? it["t"].str
            cfg.secondaryText = it["message"].string ?? it["code"].str
            cfg.prefersSideBySideTextAndSecondaryText = false
        }
        c.contentConfiguration = cfg
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        guard let s = Session.current else { return }
        let ws = JSON(s.wsID)
        switch (indexPath.section, indexPath.row) {
        case (1, 0): Task { _ = try? await AppCore.shared.call("sync.now", ["ws": ws]); await load() }
        case (1, 1): Task { _ = try? await AppCore.shared.call(status.state == "paused" ? "sync.resume" : "sync.pause", ["ws": ws]); await load() }
        case (2, let i) where i < issues.count:
            let it = issues[i]
            Task {
                let opts = [tr("ios.sync.retry"), tr("ios.sync.save_copy"), tr("ios.sync.discard")]
                guard let k = await Dialog.choose(self, title: it["title"].string ?? it["message"].str, options: opts, source: tableView.cellForRow(at: indexPath), destructive: 2) else { return }
                if k == 2 { guard await Dialog.confirm(self, title: tr("ios.sync.discard"), message: tr("ios.sync.discard_confirm"), danger: true) else { return } }
                do {
                    _ = try await AppCore.shared.call("sync.resolve", ["ws": ws, "id": it["id"], "action": JSON(["retry", "save_as_copy", "discard_local"][k])])
                    await load()
                } catch { Toast.error(error) }
            }
        default: break
        }
    }
}
