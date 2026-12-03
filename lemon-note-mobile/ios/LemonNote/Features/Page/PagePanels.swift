import LemonNoteShared
import UIKit
import UniformTypeIdentifiers

// MARK: - 评论（网页版 CommentsPanel.vue）

/// 评论：段落批注线程 + 页面讨论；回复、编辑、删除、解决与重新打开，实时更新。
final class CommentsViewController: UITableViewController {
    private let pageID: String
    private var draft: (blockID: String, quote: String)?
    private let onCreated: ((String) -> Void)?
    private weak var host: PageViewController?
    private var threads: [JSON] = []
    private var canComment = false
    private var canModerate = false
    private var showResolved = false
    private let input = UITextView()
    private let inputBar = UIView()

    init(pageID: String, draft: (String, String)? = nil, onCreated: ((String) -> Void)? = nil, host: PageViewController?) {
        self.pageID = pageID
        self.draft = draft.map { (blockID: $0.0, quote: $0.1) }
        self.onCreated = onCreated
        self.host = host
        super.init(style: .insetGrouped)
    }

    required init?(coder: NSCoder) { fatalError() }

    private var shown: [JSON] { threads.filter { showResolved || ($0["resolved_at"].double ?? 0) <= 0 } }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("comments.title")
        if navigationController?.viewControllers.first === self, presentingViewController != nil { navigationItem.leftBarButtonItem = closeButton() }
        navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("comments.showResolved"), primaryAction: UIAction { [weak self] _ in
            guard let self else { return }
            self.showResolved.toggle()
            self.tableView.reloadData()
        })
        tableView.register(CommentCell.self, forCellReuseIdentifier: "c")
        tableView.keyboardDismissMode = .interactive
        input.font = Theme.shared.ui(15)
        input.backgroundColor = C.bgSoft
        input.layer.cornerRadius = 8
        input.isScrollEnabled = false
        Session.current?.on("comments", owner: self) { [weak self] d in
            guard let self, d["page_id"].str == self.pageID else { return }
            Task { await self.load() }
        }
        Task { await load() }
    }

    override var inputAccessoryView: UIView? { canComment ? composer : nil }
    override var canBecomeFirstResponder: Bool { true }

    private lazy var composer: UIView = {
        let bar = UIInputView(frame: CGRect(x: 0, y: 0, width: 320, height: 56), inputViewStyle: .default)
        bar.allowsSelfSizing = true
        let send = IconButton("send", size: 20, label: tr("comments.send"), tint: C.accent) { [weak self] in self?.submit() }
        let quote = UILabel(draft.map { "「\($0.quote.prefix(60))」" } ?? "", font: Theme.shared.ui(12), color: C.text3, lines: 1)
        quote.isHidden = draft == nil
        let row = hstack([input, send], spacing: 8, align: .bottom)
        let s = vstack([quote, row], spacing: 4)
        bar.addSubview(s)
        s.pin(to: bar, insets: UIEdgeInsets(top: 8, left: 12, bottom: 8, right: 8), safe: true)
        input.heightAnchor.constraint(greaterThanOrEqualToConstant: 36).isActive = true
        input.heightAnchor.constraint(lessThanOrEqualToConstant: 120).isActive = true
        return bar
    }()

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        becomeFirstResponder()
        if draft != nil { input.becomeFirstResponder() }
    }

    private func load() async {
        guard let s = Session.current, let r = try? await s.get("/api/pages/\(pageID)/comments", query: ["resolved": "1"]) else { return }
        threads = r["threads"].arrayValue
        canComment = r["can_comment"].boolValue
        canModerate = r["can_moderate"].boolValue
        reloadInputViews()
        tableView.backgroundView = shown.isEmpty ? EmptyStateView(icon: "comment", text: tr("comments.empty")) : nil
        tableView.reloadData()
    }

    private func submit() {
        let body = input.text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !body.isEmpty, let s = Session.current else { return }
        Task {
            do {
                var req: JSON = ["body": JSON(body)]
                if let d = draft { req["block_id"] = JSON(d.blockID); req["anchor"] = JSON(d.quote) }
                if let t = replyTo { req["thread_id"] = JSON(t) }
                let r = try await s.post("/api/pages/\(pageID)/comments", req)
                if draft != nil { onCreated?(r["thread"]["id"].str) }
                draft = nil
                replyTo = nil
                input.text = ""
                input.placeholder("")
                await load()
            } catch { Toast.error(error) }
        }
    }

    private var replyTo: String?

    override func numberOfSections(in tableView: UITableView) -> Int { shown.count }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { shown[section]["comments"].arrayValue.count }

    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        let th = shown[section]
        let a = th["anchor"].str
        var t = a.isEmpty ? tr("comments.pageComment") : "「\(a.prefix(80))」"
        if (th["resolved_at"].double ?? 0) > 0 { t += " · " + tr("comments.resolvedBy", ["name": Session.current?.userName(th["resolved_by"].str) ?? ""]) }
        return t
    }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath) as! CommentCell
        c.set(shown[indexPath.section]["comments"][indexPath.row])
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        let th = shown[indexPath.section]
        if !th["anchor"].str.isEmpty { host?.revealComment(th["id"].str) }
    }

    override func tableView(_ tableView: UITableView, contextMenuConfigurationForRowAt indexPath: IndexPath, point: CGPoint) -> UIContextMenuConfiguration? {
        let th = shown[indexPath.section]
        let cm = th["comments"][indexPath.row]
        let mine = cm["created_by"].str == Session.current?.me?.id
        let resolved = (th["resolved_at"].double ?? 0) > 0
        return UIContextMenuConfiguration(identifier: nil, previewProvider: nil) { [weak self] _ in
            var items: [MenuItem] = []
            if self?.canComment == true {
                items.append(.item(tr("comments.reply").trimmingCharacters(in: CharacterSet(charactersIn: "…")), "comment") {
                    self?.replyTo = th["id"].str
                    self?.input.becomeFirstResponder()
                })
                items.append(.item(resolved ? tr("comments.reopen") : tr("comments.resolve"), "check") { self?.resolve(th, !resolved) })
            }
            if mine { items.append(.item(tr("common.edit"), "edit") { self?.edit(cm) }) }
            if mine || self?.canModerate == true { items.append(.group([.item(tr("common.delete"), "trash", danger: true) { self?.remove(cm) }])) }
            return Menus.build(items)
        }
    }

    private func resolve(_ th: JSON, _ v: Bool) {
        guard let s = Session.current else { return }
        Task { do { try await s.post("/api/comment-threads/\(th["id"].str)/resolve", ["resolved": JSON(v)]); await load() } catch { Toast.error(error) } }
    }

    private func edit(_ cm: JSON) {
        guard let s = Session.current else { return }
        Task {
            guard let b = await Dialog.prompt(self, title: tr("common.edit"), text: cm["body"].str), !b.isEmpty else { return }
            do { try await s.patch("/api/comments/\(cm["id"].str)", ["body": JSON(b)]); await load() } catch { Toast.error(error) }
        }
    }

    private func remove(_ cm: JSON) {
        guard let s = Session.current else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("comments.deleteTitle"), message: String(cm["body"].str.prefix(80)), danger: true) else { return }
            do {
                let r = try await s.del("/api/comments/\(cm["id"].str)")
                if r["thread_deleted"].boolValue { host?.removeCommentMark(cm["thread_id"].str) }
                await load()
            } catch { Toast.error(error) }
        }
    }
}

