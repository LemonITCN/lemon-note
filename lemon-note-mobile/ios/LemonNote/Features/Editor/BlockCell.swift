import LemonNoteShared
import UIKit

/// 一个顶层块的单元格（虚拟化列表里的一行，§14.5）。块展开成若干行（RenderLine）：文字叶子是 LeafTextView，
/// 原子节点是原生视图；列表标记、待办框、折叠箭头、引用竖线、标注框底色、缩进由这里画。
/// 结构不变时就地更新文字（不重建文本视图，保住光标与输入法）。
final class BlockCell: UITableViewCell {
    private(set) var blockID = ""
    private(set) var leafViews: [Int: LeafTextView] = [:]
    private let stack = UIStackView()
    private let handle = UIButton(type: .system)
    private let calloutBG = UIView()
    private let calloutIcon = PageIconView()
    private var signature = ""
    private var stackLeading: NSLayoutConstraint!
    private var stackTop: NSLayoutConstraint!
    private var stackBottom: NSLayoutConstraint!
    weak var editor: EditorController?
    /// 每行的原子视图（重内容块，离屏时释放）
    private var atomViews: [AtomView] = []

    override init(style: UITableViewCell.CellStyle, reuseIdentifier: String?) {
        super.init(style: style, reuseIdentifier: reuseIdentifier)
        selectionStyle = .none
        backgroundColor = .clear
        contentView.backgroundColor = .clear
        calloutBG.layer.cornerRadius = 6
        calloutBG.isHidden = true
        contentView.addSubview(calloutBG)
        calloutIcon.size = 20
        calloutIcon.isHidden = true
        stack.axis = .vertical
        stack.spacing = 2
        stack.alignment = .fill
        contentView.addSubview(stack)
        contentView.addSubview(calloutIcon)
        handle.setImage(Icon.image("grip", size: 16), for: .normal)
        handle.tintColor = C.text3
        handle.alpha = 0.55
        handle.accessibilityLabel = tr("ios.toolbar.block_menu")
        handle.showsMenuAsPrimaryAction = true
        handle.menu = UIMenu(children: [UIDeferredMenuElement.uncached { [weak self] done in
            guard let self, let e = self.editor else { done([]); return }
            done(Menus.build(e.blockMenu(self.blockID)).children)
        }])
        contentView.addSubview(handle)
        for v in [stack, handle, calloutBG, calloutIcon] { v.translatesAutoresizingMaskIntoConstraints = false }
        stackLeading = stack.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 28)
        stackTop = stack.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 2)
        stackBottom = stack.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -2)
        NSLayoutConstraint.activate([
            stackLeading, stackTop, stackBottom,
            stack.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -16),
            handle.leadingAnchor.constraint(equalTo: contentView.leadingAnchor),
            handle.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 2),
            handle.widthAnchor.constraint(equalToConstant: 26),
            handle.heightAnchor.constraint(equalToConstant: 30),
            calloutBG.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 24),
            calloutBG.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -12),
            calloutBG.topAnchor.constraint(equalTo: contentView.topAnchor, constant: 2),
            calloutBG.bottomAnchor.constraint(equalTo: contentView.bottomAnchor, constant: -2),
            calloutIcon.leadingAnchor.constraint(equalTo: calloutBG.leadingAnchor, constant: 12),
            calloutIcon.topAnchor.constraint(equalTo: calloutBG.topAnchor, constant: 12),
            calloutIcon.widthAnchor.constraint(equalToConstant: 20),
            calloutIcon.heightAnchor.constraint(equalToConstant: 20),
        ])
        ResourceCounter.inc("view.block")
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit { ResourceCounter.dec("view.block") }

    override func prepareForReuse() {
        super.prepareForReuse()
        // 离屏：重内容视图释放绘制指令与位图（§14.8）
        for a in atomViews { a.releaseResources() }
    }

    /// 在页面左侧的拖动把手区域（拖动排序只从这里开始，避免和文字选择抢手势）。
    func isInHandle(_ p: CGPoint) -> Bool { p.x < stackLeading.constant - 2 }

    func configure(_ block: BlockDoc, editor: EditorController, editable: Bool) {
        self.editor = editor
        let changedBlock = blockID != block.id
        blockID = block.id
        handle.isHidden = !editable
        let data = block.data
        let type = data["type"].str
        let lines: [RenderLine]
        if type == "table" {
            lines = [RenderLine(kind: .atom(node: data), path: [], nodeType: "table", attrs: data["attrs"], indent: 0, marker: .none, quoteDepth: 0,
                                calloutColor: nil, toggleHeadingLevel: 0, column: nil, blockColor: nil)]
        } else if type == "syncedBlock", !data["attrs"]["sourceId"].str.isEmpty {
            lines = [RenderLine(kind: .atom(node: data), path: [], nodeType: "syncedRef", attrs: data["attrs"], indent: 0, marker: .none, quoteDepth: 0,
                                calloutColor: nil, toggleHeadingLevel: 0, column: nil, blockColor: nil)]
        } else {
            lines = DocModel.renderLines(data)
        }
        let isCallout = type == "callout"
        calloutBG.isHidden = !isCallout
        calloutIcon.isHidden = !isCallout
        if isCallout {
            calloutBG.backgroundColor = Theme.shared.blockColor(data["attrs"]["color"].string ?? "gray_background") ?? C.bgSoft
            calloutIcon.set(data["attrs"]["icon"].string ?? "icon:info")
        } else if let c = data["attrs"]["color"].string, c.hasSuffix("_background") {
            calloutBG.isHidden = false
            calloutBG.backgroundColor = Theme.shared.blockColor(c)
        }
        stackLeading.constant = isCallout ? 28 + 40 : 28
        stackTop.constant = isCallout ? 12 : (type == "heading" ? (data["attrs"]["level"].intValue == 1 ? 14 : 8) : 2)
        stackBottom.constant = isCallout ? -12 : -2
        let leaves = DocModel.leaves(data)
        let sig = lines.map { l -> String in
            switch l.kind {
            case .text(let i): return "t\(i)\(l.nodeType)\(l.indent)\(markerSig(l.marker))\(l.quoteDepth)\(l.column ?? -1)"
            case .atom(let n):
                if n["type"].str == "table" { return "table" + n["content"].arrayValue.map { "\($0["content"].arrayValue.count)" }.joined(separator: ",") + "l\(leaves.count)" }
                return "a\(n["type"].str)\(l.indent)\(l.path)"
            }
        }.joined(separator: "|") + (changedBlock ? "" : "")
        if sig != signature || changedBlock {
            rebuild(lines: lines, block: block, leaves: leaves, editable: editable)
            signature = sig
        } else {
            update(lines: lines, block: block, leaves: leaves)
        }
        accessibilityElements = nil
    }

    private func markerSig(_ m: RenderLine.Marker) -> String {
        switch m {
        case .none: return "n"
        case .bullet(let l): return "b\(l)"
        case .number(let n): return "o\(n)"
        case .check(let c, _): return "c\(c)"
        case .toggle(let o, _): return "g\(o)"
        }
    }

    private func style(for l: RenderLine, block: BlockDoc) -> LeafStyle {
        let flags = editor?.pageFlags ?? .null
        var s = LeafStyle(nodeType: l.nodeType)
        s.level = l.nodeType == "heading" ? (l.attrs["level"].int ?? 1) : l.toggleHeadingLevel
        s.small = flags["small_text"].boolValue
        s.family = flags["font"].string ?? Theme.shared.contentFont
        if s.family.isEmpty || s.family == "default" { s.family = Theme.shared.contentFont }
        s.blockColor = l.blockColor
        s.align = l.attrs["textAlign"].string
        if case .check(let c, _) = l.marker, c { s.checkedDone = true }
        return s
    }

    private func rebuild(lines: [RenderLine], block: BlockDoc, leaves: [TextLeaf], editable: Bool) {
        let focused = leafViews.values.first { $0.isFirstResponder }
        let focusLeaf = focused?.leaf
        let focusSel = focused?.anchorHead
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        for a in atomViews { a.releaseResources() }
        atomViews.removeAll()
        leafViews.removeAll()
        var lastColumn: Int? = nil
        for l in lines {
            if let c = l.column, c != lastColumn, c > 0 {
                let sep = UIView()
                sep.backgroundColor = C.border
                sep.heightAnchor.constraint(equalToConstant: 1).isActive = true
                stack.addArrangedSubview(sep)
            }
            lastColumn = l.column
            let row = UIStackView()
            row.axis = .horizontal
            row.alignment = .top
            row.spacing = 4
            // 缩进与引用竖线
            let indentW = CGFloat(max(0, l.indent - (l.marker == .none ? 0 : 1))) * 24
            if indentW > 0 || l.quoteDepth > 0 {
                let gutter = QuoteGutter(depth: l.quoteDepth)
                gutter.widthAnchor.constraint(equalToConstant: indentW + CGFloat(l.quoteDepth) * 14).isActive = true
                row.addArrangedSubview(gutter)
            }
            if let m = markerView(l, block: block, editable: editable) { row.addArrangedSubview(m) }
            switch l.kind {
            case .text(let i):
                let tv = LeafTextView()
                tv.editor = editor
                tv.delegate = editor
                tv.blockID = block.id
                tv.leaf = i
                tv.isEditable = editable
                tv.style = style(for: l, block: block)
                tv.placeholder = placeholder(for: l)
                if l.nodeType == "codeBlock" {
                    let code = CodeBlockView(textView: tv, language: l.attrs["language"].str, editor: editor, blockID: block.id, path: l.path, editable: editable)
                    row.addArrangedSubview(code)
                } else {
                    row.addArrangedSubview(tv)
                }
                leafViews[i] = tv
                if i < leaves.count { editor?.render(tv, leaf: leaves[i]) }
            case .atom(let n):
                let a = AtomView.make(for: n, nodeType: l.nodeType, block: block, path: l.path, editor: editor, editable: editable)
                atomViews.append(a)
                if let t = a as? TableAtom {
                    t.build(leaves: leaves, register: { [weak self] i, tv in self?.leafViews[i] = tv }, style: { [weak self] lf in
                        guard let self else { return LeafStyle(nodeType: "paragraph") }
                        return self.style(for: RenderLine(kind: .text(leaf: lf.index), path: lf.path, nodeType: lf.type, attrs: lf.attrs, indent: 0, marker: .none,
                                                          quoteDepth: 0, calloutColor: nil, toggleHeadingLevel: 0, column: nil, blockColor: nil), block: block)
                    })
                }
                row.addArrangedSubview(a)
            }
            stack.addArrangedSubview(row)
        }
        if let fl = focusLeaf, let tv = leafViews[fl] {
            editor?.keepFocus(tv, selection: focusSel)
        }
    }

    private func update(lines: [RenderLine], block: BlockDoc, leaves: [TextLeaf]) {
        if block.data["type"].str == "table" {
            for lf in leaves { if let tv = leafViews[lf.index] { tv.blockID = block.id; editor?.render(tv, leaf: lf) } }
            return
        }
        for l in lines {
            guard case .text(let i) = l.kind, let tv = leafViews[i], i < leaves.count else { continue }
            tv.blockID = block.id
            tv.style = style(for: l, block: block)
            editor?.render(tv, leaf: leaves[i])
        }
        var ai = 0
        for l in lines {
            if case .atom(let n) = l.kind, ai < atomViews.count {
                atomViews[ai].update(node: n, block: block)
                ai += 1
            }
        }
    }

    private func placeholder(for l: RenderLine) -> String {
        if l.nodeType == "heading" { return tr("editor.h\(l.attrs["level"].int ?? 1)") }
        if l.toggleHeadingLevel > 0 || l.nodeType == "toggleTitle" { return tr("editor.toggle") }
        if l.nodeType == "codeBlock" { return "" }
        if case .check = l.marker { return tr("editor.todo") }
        if case .bullet = l.marker { return tr("ios.placeholder.list") }
        if case .number = l.marker { return tr("ios.placeholder.list") }
        return tr("page.placeholder")
    }

    private func markerView(_ l: RenderLine, block: BlockDoc, editable: Bool) -> UIView? {
        let size: CGFloat = 24
        let font = style(for: l, block: block).font
        let lineH = font.lineHeight * 1.32 + 6
        func box(_ v: UIView) -> UIView {
            let w = UIView()
            w.addSubview(v)
            v.translatesAutoresizingMaskIntoConstraints = false
            NSLayoutConstraint.activate([
                w.widthAnchor.constraint(equalToConstant: size),
                w.heightAnchor.constraint(equalToConstant: lineH),
                v.centerXAnchor.constraint(equalTo: w.centerXAnchor),
                v.centerYAnchor.constraint(equalTo: w.topAnchor, constant: lineH / 2),
            ])
            return w
        }
        switch l.marker {
        case .none: return nil
        case .bullet(let level):
            let dot = UILabel(["•", "◦", "▪"][level % 3], font: font, color: C.text)
            return box(dot)
        case .number(let n):
            let lab = UILabel("\(n).", font: font, color: C.text)
            lab.textAlignment = .right
            return box(lab)
        case .check(let checked, let itemPath):
            let b = UIButton(type: .custom)
            b.setImage(Icon.image(checked ? "checkbox" : "page-empty", size: 18), for: .normal)
            b.tintColor = checked ? C.accent : C.text2
            if checked { b.backgroundColor = C.accent; b.tintColor = .white; b.setImage(Icon.image("check", size: 14), for: .normal) }
            b.layer.cornerRadius = 4
            b.layer.borderWidth = checked ? 0 : 1.5
            ThemedLayers.border(b.layer, C.borderStrong)
            if !checked { b.setImage(nil, for: .normal) }
            b.widthAnchor.constraint(equalToConstant: 18).isActive = true
            b.heightAnchor.constraint(equalToConstant: 18).isActive = true
            b.accessibilityLabel = tr("editor.todo")
            b.accessibilityValue = checked ? tr("common.done") : nil
            b.isEnabled = editable
            let bid = block.id
            b.addAction(UIAction { [weak self] _ in self?.editor?.toggleTodo(blockID: bid, itemPath: itemPath) }, for: .touchUpInside)
            return box(b)
        case .toggle(let open, let tpath):
            let b = UIButton(type: .system)
            b.setImage(Icon.image(open ? "chevron-down" : "chevron-right", size: 16), for: .normal)
            b.tintColor = C.text2
            b.accessibilityLabel = open ? tr("ios.collapse") : tr("ios.expand")
            let bid = block.id
            b.addAction(UIAction { [weak self] _ in self?.editor?.toggleOpen(blockID: bid, path: tpath) }, for: .touchUpInside)
            return box(b)
        }
    }
}

