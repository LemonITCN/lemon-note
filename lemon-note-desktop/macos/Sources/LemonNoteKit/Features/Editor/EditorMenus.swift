import AppKit

/// 编辑器里跟着光标的弹出列表（斜杠菜单、提及、链接选择器）：不抢焦点，文本视图继续接收输入，上下键与回车由这里接管。
class EditorPopup {
    weak var editor: PageEditorView?
    weak var leaf: LeafTextView?
    let start: Int
    let view = PickListView()
    var panel: PopupPanel?
    var items: [PickItem] = []

    init(editor: PageEditorView, leaf: LeafTextView, start: Int) {
        self.editor = editor
        self.leaf = leaf
        self.start = start
        view.list.onPick = { [weak self] it in self?.choose(it) }
    }

    func show(anchor: NSRect, in v: NSView) {
        let size = NSSize(width: 320, height: 340)
        view.frame = NSRect(origin: .zero, size: size)
        let p = PopupPanel(content: view, size: size)
        p.onClose = { [weak self] in
            guard let self else { return }
            self.panel = nil
            self.editor?.popupClosed(self)
        }
        panel = p
        refresh()
        p.show(below: anchor, of: v, makeKey: false)
    }

    /// 触发字符之后输入的查询文字。
    var query: String {
        guard let l = leaf else { return "" }
        let ns = l.string as NSString
        let from = start + triggerLength
        let caret = l.selectedRange().location
        guard caret >= from, from <= ns.length else { return "\u{0}" }
        return ns.substring(with: NSRange(location: from, length: caret - from))
    }

    var triggerLength: Int { 1 }

    func queryChanged() {
        let q = query
        // 删掉了触发字符、或输入了换行 / 太长：关闭
        if q == "\u{0}" || q.contains("\n") || q.count > 40 { close(); return }
        refresh()
    }

    func refresh() {}

    func setItems(_ list: [PickItem], empty: String) {
        items = list
        view.list.emptyText = empty
        view.list.items = list
        view.needsLayout = true
        // 按内容调整高度
        if let p = panel {
            var h: CGFloat = 8
            var lastGroup = ""
            for it in list { if !it.group.isEmpty && it.group != lastGroup { h += 26; lastGroup = it.group }; h += view.list.rowH }
            let hh = min(360, max(44, h + 8))
            var f = p.frame
            f.origin.y += f.height - hh
            f.size.height = hh
            p.setFrame(f, display: true)
        }
    }

    func handleKey(_ e: NSEvent) -> Bool {
        switch e.keyCode {
        case 125: view.list.move(1); return true
        case 126: view.list.move(-1); return true
        case 36, 76: pick(); return true
        case 53: close(); return true
        case 48: pick(); return true
        default: return false
        }
    }

    func pick() {
        if view.list.items.indices.contains(view.list.index) { choose(view.list.items[view.list.index]) } else { close() }
    }

    func choose(_ it: PickItem) {}

    func close() {
        panel?.dismiss()
        panel = nil
    }
}

/// 斜杠菜单（§11：与网页版同一份清单，edit.slash_items 给出）。
final class SlashMenu: EditorPopup {
    private static var cache: [JSON] = []

    override func show(anchor: NSRect, in v: NSView) {
        super.show(anchor: anchor, in: v)
        if Self.cache.isEmpty {
            Task {
                let r = try? await Core.shared.call("edit.slash_items")
                Self.cache = r?["items"].arrayValue ?? UIFallback.slashItems
                if Self.cache.isEmpty { Self.cache = UIFallback.slashItems }
                refresh()
            }
        }
    }

