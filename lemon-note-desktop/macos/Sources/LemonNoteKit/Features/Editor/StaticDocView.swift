import AppKit

/// 只读的块文档（智能体消息的 Markdown、页面悬停预览）：用同一套块视图原生绘制，不虚拟化（内容短）。
final class StaticDocView: FlippedView, BlockContext {
    let pageID: String
    var editable: Bool { false }
    var fontFamily = "default"
    var smallText = true
    private var views: [BlockView] = []
    private var lastWidth: CGFloat = 0
    private(set) var contentHeight: CGFloat = 0
    var onHeightChange: (() -> Void)?

    init(blocks: [JSON], pageID: String = "") {
        self.pageID = pageID
        super.init(frame: .zero)
        set(blocks)
    }
    required init?(coder: NSCoder) { fatalError() }

    func set(_ blocks: [JSON]) {
        views.forEach { $0.releaseAll(); $0.removeFromSuperview() }
        views = blocks.map { b in
            let v = BlockView(node: PM.ensureID(b), ctx: self)
            addSubview(v)
            return v
        }
        lastWidth = 0
        needsLayout = true
    }

    /// Markdown → 块（核心 md.parse；不可用时按段落）。
    func setMarkdown(_ text: String) async {
        if let r = try? await Core.shared.call("md.parse", ["text": JSON(text)]), r["blocks"].isArray {
            set(r["blocks"].arrayValue)
        } else {
            set(text.components(separatedBy: "\n\n").map { PM.paragraph(Inline.fromPlain($0)) })
        }
        onHeightChange?()
    }

    func height(forWidth w: CGFloat) -> CGFloat {
        var y: CGFloat = 0
        for (i, v) in views.enumerated() {
            v.isFirst = i == 0
            y += v.height(forWidth: w) + (i < views.count - 1 ? Theme.blockGap : 0)
        }
        return ceil(y)
    }

    override func layout() {
        super.layout()
        var y: CGFloat = 0
        for (i, v) in views.enumerated() {
            v.isFirst = i == 0
            let h = v.height(forWidth: bounds.width)
            v.frame = NSRect(x: 0, y: y, width: bounds.width, height: h)
            y += h + Theme.blockGap
        }
        contentHeight = y
    }

    func teardown() { views.forEach { $0.releaseAll() } }

    // MARK: BlockContext / LeafHost（只读：大多不做事）

    func blockChanged(_ b: BlockView, _ node: JSON, structural: Bool) {}
    func atomSelected(_ b: BlockView, path: [Int]) {}
    func openPage(_ id: String, newTab: Bool) { LemonNoteApp.delegate?.main?.workbench.openPage(id, newTab: newTab) }
    func requestRelayout(_ b: BlockView) { needsLayout = true; onHeightChange?() }
    func leafChanged(_ v: LeafTextView) {}
    func leafCommand(_ v: LeafTextView, _ cmd: String, args: JSON) -> Bool { true }
    func leafMove(_ v: LeafTextView, direction: LeafTextView.Move, extend: Bool, x: CGFloat) -> Bool { false }
    func leafTrigger(_ v: LeafTextView, _ trigger: String, at: Int) {}
    func leafSelectionChanged(_ v: LeafTextView) {}
    func leafFocus(_ v: LeafTextView) {}
    func leafDragBegan(_ v: LeafTextView, event: NSEvent) -> Bool { false }
    func leafPaste(_ v: LeafTextView) -> Bool { true }
    func leafAtomClicked(_ v: LeafTextView, _ node: JSON) {
        if node["attrs"]["kind"].str == "page", !node["attrs"]["id"].str.isEmpty { openPage(node["attrs"]["id"].str, newTab: false) }
    }
    func leafLinkClicked(_ v: LeafTextView, _ href: String) -> Bool {
        if href.hasPrefix("lemon://page/") { openPage(String(href.dropFirst("lemon://page/".count)).components(separatedBy: "#")[0], newTab: false); return true }
        if let u = URL(string: href) { NSWorkspace.shared.open(u); return true }
        return false
    }
    func leafTagClicked(_ v: LeafTextView, _ tag: String) {}
    func leafKeyDown(_ v: LeafTextView, _ e: NSEvent) -> Bool { false }
    func leafDropFiles(_ v: LeafTextView, _ urls: [URL]) -> Bool { false }
}
