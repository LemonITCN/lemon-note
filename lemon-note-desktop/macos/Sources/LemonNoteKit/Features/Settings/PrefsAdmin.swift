import AppKit

// 服务器管理页（服务器工作区且是管理员）：与网页版 AdminUsers / AdminSystem / AdminAI / BackupSection / AdminAudit / AdminStatus 逐项一致。

// MARK: - 用户

final class AdminUsersPage: PrefsPage {
    private var users: [JSON] = []
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                do { self.users = try await self.get("/api/admin/users")["users"].arrayValue } catch { Toast.error(error, in: self.view.window) }
                self.loaded = true
            }
            return
        }
        section(tr("settings.users"), tip: tr("settings.usersTip"))
        let me = ctx.user["id"].str
        for u in users {
            let active = u["status"].str == "active"
            let title = titleWithBadges(u["display_name"].str + "  @" + u["username"].str,
                                        [u["role"].str == "admin" ? tr("roles.admin") : "", u["totp_enabled"].boolValue ? "2FA" : "", active ? "" : tr("common.disabled")], dim: !active)
            let more = GhostIconButton("more", size: 15, tooltip: tr("common.more"))
            more.onClick = { [weak self, weak more] in
                guard let self, let more else { return }
                let m = NSMenu(items: [
                    menuItem(tr("settings.resetPassword"), icon: "key") { [weak self] in self?.resetPw(u) },
                    menuItem(tr("settings.reset2fa"), icon: "shield", enabled: u["totp_enabled"].boolValue) { [weak self] in self?.reset2fa(u) },
                    menuItem(u["role"].str == "admin" ? tr("settings.makeMember") : tr("settings.makeAdmin"), icon: "user", enabled: u["id"].str != me) { [weak self] in
                        self?.patchUser(u, ["role": JSON(u["role"].str == "admin" ? "member" : "admin")])
                    },
                    .separator(),
                    menuItem(active ? tr("settings.disableUser") : tr("settings.enableUser"), icon: active ? "lock" : "unlock", enabled: u["id"].str != me) { [weak self] in
                        self?.patchUser(u, ["status": JSON(active ? "disabled" : "active")])
                    },
                ])
                m.popUp(positioning: nil, at: NSPoint(x: 0, y: more.bounds.maxY + 4), in: more)
            }
            listRow(icon: "user", title, u["last_login_at"].double.map { Fmt.relative($0) } ?? tr("settings.neverUsed"), [more])
        }
        buttons([primary(tr("settings.newUser")) { [weak self] in self?.newUser() }])
    }

    private func reload() { loaded = false; rebuild() }

    private func patchUser(_ u: JSON, _ body: JSON) {
        run { [weak self] in try await self?.patch("/api/admin/users/\(u["id"].str)", body); self?.reload() }
    }

    private func resetPw(_ u: JSON) {
        Task {
            guard let pw = await Dialogs.prompt(tr("settings.resetPassword"), message: tr("settings.newPassword") + " · " + u["username"].str, secure: true, in: view.window), !pw.isEmpty else { return }
            run(tr("common.saved")) { [weak self] in try await self?.post("/api/admin/users/\(u["id"].str)/password", ["password": JSON(pw)]) }
        }
    }

    private func reset2fa(_ u: JSON) {
        Task {
            guard await Dialogs.confirm(tr("settings.reset2fa"), message: u["username"].str, danger: true, in: view.window) else { return }
            run { [weak self] in try await self?.post("/api/admin/users/\(u["id"].str)/reset-2fa"); self?.reload() }
        }
    }

    private func newUser() {
        let sheet = FormSheet(title: tr("settings.newUser"), width: 420)
        let user = NSTextField.input(""), name = NSTextField.input(""), pw = NSTextField.input("", secure: true)
        let admin = NSButton(checkboxWithTitle: tr("settings.admin"), target: nil, action: nil)
        sheet.row(tr("setup.username"), user)
        sheet.row(tr("setup.displayName"), name)
        sheet.row(tr("setup.password"), pw)
        sheet.add(admin)
        let wsID = ws
        sheet.finish(ok: tr("common.create")) { [weak self, weak sheet] in
            Task {
                do {
                    try await API.call("POST", "/api/admin/users", body: ["username": JSON(user.stringValue), "display_name": JSON(name.stringValue), "password": JSON(pw.stringValue),
                                                                          "role": JSON(admin.state == .on ? "admin" : "member")], ws: wsID)
                    sheet?.close()
                    self?.reload()
                } catch { sheet?.message.show(errorText(error)) }
            }
        }
        sheet.present(in: view.window)
    }
}