    override func refresh() {
        let all = Self.cache.isEmpty ? UIFallback.slashItems : Self.cache
        let q = query.lowercased()
        let groups = ["basic": tr("editor.basic"), "media": tr("editor.media"), "diagrams": tr("editor.diagrams"), "advanced": tr("editor.advanced")]
        func label(_ it: JSON) -> String { it[L10n.lang == "en" ? "name_en" : "name_zh"].string ?? it["label"].str }
        let list = all.filter { it in
            q.isEmpty || label(it).lowercased().contains(q) || it["keywords"].str.contains(q) || (it["key"].string ?? it["id"].str).contains(q)
        }.prefix(40).map { it in
            PickItem(id: it["key"].string ?? it["id"].str, title: label(it), icon: it["icon"].str, group: q.isEmpty ? (groups[it["group"].str] ?? it["group"].str) : "", shortcut: it["shortcut"].str)
        }
        setItems(Array(list), empty: tr("editor.noResults"))
    }

    override func choose(_ it: PickItem) {
        guard let e = editor, let l = leaf else { return }
        let r = l.selectedRange()
        let range: JSON = ["from": JSON(start), "to": JSON(r.location)]
        close()
        Task { await e.apply("slash", args: ["key": JSON(it.id), "range": range], sel: EditFallback.textSel(l.blockID, l.leafIndex, r.location, r.location)) }
    }
}

/// 「@」提及与「[[」链接选择器：页面（标题模糊匹配，§13.5 mode=titles）、人员、日期；没有就「新建页面」。
final class MentionMenu: EditorPopup {
    let trigger: String
    private var seq = 0
    private var pages: [PickItem] = []

    init(editor: PageEditorView, leaf: LeafTextView, start: Int, trigger: String) {
        self.trigger = trigger
        super.init(editor: editor, leaf: leaf, start: start)
    }

    override var triggerLength: Int { trigger == "[[" ? 2 : 1 }

