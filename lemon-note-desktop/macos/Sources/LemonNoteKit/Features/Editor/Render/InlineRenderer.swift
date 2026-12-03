import AppKit

extension NSAttributedString.Key {
    /// 这段文字的标记（JSON 数组，真源；显示属性由它算出）
    static let lnMarks = NSAttributedString.Key("lnMarks")
    /// 行内节点（提及、行内公式）的 JSON
    static let lnNode = NSAttributedString.Key("lnNode")
    /// 正文里的 #标签（只用于显示与点击，不进数据）
    static let lnTag = NSAttributedString.Key("lnTag")
    /// 未解析链接（lemon://unresolved/…，淡色虚线，点击可新建）
    static let lnUnresolved = NSAttributedString.Key("lnUnresolved")
}

/// 把 JSON 值装进对象（NSAttributedString 的属性值）。
nonisolated final class JSONBox: NSObject, @unchecked Sendable {
    let value: JSON
    init(_ v: JSON) { value = v }
    override func isEqual(_ object: Any?) -> Bool { (object as? JSONBox)?.value == value }
    override var hash: Int { value.encoded().hashValue }
}

/// 文本块的基础样式。
struct LeafStyle {
    var font: NSFont
    var color: NSColor
    var lineHeight: CGFloat
    var mono = false
    var strike = false
    var align: NSTextAlignment = .natural

    static func make(for leaf: JSON, block: JSON, family: String, small: Bool, inheritedColor: String? = nil) -> LeafStyle {
        let base = small ? 14 : Theme.contentSize
        var size = base
        var weight: NSFont.Weight = .regular
        var lh: CGFloat = 1.5
        var mono = false
        switch leaf["type"].str {
        case "heading":
            let level = leaf["attrs"]["level"].int ?? 1
            size = level == 1 ? 30 : (level == 2 ? 24 : 20)
            if small { size = (size * 0.875).rounded() }
            weight = Theme.headingWeight
            lh = 1.3
        case "toggleTitle":
            let level = block["attrs"]["level"].intValue
            if level > 0 { size = level == 1 ? 30 : (level == 2 ? 24 : 20); weight = Theme.headingWeight; lh = 1.3 }
        case "codeBlock":
            size = 13.5
            mono = true
            lh = 1.6
        default: break
        }
        let font = mono ? NSFont.monospacedSystemFont(ofSize: size, weight: .regular) : Theme.contentFont(size, weight: weight, family: family)
        var color = Palette.color("text")
        let c = leaf["attrs"]["color"].string ?? inheritedColor
        if let c, !c.hasSuffix("_background"), let nc = Palette.named(c) { color = nc }
        var st = LeafStyle(font: font, color: color, lineHeight: (size * lh).rounded(), mono: mono)
        switch leaf["attrs"]["textAlign"].str {
        case "center": st.align = .center
        case "right": st.align = .right
        default: break
        }
        return st
    }

    var paragraph: NSParagraphStyle {
        let p = NSMutableParagraphStyle()
        p.minimumLineHeight = lineHeight
        p.maximumLineHeight = lineHeight
        p.alignment = align
        p.lineBreakMode = .byWordWrapping
        if mono { p.tabStops = []; p.defaultTabInterval = font.maximumAdvancement.width * 2 }
        return p
    }

    var baselineOffset: CGFloat {
        let fh = font.ascender - font.descender
        return max(0, (lineHeight - fh) / 2)
    }

    var baseAttributes: [NSAttributedString.Key: Any] {
        [.font: font, .foregroundColor: color, .paragraphStyle: paragraph, .baselineOffset: baselineOffset]
    }
}

/// 行内 JSON ⇄ 富文本。标记的真源是 .lnMarks，显示属性每次按标记重新计算。
enum InlineRenderer {
    static func attributed(_ inl: [JSON], style: LeafStyle) -> NSMutableAttributedString {
        let out = NSMutableAttributedString()
        for n in inl {
            switch n["type"].str {
            case "text":
                let marks = n["marks"]
                var a = style.baseAttributes
                if !marks.arrayValue.isEmpty { a[.lnMarks] = JSONBox(marks) }
                apply(marks.arrayValue, to: &a, style: style)
                out.append(NSAttributedString(string: n["text"].str, attributes: a))
            case "hardBreak":
                out.append(NSAttributedString(string: "\n", attributes: style.baseAttributes))
            case "mention", "mathInline":
                out.append(atom(n, style: style))
            default:
                // 不认识的行内节点：保留为原子，不丢内容
                out.append(atom(n, style: style))
            }
        }
        if !style.mono { decorateTags(out, style: style) }
        return out
    }

