import LemonNoteShared
import PhotosUI
import UIKit

/// 单元格编辑（网页版 CellEditor.vue）：文本 / 数字 / 网址 / 邮箱 / 电话、单选 / 多选 / 状态（可新建选项）、日期（可带结束日期）、
/// 人员、关联（搜索对方数据库的行）、文件（上传与移除）。
final class CellEditorViewController: UITableViewController, UISearchBarDelegate {
    private let model: DatabaseModel
    private var row: DbRow
    private let prop: DbProp
    private var query = ""
    private var relRows: [JSON] = []
    private let field = makeField(placeholder: "")
    private let startPicker = UIDatePicker()
    private let endPicker = UIDatePicker()
    private let endSwitch = UISwitch()

    init(model: DatabaseModel, row: DbRow, prop: DbProp) {
        self.model = model
        self.row = row
        self.prop = prop
        super.init(style: .insetGrouped)
    }

    required init?(coder: NSCoder) { fatalError() }

    private var kind: String {
        switch prop.type {
        case "title", "text", "url", "email", "phone", "number": return "text"
        case "select", "multi_select", "status": return "options"
        default: return prop.type
        }
    }

    private var raw: JSON { prop.type == "title" ? JSON(row.title) : row.props[prop.id] }
    private var selected: [String] { raw.array?.compactMap { $0.string } ?? (raw.string.map { [$0] } ?? []) }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = prop.name
        navigationItem.leftBarButtonItem = closeButton()
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        switch kind {
        case "text":
            navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("common.save"), primaryAction: UIAction { [weak self] _ in self?.saveText() })
            field.text = raw.isNull ? "" : (prop.type == "number" ? raw.double.map { CellText.number(JSON($0), "") } ?? "" : raw.str)
            field.keyboardType = prop.type == "number" ? .decimalPad : prop.type == "email" ? .emailAddress : prop.type == "url" ? .URL : prop.type == "phone" ? .phonePad : .default
            field.autocapitalizationType = prop.type == "title" || prop.type == "text" ? .sentences : .none
        case "options", "relation", "person":
            let sb = UISearchBar()
            sb.placeholder = kind == "options" ? tr("db.searchOrCreate") : tr("common.search")
            sb.delegate = self
            sb.sizeToFit()
            tableView.tableHeaderView = sb
            if prop.type == "relation" { searchRel() }
        case "date":
            for p in [startPicker, endPicker] { p.datePickerMode = .date; p.preferredDatePickerStyle = .inline }
            let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
            startPicker.date = f.date(from: String(raw["start"].str.prefix(10))) ?? Date()
            endPicker.date = f.date(from: String(raw["end"].str.prefix(10))) ?? startPicker.date
            endSwitch.isOn = !raw["end"].str.isEmpty
            navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("common.save"), primaryAction: UIAction { [weak self] _ in self?.saveDate() })
        default: break
        }
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        if kind == "text" { field.becomeFirstResponder() }
    }

    func searchBar(_ searchBar: UISearchBar, textDidChange searchText: String) {
        query = searchText
        if prop.type == "relation" { searchRel() } else { tableView.reloadData() }
    }

    func searchBarSearchButtonClicked(_ searchBar: UISearchBar) {
        if kind == "options" { if let o = options.first { pick(o["id"].str) } else { createOption() } }
    }

    private var options: [JSON] { prop.options.filter { query.isEmpty || $0["name"].str.lowercased().contains(query.lowercased()) } }
    private var users: [UserInfo] { (Session.current?.userList ?? []).filter { query.isEmpty || $0.displayName.lowercased().contains(query.lowercased()) || $0.username.contains(query.lowercased()) } }

    private func searchRel() {
        let target = prop.raw["database_id"].str
        guard !target.isEmpty, let s = Session.current else { return }
        let q = query
        Task {
            var body: JSON = ["limit": 30]
            if !q.isEmpty { body["search"] = JSON(q) }
            let r = try? await s.post("/api/databases/\(target)/query", body)
            relRows = r?["rows"].arrayValue ?? []
            tableView.reloadData()
        }
    }

    override func numberOfSections(in tableView: UITableView) -> Int { kind == "date" ? 3 : (kind == "files" ? 2 : 1) }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        switch kind {
        case "text": return 1
        case "options":
            let canCreate = !query.trimmingCharacters(in: .whitespaces).isEmpty && !prop.options.contains { $0["name"].str == query } && prop.type != "status"
            return options.count + (canCreate ? 1 : 0)
        case "person": return users.count
        case "relation": return relRows.count
        case "files": return section == 0 ? raw.arrayValue.count : 1
        case "date": return section == 1 ? 1 : 1
        default: return 1
        }
    }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        c.contentView.subviews.forEach { $0.removeFromSuperview() }
        var cfg = c.defaultContentConfiguration()
        c.accessoryType = .none
        switch kind {
        case "text":
            c.contentView.addSubview(field)
            field.pin(to: c.contentView, insets: UIEdgeInsets(top: 6, left: 8, bottom: 6, right: 8))
            return c
        case "options":
            if indexPath.row < options.count {
                let o = options[indexPath.row]
                cfg.attributedText = NSAttributedString(string: " \(o["name"].str) ", attributes: [.backgroundColor: Theme.shared.blockColor((o["color"].string ?? "gray") + "_background") ?? C.bgHover])
                c.accessoryType = selected.contains(o["id"].str) ? .checkmark : .none
            } else {
                cfg.text = tr("db.createOption", ["name": query])
                cfg.image = Icon.image("plus", size: 16)
            }
        case "person":
            let u = users[indexPath.row]
            cfg.text = u.displayName
            cfg.secondaryText = "@" + u.username
            c.accessoryType = selected.contains(u.id) ? .checkmark : .none
        case "relation":
            let r = relRows[indexPath.row]
            cfg.text = r["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")
            cfg.image = Icon.image("page", size: 16)
            c.accessoryType = selected.contains(r["id"].str) ? .checkmark : .none
        case "files":
            if indexPath.section == 0 {
                cfg.text = raw[indexPath.row]["name"].str
                cfg.image = Icon.image("paperclip", size: 16)
            } else {
                cfg.text = tr("editor.file")
                cfg.image = Icon.image("upload", size: 16)
                cfg.textProperties.color = C.accent
            }
        case "date":
            if indexPath.section == 0 {
                c.contentView.addSubview(startPicker)
                startPicker.pin(to: c.contentView)
                return c
            } else if indexPath.section == 1 {
                cfg.text = tr("db.endDate")
                endSwitch.addAction(UIAction { [weak self] _ in self?.tableView.reloadData() }, for: .valueChanged)
                c.accessoryView = endSwitch
            } else {
                if endSwitch.isOn {
                    c.contentView.addSubview(endPicker)
                    endPicker.pin(to: c.contentView)
                    return c
                }
                cfg.text = tr("common.remove")
                cfg.textProperties.color = C.danger
            }
        default:
            cfg.text = tr("db.computed")
        }
        c.contentConfiguration = cfg
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        switch kind {
        case "options":
            if indexPath.row < options.count { pick(options[indexPath.row]["id"].str) } else { createOption() }
        case "person": toggleList(users[indexPath.row].id)
        case "relation": toggleList(relRows[indexPath.row]["id"].str)
        case "files":
            if indexPath.section == 0 {
                var list = raw.arrayValue
                Task {
                    guard await Dialog.confirm(self, title: tr("common.remove"), message: list[indexPath.row]["name"].str, danger: true) else { return }
                    list.remove(at: indexPath.row)
                    await save(.array(list))
                }
            } else { addFile() }
        case "date":
            if indexPath.section == 2, !endSwitch.isOn { Task { await save(.null); dismiss(animated: true) } }
        default: break
        }
    }

    private func save(_ v: JSON) async {
        await model.setProp(row, prop.id, v)
        if prop.type == "title" { row.raw["title"] = v } else { row.raw["props"][prop.id] = v }
        tableView.reloadData()
    }

    private func saveText() {
        let t = (field.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let v: JSON = t.isEmpty ? .null : (prop.type == "number" ? (Double(t).map { JSON($0) } ?? .null) : JSON(t))
        Task { await save(v); dismiss(animated: true) }
    }

    private func saveDate() {
        let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
        var v: JSON = ["start": JSON(f.string(from: startPicker.date))]
        if endSwitch.isOn { v["end"] = JSON(f.string(from: max(endPicker.date, startPicker.date))) }
        Task { await save(v); dismiss(animated: true) }
    }

    private func pick(_ id: String) {
        if prop.type == "multi_select" {
            toggleList(id)
        } else {
            Task { await save(selected.first == id ? .null : JSON(id)); dismiss(animated: true) }
        }
    }

    private func toggleList(_ id: String) {
        var cur = selected
        if let i = cur.firstIndex(of: id) { cur.remove(at: i) } else { cur.append(id) }
        Task { await save(JSON(cur)) }
    }

    private func createOption() {
        let name = query.trimmingCharacters(in: .whitespaces)
        guard !name.isEmpty else { return }
        var schema = model.schema
        var props = schema["properties"].arrayValue
        guard let i = props.firstIndex(where: { $0["id"].str == prop.id }) else { return }
        var opts = props[i]["options"].arrayValue
        let oid = "o" + String(UUID().uuidString.lowercased().prefix(6))
        opts.append(["id": JSON(oid), "name": JSON(name), "color": JSON(Palette.colorNames[opts.count % Palette.colorNames.count])])
        props[i]["options"] = .array(opts)
        schema["properties"] = .array(props)
        Task {
            if await model.saveSchema(schema) {
                query = ""
                (tableView.tableHeaderView as? UISearchBar)?.text = ""
                pick(oid)
            }
        }
    }

    private func addFile() {
        let p = UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: true)
        let d = DocPickerDelegate { [weak self] urls in
            guard let self, let s = Session.current else { return }
            Task {
                var list = self.raw.arrayValue
                for u in urls {
                    do {
                        let f = try await Attachments.upload(ws: s.wsID, url: u, pageID: self.row.id)
                        list.append(["file_id": f["id"], "name": f["name"]])
                    } catch { Toast.error(error) }
                }
                await self.save(.array(list))
            }
        }
        p.delegate = d
        objc_setAssociatedObject(p, &DocPickerDelegate.key, d, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        present(p, animated: true)
    }
}

