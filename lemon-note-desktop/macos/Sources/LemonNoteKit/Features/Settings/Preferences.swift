import AppKit

/// 设置的一页（docs/desktop.md §14.2）：分组 client（本机客户端）/ workspace（当前所选工作区）/ admin（服务器管理，只在服务器管理员时出现）。
struct PrefsPageInfo {
    let id: String
    let group: String
    let icon: String
    let label: String
    /// 在所选工作区下是否显示
    var visible: (WorkspaceInfo?, PrefsContext) -> Bool = { _, _ in true }
    let make: () -> PrefsPage
}

/// 设置窗口当前作用的工作区：本机仓库还是服务器、当前用户与角色（服务器工作区取 /api/me）。
struct PrefsContext {
    var ws = ""
    var user: JSON = .null
    var isVault: Bool { Workspaces.shared.items.first { $0.id == ws }?.isVault ?? false }
    var isServer: Bool { Workspaces.shared.items.first { $0.id == ws }.map { !$0.isVault } ?? false }
    var isAdmin: Bool { user["role"].str == "admin" }
    var loggedIn: Bool { !user.isNull && !user["id"].str.isEmpty }
}

enum PrefsRegistry {
    static let groups = ["client", "workspace", "admin"]
    static var pages: [PrefsPageInfo] {
        let server: (WorkspaceInfo?, PrefsContext) -> Bool = { w, c in w.map { !$0.isVault } ?? false && c.loggedIn }
        let vault: (WorkspaceInfo?, PrefsContext) -> Bool = { w, _ in w?.isVault ?? false }
        let any: (WorkspaceInfo?, PrefsContext) -> Bool = { w, c in w != nil && (w!.isVault || c.loggedIn) }
        let admin: (WorkspaceInfo?, PrefsContext) -> Bool = { w, c in w.map { !$0.isVault } ?? false && c.isAdmin }
        return [
            PrefsPageInfo(id: "appearance", group: "client", icon: "palette", label: "settings.appearance") { AppearancePrefsPage() },
            PrefsPageInfo(id: "editor", group: "client", icon: "edit", label: "mac.prefs.editor") { EditorPrefsPage() },
            PrefsPageInfo(id: "shortcuts", group: "client", icon: "command", label: "mac.prefs.shortcuts") { ShortcutsPrefsPage() },
            PrefsPageInfo(id: "general", group: "client", icon: "settings", label: "mac.prefs.general") { GeneralPrefsPage() },
            PrefsPageInfo(id: "about", group: "client", icon: "info", label: "mac.prefs.about") { AboutPrefsPage() },
            PrefsPageInfo(id: "account", group: "workspace", icon: "user", label: "settings.account", visible: server) { AccountPrefsPage() },
            PrefsPageInfo(id: "security", group: "workspace", icon: "shield", label: "settings.security", visible: server) { SecurityPrefsPage() },
            PrefsPageInfo(id: "tokens", group: "workspace", icon: "key", label: "settings.tokens", visible: server) { TokensPrefsPage() },
            PrefsPageInfo(id: "files", group: "workspace", icon: "folder", label: "desktop.vault.settings", visible: vault) { FilesPrefsPage() },
            PrefsPageInfo(id: "notes", group: "workspace", icon: "daily", label: "notes.title", visible: any) { NotesPrefsPage() },
            PrefsPageInfo(id: "agent", group: "workspace", icon: "assistant", label: "mac.prefs.agent", visible: any) { AgentPrefsPage() },
            PrefsPageInfo(id: "spaces", group: "workspace", icon: "users", label: "settings.spaces", visible: server) { SpacesPrefsPage() },
            PrefsPageInfo(id: "sync", group: "workspace", icon: "refresh", label: "mac.prefs.sync", visible: { w, _ in w != nil }) { SyncPrefsPage() },
            PrefsPageInfo(id: "mcp", group: "workspace", icon: "plug", label: "desktop.mcp.title", visible: vault) { MCPPrefsPage() },
            PrefsPageInfo(id: "users", group: "admin", icon: "users", label: "settings.users", visible: admin) { AdminUsersPage() },
            PrefsPageInfo(id: "system", group: "admin", icon: "settings", label: "settings.system", visible: admin) { AdminSystemPage() },
            PrefsPageInfo(id: "ai", group: "admin", icon: "sparkle", label: "settings.ai", visible: admin) { AdminAIPage() },
            PrefsPageInfo(id: "backup", group: "admin", icon: "cloud-up", label: "settings.backup", visible: admin) { AdminBackupPage() },
            PrefsPageInfo(id: "audit", group: "admin", icon: "history", label: "settings.audit", visible: admin) { AdminAuditPage() },
            PrefsPageInfo(id: "status", group: "admin", icon: "server", label: "settings.status", visible: admin) { AdminStatusPage() },
        ]
    }

    static func groupTitle(_ g: String, ws: WorkspaceInfo?) -> String {
        switch g {
        case "client": return tr("mac.prefs.groupClient")
        case "workspace": return ws?.name ?? tr("mac.prefs.groupWorkspace")
        default: return tr("settings.admin")
        }
    }
}

/// 设置窗口（§14.2）：独立原生窗口，左侧分类（顶部选工作区），右侧内容；样式同 Notion 设置弹窗。
final class PreferencesWindowController: NSWindowController, NSWindowDelegate, NSOutlineViewDataSource, NSOutlineViewDelegate {
    static var shared: PreferencesWindowController?
    private(set) var page = "appearance"
    private(set) var ctx = PrefsContext()
    private let split = NSSplitViewController()
    private let outline = NSOutlineView()
    private let wsPopup = NSPopUpButton()
    private var nodes: [Node] = []
    private(set) var current: PrefsPage?

    final class Node: NSObject {
        let group: String
        let info: PrefsPageInfo?
        var children: [Node] = []
        init(group: String, info: PrefsPageInfo?) { self.group = group; self.info = info }
    }

    static func show(page: String, ws: String? = nil) {
        let c = shared ?? PreferencesWindowController()
        shared = c
        let target = ws ?? Workspaces.shared.activeID
        Task {
            await c.setWorkspace(target)
            c.select(page)
            if NSApp.activationPolicy() != .prohibited { c.showWindow(nil); c.window?.makeKeyAndOrderFront(nil) }
        }
    }

