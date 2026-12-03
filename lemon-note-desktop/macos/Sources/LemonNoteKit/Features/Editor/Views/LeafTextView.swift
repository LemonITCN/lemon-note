import AppKit

/// 文本块的宿主（编辑器）：文本视图把结构性按键、跨块移动、触发字符交给它。
@MainActor protocol LeafHost: AnyObject {
    func leafChanged(_ v: LeafTextView)
    func leafCommand(_ v: LeafTextView, _ cmd: String, args: JSON) -> Bool
    func leafMove(_ v: LeafTextView, direction: LeafTextView.Move, extend: Bool, x: CGFloat) -> Bool
    func leafTrigger(_ v: LeafTextView, _ trigger: String, at: Int)
    func leafSelectionChanged(_ v: LeafTextView)
    func leafFocus(_ v: LeafTextView)
    func leafDragBegan(_ v: LeafTextView, event: NSEvent) -> Bool
    func leafPaste(_ v: LeafTextView) -> Bool
    func leafAtomClicked(_ v: LeafTextView, _ node: JSON)
    func leafLinkClicked(_ v: LeafTextView, _ href: String) -> Bool
    func leafTagClicked(_ v: LeafTextView, _ tag: String)
    func leafKeyDown(_ v: LeafTextView, _ e: NSEvent) -> Bool
    func leafDropFiles(_ v: LeafTextView, _ urls: [URL]) -> Bool
}

/// 一个文本块（段落、标题、代码、列表项里的段落、表格单元格里的段落……）对应一个原生文本视图（§14.5）。
/// TextKit 1：测高稳定、输入法与拼写检查都由系统处理；格式的真源是 .lnMarks 属性。
final class LeafTextView: NSTextView, NSTextViewDelegate, NSTextStorageDelegate {
    enum Move { case up, down, left, right }

    weak var host: LeafHost?
    /// 在所属顶层块里的文本块序号（§11 leaf）
    var leafIndex = 0
    var path: [Int] = []
    var blockID = ""
    var leafType = "paragraph"
    var style: LeafStyle
    var placeholder = ""
    var showPlaceholderAlways = false
    var isCode: Bool { leafType == "codeBlock" }
    /// 代码块的语言（着色用）
    var codeLanguage = ""
    private var highlightSeq = 0
    private var highlightTask: Task<Void, Never>?
    var strike = false
    /// 协作者光标：[(颜色, 名字, 区间)]
    var remoteCursors: [(NSColor, String, NSRange)] = [] { didSet { needsDisplay = true } }
    /// 查找高亮
    var findRanges: [NSRange] = [] { didSet { needsDisplay = true } }
    var findCurrent: NSRange? { didSet { needsDisplay = true } }
    private var restyling = false

    init(style: LeafStyle) {
        self.style = style
        let storage = NSTextStorage()
        let lm = NSLayoutManager()
        storage.addLayoutManager(lm)
        let tc = NSTextContainer(size: NSSize(width: 600, height: CGFloat.greatestFiniteMagnitude))
        tc.widthTracksTextView = true
        tc.lineFragmentPadding = 2
        lm.addTextContainer(tc)
        super.init(frame: NSRect(x: 0, y: 0, width: 600, height: 24), textContainer: tc)
        storage.delegate = self
        delegate = self
        isRichText = true
        importsGraphics = false
        allowsUndo = false
        drawsBackground = false
        isVerticallyResizable = false
        isHorizontallyResizable = false
        textContainerInset = NSSize(width: 0, height: Theme.blockPadding)
        isAutomaticQuoteSubstitutionEnabled = false
        isAutomaticDashSubstitutionEnabled = false
        isAutomaticTextReplacementEnabled = false
        isAutomaticSpellingCorrectionEnabled = false
        isContinuousSpellCheckingEnabled = ClientSettings.shared.spellcheck
        usesFindBar = false
        usesFontPanel = false
        smartInsertDeleteEnabled = false
        insertionPointColor = Palette.color("text")
        linkTextAttributes = [:]
        focusRingType = .none
        selectedTextAttributes = [.backgroundColor: Palette.color("accent").withAlphaComponent(0.22)]
        registerForDraggedTypes([.fileURL])
        ResourceCounter.shared.inc("text_view")
        // 主题 / 强调色变了：代码重新着色、行内公式按新主题重画
        Theme.changed.on(self) { [weak self] in
            guard let self else { return }
            if self.isCode { self.highlight(delay: 0) }
            self.renderInlineMath()
            self.needsDisplay = true
        }
    }
    required init?(coder: NSCoder) { fatalError() }
    override init(frame frameRect: NSRect, textContainer container: NSTextContainer?) {
        style = LeafStyle(font: .systemFont(ofSize: 16), color: .labelColor, lineHeight: 24)
        super.init(frame: frameRect, textContainer: container)
    }
    deinit { ResourceCounter.shared.dec("text_view") }

