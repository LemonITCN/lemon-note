import LemonNoteShared
import UIKit
import UniformTypeIdentifiers

/// 侧栏（网页版 layout/Sidebar.vue + TreeNode.vue，§14.2）：工作区与空间切换、同步状态、搜索 / 首页 / 收件箱 / 日记 / 图谱、
/// 书签、与我共享、页面树（懒展开、拖动排序与改父级、长按菜单）、模板、导入、回收站、设置。手机上是左侧抽屉，平板上常驻。
final class SidebarViewController: UIViewController, UITableViewDataSource, UITableViewDelegate, UITableViewDragDelegate, UITableViewDropDelegate {
    enum Row {
        case quick(icon: String, title: String, badge: Int, action: () -> Void)
        case section(String, key: String, add: Bool)
        case page(PageMeta, depth: Int, section: String)
        case empty(depth: Int)
        case bottom(icon: String, title: String, action: () -> Void)
        case bookmark(JSON)
    }

    var onNavigate: (() -> Void)?
    private let table = UITableView(frame: .zero, style: .plain)
    private let header = UIView()
    private let spaceButton = UIButton(type: .system)
    private let syncBadge = SyncBadgeView()
    private var rows: [Row] = []
    private var collapsedSections = Set<String>()
    private var session: Session? { Session.current }
    private var pendingReload = false