extension UITextView {
    func placeholder(_ s: String) {}
}

final class CommentCell: UITableViewCell {
    private let avatar = AvatarView(size: 26)
    private let name = UILabel()
    private let time = UILabel()
    private let body = UILabel()

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        name.font = Theme.shared.ui(14, .semibold)
        time.font = Theme.shared.ui(12)
        time.textColor = C.text3
        body.font = Theme.shared.ui(15)
        body.numberOfLines = 0
        let s = hstack([avatar, vstack([hstack([name, time, Spacer()], spacing: 6), body], spacing: 3)], spacing: 10, align: .top)
        contentView.addSubview(s)
        s.pin(to: contentView, insets: UIEdgeInsets(top: 10, left: 14, bottom: 10, right: 14))
    }

    required init?(coder: NSCoder) { fatalError() }

    func set(_ c: JSON) {
        let n = Session.current?.userName(c["created_by"].str) ?? ""
        avatar.set(name: n)
        name.text = n
        var t = TimeText.relative(c["created_at"].double ?? 0)
        if (c["updated_at"].double ?? 0) > (c["created_at"].double ?? 0) + 1000 { t += " · " + tr("comments.edited") }
        time.text = t
        body.text = c["body"].str
    }
}

// MARK: - 分享（网页版 ShareDialog.vue）

