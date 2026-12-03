import AppKit

// 备份（管理员）：同网页版 BackupSection.vue 与 backup/*（目标列表、新建 / 编辑目标、目标上的备份、运行详情、百度网盘授权）。

/// 备份目标类型与配置字段（与网页版 backup/kinds.ts、服务端 internal/backup/target 一致）。
enum BackupKinds {
    struct Field { let key: String; let type: String; var ph = ""; var def: JSON = .null; var optional = false; var tip = false }
    static let order = ["local", "s3", "cos", "oss", "webdav", "sftp", "baidu"]
    static let mask = "********"
    static let fields: [String: [Field]] = [
        "local": [Field(key: "path", type: "text", ph: "/mnt/nas/lemon-note-backup", tip: true)],
        "s3": [Field(key: "endpoint", type: "text", ph: "s3.amazonaws.com / minio.example.com:9000"), Field(key: "region", type: "text", ph: "us-east-1", optional: true),
               Field(key: "bucket", type: "text"), Field(key: "prefix", type: "text", ph: "lemon-note", optional: true), Field(key: "access_key", type: "text"),
               Field(key: "secret_key", type: "password"), Field(key: "use_ssl", type: "switch", def: true), Field(key: "path_style", type: "switch", def: false, tip: true)],
        "cos": [Field(key: "region", type: "text", ph: "ap-guangzhou"), Field(key: "bucket", type: "text", ph: "backup-1250000000"), Field(key: "prefix", type: "text", ph: "lemon-note", optional: true),
                Field(key: "secret_id", type: "text"), Field(key: "secret_key", type: "password")],
        "oss": [Field(key: "region", type: "text", ph: "cn-hangzhou"), Field(key: "bucket", type: "text"), Field(key: "prefix", type: "text", ph: "lemon-note", optional: true),
                Field(key: "access_key_id", type: "text"), Field(key: "access_key_secret", type: "password"), Field(key: "endpoint", type: "text", optional: true, tip: true),
                Field(key: "internal", type: "switch", def: false, tip: true)],
        "webdav": [Field(key: "url", type: "text", ph: "https://dav.jianguoyun.com/dav/"), Field(key: "username", type: "text"), Field(key: "password", type: "password"),
                   Field(key: "prefix", type: "text", ph: "lemon-note", optional: true)],
        "sftp": [Field(key: "host", type: "text"), Field(key: "port", type: "number", def: 22), Field(key: "username", type: "text"), Field(key: "password", type: "password", optional: true),
                 Field(key: "private_key", type: "textarea", optional: true, tip: true), Field(key: "passphrase", type: "password", optional: true),
                 Field(key: "path", type: "text", ph: "backup/lemon-note", optional: true), Field(key: "host_key_sha256", type: "text", optional: true, tip: true)],
        "baidu": [Field(key: "app_key", type: "text", tip: true), Field(key: "secret_key", type: "password"), Field(key: "app_name", type: "text", tip: true),
                  Field(key: "prefix", type: "text", ph: "lemon-note", optional: true)],
    ]
    static func defaults(_ kind: String) -> JSON {
        var o = JSONObject()
        for f in fields[kind] ?? [] { o[f.key] = f.def.isNull ? (f.type == "switch" ? false : f.type == "number" ? 0 : "") : f.def }
        return .object(o)
    }
    static func label(_ k: String) -> String { L10n.has("backup.f." + k) ? tr("backup.f." + k) : k }

    static func percent(_ p: JSON) -> Int {
        if p["bytes_total"].dbl > 0 { return min(100, Int(p["bytes_done"].dbl / p["bytes_total"].dbl * 100)) }
        if p["files_total"].dbl > 0 { return min(100, Int(p["files_done"].dbl / p["files_total"].dbl * 100)) }
        return 0
    }
}

final class AdminBackupPage: PrefsPage {
    private var targets: [JSON] = []
    private var runs: [JSON] = []
    private var loaded = false

