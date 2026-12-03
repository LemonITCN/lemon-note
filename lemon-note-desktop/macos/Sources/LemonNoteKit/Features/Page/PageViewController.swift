import AppKit

/// 页面（§14.4「页面」）：顶栏（面包屑 · 保存与同步状态 · 协作者头像 · 分享 · 评论 · 书签 · 历史 · …）、封面、图标、标题、属性、正文编辑器；
/// 数据库页面显示数据库视图；数据库行显示行属性。查找替换（Cmd+F）在内容区右上角。
final class PageViewController: FlippedView, TabContent, NSTextViewDelegate {
    let tab: TabItem
    var pageID: String { tab.target }
    private(set) var data: JSON = .null
    private(set) var editor: PageEditorView?
    private var database: DatabaseView?
    private let topBar = PageTopBar()
    private let scroll = NSScrollView()
    private let header = PageHeaderView()
    private var banner: PageBanner?
    private var findBar: FindBar?
    private var loading = true
    private var errorText = ""
    private var titleTimer: Task<Void, Never>?
    private var scrollObserver: Any?
    private var syncState = "saved"

    var spaceID: String { data["page"]["space_id"].str }
    var role: String { data["role"].str }
    var flags: JSON { data["flags"] }
    var titleText: String { header.title }
    var isDatabase: Bool { data["page"]["kind"].str == "database" }
    var canEdit: Bool { roleAtLeast(role, "editor") && !flags["locked"].boolValue && data["page"]["trashed_at"].isNull }
    var canComment: Bool { roleAtLeast(role, "commenter") }

