import LemonNoteShared
import UIKit

/// 设置中心（网页版 SettingsDialog.vue + 客户端专属，§14.2）：我的账号 / 外观 / 编辑器 / 安全 / 访问令牌 / 智能体指令 / 空间 /
/// 工作区与同步 / 关于与诊断；管理员另有 用户 / 系统设置 / 智能体与模型 / 备份 / 审计日志 / 运行状态。
final class SettingsViewController: FormViewController {
    private let initial: String?

    init(section: String?) {
        initial = section
        super.init()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("settings.title")
        navigationItem.leftBarButtonItem = closeButton()
        Session.current?.meChanged.observe(self) { [weak self] in Task { await self?.reload() } }
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        if let s = initial, let vc = SettingsViewController.page(s) {
            navigationController?.pushViewController(vc, animated: false)
        }
    }

    static func page(_ key: String) -> UIViewController? {
        switch key {
        case "account": return AccountSettings()
        case "appearance": return AppearanceSettings()
        case "editor": return EditorSettings()
        case "security": return SecuritySettings()
        case "tokens": return TokenSettings()
        case "agent": return AgentInstructionSettings()
        case "spaces": return SpaceSettings()
        case "sync", "workspace": return WorkspaceSettings()
        case "about": return AboutSettings()
        case "users": return AdminUsers()
        case "system": return AdminSystem()
        case "ai": return AdminAI()
        case "backup": return AdminBackup()
        case "audit": return AdminAudit()
        case "status": return AdminStatus()
        default: return nil
        }
    }

    override func reload() async {
        let me = Session.current?.me
        var secs = [FormSection(me?.displayName ?? "", [
            .nav(tr("settings.account"), icon: "user") { AccountSettings() },
            .nav(tr("settings.appearance"), icon: "palette") { AppearanceSettings() },
            .nav(tr("ios.settings.editor"), icon: "text") { EditorSettings() },
            .nav(tr("settings.security"), icon: "shield") { SecuritySettings() },
            .nav(tr("settings.tokens"), icon: "key") { TokenSettings() },
            .nav(tr("settings.agentInstructions"), icon: "assistant") { AgentInstructionSettings() },
            .nav(tr("settings.spaces"), icon: "users") { SpaceSettings() },
        ]), FormSection(tr("ios.settings.client"), [
            .nav(tr("ios.settings.workspace"), detail: Session.current?.workspace.displayName, icon: "cloud") { WorkspaceSettings() },
            .nav(tr("ios.settings.about"), detail: AppInfo.version, icon: "info") { AboutSettings() },
        ])]
        if me?.isAdmin == true {
            secs.append(FormSection(tr("settings.admin"), [
                .nav(tr("settings.users"), icon: "users") { AdminUsers() },
                .nav(tr("settings.system"), icon: "settings") { AdminSystem() },
                .nav(tr("settings.ai"), icon: "sparkle") { AdminAI() },
                .nav(tr("settings.backup"), icon: "cloud-up") { AdminBackup() },
                .nav(tr("settings.audit"), icon: "history") { AdminAudit() },
                .nav(tr("settings.status"), icon: "server") { AdminStatus() },
            ]))
        }
        sections = secs
    }
}

// MARK: - 我的账号

final class AccountSettings: FormViewController {
    private var name = "", email = "", lang = "zh-CN"
    private var oldPw = "", newPw = "", newPw2 = ""

    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.account") }

    override func reload() async {
        let me = session()?.me
        name = me?.displayName ?? ""
        email = me?.email ?? ""
        lang = me?.locale.isEmpty == false ? me!.locale : AppCore.preferredLang
        build()
    }

    private func build() {
        sections = [
            FormSection(tr("settings.profile"), [
                .text(tr("setup.displayName"), name) { [weak self] in self?.name = $0 },
                .text("Email", email, keyboard: .emailAddress) { [weak self] in self?.email = $0 },
                .choice(tr("settings.language"), lang == "en" ? "English" : "简体中文", items: [
                    .item("简体中文", nil, checked: lang != "en") { [weak self] in self?.lang = "zh-CN"; self?.build() },
                    .item("English", nil, checked: lang == "en") { [weak self] in self?.lang = "en"; self?.build() },
                ]),
                .button(tr("common.save"), icon: "check") { [weak self] in self?.save() },
            ]),
            FormSection(tr("settings.changePassword"), [
                .text(tr("settings.oldPassword"), "", secure: true) { [weak self] in self?.oldPw = $0 },
                .text(tr("settings.newPassword"), "", secure: true) { [weak self] in self?.newPw = $0 },
                .text(tr("setup.password2"), "", secure: true) { [weak self] in self?.newPw2 = $0 },
                .button(tr("settings.changePassword"), icon: "key") { [weak self] in self?.changePw() },
            ]),
            FormSection([.button(tr("ios.logout"), icon: "logout", style: "danger") { [weak self] in self?.logout() }]),
        ]
    }

    private func save() {
        guard let s = session() else { return }
        Task {
            do {
                let r = try await s.patch("/api/me", ["display_name": JSON(name), "email": JSON(email), "locale": JSON(lang)])
                s.setMe(UserInfo(r["user"]))
                if lang != AppCore.preferredLang {
                    UserDefaults.standard.set(lang, forKey: "ln.lang")
                    _ = try? await AppCore.shared.call("core.settings.set", ["lang": JSON(lang)])
                    await AppCore.shared.loadResources(lang: lang)
                    Toast.show(tr("ios.lang.restart"))
                }
                Toast.show(tr("common.saved"), .success)
            } catch { Toast.error(error) }
        }
    }

    private func changePw() {
        guard newPw == newPw2 else { Toast.show(tr("setup.mismatch"), .error); return }
        guard let s = session() else { return }
        Task {
            do {
                try await s.post("/api/me/password", ["old_password": JSON(oldPw), "new_password": JSON(newPw)])
                Toast.show(tr("common.saved"), .success)
            } catch { Toast.error(error) }
        }
    }

    private func logout() {
        guard let s = session() else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("ios.logout"), message: tr("ios.logout.tip"), danger: true) else { return }
            _ = try? await AppCore.shared.call("server.logout", ["ws": JSON(s.wsID)])
            dismiss(animated: true)
            s.emit("auth_required", [:])
        }
    }
}

// MARK: - 外观

final class AppearanceSettings: FormViewController {
    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.appearance") }

    override func reload() async { build() }

    private func build() {
        let th = Theme.shared
        let modes = [("system", "settings.themeSystem"), ("light", "settings.themeLight"), ("dark", "settings.themeDark")]
        let fonts = [("default", "page.fontDefault"), ("serif", "page.fontSerif"), ("mono", "page.fontMono")]
        let dens = [("compact", "settings.densityCompact"), ("default", "settings.densityDefault"), ("comfortable", "settings.densityComfortable")]
        sections = [FormSection([
            .choice(tr("settings.theme"), tr(modes.first { $0.0 == th.mode }?.1 ?? "settings.themeSystem"), items: modes.map { m in
                .item(tr(m.1), nil, checked: th.mode == m.0) { [weak self] in th.mode = m.0; self?.savePrefs(); self?.build() }
            }),
            .choice(tr("settings.accent"), tr("ios.accent." + th.accent), items: Palette.accentNames.map { a in
                .item(tr("ios.accent." + a), nil, checked: th.accent == a) { [weak self] in th.setAccent(a); self?.savePrefs(); self?.build() }
            }),
            .choice(tr("settings.font"), tr(fonts.first { $0.0 == th.contentFont }?.1 ?? "page.fontDefault"), items: fonts.map { f in
                .item(tr(f.1), nil, checked: th.contentFont == f.0) { [weak self] in th.contentFont = f.0; self?.savePrefs(); self?.build() }
            }),
            .choice(tr("settings.density"), tr(dens.first { $0.0 == th.density }?.1 ?? "settings.densityDefault"), items: dens.map { d in
                .item(tr(d.1), nil, checked: th.density == d.0) { [weak self] in th.density = d.0; self?.savePrefs(); self?.build() }
            }),
            .toggle(tr("ios.settings.reduce_motion"), UserDefaults.standard.bool(forKey: "ln.reduceMotion")) { UserDefaults.standard.set($0, forKey: "ln.reduceMotion") },
        ])]
    }