    /// 由标记算显示属性。
    static func apply(_ marks: [JSON], to a: inout [NSAttributedString.Key: Any], style: LeafStyle) {
        var font = style.font
        var traits: NSFontDescriptor.SymbolicTraits = []
        for m in marks {
            switch m["type"].str {
            case "bold": traits.insert(.bold)
            case "italic": traits.insert(.italic)
            case "underline": a[.underlineStyle] = NSUnderlineStyle.single.rawValue
            case "strike": a[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
            case "code":
                font = NSFont.monospacedSystemFont(ofSize: (style.font.pointSize * 0.86).rounded(), weight: .regular)
                a[.backgroundColor] = Palette.color("code-bg")
                a[.foregroundColor] = Palette.color("code-text")
            case "link":
                let href = m["attrs"]["href"].str
                if href.hasPrefix("lemon://unresolved/") {
                    a[.lnUnresolved] = href
                    a[.foregroundColor] = Palette.color("text-3")
                    a[.underlineStyle] = NSUnderlineStyle.single.rawValue | NSUnderlineStyle.patternDash.rawValue
                } else {
                    a[.link] = href
                    a[.underlineStyle] = NSUnderlineStyle.single.rawValue
                    a[.underlineColor] = Palette.color("border-strong")
                }
            case "textColor": if let c = Palette.named(m["attrs"]["color"].string ?? "gray") { a[.foregroundColor] = c }
            case "highlight":
                let c = m["attrs"]["color"].string ?? "yellow"
                a[.backgroundColor] = Palette.named(c.hasSuffix("_background") ? c : c + "_background") ?? Palette.color("cb-yellow")
            case "subscript": a[.baselineOffset] = style.baselineOffset - 3; font = NSFont(descriptor: font.fontDescriptor, size: font.pointSize * 0.75) ?? font
            case "superscript": a[.baselineOffset] = style.baselineOffset + 6; font = NSFont(descriptor: font.fontDescriptor, size: font.pointSize * 0.75) ?? font
            case "comment":
                a[.underlineStyle] = NSUnderlineStyle.thick.rawValue
                a[.underlineColor] = Palette.color("c-yellow").withAlphaComponent(0.8)
                a[.backgroundColor] = Palette.color("cb-yellow").withAlphaComponent(0.6)
            default: break
            }
        }
        if !traits.isEmpty {
            var t = font.fontDescriptor.symbolicTraits
            t.formUnion(traits)
            if traits.contains(.bold), !style.mono {
                font = NSFont.systemFont(ofSize: font.pointSize, weight: .semibold).withTraits(t.subtracting(.bold)) ?? font
            } else {
                font = NSFont(descriptor: font.fontDescriptor.withSymbolicTraits(t), size: font.pointSize) ?? font
            }
            if traits.contains(.italic), !font.fontDescriptor.symbolicTraits.contains(.italic) { a[.obliqueness] = 0.18 }
        }
        a[.font] = font
    }

    static func atom(_ n: JSON, style: LeafStyle) -> NSAttributedString {
        let cell = InlineAtomCell(node: n, style: style)
        let att = NSTextAttachment()
        att.attachmentCell = cell
        let s = NSMutableAttributedString(attachment: att)
        var a = style.baseAttributes
        a[.lnNode] = JSONBox(n)
        a[.attachment] = att
        s.setAttributes(a, range: NSRange(location: 0, length: s.length))
        return s
    }

    /// 正文里的 #标签（§13.2 识别规则：# 后接非空白、非标点开头，可含 / - _ 与中日韩文字，纯数字不算）。
    static let tagRegex = try! NSRegularExpression(pattern: "(?<![\\p{L}\\p{N}_/&])#([\\p{L}\\p{N}_][\\p{L}\\p{N}_/\\-]*)", options: [])

    static func decorateTags(_ s: NSMutableAttributedString, style: LeafStyle) {
        let str = s.string
        for m in tagRegex.matches(in: str, range: NSRange(location: 0, length: (str as NSString).length)) {
            let tag = (str as NSString).substring(with: m.range(at: 1))
            if tag.allSatisfy({ $0.isNumber }) { continue }
            if s.attribute(.lnMarks, at: m.range.location, effectiveRange: nil).map({ ($0 as! JSONBox).value.arrayValue.contains { $0["type"].str == "code" } }) == true { continue }
            s.addAttributes([.lnTag: tag, .foregroundColor: Palette.color("accent"), .backgroundColor: Palette.color("accent-soft")], range: m.range)
        }
    }

    /// 富文本 → 行内 JSON（按 .lnMarks 分段，附件按 .lnNode 还原，\n 是 hardBreak）。
    static func inline(from s: NSAttributedString, codeBlock: Bool = false) -> [JSON] {
        if codeBlock {
            let t = s.string
            return t.isEmpty ? [] : [PM.text(t)]
        }
        var out: [JSON] = []
        let ns = s.string as NSString
        s.enumerateAttributes(in: NSRange(location: 0, length: s.length), options: []) { attrs, range, _ in
            if let node = attrs[.lnNode] as? JSONBox {
                for _ in 0..<range.length { out.append(node.value) }
                return
            }
            let marks = (attrs[.lnMarks] as? JSONBox)?.value.arrayValue ?? []
            let text = ns.substring(with: range)
            // 附件字符（U+FFFC）没有节点信息时丢掉
            let parts = text.replacingOccurrences(of: "\u{FFFC}", with: "").components(separatedBy: "\n")
            for (i, p) in parts.enumerated() {
                if i > 0 { out.append(["type": "hardBreak"]) }
                if !p.isEmpty { out.append(PM.text(p, marks: marks)) }
            }
        }
        return Inline.normalize(out)
    }

    /// 重新计算 [range] 的显示属性（打字后、改格式后）。
    static func restyle(_ storage: NSTextStorage, range: NSRange, style: LeafStyle) {
        guard range.length > 0, NSMaxRange(range) <= storage.length else { return }
        storage.beginEditing()
        storage.enumerateAttributes(in: range, options: []) { attrs, r, _ in
            if attrs[.lnNode] != nil { return }
            let marks = (attrs[.lnMarks] as? JSONBox)?.value.arrayValue ?? []
            var a = style.baseAttributes
            if !marks.isEmpty { a[.lnMarks] = attrs[.lnMarks] }
            apply(marks, to: &a, style: style)
            storage.setAttributes(a, range: r)
        }
        // 段落里的标签重新识别
        let para = (storage.string as NSString).paragraphRange(for: range)
        storage.removeAttribute(.lnTag, range: para)
        if !style.mono {
            let tmp = NSMutableAttributedString(attributedString: storage.attributedSubstring(from: para))
            decorateTags(tmp, style: style)
            tmp.enumerateAttribute(.lnTag, in: NSRange(location: 0, length: tmp.length)) { v, r, _ in
                if v != nil { storage.addAttributes([.lnTag: v!, .foregroundColor: Palette.color("accent"), .backgroundColor: Palette.color("accent-soft")], range: NSRange(location: para.location + r.location, length: r.length)) }
            }
        }
        storage.endEditing()
    }
}

extension NSFont {
    func withTraits(_ t: NSFontDescriptor.SymbolicTraits) -> NSFont? {
        if t.isEmpty { return self }
        return NSFont(descriptor: fontDescriptor.withSymbolicTraits(fontDescriptor.symbolicTraits.union(t)), size: pointSize)
    }
}

/// 行内原子（提及页面 / 用户 / 日期、行内公式）的绘制：Notion 式的小胶囊或公式图。
final class InlineAtomCell: NSTextAttachmentCell {
    let node: JSON
    let style: LeafStyle
    private var cachedSize: NSSize?
    /// 行内公式的绘制指令（核心 render.math 异步给）
    var scene: Scene? { didSet { cachedSize = nil } }
    weak var hostView: NSView?

