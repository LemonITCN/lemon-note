import Foundation

/// 分数索引（与服务端 internal/fracidx、网页版 lib/fracidx.ts 同一算法，rocicorp/fractional-indexing）。
enum FracIdx {
    static let digits = Array("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz")
    static let smallest = "A" + String(repeating: "0", count: 26)

    private static func idx(_ c: Character) -> Int { digits.firstIndex(of: c) ?? 0 }

    static func midpoint(_ a: String, _ b: String?) -> String {
        let A = Array(a), B = b.map(Array.init)
        if let B {
            var n = 0
            while (n < A.count ? A[n] : "0") == (n < B.count ? B[n] : "\u{0}") { n += 1 }
            if n > 0 { return String(B.prefix(n)) + midpoint(String(A.dropFirst(min(n, A.count))), String(B.dropFirst(n))) }
        }
        let da = A.isEmpty ? 0 : idx(A[0])
        let db = (B?.isEmpty == false) ? idx(B![0]) : digits.count
        if db - da > 1 { return String(digits[Int((0.5 * Double(da + db)).rounded())]) }
        if let B, B.count > 1 { return String(B[0]) }
        return String(digits[da]) + midpoint(String(A.dropFirst()), nil)
    }

    static func intLength(_ h: Character) -> Int {
        if h >= "a" && h <= "z" { return Int(h.asciiValue! - 97) + 2 }
        if h >= "A" && h <= "Z" { return Int(90 - h.asciiValue!) + 2 }
        return 2
    }

    static func intPart(_ k: String) -> String { String(k.prefix(intLength(k.first ?? "a"))) }

    static func increment(_ x: String) -> String? {
        var c = Array(x)
        let head = c.removeFirst()
        var carry = true
        var i = c.count - 1
        while carry && i >= 0 {
            let d = idx(c[i]) + 1
            if d == digits.count { c[i] = "0" } else { c[i] = digits[d]; carry = false }
            i -= 1
        }
        if carry {
            if head == "Z" { return "a0" }
            if head == "z" { return nil }
            let h = Character(UnicodeScalar(head.asciiValue! + 1))
            if h > "a" { c.append("0") } else if !c.isEmpty { c.removeLast() }
            return String(h) + String(c)
        }
        return String(head) + String(c)
    }

    static func decrement(_ x: String) -> String? {
        var c = Array(x)
        let head = c.removeFirst()
        var borrow = true
        var i = c.count - 1
        while borrow && i >= 0 {
            let d = idx(c[i]) - 1
            if d == -1 { c[i] = digits.last! } else { c[i] = digits[d]; borrow = false }
            i -= 1
        }
        if borrow {
            if head == "a" { return "Z" + String(digits.last!) }
            if head == "A" { return nil }
            let h = Character(UnicodeScalar(head.asciiValue! - 1))
            if h < "Z" { c.append(digits.last!) } else if !c.isEmpty { c.removeLast() }
            return String(h) + String(c)
        }
        return String(head) + String(c)
    }

    /// 严格位于 a 与 b 之间的键；nil 表示开头 / 结尾。出错时退回简单拼接（不会抛）。
    static func between(_ a0: String?, _ b0: String?) -> String {
        let a = (a0?.isEmpty ?? true) ? nil : a0
        let b = (b0?.isEmpty ?? true) ? nil : b0
        if let a, let b, a >= b { return a + "V" }
        guard let a else {
            guard let b else { return "a0" }
            let ib = intPart(b)
            let fb = String(b.dropFirst(ib.count))
            if ib == smallest { return ib + midpoint("", fb) }
            if ib < b { return ib }
            return decrement(ib) ?? (b + "0V")
        }
        guard let b else {
            let ia = intPart(a)
            let fa = String(a.dropFirst(ia.count))
            return increment(ia) ?? (ia + midpoint(fa, nil))
        }
        let ia = intPart(a), fa = String(a.dropFirst(ia.count))
        let ib = intPart(b), fb = String(b.dropFirst(ib.count))
        if ia == ib { return ia + midpoint(fa, fb) }
        guard let i = increment(ia) else { return ia + midpoint(fa, nil) }
        if i < b { return i }
        return ia + midpoint(fa, nil)
    }

    /// 最长严格递增子序列的下标。
    static func lis(_ a: [String]) -> [Int] {
        var tails: [Int] = []
        var prev = [Int](repeating: -1, count: a.count)
        for i in a.indices {
            var lo = 0, hi = tails.count
            while lo < hi { let mid = (lo + hi) >> 1; if a[tails[mid]] < a[i] { lo = mid + 1 } else { hi = mid } }
            prev[i] = lo > 0 ? tails[lo - 1] : -1
            if lo == tails.count { tails.append(i) } else { tails[lo] = i }
        }
        var out: [Int] = []
        var k = tails.last ?? -1
        while k >= 0 { out.append(k); k = prev[k] }
        return out.reversed()
    }
}

/// 26 位小写 ULID（块 id、新建行 id）。
enum ULID {
    private static let alphabet = Array("0123456789abcdefghjkmnpqrstvwxyz")
    static func make() -> String {
        var ms = UInt64(Date().timeIntervalSince1970 * 1000)
        var out = [Character](repeating: "0", count: 26)
        for i in stride(from: 9, through: 0, by: -1) { out[i] = alphabet[Int(ms & 31)]; ms >>= 5 }
        for i in 10..<26 { out[i] = alphabet[Int.random(in: 0..<32)] }
        return String(out)
    }
}

