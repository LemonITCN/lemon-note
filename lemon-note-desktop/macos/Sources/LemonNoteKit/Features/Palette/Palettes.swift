import AppKit

/// 居中的搜索面板外壳（快速切换、命令面板、全文搜索、模板选择）：输入框 + 列表，上下键选择，回车执行，Esc 关闭。
class PaletteView: NSView, NSTextFieldDelegate {
    let field = NSTextField()
    let list = PickListView()
    let hint = NSTextField.label("", font: Theme.font(11.5), color: Palette.color("text-3"))
    var panel: PopupPanel?
    private var seq = 0

    init(placeholder: String, width: CGFloat = 620, height: CGFloat = 420) {
        super.init(frame: NSRect(x: 0, y: 0, width: width, height: height))
        field.placeholderString = placeholder
        field.isBordered = false
        field.drawsBackground = false
        field.focusRingType = .none
        field.font = Theme.font(17)
        field.delegate = self
        field.frame = NSRect(x: 16, y: height - 46, width: width - 32, height: 30)
        field.autoresizingMask = [.width, .minYMargin]
        addSubview(field)
        let line = ColorView(color: Palette.color("border"))
        line.frame = NSRect(x: 0, y: height - 54, width: width, height: 1)
        line.autoresizingMask = [.width, .minYMargin]
        addSubview(line)
        list.frame = NSRect(x: 0, y: 26, width: width, height: height - 82)
        list.autoresizingMask = [.width, .height]
        addSubview(list)
        hint.frame = NSRect(x: 14, y: 5, width: width - 28, height: 16)
        addSubview(hint)
        list.list.onPick = { [weak self] it in self?.pick(it, modifiers: NSEvent.modifierFlags) }
    }
    required init?(coder: NSCoder) { fatalError() }

    func present(in main: MainWindowController?, query: String = "") {
        guard let win = main?.window, let content = win.contentView else { return }
        let p = PopupPanel(content: self, size: frame.size)
        panel = p
        field.stringValue = query
        let r = NSRect(x: (content.bounds.width - frame.width) / 2, y: content.bounds.height - 90, width: 1, height: 1)
        p.show(below: r, of: content)
        if let screen = win.screen?.visibleFrame { _ = screen }
        let wf = win.frame
        p.setFrameOrigin(NSPoint(x: wf.midX - frame.width / 2, y: wf.maxY - 90 - frame.height))
        p.makeFirstResponder(field)
        if let ed = field.currentEditor() { ed.selectedRange = NSRange(location: (query as NSString).length, length: 0) }
        refresh(query)
    }

    func controlTextDidChange(_ obj: Notification) { refresh(field.stringValue) }

    func control(_ control: NSControl, textView: NSTextView, doCommandBy sel: Selector) -> Bool {
        switch sel {
        case #selector(NSResponder.moveDown(_:)): list.list.move(1); return true
        case #selector(NSResponder.moveUp(_:)): list.list.move(-1); return true
        case #selector(NSResponder.insertNewline(_:)), #selector(NSResponder.insertNewlineIgnoringFieldEditor(_:)):
            if let it = list.list.items[safe: list.list.index] { pick(it, modifiers: NSEvent.modifierFlags) } else { pickEmpty(field.stringValue, modifiers: NSEvent.modifierFlags) }
            return true
        case #selector(NSResponder.cancelOperation(_:)): close(); return true
        default: return false
        }
    }

    func refresh(_ q: String) {}
    func pick(_ it: PickItem, modifiers: NSEvent.ModifierFlags) {}
    func pickEmpty(_ q: String, modifiers: NSEvent.ModifierFlags) {}

    func set(_ items: [PickItem], empty: String = tr("editor.noResults")) {
        list.list.emptyText = empty
        list.list.items = items
        list.needsLayout = true
    }

    /// 异步刷新时丢弃过期结果
    func nextSeq() -> Int { seq += 1; return seq }
    func isCurrent(_ s: Int) -> Bool { s == seq }

    func close() { panel?.dismiss(); panel = nil }

    /// 拼音首字母、子序列模糊匹配（核心 mode=titles 不可用时的本地兜底）
    static func fuzzy(_ text: String, _ q: String) -> Int? {
        if q.isEmpty { return 0 }
        let t = text.lowercased(), qq = q.lowercased()
        if t.hasPrefix(qq) { return 100 }
        if t.contains(qq) { return 80 }
        var ti = t.startIndex
        for c in qq {
            guard let f = t[ti...].firstIndex(of: c) else { return pinyinInitials(text).contains(qq) ? 60 : nil }
            ti = t.index(after: f)
        }
        return 40
    }

    static func pinyinInitials(_ s: String) -> String {
        let m = NSMutableString(string: s)
        CFStringTransform(m, nil, kCFStringTransformToLatin, false)
        CFStringTransform(m, nil, kCFStringTransformStripDiacritics, false)
        return (m as String).split(separator: " ").compactMap { $0.first.map { String($0).lowercased() } }.joined()
    }
}