    init(node: JSON, style: LeafStyle) {
        self.node = node
        self.style = style
        super.init()
        ResourceCounter.shared.inc("inline_atom")
    }
    required init(coder: NSCoder) { fatalError() }
    deinit { ResourceCounter.shared.dec("inline_atom") }

    var kind: String { node["type"].str == "mathInline" ? "math" : node["attrs"]["kind"].string ?? "page" }

    var label: String {
        let a = node["attrs"]
        switch kind {
        case "math": return a["latex"].str.isEmpty ? tr("editor.inlineMath") : a["latex"].str
        case "date": return a["endDate"].str.isEmpty ? Fmt.dateLabel(a["date"].str) : Fmt.dateLabel(a["date"].str) + " → " + Fmt.dateLabel(a["endDate"].str)
        case "user": return "@" + (a["label"].string ?? Users.name(a["id"].str))
        default:
            if a["id"].str.isEmpty { return tr("share.noAccess") }
            return Workspaces.shared.session?.meta(a["id"].str)?.displayTitle ?? (a["label"].string ?? a["title"].string ?? tr("common.untitled"))
        }
    }

    private var atomFont: NSFont { kind == "math" ? NSFont(name: "Times New Roman", size: style.font.pointSize) ?? style.font : (kind == "page" ? NSFont.systemFont(ofSize: style.font.pointSize, weight: .medium) : style.font) }