    override func refresh() {
        let q = query
        seq += 1
        let my = seq
        Task {
            var list: [PickItem] = []
            if let r = try? await API.get("/api/search", ["mode": "titles", "q": q, "limit": "12"]) {
                for p in TitleSearch.results(r).prefix(12) {
                    let id = p["id"].string ?? p["page_id"].str
                    list.append(PickItem(id: "page:" + id, title: p["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"),
                                         subtitle: Workspaces.shared.session?.path(of: id) ?? "", icon: p["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "page", group: tr("nav.pages")))
                }
            } else if let s = Workspaces.shared.session {
                // 搜索接口不可用：在本地页面树里找
                for m in s.pages.values where !m.isFile && (q.isEmpty || m.title.localizedCaseInsensitiveContains(q)) {
                    list.append(PickItem(id: "page:" + m.id, title: m.displayTitle, subtitle: s.path(of: m.id), icon: m.icon.isEmpty ? "page" : m.icon, group: tr("nav.pages")))
                    if list.count >= 12 { break }
                }
            }
            if trigger == "@" {
                if !Users.loaded { await Users.load() }
                for (id, name) in Users.names.sorted(by: { $0.value < $1.value }) where q.isEmpty || name.localizedCaseInsensitiveContains(q) {
                    list.append(PickItem(id: "user:" + id, title: name, icon: "user", group: tr("mac.mention.people")))
                    if list.filter({ $0.id.hasPrefix("user:") }).count >= 6 { break }
                }
                let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
                let today = Date()
                for (k, d) in [("today", 0), ("tomorrow", 1), ("yesterday", -1)] {
                    let date = f.string(from: today.addingTimeInterval(Double(d) * 86400))
                    if q.isEmpty || tr("mac.date." + k).contains(q) || date.contains(q) {
                        list.append(PickItem(id: "date:" + date, title: tr("mac.date." + k), subtitle: date, icon: "calendar", group: tr("editor.date")))
                    }
                }
                if q.count >= 8, let _ = f.date(from: q) { list.append(PickItem(id: "date:" + q, title: q, icon: "calendar", group: tr("editor.date"))) }
            }
            if !q.isEmpty { list.append(PickItem(id: "new:" + q, title: tr("mac.mention.newPage", ["title": q]), icon: "new-page", group: "")) }
            guard my == self.seq else { return }
            self.setItems(list, empty: tr("editor.noResults"))
        }
    }

    override func choose(_ it: PickItem) {
        guard let e = editor, let l = leaf else { return }
        let r = l.selectedRange()
        let sel = EditFallback.textSel(l.blockID, l.leafIndex, r.location, r.location)
        let from = start
        close()
        let parts = it.id.split(separator: ":", maxSplits: 1).map(String.init)
        Task {
            var args: JSON = ["range": ["from": JSON(from), "to": JSON(r.location)]]
            switch parts[0] {
            case "page": args["kind"] = "page"; args["id"] = JSON(parts[1]); args["title"] = JSON(it.title)
            case "user": args["kind"] = "user"; args["id"] = JSON(parts[1]); args["title"] = JSON(it.title)
            case "date": args["kind"] = "date"; args["date"] = JSON(parts[1])
            default:
                // 新建页面（作为当前页面的子页面）再提及它
                guard let s = Workspaces.shared.session, let m = try? await s.createPage(space: e.page?.spaceID, parent: e.pageID, title: parts[1]) else { return }
                args["kind"] = "page"; args["id"] = JSON(m.id); args["title"] = JSON(m.title)
            }
            await e.apply("pick", args: args, sel: sel)
        }
    }
}

/// 浮动格式栏（选中文字时出现在上方）：转换为、粗体、斜体、下划线、删除线、行内代码、公式、链接、颜色、评论、添加到聊天。
final class FormatBar: FlippedView {
    weak var editor: PageEditorView?
    weak var leaf: LeafTextView?
    private var panel: PopupPanel?
    private var buttons: [(String, String, NSRect)] = []
    private var hover: String?

    init(editor: PageEditorView) {
        self.editor = editor
        super.init(frame: NSRect(x: 0, y: 0, width: 420, height: 36))
    }
    required init?(coder: NSCoder) { fatalError() }

    private let items: [(String, String)] = [("turn", "text"), ("bold", "bold"), ("italic", "italic"), ("underline", "underline"), ("strike", "strike"), ("code", "inline-code"),
                                             ("math", "math"), ("link", "link"), ("color", "palette"), ("comment", "comment"), ("chat", "assistant")]

    func show(for v: LeafTextView, rect: NSRect) {
        leaf = v
        var x: CGFloat = 6
        buttons = items.map { (k, icon) in
            let w: CGFloat = k == "turn" ? 64 : 30
            defer { x += w + 2 }
            return (k, icon, NSRect(x: x, y: 4, width: w, height: 28))
        }
        let size = NSSize(width: x + 4, height: 36)
        frame.size = size
        needsDisplay = true
        let anchor = rect.offsetBy(dx: 0, dy: -46)
        if let p = panel {
            guard let win = v.window else { return }
            let r = win.convertToScreen(v.convert(anchor, to: nil))
            p.setFrameOrigin(NSPoint(x: r.minX, y: r.maxY + 6))
            return
        }
        let p = PopupPanel(content: self, size: size)
        p.box.color = Palette.color("bg-elev")
        p.onClose = { [weak self] in guard let self else { return }; self.panel = nil; self.editor?.formatBarClosed(self) }
        panel = p
        p.show(below: NSRect(x: anchor.minX, y: anchor.minY, width: 1, height: 1), of: v, makeKey: false)
        if let win = v.window {
            let r = win.convertToScreen(v.convert(rect, to: nil))
            p.setFrameOrigin(NSPoint(x: r.minX, y: r.maxY + 8))
        }
    }

    func dismiss() { panel?.dismiss(); panel = nil }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeAlways, .inVisibleRect], owner: self))
    }
    override func mouseMoved(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        let h = buttons.first { $0.2.contains(p) }?.0
        if h != hover { hover = h; needsDisplay = true }
    }
    override func mouseExited(with event: NSEvent) { hover = nil; needsDisplay = true }

    override func draw(_ dirtyRect: NSRect) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        for (k, icon, r) in buttons {
            if hover == k { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill() }
            if k == "turn" {
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-2")]
                (tr("editor.text") as NSString).draw(at: NSPoint(x: r.minX + 8, y: r.minY + 6), withAttributes: a)
                Icons.draw("chevron-down", in: NSRect(x: r.maxX - 18, y: r.midY - 5, width: 10, height: 10), color: Palette.color("text-3"), ctx: ctx)
                Palette.color("border").setFill()
                NSRect(x: r.maxX + 1, y: 8, width: 1, height: 20).fill()
                continue
            }
            Icons.draw(icon, in: r.insetBy(dx: 7, dy: 6), color: Palette.color("text-2"), ctx: ctx)
        }
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        guard let k = buttons.first(where: { $0.2.contains(p) })?.0, let v = leaf, let e = editor else { return }
        let rect = buttons.first { $0.0 == k }!.2
        switch k {
        case "turn":
            NSMenu(items: BlockMenu.turnIntoItems(editor: e, ids: [v.blockID])).popUp(positioning: nil, at: NSPoint(x: rect.minX, y: rect.maxY), in: self)
        case "bold", "italic", "underline", "strike", "code": _ = e.leafCommand(v, "toggle_mark", args: ["mark": JSON(k)])
        case "math": _ = e.leafCommand(v, "inline_math", args: [:])
        case "link": _ = e.leafCommand(v, "edit_link", args: [:])
        case "color":
            var items: [NSMenuItem] = []
            let m = NSMenu(items: [])
            m.heading(tr("editor.textColor"))
            items.append(menuItem(tr("editor.default")) { _ = e.leafCommand(v, "set_text_color", args: ["color": ""]) })
            for c in Palette.colorNames { items.append(Self.colorItem(c, bg: false) { _ = e.leafCommand(v, "set_text_color", args: ["color": JSON(c)]) }) }
            items.forEach { m.addItem($0) }
            m.heading(tr("editor.background"))
            m.addItem(menuItem(tr("editor.default")) { _ = e.leafCommand(v, "set_highlight", args: ["color": ""]) })
            for c in Palette.colorNames { m.addItem(Self.colorItem(c, bg: true) { _ = e.leafCommand(v, "set_highlight", args: ["color": JSON(c)]) }) }
            m.popUp(positioning: nil, at: NSPoint(x: rect.minX, y: rect.maxY), in: self)
        case "comment": e.page?.addComment(from: v)
        case "chat": e.addSelectionToChat(v)
        default: break
        }
    }

    static func colorItem(_ c: String, bg: Bool, _ fn: @escaping () -> Void) -> NSMenuItem {
        let it = menuItem(tr("colors." + c), fn)
        let im = NSImage(size: NSSize(width: 18, height: 18), flipped: true) { r in
            let box = r.insetBy(dx: 1, dy: 1)
            (bg ? Palette.color("cb-" + c) : Palette.color("bg")).setFill()
            let p = NSBezierPath(roundedRect: box, xRadius: 3, yRadius: 3)
            p.fill()
            Palette.color("border").setStroke(); p.stroke()
            let a: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 11, weight: .semibold), .foregroundColor: bg ? Palette.color("text") : Palette.color("c-" + c)]
            ("A" as NSString).draw(at: NSPoint(x: 5, y: 2), withAttributes: a)
            return true
        }
        it.image = im
        return it
    }
}

