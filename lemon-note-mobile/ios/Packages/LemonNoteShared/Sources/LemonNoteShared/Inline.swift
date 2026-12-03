import Foundation

/// 行内格式（spec §5.2 行内标记）。
public struct Mark: Equatable, Hashable, Sendable {
    public var type: String
    public var attrs: JSON

    public init(_ type: String, _ attrs: JSON = .null) {
        self.type = type
        self.attrs = attrs
    }

    public init(json: JSON) {
        self.init(json["type"].str, json["attrs"])
    }

    public var json: JSON {
        var o: JSON = ["type": JSON(type)]
        if case .object(let a) = attrs, !a.isEmpty { o["attrs"] = attrs }
        return o
    }

    public func hash(into h: inout Hasher) {
        h.combine(type)
        h.combine(attrs.canonical())
    }

    /// 标记的固定顺序（序列化时排序，比较内容是否变化不受顺序影响）。
    static let rank: [String: Int] = ["link": 0, "bold": 1, "italic": 2, "underline": 3, "strike": 4, "code": 5, "textColor": 6,
                                      "highlight": 7, "subscript": 8, "superscript": 9, "comment": 10]
    public static func sorted(_ marks: [Mark]) -> [Mark] {
        marks.sorted { (rank[$0.type] ?? 50, $0.type, $0.attrs.canonical()) < (rank[$1.type] ?? 50, $1.type, $1.attrs.canonical()) }
    }

    /// 在范围末尾继续输入时沿用的格式（§10.1：链接、评论不扩展）。
    public var extendsOnTyping: Bool { type != "link" && type != "comment" }
}

/// 行内内容的一段：文字（带格式）或行内原子节点（提及、行内公式、硬换行），原子节点占 1 个 UTF-16 单位。
public enum InlineItem: Equatable {
    case text(String, [Mark])
    case node(JSON, [Mark])

    public var length: Int {
        switch self {
        case .text(let s, _): return s.utf16.count
        case .node: return 1
        }
    }

    public var marks: [Mark] {
        switch self {
        case .text(_, let m), .node(_, let m): return m
        }
    }
}

public enum Inline {
    /// ProseMirror 行内 JSON → 段落表。
    public static func items(_ content: [JSON]) -> [InlineItem] {
        var out: [InlineItem] = []
        for n in content {
            let marks = n["marks"].arrayValue.map { Mark(json: $0) }
            if n["type"].str == "text" {
                let s = n["text"].str
                if s.isEmpty { continue }
                if case .text(let prev, let pm)? = out.last, pm == marks {
                    out[out.count - 1] = .text(prev + s, pm)
                } else {
                    out.append(.text(s, marks))
                }
            } else {
                out.append(.node(n, marks))
            }
        }
        return out
    }

    /// 段落表 → ProseMirror 行内 JSON（相邻同格式的文字合并，标记排好序）。
    public static func json(_ items: [InlineItem]) -> [JSON] {
        var out: [JSON] = []
        var pendingText = ""
        var pendingMarks: [Mark]? = nil
        func flush() {
            guard let m = pendingMarks, !pendingText.isEmpty else { pendingText = ""; pendingMarks = nil; return }
            var o: JSON = ["type": "text", "text": JSON(pendingText)]
            if !m.isEmpty { o["marks"] = .array(Mark.sorted(m).map { $0.json }) }
            out.append(o)
            pendingText = ""
            pendingMarks = nil
        }
        for it in items {
            switch it {
            case .text(let s, let m):
                if s.isEmpty { continue }
                if let pm = pendingMarks, Set(pm) == Set(m) { pendingText += s } else { flush(); pendingText = s; pendingMarks = m }
            case .node(var n, let m):
                flush()
                if !m.isEmpty { n["marks"] = .array(Mark.sorted(m).map { $0.json }) } else { n.remove("marks") }
                out.append(n)
            }
        }
        flush()
        return out
    }

    /// 纯文本（原子节点用 U+FFFC 占位，硬换行用 \n），长度与 UTF-16 偏移一一对应。
    public static func text(_ items: [InlineItem]) -> String {
        var s = ""
        for it in items {
            switch it {
            case .text(let t, _): s += t
            case .node(let n, _): s += n["type"].str == "hardBreak" ? "\n" : "\u{FFFC}"
            }
        }
        return s
    }

    public static func length(_ items: [InlineItem]) -> Int { items.reduce(0) { $0 + $1.length } }
}

/// 文本差异（公共前后缀），用于远端改动替换文字时映射光标、生成细粒度替换。
public struct TextDiff: Equatable {
    public var from: Int
    public var oldTo: Int
    public var newTo: Int

    /// a → b：a[from..<oldTo] 替换成 b[from..<newTo]（UTF-16 偏移）。
    public init(_ a: String, _ b: String) {
        let x = Array(a.utf16), y = Array(b.utf16)
        var p = 0
        while p < x.count, p < y.count, x[p] == y[p] { p += 1 }
        var s = 0
        while s < x.count - p, s < y.count - p, x[x.count - 1 - s] == y[y.count - 1 - s] { s += 1 }
        from = p
        oldTo = x.count - s
        newTo = y.count - s
    }

    public var isEmpty: Bool { from == oldTo && from == newTo }

    /// 把旧文本里的偏移映射到新文本：改动前的不变，改动后的平移，落在改动里的放到改动末尾。
    public func map(_ off: Int) -> Int {
        if off <= from { return off }
        if off >= oldTo { return off - oldTo + newTo }
        return newTo
    }
}
