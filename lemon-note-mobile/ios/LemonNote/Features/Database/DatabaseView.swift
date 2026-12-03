import LemonNoteShared
import UIKit

/// 数据库视图（网页版 DatabaseView.vue + ViewBar.vue）：视图标签、筛选 / 排序 / 分组 / 日期属性 / 显示属性、搜索、新建，
/// 七种视图：表格（手机上横向滚动）、看板（横滑）、列表、画廊、日历、时间线、图表。
final class DatabaseView: UIView {
    let model: DatabaseModel
    private let editable: Bool
    private let inline: Bool
    private let bar = UIStackView()
    private let tabs = UIStackView()
    private let tools = UIStackView()
    private let content = UIView()
    private let countLabel = UILabel()
    private var current: UIView?
    private var started = false

    init(databaseID: String, viewID: String?, editable: Bool, inline: Bool) {
        model = DatabaseModel(dbID: databaseID, viewID: viewID)
        self.editable = editable
        self.inline = inline
        super.init(frame: .zero)
        ResourceCounter.inc("view.database")
        let tabScroll = UIScrollView()
        tabScroll.showsHorizontalScrollIndicator = false
        tabs.axis = .horizontal
        tabs.spacing = 2
        tabScroll.addSubview(tabs)
        tabs.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            tabs.leadingAnchor.constraint(equalTo: tabScroll.contentLayoutGuide.leadingAnchor),
            tabs.trailingAnchor.constraint(equalTo: tabScroll.contentLayoutGuide.trailingAnchor),
            tabs.topAnchor.constraint(equalTo: tabScroll.contentLayoutGuide.topAnchor),
            tabs.bottomAnchor.constraint(equalTo: tabScroll.contentLayoutGuide.bottomAnchor),
            tabs.heightAnchor.constraint(equalTo: tabScroll.frameLayoutGuide.heightAnchor),
            tabScroll.heightAnchor.constraint(equalToConstant: 36),
        ])
        tools.axis = .horizontal
        tools.spacing = 0
        tools.setContentHuggingPriority(.required, for: .horizontal)
        bar.axis = .horizontal
        bar.spacing = 6
        bar.addArrangedSubview(tabScroll)
        bar.addArrangedSubview(tools)
        let line = UIView()
        line.backgroundColor = C.border
        line.heightAnchor.constraint(equalToConstant: 1).isActive = true
        countLabel.font = Theme.shared.ui(12)
        countLabel.textColor = C.text3
        let s = vstack([bar, line, content, countLabel], spacing: 4)
        addSubview(s)
        s.pin(to: self, insets: UIEdgeInsets(top: 0, left: inline ? 0 : 12, bottom: inline ? 0 : 6, right: inline ? 0 : 12))
        model.changed.observe(self) { [weak self] in self?.reload() }
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit { ResourceCounter.dec("view.database") }

    func loadIfNeeded() {
        guard !started else { return }
        started = true
        Task { await model.load() }
    }

    func releaseResources() {
        model.close()
        current?.removeFromSuperview()
        current = nil
        started = false
    }

    private var host: UIViewController? { parentViewController }
    private var canEdit: Bool { editable && model.canEdit }

    // MARK: 顶栏

    private func reload() {
        buildTabs()
        buildTools()
        buildContent()
        countLabel.text = model.error.isEmpty ? tr("db.count") + " \(model.total)" : model.error
    }

    private func buildTabs() {
        tabs.arrangedSubviews.forEach { $0.removeFromSuperview() }
        for v in model.views {
            let on = v["id"].str == model.view["id"].str
            var cfg = UIButton.Configuration.plain()
            cfg.image = Icon.image(DbProp.viewIcons[v["type"].str] ?? "table", size: 15)
            cfg.imagePadding = 5
            cfg.baseForegroundColor = on ? C.text : C.text2
            var t = AttributedString(v["name"].str)
            t.font = Theme.shared.ui(14, on ? .semibold : .regular)
            cfg.attributedTitle = t
            cfg.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 8, bottom: 4, trailing: 8)
            let b = UIButton(configuration: cfg)
            let id = v["id"].str
            if on && canEdit {
                b.showsMenuAsPrimaryAction = true
                b.menu = Menus.build(viewMenu(v))
            } else {
                b.addAction(UIAction { [weak self] _ in
                    self?.model.viewID = id
                    Task { await self?.model.query() }
                }, for: .touchUpInside)
            }
            tabs.addArrangedSubview(b)
        }
        if canEdit {
            let add = UIButton(type: .system)
            add.setImage(Icon.image("plus", size: 15), for: .normal)
            add.tintColor = C.text3
            add.accessibilityLabel = tr("ios.db.add_view")
            add.showsMenuAsPrimaryAction = true
            add.menu = Menus.build(DbProp.viewTypes.map { t in .item(tr("db.views." + t), DbProp.viewIcons[t]) { [weak self] in Task { await self?.model.addView(t) } } })
            add.widthAnchor.constraint(equalToConstant: 32).isActive = true
            tabs.addArrangedSubview(add)
        }
    }

    private func viewMenu(_ v: JSON) -> [MenuItem] {
        let id = v["id"].str
        return [
            .item(tr("common.rename"), "edit") { [weak self] in
                guard let self, let host = self.host else { return }
                Task { if let n = await Dialog.prompt(host, title: tr("common.rename"), text: v["name"].str), !n.isEmpty { self.model.updateView([:], name: n) } }
            },
            .sub(tr("db.layout"), "board", DbProp.viewTypes.map { t in
                .item(tr("db.views." + t), DbProp.viewIcons[t], checked: v["type"].str == t) { [weak self] in self?.model.updateView([:], type: t) }
            }),
            .group([.item(tr("common.delete"), "trash", danger: true, disabled: model.views.count <= 1) { [weak self] in
                guard let self, let host = self.host else { return }
                Task { if await Dialog.confirm(host, title: tr("db.deleteView"), message: v["name"].str, danger: true) { await self.model.deleteView(id) } }
            }]),
        ]
    }

    private func toolButton(_ icon: String, _ label: String, active: Bool = false, badge: Int = 0) -> UIButton {
        var cfg = UIButton.Configuration.plain()
        cfg.image = Icon.image(icon, size: 16)
        cfg.baseForegroundColor = active ? C.accent : C.text3
        if badge > 0 {
            var t = AttributedString(" \(badge)")
            t.font = Theme.shared.ui(12)
            cfg.attributedTitle = t
        }
        cfg.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 6, bottom: 4, trailing: 6)
        let b = UIButton(configuration: cfg)
        b.accessibilityLabel = label
        b.toolTip = label
        return b
    }

    private func buildTools() {
        tools.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let cfg = model.config
        let fcount = (cfg["filter"]["and"].array ?? cfg["filter"]["or"].array ?? []).count
        let filter = toolButton("filter", tr("ios.db.filter"), active: fcount > 0, badge: fcount)
        filter.addAction(UIAction { [weak self] _ in self?.openFilter() }, for: .touchUpInside)
        let scount = cfg["sorts"].arrayValue.count
        let sort = toolButton("sort", tr("ios.db.sort"), active: scount > 0, badge: scount)
        sort.addAction(UIAction { [weak self] _ in self?.openSort() }, for: .touchUpInside)
        let more = toolButton("more", tr("db.properties"))
        more.showsMenuAsPrimaryAction = true
        more.menu = UIMenu(children: [UIDeferredMenuElement.uncached { [weak self] done in done(Menus.build(self?.moreMenu() ?? []).children) }])
        let search = toolButton("search", tr("common.search"), active: !model.search.isEmpty)
        search.addAction(UIAction { [weak self] _ in self?.promptSearch() }, for: .touchUpInside)
        var items: [UIView] = [filter, sort, search, more]
        if canEdit {
            let add = makeButton(tr("common.create"), style: "primary") { [weak self] in self?.newRow() }
            add.configuration?.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 10, bottom: 4, trailing: 10)
            items.append(add)
        }
        for v in items { tools.addArrangedSubview(v) }
    }

    private func moreMenu() -> [MenuItem] {
        let type = model.viewType
        var items: [MenuItem] = []
        if ["table", "board", "list", "gallery"].contains(type) {
            let groupable = model.props.filter { ["select", "status", "multi_select", "person", "checkbox", "date", "text", "relation"].contains($0.type) }
            let cur = model.config["group_by"]["prop"].str
            items.append(.sub(tr("db.groupBy"), "group", [.item(tr("common.none"), nil, checked: cur.isEmpty) { [weak self] in self?.model.updateView(["group_by": .null]) }]
                + groupable.map { p in .item(p.name, p.icon, checked: cur == p.id) { [weak self] in self?.model.updateView(["group_by": ["prop": JSON(p.id)]]) } }))
        }
        if ["calendar", "timeline"].contains(type) {
            let cur = model.config["date_prop"].str
            items.append(.sub(tr("db.dateProp"), "calendar", model.props.filter { ["date", "created_time", "last_edited_time"].contains($0.type) }.map { p in
                .item(p.name, "calendar", checked: cur == p.id) { [weak self] in self?.model.updateView(["date_prop": JSON(p.id)]) }
            }))
        }
        if type == "gallery" {
            let cur = model.config["card_cover"].str
            items.append(.sub(tr("ios.db.card_cover"), "image", [.item(tr("common.none"), nil, checked: cur.isEmpty) { [weak self] in self?.model.updateView(["card_cover": .null]) }]
                + model.props.filter { $0.type == "files" }.map { p in .item(p.name, "paperclip", checked: cur == p.id) { [weak self] in self?.model.updateView(["card_cover": JSON(p.id)]) } }))
        }
        let vis = model.config["visible"].stringArray
        items.append(.sub(tr("db.properties"), "eye", model.props.map { p in
            let on = vis.isEmpty || vis.contains(p.id)
            return .item(p.name, p.icon, checked: on, disabled: p.type == "title") { [weak self] in self?.toggleVisible(p.id) }
        }))
        if canEdit {
            items.append(.item(tr("db.newProperty"), "plus") { [weak self] in self?.editProperty(nil) })
            items.append(.sub(tr("db.editProperty"), "settings", model.props.map { p in .item(p.name, p.icon) { [weak self] in self?.editProperty(p.id) } }))
        }
        return items
    }

    private func toggleVisible(_ pid: String) {
        let all = model.props.map(\.id)
        var cur = model.config["visible"].stringArray
        if cur.isEmpty { cur = all }
        if let i = cur.firstIndex(of: pid) { cur.remove(at: i) } else { cur.append(pid) }
        model.updateView(["visible": JSON(cur)])
    }

    private func promptSearch() {
        guard let host else { return }
        Task {
            guard let q = await Dialog.prompt(host, title: tr("common.search"), text: model.search) else { return }
            model.search = q
            await model.query()
        }
    }

    func editProperty(_ id: String?) {
        host?.presentSheet(PropertyEditorViewController(model: model, propID: id), medium: false)
    }

    private func openFilter() { host?.presentSheet(FilterEditorViewController(model: model)) }
    private func openSort() { host?.presentSheet(SortEditorViewController(model: model)) }

    func newRow() {
        Task {
            guard let r = await model.addRow() else { return }
            if model.viewType != "table" { Router.open(r.id) }
        }
    }

    func editCell(_ row: DbRow, _ p: DbProp, from v: UIView?) {
        guard canEdit else {
            if p.type == "title" { Router.open(row.id) }
            return
        }
        if p.type == "checkbox" {
            Task { await model.setProp(row, p.id, JSON(!row.props[p.id].boolValue)) }
            return
        }
        if p.isComputed { return }
        host?.presentSheet(CellEditorViewController(model: model, row: row, prop: p))
    }

    // MARK: 内容

    private func buildContent() {
        current?.removeFromSuperview()
        guard model.loaded, model.error.isEmpty else { return }
        let v: UIView
        switch model.viewType {
        case "board": v = BoardView(db: self)
        case "calendar": v = CalendarView(db: self)
        case "timeline": v = TimelineView(db: self)
        case "chart": v = DbChartView(db: self)
        case "gallery", "list": v = GalleryView(db: self, list: model.viewType == "list")
        default: v = TableGridView(db: self)
        }
        content.addSubview(v)
        v.pin(to: content)
        current = v
        if !inline {
            content.setContentHuggingPriority(.init(1), for: .vertical)
        }
    }

    var editableCells: Bool { canEdit }
}

