import LemonNoteShared
import PhotosUI
import UIKit
import UniformTypeIdentifiers

/// 页面（网页版 PageView.vue，§14.4 页面）：面包屑、协作者头像、评论、书签、历史、更多菜单（全宽 / 小字 / 字体 / 锁定、分享、导出、
/// 复制链接、创建副本、移到回收站、添加到聊天），封面、图标、标题、属性（页面属性 §13.1 或数据库行属性），正文编辑器或数据库视图。
final class PageViewController: UIViewController {
    let pageID: String
    private var focusBlock: String?
    private(set) var data: JSON = .null
    private var editor: EditorController?
    private var dbView: DatabaseView?
    private let loading = UIActivityIndicatorView(style: .medium)
    private let banner = UIStackView()
    private let titleView = UILabel()
    private var title_ = ""
    private var titleTimer: Timer?
    private let avatars = UIStackView()
    private let commentsButton = IconButton("comment", size: 20, label: tr("comments.title"))
    private let saveLabel = UILabel()
    private var commentCount = 0
    private let selectionBar = UIToolbar()
    private weak var headerCell: PageHeaderCell?
    private var headerStrong: PageHeaderCell?

    var session: Session? { Session.current }
    var page: JSON { data["page"] }
    var flags: JSON { data["flags"] }
    var role: String { data["role"].str }
    var pageTitle: String { title_ }
    var isDatabase: Bool { page["kind"].str == "database" }
    var canEdit: Bool { Role.atLeast(role, "editor") && !flags["locked"].boolValue && page["trashed_at"].double.map { $0 <= 0 } ?? true }

    init(pageID: String, focusBlock: String? = nil) {
        self.pageID = pageID
        self.focusBlock = focusBlock
        super.init(nibName: nil, bundle: nil)
        ResourceCounter.inc("view.page")
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit { ResourceCounter.dec("view.page") }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = C.bg
        navigationItem.largeTitleDisplayMode = .never
        titleView.font = Theme.shared.ui(15, .semibold)
        titleView.textColor = C.text
        titleView.lineBreakMode = .byTruncatingMiddle
        navigationItem.titleView = titleView
        saveLabel.font = Theme.shared.ui(12)
        saveLabel.textColor = C.text3
        avatars.axis = .horizontal
        avatars.spacing = -6
        commentsButton.addAction(UIAction { [weak self] _ in self?.openPanel("comments") }, for: .touchUpInside)
        let more = IconButton("more", size: 20, label: tr("common.more"))
        more.showsMenuAsPrimaryAction = true
        more.menu = UIMenu(children: [UIDeferredMenuElement.uncached { [weak self] done in done(Menus.build(self?.moreMenu() ?? []).children) }])
        let panel = IconButton("panel-right", size: 20, label: tr("ios.panel.title")) { [weak self] in self?.openPanel(nil) }
        navigationItem.rightBarButtonItems = [UIBarButtonItem(customView: more), UIBarButtonItem(customView: panel), UIBarButtonItem(customView: commentsButton),
                                              UIBarButtonItem(customView: avatars)]
        loading.startAnimating()
        view.addSubview(loading)
        loading.translatesAutoresizingMaskIntoConstraints = false
        loading.centerXAnchor.constraint(equalTo: view.centerXAnchor).isActive = true
        loading.centerYAnchor.constraint(equalTo: view.centerYAnchor).isActive = true
        session?.subscribe("page:" + pageID)
        session?.on("page", owner: self) { [weak self] d in
            guard let self, d["meta"]["id"].str == self.pageID else { return }
            self.data["page"]["title"] = d["meta"]["title"]
            self.data["page"]["icon"] = d["meta"]["icon"]
            if d["meta"]["trashed_at"].double ?? 0 > 0 { self.data["page"]["trashed_at"] = d["meta"]["trashed_at"]; self.updateBanner() }
            if !(self.headerCell?.isEditingTitle ?? false) { self.title_ = d["meta"]["title"].str; self.headerCell?.refresh() }
            self.updateTitleView()
        }
        session?.on("comments", owner: self) { [weak self] d in
            guard let self, d["page_id"].str == self.pageID else { return }
            Task { await self.loadCommentCount() }
        }
        keyCommands()
        Task { await load() }
    }

    override func viewWillAppear(_ animated: Bool) {
        super.viewWillAppear(animated)
        if let s = session, let p = s.pages[pageID] { s.noteVisit(p.id) }
        PageEvents.opened.emit(pageID)
    }

    override func viewDidDisappear(_ animated: Bool) {
        super.viewDidDisappear(animated)
        // 从导航栈里移出（返回、被裁掉）：提交、释放（§14.8）
        if isMovingFromParent || navigationController == nil {
            teardown()
        }
    }

    private var tornDown = false
    private func teardown() {
        guard !tornDown else { return }
        tornDown = true
        saveTitleNow()
        editor?.close()
        headerStrong = nil
        dbView?.releaseResources()
        session?.unsubscribe("page:" + pageID)
        session?.off(owner: self)
        if let pad = Router.shell as? PadShellController, (pad.rightPanel as? PagePanelViewController)?.pageID == pageID { pad.setRightPanel(nil) }
    }

