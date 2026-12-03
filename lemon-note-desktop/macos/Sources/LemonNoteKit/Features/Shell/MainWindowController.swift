import AppKit

/// 主窗口（docs/desktop.md §14.2）：全尺寸内容视图 + 透明标题栏；
/// 从左到右：竖条 52 | 智能体面板（展开时挤窄主区）| 侧栏 240（可折叠、拖宽 200–480）| 主区（多标签 + 分屏）| 右侧面板 320（可拖宽）。
public final class MainWindowController: NSWindowController, NSWindowDelegate {
    let shell = ShellView()
    let rail = RailView()
    let sidebar = SidebarView()
    let workbench = Workbench()
    let rightPanel = RightPanel()
    private(set) var agent: AgentPanel?
    var onCloseRequest: (() -> Void)?
    private let banner = CoreBanner()

    public init(offscreen: Bool = false) {
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1320, height: 840),
                         styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: offscreen)
        w.title = "Lemon Note"
        w.titleVisibility = .hidden
        w.titlebarAppearsTransparent = true
        w.minSize = NSSize(width: 760, height: 480)
        w.isReleasedWhenClosed = false
        w.tabbingMode = .disallowed
        w.backgroundColor = Palette.color("bg")
        super.init(window: w)
        w.delegate = self
        shell.rail = rail
        shell.sidebar = sidebar
        shell.main = workbench.view
        shell.right = rightPanel
        shell.banner = banner
        w.contentView = shell
        shell.build()
        shell.sidebarWidth = CGFloat(ClientSettings.shared.ui("sidebar_width").double ?? Double(Theme.sidebarWidth))
        shell.sidebarCollapsed = ClientSettings.shared.ui("sidebar_collapsed").boolValue
        shell.rightWidth = CGFloat(ClientSettings.shared.ui("right_width").double ?? Double(Theme.rightPanelWidth))
        shell.rightOpen = ClientSettings.shared.ui("right_open").boolValue
        shell.agentWidth = CGFloat(ClientSettings.shared.ui("agent_width").double ?? 400)
        if !offscreen {
            w.setFrameAutosaveName("LemonNoteMainWindow")
            if !w.setFrameUsingName("LemonNoteMainWindow") { w.center() }
        } else {
            w.setContentSize(NSSize(width: 1320, height: 840))
        }
        rail.main = self
        sidebar.main = self
        workbench.main = self
        rightPanel.main = self
        banner.onRestart = { Task { await LemonNoteApp.delegate?.restartCore() } }
        Core.shared.stateChanged.on(self) { [weak self] s in self?.coreStateChanged(s) }
        Workspaces.shared.activated.on(self) { [weak self] in self?.workspaceActivated() }
        Workspaces.shared.task.on(self) { [weak self] p in self?.taskEvent(p) }
        if ClientSettings.shared.ui("agent_open").boolValue { toggleAgent() }
        Theme.refresh.on(self) { [weak self] relayout in
            guard let self else { return }
            self.window?.backgroundColor = Palette.color("bg")
            if relayout {
                self.sidebar.reload()
                self.workbench.groups.forEach { $0.remount() }
                self.shell.needsLayout = true
            }
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    public func windowShouldClose(_ sender: NSWindow) -> Bool {
        onCloseRequest?()
        return false
    }

    public func windowDidResize(_ notification: Notification) { shell.needsLayout = true }

    // MARK: 工作区

    /// 启动时打开上次的工作区；没有工作区时显示欢迎页（打开仓库 / 新建仓库 / 导入 / 添加服务器）。
    func openInitialWorkspace() async {
        let ws = Workspaces.shared
        let last = ClientSettings.shared.lastWorkspace
        let id = ws.items.contains { $0.id == last } ? last : (Core.shared.hello["active_ws"].string ?? ws.items.first?.id ?? "")
        if id.isEmpty {
            workbench.showWelcome()
            sidebar.reload()
            return
        }
        do { try await ws.activate(id) } catch { Toast.error(error, in: window); workbench.showWelcome() }
    }

    private func workspaceActivated() {
        sidebar.reload()
        rightPanel.reset()
        agent?.workspaceChanged()
        let ws = Workspaces.shared
        window?.title = ws.active?.displayName ?? "Lemon Note"
        if ws.active?.needsLogin == true {
            workbench.showWelcome()
            if let w = ws.active { LoginSheet.show(ws: w, in: window) }
            return
        }
        workbench.restore(for: ws.activeID)
        // 启动时打开：今天的日记 / 指定页面
        let st = ClientSettings.shared
        if !startupHandled {
            startupHandled = true
            if st.startupOpen == "daily" { run(command: "daily_today") } else if st.startupOpen == "page" {
                let parts = st.startupPage.split(separator: ":").map(String.init)
                if parts.count == 2, parts[0] == ws.activeID { workbench.openPage(parts[1]) }
            }
        }
    }
    private var startupHandled = false

    func saveLayout() {
        workbench.saveLayout()
        let st = ClientSettings.shared
        var ui = st.raw["ui"]
        if !ui.isObject { ui = [:] }
        ui["sidebar_width"] = JSON(Double(shell.sidebarWidth))
        ui["sidebar_collapsed"] = JSON(shell.sidebarCollapsed)
        ui["right_width"] = JSON(Double(shell.rightWidth))
        ui["right_open"] = JSON(shell.rightOpen)
        ui["agent_width"] = JSON(Double(shell.agentWidth))
        ui["agent_open"] = JSON(shell.agentOpen)
        st.update(["ui": ui])
    }

    private func coreStateChanged(_ s: Core.State) {
        switch s {
        case .exited(let msg): banner.show(msg)
        case .ready: banner.hide()
        default: break
        }
        shell.needsLayout = true
    }

    /// 后台任务（导入、托管、迁移）：进度提示，完成后显示报告。
    private func taskEvent(_ p: JSON) {
        TaskCenter.shared.update(p, window: window)
    }

    // MARK: 面板开关

    func toggleSidebar() {
        shell.sidebarCollapsed.toggle()
        shell.animateLayout()
        saveLayout()
    }

    func toggleRightPanel(tab: String? = nil) {
        if let tab, shell.rightOpen, rightPanel.current != tab { rightPanel.select(tab); return }
        shell.rightOpen.toggle()
        rightPanel.select(tab ?? rightPanel.current)
        shell.animateLayout()
        saveLayout()
    }

    func showRightPanel(_ tab: String) {
        let wasOpen = shell.rightOpen
        shell.rightOpen = true
        rightPanel.select(tab)
        if !wasOpen { shell.animateLayout(); saveLayout() }
    }

    func toggleAgent() {
        if agent == nil {
            let a = AgentPanel()
            a.main = self
            agent = a
            shell.agent = a
            shell.build()
        }
        shell.agentOpen.toggle()
        if shell.agentOpen { agent?.activate() } else {
            // 收起时释放面板（§14.8：不可见的视图不常驻）
            shell.agent = nil
            agent?.removeFromSuperview()
            agent?.teardown()
            agent = nil
        }
        rail.update()
        shell.animateLayout()
        saveLayout()
    }

    func addToChat(_ ref: JSON) {
        if agent == nil || !shell.agentOpen { toggleAgent() }
        agent?.addReference(ref)
    }

    // MARK: 命令（cmd.list 里的 id）

    func run(command id: String) {
        CommandRegistry.shared.noteUsed(id)
        let page = workbench.activePage
        switch id {
        case "quick_switcher": QuickSwitcher.show(in: self)
        case "command_palette": CommandPalette.show(in: self)
        case "search": SearchPanel.show(in: self)
        case "go_back": workbench.activeGroup?.goBack()
        case "go_forward": workbench.activeGroup?.goForward()
        case "new_page": Task { await newPage() }
        case "new_tab": workbench.newTab()
        case "close_tab": workbench.closeActiveTab()
        case "reopen_tab": workbench.reopenClosed()
        case "next_tab": workbench.activeGroup?.cycle(1)
        case "prev_tab": workbench.activeGroup?.cycle(-1)
        case "split_right": workbench.split(.horizontal)
        case "split_down": workbench.split(.vertical)
        case "pin_tab": workbench.activeGroup?.togglePin()
        case "toggle_sidebar": toggleSidebar()
        case "toggle_right_panel": toggleRightPanel()
        case "toggle_agent": toggleAgent()
        case "graph_view": workbench.openGraph()
        case "outline": showRightPanel("outline")
        case "backlinks": showRightPanel("backlinks")
        case "local_graph": showRightPanel("graph")
        case "page_info": showRightPanel("info")
        case "comments": showRightPanel("comments")
        case "find_in_page": page?.showFind(replace: false)
        case "replace_in_page": page?.showFind(replace: true)
        case "daily_today": Task { await Daily.open(date: Date(), in: self) }
        case "daily_prev": Task { await Daily.step(-1, in: self) }
        case "daily_next": Task { await Daily.step(1, in: self) }
        case "insert_template": if let p = page { TemplatePicker.show(insertInto: p, in: self) }
        case "new_from_template": TemplatePicker.show(insertInto: nil, in: self)
        case "bookmark_page": page?.toggleBookmark()
        case "copy_link": page?.copyLink()
        case "history": page?.showHistory()
        case "export": page.map { ExportSheet.show(page: $0.pageID, title: $0.titleText, in: window) }
        case "move_page": page?.showMoveTo()
        case "duplicate_page": page?.duplicatePage()
        case "lock_page": page?.toggleFlag("locked")
        case "full_width": page?.toggleFlag("full_width")
        case "trash_page": page?.trashPage()
        case "share": page?.showShare()
        case "add_to_chat": page?.addPageToChat()
        case "open_settings": PreferencesWindowController.show(page: "appearance")
        case "open_vault": Task { await WorkspaceActions.pickAndOpenVault(window: window) }
        case "new_vault": Task { await WorkspaceActions.newVault(window: window) }
        case "import_obsidian": Task { await WorkspaceActions.importObsidian(window: window) }
        case "import": ImportSheet.show(parent: page?.pageID ?? "", in: window)
        case "add_server": AddServerSheet.show(in: window)
        case "sync_now": Task { _ = try? await Core.shared.call("sync.now", ["ws": JSON(Workspaces.shared.activeID)]) }
        case "trash": TrashPopover.show(from: sidebar.trashRow, in: self)
        case "inbox": InboxPopover.show(from: sidebar.inboxRow, in: self)
        case "switch_workspace": sidebar.showSwitcher()
        case "outgoing": showRightPanel("backlinks")
        case "tags_panel": showRightPanel("tags")
        case "zoom_in", "zoom_out", "zoom_reset":
            // 客户端不做整体缩放：改正文字号（§14.7）
            let cur = ClientSettings.shared.contentFontSize
            let next = id == "zoom_reset" ? 16 : min(24, max(12, cur + (id == "zoom_in" ? 1 : -1)))
            ClientSettings.shared.update(section: "appearance", key: "font_size", JSON(next))
            Theme.refreshAll(relayout: true)
        case "small_text": page?.toggleFlag("small_text")
        case "export_html": page.map { ExportSheet.show(page: $0.pageID, title: $0.titleText, in: window) }
        case "reveal", "open_external":
            if let p = page { Task { do { _ = try await Core.shared.call(id == "reveal" ? "ws.reveal" : "ws.open_external", ["ws": JSON(Workspaces.shared.activeID), "page_id": JSON(p.pageID)]) } catch { Toast.error(error, in: window) } } }
        case "open_in_browser":
            if let p = page, let w = Workspaces.shared.active, !w.isVault, let u = URL(string: w.url.trimmingCharacters(in: CharacterSet(charactersIn: "/")) + "/p/" + p.pageID) { NSWorkspace.shared.open(u) }
        case "sync_pause": Task { _ = try? await Core.shared.call("sync.pause", ["ws": JSON(Workspaces.shared.activeID)]) }
        case "quit": NSApp.terminate(nil)
        case "edit.undo": NSApp.sendAction(Selector(("undo:")), to: nil, from: nil)
        case "edit.redo": NSApp.sendAction(Selector(("redo:")), to: nil, from: nil)
        case "edit.bold": NSApp.sendAction(#selector(LeafTextView.lnBold(_:)), to: nil, from: nil)
        case "edit.italic": NSApp.sendAction(#selector(LeafTextView.lnItalic(_:)), to: nil, from: nil)
        case "edit.underline": NSApp.sendAction(#selector(LeafTextView.lnUnderline(_:)), to: nil, from: nil)
        case "edit.strike": NSApp.sendAction(#selector(LeafTextView.lnStrike(_:)), to: nil, from: nil)
        case "edit.code": NSApp.sendAction(#selector(LeafTextView.lnCode(_:)), to: nil, from: nil)
        case "edit.math": NSApp.sendAction(#selector(LeafTextView.lnMath(_:)), to: nil, from: nil)
        case "edit.link": NSApp.sendAction(#selector(LeafTextView.lnLink(_:)), to: nil, from: nil)
        case "edit.duplicate_block": NSApp.sendAction(#selector(PageEditorView.duplicateBlocks(_:)), to: nil, from: nil)
        case "edit.copy_markdown": NSApp.sendAction(#selector(PageEditorView.copyAsMarkdown(_:)), to: nil, from: nil)
        case "edit.paste_plain": NSApp.sendAction(#selector(NSTextView.pasteAsPlainText(_:)), to: nil, from: nil)
        case "edit.paragraph", "edit.todo", "edit.bullet", "edit.numbered", "edit.toggle", "edit.code_block":
            let map = ["edit.paragraph": "text", "edit.todo": "todo", "edit.bullet": "bullet", "edit.numbered": "numbered", "edit.toggle": "toggle", "edit.code_block": "code"]
            let it = NSMenuItem()
            it.representedObject = map[id]
            NSApp.sendAction(#selector(LeafTextView.lnTurnInto(_:)), to: nil, from: it)
        default: break
        }
    }

    func newPage(parent: String = "") async {
        guard let s = Workspaces.shared.session else { return }
        do {
            let m = try await s.createPage(parent: parent)
            workbench.openPage(m.id, focusTitle: true)
        } catch { Toast.error(error, in: window) }
    }
}

/// 根视图：手动布局各栏（不用 Auto Layout，拖宽与收起时只改宽度）。
final class ShellView: FlippedView {
    var rail: NSView!
    var sidebar: NSView!
    var main: NSView!
    var right: NSView!
    var agent: NSView?
    var banner: NSView!
    var sidebarWidth: CGFloat = 240
    var sidebarCollapsed = false
    var rightWidth: CGFloat = 320
    var rightOpen = false
    var agentWidth: CGFloat = 400
    var agentOpen = false
    private let sideDivider = DragDivider()
    private let rightDivider = DragDivider()
    private let agentDivider = DragDivider()

    override var isFlipped: Bool { true }

    func build() {
        for v in [rail, sidebar, main, right, banner].compactMap({ $0 }) where v.superview !== self { addSubview(v) }
        if let a = agent, a.superview !== self { addSubview(a) }
        for d in [sideDivider, rightDivider, agentDivider] where d.superview !== self { addSubview(d) }
        sideDivider.onDrag = { [weak self] dx in
            guard let self else { return }
            self.sidebarWidth = min(480, max(200, self.sidebarWidth + dx))
            self.needsLayout = true
        }
        sideDivider.onEnd = { LemonNoteApp.delegate?.main?.saveLayout() }
        rightDivider.onDrag = { [weak self] dx in
            guard let self else { return }
            self.rightWidth = min(640, max(260, self.rightWidth - dx))
            self.needsLayout = true
        }
        rightDivider.onEnd = { LemonNoteApp.delegate?.main?.saveLayout() }
        agentDivider.onDrag = { [weak self] dx in
            guard let self else { return }
            self.agentWidth = min(900, max(300, self.agentWidth + dx))
            self.needsLayout = true
        }
        agentDivider.onEnd = { LemonNoteApp.delegate?.main?.saveLayout() }
        needsLayout = true
    }

    func animateLayout() {
        if Theme.animation > 0 {
            NSAnimationContext.runAnimationGroup { ctx in
                ctx.duration = Theme.animation
                ctx.timingFunction = CAMediaTimingFunction(controlPoints: 0.2, 0.8, 0.2, 1)
                ctx.allowsImplicitAnimation = true
                layoutFrames(animated: true)
            }
        } else { needsLayout = true }
    }

    override func layout() {
        super.layout()
        layoutFrames(animated: false)
    }

    private func layoutFrames(animated: Bool) {
        let H = bounds.height
        var top: CGFloat = 0
        if let b = banner, !b.isHidden { b.frame = NSRect(x: 0, y: 0, width: bounds.width, height: 34); top = 34 }
        let h = H - top
        var x: CGFloat = 0
        func set(_ v: NSView, _ r: NSRect) { if animated { v.animator().frame = r } else { v.frame = r } }
        set(rail, NSRect(x: 0, y: top, width: Theme.railWidth, height: h))
        x = Theme.railWidth
        if let a = agent {
            let w = agentOpen ? agentWidth : 0
            set(a, NSRect(x: x, y: top, width: w, height: h))
            a.isHidden = !agentOpen
            agentDivider.frame = NSRect(x: x + w - 3, y: top, width: 6, height: h)
            agentDivider.isHidden = !agentOpen
            x += w
        } else { agentDivider.isHidden = true }
        let sw = sidebarCollapsed ? 0 : sidebarWidth
        set(sidebar, NSRect(x: x, y: top, width: sw, height: h))
        sidebar.isHidden = sw == 0 && !animated
        sideDivider.frame = NSRect(x: x + sw - 3, y: top, width: 6, height: h)
        sideDivider.isHidden = sidebarCollapsed
        x += sw
        let rw = rightOpen ? rightWidth : 0
        let mw = max(200, bounds.width - x - rw)
        set(main, NSRect(x: x, y: top, width: mw, height: h))
        set(right, NSRect(x: x + mw, y: top, width: rw, height: h))
        right.isHidden = !rightOpen && !animated
        rightDivider.frame = NSRect(x: x + mw - 3, y: top, width: 6, height: h)
        rightDivider.isHidden = !rightOpen
    }

    override func draw(_ dirtyRect: NSRect) {
        Palette.color("bg").setFill()
        dirtyRect.fill()
    }
}

/// 可拖动的分隔线（宽 6，中间 1 像素边线只在悬停时加深）。
final class DragDivider: NSView {
    var onDrag: ((CGFloat) -> Void)?
    var onEnd: (() -> Void)?
    var vertical = true
    private var last: CGFloat = 0
    private var hovering = false { didSet { needsDisplay = true } }

    override func resetCursorRects() { addCursorRect(bounds, cursor: vertical ? .resizeLeftRight : .resizeUpDown) }
    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }
    override func mouseDown(with event: NSEvent) { let p = event.locationInWindow; last = vertical ? p.x : p.y }
    override func mouseDragged(with event: NSEvent) {
        let p = event.locationInWindow
        let v = vertical ? p.x : p.y
        onDrag?(vertical ? v - last : last - v)
        last = v
    }
    override func mouseUp(with event: NSEvent) { onEnd?() }
    override func draw(_ dirtyRect: NSRect) {
        let c = hovering ? Palette.color("border-strong") : Palette.color("border")
        c.setFill()
        if vertical { NSRect(x: bounds.midX - 0.5, y: 0, width: 1, height: bounds.height).fill() } else { NSRect(x: 0, y: bounds.midY - 0.5, width: bounds.width, height: 1).fill() }
    }
}

/// 核心意外退出的横条（§14.6：需要处理的放进顶部横条）。
final class CoreBanner: ColorView {
    var onRestart: (() -> Void)?
    private let label = NSTextField.label("", font: Theme.font(13), color: .white)
    init() {
        super.init(frame: .zero)
        color = Palette.color("danger")
        let b = Button(title: tr("mac.core.restart")) { [weak self] in self?.onRestart?() }
        b.controlSize = .small
        let s = hstack([label, spacer(), b], spacing: 8)
        pin(s, insets: NSEdgeInsets(top: 4, left: 14, bottom: 4, right: 10))
        isHidden = true
    }
    required init?(coder: NSCoder) { fatalError() }
    func show(_ msg: String) { label.stringValue = msg; isHidden = false; superview?.needsLayout = true }
    func hide() { isHidden = true; superview?.needsLayout = true }
}