// MARK: - 表格

/// 表格视图：表头固定，横向滚动（手机上表格横向滚动），每行可点开行页面，单元格点按编辑。
final class TableGridView: UIView, UICollectionViewDataSource, UICollectionViewDelegate {
    private weak var db: DatabaseView?
    private var collection: UICollectionView!
    private var cols: [DbProp] = []
    private var sections: [(label: String?, color: String, rows: [DbRow])] = []
    private var flat: [Int] = [] // 每个 section 的类型：0 表头 1 分组头 2 行 3 新建行 4 计算行

    init(db: DatabaseView) {
        self.db = db
        super.init(frame: .zero)
        let m = db.model
        cols = m.visibleProps
        if let gs = m.groups { sections = gs.map { ($0.label.isEmpty ? tr("db.noValue") : $0.label, $0.color, $0.rows) } } else { sections = [(nil, "", m.rows)] }
        let widths = m.config["widths"]
        let layout = GridLayout(widths: cols.map { p in CGFloat(widths[p.id].double ?? (p.type == "title" ? 220 : p.type == "checkbox" ? 80 : 160)) })
        layout.provider = self
        collection = UICollectionView(frame: .zero, collectionViewLayout: layout)
        collection.backgroundColor = .clear
        collection.dataSource = self
        collection.delegate = self
        collection.register(GridCell.self, forCellWithReuseIdentifier: "c")
        addSubview(collection)
        collection.pin(to: self)
        build()
    }

