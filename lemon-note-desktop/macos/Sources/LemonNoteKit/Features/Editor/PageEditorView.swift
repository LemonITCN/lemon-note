import AppKit

/// 页面编辑器（§14.5）：虚拟化的纵向块列表（只为可见区域上下各多一屏建视图，块高度先估后测并缓存）、
/// 跨块选择转块选择、方向键跨块、按页面的撤销栈、全部编辑命令走 edit.apply、远端改动合并与输入法保护、协作者光标。
/// 它本身是页面滚动视图的文档视图：顶部是页面头（封面、图标、标题、属性），下面是块。
final class PageEditorView: FlippedView, BlockContext, NSMenuItemValidation {
    let pageID: String
    var editable: Bool { didSet { if oldValue != editable { views.values.forEach { $0.update($0.node, force: true) } } } }
    var fontFamily = "default" { didSet { if oldValue != fontFamily { relayoutAll(rebuild: true) } } }
    var smallText = false { didSet { if oldValue != smallText { relayoutAll(rebuild: true) } } }
    weak var page: PageViewController?

    private(set) var blocks: [BlockDoc] = []
    private var index: [String: Int] = [:]
    private var views: [String: BlockView] = [:]
    private var heights: [String: (CGFloat, CGFloat)] = [:] // id → (宽, 高)
    private var tops: [CGFloat] = []
    private var layoutDirty = true
    let sync: BlockSync
    var header: NSView? { didSet { oldValue?.removeFromSuperview(); if let h = header { addSubview(h) } } }
    var headerHeight: CGFloat = 0
    var contentX: CGFloat = 96
    var contentWidth: CGFloat = 708
    private var lastWidth: CGFloat = 0
    private(set) var selectedBlocks: [String] = [] { didSet { updateBlockSelection() } }
    private var selectionAnchor: String?
    private var selectedAtom: (String, [Int])?
    private var undoStack: [Snapshot] = []
    private var redoStack: [Snapshot] = []
    private var lastUndoKind = ""
    private var lastUndoTime: TimeInterval = 0
    private var busy = false
    private var queuedKeys: [NSEvent] = []
    private var deferredRemote: [String: JSON] = [:]
    let handle = BlockHandle()
    private var popup: EditorPopup?
    private var formatBar: FormatBar?
    private var presenceTimer: Task<Void, Never>?
    private var remoteCursors: [String: JSON] = [:]
    private var dropLine: NSRect?

    struct Snapshot { var blocks: [(String, JSON)]; var sel: JSON }

    init(pageID: String, blocks initial: [JSON], editable: Bool) {
        self.pageID = pageID
        self.editable = editable
        var docs: [BlockDoc] = []
        for b in initial {
            let id = b["id"].str
            var json = b["data"].isObject ? b["data"] : b
            if !id.isEmpty { json = PM.withID(json, id) } else { json = PM.ensureID(json) }
            docs.append(BlockDoc(id: PM.id(json), json: json, position: b["position"].str, version: b["version"].intValue, seq: b["seq"].intValue))
        }
        sync = BlockSync(pageID: pageID, initial: docs)
        super.init(frame: .zero)
        blocks = docs
        if blocks.isEmpty {
            let id = ULID.make()
            blocks = [BlockDoc(id: id, json: PM.paragraph([], id: id), position: "", version: 0, seq: 0)]
        }
        reindex()
        sync.current = { [weak self] in
            guard let self else { return [] }
            return self.blocks.filter { !self.isPlaceholderOnly($0) }
        }
        sync.onMerged = { [weak self] merged in self?.applyMerged(merged) }
        handle.editor = self
        handle.isHidden = true
        addSubview(handle)
        registerForDraggedTypes([SidebarView.pageType, .fileURL, BlockHandle.blockType])
        Workspaces.shared.event.on(self) { [weak self] msg in self?.remoteEvent(msg) }
        Workspaces.shared.subscribe("page:" + pageID)
        ResourceCounter.shared.inc("page_editor")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("page_editor") }

    /// 只有一个空段落的新页面：不提交这个占位段落（等用户真的输入）。
    private func isPlaceholderOnly(_ b: BlockDoc) -> Bool {
        blocks.count == 1 && sync.known.isEmpty && PM.type(b.json) == "paragraph" && Inline.length(PM.content(b.json)) == 0
    }

    func teardown() {
        presenceTimer?.cancel()
        Workspaces.shared.unsubscribe("page:" + pageID)
        Workspaces.shared.event.off(self)
        closePopup()
        formatBar?.dismiss()
        formatBar = nil
        sync.destroy()
        for (_, v) in views { v.releaseAll(); v.removeFromSuperview() }
        views.removeAll()
        BitmapCache.shared.releasePage(pageID)
        SceneCache.shared.clear()
        undoStack.removeAll()
        redoStack.removeAll()
    }

    func flush() async { await sync.flush() }

    private func reindex() {
        index.removeAll(keepingCapacity: true)
        for (i, b) in blocks.enumerated() { index[b.id] = i }
        layoutDirty = true
    }

    func json(of id: String) -> JSON? { index[id].map { blocks[$0].json } }

    // MARK: 布局与虚拟化

    private func estimate(_ b: BlockDoc, width: CGFloat) -> CGFloat {
        let t = PM.type(b.json)
        let size = smallText ? 14 : Theme.contentSize
        switch t {
        case "horizontalRule": return 29
        case "image": return b.json["attrs"]["src"].str.isEmpty ? 46 : min(width, CGFloat(b.json["attrs"]["width"].double ?? Double(width))) * 0.6 + 10
        case "whiteboard": return 300
        case "mindmap": return 240
        case "mermaid", "graphviz", "chart": return 260
        case "mathBlock": return 60
        case "childDatabase": return 320
        case "video": return width * 9 / 16 + 8
        case "bookmark": return 96
        case "childPage", "linkToPage", "fileBlock": return 32
        case "table": return CGFloat(PM.content(b.json).count) * 36 + 16
        default: break
        }
        let text = PM.allText(b.json)
        let leaves = max(1, PM.leafPaths(b.json).count)
        let perLine = max(10, width / (size * 0.75))
        var lines = 0
        for l in text.components(separatedBy: "\n") { lines += max(1, Int(ceil(Double(l.count) / Double(perLine)))) }
        lines = max(lines, leaves)
        let lh = t == "heading" ? size * 1.9 * 1.3 : (t == "codeBlock" ? 13.5 * 1.6 : size * 1.5)
        var h = CGFloat(lines) * lh + CGFloat(leaves) * (Theme.blockPadding * 2 + 2)
        if t == "codeBlock" { h += 40 }
        if t == "heading" { h += 26 }
        if t == "callout" { h += 30 }
        return ceil(h)
    }

    private func height(of b: BlockDoc) -> CGFloat {
        if let (w, h) = heights[b.id], abs(w - contentWidth) < 0.5 { return h }
        return estimate(b, width: contentWidth)
    }

    private func computeTops() {
        guard layoutDirty || tops.count != blocks.count + 1 else { return }
        tops = []
        tops.reserveCapacity(blocks.count + 1)
        var y = headerHeight
        for (i, b) in blocks.enumerated() {
            tops.append(y)
            y += height(of: b)
            if i < blocks.count - 1 { y += Theme.blockGap }
        }
        tops.append(y)
        layoutDirty = false
    }

    var contentHeight: CGFloat {
        computeTops()
        let visibleH = enclosingScrollView?.contentSize.height ?? 600
        return (tops.last ?? headerHeight) + max(120, visibleH * 0.3)
    }

    func setHeaderHeight(_ h: CGFloat) {
        guard abs(h - headerHeight) > 0.5 else { return }
        headerHeight = h
        layoutDirty = true
        refreshLayout()
    }

    /// 宽度变了或内容变了：重算总高、摆放可见块。
    func refreshLayout() {
        computeTops()
        applyContentHeight()
        updateVisible()
    }

    /// 按总高改文档高度；变矮（估高偏大的重内容块实测后）时把滚动位置夹回文档内，
    /// 否则视口会停在文档末尾之外，整屏空白（页尾只留三分之一屏）。
    private func applyContentHeight() {
        let h = contentHeight
        guard abs(frame.height - h) > 0.5 else { return }
        setFrameSize(NSSize(width: frame.width, height: h))
        if let sv = enclosingScrollView {
            let cv = sv.contentView
            let maxY = max(0, h - cv.bounds.height)
            if cv.bounds.minY > maxY + 0.5 {
                cv.scroll(to: NSPoint(x: cv.bounds.minX, y: maxY))
                sv.reflectScrolledClipView(cv)
            }
        }
    }

    /// 自测用：可见区里的块视图数、最后一个块的底边（文档坐标）与视口（§14.8 自测断言）
    func visibilityProbe() -> (visibleViews: Int, lastBottom: CGFloat, viewport: NSRect, lastHasView: Bool) {
        computeTops()
        let vis = enclosingScrollView?.documentVisibleRect ?? .zero
        let n = views.values.filter { $0.frame.intersects(vis) }.count
        let lastID = blocks.last?.id ?? ""
        return (n, tops.count >= 2 ? tops[tops.count - 1] : headerHeight, vis, views[lastID] != nil && views[lastID]!.frame.intersects(vis))
    }

