import AppKit
import UniformTypeIdentifiers

// 白板全屏编辑（docs/desktop.md §12.7）：数据是 Excalidraw 格式。渲染（手绘风）、命中、编辑都在核心
// （render.whiteboard 按视口出 Scene、whiteboard.hit、whiteboard.edit）；界面负责平移缩放、工具栏
// （V 选择、R 矩形、D 菱形、O 椭圆、A 箭头、L 线、P 画笔、T 文字、I 图片、E 橡皮、H 抓手）、拖动时的临时外框（原生绘制、即时跟手），
// 松手再提交 whiteboard.edit。核心没接上渲染引擎时用 WhiteboardGeometry / WhiteboardFallback 原生画（不带手绘风）。

enum WhiteboardEditor {
    static func open(data: JSON, title: String, editable: Bool, pageID: String, in w: NSWindow?, _ done: @escaping (JSON) -> Void) {
        let c = WhiteboardWindow(data: data, title: title, editable: editable, done: done)
        c.present(over: w)
        if let screen = (w ?? c.window)?.screen ?? NSScreen.main { c.window?.setFrame(screen.visibleFrame.insetBy(dx: 24, dy: 24), display: true) }
    }
}

final class WhiteboardWindow: PanelWindow {
    let canvas: WhiteboardCanvas
    private let done: (JSON) -> Void
    private var toolButtons: [String: GhostIconButton] = [:]

    init(data: JSON, title: String, editable: Bool, done: @escaping (JSON) -> Void) {
        canvas = WhiteboardCanvas(data: data, editable: editable)
        self.done = done
        super.init(title: title.isEmpty ? tr("editor.whiteboard") : title, size: NSSize(width: 1200, height: 800))
        window?.minSize = NSSize(width: 700, height: 460)
        let bar = ToolbarView(height: 44)
        let tools: [(String, String, String)] = [("select", "select", "V"), ("hand", "grip", "H"), ("rectangle", "checkbox", "R"), ("diamond", "flowchart", "D"), ("ellipse", "dot", "O"),
                                                 ("arrow", "arrow-right", "A"), ("line", "minus", "L"), ("freedraw", "edit", "P"), ("text", "text", "T"), ("image", "image", "I"), ("eraser", "close", "E")]
        if editable {
            for (t, icon, key) in tools {
                let b = GhostIconButton(Icons.has(icon) ? icon : "square", size: 17, tooltip: tr("mac.wb.tool." + t) + "  " + key) { [weak self] in self?.canvas.setTool(t) }
                toolButtons[t] = b
                bar.add(b)
            }
            bar.separator()
            bar.add(GhostIconButton("undo", size: 16, tooltip: tr("mac.menu.undo")) { [weak self] in self?.canvas.undo() })
            bar.add(GhostIconButton("redo", size: 16, tooltip: tr("mac.menu.redo")) { [weak self] in self?.canvas.redo() })
        }
        bar.flexible()
        bar.add(GhostIconButton("minus", size: 15, tooltip: tr("mac.diagram.zoomOut")) { [weak self] in self?.canvas.zoomBy(1 / 1.2) })
        bar.add(GhostIconButton("plus", size: 15, tooltip: tr("mac.diagram.zoomIn")) { [weak self] in self?.canvas.zoomBy(1.2) })
        bar.add(GhostIconButton("expand", size: 15, tooltip: tr("mac.diagram.fit")) { [weak self] in self?.canvas.fit() })
        bar.add(Button(title: tr("common.done"), primary: true) { [weak self] in self?.close() })
        let root = FlippedView(frame: NSRect(x: 0, y: 0, width: 1200, height: 800))
        root.addSubview(bar)
        root.addSubview(canvas)
        bar.frame = NSRect(x: 0, y: 0, width: 1200, height: 44)
        bar.translatesAutoresizingMaskIntoConstraints = true
        bar.autoresizingMask = [.width]
        canvas.frame = NSRect(x: 0, y: 44, width: 1200, height: 756)
        canvas.autoresizingMask = [.width, .height]
        window?.contentView = root
        window?.initialFirstResponder = canvas
        canvas.onTool = { [weak self] t in self?.toolButtons.forEach { $0.value.isOn = $0.key == t } }
        canvas.setTool("select")
        DispatchQueue.main.async { [weak self] in self?.canvas.fit() }
        ResourceCounter.shared.inc("whiteboard_editor")
    }
    required init?(coder: NSCoder) { fatalError() }

    override func windowWillClose(_ notification: Notification) {
        canvas.commitText()
        if canvas.changed { done(canvas.data) }
        canvas.teardown()
        ResourceCounter.shared.dec("whiteboard_editor")
        super.windowWillClose(notification)
    }
}

final class WhiteboardCanvas: NSView {
    private(set) var data: JSON
    let editable: Bool
    private(set) var changed = false
    var onTool: ((String) -> Void)?
    private var tool = "select"
    private var vx: CGFloat = 0, vy: CGFloat = 0, zoom: CGFloat = 1
    private var scene: Scene?
    private var selected: [String] = []
    private var undoStack: [JSON] = []
    private var redoStack: [JSON] = []
    private var renderPending = false
    private var renderSeq = 0
    private var coreRender = true
    // 拖动中的临时状态（原生绘制）
    private var down: CGPoint?
    private var now: CGPoint?
    private var mode = ""            // move / resize / marquee / create / pan / draw / erase
    private var handle = ""
    private var drawPoints: [CGPoint] = []
    private var spaceDown = false
    private var textEditor: NSTextView?
    private var textTarget: (id: String, at: CGPoint)?
    private let styleBar = WhiteboardStyleBar()

    init(data: JSON, editable: Bool) {
        var d = data
        if !d.isObject { d = [:] }
        if !d["elements"].isArray { d["elements"] = [] }
        if d["type"].isNull { d["type"] = "excalidraw" }
        self.data = d
        self.editable = editable
        super.init(frame: .zero)
        wantsLayer = true
        styleBar.isHidden = true
        styleBar.onStyle = { [weak self] k, v in self?.applyStyle(k, v) }
        styleBar.onAction = { [weak self] a in self?.action(a) }
        addSubview(styleBar)
    }
    required init?(coder: NSCoder) { fatalError() }

    override var isFlipped: Bool { true }
    override var acceptsFirstResponder: Bool { true }

    func teardown() { scene = nil; textEditor?.removeFromSuperview() }

    var elements: [JSON] { data["elements"].arrayValue.filter { !$0["isDeleted"].boolValue } }

    // MARK: 视口

