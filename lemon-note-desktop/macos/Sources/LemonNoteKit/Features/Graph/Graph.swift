import AppKit

/// 图谱画布（§12.9）：核心 graph.get 给出节点坐标与大小，这里原生绘制；平移缩放、悬停高亮邻居、点击打开页面、
/// 拖动节点（本地移动，松手后带 pinned 重新布局）。只画当前视口里的节点（§14.8）。
final class GraphCanvas: FlippedView {
    private var nodes: [JSON] = []
    private var pos: [String: CGPoint] = [:]
    private var edges: [(String, String)] = []
    private var neighbors: [String: Set<String>] = [:]
    private var zoom: CGFloat = 1
    private var pan = CGPoint.zero
    /// 用户平移 / 缩放过就不再随尺寸自动适配
    private var userMoved = false
    private var hover: String?
    private var drag: (String?, CGPoint)?
    private var dragged = false
    private var pinned: [String: [Double]] = [:]
    var center = ""
    private var scope = "all"
    private var depth = 1
    var filters: JSON = ["show_orphans": true, "show_attachments": false, "show_tags": false, "show_unresolved": false]
    private var fitted = false
    private var seq = 0
    var message = ""

    override init(frame: NSRect) {
        super.init(frame: frame)
        ResourceCounter.shared.inc("graph_view")
        // 节点颜色由核心按主题 / 强调色给：主题变了重新取
        Theme.changed.on(self) { [weak self] in self?.reload() }
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("graph_view") }

    func teardown() { nodes = []; pos = [:]; edges = []; neighbors = [:] }

    func load(scope: String, pageID: String = "", depth: Int = 1) {
        self.scope = scope
        self.center = pageID
        self.depth = depth
        reload()
    }

    func reload() {
        seq += 1
        let my = seq
        var p: JSON = ["ws": JSON(Workspaces.shared.activeID), "scope": JSON(scope), "filters": filters, "size": ["w": JSON(Double(max(400, bounds.width))), "h": JSON(Double(max(300, bounds.height)))],
                       "theme": JSON(Theme.isDark ? "dark" : "light"), "accent": JSON(Palette.accentName)]
        if !center.isEmpty { p["page_id"] = JSON(center); p["depth"] = JSON(depth) }
        if !pinned.isEmpty { p["pinned"] = JSON(pinned.mapValues { JSON($0.map { JSON($0) }) }) }
        Task {
            do {
                var r = try await Core.shared.call("graph.get", p)
                // 核心还没接上布局（laid_out: false，坐标全 0）时界面先做一次力导向（§15.1 同网页版）
                let ns = r["nodes"].arrayValue
                if r["laid_out"].bool == false && ns.count > 1 && ns.allSatisfy({ $0["x"].dbl == 0 && $0["y"].dbl == 0 }) {
                    var lr = UIFallback.layout(ns, r["edges"].arrayValue.map { ($0["a"].str, $0["b"].str) }, pinned: p["pinned"])
                    lr["laid_out"] = true
                    r = lr
                }
                guard my == seq else { return }
                apply(r)
            } catch {
                guard my == seq else { return }
                message = errorText(error)
                needsDisplay = true
            }
        }
    }

    private func apply(_ r: JSON) {
        nodes = r["nodes"].arrayValue
        pos = [:]
        for n in nodes { pos[n["id"].str] = CGPoint(x: n["x"].double ?? 0, y: n["y"].double ?? 0) }
        edges = r["edges"].arrayValue.map { ($0["a"].str, $0["b"].str) }
        neighbors = [:]
        for (a, b) in edges { neighbors[a, default: []].insert(b); neighbors[b, default: []].insert(a) }
        message = nodes.isEmpty ? tr("mac.graph.empty") : ""
        if !fitted { fit(); fitted = true }
        needsDisplay = true
    }

    override func setFrameSize(_ newSize: NSSize) {
        let changed = newSize != frame.size
        super.setFrameSize(newSize)
        if changed, !userMoved { fit(); needsDisplay = true }
    }

    func fit() {
        guard !pos.isEmpty else { return }
        let xs = pos.values.map { $0.x }, ys = pos.values.map { $0.y }
        let w = max(1, (xs.max()! - xs.min()!)), h = max(1, (ys.max()! - ys.min()!))
        zoom = min(2.5, max(0.05, min((bounds.width - 60) / w, (bounds.height - 60) / h)))
        pan = CGPoint(x: bounds.width / 2 - (xs.min()! + w / 2) * zoom, y: bounds.height / 2 - (ys.min()! + h / 2) * zoom)
    }

