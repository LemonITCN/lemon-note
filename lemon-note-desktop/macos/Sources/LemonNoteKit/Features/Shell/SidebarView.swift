import AppKit

/// 侧栏（§14.2、§14.4）：工作区切换器、搜索 / 日记 / 收件箱 / 设置、书签、与我共享、空间与页面树（懒加载、拖动排序与改父级、右键菜单、散落文件）、导入 / 回收站。
final class SidebarView: ColorView, NSOutlineViewDataSource, NSOutlineViewDelegate {
    weak var main: MainWindowController?
    private let switcher = WorkspaceSwitcherButton()
    private var newPageButton: GhostIconButton!
    private var collapseButton: GhostIconButton!
    private var quickRows: [SidebarRow] = []
    private(set) var inboxRow: SidebarRow!
    private(set) var trashRow: SidebarRow!
    private var importRow: SidebarRow!
    private let outline = SidebarOutline()
    private let scroll = NSScrollView()
    private var roots: [SBNode] = []
    private var nodeCache: [String: SBNode] = [:]
    private var collapsedSections = Set<String>(ClientSettings.shared.ui("sidebar_collapsed_sections").stringArray)
    static let pageType = NSPasteboard.PasteboardType("cn.lemonit.lemonnote.page")

    init() {
        super.init(frame: .zero)
        color = Palette.color("bg-soft")
        switcher.onClick = { [weak self] in self?.showSwitcher() }
        addSubview(switcher)
        newPageButton = GhostIconButton("new-page", size: 17, tooltip: tr("nav.newPage")) { [weak self] in Task { await self?.main?.newPage() } }
        addSubview(newPageButton)
        collapseButton = GhostIconButton("chevrons-left", size: 16, tooltip: tr("nav.collapse")) { [weak self] in self?.main?.toggleSidebar() }
        addSubview(collapseButton)
        let search = SidebarRow(icon: "search", title: tr("nav.search")) { [weak self] in self?.main?.run(command: "quick_switcher") }
        let daily = SidebarRow(icon: "calendar", title: tr("mac.daily.today")) { [weak self] in self?.main?.run(command: "daily_today") }
        inboxRow = SidebarRow(icon: "inbox", title: tr("inbox.title")) { [weak self] in self?.main?.run(command: "inbox") }
        let settings = SidebarRow(icon: "settings", title: tr("settings.title")) { PreferencesWindowController.show(page: "appearance") }
        quickRows = [search, daily, inboxRow, settings]
        quickRows.forEach(addSubview)
        importRow = SidebarRow(icon: "upload", title: tr("io.import")) { [weak self] in self?.main?.run(command: "import") }
        trashRow = SidebarRow(icon: "trash", title: tr("nav.trash")) { [weak self] in self?.main?.run(command: "trash") }
        addSubview(importRow)
        addSubview(trashRow)

        let col = NSTableColumn(identifier: .init("c"))
        col.resizingMask = .autoresizingMask
        outline.addTableColumn(col)
        outline.outlineTableColumn = col
        outline.headerView = nil
        outline.backgroundColor = .clear
        outline.indentationPerLevel = Theme.indent
        outline.rowHeight = Theme.rowHeight
        outline.intercellSpacing = NSSize(width: 0, height: 0)
        outline.selectionHighlightStyle = .none
        outline.focusRingType = .none
        outline.dataSource = self
        outline.delegate = self
        outline.registerForDraggedTypes([SidebarView.pageType, .fileURL])
        outline.setDraggingSourceOperationMask([.move, .copy, .link], forLocal: true)
        outline.setDraggingSourceOperationMask([.copy, .link], forLocal: false)
        outline.target = self
        outline.action = #selector(clicked)
        outline.menuProvider = { [weak self] row in self?.contextMenu(row) }
        if #available(macOS 11.0, *) { outline.style = .plain }
        scroll.documentView = outline
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.scrollerStyle = .overlay
        addSubview(scroll)
        ResourceCounter.shared.inc("sidebar")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("sidebar") }

    override func mouseDown(with event: NSEvent) {
        if convert(event.locationInWindow, from: nil).y < 44 { window?.performDrag(with: event) }
    }