/// 块左侧的把手：「+」与拖动把手（点开块菜单，拖动移动块）。
final class BlockHandle: FlippedView, NSDraggingSource {
    static let blockType = NSPasteboard.PasteboardType("cn.lemonit.lemonnote.blocks")
    static let blocksJSON = NSPasteboard.PasteboardType("cn.lemonit.lemonnote.blocks-json")
    weak var editor: PageEditorView?
    var blockID = ""
    var menuOpen = false
    private var hover = 0
    private var downPoint: NSPoint?

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect], owner: self))
    }
    override func mouseMoved(with event: NSEvent) { let x = convert(event.locationInWindow, from: nil).x; let h = x < 22 ? 1 : 2; if h != hover { hover = h; needsDisplay = true } }
    override func mouseExited(with event: NSEvent) { hover = 0; needsDisplay = true }

    override func draw(_ dirtyRect: NSRect) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        let plus = NSRect(x: 0, y: 0, width: 22, height: 24), grip = NSRect(x: 24, y: 0, width: 18, height: 24)
        if hover == 1 { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: plus, xRadius: 4, yRadius: 4).fill() }
        if hover == 2 { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: grip, xRadius: 4, yRadius: 4).fill() }
        Icons.draw("plus", in: plus.insetBy(dx: 3, dy: 4), color: Palette.color("text-3"), ctx: ctx)
        Icons.draw("grip", in: grip.insetBy(dx: 0, dy: 3), color: Palette.color("text-3"), ctx: ctx)
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if p.x < 22 { editor?.addBelow(blockID); return }
        downPoint = p
    }

    override func mouseDragged(with event: NSEvent) {
        guard let s = downPoint, let e = editor else { return }
        let p = convert(event.locationInWindow, from: nil)
        guard hypot(p.x - s.x, p.y - s.y) > 4 else { return }
        downPoint = nil
        let ids = e.selectedBlocks.contains(blockID) ? e.selectedBlocks : [blockID]
        let item = NSPasteboardItem()
        item.setString(ids.joined(separator: ","), forType: BlockHandle.blockType)
        if ids.count == 1 { item.setString(blockID, forType: .string) }
        let di = NSDraggingItem(pasteboardWriter: item)
        let img = NSImage(size: NSSize(width: 160, height: 26), flipped: true) { r in
            Palette.color("accent-soft").setFill(); NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill()
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: Palette.color("text")]
            (tr("mac.editor.moveBlocks", ["n": String(ids.count)]) as NSString).draw(at: NSPoint(x: 8, y: 5), withAttributes: a)
            return true
        }
        di.setDraggingFrame(NSRect(x: 0, y: 0, width: 160, height: 26), contents: img)
        beginDraggingSession(with: [di], event: event, source: self)
    }

    override func mouseUp(with event: NSEvent) {
        if downPoint != nil { downPoint = nil; editor?.blockMenu(blockID, from: self) }
    }

    func draggingSession(_ session: NSDraggingSession, sourceOperationMaskFor context: NSDraggingContext) -> NSDragOperation { context == .withinApplication ? .move : .copy }
}

