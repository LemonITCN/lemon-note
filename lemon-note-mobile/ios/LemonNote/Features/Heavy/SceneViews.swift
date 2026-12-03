import LemonNoteShared
import UIKit

/// 绘制指令缓存（§12.3：结果按输入哈希缓存；界面只保留可见区域的，§14.8）。上限 8 MB（按估算字节）。
/// 键与请求参数都带绘制环境（深浅色、强调色，共享包 RenderCache）；环境变了整体清空（Theme.syncRenderEnv）。
final class SceneCache {
    static let shared = SceneCache()
    private let cache = RenderCache<Scene>(limit: 8 * 1024 * 1024)
    private var inflight: [String: Task<JSON, Error>] = [:]

    var env: RenderEnv? { cache.env }
    @discardableResult func setEnv(_ e: RenderEnv) -> Bool { cache.setEnv(e) }

    /// 调核心的 render.* 方法，返回原始结果（思维导图带 nodes，图谱带坐标）。theme / accent 按当前绘制环境写进参数。
    func render(_ method: String, _ params: JSON) async throws -> JSON {
        let (key, p) = RenderCache<Scene>.request(method, params, env: Theme.shared.renderEnv)
        if let t = inflight[key] { return try await t.value }
        let t = Task<JSON, Error> { try await AppCore.shared.call(method, p, timeout: 30) }
        inflight[key] = t
        defer { inflight[key] = nil }
        return try await t.value
    }

    func scene(_ method: String, _ params: JSON) async throws -> Scene {
        let (key, _) = RenderCache<Scene>.request(method, params, env: Theme.shared.renderEnv)
        if let s = cache.get(key) { return s }
        let r = try await render(method, params)
        if r["error"].isObject || r["error"].isString {
            throw CoreError(code: "render_failed", message: r["error"]["message"].string ?? r["error"].str, extra: r["error"])
        }
        let s = Scene(r["scene"].isObject ? r["scene"] : r)
        cache.set(key, s, cost: s.approxBytes)
        ResourceCounter.inc("scene.parsed")
        return s
    }

    func purge() { cache.removeAll() }
    var count: Int { cache.count }
}

/// 照 Scene 画的视图（CoreGraphics，§12、§19.3）：按宽度等比缩放；图片项按需取附件位图。
final class SceneView: UIView {
    var scene: Scene? { didSet { invalidateIntrinsicContentSize(); setNeedsDisplay(); loadImages() } }
    var fitWidth = true
    /// 同时按高度缩放（白板、思维导图缩略图整幅放进有限高度里）
    var fitHeight = false
    var onTapNode: ((Scene.Hit) -> Void)?
    private var images: [String: CGImage] = [:]
    private var tipLabel: UILabel?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .clear
        isOpaque = false
        contentMode = .redraw
        addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(tap(_:))))
        ResourceCounter.inc("view.scene")
    }

    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.dec("view.scene") }

    var scale: CGFloat {
        guard let s = scene, s.width > 0 else { return 1 }
        guard fitWidth else { return 1 }
        let k = min(1.5, bounds.width / s.width)
        return fitHeight && s.height > 0 && bounds.height > 0 ? min(k, bounds.height / s.height) : k
    }

    override var intrinsicContentSize: CGSize {
        guard let s = scene else { return CGSize(width: UIView.noIntrinsicMetric, height: 60) }
        return CGSize(width: UIView.noIntrinsicMetric, height: s.height * (bounds.width > 0 ? min(1.5, bounds.width / max(1, s.width)) : 1))
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        invalidateIntrinsicContentSize()
    }

    override func draw(_ rect: CGRect) {
        guard let s = scene, let ctx = UIGraphicsGetCurrentContext() else { return }
        let k = scale
        let dx = fitWidth ? max(0, (bounds.width - s.width * k) / 2) : 0
        ctx.translateBy(x: dx, y: 0)
        ctx.scaleBy(x: k, y: k)
        s.draw(in: ctx, images: { [weak self] src in self?.images[src] }, placeholder: C.bgHover.cgColor)
    }

    private func loadImages() {
        guard let s = scene, let sess = Session.current else { return }
        for src in s.imageSources where images[src] == nil {
            guard let fid = fileID(fromSrc: src) else { continue }
            Task { [weak self] in
                let im = await ImageLoader.shared.image(ws: sess.wsID, fileID: fid, maxPixel: 800)
                guard let self, let cg = im?.cgImage else { return }
                self.images[src] = cg
                self.setNeedsDisplay()
            }
        }
    }

    func releaseResources() {
        scene = nil
        images.removeAll()
    }

    /// 点击：带 tip 的元素显示提示（图表悬停提示在触屏上改成点按）。
    @objc private func tap(_ g: UITapGestureRecognizer) {
        guard let s = scene else { return }
        let k = scale
        let dx = fitWidth ? max(0, (bounds.width - s.width * k) / 2) : 0
        let p = g.location(in: self)
        let sp = CGPoint(x: (p.x - dx) / k, y: p.y / k)
        tipLabel?.removeFromSuperview()
        if let h = s.hit(sp) {
            if let cb = onTapNode { cb(h); return }
            if let t = h.tip, t < s.tips.count { showTip(s.tips[t], at: p) }
        } else if let a = s.axisTip(at: sp), a.tip < s.tips.count {
            showTip(s.tips[a.tip], at: p)
        } else {
            onTapEmpty?()
        }
    }

    var onTapEmpty: (() -> Void)?

    private func showTip(_ tip: JSON, at p: CGPoint) {
        var lines = [tip["title"].str]
        for r in tip["rows"].arrayValue { lines.append([r["label"].str, r["value"].str].filter { !$0.isEmpty }.joined(separator: "  ")) }
        let l = PaddedLabel()
        l.text = lines.filter { !$0.isEmpty }.joined(separator: "\n")
        l.numberOfLines = 0
        l.font = Theme.shared.ui(12)
        l.textColor = C.text
        l.backgroundColor = C.bgElev
        l.layer.cornerRadius = 6
        l.layer.borderWidth = 1
        ThemedLayers.border(l.layer, C.border)
        l.clipsToBounds = true
        let size = l.sizeThatFits(CGSize(width: 220, height: 400))
        l.frame = CGRect(x: min(max(4, p.x - size.width / 2), bounds.width - size.width - 4), y: max(0, p.y - size.height - 10), width: size.width, height: size.height)
        addSubview(l)
        tipLabel = l
        DispatchQueue.main.asyncAfter(deadline: .now() + 3) { [weak l] in l?.removeFromSuperview() }
    }
}