    nonisolated override func cellSize() -> NSSize { MainActor.assumeIsolated { mainCellSize() } }

    private func mainCellSize() -> NSSize {
        if let s = cachedSize { return s }
        var w: CGFloat
        if kind == "math", let sc = scene {
            w = sc.width
            let s = NSSize(width: w + 4, height: max(style.font.ascender - style.font.descender, sc.height))
            cachedSize = s
            return s
        }
        w = (label as NSString).size(withAttributes: [.font: atomFont]).width + 6
        if kind == "page" { w += style.font.pointSize + 2 }
        let s = NSSize(width: ceil(w), height: ceil(style.font.ascender - style.font.descender))
        cachedSize = s
        return s
    }

    nonisolated override func cellBaselineOffset() -> NSPoint { MainActor.assumeIsolated { NSPoint(x: 0, y: style.font.descender) } }

    nonisolated override func draw(withFrame cellFrame: NSRect, in controlView: NSView?) {
        MainActor.assumeIsolated { mainDraw(cellFrame, controlView) }
    }

    private func mainDraw(_ cellFrame: NSRect, _ controlView: NSView?) {
        guard let ctx = NSGraphicsContext.current?.cgContext else { return }
        let flipped = controlView?.isFlipped ?? true
        if kind == "math", let sc = scene {
            ctx.saveGState()
            if flipped { ctx.translateBy(x: cellFrame.minX + 2, y: cellFrame.minY + (cellFrame.height - sc.height) / 2) } else {
                ctx.translateBy(x: cellFrame.minX + 2, y: cellFrame.maxY - (cellFrame.height - sc.height) / 2); ctx.scaleBy(x: 1, y: -1)
            }
            sc.draw(in: ctx)
            ctx.restoreGState()
            return
        }
        var x = cellFrame.minX + 3
        let color: NSColor = kind == "page" ? (node["attrs"]["id"].str.isEmpty ? Palette.color("text-3") : style.color) : Palette.color("text-2")
        if kind == "page" {
            let sz = style.font.pointSize
            let icon = Workspaces.shared.session?.meta(node["attrs"]["id"].str)?.icon ?? ""
            let r = NSRect(x: x, y: cellFrame.midY - sz / 2 + (flipped ? 0 : 0), width: sz, height: sz)
            ctx.saveGState()
            if !flipped { ctx.translateBy(x: 0, y: r.midY * 2); ctx.scaleBy(x: 1, y: -1) }
            PageIconView.drawIcon(icon.isEmpty ? "page" : icon, in: r, color: Palette.color("text-2"), ctx: ctx)
            ctx.restoreGState()
            x += sz + 2
        }
        if kind == "math" {
            Palette.color("bg-hover").setFill()
            NSBezierPath(roundedRect: cellFrame.insetBy(dx: 1, dy: 1), xRadius: 3, yRadius: 3).fill()
        }
        var a: [NSAttributedString.Key: Any] = [.font: atomFont, .foregroundColor: color]
        if kind == "page" && !node["attrs"]["id"].str.isEmpty {
            a[.underlineStyle] = NSUnderlineStyle.single.rawValue
            a[.underlineColor] = Palette.color("border-strong")
        }
        let s = (label as NSString).size(withAttributes: a)
        (label as NSString).draw(at: NSPoint(x: x, y: cellFrame.midY - s.height / 2), withAttributes: a)
    }