    /// 外观同步到服务器的个人偏好（同网页版 savePrefs({appearance})），其他设备的网页版也跟着变。
    private func savePrefs() {
        guard let s = session(), let me = s.me else { return }
        let th = Theme.shared
        var prefs = me.prefs.isObject ? me.prefs : [:]
        prefs["appearance"] = ["theme": JSON(th.mode), "accent": JSON(th.accent), "font": JSON(th.contentFont), "density": JSON(th.density)]
        Task { if let r = try? await s.put("/api/me/prefs", prefs) { s.setMe(UserInfo(r["user"])) } }
    }
}

// MARK: - 编辑器（客户端设置 §14.7）

final class EditorSettings: FormViewController {
    override func viewDidLoad() { super.viewDidLoad(); title = tr("ios.settings.editor") }

    override func reload() async {
        let d = UserDefaults.standard
        sections = [FormSection(footer: tr("ios.settings.editor_tip"), [
            .toggle(tr("ios.settings.spellcheck"), !d.bool(forKey: "ln.noSpellcheck")) { d.set(!$0, forKey: "ln.noSpellcheck") },
            .toggle(tr("ios.settings.autopair"), !d.bool(forKey: "ln.noAutopair")) { v in
                d.set(!v, forKey: "ln.noAutopair")
                AppCore.shared.rpc?.fire("core.settings.set", ["editor": ["auto_pair": JSON(v)]])
            },
            .toggle(tr("ios.settings.smart_list"), !d.bool(forKey: "ln.noSmartList")) { v in
                d.set(!v, forKey: "ln.noSmartList")
                AppCore.shared.rpc?.fire("core.settings.set", ["editor": ["smart_list": JSON(v)]])
            },
            .toggle(tr("ios.settings.full_width"), d.bool(forKey: "ln.defaultFullWidth")) { d.set($0, forKey: "ln.defaultFullWidth") },
        ])]
    }
}

// MARK: - 安全（两步验证、恢复码、登录设备）

final class SecuritySettings: FormViewController {
    private var sessions: [JSON] = []

    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.security") }

    override func reload() async {
        guard let s = session() else { return }
        sessions = (try? await s.get("/api/me/sessions"))?["sessions"].arrayValue ?? []
        let on = s.me?.totpEnabled ?? false
        var mfa: [FormRow] = [.info(tr("settings.twoFactor"), on ? tr("settings.twoFactorOn") : tr("settings.twoFactorOff"), icon: "shield")]
        if on {
            mfa.append(.button(tr("settings.regenerate") + " · " + tr("settings.recoveryCodes"), icon: "key") { [weak self] in self?.regen() })
            mfa.append(.button(tr("settings.disable"), icon: "close", style: "danger") { [weak self] in self?.disable() })
        } else {
            mfa.append(.button(tr("settings.enable"), icon: "shield") { [weak self] in self?.enable() })
        }
        var devs: [FormRow] = sessions.map { x in
            let client = x["client"]
            let name = client.isObject ? "Lemon Note · " + client["name"].str : (x["user_agent"].str.isEmpty ? tr("common.unknown") : String(x["user_agent"].str.prefix(40)))
            let detail = (x["current"].boolValue ? tr("settings.current") + " · " : "") + TimeText.relative(x["last_seen_at"].double ?? x["created_at"].double ?? 0)
            return .button(name + "\n" + detail, icon: client.isObject ? "monitor" : "globe", style: "default") { [weak self] in self?.revoke(x) }
        }
        devs.append(.button(tr("settings.revokeOthers"), icon: "logout", style: "danger") { [weak self] in
            guard let self, let s = self.session() else { return }
            Task { _ = try? await s.post("/api/me/sessions/revoke-others"); await self.reload() }
        })
        // 客户端设备令牌（§15.1：GET /api/me/devices、DELETE /api/me/devices/{id}）
        let devices = (try? await s.get("/api/me/devices"))?["devices"].arrayValue ?? []
        let devRows: [FormRow] = devices.isEmpty ? [.note(tr("common.none"))] : devices.map { d in
            let name = d["name"].string ?? d["device_name"].str
            let detail = d["last_used_at"].double.map { TimeText.relative($0) } ?? tr("settings.neverUsed")
            return .button(name + "\n" + detail, icon: "monitor", style: "default") { [weak self] in self?.revokeDevice(d) }
        }
        sections = [FormSection(tr("settings.twoFactor"), footer: tr("settings.twoFactorTip"), mfa), FormSection(tr("settings.sessions"), devs),
                    FormSection(tr("ios.settings.devices"), devRows)]
    }

    private func revokeDevice(_ d: JSON) {
        guard let s = session() else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("settings.revoke"), message: d["name"].str, danger: true) else { return }
            _ = try? await s.del("/api/me/devices/\(d["id"].str)")
            await reload()
        }
    }

    private func revoke(_ x: JSON) {
        guard !x["current"].boolValue, let s = session() else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("settings.revoke"), danger: true) else { return }
            _ = try? await s.del("/api/me/sessions/\(x["id"].str)")
            await reload()
        }
    }

    private func enable() {
        guard let s = session() else { return }
        Task {
            guard let pw = await Dialog.prompt(self, title: tr("settings.twoFactor"), message: tr("login.password"), secure: true) else { return }
            do {
                let r = try await s.post("/api/me/totp/setup", ["password": JSON(pw)])
                let qr = try? await AppCore.shared.call("qr.encode", ["text": r["url"]])
                let vc = TOTPSetupViewController(secret: r["secret"].str, qr: qr ?? .null) { [weak self] codes in
                    self?.showCodes(codes)
                    Task { await s.loadMe(); await self?.reload() }
                }
                navigationController?.pushViewController(vc, animated: true)
            } catch { Toast.error(error) }
        }
    }

    private func disable() {
        guard let s = session() else { return }
        Task {
            guard let pw = await Dialog.prompt(self, title: tr("settings.disable"), message: tr("login.password"), secure: true),
                  let code = await Dialog.prompt(self, title: tr("settings.enterCode"), keyboard: .numberPad) else { return }
            do { try await s.post("/api/me/totp/disable", ["password": JSON(pw), "code": JSON(code)]); await s.loadMe(); await reload() } catch { Toast.error(error) }
        }
    }

    private func regen() {
        guard let s = session() else { return }
        Task {
            guard let pw = await Dialog.prompt(self, title: tr("settings.recoveryCodes"), message: tr("login.password"), secure: true) else { return }
            do { showCodes(try await s.post("/api/me/recovery-codes", ["password": JSON(pw)])["recovery_codes"].stringArray) } catch { Toast.error(error) }
        }
    }

    private func showCodes(_ codes: [String]) {
        let a = UIAlertController(title: tr("settings.recoveryCodes"), message: tr("settings.recoveryTip") + "\n\n" + codes.joined(separator: "\n"), preferredStyle: .alert)
        a.addAction(UIAlertAction(title: tr("common.copy"), style: .default) { _ in UIPasteboard.general.string = codes.joined(separator: "\n") })
        a.addAction(UIAlertAction(title: tr("common.done"), style: .cancel))
        present(a, animated: true)
    }
}