    private func toView(_ p: CGPoint) -> CGPoint { CGPoint(x: p.x * zoom + pan.x, y: p.y * zoom + pan.y) }
    private func toGraph(_ p: CGPoint) -> CGPoint { CGPoint(x: (p.x - pan.x) / zoom, y: (p.y - pan.y) / zoom) }

    private func color(_ n: JSON) -> NSColor {
        if let c = n["color"].string, !c.isEmpty { return NSColor(css: c) ?? Palette.color(c) }
        switch n["kind"].str {
        case "tag": return Palette.color("c-green")
        case "file": return Palette.color("c-orange")
        case "unresolved": return Palette.color("text-3")
        default: return n["id"].str == center ? Palette.color("accent") : Palette.color("text-2")
        }
    }

    override func draw(_ dirtyRect: NSRect) {
        Palette.color("bg").setFill()
        dirtyRect.fill()
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        if !message.isEmpty {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            let s = (message as NSString).size(withAttributes: a)
            (message as NSString).draw(at: NSPoint(x: (bounds.width - s.width) / 2, y: bounds.height / 2), withAttributes: a)
        }
        let vis = bounds.insetBy(dx: -40, dy: -40)
        let hl = hover.map { neighbors[$0, default: []].union([$0]) }
        ctx.setLineWidth(max(0.5, min(1.5, zoom)))
        for (a, b) in edges {
            guard let pa = pos[a], let pb = pos[b] else { continue }
            let va = toView(pa), vb = toView(pb)
            if !vis.contains(va) && !vis.contains(vb) { continue }
            let on = hl.map { $0.contains(a) && $0.contains(b) } ?? false
            ctx.setStrokeColor((on ? Palette.color("accent") : Palette.color("border-strong")).withAlphaComponent(hl == nil || on ? 1 : 0.35).cgColor)
            ctx.move(to: va); ctx.addLine(to: vb); ctx.strokePath()
        }
        for n in nodes {
            let id = n["id"].str
            guard let p = pos[id] else { continue }
            let v = toView(p)
            guard vis.contains(v) else { continue }
            let r = max(2.5, CGFloat(n["r"].double ?? 4) * min(2, max(0.6, zoom)))
            let dim = hl != nil && !(hl!.contains(id))
            color(n).withAlphaComponent(dim ? 0.3 : 1).setFill()
            NSBezierPath(ovalIn: NSRect(x: v.x - r, y: v.y - r, width: r * 2, height: r * 2)).fill()
            // 标题按核心给的 label_zoom 显示（缩放 ≥ 它才画，0 总是画，§12.9）；悬停与其邻居总是画
            let lz = CGFloat(n["label_zoom"].double ?? 0)
            if zoom >= lz || hover == id || (hl?.contains(id) ?? false) {
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(11.5), .foregroundColor: Palette.color(dim ? "text-3" : "text-2")]
                let t = n["title"].string.flatMap { $0.isEmpty ? nil : $0 } ?? tr("common.untitled")
                let s = (t as NSString).size(withAttributes: a)
                (t as NSString).draw(at: NSPoint(x: v.x - s.width / 2, y: v.y + r + 2), withAttributes: a)
            }
        }
    }

    private func nodeAt(_ p: CGPoint) -> String? {
        var best: (String, CGFloat)?
        for n in nodes {
            guard let q = pos[n["id"].str] else { continue }
            let v = toView(q)
            let d = hypot(v.x - p.x, v.y - p.y)
            let r = max(6, CGFloat(n["r"].double ?? 4) * zoom + 4)
            if d < r, d < (best?.1 ?? .infinity) { best = (n["id"].str, d) }
        }
        return best?.0
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }

    override func mouseMoved(with event: NSEvent) {
        let h = nodeAt(convert(event.locationInWindow, from: nil))
        if h != hover { hover = h; needsDisplay = true }
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        drag = (nodeAt(p), p)
        dragged = false
    }

    override func mouseDragged(with event: NSEvent) {
        guard let (id, last) = drag else { return }
        let p = convert(event.locationInWindow, from: nil)
        dragged = true
        if let id, let q = pos[id] { pos[id] = CGPoint(x: q.x + (p.x - last.x) / zoom, y: q.y + (p.y - last.y) / zoom) } else {
            pan.x += p.x - last.x; pan.y += p.y - last.y; userMoved = true
        }
        drag = (id, p)
        needsDisplay = true
    }

    override func mouseUp(with event: NSEvent) {
        defer { drag = nil }
        guard let (id, _) = drag else { return }
        if dragged, let id, let q = pos[id] {
            pinned[id] = [Double(q.x), Double(q.y)]
            reload()
            return
        }
        if !dragged, let id, let n = nodes.first(where: { $0["id"].str == id }) {
            switch n["kind"].str {
            case "page": LemonNoteApp.delegate?.main?.workbench.openPage(id, newTab: event.modifierFlags.contains(.command) || scope == "all")
            case "tag": if let m = LemonNoteApp.delegate?.main { SearchPanel.show(in: m, query: "#" + n["title"].str) }
            case "file": LemonNoteApp.delegate?.main?.workbench.openFile(String(id.drop { $0 != ":" }.dropFirst()), name: n["title"].str, newTab: true)
            default: break
            }
        }
    }

    override func scrollWheel(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        if event.modifierFlags.contains(.command) || !event.hasPreciseScrollingDeltas {
            zoomBy(1 + event.scrollingDeltaY * 0.01, at: p)
        } else {
            userMoved = true
            pan.x += event.scrollingDeltaX
            pan.y += event.scrollingDeltaY
            needsDisplay = true
        }
    }

    override func magnify(with event: NSEvent) { zoomBy(1 + event.magnification, at: convert(event.locationInWindow, from: nil)) }

    private func zoomBy(_ f: CGFloat, at p: CGPoint) {
        let g = toGraph(p)
        userMoved = true
        zoom = max(0.03, min(6, zoom * f))
        pan = CGPoint(x: p.x - g.x * zoom, y: p.y - g.y * zoom)
        needsDisplay = true
    }
}