    required init?(coder: NSCoder) { fatalError() }

    private(set) var kinds: [(kind: Int, group: Int)] = []

    private func build() {
        kinds = [(0, -1)]
        for (gi, g) in sections.enumerated() {
            if g.label != nil { kinds.append((1, gi)) }
            for _ in g.rows { kinds.append((2, gi)) }
        }
        if db?.editableCells == true { kinds.append((3, -1)) }
        if db?.model.calcs.isObject == true { kinds.append((4, -1)) }
    }

    private func row(at section: Int) -> DbRow? {
        guard kinds[section].kind == 2 else { return nil }
        let gi = kinds[section].group
        let firstIdx = kinds.firstIndex { $0.kind == 2 && $0.group == gi }!
        return sections[gi].rows[section - firstIdx]
    }

    func numberOfSections(in collectionView: UICollectionView) -> Int { kinds.count }

    func collectionView(_ collectionView: UICollectionView, numberOfItemsInSection section: Int) -> Int {
        switch kinds[section].kind {
        case 1, 3: return 1
        default: return cols.count
        }
    }

    func collectionView(_ collectionView: UICollectionView, cellForItemAt indexPath: IndexPath) -> UICollectionViewCell {
        let c = collectionView.dequeueReusableCell(withReuseIdentifier: "c", for: indexPath) as! GridCell
        let font = Theme.shared.ui(14)
        switch kinds[indexPath.section].kind {
        case 0:
            let p = cols[indexPath.item]
            c.set(icon: p.icon, text: NSAttributedString(string: p.name, attributes: [.font: Theme.shared.ui(13), .foregroundColor: C.text2]), header: true)
        case 1:
            let g = sections[kinds[indexPath.section].group]
            c.set(icon: nil, text: NSAttributedString(string: " \(g.label ?? "") ", attributes: [.font: font, .backgroundColor: Theme.shared.blockColor((g.color.isEmpty ? "gray" : g.color) + "_background") ?? C.bgHover]), header: false, plain: true)
        case 3:
            c.set(icon: "plus", text: NSAttributedString(string: tr("db.newRow"), attributes: [.font: font, .foregroundColor: C.text3]), header: false, plain: true)
        case 4:
            let p = cols[indexPath.item]
            c.set(icon: nil, text: NSAttributedString(string: db?.model.calcs[p.id].str ?? "", attributes: [.font: Theme.shared.ui(12), .foregroundColor: C.text3]), header: false, plain: true)
        default:
            guard let r = row(at: indexPath.section) else { return c }
            let p = cols[indexPath.item]
            c.set(icon: p.type == "title" && !r.icon.isEmpty ? nil : nil, text: CellText.attributed(r, p, font: p.type == "title" ? Theme.shared.ui(14, .medium) : font), header: false)
            if p.type == "title" { c.setPageIcon(r.icon) }
        }
        return c
    }

    func collectionView(_ collectionView: UICollectionView, didSelectItemAt indexPath: IndexPath) {
        let k = kinds[indexPath.section].kind
        if k == 3 { db?.newRow(); return }
        if k == 0 {
            let p = cols[indexPath.item]
            guard let host = db?.parentViewController else { return }
            let items: [MenuItem] = [
                .item(tr("db.editProperty"), "settings", disabled: db?.editableCells != true) { [weak self] in self?.db?.editProperty(p.id) },
                .item(tr("db.asc"), "arrow-up") { [weak self] in self?.db?.model.updateView(["sorts": [["prop": JSON(p.id), "dir": "asc"]]]) },
                .item(tr("db.desc"), "arrow-down") { [weak self] in self?.db?.model.updateView(["sorts": [["prop": JSON(p.id), "dir": "desc"]]]) },
            ]
            Task {
                guard let i = await Dialog.choose(host, title: p.name, options: items.map(\.title), source: collectionView.cellForItem(at: indexPath)) else { return }
                items[i].run?()
            }
            return
        }
        guard k == 2, let r = row(at: indexPath.section) else { return }
        let p = cols[indexPath.item]
        if p.type == "title" { Router.open(r.id); return }
        db?.editCell(r, p, from: collectionView.cellForItem(at: indexPath))
    }

    func collectionView(_ collectionView: UICollectionView, contextMenuConfigurationForItemsAt indexPaths: [IndexPath], point: CGPoint) -> UIContextMenuConfiguration? {
        guard let ip = indexPaths.first, kinds[ip.section].kind == 2, let r = row(at: ip.section) else { return nil }
        let p = cols[ip.item]
        return UIContextMenuConfiguration(identifier: nil, previewProvider: nil) { [weak self] _ in
            Menus.build([
                .item(tr("common.open"), "arrow-up-right") { Router.open(r.id) },
                .item(tr("common.edit"), "edit", disabled: p.isComputed) { self?.db?.editCell(r, p, from: nil) },
                .item(tr("page.copyLink"), "link") { PageActions.copyLink(r.id) },
                .group([.item(tr("page.moveToTrash"), "trash", danger: true) {
                    Task { do { try await Session.current?.trashPage(r.id); await self?.db?.model.query() } catch { Toast.error(error) } }
                }]),
            ])
        }
    }
}

/// 表格布局：每行一个 section，列宽可变，表头固定在顶部。
final class GridLayout: UICollectionViewLayout {
    let widths: [CGFloat]
    weak var provider: TableGridView?
    private var attrs: [[UICollectionViewLayoutAttributes]] = []
    private var size = CGSize.zero
    let rowH: CGFloat = 38