/// 分享：邀请本系统用户（按页面授予角色，子页面继承，可自行退出）；发布到网页（公开链接、口令、有效期、含子页面、收录、重置、取消）。
final class ShareViewController: UITableViewController, UISearchBarDelegate {
    private let pageID: String
    private let pageTitle: String
    private var data: JSON = .null
    private var tab = 0
    private var query = ""
    static let roles = ["admin", "editor", "commenter", "viewer"]

    init(pageID: String, title: String, role: String) {
        self.pageID = pageID
        pageTitle = title
        super.init(style: .insetGrouped)
    }

    required init?(coder: NSCoder) { fatalError() }

    private var base: String { "/api/pages/\(pageID)/sharing" }
    private var manage: Bool { data["can_manage"].boolValue }
    private var direct: [JSON] { data["users"].arrayValue.filter { !$0["inherited"].boolValue } }
    private var inherited: [JSON] { data["users"].arrayValue.filter { $0["inherited"].boolValue } }
    private var candidates: [UserInfo] {
        let q = query.lowercased().trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return [] }
        let taken = Set(direct.map { $0["user"]["id"].str })
        return (Session.current?.userList ?? []).filter { $0.id != Session.current?.me?.id && !taken.contains($0.id) && ($0.displayName.lowercased().contains(q) || $0.username.lowercased().contains(q)) }.prefix(8).map { $0 }
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        navigationItem.leftBarButtonItem = closeButton()
        let seg = UISegmentedControl(items: [tr("share.invite"), tr("share.publish")])
        seg.selectedSegmentIndex = 0
        seg.addAction(UIAction { [weak self, weak seg] _ in self?.tab = seg?.selectedSegmentIndex ?? 0; self?.tableView.reloadData() }, for: .valueChanged)
        navigationItem.titleView = seg
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        Task { await load() }
    }

    private func load() async {
        guard let s = Session.current else { return }
        do { data = try await s.get(base); tableView.reloadData() } catch { Toast.error(error) }
    }

    private func run(_ f: @escaping () async throws -> JSON) {
        Task {
            do { data = try await f(); tableView.reloadData() } catch { Toast.error(error) }
        }
    }

    // 邀请页：搜索 / 候选 / 直接分享 / 继承 / 空间；发布页：状态与选项
    private var sections: [String] {
        if tab == 0 {
            var s = manage ? ["search", "candidates"] : ["nomanage"]
            s += ["direct", "inherited", "space"]
            return s
        }
        if !data["public_enabled"].boolValue && data["public"].isNull { return ["disabled"] }
        return data["public"].isNull ? ["publish", "inheritedPublic"] : ["link", "options", "danger"]
    }

    override func numberOfSections(in tableView: UITableView) -> Int { sections.count }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        switch sections[section] {
        case "candidates": return candidates.count
        case "direct": return direct.count
        case "inherited": return inherited.count
        case "inheritedPublic": return data["inherited_public"].arrayValue.count
        case "options": return 4
        case "danger": return 2
        default: return 1
        }
    }

    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        switch sections[section] {
        case "direct": return direct.isEmpty ? nil : tr("share.invite")
        case "inherited": return inherited.isEmpty ? nil : tr("ios.share.inherited")
        case "publish": return tr("share.publishTitle")
        default: return nil
        }
    }

    override func tableView(_ tableView: UITableView, titleForFooterInSection section: Int) -> String? {
        sections[section] == "publish" ? tr("share.publishTip") : nil
    }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        c.contentView.subviews.forEach { $0.removeFromSuperview() }
        c.accessoryView = nil
        c.accessoryType = .none
        var cfg = c.defaultContentConfiguration()
        switch sections[indexPath.section] {
        case "search":
            let sb = UISearchBar()
            sb.placeholder = tr("share.invitePh")
            sb.searchBarStyle = .minimal
            sb.text = query
            sb.delegate = self
            c.contentView.addSubview(sb)
            sb.pin(to: c.contentView)
            return c
        case "nomanage": cfg.text = tr("share.noManage"); cfg.textProperties.color = C.text3
        case "candidates":
            let u = candidates[indexPath.row]
            cfg.text = u.displayName
            cfg.secondaryText = "@" + u.username
            cfg.image = Icon.image("plus", size: 16)
        case "direct", "inherited":
            let u = (sections[indexPath.section] == "direct" ? direct : inherited)[indexPath.row]
            let me = u["user"]["id"].str == Session.current?.me?.id
            cfg.text = u["user"]["display_name"].str + (me ? tr("share.you") : "")
            cfg.secondaryText = u["inherited"].boolValue ? tr("share.inheritedFrom", ["page": u["page_title"].str]) : "@" + u["user"]["username"].str
            let b = UIButton(type: .system)
            b.setTitle(tr("share.roles." + u["role"].str), for: .normal)
            b.showsMenuAsPrimaryAction = true
            b.isEnabled = !u["inherited"].boolValue && (manage || me)
            let uid = u["user"]["id"].str
            var items: [MenuItem] = manage ? ShareViewController.roles.map { r in
                .item(tr("share.roles." + r), nil, checked: u["role"].str == r) { [weak self] in
                    guard let self, let s = Session.current else { return }
                    self.run { try await s.put("\(self.base)/users/\(uid)", ["role": JSON(r)]) }
                }
            } : []
            items.append(.group([.item(me ? tr("share.leave") : tr("share.removeAccess"), "trash", danger: true) { [weak self] in self?.removeUser(uid, me: me) }]))
            b.menu = Menus.build(items)
            b.sizeToFit()
            c.accessoryView = b
        case "space":
            let sp = data["space"]
            cfg.image = Icon.image(sp["kind"].str == "personal" ? "user" : "users", size: 18)
            cfg.text = sp["name"].str
            cfg.secondaryText = sp["kind"].str == "personal" ? tr("share.onlyYou") : tr("share.spaceMembers", ["n": String(sp["members"].intValue)])
        case "disabled": cfg.text = tr("share.disabledByAdmin"); cfg.textProperties.color = C.text3
        case "publish":
            cfg.text = tr("share.publishBtn")
            cfg.textProperties.color = manage ? C.accent : C.text3
            cfg.image = Icon.image("globe", size: 18)
        case "inheritedPublic":
            let p = data["inherited_public"][indexPath.row]
            cfg.text = tr("share.inheritedPublic", ["page": p["page_title"].str])
            cfg.textProperties.numberOfLines = 0
        case "link":
            let pub = data["public"]
            cfg.text = (pub["expired"].boolValue ? tr("share.expired") : tr("share.live")) + " · " + tr("share.copyLink")
            cfg.secondaryText = (Session.current?.workspace.url ?? "") + pub["path"].str
            cfg.image = Icon.image("link", size: 18)
        case "options":
            let pub = data["public"]
            switch indexPath.row {
            case 0:
                cfg.text = tr("share.includeChildren")
                c.accessoryView = switchView(pub["include_children"].boolValue) { [weak self] v in self?.publish(["include_children": JSON(v)]) }
            case 1:
                cfg.text = tr("share.allowIndex")
                c.accessoryView = switchView(pub["allow_index"].boolValue) { [weak self] v in self?.publish(["allow_index": JSON(v)]) }
            case 2:
                cfg.text = tr("share.password")
                cfg.secondaryText = pub["has_password"].boolValue ? tr("share.passwordSet") : tr("share.passwordNone")
                c.accessoryType = .disclosureIndicator
            default:
                cfg.text = tr("share.expiry")
                cfg.secondaryText = pub["expires_at"].double.map { TimeText.date($0, withTime: true) } ?? tr("share.never")
                let b = UIButton(type: .system)
                b.setImage(Icon.image("chevron-down", size: 14), for: .normal)
                b.showsMenuAsPrimaryAction = true
                b.menu = Menus.build([.item(tr("share.never"), nil) { [weak self] in self?.publish(["set_expiry": true, "expires_at": .null]) }]
                    + [1, 7, 30, 90].map { d in .item(tr("share.days", ["n": String(d)]), nil) { [weak self] in
                        self?.publish(["set_expiry": true, "expires_at": JSON(Date().timeIntervalSince1970 * 1000 + Double(d) * 86_400_000)])
                    } })
                b.frame = CGRect(x: 0, y: 0, width: 44, height: 44)
                c.accessoryView = b
            }
        case "danger":
            cfg.text = indexPath.row == 0 ? tr("share.rotate") : tr("share.unpublish")
            cfg.textProperties.color = C.danger
        default: break
        }
        c.contentConfiguration = cfg
        return c
    }

    private func switchView(_ on: Bool, _ f: @escaping (Bool) -> Void) -> UISwitch {
        let s = UISwitch()
        s.isOn = on
        s.isEnabled = manage
        s.addAction(UIAction { [weak s] _ in f(s?.isOn ?? false) }, for: .valueChanged)
        return s
    }

    func searchBar(_ searchBar: UISearchBar, textDidChange searchText: String) {
        query = searchText
        tableView.reloadSections(IndexSet(integer: 1), with: .none)
    }

    private func publish(_ p: JSON) {
        guard let s = Session.current else { return }
        run { try await s.put("\(self.base)/public", p) }
    }

    private func removeUser(_ uid: String, me: Bool) {
        guard let s = Session.current else { return }
        Task {
            if me { guard await Dialog.confirm(self, title: tr("share.leave"), message: pageTitle, danger: true) else { return } }
            do {
                let r = try await s.del("\(base)/users/\(uid)")
                if r["left"].boolValue { dismiss(animated: true); await s.loadSide(); Router.home() } else { data = r; tableView.reloadData() }
            } catch { Toast.error(error) }
        }
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        guard let s = Session.current else { return }
        switch sections[indexPath.section] {
        case "candidates":
            let u = candidates[indexPath.row]
            Task {
                guard let i = await Dialog.choose(self, title: u.displayName, options: ShareViewController.roles.map { tr("share.roles." + $0) }) else { return }
                query = ""
                run { try await s.put("\(self.base)/users/\(u.id)", ["role": JSON(ShareViewController.roles[i])]) }
            }
        case "publish" where manage: publish([:])
        case "link":
            UIPasteboard.general.string = s.workspace.url + data["public"]["path"].str
            Toast.show(tr("common.copied"), .success)
        case "options" where indexPath.row == 2 && manage:
            Task {
                guard let pw = await Dialog.prompt(self, title: tr("share.password"), message: tr("share.passwordTip"), placeholder: tr("share.passwordPh"), secure: true) else { return }
                if pw.count < 4 { Toast.show(tr("share.passwordShort"), .error); return }
                publish(["password": JSON(pw)])
            }
        case "danger" where manage:
            Task {
                if indexPath.row == 0 {
                    guard await Dialog.confirm(self, title: tr("share.rotate"), message: tr("share.rotateTip"), danger: true) else { return }
                    run { try await s.post("\(self.base)/public/rotate") }
                } else {
                    guard await Dialog.confirm(self, title: tr("share.unpublish"), message: tr("share.unpublishMsg"), danger: true) else { return }
                    run { try await s.del("\(self.base)/public") }
                }
            }
        default: break
        }
    }
}