    private func toCanvas(_ p: CGPoint) -> CGPoint { CGPoint(x: p.x / zoom + vx, y: p.y / zoom + vy) }
    private func toView(_ p: CGPoint) -> CGPoint { CGPoint(x: (p.x - vx) * zoom, y: (p.y - vy) * zoom) }
    private func toView(_ r: CGRect) -> CGRect { CGRect(origin: toView(r.origin), size: CGSize(width: r.width * zoom, height: r.height * zoom)) }

    func fit() {
        let b = WhiteboardGeometry.bounds(elements) ?? CGRect(x: 0, y: 0, width: 800, height: 500)
        zoom = min(2, max(0.1, min((bounds.width - 120) / max(1, b.width), (bounds.height - 120) / max(1, b.height))))
        vx = b.midX - bounds.width / zoom / 2
        vy = b.midY - bounds.height / zoom / 2
        requestRender()
    }

    func zoomBy(_ f: CGFloat, at p: CGPoint? = nil) {
        let at = p ?? CGPoint(x: bounds.midX, y: bounds.midY)
        let c = toCanvas(at)
        zoom = min(8, max(0.05, zoom * f))
        vx = c.x - at.x / zoom
        vy = c.y - at.y / zoom
        requestRender()
    }

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        requestRender()
    }

    // MARK: 渲染（视口变化只重新请求 Scene，限频到下一帧）

    func requestRender() {
        needsDisplay = true
        layoutStyleBar()
        guard coreRender, !renderPending, bounds.width > 0 else { return }
        renderPending = true
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.016) { [weak self] in
            guard let self else { return }
            self.renderPending = false
            self.renderSeq += 1
            let my = self.renderSeq
            let p: JSON = ["data": self.data, "theme": JSON(Theme.isDark ? "dark" : "light"),
                           "viewport": ["x": JSON(Double(self.vx)), "y": JSON(Double(self.vy)), "zoom": JSON(Double(self.zoom)), "w": JSON(Double(self.bounds.width)), "h": JSON(Double(self.bounds.height))],
                           "selected": JSON(self.selected.map { JSON($0) }), "editing": JSON(self.textTarget?.id ?? "")]
            Task { [weak self] in
                let r = try? await Core.shared.call("render.whiteboard", p)
                guard let self, my == self.renderSeq else { return }
                let sj = r?["scene"].isObject == true ? r!["scene"] : (r ?? .null)
                if let r, r["error"].isNull, sj["items"].isArray { self.scene = Scene(sj) } else { self.scene = nil; self.coreRender = false }
                self.needsDisplay = true
            }
        }
    }

    override func draw(_ dirtyRect: NSRect) {
        let bg = NSColor(css: data["appState"]["viewBackgroundColor"].string ?? "") ?? Palette.color("bg")
        (Theme.isDark && data["appState"]["viewBackgroundColor"].str.lowercased() == "#ffffff" ? Palette.color("bg") : bg).setFill()
        dirtyRect.fill()
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        let moving = mode == "move" || mode == "resize"
        if let s = scene, coreRender, !moving {
            s.drawNodes(s.nodes, in: ctx, offsets: [:])
        } else {
            ctx.saveGState()
            ctx.scaleBy(x: zoom, y: zoom)
            ctx.translateBy(x: -vx, y: -vy)
            var els = elements
            if moving, let d = down, let n = now { els = els.map { previewTransform($0, d, n) } }
            WhiteboardGeometry.draw(els, files: data["files"], ctx: ctx, editing: textTarget?.id ?? "")
            ctx.restoreGState()
        }
        drawOverlay(ctx)
    }

    /// 拖动中的元素：按当前鼠标位移 / 缩放临时变换（只用于原生预览）
    private func previewTransform(_ e: JSON, _ d: CGPoint, _ n: CGPoint) -> JSON {
        guard selected.contains(e["id"].str) || selected.contains(e["containerId"].str) else { return e }
        var x = e
        if mode == "move" {
            x["x"] = JSON(e["x"].dbl + Double(n.x - d.x)); x["y"] = JSON(e["y"].dbl + Double(n.y - d.y))
        } else if mode == "resize", let r = resizedBox() {
            x["x"] = JSON(Double(r.minX)); x["y"] = JSON(Double(r.minY)); x["width"] = JSON(Double(r.width)); x["height"] = JSON(Double(r.height))
        }
        return x
    }

    private func selectionBox() -> CGRect? {
        let r = elements.filter { selected.contains($0["id"].str) }.compactMap { WhiteboardGeometry.box($0) }.reduce(CGRect.null) { $0.union($1) }
        return r.isNull ? nil : r
    }

    private func resizedBox() -> CGRect? {
        guard let b = selectionBox(), let n = now else { return nil }
        var minX = b.minX, minY = b.minY, maxX = b.maxX, maxY = b.maxY
        if handle.contains("w") { minX = min(n.x, maxX - 4) }
        if handle.contains("e") { maxX = max(n.x, minX + 4) }
        if handle.hasPrefix("n") { minY = min(n.y, maxY - 4) }
        if handle.hasPrefix("s") { maxY = max(n.y, minY + 4) }
        return CGRect(x: minX, y: minY, width: maxX - minX, height: maxY - minY)
    }

    private func handles(_ r: CGRect) -> [(String, CGPoint)] {
        [("nw", CGPoint(x: r.minX, y: r.minY)), ("n", CGPoint(x: r.midX, y: r.minY)), ("ne", CGPoint(x: r.maxX, y: r.minY)), ("e", CGPoint(x: r.maxX, y: r.midY)),
         ("se", CGPoint(x: r.maxX, y: r.maxY)), ("s", CGPoint(x: r.midX, y: r.maxY)), ("sw", CGPoint(x: r.minX, y: r.maxY)), ("w", CGPoint(x: r.minX, y: r.midY))]
    }

    /// 选中框、控制点、新建中的外框、框选框、画笔轨迹（原生绘制）
    private func drawOverlay(_ ctx: CGContext) {
        let accent = Palette.color("accent")
        if var b = selectionBox(), mode != "create" {
            if mode == "move", let d = down, let n = now { b = b.offsetBy(dx: n.x - d.x, dy: n.y - d.y) }
            if mode == "resize", let r = resizedBox() { b = r }
            let vr = toView(b).insetBy(dx: -4, dy: -4)
            accent.setStroke()
            let p = NSBezierPath(rect: vr)
            p.lineWidth = 1
            p.stroke()
            if editable && selected.count >= 1 {
                for (_, pt) in handles(vr) {
                    let hr = NSRect(x: pt.x - 4, y: pt.y - 4, width: 8, height: 8)
                    Palette.color("bg").setFill(); NSBezierPath(roundedRect: hr, xRadius: 2, yRadius: 2).fill()
                    accent.setStroke(); NSBezierPath(roundedRect: hr, xRadius: 2, yRadius: 2).stroke()
                }
            }
        }
        guard let d = down, let n = now else { return }
        switch mode {
        case "marquee":
            let r = toView(CGRect(x: min(d.x, n.x), y: min(d.y, n.y), width: abs(n.x - d.x), height: abs(n.y - d.y)))
            accent.withAlphaComponent(0.08).setFill(); r.fill()
            accent.setStroke(); NSBezierPath(rect: r).stroke()
        case "create":
            let a = toView(d), b = toView(n)
            accent.setStroke()
            let p: NSBezierPath
            let r = NSRect(x: min(a.x, b.x), y: min(a.y, b.y), width: abs(b.x - a.x), height: abs(b.y - a.y))
            switch tool {
            case "ellipse": p = NSBezierPath(ovalIn: r)
            case "diamond":
                p = NSBezierPath()
                p.move(to: NSPoint(x: r.midX, y: r.minY)); p.line(to: NSPoint(x: r.maxX, y: r.midY)); p.line(to: NSPoint(x: r.midX, y: r.maxY)); p.line(to: NSPoint(x: r.minX, y: r.midY)); p.close()
            case "line", "arrow":
                p = NSBezierPath(); p.move(to: a); p.line(to: b)
            default: p = NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4)
            }
            p.lineWidth = 1.5
            p.stroke()
        case "draw":
            guard drawPoints.count > 1 else { return }
            let p = NSBezierPath()
            p.move(to: toView(drawPoints[0]))
            for q in drawPoints.dropFirst() { p.line(to: toView(q)) }
            p.lineWidth = 2 * zoom
            p.lineCapStyle = .round
            p.lineJoinStyle = .round
            Palette.color("text").setStroke()
            p.stroke()
        default: break
        }
    }

    // MARK: 工具

    func setTool(_ t: String) {
        commitText()
        if t == "image" { pickImage(); return }
        tool = t
        if t != "select" { selected = [] }
        onTool?(t)
        window?.invalidateCursorRects(for: self)
        requestRender()
    }

    override func resetCursorRects() {
        addCursorRect(bounds, cursor: tool == "hand" ? .openHand : tool == "select" ? .arrow : tool == "text" ? .iBeam : .crosshair)
    }

    // MARK: 命中与编辑（核心优先，兜底在界面）

    private func hit(_ p: CGPoint) async -> (String, String) {
        let q: JSON = ["data": data, "x": JSON(Double(p.x)), "y": JSON(Double(p.y)), "tolerance": JSON(Double(6 / zoom)), "selected": JSON(selected.map { JSON($0) }), "zoom": JSON(Double(zoom))]
        if coreRender, let r = try? await Core.shared.call("whiteboard.hit", q), r["error"].isNull, r["id"].isString || r.isObject {
            if !(r["id"].isNull && r["handle"].isNull) || r.isObject { return (r["id"].str, r["handle"].str) }
        }
        let r = WhiteboardFallback.hit(q)
        return (r["id"].str, r["handle"].str)
    }

    func edit(_ op: String, _ args: JSON, select: Bool = false) {
        guard editable else { return }
        let before = data
        Task { [weak self] in
            guard let self else { return }
            let p: JSON = ["data": self.data, "op": JSON(op), "args": args]
            var r: JSON = .null
            if self.coreRender { r = (try? await Core.shared.call("whiteboard.edit", p)) ?? .null }
            if !r["data"].isObject { r = WhiteboardFallback.edit(p) }
            guard r["data"].isObject else { if !r["error"].isNull { Toast.show(r["error"]["message"].str, kind: "error", in: self.window) }; return }
            self.undoStack.append(before)
            if self.undoStack.count > 100 { self.undoStack.removeFirst() }
            self.redoStack.removeAll()
            self.data = r["data"]
            self.changed = true
            if select { self.selected = r["changed"].arrayValue.map { $0.str }.filter { id in self.elements.contains { $0["id"].str == id && $0["containerId"].str.isEmpty } } }
            self.selected = self.selected.filter { id in self.elements.contains { $0["id"].str == id } }
            self.requestRender()
        }
    }

    func undo() {
        guard let prev = undoStack.popLast() else { return }
        redoStack.append(data); data = prev; changed = true; requestRender()
    }

    func redo() {
        guard let next = redoStack.popLast() else { return }
        undoStack.append(data); data = next; changed = true; requestRender()
    }

    private func applyStyle(_ k: String, _ v: JSON) {
        guard !selected.isEmpty else { return }
        var a: JSON = ["ids": JSON(selected.map { JSON($0) })]
        a[k] = v
        edit("style", a)
    }

    private func action(_ a: String) {
        guard !selected.isEmpty else { return }
        let ids = JSON(selected.map { JSON($0) })
        switch a {
        case "delete": edit("delete", ["ids": ids]); selected = []
        case "duplicate": edit("duplicate", ["ids": ids, "dx": 10, "dy": 10], select: true)
        case "front", "back": edit("order", ["ids": ids, "order": JSON(a)])
        default: break
        }
    }

    private func layoutStyleBar() {
        styleBar.isHidden = !editable || selected.isEmpty || mode == "move" || mode == "resize"
        if !styleBar.isHidden {
            let e = elements.first { $0["id"].str == selected.first }
            styleBar.update(e ?? .null)
            styleBar.frame = NSRect(x: 12, y: 12, width: styleBar.fittingWidth, height: 36)
        }
    }

    // MARK: 鼠标

    override func mouseDown(with e: NSEvent) {
        window?.makeFirstResponder(self)
        commitText()
        let vp = convert(e.locationInWindow, from: nil)
        let p = toCanvas(vp)
        down = p
        now = p
        if tool == "hand" || spaceDown { mode = "pan"; NSCursor.closedHand.set(); return }
        guard editable else { mode = "pan"; return }
        switch tool {
        case "select":
            // 先看控制点（原生按选中框算），再问核心命中
            if let b = selectionBox() {
                let vr = toView(b).insetBy(dx: -4, dy: -4)
                if let h = handles(vr).first(where: { hypot($0.1.x - vp.x, $0.1.y - vp.y) < 7 }) { mode = "resize"; handle = h.0; return }
            }
            mode = "pending"
            Task { [weak self] in
                guard let self else { return }
                let (id, h) = await self.hit(p)
                guard self.mode == "pending" else { return }
                if !h.isEmpty, ["n", "s", "e", "w", "ne", "nw", "se", "sw"].contains(h) { self.mode = "resize"; self.handle = h; return }
                if id.isEmpty {
                    if !e.modifierFlags.contains(.shift) { self.selected = [] }
                    self.mode = "marquee"
                } else {
                    let target = self.groupOf(id)
                    if e.modifierFlags.contains(.shift) {
                        if self.selected.contains(id) { self.selected.removeAll { target.contains($0) } } else { self.selected += target }
                    } else if !self.selected.contains(id) { self.selected = target }
                    self.mode = "move"
                    if e.clickCount == 2 { self.mode = ""; self.beginText(id: id, at: p) }
                }
                self.requestRender()
            }
        case "text":
            mode = ""
            Task { [weak self] in
                guard let self else { return }
                let (id, _) = await self.hit(p)
                let el = self.elements.first { $0["id"].str == id }
                let container = el.map { ["rectangle", "ellipse", "diamond", "arrow"].contains($0["type"].str) || $0["type"].str == "text" } ?? false
                self.beginText(id: container ? id : "", at: p)
            }
        case "freedraw": mode = "draw"; drawPoints = [p]
        case "eraser": mode = "erase"; erase(at: p)
        default: mode = "create"
        }
        needsDisplay = true
    }

    /// 同一编组的元素一起选
    private func groupOf(_ id: String) -> [String] {
        guard let e = elements.first(where: { $0["id"].str == id }), let g = e["groupIds"].arrayValue.last?.str else { return [id] }
        return elements.filter { $0["groupIds"].arrayValue.contains { $0.str == g } }.map { $0["id"].str }
    }

    override func mouseDragged(with e: NSEvent) {
        let vp = convert(e.locationInWindow, from: nil)
        let p = toCanvas(vp)
        if mode == "pan", let d = down {
            vx -= p.x - d.x
            vy -= p.y - d.y
            requestRender()
            return
        }
        now = p
        if mode == "draw" { drawPoints.append(p) }
        if mode == "erase" { erase(at: p) }
        needsDisplay = true
        layoutStyleBar()
    }

    override func mouseUp(with e: NSEvent) {
        defer { down = nil; now = nil; mode = ""; handle = ""; drawPoints = []; needsDisplay = true; layoutStyleBar(); window?.invalidateCursorRects(for: self) }
        guard let d = down, let n = now else { return }
        let dx = n.x - d.x, dy = n.y - d.y
        switch mode {
        case "move":
            if abs(dx) > 0.5 || abs(dy) > 0.5 { edit("move", ["ids": JSON(selected.map { JSON($0) }), "dx": JSON(Double(dx)), "dy": JSON(Double(dy))]) }
        case "resize":
            if selected.count == 1 {
                edit("resize", ["id": JSON(selected[0]), "handle": JSON(handle), "x": JSON(Double(n.x)), "y": JSON(Double(n.y)), "keepRatio": JSON(e.modifierFlags.contains(.shift))])
            } else {
                edit("resize", ["ids": JSON(selected.map { JSON($0) }), "handle": JSON(handle), "x": JSON(Double(n.x)), "y": JSON(Double(n.y))])
            }
        case "marquee":
            let r = CGRect(x: min(d.x, n.x), y: min(d.y, n.y), width: abs(dx), height: abs(dy))
            let hits = elements.filter { el in el["containerId"].str.isEmpty && (WhiteboardGeometry.box(el).map { r.contains($0) } ?? false) }.map { $0["id"].str }
            selected = Array(Set(selected + hits))
            requestRender()
        case "create":
            var w = dx, h = dy
            if abs(w) < 3 && abs(h) < 3 { w = 120; h = tool == "line" || tool == "arrow" ? 0 : 80 }
            var a: JSON = ["type": JSON(tool)]
            if tool == "line" || tool == "arrow" {
                a["x"] = JSON(Double(d.x)); a["y"] = JSON(Double(d.y)); a["points"] = [[0, 0], [JSON(Double(w)), JSON(Double(h))]]
            } else {
                a["x"] = JSON(Double(min(d.x, d.x + w))); a["y"] = JSON(Double(min(d.y, d.y + h))); a["width"] = JSON(Double(abs(w))); a["height"] = JSON(Double(abs(h)))
            }
            edit("add", a, select: true)
            setTool("select")
        case "draw":
            guard drawPoints.count > 1 else { return }
            let o = drawPoints[0]
            edit("add", ["type": "freedraw", "x": JSON(Double(o.x)), "y": JSON(Double(o.y)),
                         "points": JSON(drawPoints.map { [JSON(Double($0.x - o.x)), JSON(Double($0.y - o.y))] })])
        default: break
        }
    }

    private var erased = Set<String>()
    private func erase(at p: CGPoint) {
        Task { [weak self] in
            guard let self else { return }
            let (id, _) = await self.hit(p)
            guard !id.isEmpty, !self.erased.contains(id) else { return }
            self.erased.insert(id)
            self.edit("delete", ["ids": [JSON(id)]])
            try? await Task.sleep(nanoseconds: 300_000_000)
            self.erased.remove(id)
        }
    }

    override func scrollWheel(with e: NSEvent) {
        if e.modifierFlags.contains(.command) || e.modifierFlags.contains(.control) {
            zoomBy(e.scrollingDeltaY > 0 ? 1.06 : 1 / 1.06, at: convert(e.locationInWindow, from: nil))
        } else {
            vx -= e.scrollingDeltaX / zoom
            vy -= e.scrollingDeltaY / zoom
            requestRender()
        }
    }

    override func magnify(with e: NSEvent) { zoomBy(1 + e.magnification, at: convert(e.locationInWindow, from: nil)) }

    // MARK: 键盘

    override func keyDown(with e: NSEvent) {
        let cmd = e.modifierFlags.contains(.command)
        let ch = e.charactersIgnoringModifiers?.lowercased() ?? ""
        if cmd {
            switch ch {
            case "z": if e.modifierFlags.contains(.shift) { redo() } else { undo() }
            case "a": selected = elements.filter { $0["containerId"].str.isEmpty }.map { $0["id"].str }; requestRender()
            case "d": action("duplicate")
            case "g": if selected.count > 1 { edit(e.modifierFlags.contains(.shift) ? "ungroup" : "group", ["ids": JSON(selected.map { JSON($0) })]) }
            case "]": action("front")
            case "[": action("back")
            case "0": fit()
            case "=", "+": zoomBy(1.2)
            case "-": zoomBy(1 / 1.2)
            default: super.keyDown(with: e)
            }
            return
        }
        if e.keyCode == 49 { spaceDown = true; return }
        if e.keyCode == 51 || e.keyCode == 117 { action("delete"); return }
        if e.keyCode == 53 { if !selected.isEmpty { selected = []; requestRender() } else if tool != "select" { setTool("select") } else { window?.performClose(nil) }; return }
        if [123, 124, 125, 126].contains(Int(e.keyCode)), !selected.isEmpty {
            let step: Double = e.modifierFlags.contains(.shift) ? 10 : 1
            let d: (Double, Double) = e.keyCode == 123 ? (-step, 0) : e.keyCode == 124 ? (step, 0) : e.keyCode == 125 ? (0, step) : (0, -step)
            edit("move", ["ids": JSON(selected.map { JSON($0) }), "dx": JSON(d.0), "dy": JSON(d.1)])
            return
        }
        if e.keyCode == 36, selected.count == 1 { beginText(id: selected[0], at: .zero); return }
        let map = ["v": "select", "h": "hand", "r": "rectangle", "d": "diamond", "o": "ellipse", "a": "arrow", "l": "line", "p": "freedraw", "t": "text", "i": "image", "e": "eraser",
                   "1": "select", "2": "rectangle", "3": "diamond", "4": "ellipse", "5": "arrow", "6": "line", "7": "freedraw", "8": "text", "9": "image", "0": "eraser"]
        if editable, let t = map[ch] { setTool(t); return }
        super.keyDown(with: e)
    }

    override func keyUp(with e: NSEvent) { if e.keyCode == 49 { spaceDown = false } }

    // MARK: 文字（原生文本框）

    private func beginText(id: String, at p: CGPoint) {
        guard editable else { return }
        let el = elements.first { $0["id"].str == id }
        // 容器里的文字：编辑绑定的文字元素
        let bound = el.flatMap { e in elements.first { $0["containerId"].str == e["id"].str && $0["type"].str == "text" } }
        let textEl = el?["type"].str == "text" ? el : bound
        let fontSize = CGFloat(textEl?["fontSize"].double ?? 20)
        var r: CGRect
        if let el, let b = WhiteboardGeometry.box(el) { r = toView(b) } else { r = CGRect(origin: toView(p), size: CGSize(width: 240 * zoom, height: fontSize * 1.5 * zoom)) }
        r.size.width = max(r.width, 160)
        r.size.height = max(r.height, fontSize * 1.4 * zoom)
        let tv = NSTextView(frame: r)
        tv.string = textEl?["text"].str ?? ""
        tv.font = NSFont.systemFont(ofSize: fontSize * zoom)
        tv.textColor = NSColor(css: textEl?["strokeColor"].string ?? "") ?? Palette.color("text")
        tv.backgroundColor = Palette.color("bg").withAlphaComponent(0.92)
        tv.isRichText = false
        tv.alignment = el != nil && el?["type"].str != "text" ? .center : .left
        tv.textContainerInset = NSSize(width: 2, height: 2)
        tv.wantsLayer = true
        tv.layer?.borderColor = Palette.color("accent").cgColor
        tv.layer?.borderWidth = 1
        addSubview(tv)
        window?.makeFirstResponder(tv)
        tv.selectAll(nil)
        textEditor = tv
        textTarget = (id: el?["type"].str == "text" ? id : (el == nil ? "" : id), at: p)
        requestRender()
    }

    func commitText() {
        guard let tv = textEditor, let t = textTarget else { return }
        textEditor = nil
        textTarget = nil
        let text = tv.string
        tv.removeFromSuperview()
        if t.id.isEmpty {
            if !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                edit("add", ["type": "text", "x": JSON(Double(t.at.x)), "y": JSON(Double(t.at.y)), "text": JSON(text)], select: true)
            }
            if tool == "text" { setTool("select") }
        } else {
            edit("text", ["id": JSON(t.id), "text": JSON(text)])
        }
        requestRender()
    }

    override func becomeFirstResponder() -> Bool { true }

    // MARK: 图片（I）：选文件 → 放进 files（dataURL）→ add image

    private func pickImage() {
        let p = NSOpenPanel()
        p.allowedContentTypes = [.image]
        guard p.runModal() == .OK, let u = p.url, let raw = try? Data(contentsOf: u) else { return }
        // 大图先按 1600 像素缩小再存（Excalidraw 同样压缩）
        var bytes = raw
        var mime = UTType(filenameExtension: u.pathExtension)?.preferredMIMEType ?? "image/png"
        var size = NSImage(data: raw)?.size ?? CGSize(width: 400, height: 300)
        if let cg = BitmapCache.decode(path: u.path, maxPixel: 1600) {
            let rep = NSBitmapImageRep(cgImage: cg)
            if let d = rep.representation(using: mime == "image/png" ? .png : .jpeg, properties: [.compressionFactor: 0.85]) { bytes = d; if mime != "image/png" { mime = "image/jpeg" } }
            size = CGSize(width: cg.width, height: cg.height)
        }
        let fileID = ULID.make()
        var files = data["files"].isObject ? data["files"] : [:]
        files[fileID] = ["id": JSON(fileID), "mimeType": JSON(mime), "dataURL": JSON("data:\(mime);base64," + bytes.base64EncodedString()), "created": JSON(Int(Date().timeIntervalSince1970 * 1000))]
        data["files"] = files
        let scale = min(1, 480 / max(size.width, size.height))
        let c = toCanvas(CGPoint(x: bounds.midX, y: bounds.midY))
        edit("add", ["type": "image", "fileId": JSON(fileID), "x": JSON(Double(c.x - size.width * scale / 2)), "y": JSON(Double(c.y - size.height * scale / 2)),
                     "width": JSON(Double(size.width * scale)), "height": JSON(Double(size.height * scale))], select: true)
        tool = "select"
        onTool?("select")
    }
}

