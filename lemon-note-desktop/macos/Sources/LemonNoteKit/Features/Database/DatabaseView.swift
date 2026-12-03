import AppKit

/// 数据库的一种视图（表格、看板、列表、画廊、日历、时间线、图表）。
@MainActor protocol DBBody: NSView {
    func reload()
    func height(forWidth w: CGFloat) -> CGFloat
}

/// 数据库视图（§14.4「数据库」，同网页版 DatabaseView.vue）：视图栏（视图标签、筛选、排序、分组、属性、搜索、新建）+ 当前视图。
/// 整页数据库时它是页面滚动视图的文档视图（上方是页面头）；内嵌数据库时由 DatabaseAtom 承载。
final class DatabaseView: FlippedView {
    let db: DBModel
    let full: Bool
    var editable: Bool { didSet { bar.update(); body?.reload() } }
    var header: NSView? { didSet { oldValue?.removeFromSuperview(); if let h = header { addSubview(h) } } }
    var headerHeight: CGFloat = 0 { didSet { if oldValue != headerHeight { relayout() } } }
    var contentX: CGFloat = 96 { didSet { if oldValue != contentX { needsLayout = true } } }
    var contentWidth: CGFloat = 708
    /// 内嵌时：标题行与高度变化通知
    var onHeightChange: (() -> Void)?
    private let bar: DBViewBar
    private(set) var body: (NSView & DBBody)?
    private var bodyType = ""
    private var inlineTitle: TextButton?
    private var message = ""

    init(databaseID: String, editable: Bool, full: Bool, viewID: String = "") {
        db = DBModel(id: databaseID, view: viewID)
        self.full = full
        self.editable = editable
        bar = DBViewBar()
        super.init(frame: .zero)
        bar.dbView = self
        addSubview(bar)
        if !full {
            let t = TextButton("", icon: "database")
            t.font = Theme.font(16, .semibold)
            t.color = Palette.color("text")
            t.onClick = { [weak self] in guard let self else { return }; LemonNoteApp.delegate?.main?.workbench.openPage(self.db.id) }
            addSubview(t)
            inlineTitle = t
        }
        db.changed.on(self) { [weak self] in self?.modelChanged() }
        Task { await db.load() }
        ResourceCounter.shared.inc("db_view")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("db_view") }

    func teardown() {
        db.teardown()
        db.changed.off(self)
        body?.removeFromSuperview()
        body = nil
    }

    var canEdit: Bool { editable && db.canEdit }

    private func modelChanged() {
        if db.viewType != bodyType || body == nil {
            body?.removeFromSuperview()
            let b: NSView & DBBody
            switch db.viewType {
            case "board": b = DBBoardView(self)
            case "gallery": b = DBGalleryView(self, list: false)
            case "list": b = DBGalleryView(self, list: true)
            case "calendar": b = DBCalendarView(self)
            case "timeline": b = DBTimelineView(self)
            case "chart": b = DBChartView(self)
            default: b = DBTableView(self)
            }
            body = b
            bodyType = db.viewType
            addSubview(b)
        }
        inlineTitle?.title = db.page["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")
        message = db.error
        bar.update()
        body?.reload()
        relayout()
    }

    func relayout() {
        needsLayout = true
        if full, let sv = enclosingScrollView {
            let h = max(sv.contentSize.height, measure())
            if abs(frame.height - h) > 0.5 { setFrameSize(NSSize(width: frame.width, height: h)) }
        }
        onHeightChange?()
    }

    /// 表格类视图左右撑满（同 Notion：整页数据库的表格比正文宽），其余按正文宽。
    private var bodyX: CGFloat { full ? contentX : 0 }
    private var bodyWidth: CGFloat { full ? max(300, bounds.width - contentX * 2) : bounds.width }

    func measure() -> CGFloat {
        var y = full ? headerHeight : 0
        if inlineTitle != nil { y += 34 }
        y += 40
        y += body?.height(forWidth: bodyWidth) ?? 60
        y += 30
        return ceil(y)
    }

    func height(forWidth w: CGFloat) -> CGFloat {
        if abs(frame.width - w) > 0.5 { setFrameSize(NSSize(width: w, height: frame.height)) }
        return measure()
    }

    override func layout() {
        super.layout()
        var y: CGFloat = 0
        if full { header?.frame = NSRect(x: 0, y: 0, width: bounds.width, height: headerHeight); y = headerHeight }
        if let t = inlineTitle { t.frame = NSRect(x: -6, y: y, width: min(bounds.width, t.intrinsicContentSize.width), height: 30); y += 34 }
        bar.frame = NSRect(x: bodyX, y: y, width: bodyWidth, height: 36)
        y += 40
        if let b = body {
            let h = b.height(forWidth: bodyWidth)
            b.frame = NSRect(x: bodyX, y: y, width: bodyWidth, height: h)
        }
    }

