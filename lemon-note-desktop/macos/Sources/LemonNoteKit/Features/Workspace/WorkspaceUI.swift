import AppKit

/// 工作区切换器（§5.1，同 Notion）：列出全部工作区（状态、同步），底部「打开文件夹作为仓库」「新建仓库」「导入 Obsidian 库」「添加服务器」。
enum WorkspaceSwitcher {
    static func show(below view: NSView, main: MainWindowController?) {
        let ws = Workspaces.shared
        let m = NSMenu(items: [])
        m.heading(tr("mac.ws.workspaces"))
        for w in ws.items {
            var title = w.displayName
            if !w.isVault {
                switch w.syncState {
                case "offline": title += "  ·  " + tr("mac.sync.offline", ["n": String(w.pending)])
                case "syncing": title += "  ·  " + tr("mac.sync.syncing")
                case "error": title += "  ·  " + tr("mac.sync.error")
                default: break
                }
            }
            let it = menuItem(title, icon: w.isVault ? (w.isHosted ? "cloud" : "folder") : "server", checked: w.id == ws.activeID) {
                Task { do { try await ws.activate(w.id) } catch { Toast.error(error, in: main?.window) } }
            }
            it.toolTip = w.isVault ? w.path : w.url
            var sub: [NSMenuItem] = [
                menuItem(tr("common.rename"), icon: "edit") { Task { if let n = await Dialogs.prompt(tr("common.rename"), value: w.displayName, in: main?.window), !n.isEmpty { _ = try? await Core.shared.call("ws.update", ["ws": JSON(w.id), "name": JSON(n)]); await ws.reload() } } },
            ]
            if w.isVault {
                sub.append(menuItem(tr("mac.file.reveal"), icon: "folder") { Task { _ = try? await Core.shared.call("ws.reveal", ["ws": JSON(w.id)]) } })
                if !w.isHosted { sub.append(menuItem(tr("mac.ws.host"), icon: "cloud-up") { HostSheet.show(ws: w, in: main?.window) }) } else {
                    sub.append(menuItem(tr("mac.ws.unhost"), icon: "cloud") { Task { await WorkspaceActions.unhost(w, window: main?.window) } })
                }
            } else {
                sub.append(menuItem(tr("mac.cmd.sync_now"), icon: "refresh") { Task { _ = try? await Core.shared.call("sync.now", ["ws": JSON(w.id)]) } })
                sub.append(menuItem(tr("mac.ws.syncSettings"), icon: "settings") { PreferencesWindowController.show(page: "sync") })
                if w.needsLogin { sub.append(menuItem(tr("login.submit"), icon: "key") { LoginSheet.show(ws: w, in: main?.window) }) } else {
                    sub.append(menuItem(tr("mac.ws.logout"), icon: "logout") { Task { _ = try? await Core.shared.call("server.logout", ["ws": JSON(w.id)]); await ws.reload() } })
                }
            }
            sub.append(.separator())
            sub.append(menuItem(tr("mac.ws.remove"), icon: "trash", danger: true) { Task { await WorkspaceActions.remove(w, window: main?.window) } })
            it.submenu = NSMenu(items: sub)
            // 子菜单项本身也要能点：用 alternate 不直观，这里把「切换」放到子菜单第一项
            it.submenu?.insertItem(menuItem(tr("mac.ws.switch"), icon: "arrow-right", enabled: w.id != ws.activeID) {
                Task { do { try await ws.activate(w.id) } catch { Toast.error(error, in: main?.window) } }
            }, at: 0)
            it.submenu?.insertItem(.separator(), at: 1)
            m.addItem(it)
        }
        if ws.items.isEmpty { m.addItem(menuItem(tr("mac.ws.none"), enabled: false)) }
        m.addItem(.separator())
        for id in ["open_vault", "new_vault", "import_obsidian", "add_server"] {
            let icons = ["open_vault": "folder", "new_vault": "plus", "import_obsidian": "download", "add_server": "server"]
            m.addItem(menuItem(tr("mac.cmd." + id), icon: icons[id]) { main?.run(command: id) })
        }
        m.popUp(positioning: nil, at: NSPoint(x: 0, y: view.bounds.height + 4), in: view)
    }
}