/// 属性设置（网页版 PropertyEditor.vue）：名称、类型、选项、数字格式、公式、关联（可双向）、汇总、编号前缀、删除。
final class PropertyEditorViewController: UITableViewController {
    private let model: DatabaseModel
    private let isNew: Bool
    private var draft: JSON
    private var targetProps: [DbProp] = []
    private let nameField = makeField(placeholder: tr("common.name"))
    private let exprView = UITextView()
    private let prefixField = makeField(placeholder: tr("db.prefix"))

    init(model: DatabaseModel, propID: String?) {
        self.model = model
        isNew = propID == nil
        draft = model.prop(propID ?? "")?.raw ?? ["id": JSON("p" + String(UUID().uuidString.lowercased().prefix(6))), "name": "", "type": "text"]
        super.init(style: .insetGrouped)
    }

    required init?(coder: NSCoder) { fatalError() }

    private var type: String { draft["type"].str }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = isNew ? tr("db.newProperty") : tr("db.editProperty")
        navigationItem.leftBarButtonItem = closeButton()
        navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("common.save"), primaryAction: UIAction { [weak self] _ in self?.save() })
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
        nameField.text = draft["name"].str
        exprView.font = Theme.shared.mono(14)
        exprView.text = draft["expression"].str
        exprView.backgroundColor = C.bgSoft
        exprView.layer.cornerRadius = 6
        exprView.autocapitalizationType = .none
        exprView.autocorrectionType = .no
        prefixField.text = draft["prefix"].str
        if type == "rollup" { loadTargets() }
    }

    private var sections: [String] {
        var s = ["name"]
        if type != "title" { s.append("type") }
        switch type {
        case "select", "multi_select", "status": s.append("options")
        case "number": s.append("format")
        case "formula": s.append("formula")
        case "relation": s.append("relation")
        case "rollup": s.append("rollup")
        case "unique_id": s.append("prefix")
        default: break
        }
        if !isNew && type != "title" { s.append("delete") }
        return s
    }

    override func numberOfSections(in tableView: UITableView) -> Int { sections.count }

    override func tableView(_ tableView: UITableView, titleForHeaderInSection section: Int) -> String? {
        switch sections[section] {
        case "type": return tr("db.type")
        case "options": return tr("db.options")
        case "format": return tr("db.numberFormat")
        case "formula": return tr("db.types.formula")
        case "relation": return tr("db.relatedDb")
        case "rollup": return tr("db.types.rollup")
        default: return nil
        }
    }

    override func tableView(_ tableView: UITableView, titleForFooterInSection section: Int) -> String? {
        switch sections[section] {
        case "formula": return tr("db.formulaTip")
        case "relation": return tr("db.twoWayTip")
        default: return nil
        }
    }

    private var relDBs: [PageMeta] { (Session.current?.pages.values.filter { $0.isDatabase && $0.trashedAt == nil } ?? []).sorted { $0.title < $1.title } }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        switch sections[section] {
        case "type": return 1
        case "options": return draft["options"].arrayValue.count + 1
        case "format": return 1
        case "relation": return 2
        case "rollup": return 3
        default: return 1
        }
    }

    private func menuCell(_ c: UITableViewCell, title: String, value: String, items: [MenuItem]) {
        var cfg = c.defaultContentConfiguration()
        cfg.text = title
        cfg.secondaryText = value
        c.contentConfiguration = cfg
        let b = UIButton(type: .system)
        b.setImage(Icon.image("chevron-down", size: 14), for: .normal)
        b.showsMenuAsPrimaryAction = true
        b.menu = Menus.build(items)
        b.frame = CGRect(x: 0, y: 0, width: 44, height: 44)
        c.accessoryView = b
    }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        c.contentView.subviews.forEach { $0.removeFromSuperview() }
        c.accessoryView = nil
        c.contentConfiguration = nil
        switch sections[indexPath.section] {
        case "name":
            c.contentView.addSubview(nameField)
            nameField.pin(to: c.contentView, insets: UIEdgeInsets(top: 6, left: 8, bottom: 6, right: 8))
        case "type":
            menuCell(c, title: tr("db.types." + type), value: "", items: DbProp.types.map { t in
                .item(tr("db.types." + t), DbProp.typeIcons[t], checked: t == type) { [weak self] in
                    self?.draft["type"] = JSON(t)
                    if t == "rollup" { self?.loadTargets() }
                    self?.tableView.reloadData()
                }
            })
        case "options":
            let opts = draft["options"].arrayValue
            if indexPath.row < opts.count {
                let o = opts[indexPath.row]
                var cfg = c.defaultContentConfiguration()
                cfg.attributedText = NSAttributedString(string: " \(o["name"].str) ", attributes: [.backgroundColor: Theme.shared.blockColor((o["color"].string ?? "gray") + "_background") ?? C.bgHover])
                if type == "status" { cfg.secondaryText = tr("db." + (o["group"].string ?? "todo")) }
                c.contentConfiguration = cfg
                let i = indexPath.row
                let b = UIButton(type: .system)
                b.setImage(Icon.image("more", size: 16), for: .normal)
                b.showsMenuAsPrimaryAction = true
                var items: [MenuItem] = [
                    .item(tr("common.rename"), "edit") { [weak self] in self?.renameOption(i) },
                    .sub(tr("editor.color"), "palette", Palette.colorNames.map { col in .item(tr("colors." + col), "palette", checked: o["color"].str == col) { [weak self] in
                        self?.setOption(i, "color", JSON(col))
                    } }),
                ]
                if type == "status" {
                    items.append(.sub(tr("ios.db.status_group"), "status", ["todo", "doing", "done"].map { g in .item(tr("db." + g), nil, checked: o["group"].str == g) { [weak self] in
                        self?.setOption(i, "group", JSON(g))
                    } }))
                }
                items.append(.group([.item(tr("common.delete"), "trash", danger: true) { [weak self] in
                    guard let self else { return }
                    var list = self.draft["options"].arrayValue
                    list.remove(at: i)
                    self.draft["options"] = .array(list)
                    self.tableView.reloadData()
                }]))
                b.menu = Menus.build(items)
                b.frame = CGRect(x: 0, y: 0, width: 44, height: 44)
                c.accessoryView = b
            } else {
                var cfg = c.defaultContentConfiguration()
                cfg.text = tr("db.addOption")
                cfg.image = Icon.image("plus", size: 16)
                cfg.textProperties.color = C.accent
                c.contentConfiguration = cfg
            }
        case "format":
            let fmts = ["", "comma", "percent", "yuan", "dollar"]
            let names = ["number", "comma", "percent", "yuan", "dollar"]
            menuCell(c, title: tr("db.fmt." + (names[fmts.firstIndex(of: draft["format"].str) ?? 0])), value: "", items: fmts.indices.map { i in
                .item(tr("db.fmt." + names[i]), "number", checked: draft["format"].str == fmts[i]) { [weak self] in self?.draft["format"] = JSON(fmts[i]); self?.tableView.reloadData() }
            })
        case "formula":
            c.contentView.addSubview(exprView)
            exprView.pin(to: c.contentView, insets: UIEdgeInsets(top: 6, left: 8, bottom: 6, right: 8))
            exprView.heightAnchor.constraint(greaterThanOrEqualToConstant: 90).isActive = true
        case "relation":
            if indexPath.row == 0 {
                let cur = relDBs.first { $0.id == draft["database_id"].str }
                menuCell(c, title: cur?.displayTitle ?? tr("ios.db.choose_db"), value: "", items: relDBs.map { d in
                    .item(d.displayTitle, "database", checked: d.id == draft["database_id"].str) { [weak self] in self?.draft["database_id"] = JSON(d.id); self?.tableView.reloadData() }
                })
            } else {
                var cfg = c.defaultContentConfiguration()
                cfg.text = tr("db.twoWay")
                c.contentConfiguration = cfg
                let sw = UISwitch()
                sw.isOn = draft["two_way"].boolValue
                sw.isEnabled = isNew
                sw.addAction(UIAction { [weak self, weak sw] _ in self?.draft["two_way"] = JSON(sw?.isOn ?? false) }, for: .valueChanged)
                c.accessoryView = sw
            }
        case "rollup":
            if indexPath.row == 0 {
                let rels = model.props.filter { $0.type == "relation" }
                menuCell(c, title: tr("db.viaRelation"), value: model.prop(draft["relation"].str)?.name ?? "—", items: rels.map { p in
                    .item(p.name, "relation", checked: p.id == draft["relation"].str) { [weak self] in self?.draft["relation"] = JSON(p.id); self?.loadTargets() }
                })
            } else if indexPath.row == 1 {
                menuCell(c, title: tr("db.targetProp"), value: targetProps.first { $0.id == draft["target"].str }?.name ?? "—", items: targetProps.map { p in
                    .item(p.name, p.icon, checked: p.id == draft["target"].str) { [weak self] in self?.draft["target"] = JSON(p.id); self?.tableView.reloadData() }
                })
            } else {
                let fns = ["show_original", "count", "count_values", "unique", "empty", "not_empty", "percent_empty", "sum", "average", "median", "min", "max", "range", "earliest", "latest", "checked"]
                menuCell(c, title: tr("db.calc"), value: tr("db.fn." + (draft["function"].string ?? "show_original")), items: fns.map { f in
                    .item(tr("db.fn." + f), nil, checked: f == draft["function"].str) { [weak self] in self?.draft["function"] = JSON(f); self?.tableView.reloadData() }
                })
            }
        case "prefix":
            c.contentView.addSubview(prefixField)
            prefixField.pin(to: c.contentView, insets: UIEdgeInsets(top: 6, left: 8, bottom: 6, right: 8))
        case "delete":
            var cfg = c.defaultContentConfiguration()
            cfg.text = tr("db.deleteProperty")
            cfg.textProperties.color = C.danger
            c.contentConfiguration = cfg
        default: break
        }
        return c
    }

    override func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: true)
        switch sections[indexPath.section] {
        case "options" where indexPath.row == draft["options"].arrayValue.count:
            var list = draft["options"].arrayValue
            var o: JSON = ["id": JSON("o" + String(UUID().uuidString.lowercased().prefix(6))), "name": JSON(tr("db.option") + " \(list.count + 1)"),
                           "color": JSON(Palette.colorNames[list.count % Palette.colorNames.count])]
            if type == "status" { o["group"] = "todo" }
            list.append(o)
            draft["options"] = .array(list)
            tableView.reloadData()
        case "delete":
            Task {
                guard await Dialog.confirm(self, title: tr("db.deleteProperty"), message: draft["name"].str, ok: tr("common.delete"), danger: true) else { return }
                var schema = model.schema
                schema["properties"] = .array(schema["properties"].arrayValue.filter { $0["id"].str != draft["id"].str })
                if await model.saveSchema(schema) { dismiss(animated: true) }
            }
        default: break
        }
    }

    private func renameOption(_ i: Int) {
        Task {
            guard let n = await Dialog.prompt(self, title: tr("common.rename"), text: draft["options"][i]["name"].str), !n.isEmpty else { return }
            setOption(i, "name", JSON(n))
        }
    }

    private func setOption(_ i: Int, _ k: String, _ v: JSON) {
        var list = draft["options"].arrayValue
        list[i][k] = v
        draft["options"] = .array(list)
        tableView.reloadData()
    }

    private func loadTargets() {
        guard let rel = model.prop(draft["relation"].str), let target = rel.raw["database_id"].string, let s = Session.current else { targetProps = []; tableView.reloadData(); return }
        Task {
            let r = try? await s.get("/api/databases/\(target)")
            targetProps = r?["schema"]["properties"].arrayValue.map { DbProp(raw: $0) } ?? []
            tableView.reloadData()
        }
    }

    private func save() {
        var d = draft
        let name = (nameField.text ?? "").trimmingCharacters(in: .whitespaces)
        d["name"] = JSON(name.isEmpty ? tr("db.property") : name)
        if type == "formula" { d["expression"] = JSON(exprView.text ?? "") }
        if type == "unique_id" { d["prefix"] = JSON(prefixField.text ?? "") }
        if type == "status" && d["options"].arrayValue.isEmpty {
            d["options"] = [["id": "otodo", "name": JSON(tr("db.todo")), "color": "gray", "group": "todo"],
                            ["id": "odoing", "name": JSON(tr("db.doing")), "color": "blue", "group": "doing"],
                            ["id": "odone", "name": JSON(tr("db.done")), "color": "green", "group": "done"]]
        }
        var schema = model.schema
        var props = schema["properties"].arrayValue
        if let i = props.firstIndex(where: { $0["id"].str == d["id"].str }) { props[i] = d } else { props.append(d) }
        schema["properties"] = .array(props)
        Task { if await model.saveSchema(schema) { dismiss(animated: true) } }
    }
}

