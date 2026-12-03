import AppKit

// 工作区级设置页：文件与链接（仓库设置 §6.7）、日记与模板（§13.6）、智能体（§7.6）、工作区与同步（§9）、本机 MCP（§7.7）。

// MARK: - 文件与链接（vault.settings，对应 Obsidian「文件与链接」）

final class FilesPrefsPage: PrefsPage {
    private var info: JSON = .null
    private var conflicts: [JSON] = []
    private var recovery: [JSON] = []
    private var loaded = false
    private var s: JSON { info["settings"] }

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.info = (try? await Core.shared.call("vault.settings.get", ["ws": JSON(self.ws)])) ?? .null
                self.conflicts = (try? await Core.shared.call("vault.conflicts", ["ws": JSON(self.ws)]))?["files"].arrayValue ?? []
                self.recovery = (try? await Core.shared.call("vault.recovery", ["ws": JSON(self.ws)]))?["items"].arrayValue ?? []
                self.loaded = true
            }
            return
        }
        guard info.isObject else { note(tr("desktop.error.ws_closed")); return }
        let path = info["path"].str
        let p = NSTextField.label(path, font: Theme.mono(12), color: .secondaryLabelColor)
        p.lineBreakMode = .byTruncatingMiddle
        p.widthAnchor.constraint(lessThanOrEqualToConstant: 380).isActive = true
        row(tr("mac.prefs.vaultPath"), hstack([p, small(tr("desktop.vault.reveal.macos")) { NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)]) }], spacing: 8))

        section(tr("mac.prefs.links"))
        row(tr("desktop.vault.link_style"), tip: tr("mac.prefs.linkStyleTip"), choice("link_style", [("wikilink", tr("desktop.vault.link_wiki")), ("markdown", tr("desktop.vault.link_markdown"))]))
        row(tr("desktop.vault.link_path"), tip: tr("mac.prefs.linkPathTip"), choice("link_path", [("shortest", tr("desktop.vault.link_shortest")), ("relative", tr("desktop.vault.link_relative")), ("absolute", tr("desktop.vault.link_absolute"))]))
        row(tr("desktop.vault.update_links"), flag("update_links_on_rename"))
        row(tr("desktop.vault.folder_note"), tip: tr("mac.prefs.folderNoteTip"), choice("folder_note", [("sibling", tr("desktop.vault.folder_sibling")), ("inside", tr("desktop.vault.folder_inside"))]))
        row(tr("desktop.vault.new_note_location"), choice("new_note_location", [("current", tr("mac.prefs.newNoteCurrent")), ("root", tr("desktop.vault.att_root")), ("folder", tr("desktop.vault.att_folder"))]))
        if s["new_note_location"].str == "folder" { row(tr("mac.prefs.newNoteFolder"), text("new_note_folder")) }

        section(tr("mac.prefs.attachments"))
        row(tr("desktop.vault.attachment_location"), choice("attachment_location", [("subfolder", tr("desktop.vault.att_subfolder")), ("same", tr("desktop.vault.att_same")),
                                                                                    ("folder", tr("desktop.vault.att_folder")), ("root", tr("desktop.vault.att_root"))]))
        if s["attachment_location"].str == "folder" { row(tr("mac.prefs.attachmentFolder"), text("attachment_folder")) }
        if s["attachment_location"].str == "subfolder" { row(tr("mac.prefs.attachmentSubfolder"), text("attachment_subfolder")) }
        row(tr("desktop.vault.attachment_name"), choice("attachment_name", [("original", tr("desktop.vault.att_original")), ("timestamp", tr("desktop.vault.att_timestamp"))]))

        section(tr("mac.prefs.filesSection"))
        row(tr("desktop.vault.delete_to"), choice("delete_to", [("system_trash", tr("desktop.vault.delete_system")), ("vault_trash", tr("desktop.vault.delete_vault")), ("permanent", tr("desktop.vault.delete_permanent"))]))
        row(tr("desktop.vault.show_all_files"), tip: tr("mac.prefs.showAllFilesTip"), flag("show_all_files"))
        row(tr("desktop.vault.auto_write_id"), tip: tr("mac.prefs.autoWriteIDTip"), flag("auto_write_id"))
        row(tr("desktop.vault.line_ending"), choice("line_ending", [("lf", "LF (macOS / Linux)"), ("crlf", "CRLF (Windows)")]))
        add(hstack([NSTextField.label(tr("desktop.vault.excluded"), font: Theme.font), InfoButton(tr("mac.prefs.excludedTip"))], spacing: 4))
        add(textArea(s["excluded"].stringArray.joined(separator: "\n"), height: 70, placeholder: "归档/**\n*.bak") { [weak self] v in
            self?.debounced("excluded", JSON(v.split(separator: "\n").map { JSON(String($0).trimmingCharacters(in: .whitespaces)) }.filter { !$0.str.isEmpty }))
        })

        section(tr("desktop.vault.file_recovery"), tip: tr("mac.prefs.fileRecoveryTip"))
        row(tr("desktop.vault.file_recovery_interval"), number(s["file_recovery_minutes"].intValue) { [weak self] v in self?.debounced("file_recovery_minutes", JSON(max(1, v))) })
        row(tr("desktop.vault.file_recovery_keep"), number(s["file_recovery_keep_days"].intValue) { [weak self] v in self?.debounced("file_recovery_keep_days", JSON(max(1, v))) })
        if recovery.isEmpty { note(tr("mac.prefs.noRecovery")) }
        for it in recovery.prefix(60) {
            let reason = tr("mac.prefs.recovery." + it["reason"].str)
            listRow(icon: it["trashed"].boolValue ? "trash" : "history", NSTextField.label(it["title"].string ?? it["path"].str, font: Theme.font),
                    "\(reason) · \(Fmt.time(it["created_at"].double ?? 0))\(it["path"].str.isEmpty ? "" : " · " + it["path"].str)", [small(tr("mac.prefs.openHistory")) {
                        LemonNoteApp.delegate?.main?.workbench.openPage(it["page_id"].str, newTab: true)
                    }])
        }

        section(tr("desktop.vault.sync_conflicts"), tip: tr("desktop.vault.sync_conflicts_desc"))
        if conflicts.isEmpty { note(tr("mac.prefs.noConflicts")) }
        for f in conflicts {
            let path = f["path"].str
            listRow(icon: "file", NSTextField.label((path as NSString).lastPathComponent, font: Theme.font), "\(path) · \(Fmt.size(f["size"].double ?? 0)) · \(Fmt.time(f["mtime"].double ?? 0))", [
                small(tr("desktop.vault.open_external")) { [weak self] in
                    guard let root = self?.info["path"].str else { return }
                    NSWorkspace.shared.open(URL(fileURLWithPath: root).appendingPathComponent(path))
                },
                small(tr("desktop.vault.take_theirs")) { [weak self] in self?.resolve(path, "take_theirs") },
                small(tr("desktop.sync.discard")) { [weak self] in self?.resolve(path, "discard") },
            ])
        }
    }

    private var timers: [String: Debouncer] = [:]
    private func debounced(_ key: String, _ v: JSON) {
        let d = timers[key] ?? Debouncer(ms: 600)
        timers[key] = d
        d.call { [weak self] in self?.set(key, v, rebuild: false) }
    }

    private func set(_ key: String, _ v: JSON, rebuild: Bool) {
        var patch = JSONObject()
        patch[key] = v
        run { [weak self] in
            guard let self else { return }
            let r = try await Core.shared.call("vault.settings.set", ["ws": JSON(self.ws), "settings": .object(patch)])
            if r["settings"].isObject { self.info["settings"] = r["settings"] }
            if rebuild { self.rebuild() }
        }
    }

    private func choice(_ key: String, _ items: [(String, String)]) -> NSPopUpButton {
        popup(items, selected: s[key].str) { [weak self] v in self?.set(key, JSON(v), rebuild: true) }
    }

    private func flag(_ key: String) -> NSSwitch { toggle(s[key].boolValue) { [weak self] v in self?.set(key, JSON(v), rebuild: false) } }

    private func text(_ key: String) -> NSTextField { field(s[key].str, width: 240) { [weak self] v in self?.debounced(key, JSON(v)) } }

    private func resolve(_ path: String, _ action: String) {
        Task {
            if action == "discard", !(await Dialogs.confirm(tr("desktop.sync.discard"), message: path, danger: true, in: view.window)) { return }
            run { [weak self] in
                guard let self else { return }
                _ = try await Core.shared.call("vault.resolve_conflict", ["ws": JSON(self.ws), "path": JSON(path), "action": JSON(action)])
                self.loaded = false
                self.rebuild()
            }
        }
    }
}