/// 选中元素的样式条：描边色、填充色、线宽、置顶 / 置底、复制、删除。
final class WhiteboardStyleBar: ColorView {
    var onStyle: ((String, JSON) -> Void)?
    var onAction: ((String) -> Void)?
    private let stack = NSStackView()
    private(set) var fittingWidth: CGFloat = 0
    static let strokes = ["#1e1e1e", "#e03131", "#2f9e44", "#1971c2", "#f08c00", "#9c36b5"]
    static let fills = ["transparent", "#ffc9c9", "#b2f2bb", "#a5d8ff", "#ffec99", "#eebefa"]

    init() {
        super.init(frame: .zero)
        color = Palette.color("bg-elev")
        cornerRadius = 8
        borderColor = Palette.color("border")
        stack.orientation = .horizontal
        stack.spacing = 4
        stack.edgeInsets = NSEdgeInsets(top: 4, left: 8, bottom: 4, right: 8)
        pin(stack)
    }
    required init?(coder: NSCoder) { fatalError() }

    func update(_ e: JSON) {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        for c in Self.strokes { stack.addArrangedSubview(Swatch(css: c, on: e["strokeColor"].str == c) { [weak self] in self?.onStyle?("strokeColor", JSON(c)) }) }
        stack.addArrangedSubview(vline())
        for c in Self.fills { stack.addArrangedSubview(Swatch(css: c, on: e["backgroundColor"].str == c) { [weak self] in self?.onStyle?("backgroundColor", JSON(c)) }) }
        stack.addArrangedSubview(vline())
        for (w, l) in [(1, "S"), (2, "M"), (4, "L")] {
            let b = TextButton(l) { [weak self] in self?.onStyle?("strokeWidth", JSON(w)) }
            b.toolTip = tr("mac.wb.strokeWidth")
            stack.addArrangedSubview(b)
        }
        stack.addArrangedSubview(vline())
        stack.addArrangedSubview(GhostIconButton("arrow-up", size: 14, tooltip: tr("mac.wb.front")) { [weak self] in self?.onAction?("front") })
        stack.addArrangedSubview(GhostIconButton("arrow-down", size: 14, tooltip: tr("mac.wb.back")) { [weak self] in self?.onAction?("back") })
        stack.addArrangedSubview(GhostIconButton("copy", size: 14, tooltip: tr("mac.wb.duplicate")) { [weak self] in self?.onAction?("duplicate") })
        stack.addArrangedSubview(GhostIconButton("trash", size: 14, tooltip: tr("common.delete")) { [weak self] in self?.onAction?("delete") })
        fittingWidth = stack.fittingSize.width
    }