    nonisolated override func wantsToTrackMouse() -> Bool { true }

    nonisolated override func trackMouse(with theEvent: NSEvent, in cellFrame: NSRect, of controlView: NSView?, untilMouseUp flag: Bool) -> Bool {
        MainActor.assumeIsolated { (controlView as? LeafTextView)?.atomClicked(node) }
        return true
    }
}

/// 日期、文件大小等的显示格式。
enum Fmt {
    static func dateLabel(_ s: String) -> String {
        let f = DateFormatter()
        f.dateFormat = s.count > 10 ? "yyyy-MM-dd'T'HH:mm" : "yyyy-MM-dd"
        guard let d = f.date(from: String(s.prefix(16))) else { return s }
        let o = DateFormatter()
        o.locale = Locale(identifier: L10n.lang == "en" ? "en_US" : "zh_CN")
        o.dateFormat = L10n.lang == "en" ? (s.count > 10 ? "MMM d, yyyy h:mm a" : "MMM d, yyyy") : (s.count > 10 ? "yyyy年M月d日 HH:mm" : "yyyy年M月d日")
        return o.string(from: d)
    }

    static func size(_ n: Double) -> String {
        if n <= 0 { return "" }
        if n < 1024 { return "\(Int(n)) B" }
        if n < 1024 * 1024 { return String(format: "%.1f KB", n / 1024) }
        if n < 1024 * 1024 * 1024 { return String(format: "%.1f MB", n / 1024 / 1024) }
        return String(format: "%.2f GB", n / 1024 / 1024 / 1024)
    }

    /// 相对时间（同网页版 formatRelative）。
    static func relative(_ ms: Double) -> String {
        guard ms > 0 else { return "" }
        let d = Date(timeIntervalSince1970: ms / 1000)
        let f = RelativeDateTimeFormatter()
        f.locale = Locale(identifier: L10n.lang == "en" ? "en_US" : "zh_CN")
        f.unitsStyle = .full
        if abs(d.timeIntervalSinceNow) < 60 { return L10n.lang == "en" ? "just now" : "刚刚" }
        return f.localizedString(for: d, relativeTo: Date())
    }

    /// 日期（按界面语言）
    static func date(_ ms: Double) -> String {
        guard ms > 0 else { return "" }
        let o = DateFormatter()
        o.locale = Locale(identifier: L10n.lang == "en" ? "en_US" : "zh_CN")
        o.dateFormat = L10n.lang == "en" ? "MMM d, yyyy" : "yyyy年M月d日"
        return o.string(from: Date(timeIntervalSince1970: ms / 1000))
    }

    static func time(_ ms: Double) -> String {
        guard ms > 0 else { return "" }
        let f = DateFormatter()
        f.dateFormat = "yyyy-MM-dd HH:mm"
        return f.string(from: Date(timeIntervalSince1970: ms / 1000))
    }
}

/// 用户名缓存（提及、评论、协作者）。
enum Users {
    nonisolated(unsafe) static var names: [String: String] = [:]
    nonisolated(unsafe) static var loaded = false
    static func name(_ id: String) -> String { names[id] ?? (id == Workspaces.shared.session?.userID ? Workspaces.shared.session?.user["display_name"].str ?? "" : "") }
    static func load() async {
        guard let r = try? await API.get("/api/users") else { return }
        for u in r["users"].arrayValue { names[u["id"].str] = u["display_name"].string ?? u["username"].str }
        loaded = true
    }
}