final class TOTPSetupViewController: FormViewController {
    private let secret: String
    private let qr: JSON
    private let done: ([String]) -> Void
    private var code = ""

    init(secret: String, qr: JSON, done: @escaping ([String]) -> Void) {
        self.secret = secret
        self.qr = qr
        self.done = done
        super.init()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func reload() async {
        title = tr("settings.twoFactor")
        let qr = self.qr
        sections = [FormSection(footer: tr("settings.scanQr"), [
            .custom {
                let v = QRView()
                v.set(qr)
                v.heightAnchor.constraint(equalToConstant: 200).isActive = true
                v.widthAnchor.constraint(equalToConstant: 200).isActive = true
                return vstack([v], align: .center)
            },
            .info(tr("ios.totp.secret"), secret),
            .text(tr("settings.enterCode"), "", keyboard: .numberPad) { [weak self] in self?.code = $0 },
            .button(tr("settings.enable"), icon: "check") { [weak self] in self?.confirm() },
        ])]
    }

    private func confirm() {
        guard let s = session() else { return }
        Task {
            do {
                let r = try await s.post("/api/me/totp/enable", ["code": JSON(code)])
                navigationController?.popViewController(animated: true)
                done(r["recovery_codes"].stringArray)
            } catch { Toast.error(error) }
        }
    }
}

// MARK: - 访问令牌与已授权应用

final class TokenSettings: FormViewController {
    private var tokens: [JSON] = []
    private var grants: [JSON] = []

    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.tokens") }

    override func reload() async {
        guard let s = session() else { return }
        tokens = ((try? await s.get("/api/me/tokens"))?["tokens"].arrayValue ?? []).filter { $0["kind"].str != "device" }
        grants = (try? await s.get("/api/me/oauth-grants"))?["grants"].arrayValue ?? []
        sections = [
            FormSection(tr("settings.tokens"), footer: tr("settings.mcpTip"), tokens.map { t in
                let kind = t["kind"].str == "device" ? tr("ios.token.device") + " · " : ""
                return .button(t["name"].str + "\n" + kind + (t["write"].boolValue ? tr("settings.readWrite") : tr("settings.readOnly")) + " · "
                               + (t["last_used_at"].double.map { TimeText.relative($0) } ?? tr("settings.neverUsed")), icon: "key", style: "default") { [weak self] in self?.revokeToken(t) }
            } + [.button(tr("settings.newToken"), icon: "plus") { [weak self] in self?.newToken() }]),
            FormSection(tr("oauth.grants"), footer: tr("oauth.grantsTip"), grants.isEmpty ? [.note(tr("oauth.noGrants"))] : grants.map { g in
                .button(g["name"].str, icon: "plug", style: "default") { [weak self] in self?.revokeGrant(g) }
            }),
        ]
    }

    private func newToken() {
        guard let s = session() else { return }
        Task {
            guard let name = await Dialog.prompt(self, title: tr("settings.newToken"), placeholder: tr("settings.tokenName")), !name.isEmpty else { return }
            let write = await Dialog.confirm(self, title: tr("settings.tokenWrite"), ok: tr("common.yes"))
            do {
                let r = try await s.post("/api/me/tokens", ["name": JSON(name), "write": JSON(write), "spaces": []])
                let tok = r["token"].str
                let cmd = "claude mcp add --transport http lemon-note \(s.workspace.url)/mcp --header \"Authorization: Bearer \(tok)\""
                let a = UIAlertController(title: tr("settings.tokenCreated"), message: tok, preferredStyle: .alert)
                a.addAction(UIAlertAction(title: tr("common.copy"), style: .default) { _ in UIPasteboard.general.string = tok })
                a.addAction(UIAlertAction(title: "Claude Code", style: .default) { _ in UIPasteboard.general.string = cmd })
                a.addAction(UIAlertAction(title: tr("common.done"), style: .cancel))
                present(a, animated: true)
                await reload()
            } catch { Toast.error(error) }
        }
    }

    private func revokeToken(_ t: JSON) {
        guard let s = session() else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("settings.revoke"), message: t["name"].str, danger: true) else { return }
            _ = try? await s.del("/api/me/tokens/\(t["id"].str)")
            await reload()
        }
    }

    private func revokeGrant(_ g: JSON) {
        guard let s = session() else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("oauth.revoke"), message: g["name"].str, danger: true) else { return }
            let id = g["client_id"].str.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? g["client_id"].str
            _ = try? await s.del("/api/me/oauth-grants/\(id)")
            await reload()
        }
    }
}

// MARK: - 智能体指令

final class AgentInstructionSettings: FormViewController {
    private var text = ""

    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.agentInstructions") }

    override func reload() async {
        text = (try? await session()?.get("/api/agent/instructions"))?["instructions"].str ?? ""
        sections = [FormSection(footer: tr("settings.agentInstructionsTip"), [
            .textArea(tr("settings.agentInstructions"), text, placeholder: tr("settings.agentInstructionsPh")) { [weak self] in self?.text = $0 },
            .button(tr("common.save"), icon: "check") { [weak self] in
                guard let self, let s = self.session() else { return }
                Task { do { try await s.put("/api/agent/instructions", ["instructions": JSON(self.text)]); Toast.show(tr("common.saved"), .success) } catch { Toast.error(error) } }
            },
        ])]
    }
}

// MARK: - 空间（成员与角色、空间指令）

final class SpaceSettings: FormViewController {
    private var sel = ""
    private var members: [JSON] = []
    private var name = "", instr = ""

    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.spaces") }

    override func reload() async {
        guard let s = session() else { return }
        if sel.isEmpty { sel = s.currentSpaceID }
        guard let e = s.spaces.first(where: { $0.space.id == sel }) else { return }
        name = e.space.name
        instr = e.settings["agent_instructions"].str
        members = (try? await s.get("/api/spaces/\(sel)/members"))?["members"].arrayValue ?? []
        let manage = ["owner", "admin"].contains(e.role)
        let roles = ["viewer", "commenter", "editor", "admin"]
        var mem: [FormRow] = members.map { m in
            let uid = m["user_id"].string ?? m["user"]["id"].str
            let role = m["role"].str
            return .choice(s.userName(uid), tr("roles." + role), items: manage && role != "owner" ? roles.map { r in
                .item(tr("roles." + r), nil, checked: r == role) { [weak self] in self?.setRole(uid, r) }
            } + [.group([.item(tr("common.remove"), "trash", danger: true) { [weak self] in self?.removeMember(uid) }])] : [])
        }
        if manage {
            mem.append(.button(tr("ios.space.add_member"), icon: "plus") { [weak self] in self?.addMember() })
        }
        sections = [
            FormSection([.choice(tr("nav.spaces"), e.space.name, items: s.spaces.map { x in
                .item(x.space.name, x.space.kind == "personal" ? "user" : "users", checked: x.space.id == sel) { [weak self] in self?.sel = x.space.id; Task { await self?.reload() } }
            })]),
            FormSection(footer: e.space.kind == "personal" ? nil : nil, manage ? [
                .text(tr("common.name"), name) { [weak self] in self?.name = $0 },
                .textArea(tr("settings.spaceInstructions"), instr, placeholder: tr("settings.spaceInstructionsPh")) { [weak self] in self?.instr = $0 },
                .button(tr("common.save"), icon: "check") { [weak self] in self?.save(e) },
            ] : [.info(tr("common.name"), name)]),
            FormSection(tr("settings.members"), e.space.kind == "personal" ? [.note(tr("share.onlyYou"))] : mem),
            FormSection(e.role == "owner" && e.space.kind != "personal" ? [.button(tr("settings.deleteSpace"), icon: "trash", style: "danger") { [weak self] in self?.deleteSpace(e) }]
                        : e.space.kind != "personal" ? [.button(tr("settings.leave"), icon: "logout", style: "danger") { [weak self] in
                            guard let self, let me = s.me else { return }
                            self.removeMember(me.id)
                        }] : []),
        ]
    }