    override func build() {
        guard loaded else {
            loadAll()
            return
        }
        section(tr("backup.targets"), tip: tr("backup.targetsTip"))
        if targets.isEmpty { note(tr("backup.noTargets")) }
        for x in targets {
            var badges = [tr("backup.kinds." + x["kind"].str), x["mode"].str == "mirror" ? tr("backup.modeMirror") : tr("backup.modeFull")]
            if x["encryption"]["enabled"].boolValue { badges.append(tr("backup.encrypted")) }
            if !x["enabled"].boolValue { badges.append(tr("backup.disabled")) }
            var sub = schedText(x["schedule"])
            if let at = x["last_run_at"].double, at > 0 { sub += " · " + tr("backup.status." + (x["last_status"].string ?? "success")) + " " + Fmt.relative(at) }
            if let n = x["next_run_at"].double, n > 0, x["enabled"].boolValue { sub += " · " + tr("backup.next", ["at": Fmt.time(n)]) }
            let runBtn = small(tr("backup.runNow")) { [weak self] in self?.runNow(x) }
            runBtn.isEnabled = x["running"].isNull
            let more = GhostIconButton("more", size: 15, tooltip: tr("common.more"))
            more.onClick = { [weak self, weak more] in
                guard let self, let more else { return }
                var items = [menuItem(tr("backup.test"), icon: "refresh") { [weak self] in self?.test(x) }]
                if x["kind"].str == "baidu" { items.append(menuItem(tr("backup.baiduAuth"), icon: "key") { [weak self] in self?.baidu(x["id"].str) }) }
                items.append(menuItem(x["enabled"].boolValue ? tr("backup.disable") : tr("backup.enable"), icon: x["enabled"].boolValue ? "eye-off" : "eye") { [weak self] in
                    guard let self else { return }
                    self.run { try await self.put("/api/admin/backup/targets/\(x["id"].str)", ["enabled": JSON(!x["enabled"].boolValue)]); self.loadAll() }
                })
                items.append(menuItem(tr("common.delete"), icon: "trash") { [weak self] in self?.remove(x) })
                NSMenu(items: items).popUp(positioning: nil, at: NSPoint(x: 0, y: more.bounds.maxY + 4), in: more)
            }
            listRow(icon: "cloud-up", titleWithBadges(x["name"].str, badges, dim: !x["enabled"].boolValue), sub, [
                runBtn, small(tr("backup.backups")) { [weak self] in self?.showList(x) },
                GhostIconButton("edit", size: 15, tooltip: tr("common.edit")) { [weak self] in self?.edit(x) }, more,
            ])
            if x["running"].isObject {
                let r = x["running"]
                let bar = NSProgressIndicator()
                bar.style = .bar
                bar.controlSize = .small
                bar.isIndeterminate = false
                bar.doubleValue = Double(BackupKinds.percent(r["progress"]))
                bar.widthAnchor.constraint(equalToConstant: 360).isActive = true
                add(hstack([NSTextField.label(r["progress"]["phase"].str, font: Theme.smallFont, color: .secondaryLabelColor), bar,
                            small("\(BackupKinds.percent(r["progress"]))%") { [weak self] in self?.showRun(r["id"].str) }], spacing: 10))
            }
        }
        buttons([primary(tr("backup.newTarget")) { [weak self] in self?.edit(nil) }])
        if !runs.isEmpty {
            section(tr("backup.recentRuns"))
            let g = NSGridView(views: runs.map { r -> [NSView] in
                let st = TextButton(tr("backup.status." + r["status"].str))
                st.onClick = { [weak self] in self?.showRun(r["id"].str) }
                return [NSTextField.label(Fmt.time(r["started_at"].double ?? 0), font: Theme.mono(11.5), color: Palette.color("text-3")),
                        NSTextField.label(r["target_name"].str, font: Theme.font(12.5)),
                        NSTextField.label(tr("backup.runKinds." + r["kind"].str), font: Theme.font(12.5)), st,
                        NSTextField.label(Fmt.size(r["bytes"].double ?? 0), font: Theme.font(12), color: Palette.color("text-3"))]
            })
            g.rowSpacing = 4
            g.columnSpacing = 14
            g.yPlacement = .center
            add(g)
        }
    }

    /// 加载目标与最近运行；有运行中的 2 秒后再刷，否则 15 秒
    private func loadAll() {
        load { [weak self] in
            guard let self else { return }
            do {
                self.targets = try await self.get("/api/admin/backup/targets")["targets"].arrayValue
                self.runs = try await self.get("/api/admin/backup/runs", ["limit": "20"])["runs"].arrayValue
            } catch { Toast.error(error, in: self.view.window) }
            self.loaded = true
            let busy = self.targets.contains { $0["running"].isObject } || self.runs.contains { $0["running"].boolValue }
            self.tasks.append(Task { [weak self] in
                try? await Task.sleep(nanoseconds: busy ? 2_000_000_000 : 15_000_000_000)
                guard !Task.isCancelled else { return }
                self?.loadAll()
            })
        }
    }

    private func schedText(_ s: JSON) -> String {
        switch s["kind"].str {
        case "hourly": return tr("backup.schHourly", ["n": String(s["every_hours"].intValue)])
        case "daily": return tr("backup.schDaily", ["at": s["at"].str])
        case "weekly": return tr("backup.schWeekly", ["days": s["weekdays"].arrayValue.map { tr("backup.wd.\($0.intValue)") }.joined(separator: " "), "at": s["at"].str])
        default: return tr("backup.sch.manual")
        }
    }

