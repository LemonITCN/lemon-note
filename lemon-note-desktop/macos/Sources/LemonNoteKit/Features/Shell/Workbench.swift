import AppKit

/// 标签里显示的内容视图（页面、图谱、文件预览、欢迎页）。不可见的标签只留轻量状态，视图全部释放（§13.8、§14.8）。
protocol TabContent: NSView {
    var tab: TabItem { get }
    /// 保存滚动位置与选区到标签状态
    func saveState()
    /// 释放：取消订阅、定时器、提交未保存的改动
    func teardown()
    func focusContent()
}

/// 一个标签的轻量状态（可持久化）。
final class TabItem {
    let id: String
    var kind: String          // page | graph | file | welcome
    var target: String        // 页面 id / 附件 id
    var title: String
    var icon: String
    var pinned = false
    var state: JSON = [:]     // {scroll, sel}
    var back: [JSON] = []
    var forward: [JSON] = []
    var focusTitle = false

    init(kind: String, target: String, title: String = "", icon: String = "") {
        id = ULID.make()
        self.kind = kind
        self.target = target
        self.title = title
        self.icon = icon
    }

    var json: JSON { ["kind": JSON(kind), "target": JSON(target), "title": JSON(title), "icon": JSON(icon), "pinned": JSON(pinned), "state": state] }

    static func from(_ j: JSON) -> TabItem {
        let t = TabItem(kind: j["kind"].string ?? "page", target: j["target"].str, title: j["title"].str, icon: j["icon"].str)
        t.pinned = j["pinned"].boolValue
        t.state = j["state"]
        return t
    }

    var location: JSON { ["kind": JSON(kind), "target": JSON(target), "title": JSON(title), "icon": JSON(icon)] }
}

/// 主区：标签组的分屏树（任意嵌套），记住每个工作区的布局（客户端设置 layouts）。
final class Workbench {
    weak var main: MainWindowController?
    let view = WorkbenchView()
    private(set) var root: LayoutNode
    private(set) weak var activeGroup: TabGroupView?
    private var closedTabs: [JSON] = []
    private var ws = ""

    init() {
        let g = TabGroupView()
        root = .group(g)
        view.workbench = self
        g.workbench = self
        activeGroup = g
        view.rebuild()
    }

    var groups: [TabGroupView] { root.groups }
    var activePage: PageViewController? { activeGroup?.content as? PageViewController }

    func setActive(_ g: TabGroupView) {
        guard activeGroup !== g else { return }
        activeGroup = g
        groups.forEach { $0.needsDisplay = true; $0.tabBar.needsDisplay = true }
        tabChanged()
    }

    /// 当前标签变了：侧栏高亮、右侧面板跟随、最近页面。
    func tabChanged() {
        guard let t = activeGroup?.activeTab else { return }
        if t.kind == "page" {
            main?.sidebar.setActive(t.target)
            main?.rightPanel.follow(page: t.target)
            Recent.note(t)
        } else {
            main?.rightPanel.follow(page: "")
        }
        main?.window?.title = t.title.isEmpty ? "Lemon Note" : t.title
    }

    // MARK: 打开

    func openPage(_ id: String, newTab: Bool = false, splitRight: Bool = false, focusTitle: Bool = false, block: String? = nil) {
        guard !id.isEmpty else { return }
        let meta = Workspaces.shared.session?.meta(id)
        let item = TabItem(kind: "page", target: id, title: meta?.displayTitle ?? "", icon: meta?.icon ?? "")
        item.focusTitle = focusTitle
        if let block { item.state = ["block": JSON(block)] }
        open(item, newTab: newTab, splitRight: splitRight)
    }

    func openFile(_ fileID: String, name: String, newTab: Bool = false) {
        open(TabItem(kind: "file", target: fileID, title: name, icon: Icons.fileIcon(name)), newTab: newTab, splitRight: false)
    }

    func openGraph() {
        if let (g, i) = find({ $0.kind == "graph" }) { setActive(g); g.select(i); return }
        open(TabItem(kind: "graph", target: "", title: tr("mac.graph.title"), icon: "graph"), newTab: true, splitRight: false)
    }

