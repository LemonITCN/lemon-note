import AppKit

// 思维导图编辑（docs/desktop.md §12.8）：布局与渲染在核心（render.mindmap → {scene, nodes, links}），编辑走 mindmap.edit；
// 界面负责命中、原生文本框改字、键盘操作（Tab 子节点、回车同级、Delete 删除、方向键移动选中、空格编辑、拖动改父节点）。
// 核心没有接上公共渲染引擎时用下面的 MindmapFallback（同样的数据与操作，界面自己排一个简单布局、原生绘制）。

enum MindmapEditor {
    static func open(data: JSON, editable: Bool, in w: NSWindow?, _ done: @escaping (JSON) -> Void) {
        let c = MindmapWindow(data: data, editable: editable, done: done)
        c.present(over: w)
    }
}

final class MindmapWindow: PanelWindow {
    let canvas: MindmapCanvas
    private let done: (JSON) -> Void
    private let layoutPop = NSPopUpButton()

    init(data: JSON, editable: Bool, done: @escaping (JSON) -> Void) {
        canvas = MindmapCanvas(data: data, editable: editable)
        self.done = done
        super.init(title: tr("editor.mindmap"), size: NSSize(width: 1120, height: 740))
        window?.minSize = NSSize(width: 640, height: 420)
        let bar = ToolbarView(height: 42)
        for (k, l) in [("logical", "mac.mindmap.layout.logical"), ("mind", "mac.mindmap.layout.mind"), ("org", "mac.mindmap.layout.org"), ("tree", "mac.mindmap.layout.tree")] {
            layoutPop.addItem(withTitle: tr(l))
            layoutPop.lastItem?.representedObject = k
        }
        let cur = data["layout"].string ?? "logical"
        layoutPop.selectItem(at: ["logical", "mind", "org", "tree"].firstIndex(of: MindmapFallback.normLayout(cur)) ?? 0)
        layoutPop.target = self
        layoutPop.action = #selector(layoutChanged)
        layoutPop.isEnabled = editable
        layoutPop.controlSize = .small
        bar.add(layoutPop)
        bar.separator()
        if editable {
            bar.add(TextButton(tr("mac.mindmap.addChild"), icon: "plus") { [weak self] in self?.canvas.command("add_child") })
            bar.add(TextButton(tr("mac.mindmap.addSibling"), icon: "plus") { [weak self] in self?.canvas.command("add_sibling") })
            bar.add(GhostIconButton("trash", size: 15, tooltip: tr("common.delete")) { [weak self] in self?.canvas.command("delete") })
        }
        bar.flexible()
        bar.add(NSTextField.label(tr("mac.mindmap.keysHint"), font: Theme.smallFont, color: Palette.color("text-3")))
        bar.add(GhostIconButton("view:fit", size: 15, tooltip: tr("mac.diagram.fit")) { [weak self] in self?.canvas.fit() })
        bar.add(Button(title: tr("common.done"), primary: true) { [weak self] in self?.close() })
        let root = FlippedView(frame: NSRect(x: 0, y: 0, width: 1120, height: 740))
        root.addSubview(bar)
        root.addSubview(canvas)
        bar.frame = NSRect(x: 0, y: 0, width: 1120, height: 42)
        bar.translatesAutoresizingMaskIntoConstraints = true
        bar.autoresizingMask = [.width]
        canvas.frame = NSRect(x: 0, y: 42, width: 1120, height: 698)
        canvas.autoresizingMask = [.width, .height]
        window?.contentView = root
        window?.initialFirstResponder = canvas
        canvas.refresh(fit: true)
        ResourceCounter.shared.inc("mindmap_editor")
    }
    required init?(coder: NSCoder) { fatalError() }

    @objc private func layoutChanged() {
        let l = (layoutPop.selectedItem?.representedObject as? String) ?? "logical"
        canvas.edit("set_layout", ["layout": JSON(l)])
    }

    override func windowWillClose(_ notification: Notification) {
        canvas.commitText()
        if canvas.changed { done(canvas.data) }
        canvas.teardown()
        ResourceCounter.shared.dec("mindmap_editor")
        super.windowWillClose(notification)
    }
}

