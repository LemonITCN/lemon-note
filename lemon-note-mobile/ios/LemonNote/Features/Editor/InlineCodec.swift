import LemonNoteShared
import UIKit

extension NSAttributedString.Key {
    /// 这一段文字的行内格式（spec §5.2 的 marks），往返无损
    static let lnMarks = NSAttributedString.Key("lnMarks")
    /// 行内原子节点（提及、行内公式）的完整 JSON
    static let lnNode = NSAttributedString.Key("lnNode")
}

/// 包一层让 JSON 能放进 NSAttributedString 的属性。
nonisolated final class JSONBox: NSObject {
    let value: JSON
    init(_ v: JSON) { value = v }
    override func isEqual(_ object: Any?) -> Bool { (object as? JSONBox)?.value == value }
    override var hash: Int { value.canonical().hashValue }
}

nonisolated final class MarksBox: NSObject {
    let marks: [Mark]
    init(_ m: [Mark]) { marks = m }
    override func isEqual(_ object: Any?) -> Bool {
        guard let o = object as? MarksBox else { return false }
        return Set(o.marks) == Set(marks)
    }
    override var hash: Int { Set(marks).hashValue }
}

/// 文字块的样式（正文、标题、代码、折叠标题），由节点类型与页面设置决定。
struct LeafStyle {
    var nodeType: String
    var level: Int = 0
    var small = false
    var family = "default"
    var blockColor: String?
    var align: String?
    var checkedDone = false

    var isCode: Bool { nodeType == "codeBlock" }

    var font: UIFont {
        let th = Theme.shared
        if isCode { return th.mono(th.bodySize(small: small) - 2) }
        if nodeType == "heading" || level > 0 {
            return th.content(th.headingSize(max(1, level)), weight: .semibold, family: family)
        }
        return th.content(th.bodySize(small: small), family: family)
    }

    var color: UIColor {
        if checkedDone { return C.text3 }
        if let c = blockColor, !c.hasSuffix("_background"), let bc = Theme.shared.blockColor(c) { return bc }
        return C.text
    }

    var paragraph: NSParagraphStyle {
        let p = NSMutableParagraphStyle()
        p.lineHeightMultiple = (nodeType == "heading" || level > 0) ? 1.15 : (isCode ? 1.2 : 1.32)
        switch align {
        case "center": p.alignment = .center
        case "right": p.alignment = .right
        default: p.alignment = .natural
        }
        return p
    }

    var baseAttributes: [NSAttributedString.Key: Any] {
        var a: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: color, .paragraphStyle: paragraph]
        if checkedDone { a[.strikethroughStyle] = NSUnderlineStyle.single.rawValue; a[.strikethroughColor] = C.text3 }
        return a
    }
}

/// 行内内容 ⇄ 富文本（§14.5：每个文字块一个原生文本视图，格式、提及、公式都在里面显示）。
/// 偏移一律是 UTF-16：原子节点占 1 个单位（附件字符），硬换行就是 \n。
enum InlineCodec {
    static func attributed(_ items: [InlineItem], style: LeafStyle, mathImages: [String: UIImage] = [:]) -> NSAttributedString {
        let out = NSMutableAttributedString()
        let base = style.baseAttributes
        for it in items {
            switch it {
            case .text(let s, let marks):
                var a = base
                apply(marks, to: &a, style: style)
                out.append(NSAttributedString(string: s, attributes: a))
            case .node(let n, let marks):
                if n["type"].str == "hardBreak" {
                    var a = base
                    apply(marks, to: &a, style: style)
                    a[.lnNode] = JSONBox(n)
                    out.append(NSAttributedString(string: "\n", attributes: a))
                    continue
                }
                var a = base
                apply(marks, to: &a, style: style)
                let att = NSTextAttachment()
                let font = (a[.font] as? UIFont) ?? style.font
                let img = pill(for: n, font: font, math: mathImages[n["attrs"]["latex"].str])
                att.image = img
                att.bounds = CGRect(x: 0, y: font.descender - 1, width: img.size.width, height: img.size.height)
                let s = NSMutableAttributedString(attachment: att)
                a[.lnNode] = JSONBox(n)
                s.addAttributes(a, range: NSRange(location: 0, length: s.length))
                out.append(s)
            }
        }
        return out
    }