    private func keyCommands() {
        addKeyCommand(UIKeyCommand(title: tr("ios.undo"), action: #selector(kUndo), input: "z", modifierFlags: .command))
        addKeyCommand(UIKeyCommand(title: tr("ios.redo"), action: #selector(kRedo), input: "z", modifierFlags: [.command, .shift]))
    }

    @objc private func kUndo() { editor?.undo() }
    @objc private func kRedo() { editor?.redo() }

    // MARK: 加载

    private func load() async {
        guard let s = session else { return }
        do {
            let r = try await s.get("/api/pages/\(pageID)")
            data = r
            title_ = page["title"].str
            s.seedUsers(r["users"])
            s.upsert(json: page)
            s.revealPath(pageID)
            if s.currentSpaceID != page["space_id"].str, s.spaces.contains(where: { $0.space.id == page["space_id"].str }) { s.setSpace(page["space_id"].str) }
            s.noteVisit(pageID)
            Task { _ = try? await s.post("/api/pages/\(pageID)/visit") }
            loading.removeFromSuperview()
            build()
            await loadCommentCount()
        } catch {
            loading.removeFromSuperview()
            let msg = (error as? CoreError)?.status == 404 ? tr("page.notFound") : errorText(error)
            let code = (error as? CoreError)?.code
            let empty = EmptyStateView(icon: code == "not_cached" ? "cloud" : "warning", text: code == "not_cached" ? tr("ios.not_cached") : msg)
            view.addSubview(empty)
            empty.pin(to: view)
        }
    }

    private func build() {
        updateTitleView()
        banner.axis = .horizontal
        banner.spacing = 10
        banner.alignment = .center
        banner.isLayoutMarginsRelativeArrangement = true
        banner.layoutMargins = UIEdgeInsets(top: 6, left: 12, bottom: 6, right: 12)
        banner.backgroundColor = C.danger
        view.addSubview(banner)
        banner.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            banner.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            banner.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            banner.trailingAnchor.constraint(equalTo: view.trailingAnchor),
        ])
        updateBanner()
        if isDatabase {
            let header = PageHeaderCell(style: .default, reuseIdentifier: nil)
            header.configure(page: self, compact: true)
            headerCell = header
            let dv = DatabaseView(databaseID: pageID, viewID: nil, editable: Role.atLeast(role, "editor") && !flags["locked"].boolValue, inline: false)
            dbView = dv
            let s = vstack([header.contentView, dv], spacing: 0)
            view.addSubview(s)
            s.translatesAutoresizingMaskIntoConstraints = false
            NSLayoutConstraint.activate([
                s.topAnchor.constraint(equalTo: banner.bottomAnchor),
                s.leadingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.leadingAnchor),
                s.trailingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.trailingAnchor),
                s.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            ])
            dv.loadIfNeeded()
            return
        }
        let blocks = data["blocks"].arrayValue.map { BlockDoc(json: $0) }
        let e = EditorController(pageID: pageID, spaceID: page["space_id"].str, blocks: blocks, editable: canEdit)
        e.host = self
        e.pageFlags = flags
        // 页头只有一个，复用同一个单元格（重载表格时标题输入框不丢焦点）
        let header = PageHeaderCell(style: .default, reuseIdentifier: nil)
        header.configure(page: self, compact: false)
        headerCell = header
        headerStrong = header
        e.headerProvider = { [weak self] _ in
            guard let h = self?.headerStrong else { return UITableViewCell() }
            h.refresh()
            return h
        }
        editor = e
        let tv = e.tableView
        view.insertSubview(tv, at: 0)
        tv.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            tv.topAnchor.constraint(equalTo: banner.bottomAnchor),
            tv.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            tv.centerXAnchor.constraint(equalTo: view.safeAreaLayoutGuide.centerXAnchor),
            tv.widthAnchor.constraint(equalTo: view.safeAreaLayoutGuide.widthAnchor).withPriority(.defaultHigh),
        ])
        updateContentWidth()
        e.attach(to: view)
        e.saveState.observe(self) { [weak self] st in self?.setSaveState(st) }
        e.presenceChanged.observe(self) { [weak self] list in self?.showAvatars(list) }
        e.selectionChanged.observe(self) { [weak self] n in self?.updateSelectionBar(n) }
        if let b = focusBlock {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { e.scrollTo(block: b) }
            focusBlock = nil
        } else if title_.isEmpty, canEdit, blocks.isEmpty {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) { [weak self] in self?.headerCell?.focusTitle() }
        }
    }

    private var widthConstraint: NSLayoutConstraint?

    /// 页面内容宽：平板 708（§14.3，全宽时铺满），手机铺满。
    private func updateContentWidth() {
        guard let tv = editor?.tableView else { return }
        widthConstraint?.isActive = false
        if traitCollection.horizontalSizeClass == .regular && !flags["full_width"].boolValue {
            widthConstraint = tv.widthAnchor.constraint(lessThanOrEqualToConstant: 708 + 60)
            widthConstraint?.isActive = true
        }
    }

    override func traitCollectionDidChange(_ previous: UITraitCollection?) {
        super.traitCollectionDidChange(previous)
        updateContentWidth()
    }

    func scrollTo(block: String) { editor?.scrollTo(block: block) }

    private func updateTitleView() {
        let crumbs = session?.pathText(pageID) ?? ""
        titleView.text = (title_.isEmpty ? tr("common.untitled") : title_) + (flags["locked"].boolValue ? "  ·  " + tr("page.locked") : "")
        titleView.accessibilityHint = crumbs
        navigationItem.backButtonTitle = ""
    }

    private func setSaveState(_ s: String) {
        switch s {
        case "offline": saveLabel.text = tr("errors.network")
        case "error": saveLabel.text = tr("ios.save.failed")
        default: saveLabel.text = ""
        }
    }

    private func updateBanner() {
        banner.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let trashed = (page["trashed_at"].double ?? 0) > 0
        banner.isHidden = !trashed
        guard trashed else { return }
        banner.addArrangedSubview(UILabel(tr("page.trashed"), font: Theme.shared.ui(14, .medium), color: .white, lines: 2))
        banner.addArrangedSubview(Spacer())
        banner.addArrangedSubview(makeButton(tr("page.restore"), style: "default") { [weak self] in self?.restore() })
        banner.addArrangedSubview(makeButton(tr("page.deleteForever"), style: "danger") { [weak self] in self?.purge() })
    }

    private func showAvatars(_ list: [(String, String, UIColor)]) {
        avatars.arrangedSubviews.forEach { $0.removeFromSuperview() }
        for (conn, name, color) in list.prefix(4) {
            let a = AvatarView(size: 24)
            a.set(name: name, color: color)
            a.layer.borderWidth = 2
            a.layer.borderColor = C.bg.cgColor
            a.isUserInteractionEnabled = true
            a.accessibilityLabel = name
            let tap = UITapGestureRecognizer(target: self, action: #selector(avatarTap(_:)))
            a.addGestureRecognizer(tap)
            a.accessibilityIdentifier = conn
            avatars.addArrangedSubview(a)
        }
    }

    @objc private func avatarTap(_ g: UITapGestureRecognizer) {
        if let id = g.view?.accessibilityIdentifier { editor?.jumpToCollaborator(id) }
    }

    private func loadCommentCount() async {
        guard let s = session, let r = try? await s.get("/api/pages/\(pageID)/comments") else { return }
        commentCount = r["threads"].arrayValue.filter { ($0["resolved_at"].double ?? 0) <= 0 }.count
        commentsButton.active = commentCount > 0
        commentsButton.accessibilityValue = commentCount > 0 ? "\(commentCount)" : nil
    }

    // MARK: 修改页面

    func setTitle(_ t: String) {
        title_ = t
        updateTitleView()
        titleTimer?.invalidate()
        titleTimer = Timer.scheduledTimer(withTimeInterval: 0.5, repeats: false) { [weak self] _ in MainActor.assumeIsolated { self?.saveTitleNow() } }
    }

    func saveTitleNow() {
        titleTimer?.invalidate()
        titleTimer = nil
        guard let s = session, title_ != page["title"].str, !data.isNull else { return }
        let t = title_
        let id = pageID
        Task {
            do {
                let r = try await s.patch("/api/pages/\(id)", ["title": JSON(t)])
                data["page"]["title"] = r["page"]["title"]
                s.upsert(json: r["page"])
            } catch { Toast.error(error) }
        }
    }

    /// 标题里按回车：焦点进正文第一块。
    func titleReturn() {
        guard let e = editor, let first = e.blocks.first else { return }
        e.focus(block: first.id, leaf: 0, at: 0)
    }

    func patch(_ body: JSON) {
        guard let s = session else { return }
        Task {
            do {
                let r = try await s.patch("/api/pages/\(pageID)", body)
                data["page"] = r["page"].isObject ? r["page"] : data["page"]
                if r["flags"].isObject { data["flags"] = r["flags"] }
                if r["props"].isObject { data["page"]["props"] = r["props"] }
                s.upsert(json: data["page"])
                editor?.pageFlags = flags
                editor?.editable = canEdit
                headerCell?.refresh()
                editor?.relayout()
                updateTitleView()
                updateContentWidth()
            } catch { Toast.error(error) }
        }
    }

    func setFlag(_ k: String, _ v: JSON) {
        var f = flags.isObject ? flags : [:]
        f[k] = v
        patch(["flags": f])
    }

    private func restore() {
        guard let s = session else { return }
        Task {
            do {
                try await s.post("/api/pages/\(pageID)/restore")
                await s.loadTree(page["space_id"].str, force: true)
                Router.open(pageID)
                navigationController?.popViewController(animated: false)
                Router.open(pageID)
            } catch { Toast.error(error) }
        }
    }

    private func purge() {
        guard let s = session else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("page.deleteForever"), message: tr("trash.confirmDelete"), ok: tr("page.deleteForever"), danger: true) else { return }
            do { try await s.del("/api/trash/\(pageID)"); Router.home() } catch { Toast.error(error) }
        }
    }

    private func moreMenu() -> [MenuItem] {
        guard let s = session, !data.isNull else { return [] }
        let f = flags
        let fav = s.isFavorite(pageID)
        let pageID = self.pageID
        let g1: [MenuItem] = [
            .item(fav ? tr("page.unfavorite") : tr("page.favorite"), fav ? "star-filled" : "star") {
                Task { do { try await s.setFavorite(pageID, !fav) } catch { Toast.error(error) } }
            },
            .item(tr("page.share"), "share") { [weak self] in self?.share() },
            .item(tr("page.history"), "history") { [weak self] in self?.history() },
            .item(tr("comments.title"), "comment") { [weak self] in self?.openPanel("comments") },
        ]
        let curFont = f["font"].str.isEmpty ? "default" : f["font"].str
        let fontKeys: [(String, String)] = [("default", "page.fontDefault"), ("serif", "page.fontSerif"), ("mono", "page.fontMono")]
        let fonts: [MenuItem] = fontKeys.map { k, label in
            MenuItem.item(tr(label), "font", checked: curFont == k) { [weak self] in self?.setFlag("font", JSON(k)) }
        }
        let fullWidth = f["full_width"].boolValue, small = f["small_text"].boolValue, locked = f["locked"].boolValue
        let g2: [MenuItem] = [
            .item(tr("page.fullWidth"), "full-width", checked: fullWidth) { [weak self] in self?.setFlag("full_width", JSON(!fullWidth)) },
            .item(tr("page.smallText"), "small-text", checked: small) { [weak self] in self?.setFlag("small_text", JSON(!small)) },
            .sub(tr("page.font"), "font", fonts),
            .item(locked ? tr("page.unlock") : tr("page.lock"), locked ? "unlock" : "lock", disabled: !Role.atLeast(role, "editor")) { [weak self] in
                self?.setFlag("locked", JSON(!locked))
            },
        ]
        let g3: [MenuItem] = [
            .item(tr("ios.panel.title"), "panel-right") { [weak self] in self?.openPanel(nil) },
            .item(tr("editor.addToChat"), "assistant") { [weak self] in self?.addToChat() },
            .item(tr("page.copyLink"), "link") { PageActions.copyLink(pageID) },
            .item(tr("io.export"), "download") { [weak self] in self?.export() },
            .item(tr("ios.template.insert"), "template", disabled: !canEdit) { [weak self] in
                self?.presentSheet(TemplatePickerViewController(mode: .insert(pageID: pageID)))
            },
        ]
        var items: [MenuItem] = [.group(g1), .group(g2), .group(g3)]
        if canEdit {
            items.append(.group([
                .item(tr("page.duplicate"), "duplicate") { [weak self] in
                    guard let self else { return }
                    Task { do { let m = try await s.duplicatePage(self.pageID); Router.open(m.id) } catch { Toast.error(error) } }
                },
                .item(tr("page.moveTo"), "move") { [weak self] in
                    guard let self else { return }
                    self.presentSheet(MovePageViewController(pageID: self.pageID))
                },
                .item(tr("page.moveToTrash"), "trash", danger: true) { [weak self] in self?.trash() },
            ]))
        }
        if let d = PageInfo.lastEdited(page) { items.append(.group([MenuItem(title: d, icon: "clock", disabled: true)])) }
        return items
    }

    private func addToChat() {
        ChatRefs.add(["kind": JSON(isDatabase ? "database" : "page"), "id": JSON(pageID), "title": JSON(title_), "icon": page["icon"]])
    }

    private func export() {
        presentSheet(ExportViewController(pageID: pageID, title: title_, hasChildren: !data["children"].arrayValue.isEmpty))
    }

    private func trash() {
        guard let s = session else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("page.moveToTrash"), message: title_.isEmpty ? tr("common.untitled") : title_, ok: tr("page.moveToTrash"), danger: true) else { return }
            do { try await s.trashPage(pageID); Router.home() } catch { Toast.error(error) }
        }
    }

    func share() { presentSheet(ShareViewController(pageID: pageID, title: title_, role: role)) }

    func history() {
        presentSheet(HistoryViewController(pageID: pageID, editable: canEdit) { [weak self] in
            guard let self else { return }
            self.teardown()
            self.navigationController?.popViewController(animated: false)
            Router.open(self.pageID)
        }, medium: false)
    }

    // MARK: 右侧面板（§13.3；手机上是底部弹出面板）

    func openPanel(_ tab: String?) {
        let vc = PagePanelViewController(pageID: pageID, host: self, initialTab: tab ?? (UserDefaults.standard.string(forKey: "ln.panel.tab") ?? "outline"))
        if let pad = Router.shell as? PadShellController, traitCollection.horizontalSizeClass == .regular {
            if let cur = pad.rightPanel as? PagePanelViewController, cur.pageID == pageID, tab == nil {
                pad.setRightPanel(nil)
            } else {
                pad.setRightPanel(vc)
            }
        } else {
            presentSheet(vc)
        }
    }

    var blocksForPanel: [BlockDoc] { editor?.blocks ?? [] }

    func startComment(blockID: String, quote: String, onCreated: @escaping (String) -> Void) {
        let vc = CommentsViewController(pageID: pageID, draft: (blockID, quote), onCreated: onCreated, host: self)
        presentSheet(vc)
    }

    func removeCommentMark(_ threadID: String) { editor?.removeComment(threadID) }
    func revealComment(_ threadID: String) { editor?.revealComment(threadID) }

    // MARK: 多块选择工具条

    private func updateSelectionBar(_ n: Int) {
        guard let e = editor else { return }
        if n < 0 {
            selectionBar.removeFromSuperview()
            return
        }
        if selectionBar.superview == nil {
            view.addSubview(selectionBar)
            selectionBar.translatesAutoresizingMaskIntoConstraints = false
            NSLayoutConstraint.activate([
                selectionBar.leadingAnchor.constraint(equalTo: view.leadingAnchor),
                selectionBar.trailingAnchor.constraint(equalTo: view.trailingAnchor),
                selectionBar.bottomAnchor.constraint(equalTo: view.safeAreaLayoutGuide.bottomAnchor),
            ])
        }
        let count = UIBarButtonItem(title: tr("ios.block.selected", ["n": String(n)]), style: .plain, target: nil, action: nil)
        count.isEnabled = false
        let actions = UIBarButtonItem(title: tr("common.more"), image: Icon.image("more", size: 20), primaryAction: nil, menu: UIMenu(children: [UIDeferredMenuElement.uncached { done in
            done(Menus.build(e.selectionMenu()).children)
        }]))
        let done = UIBarButtonItem(title: tr("common.done"), primaryAction: UIAction { _ in e.stopSelecting() })
        selectionBar.items = [count, .flexibleSpace(), actions, done]
    }
}

