import LemonNoteShared
import UIKit

/// 页面行（首页最近、搜索结果、收件箱等列表通用）。
final class PageRowCell: UITableViewCell {
    let icon = PageIconView()
    let title = UILabel()
    let sub = UILabel()
    let extra = UILabel()
    let dot = UIView()

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        backgroundColor = .clear
        icon.size = 20
        icon.setContentHuggingPriority(.required, for: .horizontal)
        title.font = Theme.shared.ui(16, .medium)
        title.textColor = C.text
        title.adjustsFontForContentSizeCategory = true
        sub.font = Theme.shared.ui(13)
        sub.textColor = C.text3
        sub.numberOfLines = 2
        sub.adjustsFontForContentSizeCategory = true
        extra.font = Theme.shared.ui(12)
        extra.textColor = C.text3
        extra.setContentHuggingPriority(.required, for: .horizontal)
        extra.setContentCompressionResistancePriority(.required, for: .horizontal)
        dot.backgroundColor = C.accent
        dot.layer.cornerRadius = 4
        dot.translatesAutoresizingMaskIntoConstraints = false
        dot.widthAnchor.constraint(equalToConstant: 8).isActive = true
        dot.heightAnchor.constraint(equalToConstant: 8).isActive = true
        let text = vstack([title, sub], spacing: 2)
        let row = hstack([dot, icon, text, extra], spacing: 10, align: .center)
        contentView.addSubview(row)
        row.pin(to: contentView, insets: UIEdgeInsets(top: 9, left: 16, bottom: 9, right: 16))
    }

    required init?(coder: NSCoder) { fatalError() }

    func set(icon i: String, kind: String = "page", title t: String, sub s: String?, extra e: String? = nil, unread: Bool = false) {
        icon.set(i, kind: kind)
        title.text = t
        sub.text = s
        sub.isHidden = (s ?? "").isEmpty
        extra.text = e
        extra.isHidden = (e ?? "").isEmpty
        dot.isHidden = !unread
    }
}

// MARK: - 首页

/// 首页（网页版 HomeView.vue + 手机版首页）：问候、最近访问、书签、今天的日记、新建页面。
final class HomeViewController: UITableViewController {
    private var recent: [(PageMeta, Double)] = []

    init() { super.init(style: .insetGrouped) }
    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        ResourceCounter.inc("view.home")
        tableView.register(PageRowCell.self, forCellReuseIdentifier: "p")
        tableView.backgroundColor = C.bg
        navigationItem.largeTitleDisplayMode = .always
        navigationController?.navigationBar.prefersLargeTitles = Theme.shared.isPhone
        if traitCollection.horizontalSizeClass == .compact {
            navigationItem.leftBarButtonItem = UIBarButtonItem(image: Icon.image("menu", size: 20), primaryAction: UIAction { _ in Router.shell?.showSidebar() })
            navigationItem.rightBarButtonItems = [
                UIBarButtonItem(image: Icon.image("assistant", size: 20), primaryAction: UIAction { _ in Router.agent() }),
                UIBarButtonItem(image: Icon.image("settings", size: 20), primaryAction: UIAction { _ in Router.settings() }),
            ]
        }
        refreshControl = UIRefreshControl()
        refreshControl?.addAction(UIAction { [weak self] _ in Task { await self?.load(); self?.refreshControl?.endRefreshing() } }, for: .valueChanged)
        Session.current?.sideChanged.observe(self) { [weak self] in self?.tableView.reloadData() }
        Session.current?.meChanged.observe(self) { [weak self] in self?.updateTitle() }
        Theme.shared.changed.observe(self) { [weak self] in self?.tableView.backgroundColor = C.bg; self?.tableView.reloadData() }
        updateTitle()
        Task { await load() }
    }

    deinit { ResourceCounter.dec("view.home") }

    override func viewWillAppear(_ animated: Bool) {
        super.viewWillAppear(animated)
        Task { await load() }
    }

    private func updateTitle() {
        let h = Calendar.current.component(.hour, from: Date())
        let key = h < 6 ? "ios.greeting.night" : h < 12 ? "ios.greeting.morning" : h < 18 ? "ios.greeting.afternoon" : "ios.greeting.evening"
        let name = Session.current?.me?.displayName ?? ""
        title = name.isEmpty ? tr(key) : tr(key) + "，" + name
    }

    private func load() async {
        guard let s = Session.current, let r = try? await s.get("/api/recent") else { return }
        recent = r["pages"].arrayValue.map { (PageMeta($0["meta"]), $0["visited_at"].double ?? 0) }
        tableView.reloadData()
    }

    override func numberOfSections(in tableView: UITableView) -> Int { 3 }

    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        [nil, tr("nav.recent"), tr("ios.bookmarks")][section]
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        switch section {
        case 0: return 2
        case 1: return max(1, min(20, recent.count))
        default: return Session.current?.favorites.count ?? 0
        }
    }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "p", for: indexPath) as! PageRowCell
        c.backgroundColor = C.bgSoft
        switch indexPath.section {
        case 0:
            if indexPath.row == 0 { c.set(icon: "icon:new-page", title: tr("nav.newPage"), sub: nil) } else { c.set(icon: "icon:calendar", title: tr("ios.daily.today"), sub: nil) }
        case 1:
            if recent.isEmpty { c.set(icon: "icon:clock", title: tr("common.none"), sub: nil); c.title.textColor = C.text3; return c }
            c.title.textColor = C.text
            let (p, at) = recent[indexPath.row]
            c.set(icon: p.icon, kind: p.kind, title: p.displayTitle, sub: Session.current?.pathText(p.id), extra: TimeText.relative(at))
        default:
            let p = Session.current!.favorites[indexPath.row]
            c.set(icon: p.icon, kind: p.kind, title: p.displayTitle, sub: Session.current?.pathText(p.id))
        }
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        switch indexPath.section {
        case 0: if indexPath.row == 0 { Router.newPage() } else { DailyNotes.openToday() }
        case 1: if !recent.isEmpty { Router.open(recent[indexPath.row].0.id) }
        default: if let p = Session.current?.favorites[indexPath.row] { Router.open(p.id) }
        }
    }
}