    override func draw(_ dirtyRect: NSRect) {
        let y = (body?.frame.maxY ?? (full ? headerHeight + 40 : 40)) + 6
        let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text-3")]
        if !message.isEmpty {
            (message as NSString).draw(at: NSPoint(x: bodyX, y: y), withAttributes: a)
        } else if !db.loading && db.viewType != "chart" {
            ((tr("db.count") + " " + String(db.total)) as NSString).draw(at: NSPoint(x: bodyX + 2, y: y), withAttributes: a)
        }
    }

    // MARK: 动作

    func openRow(_ id: String, newTab: Bool = false) {
        LemonNoteApp.delegate?.main?.workbench.openPage(id, newTab: newTab)
    }

    func newRow(props: JSON = [:], openAfter: Bool = false) {
        Task {
            guard let r = await db.addRow(props) else { return }
            if openAfter || db.viewType != "table" { openRow(r["id"].str) }
        }
    }

    func editProperty(_ pid: String?, from view: NSView, at rect: NSRect) {
        PropertyEditor.show(db: db, propID: pid, from: view, rect: rect)
    }

    func editCell(_ row: JSON, _ prop: JSON, from view: NSView, rect: NSRect) {
        guard canEdit, !DBValue.computedTypes.contains(prop["type"].str) else { return }
        if prop["type"].str == "checkbox" { db.setProp(row["id"].str, prop["id"].str, JSON(!DBValue.raw(prop, row).boolValue)); return }
        CellEditor.show(db: db, row: row, prop: prop, from: view, rect: rect)
    }
}

/// 视图栏：视图标签（当前视图点开菜单：改名、布局、删除）、添加视图；右侧筛选、排序、分组 / 日期属性、属性显示、搜索、新建。
final class DBViewBar: FlippedView, NSSearchFieldDelegate {
    weak var dbView: DatabaseView?
    private var tabs: [(NSRect, String)] = []
    private var addRect = NSRect.zero
    private var tools: [(NSRect, String)] = []
    private let searchField = NSSearchField()
    private let newButton = TextButton(tr("db.newRow"), icon: "plus")
    private var hover: String?

    override init(frame: NSRect) {
        super.init(frame: frame)
        searchField.placeholderString = tr("common.search")
        searchField.delegate = self
        searchField.controlSize = .small
        searchField.isHidden = true
        addSubview(searchField)
        newButton.font = Theme.font(13)
        newButton.color = .white
        newButton.hoverColor = Palette.color("accent-hover")
        newButton.onClick = { [weak self] in self?.dbView?.newRow() }
        addSubview(newButton)
    }
    required init?(coder: NSCoder) { fatalError() }

    func update() {
        newButton.isHidden = !(dbView?.canEdit ?? false)
        needsLayout = true
        needsDisplay = true
    }

    func controlTextDidChange(_ obj: Notification) {
        guard let d = dbView else { return }
        d.db.search = searchField.stringValue
        d.db.requery(250)
    }

