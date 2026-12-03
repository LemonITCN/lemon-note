import AppKit

/// 自测用：持有核心排版结果的重内容块
protocol SceneHolder: AnyObject { var scene: Scene? { get } }

/// 绘制指令缓存（§12.3、§14.8）：按请求内容的哈希缓存最近用过的少量 Scene；页面关闭、主题切换时清空。
final class SceneCache {
    static let shared = SceneCache()
    private var items: [String: (Scene?, JSON)] = [:]
    private var order: [String] = []
    private let limit = 24

    func get(_ key: String) -> (Scene?, JSON)? { items[key] }

    func put(_ key: String, _ scene: Scene?, _ raw: JSON) {
        if items[key] == nil { order.append(key) }
        items[key] = (scene, raw)
        if scene != nil { ResourceCounter.shared.inc("scene") }
        while order.count > limit {
            let k = order.removeFirst()
            if items.removeValue(forKey: k)?.0 != nil { ResourceCounter.shared.dec("scene") }
        }
    }

    func clear() {
        for (_, v) in items where v.0 != nil { ResourceCounter.shared.dec("scene") }
        items.removeAll()
        order.removeAll()
    }

    /// 请求核心绘制（带缓存）。返回 (scene, 原始结果)；核心不能绘制时 scene 为 nil、原始结果带 error。
    func render(_ method: String, _ params0: JSON) async -> (Scene?, JSON) {
        // 请求发出时盖上当前主题与强调色（覆盖调用方可能带的旧值），缓存键因此也含两者
        var params = params0
        params["theme"] = JSON(Theme.themeName)
        params["accent"] = JSON(Palette.accentName)
        let key = method + "|" + params.canonical()
        if let hit = get(key) { return hit }
        let r: JSON
        do { r = try await Core.shared.call(method, params) } catch { return (nil, ["error": ["message": JSON(errorText(error))]]) }
        let sceneJSON = r["scene"].isObject ? r["scene"] : r
        let sc: Scene? = r["error"].isNull && (sceneJSON["items"].isArray || sceneJSON["w"].double != nil) ? Scene(sceneJSON) : nil
        put(key, sc, r)
        return (sc, r)
    }
}

/// 公式块、Mermaid、Graphviz、图表：核心排版成 Scene，原生绘制；点「编辑源码」在下方展开源码框（改动 350ms 后重新绘制）。
final class SourceSceneAtom: AtomBase, NSTextViewDelegate, SceneHolder {
    let method: String
    let sourceKey: String
    private(set) var scene: Scene?
    private var error = ""
    private var unavailable = false
    private var editor: NSScrollView?
    private var editorText: NSTextView?
    private var seq = 0
    private let debounce = Debouncer(ms: 350)
    private var hovering = false { didSet { needsDisplay = true } }
    private var editButton: TextButton?

    init(_ n: JSON, method: String, sourceKey: String) {
        self.method = method
        self.sourceKey = sourceKey
        super.init(n)
    }
    required init?(coder: NSCoder) { fatalError() }

    private var source: String {
        let v = node["attrs"][sourceKey]
        return v.isString ? v.str : v.pretty()
    }

    override func didAttach() {
        let b = TextButton(tr("editor.editSource"), icon: "code") { [weak self] in self?.toggleEditor() }
        b.font = Theme.font(12.5)
        b.isHidden = true
        addSubview(b)
        editButton = b
        render()
        if source.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && editable { toggleEditor() }
    }

    override func nodeChanged(_ old: JSON) {
        if old["attrs"] != node["attrs"] {
            if editorText?.window?.firstResponder !== editorText { editorText?.string = source }
            render()
        }
    }

    private func params() -> JSON {
        let theme = JSON(Theme.isDark ? "dark" : "light")
        let w = JSON(Double(max(200, bounds.width > 0 ? bounds.width : 700)))
        switch method {
        case "render.math": return ["latex": JSON(node["attrs"]["latex"].str), "display": true, "size": 18, "color": JSON(Palette.hex("text", dark: Theme.isDark)), "theme": theme]
        case "render.graphviz": return ["code": JSON(node["attrs"]["code"].str), "engine": JSON(node["attrs"]["engine"].string ?? "dot"), "theme": theme]
        case "render.chart": return ["data": node["attrs"]["data"], "ws": JSON(Workspaces.shared.activeID), "theme": theme, "width": w, "height": 320]
        default: return ["code": JSON(node["attrs"]["code"].str), "theme": theme, "width": w]
        }
    }