/// 画布：节点框来自 render.mindmap 的 nodes（或兜底布局），有 scene 就画 scene，否则原生画框与连线。
final class MindmapCanvas: NSView, NSTextFieldDelegate {
    private(set) var data: JSON
    let editable: Bool
    private(set) var changed = false
    private var scene: Scene?
    private var nodes: [JSON] = []
    private var links: [JSON] = []
    private var selected = ""
    private var offset = CGPoint(x: 40, y: 40)
    private var zoom: CGFloat = 1
    private var undoStack: [JSON] = []
    private var redoStack: [JSON] = []
    private var editor: NSTextField?
    private var editingID = ""
    private var dragStart: NSPoint?
    private var dragNode = ""
    private var dragNow: NSPoint?
    private var panning = false
    private var seq = 0

    init(data: JSON, editable: Bool) {
        var d = data
        if !d["root"].isObject { d = ["root": ["text": JSON(tr("mac.mindmap.center"))], "layout": "logicalStructure"] }
        self.data = d
        self.editable = editable
        super.init(frame: .zero)
        Theme.changed.on(self) { [weak self] in self?.refresh() }
        wantsLayer = true
    }
    required init?(coder: NSCoder) { fatalError() }

    override var isFlipped: Bool { true }
    override var acceptsFirstResponder: Bool { true }

    func teardown() { scene = nil; nodes = []; editor?.removeFromSuperview() }

    // MARK: 数据

    func refresh(fit: Bool = false) {
        seq += 1
        let my = seq
        let p: JSON = ["data": data, "layout": JSON(MindmapFallback.normLayout(data["layout"].str)), "theme": JSON(Theme.isDark ? "dark" : "light"),
                       "selected": selected.isEmpty ? [] : [JSON(selected)]]
        Task { [weak self] in
            var r = (try? await Core.shared.call("render.mindmap", p)) ?? .null
            if r["nodes"].arrayValue.isEmpty || !r["error"].isNull { r = MindmapFallback.render(p) }
            guard let self, my == self.seq else { return }
            self.nodes = r["nodes"].arrayValue
            self.links = r["links"].arrayValue
            self.scene = r["scene"].isObject && r["scene"]["items"].isArray ? Scene(r["scene"]) : nil
            if self.selected.isEmpty || !self.nodes.contains(where: { $0["id"].str == self.selected }) { self.selected = self.nodes.first?["id"].str ?? "" }
            if fit { self.fit() } else { self.ensureVisible(self.selected) }
            self.needsDisplay = true
        }
    }

    func edit(_ op: String, _ args: JSON, then: (() -> Void)? = nil) {
        guard editable else { return }
        let before = data
        Task { [weak self] in
            guard let self else { return }
            let p: JSON = ["data": self.data, "op": JSON(op), "args": args]
            var r = (try? await Core.shared.call("mindmap.edit", p)) ?? .null
            if !r["data"].isObject { r = MindmapFallback.edit(p) }
            guard r["data"].isObject else { return }
            self.undoStack.append(before)
            if self.undoStack.count > 200 { self.undoStack.removeFirst() }
            self.redoStack.removeAll()
            self.data = r["data"]
            self.changed = true
            if !r["selected"].str.isEmpty { self.selected = r["selected"].str }
            self.refresh(fit: op == "set_layout")
            then?()
        }
    }

    func command(_ c: String) {
        guard !selected.isEmpty else { return }
        switch c {
        case "add_child": edit("add_child", ["id": JSON(selected), "text": JSON(tr("mac.mindmap.newNode"))]) { [weak self] in self?.beginEditSoon() }
        case "add_sibling":
            if isRoot(selected) { command("add_child"); return }
            edit("add_sibling", ["id": JSON(selected), "text": JSON(tr("mac.mindmap.newNode"))]) { [weak self] in self?.beginEditSoon() }
        case "delete": if !isRoot(selected) { edit("delete", ["ids": [JSON(selected)]]) }
        default: break
        }
    }

    private func isRoot(_ id: String) -> Bool { nodes.first { $0["id"].str == id }?["depth"].intValue == 0 }

    private func beginEditSoon() {
        Task { [weak self] in
            try? await Task.sleep(nanoseconds: 150_000_000)
            self?.beginEdit()
        }
    }

    // MARK: 坐标

    private func toView(_ r: CGRect) -> CGRect { CGRect(x: r.minX * zoom + offset.x, y: r.minY * zoom + offset.y, width: r.width * zoom, height: r.height * zoom) }
    private func toCanvas(_ p: NSPoint) -> CGPoint { CGPoint(x: (p.x - offset.x) / zoom, y: (p.y - offset.y) / zoom) }
    private func box(_ n: JSON) -> CGRect { CGRect(x: n["x"].dbl, y: n["y"].dbl, width: n["w"].dbl, height: n["h"].dbl) }