// MARK: - 搜索

/// 搜索（网页版 SearchDialog.vue）：本地标题匹配 + 服务器全文搜索（带片段）。
final class SearchViewController: UITableViewController, UISearchResultsUpdating, UISearchBarDelegate {
    private let search = UISearchController(searchResultsController: nil)
    private var results: [(PageMeta, String?)] = []
    private var task: Task<Void, Never>?

    init() { super.init(style: .plain) }
    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("nav.search")
        tableView.register(PageRowCell.self, forCellReuseIdentifier: "p")
        tableView.backgroundColor = C.bg
        tableView.keyboardDismissMode = .onDrag
        search.searchResultsUpdater = self
        search.obscuresBackgroundDuringPresentation = false
        search.searchBar.placeholder = tr("ios.search.placeholder")
        search.searchBar.delegate = self
        navigationItem.searchController = search
        navigationItem.hidesSearchBarWhenScrolling = false
        if presentingViewController != nil { navigationItem.leftBarButtonItem = closeButton() }
        navigationItem.rightBarButtonItem = UIBarButtonItem(image: Icon.image("terminal", size: 20), primaryAction: UIAction { [weak self] _ in
            self?.present(UINavigationController(rootViewController: CommandPaletteViewController()), animated: true)
        })
        update("")
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        focus()
    }

    func focus() {
        DispatchQueue.main.async { self.search.searchBar.becomeFirstResponder() }
    }

    func updateSearchResults(for searchController: UISearchController) { update(searchController.searchBar.text ?? "") }

    private func update(_ q: String) {
        guard let s = Session.current else { return }
        let text = q.trimmingCharacters(in: .whitespaces)
        let all = s.pages.values.filter { $0.trashedAt == nil && !$0.isFile }
        var local: [(PageMeta, String?)]
        if text.isEmpty {
            local = s.recent.compactMap { s.pages[$0] }.map { ($0, nil) }
            if local.isEmpty { local = all.sorted { $0.updatedAt > $1.updatedAt }.prefix(15).map { ($0, nil) } }
        } else {
            local = Fuzzy.filter(Array(all), query: text) { $0.title }.prefix(20).map { ($0, nil) }
        }
        results = local
        tableView.reloadData()
        task?.cancel()
        guard !text.isEmpty else { return }
        task = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 180_000_000)
            guard !Task.isCancelled, let r = try? await s.get("/api/search", query: ["q": JSON(text), "limit": 20]) else { return }
            guard let self, !Task.isCancelled else { return }
            var seen = Set(self.results.map { $0.0.id })
            for it in r["results"].arrayValue {
                let m = PageMeta(it["meta"])
                if seen.insert(m.id).inserted { self.results.append((m, it["snippet"].string)) } else if let i = self.results.firstIndex(where: { $0.0.id == m.id }) {
                    self.results[i].1 = it["snippet"].string
                }
            }
            self.tableView.reloadData()
        }
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { results.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "p", for: indexPath) as! PageRowCell
        let (p, snip) = results[indexPath.row]
        c.set(icon: p.icon, kind: p.kind, title: p.displayTitle, sub: snip ?? Session.current?.pathText(p.id), extra: p.updatedAt > 0 ? TimeText.relative(p.updatedAt) : nil)
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        let id = results[indexPath.row].0.id
        search.searchBar.resignFirstResponder()
        if presentingViewController != nil { dismiss(animated: true) { Router.open(id) } } else { Router.open(id) }
    }
}