    /// 释放文字系统：自建的 NSTextStorage 与 NSLayoutManager 互相引用（实测关掉页面后整套留在内存里，§14.8），
    /// 视图不再使用时把布局管理器从存储上拿下来，打破循环。不能在 deinit 里做（会对正在释放的视图建弱引用而崩溃），
    /// 由持有它的 BlockView 在丢弃叶子时（重建、释放、自身释放）调用。
    func disposeTextSystem() {
        guard let ts = textStorage, let lm = layoutManager else { return }
        ts.delegate = nil
        ts.removeLayoutManager(lm)
    }

    // MARK: 内容

    /// 设置内容（不触发变化通知）。
    func setInline(_ inl: [JSON], code: String? = nil) {
        guard let ts = textStorage else { return }
        restyling = true
        let s: NSMutableAttributedString
        if isCode {
            s = NSMutableAttributedString(string: code ?? Inline.flatText(inl), attributes: style.baseAttributes)
        } else {
            s = InlineRenderer.attributed(inl, style: style)
            if strike { s.addAttributes([.strikethroughStyle: NSUnderlineStyle.single.rawValue, .foregroundColor: Palette.color("text-3")], range: NSRange(location: 0, length: s.length)) }
        }
        ts.setAttributedString(s)
        restyling = false
        typingAttributes = style.baseAttributes
        needsDisplay = true
        if isCode { highlight(delay: 0) }
        renderInlineMath()
        for case let cell as InlineAtomCell in atomCells() { cell.hostView = self }
    }

    /// 当前内容 → 行内 JSON。
    var inlineContent: [JSON] { InlineRenderer.inline(from: textStorage ?? NSTextStorage(), codeBlock: isCode) }
    var plainText: String { string }
    var length: Int { (string as NSString).length }

    func atomCells() -> [NSTextAttachmentCell] {
        var out: [NSTextAttachmentCell] = []
        textStorage?.enumerateAttribute(.attachment, in: NSRange(location: 0, length: length)) { v, _, _ in
            if let a = v as? NSTextAttachment, let c = a.attachmentCell as? NSTextAttachmentCell { out.append(c) }
        }
        return out
    }

    /// 给定宽度下的高度（布局后测量）。
    func height(forWidth w: CGFloat) -> CGFloat {
        guard let lm = layoutManager, let tc = textContainer else { return style.lineHeight + Theme.blockPadding * 2 }
        if abs(frame.width - w) > 0.5 { setFrameSize(NSSize(width: w, height: frame.height)) }
        tc.containerSize = NSSize(width: w, height: .greatestFiniteMagnitude)
        lm.ensureLayout(for: tc)
        var h = lm.usedRect(for: tc).height
        if length == 0 || string.hasSuffix("\n") { h = max(h, style.lineHeight) + (string.hasSuffix("\n") ? style.lineHeight * 0 : 0) }
        h = max(h, style.lineHeight)
        return ceil(h + textContainerInset.height * 2)
    }

    // MARK: 行内公式（核心 render.math，display: false；缓存键含主题与强调色）

    func renderInlineMath() {
        let cells = atomCells().compactMap { $0 as? InlineAtomCell }.filter { $0.kind == "math" && !$0.node["attrs"]["latex"].str.isEmpty }
        guard !cells.isEmpty else { return }
        let size = style.font.pointSize
        Task { [weak self] in
            var changed = false
            for c in cells {
                let (sc, _) = await SceneCache.shared.render("render.math", ["latex": c.node["attrs"]["latex"], "display": false, "size": JSON(Double(size)),
                                                                            "color": JSON(Palette.hex("text", dark: Theme.isDark))])
                if let sc { c.scene = sc; changed = true }
            }
            guard changed, let self, let lm = self.layoutManager else { return }
            lm.invalidateLayout(forCharacterRange: NSRange(location: 0, length: self.length), actualCharacterRange: nil)
            self.needsDisplay = true
            var v: NSView? = self.superview
            while let x = v, !(x is BlockView) { v = x.superview }
            (v as? BlockView)?.atomResized()
        }
    }