    private func save(_ e: SpaceEntry) {
        guard let s = session() else { return }
        var st = e.settings.isObject ? e.settings : [:]
        st["agent_instructions"] = JSON(instr)
        Task {
            do { try await s.patch("/api/spaces/\(sel)", ["name": JSON(name), "settings": st]); await s.loadSpaces(); Toast.show(tr("common.saved"), .success) } catch { Toast.error(error) }
        }
    }

    private func setRole(_ uid: String, _ role: String) {
        guard let s = session() else { return }
        Task { do { try await s.put("/api/spaces/\(sel)/members/\(uid)", ["role": JSON(role)]); await reload() } catch { Toast.error(error) } }
    }

    private func removeMember(_ uid: String) {
        guard let s = session() else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("common.remove"), message: s.userName(uid), danger: true) else { return }
            do { try await s.del("/api/spaces/\(sel)/members/\(uid)"); await s.loadSpaces(); await reload() } catch { Toast.error(error) }
        }
    }

    private func addMember() {
        guard let s = session() else { return }
        let taken = Set(members.map { $0["user_id"].string ?? $0["user"]["id"].str })
        let cand = s.userList.filter { !taken.contains($0.id) }
        Task {
            guard let i = await Dialog.choose(self, title: tr("settings.pickUser"), options: cand.map { $0.displayName + " @" + $0.username }) else { return }
            setRole(cand[i].id, "editor")
        }
    }

    private func deleteSpace(_ e: SpaceEntry) {
        guard let s = session() else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("settings.deleteSpace"), message: e.space.name, danger: true) else { return }
            do { try await s.del("/api/spaces/\(sel)"); await s.loadSpaces(); sel = s.spaces.first?.space.id ?? ""; await reload() } catch { Toast.error(error) }
        }
    }
}

// MARK: - 工作区与同步（客户端专属，§8.3）

final class WorkspaceSettings: FormViewController {
    private var st = SyncStatus.unknown
    private var issues = 0
    private var workspaces: [Workspace] = []

    override func viewDidLoad() { super.viewDidLoad(); title = tr("ios.settings.workspace") }

    private func serverStateText(_ st: ServerState) -> String {
        let key = "ios.server.state." + st.state
        let t = L10n.has(key) ? tr(key) : st.state
        return st.error.isEmpty || st.state == "connected" ? t : t + " · " + st.error
    }

    override func reload() async {
        guard let s = session() else { return }
        st = SyncStatus((try? await AppCore.shared.call("sync.status", ["ws": JSON(s.wsID)])) ?? .null)
        issues = (try? await AppCore.shared.call("sync.issues", ["ws": JSON(s.wsID)]))?["issues"].arrayValue.count ?? 0
        workspaces = (try? await AppCore.shared.call("ws.list"))?["workspaces"].arrayValue.map { Workspace($0) }.filter { $0.kind == "server" } ?? []
        let w = s.workspace
        let modeName = w.cacheMode == "full" ? tr("ios.cache.full") : tr("ios.cache.ondemand")
        sections = [
            FormSection(w.displayName, [
                .info(tr("ios.server.url"), w.url, icon: "server"),
                .info(tr("ios.workspace.account"), s.me.map { $0.displayName + " @" + $0.username } ?? "", icon: "user"),
                .info(tr("ios.server.state"), serverStateText(s.server), icon: "cloud"),
                .choice(tr("ios.cache.title"), modeName, items: [
                    .item(tr("ios.cache.full"), "cloud", checked: w.cacheMode == "full") { [weak self] in self?.setMode("full") },
                    .item(tr("ios.cache.ondemand"), "cloud-up", checked: w.cacheMode == "ondemand") { [weak self] in self?.setMode("ondemand") },
                ]),
                .button(tr("ios.workspace.rename"), icon: "edit") { [weak self] in self?.rename() },
            ]),
            FormSection(tr("ios.sync.title"), [
                .info(tr("ios.sync.state"), tr("ios.sync.state." + st.state)),
                .info(tr("ios.sync.pending_label"), "\(st.pending)"),
                .info(tr("ios.sync.last"), st.lastSyncAt.map { TimeText.relative($0) } ?? "—"),
                .nav(tr("ios.sync.issues"), detail: "\(issues)", icon: "warning") { SyncStatusViewController() },
                .button(tr("ios.sync.now"), icon: "refresh") { [weak self] in
                    Task { _ = try? await AppCore.shared.call("sync.now", ["ws": JSON(s.wsID)]); await self?.reload() }
                },
            ]),
            FormSection(tr("ios.workspace.all"), workspaces.map { x in
                .button(x.displayName + (x.id == s.wsID ? "  ·  " + tr("settings.current") : ""), icon: "server", style: "default") { [weak self] in
                    guard x.id != s.wsID else { return }
                    self?.dismiss(animated: true) { Task { await (UIApplication.shared.connectedScenes.compactMap { ($0 as? UIWindowScene)?.keyWindow }.first?.rootViewController as? RootViewController)?.activate(x) } }
                }
            } + [.button(tr("ios.server.add"), icon: "plus") { [weak self] in self?.present(UINavigationController(rootViewController: AddServerViewController()), animated: true) }]),
            FormSection([.button(tr("ios.workspace.remove"), icon: "trash", style: "danger") { [weak self] in self?.remove(force: false) }]),
        ]
    }

    private func setMode(_ m: String) {
        guard let s = session() else { return }
        Task {
            do { _ = try await AppCore.shared.call("ws.update", ["ws": JSON(s.wsID), "cache_mode": JSON(m)]); Toast.show(tr("ios.cache.migrating")); await reload() } catch { Toast.error(error) }
        }
    }

    private func rename() {
        guard let s = session() else { return }
        Task {
            guard let n = await Dialog.prompt(self, title: tr("ios.workspace.rename"), text: s.workspace.name) else { return }
            _ = try? await AppCore.shared.call("ws.update", ["ws": JSON(s.wsID), "name": JSON(n)])
            await reload()
        }
    }