    private func runNow(_ x: JSON) {
        run { [weak self] in
            guard let self else { return }
            let r = try await self.post("/api/admin/backup/targets/\(x["id"].str)/run")
            self.showRun(r["run_id"].str)
        }
    }

    private func test(_ x: JSON) {
        Task {
            do {
                let r = try await post("/api/admin/backup/targets/\(x["id"].str)/test")
                if r["ok"].boolValue { Toast.success(tr("backup.testOk") + (r["warning"].str.isEmpty ? "" : "：" + r["warning"].str), in: view.window) } else {
                    Toast.show(r["host_key"].str.isEmpty ? r["error"].str : tr("backup.hostKey") + " " + r["host_key"].str, kind: "error", in: view.window)
                }
            } catch { Toast.error(error, in: view.window) }
        }
    }

    private func remove(_ x: JSON) {
        Task {
            guard await Dialogs.confirm(tr("backup.deleteTarget"), message: tr("backup.deleteTargetMsg", ["name": x["name"].str]), danger: true, in: view.window) else { return }
            run { [weak self] in try await self?.del("/api/admin/backup/targets/\(x["id"].str)"); self?.loadAll() }
        }
    }

    private func edit(_ x: JSON?) {
        BackupTargetEditor(ws: ws, target: x) { [weak self] saved in
            self?.loadAll()
            if x == nil, saved["kind"].str == "baidu" { self?.baidu(saved["id"].str) }
        }.present(in: view.window)
    }

    private func showList(_ x: JSON) { BackupListWindow(ws: ws, target: x) { [weak self] id in self?.showRun(id) }.present(over: view.window) }
    func showRun(_ id: String) { guard !id.isEmpty else { return }; BackupRunWindow(ws: ws, runID: id) { [weak self] in self?.loadAll() }.present(over: view.window) }
    private func baidu(_ id: String) { BaiduAuthWindow(ws: ws, targetID: id) { [weak self] in self?.loadAll() }.present(over: view.window) }
}

/// 新建 / 编辑备份目标
final class BackupTargetEditor: FormSheet {
    private let ws: String
    private let target: JSON?
    private let onSaved: (JSON) -> Void
    private var kind = "local"
    private var config: JSON = [:]
    private let name = NSTextField.input("", placeholder: tr("backup.namePh"))
    private let kindPop = NSPopUpButton()
    private let fieldsBox = NSStackView()
    private let mode = NSPopUpButton()
    private let sched = NSPopUpButton()
    private let hours = NSTextField.input("6")
    private let at = NSTextField.input("03:00")
    private var weekdays = Set<Int>([0])
    private let retKind = NSPopUpButton()
    private let keep = NSTextField.input("7"), daily = NSTextField.input("7"), weekly = NSTextField.input("4"), monthly = NSTextField.input("6"), volume = NSTextField.input("1024")
    private let enc = NSButton(checkboxWithTitle: tr("backup.encrypt"), target: nil, action: nil)
    private let encPw = NSTextField.input("", secure: true)
    private let enabled = NSButton(checkboxWithTitle: tr("backup.enabled"), target: nil, action: nil)
    private let testResult = NSTextField.label("", font: Theme.smallFont, color: .secondaryLabelColor)
    private var hostKey = ""
    private var hasPassword = false
    private var inputs: [String: NSView] = [:]