    // MARK: 代码着色（核心 code.tokens：[[开始, 长度, 类别]]，UTF-16 偏移，§12.6）

    func highlight(delay ms: Int) {
        highlightSeq += 1
        let my = highlightSeq
        highlightTask?.cancel()
        highlightTask = Task { [weak self] in
            if ms > 0 { try? await Task.sleep(nanoseconds: UInt64(ms) * 1_000_000) }
            guard let self, !Task.isCancelled, my == self.highlightSeq, let ts = self.textStorage else { return }
            let text = ts.string
            guard text.utf16.count < 200_000 else { return }
            guard let r = try? await Core.shared.call("code.tokens", ["lang": JSON(self.codeLanguage), "text": JSON(text)]),
                  my == self.highlightSeq, let ts2 = self.textStorage, ts2.string == text, !self.hasMarkedText() else { return }
            self.restyling = true
            ts2.beginEditing()
            ts2.addAttribute(.foregroundColor, value: self.style.color, range: NSRange(location: 0, length: ts2.length))
            for t in r["tokens"].arrayValue {
                let a = t[0].intValue, l = t[1].intValue
                guard a >= 0, l > 0, a + l <= ts2.length else { continue }
                ts2.addAttribute(.foregroundColor, value: Palette.syntax(t[2].str), range: NSRange(location: a, length: l))
            }
            ts2.endEditing()
            self.restyling = false
        }
    }

    // MARK: 变化

    func textStorage(_ textStorage: NSTextStorage, didProcessEditing editedMask: NSTextStorageEditActions, range editedRange: NSRange, changeInLength delta: Int) {
        guard editedMask.contains(.editedCharacters), !restyling else { return }
        // 打字后重新计算这一段的显示属性（标签识别、标记样式）
        if !isCode {
            restyling = true
            let r = (textStorage.string as NSString).paragraphRange(for: NSRange(location: min(editedRange.location, textStorage.length), length: 0))
            InlineRenderer.restyle(textStorage, range: NSIntersectionRange(NSUnionRange(r, editedRange), NSRange(location: 0, length: textStorage.length)), style: style)
            restyling = false
        }
    }

    func textDidChange(_ notification: Notification) {
        needsDisplay = true
        if isCode { highlight(delay: 250) }
        host?.leafChanged(self)
    }

    func textViewDidChangeSelection(_ notification: Notification) {
        host?.leafSelectionChanged(self)
    }

    /// 输入时的属性：去掉行内节点、标签、附件；链接与评论在末尾不延续（§10.1）。
    func textView(_ textView: NSTextView, shouldChangeTypingAttributes oldTypingAttributes: [String: Any] = [:], toAttributes newTypingAttributes: [NSAttributedString.Key: Any] = [:]) -> [NSAttributedString.Key: Any] {
        var a = newTypingAttributes
        a[.lnNode] = nil
        a[.attachment] = nil
        a[.lnTag] = nil
        if isCode { return style.baseAttributes }
        let sel = selectedRange()
        if let marks = (a[.lnMarks] as? JSONBox)?.value.arrayValue {
            // 光标在链接 / 评论末尾时不延续
            let after = sel.location < length ? (textStorage?.attribute(.lnMarks, at: sel.location, effectiveRange: nil) as? JSONBox)?.value.arrayValue ?? [] : []
            let keep = marks.filter { m in
                let t = m["type"].str
                if t == "link" || t == "comment" { return after.contains { $0 == m } }
                return true
            }
            var base = style.baseAttributes
            if !keep.isEmpty { base[.lnMarks] = JSONBox(.array(keep)) }
            InlineRenderer.apply(keep, to: &base, style: style)
            return base
        }
        if a[.foregroundColor] != nil && a[.lnMarks] == nil { return style.baseAttributes }
        return a
    }