    override func layout() {
        super.layout()
        let w = bounds.width
        collapseButton.frame = NSRect(x: w - 36, y: 12, width: 28, height: 28)
        let rh = Theme.rowHeight
        switcher.frame = NSRect(x: 6, y: 44, width: w - 46, height: 34)
        newPageButton.frame = NSRect(x: w - 36, y: 47, width: 28, height: 28)
        var y: CGFloat = 84
        for r in quickRows { r.frame = NSRect(x: 6, y: y, width: w - 12, height: rh); y += rh }
        y += 6
        let bottomH = rh * 2 + 14
        scroll.frame = NSRect(x: 0, y: y, width: w, height: max(0, bounds.height - y - bottomH))
        var by = bounds.height - bottomH + 6
        Palette.color("border").setFill()
        for r in [importRow!, trashRow!] { r.frame = NSRect(x: 6, y: by, width: w - 12, height: rh); by += rh }
        outline.tableColumns.first?.width = scroll.contentSize.width
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        Palette.color("border").setFill()
        NSRect(x: 0, y: bounds.height - Theme.rowHeight * 2 - 14, width: bounds.width, height: 1).fill()
    }

    // MARK: 数据

    func reload() {
        let ws = Workspaces.shared
        switcher.update(ws.active)
        guard let s = ws.session else {
            roots = []
            outline.reloadData()
            return
        }
        s.treeChanged.on(self) { [weak self] in self?.refreshTree() }
        s.sideChanged.on(self) { [weak self] in self?.refreshTree() }
        s.pageChanged.on(self) { [weak self] m in self?.refreshPage(m) }
        ws.changed.on(self) { [weak self] in self?.switcher.update(Workspaces.shared.active); self?.inboxRow.badge = Workspaces.shared.session?.unread ?? 0 }
        refreshTree()
    }

    private func refreshTree() {
        guard let s = Workspaces.shared.session else { return }
        inboxRow.badge = s.unread
        newPageButton.isHidden = !roleAtLeast(s.role(of: s.currentSpace), "editor")
        var r: [SBNode] = []
        if !s.favorites.isEmpty { r.append(section("bookmarks", tr("mac.nav.bookmarks"))) }
        if !s.shared.isEmpty { r.append(section("shared", tr("nav.shared"))) }
        r.append(section("pages", s.spaces.count > 1 ? s.spaceName(s.currentSpace) : tr("nav.pages")))
        roots = r
        let offset = scroll.contentView.bounds.origin
        outline.reloadData()
        for n in roots where !collapsedSections.contains(n.id) { outline.expandItem(n) }
        restoreExpansion(roots)
        scroll.contentView.scroll(to: offset)
        highlightActive()
    }

    private func restoreExpansion(_ nodes: [SBNode]) {
        guard let s = Workspaces.shared.session else { return }
        for n in nodes where n.kind == .page && s.expanded.contains(n.id) && outline.isExpandable(n) {
            outline.expandItem(n)
            restoreExpansion(n.children ?? [])
        }
        for n in nodes where n.kind == .section && outline.isItemExpanded(n) { restoreExpansion(n.children ?? []) }
    }

    private func refreshPage(_ m: PageMeta) {
        if let n = nodeCache["p:" + m.id] { n.meta = m; outline.reloadItem(n) }
    }

    private func section(_ id: String, _ title: String) -> SBNode {
        let n = nodeCache["s:" + id] ?? SBNode(kind: .section, id: id)
        n.title = title
        n.children = nil
        nodeCache["s:" + id] = n
        return n
    }

    private func pageNode(_ m: PageMeta, key: String? = nil) -> SBNode {
        let k = key ?? "p:" + m.id
        let n = nodeCache[k] ?? SBNode(kind: m.isFile ? .file : .page, id: m.id)
        n.meta = m
        n.children = nil
        nodeCache[k] = n
        return n
    }

