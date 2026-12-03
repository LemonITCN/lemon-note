import LemonNoteShared
import UIKit

// MARK: - 源码类重内容（公式、Mermaid、Graphviz、图表）：左 / 上源码，右 / 下实时预览（核心排版，原生绘制）

final class SourceEditorViewController: UIViewController, UITextViewDelegate {
    private var node: JSON
    private let editable: Bool
    private let onSave: (JSON) -> Void
    private let text = UITextView()
    private let preview = SceneView()
    private let status = UILabel()
    private var engine: String
    private var task: Task<Void, Never>?

    init(node: JSON, editable: Bool, onSave: @escaping (JSON) -> Void) {
        self.node = node
        self.editable = editable
        self.onSave = onSave
        engine = node["attrs"]["engine"].string ?? "dot"
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError() }

    private var type: String { node["type"].str }
    private var sourceKey: String { type == "mathBlock" ? "latex" : (type == "chart" ? "data" : "code") }

    override func viewDidLoad() {
        super.viewDidLoad()
        // 深浅色、强调色变了：按新环境重画（缓存已清）
        Theme.shared.renderEnvChanged.observe(self) { [weak self] in self?.schedule() }
        title = tr("editor." + type)
        view.backgroundColor = C.bg
        navigationItem.leftBarButtonItem = closeButton()
        if editable {
            navigationItem.rightBarButtonItem = UIBarButtonItem(title: tr("common.save"), primaryAction: UIAction { [weak self] _ in self?.save() })
        }
        text.font = Theme.shared.mono(14)
        text.autocapitalizationType = .none
        text.autocorrectionType = .no
        text.smartQuotesType = .no
        text.smartDashesType = .no
        text.backgroundColor = C.codeBg
        text.layer.cornerRadius = 8
        text.textContainerInset = UIEdgeInsets(top: 10, left: 8, bottom: 10, right: 8)
        text.isEditable = editable
        text.delegate = self
        let a = node["attrs"]
        text.text = type == "chart" ? (a["data"].isNull ? "{\n  \"type\": \"bar\",\n  \"source\": {\"kind\": \"static\", \"option\": {}}\n}" : a["data"].pretty()) : a[sourceKey].str
        status.font = Theme.shared.ui(12)
        status.textColor = C.danger
        status.numberOfLines = 0
        let previewScroll = UIScrollView()
        previewScroll.addSubview(preview)
        preview.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            preview.topAnchor.constraint(equalTo: previewScroll.contentLayoutGuide.topAnchor),
            preview.bottomAnchor.constraint(equalTo: previewScroll.contentLayoutGuide.bottomAnchor),
            preview.leadingAnchor.constraint(equalTo: previewScroll.contentLayoutGuide.leadingAnchor),
            preview.widthAnchor.constraint(equalTo: previewScroll.frameLayoutGuide.widthAnchor),
        ])
        var top: [UIView] = []
        if type == "graphviz" {
            let seg = UISegmentedControl(items: ["dot", "neato", "circo", "twopi", "fdp"])
            seg.selectedSegmentIndex = ["dot", "neato", "circo", "twopi", "fdp"].firstIndex(of: engine) ?? 0
            seg.isEnabled = editable
            seg.addAction(UIAction { [weak self, weak seg] _ in
                self?.engine = ["dot", "neato", "circo", "twopi", "fdp"][seg?.selectedSegmentIndex ?? 0]
                self?.schedule()
            }, for: .valueChanged)
            top.append(seg)
        }
        let regular = traitCollection.horizontalSizeClass == .regular
        let main = regular ? hstack([text, vstack([previewScroll, status], spacing: 4)], spacing: 12, align: .fill) : vstack([text, status, previewScroll], spacing: 8)
        if regular { text.widthAnchor.constraint(equalTo: main.widthAnchor, multiplier: 0.45).isActive = true } else { text.heightAnchor.constraint(equalTo: view.heightAnchor, multiplier: 0.35).isActive = true }
        let s = vstack(top + [main], spacing: 8)
        view.addSubview(s)
        s.pin(to: view, insets: UIEdgeInsets(top: 8, left: 12, bottom: 8, right: 12), safe: true)
        schedule()
    }

    func textViewDidChange(_ textView: UITextView) { schedule() }

    private func current() -> JSON? {
        var n = node
        if type == "chart" {
            guard let d = try? JSON.parse(text.text) else { status.text = tr("ios.heavy.bad_json"); return nil }
            n["attrs"]["data"] = d
        } else {
            n["attrs"][sourceKey] = JSON(text.text)
        }
        if type == "graphviz" { n["attrs"]["engine"] = JSON(engine) }
        return n
    }

    private func schedule() {
        task?.cancel()
        task = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 350_000_000)
            guard let self, !Task.isCancelled, let n = self.current() else { return }
            guard let (m, p) = SceneAtom.request(for: n, width: max(280, self.preview.bounds.width)) else { self.preview.scene = nil; return }
            do {
                let s = try await SceneCache.shared.scene(m, p)
                self.preview.scene = s
                self.preview.heightAnchor.constraint(equalToConstant: s.height * min(1.5, max(280, self.preview.bounds.width) / max(1, s.width))).withPriority(.defaultHigh).isActive = true
                self.status.text = ""
            } catch {
                let line = (error as? CoreError)?.extra["line"].int
                self.status.text = (line.map { tr("ios.heavy.line", ["n": String($0)]) + "：" } ?? "") + errorText(error)
            }
        }
    }

    private func save() {
        guard let n = current() else { return }
        var a: JSON = [:]
        a[sourceKey] = n["attrs"][sourceKey]
        if type == "graphviz" { a["engine"] = JSON(engine) }
        onSave(a)
        dismiss(animated: true)
    }
}