    /// 移除工作区：有未上传的改动时先提示（§4.2 pending_changes），确认后才强制移除。
    private func remove(force: Bool) {
        guard let s = session() else { return }
        Task {
            if !force { guard await Dialog.confirm(self, title: tr("ios.workspace.remove"), message: tr("ios.workspace.remove_tip"), danger: true) else { return } }
            do {
                _ = try await AppCore.shared.call("ws.remove", ["ws": JSON(s.wsID), "force": JSON(force)])
                dismiss(animated: true)
                await AppCore.shared.restart()
            } catch let e as CoreError where e.code == "pending_changes" {
                if await Dialog.confirm(self, title: tr("ios.workspace.remove"), message: tr("ios.workspace.pending", ["n": String(e.extra["count"].intValue)]), ok: tr("ios.workspace.remove_anyway"), danger: true) {
                    remove(force: true)
                }
            } catch { Toast.error(error) }
        }
    }
}

// MARK: - 关于与诊断（§14.8 资源计数、核心日志）

final class AboutSettings: FormViewController {
    override func viewDidLoad() { super.viewDidLoad(); title = tr("ios.settings.about") }

    override func reload() async {
        let h = AppCore.shared.hello
        let counts = ResourceCounter.snapshot().map { FormRow.info($0.0, "\($0.1)") }
        let mem = Self.memoryMB()
        sections = [
            FormSection([
                .info(tr("ios.about.app"), AppInfo.version + " (\(AppInfo.build))", icon: "logo"),
                .info(tr("ios.about.core"), h["version"].str, icon: "terminal"),
                .info(tr("ios.about.data"), AppCore.dataDir.path),
            ]),
            FormSection(tr("ios.about.diagnostics"), footer: tr("ios.about.diagnostics_tip"), [
                .info(tr("ios.about.memory"), String(format: "%.1f MB", mem)),
                .info(tr("ios.about.bitmaps"), "\(ImageLoader.shared.count) · " + TimeText.size(Double(ImageLoader.shared.bytes))),
                .info(tr("ios.about.scenes"), "\(SceneCache.shared.count)"),
                .info(tr("ios.about.editors"), "\(PageSessionRegistry.count)"),
                .info(tr("ios.about.handlers"), "\(AppCore.shared.rpc?.handlerCount ?? 0)"),
            ] + counts + [
                .button(tr("ios.about.trim"), icon: "refresh") { [weak self] in MemoryPressure.handle(); Task { await self?.reload() } },
                .nav(tr("ios.about.logs"), icon: "history") { CoreLogsViewController() },
            ]),
        ]
    }

    static func memoryMB() -> Double {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<natural_t>.size)
        let r = withUnsafeMutablePointer(to: &info) { $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) { task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count) } }
        return r == KERN_SUCCESS ? Double(info.phys_footprint) / 1_048_576 : 0
    }
}

final class CoreLogsViewController: UIViewController {
    private let text = UITextView()

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("ios.about.logs")
        text.isEditable = false
        text.font = Theme.shared.mono(11)
        view.addSubview(text)
        text.pin(to: view)
        navigationItem.rightBarButtonItem = UIBarButtonItem(image: Icon.image("copy", size: 18), primaryAction: UIAction { [weak self] _ in
            UIPasteboard.general.string = self?.text.text
            Toast.show(tr("common.copied"), .success)
        })
        Task {
            let r = try? await AppCore.shared.call("core.logs", ["tail": 500])
            text.text = r?["lines"].arrayValue.map { "\(TimeText.date($0["at"].double ?? 0, withTime: true)) \($0["level"].str) \($0["text"].str)" }.joined(separator: "\n") ?? ""
        }
    }
}

// MARK: - 管理员：用户

final class AdminUsers: FormViewController {
    private var users: [JSON] = []

    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.users") }

    override func reload() async {
        guard let s = session() else { return }
        users = (try? await s.get("/api/admin/users"))?["users"].arrayValue ?? []
        sections = [FormSection(footer: tr("settings.usersTip"), users.map { u in
            let sub = "@" + u["username"].str + " · " + tr("roles." + (u["role"].str == "admin" ? "admin" : "editor")).replacingOccurrences(of: tr("roles.editor"), with: "") + (u["status"].str == "disabled" ? " · " + tr("settings.disableUser") : "")
            return .choice(u["display_name"].str, sub, items: menu(u))
        } + [.button(tr("settings.newUser"), icon: "plus") { [weak self] in self?.create() }])]
    }

    private func menu(_ u: JSON) -> [MenuItem] {
        let me = u["id"].str == session()?.me?.id
        let active = u["status"].str == "active"
        return [
            .item(tr("settings.resetPassword"), "key") { [weak self] in self?.resetPw(u) },
            .item(tr("settings.reset2fa"), "shield", disabled: !u["totp_enabled"].boolValue) { [weak self] in self?.reset2fa(u) },
            .item(u["role"].str == "admin" ? tr("settings.makeMember") : tr("settings.makeAdmin"), "user", disabled: me) { [weak self] in
                self?.patch(u, ["role": JSON(u["role"].str == "admin" ? "member" : "admin")])
            },
            .group([.item(active ? tr("settings.disableUser") : tr("settings.enableUser"), active ? "lock" : "unlock", danger: active, disabled: me) { [weak self] in
                self?.patch(u, ["status": JSON(active ? "disabled" : "active")])
            }]),
        ]
    }

    private func patch(_ u: JSON, _ body: JSON) {
        guard let s = session() else { return }
        Task { do { try await s.patch("/api/admin/users/\(u["id"].str)", body); await reload() } catch { Toast.error(error) } }
    }

    private func resetPw(_ u: JSON) {
        guard let s = session() else { return }
        Task {
            guard let pw = await Dialog.prompt(self, title: tr("settings.newPassword") + " · " + u["username"].str, secure: true), !pw.isEmpty else { return }
            do { try await s.post("/api/admin/users/\(u["id"].str)/password", ["password": JSON(pw)]); Toast.show(tr("common.saved"), .success) } catch { Toast.error(error) }
        }
    }

    private func reset2fa(_ u: JSON) {
        guard let s = session() else { return }
        Task {
            guard await Dialog.confirm(self, title: tr("settings.reset2fa"), message: u["username"].str, danger: true) else { return }
            do { try await s.post("/api/admin/users/\(u["id"].str)/reset-2fa"); await reload() } catch { Toast.error(error) }
        }
    }

    private func create() {
        guard let s = session() else { return }
        Task {
            guard let username = await Dialog.prompt(self, title: tr("settings.newUser"), placeholder: tr("login.username")), !username.isEmpty,
                  let display = await Dialog.prompt(self, title: tr("setup.displayName"), text: username),
                  let pw = await Dialog.prompt(self, title: tr("login.password"), secure: true), !pw.isEmpty else { return }
            let admin = await Dialog.confirm(self, title: tr("settings.makeAdmin"), message: username, ok: tr("common.yes"))
            do {
                try await s.post("/api/admin/users", ["username": JSON(username), "display_name": JSON(display), "password": JSON(pw), "role": JSON(admin ? "admin" : "member")])
                await reload()
            } catch { Toast.error(error) }
        }
    }
}

// MARK: - 管理员：系统设置

