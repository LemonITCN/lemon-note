import AppKit

/// 一个独立的小窗口（历史版本、分享），关闭即释放。
class PanelWindow: NSWindowController, NSWindowDelegate {
    static var live = Set<PanelWindow>()
    init(title: String, size: NSSize) {
        let w = NSWindow(contentRect: NSRect(origin: .zero, size: size), styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        w.title = title
        w.isReleasedWhenClosed = false
        super.init(window: w)
        w.delegate = self
        Self.live.insert(self)
    }
    required init?(coder: NSCoder) { fatalError() }
    func windowWillClose(_ notification: Notification) { Self.live.remove(self) }
    func present(over parent: NSWindow?) {
        if let p = parent { window?.setFrameOrigin(NSPoint(x: p.frame.midX - (window?.frame.width ?? 0) / 2, y: p.frame.midY - (window?.frame.height ?? 0) / 2)) } else { window?.center() }
        if NSApp.activationPolicy() != .prohibited { showWindow(nil) }
    }
}

/// 历史版本（同网页版 HistoryPanel.vue）：左侧版本列表，右侧只读预览（同一个编辑器只读），恢复此版本。
final class HistoryWindow: PanelWindow, NSTableViewDataSource, NSTableViewDelegate {
    private weak var page: PageViewController?
    private var versions: [JSON] = []
    private let table = NSTableView()
    private let previewScroll = NSScrollView()
    private var preview: PageEditorView?
    private let restoreButton = Button(title: tr("history.restore"))

    static func show(page: PageViewController) {
        let w = HistoryWindow(page: page)
        w.present(over: page.window)
    }

    init(page: PageViewController) {
        self.page = page
        super.init(title: tr("history.title") + "  ·  " + (page.titleText.isEmpty ? tr("common.untitled") : page.titleText), size: NSSize(width: 980, height: 640))
        let col = NSTableColumn(identifier: .init("v"))
        table.addTableColumn(col)
        table.headerView = nil
        table.rowHeight = 46
        table.dataSource = self
        table.delegate = self
        let left = NSScrollView()
        left.documentView = table
        left.hasVerticalScroller = true
        previewScroll.hasVerticalScroller = true
        previewScroll.drawsBackground = true
        previewScroll.backgroundColor = Palette.color("bg")
        restoreButton.handler = { [weak self] in self?.restore() }
        restoreButton.isEnabled = false
        let split = NSSplitView()
        split.isVertical = true
        split.dividerStyle = .thin
        let right = vstack([previewScroll, hstack([spacer(), restoreButton], spacing: 8)], spacing: 8)
        right.edgeInsets = NSEdgeInsets(top: 0, left: 0, bottom: 10, right: 12)
        previewScroll.translatesAutoresizingMaskIntoConstraints = false
        previewScroll.widthAnchor.constraint(equalTo: right.widthAnchor).isActive = true
        previewScroll.setContentHuggingPriority(.init(1), for: .vertical)
        split.addArrangedSubview(left)
        split.addArrangedSubview(right)
        window?.contentView = split
        split.setPosition(260, ofDividerAt: 0)
        Task { await load() }
    }
    required init?(coder: NSCoder) { fatalError() }

    private func load() async {
        guard let p = page else { return }
        versions = (try? await API.get("/api/pages/\(p.pageID)/versions"))?["versions"].arrayValue ?? []
        if !Users.loaded { await Users.load() }
        table.reloadData()
        if !versions.isEmpty { table.selectRowIndexes([0], byExtendingSelection: false) }
    }