    private func bookmarkNode(_ f: JSON) -> SBNode {
        let kind = f["kind"].string ?? "page"
        let pid = f["target"]["page_id"].str
        if kind == "page", let m = Workspaces.shared.session?.meta(pid) ?? (f["meta"].isObject ? PageMeta(f["meta"]) : nil) { return pageNode(m, key: "b:" + f["id"].str) }
        let n = nodeCache["bm:" + f["id"].str] ?? SBNode(kind: .bookmark, id: f["id"].str)
        n.bookmark = f
        n.title = f["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? (kind == "graph" ? tr("mac.graph.title") : f["target"]["query"].str)
        nodeCache["bm:" + f["id"].str] = n
        return n
    }

    private func children(of n: SBNode) -> [SBNode] {
        if let c = n.children { return c }
        guard let s = Workspaces.shared.session else { return [] }
        var out: [SBNode] = []
        switch n.kind {
        case .section:
            switch n.id {
            case "bookmarks":
                // 分组在前（可展开），未分组的书签在后
                for g in s.bookmarkGroups {
                    let n = nodeCache["g:" + g["id"].str] ?? SBNode(kind: .group, id: g["id"].str)
                    n.title = g["name"].str
                    n.children = nil
                    nodeCache["g:" + g["id"].str] = n
                    out.append(n)
                }
                for f in s.favorites where f["group_id"].str.isEmpty { out.append(bookmarkNode(f)) }
            case "shared": out = s.shared.map { pageNode($0, key: "sh:" + $0.id) }
            default:
                out = s.children(space: s.currentSpace, parent: "").map { pageNode($0) }
                if out.isEmpty { out = [SBNode(kind: .empty, id: "empty")] }
            }
        case .group:
            out = s.favorites.filter { $0["group_id"].str == n.id }.map { bookmarkNode($0) }
            if out.isEmpty { out = [SBNode(kind: .empty, id: "empty:" + n.id)] }
        case .page:
            out = s.children(space: n.meta?.spaceID ?? s.currentSpace, parent: n.id).map { pageNode($0) }
            if out.isEmpty { out = [SBNode(kind: .empty, id: "empty:" + n.id)] }
        default: break
        }
        n.children = out
        return out
    }

    // MARK: 数据源

    func outlineView(_ o: NSOutlineView, numberOfChildrenOfItem item: Any?) -> Int {
        guard let n = item as? SBNode else { return roots.count }
        return children(of: n).count
    }
    func outlineView(_ o: NSOutlineView, child index: Int, ofItem item: Any?) -> Any {
        guard let n = item as? SBNode else { return roots[index] }
        return children(of: n)[index]
    }
    func outlineView(_ o: NSOutlineView, isItemExpandable item: Any) -> Bool {
        guard let n = item as? SBNode else { return false }
        switch n.kind {
        case .section, .group: return true
        case .page: return !(n.meta?.isDatabase ?? false) || true
        default: return false
        }
    }

    func outlineView(_ o: NSOutlineView, rowViewForItem item: Any) -> NSTableRowView? { SBRowView() }

    func outlineView(_ o: NSOutlineView, viewFor tableColumn: NSTableColumn?, item: Any) -> NSView? {
        guard let n = item as? SBNode else { return nil }
        let cell = (o.makeView(withIdentifier: .init("cell"), owner: nil) as? SBCell) ?? SBCell()
        cell.identifier = .init("cell")
        cell.sidebar = self
        cell.configure(n, expanded: o.isItemExpanded(n), active: n.id == activeID)
        return cell
    }

    func outlineView(_ o: NSOutlineView, heightOfRowByItem item: Any) -> CGFloat {
        (item as? SBNode)?.kind == .section ? 30 : Theme.rowHeight
    }

    func outlineViewItemDidExpand(_ notification: Notification) {
        guard let n = notification.userInfo?["NSObject"] as? SBNode else { return }
        if n.kind == .section { collapsedSections.remove(n.id); saveSections() } else { Workspaces.shared.session?.setExpanded(n.id, true) }
        outline.reloadItem(n, reloadChildren: false)
    }
    func outlineViewItemDidCollapse(_ notification: Notification) {
        guard let n = notification.userInfo?["NSObject"] as? SBNode else { return }
        if n.kind == .section { collapsedSections.insert(n.id); saveSections() } else { Workspaces.shared.session?.setExpanded(n.id, false) }
        outline.reloadItem(n, reloadChildren: false)
    }
    private func saveSections() { ClientSettings.shared.setUI("sidebar_collapsed_sections", JSON(Array(collapsedSections))) }

    func toggle(_ n: SBNode) {
        if outline.isItemExpanded(n) { outline.collapseItem(n) } else { outline.expandItem(n) }
    }

    // MARK: 点击与当前页面

    private var activeID = ""

    func setActive(_ pageID: String) {
        activeID = pageID
        Workspaces.shared.session?.reveal(pageID)
        if let s = Workspaces.shared.session {
            // 展开到当前页面
            var chain: [String] = []
            var p = s.meta(pageID)?.parentID ?? ""
            while !p.isEmpty { chain.insert(p, at: 0); p = s.meta(p)?.parentID ?? "" }
            for id in chain { if let n = nodeCache["p:" + id] { outline.expandItem(n) } }
        }
        highlightActive()
        if let n = nodeCache["p:" + pageID] { let r = outline.row(forItem: n); if r >= 0 { outline.scrollRowToVisible(r) } }
    }

    private func highlightActive() {
        outline.enumerateAvailableRowViews { rv, row in
            if let c = rv.view(atColumn: 0) as? SBCell, let n = c.node { c.setActive(n.id == self.activeID && n.kind == .page) }
        }
    }

    @objc private func clicked() {
        let row = outline.clickedRow
        guard row >= 0, let n = outline.item(atRow: row) as? SBNode else { return }
        open(n, newTab: NSEvent.modifierFlags.contains(.command))
    }

    func open(_ n: SBNode, newTab: Bool) {
        switch n.kind {
        case .section: toggle(n)
        case .page: main?.workbench.openPage(n.id, newTab: newTab)
        case .file: if let m = n.meta { main?.workbench.openFile(m.fileID.isEmpty ? m.id : m.fileID, name: m.title, newTab: newTab) }
        case .group: toggle(n)
        case .bookmark:
            let b = n.bookmark
            switch b["kind"].str {
            case "block": main?.workbench.openPage(b["target"]["page_id"].str, newTab: newTab, block: b["target"]["block_id"].str)
            case "graph": main?.workbench.openGraph()
            case "search": if let m = main { SearchPanel.show(in: m, query: b["target"]["query"].str) }
            default: break
            }
        default: break
        }
    }

    func addChild(_ n: SBNode) {
        guard n.kind == .page || n.kind == .section else { return }
        Task { await main?.newPage(parent: n.kind == .page ? n.id : "") }
    }

    // MARK: 右键菜单

    private func contextMenu(_ row: Int) -> NSMenu? {
        guard row >= 0, let n = outline.item(atRow: row) as? SBNode, let s = Workspaces.shared.session else { return nil }
        if n.kind == .section && n.id == "bookmarks" {
            return NSMenu(items: [menuItem(tr("mac.bookmark.newGroup"), icon: "folder") { [weak self] in
                Task {
                    guard let name = await Dialogs.prompt(tr("mac.bookmark.newGroup"), placeholder: tr("common.name"), in: self?.window), !name.isEmpty else { return }
                    _ = try? await API.post("/api/bookmark-groups", ["name": JSON(name)])
                    await s.loadSide()
                }
            }])
        }
        if n.kind == .section {
            guard n.id == "pages" else { return nil }
            let m = NSMenu(items: [])
            if s.spaces.count > 1 {
                m.heading(tr("nav.spaces"))
                for sp in s.spaces {
                    let id = sp["space"]["id"].str
                    m.addItem(menuItem(sp["space"]["name"].str, icon: sp["space"]["kind"].str == "personal" ? "user" : "users", checked: id == s.currentSpace) { s.setSpace(id) })
                }
                m.addItem(.separator())
            }
            m.addItem(menuItem(tr("nav.newPage"), icon: "page") { [weak self] in Task { await self?.main?.newPage() } })
            m.addItem(menuItem(tr("editor.database"), icon: "database") { [weak self] in Task { await self?.newDatabase(parent: "") } })
            m.addItem(menuItem(tr("nav.newSpace"), icon: "plus") { [weak self] in Task { await self?.newSpace() } })
            return m
        }
        if n.kind == .bookmark || n.kind == .group {
            let id = n.id
            let isGroup = n.kind == .group
            return NSMenu(items: [
                menuItem(tr("common.rename"), icon: "edit") { [weak self] in
                    Task {
                        guard let name = await Dialogs.prompt(tr("common.rename"), value: n.title, in: self?.window), !name.isEmpty else { return }
                        _ = try? await API.patch(isGroup ? "/api/bookmark-groups/\(id)" : "/api/bookmarks/\(id)", isGroup ? ["name": JSON(name)] : ["title": JSON(name)])
                        await s.loadSide()
                    }
                },
                menuItem(tr("common.delete"), icon: "trash", danger: true) { Task { _ = try? await API.del(isGroup ? "/api/bookmark-groups/\(id)" : "/api/bookmarks/\(id)"); await s.loadSide() } },
            ])
        }
        guard let meta = n.meta else { return nil }
        let m = NSMenu(items: [])
        if n.kind == .file {
            let fid = meta.fileID.isEmpty ? meta.id : meta.fileID
            m.addItem(menuItem(tr("mac.file.preview"), icon: "eye") { [weak self] in self?.main?.workbench.openFile(fid, name: meta.title, newTab: false) })
            m.addItem(menuItem(tr("mac.file.openDefault"), icon: "external-link") { Task { if let p = try? await API.download(fid) { NSWorkspace.shared.open(URL(fileURLWithPath: p)) } } })
            m.addItem(menuItem(tr("mac.file.reveal"), icon: "folder") { Task { if let p = try? await API.download(fid) { NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: p)]) } } })
            return m
        }
        let id = n.id
        let canEdit = roleAtLeast(s.role(of: meta.spaceID), "editor")
        m.addItem(menuItem(tr("mac.tab.openNew"), icon: "plus") { [weak self] in self?.main?.workbench.openPage(id, newTab: true) })
        m.addItem(menuItem(tr("mac.tab.openRight"), icon: "columns") { [weak self] in self?.main?.workbench.openPage(id, splitRight: true) })
        m.addItem(.separator())
        let fav = s.isFavorite(id)
        m.addItem(menuItem(fav ? tr("mac.bookmark.remove") : tr("mac.bookmark.add"), icon: fav ? "star-filled" : "star") { Task { try? await s.setFavorite(id, !fav) } })
        if fav, !s.bookmarkGroups.isEmpty, let bm = s.favorites.first(where: { $0["kind"].str == "page" && $0["target"]["page_id"].str == id }) {
            var groups = [menuItem(tr("mac.bookmark.ungrouped")) { Task { _ = try? await API.patch("/api/bookmarks/\(bm["id"].str)", ["group_id": ""]); await s.loadSide() } }]
            for g in s.bookmarkGroups { groups.append(menuItem(g["name"].str, checked: bm["group_id"].str == g["id"].str) { Task { _ = try? await API.patch("/api/bookmarks/\(bm["id"].str)", ["group_id": g["id"]]); await s.loadSide() } }) }
            m.addItem(submenuItem(tr("mac.bookmark.moveToGroup"), icon: "folder", groups))
        }
        m.addItem(menuItem(tr("page.copyLink"), icon: "link") { Clipboard.copy("lemon-note://page/\(id)"); Toast.success(tr("common.copied")) })
        m.addItem(menuItem(tr("editor.addToChat"), icon: "assistant") { [weak self] in
            self?.main?.addToChat(["kind": JSON(meta.isDatabase ? "database" : "page"), "id": JSON(id), "title": JSON(meta.displayTitle), "icon": JSON(meta.icon)])
        })
        if canEdit {
            m.addItem(.separator())
            m.addItem(menuItem(tr("nav.addSubpage"), icon: "new-page") { [weak self] in self?.addChild(n) })
            m.addItem(menuItem(tr("common.rename"), icon: "edit") { [weak self] in self?.rename(n) })
            m.addItem(menuItem(tr("page.duplicate"), icon: "duplicate") { Task { _ = try? await s.duplicate(id) } })
            m.addItem(menuItem(tr("page.moveTo"), icon: "move") { [weak self] in MovePicker.show(page: id, in: self?.main) })
            m.addItem(.separator())
            m.addItem(menuItem(tr("page.moveToTrash"), icon: "trash", danger: true) { [weak self] in Task { await self?.trash(id) } })
        }
        return m
    }

    private func rename(_ n: SBNode) {
        guard let s = Workspaces.shared.session else { return }
        Task {
            if let t = await Dialogs.prompt(tr("common.rename"), value: n.meta?.title ?? "", in: window) {
                do { try await s.rename(n.id, t) } catch { Toast.error(error, in: window) }
            }
        }
    }

    private func trash(_ id: String) async {
        guard let s = Workspaces.shared.session else { return }
        do {
            try await s.trash(id)
            main?.workbench.pageTrashed(id)
        } catch { Toast.error(error, in: window) }
    }

    func newDatabase(parent: String) async {
        guard let s = Workspaces.shared.session else { return }
        do {
            let r = try await s.createDatabase(parent: parent)
            main?.workbench.openPage(r["page"]["id"].str)
        } catch { Toast.error(error, in: window) }
    }

    private func newSpace() async {
        guard let s = Workspaces.shared.session, let name = await Dialogs.prompt(tr("nav.newSpace"), placeholder: tr("common.name"), in: window), !name.isEmpty else { return }
        do {
            let r = try await API.post("/api/spaces", ["name": JSON(name), "icon": ""])
            try await s.loadSpaces()
            s.setSpace(r["space"]["id"].string ?? r["id"].str)
        } catch { Toast.error(error, in: window) }
    }

    // MARK: 拖放（排序、改父级；拖到标签栏 / 分屏 / 正文由 Workbench 与编辑器接收）

    func outlineView(_ o: NSOutlineView, pasteboardWriterForItem item: Any) -> NSPasteboardWriting? {
        guard let n = item as? SBNode, n.kind == .page || n.kind == .file else { return nil }
        let pb = NSPasteboardItem()
        pb.setString(n.kind == .file ? "file:" + (n.meta?.fileID ?? n.id) : n.id, forType: SidebarView.pageType)
        pb.setString(n.meta?.displayTitle ?? "", forType: .string)
        return pb
    }

    func outlineView(_ o: NSOutlineView, validateDrop info: NSDraggingInfo, proposedItem item: Any?, proposedChildIndex index: Int) -> NSDragOperation {
        if info.draggingPasteboard.types?.contains(.fileURL) == true {
            return (item as? SBNode)?.kind == .page || (item as? SBNode)?.id == "pages" ? .copy : []
        }
        guard let dragged = info.draggingPasteboard.string(forType: SidebarView.pageType), !dragged.hasPrefix("file:") else { return [] }
        guard let n = item as? SBNode else { return [] }
        if n.kind == .section && n.id != "pages" { return [] }
        if n.kind != .page && n.kind != .section { return [] }
        if n.id == dragged { return [] }
        // 不能拖进自己的子孙
        if let s = Workspaces.shared.session {
            var p = n.kind == .page ? n.id : ""
            while !p.isEmpty { if p == dragged { return [] }; p = s.meta(p)?.parentID ?? "" }
        }
        return .move
    }

    func outlineView(_ o: NSOutlineView, acceptDrop info: NSDraggingInfo, item: Any?, childIndex index: Int) -> Bool {
        guard let n = item as? SBNode, let s = Workspaces.shared.session else { return false }
        let parent = n.kind == .page ? n.id : ""
        if let urls = info.draggingPasteboard.readObjects(forClasses: [NSURL.self]) as? [URL], !urls.isEmpty {
            // 从访达拖文件进来：导入到这个页面下面
            Task { for u in urls { _ = try? await Core.shared.call("import.start", ["ws": JSON(Workspaces.shared.activeID), "kind": JSON(u.pathExtension.lowercased() == "csv" ? "csv" : "markdown"), "source_path": JSON(u.path), "parent_id": JSON(parent), "space_id": JSON(s.currentSpace)]) } }
            return true
        }
        guard let dragged = info.draggingPasteboard.string(forType: SidebarView.pageType) else { return false }
        let siblings = children(of: n).filter { $0.kind == .page && $0.id != dragged }
        var after = ""
        var first = false
        if index == NSOutlineViewDropOnItemIndex || index < 0 { after = siblings.last?.id ?? "" } else if index == 0 { first = true } else {
            after = siblings[safe: min(index, siblings.count) - 1]?.id ?? ""
        }
        Task {
            do {
                try await s.move(dragged, space: s.meta(dragged)?.spaceID ?? s.currentSpace, parent: parent, after: after, first: first)
                if !parent.isEmpty { s.setExpanded(parent, true) }
            } catch { Toast.error(error, in: self.window) }
        }
        return true
    }

    // MARK: 工作区切换器

    private func showSwitcher() {
        WorkspaceSwitcher.show(below: switcher, main: main)
    }
}