/// 快速切换（Cmd+O，§13.5）：模糊匹配标题、别名、路径（拼音首字母也能匹配中文标题），最近打开的排前；
/// 回车打开、Cmd+回车新标签打开、Shift+回车不存在则新建。
final class QuickSwitcher: PaletteView {
    weak var main: MainWindowController?

    static func show(in main: MainWindowController, query: String = "") {
        let v = QuickSwitcher(placeholder: tr("mac.switcher.placeholder"))
        v.main = main
        v.hint.stringValue = tr("mac.switcher.hint")
        v.present(in: main, query: query)
    }

    override func refresh(_ q: String) {
        guard let s = Workspaces.shared.session else { return }
        let my = nextSeq()
        if q.isEmpty {
            let recent = Recent.ids().compactMap { s.meta($0) }
            set(recent.map { PickItem(id: $0.id, title: $0.displayTitle, subtitle: s.path(of: $0.id), icon: $0.icon.isEmpty ? ($0.isDatabase ? "database" : "page") : $0.icon) })
            return
        }
        Task {
            var items: [PickItem] = []
            if let r = try? await API.get("/api/search", ["mode": "titles", "q": q, "limit": "40"]) {
                let list = r["results"].arrayValue.isEmpty ? r["pages"].arrayValue : r["results"].arrayValue
                let recent = Recent.ids()
                items = list.map { p in
                    let id = p["id"].string ?? p["page_id"].str
                    return PickItem(id: id, title: p["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"),
                                    subtitle: p["path"].string ?? s.path(of: id), icon: p["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? (p["kind"].str == "database" ? "database" : "page"))
                }.sorted { (recent.firstIndex(of: $0.id) ?? 999) < (recent.firstIndex(of: $1.id) ?? 999) }
            } else {
                let scored = s.pages.values.filter { !$0.isFile && !$0.trashed }.compactMap { m -> (PageMeta, Int)? in
                    let sc = max(Self.fuzzy(m.title, q) ?? -1, (Self.fuzzy(s.path(of: m.id), q) ?? -1) - 30)
                    return sc >= 0 ? (m, sc) : nil
                }.sorted { $0.1 > $1.1 }.prefix(40)
                items = scored.map { PickItem(id: $0.0.id, title: $0.0.displayTitle, subtitle: s.path(of: $0.0.id), icon: $0.0.icon.isEmpty ? ($0.0.isDatabase ? "database" : "page") : $0.0.icon) }
            }
            items.append(PickItem(id: "__new", title: tr("mac.mention.newPage", ["title": q]), icon: "new-page"))
            guard isCurrent(my) else { return }
            set(items)
        }
    }

    override func pick(_ it: PickItem, modifiers: NSEvent.ModifierFlags) {
        close()
        if it.id == "__new" || modifiers.contains(.shift) { create(field.stringValue); return }
        main?.workbench.openPage(it.id, newTab: modifiers.contains(.command))
    }

    override func pickEmpty(_ q: String, modifiers: NSEvent.ModifierFlags) {
        close()
        if !q.isEmpty { create(q) }
    }

    private func create(_ title: String) {
        guard let s = Workspaces.shared.session else { return }
        Task { if let m = try? await s.createPage(title: title) { main?.workbench.openPage(m.id) } }
    }
}

/// 命令面板（Cmd+P，§13.5）：全部命令，模糊搜索，最近用过的排前，显示快捷键。
final class CommandPalette: PaletteView {
    weak var main: MainWindowController?

    static func show(in main: MainWindowController) {
        let v = CommandPalette(placeholder: tr("mac.palette.placeholder"))
        v.main = main
        v.present(in: main)
    }

    override func refresh(_ q: String) {
        let reg = CommandRegistry.shared
        let hasPage = main?.workbench.activePage != nil
        var list = reg.commands.filter { !$0.needsPage || hasPage }.compactMap { c -> (CommandInfo, Int)? in
            guard let sc = Self.fuzzy(c.name, q) ?? Self.fuzzy(c.id, q) else { return nil }
            return (c, sc)
        }
        list.sort { a, b in
            let ra = reg.recent.firstIndex(of: a.0.id) ?? 999, rb = reg.recent.firstIndex(of: b.0.id) ?? 999
            if q.isEmpty || a.1 == b.1 { return ra < rb }
            return a.1 > b.1
        }
        set(list.map { c, _ in PickItem(id: c.id, title: c.name, subtitle: tr("mac.cmdcat." + c.category), shortcut: CommandRegistry.display(reg.shortcut(c.id))) })
    }

    override func pick(_ it: PickItem, modifiers: NSEvent.ModifierFlags) {
        close()
        main?.run(command: it.id)
    }
}

/// 全文搜索（Cmd+Shift+F）：页面、数据库行、评论；#标签 搜标签。
final class SearchPanel: PaletteView {
    weak var main: MainWindowController?

    static func show(in main: MainWindowController?, query: String = "") {
        guard let main else { return }
        let v = SearchPanel(placeholder: tr("mac.search.placeholder"), width: 680, height: 480)
        v.main = main
        v.present(in: main, query: query)
    }

    override func refresh(_ q: String) {
        let my = nextSeq()
        guard !q.trimmingCharacters(in: .whitespaces).isEmpty else { set([], empty: tr("mac.search.hint")); return }
        Task {
            try? await Task.sleep(nanoseconds: 180_000_000)
            guard isCurrent(my) else { return }
            var items: [PickItem] = []
            if q.hasPrefix("#") && !q.contains(" ") {
                let tag = String(q.dropFirst())
                if let r = try? await API.get("/api/tags/\(tag.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? tag)/pages") {
                    items = r["pages"].arrayValue.map { p in PickItem(id: p["page"].string ?? p["id"].str, title: p["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"),
                                                                       subtitle: p["blocks"].arrayValue.first?["snippet"].str ?? p["path"].str, icon: p["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "page") }
                }
            }
            if items.isEmpty, let r = try? await API.get("/api/search", ["q": q, "limit": "50"]) {
                items = r["results"].arrayValue.map { x in
                    PickItem(id: (x["page_id"].string ?? x["id"].str) + "|" + x["block_id"].str, title: x["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"),
                             subtitle: x["snippet"].str.replacingOccurrences(of: "\n", with: " "), icon: x["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? (x["kind"].str == "database" ? "database" : "page"))
                }
            }
            guard isCurrent(my) else { return }
            set(items)
        }
    }

    override func pick(_ it: PickItem, modifiers: NSEvent.ModifierFlags) {
        close()
        let parts = it.id.split(separator: "|", omittingEmptySubsequences: false).map(String.init)
        main?.workbench.openPage(parts[0], newTab: modifiers.contains(.command), block: parts.count > 1 && !parts[1].isEmpty ? parts[1] : nil)
    }
}

/// 模板（§13.6）：插入模板到当前页面，或从模板新建页面。
final class TemplatePicker: PaletteView {
    weak var main: MainWindowController?
    weak var target: PageViewController?
    private var all: [JSON] = []

    static func show(insertInto page: PageViewController?, in main: MainWindowController) {
        let v = TemplatePicker(placeholder: page == nil ? tr("mac.cmd.new_from_template") : tr("mac.cmd.insert_template"))
        v.main = main
        v.target = page
        v.present(in: main)
        Task { await v.load() }
    }

    private func load() async {
        let space = target?.spaceID ?? Workspaces.shared.session?.currentSpace ?? ""
        let r = try? await API.get("/api/templates", ["space": space])
        all = r?["templates"].arrayValue ?? []
        if all.isEmpty { set([], empty: tr("mac.template.none")) } else { refresh(field.stringValue) }
    }

    override func refresh(_ q: String) {
        set(all.filter { Self.fuzzy($0["title"].str, q) != nil }.map { PickItem(id: $0["id"].str, title: $0["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"), subtitle: $0["path"].str, icon: $0["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "template") },
            empty: all.isEmpty ? tr("mac.template.none") : tr("editor.noResults"))
    }

    override func pick(_ it: PickItem, modifiers: NSEvent.ModifierFlags) {
        close()
        let tz = TimeZone.current.identifier
        Task {
            do {
                if let p = target {
                    await p.editor?.flush()
                    try await API.post("/api/templates/apply", ["template": JSON(it.id), "page": JSON(p.pageID), "mode": "append", "tz": JSON(tz)])
                    await p.reloadAll()
                } else {
                    let s = Workspaces.shared.session
                    let r = try await API.post("/api/templates/apply", ["template": JSON(it.id), "new_page": ["space_id": JSON(s?.currentSpace ?? ""), "parent_id": "", "title": ""], "tz": JSON(tz)])
                    s?.upsert(r["page"])
                    main?.workbench.openPage(r["page"]["id"].str, focusTitle: true)
                }
            } catch { Toast.error(error, in: main?.window) }
        }
    }
}

/// 日记（§13.6）：今天的日记、上一篇 / 下一篇（相对当前打开的日记）。
enum Daily {
    static func open(date: Date, in m: MainWindowController) async {
        guard let s = Workspaces.shared.session else { return }
        let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
        do {
            let r = try await API.post("/api/daily", ["space": JSON(s.currentSpace), "date": JSON(f.string(from: date)), "tz": JSON(TimeZone.current.identifier)])
            s.upsert(r["page"])
            m.workbench.openPage(r["page"]["id"].str)
        } catch { Toast.error(error, in: m.window) }
    }

    static func step(_ d: Int, in m: MainWindowController) async {
        guard let s = Workspaces.shared.session else { return }
        // 当前页面标题像日期就从它算，否则从今天算
        let cur = m.workbench.activePage?.titleText ?? ""
        let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
        let base = f.date(from: String(cur.prefix(10))) ?? Date()
        do {
            let r = try await API.post("/api/daily", ["space": JSON(s.currentSpace), "date": JSON(f.string(from: base)), "direction": JSON(d < 0 ? "prev" : "next"), "tz": JSON(TimeZone.current.identifier)])
            if r["page"].isObject { s.upsert(r["page"]); m.workbench.openPage(r["page"]["id"].str) } else { Toast.show(tr("mac.daily.none"), in: m.window) }
        } catch let e as CoreError where e.status == 404 {
            Toast.show(tr("mac.daily.none"), in: m.window)
        } catch { Toast.error(error, in: m.window) }
    }
}