    func newTab() {
        open(TabItem(kind: "welcome", target: "", title: tr("mac.tab.new"), icon: "page-empty"), newTab: true, splitRight: false)
    }

    func showWelcome() {
        for g in groups { g.removeAll() }
        open(TabItem(kind: "welcome", target: "", title: tr("mac.tab.new"), icon: "page-empty"), newTab: false, splitRight: false)
    }

    private func find(_ f: (TabItem) -> Bool) -> (TabGroupView, Int)? {
        for g in groups { if let i = g.tabs.firstIndex(where: f) { return (g, i) } }
        return nil
    }

    func open(_ item: TabItem, newTab: Bool, splitRight: Bool) {
        if splitRight {
            let g = split(.horizontal, clone: false)
            g.add(item, select: true)
            return
        }
        guard let g = activeGroup ?? groups.first else { return }
        if newTab || g.tabs.isEmpty || g.activeTab?.pinned == true { g.add(item, select: true) } else { g.navigate(to: item) }
    }

    // MARK: 关闭

    func closeActiveTab() {
        guard let g = activeGroup, let t = g.activeTab else { return }
        close(t, in: g)
    }

    func close(_ t: TabItem, in g: TabGroupView) {
        closedTabs.append(t.json)
        if closedTabs.count > 30 { closedTabs.removeFirst() }
        g.remove(t)
        if g.tabs.isEmpty && groups.count > 1 { removeGroup(g) } else if g.tabs.isEmpty { newTab() }
        saveLayout()
    }

    func reopenClosed() {
        guard let j = closedTabs.popLast() else { return }
        activeGroup?.add(TabItem.from(j), select: true)
    }

    func pageTrashed(_ id: String) {
        for g in groups { for t in g.tabs where t.kind == "page" && t.target == id { g.remove(t) } ; if g.tabs.isEmpty { g.add(TabItem(kind: "welcome", target: "", title: tr("mac.tab.new"), icon: "page-empty"), select: true) } }
    }

    // MARK: 分屏

    enum Dir { case horizontal, vertical }

    @discardableResult
    func split(_ dir: Dir, clone: Bool = true, from: TabGroupView? = nil, before: Bool = false) -> TabGroupView {
        let src = from ?? activeGroup ?? groups.first!
        let g = TabGroupView()
        g.workbench = self
        if clone, let t = src.activeTab {
            let c = TabItem(kind: t.kind, target: t.target, title: t.title, icon: t.icon)
            g.add(c, select: true)
        }
        root = root.inserting(g, next: src, dir: dir, before: before)
        view.rebuild()
        setActive(g)
        saveLayout()
        return g
    }

    func removeGroup(_ g: TabGroupView) {
        g.removeAll()
        root = root.removing(g) ?? .group(TabGroupView())
        if case .group(let x) = root { x.workbench = self }
        view.rebuild()
        if activeGroup === g || activeGroup == nil { activeGroup = groups.first }
        tabChanged()
    }

    /// 标签或侧栏页面拖到某个组的边缘：分屏；拖到中间：在该组打开。
    func drop(_ payload: String, on g: TabGroupView, zone: DropZone) {
        var item: TabItem
        var sourceGroup: TabGroupView?
        if payload.hasPrefix("tab:") {
            let tid = String(payload.dropFirst(4))
            guard let (sg, i) = find({ $0.id == tid }) else { return }
            item = sg.tabs[i]
            sourceGroup = sg
            if zone == .center && sg === g { return }
            sg.remove(item)
        } else if payload.hasPrefix("file:") {
            let fid = String(payload.dropFirst(5))
            item = TabItem(kind: "file", target: fid, title: fid, icon: "file")
        } else {
            let m = Workspaces.shared.session?.meta(payload)
            item = TabItem(kind: "page", target: payload, title: m?.displayTitle ?? "", icon: m?.icon ?? "")
        }
        switch zone {
        case .center: g.add(item, select: true); setActive(g)
        case .left, .right, .top, .bottom:
            let ng = split(zone == .left || zone == .right ? .horizontal : .vertical, clone: false, from: g, before: zone == .left || zone == .top)
            ng.add(item, select: true)
        }
        if let sg = sourceGroup, sg.tabs.isEmpty, groups.count > 1 { removeGroup(sg) }
        saveLayout()
    }