    private func render() {
        seq += 1
        let my = seq
        let src = source
        guard !src.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { scene = nil; error = ""; block?.atomResized(); needsDisplay = true; return }
        Task { [weak self] in
            guard let self else { return }
            var p = self.params()
            // 数据库来源的图表：先经引擎取 ECharts option 再交给核心排版（§12，render.chart）
            if self.method == "render.chart", p["data"]["source"]["kind"].str == "database" {
                p["option"] = (try? await API.post("/api/charts/query", p["data"]))?["option"] ?? .null
            }
            let (sc, raw) = await SceneCache.shared.render(self.method, p)
            guard my == self.seq else { return }
            self.scene = sc
            self.unavailable = raw["error"]["code"].str == "render_unavailable"
            self.error = sc == nil ? (raw["error"]["message"].string ?? tr("editor.renderError")) + (raw["error"]["line"].int.map { " (line \($0))" } ?? "") : ""
            self.block?.atomResized()
            self.needsDisplay = true
        }
    }

    override func themeChanged() { render() }

    override func openEditor() { if editor == nil { toggleEditor() } else { window?.makeFirstResponder(editorText) } }

    private func toggleEditor() {
        guard editable else { return }
        if let e = editor {
            e.removeFromSuperview()
            editor = nil
            editorText = nil
        } else {
            let tv = NSTextView()
            tv.isRichText = false
            tv.font = NSFont.monospacedSystemFont(ofSize: 13, weight: .regular)
            tv.textColor = Palette.color("text")
            tv.drawsBackground = false
            tv.isAutomaticQuoteSubstitutionEnabled = false
            tv.isAutomaticDashSubstitutionEnabled = false
            tv.allowsUndo = true
            tv.string = source
            tv.delegate = self
            tv.textContainerInset = NSSize(width: 8, height: 8)
            let sv = NSScrollView()
            sv.documentView = tv
            sv.hasVerticalScroller = true
            sv.drawsBackground = true
            sv.backgroundColor = Palette.color("bg-sunken")
            sv.wantsLayer = true
            sv.layer?.cornerRadius = 6
            tv.minSize = NSSize(width: 0, height: 0)
            tv.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
            tv.isVerticallyResizable = true
            tv.autoresizingMask = [.width]
            addSubview(sv)
            editor = sv
            editorText = tv
            window?.makeFirstResponder(tv)
        }
        block?.atomResized()
    }

    func textDidChange(_ notification: Notification) {
        guard let tv = editorText else { return }
        let text = tv.string
        debounce.call { [weak self] in
            guard let self else { return }
            var v: JSON = JSON(text)
            if self.sourceKey == "data" {
                // 图表数据是 JSON（spec §8.4）
                guard let j = try? JSON.parse(text) else { self.error = tr("mac.chart.badJSON"); self.needsDisplay = true; return }
                v = j
            }
            self.setAttrs([self.sourceKey: v])
        }
    }

    private var editorHeight: CGFloat { editor == nil ? 0 : min(320, max(90, CGFloat(source.components(separatedBy: "\n").count) * 18 + 24)) }

    private func sceneHeight(_ w: CGFloat) -> CGFloat {
        if let s = scene, s.width > 0 { return min(s.height * min(1, w / s.width), 1600) }
        if source.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return 44 }
        if unavailable || !error.isEmpty { return min(260, CGFloat(source.components(separatedBy: "\n").count) * 18 + 48) }
        return 60
    }

    override func height(forWidth w: CGFloat) -> CGFloat {
        let pad: CGFloat = method == "render.math" ? 12 : 16
        return ceil(sceneHeight(w) + pad + (editor != nil ? editorHeight + 8 : 0))
    }

    override func layout() {
        super.layout()
        let sh = sceneHeight(bounds.width)
        editor?.frame = NSRect(x: 0, y: sh + 16, width: bounds.width, height: editorHeight)
        editButton?.frame = NSRect(x: bounds.width - 104, y: 6, width: 100, height: 24)
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true; editButton?.isHidden = !editable }
    override func mouseExited(with event: NSEvent) { hovering = false; editButton?.isHidden = true }

    override func draw(_ dirtyRect: NSRect) {
        let sh = sceneHeight(bounds.width)
        let area = NSRect(x: 0, y: 6, width: bounds.width, height: sh + (method == "render.math" ? 0 : 4))
        if hovering || selected { (selected ? Palette.color("accent-soft") : Palette.color("bg-hover")).setFill(); NSBezierPath(roundedRect: area, xRadius: 6, yRadius: 6).fill() }
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        if let s = scene, s.width > 0 {
            let scale = min(1, bounds.width / s.width)
            ctx.saveGState()
            ctx.translateBy(x: (bounds.width - s.width * scale) / 2, y: 8)
            ctx.scaleBy(x: scale, y: scale)
            s.drawNodes(s.nodes, in: ctx, offsets: [:])
            ctx.restoreGState()
            return
        }
        let src = source
        if src.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(14), .foregroundColor: Palette.color("text-3")]
            let label = method == "render.math" ? tr("mac.math.empty") : tr("mac.diagram.empty")
            (label as NSString).draw(at: NSPoint(x: 12, y: 18), withAttributes: a)
            return
        }
        // 核心不能绘制或出错：显示源码（不丢内容）与原因
        Palette.color("bg-sunken").setFill()
        NSBezierPath(roundedRect: area, xRadius: 6, yRadius: 6).fill()
        let ma: [NSAttributedString.Key: Any] = [.font: NSFont.monospacedSystemFont(ofSize: 12.5, weight: .regular), .foregroundColor: Palette.color("text-2")]
        (src as NSString).draw(in: NSRect(x: 14, y: 14, width: bounds.width - 28, height: sh - 30), withAttributes: ma)
        let ea: [NSAttributedString.Key: Any] = [.font: Theme.font(12), .foregroundColor: unavailable ? Palette.color("text-3") : Palette.color("danger")]
        ((unavailable ? tr("mac.render.unavailable") : error) as NSString).draw(at: NSPoint(x: 14, y: sh - 12), withAttributes: ea)
    }

    override func click(_ event: NSEvent) { if event.clickCount == 2 { toggleEditor() } }

    override func releaseResources() {
        debounce.cancel()
        scene = nil
    }
}