    func textView(_ textView: NSTextView, shouldChangeTextIn affectedCharRange: NSRange, replacementString: String?) -> Bool {
        guard let r = replacementString, isEditable else { return true }
        // 触发字符：「/」斜杠菜单、「@」提及、「[[」链接选择器
        if !isCode && !hasMarkedText() {
            if r == "/" {
                let loc = affectedCharRange.location
                DispatchQueue.main.async { [weak self] in guard let self else { return }; self.host?.leafTrigger(self, "/", at: loc) }
            } else if r == "@" {
                let loc = affectedCharRange.location
                DispatchQueue.main.async { [weak self] in guard let self else { return }; self.host?.leafTrigger(self, "@", at: loc) }
            } else if r == "[", affectedCharRange.location > 0, (string as NSString).substring(with: NSRange(location: affectedCharRange.location - 1, length: 1)) == "[" {
                let loc = affectedCharRange.location - 1
                DispatchQueue.main.async { [weak self] in guard let self else { return }; self.host?.leafTrigger(self, "[[", at: loc) }
            } else if Self.inputTriggers.contains(r) && affectedCharRange.length == 0 {
                // 快捷输入触发字符（§11.5 edit.config input_triggers）：走 input 命令；只在可能命中规则时才问核心，其余本地直接输入
                let before = (string as NSString).substring(to: affectedCharRange.location) + r
                if Self.mightBeInputRule(before, leafType: leafType) {
                    _ = host?.leafCommand(self, "input", args: ["text": JSON(r)])
                    return false
                }
            }
        }
        if isCode, r == "\t" { return true }
        if ClientSettings.shared.autoPair, !isCode, affectedCharRange.length > 0, let pair = Self.pairs[r] {
            // 选中文字后输入括号 / 引号：包起来
            let sel = (string as NSString).substring(with: affectedCharRange)
            insertText(r + sel + pair, replacementRange: affectedCharRange)
            setSelectedRange(NSRange(location: affectedCharRange.location + 1, length: affectedCharRange.length))
            return false
        }
        return true
    }

    static var inputTriggers: Set<String> = [" ", "*", "_", "~", "`", "$", "-", "\u{00A0}"]

    static let pairs: [String: String] = ["(": ")", "[": "]", "{": "}", "\"": "\"", "“": "”", "‘": "’", "「": "」", "《": "》", "（": "）", "`": "`", "*": "*", "~": "~", "$": "$"]

    static func mightBeInputRule(_ before: String, leafType: String) -> Bool {
        guard leafType == "paragraph" || leafType == "heading" else { return false }
        let prefixes = ["# ", "## ", "### ", "- ", "* ", "+ ", "[] ", "[ ] ", "[x] ", "> ", "\" ", ">> ", "```", "---", "$$"]
        if prefixes.contains(before) { return true }
        if before.hasSuffix(". "), Int(before.dropLast(2)) != nil, before.count <= 6 { return true }
        if before.hasPrefix("```"), before.hasSuffix(" "), !before.contains("\n") { return true }
        for d in ["**", "__", "~~", "~", "`", "*", "_", "$"] where before.hasSuffix(d) && before.dropLast(d.count).contains(d) { return true }
        if before.hasSuffix(" "), let w = before.dropLast().split(separator: " ").last, w.hasPrefix("http") { return true }
        if ["___", "***"].contains(before.trimmingCharacters(in: .whitespaces)) { return true }
        return false
    }

    // MARK: 结构性按键（全部交给编辑语义 edit.apply）

    override func keyDown(with event: NSEvent) {
        if let h = host, h.leafKeyDown(self, event) { return }
        super.keyDown(with: event)
    }

    override func insertNewline(_ sender: Any?) {
        if hasMarkedText() { super.insertNewline(sender); return }
        if NSEvent.modifierFlags.contains(.shift) || isCode {
            // Shift+回车软换行；代码块里回车是换行（保持缩进）
            if isCode { insertText("\n" + currentIndent(), replacementRange: selectedRange()) } else { insertText("\n", replacementRange: selectedRange()) }
            return
        }
        if host?.leafCommand(self, "split", args: [:]) == true { return }
        super.insertNewline(sender)
    }

    override func insertLineBreak(_ sender: Any?) { insertText("\n", replacementRange: selectedRange()) }

    private func currentIndent() -> String {
        let ns = string as NSString
        let line = ns.lineRange(for: NSRange(location: selectedRange().location, length: 0))
        let s = ns.substring(with: line)
        return String(s.prefix { $0 == " " || $0 == "\t" })
    }

    override func deleteBackward(_ sender: Any?) {
        let sel = selectedRange()
        if sel.length == 0 && sel.location == 0 && !hasMarkedText() {
            if host?.leafCommand(self, "backspace", args: [:]) == true { return }
            return
        }
        super.deleteBackward(sender)
    }