    init(ws: String, target: JSON?, onSaved: @escaping (JSON) -> Void) {
        self.ws = ws
        self.target = target
        self.onSaved = onSaved
        super.init(title: target == nil ? tr("backup.newTarget") : tr("backup.editTarget"), width: 600)
        if let x = target {
            name.stringValue = x["name"].str
            kind = x["kind"].str
            var c = BackupKinds.defaults(kind)
            if case .object(let o) = x["config"] { for k in o.keys { c[k] = o.dict[k] ?? .null } }
            config = c
            hasPassword = x["encryption"]["has_password"].boolValue
            enc.state = x["encryption"]["enabled"].boolValue ? .on : .off
            enabled.state = x["enabled"].boolValue ? .on : .off
            let s = x["schedule"]
            hours.stringValue = String(s["every_hours"].int ?? 6)
            at.stringValue = s["at"].string ?? "03:00"
            weekdays = Set(s["weekdays"].arrayValue.map { $0.intValue })
            let r = x["retention"]
            keep.stringValue = String(r["keep_last"].int ?? 7); daily.stringValue = String(r["daily"].int ?? 7); weekly.stringValue = String(r["weekly"].int ?? 4)
            monthly.stringValue = String(r["monthly"].int ?? 6); volume.stringValue = String(r["volume_mb"].int ?? 1024)
        } else {
            config = BackupKinds.defaults("local")
            enabled.state = .on
        }
        row(tr("common.name"), name)
        for k in BackupKinds.order { kindPop.addItem(withTitle: tr("backup.kinds." + k)); kindPop.lastItem?.representedObject = k }
        kindPop.selectItem(at: BackupKinds.order.firstIndex(of: kind) ?? 0)
        kindPop.isEnabled = target == nil
        kindPop.target = self
        kindPop.action = #selector(kindChanged)
        row(tr("backup.kind"), kindPop)
        fieldsBox.orientation = .vertical
        fieldsBox.alignment = .leading
        fieldsBox.spacing = 8
        add(fieldsBox)
        renderFields()
        add(hstack([Button(title: tr("backup.test")) { [weak self] in self?.runTest() }, testResult], spacing: 10))
        mode.addItems(withTitles: [tr("backup.modeFull"), tr("backup.modeMirror")])
        mode.selectItem(at: target?["mode"].str == "mirror" ? 1 : 0)
        row(tr("backup.mode"), mode, info: tr("backup.modeTip"))
        for k in ["manual", "hourly", "daily", "weekly"] { sched.addItem(withTitle: tr("backup.sch." + k)); sched.lastItem?.representedObject = k }
        sched.selectItem(at: ["manual", "hourly", "daily", "weekly"].firstIndex(of: target?["schedule"]["kind"].string ?? "daily") ?? 2)
        let days = [1, 2, 3, 4, 5, 6, 0].map { d -> NSButton in
            let b = NSButton(checkboxWithTitle: tr("backup.wd.\(d)"), target: nil, action: nil)
            b.state = weekdays.contains(d) ? .on : .off
            let t = ClosureTarget { [weak self, weak b] in if b?.state == .on { self?.weekdays.insert(d) } else { self?.weekdays.remove(d) } }
            objc_setAssociatedObject(b, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
            b.target = t
            b.action = #selector(ClosureTarget.fire(_:))
            return b
        }
        row(tr("backup.schedule"), hstack([sched, NSTextField.label(tr("backup.everyHours"), font: Theme.smallFont, color: .secondaryLabelColor), hours,
                                            NSTextField.label(tr("backup.at"), font: Theme.smallFont, color: .secondaryLabelColor), at], spacing: 6))
        add(hstack(days, spacing: 6))
        retKind.addItems(withTitles: [tr("backup.keepLast"), tr("backup.tiered")])
        retKind.selectItem(at: target?["retention"]["kind"].str == "tiered" ? 1 : 0)
        row(tr("backup.retention"), hstack([retKind, NSTextField.label(tr("backup.keepCount"), font: Theme.smallFont, color: .secondaryLabelColor), keep], spacing: 6))
        add(hstack([NSTextField.label(tr("backup.daily"), font: Theme.smallFont), daily, NSTextField.label(tr("backup.weekly"), font: Theme.smallFont), weekly,
                    NSTextField.label(tr("backup.monthly"), font: Theme.smallFont), monthly, NSTextField.label(tr("backup.volume"), font: Theme.smallFont), volume, InfoButton(tr("backup.volumeTip"))], spacing: 6))
        encPw.placeholderString = hasPassword ? tr("backup.passwordKeep") : tr("backup.passwordPh")
        add(hstack([enc, InfoButton(tr("backup.encryptTip")), encPw], spacing: 6))
        add(enabled)
        finish(ok: tr("common.save")) { [weak self] in self?.save() }
    }
    required init?(coder: NSCoder) { fatalError() }

    @objc private func kindChanged() {
        kind = (kindPop.selectedItem?.representedObject as? String) ?? "local"
        config = BackupKinds.defaults(kind)
        renderFields()
        window?.layoutIfNeeded()
    }

    private func renderFields() {
        fieldsBox.arrangedSubviews.forEach { $0.removeFromSuperview() }
        inputs.removeAll()
        for f in BackupKinds.fields[kind] ?? [] {
            var label: [NSView] = [NSTextField.label(BackupKinds.label(f.key) + (f.optional ? "（" + tr("common.optional") + "）" : ""), font: Theme.font(12.5, .medium), color: Palette.color("text-2"))]
            if f.tip { label.append(InfoButton(tr("backup.tip." + f.key))) }
            let v: NSView
            switch f.type {
            case "switch":
                let b = NSButton(checkboxWithTitle: BackupKinds.label(f.key), target: nil, action: nil)
                b.state = config[f.key].boolValue ? .on : .off
                v = b
                fieldsBox.addArrangedSubview(hstack([b] + (f.tip ? [InfoButton(tr("backup.tip." + f.key))] : []), spacing: 4))
                inputs[f.key] = b
                continue
            case "textarea":
                let sv = NSTextView.scrollableTextView()
                sv.borderType = .bezelBorder
                let tv = sv.documentView as! NSTextView
                tv.font = Theme.mono(11.5)
                tv.string = config[f.key].str
                sv.translatesAutoresizingMaskIntoConstraints = false
                sv.heightAnchor.constraint(equalToConstant: 64).isActive = true
                sv.widthAnchor.constraint(equalToConstant: 540).isActive = true
                v = sv
            default:
                let t = NSTextField.input(config[f.key].isString ? config[f.key].str : (config[f.key].isNull ? "" : String(config[f.key].intValue)), placeholder: f.ph, secure: f.type == "password", width: 540)
                v = t
            }
            inputs[f.key] = v
            fieldsBox.addArrangedSubview(vstack([hstack(label, spacing: 4), v], spacing: 4))
        }
    }

    private func readConfig() -> JSON {
        var c = config
        for f in BackupKinds.fields[kind] ?? [] {
            guard let v = inputs[f.key] else { continue }
            if let b = v as? NSButton { c[f.key] = JSON(b.state == .on) } else if let t = v as? NSTextField {
                c[f.key] = f.type == "number" ? JSON(Int(t.stringValue) ?? 0) : JSON(t.stringValue)
            } else if let sv = v as? NSScrollView, let tv = sv.documentView as? NSTextView { c[f.key] = JSON(tv.string) }
        }
        if !hostKey.isEmpty { c["host_key_sha256"] = JSON(hostKey) }
        return c
    }

    private func body() -> JSON {
        let sk = (sched.selectedItem?.representedObject as? String) ?? "daily"
        var s: JSON = ["kind": JSON(sk)]
        if sk == "hourly" { s["every_hours"] = JSON(Int(hours.stringValue) ?? 6) }
        if sk == "daily" || sk == "weekly" { s["at"] = JSON(at.stringValue.isEmpty ? "03:00" : at.stringValue) }
        if sk == "weekly" { s["weekdays"] = JSON((weekdays.isEmpty ? [0] : weekdays.sorted()).map { JSON($0) }) }
        return ["name": JSON(name.stringValue.trimmingCharacters(in: .whitespaces)), "kind": JSON(kind), "config": readConfig(), "mode": JSON(mode.indexOfSelectedItem == 1 ? "mirror" : "full"), "schedule": s,
                "retention": ["kind": JSON(retKind.indexOfSelectedItem == 1 ? "tiered" : "last"), "keep_last": JSON(Int(keep.stringValue) ?? 7), "daily": JSON(Int(daily.stringValue) ?? 7),
                              "weekly": JSON(Int(weekly.stringValue) ?? 4), "monthly": JSON(Int(monthly.stringValue) ?? 6), "volume_mb": JSON(Int(volume.stringValue) ?? 1024)],
                "encryption": ["enabled": JSON(enc.state == .on), "password": JSON(encPw.stringValue.isEmpty ? (hasPassword ? BackupKinds.mask : "") : encPw.stringValue)],
                "enabled": JSON(enabled.state == .on)]
    }

    private func runTest() {
        testResult.stringValue = "…"
        testResult.textColor = .secondaryLabelColor
        let b = body()
        Task {
            do {
                let r = try await API.call("POST", "/api/admin/backup/test", body: ["id": JSON(target?["id"].str ?? ""), "kind": JSON(kind), "config": b["config"]], ws: ws)
                if r["ok"].boolValue {
                    testResult.stringValue = tr("backup.testOk") + (r["warning"].str.isEmpty ? "" : " · " + r["warning"].str)
                    testResult.textColor = Palette.color("success")
                } else if !r["host_key"].str.isEmpty {
                    // SSH 主机指纹：确认信任后写进配置再测一次
                    let fp = r["host_key"].str
                    if await Dialogs.confirm(tr("backup.hostKey"), message: fp, ok: tr("backup.trust"), in: window) { hostKey = fp; runTest() } else { testResult.stringValue = tr("backup.hostKey") + " " + fp }
                } else {
                    testResult.stringValue = r["error"].str
                    testResult.textColor = Palette.color("danger")
                }
            } catch {
                testResult.stringValue = errorText(error)
                testResult.textColor = Palette.color("danger")
            }
        }
    }

    private func save() {
        guard !name.stringValue.trimmingCharacters(in: .whitespaces).isEmpty else { return }
        if enc.state == .on, !hasPassword, encPw.stringValue.count < 8 { message.show(tr("backup.passwordShort")); return }
        let b = body()
        Task {
            do {
                let r = target.map { _ in true } == true
                    ? try await API.call("PUT", "/api/admin/backup/targets/\(target!["id"].str)", body: b, ws: ws)
                    : try await API.call("POST", "/api/admin/backup/targets", body: b, ws: ws)
                close()
                Toast.success(tr("common.saved"))
                onSaved(r)
            } catch { message.show(errorText(error)) }
        }
    }
}

/// 目标上的备份列表：校验、恢复到新目录
final class BackupListWindow: PanelWindow {
    private let ws: String
    private let target: JSON
    private let onRun: (String) -> Void
    private let stack = NSStackView()
    private var pw = ""

