import AppKit

/// 右侧面板（§13.3）：大纲 / 反向链接（含出链、未链接提及）/ 标签 / 局部图谱 / 评论 / 页面信息，分标签切换；跟随当前页面。
/// 只有当前标签的内容存活；面板收起时内容全部释放（§14.8）。
final class RightPanel: ColorView {
    weak var main: MainWindowController?
    private(set) var current = ClientSettings.shared.ui("right_tab").string ?? "outline"
    private var pageID = ""
    private weak var page: PageViewController?
    private let tabsBar = FlippedView()
    private var tabButtons: [String: GhostIconButton] = [:]
    private var content: RightContent?
    private var pendingComment: (String, String, String, (String) -> Void)?
    static let tabs: [(String, String, String)] = [("outline", "toc", "mac.cmd.outline"), ("backlinks", "link", "mac.cmd.backlinks"), ("tags", "tags", "mac.panel.tags"),
                                                   ("graph", "graph", "mac.cmd.local_graph"), ("comments", "comment", "comments.title"), ("info", "info", "mac.cmd.page_info")]

    init() {
        super.init(frame: .zero)
        color = Palette.color("bg")
        borderColor = Palette.color("border")
        borderEdges = .minX
        addSubview(tabsBar)
        for (k, icon, label) in Self.tabs {
            let b = GhostIconButton(icon, size: 16, tooltip: tr(label)) { [weak self] in self?.select(k) }
            tabButtons[k] = b
            tabsBar.addSubview(b)
        }
    }
    required init?(coder: NSCoder) { fatalError() }

    override func layout() {
        super.layout()
        tabsBar.frame = NSRect(x: 0, y: 0, width: bounds.width, height: Theme.tabBarHeight + 8)
        var x: CGFloat = 10
        for (k, _, _) in Self.tabs { tabButtons[k]?.frame = NSRect(x: x, y: 8, width: 30, height: 28); x += 34 }
        content?.frame = NSRect(x: 0, y: Theme.tabBarHeight + 8, width: bounds.width, height: max(0, bounds.height - Theme.tabBarHeight - 8))
        if !emptyHint.isHidden { emptyHint.frame = NSRect(x: 16, y: Theme.tabBarHeight + 60, width: bounds.width - 32, height: 20) }
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        Palette.color("border").setFill()
        NSRect(x: 0, y: Theme.tabBarHeight + 7, width: bounds.width, height: 1).fill()
    }

    private lazy var emptyHint: NSTextField = {
        let l = NSTextField.label(tr("mac.right.noPage"), font: Theme.font(13), color: Palette.color("text-3"))
        l.alignment = .center
        l.isHidden = true
        addSubview(l)
        return l
    }()

    func reset() { pageID = ""; page = nil; rebuild() }

    func select(_ tab: String) {
        current = tab
        ClientSettings.shared.setUI("right_tab", JSON(tab))
        rebuild()
    }

    /// 当前标签换了页面。
    func follow(page id: String) {
        guard id != pageID else { return }
        pageID = id
        page = nil
        rebuild()
    }

    func pageLoaded(_ p: PageViewController) {
        guard p.pageID == pageID || pageID.isEmpty else { return }
        pageID = p.pageID
        page = p
        content?.pageUpdated(p)
    }

    func contentChanged(_ p: PageViewController) { if p.pageID == pageID { page = p; content?.pageUpdated(p) } }
    func scrolled(_ p: PageViewController) { if p.pageID == pageID { (content as? OutlineContent)?.highlightCurrent() } }

    func startComment(page: String, quote: String, block: String, _ done: @escaping (String) -> Void) {
        pendingComment = (page, quote, block, done)
        if current != "comments" { select("comments") } else { (content as? CommentsContent)?.startDraft(quote: quote, block: block, done) }
    }