    init(widths: [CGFloat]) {
        self.widths = widths
        super.init()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func prepare() {
        guard let cv = collectionView, let p = provider else { return }
        attrs = []
        var y: CGFloat = 0
        let total = widths.reduce(0, +)
        for s in 0..<cv.numberOfSections {
            var list: [UICollectionViewLayoutAttributes] = []
            let kind = p.kinds[s].kind
            var x: CGFloat = 0
            for i in 0..<cv.numberOfItems(inSection: s) {
                let a = UICollectionViewLayoutAttributes(forCellWith: IndexPath(item: i, section: s))
                let w = (kind == 1 || kind == 3) ? max(total, cv.bounds.width) : widths[min(i, widths.count - 1)]
                a.frame = CGRect(x: x, y: y, width: w, height: rowH)
                x += w
                list.append(a)
            }
            attrs.append(list)
            y += rowH
        }
        size = CGSize(width: max(total, cv.bounds.width), height: y)
    }

    override var collectionViewContentSize: CGSize { size }

    override func layoutAttributesForElements(in rect: CGRect) -> [UICollectionViewLayoutAttributes]? {
        guard let cv = collectionView else { return nil }
        var out: [UICollectionViewLayoutAttributes] = []
        for (s, list) in attrs.enumerated() {
            for a in list {
                if s == 0 {
                    // 表头固定在顶部
                    let c = a.copy() as! UICollectionViewLayoutAttributes
                    c.frame.origin.y = max(0, cv.contentOffset.y + cv.adjustedContentInset.top)
                    c.zIndex = 10
                    out.append(c)
                } else if a.frame.intersects(rect) {
                    out.append(a)
                }
            }
        }
        return out
    }

    override func layoutAttributesForItem(at indexPath: IndexPath) -> UICollectionViewLayoutAttributes? {
        attrs[safe: indexPath.section]?[safe: indexPath.item]
    }

    override func shouldInvalidateLayout(forBoundsChange newBounds: CGRect) -> Bool { true }
}

final class GridCell: UICollectionViewCell {
    private let label = UILabel()
    private let icon = UIImageView()
    private let pageIcon = PageIconView()
    private let border = CALayer()

    override init(frame: CGRect) {
        super.init(frame: frame)
        icon.tintColor = C.text3
        icon.setContentHuggingPriority(.required, for: .horizontal)
        pageIcon.size = 16
        pageIcon.setContentHuggingPriority(.required, for: .horizontal)
        label.lineBreakMode = .byTruncatingTail
        let row = hstack([icon, pageIcon, label], spacing: 6)
        contentView.addSubview(row)
        row.pin(to: contentView, insets: UIEdgeInsets(top: 0, left: 8, bottom: 0, right: 8))
        layer.addSublayer(border)
        ThemedLayers.set(border, \.backgroundColor, C.border)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func layoutSubviews() {
        super.layoutSubviews()
        border.frame = CGRect(x: 0, y: bounds.height - 0.5, width: bounds.width, height: 0.5)
    }

    func set(icon name: String?, text: NSAttributedString, header: Bool, plain: Bool = false) {
        icon.isHidden = name == nil
        if let name { icon.image = Icon.image(name, size: 14) }
        pageIcon.isHidden = true
        label.attributedText = text
        contentView.backgroundColor = header ? C.bg : .clear
        contentView.layer.borderWidth = plain ? 0 : 0.25
        ThemedLayers.border(contentView.layer, C.border)
        ThemedLayers.set(border, \.backgroundColor, C.border)
        accessibilityLabel = text.string
    }

    func setPageIcon(_ i: String) {
        guard !i.isEmpty else { return }
        pageIcon.isHidden = false
        pageIcon.set(i)
    }
}

// MARK: - 看板（横滑）

final class BoardView: UIView {
    private weak var db: DatabaseView?

    init(db: DatabaseView) {
        self.db = db
        super.init(frame: .zero)
        let scroll = UIScrollView()
        scroll.showsHorizontalScrollIndicator = true
        scroll.alwaysBounceHorizontal = true
        addSubview(scroll)
        scroll.pin(to: self)
        let cols = UIStackView()
        cols.axis = .horizontal
        cols.spacing = 12
        cols.alignment = .top
        scroll.addSubview(cols)
        cols.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            cols.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: 2),
            cols.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -2),
            cols.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 6),
            cols.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
            cols.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor, constant: -6),
        ])
        let m = db.model
        guard let groups = m.groups, let gp = m.prop(m.config["group_by"]["prop"].str) else {
            let l = UILabel(tr("db.boardNeedsGroup"), font: Theme.shared.ui(13), color: C.text3, lines: 0)
            cols.addArrangedSubview(l)
            return
        }
        let cardProps = m.visibleProps.filter { $0.type != "title" && $0.id != gp.id }
        for g in groups {
            let col = BoardColumn(db: db, key: g.key, label: g.label, color: g.color, rows: g.rows, count: g.count, groupProp: gp, cardProps: cardProps, allGroups: groups.map { ($0.key, $0.label) })
            col.widthAnchor.constraint(equalToConstant: 268).isActive = true
            col.heightAnchor.constraint(equalTo: cols.heightAnchor).isActive = true
            cols.addArrangedSubview(col)
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    /// 把行移到某一组（看板拖动与长按「移到」共用）：改分组属性的值。
    static func value(for key: String, prop: DbProp) -> JSON {
        switch prop.type {
        case "checkbox": return JSON(key == "true")
        case "multi_select", "person", "relation": return key.isEmpty ? [] : [JSON(key)]
        default: return key.isEmpty ? .null : JSON(key)
        }
    }
}

final class BoardColumn: UIView, UITableViewDataSource, UITableViewDelegate, UITableViewDragDelegate, UITableViewDropDelegate {
    private weak var db: DatabaseView?
    private let key: String
    private var rows: [DbRow]
    private let groupProp: DbProp
    private let cardProps: [DbProp]
    private let allGroups: [(String, String)]
    private let table = UITableView(frame: .zero, style: .plain)

    init(db: DatabaseView, key: String, label: String, color: String, rows: [DbRow], count: Int, groupProp: DbProp, cardProps: [DbProp], allGroups: [(String, String)]) {
        self.db = db
        self.key = key
        self.rows = rows
        self.groupProp = groupProp
        self.cardProps = cardProps
        self.allGroups = allGroups
        super.init(frame: .zero)
        let tag = PaddedLabel()
        tag.insets = UIEdgeInsets(top: 2, left: 7, bottom: 2, right: 7)
        tag.text = label.isEmpty ? tr("db.noValue") : label
        tag.font = Theme.shared.ui(13, .medium)
        tag.backgroundColor = Theme.shared.blockColor((color.isEmpty ? "gray" : color) + "_background")
        tag.layer.cornerRadius = 4
        tag.clipsToBounds = true
        let cnt = UILabel("\(count)", font: Theme.shared.ui(12), color: C.text3)
        var header: [UIView] = [tag, cnt, Spacer()]
        if db.editableCells {
            let add = IconButton("plus", size: 16, label: tr("db.newRow")) { [weak self] in
                guard let self, let db = self.db else { return }
                Task { await db.model.addRow(.obj([(groupProp.id, BoardView.value(for: key, prop: groupProp))])) }
            }
            header.append(add)
        }
        table.dataSource = self
        table.delegate = self
        table.dragDelegate = self
        table.dropDelegate = self
        table.dragInteractionEnabled = db.editableCells
        table.separatorStyle = .none
        table.backgroundColor = .clear
        table.register(BoardCard.self, forCellReuseIdentifier: "c")
        let s = vstack([hstack(header, spacing: 6), table], spacing: 6)
        addSubview(s)
        s.pin(to: self)
        backgroundColor = C.bgSoft.withAlphaComponent(0.5)
        layer.cornerRadius = 10
    }