// MARK: - 系统设置

final class AdminSystemPage: PrefsPage {
    private var s: JSON = .null
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                do { self.s = try await self.get("/api/admin/settings")["settings"] } catch { Toast.error(error, in: self.view.window) }
                self.loaded = true
            }
            return
        }
        guard s.isObject else { return }
        section(tr("settings.system"))
        row(tr("setup.siteName"), field(s["site_name"].str, width: 280) { [weak self] in self?.s["site_name"] = JSON($0) })
        for (k, l) in [("allow_registration", "allowRegistration"), ("require_mfa", "requireMfa"), ("public_sharing", "publicSharing")] {
            row(tr("settings." + l), tip: tr("settings." + l + "Tip"), toggle(s[k].boolValue) { [weak self] in self?.s[k] = JSON($0) })
        }
        for (k, l) in [("session_idle_days", "sessionIdle"), ("session_max_days", "sessionMax"), ("max_upload_mb", "maxUpload"), ("trash_retain_days", "trashRetain"), ("history_retain_days", "historyRetain")] {
            row(tr("settings." + l), number(s[k].intValue) { [weak self] in self?.s[k] = JSON($0) })
        }
        section(tr("settings.webSearch"), tip: tr("settings.webSearchTip"))
        let prov = s["web_search"]["provider"].str
        row(tr("settings.searchProvider"), popup([("", tr("common.none")), ("searxng", "SearXNG"), ("tavily", "Tavily"), ("bocha", tr("settings.bocha"))], selected: prov) { [weak self] v in
            self?.s["web_search"]["provider"] = JSON(v)
            self?.rebuild()
        })
        if prov == "searxng" { row("SearXNG URL", field(s["web_search"]["url"].str, width: 300, placeholder: "http://192.168.1.10:8080") { [weak self] in self?.s["web_search"]["url"] = JSON($0) }) }
        if prov == "tavily" || prov == "bocha" { row("API Key", field(s["web_search"]["api_key"].str, width: 300, secure: true) { [weak self] in self?.s["web_search"]["api_key"] = JSON($0) }) }
        buttons([primary(tr("common.save")) { [weak self] in
            guard let self else { return }
            self.run(tr("common.saved")) { self.s = try await self.put("/api/admin/settings", self.s)["settings"] }
        }])
    }
}

// MARK: - 模型（服务器的 OpenCode Go 供应商）

final class AdminAIPage: PrefsPage {
    private var data: JSON = .null
    private var key = ""
    private var enabled = true
    private var def = ""
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                do {
                    self.data = try await self.get("/api/admin/ai")
                    self.enabled = self.data["provider"]["enabled"].bool ?? true
                    self.def = self.data["default_model"].str
                } catch { Toast.error(error, in: self.view.window) }
                self.loaded = true
            }
            return
        }
        let chat = data["models"].arrayValue.filter { $0["type"].str == "chat" }
        section("OpenCode Go", tip: tr("settings.opencodeTip"))
        row("API Key", field("", width: 300, secure: true, placeholder: data["provider"]["has_key"].boolValue ? tr("settings.keySet") : "oc_…") { [weak self] in self?.key = $0 })
        row(tr("common.enabled"), toggle(enabled) { [weak self] in self?.enabled = $0 })
        row(tr("settings.defaultModel"), popup([("", tr("settings.autoPick"))] + chat.map { ($0["id"].str, $0["name"].str) }, selected: def) { [weak self] in self?.def = $0 })
        if !data["error"].str.isEmpty { note(data["error"].str, color: Palette.color("danger")) } else if !chat.isEmpty { note(tr("settings.modelsAvailable", ["n": String(chat.count)]), color: Palette.color("success")) }
        buttons([primary(tr("common.save")) { [weak self] in
            guard let self else { return }
            self.run(tr("common.saved")) {
                self.data = try await self.put("/api/admin/ai", ["api_key": JSON(self.key), "enabled": JSON(self.enabled), "default_model": JSON(self.def)])
                self.key = ""
                self.rebuild()
            }
        }])
    }
}

