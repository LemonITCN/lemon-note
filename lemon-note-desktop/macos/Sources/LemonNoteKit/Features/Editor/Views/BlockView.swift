import AppKit

/// 原子块的视图（图片、文件、公式、图……）：给定宽度测高，节点变了就更新。
@MainActor protocol AtomView: NSView {
    var node: JSON { get }
    func update(_ node: JSON)
    func height(forWidth w: CGFloat) -> CGFloat
    func setSelected(_ s: Bool)
    func releaseResources()
}

/// 编辑器给块视图的上下文。
@MainActor protocol BlockContext: AnyObject, LeafHost {
    var pageID: String { get }
    var editable: Bool { get }
    var fontFamily: String { get }
    var smallText: Bool { get }
    func blockChanged(_ b: BlockView, _ node: JSON, structural: Bool)
    func atomSelected(_ b: BlockView, path: [Int])
    func openPage(_ id: String, newTab: Bool)
    func requestRelayout(_ b: BlockView)
}

/// 一个顶层块（§14.5）：把节点树排成原生视图——每个文本块一个 LeafTextView，原子节点用各自的视图，
/// 列表符号、复选框、引用竖线、标注框底色、折叠三角、表格线由这里画。
final class BlockView: FlippedView {
    weak var ctx: BlockContext?
    private(set) var node: JSON
    var id: String { PM.id(node) }
    private(set) var leaves: [LeafTextView] = []
    private(set) var atoms: [(path: [Int], view: AtomView)] = []
    private var deco: [Deco] = []
    private var signature = ""
    private var measuredWidth: CGFloat = -1
    private(set) var measuredHeight: CGFloat = 0
    var isBlockSelected = false { didSet { needsDisplay = true } }
    var isFirst = false
    /// 列表序号起点（有序列表）
    private var hoverDeco: Int?

    enum DecoKind { case bullet(Int), number(String), checkbox(Bool, [Int]), quoteBar, calloutBG(NSColor), calloutIcon(String, [Int]), toggle(Bool, [Int]), codeBG, codeLang(String, [Int]), tableGrid([CGFloat], [CGFloat], Bool), divider, blockBG(NSColor), syncedOutline }
    struct Deco { var kind: DecoKind; var rect: NSRect }

    init(node: JSON, ctx: BlockContext) {
        self.node = node
        self.ctx = ctx
        super.init(frame: .zero)
        rebuild()
        ResourceCounter.shared.inc("block_view")
    }
    required init?(coder: NSCoder) { fatalError() }
    deinit {
        ResourceCounter.shared.dec("block_view")
        MainActor.assumeIsolated { leaves.forEach { $0.disposeTextSystem() } }
    }

    /// 节点结构签名：结构没变时只就地更新文本，正在编辑的文本视图不动（保持光标与输入法）。
    private static func signature(_ n: JSON) -> String {
        var parts: [String] = []
        func walk(_ x: JSON) {
            let t = x["type"].str
            if t == "text" || t == "hardBreak" || t == "mention" || t == "mathInline" { return }
            parts.append(t)
            if PM.textBlocks.contains(t) { return }
            if PM.atoms.contains(t) { return }
            parts.append("(")
            for c in PM.content(x) { walk(c) }
            parts.append(")")
        }
        walk(n)
        return parts.joined(separator: ",")
    }

    func update(_ n: JSON, force: Bool = false) {
        let old = node
        node = n
        let sig = Self.signature(n)
        if sig != signature || force {
            rebuild()
        } else {
            let paths = PM.leafPaths(n)
            let focused = window?.firstResponder as? LeafTextView
            for (i, v) in leaves.enumerated() where i < paths.count {
                let leaf = PM.get(n, paths[i])
                let oldLeaf = PM.get(old, paths[i])
                let st = style(for: leaf, path: paths[i])
                let styleChanged = leaf["attrs"] != oldLeaf["attrs"] || !(st.font == v.style.font)
                v.style = st
                v.strike = isCheckedTask(paths[i])
                if leaf != oldLeaf || styleChanged || focused !== v {
                    if focused === v && !styleChanged && v.inlineContent == PM.content(leaf) { continue }
                    let sel = v.selectedRange()
                    v.setInline(PM.content(leaf), code: PM.type(leaf) == "codeBlock" ? PM.plainText(leaf) : nil)
                    if focused === v { v.setSelectedRange(NSRange(location: min(sel.location, v.length), length: 0)) }
                }
            }
            for (path, a) in atoms { a.update(PM.get(n, path)) }
        }
        measuredWidth = -1
        needsLayout = true
        needsDisplay = true
    }