    func numberOfRows(in tableView: NSTableView) -> Int { max(1, versions.count) }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        guard let v = versions[safe: row] else { return NSTextField.label(tr("history.empty"), font: Theme.font(13), color: Palette.color("text-3")) }
        let reason = v["reason"].str
        let t = NSTextField.label(Fmt.time(v["created_at"].double ?? 0), font: Theme.font(13.5, .medium))
        let s = NSTextField.label((L10n.has("history.reasons." + reason) ? tr("history.reasons." + reason) : reason) + "  " + Users.name(v["created_by"].str), font: Theme.font(12), color: Palette.color("text-3"))
        return padded(vstack([t, s], spacing: 2), NSEdgeInsets(top: 4, left: 10, bottom: 4, right: 6))
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard let v = versions[safe: table.selectedRow], let p = page else { return }
        restoreButton.isEnabled = p.canEdit
        Task {
            guard let r = try? await API.get("/api/pages/\(p.pageID)/versions/\(v["id"].str)") else { return }
            preview?.teardown()
            let e = PageEditorView(pageID: "history:" + v["id"].str, blocks: r["blocks"].arrayValue, editable: false)
            e.sync.destroy()
            e.frame = NSRect(x: 0, y: 0, width: previewScroll.contentSize.width, height: 400)
            e.autoresizingMask = [.width]
            e.contentX = 32
            e.contentWidth = max(300, previewScroll.contentSize.width - 64)
            previewScroll.documentView = e
            preview = e
            e.setHeaderHeight(16)
            e.refreshLayout()
        }
    }

    private func restore() {
        guard let v = versions[safe: table.selectedRow], let p = page else { return }
        Task {
            do {
                try await API.post("/api/pages/\(p.pageID)/versions/\(v["id"].str)/restore")
                Toast.success(tr("history.restored"), in: p.window)
                close()
                await p.reloadAll()
            } catch { Toast.error(error, in: window) }
        }
    }

    override func windowWillClose(_ notification: Notification) {
        preview?.teardown()
        preview = nil
        super.windowWillClose(notification)
    }
}

/// 分享（同网页版 ShareDialog.vue）：邀请成员（角色）、公开链接（含子页面、搜索引擎、口令、有效期、重置）。只服务器工作区有。
final class ShareSheet: PanelWindow, NSTextFieldDelegate {
    private let pageID: String
    private var data: JSON = .null
    private let stack = NSStackView()
    private let query = NSTextField.input("", placeholder: tr("share.searchUser"))
    private let rolePop = NSPopUpButton()
    private var candidates: [(String, String)] = []

    static func show(pageID: String, title: String, role: String, in w: NSWindow?) {
        guard Workspaces.shared.active?.isVault == false else { Toast.show(tr("mac.share.vaultOnly"), in: w); return }
        let s = ShareSheet(pageID: pageID, title: title)
        s.present(over: w)
    }

    init(pageID: String, title: String) {
        self.pageID = pageID
        super.init(title: tr("page.share") + "  ·  " + (title.isEmpty ? tr("common.untitled") : title), size: NSSize(width: 520, height: 520))
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 10
        stack.edgeInsets = NSEdgeInsets(top: 16, left: 18, bottom: 16, right: 18)
        let sv = NSScrollView()
        let doc = FlippedView()
        doc.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([stack.topAnchor.constraint(equalTo: doc.topAnchor), stack.leadingAnchor.constraint(equalTo: doc.leadingAnchor), stack.trailingAnchor.constraint(equalTo: doc.trailingAnchor), stack.bottomAnchor.constraint(equalTo: doc.bottomAnchor)])
        doc.translatesAutoresizingMaskIntoConstraints = false
        sv.documentView = doc
        doc.widthAnchor.constraint(equalTo: sv.contentView.widthAnchor).isActive = true
        sv.hasVerticalScroller = true
        window?.contentView = sv
        for r in ["admin", "editor", "commenter", "viewer"] { rolePop.addItem(withTitle: tr("roles." + r)); rolePop.lastItem?.representedObject = r }
        rolePop.selectItem(at: 1)
        query.delegate = self
        Task { await load() }
    }
    required init?(coder: NSCoder) { fatalError() }

    private var base: String { "/api/pages/\(pageID)/sharing" }

    private func load() async {
        do { data = try await API.get(base) } catch { Toast.error(error, in: window) }
        if !Users.loaded { await Users.load() }
        render()
    }

    private func run(_ fn: @escaping () async throws -> JSON) {
        Task { do { data = try await fn(); render() } catch { Toast.error(error, in: window) } }
    }

    func controlTextDidChange(_ obj: Notification) { render(keepQuery: true) }

    private func add(_ v: NSView) {
        stack.addArrangedSubview(v)
        v.translatesAutoresizingMaskIntoConstraints = false
        v.widthAnchor.constraint(equalTo: stack.widthAnchor, constant: -36).isActive = true
    }