/// 页面信息（§13.3 右侧面板的「页面信息」）。
enum PageInfo {
    static func lastEdited(_ page: JSON) -> String? {
        guard let t = page["updated_at"].double, t > 0 else { return nil }
        return tr("page.lastEdited") + " " + TimeText.relative(t)
    }
}

// MARK: - 页头：封面、图标、标题、属性

final class PageHeaderCell: UITableViewCell, UITextViewDelegate {
    private weak var page: PageViewController?
    private let cover = CoverView()
    private let icon = PageIconView()
    private let iconButton = UIButton(type: .custom)
    private let actions = UIStackView()
    private let titleView = UITextView()
    private let titlePlaceholder = UILabel()
    private let props = UIStackView()
    private var coverHeight: NSLayoutConstraint!
    private var compact = false
    var isEditingTitle: Bool { titleView.isFirstResponder }

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        selectionStyle = .none
        backgroundColor = .clear
        icon.size = 64
        iconButton.addSubview(icon)
        icon.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            icon.centerXAnchor.constraint(equalTo: iconButton.centerXAnchor), icon.centerYAnchor.constraint(equalTo: iconButton.centerYAnchor),
            icon.widthAnchor.constraint(equalToConstant: 64), icon.heightAnchor.constraint(equalToConstant: 64),
            iconButton.widthAnchor.constraint(equalToConstant: 72), iconButton.heightAnchor.constraint(equalToConstant: 72),
        ])
        icon.isUserInteractionEnabled = false
        iconButton.addAction(UIAction { [weak self] _ in self?.pickIcon() }, for: .touchUpInside)
        actions.axis = .horizontal
        actions.spacing = 4
        titleView.isScrollEnabled = false
        titleView.backgroundColor = .clear
        titleView.textContainer.lineFragmentPadding = 0
        titleView.textContainerInset = .zero
        titleView.delegate = self
        titleView.returnKeyType = .next
        titleView.adjustsFontForContentSizeCategory = true
        titlePlaceholder.textColor = C.text3
        titlePlaceholder.text = tr("page.untitled")
        titleView.addSubview(titlePlaceholder)
        titlePlaceholder.translatesAutoresizingMaskIntoConstraints = false
        titlePlaceholder.leadingAnchor.constraint(equalTo: titleView.leadingAnchor).isActive = true
        titlePlaceholder.topAnchor.constraint(equalTo: titleView.topAnchor).isActive = true
        props.axis = .vertical
        props.spacing = 2
        let body = vstack([iconButton, actions, titleView, props], spacing: 6, align: .fill)
        body.setCustomSpacing(10, after: titleView)
        iconButton.translatesAutoresizingMaskIntoConstraints = false
        let iconRow = hstack([iconButton, Spacer()])
        body.removeArrangedSubview(iconButton)
        body.insertArrangedSubview(iconRow, at: 0)
        contentView.addSubview(cover)
        contentView.addSubview(body)
        cover.translatesAutoresizingMaskIntoConstraints = false
        body.translatesAutoresizingMaskIntoConstraints = false
        coverHeight = cover.heightAnchor.constraint(equalToConstant: 0)
        NSLayoutConstraint.activate([
            cover.topAnchor.constraint(equalTo: contentView.topAnchor),
            cover.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            cover.trailingAnchor.constraint(equalTo: contentView.trailingAnchor),
            coverHeight,
            body.topAnchor.constraint(equalTo: cover.bottomAnchor, constant: 16),
            body.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 28),
            body.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -16),
            body.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -10),
        ])
    }

    required init?(coder: NSCoder) { fatalError() }

    func configure(page p: PageViewController, compact c: Bool) {
        page = p
        compact = c
        refresh()
    }

    func refresh() {
        guard let p = page else { return }
        let pg = p.page
        let editable = p.canEdit
        let coverSrc = pg["cover"].str
        cover.set(coverSrc, editable: editable) { [weak p] v in p?.patch(["cover": JSON(v)]) }
        coverHeight.constant = coverSrc.isEmpty || compact ? 0 : (Theme.shared.isPhone ? 150 : 200)
        let ic = pg["icon"].str
        iconButton.isHidden = ic.isEmpty || compact
        icon.set(ic, kind: pg["kind"].string ?? "page")
        iconButton.isEnabled = editable
        actions.arrangedSubviews.forEach { $0.removeFromSuperview() }
        if editable && !compact {
            if ic.isEmpty { actions.addArrangedSubview(smallAction("sparkle", tr("page.addIcon")) { [weak self] in self?.pickIcon() }) }
            if coverSrc.isEmpty { actions.addArrangedSubview(smallAction("image", tr("page.addCover")) { [weak p] in p?.patch(["cover": "gradient:1"]) }) }
            if pg["database_id"].isNull || pg["database_id"].str.isEmpty {
                actions.addArrangedSubview(smallAction("tags", tr("ios.props.add")) { [weak self] in self?.addProperty() })
            }
            actions.addArrangedSubview(Spacer())
        }
        actions.isHidden = actions.arrangedSubviews.isEmpty
        let small = p.flags["small_text"].boolValue
        titleView.font = Theme.shared.content(compact ? 26 : (Theme.shared.isPhone ? (small ? 28 : 32) : 40), weight: .bold, family: p.flags["font"].string)
        titlePlaceholder.font = titleView.font
        titleView.textColor = C.text
        if !titleView.isFirstResponder { titleView.text = p.pageTitle }
        titleView.isEditable = editable
        titlePlaceholder.isHidden = !titleView.text.isEmpty
        buildProps()
    }

    private func smallAction(_ icon: String, _ title: String, _ run: @escaping () -> Void) -> UIButton {
        var cfg = UIButton.Configuration.plain()
        cfg.image = Icon.image(icon, size: 15)
        cfg.imagePadding = 5
        cfg.baseForegroundColor = C.text3
        cfg.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 6, bottom: 4, trailing: 6)
        var t = AttributedString(title)
        t.font = Theme.shared.ui(13)
        cfg.attributedTitle = t
        return UIButton(configuration: cfg, primaryAction: UIAction { _ in run() })
    }

    func focusTitle() { titleView.becomeFirstResponder() }

    private func pickIcon() {
        guard let p = page, p.canEdit else { return }
        let vc = IconPickerViewController(removable: !p.page["icon"].str.isEmpty) { [weak p] v in p?.patch(["icon": JSON(v)]) }
        p.presentSheet(vc)
    }

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        if text == "\n" { page?.titleReturn(); return false }
        return true
    }

    func textViewDidChange(_ textView: UITextView) {
        titlePlaceholder.isHidden = !textView.text.isEmpty
        page?.setTitle(textView.text)
        (superview as? UITableView ?? superview?.superview as? UITableView).map { tv in
            UIView.performWithoutAnimation { tv.performBatchUpdates(nil) }
        }
    }

    func textViewDidEndEditing(_ textView: UITextView) { page?.saveTitleNow() }

    // MARK: 属性（§13.1 页面属性；数据库行显示行属性）

    private var propsKey = ""

    private func buildProps() {
        guard let p = page else { return }
        let pg = p.page
        // 内容没变就不重建（数据库行的属性面板会重新查询数据库）
        let key = pg["database_id"].str + "|" + (pg["props"].isObject ? pg["props"] : p.data["props"]).canonical() + "|\(p.canEdit)"
        guard key != propsKey else { return }
        propsKey = key
        props.arrangedSubviews.forEach { $0.removeFromSuperview() }
        if let dbid = pg["database_id"].string, !dbid.isEmpty {
            let rv = RowPropsView(databaseID: dbid, rowID: p.pageID, editable: p.canEdit)
            props.addArrangedSubview(rv)
            return
        }
        let pp = pg["props"].isObject ? pg["props"] : p.data["props"]
        for (k, v) in pp.object?.pairs ?? [] {
            props.addArrangedSubview(PagePropertyRow(key: k, prop: v, editable: p.canEdit) { [weak self] newKey, newVal in self?.setProp(old: k, key: newKey, value: newVal) })
        }
    }

    private func addProperty() {
        guard let p = page else { return }
        Task {
            guard let name = await Dialog.prompt(p, title: tr("ios.props.add"), placeholder: tr("common.name")), !name.isEmpty else { return }
            setProp(old: nil, key: name, value: ["type": "text", "value": ""])
        }
    }

    private func setProp(old: String?, key: String?, value: JSON?) {
        guard let p = page else { return }
        var pp = p.page["props"].isObject ? p.page["props"] : (p.data["props"].isObject ? p.data["props"] : [:])
        if let old { pp.remove(old) }
        if let key, let value { pp[key] = value }
        p.patch(["props": pp])
    }
}