/// 块菜单（把手点开）：转换为、颜色、复制、删除、上下移、复制块链接、添加到聊天、评论（同网页版 BlockMenu.vue）。
enum BlockMenu {
    static let turnIntoArgs: [String: JSON] = [
        "text": ["type": "paragraph"], "h1": ["type": "heading", "attrs": ["level": 1]], "h2": ["type": "heading", "attrs": ["level": 2]],
        "h3": ["type": "heading", "attrs": ["level": 3]], "todo": ["type": "taskList"], "bullet": ["type": "bulletList"],
        "numbered": ["type": "orderedList"], "toggle": ["type": "toggle"], "code": ["type": "codeBlock"], "quote": ["type": "blockquote"], "callout": ["type": "callout"],
    ]
    static let turnOrder: [(String, String)] = [("text", "text"), ("h1", "h1"), ("h2", "h2"), ("h3", "h3"), ("bullet", "list-bullet"), ("numbered", "list-number"),
                                                ("todo", "list-check"), ("toggle", "toggle"), ("quote", "quote"), ("callout", "callout"), ("code", "code")]

    static func turnIntoItems(editor: PageEditorView, ids: [String]) -> [NSMenuItem] {
        turnOrder.map { k, icon in
            menuItem(tr("editor." + k), icon: icon) { [weak editor] in
                guard let e = editor else { return }
                Task { await e.apply("turn_into", args: ["type": JSON(k)], blockIDs: ids, sel: ["kind": "blocks", "ids": JSON(ids)]) }
            }
        }
    }