/// 思维导图块：缩略图（render.mindmap），点「编辑」进入思维导图编辑器（§12.8）。
final class MindmapAtom: AtomBase, SceneHolder {
    private(set) var scene: Scene?
    private var hovering = false { didSet { needsDisplay = true } }

    override func didAttach() { render() }
    override func nodeChanged(_ old: JSON) { if old["attrs"] != node["attrs"] { render() } }
    override func themeChanged() { render() }

    private func render() {
        Task { [weak self] in
            guard let self else { return }
            let d = self.node["attrs"]["data"]
            let (sc, _) = await SceneCache.shared.render("render.mindmap", ["data": d, "layout": JSON(d["layout"].string ?? "logical"), "theme": JSON(Theme.isDark ? "dark" : "light")])
            self.scene = sc
            self.block?.atomResized()
            self.needsDisplay = true
        }
    }

    override func height(forWidth w: CGFloat) -> CGFloat {
        if let s = scene, s.width > 0 { return min(420, max(120, s.height * min(1, w / s.width))) + 12 }
        return 180
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }

    override func draw(_ dirtyRect: NSRect) {
        let r = bounds.insetBy(dx: 0, dy: 6)
        Palette.color("bg-soft").setFill()
        let p = NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6)
        p.fill()
        (selected ? Palette.color("accent") : Palette.color("border")).setStroke()
        p.stroke()
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        if let s = scene, s.width > 0 {
            let scale = min(1, min(r.width / s.width, r.height / s.height))
            ctx.saveGState()
            ctx.translateBy(x: r.midX - s.width * scale / 2, y: r.midY - s.height * scale / 2)
            ctx.scaleBy(x: scale, y: scale)
            s.drawNodes(s.nodes, in: ctx, offsets: [:])
            ctx.restoreGState()
        } else {
            // 核心还不能绘制：按大纲文字列出
            MindmapOutline.draw(node["attrs"]["data"]["root"], in: r.insetBy(dx: 16, dy: 12))
        }
        if hovering {
            let t = editable ? tr("mac.mindmap.edit") : tr("mac.mindmap.view")
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5), .foregroundColor: Palette.color("text-2")]
            let s = (t as NSString).size(withAttributes: a)
            let br = NSRect(x: r.maxX - s.width - 22, y: r.minY + 8, width: s.width + 14, height: 22)
            Palette.color("bg-elev").setFill(); NSBezierPath(roundedRect: br, xRadius: 4, yRadius: 4).fill()
            (t as NSString).draw(at: NSPoint(x: br.minX + 7, y: br.minY + 3), withAttributes: a)
        }
    }

    override func openEditor() { click(NSEvent()) }

    override func click(_ event: NSEvent) {
        guard let b = block else { return }
        MindmapEditor.open(data: node["attrs"]["data"], editable: editable, in: window) { [weak self] newData in
            guard let self else { return }
            self.setAttrs(["data": newData])
            _ = b
        }
    }

    override func releaseResources() { scene = nil }
}