/// 一条页面属性（类型：text、list、number、checkbox、date、datetime、tags、aliases，§13.1）。
final class PagePropertyRow: UIView {
    init(key: String, prop: JSON, editable: Bool, onChange: @escaping (String?, JSON?) -> Void) {
        super.init(frame: .zero)
        let type = prop["type"].string ?? "text"
        let icons = ["text": "text", "list": "list", "number": "number", "checkbox": "checkbox", "date": "calendar", "datetime": "clock", "tags": "tags", "aliases": "link"]
        let name = UIButton(type: .system)
        name.setImage(Icon.image(icons[type] ?? "text", size: 14), for: .normal)
        name.setTitle(" " + key, for: .normal)
        name.titleLabel?.font = Theme.shared.ui(14)
        name.tintColor = C.text2
        name.contentHorizontalAlignment = .leading
        name.widthAnchor.constraint(equalToConstant: 120).isActive = true
        name.showsMenuAsPrimaryAction = editable
        if editable {
            name.menu = UIMenu(children: [
                UIMenu(title: tr("db.type"), children: ["text", "list", "number", "checkbox", "date", "datetime", "tags", "aliases"].map { t in
                    UIAction(title: tr("ios.props.type." + t), image: Icon.image(icons[t] ?? "text", size: 16), state: t == type ? .on : .off) { _ in
                        onChange(key, ["type": JSON(t), "value": prop["value"]])
                    }
                }),
                UIAction(title: tr("common.rename"), image: Icon.image("edit", size: 16)) { [weak self] _ in
                    guard let host = self?.parentViewController else { return }
                    Task { if let n = await Dialog.prompt(host, title: tr("common.rename"), text: key), !n.isEmpty { onChange(n, prop) } }
                },
                UIAction(title: tr("common.delete"), image: Icon.image("trash", size: 16), attributes: .destructive) { _ in onChange(nil, nil) },
            ])
        }
        let value = prop["value"]
        let valueView: UIView
        switch type {
        case "checkbox":
            let sw = UISwitch()
            sw.isOn = value.boolValue
            sw.isEnabled = editable
            sw.addAction(UIAction { [weak sw] _ in onChange(key, ["type": "checkbox", "value": JSON(sw?.isOn ?? false)]) }, for: .valueChanged)
            valueView = hstack([sw, Spacer()])
        default:
            let text: String
            if let arr = value.array { text = arr.map(\.str).joined(separator: type == "tags" ? "  " : ", ") } else { text = value.str }
            let b = UIButton(type: .system)
            b.contentHorizontalAlignment = .leading
            b.setTitle(text.isEmpty ? tr("db.empty") : (type == "tags" ? text.split(separator: " ").map { "#" + $0 }.joined(separator: " ") : text), for: .normal)
            b.titleLabel?.font = Theme.shared.ui(14)
            b.titleLabel?.numberOfLines = 0
            b.tintColor = text.isEmpty ? C.text3 : C.text
            b.isEnabled = editable
            b.addAction(UIAction { [weak self] _ in
                guard let host = self?.parentViewController else { return }
                Task {
                    let list = type == "list" || type == "tags" || type == "aliases"
                    guard let v = await Dialog.prompt(host, title: key, message: list ? tr("ios.props.list_hint") : nil, text: text,
                                                      keyboard: type == "number" ? .decimalPad : .default) else { return }
                    let val: JSON
                    if list {
                        val = .array(v.split(whereSeparator: { $0 == "," || $0 == "，" || (type == "tags" && $0 == " ") }).map { JSON(String($0).trimmingCharacters(in: .whitespaces).trimmingCharacters(in: CharacterSet(charactersIn: "#"))) }.filter { !$0.str.isEmpty })
                    } else if type == "number" {
                        val = Double(v).map { JSON($0) } ?? .null
                    } else {
                        val = JSON(v)
                    }
                    onChange(key, ["type": JSON(type), "value": val])
                }
            }, for: .touchUpInside)
            valueView = b
        }
        let row = hstack([name, valueView], spacing: 8, align: .center)
        addSubview(row)
        row.pin(to: self, insets: UIEdgeInsets(top: 2, left: 0, bottom: 2, right: 0))
    }