    override func layout() {
        super.layout()
        let w = newButton.intrinsicContentSize.width
        newButton.frame = NSRect(x: bounds.width - w, y: 4, width: w, height: 28)
        searchField.frame = NSRect(x: bounds.width - w - 8 - 180, y: 6, width: 180, height: 24)
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let d = dbView, let ctx = NSGraphicsContext.current?.cgContext else { return }
        if !newButton.isHidden { Palette.color("accent").setFill(); NSBezierPath(roundedRect: newButton.frame, xRadius: 5, yRadius: 5).fill() }
        Palette.color("border").setFill()
        NSRect(x: 0, y: bounds.height - 1, width: bounds.width, height: 1).fill()
        tabs = []
        var x: CGFloat = 0
        for v in d.db.views {
            let on = v["id"].str == d.db.view["id"].str
            let name = v["name"].str
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5, on ? .medium : .regular), .foregroundColor: on ? Palette.color("text") : Palette.color("text-2")]
            let s = (name as NSString).size(withAttributes: a)
            let r = NSRect(x: x, y: 4, width: s.width + 30, height: 28)
            if hover == "tab:" + v["id"].str { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill() }
            Icons.draw(DBValue.viewIcons[v["type"].str] ?? "table", in: NSRect(x: r.minX + 6, y: r.midY - 7, width: 14, height: 14), color: on ? Palette.color("text") : Palette.color("text-2"), ctx: ctx)
            (name as NSString).draw(at: NSPoint(x: r.minX + 24, y: r.midY - s.height / 2), withAttributes: a)
            if on { Palette.color("text").setFill(); NSRect(x: r.minX + 4, y: bounds.height - 2, width: r.width - 8, height: 2).fill() }
            tabs.append((r, v["id"].str))
            x += r.width + 2
        }
        if d.canEdit {
            addRect = NSRect(x: x + 2, y: 6, width: 24, height: 24)
            if hover == "add" { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: addRect, xRadius: 4, yRadius: 4).fill() }
            Icons.draw("plus", in: addRect.insetBy(dx: 5, dy: 5), color: Palette.color("text-3"), ctx: ctx)
        } else { addRect = .zero }
        // 右侧工具
        let cfg = d.db.config
        var items: [(String, String, Bool)] = [
            ("filter", "filter", !(cfg["filter"]["and"].arrayValue + cfg["filter"]["or"].arrayValue).isEmpty),
            ("sort", "sort", !cfg["sorts"].arrayValue.isEmpty),
        ]
        if ["table", "board", "list", "gallery"].contains(d.db.viewType) { items.append(("group", "group", !cfg["group_by"].isNull)) }
        if ["calendar", "timeline"].contains(d.db.viewType) { items.append(("date", "calendar", false)) }
        items.append(("props", "more", false))
        items.append(("search", "search", searchField.isHidden == false))
        var tx = (newButton.isHidden ? bounds.width : newButton.frame.minX - 8) - (searchField.isHidden ? 0 : 188)
        tools = []
        for (k, icon, on) in items.reversed() {
            tx -= 28
            let r = NSRect(x: tx, y: 6, width: 26, height: 24)
            if hover == k || on { (on ? Palette.color("accent-soft") : Palette.color("bg-hover")).setFill(); NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill() }
            Icons.draw(icon, in: r.insetBy(dx: 5, dy: 4), color: on ? Palette.color("accent") : Palette.color("text-2"), ctx: ctx)
            tools.append((r, k))
        }
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseMoved(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        var h: String?
        if let t = tabs.first(where: { $0.0.contains(p) }) { h = "tab:" + t.1 } else if addRect.contains(p) { h = "add" } else { h = tools.first { $0.0.contains(p) }?.1 }
        if h != hover { hover = h; needsDisplay = true }
    }
    override func mouseExited(with event: NSEvent) { hover = nil; needsDisplay = true }

    override func mouseDown(with event: NSEvent) {
        guard let d = dbView else { return }
        let p = convert(event.locationInWindow, from: nil)
        if let t = tabs.first(where: { $0.0.contains(p) }) {
            if t.1 == d.db.view["id"].str && d.canEdit { viewMenu(t.1).popUp(positioning: nil, at: NSPoint(x: t.0.minX, y: t.0.maxY), in: self) } else { d.db.selectView(t.1) }
            return
        }
        if addRect.contains(p) {
            let m = NSMenu(items: DBValue.viewIcons.keys.sorted { order($0) < order($1) }.map { ty in menuItem(tr("db.views." + ty), icon: DBValue.viewIcons[ty]) { Task { await d.db.addView(ty) } } })
            m.popUp(positioning: nil, at: NSPoint(x: addRect.minX, y: addRect.maxY), in: self)
            return
        }
        guard let tool = tools.first(where: { $0.0.contains(p) }) else { return }
        let r = tool.0
        switch tool.1 {
        case "filter": FilterEditor.show(db: d.db, from: self, rect: r)
        case "sort": SortEditor.show(db: d.db, from: self, rect: r)
        case "group":
            let groupable = d.db.schema.filter { ["select", "status", "multi_select", "person", "checkbox", "date", "text", "relation"].contains($0["type"].str) }
            var items = [menuItem(tr("common.none"), checked: d.db.config["group_by"].isNull) { d.db.updateView(["group_by": .null]) }]
            for p in groupable {
                items.append(menuItem(p["name"].str, icon: DBValue.typeIcons[p["type"].str], checked: d.db.config["group_by"]["prop"].str == p["id"].str) { d.db.updateView(["group_by": ["prop": p["id"]]]) })
            }
            NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: r.minX, y: r.maxY), in: self)
        case "date":
            let dates = d.db.schema.filter { ["date", "created_time", "last_edited_time"].contains($0["type"].str) }
            NSMenu(items: dates.map { p in menuItem(p["name"].str, icon: "calendar", checked: d.db.config["date_prop"].str == p["id"].str) { d.db.updateView(["date_prop": p["id"]]) } })
                .popUp(positioning: nil, at: NSPoint(x: r.minX, y: r.maxY), in: self)
        case "props":
            var items: [NSMenuItem] = []
            let vis = d.db.config["visible"].stringArray
            for p in d.db.schema {
                let on = vis.isEmpty || vis.contains(p["id"].str)
                items.append(menuItem(p["name"].str, icon: DBValue.typeIcons[p["type"].str], enabled: p["type"].str != "title", checked: on) {
                    let all = d.db.schema.map { $0["id"].str }
                    var cur = vis.isEmpty ? all : vis
                    if cur.contains(p["id"].str) { cur.removeAll { $0 == p["id"].str } } else { cur.append(p["id"].str) }
                    d.db.updateView(["visible": JSON(cur)])
                })
            }
            if d.canEdit {
                items.append(.separator())
                items.append(menuItem(tr("db.newProperty"), icon: "plus") { d.editProperty(nil, from: self, at: r) })
                if ["gallery", "list", "board"].contains(d.db.viewType) {
                    var covers = [menuItem(tr("common.none"), checked: d.db.config["card_cover"].isNull) { d.db.updateView(["card_cover": .null]) },
                                  menuItem(tr("mac.db.pageCover"), checked: d.db.config["card_cover"].str == "page_cover") { d.db.updateView(["card_cover": "page_cover"]) }]
                    for p in d.db.schema where p["type"].str == "files" { covers.append(menuItem(p["name"].str, checked: d.db.config["card_cover"].str == p["id"].str) { d.db.updateView(["card_cover": p["id"]]) }) }
                    items.append(submenuItem(tr("mac.db.cardCover"), icon: "image", covers))
                }
                if d.db.viewType == "table" {
                    items.append(menuItem(tr("mac.db.wrap"), checked: d.db.config["wrap"].boolValue) { d.db.updateView(["wrap": JSON(!d.db.config["wrap"].boolValue)]) })
                }
            }
            NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: r.minX, y: r.maxY), in: self)
        case "search":
            searchField.isHidden.toggle()
            if searchField.isHidden { searchField.stringValue = ""; d.db.search = ""; d.db.requery(0) } else { window?.makeFirstResponder(searchField) }
            needsLayout = true
            needsDisplay = true
        default: break
        }
    }

    private func order(_ t: String) -> Int { ["table", "board", "list", "gallery", "calendar", "timeline", "chart"].firstIndex(of: t) ?? 9 }

    private func viewMenu(_ vid: String) -> NSMenu {
        guard let d = dbView, let v = d.db.views.first(where: { $0["id"].str == vid }) else { return NSMenu() }
        let m = NSMenu(items: [])
        m.addItem(menuItem(tr("common.rename"), icon: "edit") {
            Task { if let n = await Dialogs.prompt(tr("common.rename"), value: v["name"].str, in: self.window), !n.isEmpty { d.db.updateView([:], name: n) } }
        })
        m.heading(tr("db.layout"))
        for ty in ["table", "board", "list", "gallery", "calendar", "timeline", "chart"] {
            m.addItem(menuItem(tr("db.views." + ty), icon: DBValue.viewIcons[ty], checked: v["type"].str == ty) {
                var patch: [String: JSON] = [:]
                if ty == "board", d.db.config["group_by"].isNull, let g = d.db.schema.first(where: { ["status", "select"].contains($0["type"].str) }) { patch["group_by"] = ["prop": g["id"]] }
                if ty == "calendar" || ty == "timeline", d.db.config["date_prop"].isNull, let dp = d.db.schema.first(where: { $0["type"].str == "date" }) { patch["date_prop"] = dp["id"] }
                d.db.updateView(patch, type: ty)
            })
        }
        m.addItem(.separator())
        m.addItem(menuItem(tr("db.deleteView"), icon: "trash", enabled: d.db.views.count > 1, danger: true) {
            Task { if await Dialogs.confirm(tr("db.deleteView"), message: v["name"].str, danger: true, in: self.window) { await d.db.deleteView(vid) } }
        })
        return m
    }
}