    init(ws: String, target: JSON, onRun: @escaping (String) -> Void) {
        self.ws = ws
        self.target = target
        self.onRun = onRun
        super.init(title: tr("backup.backupsOf", ["name": target["name"].str]), size: NSSize(width: 680, height: 480))
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 10
        stack.edgeInsets = NSEdgeInsets(top: 18, left: 20, bottom: 18, right: 20)
        let sv = NSScrollView()
        let doc = FlippedView()
        doc.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([stack.topAnchor.constraint(equalTo: doc.topAnchor), stack.leadingAnchor.constraint(equalTo: doc.leadingAnchor), stack.trailingAnchor.constraint(equalTo: doc.trailingAnchor),
                                     stack.bottomAnchor.constraint(equalTo: doc.bottomAnchor)])
        doc.translatesAutoresizingMaskIntoConstraints = false
        sv.documentView = doc
        sv.hasVerticalScroller = true
        doc.widthAnchor.constraint(equalTo: sv.contentView.widthAnchor).isActive = true
        window?.contentView = sv
        Task { await load() }
    }
    required init?(coder: NSCoder) { fatalError() }

    private func load(password: String = "") async {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        stack.addArrangedSubview(spinner())
        var list: [JSON] = []
        var err = ""
        do {
            let path = "/api/admin/backup/targets/\(target["id"].str)/backups"
            list = (password.isEmpty ? try await API.call("GET", path, ws: ws) : try await API.call("POST", path, body: ["password": JSON(password)], ws: ws))["backups"].arrayValue
        } catch { err = errorText(error) }
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        if !err.isEmpty {
            stack.addArrangedSubview(NSTextField.wrapping(err, font: Theme.font, color: Palette.color("danger"), width: 620))
            let f = NSTextField.input("", placeholder: tr("backup.password"), secure: true, width: 220)
            stack.addArrangedSubview(hstack([f, Button(title: tr("backup.unlockList")) { [weak self] in self?.pw = f.stringValue; Task { await self?.load(password: f.stringValue) } }], spacing: 8))
        } else if list.isEmpty {
            stack.addArrangedSubview(NSTextField.label(tr("backup.noBackups"), font: Theme.font, color: .secondaryLabelColor))
        }
        for b in list {
            var badges = [b["mode"].str == "mirror" ? tr("backup.modeMirror") : tr("backup.modeFull")]
            if b["encrypted"].boolValue { badges.append(tr("backup.encrypted")) }
            if !b["current"].boolValue { badges.append(tr("backup.otherInstance", ["id": b["instance"].str])) }
            var sub = Fmt.time(b["created_at"].double ?? 0)
            if b["size"].dbl > 0 { sub += " · " + Fmt.size(b["size"].dbl) }
            if b["volumes"].intValue > 1 { sub += " · " + tr("backup.volumes", ["n": String(b["volumes"].intValue)]) }
            if !b["note"].str.isEmpty { sub += " · " + b["note"].str }
            var title: [NSView] = [NSTextField.label(b["name"].str, font: Theme.font)]
            title += badges.map { Badge($0) }
            let r = hstack([NSImageView(image: Icons.image(b["mode"].str == "mirror" ? "refresh" : "database", size: 17, color: Palette.color("text-3"))),
                            vstack([hstack(title, spacing: 6), NSTextField.label(sub, font: Theme.smallFont, color: Palette.color("text-3"))], spacing: 2), spacer(),
                            Button(title: tr("backup.verify")) { [weak self] in self?.verify(b) }, Button(title: tr("backup.restore")) { [weak self] in self?.restore(b) }], spacing: 10)
            r.translatesAutoresizingMaskIntoConstraints = false
            r.widthAnchor.constraint(equalToConstant: 636).isActive = true
            stack.addArrangedSubview(r)
        }
    }