    init(offscreen: Bool = false) {
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 940, height: 660), styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                         backing: .buffered, defer: offscreen)
        w.isReleasedWhenClosed = false
        w.minSize = NSSize(width: 780, height: 500)
        w.titlebarAppearsTransparent = true
        w.title = tr("settings.title")
        super.init(window: w)
        w.delegate = self
        let side = NSViewController()
        wsPopup.controlSize = .small
        wsPopup.font = Theme.smallFont
        wsPopup.target = self
        wsPopup.action = #selector(wsChanged)
        let col = NSTableColumn(identifier: .init("page"))
        outline.addTableColumn(col)
        outline.outlineTableColumn = col
        outline.headerView = nil
        outline.style = .sourceList
        outline.floatsGroupRows = false
        outline.rowSizeStyle = .medium
        outline.dataSource = self
        outline.delegate = self
        let scroll = NSScrollView()
        scroll.documentView = outline
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        let pickers = vstack([wsPopup], spacing: 6)
        pickers.edgeInsets = NSEdgeInsets(top: 40, left: 12, bottom: 4, right: 12)
        wsPopup.translatesAutoresizingMaskIntoConstraints = false
        wsPopup.widthAnchor.constraint(equalTo: pickers.widthAnchor, constant: -24).isActive = true
        let sv = vstack([pickers, scroll], spacing: 4)
        for x in sv.arrangedSubviews { x.translatesAutoresizingMaskIntoConstraints = false; x.widthAnchor.constraint(equalTo: sv.widthAnchor).isActive = true }
        scroll.setContentHuggingPriority(.init(1), for: .vertical)
        side.view = sv
        let sideItem = NSSplitViewItem(sidebarWithViewController: side)
        sideItem.minimumThickness = 210
        sideItem.maximumThickness = 280
        sideItem.canCollapse = false
        split.addSplitViewItem(sideItem)
        let placeholder = NSViewController()
        placeholder.view = NSView()
        split.addSplitViewItem(NSSplitViewItem(viewController: placeholder))
        w.contentViewController = split
        w.setContentSize(NSSize(width: 940, height: 660))
        split.splitView.setPosition(224, ofDividerAt: 0)
        w.center()
        Workspaces.shared.changed.on(self) { [weak self] in self?.fillWorkspaces() }
        ResourceCounter.shared.inc("prefs_window")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("prefs_window") }

    func windowWillClose(_ notification: Notification) {
        current?.teardown()
        Workspaces.shared.changed.off(self)
        if Self.shared === self { Self.shared = nil }
    }

    /// 选工作区：服务器工作区先取当前用户（决定显示哪些页）。
    func setWorkspace(_ id: String) async {
        ctx.ws = id
        ctx.user = .null
        if let w = Workspaces.shared.items.first(where: { $0.id == id }) {
            if w.isVault {
                ctx.user = ["id": "local", "role": "admin"]
            } else if !w.needsLogin {
                if id == Workspaces.shared.activeID, let u = Workspaces.shared.session?.user, !u.isNull { ctx.user = u } else {
                    ctx.user = (try? await API.call("GET", "/api/me", ws: id))?["user"] ?? .null
                }
            }
        }
        fillWorkspaces()
        rebuildNav()
    }

    private func fillWorkspaces() {
        wsPopup.removeAllItems()
        for w in Workspaces.shared.items {
            wsPopup.addItem(withTitle: w.name)
            wsPopup.lastItem?.representedObject = w.id
            wsPopup.lastItem?.image = Icons.image(w.isVault ? "folder" : "server", size: 13)
        }
        if let i = wsPopup.itemArray.firstIndex(where: { ($0.representedObject as? String) == ctx.ws }) { wsPopup.selectItem(at: i) }
        wsPopup.isHidden = Workspaces.shared.items.isEmpty
    }

    private func rebuildNav() {
        let w = Workspaces.shared.items.first { $0.id == ctx.ws }
        let all = PrefsRegistry.pages
        nodes = PrefsRegistry.groups.compactMap { g in
            let pages = all.filter { $0.group == g && $0.visible(w, ctx) }
            guard !pages.isEmpty else { return nil }
            let n = Node(group: g, info: nil)
            n.children = pages.map { Node(group: g, info: $0) }
            return n
        }
        outline.reloadData()
        for n in nodes { outline.expandItem(n) }
        syncSelection()
    }

    /// 当前能看到的页（自测逐页出图用）
    func pageIDs() -> [String] { nodes.flatMap { $0.children.compactMap { $0.info?.id } } }

    func select(_ id: String) {
        let all = pageIDs()
        page = all.contains(id) ? id : (all.first ?? "appearance")
        guard let info = PrefsRegistry.pages.first(where: { $0.id == page }) else { return }
        current?.teardown()
        let vc = info.make()
        vc.ctx = ctx
        vc.pageTitle = tr(info.label)
        current = vc
        let item = NSSplitViewItem(viewController: vc)
        split.removeSplitViewItem(split.splitViewItems[1])
        split.addSplitViewItem(item)
        window?.title = tr(info.label)
        syncSelection()
    }

    private func syncSelection() {
        for r in 0..<outline.numberOfRows {
            if let n = outline.item(atRow: r) as? Node, n.info?.id == page {
                outline.selectRowIndexes([r], byExtendingSelection: false)
                return
            }
        }
    }

    @objc private func wsChanged() {
        let id = (wsPopup.selectedItem?.representedObject as? String) ?? ""
        Task {
            await setWorkspace(id)
            select(page)
        }
    }

    // MARK: 侧栏

    func outlineView(_ outlineView: NSOutlineView, numberOfChildrenOfItem item: Any?) -> Int { (item as? Node)?.children.count ?? nodes.count }
    func outlineView(_ outlineView: NSOutlineView, child index: Int, ofItem item: Any?) -> Any { (item as? Node)?.children[index] ?? nodes[index] }
    func outlineView(_ outlineView: NSOutlineView, isItemExpandable item: Any) -> Bool { (item as? Node)?.info == nil }
    func outlineView(_ outlineView: NSOutlineView, isGroupItem item: Any) -> Bool { (item as? Node)?.info == nil }
    func outlineView(_ outlineView: NSOutlineView, shouldSelectItem item: Any) -> Bool { (item as? Node)?.info != nil }
    func outlineView(_ outlineView: NSOutlineView, shouldShowOutlineCellForItem item: Any) -> Bool { false }

    func outlineView(_ outlineView: NSOutlineView, viewFor tableColumn: NSTableColumn?, item: Any) -> NSView? {
        guard let n = item as? Node else { return nil }
        let cell = NSTableCellView()
        let w = Workspaces.shared.items.first { $0.id == ctx.ws }
        let t = NSTextField.label(n.info.map { tr($0.label) } ?? PrefsRegistry.groupTitle(n.group, ws: w), font: n.info == nil ? Theme.font(11, .semibold) : Theme.font)
        t.textColor = n.info == nil ? .secondaryLabelColor : .labelColor
        t.lineBreakMode = .byTruncatingTail
        cell.textField = t
        var views: [NSView] = []
        if let info = n.info {
            let iv = NSImageView(image: Icons.image(info.icon, size: 15, color: Palette.color("text-2")))
            cell.imageView = iv
            views.append(iv)
        }
        views.append(t)
        let h = hstack(views, spacing: 8)
        cell.addSubview(h)
        h.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([h.leadingAnchor.constraint(equalTo: cell.leadingAnchor, constant: 2), h.trailingAnchor.constraint(lessThanOrEqualTo: cell.trailingAnchor),
                                     h.centerYAnchor.constraint(equalTo: cell.centerYAnchor)])
        return cell
    }

    func outlineViewSelectionDidChange(_ notification: Notification) {
        guard let n = outline.item(atRow: outline.selectedRow) as? Node, let id = n.info?.id, id != page else { return }
        select(id)
    }
}