    final class Swatch: NSView {
        let css: String; let on: Bool; let fn: () -> Void
        init(css: String, on: Bool, fn: @escaping () -> Void) {
            self.css = css; self.on = on; self.fn = fn
            super.init(frame: NSRect(x: 0, y: 0, width: 22, height: 22))
            translatesAutoresizingMaskIntoConstraints = false
            widthAnchor.constraint(equalToConstant: 22).isActive = true
            heightAnchor.constraint(equalToConstant: 22).isActive = true
        }
        required init?(coder: NSCoder) { fatalError() }
        override func draw(_ dirtyRect: NSRect) {
            let r = bounds.insetBy(dx: 3, dy: 3)
            if css == "transparent" {
                Palette.color("border").setStroke()
                let p = NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4); p.stroke()
                let l = NSBezierPath(); l.move(to: NSPoint(x: r.minX + 2, y: r.maxY - 2)); l.line(to: NSPoint(x: r.maxX - 2, y: r.minY + 2)); Palette.color("danger").setStroke(); l.stroke()
            } else {
                (NSColor(css: css) ?? .gray).setFill()
                NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill()
            }
            if on {
                Palette.color("accent").setStroke()
                let p = NSBezierPath(roundedRect: bounds.insetBy(dx: 0.5, dy: 0.5), xRadius: 5, yRadius: 5); p.lineWidth = 1.5; p.stroke()
            }
        }
        override func mouseDown(with event: NSEvent) { fn() }
    }
}