// MARK: - 审计日志

final class AdminAuditPage: PrefsPage {
    private var logs: [JSON] = []
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.logs = (try? await self.get("/api/admin/audit", ["limit": "300"]))?["logs"].arrayValue ?? []
                if Users.names.isEmpty, self.ws == Workspaces.shared.activeID { await Users.load() }
                self.loaded = true
            }
            return
        }
        section(tr("settings.audit"))
        let g = NSGridView(views: logs.map { l -> [NSView] in
            let a = l["action"].str
            let key = "audit." + a.replacingOccurrences(of: ".", with: "_")
            let label = L10n.has(key) ? tr(key) : a
            return [NSTextField.label(Fmt.time(l["ts"].double ?? 0), font: Theme.mono(11.5), color: Palette.color("text-3")),
                    NSTextField.label(l["user_id"].str.isEmpty ? "—" : (Users.name(l["user_id"].str).isEmpty ? l["user_id"].str : Users.name(l["user_id"].str)), font: Theme.font(12.5)),
                    NSTextField.label(label, font: Theme.font(12.5), color: a.contains("failed") ? Palette.color("danger") : .labelColor),
                    NSTextField.label(l["ip"].str, font: Theme.mono(11.5), color: Palette.color("text-3"))]
        })
        g.rowSpacing = 6
        g.columnSpacing = 14
        add(g)
    }
}

// MARK: - 运行状态

final class AdminStatusPage: PrefsPage {
    private var st: JSON = .null
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                do { self.st = try await self.get("/api/admin/status") } catch { Toast.error(error, in: self.view.window) }
                self.loaded = true
            }
            return
        }
        guard st.isObject else { return }
        func val(_ s: String, mono: Bool = false) -> NSTextField {
            let l = NSTextField.label(s, font: mono ? Theme.mono(12) : Theme.font, color: .secondaryLabelColor)
            l.isSelectable = true
            l.lineBreakMode = .byTruncatingMiddle
            l.widthAnchor.constraint(lessThanOrEqualToConstant: 400).isActive = true
            return l
        }
        let up = st["uptime_seconds"].intValue
        section(tr("settings.status"))
        row(tr("settings.version"), val(st["version"].str, mono: true))
        row(tr("settings.uptime"), val("\(up / 3600)h \((up % 3600) / 60)m"))
        row(tr("settings.memory"), val(Fmt.size(st["memory_bytes"].double ?? 0)))
        row(tr("settings.connections"), val(String(st["connections"].intValue)))
        row(tr("settings.platform"), val("\(st["os"].str)/\(st["arch"].str) · \(st["go"].str)"))
        let p = st["persist"]
        section(tr("settings.storage"), tip: tr("setup.dataDirTip"))
        row(tr("setup.dataDir"), val(p["data_dir"].str, mono: true))
        row(tr("settings.cacheDir"), val(p["cache_dir"].str, mono: true))
        row(tr("setup.engine"), val(p["engine"].str))
        row(tr("settings.lastSnapshot"), val(Fmt.time(p["snapshot_at"].double ?? 0)))
        row(tr("settings.journal"), val("\(p["journal_files"].intValue) · \(Fmt.size(p["journal_bytes"].double ?? 0))"))
        for w in p["warnings"].stringArray { note(w, color: Palette.color("warning")) }
        buttons([small(tr("settings.snapshotNow")) { [weak self] in
            guard let self else { return }
            self.run(tr("common.done")) { try await self.post("/api/admin/snapshot"); self.loaded = false; self.rebuild() }
        }])
    }
}
