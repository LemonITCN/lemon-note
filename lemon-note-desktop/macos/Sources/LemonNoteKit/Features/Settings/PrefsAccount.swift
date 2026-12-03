import AppKit

// 服务器工作区的账号类设置页：与网页版 components/settings 的 AccountSection / SecuritySection / TokensSection / SpacesSection 逐项一致。

// MARK: - 我的账号

final class AccountPrefsPage: PrefsPage {
    private var me: JSON = .null
    private var name = "", email = "", lang = "zh-CN"
    private var oldPw = "", newPw = "", newPw2 = ""
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.me = (try? await self.get("/api/me"))?["user"] ?? self.ctx.user
                self.name = self.me["display_name"].str
                self.email = self.me["email"].str
                self.lang = self.me["locale"].string ?? "zh-CN"
                self.loaded = true
            }
            return
        }
        section(tr("settings.profile"))
        let user = field(me["username"].str) { _ in }
        user.isEnabled = false
        let langPop = popup([("zh-CN", "中文"), ("en", "English")], selected: lang) { [weak self] in self?.lang = $0 }
        fields([(tr("setup.username"), user), (tr("setup.displayName"), field(name) { [weak self] in self?.name = $0 }),
                ("Email", field(email) { [weak self] in self?.email = $0 }), (tr("settings.language"), langPop)])
        buttons([primary(tr("common.save")) { [weak self] in
            guard let self else { return }
            self.run(tr("common.saved")) {
                let r = try await self.patch("/api/me", ["display_name": JSON(self.name), "email": JSON(self.email), "locale": JSON(self.lang)])
                if self.ws == Workspaces.shared.activeID { Workspaces.shared.session?.user = r["user"] }
            }
        }])
        section(tr("settings.changePassword"))
        fields([(tr("settings.oldPassword"), field("", secure: true) { [weak self] in self?.oldPw = $0 }), ("", NSView()),
                (tr("settings.newPassword"), field("", secure: true) { [weak self] in self?.newPw = $0 }),
                (tr("setup.password2"), field("", secure: true) { [weak self] in self?.newPw2 = $0 })])
        buttons([small(tr("settings.changePassword")) { [weak self] in
            guard let self, !self.oldPw.isEmpty, !self.newPw.isEmpty else { return }
            guard self.newPw == self.newPw2 else { Toast.show(tr("setup.mismatch"), kind: "error", in: self.view.window); return }
            self.run(tr("common.saved")) {
                _ = try await self.post("/api/me/password", ["old_password": JSON(self.oldPw), "new_password": JSON(self.newPw)])
                self.oldPw = ""; self.newPw = ""; self.newPw2 = ""
                self.rebuild()
            }
        }])
        section(tr("mac.prefs.serverConnection"))
        let w = Workspaces.shared.items.first { $0.id == ws }
        row(tr("desktop.server.url"), NSTextField.label(w?.url ?? "", font: Theme.mono(12), color: .secondaryLabelColor))
        buttons([small(tr("desktop.server.logout")) { [weak self] in
            guard let self else { return }
            Task {
                guard await Dialogs.confirm(tr("desktop.server.logout"), message: tr("mac.prefs.logoutConfirm"), in: self.view.window) else { return }
                _ = try? await Core.shared.call("server.logout", ["ws": JSON(self.ws)])
                await Workspaces.shared.reload()
                self.view.window?.close()
            }
        }])
    }
}

// MARK: - 安全：两步验证、登录设备、客户端设备