    init(tab: TabItem) {
        self.tab = tab
        super.init(frame: .zero)
        addSubview(topBar)
        topBar.page = self
        scroll.drawsBackground = true
        scroll.backgroundColor = Palette.color("bg")
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.scrollerStyle = .overlay
        scroll.contentView.postsBoundsChangedNotifications = true
        addSubview(scroll)
        header.page = self
        scrollObserver = NotificationCenter.default.addObserver(forName: NSView.boundsDidChangeNotification, object: scroll.contentView, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.editor?.updateVisible()
                self?.scrolled()
            }
        }
        Workspaces.shared.event.on(self) { [weak self] msg in self?.remote(msg) }
        Workspaces.shared.externalChange.on(self) { [weak self] p in
            guard let self, p["pages"].stringArray.contains(self.pageID) else { return }
            self.showBanner(tr("mac.page.reloadedFromDisk"), kind: "info")
            Task { await self.load() }
        }
        Workspaces.shared.session?.pageChanged.on(self) { [weak self] m in
            guard let self, m.id == self.pageID || self.data["breadcrumbs"].arrayValue.contains(where: { $0["id"].str == m.id }) else { return }
            if m.id == self.pageID, !self.header.isEditingTitle { self.header.title = m.title }
            self.topBar.update()
        }
        ResourceCounter.shared.inc("page_view")
        Task { await load() }
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("page_view") }

    // MARK: TabContent

    func saveState() {
        tab.state["scroll"] = JSON(Double(scroll.contentView.bounds.minY))
        if let e = editor { tab.state["sel"] = e.currentSelection() }
    }

    func teardown() {
        if let o = scrollObserver { NotificationCenter.default.removeObserver(o); scrollObserver = nil }
        titleTimer?.cancel()
        if header.title != data["page"]["title"].str, !data.isNull { let t = header.title; let id = pageID; Task { _ = try? await API.patch("/api/pages/\(id)", ["title": JSON(t)]) } }
        Workspaces.shared.event.off(self)
        Workspaces.shared.externalChange.off(self)
        Workspaces.shared.session?.pageChanged.off(self)
        if let e = editor {
            let ed = e
            Task { await ed.flush(); ed.teardown() }
            e.page = nil
        }
        database?.teardown()
        findBar?.removeFromSuperview()
        header.teardown()
        scroll.documentView = nil
        editor = nil
        database = nil
    }

    func focusContent() {
        if header.title.isEmpty && canEdit { header.focusTitle() } else { window?.makeFirstResponder(editor) }
    }

    func flush() { if let e = editor { Task { await e.flush() } } }

    // MARK: 加载

    func load() async {
        do {
            let r = try await API.get("/api/pages/\(pageID)")
            apply(r)
            _ = try? await API.post("/api/pages/\(pageID)/visit")
        } catch let e as CoreError {
            loading = false
            errorText = e.status == 404 ? tr("page.notFound") : (e.code == "not_cached" ? tr("errors.not_cached") : Self.errorString(e))
            needsDisplay = true
            topBar.update()
        } catch {
            loading = false
            errorText = Self.errorString(error)
            needsDisplay = true
        }
    }

    static func errorString(_ e: Error) -> String { LemonNoteKit.errorText(e) }

    private func apply(_ r: JSON) {
        let first = data.isNull
        data = r
        loading = false
        errorText = ""
        let p = r["page"]
        tab.title = p["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")
        tab.icon = p["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? (p["kind"].str == "database" ? "database" : "page")
        (superview as? TabGroupView)?.tabUpdated()
        Workspaces.shared.session?.upsert(p)
        header.configure(r)
        topBar.update()
        if !p["trashed_at"].isNull { showBanner(tr("page.trashed"), kind: "trash") } else if banner?.kind == "trash" { banner?.removeFromSuperview(); banner = nil }
        if isDatabase {
            if database == nil {
                let d = DatabaseView(databaseID: pageID, editable: canEdit, full: true)
                d.header = header
                database = d
                scroll.documentView = d
            }
            database?.editable = canEdit
        } else if first || editor == nil {
            let e = PageEditorView(pageID: pageID, blocks: r["blocks"].arrayValue, editable: canEdit)
            e.page = self
            e.header = header
            e.sync.onState = { [weak self] st in self?.setSaveState(st) }
            e.sync.onConflict = { [weak self] in Toast.show(tr("page.structConflict"), in: self?.window) }
            editor = e
            applyFlags()
            scroll.documentView = e
            e.frame = NSRect(x: 0, y: 0, width: scroll.contentSize.width, height: 400)
            e.autoresizingMask = [.width]
            layoutContent()
            // 恢复滚动位置与选区（标签切回来时）
            if let y = tab.state["scroll"].double { scroll.contentView.scroll(to: NSPoint(x: 0, y: y)); scroll.reflectScrolledClipView(scroll.contentView) }
            e.updateVisible()
            if let b = tab.state["block"].string { e.reveal(block: b, flash: true) } else if tab.state["sel"].isObject { e.restoreSelection(tab.state["sel"]) }
            if tab.focusTitle || (p["title"].str.isEmpty && canEdit && r["blocks"].arrayValue.isEmpty) { tab.focusTitle = false; header.focusTitle() }
        } else {
            editor?.editable = canEdit
            applyFlags()
        }
        LemonNoteApp.delegate?.main?.rightPanel.pageLoaded(self)
        needsLayout = true
    }

    private func applyFlags() {
        guard let e = editor else { return }
        e.fontFamily = flags["font"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "default"
        e.smallText = flags["small_text"].boolValue
        e.editable = canEdit
        header.editable = canEdit
        layoutContent()
    }

    var fullWidth: Bool { flags["full_width"].bool ?? (isDatabase || ClientSettings.shared.defaultFullWidth) }

    // MARK: 布局（内容宽 708 居中；全宽时两侧各 96，§14.3）

    override func layout() {
        super.layout()
        topBar.frame = NSRect(x: 0, y: 0, width: bounds.width, height: Theme.topBarHeight)
        var y = Theme.topBarHeight
        if let b = banner { b.frame = NSRect(x: 0, y: y, width: bounds.width, height: 34); y += 34 }
        scroll.frame = NSRect(x: 0, y: y, width: bounds.width, height: max(0, bounds.height - y))
        if let f = findBar { f.frame = NSRect(x: bounds.width - f.frame.width - 24, y: y + 8, width: f.frame.width, height: f.frame.height) }
        layoutContent()
    }

    private func layoutContent() {
        let w = scroll.contentSize.width
        let cw: CGFloat
        let cx: CGFloat
        if fullWidth { cx = Theme.fullWidthMargin; cw = max(300, w - Theme.fullWidthMargin * 2) } else {
            cw = min(Theme.pageWidth, max(300, w - 96 * 2))
            cx = max(48, (w - cw) / 2)
        }
        header.contentX = cx
        header.contentWidth = cw
        let hh = header.measure(width: w)
        if let e = editor {
            e.contentX = cx
            e.contentWidth = cw
            if abs(e.frame.width - w) > 0.5 { e.setFrameSize(NSSize(width: w, height: e.frame.height)) }
            e.setHeaderHeight(hh)
            e.needsLayout = true
        }
        if let d = database {
            d.contentX = cx
            d.contentWidth = cw
            d.headerHeight = hh
            if abs(d.frame.width - w) > 0.5 { d.setFrameSize(NSSize(width: w, height: d.frame.height)) }
            d.needsLayout = true
        }
    }

    func headerChanged() { layoutContent() }

    override func draw(_ dirtyRect: NSRect) {
        Palette.color("bg").setFill()
        dirtyRect.fill()
        if !errorText.isEmpty {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(15), .foregroundColor: Palette.color("text-2")]
            let s = (errorText as NSString).size(withAttributes: a)
            (errorText as NSString).draw(at: NSPoint(x: (bounds.width - s.width) / 2, y: 140), withAttributes: a)
        }
    }

    // MARK: 标题、属性、封面、图标

    func titleChanged(_ t: String) {
        tab.title = t.isEmpty ? tr("common.untitled") : t
        (superview as? TabGroupView)?.tabUpdated()
        titleTimer?.cancel()
        let id = pageID
        titleTimer = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: 500_000_000)
            if Task.isCancelled { return }
            do {
                let r = try await API.patch("/api/pages/\(id)", ["title": JSON(t)])
                self?.data["page"]["title"] = r["page"]["title"]
                if var m = Workspaces.shared.session?.meta(id) { m.title = t; Workspaces.shared.session?.upsert(["id": JSON(id), "title": JSON(t), "icon": JSON(m.icon), "kind": JSON(m.kind), "space_id": JSON(m.spaceID), "parent_id": JSON(m.parentID), "database_id": JSON(m.databaseID)]) }
            } catch { Toast.error(error, in: self?.window) }
        }
    }

    func titleReturn() { editor?.focusStart() }

    func focusTitle(atEnd: Bool) { header.focusTitle() }

    func patch(_ body: JSON) {
        Task {
            do {
                let r = try await API.patch("/api/pages/\(pageID)", body)
                data["page"] = r["page"]
                if !r["flags"].isNull { data["flags"] = r["flags"] }
                if !r["props"].isNull { data["props"] = r["props"] }
                header.configure(data)
                applyFlags()
                topBar.update()
                tab.icon = r["page"]["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? (isDatabase ? "database" : "page")
                (superview as? TabGroupView)?.tabUpdated()
                Workspaces.shared.session?.upsert(r["page"])
                layoutContent()
            } catch { Toast.error(error, in: window) }
        }
    }

    func setFlag(_ k: String, _ v: JSON) {
        var f = flags.isObject ? flags : [:]
        f[k] = v
        patch(["flags": f])
    }

    func toggleFlag(_ k: String) {
        if k == "full_width" { setFlag(k, JSON(!fullWidth)); return }
        setFlag(k, JSON(!flags[k].boolValue))
    }

    // MARK: 远端

    private func remote(_ msg: JSON) {
        let d = msg["data"]
        switch msg["type"].str {
        case "vault.conflict":
            // 读回外部改动时与引擎内容冲突（§7.3）：合并结果已写回，提示一下
            guard d["page_id"].str == pageID else { return }
            showBanner(tr("mac.page.vaultConflict"), kind: "warning")
        case "page":
            guard d["meta"]["id"].str == pageID else { return }
            if !header.isEditingTitle { header.title = d["meta"]["title"].str }
            data["page"]["title"] = d["meta"]["title"]
            data["page"]["icon"] = d["meta"]["icon"]
            data["page"]["updated_at"] = d["meta"]["updated_at"]
            if !d["meta"]["trashed_at"].isNull && d["origin"].isNull { data["page"]["trashed_at"] = d["meta"]["trashed_at"]; showBanner(tr("page.trashed"), kind: "trash") }
            topBar.update()
        case "page_props", "flags":
            guard d["id"].str == pageID || d["page_id"].str == pageID else { return }
            Task { await reloadMeta() }
        default: break
        }
    }

    private func reloadMeta() async {
        guard let r = try? await API.get("/api/pages/\(pageID)") else { return }
        data["page"] = r["page"]; data["flags"] = r["flags"]; data["props"] = r["props"]
        header.configure(data)
        applyFlags()
        topBar.update()
    }

    // MARK: 横条（回收站、外部改动、冲突）

    func showBanner(_ text: String, kind: String) {
        banner?.removeFromSuperview()
        let b = PageBanner(text: text, kind: kind)
        if kind == "trash" {
            b.addAction(tr("page.restore")) { [weak self] in self?.restorePage() }
            b.addAction(tr("page.deleteForever")) { [weak self] in self?.purgePage() }
        } else {
            b.addAction(tr("common.close")) { [weak self] in self?.banner?.removeFromSuperview(); self?.banner = nil; self?.needsLayout = true }
        }
        addSubview(b)
        banner = b
        needsLayout = true
    }

    private func restorePage() {
        Task {
            do {
                try await API.post("/api/pages/\(pageID)/restore")
                banner?.removeFromSuperview(); banner = nil
                try? await Workspaces.shared.session?.loadTree(spaceID, force: true)
                editor?.teardown(); editor = nil
                data = .null
                await load()
            } catch { Toast.error(error, in: window) }
        }
    }

    private func purgePage() {
        Task {
            guard await Dialogs.confirm(tr("page.deleteForever"), message: tr("trash.confirmDelete"), ok: tr("page.deleteForever"), danger: true, in: window) else { return }
            do { try await API.del("/api/trash/\(pageID)"); LemonNoteApp.delegate?.main?.workbench.pageTrashed(pageID) } catch { Toast.error(error, in: window) }
        }
    }

    // MARK: 顶栏动作

    func toggleBookmark() {
        guard let s = Workspaces.shared.session else { return }
        let on = s.isFavorite(pageID)
        Task { try? await s.setFavorite(pageID, !on); topBar.update() }
    }

    func copyLink() {
        Clipboard.copy("lemon://page/\(pageID)")
        Toast.success(tr("common.copied"), in: window)
    }

    func showHistory() { HistoryWindow.show(page: self) }
    func showShare() { ShareSheet.show(pageID: pageID, title: titleText, role: role, in: window) }
    func showMoveTo() { MovePicker.show(page: pageID, in: LemonNoteApp.delegate?.main) }

    func duplicatePage() {
        guard let s = Workspaces.shared.session else { return }
        Task {
            do { let m = try await s.duplicate(pageID); LemonNoteApp.delegate?.main?.workbench.openPage(m.id) } catch { Toast.error(error, in: window) }
        }
    }

    func trashPage() {
        Task {
            guard let s = Workspaces.shared.session, await Dialogs.confirm(tr("page.moveToTrash"), message: titleText.isEmpty ? tr("common.untitled") : titleText, ok: tr("page.moveToTrash"), danger: true, in: window) else { return }
            do {
                try await s.trash(pageID)
                LemonNoteApp.delegate?.main?.workbench.pageTrashed(pageID)
            } catch { Toast.error(error, in: window) }
        }
    }

    func addPageToChat() {
        LemonNoteApp.delegate?.main?.addToChat(["kind": JSON(isDatabase ? "database" : "page"), "id": JSON(pageID), "title": JSON(titleText), "icon": JSON(data["page"]["icon"].str)])
    }

    func addComment(from v: LeafTextView) {
        let r = v.selectedRange()
        guard r.length > 0 else { return }
        let quote = (v.string as NSString).substring(with: r)
        LemonNoteApp.delegate?.main?.showRightPanel("comments")
        LemonNoteApp.delegate?.main?.rightPanel.startComment(page: pageID, quote: quote, block: v.blockID) { [weak self] threadID in
            guard let self, let e = self.editor else { return }
            Task { await e.apply("toggle_mark", args: ["mark": "comment", "attrs": ["threadId": JSON(threadID)]], sel: EditFallback.textSel(v.blockID, v.leafIndex, r.location, NSMaxRange(r))) }
        }
    }

    func moreMenu() -> NSMenu {
        let f = flags
        let m = NSMenu(items: [])
        let editable = roleAtLeast(role, "editor")
        m.addItem(menuItem(tr("page.fullWidth"), icon: "full-width", enabled: editable, checked: fullWidth) { [weak self] in self?.toggleFlag("full_width") })
        m.addItem(menuItem(tr("page.smallText"), icon: "small-text", enabled: editable, checked: f["small_text"].boolValue) { [weak self] in self?.toggleFlag("small_text") })
        m.heading(tr("page.font"))
        for (k, l) in [("default", "page.fontDefault"), ("serif", "page.fontSerif"), ("mono", "page.fontMono")] {
            let cur = f["font"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "default"
            m.addItem(menuItem(tr(l), icon: "font", enabled: editable, checked: cur == k) { [weak self] in self?.setFlag("font", JSON(k)) })
        }
        m.addItem(.separator())
        m.addItem(menuItem(f["locked"].boolValue ? tr("page.unlock") : tr("page.lock"), icon: f["locked"].boolValue ? "unlock" : "lock", enabled: editable) { [weak self] in self?.toggleFlag("locked") })
        m.addItem(menuItem(tr("page.history"), icon: "history") { [weak self] in self?.showHistory() })
        m.addItem(menuItem(tr("editor.addToChat"), icon: "assistant") { [weak self] in self?.addPageToChat() })
        m.addItem(menuItem(tr("page.copyLink"), icon: "link") { [weak self] in self?.copyLink() })
        m.addItem(menuItem(tr("mac.menu.copyMarkdown"), icon: "markdown") { [weak self] in
            guard let e = self?.editor else { return }
            e.copyBlocks(e.blocks.map { $0.id }, cut: false)
            Toast.success(tr("common.copied"), in: self?.window)
        })
        m.addItem(menuItem(tr("io.export"), icon: "download") { [weak self] in guard let self else { return }; ExportSheet.show(page: self.pageID, title: self.titleText, in: self.window) })
        m.addItem(menuItem(tr("io.import"), icon: "upload", enabled: canEdit) { [weak self] in guard let self else { return }; ImportSheet.show(parent: self.pageID, in: self.window) })
        m.addItem(menuItem(tr("mac.cmd.insert_template"), icon: "template", enabled: canEdit) { [weak self] in guard let self, let main = LemonNoteApp.delegate?.main else { return }; TemplatePicker.show(insertInto: self, in: main) })
        if Workspaces.shared.active?.isVault == true {
            m.addItem(menuItem(tr("mac.file.reveal"), icon: "folder") { [weak self] in guard let self else { return }; Task { _ = try? await Core.shared.call("ws.reveal", ["ws": JSON(Workspaces.shared.activeID), "page_id": JSON(self.pageID)]) } })
            m.addItem(menuItem(tr("mac.file.openDefault"), icon: "external-link") { [weak self] in guard let self else { return }; Task { _ = try? await Core.shared.call("ws.open_external", ["ws": JSON(Workspaces.shared.activeID), "page_id": JSON(self.pageID)]) } })
        }
        if canEdit {
            m.addItem(.separator())
            m.addItem(menuItem(tr("page.duplicate"), icon: "duplicate") { [weak self] in self?.duplicatePage() })
            m.addItem(menuItem(tr("page.moveTo"), icon: "move") { [weak self] in self?.showMoveTo() })
            m.addItem(menuItem(tr("page.moveToTrash"), icon: "trash", danger: true) { [weak self] in self?.trashPage() })
        }
        m.addItem(.separator())
        let words = editor.map { e in e.blocks.reduce(0) { $0 + WordCount.count(PM.allText($1.json)).words } } ?? 0
        m.addItem(menuItem(tr("mac.page.words", ["n": String(words)]), enabled: false))
        m.addItem(menuItem(tr("page.lastEdited") + " " + Fmt.relative(data["page"]["updated_at"].double ?? 0), enabled: false))
        return m
    }

    // MARK: 查找替换（客户端专属，§14.4）

    private var findHits: [(String, Int, NSRange)] = []
    private var findIndex = 0

    func showFind(replace: Bool) {
        if findBar == nil {
            let f = FindBar()
            f.onChange = { [weak self] q, cs in self?.runFind(q, caseSensitive: cs) }
            f.onStep = { [weak self] d in self?.findStep(d) }
            f.onReplace = { [weak self] all, text in self?.replace(all: all, with: text) }
            f.onClose = { [weak self] in self?.closeFind() }
            addSubview(f)
            findBar = f
        }
        findBar?.setReplace(replace && canEdit)
        needsLayout = true
        layoutSubtreeIfNeeded()
        findBar?.focus()
    }

    private func runFind(_ q: String, caseSensitive: Bool) {
        findHits = editor?.find(q, caseSensitive: caseSensitive) ?? []
        findIndex = 0
        editor?.showFindResults(findHits, current: findHits.isEmpty ? nil : 0)
        findBar?.setCount(findHits.isEmpty ? 0 : 1, findHits.count)
    }

    func findStep(_ d: Int) {
        guard !findHits.isEmpty else { return }
        findIndex = (findIndex + d + findHits.count) % findHits.count
        editor?.showFindResults(findHits, current: findIndex)
        findBar?.setCount(findIndex + 1, findHits.count)
    }

    private func replace(all: Bool, with text: String) {
        guard let e = editor, !findHits.isEmpty else { return }
        if all {
            // 从后往前替换，前面的偏移不受影响
            for h in findHits.reversed() { e.replace(h, with: text) }
        } else {
            e.replace(findHits[findIndex], with: text)
        }
        runFind(findBar?.query ?? "", caseSensitive: findBar?.caseSensitive ?? false)
    }

    private func closeFind() {
        editor?.showFindResults([], current: nil)
        findBar?.removeFromSuperview()
        findBar = nil
        findHits = []
    }

    func reveal(block: String) { editor?.reveal(block: block, flash: true) }

    /// 丢掉当前编辑器（重新载入前）。
    func resetEditor() {
        editor?.teardown()
        editor?.page = nil
        editor = nil
        scroll.documentView = nil
        data = .null
    }

    // MARK: 给右侧面板与协作者

    func contentChanged() { LemonNoteApp.delegate?.main?.rightPanel.contentChanged(self) }
    func selectionChanged() {}
    private func scrolled() { LemonNoteApp.delegate?.main?.rightPanel.scrolled(self) }

    func updateCollaborators(_ cursors: [String: JSON]) { topBar.setCollaborators(cursors.values.map { $0["state"] }) }

    func setSaveState(_ s: String) { syncState = s; topBar.update() }
    var saveLabel: String {
        switch syncState {
        case "saving": return tr("mac.page.saving")
        case "error": return tr("mac.page.saveFailed")
        case "offline": return tr("mac.page.savedOffline")
        default: return ""
        }
    }
}

/// 字数统计（同 Obsidian：中日韩按字计、其他按词计）。
enum WordCount {
    static func count(_ s: String) -> (words: Int, chars: Int) {
        var words = 0
        var inWord = false
        for u in s.unicodeScalars {
            if (0x4E00...0x9FFF).contains(u.value) || (0x3040...0x30FF).contains(u.value) || (0xAC00...0xD7AF).contains(u.value) {
                words += 1; inWord = false
            } else if CharacterSet.alphanumerics.contains(u) {
                if !inWord { words += 1; inWord = true }
            } else { inWord = false }
        }
        return (words, s.count)
    }
}

/// 页面顶部横条（回收站、从磁盘重新载入、冲突）。
final class PageBanner: ColorView {
    let kind: String
    private let stack = NSStackView()
    init(text: String, kind: String) {
        self.kind = kind
        super.init(frame: .zero)
        color = kind == "trash" ? Palette.color("danger") : Palette.color("accent-soft")
        let l = NSTextField.label(text, font: Theme.font(13.5), color: kind == "trash" ? .white : Palette.color("text"))
        stack.orientation = .horizontal
        stack.spacing = 10
        stack.addArrangedSubview(l)
        let wrap = NSStackView(views: [spacer(), stack, spacer()])
        wrap.distribution = .equalCentering
        pin(wrap, insets: NSEdgeInsets(top: 3, left: 12, bottom: 3, right: 12))
    }
    required init?(coder: NSCoder) { fatalError() }
    func addAction(_ title: String, _ fn: @escaping () -> Void) {
        let b = Button(title: title, handler: fn)
        b.controlSize = .small
        stack.addArrangedSubview(b)
    }
}