// MARK: - 历史版本（网页版 HistoryPanel.vue）

final class HistoryViewController: UIViewController, UITableViewDataSource, UITableViewDelegate {
    private let pageID: String
    private let editable: Bool
    private let onRestored: () -> Void
    private var versions: [JSON] = []
    private var selected = ""
    private let list = UITableView(frame: .zero, style: .plain)
    private let preview = UITextView()

    init(pageID: String, editable: Bool, onRestored: @escaping () -> Void) {
        self.pageID = pageID
        self.editable = editable
        self.onRestored = onRestored
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("history.title")
        view.backgroundColor = C.bg
        navigationItem.leftBarButtonItem = closeButton()
        if editable {
            navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("history.restore"), primaryAction: UIAction { [weak self] _ in self?.restore() })
        }
        list.dataSource = self
        list.delegate = self
        list.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        preview.isEditable = false
        preview.font = Theme.shared.content(15)
        preview.backgroundColor = C.bgSoft
        preview.textContainerInset = UIEdgeInsets(top: 12, left: 12, bottom: 12, right: 12)
        let s = traitCollection.horizontalSizeClass == .regular ? hstack([list, preview], spacing: 0, align: .fill) : vstack([list, preview], spacing: 0)
        view.addSubview(s)
        s.pin(to: view, safe: true)
        if s.axis == .horizontal { list.widthAnchor.constraint(equalToConstant: 260).isActive = true } else { list.heightAnchor.constraint(equalTo: view.heightAnchor, multiplier: 0.35).isActive = true }
        Task { await load() }
    }

    private func load() async {
        guard let s = Session.current else { return }
        do {
            versions = try await s.get("/api/pages/\(pageID)/versions")["versions"].arrayValue
            list.backgroundView = versions.isEmpty ? EmptyStateView(icon: "history", text: tr("history.empty")) : nil
            list.reloadData()
            if let f = versions.first { await pick(f["id"].str) }
        } catch { Toast.error(error) }
    }

    private func pick(_ id: String) async {
        selected = id
        list.reloadData()
        guard let s = Session.current, let r = try? await s.get("/api/pages/\(pageID)/versions/\(id)") else { return }
        let blocks = r["blocks"].arrayValue.map { $0["data"].isObject ? $0["data"] : $0 }
        // 预览：增强 Markdown（核心 md.render），拿不到时用纯文本
        if let md = try? await AppCore.shared.call("md.render", ["blocks": .array(blocks)]) {
            preview.text = md["text"].string ?? md["markdown"].str
        } else {
            preview.text = blocks.map { DocModel.plainText($0) }.joined(separator: "\n\n")
        }
    }

    private func restore() {
        guard let s = Session.current, !selected.isEmpty else { return }
        Task {
            do {
                try await s.post("/api/pages/\(pageID)/versions/\(selected)/restore")
                Toast.show(tr("history.restored"), .success)
                dismiss(animated: true) { self.onRestored() }
            } catch { Toast.error(error) }
        }
    }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { versions.count }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        let v = versions[indexPath.row]
        var cfg = c.defaultContentConfiguration()
        cfg.text = TimeText.date(v["created_at"].double ?? 0, withTime: true)
        let reason = v["reason"].str
        cfg.secondaryText = [L10n.has("history.reasons." + reason) ? tr("history.reasons." + reason) : reason, Session.current?.userName(v["created_by"].str) ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
        c.contentConfiguration = cfg
        c.backgroundColor = v["id"].str == selected ? C.accentSoft : .clear
        return c
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        Task { await pick(versions[indexPath.row]["id"].str) }
    }
}