// MARK: - 原生几何与绘制（核心不可用时；缩略图也用）

enum WhiteboardGeometry {
    /// 元素外框（画布坐标；线与画笔按点集）
    static func box(_ e: JSON) -> CGRect? {
        let x = CGFloat(e["x"].dbl), y = CGFloat(e["y"].dbl)
        let pts = e["points"].arrayValue
        if !pts.isEmpty {
            var r = CGRect.null
            for p in pts { r = r.union(CGRect(x: x + CGFloat(p[0].dbl), y: y + CGFloat(p[1].dbl), width: 0, height: 0)) }
            return r.insetBy(dx: -2, dy: -2)
        }
        return CGRect(x: x, y: y, width: max(1, CGFloat(e["width"].dbl)), height: max(1, CGFloat(e["height"].dbl)))
    }

    static func bounds(_ els: [JSON]) -> CGRect? {
        let r = els.filter { !$0["isDeleted"].boolValue }.compactMap(box).reduce(CGRect.null) { $0.union($1) }
        return r.isNull ? nil : r
    }

    static func drawPreview(_ els: [JSON], in r: NSRect, ctx: CGContext) {
        guard let b = bounds(els) else { return }
        let s = min(1, min(r.width / max(1, b.width), r.height / max(1, b.height)))
        ctx.saveGState()
        ctx.translateBy(x: r.midX - b.width * s / 2, y: r.midY - b.height * s / 2)
        ctx.scaleBy(x: s, y: s)
        ctx.translateBy(x: -b.minX, y: -b.minY)
        draw(els, files: .null, ctx: ctx, editing: "")
        ctx.restoreGState()
    }