    override func deleteForward(_ sender: Any?) {
        let sel = selectedRange()
        if sel.length == 0 && sel.location == length && !hasMarkedText() {
            _ = host?.leafCommand(self, "delete", args: [:])
            return
        }
        super.deleteForward(sender)
    }

    override func insertTab(_ sender: Any?) {
        if isCode { insertText("  ", replacementRange: selectedRange()); return }
        if ClientSettings.shared.tabIndent, host?.leafCommand(self, "indent", args: [:]) == true { return }
    }

    override func insertBacktab(_ sender: Any?) {
        if isCode { return }
        _ = host?.leafCommand(self, "outdent", args: [:])
    }

    override func cancelOperation(_ sender: Any?) {
        // Esc：选中当前块（同 Notion）
        _ = host?.leafCommand(self, "select_block", args: [:])
    }

    // MARK: 跨块光标移动（§14.5）

    private func caretRect() -> NSRect {
        guard let lm = layoutManager, let tc = textContainer else { return .zero }
        let loc = min(selectedRange().location, length)
        if length == 0 { return NSRect(x: textContainerOrigin.x, y: textContainerOrigin.y, width: 1, height: style.lineHeight) }
        let gi = lm.glyphIndexForCharacter(at: max(0, min(loc, length - 1)))
        var r = lm.boundingRect(forGlyphRange: NSRange(location: gi, length: 1), in: tc)
        if loc >= length { r.origin.x = r.maxX }
        r.origin.x += textContainerOrigin.x
        r.origin.y += textContainerOrigin.y
        return r
    }

    private var isOnFirstLine: Bool {
        guard let lm = layoutManager, length > 0 else { return true }
        let loc = min(selectedRange().location, length)
        var r = NSRange()
        lm.lineFragmentRect(forGlyphAt: lm.glyphIndexForCharacter(at: max(0, min(loc, length - 1))), effectiveRange: &r)
        return r.location == 0 || loc == 0
    }

    private var isOnLastLine: Bool {
        guard let lm = layoutManager, length > 0 else { return true }
        let loc = selectedRange().location + selectedRange().length
        if loc >= length { return !string.hasSuffix("\n") || true }
        var r = NSRange()
        lm.lineFragmentRect(forGlyphAt: lm.glyphIndexForCharacter(at: loc), effectiveRange: &r)
        return NSMaxRange(r) >= lm.numberOfGlyphs
    }

    override func moveUp(_ sender: Any?) {
        if isOnFirstLine, host?.leafMove(self, direction: .up, extend: false, x: caretRect().minX) == true { return }
        super.moveUp(sender)
    }
    override func moveDown(_ sender: Any?) {
        if isOnLastLine, host?.leafMove(self, direction: .down, extend: false, x: caretRect().minX) == true { return }
        super.moveDown(sender)
    }
    override func moveLeft(_ sender: Any?) {
        if selectedRange().location == 0 && selectedRange().length == 0, host?.leafMove(self, direction: .left, extend: false, x: 0) == true { return }
        super.moveLeft(sender)
    }
    override func moveRight(_ sender: Any?) {
        if selectedRange().location >= length && selectedRange().length == 0, host?.leafMove(self, direction: .right, extend: false, x: 0) == true { return }
        super.moveRight(sender)
    }
    override func moveUpAndModifySelection(_ sender: Any?) {
        if isOnFirstLine, host?.leafMove(self, direction: .up, extend: true, x: 0) == true { return }
        super.moveUpAndModifySelection(sender)
    }
    override func moveDownAndModifySelection(_ sender: Any?) {
        if isOnLastLine, host?.leafMove(self, direction: .down, extend: true, x: 0) == true { return }
        super.moveDownAndModifySelection(sender)
    }

    /// 从上 / 下一块移进来：放到对应的水平位置。
    func placeCaret(atX x: CGFloat, fromTop: Bool) {
        guard let lm = layoutManager, let tc = textContainer else { return }
        window?.makeFirstResponder(self)
        if length == 0 { setSelectedRange(NSRange(location: 0, length: 0)); return }
        let y: CGFloat = fromTop ? 1 : lm.usedRect(for: tc).maxY - 1
        let p = NSPoint(x: max(0, x - textContainerOrigin.x), y: y)
        var frac: CGFloat = 0
        let gi = lm.glyphIndex(for: p, in: tc, fractionOfDistanceThroughGlyph: &frac)
        var ci = lm.characterIndexForGlyph(at: gi)
        if frac > 0.5 { ci += 1 }
        setSelectedRange(NSRange(location: min(ci, length), length: 0))
    }