/// 打开 / 新建仓库、导入 Obsidian 库、移除工作区、取消托管（§5、§7.8、§8.4）。
enum WorkspaceActions {
    static func openVault(path: String, window: NSWindow?, create: Bool = false) async {
        do {
            let r = try await Core.shared.call("ws.open_vault", ["path": JSON(path), "create": JSON(create)])
            ClientSettings.shared.addRecentVault(path)
            await Workspaces.shared.reload()
            let id = r["ws"]["id"].string ?? r["ws"].str
            try await Workspaces.shared.activate(id)
        } catch let e as CoreError where e.code == "obsidian_vault" {
            // 文件夹是 Obsidian 库：提示走导入（§7.8，源文件夹不改）
            let (i, _) = await Dialogs.choose(tr("mac.ws.obsidianTitle"), message: tr("mac.ws.obsidianMessage"), buttons: [tr("mac.cmd.import_obsidian"), tr("common.cancel")], in: window)
            if i == 0 { await importObsidian(source: path, window: window) }
        } catch let e as CoreError where e.code == "vault_locked" {
            let host = e.extra["host"].string ?? e.extra["hostname"].str
            if await Dialogs.confirm(tr("mac.ws.lockedTitle"), message: tr("mac.ws.lockedMessage", ["host": host]), ok: tr("mac.ws.takeOver"), danger: true, in: window) {
                do {
                    let r = try await Core.shared.call("ws.take_over", ["path": JSON(path)])
                    await Workspaces.shared.reload()
                    try await Workspaces.shared.activate(r["ws"]["id"].string ?? r["ws"].str)
                } catch { Toast.error(error, in: window) }
            }
        } catch { Toast.error(error, in: window) }
    }

    static func pickAndOpenVault(window: NSWindow?) async {
        let p = NSOpenPanel()
        p.canChooseDirectories = true
        p.canChooseFiles = false
        p.canCreateDirectories = true
        p.prompt = tr("mac.common.open")
        p.message = tr("mac.ws.pickVault")
        guard p.runModal() == .OK, let u = p.url else { return }
        await openVault(path: u.path, window: window)
    }

    static func newVault(window: NSWindow?) async {
        let p = NSSavePanel()
        p.nameFieldStringValue = tr("mac.ws.newVaultName")
        p.message = tr("mac.ws.newVaultMessage")
        p.prompt = tr("common.create")
        guard p.runModal() == .OK, let u = p.url else { return }
        try? FileManager.default.createDirectory(at: u, withIntermediateDirectories: true)
        await openVault(path: u.path, window: window, create: true)
    }

    static func importObsidian(window: NSWindow?) async {
        let p = NSOpenPanel()
        p.canChooseDirectories = true
        p.canChooseFiles = false
        p.message = tr("mac.ws.pickObsidian")
        guard p.runModal() == .OK, let u = p.url else { return }
        await importObsidian(source: u.path, window: window)
    }

    /// 新仓库默认放在源文件夹旁边「<名字>（柠檬笔记）」（§7.8）。
    static func importObsidian(source: String, window: NSWindow?) async {
        let src = URL(fileURLWithPath: source)
        let s = NSSavePanel()
        s.directoryURL = src.deletingLastPathComponent()
        s.nameFieldStringValue = tr("mac.ws.importTarget", ["name": src.lastPathComponent])
        s.message = tr("mac.ws.importTargetMessage")
        s.prompt = tr("io.start")
        guard s.runModal() == .OK, let t = s.url else { return }
        do {
            let r = try await Core.shared.call("import.obsidian_to_vault", ["source_path": JSON(source), "target_path": JSON(t.path)])
            TaskCenter.shared.track(r["task"].str, kind: "import", title: tr("mac.cmd.import_obsidian"), window: window) { done in
                if done["status"].str == "done" {
                    ClientSettings.shared.addRecentVault(t.path)
                    Task { await Workspaces.shared.reload(); if let w = Workspaces.shared.items.first(where: { $0.path == t.path }) { try? await Workspaces.shared.activate(w.id) } }
                }
            }
        } catch { Toast.error(error, in: window) }
    }