    private func verify(_ b: JSON) {
        Task {
            do {
                let r = try await API.call("POST", "/api/admin/backup/targets/\(target["id"].str)/verify", body: ["backup": b["name"], "password": JSON(pw)], ws: ws)
                onRun(r["run_id"].str)
            } catch { Toast.error(error, in: window) }
        }
    }

    private func restore(_ b: JSON) {
        let a = NSAlert()
        a.messageText = tr("backup.restoreTitle", ["name": b["name"].str])
        a.informativeText = tr("backup.restoreTip")
        let to = NSTextField.input("", placeholder: tr("backup.restoreToPh"), width: 320)
        let p = NSTextField.input("", placeholder: tr("backup.password"), secure: true, width: 320)
        let v = vstack([NSTextField.label(tr("backup.restoreTo"), font: Theme.smallFont), to] + (b["encrypted"].boolValue ? [p] : []), spacing: 6)
        v.frame = NSRect(x: 0, y: 0, width: 320, height: b["encrypted"].boolValue ? 84 : 52)
        a.accessoryView = v
        a.addButton(withTitle: tr("backup.startRestore"))
        a.addButton(withTitle: tr("common.cancel"))
        Task {
            guard await Dialogs.run(a, in: window) == .alertFirstButtonReturn, !to.stringValue.trimmingCharacters(in: .whitespaces).isEmpty else { return }
            do {
                let r = try await API.call("POST", "/api/admin/backup/targets/\(target["id"].str)/restore",
                                           body: ["backup": b["name"], "to": JSON(to.stringValue.trimmingCharacters(in: .whitespaces)), "password": JSON(p.stringValue.isEmpty ? pw : p.stringValue)], ws: ws)
                onRun(r["run_id"].str)
            } catch { Toast.error(error, in: window) }
        }
    }
}

/// 一次运行（备份 / 校验 / 恢复）的进度、日志与结果；运行中每 1.5 秒刷新。
final class BackupRunWindow: PanelWindow {
    private let ws: String
    private let runID: String
    private let onFinished: () -> Void
    private let stack = NSStackView()
    private var poll: Task<Void, Never>?
    private var wasRunning = false