final class SecurityPrefsPage: PrefsPage {
    private var me: JSON = .null
    private var sessions: [JSON] = []
    private var devices: [JSON] = []
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.me = (try? await self.get("/api/me"))?["user"] ?? self.ctx.user
                self.sessions = (try? await self.get("/api/me/sessions"))?["sessions"].arrayValue ?? []
                self.devices = (try? await self.get("/api/me/devices"))?["devices"].arrayValue ?? []
                self.loaded = true
            }
            return
        }
        let on = me["totp_enabled"].boolValue
        section(tr("settings.twoFactor"), tip: tr("settings.twoFactorTip"))
        if on {
            row(tr("settings.twoFactorOn"), hstack([small(tr("settings.recoveryCodes")) { [weak self] in self?.regenCodes() },
                                                    small(tr("settings.disable")) { [weak self] in self?.disable2fa() }], spacing: 8))
        } else {
            row(tr("settings.twoFactorOff"), small(tr("settings.enable")) { [weak self] in self?.setup2fa() })
        }
        section(tr("settings.sessions"))
        for x in sessions {
            let title = titleWithBadges(Self.uaLabel(x["ua"].str), [x["current"].boolValue ? tr("settings.current") : ""])
            listRow(icon: "monitor", title, "\(x["ip"].str) · \(Fmt.relative(x["last_seen_at"].double ?? 0))",
                    x["current"].boolValue ? [] : [small(tr("settings.revoke")) { [weak self] in
                        guard let self else { return }
                        self.run { try await self.del("/api/me/sessions/\(x["id"].str)"); self.loaded = false; self.rebuild() }
                    }])
        }
        buttons([small(tr("settings.revokeOthers")) { [weak self] in
            guard let self else { return }
            self.run { try await self.post("/api/me/sessions/revoke-others"); self.loaded = false; self.rebuild() }
        }])
        section(tr("devices.title"), tip: tr("devices.tip"))
        if devices.isEmpty { note(tr("devices.none")) }
        for d in devices {
            var sub = d["last_used_at"].double.map { tr("devices.lastUsed", ["at": Fmt.relative($0)]) } ?? tr("settings.neverUsed")
            sub += " · " + tr("devices.since", ["at": Fmt.date(d["created_at"].double ?? 0)])
            if let e = d["expires_at"].double, e > 0 { sub += " · " + tr("devices.expires", ["at": Fmt.date(e)]) }
            listRow(icon: "device", NSTextField.label(d["name"].str, font: Theme.font), sub, [small(tr("devices.revoke")) { [weak self] in
                guard let self else { return }
                Task {
                    guard await Dialogs.confirm(tr("devices.revoke"), message: tr("devices.revokeMsg", ["name": d["name"].str]), danger: true, in: self.view.window) else { return }
                    self.run { try await self.del("/api/me/devices/\(d["id"].str)"); self.loaded = false; self.rebuild() }
                }
            }])
        }
    }

    static func uaLabel(_ ua: String) -> String {
        if ua.contains("LemonNote") || ua.contains("Lemon Note") { return "Lemon Note" }
        let b = ua.contains("Edg/") ? "Edge" : ua.contains("Chrome/") ? "Chrome" : ua.contains("Firefox/") ? "Firefox" : ua.contains("Safari/") ? "Safari" : "Browser"
        let o = ua.contains("Windows") ? "Windows" : ua.contains("Mac OS X") ? (ua.contains("iPhone") || ua.contains("iPad") ? "iOS" : "macOS") : ua.contains("Android") ? "Android" : ua.contains("Linux") ? "Linux" : ""
        return o.isEmpty ? b : "\(b) · \(o)"
    }

    private func password() async -> String? {
        await Dialogs.prompt(tr("settings.twoFactor"), message: tr("settings.oldPassword"), secure: true, in: view.window)
    }

    private func setup2fa() {
        Task {
            guard let pw = await password(), !pw.isEmpty else { return }
            do {
                let r = try await post("/api/me/totp/setup", ["password": JSON(pw)])
                let qr = try await Core.shared.call("qr.encode", ["text": r["url"]])
                await showSetup(secret: r["secret"].str, qr: qr)
            } catch { Toast.error(error, in: view.window) }
        }
    }

    /// 扫码 + 输入验证码启用，成功后显示恢复码
    private func showSetup(secret: String, qr: JSON) async {
        let a = NSAlert()
        a.messageText = tr("settings.twoFactor")
        a.informativeText = tr("settings.scanQr")
        let code = NSTextField.input("", placeholder: tr("settings.enterCode"), width: 200)
        let sec = NSTextField.label(secret, font: Theme.mono(11.5), color: .secondaryLabelColor)
        sec.isSelectable = true
        let v = vstack([QRView(qr, side: 180), sec, code], spacing: 10, align: .centerX)
        v.frame = NSRect(x: 0, y: 0, width: 240, height: 250)
        a.accessoryView = v
        a.addButton(withTitle: tr("settings.enable"))
        a.addButton(withTitle: tr("common.cancel"))
        a.window.initialFirstResponder = code
        guard await Dialogs.run(a, in: view.window) == .alertFirstButtonReturn else { return }
        do {
            let r = try await post("/api/me/totp/enable", ["code": JSON(code.stringValue)])
            await showCodes(r["recovery_codes"].stringArray)
            loaded = false
            rebuild()
        } catch { Toast.error(error, in: view.window) }
    }

    private func showCodes(_ codes: [String]) async {
        let a = NSAlert()
        a.messageText = tr("settings.recoveryCodes")
        a.informativeText = tr("settings.recoveryTip")
        let l = NSTextField.label(codes.joined(separator: "\n"), font: Theme.mono(13))
        l.isSelectable = true
        l.maximumNumberOfLines = 0
        a.accessoryView = l
        l.sizeToFit()
        a.addButton(withTitle: tr("common.copy"))
        a.addButton(withTitle: tr("common.done"))
        if await Dialogs.run(a, in: view.window) == .alertFirstButtonReturn { Clipboard.copy(codes.joined(separator: "\n")) }
    }

    private func regenCodes() {
        Task {
            guard let pw = await password(), !pw.isEmpty else { return }
            do { await showCodes(try await post("/api/me/recovery-codes", ["password": JSON(pw)])["recovery_codes"].stringArray) } catch { Toast.error(error, in: view.window) }
        }
    }

    private func disable2fa() {
        Task {
            guard let pw = await password(), !pw.isEmpty,
                  let code = await Dialogs.prompt(tr("settings.disable"), message: tr("settings.enterCode"), in: view.window), !code.isEmpty else { return }
            do {
                try await post("/api/me/totp/disable", ["password": JSON(pw), "code": JSON(code)])
                loaded = false
                rebuild()
            } catch { Toast.error(error, in: view.window) }
        }
    }
}

