import LemonNoteShared
import PhotosUI
import UIKit
import UniformTypeIdentifiers

/// 撤销栈里的一步：受影响的块编辑前后的内容（nil 表示不存在）与页面块顺序、选区（§14.5）。
struct PageEdit {
    var before: [String: JSON?]
    var after: [String: JSON?]
    var orderBefore: [String]
    var orderAfter: [String]
    var selBefore: JSON
    var selAfter: JSON
}

/// 编辑器：虚拟化块列表（UITableView）、块级同步（ops + base_seq，§9.7）、编辑命令（edit.apply，§11）、
/// 撤销栈、远端改动合并、协作者光标、斜杠 / 提及 / 链接选择器、粘贴与附件上传。
final class EditorController: NSObject, UITableViewDataSource, UITableViewDelegate, UITextViewDelegate,
    UITableViewDragDelegate, UITableViewDropDelegate {
    let pageID: String
    let spaceID: String
    weak var host: PageViewController?
    let tableView = UITableView(frame: .zero, style: .plain)
    private(set) var blocks: [BlockDoc]
    var pageFlags: JSON = .null { didSet { if pageFlags != oldValue { tableView.reloadData() } } }
    var editable: Bool { didSet { if editable != oldValue { tableView.reloadData() } } }
    var headerProvider: ((UITableView) -> UITableViewCell)?

    private var ledger: SyncLedger
    private var undoStack = UndoStack<PageEdit>(limit: 200, window: 0.5)
    lazy var undoBridge: EditorUndoBridge = { let u = EditorUndoBridge(); u.editor = self; return u }()
    lazy var toolbar: KeyboardToolbar = { let t = KeyboardToolbar(); t.editor = self; return t }()
    private let keeper = KeyboardKeeper()
    weak var focused: LeafTextView?
    private var heights: [String: CGFloat] = [:]
    private var flushTimer: Timer?
    private var inflight = false
    private var pendingAfterFlight = false
    private var deferredRender: [ObjectIdentifier: TextLeaf] = [:]
    private var lastInsert = ""
    private var relayoutScheduled = false
    private var mathImages: [String: UIImage] = [:]
    private var mathLoading = Set<String>()
    private var codeTokens: [String: [JSON]] = [:]
    private var conflictShownAt = Date.distantPast
    let saveState = Signal<String>()
    // 斜杠 / 提及 / 链接
    private let panel = SuggestionPanel()
    private var suggest: (kind: String, start: Int, trigger: String)?
    private var suggestItems: [SuggestionItem] = []
    private static var slashCache: [JSON]?
    // 协作者
    private var presence: [String: (name: String, color: UIColor, block: String, anchor: Int, head: Int, leaf: Int, at: Date)] = [:]
    let presenceChanged = Signal<[(String, String, UIColor)]>()
    private var presenceTimer: Timer?
    private var lastPresenceSent = Date.distantPast
    // 多块选择
    private(set) var selecting = false
    private var selectedIDs = Set<String>()
    let selectionChanged = Signal<Int>()

    var session: Session? { Session.current }

    init(pageID: String, spaceID: String, blocks: [BlockDoc], editable: Bool) {
        self.pageID = pageID
        self.spaceID = spaceID
        self.editable = editable
        ledger = SyncLedger(blocks)
        var bs = blocks.sorted { ($0.position, $0.id) < ($1.position, $1.id) }
        if bs.isEmpty {
            let id = newBlockID()
            bs = [BlockDoc(id: id, type: "paragraph", position: "", data: ["type": "paragraph", "attrs": ["id": JSON(id)]], seq: 0)]
        }
        self.blocks = bs
        super.init()
        ResourceCounter.inc("editor")
        tableView.dataSource = self
        tableView.delegate = self
        tableView.dragDelegate = self
        tableView.dropDelegate = self
        tableView.dragInteractionEnabled = editable
        tableView.separatorStyle = .none
        tableView.backgroundColor = .clear
        tableView.keyboardDismissMode = .interactive
        tableView.estimatedRowHeight = 40
        tableView.rowHeight = UITableView.automaticDimension
        tableView.register(BlockCell.self, forCellReuseIdentifier: "b")
        tableView.register(UITableViewCell.self, forCellReuseIdentifier: "tail")
        tableView.contentInset.bottom = 120
        panel.onPick = { [weak self] i in self?.pick(i) }
        session?.on("blocks", owner: self) { [weak self] d in
            guard let self, d["page_id"].str == self.pageID || d["pageId"].str == self.pageID else { return }
            self.applyRemote(d["ops"].arrayValue)
        }
        session?.on("presence", owner: self) { [weak self] d in self?.receivePresence(d) }
        presenceTimer = Timer.scheduledTimer(withTimeInterval: 10, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated { self?.expirePresence() }
        }
        PageSessionRegistry.register(self)
        Theme.shared.changed.observe(self) { [weak self] in
            // 外观（字体、密度、动态字体）变了：重画；正在输入时不打断
            guard let self, self.focused?.isFirstResponder != true else { return }
            self.tableView.reloadData()
        }
    }

    deinit {
        ResourceCounter.dec("editor")
    }

    /// 页面关闭：提交未提交的改动、离开在线状态、释放资源。
    func close() {
        flushTimer?.invalidate()
        presenceTimer?.invalidate()
        sendPresence(nil)
        Task { await flush() }
        session?.off(owner: self)
        ImageLoader.shared.release(owner: pageID)
        PageSessionRegistry.unregister(self)
    }

    func attach(to view: UIView) {
        view.addSubview(keeper)
        keeper.frame = CGRect(x: -10, y: -10, width: 1, height: 1)
        keeper.accessory = toolbar
        view.addSubview(panel)
        panel.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            panel.leadingAnchor.constraint(equalTo: view.safeAreaLayoutGuide.leadingAnchor, constant: 8),
            panel.trailingAnchor.constraint(lessThanOrEqualTo: view.safeAreaLayoutGuide.trailingAnchor, constant: -8),
            panel.widthAnchor.constraint(lessThanOrEqualToConstant: 380),
            panel.bottomAnchor.constraint(equalTo: view.keyboardLayoutGuide.topAnchor, constant: -6),
            panel.heightAnchor.constraint(lessThanOrEqualToConstant: 260),
        ])
        panel.isHidden = true
    }

    // MARK: 表格

    func numberOfSections(in tableView: UITableView) -> Int { 3 }

    func tableView(_ tableView: UITableView, numberOfRowsInSection section: Int) -> Int {
        switch section {
        case 0: return headerProvider == nil ? 0 : 1
        case 1: return blocks.count
        default: return 1
        }
    }

    func tableView(_ tableView: UITableView, cellForRowAt indexPath: IndexPath) -> UITableViewCell {
        if indexPath.section == 0, let h = headerProvider { return h(tableView) }
        if indexPath.section == 2 {
            let c = tableView.dequeueReusableCell(withIdentifier: "tail", for: indexPath)
            c.backgroundColor = .clear
            c.selectionStyle = .none
            c.contentView.heightAnchor.constraint(greaterThanOrEqualToConstant: 160).isActive = true
            c.accessibilityLabel = editable ? tr("page.emptyHint") : nil
            return c
        }
        let c = tableView.dequeueReusableCell(withIdentifier: "b", for: indexPath) as! BlockCell
        c.configure(blocks[indexPath.row], editor: self, editable: editable)
        c.contentView.backgroundColor = selecting && selectedIDs.contains(blocks[indexPath.row].id) ? C.accentSoft : .clear
        return c
    }

    func tableView(_ tableView: UITableView, estimatedHeightForRowAt indexPath: IndexPath) -> CGFloat {
        if indexPath.section == 1, indexPath.row < blocks.count { return heights[blocks[indexPath.row].id] ?? 36 }
        return indexPath.section == 0 ? 200 : 160
    }

    func tableView(_ tableView: UITableView, willDisplay cell: UITableViewCell, forRowAt indexPath: IndexPath) {
        if indexPath.section == 1, indexPath.row < blocks.count { heights[blocks[indexPath.row].id] = cell.bounds.height }
    }

    func tableView(_ tableView: UITableView, didSelectRowAt indexPath: IndexPath) {
        tableView.deselectRow(at: indexPath, animated: false)
        if indexPath.section == 2 { tapTail() }
        if indexPath.section == 1, selecting { toggleSelect(blocks[indexPath.row].id) }
    }

    func tableView(_ tableView: UITableView, shouldHighlightRowAt indexPath: IndexPath) -> Bool { indexPath.section == 2 || selecting }

    func scrollViewWillBeginDragging(_ scrollView: UIScrollView) { closeSuggestions() }

    /// 行高变化（文字换行、图片加载完）：不重载单元格，只让表格重新量高度。
    func relayout() {
        guard !relayoutScheduled else { return }
        relayoutScheduled = true
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.relayoutScheduled = false
            UIView.performWithoutAnimation {
                self.tableView.performBatchUpdates(nil)
            }
        }
    }

    func index(of id: String) -> Int? { blocks.firstIndex { $0.id == id } }

    func cell(for id: String) -> BlockCell? {
        guard let i = index(of: id) else { return nil }
        return tableView.cellForRow(at: IndexPath(row: i, section: 1)) as? BlockCell
    }

    private func reconfigure(_ id: String) {
        guard let i = index(of: id), let c = cell(for: id) else { return }
        c.configure(blocks[i], editor: self, editable: editable)
    }

    func scrollTo(block id: String) {
        guard let i = index(of: id) else { return }
        tableView.scrollToRow(at: IndexPath(row: i, section: 1), at: .middle, animated: true)
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) { [weak self] in
            guard let c = self?.cell(for: id) else { return }
            c.contentView.backgroundColor = C.accentSoft
            UIView.animate(withDuration: 1.6) { c.contentView.backgroundColor = .clear }
        }
    }

    private func tapTail() {
        guard editable else { return }
        if let last = blocks.last, last.data["type"].str == "paragraph", DocModel.plainText(last.data).isEmpty {
            focus(block: last.id, leaf: 0, at: 0)
            return
        }
        insertBlockLocally(["type": "paragraph"], after: blocks.last?.id, focus: true)
    }

    // MARK: 文字渲染

    /// 把叶子内容画进文本视图；内容相同不动，正在输入法组字时推迟（§11：组字结束立即应用）。
    func render(_ tv: LeafTextView, leaf: TextLeaf) {
        let style = tv.style
        let items = Inline.items(leaf.content)
        let currentJSON = JSON.array(Inline.json(InlineCodec.items(tv.attributedText, code: style.isCode))).canonical()
        let newJSON = JSON.array(Inline.json(items)).canonical()
        if currentJSON == newJSON && tv.font == style.font && tv.attributedText.length > 0 {
            applyCodeColors(tv)
            tv.refreshPlaceholder()
            return
        }
        if tv.markedTextRange != nil {
            deferredRender[ObjectIdentifier(tv)] = leaf
            return
        }
        let oldText = tv.text ?? ""
        let sel = tv.anchorHead
        let wasFocused = tv.isFirstResponder
        loadMath(items, font: style.font)
        tv.attributedText = InlineCodec.attributed(items, style: style, mathImages: mathImages)
        tv.typingAttributes = InlineCodec.typingAttributes(tv.attributedText, at: tv.attributedText.length, style: style)
        if wasFocused {
            let d = TextDiff(oldText, tv.text ?? "")
            tv.select(d.map(sel.0), d.map(sel.1))
        }
        applyCodeColors(tv)
        tv.refreshPlaceholder()
        showCursors(in: tv)
    }

    private func loadMath(_ items: [InlineItem], font: UIFont) {
        for it in items {
            guard case .node(let n, _) = it, n["type"].str == "mathInline" else { continue }
            let latex = n["attrs"]["latex"].str
            guard !latex.isEmpty, mathImages[latex] == nil, !mathLoading.contains(latex) else { continue }
            mathLoading.insert(latex)
            let dark = UITraitCollection.current.userInterfaceStyle == .dark
            Task { [weak self] in
                guard let s = try? await SceneCache.shared.scene("render.math", ["latex": JSON(latex), "display": false, "size": JSON(Double(font.pointSize)),
                                                                                 "theme": JSON(dark ? "dark" : "light")]) else { return }
                let r = UIGraphicsImageRenderer(size: CGSize(width: max(1, s.width), height: max(1, s.height)))
                let img = r.image { ctx in s.draw(in: ctx.cgContext) }
                guard let self else { return }
                self.mathImages[latex] = img
                self.refreshMath(latex)
            }
        }
    }

    /// 行内公式图片排好后：只重画含这个公式的文字叶子（不重载表格，保住正在输入的焦点）。
    private func refreshMath(_ latex: String) {
        for c in tableView.visibleCells.compactMap({ $0 as? BlockCell }) {
            for tv in c.leafViews.values where tv.markedTextRange == nil {
                var hit = false
                tv.attributedText.enumerateAttribute(.lnNode, in: NSRange(location: 0, length: tv.attributedText.length)) { v, _, stop in
                    if let b = v as? JSONBox, b.value["type"].str == "mathInline", b.value["attrs"]["latex"].str == latex { hit = true; stop.pointee = true }
                }
                guard hit, let i = index(of: tv.blockID), let leaf = DocModel.leaves(blocks[i].data)[safe: tv.leaf] else { continue }
                let sel = tv.anchorHead
                tv.attributedText = InlineCodec.attributed(Inline.items(leaf.content), style: tv.style, mathImages: mathImages)
                if tv.isFirstResponder { tv.select(sel.0, sel.1) }
            }
        }
        relayout()
    }

    /// 代码块着色（code.tokens，UTF-16 偏移，§12.6）：只改颜色属性，不动文字。
    private func applyCodeColors(_ tv: LeafTextView) {
        guard tv.style.isCode, let i = index(of: tv.blockID) else { return }
        let lang = DocModel.node(blocks[i].data, at: DocModel.leaves(blocks[i].data)[safe: tv.leaf]?.path ?? [])["attrs"]["language"].string ?? "plaintext"
        let text = tv.text ?? ""
        let key = lang + "|" + text
        func paint(_ toks: [JSON]) {
            guard tv.text == text, tv.markedTextRange == nil else { return }
            let pal = Theme.shared.palette(for: tv.traitCollection)
            let st = tv.textStorage
            let len = st.length
            st.beginEditing()
            st.addAttribute(.foregroundColor, value: C.text, range: NSRange(location: 0, length: len))
            for t in toks {
                let a = t.arrayValue
                guard a.count >= 3, let s = a[0].int, let l = a[1].int, s >= 0, s + l <= len else { continue }
                if let c = pal.colors["syntax." + a[2].str] { st.addAttribute(.foregroundColor, value: UIColor(c), range: NSRange(location: s, length: l)) }
            }
            st.endEditing()
        }
        if let toks = codeTokens[key] { paint(toks); return }
        Task { [weak self, weak tv] in
            try? await Task.sleep(nanoseconds: 250_000_000)
            guard let tv, tv.text == text, let r = try? await AppCore.shared.call("code.tokens", ["lang": JSON(lang), "text": JSON(text)]) else { return }
            let toks = r["tokens"].arrayValue
            self?.codeTokens[key] = toks
            if (self?.codeTokens.count ?? 0) > 64 { self?.codeTokens.removeAll() }
            paint(toks)
        }
    }

    // MARK: UITextViewDelegate

    func textViewDidBeginEditing(_ textView: UITextView) {
        guard let tv = textView as? LeafTextView else { return }
        focused = tv
        tv.refreshPlaceholder()
        toolbar.refreshState()
        undoStack.breakCoalescing()
        sendPresenceForFocus()
    }

    func textViewDidEndEditing(_ textView: UITextView) {
        (textView as? LeafTextView)?.refreshPlaceholder()
        closeSuggestions()
        scheduleFlush(0)
    }

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        guard let tv = textView as? LeafTextView, editable else { return false }
        lastInsert = text
        if text == "\n", !tv.style.isCode, !tv.allowNewline {
            if suggestionsOpen { pickSuggestion(); return false }
            command("split", from: tv)
            return false
        }
        return true
    }

    func textViewDidChange(_ textView: UITextView) {
        guard let tv = textView as? LeafTextView else { return }
        tv.refreshPlaceholder()
        if tv.markedTextRange != nil { relayout(); return }
        if let pending = deferredRender.removeValue(forKey: ObjectIdentifier(tv)) {
            _ = pending // 组字期间推迟的远端改动：先把本地输入合进模型，下一次刷新时再以服务器合并结果为准
        }
        commitText(tv)
        relayout()
        detectTriggers(tv)
    }

    func textViewDidChangeSelection(_ textView: UITextView) {
        guard let tv = textView as? LeafTextView else { return }
        tv.typingAttributes = InlineCodec.typingAttributes(tv.attributedText, at: tv.selectedRange.location, style: tv.style)
        toolbar.refreshState()
        if let s = suggest, tv.selectedRange.location < s.start { closeSuggestions() }
        if Date().timeIntervalSince(lastPresenceSent) > 0.3 { sendPresenceForFocus() }
    }

    /// 文本视图的内容写回块模型，记撤销，排队提交。
    private func commitText(_ tv: LeafTextView) {
        guard let i = index(of: tv.blockID) else { return }
        let items = InlineCodec.items(tv.attributedText, code: tv.style.isCode)
        let old = blocks[i].data
        let new = DocModel.settingLeafContent(old, leaf: tv.leaf, content: Inline.json(items))
        guard new != old else { return }
        blocks[i].data = new
        let order = blocks.map(\.id)
        let sel = selJSON(tv)
        undoStack.push(PageEdit(before: [tv.blockID: old], after: [tv.blockID: new], orderBefore: order, orderAfter: order, selBefore: sel, selAfter: sel),
                       key: "t:\(tv.blockID):\(tv.leaf)") { a, b in
            a.after = b.after
            a.selAfter = b.selAfter
        }
        toolbar.refreshState()
        scheduleFlush()
    }

    // MARK: 选区

    func selJSON(_ tv: LeafTextView) -> JSON {
        let (a, h) = tv.anchorHead
        return ["kind": "text", "block": JSON(tv.blockID), "leaf": JSON(tv.leaf), "anchor": JSON(a), "head": JSON(h)]
    }

    func focus(block: String, leaf: Int, at off: Int, head: Int? = nil) {
        guard let i = index(of: block) else { return }
        let ip = IndexPath(row: i, section: 1)
        if tableView.cellForRow(at: ip) == nil {
            tableView.scrollToRow(at: ip, at: .middle, animated: false)
            tableView.layoutIfNeeded()
        }
        guard let c = tableView.cellForRow(at: ip) as? BlockCell, let tv = c.leafViews[leaf] ?? c.leafViews.values.sorted(by: { $0.leaf < $1.leaf }).first else { return }
        _ = tv.becomeFirstResponder()
        tv.select(off, head ?? off)
        let r = tv.convert(tv.bounds, to: tableView)
        tableView.scrollRectToVisible(r.insetBy(dx: 0, dy: -40), animated: true)
    }

    private func applySel(_ sel: JSON) {
        guard sel["kind"].str == "text" else { return }
        focus(block: sel["block"].str, leaf: sel["leaf"].intValue, at: sel["anchor"].intValue, head: sel["head"].int)
    }

    /// 单元格重建时保持焦点（重建前在旧视图上的选区放回新视图）。
    func keepFocus(_ tv: LeafTextView, selection: (Int, Int)?) {
        DispatchQueue.main.async {
            _ = tv.becomeFirstResponder()
            if let s = selection { tv.select(s.0, s.1) }
        }
    }

    /// 结构变化前把键盘「借」给隐藏的输入框，避免重载单元格时键盘收起又弹出。
    private func holdKeyboard() {
        if focused?.isFirstResponder == true { keeper.hold() }
    }

    func endEditing() {
        closeSuggestions()
        tableView.endEditing(true)
        keeper.resignFirstResponder()
    }

    func moveFocus(from tv: LeafTextView, up: Bool, x: CGFloat) {
        guard let i = index(of: tv.blockID), let c = cell(for: tv.blockID) else { return }
        let leaves = c.leafViews.keys.sorted()
        if let pos = leaves.firstIndex(of: tv.leaf) {
            let next = up ? pos - 1 : pos + 1
            if next >= 0, next < leaves.count, let t = c.leafViews[leaves[next]] {
                _ = t.becomeFirstResponder()
                t.placeCaret(atX: x, top: !up)
                return
            }
        }
        let j = up ? i - 1 : i + 1
        guard j >= 0, j < blocks.count else { return }
        let ip = IndexPath(row: j, section: 1)
        tableView.scrollToRow(at: ip, at: .none, animated: false)
        tableView.layoutIfNeeded()
        guard let nc = tableView.cellForRow(at: ip) as? BlockCell else { return }
        let keys = nc.leafViews.keys.sorted()
        guard let k = up ? keys.last : keys.first, let t = nc.leafViews[k] else { return }
        _ = t.becomeFirstResponder()
        t.placeCaret(atX: x, top: !up)
    }

    // MARK: 编辑命令（§11 edit.apply）

    func command(_ cmd: String, from tv: LeafTextView, args: JSON = [:]) {
        commitText(tv)
        Task { await run(cmd, args: args, ids: [tv.blockID], sel: selJSON(tv)) }
    }

    func command(_ cmd: String, blockID: String, args: JSON = [:]) {
        Task { await run(cmd, args: args, ids: [blockID], sel: ["kind": "blocks", "ids": [JSON(blockID)]]) }
    }

    func commandOnFocus(_ cmd: String, _ args: JSON = [:]) {
        guard let tv = focused, tv.isFirstResponder else { return }
        command(cmd, from: tv, args: args)
    }

    func toggleMark(_ mark: String, from tv: LeafTextView) { command("toggle_mark", from: tv, args: ["mark": JSON(mark)]) }

    func toggleMarkOnFocus(_ mark: String) { commandOnFocus("toggle_mark", ["mark": JSON(mark)]) }

    func promptLink(from tv: LeafTextView) {
        guard let host else { return }
        let current = (tv.attributedText.length > 0 && tv.selectedRange.location < tv.attributedText.length)
            ? ((tv.attributedText.attribute(.lnMarks, at: tv.selectedRange.location, effectiveRange: nil) as? MarksBox)?.marks.first { $0.type == "link" }?.attrs["href"].str ?? "") : ""
        Task {
            guard let v = await Dialog.prompt(host, title: tr("editor.link"), text: current, placeholder: tr("editor.linkPlaceholder"), keyboard: .URL) else { return }
            let t = v.trimmingCharacters(in: .whitespaces)
            var href = t
            if !t.isEmpty, t.range(of: "^[a-zA-Z]+:", options: .regularExpression) == nil, !t.hasPrefix("/") { href = "https://" + t }
            if href.lowercased().hasPrefix("javascript:") { return }
            command("set_link", from: tv, args: ["href": JSON(href)])
        }
    }

    func promptLinkOnFocus() { if let tv = focused { promptLink(from: tv) } }

    /// 调 edit.apply；简单的结构操作（改属性、勾选待办、展开折叠、删除、复制、移动、插入块）在核心没有接上时本地完成。
    @discardableResult
    func run(_ cmd: String, args: JSON = [:], ids: [String], sel: JSON) async -> Bool {
        guard editable, let first = ids.first, let i0 = index(of: first) else { return false }
        let iLast = ids.compactMap { index(of: $0) }.max() ?? i0
        let before = i0 > 0 ? blocks[i0 - 1] : nil
        let after = iLast + 1 < blocks.count ? blocks[iLast + 1] : nil
        var p: JSON = ["blocks": .array(ids.compactMap { id in index(of: id).map { blocks[$0].data } }), "sel": sel, "cmd": JSON(cmd), "args": args,
                       "context": ["ws": JSON(session?.wsID ?? ""), "page": JSON(pageID), "space": JSON(spaceID), "lang": JSON(L10n.lang)]]
        if let before { p["before"] = before.data }
        if let after { p["after"] = after.data }
        do {
            let r = try await AppCore.shared.call("edit.apply", p, timeout: 15)
            return apply(r, cmd: cmd, input: ids, before: before?.id, after: after?.id, selBefore: sel)
        } catch let e as CoreError where ["not_implemented", "unsupported"].contains(e.code) || (e.code == "bad_request" && e.message.contains("cmd")) {
            if let r = localFallback(cmd, args: args, ids: ids, sel: sel) {
                return apply(r, cmd: cmd, input: ids, before: before?.id, after: after?.id, selBefore: sel)
            }
            Toast.error(e)
            return false
        } catch {
            Toast.error(error)
            return false
        }
    }

    @discardableResult
    private func apply(_ r: JSON, cmd: String, input: [String], before: String?, after: String?, selBefore: JSON) -> Bool {
        let old = blocks
        let next = EditMerge.apply(doc: blocks, input: input, before: before, after: after, result: r["blocks"].arrayValue, removed: r["removed"].stringArray)
        let oldIDs = old.map(\.id), newIDs = next.map(\.id)
        let changed = Set(next.map(\.id)).union(oldIDs).filter { id in
            old.first { $0.id == id }?.data != next.first { $0.id == id }?.data
        }
        if changed.isEmpty && oldIDs == newIDs {
            handleSideEffects(r["side_effects"].arrayValue)
            if !r["sel"].isNull, cmd != "input" { applySel(r["sel"]) }
            return false
        }
        var bSnap: [String: JSON?] = [:], aSnap: [String: JSON?] = [:]
        for id in changed {
            bSnap[id] = .some(old.first { $0.id == id }?.data)
            aSnap[id] = .some(next.first { $0.id == id }?.data)
        }
        undoStack.push(PageEdit(before: bSnap, after: aSnap, orderBefore: oldIDs, orderAfter: newIDs, selBefore: selBefore, selAfter: r["sel"]))
        holdKeyboard()
        blocks = next
        syncTable(oldIDs: oldIDs, changed: Set(changed))
        scheduleFlush()
        toolbar.refreshState()
        if !r["sel"].isNull {
            DispatchQueue.main.async { [weak self] in self?.applySel(r["sel"]) }
        } else if keeper.isFirstResponder {
            keeper.resignFirstResponder()
        }
        handleSideEffects(r["side_effects"].arrayValue)
        return true
    }

    /// 块列表变化反映到表格：增删行用批量更新，内容变了的可见行就地重配。
    private func syncTable(oldIDs: [String], changed: Set<String>) {
        let newIDs = blocks.map(\.id)
        if oldIDs == newIDs {
            for id in changed { reconfigure(id) }
            relayout()
            return
        }
        let diff = newIDs.difference(from: oldIDs)
        var dels: [IndexPath] = [], ins: [IndexPath] = []
        for c in diff {
            switch c {
            case .remove(let off, _, _): dels.append(IndexPath(row: off, section: 1))
            case .insert(let off, _, _): ins.append(IndexPath(row: off, section: 1))
            }
        }
        let insertedIDs = Set(ins.map { newIDs[$0.row] })
        UIView.performWithoutAnimation {
            tableView.performBatchUpdates {
                tableView.deleteRows(at: dels, with: .none)
                tableView.insertRows(at: ins, with: .none)
            }
        }
        for id in changed where !insertedIDs.contains(id) { reconfigure(id) }
        relayout()
    }

    private func localFallback(_ cmd: String, args: JSON, ids: [String], sel: JSON) -> JSON? {
        guard let id = ids.first, let i = index(of: id) else { return nil }
        var d = blocks[i].data
        switch cmd {
        case "set_attrs":
            let path = args["path"].arrayValue.compactMap { $0.int }
            var n = DocModel.node(d, at: path)
            for (k, v) in args["attrs"].object?.pairs ?? [] { n["attrs"][k] = v }
            return ["blocks": [DocModel.replacing(d, at: path, with: n)], "removed": [], "sel": .null]
        case "toggle_todo", "toggle_open":
            let key = cmd == "toggle_todo" ? "checked" : "open"
            let path = args["path"].arrayValue.compactMap { $0.int }
            let n = DocModel.node(d, at: path)
            d = DocModel.settingAttr(d, at: path, key: key, value: JSON(!(n["attrs"][key].bool ?? false)))
            return ["blocks": [d], "removed": [], "sel": .null]
        case "delete":
            return ["blocks": [], "removed": .array(ids.map { JSON($0) }), "sel": .null]
        case "duplicate":
            var copy = d
            copy["attrs"]["id"] = JSON(newBlockID())
            return ["blocks": [d, copy], "removed": [], "sel": .null]
        case "insert_block":
            var n = args["node"]
            n["attrs"]["id"] = JSON(newBlockID())
            return ["blocks": [d, n], "removed": [], "sel": .null]
        default:
            return nil
        }
    }

    private func handleSideEffects(_ list: [JSON]) {
        guard let s = session else { return }
        for fx in list {
            let bid = fx["block_id"].string ?? fx["block"].str
            let path = fx["path"].arrayValue.compactMap { $0.int }
            switch fx["kind"].str {
            case "create_page":
                Task {
                    do {
                        let m = try await s.createPage(spaceID: spaceID, parentID: pageID, title: fx["title"].str)
                        if !bid.isEmpty { setAttrs(blockID: bid, path: path, attrs: ["pageId": JSON(m.id)]) }
                        await flush()
                        if fx["open"].bool ?? true { Router.open(m.id) }
                    } catch { Toast.error(error) }
                }
            case "create_database":
                Task {
                    do {
                        let r = try await s.createDatabase(spaceID: spaceID, parentID: pageID, inline: fx["inline"].bool ?? true)
                        if !bid.isEmpty { setAttrs(blockID: bid, path: path, attrs: ["pageId": r["page"]["id"], "viewId": r["views"][0]["id"]]) }
                    } catch { Toast.error(error) }
                }
            case "upload":
                let kind = fx["media"].string ?? fx["accept"].string ?? "file"
                if kind.hasPrefix("image") || kind.hasPrefix("video") { pickMedia(replacing: bid.isEmpty ? nil : (bid, path)) } else { pickFile(replacing: bid.isEmpty ? nil : (bid, path)) }
            case "open_page":
                Router.open(fx["page_id"].str, block: fx["block_id"].string)
            case "open_url":
                if let u = URL(string: fx["url"].str) { UIApplication.shared.open(u) }
            case "copy":
                copyToPasteboard(fx)
            default:
                break
            }
        }
    }

    func setAttrs(blockID: String, path: [Int], attrs: JSON) {
        Task { await run("set_attrs", args: ["path": .array(path.map { JSON($0) }), "attrs": attrs], ids: [blockID], sel: ["kind": "node", "block": JSON(blockID), "path": .array(path.map { JSON($0) })]) }
    }

    func toggleTodo(blockID: String, itemPath: [Int]) {
        Task { await run("toggle_todo", args: ["path": .array(itemPath.map { JSON($0) })], ids: [blockID], sel: ["kind": "node", "block": JSON(blockID), "path": .array(itemPath.map { JSON($0) })]) }
    }

    func toggleOpen(blockID: String, path: [Int]) {
        Task { await run("toggle_open", args: ["path": .array(path.map { JSON($0) })], ids: [blockID], sel: ["kind": "node", "block": JSON(blockID), "path": .array(path.map { JSON($0) })]) }
    }

    /// 本地插入一个新块（结尾点击、插入图片等）：走 insert_block 命令，核心没接上时本地插入。
    func insertBlockLocally(_ node: JSON, after id: String?, focus: Bool) {
        guard editable else { return }
        if let id {
            Task {
                let before = blocks.map(\.id)
                await run("insert_block", args: ["node": node], ids: [id], sel: ["kind": "node", "block": JSON(id)])
                if focus, let newID = blocks.map(\.id).first(where: { !before.contains($0) }) {
                    self.focus(block: newID, leaf: 0, at: 0)
                }
            }
        } else {
            var n = node
            let nid = newBlockID()
            n["attrs"]["id"] = JSON(nid)
            let old = blocks.map(\.id)
            blocks.append(BlockDoc(id: nid, type: n["type"].str, position: "", data: n, seq: 0))
            undoStack.push(PageEdit(before: [nid: .some(nil)], after: [nid: .some(n)], orderBefore: old, orderAfter: blocks.map(\.id), selBefore: .null, selAfter: .null))
            syncTable(oldIDs: old, changed: [nid])
            scheduleFlush()
            if focus { DispatchQueue.main.async { self.focus(block: nid, leaf: 0, at: 0) } }
        }
    }

    // MARK: 块菜单

    static let turnIntoItems: [(String, String)] = [("paragraph", "text"), ("h1", "h1"), ("h2", "h2"), ("h3", "h3"), ("bulletList", "list-bullet"),
                                                     ("orderedList", "list-number"), ("taskList", "list-check"), ("toggle", "toggle"), ("blockquote", "quote"),
                                                     ("callout", "callout"), ("codeBlock", "code")]

    static func turnIntoLabel(_ k: String) -> String {
        switch k {
        case "paragraph": return tr("editor.text")
        case "h1", "h2", "h3": return tr("editor." + k)
        case "bulletList": return tr("editor.bullet")
        case "orderedList": return tr("editor.numbered")
        case "taskList": return tr("editor.todo")
        case "blockquote": return tr("editor.quote")
        case "codeBlock": return tr("editor.code")
        default: return tr("editor." + k)
        }
    }

    func turnIntoMenu(_ ids: [String]) -> [MenuItem] {
        EditorController.turnIntoItems.map { (k, icon) in
            .item(EditorController.turnIntoLabel(k), icon) { [weak self] in
                guard let self else { return }
                Task { await self.run("turn_into", args: ["type": JSON(k)], ids: ids, sel: self.focusSel(ids)) }
            }
        }
    }

    func colorMenu(_ ids: [String]) -> [MenuItem] {
        var items: [MenuItem] = [.item(tr("colors.default"), "palette") { [weak self] in self?.runColor(nil, ids) }]
        for c in Palette.colorNames { items.append(.item(tr("colors." + c), "palette") { [weak self] in self?.runColor(c, ids) }) }
        var bg: [MenuItem] = []
        for c in Palette.colorNames { bg.append(.item(tr("colors." + c) + " · " + tr("editor.background"), "palette") { [weak self] in self?.runColor(c + "_background", ids) }) }
        return items + [.group(bg)]
    }

    private func runColor(_ c: String?, _ ids: [String]) {
        Task { await run("color", args: ["color": c.map { JSON($0) } ?? .null], ids: ids, sel: focusSel(ids)) }
    }

    private func focusSel(_ ids: [String]) -> JSON {
        if ids.count == 1, let tv = focused, tv.blockID == ids[0], tv.isFirstResponder { return selJSON(tv) }
        return ["kind": "blocks", "ids": .array(ids.map { JSON($0) })]
    }

    /// 块菜单（网页版 BlockMenu.vue：添加到聊天、转换为、颜色、复制块、复制块链接、删除，另加上移下移、评论、多选）。
    func blockMenu(_ id: String) -> [MenuItem] {
        guard let i = index(of: id) else { return [] }
        let b = blocks[i]
        var items: [MenuItem] = [
            .item(tr("editor.addToChat"), "assistant") { [weak self] in
                guard let self else { return }
                ChatRefs.add(["kind": "selection", "id": JSON(id), "pageId": JSON(self.pageID), "blockIds": [JSON(id)],
                              "text": JSON(String(DocModel.plainText(b.data).prefix(2000))), "title": JSON(self.host?.pageTitle ?? "")])
            },
        ]
        guard editable else {
            items.append(.item(tr("editor.copyBlockLink"), "link") { [weak self] in PageActions.copyLink(self?.pageID ?? "", block: id) })
            return items
        }
        items += [
            .sub(tr("editor.turnInto"), "refresh", turnIntoMenu([id])),
            .sub(tr("editor.color"), "palette", colorMenu([id])),
            .item(tr("editor.duplicateBlock"), "duplicate") { [weak self] in self?.command("duplicate", blockID: id) },
            .item(tr("ios.block.move_up"), "arrow-up", disabled: i == 0) { [weak self] in self?.moveBlock(id, by: -1) },
            .item(tr("ios.block.move_down"), "arrow-down", disabled: i == blocks.count - 1) { [weak self] in self?.moveBlock(id, by: 1) },
            .item(tr("editor.copyBlockLink"), "link") { [weak self] in PageActions.copyLink(self?.pageID ?? "", block: id) },
            .item(tr("ios.block.copy_markdown"), "markdown") { [weak self] in self?.copyBlocks([id]) },
            .item(tr("ios.block.select"), "check") { [weak self] in self?.startSelecting(id) },
            .group([.item(tr("editor.deleteBlock"), "trash", danger: true) { [weak self] in self?.command("delete", blockID: id) }]),
        ]
        return items
    }

    func showBlockMenuForFocus() {
        guard let tv = focused, let host else { return }
        presentMenu(blockMenu(tv.blockID), from: tv, in: host)
    }

    func showTurnInto() {
        guard let tv = focused, let host else { return }
        presentMenu(turnIntoMenu([tv.blockID]), from: tv, in: host)
    }

    func showColorMenu() {
        guard let tv = focused, let host else { return }
        presentMenu(colorMenu([tv.blockID]), from: tv, in: host)
    }

    /// 菜单项以操作表呈现（键盘工具条上的按钮没有长按菜单）。
    private func presentMenu(_ items: [MenuItem], from v: UIView, in host: UIViewController) {
        let a = UIAlertController(title: nil, message: nil, preferredStyle: .actionSheet)
        func add(_ list: [MenuItem], prefix: String = "") {
            for it in list {
                if let kids = it.children {
                    if it.inline { add(kids, prefix: prefix); continue }
                    a.addAction(UIAlertAction(title: prefix + it.title + " …", style: .default) { [weak self] _ in
                        guard let self, let h = self.host else { return }
                        self.presentMenu(kids, from: v, in: h)
                    })
                    continue
                }
                let act = UIAlertAction(title: prefix + it.title, style: it.danger ? .destructive : .default) { _ in it.run?() }
                act.isEnabled = !it.disabled
                a.addAction(act)
            }
        }
        add(items)
        a.addAction(UIAlertAction(title: tr("common.cancel"), style: .cancel))
        a.popoverPresentationController?.sourceView = v
        a.popoverPresentationController?.sourceRect = v.bounds
        host.present(a, animated: true)
    }

    private func moveBlock(_ id: String, by d: Int) {
        guard let i = index(of: id) else { return }
        let j = i + d
        guard j >= 0, j < blocks.count else { return }
        Task {
            let ok = await run(d < 0 ? "move_up" : "move_down", ids: [id], sel: ["kind": "blocks", "ids": [JSON(id)]])
            if !ok { localMove(id, to: d < 0 ? j : j + 1) }
        }
    }

    /// 块的位置变化（拖动、上下移动）：只改顺序，内容不变。核心接上 move 命令后以它为准。
    private func localMove(_ id: String, to target: Int) {
        guard let i = index(of: id) else { return }
        let old = blocks.map(\.id)
        let b = blocks.remove(at: i)
        let t = target > i ? target - 1 : target
        blocks.insert(b, at: max(0, min(blocks.count, t)))
        guard blocks.map(\.id) != old else { return }
        undoStack.push(PageEdit(before: [:], after: [:], orderBefore: old, orderAfter: blocks.map(\.id), selBefore: .null, selAfter: .null))
        tableView.reloadSections(IndexSet(integer: 1), with: .none)
        scheduleFlush()
    }

    // MARK: 多块选择（§11：块选择后的批量操作）

    func startSelecting(_ first: String) {
        endEditing()
        selecting = true
        selectedIDs = [first]
        tableView.reloadSections(IndexSet(integer: 1), with: .none)
        selectionChanged.emit(selectedIDs.count)
    }

    func toggleSelect(_ id: String) {
        if selectedIDs.contains(id) { selectedIDs.remove(id) } else { selectedIDs.insert(id) }
        if let i = index(of: id) { tableView.reloadRows(at: [IndexPath(row: i, section: 1)], with: .none) }
        selectionChanged.emit(selectedIDs.count)
    }

    func stopSelecting() {
        selecting = false
        selectedIDs.removeAll()
        tableView.reloadSections(IndexSet(integer: 1), with: .none)
        selectionChanged.emit(-1)
    }

    var selectedInOrder: [String] { blocks.map(\.id).filter { selectedIDs.contains($0) } }

    func selectionMenu() -> [MenuItem] {
        let ids = selectedInOrder
        return [
            .sub(tr("editor.turnInto"), "refresh", turnIntoMenu(ids)),
            .sub(tr("editor.color"), "palette", colorMenu(ids)),
            .item(tr("ios.block.copy_markdown"), "copy") { [weak self] in self?.copyBlocks(ids) },
            .item(tr("editor.addToChat"), "assistant") { [weak self] in
                guard let self else { return }
                let text = ids.compactMap { id in self.index(of: id).map { DocModel.plainText(self.blocks[$0].data) } }.joined(separator: "\n")
                ChatRefs.add(["kind": "selection", "id": JSON(ids.first ?? ""), "pageId": JSON(self.pageID), "blockIds": .array(ids.map { JSON($0) }),
                              "text": JSON(String(text.prefix(4000))), "title": JSON(self.host?.pageTitle ?? "")])
            },
            .group([.item(tr("editor.deleteBlock"), "trash", danger: true) { [weak self] in
                guard let self else { return }
                Task { await self.run("delete", ids: ids, sel: ["kind": "blocks", "ids": .array(ids.map { JSON($0) })]); self.stopSelecting() }
            }]),
        ]
    }

    /// 复制为 Markdown + 纯文本 + HTML（edit.apply 的 copy，§11）。
    func copyBlocks(_ ids: [String]) {
        Task {
            let datas = ids.compactMap { id in index(of: id).map { blocks[$0].data } }
            do {
                let r = try await AppCore.shared.call("edit.apply", ["blocks": .array(datas), "sel": ["kind": "blocks", "ids": .array(ids.map { JSON($0) })], "cmd": "copy", "args": [:]])
                copyToPasteboard(r["clipboard"].isObject ? r["clipboard"] : r)
            } catch {
                if let md = try? await AppCore.shared.call("md.render", ["blocks": .array(datas)]) {
                    UIPasteboard.general.string = md["text"].string ?? md["markdown"].str
                    Toast.show(tr("common.copied"), .success)
                } else {
                    UIPasteboard.general.string = datas.map { DocModel.plainText($0) }.joined(separator: "\n")
                    Toast.show(tr("common.copied"), .success)
                }
            }
        }
    }

    private func copyToPasteboard(_ r: JSON) {
        var item: [String: Any] = [:]
        if let t = r["text"].string ?? r["markdown"].string { item[UTType.plainText.identifier] = t }
        if let m = r["markdown"].string { item["net.daringfireball.markdown"] = m }
        if let h = r["html"].string { item[UTType.html.identifier] = h }
        guard !item.isEmpty else { return }
        UIPasteboard.general.items = [item]
        Toast.show(tr("common.copied"), .success)
    }

    // MARK: 粘贴（§11：纯文本、增强 Markdown、HTML 由核心转换；图片上传）

    func paste(into tv: LeafTextView) -> Bool {
        let pb = UIPasteboard.general
        if pb.hasImages, let img = pb.image, let data = img.pngData() {
            uploadData(data, name: "Pasted image \(Int(Date().timeIntervalSince1970)).png", kind: "image", replacing: nil)
            return true
        }
        let html = pb.data(forPasteboardType: UTType.html.identifier).flatMap { String(data: $0, encoding: .utf8) }
        guard let text = pb.string else { return false }
        if !text.contains("\n") && html == nil { return false }
        var args: JSON = ["text": JSON(text)]
        if let html { args["html"] = JSON(html) }
        command("paste", from: tv, args: args)
        return true
    }

    // MARK: 撤销 / 重做

    var canUndo: Bool { undoStack.canUndo }
    var canRedo: Bool { undoStack.canRedo }

    func undo() {
        guard let e = undoStack.popUndo() else { return }
        restore(e.before, order: e.orderBefore, sel: e.selBefore)
    }

    func redo() {
        guard let e = undoStack.popRedo() else { return }
        restore(e.after, order: e.orderAfter, sel: e.selAfter)
    }

    /// 撤销结果同样经块操作接口提交（CRDT 下是一次新的编辑，不会撤掉别人的字，§14.5）。
    private func restore(_ snap: [String: JSON?], order: [String], sel: JSON) {
        holdKeyboard()
        let oldIDs = blocks.map(\.id)
        var map = Dictionary(blocks.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        for (id, d) in snap {
            if let d {
                var b = map[id] ?? BlockDoc(id: id, type: d["type"].str, position: "", data: d, seq: ledger.known(id)?.seq ?? 0)
                b.data = d
                b.type = d["type"].str
                map[id] = b
            } else {
                map[id] = nil
            }
        }
        var next = order.compactMap { map[$0] }
        let placed = Set(next.map(\.id))
        for b in blocks where map[b.id] != nil && !placed.contains(b.id) { next.append(map[b.id]!) }
        blocks = next
        syncTable(oldIDs: oldIDs, changed: Set(snap.keys))
        scheduleFlush()
        toolbar.refreshState()
        DispatchQueue.main.async { [weak self] in
            if !sel.isNull { self?.applySel(sel) } else { self?.keeper.resignFirstResponder() }
        }
    }

    // MARK: 同步（ops + base_seq，§9.7、§11）

    func scheduleFlush(_ delay: TimeInterval = 0.15) {
        flushTimer?.invalidate()
        saveState.emit("saving")
        flushTimer = Timer.scheduledTimer(withTimeInterval: delay, repeats: false) { [weak self] _ in
            MainActor.assumeIsolated { _ = Task { await self?.flush() } }
        }
    }

    var isDirty: Bool { !ledger.computeOps(blocks).isEmpty || inflight }

    func flush() async {
        if inflight { pendingAfterFlight = true; return }
        guard let s = session else { return }
        let ops = ledger.computeOps(blocks)
        guard !ops.isEmpty else { saveState.emit("saved"); return }
        inflight = true
        defer {
            inflight = false
            if pendingAfterFlight { pendingAfterFlight = false; scheduleFlush(0) }
        }
        // 新块分配到的位置先写回本地（远端插入按位置找落点要用）
        for op in ops where op.op == "put" { if let i = index(of: op.id) { blocks[i].position = op.position } }
        do {
            let r = try await s.post("/api/pages/\(pageID)/ops", ["ops": .array(ops.map(\.body))])
            var conflict = false
            for res in r["results"].arrayValue {
                guard let op = ops.first(where: { $0.id == res["id"].str }) else { continue }
                if res["conflict"].boolValue { conflict = true }
                let seq = res["seq"].int ?? res["version"].int ?? op.baseSeq + 1
                let merged: JSON? = res["data"].isObject ? res["data"] : nil
                ledger.confirm(op, seq: seq, merged: merged, deleted: res["deleted"].boolValue)
                guard op.op == "put", let i = index(of: op.id) else { continue }
                blocks[i].seq = seq
                // 服务器合并了别人的改动（§9.7）：本地在提交后没再改时用合并结果替换，光标按文本差异映射
                if var m = merged, m.canonical() != op.canonical, blocks[i].data.canonical() == op.canonical {
                    if m["attrs"]["id"].string == nil { m["attrs"]["id"] = JSON(op.id) }
                    blocks[i].data = m
                    reconfigure(op.id)
                    relayout()
                }
            }
            if conflict, Date().timeIntervalSince(conflictShownAt) > 10 {
                conflictShownAt = Date()
                Toast.show(tr("page.conflict"))
            }
            saveState.emit(ledger.computeOps(blocks).isEmpty ? "saved" : "saving")
        } catch let e as CoreError {
            saveState.emit(e.isOffline ? "offline" : "error")
            if !e.isOffline { Toast.error(e) }
            DispatchQueue.main.asyncAfter(deadline: .now() + (e.isOffline ? 5 : 3)) { [weak self] in self?.scheduleFlush(0) }
        } catch {
            saveState.emit("error")
        }
    }

    /// 远端改动（ws.event 的 blocks）：没有本地未提交改动的块直接替换；正在编辑的块先提交本地，再用服务器合并结果替换（§11）。
    private func applyRemote(_ ops: [JSON]) {
        var needFlush = false
        let oldIDs = blocks.map(\.id)
        var changed = Set<String>()
        for op in ops {
            let id = op["id"].str
            let seq = op["seq"].int ?? op["version"].int ?? 0
            if let i = index(of: id), ledger.isDirty(blocks[i]) {
                needFlush = true
                continue
            }
            if op["op"].str == "del" {
                if let i = index(of: id) { blocks.remove(at: i) }
                ledger.applyRemote(id: id, deleted: true, data: nil, position: nil, seq: seq)
                continue
            }
            var data = op["data"]
            if data["attrs"]["id"].string == nil { data["attrs"]["id"] = JSON(id) }
            let pos = op["position"].string
            if let i = index(of: id) {
                blocks[i].data = data
                blocks[i].seq = seq
                if let pos, pos != blocks[i].position {
                    var b = blocks.remove(at: i)
                    b.position = pos
                    insertByPosition(b)
                }
            } else {
                insertByPosition(BlockDoc(id: id, type: op["type"].string ?? data["type"].str, position: pos ?? "", data: data, seq: seq))
            }
            ledger.applyRemote(id: id, deleted: false, data: data, position: pos, seq: seq)
            changed.insert(id)
        }
        if !changed.isEmpty || oldIDs != blocks.map(\.id) {
            holdKeyboardIfNeeded(changed)
            syncTable(oldIDs: oldIDs, changed: changed)
        }
        if needFlush { scheduleFlush(0) }
    }

    private func holdKeyboardIfNeeded(_ changed: Set<String>) {
        if let f = focused, changed.contains(f.blockID) { /* 就地更新，不需要借键盘 */ }
    }

    private func insertByPosition(_ b: BlockDoc) {
        let idx = blocks.firstIndex { ($0.position.isEmpty ? (ledger.known($0.id)?.position ?? "") : $0.position) > b.position } ?? blocks.count
        blocks.insert(b, at: idx)
    }

    // MARK: 斜杠 / 提及 / 链接选择器（§11）

    var suggestionsOpen: Bool { suggest != nil && !panel.isHidden }

    private func detectTriggers(_ tv: LeafTextView) {
        let text = tv.text ?? ""
        let ns = text as NSString
        let caret = tv.selectedRange.location
        if let s = suggest {
            guard caret >= s.start + s.trigger.utf16.count, caret <= ns.length else { closeSuggestions(); return }
            let q = ns.substring(with: NSRange(location: s.start + s.trigger.utf16.count, length: caret - s.start - s.trigger.utf16.count))
            if q.contains("\n") || q.count > 40 || (s.kind != "link" && q.hasSuffix(" ") && q.trimmingCharacters(in: .whitespaces).isEmpty) { closeSuggestions(); return }
            updateSuggestions(q)
            return
        }
        guard lastInsert.count == 1 || lastInsert == "[[" else { checkMarkdown(tv); return }
        let before = caret > 0 ? ns.substring(to: caret) : ""
        if before.hasSuffix("/"), !tv.style.isCode {
            openSuggestions("slash", start: caret - 1, trigger: "/")
        } else if before.hasSuffix("@"), !tv.style.isCode {
            openSuggestions("mention", start: caret - 1, trigger: "@")
        } else if before.hasSuffix("[["), !tv.style.isCode {
            openSuggestions("link", start: caret - 2, trigger: "[[")
        } else {
            checkMarkdown(tv)
        }
    }

    /// Markdown 快捷输入（§11）：只在可能触发时请核心判断（`# `、`- `、`1. `、`[] `、`> `、`" `、`>> `、```、`---`、`$$`、行内标记闭合）。
    private func checkMarkdown(_ tv: LeafTextView) {
        guard !tv.style.isCode, lastInsert.count == 1 else { return }
        let ns = (tv.text ?? "") as NSString
        let caret = tv.selectedRange.location
        let before = caret > 0 ? ns.substring(to: caret) : ""
        var hit = false
        if lastInsert == " " {
            hit = before.range(of: #"^(#{1,3}|[-*+]|\d+[.)]|\[ ?\]|>|"|>>) $"#, options: .regularExpression) != nil
        } else if lastInsert == "-" {
            hit = before == "---"
        } else if lastInsert == "`" {
            hit = before == "```" || before.range(of: #"`[^`]+`$"#, options: .regularExpression) != nil
        } else if lastInsert == "$" {
            hit = before == "$$" || before.range(of: #"\$[^$\s][^$]*\$$"#, options: .regularExpression) != nil
        } else if lastInsert == "*" || lastInsert == "_" || lastInsert == "~" {
            hit = before.range(of: #"(\*\*[^*]+\*\*|(?<![*\w])\*[^*\s][^*]*\*|__[^_]+__|(?<![_\w])_[^_\s][^_]*_|~~[^~]+~~)$"#, options: .regularExpression) != nil
        }
        if hit { command("input", from: tv, args: ["text": JSON(lastInsert)]) }
    }

    private func openSuggestions(_ kind: String, start: Int, trigger: String) {
        suggest = (kind, start, trigger)
        if kind == "slash" && EditorController.slashCache == nil {
            Task {
                if let r = try? await AppCore.shared.call("edit.slash_items", ["lang": JSON(L10n.lang)]) {
                    EditorController.slashCache = r["items"].arrayValue
                } else {
                    EditorController.slashCache = SlashItems.fallback()
                }
                updateSuggestions("")
            }
        }
        updateSuggestions("")
    }

    private func updateSuggestions(_ q: String) {
        guard let s = suggest else { return }
        switch s.kind {
        case "slash": suggestItems = SlashItems.filter(EditorController.slashCache ?? SlashItems.fallback(), q)
        case "mention": suggestItems = MentionSource.items(q)
        default: suggestItems = MentionSource.links(q)
        }
        panel.show(suggestItems)
    }

    func closeSuggestions() {
        suggest = nil
        panel.hide()
    }

    func moveSuggestion(_ d: Int) { panel.move(d) }
    func pickSuggestion() { pick(panel.selected) }

    private func pick(_ i: Int) {
        guard let s = suggest, i >= 0, i < suggestItems.count, let tv = focused else { closeSuggestions(); return }
        let it = suggestItems[i]
        let caret = tv.selectedRange.location
        let range: JSON = ["from": JSON(s.start), "to": JSON(caret)]
        closeSuggestions()
        commitText(tv)
        let sel = selJSON(tv)
        let bid = tv.blockID
        Task {
            switch s.kind {
            case "slash":
                await run("slash", args: ["key": JSON(it.key), "range": range], ids: [bid], sel: sel)
            case "mention":
                await run("insert_mention", args: ["kind": JSON(it.kind), "id": JSON(it.id), "label": JSON(it.label), "date": it.date.map { JSON($0) } ?? .null, "range": range],
                          ids: [bid], sel: sel)
            default:
                var pid = it.id
                if it.kind == "new", let s = session {
                    guard let m = try? await s.createPage(spaceID: spaceID, parentID: pageID, title: it.label) else { return }
                    pid = m.id
                }
                await run("insert_link", args: ["page_id": JSON(pid), "title": JSON(it.label), "range": range], ids: [bid], sel: sel)
            }
        }
    }

    func openSlashFromToolbar() { insertTrigger("/") }

    func insertTrigger(_ t: String) {
        guard let tv = focused, tv.isFirstResponder else { return }
        lastInsert = t
        tv.insertText(t)
    }

    // MARK: 附件

    func pickMedia(replacing target: (String, [Int])? = nil) {
        guard let host else { return }
        Task {
            let opts = [tr("ios.picker.photos"), tr("ios.picker.camera"), tr("ios.picker.files")]
            guard let k = await Dialog.choose(host, title: nil, options: opts, source: focused ?? host.view) else { return }
            switch k {
            case 0:
                var cfg = PHPickerConfiguration()
                cfg.filter = .any(of: [.images, .videos])
                cfg.selectionLimit = target == nil ? 10 : 1
                let p = PHPickerViewController(configuration: cfg)
                let d = MediaPickerDelegate { [weak self] results in self?.handlePicked(results, replacing: target) }
                p.delegate = d
                objc_setAssociatedObject(p, &MediaPickerDelegate.key, d, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
                host.present(p, animated: true)
            case 1:
                guard UIImagePickerController.isSourceTypeAvailable(.camera) else { Toast.show(tr("ios.picker.no_camera"), .error); return }
                let p = UIImagePickerController()
                p.sourceType = .camera
                let d = CameraDelegate { [weak self] data in self?.uploadData(data, name: "Photo \(Int(Date().timeIntervalSince1970)).jpg", kind: "image", replacing: target) }
                p.delegate = d
                objc_setAssociatedObject(p, &CameraDelegate.key, d, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
                host.present(p, animated: true)
            default:
                pickFile(replacing: target)
            }
        }
    }

    func pickFile(replacing target: (String, [Int])? = nil) {
        guard let host else { return }
        let p = UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: true)
        p.allowsMultipleSelection = target == nil
        let d = DocPickerDelegate { [weak self] urls in
            guard let self else { return }
            for u in urls { self.uploadFileURL(u, kind: Self.kind(for: u), replacing: target) }
        }
        p.delegate = d
        objc_setAssociatedObject(p, &DocPickerDelegate.key, d, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        host.present(p, animated: true)
    }

    static func kind(for u: URL) -> String {
        guard let t = UTType(filenameExtension: u.pathExtension) else { return "file" }
        if t.conforms(to: .image) { return "image" }
        if t.conforms(to: .movie) || t.conforms(to: .video) { return "video" }
        if t.conforms(to: .audio) { return "audio" }
        return "file"
    }

    private func handlePicked(_ results: [PHPickerResult], replacing target: (String, [Int])?) {
        for r in results {
            let prov = r.itemProvider
            let type = prov.hasItemConformingToTypeIdentifier(UTType.movie.identifier) ? UTType.movie : UTType.image
            prov.loadFileRepresentation(forTypeIdentifier: type.identifier) { url, _ in
                guard let url else { return }
                // 回调结束后系统会删掉临时文件：先复制出来
                let dst = AppCore.tempDir.appendingPathComponent(UUID().uuidString + "-" + url.lastPathComponent)
                try? FileManager.default.copyItem(at: url, to: dst)
                DispatchQueue.main.async {
                    MainActor.assumeIsolated { self.uploadFileURL(dst, kind: type == .movie ? "video" : "image", replacing: target) }
                }
            }
        }
    }

    func uploadData(_ data: Data, name: String, kind: String, replacing target: (String, [Int])?) {
        guard let u = try? Attachments.temp(data, name: name) else { return }
        uploadFileURL(u, kind: kind, replacing: target)
    }

    func uploadFileURL(_ url: URL, kind: String, replacing target: (String, [Int])?) {
        guard let s = session else { return }
        Toast.show(tr("editor.uploading"))
        Task {
            do {
                let f = try await Attachments.upload(ws: s.wsID, url: url, pageID: pageID, name: url.lastPathComponent.replacingOccurrences(of: #"^[0-9A-F-]{36}-"#, with: "", options: .regularExpression))
                var attrs: JSON = ["src": JSON("lemon://file/" + f["id"].str)]
                switch kind {
                case "image":
                    if let w = f["width"].double { attrs["width"] = JSON(w) }
                    if let h = f["height"].double { attrs["height"] = JSON(h) }
                case "file":
                    attrs["name"] = f["name"]; attrs["size"] = f["size"]; attrs["mime"] = f["mime"]
                default:
                    attrs["title"] = f["name"]
                }
                if let (bid, path) = target {
                    setAttrs(blockID: bid, path: path, attrs: attrs)
                } else {
                    let type = kind == "file" ? "fileBlock" : kind
                    insertBlockLocally(["type": JSON(type), "attrs": attrs], after: focused?.blockID ?? blocks.last?.id, focus: false)
                }
            } catch { Toast.error(error) }
        }
    }

    // MARK: 评论

    func commentOnSelection() {
        guard let tv = focused, let host else { return }
        let r = tv.selectedRange
        guard r.length > 0 else { Toast.show(tr("ios.comment.select_text")); return }
        let quote = (tv.text as NSString).substring(with: r)
        let sel = selJSON(tv)
        let bid = tv.blockID
        host.startComment(blockID: bid, quote: quote) { [weak self] threadID in
            Task { await self?.run("toggle_mark", args: ["mark": "comment", "attrs": ["threadId": JSON(threadID)], "on": true], ids: [bid], sel: sel) }
        }
    }

    /// 去掉被删除线程的批注标记。
    func removeComment(_ threadID: String) {
        for b in blocks where b.data.canonical().contains(threadID) {
            Task { await run("remove_comment", args: ["thread_id": JSON(threadID)], ids: [b.id], sel: ["kind": "blocks", "ids": [JSON(b.id)]]) }
        }
    }

    func revealComment(_ threadID: String) {
        if let b = blocks.first(where: { $0.data.canonical().contains(threadID) }) { scrollTo(block: b.id) }
    }

    func marksAtSelection() -> Set<String> {
        guard let tv = focused, tv.isFirstResponder else { return [] }
        let loc = tv.selectedRange.length > 0 ? tv.selectedRange.location : max(0, tv.selectedRange.location - 1)
        guard loc < tv.attributedText.length else { return [] }
        return Set(((tv.attributedText.attribute(.lnMarks, at: loc, effectiveRange: nil) as? MarksBox)?.marks ?? []).map(\.type))
    }

    // MARK: 在线状态与协作者光标（§9.5）

    private func sendPresenceForFocus() {
        guard let tv = focused, tv.isFirstResponder else { return }
        let (a, h) = tv.anchorHead
        sendPresence(["block": JSON(tv.blockID), "leaf": JSON(tv.leaf), "anchor": JSON(a), "head": JSON(h),
                      "name": JSON(session?.me?.displayName ?? ""), "color": JSON(RGBA(C.accent).hex)])
    }

    private func sendPresence(_ state: JSON?) {
        lastPresenceSent = Date()
        session?.send("presence", ["page": JSON(pageID), "state": state ?? .null])
    }

    private func receivePresence(_ d: JSON) {
        guard d["page"].str == pageID || d["page_id"].str == pageID else { return }
        let conn = d["conn"].string ?? d["conn_id"].string ?? d["user"]["id"].str
        let st = d["state"]
        if st.isNull {
            presence[conn] = nil
        } else {
            let name = st["name"].string ?? d["user"]["display_name"].str
            let color = UIColor(hex: st["color"].string ?? d["user"]["color"].str) ?? C.accent
            presence[conn] = (name, color, st["block"].str, st["anchor"].intValue, st["head"].intValue, st["leaf"].intValue, Date())
        }
        refreshCursors()
    }

    private func expirePresence() {
        let before = presence.count
        presence = presence.filter { Date().timeIntervalSince($0.value.at) < 30 }
        if presence.count != before { refreshCursors() }
    }

    private func refreshCursors() {
        for c in tableView.visibleCells.compactMap({ $0 as? BlockCell }) {
            for tv in c.leafViews.values { showCursors(in: tv) }
        }
        presenceChanged.emit(presence.map { ($0.key, $0.value.name, $0.value.color) })
    }

    private func showCursors(in tv: LeafTextView) {
        let list = presence.values.filter { $0.block == tv.blockID && $0.leaf == tv.leaf }.map { (name: $0.name, color: $0.color, anchor: $0.anchor, head: $0.head) }
        tv.showCursors(list)
    }

    func jumpToCollaborator(_ conn: String) {
        guard let p = presence[conn] else { return }
        scrollTo(block: p.block)
    }

    // MARK: 拖动排序（§11：拖动块）

    func tableView(_ tableView: UITableView, itemsForBeginning session: UIDragSession, at indexPath: IndexPath) -> [UIDragItem] {
        guard editable, indexPath.section == 1, let c = tableView.cellForRow(at: indexPath) as? BlockCell,
              c.isInHandle(session.location(in: c)) else { return [] }
        let item = UIDragItem(itemProvider: NSItemProvider(object: DocModel.plainText(blocks[indexPath.row].data) as NSString))
        item.localObject = blocks[indexPath.row].id
        return [item]
    }

    func tableView(_ tableView: UITableView, dropSessionDidUpdate session: UIDropSession, withDestinationIndexPath dest: IndexPath?) -> UITableViewDropProposal {
        guard session.localDragSession != nil, let dest, dest.section == 1 else { return UITableViewDropProposal(operation: .cancel) }
        return UITableViewDropProposal(operation: .move, intent: .insertAtDestinationIndexPath)
    }

    func tableView(_ tableView: UITableView, performDropWith coordinator: UITableViewDropCoordinator) {
        guard let id = coordinator.session.localDragSession?.items.first?.localObject as? String, let dest = coordinator.destinationIndexPath, dest.section == 1 else { return }
        let target = dest.row
        let targetID = target < blocks.count ? blocks[target].id : blocks.last?.id
        Task {
            var ok = false
            if let tid = targetID, tid != id {
                ok = await run("move", args: ["target": JSON(tid), "position": JSON(target < blocks.count ? "before" : "after")], ids: [id], sel: ["kind": "blocks", "ids": [JSON(id)]])
            }
            if !ok { localMove(id, to: target) }
        }
    }
}

extension Array {
    subscript(safe i: Int) -> Element? { i >= 0 && i < count ? self[i] : nil }
}

/// 隐藏的输入框：重载单元格时临时接住键盘（§11：替换文本时保持光标与输入法状态）。
final class KeyboardKeeper: UITextView {
    var accessory: UIView?
    override var inputAccessoryView: UIView? { get { accessory } set {} }
    func hold() { _ = becomeFirstResponder() }
    init() {
        super.init(frame: .zero, textContainer: nil)
        alpha = 0.01
        autocorrectionType = .no
    }
    required init?(coder: NSCoder) { fatalError() }
}

/// 打开中的页面编辑器（进入后台时统一提交，§19.2）。
enum PageSessionRegistry {
    private static var editors: [ObjectIdentifier: () -> EditorController?] = [:]

    static func register(_ e: EditorController) {
        editors[ObjectIdentifier(e)] = { [weak e] in e }
    }

    static func unregister(_ e: EditorController) { editors[ObjectIdentifier(e)] = nil }

    static func flushAll() {
        for f in editors.values { if let e = f() { Task { await e.flush() } } }
    }

    static var count: Int { editors.values.compactMap { $0() }.count }
}

final class MediaPickerDelegate: NSObject, PHPickerViewControllerDelegate {
    nonisolated(unsafe) static var key: UInt8 = 0
    let done: ([PHPickerResult]) -> Void
    init(_ done: @escaping ([PHPickerResult]) -> Void) { self.done = done }
    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        picker.dismiss(animated: true)
        done(results)
    }
}

final class CameraDelegate: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
    nonisolated(unsafe) static var key: UInt8 = 0
    let done: (Data) -> Void
    init(_ done: @escaping (Data) -> Void) { self.done = done }
    func imagePickerController(_ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
        picker.dismiss(animated: true)
        if let img = info[.originalImage] as? UIImage, let d = img.jpegData(compressionQuality: 0.88) { done(d) }
    }
    func imagePickerControllerDidCancel(_ picker: UIImagePickerController) { picker.dismiss(animated: true) }
}

final class DocPickerDelegate: NSObject, UIDocumentPickerDelegate {
    nonisolated(unsafe) static var key: UInt8 = 0
    let done: ([URL]) -> Void
    init(_ done: @escaping ([URL]) -> Void) { self.done = done }
    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) { done(urls) }
}