/// 侧栏节点。
final class SBNode: NSObject {
    enum Kind { case section, page, file, empty, group, bookmark }
    let kind: Kind
    let id: String
    var title = ""
    var meta: PageMeta?
    var bookmark: JSON = .null
    var children: [SBNode]?
    init(kind: Kind, id: String) { self.kind = kind; self.id = id }
}

/// 去掉系统的展开三角（自己画）。
final class SidebarOutline: NSOutlineView {
    var menuProvider: ((Int) -> NSMenu?)?
    override func frameOfOutlineCell(atRow row: Int) -> NSRect { .zero }
    override func menu(for event: NSEvent) -> NSMenu? {
        let r = row(at: convert(event.locationInWindow, from: nil))
        return menuProvider?(r)
    }
    override func validateProposedFirstResponder(_ responder: NSResponder, for event: NSEvent?) -> Bool { true }
}

final class SBRowView: NSTableRowView {
    override func drawSelection(in dirtyRect: NSRect) {}
    override func drawBackground(in dirtyRect: NSRect) {}
}

/// 树的一行：展开箭头 / 页面图标（悬停时图标位置换成箭头，同 Notion）、标题、悬停时的「…」与「+」。
final class SBCell: NSTableCellView {
    weak var sidebar: SidebarView?
    private(set) var node: SBNode?
    private var expanded = false
    private var active = false
    private var hovering = false { didSet { needsDisplay = true; moreButton.isHidden = !hovering || !(node?.kind == .page); addButton.isHidden = !hovering || !(node?.kind == .page || node?.id == "pages") } }
    private let moreButton = GhostIconButton("more", size: 14, tooltip: "")
    private let addButton = GhostIconButton("plus", size: 14, tooltip: "")