    static func remove(_ w: WorkspaceInfo, window: NSWindow?) async {
        guard await Dialogs.confirm(tr("mac.ws.remove"), message: w.isVault ? tr("mac.ws.removeVaultMessage") : tr("mac.ws.removeServerMessage"), ok: tr("common.remove"), danger: true, in: window) else { return }
        do {
            _ = try await Core.shared.call("ws.remove", ["ws": JSON(w.id), "delete_files": false])
        } catch let e as CoreError where e.code == "pending_changes" {
            guard await Dialogs.confirm(tr("mac.ws.remove"), message: tr("mac.ws.pendingRemove", ["n": String(e.extra["count"].intValue)]), ok: tr("common.remove"), danger: true, in: window) else { return }
            _ = try? await Core.shared.call("ws.remove", ["ws": JSON(w.id), "force": true])
        } catch { Toast.error(error, in: window); return }
        await Workspaces.shared.reload()
        if Workspaces.shared.activeID == w.id {
            if let next = Workspaces.shared.items.first { try? await Workspaces.shared.activate(next.id) } else { LemonNoteApp.delegate?.main?.workbench.showWelcome() }
        }
    }

    static func unhost(_ w: WorkspaceInfo, window: NSWindow?) async {
        guard await Dialogs.confirm(tr("mac.ws.unhost"), message: tr("mac.ws.unhostMessage"), in: window) else { return }
        do { _ = try await Core.shared.call("ws.unhost", ["ws": JSON(w.id)]); await Workspaces.shared.reload() } catch { Toast.error(error, in: window) }
    }
}

/// 表单式弹窗（窗口上的表单 sheet）：标题、表单行、底部按钮、就地错误提示。
class FormSheet: NSWindowController {
    let stack = NSStackView()
    let message = MessageBar()
    private var buttons: [NSButton] = []

    init(title: String, width: CGFloat = 440) {
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: width, height: 200), styleMask: [.titled], backing: .buffered, defer: false)
        super.init(window: w)
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 12
        stack.edgeInsets = NSEdgeInsets(top: 20, left: 24, bottom: 20, right: 24)
        let content = NSView()
        content.pin(stack)
        w.contentView = content
        stack.addArrangedSubview(NSTextField.label(title, font: Theme.font(16, .semibold)))
    }
    required init?(coder: NSCoder) { fatalError() }

    func row(_ label: String, _ v: NSView, info: String? = nil) {
        var views: [NSView] = [NSTextField.label(label, font: Theme.font(13), color: Palette.color("text-2"))]
        if let info { views.append(InfoButton(info)) }
        stack.addArrangedSubview(hstack(views, spacing: 4))
        add(v)
    }

    func add(_ v: NSView) {
        stack.addArrangedSubview(v)
        v.translatesAutoresizingMaskIntoConstraints = false
        v.widthAnchor.constraint(equalTo: stack.widthAnchor, constant: -48).isActive = true
    }

    func finish(ok: String, cancel: Bool = true, _ fn: @escaping () -> Void) {
        add(message)
        var bs: [NSView] = [spacer()]
        if cancel { let c = Button(title: tr("common.cancel")) { [weak self] in self?.close() }; c.keyEquivalent = "\u{1b}"; bs.append(c) }
        let o = Button(title: ok, primary: true, handler: fn)
        bs.append(o)
        add(hstack(bs, spacing: 8))
    }

    func present(in parent: NSWindow?) {
        window?.layoutIfNeeded()
        if let p = parent, p.isVisible { p.beginSheet(window!) } else { window?.center(); showWindow(nil) }
        FormSheet.live.insert(self)
    }

    override func close() {
        if let w = window, let p = w.sheetParent { p.endSheet(w) } else { super.close() }
        FormSheet.live.remove(self)
    }

    static var live = Set<FormSheet>()
}

/// 添加服务器（§8.1）：地址 → 缓存模式（完整副本选文件夹 / 按需缓存设上限）→ 登录。
final class AddServerSheet: FormSheet {
    private let url = NSTextField.input("", placeholder: "https://note.example.com")
    private let mode = NSPopUpButton()
    private let folder = NSTextField.input("", placeholder: tr("mac.server.folderPlaceholder"))
    private let limit = NSTextField.input("2048")

    static func show(in w: NSWindow?) { AddServerSheet().present(in: w) }

