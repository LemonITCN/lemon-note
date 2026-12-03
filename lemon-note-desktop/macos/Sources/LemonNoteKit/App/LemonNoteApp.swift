import AppKit

/// 应用入口：解析参数（--selftest-ui <输出目录>、要打开的文件夹），拉起核心、加载文案图标颜色、建主窗口、打开上次的工作区。
public enum LemonNoteApp {
    nonisolated(unsafe) static var strongDelegate: AnyObject?
    static weak var delegate: AppDelegate?

    public static func run(arguments: [String]) {
        signal(SIGPIPE, SIG_IGN) // 核心退出后写管道不能把界面带走
        let app = NSApplication.shared
        var selftest: String?
        var shots: String?
        var files: [String] = []
        var i = 1
        while i < arguments.count {
            let a = arguments[i]
            if a == "--selftest-ui", i + 1 < arguments.count { selftest = arguments[i + 1]; i += 2; continue }
            if a == "--screenshots", i + 1 < arguments.count { shots = arguments[i + 1]; i += 2; continue }
            if !a.hasPrefix("-") && FileManager.default.fileExists(atPath: a) { files.append(a) }
            i += 1
        }
        let d = AppDelegate(selftest: selftest, screenshots: shots, files: files)
        strongDelegate = d
        delegate = d
        app.delegate = d
        // 自测：窗口绝不上屏（激活策略 .prohibited，窗口不 orderFront）
        app.setActivationPolicy(selftest != nil || shots != nil ? .prohibited : .regular)
        app.run()
    }
}

public final class AppDelegate: NSObject, NSApplicationDelegate {
    let selftestDir: String?
    let screenshotDir: String?
    private var pendingFiles: [String]
    var main: MainWindowController?
    private var statusItem: StatusItemController?
    private var terminating = false

    init(selftest: String?, screenshots: String?, files: [String]) {
        selftestDir = selftest
        screenshotDir = screenshots
        pendingFiles = files
        super.init()
    }

    var isHeadless: Bool { selftestDir != nil || screenshotDir != nil }

    public func applicationDidFinishLaunching(_ notification: Notification) {
        L10n.loadFallback(lang: L10n.systemLang)
        if !isHeadless { NSApp.mainMenu = MainMenu.build() }
        Task { await boot() }
    }

    /// 拉起核心 → 文案、图标、颜色、设置 → 主窗口 → 当前工作区。
    func boot() async {
        let lang = L10n.systemLang
        do {
            Workspaces.shared.attach()
            Core.shared.on("core.fatal", owner: self) { p in
                // 另一个 Lemon Note 正在使用同一个客户端数据目录
                let a = NSAlert()
                a.messageText = tr("mac.core.startFailed")
                a.informativeText = p["message"].str
                a.runModal()
                NSApp.terminate(nil)
            }
            try await Core.shared.start(dataDir: ProcessInfo.processInfo.environment["LEMON_NOTE_DATA_DIR"], lang: lang)
        } catch {
            if isHeadless { SelfTest.fail("core: \(errorText(error))"); return }
            await showFatal(errorText(error))
            return
        }
        await loadCoreResources()
        if !isHeadless { NSApp.mainMenu = MainMenu.build() }
        let w = MainWindowController(offscreen: isHeadless)
        w.onCloseRequest = { [weak self] in Task { await self?.handleClose() } }
        main = w
        Workspaces.shared.load(Core.shared.hello["workspaces"], active: Core.shared.hello["active_ws"].str)
        if let dir = selftestDir { await SelfTest.run(outDir: dir, window: w); return }
        if let dir = screenshotDir { await SelfTest.screenshots(outDir: dir, window: w); return }
        w.showWindow(nil)
        NSApp.activate(ignoringOtherApps: true)
        statusItem = StatusItemController(delegate: self)
        statusItem?.refresh()
        await w.openInitialWorkspace()
        openDocuments(pendingFiles)
        pendingFiles = []
        Updater.shared.helloNotice(in: w.window)
        Updater.shared.autoCheck()
    }

    /// 核心握手后加载公共资源（核心重启后也走这里）。
    func loadCoreResources() async {
        let core = Core.shared
        let st = ClientSettings.shared
        var settings = core.hello["settings"]
        if settings.isNull { settings = (try? await core.call("core.settings.get")) ?? [:] }
        st.load(settings)
        await reloadStrings()
        if let i = try? await core.call("core.icons") { Icons.load(i) }
        if !Icons.isLoaded, let path = DevBridge.repoFile("lemon-note-console/src/components/icons/icons.ts") { Icons.loadWebSource(path) }
        async let light = try? core.call("core.palette", ["theme": "light", "accent": JSON(st.accent)])
        async let dark = try? core.call("core.palette", ["theme": "dark", "accent": JSON(st.accent)])
        Palette.load(light: await light ?? [:], dark: await dark ?? [:])
        Palette.setAccent(st.accent)
        Theme.applyAppearance(st.theme)
        // 外观变了告诉核心（之后的绘制指令按新主题出）
        Theme.changed.on(self) { Task { _ = try? await Core.shared.call("core.set_theme", ["theme": JSON(Theme.isDark ? "dark" : "light"), "metrics": Metrics.current()]) } }
        DistributedNotificationCenter.default().addObserver(forName: Notification.Name("AppleInterfaceThemeChangedNotification"), object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { Theme.changed.emit() }
        }
        st.changed.on(self) {
            Palette.setAccent(st.accent)
            Theme.applyAppearance(st.theme)
        }
        await CommandRegistry.shared.load()
    }