    required init?(coder: NSCoder) { fatalError() }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { rows.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath) as! BoardCard
        c.set(rows[indexPath.row], props: cardProps)
        return c
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        Router.open(rows[indexPath.row].id)
    }

    func tableView(_ tableView: UITableView, contextMenuConfigurationForRowAt indexPath: IndexPath, point: CGPoint) -> UIContextMenuConfiguration? {
        guard let db, db.editableCells else { return nil }
        let r = rows[indexPath.row]
        return UIContextMenuConfiguration(identifier: nil, previewProvider: nil) { [weak self] _ in
            guard let self else { return nil }
            return Menus.build([
                .item(tr("common.open"), "arrow-up-right") { Router.open(r.id) },
                .sub(tr("page.moveTo"), "move", self.allGroups.filter { $0.0 != self.key }.map { g in
                    .item(g.1.isEmpty ? tr("db.noValue") : g.1, "board") {
                        Task { await db.model.setProp(r, self.groupProp.id, BoardView.value(for: g.0, prop: self.groupProp)) }
                    }
                }),
                .group([.item(tr("page.moveToTrash"), "trash", danger: true) {
                    Task { do { try await Session.current?.trashPage(r.id); await db.model.query() } catch { Toast.error(error) } }
                }]),
            ])
        }
    }

    // 拖动：列内排序与跨列移动（改分组值）
    func tableView(_ tableView: UITableView, itemsForBeginning session: UIDragSession, at indexPath: IndexPath) -> [UIDragItem] {
        let item = UIDragItem(itemProvider: NSItemProvider(object: rows[indexPath.row].id as NSString))
        item.localObject = (rows[indexPath.row].raw, key)
        return [item]
    }

    func tableView(_ tableView: UITableView, dropSessionDidUpdate session: UIDropSession, withDestinationIndexPath dest: IndexPath?) -> UITableViewDropProposal {
        UITableViewDropProposal(operation: session.localDragSession == nil ? .cancel : .move, intent: .insertAtDestinationIndexPath)
    }

    func tableView(_ tableView: UITableView, performDropWith coordinator: UITableViewDropCoordinator) {
        guard let db, let (raw, fromKey) = coordinator.session.localDragSession?.items.first?.localObject as? (JSON, String) else { return }
        let row = DbRow(raw: raw)
        let dest = coordinator.destinationIndexPath?.row ?? rows.count
        let others = rows.filter { $0.id != row.id }
        let after = dest <= 0 ? nil : others[safe: min(dest, others.count) - 1]?.id
        let extra: JSON? = fromKey == key ? nil : .obj([(groupProp.id, BoardView.value(for: key, prop: groupProp))])
        Task { await db.model.moveRow(row, afterID: after, extra: extra) }
    }
}

final class BoardCard: UITableViewCell {
    private let title = UILabel()
    private let icon = PageIconView()
    private let props = UILabel()
    private let card = UIView()

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = .clear
        selectionStyle = .none
        card.backgroundColor = C.bgElev
        card.layer.cornerRadius = 8
        card.layer.borderWidth = 1
        ThemedLayers.border(card.layer, C.border)
        icon.size = 15
        icon.setContentHuggingPriority(.required, for: .horizontal)
        title.font = Theme.shared.ui(14, .medium)
        title.numberOfLines = 2
        props.numberOfLines = 0
        let s = vstack([hstack([icon, title], spacing: 6), props], spacing: 6)
        card.addSubview(s)
        s.pin(to: card, insets: UIEdgeInsets(top: 9, left: 10, bottom: 9, right: 10))
        contentView.addSubview(card)
        card.pin(to: contentView, insets: UIEdgeInsets(top: 3, left: 4, bottom: 3, right: 4))
    }

    required init?(coder: NSCoder) { fatalError() }

    func set(_ r: DbRow, props ps: [DbProp]) {
        icon.isHidden = r.icon.isEmpty
        icon.set(r.icon)
        title.text = r.title.isEmpty ? tr("common.untitled") : r.title
        let out = NSMutableAttributedString()
        for p in ps where r.hasValue(p) {
            if out.length > 0 { out.append(NSAttributedString(string: "\n")) }
            out.append(CellText.attributed(r, p, font: Theme.shared.ui(12.5)))
        }
        props.attributedText = out
        props.isHidden = out.length == 0
        ThemedLayers.border(card.layer, C.border)
    }
}

// MARK: - 画廊 / 列表

final class GalleryView: UIView, UICollectionViewDataSource, UICollectionViewDelegate {
    private weak var db: DatabaseView?
    private let list: Bool
    private var collection: UICollectionView!
    private var rows: [DbRow] = []
    private var shown: [DbProp] = []
    private var coverProp: DbProp?

    init(db: DatabaseView, list: Bool) {
        self.db = db
        self.list = list
        super.init(frame: .zero)
        let m = db.model
        rows = m.allRows
        shown = m.visibleProps.filter { $0.type != "title" }
        coverProp = m.prop(m.config["card_cover"].str) ?? m.props.first { $0.type == "files" }
        let layout = UICollectionViewCompositionalLayout { _, env in
            let w = env.container.effectiveContentSize.width
            if list {
                let item = NSCollectionLayoutItem(layoutSize: .init(widthDimension: .fractionalWidth(1), heightDimension: .estimated(52)))
                let g = NSCollectionLayoutGroup.vertical(layoutSize: .init(widthDimension: .fractionalWidth(1), heightDimension: .estimated(52)), subitems: [item])
                return NSCollectionLayoutSection(group: g)
            }
            let colsN = max(1, Int(w / 200))
            let item = NSCollectionLayoutItem(layoutSize: .init(widthDimension: .fractionalWidth(1 / CGFloat(colsN)), heightDimension: .estimated(200)))
            item.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 4, bottom: 4, trailing: 4)
            let g = NSCollectionLayoutGroup.horizontal(layoutSize: .init(widthDimension: .fractionalWidth(1), heightDimension: .estimated(200)), subitems: [item])
            return NSCollectionLayoutSection(group: g)
        }
        collection = UICollectionView(frame: .zero, collectionViewLayout: layout)
        collection.backgroundColor = .clear
        collection.dataSource = self
        collection.delegate = self
        collection.register(GalleryCard.self, forCellWithReuseIdentifier: "c")
        addSubview(collection)
        collection.pin(to: self)
    }

    required init?(coder: NSCoder) { fatalError() }

    func collectionView(_ collectionView: UICollectionView, numberOfItemsInSection section: Int) -> Int { rows.count }

    func collectionView(_ collectionView: UICollectionView, cellForItemAt indexPath: IndexPath) -> UICollectionViewCell {
        let c = collectionView.dequeueReusableCell(withReuseIdentifier: "c", for: indexPath) as! GalleryCard
        let r = rows[indexPath.item]
        let cover = coverProp.flatMap { r.props[$0.id][0]["file_id"].string }
        c.set(r, props: shown, list: list, coverFileID: cover)
        return c
    }

    func collectionView(_ collectionView: UICollectionView, didSelectItemAt indexPath: IndexPath) { Router.open(rows[indexPath.item].id) }
}