    override init(frame: NSRect) {
        super.init(frame: frame)
        addSubview(moreButton)
        addSubview(addButton)
        moreButton.isHidden = true
        addButton.isHidden = true
        moreButton.onClick = { [weak self] in
            guard let self, let ov = self.enclosingOutline else { return }
            let r = ov.row(for: self)
            if let m = (ov as? SidebarOutline)?.menuProvider?(r) { m.popUp(positioning: nil, at: NSPoint(x: self.moreButton.frame.minX, y: self.moreButton.frame.maxY), in: self) }
        }
        addButton.onClick = { [weak self] in if let n = self?.node { self?.sidebar?.addChild(n) } }
        ResourceCounter.shared.inc("tree_cell")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("tree_cell") }

    private var enclosingOutline: NSOutlineView? {
        var v = superview
        while let x = v { if let o = x as? NSOutlineView { return o }; v = x.superview }
        return nil
    }

    func configure(_ n: SBNode, expanded: Bool, active: Bool) {
        node = n
        self.expanded = expanded
        self.active = active
        addButton.toolTip = tr("nav.addSubpage")
        moreButton.toolTip = tr("common.more")
        setAccessibilityLabel(n.kind == .section ? n.title : n.meta?.displayTitle)
        needsDisplay = true
        needsLayout = true
    }

