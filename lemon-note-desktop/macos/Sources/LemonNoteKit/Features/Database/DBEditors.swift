import AppKit

/// 弹出编辑面板的公共外壳：内容是一个竖排的 NSStackView，关闭时回调。
class DBPopup: NSView {
    let stack = NSStackView()
    weak var panel: PopupPanel?
    var onClose: (() -> Void)?

    init(width: CGFloat) {
        super.init(frame: NSRect(x: 0, y: 0, width: width, height: 100))
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 6
        stack.edgeInsets = NSEdgeInsets(top: 10, left: 10, bottom: 10, right: 10)
        stack.translatesAutoresizingMaskIntoConstraints = false
        addSubview(stack)
        NSLayoutConstraint.activate([stack.topAnchor.constraint(equalTo: topAnchor), stack.leadingAnchor.constraint(equalTo: leadingAnchor),
                                     stack.trailingAnchor.constraint(equalTo: trailingAnchor)])
    }
    required init?(coder: NSCoder) { fatalError() }

    func addRow(_ v: NSView) {
        stack.addArrangedSubview(v)
        v.translatesAutoresizingMaskIntoConstraints = false
        v.widthAnchor.constraint(equalTo: stack.widthAnchor, constant: -20).isActive = true
    }

    func present(from view: NSView, rect: NSRect, focus: NSView? = nil) {
        layoutSubtreeIfNeeded()
        let h = min(520, max(60, stack.fittingSize.height))
        setFrameSize(NSSize(width: frame.width, height: h))
        let p = PopupPanel(content: self, size: frame.size)
        p.onClose = { [weak self] in self?.onClose?() }
        panel = p
        p.show(below: rect, of: view)
        if let f = focus { p.makeFirstResponder(f) }
    }

    func resizeToFit() {
        layoutSubtreeIfNeeded()
        guard let p = panel else { return }
        let h = min(520, max(60, stack.fittingSize.height))
        var f = p.frame
        f.origin.y += f.height - h
        f.size.height = h
        p.setFrame(f, display: true)
    }

    func close() { panel?.dismiss() }
}

/// 单元格编辑（同网页版 CellEditor.vue）：文本 / 数字 / 网址 / 邮箱 / 电话、单选 / 状态 / 多选（可搜索、新建选项）、日期（含结束）、人员、关联、文件。
final class CellEditor: DBPopup, NSTextFieldDelegate {
    let db: DBModel
    var row: JSON
    let prop: JSON
    private let field = NSTextField.input("")
    private var optionList = PickListView()
    private var relSeq = 0

    static func show(db: DBModel, row: JSON, prop: JSON, from view: NSView, rect: NSRect) {
        let e = CellEditor(db: db, row: row, prop: prop)
        e.present(from: view, rect: rect, focus: e.field)
    }

    init(db: DBModel, row: JSON, prop: JSON) {
        self.db = db
        self.row = row
        self.prop = prop
        super.init(width: 300)
        build()
    }
    required init?(coder: NSCoder) { fatalError() }

    private var pid: String { prop["id"].str }
    private var value: JSON { DBValue.raw(prop, row) }