    override func layout() {
        super.layout()
        if abs(bounds.width - lastWidth) > 0.5 { lastWidth = bounds.width; layoutDirty = true }
        header?.frame = NSRect(x: 0, y: 0, width: bounds.width, height: headerHeight)
        refreshLayout()
    }

    private func relayoutAll(rebuild: Bool) {
        heights.removeAll()
        layoutDirty = true
        if rebuild { for (_, v) in views { v.update(v.node, force: true) } }
        refreshLayout()
    }

    /// 视图回收：只保留可见区上下各一屏的块视图（正在编辑的块、选中的块保留）。
    func updateVisible() {
        guard let sv = enclosingScrollView, !blocks.isEmpty else { return }
        computeTops()
        let vis = sv.documentVisibleRect
        let margin = max(vis.height, 300)
        let lo = vis.minY - margin, hi = vis.maxY + margin
        var wanted = Set<String>()
        var a = 0, b = blocks.count
        while a < b { let m = (a + b) / 2; if tops[m + 1] < lo { a = m + 1 } else { b = m } }
        var i = a
        var changed = false
        while i < blocks.count, tops[i] <= hi {
            let blk = blocks[i]
            wanted.insert(blk.id)
            let v = views[blk.id] ?? makeView(blk)
            v.isFirst = i == 0
            let w = contentWidth
            let measured = v.height(forWidth: w)
            if heights[blk.id]?.1 != measured || heights[blk.id]?.0 != w {
                let old = height(of: blk)
                heights[blk.id] = (w, measured)
                if abs(old - measured) > 0.5 {
                    // 可见区上方的块变高 / 变矮：调整滚动位置，内容不跳
                    if tops[i] + old < vis.minY { sv.contentView.scroll(to: NSPoint(x: 0, y: max(0, sv.contentView.bounds.minY + measured - old))) }
                    layoutDirty = true
                    computeTops()
                    changed = true
                }
            }
            i += 1
        }
        let focusedBlock = (window?.firstResponder as? LeafTextView)?.blockID
        for (id, v) in views where !wanted.contains(id) && id != focusedBlock && !selectedBlocks.contains(id) {
            v.releaseAll()
            v.removeFromSuperview()
            views[id] = nil
        }
        for (id, v) in views {
            guard let i = index[id] else { continue }
            let f = NSRect(x: contentX, y: tops[i], width: contentWidth, height: height(of: blocks[i]))
            if v.frame != f { v.frame = f; v.needsLayout = true; v.needsDisplay = true }
        }
        if changed {
            let before = enclosingScrollView?.contentView.bounds.minY ?? 0
            applyContentHeight()
            // 夹回后可见范围变了：再摆一次，保证视口里有块
            if let now = enclosingScrollView?.contentView.bounds.minY, abs(now - before) > 0.5 { updateVisible(); return }
        }
        drawRemoteCursors()
    }

    private func makeView(_ b: BlockDoc) -> BlockView {
        let v = BlockView(node: b.json, ctx: self)
        v.isBlockSelected = selectedBlocks.contains(b.id)
        addSubview(v, positioned: .below, relativeTo: handle)
        views[b.id] = v
        return v
    }

    /// 确保某块有视图（可选滚到可见）。
    @discardableResult
    func ensureView(_ id: String, scroll: Bool = true) -> BlockView? {
        guard let i = index[id] else { return nil }
        computeTops()
        if scroll, let sv = enclosingScrollView {
            let vis = sv.documentVisibleRect
            let top = tops[i], bottom = tops[i] + height(of: blocks[i])
            if top < vis.minY + 20 || bottom > vis.maxY - 20 {
                let y = top < vis.minY + 20 ? top - 60 : bottom - vis.height + 80
                sv.contentView.scroll(to: NSPoint(x: 0, y: max(0, min(y, frame.height - vis.height))))
                sv.reflectScrolledClipView(sv.contentView)
            }
        }
        if views[id] == nil { _ = makeView(blocks[i]) }
        updateVisible()
        return views[id]
    }

    func requestRelayout(_ b: BlockView) {
        heights[b.id] = nil
        layoutDirty = true
        refreshLayout()
    }

    var visibleBlockViews: [BlockView] { Array(views.values) }

    // MARK: 模型修改

    private func blockIndex(_ v: LeafTextView) -> Int? { index[v.blockID] }

    func snapshot() -> Snapshot { Snapshot(blocks: blocks.map { ($0.id, $0.json) }, sel: currentSelection()) }

    /// 撤销记录：连续输入 500 ms 内合并为一步（§14.5）。
    private func recordUndo(_ kind: String) {
        let now = ProcessInfo.processInfo.systemUptime
        if kind == "typing" && lastUndoKind == "typing" && now - lastUndoTime < 0.5 { lastUndoTime = now; return }
        undoStack.append(snapshot())
        if undoStack.count > 200 { undoStack.removeFirst() }
        redoStack.removeAll()
        lastUndoKind = kind
        lastUndoTime = now
    }

    private func setBlock(_ id: String, json: JSON) {
        guard let i = index[id] else { return }
        blocks[i].json = json
        heights[id] = nil
        layoutDirty = true
    }

    /// 文本块内容变了（打字）。
    func leafChanged(_ v: LeafTextView) {
        guard let i = blockIndex(v), let bv = views[v.blockID] else { return }
        recordUndo("typing")
        let leaf = PM.get(blocks[i].json, v.path)
        let newLeaf = v.isCode ? PM.setInline(leaf, v.plainText.isEmpty ? [] : [PM.text(v.plainText)]) : PM.setInline(leaf, v.inlineContent)
        let n = PM.set(blocks[i].json, v.path, newLeaf)
        blocks[i].json = n
        bv.update(n)
        let old = heights[v.blockID]?.1
        heights[v.blockID] = nil
        let h = bv.height(forWidth: contentWidth)
        heights[v.blockID] = (contentWidth, h)
        if old != h { layoutDirty = true; refreshLayout() }
        sync.schedule()
        popup?.queryChanged()
        if !v.hasMarkedText(), let pending = deferredRemote.removeValue(forKey: v.blockID) { applyRemotePut(pending); refreshLayout() }
        sendPresenceSoon()
        page?.contentChanged()
    }

    func blockChanged(_ b: BlockView, _ node: JSON, structural: Bool) {
        recordUndo(structural ? "struct" : "attr")
        setBlock(b.id, json: node)
        refreshLayout()
        sync.schedule()
        page?.contentChanged()
    }

    // MARK: edit.apply

    func currentSelection() -> JSON {
        if !selectedBlocks.isEmpty { return ["kind": "blocks", "ids": JSON(selectedBlocks)] }
        if let v = window?.firstResponder as? LeafTextView, v.host === self {
            let r = v.selectedRange()
            return EditFallback.textSel(v.blockID, v.leafIndex, r.location, r.location + r.length)
        }
        if let (b, p) = selectedAtom { return ["kind": "node", "block": JSON(b), "path": .array(p.map { JSON($0) }), "leaf": 0] }
        return .null
    }

    /// 调用编辑语义，把结果应用到视图上并提交（§11）。
    @discardableResult
    func apply(_ cmd: String, args: JSON = [:], blockIDs: [String]? = nil, sel: JSON? = nil) async -> Bool {
        let s = sel ?? currentSelection()
        let ids = blockIDs ?? (s["kind"].str == "blocks" ? s["ids"].stringArray : [s["block"].str])
        let list = ids.compactMap { index[$0] }.sorted()
        guard let first = list.first, let last = list.last else { return false }
        var p: JSON = ["blocks": .array(list.map { blocks[$0].json }), "sel": s, "cmd": JSON(cmd), "args": args]
        if first > 0 { p["before"] = blocks[first - 1].json }
        if last + 1 < blocks.count { p["after"] = blocks[last + 1].json }
        let sentLeafText = (window?.firstResponder as? LeafTextView)?.string
        busy = true
        defer { busy = false; replayKeys() }
        let r: JSON
        do { r = try await Core.shared.call(cmd == "paste" ? "edit.paste" : "edit.apply", p) } catch {
            Toast.error(error, in: window)
            return false
        }
        if r["noop"].boolValue { return false }
        // 输入规则是异步问的：等结果期间用户又打了字，结果作废
        if cmd == "input", let v = window?.firstResponder as? LeafTextView, v.string != sentLeafText { return false }
        applyResult(r, replacing: list.map { blocks[$0].id }, before: first > 0 ? blocks[first - 1].id : nil, after: last + 1 < blocks.count ? blocks[last + 1].id : nil, undoKind: cmd)
        return true
    }