/// 键排序后的 JSON 串（比较块内容是否变化；与网页版 canonical 一致）。
extension JSON {
    func canonical() -> String {
        switch self {
        case .object(let o):
            let keys = o.keys.filter { !(o[$0]?.isNull ?? true) || true }.sorted()
            return "{" + keys.map { JSON.string($0).encoded() + ":" + (o[$0] ?? .null).canonical() }.joined(separator: ",") + "}"
        case .array(let a): return "[" + a.map { $0.canonical() }.joined(separator: ",") + "]"
        default: return encoded()
        }
    }
}

/// ProseMirror 节点 JSON 的读写小工具（spec §5.2）。
enum PM {
    /// 有行内内容的文本块（编辑器里每个对应一个原生文本视图）
    static let textBlocks: Set<String> = ["paragraph", "heading", "codeBlock", "toggleTitle"]
    /// 不含文本、整体显示的原子块
    static let atoms: Set<String> = ["horizontalRule", "image", "fileBlock", "video", "audio", "bookmark", "embed", "mathBlock", "mermaid", "graphviz",
                                     "mindmap", "whiteboard", "chart", "childPage", "childDatabase", "linkToPage", "tableOfContents", "breadcrumb"]

    static func type(_ n: JSON) -> String { n["type"].str }
    static func attrs(_ n: JSON) -> JSON { n["attrs"] }
    static func content(_ n: JSON) -> [JSON] { n["content"].arrayValue }

    static func node(_ type: String, attrs: JSON = .null, content: [JSON]? = nil) -> JSON {
        var n: JSON = ["type": JSON(type)]
        if !attrs.isNull { n["attrs"] = attrs }
        if let content { n["content"] = .array(content) }
        return n
    }

    static func paragraph(_ inl: [JSON] = [], id: String? = nil) -> JSON {
        var n = node("paragraph", content: inl)
        if let id { n["attrs"] = ["id": JSON(id)] }
        if inl.isEmpty { n["content"] = nil }
        return n
    }

    static func text(_ s: String, marks: [JSON] = []) -> JSON {
        var t: JSON = ["type": "text", "text": JSON(s)]
        if !marks.isEmpty { t["marks"] = .array(marks) }
        return t
    }

    static func id(_ n: JSON) -> String { n["attrs"]["id"].str }

    static func withID(_ n: JSON, _ id: String) -> JSON {
        var x = n
        var a = x["attrs"].isObject ? x["attrs"] : [:]
        a["id"] = JSON(id)
        x["attrs"] = a
        return x
    }

    static func setAttr(_ n: JSON, _ k: String, _ v: JSON) -> JSON {
        var x = n
        var a = x["attrs"].isObject ? x["attrs"] : [:]
        a[k] = v
        x["attrs"] = a
        return x
    }

    /// 文本块的纯文字（提及、公式用占位文字）。
    static func plainText(_ n: JSON) -> String {
        var s = ""
        func walk(_ x: JSON) {
            switch x["type"].str {
            case "text": s += x["text"].str
            case "hardBreak": s += "\n"
            case "mention": s += x["attrs"]["label"].string ?? x["attrs"]["title"].string ?? ""
            case "mathInline": s += x["attrs"]["latex"].str
            default: for c in content(x) { walk(c) }
            }
        }
        walk(n)
        return s
    }

    /// 整个顶层块的文字（字数统计、搜索、大纲）。
    static func allText(_ n: JSON) -> String {
        var parts: [String] = []
        forEachLeaf(n) { leaf, _ in parts.append(plainText(leaf)) }
        if parts.isEmpty {
            switch type(n) {
            case "codeBlock": return plainText(n)
            case "mathBlock": return n["attrs"]["latex"].str
            case "mermaid", "graphviz": return n["attrs"]["code"].str
            default: return ""
            }
        }
        return parts.joined(separator: "\n")
    }

    /// 文本块的路径（子节点下标序列），按文档顺序。
    static func leafPaths(_ n: JSON) -> [[Int]] {
        var out: [[Int]] = []
        func walk(_ x: JSON, _ path: [Int]) {
            if textBlocks.contains(type(x)) { out.append(path); return }
            if atoms.contains(type(x)) { return }
            for (i, c) in content(x).enumerated() where c["type"].str != "text" { walk(c, path + [i]) }
        }
        walk(n, [])
        return out
    }

    static func forEachLeaf(_ n: JSON, _ fn: (JSON, [Int]) -> Void) {
        for p in leafPaths(n) { fn(get(n, p), p) }
    }

    static func get(_ n: JSON, _ path: [Int]) -> JSON {
        var x = n
        for i in path { x = x["content"][i] }
        return x
    }

    static func set(_ n: JSON, _ path: [Int], _ v: JSON) -> JSON {
        guard let first = path.first else { return v }
        var x = n
        var arr = x["content"].arrayValue
        guard first < arr.count else { return n }
        arr[first] = set(arr[first], Array(path.dropFirst()), v)
        x["content"] = .array(arr)
        return x
    }

    /// 文本块换上新的行内内容（空内容时去掉 content 键，与 TipTap 一致）。
    static func setInline(_ leaf: JSON, _ inl: [JSON]) -> JSON {
        var x = leaf
        x["content"] = inl.isEmpty ? nil : .array(inl)
        if inl.isEmpty, case .object(var o) = x { o["content"] = nil; x = .object(o) }
        return x
    }

    /// 给整棵树里缺 id 的顶层块补 id。
    static func ensureID(_ n: JSON) -> JSON { id(n).isEmpty ? withID(n, ULID.make()) : n }

    /// 标题块（大纲用）：返回 (级别, 文字)；折叠标题也算。
    static func heading(_ n: JSON) -> (Int, String)? {
        switch type(n) {
        case "heading": return (n["attrs"]["level"].int ?? 1, plainText(n))
        case "toggle" where (n["attrs"]["level"].int ?? 0) > 0:
            return (n["attrs"]["level"].intValue, plainText(content(n).first ?? .null))
        default: return nil
        }
    }
}