// MARK: - 思维导图（§12.8）：核心布局与绘制，界面负责命中、改字、键盘操作；手机以查看为主（同样可编辑），平板完整编辑

final class MindmapEditorViewController: UIViewController, UIScrollViewDelegate {
    private var data: JSON
    private let editable: Bool
    private let onSave: (JSON) -> Void
    private let scroll = UIScrollView()
    private let sceneView = SceneView()
    private var nodes: [JSON] = []
    private var selected: String?
    private var dirty = false
    private var layout: String

    init(data: JSON, editable: Bool, onSave: @escaping (JSON) -> Void) {
        self.data = data.isNull ? ["root": ["id": JSON(newBlockID()), "text": JSON(tr("ios.mindmap.root")), "children": []], "layout": "logical"] : data
        self.editable = editable
        self.onSave = onSave
        layout = data["layout"].string ?? "logical"
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        // 深浅色、强调色变了：按新环境重画（缓存已清）
        Theme.shared.renderEnvChanged.observe(self) { [weak self] in self?.render() }
        title = tr("editor.mindmap")
        view.backgroundColor = C.bg
        navigationItem.leftBarButtonItem = UIBarButtonItem(title: tr("common.done"), primaryAction: UIAction { [weak self] _ in self?.close() })
        navigationItem.rightBarButtonItem = UIBarButtonItem(image: Icon.image("mindmap", size: 18), menu: Menus.build(["logical", "mind", "org", "tree"].map { l in
            .item(tr("ios.mindmap.layout." + l), "mindmap", checked: l == layout) { [weak self] in self?.layout = l; self?.data["layout"] = JSON(l); self?.dirty = true; self?.render() }
        }))
        scroll.delegate = self
        scroll.minimumZoomScale = 0.3
        scroll.maximumZoomScale = 3
        view.addSubview(scroll)
        scroll.pin(to: view, safe: true)
        sceneView.fitWidth = false
        scroll.addSubview(sceneView)
        let tap = UITapGestureRecognizer(target: self, action: #selector(tap(_:)))
        sceneView.addGestureRecognizer(tap)
        let dbl = UITapGestureRecognizer(target: self, action: #selector(doubleTap(_:)))
        dbl.numberOfTapsRequired = 2
        sceneView.addGestureRecognizer(dbl)
        tap.require(toFail: dbl)
        if editable {
            navigationController?.isToolbarHidden = false
            toolbarItems = [
                bar("plus", tr("ios.mindmap.child")) { [weak self] in self?.edit("add_child") },
                bar("list", tr("ios.mindmap.sibling")) { [weak self] in self?.edit("add_sibling") },
                bar("edit", tr("common.edit")) { [weak self] in self?.editText() },
                bar("toggle", tr("ios.mindmap.collapse")) { [weak self] in self?.edit("toggle_collapse") },
                bar("comment", tr("ios.mindmap.note")) { [weak self] in self?.editNote() },
                .flexibleSpace(),
                bar("trash", tr("common.delete")) { [weak self] in self?.edit("delete") },
            ]
        }
        addKeyCommand(UIKeyCommand(input: "\t", modifierFlags: [], action: #selector(kChild)))
        addKeyCommand(UIKeyCommand(input: "\r", modifierFlags: [], action: #selector(kSibling)))
        addKeyCommand(UIKeyCommand(input: "\u{8}", modifierFlags: [], action: #selector(kDelete)))
        addKeyCommand(UIKeyCommand(input: " ", modifierFlags: [], action: #selector(kEdit)))
        render()
    }

    @objc private func kChild() { edit("add_child") }
    @objc private func kSibling() { edit("add_sibling") }
    @objc private func kDelete() { edit("delete") }
    @objc private func kEdit() { editText() }

    private func bar(_ icon: String, _ label: String, _ run: @escaping () -> Void) -> UIBarButtonItem {
        let b = UIBarButtonItem(image: Icon.image(icon, size: 20), primaryAction: UIAction { _ in run() })
        b.accessibilityLabel = label
        return b
    }

    func viewForZooming(in scrollView: UIScrollView) -> UIView? { sceneView }

    private func render() {
        var p: JSON = ["data": data, "layout": JSON(layout)]
        if let selected { p["selected"] = JSON(selected) }
        Task {
            do {
                let r = try await SceneCache.shared.render("render.mindmap", p)
                let s = Scene(r["scene"])
                nodes = r["nodes"].arrayValue
                sceneView.scene = s
                sceneView.frame = CGRect(x: 0, y: 0, width: max(s.width, 10), height: max(s.height, 10))
                scroll.contentSize = sceneView.frame.size
            } catch { Toast.error(error) }
        }
    }

    private func node(at p: CGPoint) -> String? {
        nodes.first { CGRect(x: $0["x"].double ?? 0, y: $0["y"].double ?? 0, width: $0["w"].double ?? 0, height: $0["h"].double ?? 0).contains(p) }?["id"].string
    }

    @objc private func tap(_ g: UITapGestureRecognizer) {
        selected = node(at: g.location(in: sceneView))
        render()
    }

    @objc private func doubleTap(_ g: UITapGestureRecognizer) {
        selected = node(at: g.location(in: sceneView))
        editText()
    }

    private func edit(_ op: String, _ extra: JSON = [:]) {
        guard editable, let id = selected else { Toast.show(tr("ios.mindmap.select")); return }
        var args: JSON = ["id": JSON(id)]
        for (k, v) in extra.object?.pairs ?? [] { args[k] = v }
        Task {
            do {
                let r = try await AppCore.shared.call("mindmap.edit", ["data": data, "op": JSON(op), "args": args])
                data = r["data"]
                if let ns = r["selected"].string { selected = ns }
                dirty = true
                render()
            } catch { Toast.error(error) }
        }
    }

    private func findText(_ id: String) -> String {
        var out = ""
        func rec(_ n: JSON) { if n["id"].str == id { out = n["text"].str; return }; n["children"].arrayValue.forEach(rec) }
        rec(data["root"])
        return out
    }

    private func editText() {
        guard editable, let id = selected else { return }
        Task {
            guard let t = await Dialog.prompt(self, title: tr("common.edit"), text: findText(id)) else { return }
            edit("set_text", ["text": JSON(t)])
        }
    }

    private func editNote() {
        guard editable, selected != nil else { return }
        Task {
            guard let t = await Dialog.prompt(self, title: tr("ios.mindmap.note")) else { return }
            edit("set_note", ["note": JSON(t)])
        }
    }

    private func close() {
        if dirty { onSave(data) }
        dismiss(animated: true)
    }
}

// MARK: - 白板（§12.7）：核心渲染（手绘风）、命中测试与编辑；界面负责平移缩放、工具栏、拖动时的临时外框

final class WhiteboardViewController: UIViewController {
    private var data: JSON
    private let editable: Bool
    private let onSave: (JSON) -> Void
    private let canvas = WhiteboardCanvas()
    private var viewport = (x: CGFloat(0), y: CGFloat(0), zoom: CGFloat(1))
    private var tool = "select"
    private var selected: [String] = []
    private var dirty = false
    private var renderTask: Task<Void, Never>?
    private var lastRender = Date.distantPast
    private let tools = ["select", "rectangle", "diamond", "ellipse", "arrow", "line", "freedraw", "text", "eraser"]
    /// 白板工具图标三端统一用 wb:* 名字（§12.2）
    private let toolIcons = ["select": "wb:select", "rectangle": "wb:rectangle", "diamond": "wb:diamond", "ellipse": "wb:ellipse", "arrow": "wb:arrow", "line": "wb:line",
                             "freedraw": "wb:pen", "text": "wb:text", "eraser": "wb:eraser"]
    private var fitted = false
    private var toolButtons: [String: UIButton] = [:]

    init(data: JSON, title: String, editable: Bool, onSave: @escaping (JSON) -> Void) {
        self.data = data.isNull ? ["elements": [], "appState": [:], "files": [:]] : data
        self.editable = editable
        self.onSave = onSave
        super.init(nibName: nil, bundle: nil)
        self.title = title.isEmpty ? tr("editor.whiteboard") : title
    }

    required init?(coder: NSCoder) { fatalError() }

    override func viewDidLoad() {
        super.viewDidLoad()
        // 深浅色、强调色变了：按新环境重画（缓存已清）
        Theme.shared.renderEnvChanged.observe(self) { [weak self] in self?.requestScene(force: true) }
        view.backgroundColor = C.bg
        navigationItem.leftBarButtonItem = UIBarButtonItem(title: tr("common.done"), primaryAction: UIAction { [weak self] _ in self?.close() })
        let viewMenu = UIBarButtonItem(image: Icon.image("view:fit", size: 18), menu: Menus.build([
            .item(tr("graph.fit"), "view:fit") { [weak self] in self?.fitContent(fill: false) },
            .item(tr("ios.wb.fill"), "view:fill") { [weak self] in self?.fitContent(fill: true) },
        ]))
        navigationItem.rightBarButtonItems = [viewMenu]
        if editable {
            navigationItem.rightBarButtonItems = [viewMenu,
                UIBarButtonItem(image: Icon.image("trash", size: 18), primaryAction: UIAction { [weak self] _ in self?.deleteSelected() }),
                UIBarButtonItem(image: Icon.image("palette", size: 18), menu: Menus.build(["#1e1e1e", "#e03131", "#2f9e44", "#1971c2", "#f08c00", "#9c36b5"].map { c in
                    .item(c, "palette") { [weak self] in self?.style(["strokeColor": JSON(c)]) }
                })),
                UIBarButtonItem(image: Icon.image("duplicate", size: 18), primaryAction: UIAction { [weak self] _ in self?.op("duplicate", ["ids": JSON(self?.selected ?? [])]) }),
            ]
        }
        view.addSubview(canvas)
        canvas.pin(to: view, safe: true)
        canvas.owner = self
        if editable {
            let bar = UIStackView()
            bar.axis = .horizontal
            bar.distribution = .fillEqually
            bar.backgroundColor = C.bgElev
            bar.layer.cornerRadius = 12
            bar.layer.shadowColor = UIColor.black.cgColor
            bar.layer.shadowOpacity = 0.12
            bar.layer.shadowRadius = 10
            for t in tools {
                let b = UIButton(type: .system)
                b.setImage(Icon.image(toolIcons[t] ?? "dot", size: 18), for: .normal)
                b.accessibilityLabel = tr("ios.wb.tool." + t)
                b.addAction(UIAction { [weak self] _ in self?.setTool(t) }, for: .touchUpInside)
                bar.addArrangedSubview(b)
                toolButtons[t] = b
            }
            view.addSubview(bar)
            bar.translatesAutoresizingMaskIntoConstraints = false
            NSLayoutConstraint.activate([
                bar.centerXAnchor.constraint(equalTo: view.centerXAnchor),
                bar.bottomAnchor.constraint(equalTo: view.safeAreaLayoutGuide.bottomAnchor, constant: -10),
                bar.heightAnchor.constraint(equalToConstant: 46),
                bar.widthAnchor.constraint(lessThanOrEqualTo: view.widthAnchor, constant: -20),
                bar.widthAnchor.constraint(equalToConstant: 44 * CGFloat(tools.count)).withPriority(.defaultHigh),
            ])
            setTool("select")
            // 快捷键同 Excalidraw：V R D O A L P T E
            for (k, t) in ["v": "select", "r": "rectangle", "d": "diamond", "o": "ellipse", "a": "arrow", "l": "line", "p": "freedraw", "t": "text", "e": "eraser"] {
                let cmd = UIKeyCommand(input: k, modifierFlags: [], action: #selector(keyTool(_:)))
                cmd.title = t
                addKeyCommand(cmd)
            }
        }
    }

    @objc private func keyTool(_ c: UIKeyCommand) { setTool(c.title) }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        if !fitted, canvas.bounds.width > 0 {
            fitted = true
            fitContent(fill: false, render: false)
        }
        requestScene(force: true)
    }

    /// 内容外框（画布坐标，按元素的 x / y / width / height 与线条点粗算）。
    private func contentBounds() -> CGRect? {
        var r: CGRect?
        for e in data["elements"].arrayValue where !e["isDeleted"].boolValue {
            let x = e["x"].double ?? 0, y = e["y"].double ?? 0
            var b = CGRect(x: x, y: y, width: e["width"].double ?? 0, height: e["height"].double ?? 0).standardized
            for p in e["points"].arrayValue {
                b = b.union(CGRect(x: x + (p[0].double ?? 0), y: y + (p[1].double ?? 0), width: 0, height: 0))
            }
            r = r.map { $0.union(b) } ?? b
        }
        return r
    }

    /// 适应窗口（全部内容放进视口，最多放大到 100%）/ 放大到窗口（内容铺满视口，可超过 100%）。
    private func fitContent(fill: Bool, render: Bool = true) {
        let size = canvas.bounds.size
        guard size.width > 0, let b = contentBounds(), b.width > 0 || b.height > 0 else { return }
        let pad: CGFloat = 40
        let z = min((size.width - pad * 2) / max(1, b.width), (size.height - pad * 2) / max(1, b.height))
        viewport.zoom = max(0.1, min(8, fill ? z : min(1, z)))
        viewport.x = b.midX - size.width / 2 / viewport.zoom
        viewport.y = b.midY - size.height / 2 / viewport.zoom
        if render { requestScene(force: true) }
    }

    private func setTool(_ t: String) {
        tool = t
        for (k, b) in toolButtons { b.tintColor = k == t ? C.accent : C.text }
    }

    var currentTool: String { editable ? tool : "select" }

    func toCanvas(_ p: CGPoint) -> CGPoint { CGPoint(x: viewport.x + p.x / viewport.zoom, y: viewport.y + p.y / viewport.zoom) }

    func pan(by d: CGPoint) {
        viewport.x -= d.x / viewport.zoom
        viewport.y -= d.y / viewport.zoom
        requestScene()
    }

    func zoom(by s: CGFloat, at p: CGPoint) {
        let before = toCanvas(p)
        viewport.zoom = max(0.1, min(8, viewport.zoom * s))
        viewport.x = before.x - p.x / viewport.zoom
        viewport.y = before.y - p.y / viewport.zoom
        requestScene()
    }

    /// 视口变化只重新请求 Scene（限频，§12.7）。
    func requestScene(force: Bool = false) {
        if !force && Date().timeIntervalSince(lastRender) < 0.05 { return }
        lastRender = Date()
        renderTask?.cancel()
        let size = canvas.bounds.size
        guard size.width > 0 else { return }
        let p: JSON = Theme.shared.renderEnv.stamp(["data": data,
                       "viewport": ["x": JSON(Double(viewport.x)), "y": JSON(Double(viewport.y)), "zoom": JSON(Double(viewport.zoom)), "w": JSON(Double(size.width)), "h": JSON(Double(size.height))],
                       "selected": JSON(selected)])
        renderTask = Task { [weak self] in
            guard let r = try? await AppCore.shared.call("render.whiteboard", p, timeout: 20), !Task.isCancelled else { return }
            self?.canvas.scene = Scene(r["scene"].isObject ? r["scene"] : r)
        }
    }

    func tapAt(_ p: CGPoint) {
        let c = toCanvas(p)
        switch currentTool {
        case "text":
            Task {
                guard let t = await Dialog.prompt(self, title: tr("ios.wb.tool.text")), !t.isEmpty else { return }
                // add 建出空文字元素，再用 text 写入（核心按字号算外框，§12.7 whiteboard.edit）
                let id = WhiteboardViewController.newElementID()
                ops([("add", ["type": "text", "x": JSON(Double(c.x)), "y": JSON(Double(c.y)), "id": JSON(id)]), ("text", ["id": JSON(id), "text": JSON(t)])], select: id)
            }
        case "eraser":
            hit(c) { [weak self] id in if let id { self?.op("delete", ["ids": [JSON(id)]]) } }
        default:
            hit(c) { [weak self] id in
                self?.selected = id.map { [$0] } ?? []
                self?.requestScene(force: true)
            }
        }
    }

    func doubleTapAt(_ p: CGPoint) {
        guard editable else { return }
        let c = toCanvas(p)
        hit(c) { [weak self] id in
            guard let self, let id else { return }
            Task {
                guard let t = await Dialog.prompt(self, title: tr("common.edit")) else { return }
                self.op("text", ["id": JSON(id), "text": JSON(t)])
            }
        }
    }

    func hit(_ c: CGPoint, _ done: @escaping (String?) -> Void) {
        Task {
            let r = try? await AppCore.shared.call("whiteboard.hit", ["data": data, "x": JSON(Double(c.x)), "y": JSON(Double(c.y)), "tolerance": JSON(Double(8 / viewport.zoom))])
            done(r?["id"].string)
        }
    }

    /// 画新元素（拖出外框 / 画笔路径），松手提交。
    func create(from a: CGPoint, to b: CGPoint, points: [CGPoint]) {
        let ca = toCanvas(a), cb = toCanvas(b)
        var args: JSON = ["type": JSON(currentTool)]
        if currentTool == "freedraw" {
            args["points"] = .array(points.map { p in let q = toCanvas(p); return [JSON(Double(q.x)), JSON(Double(q.y))] })
        } else if currentTool == "arrow" || currentTool == "line" {
            args["points"] = [[JSON(Double(ca.x)), JSON(Double(ca.y))], [JSON(Double(cb.x)), JSON(Double(cb.y))]]
        } else {
            args["x"] = JSON(Double(min(ca.x, cb.x))); args["y"] = JSON(Double(min(ca.y, cb.y)))
            args["w"] = JSON(Double(abs(cb.x - ca.x))); args["h"] = JSON(Double(abs(cb.y - ca.y)))
        }
        op("add", args)
    }

    func moveSelected(by d: CGPoint) {
        guard !selected.isEmpty else { return }
        op("move", ["ids": JSON(selected), "dx": JSON(Double(d.x / viewport.zoom)), "dy": JSON(Double(d.y / viewport.zoom))])
    }

    var hasSelection: Bool { !selected.isEmpty }
    var selectionIDs: [String] { selected }

    private func style(_ s: JSON) {
        guard !selected.isEmpty else { return }
        // style 的参数就是元素字段（strokeColor 等）加 ids
        var args = s
        args["ids"] = JSON(selected)
        op("style", args)
    }

    private func deleteSelected() {
        guard !selected.isEmpty else { return }
        op("delete", ["ids": JSON(selected)])
        selected = []
    }

    func op(_ name: String, _ args: JSON) {
        ops([(name, args)], select: nil)
    }

    /// 依次调 whiteboard.edit（op：add / move / style / text / delete / duplicate 等）；新建元素后选中它并回到选择工具。
    private func ops(_ list: [(String, JSON)], select: String?) {
        guard editable else { return }
        Task {
            do {
                var created: String?
                for (name, args) in list {
                    let r = try await AppCore.shared.call("whiteboard.edit", ["data": data, "op": JSON(name), "args": args])
                    data = r["data"]
                    if name == "add" { created = r["changed"].stringArray.first }
                }
                if let id = select ?? created { selected = [id]; setTool("select") }
                dirty = true
                requestScene(force: true)
            } catch { Toast.error(error) }
        }
    }

    /// 元素 id：21 位，字符集同 Excalidraw。
    static func newElementID() -> String {
        let chars = Array("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-")
        return String((0..<21).map { _ in chars[Int.random(in: 0..<chars.count)] })
    }

    private func close() {
        if dirty { onSave(data) }
        dismiss(animated: true)
    }
}

/// 白板画布：照 Scene 画当前视口；手势：单指（选择工具时拖动画布或移动选中元素，其他工具画新元素），双指缩放与平移。
final class WhiteboardCanvas: UIView {
    weak var owner: WhiteboardViewController?
    var scene: Scene? { didSet { setNeedsDisplay() } }
    private var dragStart: CGPoint?
    private var dragLast: CGPoint?
    private var points: [CGPoint] = []
    private var movingSelection = false
    private var dragOffset = CGPoint.zero

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = C.bg
        isMultipleTouchEnabled = true
        let pan = UIPanGestureRecognizer(target: self, action: #selector(pan(_:)))
        pan.maximumNumberOfTouches = 1
        addGestureRecognizer(pan)
        let two = UIPanGestureRecognizer(target: self, action: #selector(twoPan(_:)))
        two.minimumNumberOfTouches = 2
        addGestureRecognizer(two)
        addGestureRecognizer(UIPinchGestureRecognizer(target: self, action: #selector(pinch(_:))))
        let dbl = UITapGestureRecognizer(target: self, action: #selector(dtap(_:)))
        dbl.numberOfTapsRequired = 2
        addGestureRecognizer(dbl)
        let tap = UITapGestureRecognizer(target: self, action: #selector(tap(_:)))
        tap.require(toFail: dbl)
        addGestureRecognizer(tap)
        ResourceCounter.inc("view.whiteboard")
    }

    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.dec("view.whiteboard") }

    override func draw(_ rect: CGRect) {
        guard let ctx = UIGraphicsGetCurrentContext() else { return }
        if let s = scene {
            ctx.saveGState()
            if movingSelection { ctx.translateBy(x: 0, y: 0) }
            var offsets: [String: CGPoint] = [:]
            if movingSelection, let o = owner { for id in o.selectionIDs { offsets[id] = dragOffset } }
            s.draw(in: ctx, images: nil, placeholder: C.bgHover.cgColor, visible: bounds, offsets: offsets)
            ctx.restoreGState()
        }
        // 拖动时的临时外框（原生绘制即时跟手，松手再提交）
        if let a = dragStart, let b = dragLast, !movingSelection, let tool = owner?.currentTool, tool != "select" {
            ctx.setStrokeColor(C.accent.cgColor)
            ctx.setLineWidth(1.5)
            ctx.setLineDash(phase: 0, lengths: [4, 3])
            switch tool {
            case "freedraw":
                ctx.setLineDash(phase: 0, lengths: [])
                if let f = points.first { ctx.move(to: f); for p in points.dropFirst() { ctx.addLine(to: p) }; ctx.strokePath() }
            case "arrow", "line":
                ctx.move(to: a); ctx.addLine(to: b); ctx.strokePath()
            case "ellipse":
                ctx.strokeEllipse(in: CGRect(x: min(a.x, b.x), y: min(a.y, b.y), width: abs(b.x - a.x), height: abs(b.y - a.y)))
            default:
                ctx.stroke(CGRect(x: min(a.x, b.x), y: min(a.y, b.y), width: abs(b.x - a.x), height: abs(b.y - a.y)))
            }
        }
    }

    @objc private func pan(_ g: UIPanGestureRecognizer) {
        guard let o = owner else { return }
        let p = g.location(in: self)
        switch g.state {
        case .began:
            dragStart = p
            dragLast = p
            points = [p]
            movingSelection = o.currentTool == "select" && o.hasSelection
            dragOffset = .zero
        case .changed:
            let t = g.translation(in: self)
            if o.currentTool == "select" {
                if movingSelection { dragOffset = t; setNeedsDisplay() } else { o.pan(by: CGPoint(x: p.x - (dragLast?.x ?? p.x), y: p.y - (dragLast?.y ?? p.y))) }
            } else {
                points.append(p)
                setNeedsDisplay()
            }
            dragLast = p
        case .ended:
            if o.currentTool == "select" {
                if movingSelection { o.moveSelected(by: g.translation(in: self)) }
            } else if let a = dragStart, let b = dragLast, hypot(b.x - a.x, b.y - a.y) > 4 {
                o.create(from: a, to: b, points: points)
            }
            fallthrough
        default:
            dragStart = nil
            dragLast = nil
            points = []
            movingSelection = false
            dragOffset = .zero
            setNeedsDisplay()
        }
    }

    @objc private func twoPan(_ g: UIPanGestureRecognizer) {
        let t = g.translation(in: self)
        owner?.pan(by: t)
        g.setTranslation(.zero, in: self)
    }

    @objc private func pinch(_ g: UIPinchGestureRecognizer) {
        owner?.zoom(by: g.scale, at: g.location(in: self))
        g.scale = 1
    }

    @objc private func tap(_ g: UITapGestureRecognizer) { owner?.tapAt(g.location(in: self)) }
    @objc private func dtap(_ g: UITapGestureRecognizer) { owner?.doubleTapAt(g.location(in: self)) }
}