// MARK: - 访问令牌与已授权的应用

final class TokensPrefsPage: PrefsPage {
    private var tokens: [JSON] = []
    private var grants: [JSON] = []
    private var loaded = false
    private var origin: String { Workspaces.shared.items.first { $0.id == ws }?.url.trimmingCharacters(in: CharacterSet(charactersIn: "/")) ?? "" }

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.tokens = ((try? await self.get("/api/me/tokens"))?["tokens"].arrayValue ?? []).filter { $0["kind"].str != "device" }
                self.grants = (try? await self.get("/api/me/oauth-grants"))?["grants"].arrayValue ?? []
                self.loaded = true
            }
            return
        }
        let mcp = origin + "/mcp"
        section(tr("settings.tokens"), tip: tr("settings.mcpTip"))
        row("MCP", copyable(mcp, width: 460))
        row("Claude Code", copyable("claude mcp add --transport http lemon-note \(mcp)", width: 460))
        for x in tokens {
            let spaces = x["spaces"].stringArray
            let sub = "\(x["prefix"].str)… · " + (spaces.isEmpty ? tr("settings.allSpaces") : spaces.map { Workspaces.shared.session?.spaceName($0) ?? $0 }.joined(separator: "、"))
                + " · " + (x["last_used_at"].double.map { Fmt.relative($0) } ?? tr("settings.neverUsed"))
            listRow(icon: "key", titleWithBadges(x["name"].str, [x["write"].boolValue ? tr("settings.readWrite") : tr("settings.readOnly")]), sub, [small(tr("settings.revoke")) { [weak self] in
                guard let self else { return }
                Task {
                    guard await Dialogs.confirm(tr("settings.revoke"), message: x["name"].str, danger: true, in: self.view.window) else { return }
                    self.run { try await self.del("/api/me/tokens/\(x["id"].str)"); self.loaded = false; self.rebuild() }
                }
            }])
        }
        buttons([primary(tr("settings.newToken")) { [weak self] in self?.newToken() }])
        section(tr("oauth.grants"), tip: tr("oauth.grantsTip"))
        if grants.isEmpty { note(tr("oauth.noGrants")) }
        for g in grants {
            let sub = (g["spaces"].intValue > 0 ? tr("oauth.someSpaces", ["n": String(g["spaces"].intValue)]) : tr("settings.allSpaces")) + " · " + Fmt.relative(g["last_used"].double ?? 0)
            listRow(icon: "plug", titleWithBadges(g["name"].str, [g["write"].boolValue ? tr("settings.readWrite") : tr("settings.readOnly")]), sub, [small(tr("oauth.revoke")) { [weak self] in
                guard let self else { return }
                Task {
                    guard await Dialogs.confirm(tr("oauth.revoke"), message: g["name"].str, danger: true, in: self.view.window) else { return }
                    let id = g["client_id"].str.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? ""
                    self.run { try await self.del("/api/me/oauth-grants/\(id)"); self.loaded = false; self.rebuild() }
                }
            }])
        }
    }

    private func newToken() {
        let sheet = FormSheet(title: tr("settings.newToken"), width: 480)
        let name = NSTextField.input("", placeholder: "Claude Code")
        let write = NSButton(checkboxWithTitle: tr("settings.tokenWrite"), target: nil, action: nil)
        sheet.row(tr("settings.tokenName"), name)
        sheet.add(write)
        var checks: [(String, NSButton)] = []
        let sp = spaces
        if !sp.isEmpty {
            sheet.row(tr("settings.tokenSpaces"), NSView())
            for s in sp {
                let b = NSButton(checkboxWithTitle: s["space"]["name"].str, target: nil, action: nil)
                checks.append((s["space"]["id"].str, b))
                sheet.add(b)
            }
        }
        let wsID = ws
        sheet.finish(ok: tr("common.create")) { [weak self, weak sheet] in
            guard let sheet, !name.stringValue.trimmingCharacters(in: .whitespaces).isEmpty else { return }
            Task {
                do {
                    let r = try await API.call("POST", "/api/me/tokens", body: ["name": JSON(name.stringValue), "write": JSON(write.state == .on),
                                                                               "spaces": JSON(checks.filter { $0.1.state == .on }.map { JSON($0.0) })], ws: wsID)
                    sheet.close()
                    await self?.showCreated(r["token"].str)
                } catch { sheet.message.show(errorText(error)) }
            }
        }
        sheet.present(in: view.window)
    }

    private func showCreated(_ token: String) async {
        let a = NSAlert()
        a.messageText = tr("settings.newToken")
        a.informativeText = tr("settings.tokenCreated")
        let cmd = "claude mcp add --transport http lemon-note \(origin)/mcp --header \"Authorization: Bearer \(token)\""
        let v = vstack([copyable(token, width: 380), NSTextField.label("Claude Code", font: Theme.font(12, .medium), color: .secondaryLabelColor), copyable(cmd, width: 380)], spacing: 8)
        v.frame = NSRect(x: 0, y: 0, width: 380, height: 150)
        a.accessoryView = v
        a.addButton(withTitle: tr("common.done"))
        _ = await Dialogs.run(a, in: view.window)
        loaded = false
        rebuild()
    }
}