    private static func color(_ s: String, _ fallback: NSColor) -> NSColor {
        if s.isEmpty || s == "transparent" { return .clear }
        if Theme.isDark, s.lowercased() == "#1e1e1e" || s == "#000000" { return Palette.color("text") }
        return NSColor(css: s) ?? fallback
    }

    nonisolated(unsafe) private static var imageCache: [String: NSImage] = [:]

    static func draw(_ els: [JSON], files: JSON, ctx: CGContext, editing: String) {
        for e in els where !e["isDeleted"].boolValue && e["id"].str != editing {
            let x = CGFloat(e["x"].dbl), y = CGFloat(e["y"].dbl), w = CGFloat(e["width"].dbl), h = CGFloat(e["height"].dbl)
            let stroke = color(e["strokeColor"].string ?? "#1e1e1e", Palette.color("text"))
            let fill = color(e["backgroundColor"].string ?? "transparent", .clear)
            let lw = CGFloat(e["strokeWidth"].double ?? 2)
            ctx.saveGState()
            ctx.setAlpha(CGFloat(e["opacity"].double ?? 100) / 100)
            if let a = e["angle"].double, a != 0 {
                ctx.translateBy(x: x + w / 2, y: y + h / 2); ctx.rotate(by: CGFloat(a)); ctx.translateBy(x: -(x + w / 2), y: -(y + h / 2))
            }
            ctx.setLineWidth(lw)
            ctx.setStrokeColor(stroke.cgColor)
            ctx.setFillColor(fill.cgColor)
            ctx.setLineCap(.round)
            ctx.setLineJoin(.round)
            switch e["strokeStyle"].str { case "dashed": ctx.setLineDash(phase: 0, lengths: [8, 6]); case "dotted": ctx.setLineDash(phase: 0, lengths: [1.5, 5]); default: break }
            let r = CGRect(x: x, y: y, width: w, height: h)
            switch e["type"].str {
            case "rectangle", "frame", "magicframe", "embeddable", "iframe":
                let rr = e["roundness"].isObject ? min(w, h) * 0.12 : 0
                let p = CGPath(roundedRect: r, cornerWidth: rr, cornerHeight: rr, transform: nil)
                ctx.addPath(p); ctx.fillPath()
                ctx.addPath(p); ctx.strokePath()
                if e["type"].str == "frame", !e["name"].str.isEmpty {
                    (e["name"].str as NSString).draw(at: NSPoint(x: x, y: y - 18), withAttributes: [.font: Theme.font(12), .foregroundColor: Palette.color("text-3")])
                }
            case "ellipse":
                ctx.addEllipse(in: r); ctx.fillPath(); ctx.addEllipse(in: r); ctx.strokePath()
            case "diamond":
                let p = CGMutablePath()
                p.move(to: CGPoint(x: r.midX, y: r.minY)); p.addLine(to: CGPoint(x: r.maxX, y: r.midY)); p.addLine(to: CGPoint(x: r.midX, y: r.maxY)); p.addLine(to: CGPoint(x: r.minX, y: r.midY)); p.closeSubpath()
                ctx.addPath(p); ctx.fillPath(); ctx.addPath(p); ctx.strokePath()
            case "line", "arrow", "freedraw":
                let pts = e["points"].arrayValue.map { CGPoint(x: x + CGFloat($0[0].dbl), y: y + CGFloat($0[1].dbl)) }
                guard pts.count > 1 else { break }
                let p = CGMutablePath()
                p.addLines(between: pts)
                if e["type"].str == "freedraw" { ctx.setLineWidth(max(1.5, lw * 1.2)) }
                ctx.addPath(p); ctx.strokePath()
                if e["type"].str == "arrow" {
                    for (tip, prev, head) in [(pts[pts.count - 1], pts[pts.count - 2], e["endArrowhead"].string ?? "arrow"), (pts[0], pts[1], e["startArrowhead"].str)] where !head.isEmpty && head != "null" {
                        let ang = atan2(tip.y - prev.y, tip.x - prev.x), len: CGFloat = 12 + lw * 2
                        let a = CGMutablePath()
                        a.move(to: CGPoint(x: tip.x - len * cos(ang - 0.45), y: tip.y - len * sin(ang - 0.45)))
                        a.addLine(to: tip)
                        a.addLine(to: CGPoint(x: tip.x - len * cos(ang + 0.45), y: tip.y - len * sin(ang + 0.45)))
                        ctx.addPath(a); ctx.strokePath()
                    }
                }
            case "text":
                let size = CGFloat(e["fontSize"].double ?? 20)
                let font: NSFont = e["fontFamily"].intValue == 3 ? .monospacedSystemFont(ofSize: size, weight: .regular) : .systemFont(ofSize: size)
                let ps = NSMutableParagraphStyle()
                ps.alignment = e["textAlign"].str == "center" ? .center : e["textAlign"].str == "right" ? .right : .left
                let a: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: stroke, .paragraphStyle: ps]
                NSGraphicsContext.saveGraphicsState()
                NSGraphicsContext.current = NSGraphicsContext(cgContext: ctx, flipped: true)
                (e["text"].str as NSString).draw(in: CGRect(x: x, y: y, width: max(w, 10), height: max(h, size * 1.3) + 4), withAttributes: a)
                NSGraphicsContext.restoreGraphicsState()
            case "image":
                let fid = e["fileId"].str
                var img = imageCache[fid]
                if img == nil, let url = files[fid]["dataURL"].string, let comma = url.firstIndex(of: ","), let d = Data(base64Encoded: String(url[url.index(after: comma)...])) {
                    img = NSImage(data: d)
                    if imageCache.count > 40 { imageCache.removeAll() }
                    imageCache[fid] = img
                }
                if let img, let cg = img.cgImage(forProposedRect: nil, context: nil, hints: nil) {
                    ctx.saveGState(); ctx.translateBy(x: x, y: y + h); ctx.scaleBy(x: 1, y: -1); ctx.draw(cg, in: CGRect(x: 0, y: 0, width: w, height: h)); ctx.restoreGState()
                } else {
                    ctx.setStrokeColor(Palette.color("border").cgColor); ctx.stroke(r)
                }
            default: break
            }
            ctx.restoreGState()
        }
    }
}