    private func build() {
        let t = prop["type"].str
        field.delegate = self
        switch t {
        case "select", "status", "multi_select", "person", "relation":
            field.placeholderString = t == "relation" || t == "person" ? tr("common.search") : tr("db.searchOrCreate")
            addRow(field)
            optionList.list.onPick = { [weak self] it in self?.pick(it) }
            optionList.translatesAutoresizingMaskIntoConstraints = false
            optionList.heightAnchor.constraint(equalToConstant: 260).isActive = true
            addRow(optionList)
            refreshOptions()
        case "date":
            let picker = NSDatePicker()
            picker.datePickerStyle = .clockAndCalendar
            picker.datePickerElements = .yearMonthDay
            let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
            let cur = value.string ?? value["start"].str
            picker.dateValue = f.date(from: String(cur.prefix(10))) ?? Date()
            let t2 = ClosureTarget { [weak self, weak picker] in
                guard let self, let picker else { return }
                var v: JSON = self.value.isObject ? self.value : [:]
                v["start"] = JSON(f.string(from: picker.dateValue))
                self.db.setProp(self.row["id"].str, self.pid, v)
            }
            objc_setAssociatedObject(picker, &FieldWatcher.key, t2, .OBJC_ASSOCIATION_RETAIN)
            picker.target = t2
            picker.action = #selector(ClosureTarget.fire(_:))
            addRow(picker)
            let end = NSTextField.input(value["end"].str, placeholder: tr("db.endDate") + "  YYYY-MM-DD")
            end.target = self
            end.action = #selector(endChanged(_:))
            addRow(end)
            addRow(Button(title: tr("common.remove")) { [weak self] in guard let self else { return }; self.db.setProp(self.row["id"].str, self.pid, .null); self.close() })
        case "files":
            for f in value.arrayValue {
                let row = hstack([NSTextField.label(f["name"].str, font: Theme.font(13)), spacer(), GhostIconButton("close", size: 12, tooltip: tr("common.remove")) { [weak self] in
                    guard let self else { return }
                    self.db.setProp(self.row["id"].str, self.pid, JSON(self.value.arrayValue.filter { $0 != f }))
                    self.close()
                }])
                addRow(row)
            }
            addRow(Button(title: tr("mac.db.addFile")) { [weak self] in
                guard let self else { return }
                let p = NSOpenPanel()
                p.allowsMultipleSelection = true
                guard p.runModal() == .OK else { return }
                Task {
                    var list = self.value.arrayValue
                    for u in p.urls { if let f = try? await API.upload(u.path, page: self.row["id"].str) { list.append(["id": f["id"], "name": f["name"], "src": JSON("lemon://file/" + f["id"].str)]) } }
                    self.db.setProp(self.row["id"].str, self.pid, .array(list))
                    self.close()
                }
            })
        default:
            field.stringValue = t == "title" ? row["title"].str : (t == "number" ? (value.isNull ? "" : JSON.formatNumber(value.double ?? 0)) : value.str)
            field.target = self
            field.action = #selector(commitText)
            addRow(field)
        }
    }

    @objc private func commitText() {
        let s = field.stringValue
        let v: JSON
        switch prop["type"].str {
        case "number": v = s.isEmpty ? .null : (Double(s).map { JSON($0) } ?? .null)
        default: v = JSON(s)
        }
        if v != value { db.setProp(row["id"].str, pid, v) }
        close()
    }

    @objc private func endChanged(_ f: NSTextField) {
        var v: JSON = value.isObject ? value : ["start": JSON(value.str)]
        v["end"] = f.stringValue.isEmpty ? .null : JSON(f.stringValue)
        db.setProp(row["id"].str, pid, v)
    }

    func controlTextDidChange(_ obj: Notification) {
        if ["select", "status", "multi_select", "person", "relation"].contains(prop["type"].str) { refreshOptions() }
    }

    func control(_ control: NSControl, textView: NSTextView, doCommandBy sel: Selector) -> Bool {
        guard ["select", "status", "multi_select", "person", "relation"].contains(prop["type"].str) else {
            if sel == #selector(NSResponder.cancelOperation(_:)) { close(); return true }
            return false
        }
        switch sel {
        case #selector(NSResponder.moveDown(_:)): optionList.list.move(1); return true
        case #selector(NSResponder.moveUp(_:)): optionList.list.move(-1); return true
        case #selector(NSResponder.insertNewline(_:)): optionList.list.pickCurrent(); return true
        case #selector(NSResponder.cancelOperation(_:)): close(); return true
        default: return false
        }
    }