/// 内嵌数据库块（childDatabase）：在页面里显示数据库视图。
final class DatabaseAtom: AtomBase {
    private var dbView: DatabaseView?

    override func didAttach() { rebuild() }
    override func nodeChanged(_ old: JSON) { if old["attrs"]["pageId"] != node["attrs"]["pageId"] { rebuild() } }

    private func rebuild() {
        dbView?.teardown()
        dbView?.removeFromSuperview()
        dbView = nil
        let id = node["attrs"]["pageId"].str
        guard !id.isEmpty else { return }
        let v = DatabaseView(databaseID: id, editable: editable, full: false, viewID: node["attrs"]["viewId"].str)
        v.db.pageSize = 50
        v.onHeightChange = { [weak self] in self?.block?.atomResized() }
        addSubview(v)
        dbView = v
    }

    override func height(forWidth w: CGFloat) -> CGFloat {
        guard let v = dbView else { return 40 }
        return v.height(forWidth: w) + 8
    }

    override func layout() {
        super.layout()
        dbView?.frame = NSRect(x: 0, y: 4, width: bounds.width, height: bounds.height - 8)
    }

    override func draw(_ dirtyRect: NSRect) {
        if dbView == nil {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            (tr("share.noAccess") as NSString).draw(at: NSPoint(x: 4, y: 10), withAttributes: a)
        }
    }

    override func releaseResources() {
        dbView?.teardown()
        dbView?.removeFromSuperview()
        dbView = nil
    }
}