// MARK: - 快速切换（§13.5）

/// 快速切换：模糊匹配标题、别名、路径（拼音首字母由服务器的 mode=titles 处理），最近打开的排前；没有匹配时可新建同名页面。
final class QuickSwitcherViewController: UITableViewController, UISearchResultsUpdating {
    private let search = UISearchController(searchResultsController: nil)
    private var results: [PageMeta] = []
    private var query = ""
    private var task: Task<Void, Never>?

    init() { super.init(style: .plain) }
    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("ios.quick_switch")
        tableView.register(PageRowCell.self, forCellReuseIdentifier: "p")
        search.searchResultsUpdater = self
        search.obscuresBackgroundDuringPresentation = false
        search.searchBar.placeholder = tr("ios.quick_switch.placeholder")
        navigationItem.searchController = search
        navigationItem.hidesSearchBarWhenScrolling = false
        navigationItem.leftBarButtonItem = closeButton()
        update("")
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        search.searchBar.becomeFirstResponder()
    }

    func updateSearchResults(for searchController: UISearchController) { update(searchController.searchBar.text ?? "") }

    private func update(_ q: String) {
        guard let s = Session.current else { return }
        query = q.trimmingCharacters(in: .whitespaces)
        let recentIDs = s.recent
        let all = s.pages.values.filter { $0.trashedAt == nil && !$0.isFile }
        if query.isEmpty {
            results = recentIDs.compactMap { s.pages[$0] }
        } else {
            results = Fuzzy.filter(Array(all), query: query) { $0.title + " " + s.pathText($0.id) }
        }
        tableView.reloadData()
        task?.cancel()
        guard !query.isEmpty else { return }
        let q2 = query
        task = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 120_000_000)
            guard !Task.isCancelled, let r = try? await s.get("/api/search", query: ["q": JSON(q2), "mode": "titles", "limit": 30]), let self, !Task.isCancelled else { return }
            let remote = r["results"].arrayValue.map { PageMeta($0["meta"].isObject ? $0["meta"] : $0) }
            var seen = Set<String>()
            // 服务器结果（含别名、拼音匹配）优先，其次本地；最近打开的提前
            var merged = (remote + self.results).filter { seen.insert($0.id).inserted }
            merged.sort { (recentIDs.firstIndex(of: $0.id) ?? 999) < (recentIDs.firstIndex(of: $1.id) ?? 999) }
            self.results = merged
            self.tableView.reloadData()
        }
    }

    override func numberOfSections(in tableView: UITableView) -> Int { 2 }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        section == 0 ? results.count : (query.isEmpty ? 0 : 1)
    }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "p", for: indexPath) as! PageRowCell
        if indexPath.section == 1 {
            c.set(icon: "icon:plus", title: tr("ios.quick_switch.create", ["name": query]), sub: nil)
        } else {
            let p = results[indexPath.row]
            c.set(icon: p.icon, kind: p.kind, title: p.displayTitle, sub: Session.current?.pathText(p.id))
        }
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        if indexPath.section == 1 {
            let name = query
            dismiss(animated: true) {
                guard let s = Session.current else { return }
                Task {
                    do { let m = try await s.createPage(title: name); Router.open(m.id) } catch { Toast.error(error) }
                }
            }
            return
        }
        let id = results[indexPath.row].id
        dismiss(animated: true) { Router.open(id) }
    }
}