    private func rebuild() {
        tabButtons.forEach { $0.value.isOn = $0.key == current }
        content?.teardown()
        content?.removeFromSuperview()
        content = nil
        emptyHint.isHidden = true
        // 当前标签不是页面（图谱、文件）时跟随分屏里其他组正显示的页面
        if pageID.isEmpty, let p = main?.workbench.groups.compactMap({ $0.content as? PageViewController }).first { pageID = p.pageID; page = p }
        guard main?.shell.rightOpen == true, !pageID.isEmpty else {
            emptyHint.isHidden = main?.shell.rightOpen != true
            needsLayout = true
            return
        }
        let c: RightContent
        switch current {
        case "backlinks": c = LinksContent(pageID: pageID)
        case "tags": c = TagsContent(pageID: pageID)
        case "graph": c = LocalGraphContent(pageID: pageID)
        case "comments":
            let cc = CommentsContent(pageID: pageID, canComment: page?.canComment ?? true)
            if let pc = pendingComment, pc.0 == pageID { cc.startDraft(quote: pc.1, block: pc.2, pc.3) }
            pendingComment = nil
            c = cc
        case "info": c = InfoContent(pageID: pageID)
        default: c = OutlineContent(pageID: pageID)
        }
        content = c
        addSubview(c)
        if let p = page ?? (main?.workbench.activePage?.pageID == pageID ? main?.workbench.activePage : nil) { page = p; c.pageUpdated(p) }
        needsLayout = true
    }
}

/// 右侧面板一个标签的内容：竖排的行（滚动）。
class RightContent: NSView {
    let pageID: String
    let scroll = NSScrollView()
    let stack = NSStackView()

    init(pageID: String) {
        self.pageID = pageID
        super.init(frame: .zero)
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 2
        stack.edgeInsets = NSEdgeInsets(top: 8, left: 10, bottom: 16, right: 10)
        let doc = FlippedView()
        doc.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([stack.topAnchor.constraint(equalTo: doc.topAnchor), stack.leadingAnchor.constraint(equalTo: doc.leadingAnchor),
                                     stack.trailingAnchor.constraint(equalTo: doc.trailingAnchor), stack.bottomAnchor.constraint(equalTo: doc.bottomAnchor)])
        doc.translatesAutoresizingMaskIntoConstraints = false
        scroll.documentView = doc
        doc.widthAnchor.constraint(equalTo: scroll.contentView.widthAnchor).isActive = true
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.frame = bounds
        scroll.autoresizingMask = [.width, .height]
        addSubview(scroll)
        ResourceCounter.shared.inc("right_content")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("right_content") }

    func pageUpdated(_ p: PageViewController) {}
    func teardown() {}

    func clear() { stack.arrangedSubviews.forEach { $0.removeFromSuperview() } }

    func add(_ v: NSView) {
        stack.addArrangedSubview(v)
        v.translatesAutoresizingMaskIntoConstraints = false
        v.widthAnchor.constraint(equalTo: stack.widthAnchor, constant: -20).isActive = true
    }

    func heading(_ s: String, count: Int? = nil) {
        let l = NSTextField.label(s + (count.map { "  \($0)" } ?? ""), font: Theme.font(12, .medium), color: Palette.color("text-3"))
        let wrap = FlippedView()
        wrap.addSubview(l)
        l.frame = NSRect(x: 6, y: 10, width: 260, height: 16)
        wrap.heightAnchor.constraint(equalToConstant: 30).isActive = true
        add(wrap)
    }

    func empty(_ s: String) { add(NSTextField.wrapping(s, font: Theme.font(13), color: Palette.color("text-3"), width: 260)) }

    func row(_ title: String, icon: String, sub: String = "", indent: CGFloat = 0, _ fn: @escaping () -> Void) -> SidebarRow {
        let r = SidebarRow(icon: icon, title: title, onClick: fn)
        r.titleColor = Palette.color("text")
        r.toolTip = sub.nilIfEmpty
        r.heightAnchor.constraint(equalToConstant: Theme.rowHeight).isActive = true
        if indent > 0 {
            let w = FlippedView()
            w.addSubview(r)
            r.translatesAutoresizingMaskIntoConstraints = false
            NSLayoutConstraint.activate([r.leadingAnchor.constraint(equalTo: w.leadingAnchor, constant: indent), r.trailingAnchor.constraint(equalTo: w.trailingAnchor),
                                         r.topAnchor.constraint(equalTo: w.topAnchor), r.bottomAnchor.constraint(equalTo: w.bottomAnchor)])
            add(w)
        } else { add(r) }
        return r
    }