    private func isCheckedTask(_ leafPath: [Int]) -> Bool {
        guard leafPath.count >= 1 else { return false }
        let parent = PM.get(node, Array(leafPath.dropLast()))
        return PM.type(parent) == "taskItem" && parent["attrs"]["checked"].boolValue && leafPath.last == 0
    }

    func style(for leaf: JSON, path: [Int]) -> LeafStyle {
        var inherited: String?
        // 列表、引用等整体着色时，里面的段落跟着
        if let c = node["attrs"]["color"].string, !c.hasSuffix("_background") { inherited = c }
        return LeafStyle.make(for: leaf, block: node, family: ctx?.fontFamily ?? "default", small: ctx?.smallText ?? false, inheritedColor: inherited)
    }

    private func rebuild() {
        let focusedPath = (window?.firstResponder as? LeafTextView).flatMap { v in leaves.contains(v) ? (v.leafIndex, v.selectedRange()) : nil }
        leaves.forEach { $0.removeFromSuperview(); $0.host = nil; $0.disposeTextSystem() }
        atoms.forEach { $0.view.releaseResources(); $0.view.removeFromSuperview() }
        leaves.removeAll()
        atoms.removeAll()
        signature = Self.signature(node)
        let paths = PM.leafPaths(node)
        for (i, p) in paths.enumerated() {
            let leaf = PM.get(node, p)
            let v = LeafTextView(style: style(for: leaf, path: p))
            v.host = ctx
            v.leafIndex = i
            v.path = p
            v.blockID = id
            v.leafType = PM.type(leaf)
            if v.leafType == "codeBlock" { v.codeLanguage = leaf["attrs"]["language"].str; v.isContinuousSpellCheckingEnabled = false; v.isGrammarCheckingEnabled = false }
            v.strike = isCheckedTask(p)
            v.isEditable = ctx?.editable ?? false
            v.isSelectable = true
            v.placeholder = placeholder(for: leaf, path: p)
            v.setInline(PM.content(leaf), code: PM.type(leaf) == "codeBlock" ? PM.plainText(leaf) : nil)
            addSubview(v)
            leaves.append(v)
        }
        collectAtoms(node, [])
        measuredWidth = -1
        needsLayout = true
        if let (li, sel) = focusedPath, let v = leaves[safe: li] {
            v.placeCaret(at: sel.location, length: sel.length)
        }
    }

    private func placeholder(for leaf: JSON, path: [Int]) -> String {
        switch PM.type(leaf) {
        case "heading":
            let l = leaf["attrs"]["level"].int ?? 1
            return tr(l == 1 ? "editor.h1" : (l == 2 ? "editor.h2" : "editor.h3"))
        case "toggleTitle": return tr("editor.toggle")
        case "codeBlock": return ""
        default:
            if path.count >= 2 {
                let parent = PM.type(PM.get(node, Array(path.dropLast())))
                if parent == "listItem" || parent == "taskItem" { return tr("mac.editor.listPlaceholder") }
            }
            return tr("page.placeholder")
        }
    }

    private func collectAtoms(_ n: JSON, _ path: [Int]) {
        let t = PM.type(n)
        if PM.atoms.contains(t) {
            if let v = AtomFactory.make(n, block: self) {
                addSubview(v)
                atoms.append((path, v))
            }
            return
        }
        if PM.textBlocks.contains(t) { return }
        if t == "toggle", !(n["attrs"]["open"].bool ?? true) {
            // 收起的折叠块：只建标题（内容不建视图）
            return
        }
        for (i, c) in PM.content(n).enumerated() where c["type"].str != "text" { collectAtoms(c, path + [i]) }
    }

    func leaf(at path: [Int]) -> LeafTextView? { leaves.first { $0.path == path } }

