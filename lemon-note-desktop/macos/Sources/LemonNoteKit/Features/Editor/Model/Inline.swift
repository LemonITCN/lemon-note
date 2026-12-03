import Foundation

/// 行内内容（text + marks、mention、mathInline、hardBreak）的 UTF-16 偏移运算。
/// 约定（docs/desktop.md §14 补充）：文字按 UTF-16 计长；行内节点（提及、行内公式）各占 1；hardBreak 占 1（就是「\n」）。
enum Inline {
    static func len(_ n: JSON) -> Int {
        switch n["type"].str {
        case "text": return n["text"].str.utf16.count
        default: return 1
        }
    }

    static func length(_ inl: [JSON]) -> Int { inl.reduce(0) { $0 + len($1) } }

    /// 在 at 处切开：返回 (前半, 后半)。
    static func split(_ inl: [JSON], at: Int) -> ([JSON], [JSON]) {
        var left: [JSON] = [], right: [JSON] = []
        var pos = 0
        for n in inl {
            let l = len(n)
            if pos + l <= at { left.append(n) } else if pos >= at { right.append(n) } else {
                // 只有文字会被切开
                let s = Array(n["text"].str.utf16)
                let k = at - pos
                var a = n, b = n
                a["text"] = JSON(String(decoding: s[..<k], as: UTF16.self))
                b["text"] = JSON(String(decoding: s[k...], as: UTF16.self))
                left.append(a); right.append(b)
            }
            pos += l
        }
        return (normalize(left), normalize(right))
    }

    /// 取 [from, to) 区间。
    static func slice(_ inl: [JSON], _ from: Int, _ to: Int) -> [JSON] {
        let (_, rest) = split(inl, at: from)
        let (mid, _) = split(rest, at: max(0, to - from))
        return mid
    }

    /// 合并相邻同标记的文字、去掉空文字。
    static func normalize(_ inl: [JSON]) -> [JSON] {
        var out: [JSON] = []
        for n in inl {
            if n["type"].str == "text" {
                if n["text"].str.isEmpty { continue }
                if let last = out.last, last["type"].str == "text", sameMarks(last["marks"], n["marks"]) {
                    var m = last
                    m["text"] = JSON(last["text"].str + n["text"].str)
                    out[out.count - 1] = m
                    continue
                }
            }
            out.append(n)
        }
        return out
    }

    static func sameMarks(_ a: JSON, _ b: JSON) -> Bool { canonMarks(a) == canonMarks(b) }

    static func canonMarks(_ m: JSON) -> String {
        m.arrayValue.map { $0.canonical() }.sorted().joined(separator: "|")
    }

    static func concat(_ a: [JSON], _ b: [JSON]) -> [JSON] { normalize(a + b) }

    /// 替换 [from, to) 为 repl。
    static func replace(_ inl: [JSON], _ from: Int, _ to: Int, with repl: [JSON]) -> [JSON] {
        let (a, rest) = split(inl, at: from)
        let (_, c) = split(rest, at: max(0, to - from))
        return normalize(a + repl + c)
    }

    /// 纯文字（偏移与 len 一致：行内节点记为 U+FFFC，hardBreak 记为 \n）。
    static func flatText(_ inl: [JSON]) -> String {
        var s = ""
        for n in inl {
            switch n["type"].str {
            case "text": s += n["text"].str
            case "hardBreak": s += "\n"
            default: s += "\u{FFFC}"
            }
        }
        return s
    }

    /// 区间里每个字符是否都带某种标记（按类型比较）。
    static func allHave(_ inl: [JSON], _ from: Int, _ to: Int, mark: String) -> Bool {
        let part = slice(inl, from, to)
        guard !part.isEmpty else { return false }
        return part.allSatisfy { n in n["type"].str != "text" || n["marks"].arrayValue.contains { $0["type"].str == mark } }
    }

    /// 给区间加 / 去标记（attrs 为空且 remove 时按类型去掉）。
    static func setMark(_ inl: [JSON], _ from: Int, _ to: Int, mark: JSON, remove: Bool) -> [JSON] {
        let (a, rest) = split(inl, at: from)
        var (mid, c) = split(rest, at: max(0, to - from))
        let t = mark["type"].str
        mid = mid.map { n in
            guard n["type"].str == "text" else { return n }
            var x = n
            var ms = n["marks"].arrayValue.filter { $0["type"].str != t }
            if !remove { ms.append(mark) }
            x["marks"] = ms.isEmpty ? nil : .array(ms)
            if ms.isEmpty, case .object(var o) = x { o["marks"] = nil; x = .object(o) }
            return x
        }
        return normalize(a + mid + c)
    }

    /// 去掉区间内全部格式（保留评论标记）。
    static func clearMarks(_ inl: [JSON], _ from: Int, _ to: Int) -> [JSON] {
        let (a, rest) = split(inl, at: from)
        var (mid, c) = split(rest, at: max(0, to - from))
        mid = mid.map { n in
            guard n["type"].str == "text" else { return n }
            var x = n
            let ms = n["marks"].arrayValue.filter { $0["type"].str == "comment" }
            if ms.isEmpty, case .object(var o) = x { o["marks"] = nil; x = .object(o) } else { x["marks"] = .array(ms) }
            return x
        }
        return normalize(a + mid + c)
    }

    /// 纯文字变成行内内容（\n 变成 hardBreak）。
    static func fromPlain(_ s: String, marks: [JSON] = []) -> [JSON] {
        var out: [JSON] = []
        for (i, line) in s.components(separatedBy: "\n").enumerated() {
            if i > 0 { out.append(["type": "hardBreak"]) }
            if !line.isEmpty { out.append(PM.text(line, marks: marks)) }
        }
        return out
    }
}