/// 核心不能绘制思维导图时的大纲文字。
enum MindmapOutline {
    static func draw(_ root: JSON, in r: NSRect) {
        var y = r.minY
        func walk(_ n: JSON, _ depth: Int) {
            guard y < r.maxY - 16 else { return }
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(depth == 0 ? 14 : 13, depth == 0 ? .semibold : .regular), .foregroundColor: Palette.color(depth == 0 ? "text" : "text-2")]
            ((depth == 0 ? "" : "· ") + n["text"].str as NSString).draw(at: NSPoint(x: r.minX + CGFloat(depth) * 18, y: y), withAttributes: a)
            y += 20
            if !(n["collapsed"].boolValue) { for c in n["children"].arrayValue { walk(c, depth + 1) } }
        }
        walk(root, 0)
    }
}

/// 白板块：缩略图（render.whiteboard 按内容范围），点击进入全屏编辑（§12.7）。
final class WhiteboardAtom: AtomBase, SceneHolder {
    private(set) var scene: Scene?
    private var hovering = false { didSet { needsDisplay = true } }

    override func didAttach() { render() }
    override func nodeChanged(_ old: JSON) { if old["attrs"] != node["attrs"] { render() } }
    override func themeChanged() { render() }

    private func render() {
        Task { [weak self] in
            guard let self else { return }
            let data = self.node["attrs"]["data"]
            // 不给视口：核心按内容外框加边距出缩略图（§12.7）
            let (sc, _) = await SceneCache.shared.render("render.whiteboard", ["data": data, "theme": JSON(Theme.isDark ? "dark" : "light")])
            self.scene = sc
            self.needsDisplay = true
        }
    }

    override func height(forWidth w: CGFloat) -> CGFloat { 300 }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true }
    override func mouseExited(with event: NSEvent) { hovering = false }

    override func draw(_ dirtyRect: NSRect) {
        let r = bounds.insetBy(dx: 0, dy: 6)
        Palette.color("bg").setFill()
        let p = NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6)
        p.fill()
        (selected ? Palette.color("accent") : Palette.color("border")).setStroke()
        p.stroke()
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        let elements = node["attrs"]["data"]["elements"].arrayValue.filter { !$0["isDeleted"].boolValue }
        if let s = scene, s.width > 0 {
            let scale = min(1, min((r.width - 20) / s.width, (r.height - 20) / s.height))
            ctx.saveGState()
            ctx.addPath(CGPath(roundedRect: r, cornerWidth: 6, cornerHeight: 6, transform: nil))
            ctx.clip()
            ctx.translateBy(x: r.midX - s.width * scale / 2, y: r.midY - s.height * scale / 2)
            ctx.scaleBy(x: scale, y: scale)
            s.drawNodes(s.nodes, in: ctx, offsets: [:])
            ctx.restoreGState()
        } else if !elements.isEmpty {
            ctx.saveGState()
            ctx.addPath(CGPath(roundedRect: r, cornerWidth: 6, cornerHeight: 6, transform: nil))
            ctx.clip()
            WhiteboardGeometry.drawPreview(elements, in: r.insetBy(dx: 16, dy: 16), ctx: ctx)
            ctx.restoreGState()
        } else {
            Icons.draw("whiteboard", in: NSRect(x: r.midX - 16, y: r.midY - 26, width: 32, height: 32), color: Palette.color("text-3"), ctx: ctx)
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(13), .foregroundColor: Palette.color("text-3")]
            let t = tr("mac.whiteboard.empty") as NSString
            let s = t.size(withAttributes: a)
            t.draw(at: NSPoint(x: r.midX - s.width / 2, y: r.midY + 12), withAttributes: a)
        }
        let title = node["attrs"]["title"].str
        if !title.isEmpty {
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5, .medium), .foregroundColor: Palette.color("text-2")]
            (title as NSString).draw(at: NSPoint(x: r.minX + 12, y: r.minY + 8), withAttributes: a)
        }
        if hovering {
            let t = tr("mac.whiteboard.open")
            let a: [NSAttributedString.Key: Any] = [.font: Theme.font(12.5), .foregroundColor: Palette.color("text-2")]
            let s = (t as NSString).size(withAttributes: a)
            let br = NSRect(x: r.maxX - s.width - 22, y: r.minY + 8, width: s.width + 14, height: 22)
            Palette.color("bg-elev").setFill(); NSBezierPath(roundedRect: br, xRadius: 4, yRadius: 4).fill()
            Palette.color("border").setStroke(); NSBezierPath(roundedRect: br, xRadius: 4, yRadius: 4).stroke()
            (t as NSString).draw(at: NSPoint(x: br.minX + 7, y: br.minY + 3), withAttributes: a)
        }
    }

    override func openEditor() { click(NSEvent()) }

    override func click(_ event: NSEvent) {
        WhiteboardEditor.open(data: node["attrs"]["data"], title: node["attrs"]["title"].str, editable: editable, pageID: pageID, in: window) { [weak self] d in
            self?.setAttrs(["data": d])
        }
    }

    override func releaseResources() { scene = nil }
}