    // MARK: 布局

    func height(forWidth w: CGFloat) -> CGFloat {
        if abs(w - measuredWidth) < 0.5 { return measuredHeight }
        deco.removeAll()
        // 收起的折叠块里的文本块照样建了视图（叶子编号要连续），没摆放的隐藏
        leaves.forEach { $0.isHidden = true }
        var h = place(node, path: [], x: 0, y: 0, w: w, depth: 0, listIndex: 0)
        let t = PM.type(node)
        // 标题上方的留白（第一个块不加）
        if !isFirst, t == "heading" || (t == "toggle" && node["attrs"]["level"].intValue > 0) {
            let l = t == "heading" ? (node["attrs"]["level"].int ?? 1) : node["attrs"]["level"].intValue
            let top: CGFloat = l == 1 ? 30 : (l == 2 ? 22 : 16)
            shiftAll(by: top)
            h += top
        }
        if t == "heading" { h += [4, 2, 1][max(0, min(2, (node["attrs"]["level"].int ?? 1) - 1))] }
        measuredWidth = w
        measuredHeight = ceil(h)
        return measuredHeight
    }

    private func shiftAll(by dy: CGFloat) {
        for v in leaves { v.frame.origin.y += dy }
        for a in atoms { a.view.frame.origin.y += dy }
        for i in deco.indices { deco[i].rect.origin.y += dy }
    }

    override func layout() {
        super.layout()
        _ = height(forWidth: bounds.width)
    }

