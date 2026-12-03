import LemonNoteShared
import UIKit

/// 一个文字叶子（段落、标题、列表项里的段落、折叠标题、代码块、表格单元格里的段落……）的原生文本视图（§14.5、§19.3）。
/// 打字、选择、输入法、拼写检查、系统查词由 UITextView 负责；回车、行首退格、Tab、粘贴、撤销交给编辑器走 edit.apply。
final class LeafTextView: UITextView {
    var blockID = ""
    var leaf = 0
    var style = LeafStyle(nodeType: "paragraph")
    weak var editor: EditorController?
    var placeholder = "" { didSet { placeholderLabel.text = placeholder } }
    private let placeholderLabel = UILabel()
    /// 允许下一次插入 \n（Shift+回车软换行）
    var allowNewline = false
    /// 协作者光标（§9.5）：画成 2 点竖线 + 名字标签
    private var cursorLayers: [CALayer] = []

    init() {
        super.init(frame: .zero, textContainer: nil)
        isScrollEnabled = false
        backgroundColor = .clear
        textContainerInset = UIEdgeInsets(top: 3, left: 0, bottom: 3, right: 0)
        textContainer.lineFragmentPadding = 0
        adjustsFontForContentSizeCategory = true
        dataDetectorTypes = []
        smartInsertDeleteType = .no
        autocorrectionType = UserDefaults.standard.bool(forKey: "ln.noSpellcheck") ? .no : .default
        spellCheckingType = UserDefaults.standard.bool(forKey: "ln.noSpellcheck") ? .no : .default
        placeholderLabel.textColor = C.text3
        placeholderLabel.isUserInteractionEnabled = false
        placeholderLabel.isHidden = true
        addSubview(placeholderLabel)
        ResourceCounter.inc("view.leaf")
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit { ResourceCounter.dec("view.leaf") }

    override func layoutSubviews() {
        super.layoutSubviews()
        placeholderLabel.frame = CGRect(x: textContainerInset.left, y: textContainerInset.top, width: bounds.width, height: style.font.lineHeight + 4)
    }

    func refreshPlaceholder() {
        placeholderLabel.font = style.font
        placeholderLabel.isHidden = !(text.isEmpty && (isFirstResponder || style.nodeType == "heading" || style.level > 0) && !placeholder.isEmpty)
    }

    override func becomeFirstResponder() -> Bool {
        let ok = super.becomeFirstResponder()
        refreshPlaceholder()
        return ok
    }

    override func resignFirstResponder() -> Bool {
        let ok = super.resignFirstResponder()
        refreshPlaceholder()
        return ok
    }

    // MARK: 编辑命令

    override func deleteBackward() {
        // 行首退格（与上一块合并、列表项先变段落、空块删除……）由核心决定（§11）
        if selectedRange.location == 0 && selectedRange.length == 0, markedTextRange == nil, let editor {
            editor.command("backspace_start", from: self)
            return
        }
        super.deleteBackward()
    }

    override func paste(_ sender: Any?) {
        if let editor, editor.paste(into: self) { return }
        super.paste(sender)
    }

    override func copy(_ sender: Any?) {
        super.copy(sender)
    }

    override var undoManager: UndoManager? { editor?.undoBridge ?? super.undoManager }

    override var inputAccessoryView: UIView? {
        get { editor?.toolbar }
        set {}
    }

    override var keyCommands: [UIKeyCommand]? {
        var k: [UIKeyCommand] = [
            UIKeyCommand(input: "\t", modifierFlags: [], action: #selector(kTab)),
            UIKeyCommand(input: "\t", modifierFlags: .shift, action: #selector(kShiftTab)),
            UIKeyCommand(input: "\r", modifierFlags: .shift, action: #selector(kSoftBreak)),
            UIKeyCommand(input: UIKeyCommand.inputUpArrow, modifierFlags: [], action: #selector(kUp)),
            UIKeyCommand(input: UIKeyCommand.inputDownArrow, modifierFlags: [], action: #selector(kDown)),
            UIKeyCommand(title: tr("editor.bold"), action: #selector(kBold), input: "b", modifierFlags: .command),
            UIKeyCommand(title: tr("editor.italic"), action: #selector(kItalic), input: "i", modifierFlags: .command),
            UIKeyCommand(title: tr("editor.underline"), action: #selector(kUnderline), input: "u", modifierFlags: .command),
            UIKeyCommand(title: tr("editor.strike"), action: #selector(kStrike), input: "x", modifierFlags: [.command, .shift]),
            UIKeyCommand(title: tr("editor.inlineCode"), action: #selector(kCode), input: "e", modifierFlags: .command),
            UIKeyCommand(title: tr("editor.link"), action: #selector(kLink), input: "k", modifierFlags: .command),
            UIKeyCommand(title: tr("editor.duplicateBlock"), action: #selector(kDuplicate), input: "d", modifierFlags: .command),
        ]
        for k2 in k where k2.input == UIKeyCommand.inputUpArrow || k2.input == UIKeyCommand.inputDownArrow || k2.input == "\t" { k2.wantsPriorityOverSystemBehavior = true }
        if editor?.suggestionsOpen == true {
            k.append(UIKeyCommand(input: "\r", modifierFlags: [], action: #selector(kPick)))
            k.append(UIKeyCommand(input: UIKeyCommand.inputEscape, modifierFlags: [], action: #selector(kEsc)))
            k.last?.wantsPriorityOverSystemBehavior = true
        }
        return k
    }

    @objc private func kTab() { editor?.command("indent", from: self) }
    @objc private func kShiftTab() { editor?.command("outdent", from: self) }
    @objc private func kSoftBreak() {
        if style.isCode { insertText("\n"); return }
        allowNewline = true
        insertText("\n")
        allowNewline = false
    }
    @objc private func kBold() { editor?.toggleMark("bold", from: self) }
    @objc private func kItalic() { editor?.toggleMark("italic", from: self) }
    @objc private func kUnderline() { editor?.toggleMark("underline", from: self) }
    @objc private func kStrike() { editor?.toggleMark("strike", from: self) }
    @objc private func kCode() { editor?.toggleMark("code", from: self) }
    @objc private func kLink() { editor?.promptLink(from: self) }
    @objc private func kDuplicate() { editor?.command("duplicate", from: self) }
    @objc private func kPick() { editor?.pickSuggestion() }
    @objc private func kEsc() { editor?.closeSuggestions() }

    /// 光标在首行 / 末行时上下方向键移到相邻文字块的对应水平位置（§14.5）。
    @objc private func kUp() {
        if editor?.suggestionsOpen == true { editor?.moveSuggestion(-1); return }
        if let r = selectedTextRange, caretRect(for: r.start).minY <= textContainerInset.top + 2 {
            editor?.moveFocus(from: self, up: true, x: caretRect(for: r.start).minX)
        } else if let r = selectedTextRange, let p = position(from: r.start, in: .up, offset: 1) {
            selectedTextRange = textRange(from: p, to: p)
        }
    }

    @objc private func kDown() {
        if editor?.suggestionsOpen == true { editor?.moveSuggestion(1); return }
        if let r = selectedTextRange, caretRect(for: r.end).maxY >= bounds.height - textContainerInset.bottom - style.font.lineHeight * 0.5 {
            editor?.moveFocus(from: self, up: false, x: caretRect(for: r.end).minX)
        } else if let r = selectedTextRange, let p = position(from: r.end, in: .down, offset: 1) {
            selectedTextRange = textRange(from: p, to: p)
        }
    }

    // MARK: 选区（UTF-16 偏移）

    var anchorHead: (Int, Int) {
        let r = selectedRange
        return (r.location, r.location + r.length)
    }

    func select(_ anchor: Int, _ head: Int) {
        let len = (text as NSString).length
        let a = max(0, min(len, anchor)), h = max(0, min(len, head))
        selectedRange = NSRange(location: min(a, h), length: abs(h - a))
    }

    /// 在水平位置 x 处放光标（上下方向键跨块移动）。
    func placeCaret(atX x: CGFloat, top: Bool) {
        let y = top ? textContainerInset.top + 2 : bounds.height - textContainerInset.bottom - 2
        if let p = closestPosition(to: CGPoint(x: x, y: y)) { selectedTextRange = textRange(from: p, to: p) }
    }

    // MARK: 协作者光标

    func showCursors(_ cursors: [(name: String, color: UIColor, anchor: Int, head: Int)]) {
        cursorLayers.forEach { $0.removeFromSuperlayer() }
        cursorLayers.removeAll()
        let len = (text as NSString).length
        for c in cursors {
            let headOff = max(0, min(len, c.head))
            guard let p = position(from: beginningOfDocument, offset: headOff) else { continue }
            let r = caretRect(for: p)
            if c.anchor != c.head, let a = position(from: beginningOfDocument, offset: max(0, min(len, c.anchor))),
               let range = textRange(from: compare(a, to: p) == .orderedAscending ? a : p, to: compare(a, to: p) == .orderedAscending ? p : a) {
                for sr in selectionRects(for: range) where sr.rect.width > 0 {
                    let l = CALayer()
                    l.frame = sr.rect
                    l.backgroundColor = c.color.withAlphaComponent(0.18).cgColor
                    layer.insertSublayer(l, at: 0)
                    cursorLayers.append(l)
                }
            }
            let bar = CALayer()
            bar.frame = CGRect(x: r.minX - 1, y: r.minY, width: 2, height: r.height)
            bar.backgroundColor = c.color.cgColor
            layer.addSublayer(bar)
            cursorLayers.append(bar)
            let tag = CATextLayer()
            tag.string = c.name
            tag.fontSize = 10
            tag.contentsScale = UIScreen.main.scale
            tag.foregroundColor = UIColor.white.cgColor
            tag.backgroundColor = c.color.cgColor
            tag.cornerRadius = 3
            tag.alignmentMode = .center
            let w = (c.name as NSString).size(withAttributes: [.font: UIFont.systemFont(ofSize: 10)]).width + 8
            tag.frame = CGRect(x: r.minX - 1, y: r.minY - 14, width: w, height: 14)
            layer.addSublayer(tag)
            cursorLayers.append(tag)
        }
    }
}

/// 把系统撤销（摇一摇、三指手势、Cmd+Z）接到页面撤销栈（§14.5：撤销栈由界面按页面维护）。
final class EditorUndoBridge: UndoManager {
    weak var editor: EditorController?
    override var canUndo: Bool { editor?.canUndo ?? false }
    override var canRedo: Bool { editor?.canRedo ?? false }
    override func undo() { editor?.undo() }
    override func redo() { editor?.redo() }
    override func registerUndo(withTarget target: Any, selector: Selector, object anObject: Any?) {}
    override func removeAllActions() {}
    override func removeAllActions(withTarget target: Any) {}
}

/// 键盘上方编辑工具条（§19.3）：斜杠菜单、转换为、格式、缩进 / 取消缩进、@、[[、图片、块菜单、撤销重做、收起键盘。
final class KeyboardToolbar: UIInputView {
    weak var editor: EditorController?
    private let scroll = UIScrollView()
    private let stack = UIStackView()
    private var formatRow: UIStackView?
    private var buttons: [String: UIButton] = [:]

    init() {
        super.init(frame: CGRect(x: 0, y: 0, width: 320, height: 46), inputViewStyle: .keyboard)
        allowsSelfSizing = true
        scroll.showsHorizontalScrollIndicator = false
        addSubview(scroll)
        scroll.translatesAutoresizingMaskIntoConstraints = false
        stack.axis = .horizontal
        stack.spacing = 2
        stack.alignment = .center
        scroll.addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        let hide = button("chevron-down", tr("ios.keyboard.hide")) { [weak self] in self?.editor?.endEditing() }
        addSubview(hide)
        hide.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            heightAnchor.constraint(equalToConstant: 46),
            scroll.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 4),
            scroll.trailingAnchor.constraint(equalTo: hide.leadingAnchor, constant: -2),
            scroll.topAnchor.constraint(equalTo: topAnchor),
            scroll.bottomAnchor.constraint(equalTo: bottomAnchor),
            hide.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -6),
            hide.centerYAnchor.constraint(equalTo: centerYAnchor),
            stack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
            stack.centerYAnchor.constraint(equalTo: scroll.frameLayoutGuide.centerYAnchor),
            stack.heightAnchor.constraint(equalToConstant: 40),
        ])
        showMain()
    }

    required init?(coder: NSCoder) { fatalError() }

    private func button(_ icon: String, _ label: String, _ action: @escaping () -> Void) -> UIButton {
        let b = UIButton(type: .system)
        b.setImage(Icon.image(icon, size: 20), for: .normal)
        b.tintColor = C.text
        b.accessibilityLabel = label
        b.toolTip = label
        b.addAction(UIAction { _ in action() }, for: .touchUpInside)
        b.translatesAutoresizingMaskIntoConstraints = false
        b.widthAnchor.constraint(equalToConstant: 42).isActive = true
        b.heightAnchor.constraint(equalToConstant: 40).isActive = true
        buttons[icon] = b
        return b
    }

    private func textButton(_ title: String, _ label: String, _ action: @escaping () -> Void) -> UIButton {
        let b = UIButton(type: .system)
        b.setTitle(title, for: .normal)
        b.titleLabel?.font = .systemFont(ofSize: 16, weight: .semibold)
        b.tintColor = C.text
        b.accessibilityLabel = label
        b.addAction(UIAction { _ in action() }, for: .touchUpInside)
        b.widthAnchor.constraint(equalToConstant: 42).isActive = true
        return b
    }

    func showMain() {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let e = { [weak self] in self?.editor }
        let items: [UIView] = [
            button("plus", tr("ios.toolbar.insert")) { e()?.openSlashFromToolbar() },
            button("refresh", tr("editor.turnInto")) { e()?.showTurnInto() },
            textButton("Aa", tr("ios.toolbar.format")) { [weak self] in self?.showFormat() },
            button("arrow-right", tr("ios.toolbar.indent")) { e()?.commandOnFocus("indent") },
            button("arrow-left", tr("ios.toolbar.outdent")) { e()?.commandOnFocus("outdent") },
            button("at", tr("editor.mention")) { e()?.insertTrigger("@") },
            textButton("[[", tr("editor.linkToPage")) { e()?.insertTrigger("[[") },
            button("image", tr("editor.image")) { e()?.pickMedia() },
            button("comment", tr("comments.add")) { e()?.commentOnSelection() },
            button("more", tr("ios.toolbar.block_menu")) { e()?.showBlockMenuForFocus() },
            button("undo", tr("ios.undo")) { e()?.undo() },
            button("redo", tr("ios.redo")) { e()?.redo() },
        ]
        for v in items { stack.addArrangedSubview(v) }
        refreshState()
    }

    func showFormat() {
        stack.arrangedSubviews.forEach { $0.removeFromSuperview() }
        let e = { [weak self] in self?.editor }
        let items: [UIView] = [
            button("chevron-left", tr("common.back")) { [weak self] in self?.showMain() },
            button("bold", tr("editor.bold")) { e()?.toggleMarkOnFocus("bold") },
            button("italic", tr("editor.italic")) { e()?.toggleMarkOnFocus("italic") },
            button("underline", tr("editor.underline")) { e()?.toggleMarkOnFocus("underline") },
            button("strike", tr("editor.strike")) { e()?.toggleMarkOnFocus("strike") },
            button("inline-code", tr("editor.inlineCode")) { e()?.toggleMarkOnFocus("code") },
            button("math", tr("editor.inlineMath")) { e()?.commandOnFocus("toggle_mark", ["mark": "mathInline"]) },
            button("link", tr("editor.link")) { e()?.promptLinkOnFocus() },
            button("palette", tr("editor.color")) { e()?.showColorMenu() },
            button("close", tr("ios.format.clear")) { e()?.commandOnFocus("clear_format") },
        ]
        for v in items { stack.addArrangedSubview(v) }
        refreshState()
    }

    func refreshState() {
        buttons["undo"]?.isEnabled = editor?.canUndo ?? false
        buttons["redo"]?.isEnabled = editor?.canRedo ?? false
        let marks = editor?.marksAtSelection() ?? []
        for (k, m) in [("bold", "bold"), ("italic", "italic"), ("underline", "underline"), ("strike", "strike"), ("inline-code", "code"), ("link", "link")] {
            buttons[k]?.tintColor = marks.contains(m) ? C.accent : C.text
        }
    }
}