    func fit() {
        guard !nodes.isEmpty else { return }
        let all = nodes.map(box).reduce(CGRect.null) { $0.union($1) }
        let z = min(1.4, max(0.3, min((bounds.width - 80) / max(1, all.width), (bounds.height - 80) / max(1, all.height))))
        zoom = z
        offset = CGPoint(x: (bounds.width - all.width * z) / 2 - all.minX * z, y: (bounds.height - all.height * z) / 2 - all.minY * z)
        needsDisplay = true
    }

    private func ensureVisible(_ id: String) {
        guard let n = nodes.first(where: { $0["id"].str == id }) else { return }
        let r = toView(box(n))
        let inner = bounds.insetBy(dx: 30, dy: 30)
        if inner.contains(r) { return }
        if r.maxX > inner.maxX { offset.x -= r.maxX - inner.maxX }
        if r.minX < inner.minX { offset.x += inner.minX - r.minX }
        if r.maxY > inner.maxY { offset.y -= r.maxY - inner.maxY }
        if r.minY < inner.minY { offset.y += inner.minY - r.minY }
    }

    private func node(at p: NSPoint) -> JSON? {
        let c = toCanvas(p)
        return nodes.last { box($0).insetBy(dx: -2, dy: -2).contains(c) }
    }

    private func toggleRect(_ n: JSON) -> CGRect? {
        let t = n["toggle"].arrayValue
        guard t.count == 4 else { return nil }
        return CGRect(x: t[0].dbl, y: t[1].dbl, width: t[2].dbl, height: t[3].dbl)
    }

    // MARK: 绘制