    // MARK: 布局持久化

    func saveLayout() {
        guard !ws.isEmpty else { return }
        groups.forEach { $0.content?.saveState() }
        ClientSettings.shared.setEntry("layouts", ws, root.json(active: activeGroup))
    }

    func restore(for ws: String) {
        // 切换工作区：先释放旧工作区的全部视图
        if !self.ws.isEmpty && self.ws != ws { saveLayout() }
        for g in groups { g.removeAll() }
        self.ws = ws
        closedTabs.removeAll()
        let j = ClientSettings.shared.raw["layouts"][ws]
        if j.isObject, let r = LayoutNode.from(j, workbench: self) {
            root = r
        } else {
            let g = TabGroupView()
            g.workbench = self
            root = .group(g)
        }
        view.rebuild()
        activeGroup = groups.first { $0.wasActive } ?? groups.first
        for g in groups { g.showActive() }
        if groups.allSatisfy({ $0.tabs.isEmpty }) {
            // 新工作区：打开第一个页面或欢迎页
            if let s = Workspaces.shared.session, let first = s.children(space: s.currentSpace, parent: "").first(where: { !$0.isFile }) { openPage(first.id) } else { newTab() }
        }
        tabChanged()
    }

    func flushAll() { groups.forEach { ($0.content as? PageViewController)?.flush() } }
}

enum DropZone { case center, left, right, top, bottom }

/// 分屏树。
indirect enum LayoutNode {
    case group(TabGroupView)
    case split(Workbench.Dir, [LayoutNode], [CGFloat])

    var groups: [TabGroupView] {
        switch self {
        case .group(let g): return [g]
        case .split(_, let kids, _): return kids.flatMap { $0.groups }
        }
    }

    func inserting(_ g: TabGroupView, next to: TabGroupView, dir: Workbench.Dir, before: Bool) -> LayoutNode {
        switch self {
        case .group(let x):
            guard x === to else { return self }
            return .split(dir, before ? [.group(g), self] : [self, .group(g)], [0.5, 0.5])
        case .split(let d, var kids, var ratios):
            if d == dir, let i = kids.firstIndex(where: { if case .group(let x) = $0 { return x === to }; return false }) {
                let r = ratios[i] / 2
                ratios[i] = r
                kids.insert(.group(g), at: before ? i : i + 1)
                ratios.insert(r, at: before ? i : i + 1)
                return .split(d, kids, ratios)
            }
            return .split(d, kids.map { $0.inserting(g, next: to, dir: dir, before: before) }, ratios)
        }
    }

    func removing(_ g: TabGroupView) -> LayoutNode? {
        switch self {
        case .group(let x): return x === g ? nil : self
        case .split(let d, let kids, let ratios):
            var nk: [LayoutNode] = [], nr: [CGFloat] = []
            for (k, r) in zip(kids, ratios) { if let n = k.removing(g) { nk.append(n); nr.append(r) } }
            if nk.isEmpty { return nil }
            if nk.count == 1 { return nk[0] }
            let sum = nr.reduce(0, +)
            return .split(d, nk, nr.map { $0 / max(sum, 0.0001) })
        }
    }

    func json(active: TabGroupView?) -> JSON {
        switch self {
        case .group(let g):
            return ["type": "group", "tabs": .array(g.tabs.map { $0.json }), "active": JSON(g.activeIndex), "focused": JSON(g === active)]
        case .split(let d, let kids, let ratios):
            return ["type": "split", "dir": JSON(d == .horizontal ? "h" : "v"), "children": .array(kids.map { $0.json(active: active) }), "ratios": JSON(ratios.map { JSON(Double($0)) })]
        }
    }

    static func from(_ j: JSON, workbench: Workbench) -> LayoutNode? {
        if j["type"].str == "split" {
            let kids = j["children"].arrayValue.compactMap { from($0, workbench: workbench) }
            guard !kids.isEmpty else { return nil }
            if kids.count == 1 { return kids[0] }
            var ratios = j["ratios"].arrayValue.map { CGFloat($0.double ?? 0.5) }
            if ratios.count != kids.count { ratios = kids.map { _ in 1 / CGFloat(kids.count) } }
            return .split(j["dir"].str == "v" ? .vertical : .horizontal, kids, ratios)
        }
        let g = TabGroupView()
        g.workbench = workbench
        let tabs = j["tabs"].arrayValue.map(TabItem.from)
        g.load(tabs, active: j["active"].intValue)
        g.wasActive = j["focused"].boolValue
        return .group(g)
    }

    mutating func setRatios(_ path: [Int], _ r: [CGFloat]) {
        guard case .split(let d, var kids, let old) = self else { return }
        if path.isEmpty { self = .split(d, kids, r.count == old.count ? r : old); return }
        kids[path[0]].setRatios(Array(path.dropFirst()), r)
        self = .split(d, kids, old)
    }
}