final class AdminSystem: FormViewController {
    private var st: JSON = .null

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("settings.system")
        navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("common.save"), primaryAction: UIAction { [weak self] _ in self?.save() })
    }

    override func reload() async {
        guard let s = session() else { return }
        if st.isNull { st = (try? await s.get("/api/admin/settings"))?["settings"] ?? .null }
        func num(_ k: String, _ label: String) -> FormRow {
            .text(tr(label), st[k].double.map { CellText.number(JSON($0), "") } ?? "", keyboard: .numberPad) { [weak self] v in self?.st[k] = Double(v).map { JSON($0) } ?? .null }
        }
        let providers = ["", "searxng", "tavily", "bocha"]
        sections = [
            FormSection([
                .text(tr("setup.siteName"), st["site_name"].str) { [weak self] in self?.st["site_name"] = JSON($0) },
                .toggle(tr("settings.allowRegistration"), st["allow_registration"].boolValue, tip: tr("settings.allowRegistrationTip")) { [weak self] in self?.st["allow_registration"] = JSON($0) },
                .toggle(tr("settings.requireMfa"), st["require_mfa"].boolValue, tip: tr("settings.requireMfaTip")) { [weak self] in self?.st["require_mfa"] = JSON($0) },
                .toggle(tr("settings.publicSharing"), st["public_sharing"].boolValue, tip: tr("settings.publicSharingTip")) { [weak self] in self?.st["public_sharing"] = JSON($0) },
            ]),
            FormSection([
                num("session_idle_days", "settings.sessionIdle"), num("session_max_days", "settings.sessionMax"), num("max_upload_mb", "settings.maxUpload"),
                num("trash_retain_days", "settings.trashRetain"), num("history_retain_days", "settings.historyRetain"),
            ]),
            FormSection(tr("settings.webSearch"), footer: tr("settings.webSearchTip"), [
                .choice(tr("settings.searchProvider"), st["web_search"]["provider"].str.isEmpty ? tr("common.none") : st["web_search"]["provider"].str, items: providers.map { p in
                    .item(p.isEmpty ? tr("common.none") : (p == "bocha" ? tr("settings.bocha") : p), nil, checked: st["web_search"]["provider"].str == p) { [weak self] in
                        self?.st["web_search"]["provider"] = JSON(p)
                        Task { await self?.reload() }
                    }
                }),
                .text(tr("backup.f.url"), st["web_search"]["url"].str, keyboard: .URL) { [weak self] in self?.st["web_search"]["url"] = JSON($0) },
                .text("API Key", st["web_search"]["api_key"].str, secure: true) { [weak self] in self?.st["web_search"]["api_key"] = JSON($0) },
            ]),
        ]
    }

    private func save() {
        guard let s = session() else { return }
        Task { do { st = try await s.put("/api/admin/settings", st)["settings"]; Toast.show(tr("common.saved"), .success) } catch { Toast.error(error) } }
    }
}

// MARK: - 管理员：智能体与模型

final class AdminAI: FormViewController {
    private var data: JSON = .null
    private var key = "", enabled = true, def = ""

    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.ai") }

    override func reload() async {
        guard let s = session() else { return }
        data = (try? await s.get("/api/admin/ai")) ?? .null
        enabled = data["provider"]["enabled"].bool ?? true
        def = data["default_model"].str
        build()
    }

    private func build() {
        let chat = data["models"].arrayValue.filter { $0["type"].string == nil || $0["type"].str == "chat" }
        sections = [FormSection("OpenCode Go", footer: tr("settings.opencodeTip"), [
            .toggle(tr("common.enabled"), enabled) { [weak self] in self?.enabled = $0 },
            .text("API Key", "", placeholder: data["provider"]["has_key"].boolValue ? tr("settings.keySet") : "", secure: true) { [weak self] in self?.key = $0 },
            .choice(tr("settings.defaultModel"), def.isEmpty ? tr("settings.autoPick") : (chat.first { $0["id"].str == def }?["name"].string ?? def),
                    items: [.item(tr("settings.autoPick"), nil, checked: def.isEmpty) { [weak self] in self?.def = ""; self?.build() }] + chat.map { m in
                        .item(m["name"].str, nil, checked: m["id"].str == def) { [weak self] in self?.def = m["id"].str; self?.build() }
                    }),
            .info(tr("settings.modelsAvailable", ["n": String(chat.count)]), data["error"].str),
            .button(tr("common.save"), icon: "check") { [weak self] in self?.save() },
        ])]
    }

    private func save() {
        guard let s = session() else { return }
        Task {
            do { data = try await s.put("/api/admin/ai", ["api_key": JSON(key), "enabled": JSON(enabled), "default_model": JSON(def)]); key = ""; build(); Toast.show(tr("common.saved"), .success) } catch { Toast.error(error) }
        }
    }
}

// MARK: - 管理员：备份（目标、运行、备份列表与校验恢复）

final class AdminBackup: FormViewController {
    private var targets: [JSON] = []
    private var runs: [JSON] = []

    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.backup") }

    override func reload() async {
        guard let s = session() else { return }
        targets = (try? await s.get("/api/admin/backup/targets"))?["targets"].arrayValue ?? []
        runs = (try? await s.get("/api/admin/backup/runs", query: ["limit": 20]))?["runs"].arrayValue ?? []
        sections = [
            FormSection(tr("backup.targets"), footer: tr("backup.targetsTip"), (targets.isEmpty ? [.note(tr("backup.noTargets"))] : targets.map { t in
                let st = (t["enabled"].boolValue ? "" : tr("backup.disabled") + " · ") + tr("backup.kinds." + t["kind"].str) + " · " + (t["mode"].str == "mirror" ? tr("backup.modeMirror") : tr("backup.modeFull"))
                return .choice(t["name"].str, st, items: menu(t))
            }) + [.nav(tr("backup.newTarget"), icon: "plus") { BackupTargetEditor(target: nil) }]),
            FormSection(tr("backup.recentRuns"), runs.isEmpty ? [.note(tr("common.none"))] : runs.map { r in
                .info(tr("backup.runKinds." + r["kind"].str) + " · " + tr("backup.status." + r["status"].str),
                      TimeText.date(r["started_at"].double ?? 0, withTime: true) + (r["error"].str.isEmpty ? "" : "\n" + r["error"].str))
            }),
        ]
    }

    private func menu(_ t: JSON) -> [MenuItem] {
        guard let s = session() else { return [] }
        let id = t["id"].str
        return [
            .item(tr("backup.runNow"), "cloud-up") { [weak self] in Task { do { try await s.post("/api/admin/backup/targets/\(id)/run"); Toast.show(tr("backup.status.running")); await self?.reload() } catch { Toast.error(error) } } },
            .item(tr("backup.test"), "plug") { Task { do { let r = try await s.post("/api/admin/backup/targets/\(id)/test"); Toast.show(r["ok"].bool == false ? r["error"].str : tr("backup.testOk"), r["ok"].bool == false ? .error : .success) } catch { Toast.error(error) } } },
            .item(tr("backup.backups"), "archive") { [weak self] in self?.navigationController?.pushViewController(BackupListViewController(target: t), animated: true) },
            .item(tr("common.edit"), "edit") { [weak self] in self?.navigationController?.pushViewController(BackupTargetEditor(target: t), animated: true) },
            .item(t["enabled"].boolValue ? tr("backup.disable") : tr("backup.enable"), "settings") { [weak self] in
                var b = t
                b["enabled"] = JSON(!t["enabled"].boolValue)
                b["encryption"]["password"] = t["encryption"]["has_password"].boolValue ? "********" : ""
                Task { do { try await s.put("/api/admin/backup/targets/\(id)", b); await self?.reload() } catch { Toast.error(error) } }
            },
            .group([.item(tr("backup.deleteTarget"), "trash", danger: true) { [weak self] in
                guard let self else { return }
                Task {
                    guard await Dialog.confirm(self, title: tr("backup.deleteTarget"), message: tr("backup.deleteTargetMsg", ["name": t["name"].str]), danger: true) else { return }
                    do { try await s.del("/api/admin/backup/targets/\(id)"); await self.reload() } catch { Toast.error(error) }
                }
            }]),
        ]
    }
}