    override func draw(_ dirtyRect: NSRect) {
        Palette.color("bg").setFill()
        dirtyRect.fill()
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        ctx.saveGState()
        ctx.translateBy(x: offset.x, y: offset.y)
        ctx.scaleBy(x: zoom, y: zoom)
        if let s = scene {
            s.drawNodes(s.nodes, in: ctx, offsets: [:])
        } else {
            drawNative(ctx)
        }
        ctx.restoreGState()
        // 选中框、拖动目标（原生叠加）
        if let n = nodes.first(where: { $0["id"].str == selected }) {
            let r = toView(box(n)).insetBy(dx: -3, dy: -3)
            let p = NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6)
            p.lineWidth = 2
            Palette.color("accent").setStroke()
            p.stroke()
        }
        if !dragNode.isEmpty, let now = dragNow {
            if let target = node(at: now), target["id"].str != dragNode {
                let p = NSBezierPath(roundedRect: toView(box(target)).insetBy(dx: -4, dy: -4), xRadius: 7, yRadius: 7)
                p.lineWidth = 2
                p.setLineDash([4, 3], count: 2, phase: 0)
                Palette.color("accent").setStroke()
                p.stroke()
            }
            if let n = nodes.first(where: { $0["id"].str == dragNode }), let s = dragStart {
                var r = toView(box(n))
                r.origin.x += now.x - s.x
                r.origin.y += now.y - s.y
                Palette.color("accent-soft").setFill()
                NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6).fill()
            }
        }
    }

    /// 兜底绘制：连线（贝塞尔）+ 节点框与文字（根与一级节点实心，其余下划线样式，同 simple-mind-map 默认主题）
    private func drawNative(_ ctx: CGContext) {
        let byID = Dictionary(nodes.map { ($0["id"].str, $0) }, uniquingKeysWith: { a, _ in a })
        let layout = MindmapFallback.normLayout(data["layout"].str)
        ctx.setLineWidth(1.5)
        ctx.setStrokeColor(Palette.color("text-3").cgColor)
        for l in links {
            guard let a = byID[l["from"].str], let b = byID[l["to"].str] else { continue }
            let ra = box(a), rb = box(b)
            let path = CGMutablePath()
            if layout == "org" {
                path.move(to: CGPoint(x: ra.midX, y: ra.maxY)); path.addLine(to: CGPoint(x: ra.midX, y: (ra.maxY + rb.minY) / 2))
                path.addLine(to: CGPoint(x: rb.midX, y: (ra.maxY + rb.minY) / 2)); path.addLine(to: CGPoint(x: rb.midX, y: rb.minY))
            } else if layout == "tree" {
                path.move(to: CGPoint(x: ra.minX + 12, y: ra.maxY)); path.addLine(to: CGPoint(x: ra.minX + 12, y: rb.midY)); path.addLine(to: CGPoint(x: rb.minX, y: rb.midY))
            } else {
                let left = rb.midX < ra.midX
                let s = CGPoint(x: left ? ra.minX : ra.maxX, y: ra.midY), e = CGPoint(x: left ? rb.maxX : rb.minX, y: rb.midY)
                path.move(to: s)
                path.addCurve(to: e, control1: CGPoint(x: (s.x + e.x) / 2, y: s.y), control2: CGPoint(x: (s.x + e.x) / 2, y: e.y))
            }
            ctx.addPath(path)
            ctx.strokePath()
        }
        for n in nodes {
            let r = box(n)
            let depth = n["depth"].intValue
            let text = n["text"].str
            if depth == 0 {
                Palette.color("accent").setFill()
                NSBezierPath(roundedRect: r, xRadius: 8, yRadius: 8).fill()
            } else if depth == 1 {
                Palette.color("bg-soft").setFill()
                let p = NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6)
                p.fill()
                Palette.color("border").setStroke()
                p.stroke()
            }
            let a: [NSAttributedString.Key: Any] = [.font: MindmapFallback.font(depth), .foregroundColor: depth == 0 ? NSColor.white : Palette.color("text")]
            let ts = (text as NSString).size(withAttributes: a)
            (text as NSString).draw(at: NSPoint(x: r.minX + (r.width - ts.width) / 2, y: r.minY + (r.height - ts.height) / 2), withAttributes: a)
            if depth >= 2 {
                Palette.color("text-3").setFill()
                NSRect(x: r.minX, y: r.maxY - 1, width: r.width, height: 1.2).fill()
            }
            if !n["note"].str.isEmpty {
                Icons.draw("comment", in: NSRect(x: r.maxX - 14, y: r.minY + 2, width: 11, height: 11), color: Palette.color("text-3"), ctx: NSGraphicsContext.current!.cgContext)
            }
            if let t = toggleRect(n) {
                let folded = n["collapsed"].boolValue
                Palette.color("bg").setFill()
                let c = NSBezierPath(ovalIn: t)
                c.fill()
                Palette.color("text-3").setStroke()
                c.stroke()
                if folded {
                    let s = "\(n["children"].intValue)" as NSString
                    let fa: [NSAttributedString.Key: Any] = [.font: Theme.font(9, .medium), .foregroundColor: Palette.color("text-2")]
                    let sz = s.size(withAttributes: fa)
                    s.draw(at: NSPoint(x: t.midX - sz.width / 2, y: t.midY - sz.height / 2), withAttributes: fa)
                } else {
                    NSRect(x: t.minX + 3, y: t.midY - 0.6, width: t.width - 6, height: 1.2).fill()
                }
            }
        }
    }

    // MARK: 鼠标

    override func mouseDown(with e: NSEvent) {
        window?.makeFirstResponder(self)
        commitText()
        let p = convert(e.locationInWindow, from: nil)
        let c = toCanvas(p)
        if let t = nodes.first(where: { toggleRect($0)?.insetBy(dx: -3, dy: -3).contains(c) == true }) {
            edit("toggle_collapse", ["id": t["id"]])
            return
        }
        if let n = node(at: p) {
            selected = n["id"].str
            needsDisplay = true
            if e.clickCount == 2 { beginEdit(); return }
            dragStart = p
            dragNode = editable && n["depth"].intValue > 0 ? selected : ""
        } else {
            dragStart = p
            panning = true
        }
    }

    override func mouseDragged(with e: NSEvent) {
        let p = convert(e.locationInWindow, from: nil)
        if panning, let s = dragStart {
            offset.x += p.x - s.x
            offset.y += p.y - s.y
            dragStart = p
            needsDisplay = true
        } else if !dragNode.isEmpty {
            dragNow = p
            needsDisplay = true
        }
    }

    override func mouseUp(with e: NSEvent) {
        defer { dragStart = nil; dragNode = ""; dragNow = nil; panning = false; needsDisplay = true }
        guard !dragNode.isEmpty, let now = dragNow, let target = node(at: now), target["id"].str != dragNode else { return }
        edit("move", ["id": JSON(dragNode), "parent": target["id"]])
    }

    override func scrollWheel(with e: NSEvent) {
        if e.modifierFlags.contains(.command) {
            zoomBy(e.scrollingDeltaY > 0 ? 1.08 : 1 / 1.08, at: convert(e.locationInWindow, from: nil))
        } else {
            offset.x += e.scrollingDeltaX
            offset.y += e.scrollingDeltaY
            needsDisplay = true
        }
    }

    override func magnify(with e: NSEvent) { zoomBy(1 + e.magnification, at: convert(e.locationInWindow, from: nil)) }

    private func zoomBy(_ f: CGFloat, at p: NSPoint) {
        let c = toCanvas(p)
        zoom = min(3, max(0.2, zoom * f))
        offset = CGPoint(x: p.x - c.x * zoom, y: p.y - c.y * zoom)
        needsDisplay = true
    }

    // MARK: 键盘

    override func keyDown(with e: NSEvent) {
        let cmd = e.modifierFlags.contains(.command)
        if cmd, e.charactersIgnoringModifiers == "z" {
            if e.modifierFlags.contains(.shift) { redo() } else { undo() }
            return
        }
        if cmd, e.charactersIgnoringModifiers == "0" { fit(); return }
        switch e.keyCode {
        case 48: command("add_child")                               // Tab
        case 36, 76: command("add_sibling")                         // 回车
        case 51, 117: command("delete")                             // Delete
        case 49, 120: beginEdit()                                   // 空格 / F2
        case 123: moveSelection(dx: -1, dy: 0)
        case 124: moveSelection(dx: 1, dy: 0)
        case 125: moveSelection(dx: 0, dy: 1)
        case 126: moveSelection(dx: 0, dy: -1)
        case 53: window?.performClose(nil)
        default: super.keyDown(with: e)
        }
    }

    /// 方向键：在该方向上找最近的节点
    private func moveSelection(dx: CGFloat, dy: CGFloat) {
        guard let cur = nodes.first(where: { $0["id"].str == selected }) else { return }
        let c = box(cur)
        var best: (String, CGFloat)?
        for n in nodes where n["id"].str != selected {
            let r = box(n)
            let vx = r.midX - c.midX, vy = r.midY - c.midY
            let along = vx * dx + vy * dy
            guard along > 4 else { continue }
            let across = abs(vx * dy - vy * dx)
            let score = along + across * 2.5
            if best == nil || score < best!.1 { best = (n["id"].str, score) }
        }
        if let b = best { selected = b.0; ensureVisible(b.0); needsDisplay = true }
    }

    private func undo() {
        guard let prev = undoStack.popLast() else { return }
        redoStack.append(data)
        data = prev
        changed = true
        refresh()
    }

    private func redo() {
        guard let next = redoStack.popLast() else { return }
        undoStack.append(data)
        data = next
        changed = true
        refresh()
    }

    // MARK: 改字（原生文本框盖在 editable_text_rect 上）

    func beginEdit() {
        guard editable, let n = nodes.first(where: { $0["id"].str == selected }) else { return }
        commitText()
        let t = n["editable_text_rect"].arrayValue
        let rr = t.count == 4 ? CGRect(x: t[0].dbl, y: t[1].dbl, width: t[2].dbl, height: t[3].dbl) : box(n)
        var r = toView(rr).insetBy(dx: -6, dy: -3)
        r.size.width = max(r.width, 120)
        let f = NSTextField(frame: r)
        f.stringValue = n["text"].str
        f.font = MindmapFallback.font(n["depth"].intValue).withSize(MindmapFallback.font(n["depth"].intValue).pointSize * zoom)
        f.alignment = .center
        f.focusRingType = .none
        f.delegate = self
        f.target = self
        f.action = #selector(textDone)
        addSubview(f)
        window?.makeFirstResponder(f)
        f.currentEditor()?.selectAll(nil)
        editor = f
        editingID = selected
    }

    @objc private func textDone() {
        commitText()
        window?.makeFirstResponder(self)
    }

    func control(_ control: NSControl, textView: NSTextView, doCommandBy sel: Selector) -> Bool {
        if sel == #selector(NSResponder.cancelOperation(_:)) {
            editor?.removeFromSuperview()
            editor = nil
            window?.makeFirstResponder(self)
            return true
        }
        if sel == #selector(NSResponder.insertTab(_:)) {
            commitText()
            window?.makeFirstResponder(self)
            command("add_child")
            return true
        }
        return false
    }

    func controlTextDidEndEditing(_ obj: Notification) { commitText() }

    func commitText() {
        guard let f = editor else { return }
        editor = nil
        let text = f.stringValue
        f.removeFromSuperview()
        let id = editingID
        if nodes.first(where: { $0["id"].str == id })?["text"].str != text { edit("set_text", ["id": JSON(id), "text": JSON(text)]) }
    }

    override func menu(for event: NSEvent) -> NSMenu? {
        let p = convert(event.locationInWindow, from: nil)
        guard editable, let n = node(at: p) else { return nil }
        selected = n["id"].str
        needsDisplay = true
        return NSMenu(items: [
            menuItem(tr("mac.mindmap.addChild"), icon: "plus") { [weak self] in self?.command("add_child") },
            menuItem(tr("mac.mindmap.addSibling"), icon: "plus") { [weak self] in self?.command("add_sibling") },
            menuItem(tr("mac.mindmap.addParent"), icon: "plus") { [weak self] in self?.edit("add_parent", ["id": n["id"], "text": JSON(tr("mac.mindmap.newNode"))]) },
            menuItem(tr("mac.mindmap.editText"), icon: "edit") { [weak self] in self?.beginEdit() },
            menuItem(tr("mac.mindmap.note"), icon: "comment") { [weak self] in
                guard let self else { return }
                Task {
                    guard let s = await Dialogs.prompt(tr("mac.mindmap.note"), value: n["note"].str, in: self.window) else { return }
                    self.edit("set_note", ["id": n["id"], "note": JSON(s)])
                }
            },
            .separator(),
            menuItem(tr("common.delete"), icon: "trash", enabled: n["depth"].intValue > 0) { [weak self] in self?.command("delete") },
        ])
    }
}