// MARK: - 回收站（网页版 TrashPanel.vue）

final class TrashViewController: UITableViewController, UISearchResultsUpdating {
    private var items: [PageMeta] = []
    private var q = ""
    private let search = UISearchController(searchResultsController: nil)

    init() { super.init(style: .plain) }
    required init?(coder: NSCoder) { fatalError() }

    private var shown: [PageMeta] { items.filter { q.isEmpty || $0.title.lowercased().contains(q.lowercased()) } }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("trash.title")
        navigationItem.leftBarButtonItem = closeButton()
        tableView.register(PageRowCell.self, forCellReuseIdentifier: "p")
        search.searchResultsUpdater = self
        search.obscuresBackgroundDuringPresentation = false
        search.searchBar.placeholder = tr("trash.searchPlaceholder")
        navigationItem.searchController = search
        Task { await load() }
    }

    func updateSearchResults(for searchController: UISearchController) {
        q = searchController.searchBar.text ?? ""
        tableView.reloadData()
    }

    private func load() async {
        guard let s = Session.current, let sid = s.currentSpace?.space.id else { return }
        do {
            items = try await s.get("/api/spaces/\(sid)/trash")["pages"].arrayValue.map { PageMeta($0) }.sorted { ($0.trashedAt ?? 0) > ($1.trashedAt ?? 0) }
            tableView.backgroundView = items.isEmpty ? EmptyStateView(icon: "trash", text: tr("trash.empty")) : nil
            tableView.reloadData()
        } catch { Toast.error(error) }
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { shown.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "p", for: indexPath) as! PageRowCell
        let p = shown[indexPath.row]
        c.set(icon: p.icon, kind: p.kind, title: p.displayTitle, sub: Session.current?.pathText(p.id), extra: p.trashedAt.map { TimeText.relative($0) })
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        let id = shown[indexPath.row].id
        dismiss(animated: true) { Router.open(id) }
    }

    override func tableView(_ tableView: UITableView, trailingSwipeActionsConfigurationForRowAt indexPath: IndexPath) -> UISwipeActionsConfiguration? {
        let p = shown[indexPath.row]
        guard let s = Session.current else { return nil }
        let restore = UIContextualAction(style: .normal, title: tr("page.restore")) { [weak self] _, _, done in
            Task {
                do { try await s.post("/api/pages/\(p.id)/restore"); await s.loadTree(p.spaceID, force: true); self?.items.removeAll { $0.id == p.id }; self?.tableView.reloadData() } catch { Toast.error(error) }
                done(true)
            }
        }
        restore.backgroundColor = C.accent
        let purge = UIContextualAction(style: .destructive, title: tr("page.deleteForever")) { [weak self] _, _, done in
            guard let self else { done(false); return }
            Task {
                guard await Dialog.confirm(self, title: tr("page.deleteForever"), message: tr("trash.confirmDelete"), ok: tr("page.deleteForever"), danger: true) else { done(false); return }
                do { try await s.del("/api/trash/\(p.id)"); self.items.removeAll { $0.id == p.id }; self.tableView.reloadData() } catch { Toast.error(error) }
                done(true)
            }
        }
        return UISwipeActionsConfiguration(actions: [purge, restore])
    }
}