    override func viewDidLoad() {
        super.viewDidLoad()
        ResourceCounter.inc("view.sidebar")
        view.backgroundColor = C.bgSoft
        buildHeader()
        table.dataSource = self
        table.delegate = self
        table.dragDelegate = self
        table.dropDelegate = self
        table.dragInteractionEnabled = true
        table.separatorStyle = .none
        table.backgroundColor = .clear
        table.register(SidebarCell.self, forCellReuseIdentifier: "c")
        table.estimatedRowHeight = Theme.shared.rowHeight
        table.sectionHeaderTopPadding = 0
        view.addSubview(table)
        table.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            header.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor),
            header.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            header.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            table.topAnchor.constraint(equalTo: header.bottomAnchor),
            table.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            table.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            table.bottomAnchor.constraint(equalTo: view.bottomAnchor),
        ])
        bind()
        rebuild()
    }

    deinit { ResourceCounter.dec("view.sidebar") }

    private func bind() {
        guard let s = session else { return }
        s.treeChanged.observe(self) { [weak self] in self?.scheduleRebuild() }
        s.sideChanged.observe(self) { [weak self] in self?.scheduleRebuild() }
        s.spacesChanged.observe(self) { [weak self] in self?.scheduleRebuild() }
        s.unreadChanged.observe(self) { [weak self] _ in self?.scheduleRebuild() }
        s.syncChanged.observe(self) { [weak self] st in self?.syncBadge.set(st) }
        s.serverChanged.observe(self) { [weak self, weak s] st in
            guard let self, let s else { return }
            self.syncBadge.server = st
            self.syncBadge.set(s.sync)
        }
        syncBadge.server = s.server
        syncBadge.set(s.sync)
        Theme.shared.changed.observe(self) { [weak self] in
            self?.view.backgroundColor = C.bgSoft
            self?.table.reloadData()
        }
        PageEvents.opened.observe(self) { [weak self] _ in self?.table.reloadData() }
    }

    private func scheduleRebuild() {
        guard !pendingReload else { return }
        pendingReload = true
        DispatchQueue.main.async { [weak self] in
            self?.pendingReload = false
            self?.rebuild()
        }
    }

    // MARK: 顶部

    private func buildHeader() {
        header.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(header)
        var cfg = UIButton.Configuration.plain()
        cfg.baseForegroundColor = C.text
        cfg.imagePlacement = .trailing
        cfg.imagePadding = 6
        cfg.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 8, bottom: 6, trailing: 8)
        cfg.image = Icon.image("chevron-down", size: 14)
        spaceButton.configuration = cfg
        spaceButton.showsMenuAsPrimaryAction = true
        spaceButton.contentHorizontalAlignment = .leading
        spaceButton.menu = UIMenu(children: [UIDeferredMenuElement.uncached { [weak self] done in done(self?.spaceMenu() ?? []) }])
        let newBtn = IconButton("new-page", size: 20, label: tr("nav.newPage"))
        newBtn.showsMenuAsPrimaryAction = true
        newBtn.menu = UIMenu(children: [UIDeferredMenuElement.uncached { [weak self] done in done(self?.newMenu() ?? []) }])
        let row = hstack([spaceButton, syncBadge, Spacer(), newBtn], spacing: 4)
        header.addSubview(row)
        row.pin(to: header, insets: UIEdgeInsets(top: 6, left: 6, bottom: 6, right: 8))
        syncBadge.onTap = { [weak self] in self?.presentSheet(SyncStatusViewController()) }
    }

    private func refreshHeader() {
        guard let s = session else { return }
        var cfg = spaceButton.configuration
        var t = AttributedString(s.currentSpace?.space.name ?? s.workspace.displayName)
        t.font = Theme.shared.ui(15, .semibold)
        cfg?.attributedTitle = t
        spaceButton.configuration = cfg
    }

    private func spaceMenu() -> [UIMenuElement] {
        guard let s = session else { return [] }
        var elements: [UIMenuElement] = []
        elements.append(Menus.element(.group(s.spaces.map { e in
            .item(e.space.name, e.space.kind == "personal" ? "user" : "users", checked: e.space.id == s.currentSpaceID) { s.setSpace(e.space.id) }
        })))
        elements.append(Menus.element(.group([
            .item(tr("nav.newSpace"), "plus") { [weak self] in self?.newSpace() },
            .item(tr("settings.spaces"), "settings") { Router.settings("spaces") },
        ])))
        elements.append(UIMenu(title: tr("ios.workspace.switch"), image: Icon.image("server", size: 18), children: [UIDeferredMenuElement { [weak self] done in
            Task {
                let list = (try? await AppCore.shared.call("ws.list"))?["workspaces"].arrayValue.map { Workspace($0) }.filter { $0.kind == "server" } ?? []
                var kids: [UIMenuElement] = list.map { w in
                    UIAction(title: w.displayName, subtitle: w.url, state: w.id == s.wsID ? .on : .off) { [weak self] _ in
                        guard w.id != s.wsID else { return }
                        Task { await (self?.view.window?.rootViewController as? RootViewController)?.activate(w) }
                    }
                }
                kids.append(UIAction(title: tr("ios.server.add"), image: Icon.image("plus", size: 18)) { [weak self] _ in
                    self?.present(UINavigationController(rootViewController: AddServerViewController()), animated: true)
                })
                done(kids)
            }
        }]))
        return elements
    }

    private func newMenu() -> [UIMenuElement] {
        guard let s = session, Role.atLeast(s.currentSpace?.role ?? "", "editor") else { return [] }
        return [
            Menus.element(.item(tr("nav.newPage"), "page") { [weak self] in self?.onNavigate?(); Router.newPage() }),
            Menus.element(.item(tr("editor.database"), "database") { [weak self] in self?.newDatabase() }),
            Menus.element(.item(tr("ios.template.new_from"), "template") { [weak self] in self?.presentSheet(TemplatePickerViewController(mode: .newPage(parent: nil))) }),
        ]
    }

    private func newSpace() {
        Task {
            guard let name = await Dialog.prompt(self, title: tr("nav.newSpace"), placeholder: tr("common.name")), !name.isEmpty, let s = session else { return }
            do {
                let r = try await s.post("/api/spaces", ["name": JSON(name)])
                await s.loadSpaces()
                s.setSpace(r["space"]["id"].str)
            } catch { Toast.error(error) }
        }
    }

    private func newDatabase() {
        guard let s = session else { return }
        Task {
            do {
                let r = try await s.createDatabase()
                onNavigate?()
                Router.open(r["page"]["id"].str)
            } catch { Toast.error(error) }
        }
    }

    // MARK: 行

    func rebuild() {
        guard let s = session else { return }
        refreshHeader()
        var r: [Row] = []
        r.append(.quick(icon: "search", title: tr("nav.search"), badge: 0) { [weak self] in self?.onNavigate?(); Router.search() })
        r.append(.quick(icon: "home", title: tr("nav.home"), badge: 0) { [weak self] in self?.onNavigate?(); Router.home() })
        r.append(.quick(icon: "inbox", title: tr("inbox.title"), badge: s.unread) { [weak self] in self?.onNavigate?(); Router.shell?.openInbox() })
        r.append(.quick(icon: "calendar", title: tr("ios.daily.today"), badge: 0) { [weak self] in self?.onNavigate?(); DailyNotes.openToday() })
        r.append(.quick(icon: "graph", title: tr("ios.graph.title"), badge: 0) { [weak self] in
            self?.onNavigate?()
            Router.shell?.present(UINavigationController(rootViewController: GraphViewController(scope: "all", pageID: nil)))
        })
        if !s.favorites.isEmpty || !s.bookmarkItems.isEmpty {
            r.append(.section(tr("ios.bookmarks"), key: "fav", add: false))
            if !collapsedSections.contains("fav") {
                if s.bookmarkItems.isEmpty {
                    for p in s.favorites { r.append(.page(p, depth: 0, section: "fav")) }
                } else {
                    // 书签按分组排列（§13.4），未分组的在前
                    let groups = s.bookmarkGroups
                    for it in s.bookmarkItems where it["group_id"].str.isEmpty { r.append(.bookmark(it)) }
                    for g in groups {
                        let items = s.bookmarkItems.filter { $0["group_id"].str == g["id"].str }
                        if items.isEmpty { continue }
                        r.append(.section(g["name"].str, key: "g:" + g["id"].str, add: false))
                        if !collapsedSections.contains("g:" + g["id"].str) { for it in items { r.append(.bookmark(it)) } }
                    }
                }
            }
        }
        if !s.shared.isEmpty {
            r.append(.section(tr("nav.shared"), key: "shared", add: false))
            if !collapsedSections.contains("shared") { for p in s.shared { r.append(.page(p, depth: 0, section: "shared")) } }
        }
        let canEdit = Role.atLeast(s.currentSpace?.role ?? "", "editor")
        r.append(.section(tr("nav.pages"), key: "pages", add: canEdit))
        if !collapsedSections.contains("pages"), let sid = s.currentSpace?.space.id {
            func add(_ parent: String?, _ depth: Int) {
                let kids = s.children(sid, parent)
                if kids.isEmpty && parent != nil { r.append(.empty(depth: depth)); return }
                for p in kids {
                    r.append(.page(p, depth: depth, section: "pages"))
                    if s.expanded.contains(p.id), !p.isFile { add(p.id, depth + 1) }
                }
            }
            add(nil, 0)
        }
        r.append(.bottom(icon: "template", title: tr("ios.template.title")) { [weak self] in self?.presentSheet(TemplatePickerViewController(mode: .browse)) })
        if canEdit { r.append(.bottom(icon: "upload", title: tr("io.import")) { [weak self] in self?.presentSheet(ImportViewController()) }) }
        r.append(.bottom(icon: "trash", title: tr("nav.trash")) { [weak self] in self?.presentSheet(TrashViewController()) })
        r.append(.bottom(icon: "settings", title: tr("nav.settings")) { [weak self] in self?.onNavigate?(); Router.settings() })
        rows = r
        table.reloadData()
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { rows.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let cell = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath) as! SidebarCell
        let current = Router.shell?.currentPageID
        switch rows[indexPath.row] {
        case .quick(let icon, let title, let badge, _):
            cell.configure(icon: icon, title: title, badge: badge)
        case .section(let title, let key, let add):
            cell.configureSection(title, collapsed: collapsedSections.contains(key), add: add ? { Router.newPage() } : nil)
        case .page(let p, let depth, _):
            let hasKids = session?.hasChildren(p.id) ?? false
            let canAdd = Role.atLeast(session?.spaceRole(p.spaceID) ?? "", "editor") && !p.isFile
            cell.configurePage(p, depth: depth, expanded: session?.expanded.contains(p.id) ?? false, hasChildren: hasKids, active: p.id == current,
                               toggle: { [weak self] in self?.session?.toggleExpanded(p.id) },
                               add: canAdd ? { Router.newPage(parent: p.id) } : nil)
        case .empty(let depth):
            cell.configureEmpty(depth: depth)
        case .bottom(let icon, let title, _):
            cell.configure(icon: icon, title: title, badge: 0)
        case .bookmark(let it):
            let kind = it["kind"].string ?? "page"
            let title = it["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? PageMeta(it["meta"]).displayTitle
            if kind == "page" {
                cell.configure(icon: "page", title: title, badge: 0)
                cell.setPageIcon(it["meta"]["icon"].str, kind: it["meta"]["kind"].string ?? "page")
            } else {
                cell.configure(icon: kind == "block" ? "hash" : (kind == "search" ? "search" : "graph"), title: title, badge: 0)
            }
        }
        return cell
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        switch rows[indexPath.row] {
        case .quick(_, _, _, let action), .bottom(_, _, let action): action()
        case .section(_, let key, _):
            if collapsedSections.contains(key) { collapsedSections.remove(key) } else { collapsedSections.insert(key) }
            rebuild()
        case .bookmark(let it):
            onNavigate?()
            let t = it["target"]
            switch it["kind"].string ?? "page" {
            case "block": Router.open(t["page_id"].str, block: t["block_id"].string)
            case "search": Router.search()
            case "graph": Router.shell?.present(UINavigationController(rootViewController: GraphViewController(scope: "all", pageID: nil)))
            default: Router.open(t["page_id"].string ?? it["meta"]["id"].str)
            }
        case .page(let p, _, _):
            if p.isFile {
                guard let s = session else { return }
                Task { await Attachments.preview(from: self, ws: s.wsID, fileID: p.raw["file_id"].string ?? p.id, name: p.title) }
                return
            }
            onNavigate?()
            Router.open(p.id)
        case .empty: break
        }
    }

    // 长按菜单（同网页版 TreeNode 的 … 菜单）
    func tableView(_ tableView: UITableView, contextMenuConfigurationForRowAt indexPath: IndexPath, point: CGPoint) -> UIContextMenuConfiguration? {
        guard case .page(let p, _, _) = rows[indexPath.row], !p.isFile, let s = session else { return nil }
        return UIContextMenuConfiguration(identifier: nil, previewProvider: nil) { [weak self] _ in
            Menus.build(PageActions.menu(for: p, session: s, from: self))
        }
    }

    // MARK: 拖动排序与改父级

    func tableView(_ tableView: UITableView, itemsForBeginning session: UIDragSession, at indexPath: IndexPath) -> [UIDragItem] {
        guard case .page(let p, _, let sec) = rows[indexPath.row], sec == "pages", !p.isFile else { return [] }
        let item = UIDragItem(itemProvider: NSItemProvider(object: p.id as NSString))
        item.localObject = p.id
        return [item]
    }

    func tableView(_ tableView: UITableView, dropSessionDidUpdate session: UIDropSession, withDestinationIndexPath dest: IndexPath?) -> UITableViewDropProposal {
        guard session.localDragSession != nil, let dest, dest.row < rows.count, case .page(_, _, let sec) = rows[dest.row], sec == "pages" else {
            return UITableViewDropProposal(operation: .cancel)
        }
        return UITableViewDropProposal(operation: .move, intent: .automatic)
    }

    func tableView(_ tableView: UITableView, performDropWith coordinator: UITableViewDropCoordinator) {
        guard let s = session, let id = coordinator.session.localDragSession?.items.first?.localObject as? String,
              let dest = coordinator.destinationIndexPath, dest.row < rows.count else { return }
        guard case .page(let target, _, _) = rows[dest.row], target.id != id else { return }
        let inside = coordinator.proposal.intent == .insertIntoDestinationIndexPath
        Task {
            do {
                if inside {
                    try await s.movePage(id, parentID: target.id)
                    s.toggleExpanded(target.id, true)
                } else {
                    let sibs = s.children(target.spaceID, target.parentID).filter { $0.id != id && !$0.isFile }
                    let idx = sibs.firstIndex { $0.id == target.id } ?? 0
                    let prev = idx > 0 ? sibs[idx - 1] : nil
                    try await s.movePage(id, spaceID: target.spaceID, parentID: target.parentID ?? "", afterID: prev?.id, first: prev == nil)
                }
            } catch { Toast.error(error) }
        }
    }

    func tableView(_ tableView: UITableView, canHandle session: UIDropSession) -> Bool { session.localDragSession != nil }
}