    static func menu(editor e: PageEditorView, ids: [String]) -> NSMenu {
        let m = NSMenu(items: [])
        let sel: JSON = ["kind": "blocks", "ids": JSON(ids)]
        m.addItem(submenuItem(tr("editor.turnInto"), icon: "refresh", turnIntoItems(editor: e, ids: ids)))
        var colors: [NSMenuItem] = [menuItem(tr("editor.default")) { Task { await e.apply("set_color", args: ["color": .null], blockIDs: ids, sel: sel) } }]
        for c in Palette.colorNames { colors.append(FormatBar.colorItem(c, bg: false) { Task { await e.apply("set_color", args: ["color": JSON(c)], blockIDs: ids, sel: sel) } }) }
        colors.append(.separator())
        for c in Palette.colorNames { colors.append(FormatBar.colorItem(c, bg: true) { Task { await e.apply("set_color", args: ["color": JSON(c + "_background")], blockIDs: ids, sel: sel) } }) }
        m.addItem(submenuItem(tr("editor.color"), icon: "palette", colors))
        m.addItem(.separator())
        m.addItem(menuItem(tr("editor.duplicateBlock"), icon: "duplicate", key: "d") { Task { await e.apply("duplicate", blockIDs: ids, sel: sel) } })
        m.addItem(menuItem(tr("mac.editor.moveUp"), icon: "arrow-up") { e.moveBlocksViaCore(ids, up: true) })
        m.addItem(menuItem(tr("mac.editor.moveDown"), icon: "arrow-down") { e.moveBlocksViaCore(ids, up: false) })
        m.addItem(menuItem(tr("mac.menu.copyMarkdown"), icon: "markdown") { e.copyBlocks(ids, cut: false) })
        if ids.count == 1, let j = e.json(of: ids[0]), let h = PM.heading(j) {
            m.addItem(menuItem(tr("mac.bookmark.addHeading"), icon: "star") {
                Task {
                    _ = try? await API.post("/api/bookmarks", ["kind": "block", "target": ["page_id": JSON(e.pageID), "block_id": JSON(ids[0])], "title": JSON(h.1)])
                    await Workspaces.shared.session?.loadSide()
                    Toast.success(tr("mac.bookmark.added"))
                }
            })
        }
        if ids.count == 1 {
            m.addItem(menuItem(tr("editor.copyBlockLink"), icon: "link") {
                Clipboard.copy("lemon://page/\(e.pageID)#\(ids[0])")
                Toast.success(tr("common.copied"))
            })
        }
        m.addItem(menuItem(tr("editor.addToChat"), icon: "assistant") {
            let text = ids.compactMap { e.json(of: $0) }.map { PM.allText($0) }.joined(separator: "\n")
            LemonNoteApp.delegate?.main?.addToChat(["kind": "selection", "id": JSON(ids[0]), "page_id": JSON(e.pageID), "block_ids": JSON(ids), "text": JSON(String(text.prefix(2000))), "title": JSON(e.page?.titleText ?? "")])
        })
        m.addItem(.separator())
        m.addItem(menuItem(tr("editor.deleteBlock"), icon: "trash", danger: true) { e.deleteBlocks(ids) })
        return m
    }
}

/// 选一个页面（页面链接块、移动到、模板）：搜索框 + 列表。
final class PagePicker: NSView, NSTextFieldDelegate {
    private let field = NSTextField.input("", placeholder: tr("io.searchPages"))
    private let list = PickListView()
    private var panel: PopupPanel?
    private var done: ((String?) -> Void)?
    private var picked = false
    private var seq = 0
    var filter: ((PageMeta) -> Bool)?