// MARK: - 兜底的命中与编辑（与核心 whiteboard.hit / whiteboard.edit 同参数，覆盖界面用到的操作）

enum WhiteboardFallback {
    static func hit(_ p: JSON) -> JSON {
        let x = CGFloat(p["x"].dbl), y = CGFloat(p["y"].dbl), tol = CGFloat(p["tolerance"].double ?? 4)
        let els = p["data"]["elements"].arrayValue.filter { !$0["isDeleted"].boolValue }
        for e in els.reversed() {
            guard let b = WhiteboardGeometry.box(e)?.insetBy(dx: -tol, dy: -tol), b.contains(CGPoint(x: x, y: y)) else { continue }
            let cid = e["containerId"].str
            return ["id": JSON(cid.isEmpty ? e["id"].str : cid)]
        }
        return ["id": ""]
    }

    private static func rnd() -> Int { Int.random(in: 1..<0x7fffffff) }
    private static func newID() -> String {
        let chars = Array("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")
        return String((0..<21).map { _ in chars[Int.random(in: 0..<chars.count)] })
    }

    static func edit(_ p: JSON) -> JSON {
        var data = p["data"]
        var els = data["elements"].arrayValue
        let a = p["args"]
        var changed: [String] = []
        let ids = Set((a["ids"].arrayValue.map { $0.str }) + (a["id"].string.map { [$0] } ?? []))
        func touch(_ i: Int) {
            els[i]["version"] = JSON(els[i]["version"].intValue + 1)
            els[i]["versionNonce"] = JSON(rnd())
            els[i]["updated"] = JSON(Int(Date().timeIntervalSince1970 * 1000))
            changed.append(els[i]["id"].str)
        }
        // 绑定文字跟容器走
        func related(_ i: Int) -> Bool { ids.contains(els[i]["id"].str) || ids.contains(els[i]["containerId"].str) }
        switch p["op"].str {
        case "add":
            let t = a["type"].str
            var e: JSON = ["id": JSON(a["id"].string ?? newID()), "type": JSON(t), "x": a["x"], "y": a["y"], "width": JSON(a["width"].double ?? a["w"].double ?? 0),
                           "height": JSON(a["height"].double ?? a["h"].double ?? 0), "angle": 0, "strokeColor": "#1e1e1e", "backgroundColor": "transparent",
                           "fillStyle": "solid", "strokeWidth": 2, "strokeStyle": "solid", "roughness": 1, "opacity": 100, "groupIds": [], "frameId": .null,
                           "roundness": t == "rectangle" ? ["type": 3] : .null, "seed": JSON(rnd()), "version": 1, "versionNonce": JSON(rnd()), "isDeleted": false,
                           "boundElements": .null, "updated": JSON(Int(Date().timeIntervalSince1970 * 1000)), "link": .null, "locked": false]
            if a["points"].isArray {
                let pts = a["points"].arrayValue
                e["points"] = a["points"]
                let xs = pts.map { $0[0].dbl }, ys = pts.map { $0[1].dbl }
                e["width"] = JSON((xs.max() ?? 0) - (xs.min() ?? 0)); e["height"] = JSON((ys.max() ?? 0) - (ys.min() ?? 0))
                if t == "arrow" { e["endArrowhead"] = "arrow"; e["startArrowhead"] = .null }
                if t == "freedraw" { e["pressures"] = []; e["simulatePressure"] = true }
            }
            if t == "text" {
                let text = a["text"].str
                let size = 20.0
                let r = (text as NSString).boundingRect(with: NSSize(width: 10000, height: 10000), options: .usesLineFragmentOrigin, attributes: [.font: NSFont.systemFont(ofSize: size)])
                e["text"] = JSON(text); e["originalText"] = JSON(text); e["fontSize"] = JSON(size); e["fontFamily"] = 5; e["textAlign"] = "left"; e["verticalAlign"] = "top"
                e["lineHeight"] = 1.25; e["width"] = JSON(Double(ceil(r.width))); e["height"] = JSON(Double(ceil(r.height)))
                e["containerId"] = a["containerId"].isNull ? .null : a["containerId"]
            }
            if t == "image" { e["fileId"] = a["fileId"]; e["status"] = "saved"; e["scale"] = [1, 1] }
            els.append(e)
            changed.append(e["id"].str)
        case "move":
            let dx = a["dx"].dbl, dy = a["dy"].dbl
            for i in els.indices where related(i) { els[i]["x"] = JSON(els[i]["x"].dbl + dx); els[i]["y"] = JSON(els[i]["y"].dbl + dy); touch(i) }
        case "resize":
            for i in els.indices where ids.contains(els[i]["id"].str) {
                guard let b = WhiteboardGeometry.box(els[i]) else { continue }
                var minX = b.minX, minY = b.minY, maxX = b.maxX, maxY = b.maxY
                if a["w"].isNumber || a["width"].isNumber {
                    minX = CGFloat(a["x"].dbl); minY = CGFloat(a["y"].dbl); maxX = minX + CGFloat(a["w"].double ?? a["width"].dbl); maxY = minY + CGFloat(a["h"].double ?? a["height"].dbl)
                } else {
                    let h = a["handle"].str, x = CGFloat(a["x"].dbl), y = CGFloat(a["y"].dbl)
                    if h.contains("w") { minX = min(x, maxX - 4) }
                    if h.contains("e") { maxX = max(x, minX + 4) }
                    if h.hasPrefix("n") { minY = min(y, maxY - 4) }
                    if h.hasPrefix("s") { maxY = max(y, minY + 4) }
                }
                let sx = (maxX - minX) / max(1, b.width), sy = (maxY - minY) / max(1, b.height)
                if els[i]["points"].isArray {
                    let ox = els[i]["x"].dbl, oy = els[i]["y"].dbl
                    els[i]["points"] = JSON(els[i]["points"].arrayValue.map { pt in
                        [JSON(Double(minX) + (ox + pt[0].dbl - Double(b.minX)) * Double(sx) - Double(minX)), JSON(Double(minY) + (oy + pt[1].dbl - Double(b.minY)) * Double(sy) - Double(minY))]
                    })
                    els[i]["x"] = JSON(Double(minX)); els[i]["y"] = JSON(Double(minY))
                } else {
                    els[i]["x"] = JSON(Double(minX)); els[i]["y"] = JSON(Double(minY)); els[i]["width"] = JSON(Double(maxX - minX)); els[i]["height"] = JSON(Double(maxY - minY))
                }
                touch(i)
            }
        case "style":
            for i in els.indices where related(i) {
                for k in ["strokeColor", "backgroundColor", "fillStyle", "strokeWidth", "strokeStyle", "roughness", "opacity", "fontSize", "textAlign", "locked", "name"] where !a[k].isNull { els[i][k] = a[k] }
                touch(i)
            }
        case "text":
            let id = a["id"].str
            if let i = els.firstIndex(where: { $0["id"].str == id && $0["type"].str == "text" }) ?? els.firstIndex(where: { $0["containerId"].str == id && $0["type"].str == "text" }) {
                if a["text"].str.isEmpty { els[i]["isDeleted"] = true } else { els[i]["text"] = a["text"]; els[i]["originalText"] = a["text"] }
                touch(i)
            } else if let c = els.first(where: { $0["id"].str == id }), !a["text"].str.isEmpty {
                let b = WhiteboardGeometry.box(c) ?? .zero
                return edit(["data": { var d = data; d["elements"] = .array(els); return d }(), "op": "add",
                             "args": ["type": "text", "x": JSON(Double(b.minX + 8)), "y": JSON(Double(b.midY - 12)), "text": a["text"], "containerId": JSON(id)]])
            }
        case "delete":
            for i in els.indices where related(i) { els[i]["isDeleted"] = true; touch(i) }
        case "duplicate":
            let dx = a["dx"].double ?? 10, dy = a["dy"].double ?? 10
            var map: [String: String] = [:]
            for e in els where !e["isDeleted"].boolValue && (ids.contains(e["id"].str) || ids.contains(e["containerId"].str)) { map[e["id"].str] = newID() }
            for e in els where map[e["id"].str] != nil {
                var n = e
                n["id"] = JSON(map[e["id"].str]!)
                n["x"] = JSON(e["x"].dbl + dx); n["y"] = JSON(e["y"].dbl + dy); n["seed"] = JSON(rnd())
                if let c = map[e["containerId"].str] { n["containerId"] = JSON(c) }
                els.append(n)
                changed.append(n["id"].str)
            }
        case "order":
            let moving = els.filter { ids.contains($0["id"].str) || ids.contains($0["containerId"].str) }
            let rest = els.filter { !(ids.contains($0["id"].str) || ids.contains($0["containerId"].str)) }
            els = a["order"].str == "back" || a["order"].str == "backward" ? moving + rest : rest + moving
            changed = moving.map { $0["id"].str }
        case "group":
            let g = newID()
            for i in els.indices where ids.contains(els[i]["id"].str) { els[i]["groupIds"] = JSON(els[i]["groupIds"].arrayValue + [JSON(g)]); touch(i) }
        case "ungroup":
            for i in els.indices where ids.contains(els[i]["id"].str) { els[i]["groupIds"] = JSON(Array(els[i]["groupIds"].arrayValue.dropLast())); touch(i) }
        default:
            return ["error": ["code": "render_unavailable", "message": JSON(tr("mac.render.unavailable"))]]
        }
        data["elements"] = .array(els)
        return ["data": data, "changed": JSON(changed.map { JSON($0) })]
    }
}