    /// 结果应用规则（§11.1）：返回的 blocks 整体替换窗口 before + blocks + after（按新顺序）；removed 里的删除。
    private func applyResult(_ r: JSON, replacing ids: [String], before: String?, after: String?, undoKind: String) {
        recordUndo(undoKind == "input" ? "typing" : "struct")
        let out = r["blocks"].arrayValue.map(PM.ensureID)
        let removed = Set(r["removed"].stringArray)
        var windowIDs = ids
        if let b = before { windowIDs.insert(b, at: 0) }
        if let a = after { windowIDs.append(a) }
        let windowSet = Set(windowIDs)
        let insertAt = windowIDs.compactMap { index[$0] }.min() ?? blocks.count
        let newDocs = out.map { b -> BlockDoc in
            let id = PM.id(b)
            if let old = index[id] { var d = blocks[old]; d.json = b; return d }
            return BlockDoc(id: id, json: b, position: "", version: 0, seq: 0)
        }
        let outIDs = Set(newDocs.map { $0.id })
        let keptBefore = blocks[..<min(insertAt, blocks.count)].filter { !windowSet.contains($0.id) && !removed.contains($0.id) && !outIDs.contains($0.id) }.count
        blocks.removeAll { windowSet.contains($0.id) || removed.contains($0.id) || outIDs.contains($0.id) }
        blocks.insert(contentsOf: newDocs, at: min(keptBefore, blocks.count))
        if blocks.isEmpty {
            let id = ULID.make()
            blocks = [BlockDoc(id: id, json: PM.paragraph([], id: id), position: "", version: 0, seq: 0)]
        }
        reindex()
        for id in windowSet.union(removed) where index[id] == nil {
            if let v = views.removeValue(forKey: id) { v.releaseAll(); v.removeFromSuperview() }
            heights[id] = nil
        }
        let changed = Set(r["changed"].array.map { $0.map { $0.str } } ?? newDocs.map { $0.id })
        for b in newDocs where changed.contains(b.id) || views[b.id]?.node != b.json { heights[b.id] = nil; views[b.id]?.update(b.json) }
        layoutDirty = true
        refreshLayout()
        sync.schedule(immediate: true)
        restoreSelection(r["sel"])
        for e in r["side_effects"].arrayValue { sideEffect(e) }
        page?.contentChanged()
    }

    func restoreSelection(_ s: JSON) {
        switch s["kind"].str {
        case "text":
            guard let bv = ensureView(s["block"].str) else { return }
            bv.layoutSubtreeIfNeeded()
            if let v = bv.leaves[safe: s["leaf"].intValue] {
                let a = s["anchor"].intValue, h = s["head"].intValue
                v.placeCaret(at: min(a, h), length: abs(h - a))
            }
            selectedBlocks = []
        case "blocks":
            selectedBlocks = s["ids"].stringArray
            window?.makeFirstResponder(self)
        case "node":
            selectAtom(s["block"].str, path: s["path"].arrayValue.map { $0.intValue })
            window?.makeFirstResponder(self)
            if s["edit"].boolValue, let a = views[s["block"].str]?.atoms.first?.view as? AtomBase { a.openEditor() }
        default: break
        }
    }

    // MARK: 副作用（§11.3 side_effects）

    private func nodeSel(_ e: JSON) -> JSON { ["kind": "node", "block": e["block"], "path": e["path"].isNull ? [] : e["path"]] }

    private func sideEffect(_ e: JSON) {
        let blockID = e["block"].str
        switch e["kind"].str {
        case "choose_file", "upload":
            let sel = e["leaf"].isNull ? nodeSel(e) : ["kind": "text", "block": e["block"], "leaf": e["leaf"], "anchor": 0, "head": 0]
            var path = e["file"]["path"].str
            if path.isEmpty {
                let p = NSOpenPanel()
                switch e["accept"].str {
                case "image": p.allow(extensions: ["png", "jpg", "jpeg", "gif", "webp", "heic", "svg", "bmp", "tiff"])
                case "video": p.allow(extensions: ["mp4", "mov", "m4v", "webm"])
                case "audio": p.allow(extensions: ["mp3", "m4a", "wav", "aac", "flac", "ogg"])
                default: break
                }
                guard p.runModal() == .OK, let u = p.url else { return }
                path = u.path
            }
            Task {
                do {
                    let f = try await API.upload(path, page: pageID)
                    var attrs: JSON = ["src": JSON("lemon://file/" + f["id"].str)]
                    let t = PM.type(PM.get(json(of: blockID) ?? .null, e["path"].arrayValue.map { $0.intValue }))
                    if t == "fileBlock" { attrs["name"] = f["name"]; attrs["size"] = f["size"]; attrs["mime"] = f["mime"] } else if t == "image" { attrs["alt"] = f["name"] } else { attrs["title"] = f["name"] }
                    await apply("set_attrs", args: ["attrs": attrs], blockIDs: [blockID], sel: sel)
                } catch { Toast.error(error, in: window) }
            }
        case "edit_node":
            if !e["range"].isNull, let v = (ensureView(blockID)?.leaves[safe: e["leaf"].intValue]) { editInlineMath(v, at: e["range"]["from"].intValue); return }
            if let bv = ensureView(blockID), let a = (bv.atoms.first { $0.path == e["path"].arrayValue.map { $0.intValue } } ?? bv.atoms.first)?.view as? AtomBase { a.openEditor() }
        case "open_slash":
            if let bv = ensureView(blockID), let v = bv.leaves[safe: e["leaf"].intValue] { leafTrigger(v, "/", at: e["range"]["from"].intValue) }
        case "open_picker":
            if e["picker"].str == "mention", let v = window?.firstResponder as? LeafTextView { showMentionPicker(v, trigger: "@", at: v.selectedRange().location); return }
            let sel = currentSelection()
            PagePicker.show(from: self, rect: rectForBlock(blockID.isEmpty ? (sel["block"].str) : blockID)) { [weak self] id in
                guard let self, let id else { return }
                Task { await self.apply("pick", args: ["kind": "link_to_page", "id": JSON(id), "title": JSON(Workspaces.shared.session?.meta(id)?.title ?? "")], sel: sel) }
            }
        case "create_page", "create_database":
            let sel = currentSelection()
            let then = e["then"]
            Task {
                guard let s = Workspaces.shared.session else { return }
                do {
                    if e["kind"].str == "create_page" {
                        let m = try await s.createPage(space: page?.spaceID, parent: pageID, title: e["title"].str)
                        let thenCmd = then.string ?? then["cmd"].string ?? "insert_block"
                        if thenCmd == "pick" { await apply("pick", args: ["kind": "page", "id": JSON(m.id), "title": JSON(m.title)], sel: sel) } else {
                            await apply("insert_block", args: ["node": PM.withID(PM.node("childPage", attrs: ["pageId": JSON(m.id)]), ULID.make())], sel: sel)
                            await sync.flush()
                            LemonNoteApp.delegate?.main?.workbench.openPage(m.id, focusTitle: true)
                        }
                    } else {
                        let r = try await s.createDatabase(space: page?.spaceID, parent: pageID, inline: true)
                        await apply("insert_block", args: ["node": PM.withID(PM.node("childDatabase", attrs: ["pageId": r["page"]["id"], "viewId": r["views"][0]["id"]]), ULID.make())], sel: sel)
                    }
                } catch { Toast.error(error, in: window) }
            }
        case "duplicate_page":
            Task {
                guard let s = Workspaces.shared.session, let m = try? await s.duplicate(e["page_id"].str) else { return }
                await apply("set_attrs", args: ["attrs": ["pageId": JSON(m.id)]], blockIDs: [blockID], sel: nodeSel(e))
            }
        case "move_to_page":
            let target = e["page_id"].str
            let moved = e["blocks"].arrayValue
            Task {
                // 追加到目标页面末尾（块操作接口）
                guard let r = try? await API.get("/api/pages/\(target)") else { return }
                var last = r["blocks"].arrayValue.last?["position"].string
                var ops: [JSON] = []
                for b in moved {
                    let pos = FracIdx.between(last, nil)
                    last = pos
                    ops.append(["op": "put", "id": JSON(PM.id(b)), "type": JSON(PM.type(b)), "data": b, "position": JSON(pos), "base_version": 0])
                }
                do { try await API.post("/api/pages/\(target)/ops", ["ops": .array(ops)]) } catch { Toast.error(error, in: window) }
            }
        default: break
        }
    }

    func updateAtomAttrs(_ blockID: String, _ kv: [String: JSON]) {
        guard let i = index[blockID] else { return }
        var n = blocks[i].json
        for (k, v) in kv { n = PM.setAttr(n, k, v) }
        setBlock(blockID, json: n)
        views[blockID]?.update(n)
        refreshLayout()
        sync.schedule(immediate: true)
    }

    private func rectForBlock(_ id: String) -> NSRect {
        computeTops()
        guard let i = index[id] else { return .zero }
        return NSRect(x: contentX, y: tops[i], width: 200, height: 30)
    }

    // MARK: LeafHost：结构性按键

    func leafCommand(_ v: LeafTextView, _ cmd: String, args: JSON) -> Bool {
        guard editable || cmd == "select_block" else { return false }
        switch cmd {
        case "select_block":
            selectionAnchor = v.blockID
            selectedBlocks = [v.blockID]
            window?.makeFirstResponder(self)
            return true
        case "edit_link":
            editLink(v)
            return true
        case "inline_math":
            Task { await apply("inline_math") }
            return true
        case "turn_into_key":
            Task { await apply("turn_into", args: ["type": args["key"]]) }
            return true
        case "set_text_color", "set_highlight":
            guard v.selectedRange().length > 0 else { return true }
            let c = args["color"].str
            Task { await apply("set_mark", args: ["mark": JSON(cmd == "set_highlight" ? "highlight" : "textColor"), "attrs": c.isEmpty ? .null : ["color": JSON(c)]]) }
            return true
        case "toggle_mark", "clear_format", "set_link":
            guard v.selectedRange().length > 0 else { return true }
            Task { await apply(cmd, args: args) }
            return true
        default:
            if cmd == "split", let p = popup { p.pick(); return true }
            if cmd == "backspace", let i = blockIndex(v), i == 0, v.path.isEmpty, PM.type(blocks[i].json) == "paragraph" {
                // 第一块行首退格：回到标题
                page?.focusTitle(atEnd: true)
                return true
            }
            Task {
                let ok = await apply(cmd, args: args)
                if !ok && cmd == "backspace" { _ = self.leafMove(v, direction: .left, extend: false, x: 0) }
            }
            return true
        }
    }