/// 侧栏的一行。
final class SidebarCell: UITableViewCell {
    private let twisty = UIButton(type: .system)
    private let icon = PageIconView()
    private let label = UILabel()
    private let badge = UILabel()
    private let addBtn = UIButton(type: .system)
    private var leading: NSLayoutConstraint!
    private var toggle: (() -> Void)?
    private var add: (() -> Void)?

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = .clear
        let sel = UIView()
        sel.backgroundColor = C.bgActive
        sel.layer.cornerRadius = 6
        selectedBackgroundView = sel
        twisty.tintColor = C.text3
        twisty.addAction(UIAction { [weak self] _ in self?.toggle?() }, for: .touchUpInside)
        twisty.widthAnchor.constraint(equalToConstant: 24).isActive = true
        icon.size = 18
        icon.setContentHuggingPriority(.required, for: .horizontal)
        label.font = Theme.shared.ui()
        label.adjustsFontForContentSizeCategory = true
        label.textColor = C.text2
        badge.font = .systemFont(ofSize: 11, weight: .semibold)
        badge.textColor = .white
        badge.backgroundColor = C.accent
        badge.textAlignment = .center
        badge.layer.cornerRadius = 9
        badge.clipsToBounds = true
        badge.heightAnchor.constraint(equalToConstant: 18).isActive = true
        badge.widthAnchor.constraint(greaterThanOrEqualToConstant: 18).isActive = true
        addBtn.setImage(Icon.image("plus", size: 16), for: .normal)
        addBtn.tintColor = C.text3
        addBtn.addAction(UIAction { [weak self] _ in self?.add?() }, for: .touchUpInside)
        addBtn.widthAnchor.constraint(equalToConstant: 32).isActive = true
        addBtn.accessibilityLabel = tr("nav.addSubpage")
        let row = hstack([twisty, icon, label, Spacer(), badge, addBtn], spacing: 6)
        contentView.addSubview(row)
        row.translatesAutoresizingMaskIntoConstraints = false
        leading = row.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 8)
        NSLayoutConstraint.activate([
            leading,
            row.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -8),
            row.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 2),
            row.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -2),
            row.heightAnchor.constraint(greaterThanOrEqualToConstant: Theme.shared.rowHeight - 4),
        ])
    }

    required init?(coder: NSCoder) { fatalError() }

    private func reset() {
        twisty.isHidden = true
        icon.isHidden = false
        badge.isHidden = true
        addBtn.isHidden = true
        label.font = Theme.shared.ui()
        label.textColor = C.text2
        leading.constant = 8
        toggle = nil
        add = nil
        selectionStyle = .default
        contentView.backgroundColor = .clear
        contentView.layer.cornerRadius = 6
        accessibilityTraits = .button
        accessibilityValue = nil
    }

    func configure(icon name: String, title: String, badge n: Int) {
        reset()
        icon.set("icon:" + name)
        label.text = title
        if n > 0 { badge.isHidden = false; badge.text = n > 99 ? " 99+ " : " \(n) " }
    }

    func setPageIcon(_ i: String, kind: String) { icon.set(i, kind: kind) }

    func configureSection(_ title: String, collapsed: Bool, add: (() -> Void)?) {
        reset()
        icon.isHidden = true
        label.text = title
        label.font = Theme.shared.ui(12.5, .medium)
        label.textColor = C.text3
        leading.constant = 14
        self.add = add
        addBtn.isHidden = add == nil
        accessibilityTraits = .header
        accessibilityValue = collapsed ? tr("ios.collapsed") : nil
    }

    func configurePage(_ p: PageMeta, depth: Int, expanded: Bool, hasChildren: Bool, active: Bool, toggle: @escaping () -> Void, add: (() -> Void)?) {
        reset()
        leading.constant = 2 + CGFloat(depth) * 14
        twisty.isHidden = p.isFile
        twisty.setImage(Icon.image(expanded ? "chevron-down" : "chevron-right", size: 14), for: .normal)
        twisty.alpha = hasChildren ? 1 : 0.45
        twisty.accessibilityLabel = expanded ? tr("ios.collapse") : tr("ios.expand")
        self.toggle = toggle
        if p.isFile { icon.set("icon:" + FileKinds.icon(p.title)) } else { icon.set(p.icon, kind: p.kind) }
        label.text = p.displayTitle
        if active {
            label.textColor = C.text
            label.font = Theme.shared.ui(nil, .medium)
            contentView.backgroundColor = C.bgActive
        }
        self.add = add
        addBtn.isHidden = add == nil
        if hasChildren { accessibilityValue = expanded ? tr("ios.expanded") : tr("ios.collapsed") }
    }

    func configureEmpty(depth: Int) {
        reset()
        icon.isHidden = true
        leading.constant = 32 + CGFloat(depth) * 14
        label.text = tr("common.none")
        label.textColor = C.text3
        label.font = Theme.shared.ui(13)
        selectionStyle = .none
    }
}