// MARK: - 空间与成员

final class SpacesPrefsPage: PrefsPage {
    private var all: [JSON] = []
    private var users: [JSON] = []
    private var sel = ""
    private var members: [JSON] = []
    private var name = "", instr = ""
    private var loaded = false
    private let roles = ["viewer", "commenter", "editor", "admin"]

    private var entry: JSON? { all.first { $0["space"]["id"].str == sel } }
    private var manage: Bool { ["owner", "admin"].contains(entry?["role"].str ?? "") }

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.all = (try? await self.get("/api/spaces"))?["spaces"].arrayValue ?? []
                if self.sel.isEmpty || !self.all.contains(where: { $0["space"]["id"].str == self.sel }) {
                    self.sel = (self.ws == Workspaces.shared.activeID ? Workspaces.shared.session?.currentSpace : nil) ?? self.all.first?["space"]["id"].str ?? ""
                }
                self.users = (try? await self.get("/api/users"))?["users"].arrayValue ?? []
                await self.loadMembers()
                self.loaded = true
            }
            return
        }
        section(tr("settings.spaces"))
        row(tr("notes.space"), popup(all.map { ($0["space"]["id"].str, $0["space"]["name"].str) }, selected: sel) { [weak self] v in
            guard let self else { return }
            self.sel = v
            Task { await self.loadMembers(); self.rebuild() }
        })
        guard let e = entry else { return }
        let nameField = field(name, width: 300) { [weak self] in self?.name = $0 }
        nameField.isEnabled = manage
        row(tr("common.name"), nameField)
        add(NSTextField.label(tr("settings.spaceInstructions"), font: Theme.font(12.5, .medium), color: Palette.color("text-2")))
        let ta = textArea(instr, height: 90, placeholder: tr("settings.spaceInstructionsPh")) { [weak self] in self?.instr = $0 }
        (ta.documentView as? NSTextView)?.isEditable = manage
        add(ta)
        if manage {
            buttons([primary(tr("common.save")) { [weak self] in
                guard let self else { return }
                var st = e["settings"].isObject ? e["settings"] : [:]
                st["agent_instructions"] = JSON(self.instr)
                self.run(tr("common.saved")) {
                    try await self.patch("/api/spaces/\(self.sel)", ["name": JSON(self.name), "settings": st])
                    if self.ws == Workspaces.shared.activeID { try? await Workspaces.shared.session?.loadSpaces(); Workspaces.shared.session?.treeChanged.emit() }
                }
            }])
        }
        guard e["space"]["kind"].str == "shared" else { return }
        section(tr("settings.members"))
        let me = ctx.user["id"].str
        for m in members {
            let u = m["user"]
            var trailing: [NSView] = []
            if m["role"].str == "owner" {
                trailing.append(Badge(tr("roles.owner")))
            } else {
                trailing.append(popup(roles.map { ($0, tr("roles." + $0)) }, selected: m["role"].str, enabled: manage) { [weak self] r in self?.setRole(u["id"].str, r) })
                if manage || u["id"].str == me {
                    trailing.append(small(u["id"].str == me ? tr("settings.leave") : tr("common.remove")) { [weak self] in self?.remove(u) })
                }
            }
            listRow(icon: "user", NSTextField.label(u["display_name"].str, font: Theme.font), "@" + u["username"].str, trailing)
        }
        if manage {
            let others = users.filter { u in !members.contains { $0["user"]["id"].str == u["id"].str } }
            var addUser = others.first?["id"].str ?? "", addRole = "editor"
            let up = popup(others.map { ($0["id"].str, "\($0["display_name"].str) @\($0["username"].str)") }, selected: addUser) { addUser = $0 }
            let rp = popup(roles.map { ($0, tr("roles." + $0)) }, selected: addRole) { addRole = $0 }
            buttons([up, rp, small(tr("common.create")) { [weak self] in if !addUser.isEmpty { self?.setRole(addUser, addRole) } }])
        }
        if e["role"].str == "owner" {
            buttons([small(tr("settings.deleteSpace")) { [weak self] in
                guard let self else { return }
                Task {
                    guard await Dialogs.confirm(tr("settings.deleteSpace"), message: e["space"]["name"].str, danger: true, in: self.view.window) else { return }
                    self.run {
                        try await self.del("/api/spaces/\(self.sel)")
                        self.sel = ""
                        self.loaded = false
                        if self.ws == Workspaces.shared.activeID { try? await Workspaces.shared.session?.loadSpaces() }
                        self.rebuild()
                    }
                }
            }])
        }
    }

    private func loadMembers() async {
        name = entry?["space"]["name"].str ?? ""
        instr = entry?["settings"]["agent_instructions"].str ?? ""
        members = sel.isEmpty ? [] : ((try? await get("/api/spaces/\(sel)/members"))?["members"].arrayValue ?? [])
    }

    private func setRole(_ uid: String, _ role: String) {
        run { [weak self] in
            guard let self else { return }
            try await self.put("/api/spaces/\(self.sel)/members/\(uid)", ["role": JSON(role)])
            await self.loadMembers()
            self.rebuild()
        }
    }

    private func remove(_ u: JSON) {
        Task {
            guard await Dialogs.confirm(tr("common.remove"), message: u["display_name"].str, danger: true, in: view.window) else { return }
            run { [weak self] in
                guard let self else { return }
                try await self.del("/api/spaces/\(self.sel)/members/\(u["id"].str)")
                await self.loadMembers()
                self.rebuild()
            }
        }
    }
}