// MARK: - 页的公共部分

class PrefsPage: NSViewController {
    let stack = NSStackView()
    var ctx = PrefsContext()
    var ws: String { ctx.ws }
    var pageTitle = ""
    /// 页面关掉时要停的定时任务（备份进度轮询等）
    var tasks: [Task<Void, Never>] = []
    static let contentWidth: CGFloat = 600

    override func loadView() {
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 14
        stack.edgeInsets = NSEdgeInsets(top: 44, left: 32, bottom: 28, right: 32)
        let scroll = NSScrollView()
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        let doc = FlippedView()
        doc.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([stack.topAnchor.constraint(equalTo: doc.topAnchor), stack.leadingAnchor.constraint(equalTo: doc.leadingAnchor),
                                     stack.trailingAnchor.constraint(equalTo: doc.trailingAnchor), stack.bottomAnchor.constraint(equalTo: doc.bottomAnchor)])
        doc.translatesAutoresizingMaskIntoConstraints = false
        scroll.documentView = doc
        doc.widthAnchor.constraint(equalTo: scroll.contentView.widthAnchor).isActive = true
        let root = NSView(frame: NSRect(x: 0, y: 0, width: 716, height: 660))
        root.pin(scroll)
        view = root
        add(NSTextField.label(pageTitle, font: Theme.font(20, .semibold)))
        build()
    }

    func build() {}

    /// 清空重画（数据变了）
    func rebuild() {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        add(NSTextField.label(pageTitle, font: Theme.font(20, .semibold)))
        build()
    }

    func teardown() { tasks.forEach { $0.cancel() }; tasks.removeAll() }

    /// 异步加载后重画（页面已关掉就不画）
    func load(_ fn: @escaping () async -> Void) {
        tasks.append(Task { [weak self] in
            await fn()
            guard !Task.isCancelled else { return }
            self?.rebuild()
        })
    }

    // MARK: 版面

    /// 小节：标题（可带说明 i 气泡）+ 下面一条分隔线
    func section(_ title: String, tip: String? = nil) {
        // 页内第一个小节与页名相同时不重复标题，只留分隔
        if title == pageTitle, stack.arrangedSubviews.count == 1, tip == nil { return }
        var v: [NSView] = [NSTextField.label(title, font: Theme.font(13.5, .semibold))]
        if let tip, !tip.isEmpty { v.append(InfoButton(tip)) }
        let h = hstack(v, spacing: 4)
        let box = vstack([h, hline()], spacing: 6)
        box.setCustomSpacing(8, after: h)
        if let l = box.arrangedSubviews.last { l.translatesAutoresizingMaskIntoConstraints = false; l.widthAnchor.constraint(equalToConstant: Self.contentWidth).isActive = true }
        stack.addArrangedSubview(box)
        stack.setCustomSpacing(10, after: box)
        if stack.arrangedSubviews.count > 2 { stack.setCustomSpacing(26, after: stack.arrangedSubviews[stack.arrangedSubviews.count - 2]) }
    }

    func add(_ v: NSView) { stack.addArrangedSubview(v) }

    /// 说明文字（小字、次要色）
    func note(_ s: String, color: NSColor = .secondaryLabelColor) {
        add(NSTextField.wrapping(s, font: Theme.smallFont, color: color, width: Self.contentWidth))
    }

    /// 设置行：左边名称（可带 i 气泡），右边控件，同网页版 Row.vue
    func row(_ label: String, tip: String? = nil, _ control: NSView) {
        var l: [NSView] = [NSTextField.label(label, font: Theme.font)]
        if let tip, !tip.isEmpty { l.append(InfoButton(tip)) }
        let left = hstack(l, spacing: 4)
        let r = NSStackView(views: [left, spacer(), control])
        r.orientation = .horizontal
        r.alignment = .centerY
        r.spacing = 12
        r.translatesAutoresizingMaskIntoConstraints = false
        r.widthAnchor.constraint(equalToConstant: Self.contentWidth).isActive = true
        r.heightAnchor.constraint(greaterThanOrEqualToConstant: 28).isActive = true
        add(r)
    }

    /// 两列表单（标签在上、输入框在下，同网页版 grid）
    func fields(_ items: [(String, NSView)]) {
        let cols = items.map { vstack([NSTextField.label($0.0, font: Theme.font(12.5, .medium), color: Palette.color("text-2")), $0.1], spacing: 5) }
        var rows: [[NSView]] = []
        var i = 0
        while i < cols.count { rows.append(i + 1 < cols.count ? [cols[i], cols[i + 1]] : [cols[i], NSView()]); i += 2 }
        let g = NSGridView(views: rows)
        g.rowSpacing = 12
        g.columnSpacing = 16
        for c in 0..<2 { g.column(at: c).width = (Self.contentWidth - 16) / 2 }
        for c in cols { if let f = c.arrangedSubviews.last { f.translatesAutoresizingMaskIntoConstraints = false; f.widthAnchor.constraint(equalToConstant: (Self.contentWidth - 16) / 2).isActive = true } }
        add(g)
    }

    func buttons(_ bs: [NSView]) { add(hstack(bs, spacing: 8)) }

    /// 列表的一行：主文字 + 次要文字 + 右侧按钮
    func listRow(icon: String? = nil, _ title: NSView, _ sub: String, _ trailing: [NSView]) {
        var v: [NSView] = []
        if let icon { v.append(NSImageView(image: Icons.image(icon, size: 17, color: Palette.color("text-3")))) }
        let info = vstack([title, NSTextField.label(sub, font: Theme.smallFont, color: Palette.color("text-3"))], spacing: 2)
        v.append(info)
        v.append(spacer())
        v.append(contentsOf: trailing)
        let r = NSStackView(views: v)
        r.orientation = .horizontal
        r.alignment = .centerY
        r.spacing = 10
        r.translatesAutoresizingMaskIntoConstraints = false
        r.widthAnchor.constraint(equalToConstant: Self.contentWidth).isActive = true
        add(r)
    }