    // MARK: 跨块移动（§14.5）

    func leafMove(_ v: LeafTextView, direction: LeafTextView.Move, extend: Bool, x: CGFloat) -> Bool {
        guard let i = blockIndex(v) else { return false }
        if extend {
            // Shift+方向键越过块边界：转为块选择
            var sel = [v.blockID]
            if let t = blocks[safe: direction == .up ? i - 1 : i + 1] { sel.append(t.id) }
            selectionAnchor = v.blockID
            selectedBlocks = sel
            window?.makeFirstResponder(self)
            return true
        }
        let up = direction == .up || direction == .left
        if let bv = views[v.blockID], let t = bv.leaves[safe: v.leafIndex + (up ? -1 : 1)] {
            switch direction {
            case .left: t.placeCaret(at: t.length)
            case .right: t.placeCaret(at: 0)
            default: t.placeCaret(atX: t.convert(v.convert(NSPoint(x: x, y: 0), to: bv), from: bv).x, fromTop: !up)
            }
            return true
        }
        var k = i + (up ? -1 : 1)
        while k >= 0 && k < blocks.count {
            let id = blocks[k].id
            if PM.leafPaths(blocks[k].json).isEmpty {
                // 原子块：上下键选中它
                if direction == .up || direction == .down { selectAtom(id, path: []); window?.makeFirstResponder(self); return true }
                k += up ? -1 : 1
                continue
            }
            guard let tv = ensureView(id) else { return false }
            tv.layoutSubtreeIfNeeded()
            guard let t = up ? tv.leaves.last : tv.leaves.first else { return false }
            switch direction {
            case .left: t.placeCaret(at: t.length)
            case .right: t.placeCaret(at: 0)
            default:
                let gx = v.convert(NSPoint(x: x, y: 0), to: self).x
                t.placeCaret(atX: t.convert(NSPoint(x: gx, y: 0), from: self).x, fromTop: !up)
            }
            return true
        }
        return false
    }

    func leafSelectionChanged(_ v: LeafTextView) {
        if !selectedBlocks.isEmpty && window?.firstResponder === v { selectedBlocks = [] }
        sendPresenceSoon()
        updateFormatBar(v)
        page?.selectionChanged()
    }

    func leafFocus(_ v: LeafTextView) {
        if !selectedBlocks.isEmpty { selectedBlocks = [] }
        clearAtomSelection()
    }

    func leafKeyDown(_ v: LeafTextView, _ e: NSEvent) -> Bool {
        if busy { queuedKeys.append(e); return true }
        if let p = popup, p.handleKey(e) { return true }
        let mods = e.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if mods.contains(.command), e.charactersIgnoringModifiers?.lowercased() == "z" {
            if mods.contains(.shift) { redo(nil) } else { undo(nil) }
            return true
        }
        if mods.contains(.command), mods.contains(.shift), e.keyCode == 126 || e.keyCode == 125 {
            moveBlocks([v.blockID], by: e.keyCode == 126 ? -1 : 1)
            return true
        }
        return false
    }

    private func replayKeys() {
        let keys = queuedKeys
        queuedKeys.removeAll()
        for e in keys { window?.firstResponder?.keyDown(with: e) }
    }

    // MARK: 拖动选择 → 块选择

    func leafDragBegan(_ v: LeafTextView, event: NSEvent) -> Bool {
        guard let win = window else { return false }
        let startIdx = v.insertionIndex(at: v.convert(event.locationInWindow, from: nil))
        win.makeFirstResponder(v)
        v.setSelectedRange(NSRange(location: startIdx, length: 0))
        var blockMode = false
        let startBlock = v.blockID
        while let e = win.nextEvent(matching: [.leftMouseDragged, .leftMouseUp]) {
            if e.type == .leftMouseUp { break }
            autoscroll(with: e)
            let pDoc = convert(e.locationInWindow, from: nil)
            let pLeaf = v.convert(e.locationInWindow, from: nil)
            let overBlock = blockAt(y: pDoc.y)
            if let over = overBlock, over != startBlock {
                blockMode = true
                selectRange(from: startBlock, to: over)
                if win.firstResponder !== self { win.makeFirstResponder(self) }
                continue
            }
            if blockMode { selectedBlocks = []; blockMode = false; win.makeFirstResponder(v) }
            let cur = v.insertionIndex(at: pLeaf)
            v.setSelectedRange(NSRange(location: min(startIdx, cur), length: abs(cur - startIdx)), affinity: .downstream, stillSelecting: true)
        }
        if !blockMode { v.setSelectedRange(v.selectedRange()); updateFormatBar(v) }
        return true
    }

    func blockAt(y: CGFloat) -> String? {
        computeTops()
        guard !blocks.isEmpty else { return nil }
        if y < tops[0] { return blocks[0].id }
        var a = 0, b = blocks.count - 1
        while a < b { let m = (a + b + 1) / 2; if tops[m] <= y { a = m } else { b = m - 1 } }
        return blocks[a].id
    }

    private func selectRange(from a: String, to b: String) {
        guard let i = index[a], let j = index[b] else { return }
        selectionAnchor = a
        let ids = (min(i, j)...max(i, j)).map { blocks[$0].id }
        if ids != selectedBlocks { selectedBlocks = ids }
    }

    private func updateBlockSelection() {
        for (id, v) in views { v.isBlockSelected = selectedBlocks.contains(id) }
        if !selectedBlocks.isEmpty { formatBar?.dismiss(); formatBar = nil }
    }

    private func clearAtomSelection() {
        if let a = selectedAtom { views[a.0]?.atoms.forEach { $0.view.setSelected(false) } }
        selectedAtom = nil
    }

    private func selectAtom(_ blockID: String, path: [Int]) {
        clearAtomSelection()
        selectedAtom = (blockID, path)
        selectedBlocks = []
        if let bv = ensureView(blockID) { (bv.atoms.first { $0.path == path } ?? bv.atoms.first)?.view.setSelected(true) }
    }

    func atomSelected(_ b: BlockView, path: [Int]) {
        selectAtom(b.id, path: path)
        window?.makeFirstResponder(self)
    }

    // MARK: 块选择下的键盘（自己是第一响应者）

    override var acceptsFirstResponder: Bool { true }

    override func keyDown(with e: NSEvent) {
        let ids = !selectedBlocks.isEmpty ? selectedBlocks : (selectedAtom.map { [$0.0] } ?? [])
        guard !ids.isEmpty else { super.keyDown(with: e); return }
        let mods = e.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let cmd = mods.contains(.command)
        let shift = mods.contains(.shift)
        switch e.keyCode {
        case 51, 117: if editable { deleteBlocks(ids) }
        case 53: selectedBlocks = []; clearAtomSelection()
        case 36:
            // 回车：编辑块（文本块进光标，原子块打开编辑）
            if let id = ids.first, let bv = ensureView(id) {
                if let l = bv.leaves.last { selectedBlocks = []; l.placeCaret(at: l.length) } else if let a = bv.atoms.first?.view as? AtomBase { a.openEditor() }
            }
        case 126, 125:
            let up = e.keyCode == 126
            if cmd && shift { moveBlocks(ids, by: up ? -1 : 1); return }
            let idxs = ids.compactMap { index[$0] }
            guard let lo = idxs.min(), let hi = idxs.max() else { return }
            let next = max(0, min(blocks.count - 1, (up ? lo : hi) + (up ? -1 : 1)))
            if shift {
                selectRange(from: selectionAnchor ?? ids[0], to: blocks[next].id)
            } else {
                clearAtomSelection()
                if PM.leafPaths(blocks[next].json).isEmpty || selectedAtom == nil && !selectedBlocks.isEmpty {
                    selectionAnchor = blocks[next].id
                    selectedBlocks = [blocks[next].id]
                } else if let bv = ensureView(blocks[next].id), let l = up ? bv.leaves.last : bv.leaves.first {
                    l.placeCaret(at: up ? l.length : 0)
                    return
                }
            }
            ensureView(blocks[next].id)
        case 48: if editable { Task { await apply(shift ? "outdent" : "indent", blockIDs: ids) } }
        default:
            if cmd, let c = e.charactersIgnoringModifiers?.lowercased() {
                switch c {
                case "c": copyBlocks(ids, cut: false); return
                case "x": copyBlocks(ids, cut: true); return
                case "d": duplicateBlocks(nil); return
                case "a": selectedBlocks = blocks.map { $0.id }; return
                case "z": if shift { redo(nil) } else { undo(nil) }; return
                case "v": pasteBlocks(after: ids.last!); return
                default: break
                }
            }
            super.keyDown(with: e)
        }
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        selectedBlocks = []
        clearAtomSelection()
        computeTops()
        // 点在最后一块下方：聚焦最后一个空段落（或新建一个）
        if editable, p.y > (tops.last ?? 0), p.y > headerHeight {
            if let last = blocks.last, PM.type(last.json) == "paragraph", Inline.length(PM.content(last.json)) == 0 {
                ensureView(last.id)?.leaves.first?.placeCaret(at: 0)
            } else {
                insertParagraph(after: blocks.last?.id)
            }
            return
        }
        // 在块左右空白处按下拖动 = 框选块
        if p.y > headerHeight, p.x < contentX || p.x > contentX + contentWidth, let start = blockAt(y: p.y) {
            var moved = false
            while let e = window?.nextEvent(matching: [.leftMouseDragged, .leftMouseUp]) {
                if e.type == .leftMouseUp { break }
                moved = true
                autoscroll(with: e)
                if let over = blockAt(y: convert(e.locationInWindow, from: nil).y) { selectRange(from: start, to: over) }
            }
            if moved { window?.makeFirstResponder(self) }
            return
        }
        super.mouseDown(with: event)
    }