// MARK: - 兜底：界面自己排版与编辑（核心 render.mindmap / mindmap.edit 不可用时）

enum MindmapFallback {
    /// simple-mind-map 的布局名 → 核心的四种
    static func normLayout(_ s: String) -> String {
        switch s {
        case "mindMap", "mind": return "mind"
        case "organizationStructure", "org": return "org"
        case "catalogOrganization", "timeline", "tree": return "tree"
        default: return "logical"
        }
    }

    static func font(_ depth: Int) -> NSFont { depth == 0 ? Theme.font(18, .semibold) : depth == 1 ? Theme.font(15, .medium) : Theme.font(13.5) }

    private final class N {
        var id: String; var text: String; var note: String; var depth: Int; var folded: Bool
        var kids: [N] = []
        var w: CGFloat = 0, h: CGFloat = 0, x: CGFloat = 0, y: CGFloat = 0, side = 1
        var sub: CGFloat = 0
        init(id: String, text: String, note: String, depth: Int, folded: Bool) { self.id = id; self.text = text; self.note = note; self.depth = depth; self.folded = folded }
    }

    private static func build(_ j: JSON, _ path: String, _ depth: Int) -> N {
        let n = N(id: j["id"].string ?? path, text: j["text"].str, note: j["note"].str, depth: depth, folded: j["collapsed"].boolValue)
        for (i, c) in j["children"].arrayValue.enumerated() { n.kids.append(build(c, path == "p:" ? "p:\(i)" : "\(path)/\(i)", depth + 1)) }
        let f = font(depth)
        let tw = ((n.text.isEmpty ? " " : n.text) as NSString).size(withAttributes: [.font: f]).width
        n.w = min(360, ceil(tw)) + (depth == 0 ? 40 : depth == 1 ? 28 : 10)
        n.h = depth == 0 ? 44 : depth == 1 ? 34 : 26
        return n
    }