    init() {
        super.init(title: tr("mac.cmd.add_server"))
        row(tr("mac.server.url"), url)
        mode.addItems(withTitles: [tr("mac.server.ondemand"), tr("mac.server.full")])
        row(tr("mac.server.cacheMode"), mode, info: tr("mac.server.cacheTip"))
        let choose = Button(title: tr("mac.common.browse")) { [weak self] in
            let p = NSOpenPanel(); p.canChooseDirectories = true; p.canChooseFiles = false; p.canCreateDirectories = true
            if p.runModal() == .OK, let u = p.url { self?.folder.stringValue = u.path }
        }
        row(tr("mac.server.folder"), hstack([folder, choose], spacing: 6))
        row(tr("mac.server.limit"), limit)
        finish(ok: tr("io.next")) { [weak self] in self?.submit() }
    }
    required init?(coder: NSCoder) { fatalError() }

    private func submit() {
        let full = mode.indexOfSelectedItem == 1
        guard !url.stringValue.isEmpty else { message.show(tr("mac.server.needUrl")); return }
        if full && folder.stringValue.isEmpty { message.show(tr("mac.server.needFolder")); return }
        var p: JSON = ["url": JSON(url.stringValue), "cache_mode": JSON(full ? "full" : "ondemand")]
        if full { p["folder"] = JSON(folder.stringValue) } else { p["cache_limit_mb"] = JSON(Int(limit.stringValue) ?? 2048) }
        let parent = window?.sheetParent
        Task {
            do {
                let r = try await Core.shared.call("ws.add_server", p)
                await Workspaces.shared.reload()
                close()
                LoginSheet.show(ws: WorkspaceInfo(r["ws"]), in: parent)
            } catch { message.show(errorText(error)) }
        }
    }
}

/// 服务器登录（同 Lemi §6：账号口令 + 两步验证；新证书指纹确认）。
final class LoginSheet: FormSheet {
    let ws: WorkspaceInfo
    private let user = NSTextField.input("", placeholder: tr("login.username"))
    private let pass = NSTextField.input("", placeholder: tr("login.password"), secure: true)
    private let code = NSTextField.input("", placeholder: tr("login.mfaHint"))
    private var mfa = false

    static func show(ws: WorkspaceInfo, in w: NSWindow?) { LoginSheet(ws: ws).present(in: w) }

    init(ws: WorkspaceInfo) {
        self.ws = ws
        super.init(title: tr("login.title") + "  ·  " + ws.displayName)
        add(NSTextField.label(ws.url, font: Theme.font(12.5), color: Palette.color("text-3")))
        row(tr("login.username"), user)
        row(tr("login.password"), pass)
        code.isHidden = true
        add(code)
        finish(ok: tr("login.submit")) { [weak self] in self?.submit() }
    }
    required init?(coder: NSCoder) { fatalError() }

    private var setup = false
    private var qrView: NSView?