    private func refreshOptions() {
        let q = field.stringValue
        let t = prop["type"].str
        let selected: Set<String> = Set(value.isArray ? value.arrayValue.map { $0.str } : (value.isNull ? [] : [value.str]))
        switch t {
        case "person":
            Task {
                if !Users.loaded { await Users.load() }
                optionList.list.items = Users.names.sorted { $0.value < $1.value }.filter { q.isEmpty || $0.value.localizedCaseInsensitiveContains(q) }.map {
                    PickItem(id: $0.key, title: $0.value, subtitle: selected.contains($0.key) ? "✓" : "", icon: "user")
                }
                optionList.needsLayout = true
            }
        case "relation":
            relSeq += 1
            let my = relSeq
            let target = prop["database_id"].str
            Task {
                var items: [PickItem] = []
                if !target.isEmpty, let r = try? await API.post("/api/databases/\(target)/query", ["search": JSON(q), "limit": 50]) {
                    items = r["rows"].arrayValue.map { PickItem(id: $0["id"].str, title: $0["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"), subtitle: selected.contains($0["id"].str) ? "✓" : "", icon: $0["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "page") }
                }
                guard my == relSeq else { return }
                optionList.list.items = items
                optionList.needsLayout = true
            }
        default:
            var items = prop["options"].arrayValue.filter { q.isEmpty || $0["name"].str.localizedCaseInsensitiveContains(q) }.map {
                PickItem(id: $0["id"].str, title: $0["name"].str, subtitle: selected.contains($0["id"].str) ? "✓" : "", icon: "dot", payload: $0)
            }
            if !q.isEmpty && !prop["options"].arrayValue.contains(where: { $0["name"].str == q }) && db.canEdit {
                items.append(PickItem(id: "__new", title: tr("db.createOption", ["name": q]), icon: "plus"))
            }
            if !selected.isEmpty && t != "multi_select" { items.append(PickItem(id: "__clear", title: tr("common.remove"), icon: "close")) }
            optionList.list.items = items
            optionList.needsLayout = true
        }
    }

    private func pick(_ it: PickItem) {
        let t = prop["type"].str
        let rid = row["id"].str
        if it.id == "__clear" { db.setProp(rid, pid, .null); close(); return }
        if it.id == "__new" {
            // 新建选项：先改结构，再选上
            let name = field.stringValue
            let oid = "o" + String(ULID.make().suffix(6))
            let colors = Palette.colorNames
            var newOpt: JSON = ["id": JSON(oid), "name": JSON(name), "color": JSON(colors[prop["options"].arrayValue.count % colors.count])]
            if t == "status" { newOpt["group"] = "todo" }
            let schema = db.schema.map { p -> JSON in
                guard p["id"].str == pid else { return p }
                var x = p
                x["options"] = .array(p["options"].arrayValue + [newOpt])
                return x
            }
            Task {
                if await db.saveSchema(schema) {
                    db.setProp(rid, pid, t == "multi_select" ? JSON(value.arrayValue + [JSON(oid)]) : JSON(oid))
                }
                close()
            }
            return
        }
        switch t {
        case "multi_select", "person", "relation":
            var list = value.arrayValue.map { $0.str }
            if list.contains(it.id) { list.removeAll { $0 == it.id } } else { list.append(it.id) }
            db.setProp(rid, pid, JSON(list))
            row["props"][pid] = JSON(list)
            refreshOptions()
        default:
            db.setProp(rid, pid, JSON(it.id))
            close()
        }
    }
}

/// 属性设置（同网页版 PropertyEditor.vue）：名称、类型、选项、数字格式、公式、关联、汇总、编号前缀。
final class PropertyEditor: DBPopup {
    let db: DBModel
    private var draft: JSON
    private let isNew: Bool
    private let name = NSTextField.input("")
    private var dynamic: [NSView] = []

    static func show(db: DBModel, propID: String?, from view: NSView, rect: NSRect) {
        let e = PropertyEditor(db: db, propID: propID)
        e.present(from: view, rect: rect, focus: e.name)
    }

    init(db: DBModel, propID: String?) {
        self.db = db
        if let id = propID, let p = db.prop(id) { draft = p; isNew = false } else {
            draft = ["id": JSON("p" + String(ULID.make().suffix(6))), "name": "", "type": "text"]
            isNew = true
        }
        super.init(width: 320)
        name.stringValue = draft["name"].str
        name.placeholderString = tr("db.property")
        addRow(NSTextField.label(isNew ? tr("db.newProperty") : tr("db.editProperty"), font: Theme.font(13, .semibold)))
        addRow(name)
        rebuildDynamic()
    }
    required init?(coder: NSCoder) { fatalError() }

    private func rebuildDynamic() {
        dynamic.forEach { $0.removeFromSuperview() }
        dynamic = []
        func add(_ v: NSView) { addRow(v); dynamic.append(v) }
        let t = draft["type"].str
        if t != "title" {
            let pop = NSPopUpButton()
            for ty in DBValue.propTypes {
                pop.addItem(withTitle: tr("db.types." + ty))
                pop.lastItem?.representedObject = ty
                pop.lastItem?.image = Icons.image(DBValue.typeIcons[ty] ?? "text", size: 14)
            }
            if let i = DBValue.propTypes.firstIndex(of: t) { pop.selectItem(at: i) }
            let tg = ClosureTarget { [weak self, weak pop] in
                guard let self, let ty = pop?.selectedItem?.representedObject as? String else { return }
                self.draft["type"] = JSON(ty)
                self.rebuildDynamic()
            }
            objc_setAssociatedObject(pop, &FieldWatcher.key, tg, .OBJC_ASSOCIATION_RETAIN)
            pop.target = tg
            pop.action = #selector(ClosureTarget.fire(_:))
            add(hstack([NSTextField.label(tr("db.type"), font: Theme.font(12.5), color: Palette.color("text-2")), pop], spacing: 8))
        }
        switch t {
        case "select", "multi_select", "status":
            add(NSTextField.label(tr("db.options"), font: Theme.font(12.5), color: Palette.color("text-2")))
            for (i, o) in draft["options"].arrayValue.enumerated() {
                let f = NSTextField.input(o["name"].str)
                f.tag = i
                f.target = self
                f.action = #selector(optionRenamed(_:))
                let color = NSPopUpButton()
                for c in Palette.colorNames { color.addItem(withTitle: tr("colors." + c)); color.lastItem?.representedObject = c }
                color.selectItem(at: Palette.colorNames.firstIndex(of: o["color"].string ?? "gray") ?? 0)
                color.tag = i
                color.target = self
                color.action = #selector(optionColor(_:))
                color.controlSize = .small
                let del = GhostIconButton("close", size: 12, tooltip: tr("common.delete")) { [weak self] in
                    guard let self else { return }
                    var opts = self.draft["options"].arrayValue
                    opts.remove(at: i)
                    self.draft["options"] = .array(opts)
                    self.rebuildDynamic()
                }
                add(hstack([f, color, del], spacing: 4))
            }
            add(Button(title: tr("db.addOption")) { [weak self] in
                guard let self else { return }
                var opts = self.draft["options"].arrayValue
                var o: JSON = ["id": JSON("o" + String(ULID.make().suffix(6))), "name": JSON(tr("db.option") + " \(opts.count + 1)"), "color": JSON(Palette.colorNames[opts.count % 9])]
                if t == "status" { o["group"] = "todo" }
                opts.append(o)
                self.draft["options"] = .array(opts)
                self.rebuildDynamic()
            })
        case "number":
            let pop = NSPopUpButton()
            for f in ["number", "comma", "percent", "yuan", "dollar"] { pop.addItem(withTitle: tr("db.fmt." + f)); pop.lastItem?.representedObject = f }
            if let i = ["number", "comma", "percent", "yuan", "dollar"].firstIndex(of: draft["format"].string ?? "number") { pop.selectItem(at: i) }
            let tg = ClosureTarget { [weak self, weak pop] in self?.draft["format"] = JSON(pop?.selectedItem?.representedObject as? String ?? "number") }
            objc_setAssociatedObject(pop, &FieldWatcher.key, tg, .OBJC_ASSOCIATION_RETAIN)
            pop.target = tg; pop.action = #selector(ClosureTarget.fire(_:))
            add(hstack([NSTextField.label(tr("db.numberFormat"), font: Theme.font(12.5), color: Palette.color("text-2")), pop], spacing: 8))
        case "formula":
            let f = NSTextField.input(draft["expression"].str, placeholder: "prop(\"…\")")
            f.font = .monospacedSystemFont(ofSize: 12.5, weight: .regular)
            f.target = self
            f.action = #selector(exprChanged(_:))
            add(hstack([f, InfoButton(tr("db.formulaTip"))], spacing: 4))
        case "relation":
            let pop = NSPopUpButton()
            let dbs = Workspaces.shared.session?.pages.values.filter { $0.isDatabase && !$0.trashed }.sorted { $0.title < $1.title } ?? []
            for d in dbs { pop.addItem(withTitle: d.displayTitle); pop.lastItem?.representedObject = d.id }
            if let i = dbs.firstIndex(where: { $0.id == draft["database_id"].str }) { pop.selectItem(at: i) } else if let first = dbs.first { draft["database_id"] = JSON(first.id) }
            let tg = ClosureTarget { [weak self, weak pop] in self?.draft["database_id"] = JSON(pop?.selectedItem?.representedObject as? String ?? "") }
            objc_setAssociatedObject(pop, &FieldWatcher.key, tg, .OBJC_ASSOCIATION_RETAIN)
            pop.target = tg; pop.action = #selector(ClosureTarget.fire(_:))
            add(hstack([NSTextField.label(tr("db.relatedDb"), font: Theme.font(12.5), color: Palette.color("text-2")), pop], spacing: 8))
            let two = NSButton(checkboxWithTitle: tr("db.twoWay"), target: nil, action: nil)
            two.state = draft["two_way"].boolValue ? .on : .off
            let tg2 = ClosureTarget { [weak self, weak two] in self?.draft["two_way"] = JSON(two?.state == .on) }
            objc_setAssociatedObject(two, &FieldWatcher.key, tg2, .OBJC_ASSOCIATION_RETAIN)
            two.target = tg2; two.action = #selector(ClosureTarget.fire(_:))
            add(hstack([two, InfoButton(tr("db.twoWayTip"))], spacing: 4))
        case "rollup":
            let rel = NSPopUpButton()
            let rels = db.schema.filter { $0["type"].str == "relation" }
            for r in rels { rel.addItem(withTitle: r["name"].str); rel.lastItem?.representedObject = r["id"].str }
            if let i = rels.firstIndex(where: { $0["id"].str == draft["relation"].str }) { rel.selectItem(at: i) } else if let f = rels.first { draft["relation"] = f["id"] }
            let tgt = NSTextField.input(draft["target"].str, placeholder: tr("db.targetProp"))
            tgt.target = self; tgt.action = #selector(targetChanged(_:))
            let fn = NSPopUpButton()
            let fns = ["show_original", "count", "count_values", "unique", "empty", "not_empty", "percent_empty", "sum", "average", "median", "min", "max", "range", "earliest", "latest", "checked"]
            for f in fns { fn.addItem(withTitle: tr("db.fn." + f)); fn.lastItem?.representedObject = f }
            if let i = fns.firstIndex(of: draft["function"].string ?? "show_original") { fn.selectItem(at: i) }
            let tg = ClosureTarget { [weak self, weak rel, weak fn] in
                self?.draft["relation"] = JSON(rel?.selectedItem?.representedObject as? String ?? "")
                self?.draft["function"] = JSON(fn?.selectedItem?.representedObject as? String ?? "show_original")
            }
            objc_setAssociatedObject(rel, &FieldWatcher.key, tg, .OBJC_ASSOCIATION_RETAIN)
            for c in [rel, fn] { c.target = tg; c.action = #selector(ClosureTarget.fire(_:)) }
            add(hstack([NSTextField.label(tr("db.viaRelation"), font: Theme.font(12.5), color: Palette.color("text-2")), rel], spacing: 8))
            add(tgt)
            add(hstack([NSTextField.label(tr("db.calc"), font: Theme.font(12.5), color: Palette.color("text-2")), fn], spacing: 8))
        case "unique_id":
            let f = NSTextField.input(draft["prefix"].str, placeholder: tr("db.prefix"))
            f.target = self; f.action = #selector(prefixChanged(_:))
            add(f)
        default: break
        }
        var buttons: [NSView] = [Button(title: tr("common.save"), primary: true) { [weak self] in self?.save() }]
        if !isNew && draft["type"].str != "title" { buttons.append(Button(title: tr("db.deleteProperty")) { [weak self] in self?.remove() }) }
        add(hstack(buttons, spacing: 8))
        resizeToFit()
    }

    @objc private func optionRenamed(_ f: NSTextField) { var o = draft["options"].arrayValue; o[f.tag]["name"] = JSON(f.stringValue); draft["options"] = .array(o) }
    @objc private func optionColor(_ p: NSPopUpButton) { var o = draft["options"].arrayValue; o[p.tag]["color"] = JSON(p.selectedItem?.representedObject as? String ?? "gray"); draft["options"] = .array(o) }
    @objc private func exprChanged(_ f: NSTextField) { draft["expression"] = JSON(f.stringValue) }
    @objc private func targetChanged(_ f: NSTextField) { draft["target"] = JSON(f.stringValue) }
    @objc private func prefixChanged(_ f: NSTextField) { draft["prefix"] = JSON(f.stringValue) }

    private func save() {
        // 文本框可能还在编辑：取当前值
        window?.makeFirstResponder(nil)
        var d = draft
        d["name"] = JSON(name.stringValue.trimmingCharacters(in: .whitespaces).isEmpty ? tr("db.property") : name.stringValue)
        if d["type"].str == "status" && d["options"].arrayValue.isEmpty {
            d["options"] = [["id": JSON("o" + String(ULID.make().suffix(6))), "name": JSON(tr("db.todo")), "color": "gray", "group": "todo"],
                            ["id": JSON("o" + String(ULID.make().suffix(6))), "name": JSON(tr("db.doing")), "color": "blue", "group": "doing"],
                            ["id": JSON("o" + String(ULID.make().suffix(6))), "name": JSON(tr("db.done")), "color": "green", "group": "done"]]
        }
        var schema = db.schema
        if let i = schema.firstIndex(where: { $0["id"] == d["id"] }) { schema[i] = d } else { schema.append(d) }
        Task { if await db.saveSchema(schema) { close() } }
    }

    private func remove() {
        Task {
            guard await Dialogs.confirm(tr("db.deleteProperty"), message: draft["name"].str, danger: true) else { return }
            if await db.saveSchema(db.schema.filter { $0["id"] != draft["id"] }) { close() }
        }
    }
}

/// 筛选（同网页版 FilterEditor.vue）：与 / 或 条件列表。
final class FilterEditor: DBPopup {
    let db: DBModel
    static func show(db: DBModel, from view: NSView, rect: NSRect) { FilterEditor(db: db).present(from: view, rect: rect) }

    init(db: DBModel) {
        self.db = db
        super.init(width: 480)
        rebuild()
    }
    required init?(coder: NSCoder) { fatalError() }

    private var mode: String { db.config["filter"]["or"].isArray ? "or" : "and" }
    private var conds: [JSON] { db.config["filter"]["and"].array ?? db.config["filter"]["or"].arrayValue }

    static func ops(_ type: String) -> [String] {
        if ["number", "formula", "rollup"].contains(type) { return ["=", "!=", ">", "<", ">=", "<=", "is_empty", "is_not_empty"] }
        if ["date", "created_time", "last_edited_time"].contains(type) { return ["is", "before", "after", "on_or_before", "on_or_after", "is_empty", "is_not_empty"] }
        if ["select", "status"].contains(type) { return ["is", "is_not", "is_empty", "is_not_empty"] }
        if ["multi_select", "person", "relation", "files"].contains(type) { return ["contains", "not_contains", "is_empty", "is_not_empty"] }
        if type == "checkbox" { return ["is"] }
        return ["contains", "not_contains", "is", "is_not", "starts_with", "ends_with", "is_empty", "is_not_empty"]
    }

    private func save(_ list: [JSON], _ m: String? = nil) {
        let mm = m ?? mode
        db.updateView(["filter": list.isEmpty ? .null : [mm: .array(list)]])
        rebuild()
    }

    private func rebuild() {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let list = conds
        if list.isEmpty { addRow(NSTextField.label(tr("mac.db.noFilter"), font: Theme.font(13), color: Palette.color("text-3"))) }
        for (i, c) in list.enumerated() {
            var views: [NSView] = []
            if i == 1 {
                let m = NSPopUpButton()
                m.addItems(withTitles: [tr("db.and"), tr("db.or")])
                m.selectItem(at: mode == "or" ? 1 : 0)
                let tg = ClosureTarget { [weak self, weak m] in guard let self else { return }; self.save(self.conds, m?.indexOfSelectedItem == 1 ? "or" : "and") }
                objc_setAssociatedObject(m, &FieldWatcher.key, tg, .OBJC_ASSOCIATION_RETAIN)
                m.target = tg; m.action = #selector(ClosureTarget.fire(_:))
                m.controlSize = .small
                views.append(m)
            } else {
                views.append(NSTextField.label(i == 0 ? tr("db.where") : (mode == "or" ? tr("db.or") : tr("db.and")), font: Theme.font(12.5), color: Palette.color("text-2")))
            }
            let pp = NSPopUpButton()
            for p in db.schema { pp.addItem(withTitle: p["name"].str); pp.lastItem?.representedObject = p["id"].str }
            if let k = db.schema.firstIndex(where: { $0["id"].str == c["prop"].str }) { pp.selectItem(at: k) }
            let type = db.prop(c["prop"].str)?["type"].str ?? "text"
            let op = NSPopUpButton()
            let ops = Self.ops(type)
            for o in ops { op.addItem(withTitle: tr("db.ops." + o)); op.lastItem?.representedObject = o }
            if let k = ops.firstIndex(of: c["op"].str) { op.selectItem(at: k) }
            let val = NSTextField.input(c["value"].isString ? c["value"].str : c["value"].encoded() == "null" ? "" : c["value"].str, width: 110)
            val.isHidden = ["is_empty", "is_not_empty"].contains(c["op"].str)
            let tg = ClosureTarget { [weak self, weak pp, weak op, weak val] in
                guard let self else { return }
                var l = self.conds
                let np = pp?.selectedItem?.representedObject as? String ?? ""
                if np != l[i]["prop"].str { l[i]["prop"] = JSON(np); l[i]["op"] = JSON(Self.ops(self.db.prop(np)?["type"].str ?? "text")[0]); l[i]["value"] = "" } else {
                    l[i]["op"] = JSON(op?.selectedItem?.representedObject as? String ?? "is")
                    var v: JSON = JSON(val?.stringValue ?? "")
                    if type == "checkbox" { v = JSON(val?.stringValue == "true" || val?.stringValue == "1") }
                    if ["select", "status"].contains(type), let o = self.db.prop(np)?["options"].arrayValue.first(where: { $0["name"].str == val?.stringValue }) { v = o["id"] }
                    l[i]["value"] = v
                }
                self.save(l)
            }
            objc_setAssociatedObject(pp, &FieldWatcher.key, tg, .OBJC_ASSOCIATION_RETAIN)
            for c in [pp, op] as [NSControl] { c.target = tg; c.action = #selector(ClosureTarget.fire(_:)); (c as? NSPopUpButton)?.controlSize = .small }
            val.target = tg; val.action = #selector(ClosureTarget.fire(_:))
            let del = GhostIconButton("close", size: 12, tooltip: tr("common.delete")) { [weak self] in guard let self else { return }; var l = self.conds; l.remove(at: i); self.save(l) }
            views += [pp, op, val, del]
            addRow(hstack(views, spacing: 4))
        }
        if db.canEdit || true {
            addRow(Button(title: tr("db.addFilter")) { [weak self] in
                guard let self, let p = self.db.schema.first else { return }
                self.save(self.conds + [["prop": p["id"], "op": JSON(Self.ops(p["type"].str)[0]), "value": ""]])
            })
        }
        resizeToFit()
    }
}

/// 排序（同网页版 SortEditor.vue）。
final class SortEditor: DBPopup {
    let db: DBModel
    static func show(db: DBModel, from view: NSView, rect: NSRect) { SortEditor(db: db).present(from: view, rect: rect) }

    init(db: DBModel) {
        self.db = db
        super.init(width: 360)
        rebuild()
    }
    required init?(coder: NSCoder) { fatalError() }

    private func save(_ l: [JSON]) { db.updateView(["sorts": l.isEmpty ? .null : .array(l)]); rebuild() }

    private func rebuild() {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let list = db.config["sorts"].arrayValue
        for (i, s) in list.enumerated() {
            let pp = NSPopUpButton()
            for p in db.schema { pp.addItem(withTitle: p["name"].str); pp.lastItem?.representedObject = p["id"].str }
            if let k = db.schema.firstIndex(where: { $0["id"].str == s["prop"].str }) { pp.selectItem(at: k) }
            let dir = NSPopUpButton()
            dir.addItems(withTitles: [tr("db.asc"), tr("db.desc")])
            dir.selectItem(at: s["dir"].str == "desc" ? 1 : 0)
            let tg = ClosureTarget { [weak self, weak pp, weak dir] in
                guard let self else { return }
                var l = self.db.config["sorts"].arrayValue
                l[i] = ["prop": JSON(pp?.selectedItem?.representedObject as? String ?? ""), "dir": JSON(dir?.indexOfSelectedItem == 1 ? "desc" : "asc")]
                self.save(l)
            }
            objc_setAssociatedObject(pp, &FieldWatcher.key, tg, .OBJC_ASSOCIATION_RETAIN)
            for c in [pp, dir] { c.target = tg; c.action = #selector(ClosureTarget.fire(_:)); c.controlSize = .small }
            let del = GhostIconButton("close", size: 12, tooltip: tr("common.delete")) { [weak self] in guard let self else { return }; var l = self.db.config["sorts"].arrayValue; l.remove(at: i); self.save(l) }
            addRow(hstack([pp, dir, del], spacing: 4))
        }
        addRow(Button(title: tr("db.addSort")) { [weak self] in
            guard let self, let p = self.db.schema.first else { return }
            self.save(self.db.config["sorts"].arrayValue + [["prop": p["id"], "dir": "asc"]])
        })
        resizeToFit()
    }
}

/// 数据库行页面顶部的属性（同网页版 RowProps.vue）：每个属性一行，点值编辑。
final class RowPropsView: FlippedView {
    let db: DBModel
    let rowID: String
    let editable: Bool
    var onHeightChange: (() -> Void)?
    private var row: JSON = .null
    private var rows: [(JSON, NSRect)] = []
    private var hover: String?

    init(databaseID: String, rowID: String, editable: Bool) {
        db = DBModel(id: databaseID)
        self.rowID = rowID
        self.editable = editable
        super.init(frame: .zero)
        db.changed.on(self) { [weak self] in self?.refresh() }
        Task { await loadRow() }
    }
    required init?(coder: NSCoder) { fatalError() }

    func teardown() { db.teardown() }

    private func loadRow() async {
        await db.load()
        refresh()
    }

    private func refresh() {
        // 行数据：在查询结果里找；没有（被筛选掉）就单独取一次
        if let r = db.allRows.first(where: { $0["id"].str == rowID }) { row = r } else if row.isNull {
            Task {
                if let r = try? await API.post("/api/databases/\(db.id)/query", ["filter": ["and": [["prop": "id", "op": "is", "value": JSON(rowID)]]], "limit": 2000]),
                   let x = r["rows"].arrayValue.first(where: { $0["id"].str == rowID }) { row = x; needsDisplay = true }
            }
        }
        needsDisplay = true
        onHeightChange?()
    }

    func height(forWidth w: CGFloat) -> CGFloat { CGFloat(db.schema.filter { $0["type"].str != "title" }.count) * 34 + 8 }

    override func draw(_ dirtyRect: NSRect) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        rows = []
        var y: CGFloat = 0
        for p in db.schema where p["type"].str != "title" {
            let r = NSRect(x: 0, y: y, width: bounds.width, height: 34)
            Icons.draw(DBValue.typeIcons[p["type"].str] ?? "text", in: NSRect(x: 2, y: y + 10, width: 14, height: 14), color: Palette.color("text-3"), ctx: ctx)
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5), .foregroundColor: Palette.color("text-2"), .paragraphStyle: truncating]
            (p["name"].str as NSString).draw(in: NSRect(x: 24, y: y + 8, width: 140, height: 18), withAttributes: a)
            let vr = NSRect(x: 170, y: y + 2, width: bounds.width - 170, height: 30)
            if hover == p["id"].str && editable { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: vr, xRadius: 4, yRadius: 4).fill() }
            if !row.isNull {
                if DBValue.text(p, row).isEmpty && p["type"].str != "checkbox" {
                    let ea: [NSAttributedString.Key: Any] = [.font: Theme.font(13.5), .foregroundColor: Palette.color("text-3")]
                    (tr("db.empty") as NSString).draw(at: NSPoint(x: vr.minX + 8, y: y + 8), withAttributes: ea)
                } else { DBValue.draw(p, row, in: vr.insetBy(dx: 8, dy: 0)) }
            }
            rows.append((p, vr))
            y += 34
        }
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseMoved(with event: NSEvent) {
        let h = rows.first { $0.1.contains(convert(event.locationInWindow, from: nil)) }?.0["id"].str
        if h != hover { hover = h; needsDisplay = true }
    }
    override func mouseExited(with event: NSEvent) { hover = nil; needsDisplay = true }

    override func mouseDown(with event: NSEvent) {
        guard editable, !row.isNull, let (p, r) = rows.first(where: { $0.1.contains(convert(event.locationInWindow, from: nil)) }), !DBValue.computedTypes.contains(p["type"].str) else { return }
        if p["type"].str == "checkbox" { db.setProp(rowID, p["id"].str, JSON(!DBValue.raw(p, row).boolValue)); return }
        CellEditor.show(db: db, row: row, prop: p, from: self, rect: r)
    }
}