/// 主区根视图：按分屏树摆放各标签组，组之间是可拖的分隔线。
final class WorkbenchView: FlippedView {
    weak var workbench: Workbench?
    private var dividers: [(DragDivider, [Int], Int)] = []

    func rebuild() {
        subviews.forEach { $0.removeFromSuperview() }
        dividers.removeAll()
        guard let wb = workbench else { return }
        for g in wb.groups { addSubview(g) }
        needsLayout = true
    }

    override func layout() {
        super.layout()
        guard let wb = workbench else { return }
        dividers.forEach { $0.0.removeFromSuperview() }
        dividers.removeAll()
        place(wb.root, in: bounds, path: [])
    }

    private func place(_ n: LayoutNode, in r: NSRect, path: [Int]) {
        switch n {
        case .group(let g): g.frame = r
        case .split(let d, let kids, let ratios):
            var off: CGFloat = 0
            let total = d == .horizontal ? r.width : r.height
            for (i, k) in kids.enumerated() {
                let size = (total * ratios[i]).rounded()
                let rr = d == .horizontal ? NSRect(x: r.minX + off, y: r.minY, width: i == kids.count - 1 ? total - off : size, height: r.height)
                    : NSRect(x: r.minX, y: r.minY + off, width: r.width, height: i == kids.count - 1 ? total - off : size)
                place(k, in: rr, path: path + [i])
                off += size
                if i < kids.count - 1 {
                    let dv = DragDivider()
                    dv.vertical = d == .horizontal
                    dv.frame = d == .horizontal ? NSRect(x: r.minX + off - 3, y: r.minY, width: 6, height: r.height) : NSRect(x: r.minX, y: r.minY + off - 3, width: r.width, height: 6)
                    let idx = i
                    dv.onDrag = { [weak self] delta in
                        guard let self, let wb = self.workbench else { return }
                        var rs = ratios
                        let dd = delta / max(total, 1)
                        rs[idx] = max(0.12, rs[idx] + dd)
                        rs[idx + 1] = max(0.12, rs[idx + 1] - dd)
                        var root = wb.root
                        root.setRatios(path, rs)
                        wb.setRoot(root)
                    }
                    dv.onEnd = { [weak self] in self?.workbench?.saveLayout() }
                    addSubview(dv)
                    dividers.append((dv, path, i))
                }
            }
        }
    }

    override func draw(_ dirtyRect: NSRect) { Palette.color("bg").setFill(); dirtyRect.fill() }
}

extension Workbench {
    func setRoot(_ r: LayoutNode) { root = r; view.needsLayout = true }
}

/// 最近打开的页面（快速切换排前、Dock 菜单）。
enum Recent {
    static func note(_ t: TabItem) {
        let ws = Workspaces.shared.activeID
        guard !ws.isEmpty, !t.target.isEmpty else { return }
        var list = items().filter { $0["id"].str != t.target }
        list.insert(["id": JSON(t.target), "title": JSON(t.title), "icon": JSON(t.icon)], at: 0)
        ClientSettings.shared.setUI("recent_\(ws)", .array(Array(list.prefix(30))))
    }

    static func items() -> [JSON] { ClientSettings.shared.ui("recent_\(Workspaces.shared.activeID)").arrayValue }
    static func ids() -> [String] { items().map { $0["id"].str } }
}