// MARK: - 导出（网页版 ExportDialog.vue）与导入（网页版 ImportDialog.vue）

/// 导出：Markdown / HTML，可含子页面；核心把文件存到本机临时目录，再用系统分享面板保存（§14.4 导出保存到本机）。
final class ExportViewController: UITableViewController {
    private let pageID: String
    private let pageTitle: String
    private let hasChildren: Bool
    private var format = "md"
    private var children = true

    init(pageID: String, title: String, hasChildren: Bool) {
        self.pageID = pageID
        pageTitle = title
        self.hasChildren = hasChildren
        super.init(style: .insetGrouped)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("io.exportTitle")
        navigationItem.leftBarButtonItem = closeButton()
        navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("io.download"), primaryAction: UIAction { [weak self] _ in self?.export() })
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
    }

    override func numberOfSections(in tableView: UITableView) -> Int { 2 }
    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { section == 0 ? 2 : (hasChildren ? 1 : 0) }
    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? { section == 0 ? tr("io.format") : nil }
    override func tableView(_ tableView: UITableView, titleForFooterInSection section: Int) -> String? { section == 1 ? tr("io.exportTip") : nil }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        var cfg = c.defaultContentConfiguration()
        if indexPath.section == 0 {
            cfg.text = indexPath.row == 0 ? "Markdown" : "HTML"
            c.accessoryType = (indexPath.row == 0) == (format == "md") ? .checkmark : .none
        } else {
            cfg.text = tr("io.includeChildren")
            let sw = UISwitch()
            sw.isOn = children
            sw.addAction(UIAction { [weak self, weak sw] _ in self?.children = sw?.isOn ?? true }, for: .valueChanged)
            c.accessoryView = sw
        }
        c.contentConfiguration = cfg
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        if indexPath.section == 0 { format = indexPath.row == 0 ? "md" : "html"; tableView.reloadData() }
    }

    private func export() {
        guard let s = Session.current else { return }
        let base = pageTitle.isEmpty ? tr("common.untitled") : pageTitle.replacingOccurrences(of: "/", with: "／")
        Task {
            do {
                let dir = AppCore.tempDir.appendingPathComponent("export-" + UUID().uuidString, isDirectory: true)
                try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                let r = try await AppCore.shared.call("api.save", ["ws": JSON(s.wsID), "path": JSON("/api/pages/\(pageID)/export"),
                                                                   "query": ["format": JSON(format), "children": JSON(children && hasChildren ? "1" : "0")],
                                                                   "to": JSON(dir.path), "name": JSON(base)], timeout: 300)
                let url = URL(fileURLWithPath: r["path"].str)
                let share = UIActivityViewController(activityItems: [url], applicationActivities: nil)
                share.popoverPresentationController?.barButtonItem = navigationItem.rightBarButtonItem
                present(share, animated: true)
            } catch { Toast.error(error) }
        }
    }
}