// MARK: - 日记与模板（同网页版 NotesSection.vue：按空间保存）

final class NotesPrefsPage: PrefsPage {
    private var all: [JSON] = []
    private var space = ""
    private var daily: JSON = [:]
    private var tpl: JSON = [:]
    private var loaded = false
    private var titles: [String: String] = [:]

    private var canEdit: Bool {
        if ctx.isVault { return true }
        let role = all.first { $0["space"]["id"].str == space }?["role"].str ?? ""
        return roleAtLeast(role, "editor")
    }

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.all = (try? await self.get("/api/spaces"))?["spaces"].arrayValue ?? []
                if self.space.isEmpty { self.space = (self.ws == Workspaces.shared.activeID ? Workspaces.shared.session?.currentSpace : nil) ?? self.all.first?["space"]["id"].str ?? "" }
                await self.loadSettings()
                self.loaded = true
            }
            return
        }
        if all.count > 1 {
            section(tr("notes.space"))
            row(tr("notes.space"), popup(all.map { ($0["space"]["id"].str, $0["space"]["name"].str) }, selected: space) { [weak self] v in
                guard let self else { return }
                self.space = v
                Task { await self.loadSettings(); self.rebuild() }
            })
        }
        let now = Date()
        section(tr("notes.daily"), tip: tr("notes.dailyTip"))
        row(tr("notes.dailyFolder"), tip: tr("notes.dailyFolderTip"), pagePick(daily["parent_id"].str, empty: tr("notes.spaceRoot")) { [weak self] id in self?.daily["parent_id"] = JSON(id); self?.save() })
        let fmtPreview = NSTextField.label(MomentFormat.format(now, daily["format"].string ?? "YYYY-MM-DD"), font: Theme.smallFont, color: Palette.color("text-3"))
        row(tr("notes.dateFormat"), tip: tr("notes.formatTip"), hstack([fmtPreview, editable(field(daily["format"].string ?? "YYYY-MM-DD", width: 150, placeholder: "YYYY-MM-DD", mono: true) { [weak self] v in
            fmtPreview.stringValue = MomentFormat.format(now, v.isEmpty ? "YYYY-MM-DD" : v)
            self?.daily["format"] = JSON(v)
            self?.saveLater()
        })], spacing: 10))
        row(tr("notes.dailyTemplate"), pagePick(daily["template_id"].str, empty: tr("common.none")) { [weak self] id in self?.daily["template_id"] = JSON(id); self?.save() })
        row(tr("notes.openOnStart"), toggle(daily["open_on_start"].boolValue, enabled: canEdit) { [weak self] v in self?.daily["open_on_start"] = JSON(v); self?.save() })

        section(tr("notes.templates"), tip: tr("notes.templatesTip", ["vars": "{{title}}、{{date}}、{{time}}、{{date:YYYY-MM-DD}}"]))
        row(tr("notes.templateFolder"), pagePick(tpl["parent_id"].str, empty: tr("common.none")) { [weak self] id in self?.tpl["parent_id"] = JSON(id); self?.save() })
        let dPrev = NSTextField.label(MomentFormat.format(now, tpl["date_format"].string ?? "YYYY-MM-DD"), font: Theme.smallFont, color: Palette.color("text-3"))
        row(tr("notes.tplDate", ["v": "{{date}}"]), tip: tr("notes.formatTip"), hstack([dPrev, editable(field(tpl["date_format"].string ?? "YYYY-MM-DD", width: 150, placeholder: "YYYY-MM-DD", mono: true) { [weak self] v in
            dPrev.stringValue = MomentFormat.format(now, v.isEmpty ? "YYYY-MM-DD" : v)
            self?.tpl["date_format"] = JSON(v)
            self?.saveLater()
        })], spacing: 10))
        let tPrev = NSTextField.label(MomentFormat.format(now, tpl["time_format"].string ?? "HH:mm"), font: Theme.smallFont, color: Palette.color("text-3"))
        row(tr("notes.tplTime", ["v": "{{time}}"]), hstack([tPrev, editable(field(tpl["time_format"].string ?? "HH:mm", width: 150, placeholder: "HH:mm", mono: true) { [weak self] v in
            tPrev.stringValue = MomentFormat.format(now, v.isEmpty ? "HH:mm" : v)
            self?.tpl["time_format"] = JSON(v)
            self?.saveLater()
        })], spacing: 10))
    }

    private func editable(_ f: NSTextField) -> NSTextField { f.isEnabled = canEdit; return f }

    private func loadSettings() async {
        let q = ["space": space]
        daily = (try? await get("/api/daily/settings", q))?["settings"] ?? [:]
        tpl = (try? await get("/api/templates/settings", q))?["settings"] ?? [:]
        if !daily.isObject { daily = [:] }
        if !tpl.isObject { tpl = [:] }
        for id in [daily["parent_id"].str, daily["template_id"].str, tpl["parent_id"].str] where !id.isEmpty && titles[id] == nil {
            titles[id] = (try? await get("/api/pages/\(id)"))?["page"]["title"].str ?? id
        }
    }

    private func pagePick(_ id: String, empty: String, _ fn: @escaping (String) -> Void) -> NSView {
        let title = id.isEmpty ? empty : (titles[id].map { $0.isEmpty ? tr("common.untitled") : $0 } ?? id)
        let b = TextButton(title, icon: id.isEmpty ? "folder" : "file")
        let clear = GhostIconButton("close", size: 12, tooltip: tr("mac.common.clear")) { fn("") }
        clear.isHidden = id.isEmpty
        b.onClick = { [weak self, weak b] in
            guard let self, let b, self.canEdit else { return }
            PagePicker.show(from: b, rect: b.bounds) { pid in
                guard let pid else { return }
                self.titles[pid] = Workspaces.shared.session?.pages[pid]?.title
                fn(pid)
            }
        }
        return hstack([b, clear], spacing: 2)
    }

    private let saver = Debouncer(ms: 600)
    private func saveLater() { saver.call { [weak self] in self?.save(rebuild: false) } }

    private func save(rebuild: Bool = true) {
        guard canEdit else { return }
        let q = "?space=" + (space.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? "")
        run(tr("common.saved")) { [weak self] in
            guard let self else { return }
            try await self.put("/api/daily/settings" + q, ["parent_id": self.daily["parent_id"], "format": JSON(self.daily["format"].string ?? "YYYY-MM-DD"),
                                                           "template_id": self.daily["template_id"], "open_on_start": JSON(self.daily["open_on_start"].boolValue)])
            try await self.put("/api/templates/settings" + q, ["parent_id": self.tpl["parent_id"], "date_format": JSON(self.tpl["date_format"].string ?? "YYYY-MM-DD"),
                                                               "time_format": JSON(self.tpl["time_format"].string ?? "HH:mm")])
            // 本地仓库：同时写进 vault.json（§6.7 的 daily / templates，路径按核心解析）
            if self.ctx.isVault {
                _ = try? await Core.shared.call("vault.settings.set", ["ws": JSON(self.ws), "settings": [
                    "daily": ["format": JSON(self.daily["format"].string ?? "YYYY-MM-DD"), "open_on_start": JSON(self.daily["open_on_start"].boolValue)],
                    "templates": ["date_format": JSON(self.tpl["date_format"].string ?? "YYYY-MM-DD"), "time_format": JSON(self.tpl["time_format"].string ?? "HH:mm")]]])
            }
            if rebuild { self.rebuild() }
        }
    }
}