/// 筛选（网页版 FilterEditor.vue）：条件列表，并且 / 或者。
final class FilterEditorViewController: UITableViewController {
    private let model: DatabaseModel

    init(model: DatabaseModel) {
        self.model = model
        super.init(style: .insetGrouped)
    }

    required init?(coder: NSCoder) { fatalError() }

    private var mode: String { model.config["filter"]["or"].isArray ? "or" : "and" }
    private var conds: [JSON] { model.config["filter"]["and"].array ?? model.config["filter"]["or"].array ?? [] }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("ios.db.filter")
        navigationItem.leftBarButtonItem = closeButton()
        navigationItem.rightBarButtonItem = UIBarButtonItem(image: Icon.image("plus", size: 18), primaryAction: UIAction { [weak self] _ in self?.add() })
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
    }

    static func ops(_ type: String) -> [String] {
        switch type {
        case "number", "formula", "rollup": return ["=", "!=", ">", "<", ">=", "<=", "is_empty", "is_not_empty"]
        case "date", "created_time", "last_edited_time": return ["is", "before", "after", "on_or_before", "on_or_after", "is_empty", "is_not_empty"]
        case "select", "status": return ["is", "is_not", "is_empty", "is_not_empty"]
        case "multi_select", "person", "relation", "files": return ["contains", "not_contains", "is_empty", "is_not_empty"]
        case "checkbox": return ["is"]
        default: return ["contains", "not_contains", "is", "is_not", "starts_with", "ends_with", "is_empty", "is_not_empty"]
        }
    }

    private func save(_ list: [JSON], _ m: String? = nil) {
        let mm = m ?? mode
        model.updateView(["filter": list.isEmpty ? .null : .obj([(mm, .array(list))])])
        tableView.reloadData()
    }

    private func add() {
        guard let p = model.props.first else { return }
        save(conds + [["prop": JSON(p.id), "op": JSON(FilterEditorViewController.ops(p.type)[0]), "value": ""]])
    }

    override func numberOfSections(in tableView: UITableView) -> Int { 2 }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { section == 0 ? (conds.count > 1 ? 1 : 0) : conds.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        c.contentView.subviews.forEach { $0.removeFromSuperview() }
        c.contentConfiguration = nil
        if indexPath.section == 0 {
            let seg = UISegmentedControl(items: [tr("db.and"), tr("db.or")])
            seg.selectedSegmentIndex = mode == "or" ? 1 : 0
            seg.addAction(UIAction { [weak self, weak seg] _ in
                guard let self else { return }
                self.save(self.conds, seg?.selectedSegmentIndex == 1 ? "or" : "and")
            }, for: .valueChanged)
            c.contentView.addSubview(seg)
            seg.pin(to: c.contentView, insets: UIEdgeInsets(top: 8, left: 12, bottom: 8, right: 12))
            return c
        }
        let i = indexPath.row
        let cond = conds[i]
        let p = model.prop(cond["prop"].str)
        func menuBtn(_ t: String, _ items: [MenuItem]) -> UIButton {
            var cfg = UIButton.Configuration.gray()
            cfg.title = t
            cfg.baseForegroundColor = C.text
            cfg.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 8, bottom: 4, trailing: 8)
            let b = UIButton(configuration: cfg)
            b.showsMenuAsPrimaryAction = true
            b.menu = Menus.build(items)
            return b
        }
        let propB = menuBtn(p?.name ?? "—", model.props.map { pp in .item(pp.name, pp.icon) { [weak self] in
            self?.patch(i, ["prop": JSON(pp.id), "op": JSON(FilterEditorViewController.ops(pp.type)[0]), "value": ""])
        } })
        let opB = menuBtn(tr("db.ops." + cond["op"].str), FilterEditorViewController.ops(p?.type ?? "text").map { o in .item(tr("db.ops." + o), nil) { [weak self] in self?.patch(i, ["op": JSON(o)]) } })
        var row: [UIView] = [propB, opB]
        if !["is_empty", "is_not_empty"].contains(cond["op"].str) {
            if let p, ["select", "status", "multi_select"].contains(p.type) {
                row.append(menuBtn(cond["value"].str.isEmpty ? "—" : cond["value"].str, p.options.map { o in .item(o["name"].str, nil) { [weak self] in self?.patch(i, ["value": o["name"]]) } }))
            } else if p?.type == "checkbox" {
                row.append(menuBtn(cond["value"].boolValue ? tr("common.yes") : tr("common.no"), [
                    .item(tr("common.yes"), nil) { [weak self] in self?.patch(i, ["value": true]) }, .item(tr("common.no"), nil) { [weak self] in self?.patch(i, ["value": false]) },
                ]))
            } else {
                let b = menuBtn(cond["value"].str.isEmpty ? tr("ios.db.value") : cond["value"].str, [])
                b.showsMenuAsPrimaryAction = false
                b.addAction(UIAction { [weak self] _ in
                    guard let self else { return }
                    Task { if let v = await Dialog.prompt(self, title: p?.name ?? "", text: cond["value"].str, placeholder: p?.type == "date" ? "2026-12-03" : "") { self.patch(i, ["value": JSON(v)]) } }
                }, for: .touchUpInside)
                row.append(b)
            }
        }
        let del = IconButton("close", size: 14, label: tr("common.remove")) { [weak self] in
            guard let self else { return }
            var l = self.conds
            l.remove(at: i)
            self.save(l)
        }
        row.append(Spacer())
        row.append(del)
        let s = UIScrollView()
        let st = hstack(row, spacing: 6)
        s.addSubview(st)
        st.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            st.leadingAnchor.constraint(equalTo: s.contentLayoutGuide.leadingAnchor), st.trailingAnchor.constraint(equalTo: s.contentLayoutGuide.trailingAnchor),
            st.topAnchor.constraint(equalTo: s.contentLayoutGuide.topAnchor), st.bottomAnchor.constraint(equalTo: s.contentLayoutGuide.bottomAnchor),
            st.heightAnchor.constraint(equalTo: s.frameLayoutGuide.heightAnchor), st.widthAnchor.constraint(greaterThanOrEqualTo: s.frameLayoutGuide.widthAnchor),
        ])
        c.contentView.addSubview(s)
        s.pin(to: c.contentView, insets: UIEdgeInsets(top: 6, left: 10, bottom: 6, right: 10))
        s.heightAnchor.constraint(equalToConstant: 36).isActive = true
        return c
    }

    private func patch(_ i: Int, _ ch: JSON) {
        var l = conds
        for (k, v) in ch.object?.pairs ?? [] { l[i][k] = v }
        save(l)
    }
}