    /// 摆放一个节点，返回高度。
    private func place(_ n: JSON, path: [Int], x: CGFloat, y: CGFloat, w: CGFloat, depth: Int, listIndex: Int) -> CGFloat {
        let t = PM.type(n)
        if PM.textBlocks.contains(t) {
            guard let v = leaf(at: path) else { return 0 }
            v.isHidden = false
            var lx = x, lw = w
            var bg: NSColor?
            if let c = n["attrs"]["color"].string, c.hasSuffix("_background"), path.isEmpty { bg = Palette.named(c); lx += 6; lw -= 12 }
            if t == "codeBlock" {
                let padT: CGFloat = 14 + 6, padX: CGFloat = 16
                let hh = v.height(forWidth: max(40, lw - padX * 2))
                v.frame = NSRect(x: lx + padX, y: y + padT, width: max(40, lw - padX * 2), height: hh)
                let total = hh + padT + 14
                deco.append(Deco(kind: .codeBG, rect: NSRect(x: x, y: y + 6, width: w, height: total - 6)))
                deco.append(Deco(kind: .codeLang(n["attrs"]["language"].str, path), rect: NSRect(x: x + w - 140, y: y + 8, width: 132, height: 18)))
                return total + 6
            }
            let hh = v.height(forWidth: max(20, lw))
            v.frame = NSRect(x: lx, y: y, width: max(20, lw), height: hh)
            if let bg { deco.append(Deco(kind: .blockBG(bg), rect: NSRect(x: x, y: y, width: w, height: hh))) }
            return hh
        }
        if PM.atoms.contains(t) {
            guard let a = atoms.first(where: { $0.path == path })?.view else { return 0 }
            let hh = a.height(forWidth: w)
            a.frame = NSRect(x: x, y: y, width: w, height: hh)
            return hh
        }
        let kids = PM.content(n)
        switch t {
        case "bulletList", "orderedList", "taskList":
            var yy = y
            let start = n["attrs"]["start"].int ?? 1
            for (i, item) in kids.enumerated() {
                let ip = path + [i]
                let markerW: CGFloat = t == "taskList" ? 26 : 24
                let firstLeafH = firstLineHeight(item, ip)
                let hh = place(item, path: ip, x: x + markerW, y: yy + 1, w: w - markerW, depth: depth + 1, listIndex: i)
                let mr = NSRect(x: x, y: yy + 1, width: markerW, height: firstLeafH)
                switch t {
                case "bulletList": deco.append(Deco(kind: .bullet(depth), rect: mr))
                case "orderedList": deco.append(Deco(kind: .number(Self.listNumber(start + i, depth: depth)), rect: mr))
                default: deco.append(Deco(kind: .checkbox(item["attrs"]["checked"].boolValue, ip), rect: mr))
                }
                yy += hh + 2
            }
            if let c = n["attrs"]["color"].string, c.hasSuffix("_background"), path.isEmpty, let bg = Palette.named(c) {
                deco.insert(Deco(kind: .blockBG(bg), rect: NSRect(x: x, y: y, width: w, height: yy - y)), at: 0)
            }
            return yy - y
        case "listItem", "taskItem", "column", "toggleBody", "syncedBlock":
            var yy = y
            for (i, c) in kids.enumerated() {
                let child = PM.type(c)
                // 列表项里的子列表直接排在下面（缩进由子列表的符号列提供）
                yy += place(c, path: path + [i], x: x, y: yy, w: w, depth: ["bulletList", "orderedList", "taskList"].contains(child) ? depth : depth, listIndex: i)
                if i < kids.count - 1 { yy += Theme.blockGap }
            }
            if t == "syncedBlock" { deco.append(Deco(kind: .syncedOutline, rect: NSRect(x: x - 6, y: y, width: w + 12, height: yy - y))) }
            return max(yy - y, t == "toggleBody" ? 0 : 1)
        case "blockquote":
            var yy = y + 4
            for (i, c) in kids.enumerated() { yy += place(c, path: path + [i], x: x + 17, y: yy, w: w - 17, depth: depth, listIndex: i); if i < kids.count - 1 { yy += Theme.blockGap } }
            deco.append(Deco(kind: .quoteBar, rect: NSRect(x: x + 1, y: y + 4, width: 3, height: yy - y - 4)))
            return yy - y + 4
        case "callout":
            let padT: CGFloat = 14, padL: CGFloat = 12, padR: CGFloat = 16
            let iconW: CGFloat = 22 + 10
            var yy = y + 4 + padT - Theme.blockPadding
            for (i, c) in kids.enumerated() { yy += place(c, path: path + [i], x: x + padL + iconW, y: yy, w: w - padL - padR - iconW, depth: depth, listIndex: i); if i < kids.count - 1 { yy += Theme.blockGap } }
            yy += padT - Theme.blockPadding
            let bgName = n["attrs"]["color"].string ?? "gray_background"
            let bg = Palette.named(bgName.hasSuffix("_background") ? bgName : bgName + "_background") ?? Palette.color("cb-gray")
            deco.insert(Deco(kind: .calloutBG(bg), rect: NSRect(x: x, y: y + 4, width: w, height: yy - y - 4)), at: 0)
            deco.append(Deco(kind: .calloutIcon(n["attrs"]["icon"].string ?? "lightbulb", path), rect: NSRect(x: x + padL, y: y + 4 + padT - 1, width: 22, height: 22)))
            return yy - y + 4
        case "toggle":
            let open = n["attrs"]["open"].bool ?? true
            var yy = y
            let titleH = kids.first.map { place($0, path: path + [0], x: x + 26, y: yy, w: w - 26, depth: depth, listIndex: 0) } ?? 24
            let lineH = leaf(at: path + [0])?.style.lineHeight ?? 24
            deco.append(Deco(kind: .toggle(open, path), rect: NSRect(x: x, y: yy + Theme.blockPadding + (lineH - 24) / 2, width: 24, height: 24)))
            yy += titleH
            if open, kids.count > 1 {
                yy += Theme.blockGap
                yy += place(kids[1], path: path + [1], x: x + 26, y: yy, w: w - 26, depth: depth, listIndex: 0)
            }
            return yy - y
        case "columns":
            let gap: CGFloat = 28
            let n0 = max(1, kids.count)
            let avail = w - gap * CGFloat(n0 - 1)
            var widths = kids.map { CGFloat($0["attrs"]["width"].double ?? (1.0 / Double(n0))) }
            let sum = widths.reduce(0, +)
            widths = widths.map { $0 / max(sum, 0.0001) * avail }
            var xx = x
            var maxH: CGFloat = 0
            for (i, c) in kids.enumerated() {
                maxH = max(maxH, place(c, path: path + [i], x: xx, y: y + 4, w: widths[i], depth: depth, listIndex: i))
                xx += widths[i] + gap
            }
            return maxH + 8
        case "table":
            return placeTable(n, path: path, x: x, y: y + 8, w: w) + 16
        default:
            var yy = y
            for (i, c) in kids.enumerated() where c["type"].str != "text" { yy += place(c, path: path + [i], x: x, y: yy, w: w, depth: depth, listIndex: i) }
            return yy - y
        }
    }