    func insertParagraph(after id: String?, text: String = "") {
        recordUndo("struct")
        let nid = ULID.make()
        let doc = BlockDoc(id: nid, json: PM.paragraph(text.isEmpty ? [] : [PM.text(text)], id: nid), position: "", version: 0, seq: 0)
        let at = id.flatMap { index[$0] }.map { $0 + 1 } ?? blocks.count
        blocks.insert(doc, at: at)
        reindex()
        refreshLayout()
        sync.schedule()
        if let v = ensureView(nid) { v.layoutSubtreeIfNeeded(); v.leaves.first?.placeCaret(at: (text as NSString).length) }
    }

    /// 在页面开头插入一个段落（标题里按回车）。
    func focusStart() {
        guard editable else { return }
        if let first = blocks.first, PM.type(first.json) == "paragraph", Inline.length(PM.content(first.json)) == 0 {
            ensureView(first.id)?.leaves.first?.placeCaret(at: 0)
            return
        }
        recordUndo("struct")
        let nid = ULID.make()
        blocks.insert(BlockDoc(id: nid, json: PM.paragraph([], id: nid), position: "", version: 0, seq: 0), at: 0)
        reindex()
        refreshLayout()
        sync.schedule()
        ensureView(nid)?.leaves.first?.placeCaret(at: 0)
    }

    func deleteBlocks(_ ids: [String]) {
        recordUndo("struct")
        let set = Set(ids)
        let first = ids.compactMap { index[$0] }.min() ?? 0
        blocks.removeAll { set.contains($0.id) }
        for id in ids { if let v = views.removeValue(forKey: id) { v.releaseAll(); v.removeFromSuperview() } }
        selectedBlocks = []
        selectedAtom = nil
        if blocks.isEmpty { reindex(); insertParagraph(after: nil); return }
        reindex()
        refreshLayout()
        sync.schedule(immediate: true)
        let target = blocks[max(0, min(blocks.count - 1, first - 1))]
        if let v = ensureView(target.id), let l = v.leaves.last { l.placeCaret(at: l.length) }
        page?.contentChanged()
    }

    func moveBlocks(_ ids: [String], by d: Int) {
        let idxs = ids.compactMap { index[$0] }.sorted()
        guard let lo = idxs.first, let hi = idxs.last else { return }
        let target = d < 0 ? lo - 1 : hi + 1
        guard target >= 0, target < blocks.count else { return }
        recordUndo("struct")
        let moving = Array(blocks[lo...hi])
        blocks.removeSubrange(lo...hi)
        blocks.insert(contentsOf: moving, at: d < 0 ? lo - 1 : lo + 1)
        reindex()
        refreshLayout()
        sync.schedule(immediate: true)
        ensureView(moving[0].id)
    }

    @objc func moveBlockUp(_ s: Any?) { moveBlocks(currentBlockIDs(), by: -1) }
    @objc func moveBlockDown(_ s: Any?) { moveBlocks(currentBlockIDs(), by: 1) }

    func moveBlocksViaCore(_ ids: [String], up: Bool) { Task { await apply(up ? "move_up" : "move_down", blockIDs: ids, sel: ["kind": "blocks", "ids": JSON(ids)]) } }

    @objc func duplicateBlocks(_ s: Any?) {
        let ids = currentBlockIDs()
        guard editable, !ids.isEmpty else { return }
        Task { await apply("duplicate", blockIDs: ids) }
    }

    func currentBlockIDs() -> [String] {
        if !selectedBlocks.isEmpty { return selectedBlocks }
        if let v = window?.firstResponder as? LeafTextView, v.host === self { return [v.blockID] }
        if let a = selectedAtom { return [a.0] }
        return []
    }

    // MARK: 复制粘贴（块选择下复制为 Markdown + 纯文本 + HTML，§14.5）

    func copyBlocks(_ ids: [String], cut: Bool) {
        let list = ids.compactMap { index[$0] }.sorted().map { blocks[$0].json }
        Task {
            let md = (try? await Core.shared.call("md.render", ["blocks": .array(list)]))?["text"].string ?? MarkdownLite.render(list)
            let pb = NSPasteboard.general
            pb.clearContents()
            pb.declareTypes([.string, .html, BlockHandle.blocksJSON], owner: nil)
            pb.setString(md, forType: .string)
            pb.setString(HTMLLite.render(list), forType: .html)
            pb.setString(JSON.array(list).encoded(), forType: BlockHandle.blocksJSON)
            if cut && editable { deleteBlocks(ids) }
        }
    }

    @objc func copyAsMarkdown(_ s: Any?) { copyBlocks(currentBlockIDs(), cut: false) }
    @objc func copy(_ s: Any?) { if !currentBlockIDs().isEmpty { copyBlocks(currentBlockIDs(), cut: false) } }
    @objc func cut(_ s: Any?) { if !currentBlockIDs().isEmpty { copyBlocks(currentBlockIDs(), cut: true) } }

    private func pasteBlocks(after id: String) {
        guard editable else { return }
        Task {
            let list = await clipboardBlocks()
            guard !list.isEmpty else { return }
            await apply("paste", args: ["blocks": .array(list)], blockIDs: [id], sel: ["kind": "blocks", "ids": [JSON(id)]])
        }
    }

    /// 剪贴板 → 块（本编辑器复制的块 JSON 优先，其次 Markdown / HTML 交给核心转换）。
    private func clipboardBlocks() async -> [JSON] {
        let pb = NSPasteboard.general
        if let s = pb.string(forType: BlockHandle.blocksJSON), let j = try? JSON.parse(s) { return j.arrayValue.map { EditFallback.reid($0) } }
        let text = pb.string(forType: .string) ?? ""
        var p: JSON = ["text": JSON(text)]
        if let html = pb.string(forType: .html) { p["html"] = JSON(html) }
        if let r = try? await Core.shared.call("md.parse", p), !r["blocks"].arrayValue.isEmpty {
            return r["blocks"].arrayValue.map { $0["data"].isObject ? $0["data"] : $0 }
        }
        return text.components(separatedBy: "\n\n").filter { !$0.isEmpty }.map { PM.paragraph(Inline.fromPlain($0), id: ULID.make()) }
    }

    func leafPaste(_ v: LeafTextView) -> Bool {
        guard editable else { return false }
        let pb = NSPasteboard.general
        if let urls = pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty {
            return leafDropFiles(v, urls)
        }
        if pb.string(forType: .string) == nil, let img = NSImage(pasteboard: pb), let tiff = img.tiffRepresentation,
           let rep = NSBitmapImageRep(data: tiff), let png = rep.representation(using: .png, properties: [:]) {
            let f = DateFormatter(); f.dateFormat = "yyyyMMddHHmmss"
            let path = NSTemporaryDirectory() + "Pasted image \(f.string(from: Date())).png"
            try? png.write(to: URL(fileURLWithPath: path))
            return leafDropFiles(v, [URL(fileURLWithPath: path)])
        }
        let text = pb.string(forType: .string) ?? ""
        let hasBlocks = pb.string(forType: BlockHandle.blocksJSON) != nil
        if v.isCode { v.insertText(text, replacementRange: v.selectedRange()); return true }
        // 单行纯文字：就地粘贴（输入法、撤销都自然）；选中文字时粘贴网址 = 加链接
        if !hasBlocks && !text.contains("\n") && !Self.looksLikeMarkdown(text) {
            if let u = URL(string: text), u.scheme?.hasPrefix("http") == true, v.selectedRange().length > 0 {
                Task { await apply("set_link", args: ["href": JSON(text)]) }
                return true
            }
            v.insertText(text, replacementRange: v.selectedRange())
            return true
        }
        let sel = currentSelection()
        Task {
            let list = await clipboardBlocks()
            if !list.isEmpty { await apply("paste", args: ["blocks": .array(list)], sel: sel) }
        }
        return true
    }