/// 备份目标编辑（网页版 backup/TargetEditor.vue，字段同 backup/kinds.ts）。
final class BackupTargetEditor: FormViewController {
    static let kinds: [String: [(String, String)]] = [
        "local": [("path", "text")],
        "s3": [("endpoint", "text"), ("region", "text"), ("bucket", "text"), ("prefix", "text"), ("access_key", "text"), ("secret_key", "password"), ("use_ssl", "switch"), ("path_style", "switch")],
        "cos": [("region", "text"), ("bucket", "text"), ("prefix", "text"), ("secret_id", "text"), ("secret_key", "password")],
        "oss": [("region", "text"), ("bucket", "text"), ("prefix", "text"), ("access_key_id", "text"), ("access_key_secret", "password"), ("endpoint", "text"), ("internal", "switch")],
        "webdav": [("url", "text"), ("username", "text"), ("password", "password"), ("prefix", "text")],
        "sftp": [("host", "text"), ("port", "number"), ("username", "text"), ("password", "password"), ("private_key", "textarea"), ("passphrase", "password"), ("path", "text"), ("host_key_sha256", "text")],
        "baidu": [("app_key", "text"), ("secret_key", "password"), ("app_name", "text"), ("prefix", "text")],
    ]
    static let order = ["local", "s3", "cos", "oss", "webdav", "sftp", "baidu"]
    private let original: JSON?
    private var t: JSON
    private var encPassword = ""

    init(target: JSON?) {
        original = target
        t = target ?? ["name": "", "kind": "local", "config": ["path": ""], "mode": "full", "schedule": ["kind": "daily", "at": "03:00"],
                       "retention": ["kind": "last", "keep_last": 7, "daily": 7, "weekly": 4, "monthly": 6, "volume_mb": 1024], "encryption": ["enabled": false], "enabled": true]
        super.init()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = original == nil ? tr("backup.newTarget") : tr("backup.editTarget")
        navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("common.save"), primaryAction: UIAction { [weak self] _ in self?.save() })
    }

    override func reload() async {
        let kind = t["kind"].str
        var cfgRows: [FormRow] = []
        for (k, type) in BackupTargetEditor.kinds[kind] ?? [] {
            let label = L10n.has("backup.f." + k) ? tr("backup.f." + k) : k
            switch type {
            case "switch": cfgRows.append(.toggle(label, t["config"][k].boolValue, tip: L10n.has("backup.tip." + k) ? tr("backup.tip." + k) : nil) { [weak self] in self?.t["config"][k] = JSON($0) })
            case "textarea": cfgRows.append(.textArea(label, t["config"][k].str, placeholder: label) { [weak self] in self?.t["config"][k] = JSON($0) })
            case "number": cfgRows.append(.text(label, t["config"][k].double.map { String(Int($0)) } ?? "", keyboard: .numberPad) { [weak self] in self?.t["config"][k] = JSON(Double($0) ?? 0) })
            default: cfgRows.append(.text(label, t["config"][k].str, secure: type == "password") { [weak self] in self?.t["config"][k] = JSON($0) })
            }
        }
        cfgRows.append(.button(tr("backup.test"), icon: "plug") { [weak self] in self?.test() })
        let sch = t["schedule"]
        let schKinds = ["manual", "hourly", "daily", "weekly"]
        var schRows: [FormRow] = [.choice(tr("backup.schedule"), tr("backup.sch." + sch["kind"].str), items: schKinds.map { k in
            .item(tr("backup.sch." + k), nil, checked: sch["kind"].str == k) { [weak self] in self?.t["schedule"]["kind"] = JSON(k); Task { await self?.reload() } }
        })]
        if sch["kind"].str == "hourly" { schRows.append(.text(tr("backup.everyHours"), "\(sch["every_hours"].int ?? 6)", keyboard: .numberPad) { [weak self] in self?.t["schedule"]["every_hours"] = JSON(Int($0) ?? 6) }) }
        if ["daily", "weekly"].contains(sch["kind"].str) { schRows.append(.text(tr("backup.at"), sch["at"].string ?? "03:00") { [weak self] in self?.t["schedule"]["at"] = JSON($0) }) }
        if sch["kind"].str == "weekly" {
            let days = Set(sch["weekdays"].arrayValue.compactMap { $0.int })
            schRows.append(.choice(tr("backup.schedule"), days.sorted().map { tr("backup.wd.\($0)") }.joined(separator: " "), items: [1, 2, 3, 4, 5, 6, 0].map { d in
                .item(tr("backup.wd.\(d)"), nil, checked: days.contains(d)) { [weak self] in
                    var s = days
                    if s.contains(d) { s.remove(d) } else { s.insert(d) }
                    self?.t["schedule"]["weekdays"] = .array(s.sorted().map { JSON($0) })
                    Task { await self?.reload() }
                }
            }))
        }
        let ret = t["retention"]
        var retRows: [FormRow] = [.choice(tr("backup.retention"), ret["kind"].str == "tiered" ? tr("backup.tiered") : tr("backup.keepLast"), items: [
            .item(tr("backup.keepLast"), nil) { [weak self] in self?.t["retention"]["kind"] = "last"; Task { await self?.reload() } },
            .item(tr("backup.tiered"), nil) { [weak self] in self?.t["retention"]["kind"] = "tiered"; Task { await self?.reload() } },
        ])]
        if ret["kind"].str == "tiered" {
            for k in ["daily", "weekly", "monthly"] { retRows.append(.text(tr("backup." + k), "\(ret[k].intValue)", keyboard: .numberPad) { [weak self] in self?.t["retention"][k] = JSON(Int($0) ?? 0) }) }
        } else {
            retRows.append(.text(tr("backup.keepCount"), "\(ret["keep_last"].intValue)", keyboard: .numberPad) { [weak self] in self?.t["retention"]["keep_last"] = JSON(Int($0) ?? 7) })
        }
        retRows.append(.text(tr("backup.volume"), "\(ret["volume_mb"].int ?? 1024)", keyboard: .numberPad) { [weak self] in self?.t["retention"]["volume_mb"] = JSON(Int($0) ?? 1024) })
        sections = [
            FormSection([
                .text(tr("common.name"), t["name"].str, placeholder: tr("backup.namePh")) { [weak self] in self?.t["name"] = JSON($0) },
                .choice(tr("backup.kind"), tr("backup.kinds." + kind), items: BackupTargetEditor.order.map { k in
                    .item(tr("backup.kinds." + k), nil, checked: k == kind) { [weak self] in
                        guard let self, k != kind else { return }
                        self.t["kind"] = JSON(k)
                        self.t["config"] = [:]
                        Task { await self.reload() }
                    }
                }),
                .choice(tr("backup.mode"), t["mode"].str == "mirror" ? tr("backup.modeMirror") : tr("backup.modeFull"), items: [
                    .item(tr("backup.modeFull"), nil) { [weak self] in self?.t["mode"] = "full"; Task { await self?.reload() } },
                    .item(tr("backup.modeMirror"), nil) { [weak self] in self?.t["mode"] = "mirror"; Task { await self?.reload() } },
                ]),
                .toggle(tr("backup.enabled"), t["enabled"].bool ?? true) { [weak self] in self?.t["enabled"] = JSON($0) },
            ]),
            FormSection(tr("backup.kind"), cfgRows),
            FormSection(footer: tr("backup.modeTip"), schRows),
            FormSection(retRows),
            FormSection(footer: tr("backup.encryptTip"), [
                .toggle(tr("backup.encrypt"), t["encryption"]["enabled"].boolValue) { [weak self] in self?.t["encryption"]["enabled"] = JSON($0) },
                .text(tr("backup.password"), "", placeholder: t["encryption"]["has_password"].boolValue ? tr("backup.passwordKeep") : tr("backup.passwordPh"), secure: true) { [weak self] in self?.encPassword = $0 },
            ]),
        ]
    }

    private func body() -> JSON {
        var b = t
        b["name"] = JSON(t["name"].str.trimmingCharacters(in: .whitespaces))
        b["encryption"] = ["enabled": t["encryption"]["enabled"], "password": JSON(encPassword.isEmpty ? (t["encryption"]["has_password"].boolValue ? "********" : "") : encPassword)]
        b.remove("id")
        return b
    }

    private func test() {
        guard let s = session() else { return }
        Task {
            do {
                let r = try await s.post("/api/admin/backup/test", ["id": JSON(original?["id"].str ?? ""), "kind": t["kind"], "config": t["config"]])
                if let hk = r["host_key"].string, !hk.isEmpty, r["ok"].bool == false {
                    if await Dialog.confirm(self, title: tr("backup.hostKey"), message: hk, ok: tr("backup.trust")) { t["config"]["host_key_sha256"] = JSON(hk); await reload(); test() }
                    return
                }
                Toast.show(r["ok"].bool == false ? r["error"].str : tr("backup.testOk"), r["ok"].bool == false ? .error : .success)
            } catch { Toast.error(error) }
        }
    }

    private func save() {
        guard let s = session() else { return }
        if t["encryption"]["enabled"].boolValue && !t["encryption"]["has_password"].boolValue && encPassword.count < 8 { Toast.show(tr("backup.passwordShort"), .error); return }
        Task {
            do {
                if let id = original?["id"].string { try await s.put("/api/admin/backup/targets/\(id)", body()) } else { try await s.post("/api/admin/backup/targets", body()) }
                Toast.show(tr("common.saved"), .success)
                navigationController?.popViewController(animated: true)
            } catch { Toast.error(error) }
        }
    }
}