/// moment 风格日期格式的本地预览（核心按同一写法格式化，这里只用于设置页的预览）。
enum MomentFormat {
    static func format(_ d: Date, _ f: String) -> String {
        let zh = L10n.lang != "en"
        let cal = Calendar(identifier: .gregorian)
        let c = cal.dateComponents([.year, .month, .day, .hour, .minute, .second, .weekday, .weekOfYear, .quarter], from: d)
        let months = zh ? ["一月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "十一月", "十二月"]
            : ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"]
        let days = zh ? ["星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"] : ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"]
        let short = zh ? ["周日", "周一", "周二", "周三", "周四", "周五", "周六"] : ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
        let mins = zh ? ["日", "一", "二", "三", "四", "五", "六"] : ["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"]
        let y = c.year ?? 0, m = c.month ?? 1, dd = c.day ?? 1, h = c.hour ?? 0, mi = c.minute ?? 0, s = c.second ?? 0, wd = (c.weekday ?? 1) - 1
        let tokens: [(String, () -> String)] = [
            ("YYYY", { String(y) }), ("YY", { String(format: "%02d", y % 100) }),
            ("MMMM", { months[m - 1] }), ("MMM", { zh ? "\(m)月" : String(months[m - 1].prefix(3)) }), ("MM", { String(format: "%02d", m) }), ("M", { String(m) }),
            ("Do", { zh ? "\(dd)日" : "\(dd)" + Self.ordinal(dd) }), ("DD", { String(format: "%02d", dd) }), ("D", { String(dd) }),
            ("dddd", { days[wd] }), ("ddd", { short[wd] }), ("dd", { mins[wd] }),
            ("HH", { String(format: "%02d", h) }), ("H", { String(h) }), ("hh", { String(format: "%02d", h % 12 == 0 ? 12 : h % 12) }), ("h", { String(h % 12 == 0 ? 12 : h % 12) }),
            ("mm", { String(format: "%02d", mi) }), ("ss", { String(format: "%02d", s) }), ("A", { h < 12 ? (zh ? "上午" : "AM") : (zh ? "下午" : "PM") }),
            ("Q", { String(c.quarter ?? ((m - 1) / 3 + 1)) }), ("ww", { String(format: "%02d", c.weekOfYear ?? 0) }), ("W", { String(cal.component(.weekOfYear, from: d)) }),
        ]
        var out = ""
        var i = f.startIndex
        while i < f.endIndex {
            if f[i] == "[" , let close = f[i...].firstIndex(of: "]") {
                out += f[f.index(after: i)..<close]
                i = f.index(after: close)
                continue
            }
            var matched = false
            for (t, fn) in tokens where f[i...].hasPrefix(t) {
                out += fn()
                i = f.index(i, offsetBy: t.count)
                matched = true
                break
            }
            if !matched { out.append(f[i]); i = f.index(after: i) }
        }
        return out
    }

    private static func ordinal(_ n: Int) -> String {
        if (11...13).contains(n % 100) { return "th" }
        switch n % 10 { case 1: return "st"; case 2: return "nd"; case 3: return "rd"; default: return "th" }
    }
}

// MARK: - 智能体：个人指令；本地仓库另有模型与密钥（§7.6）

final class AgentPrefsPage: PrefsPage {
    private var instr = ""
    private var secret: JSON = .null
    private var ai: JSON = .null
    private var key = ""
    private var localOnly = true
    private var defModel = ""
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.instr = (try? await self.get("/api/agent/instructions"))?["instructions"].str ?? ""
                if self.ctx.isVault {
                    self.secret = (try? await Core.shared.call("vault.secret.get", ["ws": JSON(self.ws)])) ?? .null
                    self.localOnly = self.secret["has_key"].boolValue ? self.secret["local_only"].boolValue : true
                    self.ai = (try? await self.get("/api/admin/ai")) ?? .null
                    self.defModel = self.ai["default_model"].str
                }
                self.loaded = true
            }
            return
        }
        section(tr("settings.agentInstructions"), tip: tr("settings.agentInstructionsTip"))
        add(textArea(instr, height: 180, placeholder: tr("settings.agentInstructionsPh")) { [weak self] in self?.instr = $0 })
        buttons([primary(tr("common.save")) { [weak self] in
            guard let self else { return }
            self.run(tr("common.saved")) { try await self.put("/api/agent/instructions", ["instructions": JSON(self.instr)]) }
        }])
        guard ctx.isVault else {
            if ctx.isAdmin { note(tr("mac.prefs.agentAdminHint")) }
            return
        }
        // 本地仓库：模型供应商（同网页版管理员的模型页，本机所有者就是管理员）
        section("OpenCode Go", tip: tr("settings.opencodeTip"))
        row("API Key", field("", width: 300, secure: true, placeholder: secret["has_key"].boolValue ? tr("settings.keySet") : "oc_…") { [weak self] in self?.key = $0 })
        row(tr("desktop.agent.key_local"), tip: tr("desktop.agent.key_local_desc"), toggle(localOnly) { [weak self] in self?.localOnly = $0 })
        if !localOnly { note(tr("mac.prefs.keyInVaultWarn"), color: Palette.color("warning")) }
        let chat = ai["models"].arrayValue.filter { $0["type"].str == "chat" }
        row(tr("settings.defaultModel"), popup([("", tr("settings.autoPick"))] + chat.map { ($0["id"].str, $0["name"].str) }, selected: defModel) { [weak self] in self?.defModel = $0 })
        if !ai["error"].str.isEmpty { note(ai["error"].str, color: Palette.color("danger")) } else if !chat.isEmpty { note(tr("settings.modelsAvailable", ["n": String(chat.count)]), color: Palette.color("success")) }
        buttons([primary(tr("common.save")) { [weak self] in
            guard let self else { return }
            self.run(tr("common.saved")) {
                _ = try await Core.shared.call("vault.secret.set", ["ws": JSON(self.ws), "api_key": JSON(self.key), "local_only": JSON(self.localOnly), "enabled": true])
                _ = try? await self.put("/api/admin/ai", ["api_key": "", "enabled": true, "default_model": JSON(self.defModel)])
                self.key = ""
                self.loaded = false
                self.rebuild()
            }
        }])
    }
}