    static func looksLikeMarkdown(_ s: String) -> Bool {
        s.hasPrefix("#") || s.hasPrefix("- ") || s.hasPrefix("* ") || s.hasPrefix("> ") || s.hasPrefix("```") || s.range(of: "^\\d+\\. ", options: .regularExpression) != nil
    }

    /// 拖文件进来 / 粘贴文件：上传成附件，图片插图片块，音视频插媒体块，其余插文件块（§14.6）。
    func leafDropFiles(_ v: LeafTextView, _ urls: [URL]) -> Bool {
        guard editable else { return false }
        let sel = currentSelection()
        Task {
            var nodes: [JSON] = []
            for u in urls {
                do {
                    let f = try await API.upload(u.path, page: pageID)
                    nodes.append(Self.fileNode(f, ext: u.pathExtension))
                } catch { Toast.error(error, in: window) }
            }
            if !nodes.isEmpty { await apply("insert_block", args: ["nodes": .array(nodes)], sel: sel) }
        }
        return true
    }

    static func fileNode(_ f: JSON, ext: String) -> JSON {
        let src = JSON("lemon://file/" + f["id"].str)
        let e = ext.lowercased()
        if ["png", "jpg", "jpeg", "gif", "webp", "heic", "bmp", "tiff", "svg"].contains(e) { return PM.withID(PM.node("image", attrs: ["src": src, "alt": f["name"]]), ULID.make()) }
        if ["mp4", "mov", "m4v", "webm"].contains(e) { return PM.withID(PM.node("video", attrs: ["src": src, "title": f["name"]]), ULID.make()) }
        if ["mp3", "m4a", "wav", "aac", "flac", "ogg"].contains(e) { return PM.withID(PM.node("audio", attrs: ["src": src, "title": f["name"]]), ULID.make()) }
        return PM.withID(PM.node("fileBlock", attrs: ["src": src, "name": f["name"], "size": f["size"], "mime": f["mime"]]), ULID.make())
    }

    // MARK: 撤销 / 重做（界面持有，按页面；撤销结果同样经块操作接口提交，§14.5）

    @objc func undo(_ s: Any?) {
        guard editable, let snap = undoStack.popLast() else { NSSound.beep(); return }
        redoStack.append(snapshot())
        restore(snap)
    }

    @objc func redo(_ s: Any?) {
        guard editable, let snap = redoStack.popLast() else { NSSound.beep(); return }
        undoStack.append(snapshot())
        restore(snap)
    }

    private func restore(_ snap: Snapshot) {
        var docs: [BlockDoc] = []
        for (id, json) in snap.blocks {
            if let i = index[id] { var d = blocks[i]; d.json = json; docs.append(d) } else { docs.append(BlockDoc(id: id, json: json, position: "", version: 0, seq: 0)) }
        }
        let keep = Set(docs.map { $0.id })
        for (id, v) in views where !keep.contains(id) { v.releaseAll(); v.removeFromSuperview(); views[id] = nil }
        blocks = docs
        reindex()
        heights.removeAll()
        for (id, v) in views { if let i = index[id] { v.update(blocks[i].json) } }
        lastUndoKind = ""
        refreshLayout()
        sync.schedule(immediate: true)
        restoreSelection(snap.sel)
        page?.contentChanged()
    }

    var canUndo: Bool { !undoStack.isEmpty }

    func validateMenuItem(_ item: NSMenuItem) -> Bool {
        switch item.action {
        case #selector(undo(_:)): return editable && !undoStack.isEmpty
        case #selector(redo(_:)): return editable && !redoStack.isEmpty
        case #selector(copy(_:)), #selector(cut(_:)), #selector(copyAsMarkdown(_:)): return !currentBlockIDs().isEmpty
        default: return true
        }
    }

    // MARK: 远端改动（§11 最后一段）

    private func remoteEvent(_ msg: JSON) {
        let d = msg["data"]
        switch msg["type"].str {
        case "blocks":
            guard d["page_id"].str == pageID else { return }
            for op in d["ops"].arrayValue {
                if op["op"].str == "del" { applyRemoteDel(op["id"].str) } else { applyRemotePut(op) }
            }
            refreshLayout()
            page?.contentChanged()
        case "presence":
            let st = d["state"]
            guard d["page"].str == pageID || st["page"].str == pageID else { return }
            let who = d["conn"].string ?? d["user"]["id"].string ?? d["user_id"].str
            if st.isNull || d["left"].boolValue { remoteCursors[who] = nil } else { remoteCursors[who] = d }
            drawRemoteCursors()
            page?.updateCollaborators(remoteCursors)
        default: break
        }
    }

    private func applyRemotePut(_ op: JSON) {
        let id = op["id"].str
        let data = PM.withID(op["data"], id)
        // 正在组字的块：组字结束再替换（§11）
        if let v = window?.firstResponder as? LeafTextView, v.blockID == id, v.hasMarkedText() { deferredRemote[id] = op; return }
        if let i = index[id] {
            // 本地有未提交改动的块：跳过（提交时服务器做字符级合并，合并结果回来再替换）
            if sync.known[id] != nil && sync.isDirty(id, json: blocks[i].json) && sync.dirty { return }
            blocks[i].json = data
            blocks[i].version = op["version"].int ?? blocks[i].version
            blocks[i].seq = op["seq"].int ?? blocks[i].seq
        } else {
            blocks.append(BlockDoc(id: id, json: data, position: op["position"].str, version: op["version"].intValue, seq: op["seq"].intValue))
            reindex()
        }
        let pos = op["position"].string ?? sync.known[id]?.position ?? ""
        sync.acknowledge(id, json: data, position: pos, version: op["version"].intValue, seq: op["seq"].intValue)
        // 按位置重排（别人移动了块）
        if !pos.isEmpty, let i = index[id] {
            let b = blocks.remove(at: i)
            let at = blocks.firstIndex { (sync.known[$0.id]?.position ?? "~") > pos } ?? blocks.count
            blocks.insert(b, at: at)
            reindex()
        }
        heights[id] = nil
        layoutDirty = true
        views[id]?.update(data)
    }

    private func applyRemoteDel(_ id: String) {
        guard let i = index[id] else { return }
        if (window?.firstResponder as? LeafTextView)?.blockID == id { return }
        blocks.remove(at: i)
        reindex()
        sync.forget(id)
        if let v = views.removeValue(forKey: id) { v.releaseAll(); v.removeFromSuperview() }
    }

    /// 提交后服务器字符级合并的结果：替换（保持光标位置）。
    private func applyMerged(_ merged: [String: JSON]) {
        for (id, data) in merged {
            guard let i = index[id] else { continue }
            if let v = window?.firstResponder as? LeafTextView, v.blockID == id, v.hasMarkedText() { continue }
            blocks[i].json = PM.withID(data, id)
            heights[id] = nil
            views[id]?.update(blocks[i].json)
        }
        layoutDirty = true
        refreshLayout()
    }

    // MARK: 在线状态与协作者光标（§9.5）