    required init?(coder: NSCoder) { fatalError() }
}

/// 封面：渐变（同网页版 8 种）或图片附件；可换封面、上传、移除。
final class CoverView: UIView {
    private let gradient = CAGradientLayer()
    private let image = UIImageView()
    private let change = UIButton(type: .system)
    private var onChange: ((String) -> Void)?
    private var current = ""

    static let gradients: [(String, String, CGFloat)] = [("#f6d365", "#fda085", 120), ("#a1c4fd", "#c2e9fb", 120), ("#d4fc79", "#96e6a1", 120), ("#e0c3fc", "#8ec5fc", 120),
                                                         ("#fbc2eb", "#a6c1ee", 120), ("#434343", "#000000", 135), ("#89f7fe", "#66a6ff", 120), ("#fdfbfb", "#ebedee", 120)]

    override init(frame: CGRect) {
        super.init(frame: frame)
        clipsToBounds = true
        layer.addSublayer(gradient)
        image.contentMode = .scaleAspectFill
        image.clipsToBounds = true
        addSubview(image)
        var cfg = UIButton.Configuration.filled()
        cfg.baseBackgroundColor = UIColor.black.withAlphaComponent(0.4)
        cfg.baseForegroundColor = .white
        cfg.title = tr("page.changeCover")
        cfg.cornerStyle = .medium
        cfg.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 8, bottom: 4, trailing: 8)
        change.configuration = cfg
        change.showsMenuAsPrimaryAction = true
        addSubview(change)
        change.translatesAutoresizingMaskIntoConstraints = false
        change.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -12).isActive = true
        change.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -10).isActive = true
    }

    required init?(coder: NSCoder) { fatalError() }

    override func layoutSubviews() {
        super.layoutSubviews()
        gradient.frame = bounds
        image.frame = bounds
    }

    func set(_ src: String, editable: Bool, onChange: @escaping (String) -> Void) {
        self.onChange = onChange
        change.isHidden = !editable || src.isEmpty
        change.menu = UIMenu(children: CoverView.gradients.indices.map { i in
            UIAction(title: "\(tr("page.changeCover")) \(i + 1)", image: Icon.image("palette", size: 16)) { _ in onChange("gradient:\(i + 1)") }
        } + [
            UIAction(title: tr("editor.image"), image: Icon.image("upload", size: 16)) { [weak self] _ in self?.upload() },
            UIAction(title: tr("page.removeCover"), image: Icon.image("trash", size: 16), attributes: .destructive) { _ in onChange("") },
        ])
        guard src != current else { return }
        current = src
        image.image = nil
        gradient.isHidden = true
        if src.hasPrefix("gradient:") {
            let i = max(0, (Int(src.dropFirst(9)) ?? 1) - 1) % CoverView.gradients.count
            let g = CoverView.gradients[i]
            gradient.colors = [UIColor(hex: g.0)!.cgColor, UIColor(hex: g.1)!.cgColor]
            gradient.startPoint = CGPoint(x: 0, y: 0.5)
            gradient.endPoint = CGPoint(x: 1, y: 0.5)
            gradient.isHidden = false
        } else if let fid = fileID(fromSrc: src), let s = Session.current {
            Task { [weak self] in
                let im = await ImageLoader.shared.image(ws: s.wsID, fileID: fid, maxPixel: UIScreen.main.bounds.width * UIScreen.main.scale)
                if self?.current == src { self?.image.image = im }
            }
        }
    }

    private func upload() {
        guard let host = parentViewController else { return }
        var cfg = PHPickerConfiguration()
        cfg.filter = .images
        let p = PHPickerViewController(configuration: cfg)
        let d = MediaPickerDelegate { [weak self] results in
            guard let prov = results.first?.itemProvider, let s = Session.current else { return }
            prov.loadFileRepresentation(forTypeIdentifier: UTType.image.identifier) { url, _ in
                guard let url else { return }
                let dst = AppCore.tempDir.appendingPathComponent(UUID().uuidString + "-" + url.lastPathComponent)
                try? FileManager.default.copyItem(at: url, to: dst)
                DispatchQueue.main.async {
                    MainActor.assumeIsolated {
                        _ = Task {
                            do {
                                let f = try await Attachments.upload(ws: s.wsID, url: dst, pageID: nil)
                                self?.onChange?("lemon://file/" + f["id"].str)
                            } catch { Toast.error(error) }
                        }
                    }
                }
            }
        }
        p.delegate = d
        objc_setAssociatedObject(p, &MediaPickerDelegate.key, d, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        host.present(p, animated: true)
    }
}