    static func show(from view: NSView, rect: NSRect, filter: ((PageMeta) -> Bool)? = nil, _ done: @escaping (String?) -> Void) {
        let v = PagePicker(frame: NSRect(x: 0, y: 0, width: 360, height: 360))
        v.filter = filter
        v.done = done
        let p = PopupPanel(content: v, size: v.frame.size)
        v.panel = p
        p.onClose = { [weak v] in if let v, !v.picked { v.done?(nil) } }
        p.show(below: rect, of: view)
        p.makeFirstResponder(v.field)
        v.search()
    }

    override init(frame: NSRect) {
        super.init(frame: frame)
        field.frame = NSRect(x: 10, y: frame.height - 36, width: frame.width - 20, height: 26)
        field.delegate = self
        addSubview(field)
        list.frame = NSRect(x: 0, y: 0, width: frame.width, height: frame.height - 44)
        addSubview(list)
        list.list.onPick = { [weak self] it in
            guard let self else { return }
            self.picked = true
            let cb = self.done
            self.panel?.dismiss()
            cb?(it.id)
        }
    }
    required init?(coder: NSCoder) { fatalError() }

    func controlTextDidChange(_ obj: Notification) { search() }

    func control(_ control: NSControl, textView: NSTextView, doCommandBy sel: Selector) -> Bool {
        switch sel {
        case #selector(NSResponder.moveDown(_:)): list.list.move(1); return true
        case #selector(NSResponder.moveUp(_:)): list.list.move(-1); return true
        case #selector(NSResponder.insertNewline(_:)): list.list.pickCurrent(); return true
        default: return false
        }
    }

    private func search() {
        guard let s = Workspaces.shared.session else { return }
        let q = field.stringValue
        seq += 1
        let my = seq
        Task {
            var out: [PickItem] = []
            if !q.isEmpty, let r = try? await API.get("/api/search", ["mode": "titles", "q": q, "limit": "30"]) {
                for p in TitleSearch.results(r) {
                    let id = p["id"].string ?? p["page_id"].str
                    if let m = s.meta(id), let f = filter, !f(m) { continue }
                    out.append(PickItem(id: id, title: p["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled"), subtitle: s.path(of: id), icon: p["icon"].string.flatMap { $0.isEmpty ? nil : $0 } ?? "page"))
                }
            } else {
                let recent = Recent.ids()
                let metas = (recent.compactMap { s.meta($0) } + s.pages.values.filter { !$0.isFile && $0.databaseID.isEmpty }.sorted { $0.updatedAt > $1.updatedAt })
                var seen = Set<String>()
                for m in metas where !seen.contains(m.id) && (q.isEmpty || m.title.localizedCaseInsensitiveContains(q)) && (filter?(m) ?? true) && !m.trashed {
                    seen.insert(m.id)
                    out.append(PickItem(id: m.id, title: m.displayTitle, subtitle: s.path(of: m.id), icon: m.icon.isEmpty ? (m.isDatabase ? "database" : "page") : m.icon))
                    if out.count >= 40 { break }
                }
            }
            guard my == self.seq else { return }
            self.list.list.emptyText = tr("io.noPages")
            self.list.list.items = out
            self.list.needsLayout = true
        }
    }
}

/// 日期提及点击：打开那一天的日记。
enum DailyLink {
    static func open(dateString: String) {
        let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
        guard let d = f.date(from: String(dateString.prefix(10))), let m = LemonNoteApp.delegate?.main else { return }
        Task { await Daily.open(date: d, in: m) }
    }
}

/// 快速切换搜索（§13.7.1 mode=titles）：结果是 {meta, path, score, match, alias}，摊平成 {id, title, icon, kind, path}。
enum TitleSearch {
    static func results(_ r: JSON) -> [JSON] {
        let list = r["results"].arrayValue.isEmpty ? r["pages"].arrayValue : r["results"].arrayValue
        return list.map { x in
            guard x["meta"].isObject else { return x }
            var m = x["meta"]
            m["path"] = x["path"]
            if !x["alias"].str.isEmpty { m["alias"] = x["alias"] }
            return m
        }
    }
}