    func placeCaret(at offset: Int, length l: Int = 0) {
        window?.makeFirstResponder(self)
        let o = max(0, min(offset, length))
        setSelectedRange(NSRange(location: o, length: max(0, min(l, length - o))))
        scrollRangeToVisible(selectedRange())
    }

    // MARK: 鼠标：拖出本块转为块选择（§14.5）

    override func mouseDown(with event: NSEvent) {
        host?.leafFocus(self)
        let p = convert(event.locationInWindow, from: nil)
        // 点到标签胶囊、未解析链接、链接（按住 Cmd）
        if event.clickCount == 1, let i = charIndex(at: p) {
            if let tag = textStorage?.attribute(.lnTag, at: i, effectiveRange: nil) as? String, !isEditable || event.modifierFlags.contains(.command) || true {
                if event.modifierFlags.contains(.command) || !isEditable { host?.leafTagClicked(self, tag); return }
            }
            if let u = textStorage?.attribute(.lnUnresolved, at: i, effectiveRange: nil) as? String, event.modifierFlags.contains(.command) || !isEditable {
                _ = host?.leafLinkClicked(self, u); return
            }
            if let link = textStorage?.attribute(.link, at: i, effectiveRange: nil), event.modifierFlags.contains(.command) || !isEditable {
                if host?.leafLinkClicked(self, "\(link)") == true { return }
            }
        }
        if event.clickCount > 1 || event.modifierFlags.contains(.shift) { super.mouseDown(with: event); return }
        if host?.leafDragBegan(self, event: event) == true { return }
        super.mouseDown(with: event)
    }

    // MARK: 页面预览：按住 Cmd 悬停在页面链接 / 提及上（§14.6，同 Obsidian 页面预览）

    override func mouseMoved(with event: NSEvent) {
        super.mouseMoved(with: event)
        guard event.modifierFlags.contains(.command) else { PagePreview.cancel(); return }
        let p = convert(event.locationInWindow, from: nil)
        guard let i = charIndex(at: p), let id = pageID(at: i) else { PagePreview.cancel(); return }
        var r = NSRect(origin: p, size: NSSize(width: 1, height: 1))
        if let lm = layoutManager, let tc = textContainer {
            let g = lm.glyphRange(forCharacterRange: NSRange(location: i, length: 1), actualCharacterRange: nil)
            r = lm.boundingRect(forGlyphRange: g, in: tc).offsetBy(dx: textContainerOrigin.x, dy: textContainerOrigin.y)
        }
        PagePreview.hover(id, rect: r, in: self)
    }