    func titleWithBadges(_ title: String, _ badges: [String], dim: Bool = false) -> NSView {
        var v: [NSView] = [NSTextField.label(title, font: Theme.font, color: dim ? Palette.color("text-3") : .labelColor)]
        for b in badges where !b.isEmpty { v.append(Badge(b)) }
        return hstack(v, spacing: 6)
    }

    // MARK: 控件

    func popup(_ items: [(String, String)], selected: String, enabled: Bool = true, _ fn: @escaping (String) -> Void) -> NSPopUpButton {
        let p = NSPopUpButton()
        p.font = Theme.font
        for (v, l) in items { p.addItem(withTitle: l); p.lastItem?.representedObject = v }
        if let i = items.firstIndex(where: { $0.0 == selected }) { p.selectItem(at: i) }
        let t = ClosureTarget { fn((p.selectedItem?.representedObject as? String) ?? "") }
        objc_setAssociatedObject(p, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
        p.target = t
        p.action = #selector(ClosureTarget.fire(_:))
        p.isEnabled = enabled
        return p
    }

    func toggle(_ on: Bool, enabled: Bool = true, _ fn: @escaping (Bool) -> Void) -> NSSwitch {
        let s = NSSwitch()
        s.controlSize = .small
        s.state = on ? .on : .off
        let t = ClosureTarget { fn(s.state == .on) }
        objc_setAssociatedObject(s, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
        s.target = t
        s.action = #selector(ClosureTarget.fire(_:))
        s.isEnabled = enabled
        return s
    }

    func check(_ title: String, _ on: Bool, _ fn: @escaping (Bool) -> Void) -> NSButton {
        let b = NSButton(checkboxWithTitle: title, target: nil, action: nil)
        b.font = Theme.font
        b.state = on ? .on : .off
        let t = ClosureTarget { fn(b.state == .on) }
        objc_setAssociatedObject(b, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
        b.target = t
        b.action = #selector(ClosureTarget.fire(_:))
        return b
    }

    func field(_ value: String, width: CGFloat = 260, secure: Bool = false, placeholder: String = "", mono: Bool = false, _ fn: @escaping (String) -> Void) -> NSTextField {
        let f = NSTextField.input(value, placeholder: placeholder, secure: secure, width: width)
        if mono { f.font = Theme.mono(12.5) }
        let w = FieldWatcher(field: f, fn: fn)
        objc_setAssociatedObject(f, &FieldWatcher.key, w, .OBJC_ASSOCIATION_RETAIN)
        return f
    }

    func number(_ value: Int, width: CGFloat = 90, _ fn: @escaping (Int) -> Void) -> NSTextField {
        let f = field(String(value), width: width) { fn(Int($0) ?? 0) }
        f.alignment = .right
        return f
    }

    /// 多行文本框（智能体指令等）
    func textArea(_ value: String, height: CGFloat = 160, placeholder: String = "", _ fn: @escaping (String) -> Void) -> NSScrollView {
        let sv = NSTextView.scrollableTextView()
        sv.borderType = .bezelBorder
        let tv = sv.documentView as! NSTextView
        tv.string = value
        tv.font = Theme.font
        tv.isRichText = false
        tv.textContainerInset = NSSize(width: 6, height: 6)
        tv.isAutomaticQuoteSubstitutionEnabled = false
        let d = TextAreaDelegate(fn)
        objc_setAssociatedObject(tv, &FieldWatcher.key, d, .OBJC_ASSOCIATION_RETAIN)
        tv.delegate = d
        if !placeholder.isEmpty { tv.setValue(NSAttributedString(string: placeholder, attributes: [.foregroundColor: NSColor.placeholderTextColor, .font: Theme.font]), forKey: "placeholderAttributedString") }
        sv.translatesAutoresizingMaskIntoConstraints = false
        sv.widthAnchor.constraint(equalToConstant: Self.contentWidth).isActive = true
        sv.heightAnchor.constraint(equalToConstant: height).isActive = true
        return sv
    }

    /// 可复制的等宽文本（MCP 地址、令牌、命令）
    func copyable(_ s: String, width: CGFloat = PrefsPage.contentWidth) -> NSView {
        let box = ColorView(color: Palette.color("bg-soft"))
        box.cornerRadius = 6
        box.borderColor = Palette.color("border")
        let l = NSTextField.label(s, font: Theme.mono(12))
        l.isSelectable = true
        l.lineBreakMode = .byCharWrapping
        l.maximumNumberOfLines = 0
        l.preferredMaxLayoutWidth = width - 60
        let copy = GhostIconButton("copy", size: 14, tooltip: tr("common.copy")) { [weak self] in
            Clipboard.copy(s)
            Toast.success(tr("common.copied"), in: self?.view.window)
        }
        box.pin(hstack([l, spacer(), copy], spacing: 8), insets: NSEdgeInsets(top: 7, left: 10, bottom: 7, right: 6))
        box.translatesAutoresizingMaskIntoConstraints = false
        box.widthAnchor.constraint(equalToConstant: width).isActive = true
        return box
    }

    func small(_ title: String, primary: Bool = false, _ fn: @escaping () -> Void) -> Button {
        let b = Button(title: title, primary: false, handler: fn)
        b.controlSize = .small
        b.font = Theme.font(12)
        if primary { b.bezelColor = Palette.color("accent"); b.contentTintColor = .white }
        return b
    }

    func primary(_ title: String, _ fn: @escaping () -> Void) -> Button {
        let b = Button(title: title, primary: false, handler: fn)
        b.bezelColor = Palette.color("accent")
        return b
    }

    // MARK: 接口（作用于所选工作区）

    func get(_ path: String, _ q: [String: String] = [:]) async throws -> JSON { try await API.call("GET", path, query: q, ws: ws) }
    @discardableResult func post(_ path: String, _ b: JSON = [:]) async throws -> JSON { try await API.call("POST", path, body: b, ws: ws) }
    @discardableResult func put(_ path: String, _ b: JSON = [:]) async throws -> JSON { try await API.call("PUT", path, body: b, ws: ws) }
    @discardableResult func patch(_ path: String, _ b: JSON = [:]) async throws -> JSON { try await API.call("PATCH", path, body: b, ws: ws) }
    @discardableResult func del(_ path: String) async throws -> JSON { try await API.call("DELETE", path, ws: ws) }

    /// 执行并提示（成功提示可选）
    func run(_ ok: String? = nil, _ fn: @escaping () async throws -> Void) {
        Task { [weak self] in
            do {
                try await fn()
                if let ok { Toast.success(ok, in: self?.view.window) }
            } catch { Toast.error(error, in: self?.view.window) }
        }
    }

    var spaces: [JSON] { ws == Workspaces.shared.activeID ? (Workspaces.shared.session?.spaces ?? []) : [] }
}

final class TextAreaDelegate: NSObject, NSTextViewDelegate {
    let fn: (String) -> Void
    init(_ fn: @escaping (String) -> Void) { self.fn = fn }
    func textDidChange(_ n: Notification) { if let t = n.object as? NSTextView { fn(t.string) } }
}

/// 二维码（核心 qr.encode / totp 给的 {size, bits} 位图，§4.4），四周留 4 格白边。
final class QRView: NSView {
    private var size = 0
    private var bits: [UInt8] = []
    init(_ q: JSON, side: CGFloat = 180) {
        size = q["size"].intValue
        bits = [UInt8](Data(base64Encoded: q["bits"].str) ?? Data())
        super.init(frame: NSRect(x: 0, y: 0, width: side, height: side))
        translatesAutoresizingMaskIntoConstraints = false
        widthAnchor.constraint(equalToConstant: side).isActive = true
        heightAnchor.constraint(equalToConstant: side).isActive = true
    }
    required init?(coder: NSCoder) { fatalError() }
    override var isFlipped: Bool { true }
    override func draw(_ dirtyRect: NSRect) {
        NSColor.white.setFill()
        NSBezierPath(roundedRect: bounds, xRadius: 6, yRadius: 6).fill()
        guard size > 0 else { return }
        let cell = bounds.width / CGFloat(size + 8)
        NSColor.black.setFill()
        for y in 0..<size { for x in 0..<size {
            let i = y * size + x
            guard i / 8 < bits.count, bits[i / 8] & (0x80 >> UInt8(i % 8)) != 0 else { continue }
            NSRect(x: CGFloat(x + 4) * cell, y: CGFloat(y + 4) * cell, width: cell + 0.3, height: cell + 0.3).fill()
        } }
    }
}

// MARK: - 外观（§14.7）

final class AppearancePrefsPage: PrefsPage {
    override func build() {
        let st = ClientSettings.shared
        section(tr("settings.appearance"))
        row(tr("settings.theme"), popup([("system", tr("settings.themeSystem")), ("light", tr("settings.themeLight")), ("dark", tr("settings.themeDark"))], selected: st.theme) { v in
            st.update(["theme": JSON(v)])
            Theme.applyAppearance(v)
        })
        // 强调色：同网页版 7 个色点
        let accents = ["blue", "green", "purple", "orange", "pink", "lemon", "graphite"]
        let dots = accents.map { a -> NSView in
            let b = AccentDot(name: a, selected: st.accent == a) { [weak self] in
                st.update(section: "appearance", key: "accent", JSON(a))
                Palette.setAccent(a)
                Theme.refreshAll(relayout: false)
                self?.rebuild()
            }
            return b
        }
        row(tr("settings.accent"), hstack(dots, spacing: 8))
        row(tr("settings.density"), popup([("compact", tr("settings.densityCompact")), ("comfortable", tr("settings.densityDefault")), ("spacious", tr("settings.densityComfortable"))], selected: st.density) { v in
            st.update(section: "appearance", key: "density", JSON(v))
            Theme.refreshAll(relayout: true)
        })
        section(tr("mac.prefs.content"))
        row(tr("settings.font"), popup([("default", tr("page.fontDefault")), ("serif", tr("page.fontSerif")), ("mono", tr("page.fontMono"))], selected: st.contentFont) { v in
            st.update(section: "appearance", key: "font", JSON(v))
            Theme.refreshAll(relayout: true)
        })
        let sizes = [14, 15, 16, 17, 18, 20].map { (String($0), "\($0)") }
        row(tr("mac.prefs.fontSize"), tip: tr("mac.prefs.fontSizeTip"), popup(sizes, selected: String(Int(st.contentFontSize))) { v in
            st.update(section: "appearance", key: "font_size", JSON(Double(v) ?? 16))
            Theme.refreshAll(relayout: true)
        })
        row(tr("mac.prefs.reduceMotion"), tip: tr("mac.prefs.reduceMotionTip"), toggle(st.reduceMotion) { st.update(section: "appearance", key: "reduce_motion", JSON($0)) })
        row(tr("settings.language"), tip: tr("mac.prefs.langTip"), popup([("", tr("mac.prefs.langSystem")), ("zh-CN", "中文"), ("en", "English")], selected: st.lang) { [weak self] v in
            st.update(["lang": JSON(v)])
            Task {
                await LemonNoteApp.delegate?.reloadStrings()
                NSApp.mainMenu = MainMenu.build()
                self?.rebuild()
            }
        })
    }
}

/// 强调色色点
final class AccentDot: NSView {
    let name: String
    let selected: Bool
    let onClick: () -> Void
    init(name: String, selected: Bool, onClick: @escaping () -> Void) {
        self.name = name
        self.selected = selected
        self.onClick = onClick
        super.init(frame: NSRect(x: 0, y: 0, width: 26, height: 26))
        translatesAutoresizingMaskIntoConstraints = false
        widthAnchor.constraint(equalToConstant: 26).isActive = true
        heightAnchor.constraint(equalToConstant: 26).isActive = true
        toolTip = name
    }
    required init?(coder: NSCoder) { fatalError() }
    override func draw(_ dirtyRect: NSRect) {
        let c = NSColor(css: Palette.accents[name]?[0] ?? "#2f6fde") ?? .controlAccentColor
        if selected {
            Palette.color("text-2").setStroke()
            let p = NSBezierPath(ovalIn: bounds.insetBy(dx: 1, dy: 1))
            p.lineWidth = 2
            p.stroke()
        }
        c.setFill()
        NSBezierPath(ovalIn: bounds.insetBy(dx: 5, dy: 5)).fill()
    }
    override func mouseDown(with event: NSEvent) { onClick() }
}

// MARK: - 编辑器（§14.7）

final class EditorPrefsPage: PrefsPage {
    override func build() {
        let st = ClientSettings.shared
        func sw(_ key: String, _ v: Bool) -> NSSwitch { toggle(v) { st.update(section: "editor", key: key, JSON($0)); Theme.refreshAll(relayout: key == "show_block_handles" || key == "default_full_width") } }
        section(tr("mac.prefs.editor"))
        row(tr("mac.prefs.spellcheck"), sw("spellcheck", st.spellcheck))
        row(tr("mac.prefs.autoPair"), tip: tr("mac.prefs.autoPairTip"), sw("auto_pair", st.autoPair))
        row(tr("mac.prefs.smartLists"), tip: tr("mac.prefs.smartListsTip"), sw("smart_lists", st.smartLists))
        row(tr("mac.prefs.tabIndent"), tip: tr("mac.prefs.tabIndentTip"), sw("tab_indent", st.tabIndent))
        row(tr("mac.prefs.showHandles"), tip: tr("mac.prefs.showHandlesTip"), sw("show_block_handles", st.showHandles))
        row(tr("mac.prefs.defaultFullWidth"), sw("default_full_width", st.defaultFullWidth))
    }
}

// MARK: - 通用：启动、关闭窗口（§14.6、§14.7）

final class GeneralPrefsPage: PrefsPage {
    override func build() {
        let st = ClientSettings.shared
        section(tr("mac.prefs.startup"))
        row(tr("mac.prefs.startupOpen"), popup([("last_tabs", tr("mac.prefs.startupLast")), ("daily", tr("mac.prefs.startupDaily")), ("page", tr("mac.prefs.startupPage"))], selected: st.startupOpen) { [weak self] v in
            st.update(["startup_open": JSON(v)])
            self?.rebuild()
        })
        if st.startupOpen == "page" {
            let cur = st.startupPage
            let title = cur.isEmpty ? tr("mac.prefs.pickPage") : (Workspaces.shared.session?.pages[String(cur.split(separator: ":").last ?? "")]?.displayTitle ?? cur)
            let b = TextButton(title, icon: "file")
            b.onClick = { [weak self, weak b] in
                guard let b else { return }
                PagePicker.show(from: b, rect: b.bounds) { id in
                    guard let id else { return }
                    st.update(["startup_page": JSON(Workspaces.shared.activeID + ":" + id)])
                    self?.rebuild()
                }
            }
            row(tr("mac.prefs.startupPageWhich"), b)
        }
        section(tr("mac.prefs.window"))
        row(tr("mac.prefs.closeAction"), tip: tr("mac.prefs.closeActionTip"), popup([("dock", tr("mac.prefs.closeDock")), ("menubar", tr("mac.prefs.closeMenubar")), ("quit", tr("mac.prefs.closeQuit"))], selected: st.closeAction) { v in
            st.update(["close_action": JSON(v)])
            LemonNoteApp.delegate?.applyCloseAction()
        })
    }
}

// MARK: - 快捷键（§13.5）：命令表 + 录制 + 冲突检测

final class ShortcutsPrefsPage: PrefsPage, NSTableViewDataSource, NSTableViewDelegate, NSSearchFieldDelegate {
    private let table = NSTableView()
    private var rows: [CommandInfo] = []
    private var query = ""

    override func build() {
        let search = NSSearchField()
        search.placeholderString = tr("mac.prefs.searchCommands")
        search.delegate = self
        search.translatesAutoresizingMaskIntoConstraints = false
        search.widthAnchor.constraint(equalToConstant: Self.contentWidth).isActive = true
        add(search)
        note(tr("mac.prefs.shortcutsHint"))
        for (id, t, w) in [("name", tr("mac.prefs.command"), 300.0), ("cat", tr("mac.prefs.category"), 120.0), ("key", tr("mac.prefs.shortcut"), 160.0)] {
            let c = NSTableColumn(identifier: .init(id))
            c.title = t
            c.width = w
            table.addTableColumn(c)
        }
        table.rowHeight = 28
        table.usesAlternatingRowBackgroundColors = true
        table.dataSource = self
        table.delegate = self
        table.target = self
        table.doubleAction = #selector(record)
        let sv = NSScrollView()
        sv.documentView = table
        sv.hasVerticalScroller = true
        sv.borderType = .bezelBorder
        sv.translatesAutoresizingMaskIntoConstraints = false
        sv.widthAnchor.constraint(equalToConstant: Self.contentWidth).isActive = true
        sv.heightAnchor.constraint(equalToConstant: 440).isActive = true
        add(sv)
        buttons([small(tr("mac.prefs.resetAllShortcuts")) { [weak self] in
            Task {
                guard await Dialogs.confirm(tr("mac.prefs.resetAllShortcuts"), in: self?.view.window) else { return }
                ClientSettings.shared.update(["shortcuts": [:]])
                CommandRegistry.shared.setShortcut("", nil)
                self?.reload()
            }
        }])
        reload()
    }

    func controlTextDidChange(_ obj: Notification) {
        query = (obj.object as? NSSearchField)?.stringValue.lowercased() ?? ""
        reload()
    }

    private func reload() {
        rows = CommandRegistry.shared.commands.filter { query.isEmpty || $0.name.lowercased().contains(query) || $0.id.contains(query) }
        table.reloadData()
    }

    func numberOfRows(in tableView: NSTableView) -> Int { rows.count }
    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        let c = rows[row]
        let id = tableColumn?.identifier.rawValue ?? ""
        let s: String
        switch id {
        case "name": s = c.name
        case "cat": s = tr("mac.cmdcat." + c.category).hasPrefix("mac.cmdcat.") ? c.category : tr("mac.cmdcat." + c.category)
        default:
            let sc = CommandRegistry.shared.shortcut(c.id)
            let custom = ClientSettings.shared.shortcuts[c.coreID.isEmpty ? c.id : c.coreID].string != nil
            let l = NSTextField.label(sc.isEmpty ? "—" : CommandRegistry.display(sc), font: custom ? Theme.font(13, .semibold) : Theme.font(13), color: sc.isEmpty ? Palette.color("text-3") : .labelColor)
            return centered(l)
        }
        let l = NSTextField.label(s, font: Theme.font(13), color: id == "cat" ? Palette.color("text-3") : .labelColor)
        l.lineBreakMode = .byTruncatingTail
        return centered(l)
    }

    private func centered(_ l: NSTextField) -> NSView {
        let c = NSTableCellView()
        c.addSubview(l)
        c.textField = l
        l.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([l.leadingAnchor.constraint(equalTo: c.leadingAnchor, constant: 4), l.trailingAnchor.constraint(lessThanOrEqualTo: c.trailingAnchor, constant: -4),
                                     l.centerYAnchor.constraint(equalTo: c.centerYAnchor)])
        return c
    }

    @objc private func record() {
        let r = table.clickedRow
        guard rows.indices.contains(r) else { return }
        let c = rows[r]
        ShortcutRecorder.show(for: c, in: view.window) { [weak self] in self?.reload() }
    }

    func tableView(_ tableView: NSTableView, rowActionsForRow row: Int, edge: NSTableView.RowActionEdge) -> [NSTableViewRowAction] { [] }

    override func rightMouseDown(with event: NSEvent) {}
}

/// 录制一个快捷键：按下组合键 → 显示，冲突时提示并可以覆盖（对方的快捷键清空）。
final class ShortcutRecorder: NSWindowController {
    private let label = NSTextField.label("", font: Theme.font(22, .medium))
    private let message = NSTextField.label("", font: Theme.smallFont, color: Palette.color("text-3"))
    private var value: String?
    private var monitor: Any?
    private let cmd: CommandInfo
    private let done: () -> Void
    private static var live: ShortcutRecorder?

    static func show(for c: CommandInfo, in parent: NSWindow?, done: @escaping () -> Void) {
        let r = ShortcutRecorder(c, done: done)
        live = r
        if let p = parent { p.beginSheet(r.window!) } else { r.showWindow(nil) }
    }

    init(_ c: CommandInfo, done: @escaping () -> Void) {
        cmd = c
        self.done = done
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 420, height: 200), styleMask: [.titled], backing: .buffered, defer: false)
        super.init(window: w)
        let cur = CommandRegistry.shared.shortcut(c.id)
        label.stringValue = cur.isEmpty ? tr("mac.prefs.pressKeys") : CommandRegistry.display(cur)
        message.stringValue = tr("mac.prefs.recordHint")
        let title = NSTextField.label(c.name, font: Theme.font(14, .semibold))
        let clear = Button(title: tr("mac.prefs.clearShortcut")) { [weak self] in self?.value = ""; self?.label.stringValue = "—"; self?.message.stringValue = "" }
        let reset = Button(title: tr("mac.prefs.resetShortcut")) { [weak self] in self?.finish(reset: true) }
        let cancel = Button(title: tr("common.cancel")) { [weak self] in self?.close(save: false) }
        cancel.keyEquivalent = ""
        let ok = Button(title: tr("common.save")) { [weak self] in self?.finish(reset: false) }
        let v = vstack([title, label, message, hstack([clear, reset, spacer(), cancel, ok], spacing: 8)], spacing: 14)
        v.edgeInsets = NSEdgeInsets(top: 20, left: 22, bottom: 18, right: 22)
        let content = NSView()
        content.pin(v)
        if let h = v.arrangedSubviews.last { h.translatesAutoresizingMaskIntoConstraints = false; h.widthAnchor.constraint(equalTo: v.widthAnchor, constant: -44).isActive = true }
        w.contentView = content
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] e in
            guard let self, e.window === self.window else { return e }
            let mods = e.modifierFlags.intersection([.command, .control, .option])
            if e.keyCode == 53 && mods.isEmpty { self.close(save: false); return nil }
            guard !mods.isEmpty || (e.keyCode >= 122 && e.keyCode <= 126) || e.specialKey != nil, let s = CommandRegistry.from(event: e) else { return e }
            self.value = s
            self.label.stringValue = CommandRegistry.display(s)
            if let other = CommandRegistry.shared.conflict(s, except: self.cmd.id) {
                self.message.stringValue = tr("mac.prefs.shortcutConflict", ["name": other.name])
                self.message.textColor = Palette.color("warning")
            } else {
                self.message.stringValue = ""
            }
            return nil
        }
    }
    required init?(coder: NSCoder) { fatalError() }

    private func finish(reset: Bool) {
        if reset {
            CommandRegistry.shared.setShortcut(cmd.id, nil)
        } else if let v = value {
            if !v.isEmpty, let other = CommandRegistry.shared.conflict(v, except: cmd.id) { CommandRegistry.shared.setShortcut(other.id, "") }
            CommandRegistry.shared.setShortcut(cmd.id, v)
        }
        close(save: true)
    }

    private func close(save: Bool) {
        if let m = monitor { NSEvent.removeMonitor(m); monitor = nil }
        if let w = window, let p = w.sheetParent { p.endSheet(w) } else { window?.close() }
        done()
        Self.live = nil
    }
}