    private func placeTable(_ n: JSON, path: [Int], x: CGFloat, y: CGFloat, w: CGFloat) -> CGFloat {
        let rows = PM.content(n)
        let cols = rows.map { PM.content($0).count }.max() ?? 0
        guard cols > 0 else { return 0 }
        // 列宽：单元格 colwidth 优先，其余平分
        var widths = [CGFloat](repeating: 0, count: cols)
        if let first = rows.first {
            for (i, c) in PM.content(first).enumerated() where i < cols {
                if let cw = c["attrs"]["colwidth"].arrayValue.first?.double { widths[i] = CGFloat(cw) }
            }
        }
        let fixed = widths.reduce(0, +)
        let free = widths.filter { $0 == 0 }.count
        let fw = free > 0 ? max(60, (w - fixed) / CGFloat(free)) : 0
        widths = widths.map { $0 == 0 ? fw : $0 }
        let total = widths.reduce(0, +)
        if total > w { widths = widths.map { $0 * w / total } }
        var yy = y
        var rowYs: [CGFloat] = [y]
        var header = false
        for (ri, r) in rows.enumerated() {
            var xx = x
            var rowH: CGFloat = 0
            for (ci, c) in PM.content(r).enumerated() where ci < cols {
                if ri == 0 && PM.type(c) == "tableHeader" { header = true }
                var cy = yy + 6
                for (pi, p) in PM.content(c).enumerated() { cy += place(p, path: path + [ri, ci, pi], x: xx + 8, y: cy, w: widths[ci] - 16, depth: 0, listIndex: pi) }
                rowH = max(rowH, cy - yy + 6)
                xx += widths[ci]
            }
            yy += max(rowH, 34)
            rowYs.append(yy)
        }
        var colXs: [CGFloat] = [x]
        for wd in widths { colXs.append(colXs.last! + wd) }
        deco.insert(Deco(kind: .tableGrid(colXs, rowYs, header), rect: NSRect(x: x, y: y, width: colXs.last! - x, height: yy - y)), at: 0)
        return yy - y
    }

    private func firstLineHeight(_ item: JSON, _ ip: [Int]) -> CGFloat {
        if let v = leaf(at: ip + [0]) { return v.style.lineHeight + Theme.blockPadding * 2 }
        return 24 + Theme.blockPadding * 2
    }

    static func listNumber(_ n: Int, depth: Int) -> String {
        switch depth % 3 {
        case 1:
            var s = ""
            var k = max(1, n)
            while k > 0 { k -= 1; s = String(UnicodeScalar(97 + k % 26)!) + s; k /= 26 }
            return s + "."
        case 2:
            let romans = [(1000, "m"), (900, "cm"), (500, "d"), (400, "cd"), (100, "c"), (90, "xc"), (50, "l"), (40, "xl"), (10, "x"), (9, "ix"), (5, "v"), (4, "iv"), (1, "i")]
            var k = max(1, n), s = ""
            for (v, r) in romans { while k >= v { s += r; k -= v } }
            return s + "."
        default: return "\(n)."
        }
    }

    // MARK: 绘制装饰