    func snippet(_ s: String, _ fn: @escaping () -> Void) {
        let b = HoverButton()
        b.onClick = fn
        let l = NSTextField.wrapping(s, font: Theme.font(12.5), color: Palette.color("text-2"), width: 250)
        l.isSelectable = false
        b.addSubview(l)
        l.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([l.leadingAnchor.constraint(equalTo: b.leadingAnchor, constant: 32), l.trailingAnchor.constraint(equalTo: b.trailingAnchor, constant: -6),
                                     l.topAnchor.constraint(equalTo: b.topAnchor, constant: 3), l.bottomAnchor.constraint(equalTo: b.bottomAnchor, constant: -3)])
        add(b)
    }

    func open(_ id: String, block: String? = nil) { LemonNoteApp.delegate?.main?.workbench.openPage(id, newTab: NSEvent.modifierFlags.contains(.command), block: block) }
}

// MARK: - 大纲

final class OutlineContent: RightContent {
    private weak var page: PageViewController?
    private var rows: [(String, SidebarRow)] = []

    override func pageUpdated(_ p: PageViewController) {
        page = p
        clear()
        rows = []
        let hs = p.editor?.headings() ?? []
        if hs.isEmpty { empty(tr("mac.outline.empty")); return }
        let minL = hs.map { $0.0 }.min() ?? 1
        for (l, t, id) in hs {
            let r = row(t.isEmpty ? tr("common.untitled") : t, icon: ["h1", "h2", "h3"][max(0, min(2, l - 1))], indent: CGFloat(l - minL) * 14) { [weak self] in
                self?.page?.editor?.reveal(block: id, flash: true)
            }
            rows.append((id, r))
        }
        highlightCurrent()
    }

    func highlightCurrent() {
        guard let e = page?.editor, let top = e.topVisibleBlock else { return }
        let hs = e.headings()
        let order = e.blocks.map { $0.id }
        guard let ti = order.firstIndex(of: top) else { return }
        let cur = hs.last { (order.firstIndex(of: $0.2) ?? 0) <= ti }?.2
        for (id, r) in rows { r.isActive = id == cur }
    }
}

// MARK: - 反向链接、出链、未链接提及

final class LinksContent: RightContent {
    private var loaded = false

    override func pageUpdated(_ p: PageViewController) {
        guard !loaded else { return }
        loaded = true
        Task { await load() }
    }