    private func render(keepQuery: Bool = false) {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let manage = data["can_manage"].boolValue
        add(NSTextField.label(tr("share.invite"), font: Theme.font(14, .semibold)))
        if manage {
            add(hstack([query, rolePop], spacing: 6))
            let q = query.stringValue.lowercased()
            let taken = Set(data["users"].arrayValue.map { $0["user"]["id"].str })
            if !q.isEmpty {
                for (id, name) in Users.names where !taken.contains(id) && name.lowercased().contains(q) && id != Workspaces.shared.session?.userID {
                    add(TextButton(name, icon: "user") { [weak self] in
                        guard let self else { return }
                        let role = self.rolePop.selectedItem?.representedObject as? String ?? "editor"
                        self.query.stringValue = ""
                        self.run { try await API.put("\(self.base)/users/\(id)", ["role": JSON(role)]) }
                    })
                }
            }
        }
        for u in data["users"].arrayValue {
            let name = u["user"]["display_name"].string ?? u["user"]["username"].str
            var row: [NSView] = [NSTextField.label(name, font: Theme.font(13.5)), spacer()]
            if u["inherited"].boolValue { row.append(NSTextField.label(tr("share.inheritedFrom", ["page": u["page_title"].str]), font: Theme.font(12), color: Palette.color("text-3"))) }
            if manage && !u["inherited"].boolValue {
                let pop = NSPopUpButton()
                for r in ["admin", "editor", "commenter", "viewer"] { pop.addItem(withTitle: tr("roles." + r)); pop.lastItem?.representedObject = r }
                pop.selectItem(at: ["admin", "editor", "commenter", "viewer"].firstIndex(of: u["role"].str) ?? 1)
                let uid = u["user"]["id"].str
                let t = ClosureTarget { [weak self, weak pop] in guard let self else { return }; let r = pop?.selectedItem?.representedObject as? String ?? "editor"; self.run { try await API.put("\(self.base)/users/\(uid)", ["role": JSON(r)]) } }
                objc_setAssociatedObject(pop, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
                pop.target = t; pop.action = #selector(ClosureTarget.fire(_:)); pop.controlSize = .small
                row.append(pop)
                row.append(GhostIconButton("close", size: 12, tooltip: tr("common.remove")) { [weak self] in guard let self else { return }; self.run { try await API.del("\(self.base)/users/\(uid)") } })
            } else {
                row.append(NSTextField.label(tr("roles." + u["role"].str), font: Theme.font(12.5), color: Palette.color("text-2")))
            }
            add(hstack(row, spacing: 6))
        }
        add(hline())
        add(hstack([NSTextField.label(tr("share.publish"), font: Theme.font(14, .semibold)), InfoButton(tr("share.publishTip"))], spacing: 4))
        if !data["public_enabled"].boolValue && data["public_enabled"] != .null {
            add(NSTextField.wrapping(tr("share.publicDisabled"), font: Theme.font(13), color: Palette.color("text-3"), width: 440))
        } else if data["public"].isObject {
            let p = data["public"]
            let link = (Workspaces.shared.active?.url ?? "") + p["path"].str
            let lf = NSTextField.input(link)
            lf.isEditable = false
            add(hstack([lf, Button(title: tr("common.copy")) { Clipboard.copy(link); Toast.success(tr("common.copied")) }], spacing: 6))
            if manage {
                for (k, label) in [("include_children", "share.includeChildren"), ("allow_index", "share.allowIndex")] {
                    let cb = NSButton(checkboxWithTitle: tr(label), target: nil, action: nil)
                    cb.state = p[k].boolValue ? .on : .off
                    let t = ClosureTarget { [weak self, weak cb] in guard let self else { return }; let v = cb?.state == .on; self.run { try await API.put("\(self.base)/public", [k: JSON(v)]) } }
                    objc_setAssociatedObject(cb, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
                    cb.target = t; cb.action = #selector(ClosureTarget.fire(_:))
                    add(cb)
                }
                let pw = NSTextField.input("", placeholder: p["has_password"].boolValue ? tr("share.passwordSet") : tr("share.password"), secure: true)
                add(hstack([pw, Button(title: tr("common.save")) { [weak self] in
                    guard let self, pw.stringValue.count >= 4 else { Toast.show(tr("share.passwordShort"), kind: "error"); return }
                    let v = pw.stringValue
                    self.run { try await API.put("\(self.base)/public", ["password": JSON(v)]) }
                }], spacing: 6))
                add(hstack([Button(title: tr("share.rotate")) { [weak self] in
                    Task { guard let self, await Dialogs.confirm(tr("share.rotate"), message: tr("share.rotateTip"), danger: true, in: self.window) else { return }; self.run { try await API.post("\(self.base)/public/rotate") } }
                }, Button(title: tr("share.unpublish")) { [weak self] in
                    Task { guard let self, await Dialogs.confirm(tr("share.unpublish"), message: tr("share.unpublishMsg"), danger: true, in: self.window) else { return }; self.run { try await API.del("\(self.base)/public") } }
                }], spacing: 6))
            }
        } else if manage {
            add(Button(title: tr("share.publish"), primary: true) { [weak self] in guard let self else { return }; self.run { try await API.put("\(self.base)/public", [:]) } })
        }
        if keepQuery { window?.makeFirstResponder(query) }
    }
}

/// 导出（同网页版 ExportDialog.vue）：Markdown / HTML，含子页面；保存到本机。
enum ExportSheet {
    static func show(page: String, title: String, in w: NSWindow?) {
        let a = NSAlert()
        a.messageText = tr("io.exportTitle")
        a.informativeText = tr("io.exportTip")
        let fmt = NSPopUpButton()
        fmt.addItems(withTitles: ["Markdown", "HTML"])
        let children = NSButton(checkboxWithTitle: tr("io.includeChildren"), target: nil, action: nil)
        children.state = .on
        let v = vstack([fmt, children], spacing: 8)
        v.frame = NSRect(x: 0, y: 0, width: 260, height: 56)
        a.accessoryView = v
        a.addButton(withTitle: tr("io.export"))
        a.addButton(withTitle: tr("common.cancel"))
        Task {
            guard await Dialogs.run(a, in: w) == .alertFirstButtonReturn else { return }
            let f = fmt.indexOfSelectedItem == 1 ? "html" : "md"
            do {
                let r = try await Core.shared.call("api", ["ws": JSON(Workspaces.shared.activeID), "method": "GET", "path": JSON("/api/pages/\(page)/export"),
                                                          "query": ["format": JSON(f), "children": JSON(children.state == .on ? "1" : "0")]])
                guard r["status"].intValue < 400 else { throw CoreError(code: r["body"]["error"]["code"].string ?? "error", message: r["body"]["error"]["message"].str, status: r["status"].intValue) }
                let disp = r["headers"]["Content-Disposition"].str
                var name = (title.isEmpty ? "export" : title) + (disp.contains(".zip") ? ".zip" : "." + f)
                if let range = disp.range(of: "filename*=UTF-8''") { name = String(disp[range.upperBound...]).removingPercentEncoding ?? name }
                let data: Data
                if let b = r["body"]["$base64"].string { data = Data(base64Encoded: b) ?? Data() } else if let t = r["body"]["$text"].string { data = Data(t.utf8) } else { data = r["body"].encodedData() }
                let s = NSSavePanel()
                s.nameFieldStringValue = name
                guard s.runModal() == .OK, let u = s.url else { return }
                try data.write(to: u)
                Toast.success(tr("mac.file.saved"), in: w)
            } catch { Toast.error(error, in: w) }
        }
    }
}

/// 导入（§14.4：四种来源，本地路径直接选）：导到当前页面下或空间根。
enum ImportSheet {
    static func show(parent: String, in w: NSWindow?) {
        let a = NSAlert()
        a.messageText = tr("io.importTitle")
        a.informativeText = tr("mac.import.tip")
        let kind = NSPopUpButton()
        let kinds = ["obsidian", "notion_zip", "markdown", "csv"]
        for k in kinds { kind.addItem(withTitle: tr("io.sources." + k)) }
        let here = NSButton(checkboxWithTitle: tr("mac.import.underPage"), target: nil, action: nil)
        here.state = parent.isEmpty ? .off : .on
        here.isEnabled = !parent.isEmpty
        let v = vstack([kind, here], spacing: 8)
        v.frame = NSRect(x: 0, y: 0, width: 280, height: 56)
        a.accessoryView = v
        a.addButton(withTitle: tr("io.next"))
        a.addButton(withTitle: tr("common.cancel"))
        Task {
            guard await Dialogs.run(a, in: w) == .alertFirstButtonReturn else { return }
            let k = kinds[kind.indexOfSelectedItem]
            let p = NSOpenPanel()
            p.canChooseDirectories = k == "obsidian" || k == "markdown"
            p.canChooseFiles = true
            p.allowsMultipleSelection = false
            if k == "csv" { p.allow(extensions: ["csv"]) }
            if k == "notion_zip" { p.allow(extensions: ["zip"]) }
            guard p.runModal() == .OK, let u = p.url else { return }
            do {
                let r = try await Core.shared.call("import.start", ["ws": JSON(Workspaces.shared.activeID), "kind": JSON(k), "source_path": JSON(u.path),
                                                                     "parent_id": JSON(here.state == .on ? parent : ""), "space_id": JSON(Workspaces.shared.session?.currentSpace ?? "")])
                TaskCenter.shared.track(r["task"].str, kind: "import", title: tr("io.importTitle"), window: w) { _ in
                    Task { try? await Workspaces.shared.session?.loadTree(Workspaces.shared.session?.currentSpace ?? "", force: true) }
                }
            } catch { Toast.error(error, in: w) }
        }
    }
}

/// 回收站（同网页版 TrashPanel.vue）：按标题筛选、恢复、彻底删除。
final class TrashPopover: NSView, NSTextFieldDelegate {
    private let field = NSTextField.input("", placeholder: tr("trash.searchPlaceholder"))
    private let list = PickListView()
    private var items: [JSON] = []
    private weak var panel: PopupPanel?

    static func show(from view: NSView, in main: MainWindowController) {
        let v = TrashPopover(frame: NSRect(x: 0, y: 0, width: 380, height: 420))
        let p = PopupPanel(content: v, size: v.frame.size)
        v.panel = p
        p.show(below: view.bounds, of: view)
        if let f = p.parent?.frame { p.setFrameOrigin(NSPoint(x: view.window!.convertToScreen(view.convert(view.bounds, to: nil)).maxX + 8, y: max(f.minY + 20, view.window!.convertToScreen(view.convert(view.bounds, to: nil)).minY))) }
        p.makeFirstResponder(v.field)
        Task { await v.load() }
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        field.frame = NSRect(x: 10, y: frame.height - 36, width: frame.width - 20, height: 26)
        field.delegate = self
        addSubview(field)
        list.frame = NSRect(x: 0, y: 0, width: frame.width, height: frame.height - 44)
        addSubview(list)
        list.list.onPick = { [weak self] it in self?.menu(for: it) }
    }
    required init?(coder: NSCoder) { fatalError() }

    private func load() async {
        guard let s = Workspaces.shared.session else { return }
        items = ((try? await API.get("/api/spaces/\(s.currentSpace)/trash"))?["pages"].arrayValue ?? []).sorted { ($0["trashed_at"].double ?? 0) > ($1["trashed_at"].double ?? 0) }
        render()
    }

    func controlTextDidChange(_ obj: Notification) { render() }

    private func render() {
        let q = field.stringValue
        list.list.emptyText = tr("trash.empty")
        list.list.items = items.filter { q.isEmpty || $0["title"].str.localizedCaseInsensitiveContains(q) }.map {
            PickItem(id: $0["id"].str, title: $0["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"), subtitle: Fmt.relative($0["trashed_at"].double ?? 0), icon: $0["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "page")
        }
        list.needsLayout = true
    }

    private func menu(for it: PickItem) {
        let m = NSMenu(items: [
            menuItem(tr("common.open"), icon: "page") { LemonNoteApp.delegate?.main?.workbench.openPage(it.id) },
            menuItem(tr("page.restore"), icon: "undo") { [weak self] in
                Task {
                    do { try await API.post("/api/pages/\(it.id)/restore"); try? await Workspaces.shared.session?.loadTree(Workspaces.shared.session?.currentSpace ?? "", force: true); await self?.load() } catch { Toast.error(error) }
                }
            },
            menuItem(tr("page.deleteForever"), icon: "trash", danger: true) { [weak self] in
                Task {
                    guard await Dialogs.confirm(tr("page.deleteForever"), message: tr("trash.confirmDelete"), danger: true) else { return }
                    do { try await API.del("/api/trash/\(it.id)"); await self?.load() } catch { Toast.error(error) }
                }
            },
        ])
        m.popUp(positioning: nil, at: NSEvent.mouseLocation, in: nil)
    }
}

/// 收件箱（同网页版 InboxButton.vue）：分享给我、评论回复、@ 提到我；逐条或全部标为已读。
final class InboxPopover: NSView {
    private let list = PickListView()
    private var items: [JSON] = []
    private weak var panel: PopupPanel?

    static func show(from view: NSView, in main: MainWindowController) {
        let v = InboxPopover(frame: NSRect(x: 0, y: 0, width: 400, height: 440))
        let p = PopupPanel(content: v, size: v.frame.size)
        v.panel = p
        p.show(below: view.bounds, of: view)
        if let win = view.window { let r = win.convertToScreen(view.convert(view.bounds, to: nil)); p.setFrameOrigin(NSPoint(x: r.maxX + 8, y: r.maxY - v.frame.height)) }
        Task { await v.load() }
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        let title = NSTextField.label(tr("inbox.title"), font: Theme.font(14, .semibold))
        title.frame = NSRect(x: 14, y: frame.height - 34, width: 200, height: 20)
        addSubview(title)
        let all = TextButton(tr("inbox.readAll")) { [weak self] in
            Task { _ = try? await API.post("/api/notifications/read", ["all": true]); await self?.load(); await Workspaces.shared.session?.loadSide() }
        }
        all.font = Theme.font(12.5)
        all.frame = NSRect(x: frame.width - 100, y: frame.height - 38, width: 90, height: 28)
        addSubview(all)
        list.frame = NSRect(x: 0, y: 0, width: frame.width, height: frame.height - 44)
        list.list.rowH = 44
        addSubview(list)
        list.list.onPick = { [weak self] it in self?.open(it) }
    }
    required init?(coder: NSCoder) { fatalError() }

    private func load() async {
        items = (try? await API.get("/api/notifications", ["limit": "50"]))?["items"].arrayValue ?? []
        if !Users.loaded { await Users.load() }
        list.list.emptyText = tr("inbox.empty")
        list.list.items = items.map { n in
            let who = n["actor_name"].string ?? Users.name(n["actor_id"].str)
            let key = "inbox." + n["kind"].str
            let title = L10n.has(key) ? tr(key, ["name": who, "role": tr("roles." + n["data"]["role"].str)]) : n["kind"].str
            return PickItem(id: n["id"].str, title: (n["read_at"].isNull ? "● " : "") + title, subtitle: n["page_title"].string ?? n["data"]["page_title"].str, icon: n["kind"].str == "share" ? "share" : (n["kind"].str == "comment" ? "comment" : "at"), payload: n)
        }
        list.needsLayout = true
    }

    private func open(_ it: PickItem) {
        let n = it.payload
        Task { _ = try? await API.post("/api/notifications/read", ["ids": [JSON(it.id)]]); await Workspaces.shared.session?.loadSide() }
        panel?.dismiss()
        let pid = n["page_id"].string ?? n["data"]["page_id"].str
        if !pid.isEmpty { LemonNoteApp.delegate?.main?.workbench.openPage(pid, block: n["data"]["block_id"].string) }
    }
}

/// 移动到（选一个目标页面或空间根）。
enum MovePicker {
    static func show(page: String, in main: MainWindowController?) {
        guard let main, let s = Workspaces.shared.session else { return }
        let anchor = main.workbench.activePage ?? main.window?.contentView
        guard let v = anchor else { return }
        // 不能移到自己或自己的子孙里
        func isDescendant(_ m: PageMeta) -> Bool {
            var p = m.id
            while !p.isEmpty { if p == page { return true }; p = s.meta(p)?.parentID ?? "" }
            return false
        }
        PagePicker.show(from: v, rect: NSRect(x: v.bounds.midX - 180, y: 60, width: 1, height: 1), filter: { !$0.isDatabase && !isDescendant($0) }) { target in
            guard let target else { return }
            Task {
                do { try await s.move(page, space: s.meta(target)?.spaceID ?? s.currentSpace, parent: target); Toast.success(tr("mac.move.done"), in: main.window) } catch { Toast.error(error, in: main.window) }
            }
        }
    }
}

extension PageViewController {
    /// 整页重新载入（恢复历史版本、插入模板后）。
    func reloadAll() async {
        if let e = editor { await e.flush() }
        resetEditor()
        await load()
    }
}