    override func draw(_ dirtyRect: NSRect) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        if isBlockSelected {
            Palette.color("accent").withAlphaComponent(0.14).setFill()
            NSBezierPath(roundedRect: bounds.insetBy(dx: -4, dy: 0), xRadius: 4, yRadius: 4).fill()
        }
        let textCol = Palette.color("text")
        for (i, d) in deco.enumerated() {
            let r = d.rect
            switch d.kind {
            case .blockBG(let c):
                c.setFill(); NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill()
            case .calloutBG(let c):
                c.setFill(); NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6).fill()
            case .calloutIcon(let icon, _):
                if hoverDeco == i { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r.insetBy(dx: -2, dy: -2), xRadius: 4, yRadius: 4).fill() }
                PageIconView.drawIcon(icon, in: r, color: Palette.color("text-2"), ctx: ctx)
            case .codeBG:
                Palette.color("bg-sunken").setFill(); NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6).fill()
            case .codeLang(let lang, _):
                let a: [NSAttributedString.Key: Any] = [.font: Theme.font(11.5), .foregroundColor: Palette.color("text-3")]
                let s = (lang.isEmpty ? "Plain Text" : lang) as NSString
                let sz = s.size(withAttributes: a)
                s.draw(at: NSPoint(x: r.maxX - sz.width - 4, y: r.minY + 2), withAttributes: a)
            case .quoteBar:
                textCol.setFill(); NSRect(x: r.minX, y: r.minY + 2, width: 3, height: r.height - 4).fill()
            case .bullet(let depth):
                let cy = r.midY, cx = r.minX + 10
                let s: CGFloat = 5.5
                textCol.setFill(); textCol.setStroke()
                switch depth % 3 {
                case 0: NSBezierPath(ovalIn: NSRect(x: cx - s / 2, y: cy - s / 2, width: s, height: s)).fill()
                case 1: let p = NSBezierPath(ovalIn: NSRect(x: cx - s / 2, y: cy - s / 2, width: s, height: s)); p.lineWidth = 1.2; p.stroke()
                default: NSRect(x: cx - s / 2, y: cy - s / 2, width: s, height: s).fill()
                }
            case .number(let s):
                let f = Theme.contentFont(ctxSmall ? 14 : Theme.contentSize, family: self.ctx?.fontFamily ?? "default")
                let a: [NSAttributedString.Key: Any] = [.font: f, .foregroundColor: textCol]
                let sz = (s as NSString).size(withAttributes: a)
                (s as NSString).draw(at: NSPoint(x: r.minX + 20 - sz.width, y: r.midY - sz.height / 2), withAttributes: a)
            case .checkbox(let on, _):
                let b = NSRect(x: r.minX + 2, y: r.midY - 8, width: 16, height: 16)
                let p = NSBezierPath(roundedRect: b, xRadius: 3, yRadius: 3)
                if on {
                    Palette.color("accent").setFill(); p.fill()
                    Icons.draw("check", in: b.insetBy(dx: 2, dy: 2), color: .white, ctx: ctx, lineWidth: 2.4)
                } else {
                    (hoverDeco == i ? Palette.color("bg-hover") : Palette.color("bg")).setFill(); p.fill()
                    Palette.color("text-2").setStroke(); p.lineWidth = 1.3; p.stroke()
                }
            case .toggle(let open, _):
                if hoverDeco == i { Palette.color("bg-hover").setFill(); NSBezierPath(roundedRect: r, xRadius: 4, yRadius: 4).fill() }
                // 实心三角
                let c = CGPoint(x: r.midX, y: r.midY)
                let p = NSBezierPath()
                if open { p.move(to: NSPoint(x: c.x - 5, y: c.y - 2.5)); p.line(to: NSPoint(x: c.x + 5, y: c.y - 2.5)); p.line(to: NSPoint(x: c.x, y: c.y + 4)) } else {
                    p.move(to: NSPoint(x: c.x - 2.5, y: c.y - 5)); p.line(to: NSPoint(x: c.x - 2.5, y: c.y + 5)); p.line(to: NSPoint(x: c.x + 4, y: c.y))
                }
                p.close()
                Palette.color("text-2").setFill(); p.fill()
            case .tableGrid(let xs, let ys, let header):
                if header, ys.count > 1 { Palette.color("bg-soft").setFill(); NSRect(x: xs[0], y: ys[0], width: xs.last! - xs[0], height: ys[1] - ys[0]).fill() }
                Palette.color("border-strong").setFill()
                for x in xs { NSRect(x: x - 0.5, y: ys[0], width: 1, height: ys.last! - ys[0]).fill() }
                for y in ys { NSRect(x: xs[0], y: y - 0.5, width: xs.last! - xs[0], height: 1).fill() }
            case .divider:
                Palette.color("border-strong").setFill(); NSRect(x: r.minX, y: r.midY, width: r.width, height: 1).fill()
            case .syncedOutline:
                if hovering { Palette.color("c-orange").setStroke(); let p = NSBezierPath(roundedRect: r, xRadius: 6, yRadius: 6); p.lineWidth = 2; p.stroke() }
            }
        }
    }

    private var ctxSmall: Bool { ctx?.smallText ?? false }
    private var hovering = false

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        trackingAreas.forEach(removeTrackingArea)
        addTrackingArea(NSTrackingArea(rect: bounds, options: [.mouseMoved, .mouseEnteredAndExited, .activeInActiveApp, .inVisibleRect], owner: self))
    }
    override func mouseEntered(with event: NSEvent) { hovering = true; if deco.contains(where: { if case .syncedOutline = $0.kind { return true }; return false }) { needsDisplay = true } }
    override func mouseExited(with event: NSEvent) { hovering = false; hoverDeco = nil; needsDisplay = true }
    override func mouseMoved(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        let h = deco.firstIndex { d in
            switch d.kind { case .checkbox, .toggle, .calloutIcon: return d.rect.insetBy(dx: -2, dy: -2).contains(p); default: return false }
        }
        if h != hoverDeco { hoverDeco = h; needsDisplay = true }
    }

    override func mouseDown(with event: NSEvent) {
        let p = convert(event.locationInWindow, from: nil)
        for d in deco {
            switch d.kind {
            case .checkbox(let on, let path) where d.rect.contains(p) && (ctx?.editable ?? false):
                var item = PM.get(node, path)
                item = PM.setAttr(item, "checked", JSON(!on))
                let n = PM.set(node, path, item)
                update(n)
                ctx?.blockChanged(self, n, structural: false)
                return
            case .toggle(let open, let path) where d.rect.insetBy(dx: -2, dy: -2).contains(p):
                let n = PM.set(node, path, PM.setAttr(PM.get(node, path), "open", JSON(!open)))
                update(n)
                if ctx?.editable == true { ctx?.blockChanged(self, n, structural: true) }
                ctx?.requestRelayout(self)
                return
            case .calloutIcon(_, let path) where d.rect.insetBy(dx: -2, dy: -2).contains(p) && (ctx?.editable ?? false):
                IconPicker.show(from: self, rect: d.rect, removable: false) { [weak self] icon in
                    guard let self, let icon else { return }
                    let n = PM.set(self.node, path, PM.setAttr(PM.get(self.node, path), "icon", JSON(icon)))
                    self.update(n)
                    self.ctx?.blockChanged(self, n, structural: false)
                }
                return
            case .codeLang(_, let path) where d.rect.contains(p) && (ctx?.editable ?? false):
                CodeLanguageMenu.show(from: self, at: d.rect) { [weak self] lang in
                    guard let self else { return }
                    let n = PM.set(self.node, path, PM.setAttr(PM.get(self.node, path), "language", JSON(lang)))
                    self.update(n)
                    self.ctx?.blockChanged(self, n, structural: false)
                }
                return
            default: continue
            }
        }
        // 点在块的空白处：聚焦最近的文本块
        if let v = leaves.min(by: { abs($0.frame.midY - p.y) < abs($1.frame.midY - p.y) }), ctx?.editable == true {
            v.placeCaret(at: p.x < v.frame.minX ? 0 : v.length)
            return
        }
        super.mouseDown(with: event)
    }

    /// 原子节点被改（图片尺寸、公式源码……）。
    func atomChanged(_ view: AtomView, _ newNode: JSON) {
        guard let path = atoms.first(where: { $0.view === view })?.path else { return }
        let n = PM.set(node, path, newNode)
        node = n
        measuredWidth = -1
        ctx?.blockChanged(self, n, structural: false)
        ctx?.requestRelayout(self)
    }

    func atomResized() { measuredWidth = -1; ctx?.requestRelayout(self) }

    func releaseAll() {
        leaves.forEach { $0.host = nil; $0.removeFromSuperview(); $0.disposeTextSystem() }
        atoms.forEach { $0.view.releaseResources(); $0.view.removeFromSuperview() }
        leaves.removeAll()
        atoms.removeAll()
    }
}