/// 目标上的备份列表：校验、恢复到服务器上的新目录。
final class BackupListViewController: FormViewController {
    private let target: JSON
    private var backups: [JSON] = []
    private var password = ""

    init(target: JSON) {
        self.target = target
        super.init()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func reload() async {
        title = tr("backup.backupsOf", ["name": target["name"].str])
        guard let s = session() else { return }
        let id = target["id"].str
        let r = target["encryption"]["enabled"].boolValue && !password.isEmpty
            ? try? await s.post("/api/admin/backup/targets/\(id)/backups", ["password": JSON(password)])
            : try? await s.get("/api/admin/backup/targets/\(id)/backups")
        backups = r?["backups"].arrayValue ?? []
        var rows: [FormRow] = []
        if target["encryption"]["enabled"].boolValue {
            rows.append(.text(tr("backup.password"), password, secure: true) { [weak self] in self?.password = $0 })
            rows.append(.button(tr("backup.unlockList"), icon: "unlock") { [weak self] in Task { await self?.reload() } })
        }
        sections = [FormSection(rows), FormSection(backups.isEmpty ? [.note(tr("backup.noBackups"))] : backups.map { b in
            .choice(b["name"].string ?? b["id"].str, TimeText.date(b["created_at"].double ?? 0, withTime: true) + " · " + TimeText.size(b["size"].double ?? 0), items: [
                .item(tr("backup.verify"), "check") { [weak self] in self?.verify(b) },
                .item(tr("backup.restore"), "history") { [weak self] in self?.restore(b) },
            ])
        })]
    }

    private func verify(_ b: JSON) {
        guard let s = session() else { return }
        Task {
            do {
                let r = try await s.post("/api/admin/backup/targets/\(target["id"].str)/verify", ["backup": b["id"].isNull ? b["name"] : b["id"], "password": JSON(password)])
                Toast.show(r["ok"].bool == false ? tr("backup.verifyBad") : tr("backup.verifyOk", ["n": String(r["files"].intValue)]), r["ok"].bool == false ? .error : .success)
            } catch { Toast.error(error) }
        }
    }

    private func restore(_ b: JSON) {
        guard let s = session() else { return }
        Task {
            guard let to = await Dialog.prompt(self, title: tr("backup.restoreTo"), message: tr("backup.restoreTip"), placeholder: tr("backup.restoreToPh")), !to.isEmpty else { return }
            do {
                try await s.post("/api/admin/backup/targets/\(target["id"].str)/restore", ["backup": b["id"].isNull ? b["name"] : b["id"], "password": JSON(password), "to": JSON(to)])
                Toast.show(tr("backup.status.running"))
            } catch { Toast.error(error) }
        }
    }
}

// MARK: - 管理员：审计日志与运行状态

final class AdminAudit: FormViewController {
    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.audit") }

    override func reload() async {
        guard let s = session() else { return }
        let logs = (try? await s.get("/api/admin/audit", query: ["limit": 300]))?["logs"].arrayValue ?? []
        sections = [FormSection(logs.isEmpty ? [.note(tr("common.none"))] : logs.map { l in
            let action = L10n.has("audit." + l["action"].str) ? tr("audit." + l["action"].str) : l["action"].str
            return .info(action, TimeText.date(l["ts"].double ?? 0, withTime: true) + " · " + (l["user_id"].str.isEmpty ? "—" : s.userName(l["user_id"].str)) + " · " + l["ip"].str)
        })]
    }
}

final class AdminStatus: FormViewController {
    override func viewDidLoad() { super.viewDidLoad(); title = tr("settings.status") }

    override func reload() async {
        guard let s = session(), let st = try? await s.get("/api/admin/status") else { return }
        let p = st["persist"]
        let up = st["uptime_seconds"].intValue
        sections = [
            FormSection([
                .info(tr("settings.version"), st["version"].str), .info(tr("settings.uptime"), "\(up / 3600)h \((up % 3600) / 60)m"),
                .info(tr("settings.memory"), TimeText.size(st["memory_bytes"].double ?? 0)), .info(tr("settings.connections"), "\(st["connections"].intValue)"),
                .info(tr("settings.platform"), st["os"].str + " " + st["arch"].str + " · " + st["go"].str),
            ]),
            FormSection(tr("settings.storage"), [
                .info(tr("setup.dataDir"), p["data_dir"].str), .info(tr("settings.cacheDir"), p["cache_dir"].str), .info(tr("setup.engine"), p["engine"].str),
                .info(tr("settings.lastSnapshot"), TimeText.date(p["snapshot_at"].double ?? 0, withTime: true)),
                .info(tr("settings.journal"), "\(p["journal_files"].intValue) · " + TimeText.size(p["journal_bytes"].double ?? 0)),
            ] + p["warnings"].arrayValue.map { .note($0.str) } + [
                .button(tr("settings.snapshotNow"), icon: "archive") { [weak self] in
                    Task { do { try await s.post("/api/admin/snapshot"); Toast.show(tr("common.done"), .success); await self?.reload() } catch { Toast.error(error) } }
                },
            ]),
        ]
    }
}