    init(ws: String, runID: String, onFinished: @escaping () -> Void) {
        self.ws = ws
        self.runID = runID
        self.onFinished = onFinished
        super.init(title: tr("backup.recentRuns"), size: NSSize(width: 640, height: 480))
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 10
        stack.edgeInsets = NSEdgeInsets(top: 18, left: 20, bottom: 18, right: 20)
        let sv = NSScrollView()
        let doc = FlippedView()
        doc.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([stack.topAnchor.constraint(equalTo: doc.topAnchor), stack.leadingAnchor.constraint(equalTo: doc.leadingAnchor), stack.trailingAnchor.constraint(equalTo: doc.trailingAnchor),
                                     stack.bottomAnchor.constraint(equalTo: doc.bottomAnchor)])
        doc.translatesAutoresizingMaskIntoConstraints = false
        sv.documentView = doc
        sv.hasVerticalScroller = true
        doc.widthAnchor.constraint(equalTo: sv.contentView.widthAnchor).isActive = true
        window?.contentView = sv
        poll = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                let running = await self.refresh()
                if !running { return }
                try? await Task.sleep(nanoseconds: 1_500_000_000)
            }
        }
    }
    required init?(coder: NSCoder) { fatalError() }

    override func windowWillClose(_ notification: Notification) {
        poll?.cancel()
        super.windowWillClose(notification)
    }

    private func refresh() async -> Bool {
        guard let run = try? await API.call("GET", "/api/admin/backup/runs/\(runID)", ws: ws) else { return false }
        window?.title = tr("backup.runKinds." + run["kind"].str) + " · " + run["target_name"].str
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        var meta = [tr("backup.status." + run["status"].str), Fmt.time(run["started_at"].double ?? 0)]
        if run["files"].intValue > 0 { meta.append("\(run["files"].intValue) \(tr("backup.files")) · \(Fmt.size(run["bytes"].dbl))") }
        stack.addArrangedSubview(NSTextField.label(meta.joined(separator: "   "), font: Theme.font))
        if run["running"].boolValue, run["progress"].isObject {
            let pct = BackupKinds.percent(run["progress"])
            let bar = NSProgressIndicator()
            bar.style = .bar
            bar.isIndeterminate = false
            bar.doubleValue = Double(pct)
            bar.widthAnchor.constraint(equalToConstant: 560).isActive = true
            stack.addArrangedSubview(NSTextField.label("\(run["progress"]["phase"].str)  \(pct)%", font: Theme.smallFont, color: .secondaryLabelColor))
            stack.addArrangedSubview(bar)
            stack.addArrangedSubview(Button(title: tr("backup.cancelRun")) { [weak self] in
                guard let self else { return }
                Task { _ = try? await API.call("POST", "/api/admin/backup/runs/\(self.runID)/cancel", ws: self.ws) }
            })
        }
        if !run["error"].str.isEmpty { stack.addArrangedSubview(NSTextField.wrapping(run["error"].str, font: Theme.font, color: Palette.color("danger"), width: 600)) }
        let res = run["result"]
        if res.isObject {
            if run["kind"].str == "restore", !res["hint"].str.isEmpty { stack.addArrangedSubview(NSTextField.wrapping(res["hint"].str + (res["dir"].str.isEmpty ? "" : "\n" + res["dir"].str), font: Theme.font, width: 600)) }
            if run["kind"].str == "verify" {
                stack.addArrangedSubview(NSTextField.label(res["ok"].boolValue ? tr("backup.verifyOk", ["n": String(res["files"].intValue)]) : tr("backup.verifyBad"), font: Theme.boldFont,
                                                           color: res["ok"].boolValue ? Palette.color("success") : Palette.color("danger")))
            }
            for p in res["problems"].stringArray + res["warnings"].stringArray { stack.addArrangedSubview(NSTextField.wrapping("· " + p, font: Theme.smallFont, width: 600)) }
        }
        if !run["log"].str.isEmpty {
            let l = NSTextField.wrapping(run["log"].str, font: Theme.mono(11), color: Palette.color("text-2"), width: 600)
            l.isSelectable = true
            stack.addArrangedSubview(l)
        }
        let running = run["running"].boolValue
        if wasRunning && !running { onFinished() }
        wasRunning = running
        return running
    }
}