    private func sendPresenceSoon() {
        presenceTimer?.cancel()
        presenceTimer = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: 200_000_000)
            guard let self, !Task.isCancelled else { return }
            self.sendPresence()
        }
    }

    func sendPresence() {
        var state: JSON = ["page": JSON(pageID)]
        if let v = window?.firstResponder as? LeafTextView, v.host === self, let i = index[v.blockID] {
            // anchor / head：块物化文本里的 UTF-16 偏移（文本块之间算一个换行，§14.9）
            var off = 0
            PM.forEachLeaf(blocks[i].json) { leaf, path in if path.lexicographicallyPrecedes(v.path) { off += Inline.length(PM.content(leaf)) + 1 } }
            let r = v.selectedRange()
            state["block"] = JSON(v.blockID)
            state["anchor"] = JSON(off + r.location)
            state["head"] = JSON(off + r.location + r.length)
        }
        state["name"] = JSON(Workspaces.shared.session?.user["display_name"].str ?? "")
        state["color"] = JSON(Presence.color(for: Workspaces.shared.session?.userID ?? ""))
        Workspaces.shared.send("presence", ["page": JSON(pageID), "state": state])
    }

    private func drawRemoteCursors() {
        guard !remoteCursors.isEmpty || views.values.contains(where: { $0.leaves.contains { !$0.remoteCursors.isEmpty } }) else { return }
        var byBlock: [String: [(NSColor, String, Int, Int)]] = [:]
        for (_, d) in remoteCursors {
            let st = d["state"]
            guard let b = st["block"].string else { continue }
            byBlock[b, default: []].append((NSColor(css: st["color"].str) ?? Palette.color("c-blue"), st["name"].str, st["anchor"].intValue, st["head"].intValue))
        }
        for (id, v) in views {
            let list = byBlock[id] ?? []
            var base = 0
            for leaf in v.leaves {
                let b0 = base
                leaf.remoteCursors = list.compactMap { c in
                    let a = min(c.2, c.3), h = max(c.2, c.3)
                    guard h >= b0, a <= b0 + leaf.length else { return nil }
                    let s = max(0, a - b0)
                    return (c.0, c.1, NSRange(location: s, length: max(0, min(leaf.length, h - b0) - s)))
                }
                base += leaf.length + 1
            }
        }
    }

    // MARK: 触发字符：斜杠菜单、提及、[[ 链接

    func leafTrigger(_ v: LeafTextView, _ trigger: String, at: Int) {
        guard editable else { return }
        switch trigger {
        case "/":
            guard v.leafType == "paragraph" || v.leafType == "heading" else { return }
            closePopup()
            let p = SlashMenu(editor: self, leaf: v, start: at)
            popup = p
            p.show(anchor: caretRect(v, at: at), in: v)
        case "@", "[[": showMentionPicker(v, trigger: trigger, at: at)
        default: break
        }
    }

    func closePopup() { popup?.close(); popup = nil }
    func popupClosed(_ p: EditorPopup) { if popup === p { popup = nil } }

    func caretRect(_ v: LeafTextView, at: Int) -> NSRect {
        guard let lm = v.layoutManager, let tc = v.textContainer else { return v.bounds }
        if v.length == 0 { return NSRect(x: v.textContainerOrigin.x, y: v.textContainerOrigin.y, width: 1, height: v.style.lineHeight) }
        let gi = lm.glyphIndexForCharacter(at: max(0, min(at, v.length - 1)))
        var r = lm.boundingRect(forGlyphRange: NSRange(location: gi, length: 1), in: tc)
        if at >= v.length { r.origin.x = r.maxX; r.size.width = 1 }
        return r.offsetBy(dx: v.textContainerOrigin.x, dy: v.textContainerOrigin.y)
    }

    func showMentionPicker(_ v: LeafTextView, trigger: String, at: Int) {
        closePopup()
        let p = MentionMenu(editor: self, leaf: v, start: at, trigger: trigger)
        popup = p
        p.show(anchor: caretRect(v, at: at), in: v)
    }

    // MARK: 链接、行内公式

    private func editLink(_ v: LeafTextView) {
        let r = v.selectedRange()
        guard r.length > 0 else { return }
        let current = v.textStorage?.attribute(.link, at: r.location, effectiveRange: nil).map { "\($0)" } ?? ""
        let sel = currentSelection()
        Task {
            guard let href = await Dialogs.prompt(tr("editor.link"), value: current, placeholder: tr("editor.linkPlaceholder"), in: window) else { return }
            await apply("set_link", args: ["href": JSON(href)], sel: sel)
        }
    }

    func editInlineMath(_ v: LeafTextView, at: Int) {
        guard at < v.length, let node = v.textStorage?.attribute(.lnNode, at: at, effectiveRange: nil) as? JSONBox else { return }
        let latex = node.value["attrs"]["latex"].str
        Task {
            guard let s = await Dialogs.prompt(tr("editor.inlineMath"), value: latex, placeholder: "x^2", in: window) else { return }
            let n: JSON = ["type": "mathInline", "attrs": ["latex": JSON(s)]]
            v.insertText(InlineRenderer.atom(n, style: v.style), replacementRange: NSRange(location: at, length: 1))
        }
    }

    // MARK: 点击：提及、链接、标签

    func leafAtomClicked(_ v: LeafTextView, _ node: JSON) {
        if node["type"].str == "mathInline" {
            guard editable, let ts = v.textStorage else { return }
            var found: Int?
            ts.enumerateAttribute(.lnNode, in: NSRange(location: 0, length: ts.length)) { val, r, stop in
                if (val as? JSONBox)?.value == node { found = r.location; stop.pointee = true }
            }
            if let i = found { editInlineMath(v, at: i) }
            return
        }
        let a = node["attrs"]
        if a["kind"].str == "page", !a["id"].str.isEmpty { openPage(a["id"].str, newTab: NSEvent.modifierFlags.contains(.command)) }
        if a["kind"].str == "date" { DailyLink.open(dateString: a["date"].str) }
    }

    func leafLinkClicked(_ v: LeafTextView, _ href: String) -> Bool {
        if href.hasPrefix("lemon://page/") {
            let parts = String(href.dropFirst("lemon://page/".count)).split(separator: "#").map(String.init)
            LemonNoteApp.delegate?.main?.workbench.openPage(parts[0], newTab: NSEvent.modifierFlags.contains(.command), block: parts.count > 1 ? parts[1] : nil)
            return true
        }
        if href.hasPrefix("lemon://unresolved/") {
            // 未解析链接：点击新建该页面（同 Obsidian）
            let raw = String(href.dropFirst("lemon://unresolved/".count))
            let title = (raw.removingPercentEncoding ?? raw).components(separatedBy: "|").first?.components(separatedBy: "#").first ?? ""
            Task {
                guard let s = Workspaces.shared.session, await Dialogs.confirm(tr("mac.link.createPage", ["title": title]), in: window) else { return }
                if let m = try? await s.createPage(space: page?.spaceID, title: (title as NSString).lastPathComponent) { openPage(m.id, newTab: false) }
            }
            return true
        }
        if href.hasPrefix("lemon://file/") {
            LemonNoteApp.delegate?.main?.workbench.openFile(String(href.dropFirst("lemon://file/".count)), name: "file", newTab: true)
            return true
        }
        if let u = URL(string: href) { NSWorkspace.shared.open(u); return true }
        return false
    }

    func leafTagClicked(_ v: LeafTextView, _ tag: String) {
        if let m = LemonNoteApp.delegate?.main { SearchPanel.show(in: m, query: "#" + tag) }
    }

    func openPage(_ id: String, newTab: Bool) {
        LemonNoteApp.delegate?.main?.workbench.openPage(id, newTab: newTab)
    }

    // MARK: 浮动格式栏

    private func updateFormatBar(_ v: LeafTextView) {
        let r = v.selectedRange()
        guard editable, r.length > 0, !v.isCode, NSEvent.pressedMouseButtons == 0, window?.firstResponder === v else { formatBar?.dismiss(); formatBar = nil; return }
        if formatBar == nil { formatBar = FormatBar(editor: self) }
        let rect = caretRect(v, at: r.location).union(caretRect(v, at: NSMaxRange(r) - 1))
        formatBar?.show(for: v, rect: rect)
    }

    func formatBarClosed(_ b: FormatBar) { if formatBar === b { formatBar = nil } }

    /// 右键菜单里编辑器自己的项（§14.6）。
    func contextItems(for v: LeafTextView) -> [NSMenuItem] {
        var items: [NSMenuItem] = []
        if v.selectedRange().length > 0 {
            items.append(menuItem(tr("comments.add"), icon: "comment") { [weak self] in self?.page?.addComment(from: v) })
            items.append(menuItem(tr("editor.addToChat"), icon: "assistant") { [weak self] in self?.addSelectionToChat(v) })
        }
        items.append(submenuItem(tr("editor.turnInto"), icon: "refresh", BlockMenu.turnIntoItems(editor: self, ids: [v.blockID])))
        items.append(menuItem(tr("editor.duplicateBlock"), icon: "duplicate") { [weak self] in Task { await self?.apply("duplicate", blockIDs: [v.blockID]) } })
        items.append(menuItem(tr("editor.deleteBlock"), icon: "trash") { [weak self] in self?.deleteBlocks([v.blockID]) })
        return items
    }

    func addSelectionToChat(_ v: LeafTextView) {
        let text = (v.string as NSString).substring(with: v.selectedRange())
        LemonNoteApp.delegate?.main?.addToChat(["kind": "selection", "id": JSON(v.blockID), "page_id": JSON(pageID), "block_ids": JSON([v.blockID]),
                                                "text": JSON(String(text.prefix(2000))), "title": JSON(page?.titleText ?? "")])
    }

    // MARK: 大纲、查找

    /// 标题列表（大纲、目录块）：(级别, 文字, 块 id)。
    func headings() -> [(Int, String, String)] { blocks.compactMap { b in PM.heading(b.json).map { ($0.0, $0.1, b.id) } } }

    func reveal(block id: String, flash: Bool) {
        guard let v = ensureView(id) else { return }
        if let sv = enclosingScrollView, let i = index[id] {
            computeTops()
            sv.contentView.scroll(to: NSPoint(x: 0, y: max(0, min(tops[i] - 80, frame.height - sv.contentSize.height))))
            sv.reflectScrolledClipView(sv.contentView)
            updateVisible()
        }
        if flash {
            v.isBlockSelected = true
            Task { @MainActor [weak v, weak self] in
                try? await Task.sleep(nanoseconds: 900_000_000)
                if !(self?.selectedBlocks.contains(id) ?? false) { v?.isBlockSelected = false }
            }
        }
    }

    /// 当前滚动位置对应的块（大纲高亮）。
    var topVisibleBlock: String? {
        guard let sv = enclosingScrollView else { return nil }
        return blockAt(y: sv.documentVisibleRect.minY + 40)
    }

    /// 全文查找（Cmd+F）：在全部块的文字里找，不只是可见的。
    func find(_ q: String, caseSensitive: Bool) -> [(String, Int, NSRange)] {
        guard !q.isEmpty else { return [] }
        var out: [(String, Int, NSRange)] = []
        let opts: NSString.CompareOptions = caseSensitive ? [] : [.caseInsensitive]
        for b in blocks {
            var li = 0
            PM.forEachLeaf(b.json) { leaf, _ in
                let text = (PM.type(leaf) == "codeBlock" ? PM.plainText(leaf) : Inline.flatText(PM.content(leaf))) as NSString
                var r = NSRange(location: 0, length: text.length)
                while r.length > 0 {
                    let f = text.range(of: q, options: opts, range: r)
                    if f.location == NSNotFound { break }
                    out.append((b.id, li, f))
                    r = NSRange(location: NSMaxRange(f), length: text.length - NSMaxRange(f))
                }
                li += 1
            }
        }
        return out
    }

    func showFindResults(_ all: [(String, Int, NSRange)], current: Int?) {
        for (_, v) in views { v.leaves.forEach { $0.findRanges = []; $0.findCurrent = nil } }
        if let c = current, let hit = all[safe: c] { reveal(block: hit.0, flash: false) }
        for (bid, li, r) in all { views[bid]?.leaves[safe: li]?.findRanges.append(r) }
        if let c = current, let (bid, li, r) = all[safe: c] { views[bid]?.leaves[safe: li]?.findCurrent = r }
    }

    /// 替换（文字层面；标记沿用替换位置的第一段）。
    func replace(_ hit: (String, Int, NSRange), with text: String) {
        guard let i = index[hit.0], let p = PM.leafPaths(blocks[i].json)[safe: hit.1] else { return }
        recordUndo("struct")
        let leaf = PM.get(blocks[i].json, p)
        let n: JSON
        if PM.type(leaf) == "codeBlock" {
            let s = (PM.plainText(leaf) as NSString).replacingCharacters(in: hit.2, with: text)
            n = PM.set(blocks[i].json, p, PM.setInline(leaf, s.isEmpty ? [] : [PM.text(s)]))
        } else {
            let marks = Inline.slice(PM.content(leaf), hit.2.location, hit.2.location + 1).first?["marks"].arrayValue ?? []
            n = PM.set(blocks[i].json, p, PM.setInline(leaf, Inline.replace(PM.content(leaf), hit.2.location, NSMaxRange(hit.2), with: text.isEmpty ? [] : [PM.text(text, marks: marks)])))
        }
        setBlock(hit.0, json: n)
        views[hit.0]?.update(n)
        refreshLayout()
        sync.schedule()
    }

    @objc func findNext(_ s: Any?) { page?.findStep(1) }
    @objc func findPrevious(_ s: Any?) { page?.findStep(-1) }

    // MARK: 块把手（悬停显示「+」与拖动把手，§14.3：18×24，在块左侧 −24 处）

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect], owner: self))
    }

    override func mouseMoved(with event: NSEvent) {
        guard editable, ClientSettings.shared.showHandles else { handle.isHidden = true; return }
        let p = convert(event.locationInWindow, from: nil)
        guard p.y > headerHeight, p.x > contentX - 70, p.x < contentX + contentWidth + 20, let id = blockAt(y: p.y), let i = index[id] else {
            if !handle.menuOpen { handle.isHidden = true }
            return
        }
        computeTops()
        var firstLine: CGFloat = 2
        if let bv = views[id], let l = bv.leaves.first { firstLine = l.frame.minY + Theme.blockPadding + (l.style.lineHeight - 24) / 2 }
        handle.frame = NSRect(x: contentX - 46, y: tops[i] + max(0, firstLine), width: 44, height: 24)
        handle.blockID = id
        handle.isHidden = false
    }

    override func mouseExited(with event: NSEvent) { if !handle.menuOpen { handle.isHidden = true } }

    /// 「+」：在下面插一个「/」段落并打开斜杠菜单（edit.apply add_below）。
    func addBelow(_ id: String) {
        Task { await apply("add_below", blockIDs: [id], sel: ["kind": "blocks", "ids": [JSON(id)]]) }
    }

    func blockMenu(_ id: String, from view: NSView) {
        let ids = selectedBlocks.contains(id) ? selectedBlocks : [id]
        selectedBlocks = ids
        handle.menuOpen = true
        BlockMenu.menu(editor: self, ids: ids).popUp(positioning: nil, at: NSPoint(x: 0, y: view.bounds.height + 2), in: view)
        handle.menuOpen = false
    }

    /// 拖动块：落点之前插入（§11：拖动块移动到某块前 / 后）。
    func dropBlocks(_ ids: [String], at y: CGFloat) {
        guard editable, let over = blockAt(y: y), let oi = index[over] else { return }
        computeTops()
        var target = y < tops[oi] + height(of: blocks[oi]) / 2 ? oi : oi + 1
        let moving = ids.compactMap { index[$0] }.sorted()
        guard let mf = moving.first, let ml = moving.last, !(target >= mf && target <= ml + 1) else { return }
        recordUndo("struct")
        let docs = moving.map { blocks[$0] }
        target -= moving.filter { $0 < target }.count
        blocks.removeAll { ids.contains($0.id) }
        blocks.insert(contentsOf: docs, at: max(0, min(target, blocks.count)))
        reindex()
        refreshLayout()
        sync.schedule(immediate: true)
    }

    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation { draggingUpdated(sender) }

    override func draggingUpdated(_ sender: NSDraggingInfo) -> NSDragOperation {
        guard editable else { return [] }
        let p = convert(sender.draggingLocation, from: nil)
        if let over = blockAt(y: p.y), let i = index[over] {
            computeTops()
            let h = height(of: blocks[i])
            let y = p.y < tops[i] + h / 2 ? tops[i] - 1 : tops[i] + h + 1
            dropLine = NSRect(x: contentX, y: y - 1.5, width: contentWidth, height: 3)
            needsDisplay = true
        }
        return sender.draggingPasteboard.types?.contains(BlockHandle.blockType) == true ? .move : .copy
    }

    override func draggingExited(_ sender: NSDraggingInfo?) { dropLine = nil; needsDisplay = true }

    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        dropLine = nil
        needsDisplay = true
        let pb = sender.draggingPasteboard
        let p = convert(sender.draggingLocation, from: nil)
        if let s = pb.string(forType: BlockHandle.blockType) { dropBlocks(s.components(separatedBy: ","), at: p.y); return true }
        if let pid = pb.string(forType: SidebarView.pageType), !pid.hasPrefix("file:"), let over = blockAt(y: p.y) {
            // 从页面树拖进来：插入页面链接块
            let node = PM.withID(PM.node("linkToPage", attrs: ["pageId": JSON(pid)]), ULID.make())
            Task { await apply("insert_block", args: ["node": node], blockIDs: [over], sel: ["kind": "blocks", "ids": [JSON(over)]]) }
            return true
        }
        if let urls = pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !urls.isEmpty,
           let over = blockAt(y: p.y), let bv = ensureView(over, scroll: false), let l = bv.leaves.last {
            return leafDropFiles(l, urls)
        }
        return false
    }

    override func draw(_ dirtyRect: NSRect) {
        if let r = dropLine {
            Palette.color("accent").withAlphaComponent(0.6).setFill()
            NSBezierPath(roundedRect: r, xRadius: 1.5, yRadius: 1.5).fill()
        }
    }
}