    /// 按设置的语言（空 = 跟随系统）重新载入界面文案。
    func reloadStrings() async {
        let core = Core.shared
        let st = ClientSettings.shared
        let lang = st.lang.isEmpty ? (core.hello["lang"].string ?? L10n.systemLang) : st.lang
        if let s = try? await core.call("core.strings", ["lang": JSON(lang)]), !(s["strings"].isNull && s.keys.isEmpty) {
            L10n.load(s["strings"].isObject ? s["strings"] : s, lang: lang)
        } else {
            L10n.loadFallback(lang: lang)
        }
    }

    /// 关闭窗口行为改了：菜单栏图标按需显示 / 移除。
    func applyCloseAction() { statusItem?.refresh() }

    func restartCore() async {
        do {
            try await Core.shared.restart()
            await loadCoreResources()
            await Workspaces.shared.reload()
            if let id = Workspaces.shared.active?.id { try? await Workspaces.shared.activate(id) }
        } catch {
            Toast.error(error, in: main?.window)
        }
    }

    private func showFatal(_ message: String) async {
        let a = NSAlert()
        a.messageText = tr("mac.core.startFailed")
        a.informativeText = message + (Core.shared.stderrTail.isEmpty ? "" : "\n\n" + Core.shared.stderrTail)
        a.addButton(withTitle: tr("common.retry"))
        a.addButton(withTitle: tr("mac.menu.quit"))
        if a.runModal() == .alertFirstButtonReturn { await boot() } else { NSApp.terminate(nil) }
    }

    // MARK: 关闭窗口（§14.6：直接退出 / 缩到菜单栏 / 保留在程序坞，默认保留在程序坞）

    func handleClose() async {
        guard let w = main?.window else { return }
        switch ClientSettings.shared.closeAction {
        case "quit": NSApp.terminate(nil)
        case "menubar":
            w.orderOut(nil)
            statusItem?.setVisible(true)
            NSApp.setActivationPolicy(.accessory)
        default:
            w.orderOut(nil)
        }
    }

    @objc func showMainWindow(_ sender: Any?) {
        if NSApp.activationPolicy() != .regular { NSApp.setActivationPolicy(.regular) }
        main?.showWindow(nil)
        NSApp.activate(ignoringOtherApps: true)
        statusItem?.refresh()
    }

    public func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        if !flag { showMainWindow(nil) }
        return true
    }

    public func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    /// 程序坞图标拖放、系统「打开方式」、命令行参数：文件夹当仓库打开，文件按类型处理。
    public func application(_ sender: NSApplication, openFiles filenames: [String]) {
        if main != nil { openDocuments(filenames) } else { pendingFiles += filenames }
        sender.reply(toOpenOrPrint: .success)
    }

    func openDocuments(_ paths: [String]) {
        guard let m = main else { pendingFiles += paths; return }
        for p in paths {
            var dir: ObjCBool = false
            FileManager.default.fileExists(atPath: p, isDirectory: &dir)
            if dir.boolValue { Task { await WorkspaceActions.openVault(path: p, window: m.window) } }
        }
    }

    /// 程序坞菜单（§14.4 客户端专属：最近仓库与页面）。
    public func applicationDockMenu(_ sender: NSApplication) -> NSMenu? {
        let m = NSMenu()
        let ws = Workspaces.shared
        for w in ws.items.prefix(8) {
            let it = menuItem(w.displayName, icon: w.isVault ? "folder" : "server", checked: w.id == ws.activeID) { [weak self] in
                self?.showMainWindow(nil)
                Task { try? await Workspaces.shared.activate(w.id) }
            }
            m.addItem(it)
        }
        let recent = Recent.items().prefix(8)
        if !recent.isEmpty {
            m.addItem(.separator())
            for r in recent {
                m.addItem(menuItem(r["title"].string ?? tr("common.untitled"), icon: "page") { [weak self] in
                    self?.showMainWindow(nil)
                    self?.main?.workbench.openPage(r["id"].str, newTab: true)
                })
            }
        }
        m.addItem(.separator())
        m.addItem(menuItem(tr("mac.cmd.new_page")) { [weak self] in self?.showMainWindow(nil); self?.main?.run(command: "new_page") })
        m.addItem(menuItem(tr("mac.cmd.daily_today")) { [weak self] in self?.showMainWindow(nil); self?.main?.run(command: "daily_today") })
        return m
    }

    /// 退出：云端工作区有外箱时提示「还有 N 项改动未上传，下次联网自动上传」（不阻止退出），然后通知核心正常关闭。
    public func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if isHeadless || terminating { return .terminateNow }
        Task {
            main?.workbench.flushAll()
            main?.saveLayout()
            let pending = Workspaces.shared.items.filter { !$0.isVault }.reduce(0) { $0 + $1.pending }
            if pending > 0 {
                await Dialogs.info(tr("mac.quit.pendingTitle"), message: tr("mac.quit.pending", ["n": String(pending)]), in: main?.window?.isVisible == true ? main?.window : nil)
            }
            terminating = true
            await Core.shared.shutdown()
            sender.reply(toApplicationShouldTerminate: true)
        }
        return .terminateLater
    }

    /// 在线升级安装前确认。
    func confirmQuitForUpdate(in window: NSWindow?) async -> Bool {
        await Dialogs.confirm(tr("mac.update.installRestart"), message: tr("mac.update.quitNotice"), ok: tr("mac.update.installRestart"), in: window)
    }

    func quitForUpdate() async {
        terminating = true
        main?.workbench.flushAll()
        await Core.shared.shutdown()
        NSApp.terminate(nil)
    }

    @objc func checkForUpdates(_ sender: Any?) {
        PreferencesWindowController.show(page: "about")
        Task { await Updater.shared.check(refresh: true) }
    }

    @objc func openHelp(_ sender: Any?) {
        if let u = URL(string: "https://github.com/LemonITCN/lemon-note") { NSWorkspace.shared.open(u) }
    }

    @objc func showDiagnostics(_ sender: Any?) { PreferencesWindowController.show(page: "about") }
}