    private func submit() {
        Task {
            do {
                var r: JSON
                if setup {
                    r = try await Core.shared.call("server.totp_confirm", ["ws": JSON(ws.id), "code": JSON(code.stringValue)])
                } else if mfa {
                    r = try await Core.shared.call("server.mfa", ["ws": JSON(ws.id), "code": JSON(code.stringValue)])
                } else {
                    r = try await Core.shared.call("server.login", ["ws": JSON(ws.id), "username": JSON(user.stringValue), "password": JSON(pass.stringValue)])
                }
                // 核心按阶段返回：totp 要输入验证码；totp_setup 是管理员要求先绑定两步验证（扫码后输入验证码）
                switch r["stage"].string ?? (r["mfa_required"].boolValue ? "totp" : "done") {
                case "totp":
                    mfa = true
                    code.isHidden = false
                    message.show(tr("desktop.server.totp_hint"), kind: "info")
                    window?.makeFirstResponder(code)
                    return
                case "totp_setup":
                    setup = true
                    let t = try await Core.shared.call("server.totp_setup", ["ws": JSON(ws.id)])
                    let sec = NSTextField.label(t["secret"].str, font: Theme.mono(11.5), color: .secondaryLabelColor)
                    sec.isSelectable = true
                    let box = vstack([NSTextField.wrapping(tr("desktop.server.totp_setup_desc"), font: Theme.smallFont, color: .secondaryLabelColor, width: 380),
                                      QRView(t["qr"], side: 170), sec], spacing: 8, align: .centerX)
                    qrView?.removeFromSuperview()
                    qrView = box
                    stack.insertArrangedSubview(box, at: max(0, stack.arrangedSubviews.firstIndex(of: code) ?? 0))
                    code.isHidden = false
                    code.stringValue = ""
                    message.show(tr("desktop.server.totp_setup"), kind: "info")
                    window?.makeFirstResponder(code)
                    return
                default: break
                }
                let codes = r["recovery_codes"].stringArray
                close()
                if !codes.isEmpty {
                    let a = NSAlert()
                    a.messageText = tr("desktop.server.recovery_codes")
                    let l = NSTextField.label(codes.joined(separator: "\n"), font: Theme.mono(13))
                    l.isSelectable = true
                    l.maximumNumberOfLines = 0
                    l.sizeToFit()
                    a.accessoryView = l
                    a.addButton(withTitle: tr("common.copy"))
                    a.addButton(withTitle: tr("common.done"))
                    if await Dialogs.run(a, in: nil) == .alertFirstButtonReturn { Clipboard.copy(codes.joined(separator: "\n")) }
                }
                await Workspaces.shared.reload()
                try await Workspaces.shared.activate(ws.id)
            } catch let e as CoreError where e.code == "tls_untrusted" {
                // 服务器证书不受信任：显示指纹，确认后信任
                let fp = e.extra["fingerprint"].string ?? e.extra["sha256"].str
                if await Dialogs.confirm(tr("mac.server.trustTitle"), message: tr("mac.server.trustMessage", ["fp": fp]), ok: tr("backup.trust"), in: window) {
                    _ = try? await Core.shared.call("server.trust", ["ws": JSON(ws.id), "fingerprint": JSON(fp)])
                    submit()
                }
            } catch { message.show(errorText(error)) }
        }
    }
}

/// 托管本地仓库到服务器（§8.4）：选服务器工作区 → 目标（新建共享空间 / 已有空间根 / 某页面下）。
final class HostSheet: FormSheet {
    let ws: WorkspaceInfo
    private let server = NSPopUpButton()
    private let target = NSPopUpButton()
    private let name = NSTextField.input("")
    private let spaceID = NSTextField.input("", placeholder: "space id")

    static func show(ws: WorkspaceInfo, in w: NSWindow?) { HostSheet(ws: ws).present(in: w) }

    init(ws: WorkspaceInfo) {
        self.ws = ws
        super.init(title: tr("mac.ws.host"))
        let servers = Workspaces.shared.items.filter { !$0.isVault }
        for s in servers { server.addItem(withTitle: s.displayName); server.lastItem?.representedObject = s.id }
        row(tr("mac.host.server"), server, info: tr("mac.host.tip"))
        target.addItems(withTitles: [tr("mac.host.newSpace"), tr("mac.host.space"), tr("mac.host.page")])
        row(tr("mac.host.target"), target)
        name.stringValue = ws.displayName
        row(tr("common.name"), name)
        row(tr("mac.host.targetID"), spaceID)
        if servers.isEmpty { message.show(tr("mac.host.noServer")) }
        finish(ok: tr("mac.ws.host")) { [weak self] in self?.submit() }
    }
    required init?(coder: NSCoder) { fatalError() }

    private func submit() {
        guard let sid = server.selectedItem?.representedObject as? String else { return }
        let kinds = ["new_space", "space", "page"]
        var t: JSON = ["kind": JSON(kinds[target.indexOfSelectedItem]), "name": JSON(name.stringValue)]
        if target.indexOfSelectedItem == 1 { t["space_id"] = JSON(spaceID.stringValue) }
        if target.indexOfSelectedItem == 2 { t["page_id"] = JSON(spaceID.stringValue) }
        let parent = window?.sheetParent
        Task {
            do {
                let r = try await Core.shared.call("ws.host", ["ws": JSON(ws.id), "server_ws": JSON(sid), "target": t])
                close()
                TaskCenter.shared.track(r["task"].str, kind: "host", title: tr("mac.ws.host"), window: parent) { _ in Task { await Workspaces.shared.reload() } }
            } catch { message.show(errorText(error)) }
        }
    }
}