// MARK: - 关于：版本、在线升级、诊断（资源计数，§14.8）

final class AboutPrefsPage: PrefsPage {
    private let updateBox = NSStackView()
    private let counter = NSTextField.label("", font: Theme.mono(11.5), color: Palette.color("text-2"))
    private var notes: ReleaseNotesView?
    private var notesText = ""

    override func build() {
        let st = ClientSettings.shared
        let hello = Core.shared.hello
        let icon = NSImageView(image: NSApp.applicationIconImage ?? NSImage())
        icon.imageScaling = .scaleProportionallyUpOrDown
        icon.widthAnchor.constraint(equalToConstant: 64).isActive = true
        icon.heightAnchor.constraint(equalToConstant: 64).isActive = true
        icon.isHidden = Bundle.main.bundleURL.pathExtension != "app"
        let name = NSTextField.label(tr("desktop.app_name"), font: Theme.font(22, .semibold))
        let ver = NSTextField.label(tr("mac.prefs.version", ["version": AppInfo.version]) + " (\(AppInfo.build))", font: Theme.font, color: .secondaryLabelColor)
        ver.isSelectable = true
        let core = NSTextField.label("core \(hello["version"].str) · \(tr("mac.prefs.protocol")) \(hello["protocol"].str)", font: Theme.smallFont, color: .tertiaryLabelColor)
        core.isSelectable = true
        add(hstack([icon, vstack([name, ver, core], spacing: 3)], spacing: 16))

        section(tr("mac.prefs.update"))
        updateBox.orientation = .vertical
        updateBox.alignment = .leading
        updateBox.spacing = 8
        add(updateBox)
        row(tr("mac.prefs.checkUpdate"), toggle(st.checkUpdate) { st.update(["check_update": JSON($0)]) })
        row(tr("mac.prefs.updateChannel"), popup([("stable", tr("mac.prefs.channelStable")), ("beta", tr("mac.prefs.channelBeta"))], selected: st.updateChannel) { st.update(["update_channel": JSON($0)]) })

        section(tr("mac.prefs.diagnostics"))
        let dir = NSTextField.label(Core.shared.dataDir ?? "", font: Theme.mono(11), color: .secondaryLabelColor)
        dir.lineBreakMode = .byTruncatingMiddle
        dir.isSelectable = true
        dir.toolTip = Core.shared.dataDir
        dir.widthAnchor.constraint(lessThanOrEqualToConstant: 380).isActive = true
        row(tr("mac.prefs.dataDir"), hstack([dir, small(tr("mac.prefs.openDir")) {
            if let d = Core.shared.dataDir { NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: d)]) }
        }], spacing: 8))
        row(tr("mac.prefs.logs"), hstack([small(tr("mac.prefs.copyLogs")) { [weak self] in self?.copyLogs() },
                                           small(tr("mac.prefs.trimMemory")) { [weak self] in self?.trim() }], spacing: 8))
        row(tr("mac.prefs.resourceCounter"), tip: tr("mac.prefs.resourceCounterTip"), toggle(st.resourceCounter) { [weak self] v in
            st.setUI("resource_counter", JSON(v))
            self?.rebuild()
        })
        if st.resourceCounter {
            counter.maximumNumberOfLines = 0
            counter.isSelectable = true
            add(counter)
            refreshCounter()
            tasks.append(Task { [weak self] in
                while !Task.isCancelled {
                    try? await Task.sleep(nanoseconds: 1_000_000_000)
                    self?.refreshCounter()
                }
            })
        }
        Updater.shared.changed.on(self) { [weak self] in self?.renderUpdate() }
        renderUpdate()
        Updater.shared.autoCheck()
    }

    override func teardown() {
        super.teardown()
        Updater.shared.changed.off(self)
    }

    private func refreshCounter() { counter.stringValue = ResourceCounter.shared.report() }

    private func trim() {
        run(tr("common.done")) {
            let r = try await Core.shared.call("core.trim_memory", ["level": "normal"])
            _ = r
            BitmapCache.shared.clear()
            SceneCache.shared.clear()
            ResourceCounter.relieve()
        }
    }

    private func copyLogs() {
        Task {
            let r = try? await Core.shared.call("core.logs", ["tail": 400])
            let lines = r?["lines"].arrayValue.map { l in l.isString ? l.str : "\(Fmt.time(l["at"].double ?? 0))  \(l["level"].str.uppercased())  \(l["text"].str)" } ?? []
            let head = "LemonNote \(AppInfo.version) (\(AppInfo.build))\ncore: \(Core.shared.hello["version"].str)\n\n" + ResourceCounter.shared.report() + "\n\n"
            Clipboard.copy(head + (lines.isEmpty ? Core.shared.stderrTail : lines.joined(separator: "\n")))
            Toast.success(tr("common.copied"), in: view.window)
        }
    }

    /// 更新区：状态行 +「检查更新」；有新版本时版本、更新内容、下载 / 安装（同 Lemi §11.4）
    private func renderUpdate() {
        let u = Updater.shared
        let info = u.info
        updateBox.arrangedSubviews.forEach { $0.removeFromSuperview() }
        if Core.shared.hello["update_enabled"].bool == false {
            updateBox.addArrangedSubview(NSTextField.wrapping(tr("desktop.update.unavailable"), font: Theme.font, color: .secondaryLabelColor, width: Self.contentWidth))
            return
        }
        let status: NSView?
        if u.checking {
            status = hstack([spinner(), NSTextField.label(tr("mac.update.checking"), font: Theme.font, color: .secondaryLabelColor)], spacing: 6)
        } else if !u.checkError.isEmpty {
            status = NSTextField.wrapping(tr("mac.update.failed", ["error": u.checkError]), font: Theme.font, color: Palette.color("danger"), width: 440)
        } else if u.newer {
            status = NSTextField.label(tr("mac.update.available", ["version": info["latest"].str]), font: Theme.boldFont)
        } else if !info["latest"].str.isEmpty {
            status = hstack([NSImageView(image: Icons.image("check", size: 14, color: Palette.color("success"))), NSTextField.label(tr("mac.update.latest"), font: Theme.font)], spacing: 6)
        } else {
            status = nil
        }
        let checkBtn = small(Updater.checkTitle) { Task { await Updater.shared.check(refresh: true) } }
        checkBtn.isEnabled = !u.checking && !u.downloading && !u.applying
        updateBox.addArrangedSubview(status.map { hstack([$0, checkBtn], spacing: 14) } ?? checkBtn)
        guard u.newer else { notes = nil; notesText = ""; return }
        let text = info["notes"].str.trimmingCharacters(in: .whitespacesAndNewlines)
        if !text.isEmpty {
            if notes == nil || notesText != text {
                let n = ReleaseNotesView(width: Self.contentWidth)
                n.set(text)
                notes = n
                notesText = text
            }
            if let n = notes { updateBox.addArrangedSubview(n) }
        }
        var acts: [NSView] = []
        if !info["can_install"].boolValue && !info["reason"].str.isEmpty {
            updateBox.addArrangedSubview(NSTextField.wrapping(tr("mac.update.cannotInstall", ["reason": info["reason"].str]), font: Theme.font, color: Palette.color("warning"), width: Self.contentWidth))
        } else if u.downloading {
            let bar = NSProgressIndicator()
            bar.style = .bar
            bar.controlSize = .small
            bar.minValue = 0
            bar.maxValue = 100
            if let pct = u.percent { bar.isIndeterminate = false; bar.doubleValue = Double(pct) } else { bar.isIndeterminate = true; bar.startAnimation(nil) }
            bar.widthAnchor.constraint(equalToConstant: 300).isActive = true
            updateBox.addArrangedSubview(hstack([bar, NSTextField.label(u.percent.map { "\($0)%" } ?? "…", font: Theme.smallFont, color: .secondaryLabelColor),
                                                 small(tr("common.cancel")) { Updater.shared.cancelDownload() }], spacing: 10))
        } else if !u.downloaded.isEmpty {
            let install = primary(tr("mac.update.installRestart")) { [weak self] in Updater.shared.install(in: self?.view.window) }
            install.isEnabled = !u.applying
            acts.append(install)
        } else {
            acts.append(primary(tr("mac.update.download")) { Updater.shared.download() })
        }
        if u.badSignature {
            updateBox.addArrangedSubview(NSTextField.label(tr("mac.update.verifyFailed"), font: Theme.boldFont, color: Palette.color("danger")))
        }
        if !u.downloadError.isEmpty {
            updateBox.addArrangedSubview(NSTextField.wrapping(tr("mac.update.downloadFailed", ["error": u.downloadError]), font: Theme.font, color: Palette.color("danger"), width: Self.contentWidth))
        }
        if !acts.isEmpty { updateBox.addArrangedSubview(hstack(acts, spacing: 8)) }
    }
}