    private func load() async {
        clear()
        guard let r = try? await API.get("/api/links/\(pageID)") else {
            empty(tr("mac.links.unavailable"))
            return
        }
        let back = r["backlinks"].arrayValue
        heading(tr("mac.cmd.backlinks"), count: back.count)
        if back.isEmpty { empty(tr("mac.links.noBacklinks")) }
        for g in back {
            let pid = g["page"].str
            _ = row(g["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"), icon: g["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "page", sub: g["path"].str) { [weak self] in self?.open(pid) }
            for b in g["blocks"].arrayValue.prefix(3) { snippet(b["snippet"].str) { [weak self] in self?.open(pid, block: b["id"].str) } }
        }
        let out = r["outgoing"].arrayValue
        heading(tr("mac.links.outgoing"), count: out.count)
        if out.isEmpty { empty(tr("mac.links.noOutgoing")) }
        for o in out {
            let kind = o["kind"].str
            let t = o["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? o["target"].str
            let r = row(t, icon: kind == "unresolved" ? "page-empty" : (kind == "file" ? "paperclip" : "page"), sub: o["path"].str) { [weak self] in
                if kind == "page" { self?.open(o["target"].str) } else if kind == "file" { LemonNoteApp.delegate?.main?.workbench.openFile(o["target"].str, name: t, newTab: true) }
            }
            if kind == "unresolved" { r.titleColor = Palette.color("text-3") }
        }
        let un = r["unlinked"].arrayValue
        heading(tr("mac.links.unlinked"), count: un.count)
        for u in un.prefix(30) {
            let pid = u["page"].str
            snippet(u["snippet"].str) { [weak self] in self?.open(pid, block: u["block"].str) }
        }
    }
}

// MARK: - 标签

final class TagsContent: RightContent {
    private var loaded = false

    override func pageUpdated(_ p: PageViewController) {
        guard !loaded else { return }
        loaded = true
        Task { await load(p) }
    }

    private func load(_ p: PageViewController) async {
        clear()
        // 本页标签（属性 tags + 正文 #标签）
        var mine = Set(p.data["props"]["tags"]["value"].arrayValue.map { $0.str })
        if let e = p.editor { for b in e.blocks { let t = PM.allText(b.json) as NSString; for m in InlineRenderer.tagRegex.matches(in: t as String, range: NSRange(location: 0, length: t.length)) { mine.insert(t.substring(with: m.range(at: 1))) } } }
        heading(tr("mac.tags.thisPage"), count: mine.count)
        if mine.isEmpty { empty(tr("mac.tags.none")) }
        for t in mine.sorted() { _ = row("#" + t, icon: "hash") { if let m = LemonNoteApp.delegate?.main { SearchPanel.show(in: m, query: "#" + t) } } }
        let s = Workspaces.shared.session?.currentSpace ?? ""
        guard let r = try? await API.get("/api/tags", ["space": s]) else { return }
        let tree = r["tags"].arrayValue.isEmpty ? r["tree"].arrayValue : r["tags"].arrayValue
        heading(tr("mac.tags.all"), count: tree.count)
        func walk(_ n: JSON, _ depth: CGFloat) {
            let tag = n["tag"].string ?? n["name"].str
            _ = row((n["name"].string ?? tag) + "  " + String(n["count"].intValue), icon: "hash", indent: depth * 14) { if let m = LemonNoteApp.delegate?.main { SearchPanel.show(in: m, query: "#" + tag) } }
            for c in n["children"].arrayValue { walk(c, depth + 1) }
        }
        for n in tree { walk(n, 0) }
    }
}

// MARK: - 页面信息（字数、字符数、创建修改时间与人，同 Obsidian 字数统计）

final class InfoContent: RightContent {
    override func pageUpdated(_ p: PageViewController) {
        clear()
        var words = 0, chars = 0, blocks = 0
        if let e = p.editor { for b in e.blocks { let c = WordCount.count(PM.allText(b.json)); words += c.words; chars += c.chars; blocks += 1 } }
        let pg = p.data["page"]
        let items: [(String, String)] = [
            (tr("mac.info.words"), String(words)), (tr("mac.info.chars"), String(chars)), (tr("mac.info.blocks"), String(blocks)),
            (tr("mac.info.created"), Fmt.time(pg["created_at"].double ?? 0)), (tr("mac.info.createdBy"), Users.name(pg["created_by"].str)),
            (tr("mac.info.updated"), Fmt.time(pg["updated_at"].double ?? 0)), (tr("mac.info.updatedBy"), Users.name(pg["updated_by"].str)),
            (tr("mac.info.path"), Workspaces.shared.session?.path(of: pageID) ?? ""),
        ]
        for (k, v) in items {
            let r = hstack([NSTextField.label(k, font: Theme.font(13), color: Palette.color("text-2")), spacer(), NSTextField.label(v, font: Theme.font(13), color: Palette.color("text"))], spacing: 8)
            r.edgeInsets = NSEdgeInsets(top: 5, left: 6, bottom: 5, right: 6)
            add(r)
        }
        if !Users.loaded { Task { await Users.load(); pageUpdated(p) } }
    }
}

// MARK: - 评论（段落批注与页面讨论，同网页版 CommentsPanel.vue）

final class CommentsContent: RightContent, NSTextFieldDelegate {
    let canComment: Bool
    private var threads: [JSON] = []
    private var showResolved = false
    private var draft: (String, String, (String) -> Void)?
    private var loaded = false

    init(pageID: String, canComment: Bool) {
        self.canComment = canComment
        super.init(pageID: pageID)
        Workspaces.shared.event.on(self) { [weak self] msg in
            guard let self, msg["type"].str == "comments", msg["data"]["page_id"].str == self.pageID else { return }
            Task { await self.load() }
        }
    }
    required init?(coder: NSCoder) { fatalError() }

    override func teardown() { Workspaces.shared.event.off(self) }

    override func pageUpdated(_ p: PageViewController) {
        guard !loaded else { return }
        loaded = true
        Task { await load() }
    }

    func startDraft(quote: String, block: String, _ done: @escaping (String) -> Void) {
        draft = (quote, block, done)
        render()
    }

    private func load() async {
        guard let r = try? await API.get("/api/pages/\(pageID)/comments", ["resolved": "1"]) else { return }
        threads = r["threads"].arrayValue
        if !Users.loaded { await Users.load() }
        render()
    }

    private func render() {
        clear()
        if let (quote, block, done) = draft {
            heading(tr("comments.add"))
            add(quoteView(quote))
            let f = NSTextField.input("", placeholder: tr("mac.comments.placeholder"))
            add(f)
            add(hstack([Button(title: tr("comments.send"), primary: true) { [weak self] in
                guard let self, !f.stringValue.isEmpty else { return }
                let body = f.stringValue
                Task {
                    do {
                        let r = try await API.post("/api/pages/\(self.pageID)/comments", ["block_id": JSON(block), "anchor": JSON(quote), "body": JSON(body)])
                        done(r["thread"]["id"].string ?? r["thread_id"].str)
                        self.draft = nil
                        await self.load()
                    } catch { Toast.error(error, in: self.window) }
                }
            }, Button(title: tr("common.cancel")) { [weak self] in self?.draft = nil; self?.render() }], spacing: 6))
            window?.makeFirstResponder(f)
        }
        let open = threads.filter { $0["resolved_at"].isNull }
        let resolved = threads.filter { !$0["resolved_at"].isNull }
        heading(tr("comments.title"), count: open.count)
        if open.isEmpty && draft == nil { empty(tr("comments.empty")) }
        for th in open { add(threadView(th)) }
        if canComment {
            let f = NSTextField.input("", placeholder: tr("mac.comments.pagePlaceholder"))
            f.target = self
            f.action = #selector(pageComment(_:))
            add(f)
        }
        if !resolved.isEmpty {
            let t = TextButton((showResolved ? tr("mac.comments.hideResolved") : tr("mac.comments.showResolved")) + "  \(resolved.count)", icon: showResolved ? "chevron-down" : "chevron-right")
            t.onClick = { [weak self] in self?.showResolved.toggle(); self?.render() }
            add(t)
            if showResolved { for th in resolved { add(threadView(th)) } }
        }
    }

    @objc private func pageComment(_ f: NSTextField) {
        let body = f.stringValue
        guard !body.isEmpty else { return }
        Task {
            do { try await API.post("/api/pages/\(pageID)/comments", ["body": JSON(body)]); await load() } catch { Toast.error(error, in: window) }
        }
    }

    private func quoteView(_ s: String) -> NSView {
        let v = ColorView()
        v.color = Palette.color("cb-yellow")
        v.cornerRadius = 4
        let l = NSTextField.wrapping(s, font: Theme.font(12.5), color: Palette.color("text-2"), width: 240)
        v.pin(l, insets: NSEdgeInsets(top: 4, left: 8, bottom: 4, right: 8))
        return v
    }

    private func threadView(_ th: JSON) -> NSView {
        let card = ColorView()
        card.color = Palette.color("bg")
        card.borderColor = Palette.color("border")
        card.cornerRadius = 8
        var views: [NSView] = []
        if !th["anchor"].str.isEmpty { views.append(quoteView(th["anchor"].str)) }
        for c in th["comments"].arrayValue {
            let name = NSTextField.label(Users.name(c["created_by"].str), font: Theme.font(12.5, .semibold))
            let time = NSTextField.label(Fmt.relative(c["created_at"].double ?? 0), font: Theme.font(11.5), color: Palette.color("text-3"))
            var head: [NSView] = [name, time, spacer()]
            if c["created_by"].str == Workspaces.shared.session?.userID {
                head.append(GhostIconButton("edit", size: 12, tooltip: tr("common.edit")) { [weak self] in
                    Task {
                        guard let self, let b = await Dialogs.prompt(tr("common.edit"), value: c["body"].str, in: self.window) else { return }
                        _ = try? await API.patch("/api/comments/\(c["id"].str)", ["body": JSON(b)]); await self.load()
                    }
                })
                head.append(GhostIconButton("trash", size: 12, tooltip: tr("common.delete")) { [weak self] in
                    Task {
                        guard let self, await Dialogs.confirm(tr("comments.deleteTitle"), message: String(c["body"].str.prefix(80)), danger: true, in: self.window) else { return }
                        _ = try? await API.del("/api/comments/\(c["id"].str)"); await self.load()
                    }
                })
            }
            views.append(hstack(head, spacing: 6))
            views.append(NSTextField.wrapping(c["body"].str, font: Theme.font(13.5), width: 240))
        }
        if canComment {
            let reply = NSTextField.input("", placeholder: tr("comments.reply"))
            let tid = th["id"].str
            let t = ClosureTarget { [weak self, weak reply] in
                guard let self, let r = reply, !r.stringValue.isEmpty else { return }
                let body = r.stringValue
                Task { _ = try? await API.post("/api/pages/\(self.pageID)/comments", ["thread_id": JSON(tid), "body": JSON(body)]); await self.load() }
            }
            objc_setAssociatedObject(reply, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
            reply.target = t
            reply.action = #selector(ClosureTarget.fire(_:))
            let resolvedNow = !th["resolved_at"].isNull
            let res = TextButton(resolvedNow ? tr("comments.reopen") : tr("comments.resolve"), icon: resolvedNow ? "undo" : "check") { [weak self] in
                Task { _ = try? await API.post("/api/comment-threads/\(tid)/resolve", ["resolved": JSON(!resolvedNow)]); await self?.load() }
            }
            res.font = Theme.font(12.5)
            views.append(reply)
            views.append(res)
        }
        let v = vstack(views, spacing: 6)
        for x in v.arrangedSubviews { x.translatesAutoresizingMaskIntoConstraints = false; x.widthAnchor.constraint(equalTo: v.widthAnchor).isActive = true }
        card.pin(v, insets: NSEdgeInsets(top: 10, left: 10, bottom: 10, right: 10))
        let wrap = FlippedView()
        wrap.addSubview(card)
        card.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([card.leadingAnchor.constraint(equalTo: wrap.leadingAnchor), card.trailingAnchor.constraint(equalTo: wrap.trailingAnchor),
                                     card.topAnchor.constraint(equalTo: wrap.topAnchor, constant: 4), card.bottomAnchor.constraint(equalTo: wrap.bottomAnchor, constant: -4)])
        return wrap
    }
}

// MARK: - 局部图谱

final class LocalGraphContent: RightContent {
    private let graph = GraphCanvas()

    override init(pageID: String) {
        super.init(pageID: pageID)
        scroll.isHidden = true
        graph.frame = bounds
        graph.autoresizingMask = [.width, .height]
        graph.center = pageID
        addSubview(graph)
        graph.load(scope: "local", pageID: pageID, depth: 2)
    }
    required init?(coder: NSCoder) { fatalError() }
    override func teardown() { graph.teardown() }
}