    private var previewArea: NSTrackingArea?
    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let a = previewArea { removeTrackingArea(a) }
        let a = NSTrackingArea(rect: .zero, options: [.mouseMoved, .mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect], owner: self)
        addTrackingArea(a)
        previewArea = a
    }

    override func mouseExited(with event: NSEvent) {
        super.mouseExited(with: event)
        PagePreview.cancel()
    }

    override func flagsChanged(with event: NSEvent) {
        super.flagsChanged(with: event)
        if !event.modifierFlags.contains(.command) { PagePreview.cancel() }
    }

    /// 这个字符位置上的页面引用（lemon://page 链接或页面提及）
    private func pageID(at i: Int) -> String? {
        if let link = textStorage?.attribute(.link, at: i, effectiveRange: nil) {
            let s = "\(link)"
            if s.hasPrefix("lemon://page/") { return String(s.dropFirst("lemon://page/".count)).components(separatedBy: "#")[0] }
        }
        if let a = textStorage?.attribute(.attachment, at: i, effectiveRange: nil) as? NSTextAttachment, let cell = a.attachmentCell as? InlineAtomCell,
           cell.node["attrs"]["kind"].str == "page", !cell.node["attrs"]["id"].str.isEmpty {
            return cell.node["attrs"]["id"].str
        }
        return nil
    }

    func charIndex(at p: NSPoint) -> Int? {
        guard let lm = layoutManager, let tc = textContainer, length > 0 else { return nil }
        let q = NSPoint(x: p.x - textContainerOrigin.x, y: p.y - textContainerOrigin.y)
        var frac: CGFloat = 0
        let gi = lm.glyphIndex(for: q, in: tc, fractionOfDistanceThroughGlyph: &frac)
        let r = lm.boundingRect(forGlyphRange: NSRange(location: gi, length: 1), in: tc)
        guard r.insetBy(dx: -1, dy: -1).contains(q) else { return nil }
        return lm.characterIndexForGlyph(at: gi)
    }

    /// 拖动选择用：点在本视图坐标里的插入位置。
    func insertionIndex(at p: NSPoint) -> Int {
        guard let lm = layoutManager, let tc = textContainer, length > 0 else { return 0 }
        let q = NSPoint(x: p.x - textContainerOrigin.x, y: max(0, p.y - textContainerOrigin.y))
        if q.y > lm.usedRect(for: tc).maxY { return length }
        var frac: CGFloat = 0
        let gi = lm.glyphIndex(for: q, in: tc, fractionOfDistanceThroughGlyph: &frac)
        var ci = lm.characterIndexForGlyph(at: gi)
        if frac > 0.5 { ci += 1 }
        return min(ci, length)
    }

    func atomClicked(_ node: JSON) { host?.leafAtomClicked(self, node) }

    override func clicked(onLink link: Any, at charIndex: Int) {
        if host?.leafLinkClicked(self, "\(link)") == true { return }
        super.clicked(onLink: link, at: charIndex)
    }

    // MARK: 粘贴、拖放、复制

    override func paste(_ sender: Any?) {
        if host?.leafPaste(self) == true { return }
        pasteAsPlainText(sender)
    }

    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        if let urls = sender.draggingPasteboard.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty {
            if host?.leafDropFiles(self, urls) == true { return true }
        }
        return super.performDragOperation(sender)
    }

    override func writeSelection(to pboard: NSPasteboard, type: NSPasteboard.PasteboardType) -> Bool {
        if type == .string {
            pboard.setString((string as NSString).substring(with: selectedRange()).replacingOccurrences(of: "\u{FFFC}", with: ""), forType: .string)
            return true
        }
        return super.writeSelection(to: pboard, type: type)
    }

    // MARK: 格式命令（菜单「格式」、浮动格式栏）

    @objc func lnBold(_ s: Any?) { _ = host?.leafCommand(self, "toggle_mark", args: ["mark": "bold"]) }
    @objc func lnItalic(_ s: Any?) { _ = host?.leafCommand(self, "toggle_mark", args: ["mark": "italic"]) }
    @objc func lnUnderline(_ s: Any?) { _ = host?.leafCommand(self, "toggle_mark", args: ["mark": "underline"]) }
    @objc func lnStrike(_ s: Any?) { _ = host?.leafCommand(self, "toggle_mark", args: ["mark": "strike"]) }
    @objc func lnCode(_ s: Any?) { _ = host?.leafCommand(self, "toggle_mark", args: ["mark": "code"]) }
    @objc func lnMath(_ s: Any?) { _ = host?.leafCommand(self, "inline_math", args: [:]) }
    @objc func lnLink(_ s: Any?) { _ = host?.leafCommand(self, "edit_link", args: [:]) }
    @objc func lnClear(_ s: Any?) { _ = host?.leafCommand(self, "clear_format", args: [:]) }
    @objc func lnTurnInto(_ s: Any?) {
        guard let k = (s as? NSMenuItem)?.representedObject as? String else { return }
        _ = host?.leafCommand(self, "turn_into_key", args: ["key": JSON(k)])
    }
    @objc func lnIndent(_ s: Any?) { _ = host?.leafCommand(self, "indent", args: [:]) }
    @objc func lnOutdent(_ s: Any?) { _ = host?.leafCommand(self, "outdent", args: [:]) }

    override func validateMenuItem(_ item: NSMenuItem) -> Bool {
        let fmt: [Selector] = [#selector(lnBold(_:)), #selector(lnItalic(_:)), #selector(lnUnderline(_:)), #selector(lnStrike(_:)), #selector(lnCode(_:)), #selector(lnMath(_:)), #selector(lnLink(_:)), #selector(lnClear(_:))]
        if let a = item.action, fmt.contains(a) { return isEditable && !isCode }
        if item.action == #selector(lnTurnInto(_:)) || item.action == #selector(lnIndent(_:)) || item.action == #selector(lnOutdent(_:)) { return isEditable }
        return super.validateMenuItem(item)
    }

    // MARK: 绘制：占位文字、协作者光标、查找高亮

    override func drawBackground(in rect: NSRect) {
        super.drawBackground(in: rect)
        guard let lm = layoutManager, let tc = textContainer else { return }
        for r in findRanges where NSMaxRange(r) <= length {
            let g = lm.glyphRange(forCharacterRange: r, actualCharacterRange: nil)
            lm.enumerateEnclosingRects(forGlyphRange: g, withinSelectedGlyphRange: NSRange(location: NSNotFound, length: 0), in: tc) { rr, _ in
                let x = rr.offsetBy(dx: self.textContainerOrigin.x, dy: self.textContainerOrigin.y)
                ((r == self.findCurrent) ? Palette.color("c-orange").withAlphaComponent(0.45) : Palette.color("cb-yellow")).setFill()
                NSBezierPath(roundedRect: x, xRadius: 2, yRadius: 2).fill()
            }
        }
        for (c, _, r) in remoteCursors where r.length > 0 && NSMaxRange(r) <= length {
            let g = lm.glyphRange(forCharacterRange: r, actualCharacterRange: nil)
            lm.enumerateEnclosingRects(forGlyphRange: g, withinSelectedGlyphRange: NSRange(location: NSNotFound, length: 0), in: tc) { rr, _ in
                c.withAlphaComponent(0.2).setFill()
                rr.offsetBy(dx: self.textContainerOrigin.x, dy: self.textContainerOrigin.y).fill()
            }
        }
    }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)
        if length == 0 && !placeholder.isEmpty && (showPlaceholderAlways || window?.firstResponder === self) && !hasMarkedText() {
            let a: [NSAttributedString.Key: Any] = [.font: style.font, .foregroundColor: Palette.color("text-3")]
            (placeholder as NSString).draw(at: NSPoint(x: textContainerOrigin.x + 2, y: textContainerOrigin.y + style.baselineOffset + (style.lineHeight - style.font.ascender + style.font.descender - style.baselineOffset * 2) / 2), withAttributes: a)
        }
        // 协作者光标：2px 竖线 + 名字标签
        guard let lm = layoutManager, let tc = textContainer else { return }
        for (c, name, r) in remoteCursors {
            let loc = min(NSMaxRange(r), length)
            var rect: NSRect
            if length == 0 { rect = NSRect(x: 2, y: 0, width: 0, height: style.lineHeight) } else {
                let gi = lm.glyphIndexForCharacter(at: max(0, min(loc, length - 1)))
                rect = lm.boundingRect(forGlyphRange: NSRange(location: gi, length: 1), in: tc)
                if loc >= length { rect.origin.x = rect.maxX }
            }
            rect = rect.offsetBy(dx: textContainerOrigin.x, dy: textContainerOrigin.y)
            c.setFill()
            NSRect(x: rect.minX - 1, y: rect.minY, width: 2, height: rect.height).fill()
            let a: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 10.5, weight: .medium), .foregroundColor: NSColor.white]
            let s = (name as NSString).size(withAttributes: a)
            let lr = NSRect(x: rect.minX - 1, y: rect.minY - s.height - 1, width: s.width + 8, height: s.height + 2)
            NSBezierPath(roundedRect: lr, xRadius: 3, yRadius: 3).fill()
            (name as NSString).draw(at: NSPoint(x: lr.minX + 4, y: lr.minY + 1), withAttributes: a)
        }
    }

    override func becomeFirstResponder() -> Bool {
        let ok = super.becomeFirstResponder()
        if ok { needsDisplay = true; host?.leafFocus(self) }
        return ok
    }

    override func resignFirstResponder() -> Bool {
        let ok = super.resignFirstResponder()
        if ok { needsDisplay = true }
        return ok
    }

    // 右键菜单：系统菜单（查词、翻译、拼写）+ 编辑器自己的项
    override func menu(for event: NSEvent) -> NSMenu? {
        let m = super.menu(for: event) ?? NSMenu()
        if let h = host as? PageEditorView, isEditable {
            m.insertItem(.separator(), at: 0)
            for it in h.contextItems(for: self).reversed() { m.insertItem(it, at: 0) }
        }
        return m
    }
}