/// 全库图谱标签页（§12.9）：画布 + 筛选（孤立页面、附件、标签、未解析链接）+ 适应窗口 + 加入书签。
final class GraphTabView: FlippedView, TabContent {
    let tab: TabItem
    private let canvas = GraphCanvas()
    private let bar = ToolbarView(height: 40)

    init(tab: TabItem) {
        self.tab = tab
        super.init(frame: .zero)
        addSubview(canvas)
        addSubview(bar)
        bar.add(NSTextField.label(tr("mac.graph.title"), font: Theme.font(14, .semibold)))
        bar.flexible()
        for (k, l) in [("show_orphans", "mac.graph.orphans"), ("show_attachments", "mac.graph.attachments"), ("show_tags", "mac.graph.tags"), ("show_unresolved", "mac.graph.unresolved")] {
            let b = NSButton(checkboxWithTitle: tr(l), target: nil, action: nil)
            if !tab.state["filters"][k].isNull { canvas.filters[k] = tab.state["filters"][k] }
            b.state = canvas.filters[k].boolValue ? .on : .off
            let t = ClosureTarget { [weak self, weak b] in
                guard let self else { return }
                self.canvas.filters[k] = JSON(b?.state == .on)
                self.canvas.reload()
            }
            objc_setAssociatedObject(b, &FieldWatcher.key, t, .OBJC_ASSOCIATION_RETAIN)
            b.target = t
            b.action = #selector(ClosureTarget.fire(_:))
            b.font = Theme.font(12.5)
            bar.add(b)
        }
        bar.add(GhostIconButton("view:fit", size: 15, tooltip: tr("mac.graph.fit")) { [weak self] in self?.canvas.fit(); self?.canvas.needsDisplay = true })
        bar.add(GhostIconButton("star", size: 15, tooltip: tr("mac.bookmark.add")) { [weak self] in
            guard let self else { return }
            Task { _ = try? await API.post("/api/bookmarks", ["kind": "graph", "target": ["filters": self.canvas.filters], "title": JSON(tr("mac.graph.title"))]); await Workspaces.shared.session?.loadSide() }
        })
        canvas.load(scope: "all")
        ResourceCounter.shared.inc("graph_tab")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("graph_tab") }

    override func layout() {
        super.layout()
        bar.frame = NSRect(x: 0, y: 0, width: bounds.width, height: 40)
        canvas.frame = NSRect(x: 0, y: 40, width: bounds.width, height: max(0, bounds.height - 40))
    }

    func saveState() { tab.state["filters"] = canvas.filters }
    func teardown() { canvas.teardown() }
    func focusContent() {}
}