/// 文件扩展名 → 图标名。
enum FileKinds {
    static func icon(_ name: String, mime: String = "") -> String {
        let ext = (name as NSString).pathExtension.lowercased()
        if mime.hasPrefix("image/") || ["png", "jpg", "jpeg", "gif", "webp", "heic", "svg", "bmp", "tiff"].contains(ext) { return "image" }
        if mime.hasPrefix("video/") || ["mp4", "mov", "m4v", "webm", "avi", "mkv"].contains(ext) { return "video" }
        if mime.hasPrefix("audio/") || ["mp3", "m4a", "wav", "aac", "flac", "ogg"].contains(ext) { return "audio" }
        if ["zip", "rar", "7z", "tar", "gz", "bz2", "xz"].contains(ext) { return "archive" }
        if ["md", "markdown"].contains(ext) { return "markdown" }
        if ["swift", "go", "js", "ts", "py", "java", "c", "cpp", "h", "rs", "json", "yaml", "yml", "sh", "html", "css"].contains(ext) { return "code" }
        return "file"
    }
}

/// 同步状态点（§8.3：已同步不显示 / 同步中 / 离线 / 出错）。
final class SyncBadgeView: UIButton {
    var onTap: (() -> Void)?
    /// 服务器连接状态：没连上时（connecting / offline / auth_required）即使同步引擎还报在线也按离线显示
    var server = ServerState.unknown