    /// render.mindmap 兜底：{nodes, links}（不带 scene）
    static func render(_ p: JSON) -> JSON {
        let root = build(p["data"]["root"], "p:", 0)
        let layout = normLayout(p["layout"].string ?? p["data"]["layout"].str)
        let gapX: CGFloat = 48, gapY: CGFloat = 14
        func visible(_ n: N) -> [N] { n.folded ? [] : n.kids }
        switch layout {
        case "org":
            func width(_ n: N) -> CGFloat { let k = visible(n); n.sub = k.isEmpty ? n.w : max(n.w, k.map(width).reduce(0, +) + CGFloat(k.count - 1) * 20); return n.sub }
            func place(_ n: N, _ left: CGFloat, _ top: CGFloat) {
                n.x = left + (n.sub - n.w) / 2; n.y = top
                var x = left + (n.sub - (visible(n).map { $0.sub }.reduce(0, +) + CGFloat(max(0, visible(n).count - 1)) * 20)) / 2
                for k in visible(n) { place(k, x, top + n.h + 50); x += k.sub + 20 }
            }
            _ = width(root); place(root, 0, 0)
        case "tree":
            var y: CGFloat = 0
            func place(_ n: N, _ x: CGFloat) { n.x = x; n.y = y; y += n.h + 10; for k in visible(n) { place(k, x + 32) } }
            place(root, 0)
        default:
            func height(_ n: N) -> CGFloat { let k = visible(n); n.sub = k.isEmpty ? n.h : max(n.h, k.map(height).reduce(0, +) + CGFloat(k.count - 1) * gapY); return n.sub }
            func place(_ n: N, _ x: CGFloat, _ top: CGFloat, _ side: Int) {
                n.side = side
                n.x = side > 0 ? x : x - n.w
                n.y = top + (n.sub - n.h) / 2
                let ks = visible(n)
                var t = top + (n.sub - (ks.map { $0.sub }.reduce(0, +) + CGFloat(max(0, ks.count - 1)) * gapY)) / 2
                for k in ks { place(k, side > 0 ? n.x + n.w + gapX : n.x - gapX, t, side); t += k.sub + gapY }
            }
            if layout == "mind" {
                let ks = visible(root)
                let half = (ks.count + 1) / 2
                let right = Array(ks.prefix(half)), left = Array(ks.suffix(from: half))
                for k in ks { _ = height(k) }
                func column(_ list: [N], _ side: Int) {
                    let total = list.map { $0.sub }.reduce(0, +) + CGFloat(max(0, list.count - 1)) * gapY
                    var t = -total / 2
                    for k in list { place(k, side > 0 ? root.w / 2 + gapX : -root.w / 2 - gapX, t, side); t += k.sub + gapY }
                }
                root.x = -root.w / 2; root.y = -root.h / 2
                column(right, 1); column(left, -1)
            } else {
                _ = height(root); place(root, 0, 0, 1)
            }
        }
        var nodes: [JSON] = []
        var links: [JSON] = []
        func emit(_ n: N, _ parent: N?) {
            var j: JSON = ["id": JSON(n.id), "x": JSON(Double(n.x)), "y": JSON(Double(n.y)), "w": JSON(Double(n.w)), "h": JSON(Double(n.h)), "depth": JSON(n.depth),
                           "text": JSON(n.text), "note": JSON(n.note), "children": JSON(n.kids.count), "collapsed": JSON(n.folded),
                           "editable_text_rect": [JSON(Double(n.x)), JSON(Double(n.y)), JSON(Double(n.w)), JSON(Double(n.h))]]
            if let parent { j["parent"] = JSON(parent.id); links.append(["from": JSON(parent.id), "to": JSON(n.id)]) }
            if !n.kids.isEmpty && n.depth > 0 {
                let tx = layout == "org" ? n.x + n.w / 2 - 7 : (n.side > 0 ? n.x + n.w + 2 : n.x - 16)
                let ty = layout == "org" ? n.y + n.h + 2 : n.y + n.h / 2 - 7
                j["toggle"] = [JSON(Double(layout == "tree" ? n.x - 18 : tx)), JSON(Double(ty)), 14, 14]
            }
            nodes.append(j)
            for k in (n.folded ? [] : n.kids) { emit(k, n) }
        }
        emit(root, nil)
        return ["nodes": .array(nodes), "links": .array(links), "layout": JSON(layout), "fallback": true]
    }