/// 后台任务（导入、托管、迁移）：底部进度条，完成后显示报告（§7.8）。
final class TaskCenter {
    static let shared = TaskCenter()
    private var watchers: [String: (String, String, (JSON) -> Void)] = [:]
    private var bars: [String: TaskBar] = [:]

    func track(_ task: String, kind: String, title: String, window: NSWindow?, done: @escaping (JSON) -> Void) {
        watchers[task] = (kind, title, done)
        show(task, title: title, progress: ["phase": "queued"], window: window)
    }

    func update(_ p: JSON, window: NSWindow?) {
        let id = p["task"].str
        let title = watchers[id]?.1 ?? tr("mac.task." + p["kind"].str)
        let st = p["status"].str
        if ["done", "failed", "error", "canceled"].contains(st) {
            bars[id]?.removeFromSuperview()
            bars[id] = nil
            if let w = watchers.removeValue(forKey: id) { w.2(p) }
            if st == "done" { Toast.success(tr("io.doneToast"), in: window) } else if st != "canceled" { Toast.show(tr("io.failedToast") + "：" + p["report"]["error"].str, kind: "error", in: window) }
            if !p["report"].isNull { ReportWindow.show(p["report"], title: title) }
            return
        }
        show(id, title: title, progress: p["progress"], window: window)
    }

    private func show(_ id: String, title: String, progress: JSON, window: NSWindow?) {
        guard let content = (window ?? LemonNoteApp.delegate?.main?.window)?.contentView else { return }
        let bar = bars[id] ?? {
            let b = TaskBar(task: id)
            content.addSubview(b)
            bars[id] = b
            return b
        }()
        bar.set(title: title, progress: progress)
        let w: CGFloat = 360
        bar.frame = NSRect(x: content.bounds.width - w - 20, y: 20 + CGFloat(Array(bars.keys).firstIndex(of: id) ?? 0) * 62, width: w, height: 54)
        bar.autoresizingMask = [.minXMargin, .maxYMargin]
    }
}

final class TaskBar: ColorView {
    let task: String
    private let title = NSTextField.label("", font: Theme.font(13, .medium))
    private let detail = NSTextField.label("", font: Theme.font(12), color: Palette.color("text-3"))
    private let bar = NSProgressIndicator()

    init(task: String) {
        self.task = task
        super.init(frame: .zero)
        color = Palette.color("bg-elev")
        borderColor = Palette.color("border")
        cornerRadius = 8
        bar.isIndeterminate = false
        bar.minValue = 0
        bar.maxValue = 1
        bar.controlSize = .small
        let cancel = GhostIconButton("close", size: 12, tooltip: tr("common.cancel")) { [weak self] in
            guard let self else { return }
            Task { _ = try? await Core.shared.call("task.cancel", ["task": JSON(self.task)]) }
        }
        let v = vstack([hstack([title, spacer(), cancel], spacing: 6), bar, detail], spacing: 4)
        for x in v.arrangedSubviews { x.translatesAutoresizingMaskIntoConstraints = false; x.widthAnchor.constraint(equalTo: v.widthAnchor).isActive = true }
        pin(v, insets: NSEdgeInsets(top: 8, left: 12, bottom: 8, right: 10))
    }
    required init?(coder: NSCoder) { fatalError() }

    func set(title t: String, progress p: JSON) {
        title.stringValue = t
        let total = p["total"].double ?? 0
        if total > 0 { bar.isIndeterminate = false; bar.doubleValue = (p["done"].double ?? 0) / total } else { bar.isIndeterminate = true; bar.startAnimation(nil) }
        let phase = p["phase"].str
        detail.stringValue = [L10n.has("io.phase." + phase) ? tr("io.phase." + phase) : phase, p["current"].str].filter { !$0.isEmpty }.joined(separator: "  ")
    }
}