// MARK: - 收件箱

/// 收件箱（网页版 InboxButton.vue）：分享给我、评论回复、@ 提及；未读数实时更新，可逐条或全部标为已读。
final class InboxViewController: UITableViewController {
    private var items: [JSON] = []

    init() { super.init(style: .plain) }
    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("inbox.title")
        tableView.register(PageRowCell.self, forCellReuseIdentifier: "p")
        tableView.backgroundColor = C.bg
        if presentingViewController != nil { navigationItem.leftBarButtonItem = closeButton() }
        navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("inbox.readAll"), primaryAction: UIAction { [weak self] _ in self?.readAll() })
        refreshControl = UIRefreshControl()
        refreshControl?.addAction(UIAction { [weak self] _ in Task { await self?.load(); self?.refreshControl?.endRefreshing() } }, for: .valueChanged)
        Session.current?.on("notifications", owner: self) { [weak self] _ in Task { await self?.load() } }
        Task { await load() }
    }

    override func viewWillAppear(_ animated: Bool) {
        super.viewWillAppear(animated)
        Task { await load() }
    }

    private func load() async {
        guard let s = Session.current, let r = try? await s.get("/api/notifications", query: ["limit": 50]) else { return }
        items = r["items"].arrayValue
        s.setUnread(r["unread"].intValue)
        tableView.backgroundView = items.isEmpty ? EmptyStateView(icon: "inbox", text: tr("inbox.empty")) : nil
        tableView.reloadData()
    }

    private func readAll() {
        guard let s = Session.current else { return }
        Task {
            _ = try? await s.post("/api/notifications/read", ["all": true])
            await load()
        }
    }

    private func text(_ it: JSON) -> String {
        let name = it["actor_name"].str
        switch it["kind"].str {
        case "share": return tr("inbox.share", ["name": name, "role": tr("share.roles." + (it["detail"]["role"].string ?? "viewer"))])
        case "comment": return tr("inbox.comment", ["name": name])
        case "mention": return tr("inbox.mention", ["name": name])
        default: return it["kind"].str
        }
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { items.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "p", for: indexPath) as! PageRowCell
        let it = items[indexPath.row]
        var sub = (it["page_title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"))
        if it["kind"].str == "comment", let ex = it["detail"]["excerpt"].string, !ex.isEmpty { sub += " · " + ex }
        c.set(icon: it["page_icon"].str, kind: it["page_kind"].string ?? "page", title: text(it), sub: sub, extra: TimeText.relative(it["created_at"].double ?? 0),
              unread: it["read_at"].isNull)
        c.title.font = Theme.shared.ui(15)
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        let it = items[indexPath.row]
        guard let s = Session.current else { return }
        if it["read_at"].isNull {
            items[indexPath.row]["read_at"] = JSON(Date().timeIntervalSince1970 * 1000)
            s.setUnread(max(0, s.unread - 1))
            Task { _ = try? await s.post("/api/notifications/read", ["ids": [it["id"]]]) }
        }
        let pid = it["page_id"].str
        guard !pid.isEmpty else { return }
        if presentingViewController != nil { dismiss(animated: true) { Router.open(pid) } } else { Router.open(pid) }
    }
}

// MARK: - 页面的通用操作（侧栏长按、页面「…」菜单共用）