final class GalleryCard: UICollectionViewCell {
    private let cover = UIImageView()
    private let icon = PageIconView()
    private let title = UILabel()
    private let props = UILabel()
    private var coverH: NSLayoutConstraint!
    private var loading = ""

    override init(frame: CGRect) {
        super.init(frame: frame)
        contentView.layer.cornerRadius = 8
        contentView.layer.borderWidth = 1
        ThemedLayers.border(contentView.layer, C.border)
        contentView.clipsToBounds = true
        cover.contentMode = .scaleAspectFill
        cover.clipsToBounds = true
        cover.backgroundColor = C.bgSoft
        icon.size = 16
        icon.setContentHuggingPriority(.required, for: .horizontal)
        title.font = Theme.shared.ui(14, .medium)
        props.numberOfLines = 0
        let body = vstack([hstack([icon, title], spacing: 6), props], spacing: 4)
        let s = vstack([cover, body], spacing: 8)
        contentView.addSubview(s)
        s.translatesAutoresizingMaskIntoConstraints = false
        coverH = cover.heightAnchor.constraint(equalToConstant: 110)
        NSLayoutConstraint.activate([
            s.topAnchor.constraint(equalTo: contentView.topAnchor),
            s.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            s.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            s.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
            coverH,
        ])
        body.isLayoutMarginsRelativeArrangement = true
        body.layoutMargins = UIEdgeInsets(top: 0, left: 10, bottom: 0, right: 10)
    }

    required init?(coder: NSCoder) { fatalError() }

    func set(_ r: DbRow, props ps: [DbProp], list: Bool, coverFileID: String?) {
        cover.isHidden = list
        coverH.constant = list ? 0 : 110
        icon.set(r.icon)
        title.text = r.title.isEmpty ? tr("common.untitled") : r.title
        let out = NSMutableAttributedString()
        for p in ps where r.hasValue(p) {
            if out.length > 0 { out.append(NSAttributedString(string: list ? "   " : "\n")) }
            out.append(CellText.attributed(r, p, font: Theme.shared.ui(12.5)))
        }
        props.attributedText = out
        props.isHidden = out.length == 0
        cover.image = nil
        loading = coverFileID ?? ""
        if let fid = coverFileID, !list, let s = Session.current {
            Task { [weak self] in
                let im = await ImageLoader.shared.image(ws: s.wsID, fileID: fid, maxPixel: 400 * UIScreen.main.scale)
                if self?.loading == fid { self?.cover.image = im }
            }
        }
    }
}

// MARK: - 日历

final class CalendarView: UIView {
    private weak var db: DatabaseView?
    private var cursor = Date()
    private let grid = UIStackView()
    private let title = UILabel()