final class PaddedLabel: UILabel {
    var insets = UIEdgeInsets(top: 6, left: 8, bottom: 6, right: 8)
    override func drawText(in rect: CGRect) { super.drawText(in: rect.inset(by: insets)) }
    override func sizeThatFits(_ size: CGSize) -> CGSize {
        let s = super.sizeThatFits(CGSize(width: size.width - insets.left - insets.right, height: size.height))
        return CGSize(width: s.width + insets.left + insets.right, height: s.height + insets.top + insets.bottom)
    }
}

/// 重内容块（公式、Mermaid、Graphviz、图表、思维导图、白板）：页面里显示核心排好版的缩略图，点开编辑。
final class SceneAtom: AtomView {
    private let sceneView = SceneView()
    private let status = UILabel()
    private var task: Task<Void, Never>?
    private var renderedKey = ""
    private var height: NSLayoutConstraint!

    override init(node: JSON, blockID: String, path: [Int], editor: EditorController?, editable: Bool) {
        super.init(node: node, blockID: blockID, path: path, editor: editor, editable: editable)
        status.font = Theme.shared.ui(13)
        status.textColor = C.text3
        status.numberOfLines = 0
        status.textAlignment = .center
        addSubview(sceneView)
        addSubview(status)
        sceneView.translatesAutoresizingMaskIntoConstraints = false
        status.translatesAutoresizingMaskIntoConstraints = false
        height = sceneView.heightAnchor.constraint(equalToConstant: 80)
        height.priority = .defaultHigh
        NSLayoutConstraint.activate([
            sceneView.topAnchor.constraint(equalTo: topAnchor, constant: 6),
            sceneView.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -6),
            sceneView.leadingAnchor.constraint(equalTo: leadingAnchor),
            sceneView.trailingAnchor.constraint(equalTo: trailingAnchor),
            height,
            status.centerXAnchor.constraint(equalTo: centerXAnchor),
            status.centerYAnchor.constraint(equalTo: centerYAnchor),
            status.widthAnchor.constraint(lessThanOrEqualTo: widthAnchor, constant: -16),
        ])
        if node["type"].str == "whiteboard" || node["type"].str == "mindmap" {
            layer.borderWidth = 1
            ThemedLayers.border(layer, C.border)
            layer.cornerRadius = 6
            sceneView.fitHeight = true
        }
        sceneView.onTapEmpty = { [weak self] in self?.openEditor() }
        sceneView.onTapNode = { [weak self] _ in self?.openEditor() }
        isAccessibilityElement = true
        accessibilityTraits = .button
        accessibilityLabel = tr("editor." + node["type"].str)
        MemoryPressure.warned.observe(self) { [weak self] in self?.releaseResources() }
        Theme.shared.renderEnvChanged.observe(self) { [weak self] in self?.refresh() }
    }

    required init?(coder: NSCoder) { fatalError() }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil { refresh() }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        if let s = sceneView.scene, s.width > 0, bounds.width > 0 {
            height.constant = min(560, s.height * min(1.5, bounds.width / s.width))
        }
    }

    /// 重内容块的绘制请求（theme / accent 由 SceneCache 按视图的绘制环境写入）。
    static func request(for node: JSON, width: CGFloat) -> (String, JSON)? {
        let a = node["attrs"]
        switch node["type"].str {
        case "mathBlock":
            let latex = a["latex"].str
            if latex.isEmpty { return nil }
            return ("render.math", ["latex": JSON(latex), "display": true, "size": 18])
        case "mermaid":
            if a["code"].str.isEmpty { return nil }
            return ("render.mermaid", ["code": a["code"], "width": JSON(Double(width))])
        case "graphviz":
            if a["code"].str.isEmpty { return nil }
            return ("render.graphviz", ["code": a["code"], "engine": JSON(a["engine"].string ?? "dot")])
        case "chart":
            if a["data"].isNull { return nil }
            var p: JSON = ["data": a["data"], "width": JSON(Double(width)), "height": 300]
            if let ws = Session.current?.wsID { p["ws"] = JSON(ws) }
            return ("render.chart", p)
        case "mindmap":
            if a["data"].isNull { return nil }
            return ("render.mindmap", ["data": a["data"], "layout": JSON(a["data"]["layout"].string ?? "logical")])
        case "whiteboard":
            // 缩略图：不带视口时核心画全部内容（场景大小 = 内容外框加边距），界面按宽度缩放（§12.7）
            return ("render.whiteboard", ["data": a["data"]])
        default:
            return nil
        }
    }

    override func refresh() {
        let width = max(240, bounds.width > 0 ? bounds.width : (superview?.bounds.width ?? 320))
        guard let (method, params) = SceneAtom.request(for: node, width: width) else {
            sceneView.scene = nil
            status.isHidden = false
            status.text = editable ? tr("ios.heavy.tap_edit", ["kind": tr("editor." + node["type"].str)]) : tr("editor." + node["type"].str)
            height.constant = 64
            editor?.relayout()
            return
        }
        // 已画的键含绘制环境：深浅色、强调色变了键就变，必定重画
        let key = RenderCache<Scene>.request(method, params, env: Theme.shared.renderEnv).key
        guard key != renderedKey else { return }
        renderedKey = key
        task?.cancel()
        status.isHidden = false
        status.text = tr("common.loading")
        task = Task { [weak self] in
            do {
                let s = try await SceneCache.shared.scene(method, params)
                guard let self, !Task.isCancelled else { return }
                self.status.isHidden = true
                self.sceneView.scene = s
                self.setNeedsLayout()
                self.layoutIfNeeded()
                self.editor?.relayout()
            } catch {
                guard let self, !Task.isCancelled else { return }
                self.sceneView.scene = nil
                self.status.isHidden = false
                self.status.text = tr("editor.renderError") + "：" + errorText(error)
                self.height.constant = 64
                self.renderedKey = ""
            }
        }
    }

    override func releaseResources() {
        task?.cancel()
        sceneView.releaseResources()
        renderedKey = ""
    }

    override func traitCollectionDidChange(_ previous: UITraitCollection?) {
        super.traitCollectionDidChange(previous)
        if previous?.userInterfaceStyle != traitCollection.userInterfaceStyle { renderedKey = ""; refresh() }
    }

    private func openEditor() {
        guard let host = parentViewController, let e = editor else { return }
        let bid = blockID, path = self.path
        switch node["type"].str {
        case "mindmap":
            let vc = MindmapEditorViewController(data: attrs["data"], editable: editable) { [weak e] d in e?.setAttrs(blockID: bid, path: path, attrs: ["data": d]) }
            host.present(UINavigationController(rootViewController: vc).fullScreen(), animated: true)
        case "whiteboard":
            let vc = WhiteboardViewController(data: attrs["data"], title: attrs["title"].str, editable: editable) { [weak e] d in e?.setAttrs(blockID: bid, path: path, attrs: ["data": d]) }
            host.present(UINavigationController(rootViewController: vc).fullScreen(), animated: true)
        default:
            let vc = SourceEditorViewController(node: node, editable: editable) { [weak e] a in e?.setAttrs(blockID: bid, path: path, attrs: a) }
            host.presentSheet(vc, medium: false)
        }
    }
}

extension UIViewController {
    func fullScreen() -> Self {
        modalPresentationStyle = .fullScreen
        return self
    }
}