// MARK: - 菜单栏图标（§14.6：关窗缩到菜单栏时显示）

final class StatusItemController: NSObject, NSMenuDelegate {
    private var item: NSStatusItem?
    private weak var delegate: AppDelegate?
    private var forced = false

    init(delegate: AppDelegate) {
        self.delegate = delegate
        super.init()
        ClientSettings.shared.changed.on(self) { [weak self] in self?.refresh() }
        Workspaces.shared.changed.on(self) { [weak self] in self?.updateIcon() }
    }

    func setVisible(_ v: Bool) { forced = v; refresh() }

    func refresh() {
        let want = forced || ClientSettings.shared.closeAction == "menubar"
        if want && item == nil {
            let it = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
            it.button?.setAccessibilityLabel("Lemon Note")
            let menu = NSMenu()
            menu.delegate = self
            it.menu = menu
            item = it
            updateIcon()
        } else if !want, let it = item {
            NSStatusBar.system.removeStatusItem(it)
            item = nil
        }
    }

    private func updateIcon() {
        guard let b = item?.button else { return }
        let offline = Workspaces.shared.active.map { !$0.isVault && $0.syncState == "offline" } ?? false
        let im = NSImage(size: NSSize(width: 18, height: 18), flipped: true) { r in
            guard let ctx = NSGraphicsContext.current?.cgContext else { return false }
            // 柠檬造型：椭圆外形 + 中线（模板图，跟随菜单栏深浅色）
            ctx.setStrokeColor(NSColor.black.cgColor)
            ctx.setLineWidth(1.5)
            ctx.strokeEllipse(in: r.insetBy(dx: 3, dy: 4.5))
            ctx.move(to: CGPoint(x: r.midX, y: r.minY + 5)); ctx.addLine(to: CGPoint(x: r.midX, y: r.maxY - 5))
            ctx.strokePath()
            if offline { ctx.setFillColor(NSColor.black.cgColor); ctx.fillEllipse(in: CGRect(x: r.maxX - 6, y: r.maxY - 6, width: 5, height: 5)) }
            return true
        }
        im.isTemplate = true
        b.image = im
    }

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        menu.addItem(menuItem(tr("mac.tray.show")) { [weak self] in self?.delegate?.showMainWindow(nil) })
        menu.addItem(menuItem(tr("mac.cmd.quick_switcher")) { [weak self] in self?.delegate?.showMainWindow(nil); self?.delegate?.main?.run(command: "quick_switcher") })
        menu.addItem(menuItem(tr("mac.cmd.daily_today")) { [weak self] in self?.delegate?.showMainWindow(nil); self?.delegate?.main?.run(command: "daily_today") })
        menu.addItem(.separator())
        for w in Workspaces.shared.items where !w.isVault {
            let st = w.syncState
            let label = w.displayName + "  ·  " + (st == "offline" ? tr("mac.sync.offline", ["n": String(w.pending)]) : tr("mac.sync." + (st.isEmpty ? "online" : st)))
            menu.addItem(menuItem(label, enabled: false))
        }
        menu.addItem(.separator())
        menu.addItem(menuItem(tr("mac.menu.quit"), key: "q") { NSApp.terminate(nil) })
    }
}