// MARK: - 工作区与同步（§9：同步状态、拒收列表、缓存方式；本地仓库：托管）

final class SyncPrefsPage: PrefsPage {
    private var status: JSON = .null
    private var issues: [JSON] = []
    private var loaded = false
    private var hooked = false
    private var w: WorkspaceInfo? { Workspaces.shared.items.first { $0.id == ws } }

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.status = (try? await Core.shared.call("sync.status", ["ws": JSON(self.ws)])) ?? .null
                self.issues = (try? await Core.shared.call("sync.issues", ["ws": JSON(self.ws)]))?["issues"].arrayValue ?? []
                self.loaded = true
            }
            return
        }
        guard let w else { return }
        if !hooked {
            hooked = true
            Workspaces.shared.syncChanged.on(self) { [weak self] p in
                guard let self, p["ws"].str == self.ws else { return }
                self.status = p
                self.loaded = true
                self.rebuild()
            }
        }
        section(tr("mac.prefs.workspace"))
        let nameField = field(w.name, width: 260) { _ in }
        row(tr("common.name"), hstack([nameField, small(tr("common.save")) { [weak self] in
            guard let self else { return }
            self.run(tr("common.saved")) { _ = try await Core.shared.call("ws.update", ["ws": JSON(self.ws), "name": JSON(nameField.stringValue)]); await Workspaces.shared.reload() }
        }], spacing: 8))
        row(tr("mac.prefs.wsKind"), NSTextField.label(w.isVault ? tr("desktop.ws.kind.vault") : tr("desktop.ws.kind.server") + " · " + w.url, font: Theme.font, color: .secondaryLabelColor))

        let synced = !w.isVault || w.isHosted
        if synced {
            section(tr("mac.prefs.syncSection"))
            let st = status["state"].str
            let stText: String
            switch st {
            case "syncing": stText = tr("desktop.sync.syncing")
            case "offline": stText = tr("desktop.server.offline")
            case "paused": stText = tr("desktop.sync.paused")
            case "error": stText = tr("desktop.sync.error") + (status["error"].str.isEmpty ? "" : "：" + status["error"].str)
            default: stText = tr("desktop.sync.synced")
            }
            row(tr("mac.prefs.syncState"), NSTextField.label(stText, font: Theme.font, color: st == "error" ? Palette.color("danger") : .labelColor))
            row(tr("desktop.sync.last"), NSTextField.label(status["last_sync_at"].double.map { $0 > 0 ? Fmt.relative($0) : "—" } ?? "—", font: Theme.font, color: .secondaryLabelColor))
            row(tr("desktop.sync.pending"), NSTextField.label(String(status["pending"].intValue), font: Theme.font, color: .secondaryLabelColor))
            let paused = st == "paused" || status["paused"].boolValue
            buttons([primary(tr("desktop.sync.now")) { [weak self] in self?.call("sync.now") },
                     small(paused ? tr("desktop.sync.resume") : tr("desktop.sync.pause")) { [weak self] in self?.call(paused ? "sync.resume" : "sync.pause") }])

            section(tr("desktop.sync.issues"), tip: tr("mac.prefs.issuesTip"))
            if issues.isEmpty { note(tr("mac.prefs.noIssues")) }
            for i in issues {
                listRow(icon: "warning", NSTextField.label(i["title"].string ?? i["row_id"].str, font: Theme.font),
                        "\(i["message"].string ?? i["code"].str) · \(Fmt.relative(i["created_at"].double ?? 0))", [
                            small(tr("desktop.sync.retry")) { [weak self] in self?.resolve(i, "retry") },
                            small(tr("desktop.sync.save_as_copy")) { [weak self] in self?.resolve(i, "save_as_copy") },
                            small(tr("desktop.sync.discard")) { [weak self] in self?.resolve(i, "discard_local") },
                        ])
            }
        }
        if !w.isVault {
            section(tr("desktop.server.cache_mode"))
            let mode = w.cacheMode.isEmpty ? "ondemand" : w.cacheMode
            row(tr("desktop.server.cache_mode"), tip: tr("desktop.server.cache_ondemand_desc") + "\n\n" + tr("desktop.server.cache_full_desc"),
                popup([("ondemand", tr("desktop.server.cache_ondemand")), ("full", tr("desktop.server.cache_full"))], selected: mode) { [weak self] v in self?.setCache(v) })
            if mode == "full" {
                let folder = w.raw["folder"].str
                row(tr("desktop.server.folder"), hstack([NSTextField.label(folder, font: Theme.mono(12), color: .secondaryLabelColor),
                                                        small(tr("desktop.vault.reveal.macos")) { NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: folder)]) }], spacing: 8))
            } else {
                let lim = w.raw["cache_limit_mb"].int ?? 2048
                row(tr("desktop.server.cache_limit"), popup([("512", "512 MB"), ("1024", "1 GB"), ("2048", "2 GB"), ("5120", "5 GB"), ("10240", "10 GB"), ("0", tr("desktop.server.unlimited"))],
                                                            selected: String(lim)) { [weak self] v in
                    guard let self else { return }
                    self.run { _ = try await Core.shared.call("ws.update", ["ws": JSON(self.ws), "cache_limit_mb": JSON(Int(v) ?? 0)]) }
                })
            }
        } else {
            section(tr("desktop.host.title"), tip: tr("desktop.host.desc"))
            if w.isHosted {
                row(tr("desktop.host.done"), NSTextField.label(w.raw["remote"]["url"].str, font: Theme.font, color: .secondaryLabelColor))
                buttons([small(tr("desktop.host.unhost")) { [weak self] in Task { await WorkspaceActions.unhost(w, window: self?.view.window); self?.loaded = false; self?.rebuild() } }])
                note(tr("desktop.host.unhost_desc"))
            } else {
                buttons([primary(tr("desktop.host.title")) { [weak self] in HostSheet.show(ws: w, in: self?.view.window) }])
            }
        }
        section(tr("mac.prefs.dangerZone"))
        buttons([small(tr("desktop.ws.remove")) { [weak self] in Task { await WorkspaceActions.remove(w, window: self?.view.window); self?.view.window?.close() } }])
    }

    override func teardown() {
        super.teardown()
        Workspaces.shared.syncChanged.off(self)
    }

    private func call(_ m: String) {
        run { [weak self] in
            guard let self else { return }
            let r = try await Core.shared.call(m, ["ws": JSON(self.ws)])
            if r["state"].isString { self.status = r }
            self.loaded = false
            self.rebuild()
        }
    }

    private func resolve(_ i: JSON, _ action: String) {
        Task {
            if action == "discard_local", !(await Dialogs.confirm(tr("desktop.sync.discard"), message: tr("desktop.sync.discard_confirm"), danger: true, in: view.window)) { return }
            run { [weak self] in
                guard let self else { return }
                _ = try await Core.shared.call("sync.resolve", ["ws": JSON(self.ws), "id": i["id"], "action": JSON(action)])
                self.loaded = false
                self.rebuild()
            }
        }
    }

    private func setCache(_ mode: String) {
        Task {
            var p: JSON = ["ws": JSON(ws), "cache_mode": JSON(mode)]
            if mode == "full" {
                let op = NSOpenPanel()
                op.canChooseDirectories = true
                op.canChooseFiles = false
                op.canCreateDirectories = true
                op.message = tr("desktop.server.cache_full_desc")
                guard op.runModal() == .OK, let u = op.url else { rebuild(); return }
                p["folder"] = JSON(u.path)
            }
            run { [weak self] in
                _ = try await Core.shared.call("ws.update", p)
                await Workspaces.shared.reload()
                self?.rebuild()
            }
        }
    }
}