    init(db: DatabaseView) {
        self.db = db
        super.init(frame: .zero)
        title.font = Theme.shared.ui(16, .semibold)
        let prev = IconButton("chevron-left", size: 18, label: tr("db.prev")) { [weak self] in self?.shift(-1) }
        let next = IconButton("chevron-right", size: 18, label: tr("db.next")) { [weak self] in self?.shift(1) }
        let today = makeButton(tr("db.today"), style: "plain") { [weak self] in self?.cursor = Date(); self?.build() }
        grid.axis = .vertical
        grid.distribution = .fillEqually
        grid.spacing = 1
        let scroll = UIScrollView()
        scroll.addSubview(grid)
        grid.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            grid.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
            grid.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
            grid.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
            grid.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
            grid.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor),
            grid.heightAnchor.constraint(greaterThanOrEqualToConstant: 7 * 84),
        ])
        let s = vstack([hstack([title, Spacer(), prev, today, next], spacing: 4), scroll], spacing: 6)
        addSubview(s)
        s.pin(to: self)
        build()
    }

    required init?(coder: NSCoder) { fatalError() }

    private func shift(_ n: Int) {
        cursor = Calendar.current.date(byAdding: .month, value: n, to: cursor) ?? cursor
        build()
    }

    private var dateProp: DbProp? {
        guard let m = db?.model else { return nil }
        return m.prop(m.config["date_prop"].str) ?? m.props.first { $0.type == "date" }
    }

    private func dateKey(_ r: DbRow) -> String {
        guard let p = dateProp else { return "" }
        switch p.type {
        case "created_time": return TimeText.dayKey(Date(timeIntervalSince1970: (r.raw["created_at"].double ?? 0) / 1000))
        case "last_edited_time": return TimeText.dayKey(Date(timeIntervalSince1970: (r.raw["updated_at"].double ?? 0) / 1000))
        default: return String(r.props[p.id]["start"].str.prefix(10))
        }
    }

    private func build() {
        grid.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let cal = Calendar.current
        let f = DateFormatter()
        f.locale = Locale(identifier: L10n.isEnglish ? "en_US" : "zh_CN")
        f.setLocalizedDateFormatFromTemplate("yyyyMMMM")
        title.text = f.string(from: cursor)
        guard let m = db?.model else { return }
        var byDay: [String: [DbRow]] = [:]
        for r in m.allRows { let k = dateKey(r); if !k.isEmpty { byDay[k, default: []].append(r) } }
        let first = cal.date(from: cal.dateComponents([.year, .month], from: cursor))!
        let weekday = (cal.component(.weekday, from: first) + 5) % 7
        let start = cal.date(byAdding: .day, value: -weekday, to: first)!
        let names = L10n.isEnglish ? ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"] : ["一", "二", "三", "四", "五", "六", "日"]
        let head = UIStackView(arrangedSubviews: names.map { n in let l = UILabel(n, font: Theme.shared.ui(12), color: C.text3); l.textAlignment = .center; return l })
        head.distribution = .fillEqually
        grid.addArrangedSubview(head)
        let todayKey = TimeText.dayKey(Date())
        let curMonth = cal.component(.month, from: cursor)
        for w in 0..<6 {
            let row = UIStackView()
            row.distribution = .fillEqually
            row.spacing = 1
            for d in 0..<7 {
                let day = cal.date(byAdding: .day, value: w * 7 + d, to: start)!
                let key = TimeText.dayKey(day)
                let cell = UIStackView()
                cell.axis = .vertical
                cell.spacing = 2
                cell.alignment = .leading
                cell.isLayoutMarginsRelativeArrangement = true
                cell.layoutMargins = UIEdgeInsets(top: 4, left: 4, bottom: 4, right: 4)
                cell.backgroundColor = key == todayKey ? C.accentSoft : C.bgSoft.withAlphaComponent(0.4)
                let n = UILabel("\(cal.component(.day, from: day))", font: Theme.shared.ui(12, key == todayKey ? .bold : .regular),
                                color: cal.component(.month, from: day) == curMonth ? C.text : C.text3)
                cell.addArrangedSubview(n)
                for r in (byDay[key] ?? []).prefix(3) {
                    let b = UIButton(type: .system)
                    b.setTitle(r.title.isEmpty ? tr("common.untitled") : r.title, for: .normal)
                    b.titleLabel?.font = Theme.shared.ui(11)
                    b.titleLabel?.lineBreakMode = .byTruncatingTail
                    b.tintColor = C.text
                    b.backgroundColor = C.bgElev
                    b.layer.cornerRadius = 3
                    let id = r.id
                    b.addAction(UIAction { _ in Router.open(id) }, for: .touchUpInside)
                    cell.addArrangedSubview(b)
                }
                if (byDay[key]?.count ?? 0) > 3 { cell.addArrangedSubview(UILabel("+\(byDay[key]!.count - 3)", font: Theme.shared.ui(11), color: C.text3)) }
                if db?.editableCells == true, dateProp?.type == "date" {
                    let pid = dateProp!.id
                    let tap = TapClosure { [weak self] in Task { await self?.db?.model.addRow(.obj([(pid, ["start": JSON(key)])])) } }
                    let g = UITapGestureRecognizer(target: tap, action: #selector(TapClosure.fire))
                    g.numberOfTapsRequired = 2
                    cell.addGestureRecognizer(g)
                    objc_setAssociatedObject(cell, &TapClosure.key, tap, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
                }
                row.addArrangedSubview(cell)
            }
            grid.addArrangedSubview(row)
        }
        if dateProp == nil { grid.addArrangedSubview(UILabel(tr("db.needDateProp"), font: Theme.shared.ui(13), color: C.text3)) }
    }
}

final class TapClosure: NSObject {
    nonisolated(unsafe) static var key: UInt8 = 0
    let run: () -> Void
    init(_ run: @escaping () -> Void) { self.run = run }
    @objc func fire() { run() }
}

// MARK: - 时间线

final class TimelineView: UIView {
    init(db: DatabaseView) {
        super.init(frame: .zero)
        let m = db.model
        let dp = m.prop(m.config["date_prop"].str) ?? m.props.first { $0.type == "date" }
        let day: Double = 86_400_000
        let fmt = DateFormatter()
        fmt.dateFormat = "yyyy-MM-dd"
        var items: [(DbRow, Double, Double)] = []
        for r in m.allRows {
            guard let dp, let s = fmt.date(from: String(r.props[dp.id]["start"].str.prefix(10)))?.timeIntervalSince1970 else { continue }
            let e = fmt.date(from: String(r.props[dp.id]["end"].str.prefix(10)))?.timeIntervalSince1970 ?? s
            items.append((r, s * 1000, max(s, e) * 1000))
        }
        let now = Date().timeIntervalSince1970 * 1000
        let minT = (items.map(\.1).min() ?? now - 7 * day) - 3 * day
        let maxT = (items.map(\.2).max() ?? now + 21 * day) + 4 * day
        let days = Int((maxT - minT) / day)
        let colW: CGFloat = 32
        let scroll = UIScrollView()
        addSubview(scroll)
        scroll.pin(to: self)
        let canvas = UIView()
        canvas.frame = CGRect(x: 0, y: 0, width: CGFloat(days) * colW, height: CGFloat(items.count) * 34 + 40)
        scroll.addSubview(canvas)
        scroll.contentSize = canvas.frame.size
        let cal = Calendar.current
        for i in 0..<days {
            let d = Date(timeIntervalSince1970: (minT + Double(i) * day) / 1000)
            let n = cal.component(.day, from: d)
            let l = UILabel((n == 1 || i == 0 ? "\(cal.component(.month, from: d))/" : "") + "\(n)", font: Theme.shared.ui(10), color: C.text3)
            l.textAlignment = .center
            l.frame = CGRect(x: CGFloat(i) * colW, y: 0, width: colW, height: 20)
            canvas.addSubview(l)
            if cal.component(.weekday, from: d) == 2 {
                let line = UIView(frame: CGRect(x: CGFloat(i) * colW, y: 20, width: 0.5, height: canvas.frame.height - 20))
                line.backgroundColor = C.border
                canvas.addSubview(line)
            }
        }
        let nowX = CGFloat(((now - minT) / day).rounded(.down)) * colW + colW / 2
        let nowLine = UIView(frame: CGRect(x: nowX, y: 20, width: 2, height: canvas.frame.height - 20))
        nowLine.backgroundColor = C.danger
        canvas.addSubview(nowLine)
        for (i, it) in items.enumerated() {
            let x = CGFloat(((it.1 - minT) / day).rounded()) * colW
            let w = max(colW, CGFloat(((it.2 - it.1) / day).rounded()) * colW + colW)
            let b = UIButton(type: .system)
            b.frame = CGRect(x: x, y: 28 + CGFloat(i) * 34, width: w, height: 26)
            b.setTitle(it.0.title.isEmpty ? tr("common.untitled") : it.0.title, for: .normal)
            b.titleLabel?.font = Theme.shared.ui(12)
            b.titleLabel?.lineBreakMode = .byTruncatingTail
            b.contentHorizontalAlignment = .leading
            b.contentEdgeInsets = UIEdgeInsets(top: 0, left: 8, bottom: 0, right: 4)
            b.tintColor = C.text
            b.backgroundColor = C.accentSoft
            b.layer.cornerRadius = 5
            let id = it.0.id
            b.addAction(UIAction { _ in Router.open(id) }, for: .touchUpInside)
            canvas.addSubview(b)
        }
        if dp == nil {
            let l = UILabel(tr("db.needDateProp"), font: Theme.shared.ui(13), color: C.text3)
            l.frame = CGRect(x: 8, y: 30, width: 300, height: 20)
            canvas.addSubview(l)
        }
        DispatchQueue.main.async { scroll.contentOffset.x = max(0, min(nowX - 120, scroll.contentSize.width - scroll.bounds.width)) }
    }

    required init?(coder: NSCoder) { fatalError() }
}

// MARK: - 图表视图

final class DbChartView: UIView {
    private weak var db: DatabaseView?
    private let scene = SceneView()

    init(db: DatabaseView) {
        self.db = db
        super.init(frame: .zero)
        let m = db.model
        let cfg = m.config["chart"]
        let xs = m.props.filter { ["select", "status", "multi_select", "person", "checkbox", "date", "text", "title", "created_time"].contains($0.type) }
        let ys = m.props.filter { ["number", "formula", "rollup"].contains($0.type) }
        func set(_ k: String, _ v: JSON) {
            var c = cfg.isObject ? cfg : [:]
            c[k] = v
            m.updateView(["chart": c])
        }
        func menuButton(_ title: String, _ items: [MenuItem]) -> UIButton {
            var c = UIButton.Configuration.gray()
            c.title = title
            c.baseForegroundColor = C.text
            c.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 8, bottom: 4, trailing: 8)
            let b = UIButton(configuration: c)
            b.showsMenuAsPrimaryAction = true
            b.menu = Menus.build(items)
            return b
        }
        let type = cfg["type"].string ?? "bar"
        let x = cfg["x"].str, y = cfg["y"].str, agg = cfg["agg"].string ?? "sum"
        var controls: [UIView] = [
            menuButton(tr("db.chartTypes." + type), ["bar", "line", "area", "pie"].map { t in .item(tr("db.chartTypes." + t), "chart", checked: t == type) { set("type", JSON(t)) } }),
            menuButton(tr("db.xAxis") + "：" + (m.prop(x)?.name ?? "—"), xs.map { p in .item(p.name, p.icon, checked: p.id == x) { set("x", JSON(p.id)) } }),
            menuButton(tr("db.yAxis") + "：" + (m.prop(y)?.name ?? tr("db.count")), [.item(tr("db.count"), "number", checked: y.isEmpty) { set("y", "") }]
                + ys.map { p in .item(p.name, p.icon, checked: p.id == y) { set("y", JSON(p.id)) } }),
        ]
        if !y.isEmpty {
            controls.append(menuButton(tr("db.fn." + agg), ["sum", "average", "min", "max", "median"].map { a in .item(tr("db.fn." + a), nil, checked: a == agg) { set("agg", JSON(a)) } }))
        }
        let ctrlScroll = UIScrollView()
        let ctrl = hstack(controls, spacing: 6)
        ctrlScroll.addSubview(ctrl)
        ctrl.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            ctrl.leadingAnchor.constraint(equalTo: ctrlScroll.contentLayoutGuide.leadingAnchor),
            ctrl.trailingAnchor.constraint(equalTo: ctrlScroll.contentLayoutGuide.trailingAnchor),
            ctrl.topAnchor.constraint(equalTo: ctrlScroll.contentLayoutGuide.topAnchor),
            ctrl.bottomAnchor.constraint(equalTo: ctrlScroll.contentLayoutGuide.bottomAnchor),
            ctrlScroll.heightAnchor.constraint(equalTo: ctrl.heightAnchor),
        ])
        let s = vstack([ctrlScroll, scene], spacing: 8)
        addSubview(s)
        s.pin(to: self)
        let yArr: JSON = y.isEmpty ? [] : [["property": JSON(y), "agg": JSON(agg)]]
        let data: JSON = ["type": JSON(type), "source": ["kind": "database", "databaseId": JSON(m.dbID), "viewId": JSON(m.viewID), "x": JSON(x), "y": yArr]]
        chartData = data
        renderChart()
        // 深浅色、强调色变了：按新环境重画（缓存已清）
        Theme.shared.renderEnvChanged.observe(self) { [weak self] in self?.renderChart() }
    }

    private var chartData: JSON = .null

    private func renderChart() {
        let data = chartData
        Task { [weak self] in
            let w = max(300, self?.bounds.width ?? 340)
            guard let sc = try? await SceneCache.shared.scene("render.chart", ["data": data, "ws": JSON(Session.current?.wsID ?? ""),
                                                                              "width": JSON(Double(w)), "height": 320]) else { return }
            self?.scene.scene = sc
        }
    }

    required init?(coder: NSCoder) { fatalError() }
}