enum PageActions {
    static func menu(for p: PageMeta, session s: Session, from vc: UIViewController?) -> [MenuItem] {
        let canEdit = Role.atLeast(s.spaceRole(p.spaceID), "editor")
        var items: [MenuItem] = [
            .item(s.isFavorite(p.id) ? tr("page.unfavorite") : tr("page.favorite"), s.isFavorite(p.id) ? "star-filled" : "star") {
                Task { do { try await s.setFavorite(p.id, !s.isFavorite(p.id)) } catch { Toast.error(error) } }
            },
            .item(tr("page.copyLink"), "link") { copyLink(p.id) },
            .item(tr("editor.addToChat"), "assistant") { ChatRefs.add(["kind": JSON(p.isDatabase ? "database" : "page"), "id": JSON(p.id), "title": JSON(p.title), "icon": JSON(p.icon)]) },
        ]
        if canEdit {
            items.append(.item(tr("page.duplicate"), "duplicate") {
                Task { do { let m = try await s.duplicatePage(p.id); Router.open(m.id) } catch { Toast.error(error) } }
            })
            items.append(.item(tr("page.moveTo"), "move") {
                guard let vc else { return }
                vc.presentSheet(MovePageViewController(pageID: p.id))
            })
            items.append(.item(tr("common.rename"), "edit") {
                guard let vc else { return }
                Task {
                    guard let t = await Dialog.prompt(vc, title: tr("common.rename"), text: p.title) else { return }
                    do {
                        let r = try await s.patch("/api/pages/\(p.id)", ["title": JSON(t)])
                        s.upsert(json: r["page"])
                    } catch { Toast.error(error) }
                }
            })
            items.append(.group([.item(tr("page.moveToTrash"), "trash", danger: true) {
                guard let vc else { return }
                Task {
                    guard await Dialog.confirm(vc, title: tr("page.moveToTrash"), message: p.displayTitle, ok: tr("page.moveToTrash"), danger: true) else { return }
                    do {
                        try await s.trashPage(p.id)
                        if Router.shell?.currentPageID == p.id { Router.home() }
                    } catch { Toast.error(error) }
                }
            }]))
        }
        return items
    }

    /// 页面链接：服务器地址 + /p/<id>（网页版能打开）。
    static func copyLink(_ id: String, block: String? = nil) {
        guard let s = Session.current else { return }
        var u = s.workspace.url + "/p/" + id
        if let block { u += "#" + block }
        UIPasteboard.general.string = u
        Toast.show(tr("common.copied"), .success)
    }
}

/// 「移动到」：选择新的上级页面（或空间根）。
final class MovePageViewController: UITableViewController, UISearchResultsUpdating {
    private let pageID: String
    private var list: [PageMeta] = []
    private let search = UISearchController(searchResultsController: nil)

    init(pageID: String) {
        self.pageID = pageID
        super.init(style: .plain)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("page.moveTo")
        navigationItem.leftBarButtonItem = closeButton()
        tableView.register(PageRowCell.self, forCellReuseIdentifier: "p")
        search.searchResultsUpdater = self
        search.obscuresBackgroundDuringPresentation = false
        navigationItem.searchController = search
        navigationItem.hidesSearchBarWhenScrolling = false
        update("")
    }

    func updateSearchResults(for searchController: UISearchController) { update(searchController.searchBar.text ?? "") }

    private func update(_ q: String) {
        guard let s = Session.current else { return }
        // 不能移到自己或自己的子孙下面
        var banned: Set<String> = [pageID]
        var changed = true
        while changed {
            changed = false
            for p in s.pages.values where p.parentID.map({ banned.contains($0) }) == true && !banned.contains(p.id) { banned.insert(p.id); changed = true }
        }
        let cand = s.pages.values.filter { !banned.contains($0.id) && $0.trashedAt == nil && !$0.isFile && $0.databaseID == nil && !$0.isDatabase }
        list = Fuzzy.filter(Array(cand), query: q) { $0.title }.prefix(80).map { $0 }
        tableView.reloadData()
    }

    override func numberOfSections(in tableView: UITableView) -> Int { 2 }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        section == 0 ? (Session.current?.spaces.count ?? 0) : list.count
    }

    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? { section == 0 ? tr("nav.spaces") : tr("nav.pages") }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "p", for: indexPath) as! PageRowCell
        if indexPath.section == 0, let e = Session.current?.spaces[indexPath.row] {
            c.set(icon: "icon:" + (e.space.kind == "personal" ? "user" : "users"), title: e.space.name, sub: tr("io.spaceRoot"))
        } else {
            let p = list[indexPath.row]
            c.set(icon: p.icon, kind: p.kind, title: p.displayTitle, sub: Session.current?.pathText(p.id))
        }
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        guard let s = Session.current else { return }
        let id = pageID
        let target: (String?, String?) = indexPath.section == 0 ? (s.spaces[indexPath.row].space.id, "") : (list[indexPath.row].spaceID, list[indexPath.row].id)
        Task {
            do {
                let sibs = s.children(target.0 ?? s.currentSpaceID, target.1?.isEmpty == true ? nil : target.1)
                try await s.movePage(id, spaceID: target.0, parentID: target.1, afterID: sibs.last(where: { !$0.isFile })?.id)
                dismiss(animated: true)
            } catch { Toast.error(error) }
        }
    }
}