/// 引用块左侧竖线（每层一条）。
final class QuoteGutter: UIView {
    private let depth: Int
    init(depth: Int) {
        self.depth = depth
        super.init(frame: .zero)
        backgroundColor = .clear
        isOpaque = false
    }
    required init?(coder: NSCoder) { fatalError() }
    override func draw(_ rect: CGRect) {
        guard depth > 0 else { return }
        C.text.setFill()
        for i in 0..<depth {
            UIBezierPath(rect: CGRect(x: bounds.width - CGFloat(depth - i) * 14 + 2, y: 0, width: 3, height: bounds.height)).fill()
        }
    }
}

/// 代码块：语言选择、复制、语法着色（code.tokens，§12.6）。文字仍在 LeafTextView 里编辑。
final class CodeBlockView: UIView {
    static let languages = ["plaintext", "bash", "c", "cpp", "csharp", "css", "dart", "diff", "dockerfile", "go", "html", "java", "javascript", "json", "kotlin",
                            "lua", "markdown", "objectivec", "php", "python", "ruby", "rust", "scss", "shell", "sql", "swift", "toml", "typescript", "xml", "yaml"]

    init(textView: LeafTextView, language: String, editor: EditorController?, blockID: String, path: [Int], editable: Bool) {
        super.init(frame: .zero)
        backgroundColor = C.codeBg
        layer.cornerRadius = 6
        let lang = UIButton(type: .system)
        lang.setTitle(language.isEmpty ? "plaintext" : language, for: .normal)
        lang.titleLabel?.font = Theme.shared.ui(12)
        lang.tintColor = C.text3
        lang.showsMenuAsPrimaryAction = true
        lang.isEnabled = editable
        lang.menu = UIMenu(children: CodeBlockView.languages.map { l in
            UIAction(title: l, state: l == language ? .on : .off) { [weak editor] _ in
                editor?.setAttrs(blockID: blockID, path: path, attrs: ["language": JSON(l)])
            }
        })
        let copy = UIButton(type: .system)
        copy.setImage(Icon.image("copy", size: 14), for: .normal)
        copy.tintColor = C.text3
        copy.accessibilityLabel = tr("common.copy")
        copy.addAction(UIAction { [weak textView] _ in
            UIPasteboard.general.string = textView?.text
            Toast.show(tr("common.copied"), .success)
        }, for: .touchUpInside)
        let head = hstack([lang, Spacer(), copy], spacing: 4)
        let s = vstack([head, textView], spacing: 0)
        addSubview(s)
        s.pin(to: self, insets: UIEdgeInsets(top: 2, left: 12, bottom: 8, right: 8))
    }

    required init?(coder: NSCoder) { fatalError() }
}