    /// mindmap.edit 兜底：同核心的操作与参数（路径 id 与真 id 都认，编辑后补全 id）
    static func edit(_ p: JSON) -> JSON {
        var data = p["data"]
        var root = data["root"].isObject ? data["root"] : ["text": ""]
        let a = p["args"]
        // 补 id 并建立路径别名
        var alias: [String: String] = [:]
        func ensure(_ n: inout JSON, _ path: String) {
            if n["id"].str.isEmpty { n["id"] = JSON(ULID.make()) }
            alias[path] = n["id"].str
            var ks = n["children"].arrayValue
            for i in ks.indices { ensure(&ks[i], path == "p:" ? "p:\(i)" : "\(path)/\(i)") }
            if !ks.isEmpty { n["children"] = .array(ks) }
        }
        ensure(&root, "p:")
        func real(_ id: String) -> String { alias[id] ?? id }
        // 在树里找到 id 的节点，按路径（子节点下标序列）
        func path(of id: String, _ n: JSON, _ cur: [Int]) -> [Int]? {
            if n["id"].str == id { return cur }
            for (i, k) in n["children"].arrayValue.enumerated() { if let r = path(of: id, k, cur + [i]) { return r } }
            return nil
        }
        func get(_ n: JSON, _ path: [Int]) -> JSON { path.reduce(n) { $0["children"][$1] } }
        func update(_ n: inout JSON, _ path: [Int], _ fn: (inout JSON) -> Void) {
            if path.isEmpty { fn(&n); return }
            var ks = n["children"].arrayValue
            update(&ks[path[0]], Array(path.dropFirst()), fn)
            n["children"] = .array(ks)
        }
        var selected = ""
        let id = real(a["id"].str)
        let op = p["op"].str
        let newNode: () -> JSON = { ["id": JSON(ULID.make()), "text": JSON(a["text"].string ?? "")] }
        switch op {
        case "add_child":
            guard let pt = path(of: id, root, []) else { break }
            let nn = newNode()
            selected = nn["id"].str
            update(&root, pt) { n in
                var ks = n["children"].arrayValue
                let i = min(ks.count, max(0, a["index"].int ?? ks.count))
                ks.insert(nn, at: i)
                n["children"] = .array(ks)
                n["collapsed"] = false
            }
        case "add_sibling":
            guard let pt = path(of: id, root, []), let last = pt.last else { break }
            let nn = newNode()
            selected = nn["id"].str
            update(&root, Array(pt.dropLast())) { n in
                var ks = n["children"].arrayValue
                ks.insert(nn, at: a["before"].boolValue ? last : last + 1)
                n["children"] = .array(ks)
            }
        case "add_parent":
            guard let pt = path(of: id, root, []), let last = pt.last else { break }
            var nn = newNode()
            selected = nn["id"].str
            update(&root, Array(pt.dropLast())) { n in
                var ks = n["children"].arrayValue
                nn["children"] = [ks[last]]
                ks[last] = nn
                n["children"] = .array(ks)
            }
        case "delete":
            for d in a["ids"].arrayValue.map({ real($0.str) }) {
                guard let pt = path(of: d, root, []), let last = pt.last else { continue }
                let parentPath = Array(pt.dropLast())
                update(&root, parentPath) { n in
                    var ks = n["children"].arrayValue
                    ks.remove(at: last)
                    n["children"] = .array(ks)
                    selected = ks.isEmpty ? n["id"].str : ks[min(last, ks.count - 1)]["id"].str
                }
            }
        case "move":
            let target = real(a["parent"].str)
            guard let pt = path(of: id, root, []), let last = pt.last, let tp = path(of: target, root, []), !tp.starts(with: pt) else { break }
            let moving = get(root, pt)
            update(&root, Array(pt.dropLast())) { n in var ks = n["children"].arrayValue; ks.remove(at: last); n["children"] = .array(ks) }
            guard let tp2 = path(of: target, root, []) else { break }
            update(&root, tp2) { n in
                var ks = n["children"].arrayValue
                ks.insert(moving, at: min(ks.count, max(0, a["index"].int ?? ks.count)))
                n["children"] = .array(ks)
                n["collapsed"] = false
            }
            selected = id
        case "set_text":
            if let pt = path(of: id, root, []) { update(&root, pt) { $0["text"] = a["text"] } }
        case "set_note":
            if let pt = path(of: id, root, []) { update(&root, pt) { $0["note"] = a["note"].str.isEmpty ? .null : a["note"] } }
        case "toggle_collapse":
            if let pt = path(of: id, root, []) { update(&root, pt) { $0["collapsed"] = JSON(a["collapsed"].bool ?? !$0["collapsed"].boolValue) } }
        case "set_style":
            for d in a["ids"].arrayValue.map({ real($0.str) }) {
                guard let pt = path(of: d, root, []) else { continue }
                update(&root, pt) { n in
                    var st = n["style"].isObject ? n["style"] : [:]
                    if case .object(let o) = a["style"] { for k in o.keys { st[k] = o.dict[k] ?? .null } }
                    n["style"] = st
                }
            }
        case "set_layout":
            let names = ["logical": "logicalStructure", "mind": "mindMap", "org": "organizationStructure", "tree": "catalogOrganization"]
            data["layout"] = JSON(names[a["layout"].str] ?? a["layout"].str)
        default:
            return ["error": ["code": "bad_request", "message": JSON("unknown op \(op)")]]
        }
        data["root"] = root
        var r: JSON = ["data": data]
        if !selected.isEmpty { r["selected"] = JSON(selected) }
        return r
    }
}