// MARK: - 本机 MCP（§7.7）

final class MCPPrefsPage: PrefsPage {
    private var st: JSON = .null
    private var token = ""
    private var loaded = false

    override func build() {
        guard loaded else {
            load { [weak self] in
                guard let self else { return }
                self.st = (try? await Core.shared.call("mcp.status", ["ws": JSON(self.ws)])) ?? .null
                self.loaded = true
            }
            return
        }
        section(tr("desktop.mcp.title"), tip: tr("desktop.mcp.desc"))
        note(tr("desktop.mcp.desc"))
        row(tr("desktop.mcp.enable"), toggle(st["enabled"].boolValue) { [weak self] v in self?.set(v) })
        guard st["enabled"].boolValue else { return }
        row(tr("mac.prefs.mcpPort"), NSTextField.label(String(st["port"].intValue), font: Theme.mono(12.5), color: .secondaryLabelColor))
        add(copyable(st["url"].str))
        if !token.isEmpty {
            note(tr("desktop.mcp.token_once"), color: Palette.color("warning"))
            add(copyable(token))
        }
        for (k, t) in [("claude_code", "Claude Code"), ("cursor", "Cursor"), ("codex", "Codex")] where !st["snippets"][k].str.isEmpty {
            add(NSTextField.label(t, font: Theme.font(12.5, .medium), color: Palette.color("text-2")))
            add(copyable(st["snippets"][k].str))
        }
        buttons([small(tr("desktop.mcp.reset_token")) { [weak self] in
            guard let self else { return }
            Task {
                guard await Dialogs.confirm(tr("desktop.mcp.reset_token"), message: tr("mac.prefs.resetTokenMsg"), danger: true, in: self.view.window) else { return }
                self.run {
                    let r = try await Core.shared.call("mcp.reset_token", ["ws": JSON(self.ws)])
                    self.st = r
                    self.token = r["token"].str
                    self.rebuild()
                }
            }
        }])
    }

    private func set(_ on: Bool) {
        run { [weak self] in
            guard let self else { return }
            let r = try await Core.shared.call("mcp.set", ["ws": JSON(self.ws), "enabled": JSON(on)])
            self.st = r
            if !r["token"].str.isEmpty { self.token = r["token"].str }
            self.rebuild()
        }
    }
}