    init() {
        super.init(frame: .zero)
        tintColor = C.text3
        addAction(UIAction { [weak self] _ in self?.onTap?() }, for: .touchUpInside)
        widthAnchor.constraint(equalToConstant: 28).isActive = true
        isHidden = true
    }

    required init?(coder: NSCoder) { fatalError() }

    func set(_ st: SyncStatus) {
        imageView?.layer.removeAnimation(forKey: "spin")
        var state = st.state
        if ["connecting", "offline", "auth_required"].contains(server.state) && state != "error" { state = "offline" }
        switch state {
        case "syncing":
            isHidden = false
            setImage(Icon.image("refresh", size: 15), for: .normal)
            tintColor = C.text3
            accessibilityLabel = tr("ios.sync.syncing")
            if !Theme.shared.reduceMotion {
                let r = CABasicAnimation(keyPath: "transform.rotation")
                r.toValue = Double.pi * 2
                r.duration = 1.2
                r.repeatCount = .infinity
                imageView?.layer.add(r, forKey: "spin")
            }
        case "offline":
            isHidden = false
            setImage(Icon.image("cloud", size: 16), for: .normal)
            tintColor = C.text3
            accessibilityLabel = tr("ios.sync.offline_pending", ["n": String(st.pending)])
        case "error":
            isHidden = false
            setImage(Icon.image("warning", size: 15), for: .normal)
            tintColor = C.danger
            accessibilityLabel = st.error
        default:
            isHidden = st.pending == 0 && st.conflicts == 0
            setImage(Icon.image("cloud-up", size: 15), for: .normal)
            tintColor = st.conflicts > 0 ? C.warning : C.text3
            accessibilityLabel = tr("ios.sync.pending", ["n": String(st.pending)])
        }
    }
}