/// 图标选择（网页版 IconPicker.vue）：自绘图标 + 颜色，或输入任意字符（可以是表情，属于用户内容）。
final class IconPickerViewController: UIViewController, UICollectionViewDataSource, UICollectionViewDelegate {
    static let names = ["page", "database", "star", "bookmark", "info", "warning", "question", "success", "error", "calendar", "clock", "home", "user", "users", "folder",
                        "file", "image", "video", "audio", "code", "terminal", "server", "cloud", "globe", "link", "key", "lock", "shield", "chart", "flowchart", "mindmap",
                        "whiteboard", "table", "list-check", "tags", "pin", "mail", "phone", "comment", "sparkle", "logo", "palette", "formula", "math", "history", "inbox",
                        "board", "gallery", "timeline", "graph"]
    private let onPick: (String) -> Void
    private let removable: Bool
    private var color = ""
    private var grid: UICollectionView!
    private let custom = makeField(placeholder: "Aa")

    init(removable: Bool, onPick: @escaping (String) -> Void) {
        self.onPick = onPick
        self.removable = removable
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("page.addIcon")
        view.backgroundColor = C.bgElev
        navigationItem.leftBarButtonItem = closeButton()
        if removable {
            navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("common.remove"), primaryAction: UIAction { [weak self] _ in self?.done("") })
        }
        let colors = UIStackView()
        colors.axis = .horizontal
        colors.distribution = .fillEqually
        for c in [""] + Palette.colorNames {
            let b = UIButton(type: .custom)
            b.backgroundColor = c.isEmpty ? C.text2 : Theme.shared.blockColor(c)
            b.layer.cornerRadius = 11
            b.widthAnchor.constraint(equalToConstant: 22).isActive = true
            b.heightAnchor.constraint(equalToConstant: 22).isActive = true
            b.accessibilityLabel = c.isEmpty ? tr("colors.default") : tr("colors." + c)
            b.addAction(UIAction { [weak self] _ in self?.color = c; self?.grid.reloadData() }, for: .touchUpInside)
            colors.addArrangedSubview(b)
        }
        let layout = UICollectionViewFlowLayout()
        layout.itemSize = CGSize(width: 44, height: 44)
        layout.minimumInteritemSpacing = 4
        grid = UICollectionView(frame: .zero, collectionViewLayout: layout)
        grid.backgroundColor = .clear
        grid.dataSource = self
        grid.delegate = self
        grid.register(UICollectionViewCell.self, forCellWithReuseIdentifier: "i")
        custom.returnKeyType = .done
        let apply = makeButton(tr("common.apply"), style: "primary") { [weak self] in
            guard let t = self?.custom.text?.trimmingCharacters(in: .whitespaces), !t.isEmpty else { return }
            self?.done(String(t.prefix(2)))
        }
        let row = hstack([custom, apply], spacing: 8)
        let s = vstack([colors, grid, row], spacing: 12)
        view.addSubview(s)
        s.pin(to: view, insets: UIEdgeInsets(top: 12, left: 16, bottom: 16, right: 16), safe: true)
    }

    private func done(_ v: String) {
        onPick(v)
        dismiss(animated: true)
    }

    func collectionView(_ collectionView: UICollectionView, numberOfItemsInSection section: Int) -> Int { IconPickerViewController.names.count }

    func collectionView(_ collectionView: UICollectionView, cellForItemAt indexPath: IndexPath) -> UICollectionViewCell {
        let c = collectionView.dequeueReusableCell(withReuseIdentifier: "i", for: indexPath)
        c.contentView.subviews.forEach { $0.removeFromSuperview() }
        let iv = UIImageView(image: Icon.image(IconPickerViewController.names[indexPath.item], size: 24))
        iv.tintColor = Theme.shared.blockColor(color) ?? C.text2
        iv.contentMode = .center
        c.contentView.addSubview(iv)
        iv.pin(to: c.contentView)
        c.layer.cornerRadius = 6
        c.accessibilityLabel = IconPickerViewController.names[indexPath.item]
        return c
    }

    func collectionView(_ collectionView: UICollectionView, didSelectItemAt indexPath: IndexPath) {
        done("icon:" + IconPickerViewController.names[indexPath.item] + (color.isEmpty ? "" : "/" + color))
    }
}