    func setActive(_ a: Bool) { if a != active { active = a; needsDisplay = true } }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }

    override func layout() {
        super.layout()
        let h = bounds.height
        addButton.frame = NSRect(x: bounds.width - 30, y: (h - 22) / 2, width: 22, height: 22)
        moreButton.frame = NSRect(x: bounds.width - 54, y: (h - 22) / 2, width: 22, height: 22)
        if node?.kind == .section { addButton.frame.origin.y = (h - 22) / 2 + 2 }
    }

    /// 箭头区域（左侧 22）
    private var chevronRect: NSRect { NSRect(x: 6, y: (bounds.height - 20) / 2, width: 20, height: 20) }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if let n = node, n.kind == .page, chevronRect.insetBy(dx: -2, dy: -2).contains(p), hovering {
            sidebar?.toggle(n)
            return
        }
        super.mouseDown(with: event)
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let n = node, let ctx = NSGraphicsContext.current?.cgContext else { return }
        let h = bounds.height
        if n.kind == .section {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12, .medium), .foregroundColor: Palette.color("text-3")]
            let s = (n.title as NSString).size(withAttributes: a)
            (n.title as NSString).draw(at: NSPoint(x: 10, y: h - s.height - 5), withAttributes: a)
            if hovering {
                Icons.draw(expanded ? "chevron-down" : "chevron-right", in: NSRect(x: 14 + s.width, y: h - s.height / 2 - 11, width: 11, height: 11), color: Palette.color("text-3"), ctx: ctx)
            }
            return
        }
        let r = bounds.insetBy(dx: 2, dy: 1)
        if active { Palette.color("bg-active").setFill(); NSBezierPath(roundedRect: r, xRadius: 5, yRadius: 5).fill() } else if hovering {
            Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r, xRadius: 5, yRadius: 5).fill()
        }
        if n.kind == .group || n.kind == .bookmark {
            let r = bounds.insetBy(dx: 2, dy: 1)
            if hovering { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r, xRadius: 5, yRadius: 5).fill() }
            let icon = n.kind == .group ? (expanded ? "chevron-down" : "folder") : ["block": "link", "graph": "graph", "search": "search"][n.bookmark["kind"].str] ?? "star"
            Icons.draw(icon, in: chevronRect.insetBy(dx: 2, dy: 2), color: Palette.color("text-2"), ctx: ctx)
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font, .foregroundColor: Palette.color("text-2"), .paragraphStyle: truncating]
            (n.title as NSString).draw(in: NSRect(x: 32, y: (h - 18) / 2, width: bounds.width - 40, height: 18), withAttributes: a)
            return
        }
        if n.kind == .empty {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            (tr("mac.nav.noPages") as NSString).draw(at: NSPoint(x: 30, y: (h - 17) / 2), withAttributes: a)
            return
        }
        let m = n.meta
        if hovering && n.kind == .page {
            Icons.draw(expanded ? "chevron-down" : "chevron-right", in: chevronRect.insetBy(dx: 3, dy: 3), color: Palette.color("text-2"), ctx: ctx)
        } else {
            PageIconView.drawIcon(m?.icon.isEmpty == false ? m!.icon : (m?.isDatabase == true ? "database" : (n.kind == .file ? Icons.fileIcon(m?.title ?? "") : "page")),
                                  in: chevronRect.insetBy(dx: 1, dy: 1), color: Palette.color("text-2"), ctx: ctx)
        }
        let title = m?.displayTitle ?? ""
        let trailing: CGFloat = hovering ? 58 : 6
        let a: [NSAttributedString.Key: Any] = [.font: Theme.font, .foregroundColor: active ? Palette.color("text") : Palette.color("text-2"), .paragraphStyle: truncating]
        let s = (title as NSString).size(withAttributes: a)
        (title as NSString).draw(in: NSRect(x: 32, y: (h - s.height) / 2, width: max(0, bounds.width - 32 - trailing), height: s.height), withAttributes: a)
    }
}