/// 协作者颜色（按用户 id 稳定取色）。
enum Presence {
    static let colors = ["#e5534b", "#2f6fde", "#2f8a5b", "#d9730d", "#7b5bd6", "#c94f8b", "#0f8b8d", "#b59a12"]
    static func color(for id: String) -> String {
        var h: UInt32 = 2166136261
        for b in id.utf8 { h = (h ^ UInt32(b)) &* 16777619 }
        return colors[Int(h % UInt32(colors.count))]
    }
}

/// 块 → 简单 HTML（复制时给别的程序用）。
enum HTMLLite {
    static func esc(_ s: String) -> String { s.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;").replacingOccurrences(of: ">", with: "&gt;") }
    static func inline(_ inl: [JSON]) -> String {
        inl.map { n in
            switch n["type"].str {
            case "text":
                var s = esc(n["text"].str)
                for m in n["marks"].arrayValue {
                    switch m["type"].str {
                    case "bold": s = "<strong>\(s)</strong>"
                    case "italic": s = "<em>\(s)</em>"
                    case "underline": s = "<u>\(s)</u>"
                    case "strike": s = "<s>\(s)</s>"
                    case "code": s = "<code>\(s)</code>"
                    case "link": s = "<a href=\"\(esc(m["attrs"]["href"].str))\">\(s)</a>"
                    default: break
                    }
                }
                return s
            case "hardBreak": return "<br>"
            default: return esc(n["attrs"]["label"].string ?? n["attrs"]["latex"].str)
            }
        }.joined()
    }
    static func render(_ blocks: [JSON]) -> String {
        blocks.map { b -> String in
            let c = PM.content(b)
            switch PM.type(b) {
            case "paragraph": return "<p>\(inline(c))</p>"
            case "heading": let l = b["attrs"]["level"].int ?? 1; return "<h\(l)>\(inline(c))</h\(l)>"
            case "bulletList", "taskList": return "<ul>" + c.map { "<li>" + render(PM.content($0)) + "</li>" }.joined() + "</ul>"
            case "orderedList": return "<ol>" + c.map { "<li>" + render(PM.content($0)) + "</li>" }.joined() + "</ol>"
            case "blockquote": return "<blockquote>\(render(c))</blockquote>"
            case "codeBlock": return "<pre><code>\(esc(PM.plainText(b)))</code></pre>"
            case "horizontalRule": return "<hr>"
            default: return render(c)
            }
        }.joined()
    }
}