/// 百度网盘设备码授权：显示用户码与二维码，按服务器给的间隔轮询。
final class BaiduAuthWindow: PanelWindow {
    private let ws: String
    private let targetID: String
    private let onAuthorized: () -> Void
    private let stack = NSStackView()
    private var poll: Task<Void, Never>?

    init(ws: String, targetID: String, onAuthorized: @escaping () -> Void) {
        self.ws = ws
        self.targetID = targetID
        self.onAuthorized = onAuthorized
        super.init(title: tr("backup.baiduAuth"), size: NSSize(width: 420, height: 420))
        stack.orientation = .vertical
        stack.alignment = .centerX
        stack.spacing = 12
        stack.edgeInsets = NSEdgeInsets(top: 20, left: 20, bottom: 20, right: 20)
        stack.addArrangedSubview(spinner())
        window?.contentView = stack
        poll = Task { [weak self] in await self?.start() }
    }
    required init?(coder: NSCoder) { fatalError() }

    override func windowWillClose(_ notification: Notification) {
        poll?.cancel()
        super.windowWillClose(notification)
    }

    private func show(_ views: [NSView]) {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        views.forEach { stack.addArrangedSubview($0) }
    }

    private func start() async {
        do {
            let dev = try await API.call("POST", "/api/admin/backup/targets/\(targetID)/baidu/device", ws: ws)
            var interval = max(3, dev["interval"].int ?? 5)
            let url = dev["verification_url"].str
            let link = url + (url.contains("?") ? "&" : "?") + "code=" + (dev["user_code"].str.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? "")
            var views: [NSView] = []
            if let q = try? await Core.shared.call("qr.encode", ["text": JSON(link)]) { views.append(QRView(q, side: 180)) }
            views.append(NSTextField.label(dev["user_code"].str, font: Theme.mono(22)))
            views.append(NSTextField.wrapping(tr("backup.baiduTip"), font: Theme.smallFont, color: .secondaryLabelColor, width: 360))
            views.append(TextButton(url, icon: "external-link") { if let u = URL(string: url) { NSWorkspace.shared.open(u) } })
            views.append(hstack([spinner(), NSTextField.label(tr("backup.baiduWaiting"), font: Theme.smallFont, color: .secondaryLabelColor)], spacing: 6))
            show(views)
            while !Task.isCancelled {
                try await Task.sleep(nanoseconds: UInt64(interval) * 1_000_000_000)
                let r = try await API.call("POST", "/api/admin/backup/targets/\(targetID)/baidu/poll", ws: ws)
                if r["status"].str == "authorized" {
                    show([NSImageView(image: Icons.image("check", size: 28, color: Palette.color("success"))), NSTextField.label(tr("backup.baiduOk"), font: Theme.boldFont)])
                    onAuthorized()
                    return
                }
                if r["slow_down"].boolValue { interval += 5 }
            }
        } catch is CancellationError {
        } catch {
            show([NSTextField.wrapping(errorText(error), font: Theme.font, color: Palette.color("danger"), width: 360)])
        }
    }
}