/// 侧栏顶部的工作区按钮：头像（首字）+ 名字 + 同步状态 + 下拉箭头。
final class WorkspaceSwitcherButton: HoverButton {
    private var name = ""
    private var kind = "vault"
    private var sync = ""
    private var pending = 0

    func update(_ w: WorkspaceInfo?) {
        name = w?.displayName ?? tr("mac.ws.none")
        kind = w?.kind ?? "vault"
        sync = w?.syncState ?? ""
        pending = w?.pending ?? 0
        toolTip = sync == "offline" ? tr("mac.sync.offline", ["n": String(pending)]) : nil
        needsDisplay = true
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        let h = bounds.height
        let av = NSRect(x: 6, y: (h - 22) / 2, width: 22, height: 22)
        Palette.color("accent").setFill()
        NSBezierPath(roundedRect: av, xRadius: 5, yRadius: 5).fill()
        let initial = String(name.prefix(1)).uppercased()
        let ia: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 12, weight: .semibold), .foregroundColor: NSColor.white]
        let isz = (initial as NSString).size(withAttributes: ia)
        (initial as NSString).draw(at: NSPoint(x: av.midX - isz.width / 2, y: av.midY - isz.height / 2), withAttributes: ia)
        let a: [NSAttributedString.Key: Any] = [.font: Theme.font(14, .semibold), .foregroundColor: Palette.color("text"), .paragraphStyle: truncating]
        let s = (name as NSString).size(withAttributes: a)
        let maxW = bounds.width - 36 - 40
        let tw = min(s.width, maxW)
        (name as NSString).draw(in: NSRect(x: 36, y: (h - s.height) / 2, width: tw, height: s.height), withAttributes: a)
        var x = 36 + tw + 6
        // 同步状态点（§8.3）：同步中转圈、离线灰色云朵带斜线、出错红点；已同步不显示
        switch sync {
        case "syncing":
            Icons.draw("refresh", in: NSRect(x: x, y: (h - 13) / 2, width: 13, height: 13), color: Palette.color("text-3"), ctx: ctx); x += 17
        case "offline":
            Icons.draw("cloud", in: NSRect(x: x, y: (h - 14) / 2, width: 14, height: 14), color: Palette.color("text-3"), ctx: ctx)
            ctx.setStrokeColor(Palette.color("text-3").cgColor); ctx.setLineWidth(1.4)
            ctx.move(to: CGPoint(x: x + 1, y: (h - 14) / 2 + 1)); ctx.addLine(to: CGPoint(x: x + 13, y: (h + 14) / 2 - 1)); ctx.strokePath()
            x += 18
        case "error":
            Palette.color("danger").setFill(); NSBezierPath(ovalIn: NSRect(x: x, y: h / 2 - 3.5, width: 7, height: 7)).fill(); x += 11
        default: break
        }
        Icons.draw("chevron-down", in: NSRect(x: x, y: (h - 12) / 2, width: 12, height: 12), color: Palette.color("text-3"), ctx: ctx)
    }
}