// MARK: - 数据库行页面顶部的属性面板（网页版 RowProps.vue）

final class RowPropsView: UIView {
    private let model: DatabaseModel
    private let rowID: String
    private let editable: Bool
    private let stack = vstack([], spacing: 2)

    init(databaseID: String, rowID: String, editable: Bool) {
        model = DatabaseModel(dbID: databaseID, viewID: nil)
        self.rowID = rowID
        self.editable = editable
        super.init(frame: .zero)
        addSubview(stack)
        stack.pin(to: self)
        model.changed.observe(self) { [weak self] in self?.build() }
        Task { await model.load() }
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit { MainActor.assumeIsolated { model.close() } }

    private func build() {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        guard let row = model.allRows.first(where: { $0.id == rowID }) else { return }
        for p in model.props where p.type != "title" {
            let name = UIButton(type: .system)
            name.setImage(Icon.image(p.icon, size: 14), for: .normal)
            name.setTitle(" " + p.name, for: .normal)
            name.titleLabel?.font = Theme.shared.ui(14)
            name.tintColor = C.text2
            name.contentHorizontalAlignment = .leading
            name.widthAnchor.constraint(equalToConstant: 120).isActive = true
            name.addAction(UIAction { [weak self] _ in
                guard let self, self.editable else { return }
                self.parentViewController?.presentSheet(PropertyEditorViewController(model: self.model, propID: p.id), medium: false)
            }, for: .touchUpInside)
            let value = UIButton(type: .system)
            value.contentHorizontalAlignment = .leading
            value.titleLabel?.numberOfLines = 0
            let at = CellText.attributed(row, p, font: Theme.shared.ui(14))
            value.setAttributedTitle(at.length > 0 ? at : NSAttributedString(string: p.isComputed ? "" : tr("db.empty"), attributes: [.foregroundColor: C.text3, .font: Theme.shared.ui(14)]), for: .normal)
            value.addAction(UIAction { [weak self] _ in
                guard let self, self.editable, !p.isComputed, let host = self.parentViewController else { return }
                if p.type == "checkbox" { Task { await self.model.setProp(row, p.id, JSON(!row.props[p.id].boolValue)) }; return }
                host.presentSheet(CellEditorViewController(model: self.model, row: row, prop: p))
            }, for: .touchUpInside)
            stack.addArrangedSubview(hstack([name, value], spacing: 8, align: .center))
        }
        if editable {
            let add = UIButton(type: .system)
            add.contentHorizontalAlignment = .leading
            add.setImage(Icon.image("plus", size: 14), for: .normal)
            add.setTitle(" " + tr("db.newProperty"), for: .normal)
            add.tintColor = C.text3
            add.addAction(UIAction { [weak self] _ in
                guard let self else { return }
                self.parentViewController?.presentSheet(PropertyEditorViewController(model: self.model, propID: nil), medium: false)
            }, for: .touchUpInside)
            stack.addArrangedSubview(add)
        }
    }
}