/// 排序（网页版 SortEditor.vue）。
final class SortEditorViewController: UITableViewController {
    private let model: DatabaseModel

    init(model: DatabaseModel) {
        self.model = model
        super.init(style: .insetGrouped)
    }

    required init?(coder: NSCoder) { fatalError() }

    private var sorts: [JSON] { model.config["sorts"].arrayValue }

    override func viewDidLoad() {
        super.viewDidLoad()
        title = tr("ios.db.sort")
        navigationItem.leftBarButtonItem = closeButton()
        navigationItem.rightBarButtonItem = UIBarButtonItem(image: Icon.image("plus", size: 18), primaryAction: UIAction { [weak self] _ in
            guard let self, let p = self.model.props.first else { return }
            self.save(self.sorts + [["prop": JSON(p.id), "dir": "asc"]])
        })
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "c")
    }

    private func save(_ l: [JSON]) {
        model.updateView(["sorts": l.isEmpty ? .null : .array(l)])
        tableView.reloadData()
    }

    override func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int { sorts.count }

    override func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        let c = tableView.dequeueReusableCell(withIdentifier: "c", for: indexPath)
        let s = sorts[indexPath.row]
        var cfg = c.defaultContentConfiguration()
        cfg.text = model.prop(s["prop"].str)?.name ?? "—"
        cfg.secondaryText = s["dir"].str == "desc" ? tr("db.desc") : tr("db.asc")
        c.contentConfiguration = cfg
        let i = indexPath.row
        let b = UIButton(type: .system)
        b.setImage(Icon.image("more", size: 16), for: .normal)
        b.showsMenuAsPrimaryAction = true
        b.menu = Menus.build([
            .sub(tr("db.property"), "list", model.props.map { p in .item(p.name, p.icon) { [weak self] in
                guard let self else { return }
                var l = self.sorts; l[i]["prop"] = JSON(p.id); self.save(l)
            } }),
            .item(tr("db.asc"), "arrow-up") { [weak self] in guard let self else { return }; var l = self.sorts; l[i]["dir"] = "asc"; self.save(l) },
            .item(tr("db.desc"), "arrow-down") { [weak self] in guard let self else { return }; var l = self.sorts; l[i]["dir"] = "desc"; self.save(l) },
            .group([.item(tr("common.remove"), "trash", danger: true) { [weak self] in guard let self else { return }; var l = self.sorts; l.remove(at: i); self.save(l) }]),
        ])
        b.frame = CGRect(x: 0, y: 0, width: 44, height: 44)
        c.accessoryView = b
        return c
    }
}