    /// 格式 → 显示属性；原始格式另存在 lnMarks 里。
    static func apply(_ marks: [Mark], to a: inout [NSAttributedString.Key: Any], style: LeafStyle) {
        a[.lnMarks] = MarksBox(marks)
        guard !marks.isEmpty else { return }
        var font = (a[.font] as? UIFont) ?? style.font
        var traits = font.fontDescriptor.symbolicTraits
        for m in marks {
            switch m.type {
            case "bold": traits.insert(.traitBold)
            case "italic": traits.insert(.traitItalic)
            case "underline": a[.underlineStyle] = NSUnderlineStyle.single.rawValue
            case "strike": a[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
            case "code":
                font = Theme.shared.mono(font.pointSize * 0.88)
                a[.backgroundColor] = C.codeBg
                a[.foregroundColor] = C.codeText
            case "link":
                a[.underlineStyle] = NSUnderlineStyle.single.rawValue
                a[.underlineColor] = C.borderStrong
                let href = m.attrs["href"].str
                if href.hasPrefix("lemon://unresolved/") {
                    a[.foregroundColor] = C.text3
                    a[.underlineStyle] = NSUnderlineStyle.single.union(.patternDash).rawValue
                }
            case "textColor":
                if let c = Theme.shared.blockColor(m.attrs["color"].string ?? "gray") { a[.foregroundColor] = c }
            case "highlight":
                if let c = Theme.shared.blockColor((m.attrs["color"].string ?? "yellow") + "_background") { a[.backgroundColor] = c }
            case "subscript":
                font = font.withSize(font.pointSize * 0.75)
                a[.baselineOffset] = -font.pointSize * 0.25
            case "superscript":
                font = font.withSize(font.pointSize * 0.75)
                a[.baselineOffset] = font.pointSize * 0.45
            case "comment":
                a[.backgroundColor] = UIColor(red: 1, green: 0.83, blue: 0, alpha: 0.16)
                a[.underlineStyle] = NSUnderlineStyle.thick.rawValue
                a[.underlineColor] = UIColor(red: 1, green: 0.83, blue: 0, alpha: 0.6)
            default: break
            }
        }
        if traits != font.fontDescriptor.symbolicTraits, let d = font.fontDescriptor.withSymbolicTraits(traits) {
            font = UIFont(descriptor: d, size: font.pointSize)
        } else if traits.contains(.traitItalic), !font.fontDescriptor.symbolicTraits.contains(.traitItalic) {
            a[.obliqueness] = 0.18 // 中文字体没有斜体，用倾斜代替
        }
        a[.font] = font
    }

    /// 富文本 → 行内内容。code：代码块里的 \n 是普通字符。
    static func items(_ s: NSAttributedString, code: Bool) -> [InlineItem] {
        var out: [InlineItem] = []
        let ns = s.string as NSString
        s.enumerateAttributes(in: NSRange(location: 0, length: s.length), options: []) { attrs, range, _ in
            let marks = (attrs[.lnMarks] as? MarksBox)?.marks ?? []
            if let box = attrs[.lnNode] as? JSONBox {
                // 一个原子节点一个字符；连续的同一节点拆开
                for _ in 0..<range.length { out.append(.node(box.value, marks)) }
                return
            }
            if attrs[.attachment] != nil {
                return // 没有节点信息的附件（外部粘贴的图片字符）丢弃
            }
            let text = ns.substring(with: range)
            if code {
                out.append(.text(text, marks))
                return
            }
            var parts = text.components(separatedBy: "\n")
            let last = parts.removeLast()
            for p in parts {
                if !p.isEmpty { out.append(.text(p, marks)) }
                out.append(.node(["type": "hardBreak"], marks))
            }
            if !last.isEmpty { out.append(.text(last, marks)) }
        }
        return out
    }

    /// 光标处输入时沿用的属性：取光标前一个字符的格式，去掉不扩展的（链接、评论）和原子节点。
    static func typingAttributes(_ s: NSAttributedString, at loc: Int, style: LeafStyle) -> [NSAttributedString.Key: Any] {
        var a = style.baseAttributes
        guard loc > 0, loc <= s.length else { apply([], to: &a, style: style); return a }
        let prev = s.attributes(at: loc - 1, effectiveRange: nil)
        var marks = ((prev[.lnMarks] as? MarksBox)?.marks ?? []).filter { $0.extendsOnTyping }
        if prev[.lnNode] != nil { marks = marks.filter { $0.type != "code" } }
        apply(marks, to: &a, style: style)
        return a
    }

    // MARK: 提及与行内公式的胶囊图

    static func pill(for n: JSON, font: UIFont, math: UIImage?) -> UIImage {
        let attrs = n["attrs"]
        var text: String
        var icon: String?
        var color = C.text2
        switch n["type"].str {
        case "mathInline":
            if let math { return math }
            text = attrs["latex"].str
            color = C.text
        default:
            switch attrs["kind"].str {
            case "user":
                text = "@" + (attrs["label"].string ?? Session.current?.userName(attrs["id"].str) ?? "")
                color = C.accent
            case "date":
                text = attrs["label"].string ?? attrs["date"].str
                if let end = attrs["endDate"].string, !end.isEmpty { text += " → " + end }
                icon = "calendar"
            default:
                let pid = attrs["id"].str
                text = Session.current?.pages[pid]?.displayTitle ?? attrs["label"].string ?? tr("share.noAccessOrDeleted")
                icon = "page"
                color = C.text
            }
        }
        let f = font.withSize(font.pointSize * 0.94)
        let tw = (text as NSString).size(withAttributes: [.font: f]).width
        let iw: CGFloat = icon == nil ? 0 : f.pointSize + 3
        let size = CGSize(width: ceil(tw + iw + 8), height: ceil(f.lineHeight + 2))
        let r = UIGraphicsImageRenderer(size: size)
        return r.image { ctx in
            let rect = CGRect(origin: .zero, size: size)
            if n["type"].str == "mathInline" {
                C.codeBg.setFill()
            } else {
                C.bgHover.setFill()
            }
            UIBezierPath(roundedRect: rect, cornerRadius: 4).fill()
            if let icon {
                IconSet.shared.draw(icon, in: CGRect(x: 4, y: (size.height - f.pointSize) / 2, width: f.pointSize, height: f.pointSize), color: RGBA(C.text2), ctx: ctx.cgContext)
            }
            (text as NSString).draw(at: CGPoint(x: 4 + iw, y: 1), withAttributes: [.font: f, .foregroundColor: color, .underlineStyle: n["attrs"]["kind"].str == "page" ? NSUnderlineStyle.single.rawValue : 0])
        }
    }
}