/// 导入报告（页面数、数据库、附件、降级项列表，同服务端导入报告结构）。
enum ReportWindow {
    static func show(_ r: JSON, title: String) {
        var lines: [String] = []
        for k in ["pages", "databases", "rows", "files"] where r[k].intValue > 0 { lines.append(tr("io.counts." + k, ["n": String(r[k].intValue)])) }
        if !r["error"].str.isEmpty { lines.append(r["error"].str) }
        let warns = r["warnings"].arrayValue
        if !warns.isEmpty { lines.append(""); lines.append(tr("io.warnings", ["n": String(warns.count)])) }
        for w in warns.prefix(200) {
            let code = w["code"].str
            let msg = L10n.has("io.warn." + code) ? tr("io.warn." + code, ["detail": w["detail"].str]) : w["message"].str
            lines.append("· " + w["path"].str + "  " + msg + (w["detail"].str.isEmpty ? "" : "（" + w["detail"].str + "）"))
        }
        if r["omitted_warnings"].intValue > 0 { lines.append(tr("io.omitted", ["n": String(r["omitted_warnings"].intValue)])) }
        let tv = NSTextView()
        tv.string = lines.joined(separator: "\n")
        tv.isEditable = false
        tv.font = Theme.font(13)
        tv.textContainerInset = NSSize(width: 16, height: 16)
        let sv = NSScrollView()
        sv.documentView = tv
        sv.hasVerticalScroller = true
        tv.autoresizingMask = [.width]
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 620, height: 460), styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        w.title = title
        w.contentView = sv
        w.isReleasedWhenClosed = false
        w.center()
        if NSApp.activationPolicy() != .prohibited { w.makeKeyAndOrderFront(nil) }
        ReportWindow.keep.append(w)
        if ReportWindow.keep.count > 4 { ReportWindow.keep.removeFirst() }
    }
    static var keep: [NSWindow] = []
}

/// 没有工作区 / 新标签页：欢迎页（打开仓库、新建仓库、导入 Obsidian 库、添加服务器、最近页面）。
final class WelcomeView: FlippedView, TabContent {
    let tab: TabItem
    private let stack = NSStackView()

    init(tab: TabItem) {
        self.tab = tab
        super.init(frame: .zero)
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 4
        addSubview(stack)
        build()
        ResourceCounter.shared.inc("welcome_view")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("welcome_view") }

    private func build() {
        let main = LemonNoteApp.delegate?.main
        stack.addArrangedSubview(NSTextField.label(Workspaces.shared.items.isEmpty ? tr("mac.welcome.title") : tr("mac.tab.new"), font: Theme.font(26, .bold)))
        stack.setCustomSpacing(18, after: stack.arrangedSubviews.last!)
        let recent = Recent.items().prefix(8)
        if !recent.isEmpty && Workspaces.shared.session != nil {
            stack.addArrangedSubview(NSTextField.label(tr("nav.recent"), font: Theme.font(12, .medium), color: Palette.color("text-3")))
            for r in recent {
                let row = SidebarRow(icon: r["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "page", title: r["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")) { main?.workbench.openPage(r["id"].str) }
                row.titleColor = Palette.color("text")
                row.widthAnchor.constraint(equalToConstant: 360).isActive = true
                row.heightAnchor.constraint(equalToConstant: Theme.rowHeight).isActive = true
                stack.addArrangedSubview(row)
            }
            stack.setCustomSpacing(18, after: stack.arrangedSubviews.last!)
        }
        let actions: [(String, String)] = (Workspaces.shared.session != nil ? [("new_page", "new-page"), ("quick_switcher", "search"), ("daily_today", "calendar")] : []) +
            [("open_vault", "folder"), ("new_vault", "plus"), ("import_obsidian", "download"), ("add_server", "server")]
        for (cmd, icon) in actions {
            let row = SidebarRow(icon: icon, title: tr("mac.cmd." + cmd)) { main?.run(command: cmd) }
            row.titleColor = Palette.color("text-2")
            row.widthAnchor.constraint(equalToConstant: 360).isActive = true
            row.heightAnchor.constraint(equalToConstant: Theme.rowHeight).isActive = true
            stack.addArrangedSubview(row)
        }
    }

    override func layout() {
        super.layout()
        let s = stack.fittingSize
        stack.frame = NSRect(x: max(40, (bounds.width - 360) / 2), y: max(60, (bounds.height - s.height) / 2 - 40), width: 360, height: s.height)
    }

    override func draw(_ dirtyRect: NSRect) { Palette.color("bg").setFill(); dirtyRect.fill() }

    func saveState() {}
    func teardown() {}
    func focusContent() {}
}