/// 导入：选文件（Notion 导出包、Obsidian 库 zip、Markdown、CSV），本地路径交给核心 import.start（§4.2），进度走 ws.task 事件。
final class ImportViewController: UITableViewController {
    private var kind = "notion_zip"
    private let kinds = ["notion_zip", "obsidian", "markdown", "csv"]
    private var status = ""

    init() { super.init(style: .insetGrouped) }
    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("io.importTitle")
        navigationItem.leftBarButtonItem = closeButton()
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        AppCore.shared.on("ws.task", owner: self) { [weak self] p in
            guard let self else { return }
            let pr = p["progress"]
            self.status = tr("io.phase." + (pr["phase"].string ?? p["status"].str)) + (pr["total"].intValue > 0 ? " \(pr["done"].intValue)/\(pr["total"].intValue)" : "")
            if p["status"].str == "done" {
                let rep = p["report"]
                self.status = tr("io.doneToast") + " · " + tr("io.counts.pages", ["n": String(rep["pages"].intValue)])
                if rep["warnings"].arrayValue.count > 0 { self.status += " · " + tr("io.warnings", ["n": String(rep["warnings"].arrayValue.count)]) }
                Task { await Session.current?.refreshAll() }
            } else if p["status"].str == "failed" {
                self.status = tr("io.failedToast") + "：" + p["report"]["error"].str
            }
            self.tableView.reloadData()
        }
    }

    override func numberOfSections(in tableView: UITableView) -> Int { 3 }
    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { section == 0 ? kinds.count : 1 }
    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? { section == 0 ? tr("io.source") : nil }
    override func tableView(_ tableView: UITableView, titleForFooterInSection section: Int) -> String? { section == 0 ? tr("io.tips." + kind) : nil }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        var cfg = c.defaultContentConfiguration()
        switch indexPath.section {
        case 0:
            cfg.text = tr("io.sources." + kinds[indexPath.row])
            c.accessoryType = kinds[indexPath.row] == kind ? .checkmark : .none
        case 1:
            cfg.text = tr("io.start")
            cfg.textProperties.color = C.accent
            cfg.image = Icon.image("upload", size: 18)
        default:
            cfg.text = status.isEmpty ? tr("io.background") : status
            cfg.textProperties.color = C.text2
            cfg.textProperties.numberOfLines = 0
        }
        c.contentConfiguration = cfg
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        if indexPath.section == 0 { kind = kinds[indexPath.row]; tableView.reloadData(); return }
        guard indexPath.section == 1 else { return }
        let types: [UTType] = kind == "csv" ? [.commaSeparatedText] : kind == "markdown" ? [UTType(filenameExtension: "md") ?? .plainText, .zip, .plainText] : [.zip]
        let p = UIDocumentPickerViewController(forOpeningContentTypes: types, asCopy: true)
        let d = DocPickerDelegate { [weak self] urls in
            guard let self, let u = urls.first, let s = Session.current else { return }
            Task {
                do {
                    var params: JSON = ["ws": JSON(s.wsID), "kind": JSON(self.kind), "source_path": JSON(u.path)]
                    if let sid = s.currentSpace?.space.id { params["space_id"] = JSON(sid) }
                    if let cur = Router.shell?.currentPageID { params["parent_id"] = JSON(cur) }
                    _ = try await AppCore.shared.call("import.start", params, timeout: 120)
                    self.status = tr("io.phase.queued")
                    self.tableView.reloadData()
                } catch { Toast.error(error) }
            }
        }
        p.delegate = d
        objc_setAssociatedObject(p, &DocPickerDelegate.key, d, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        present(p, animated: true)
    }
}
