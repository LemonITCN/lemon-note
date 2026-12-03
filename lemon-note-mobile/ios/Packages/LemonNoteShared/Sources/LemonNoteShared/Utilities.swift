import Foundation

/// 模糊匹配（命令面板、本地筛选）：按子序列匹配打分，连续命中、词首命中加分；不匹配返回 nil。
public enum Fuzzy {
    public static func score(_ query: String, _ text: String) -> Int? {
        let q = Array(query.lowercased().filter { !$0.isWhitespace })
        if q.isEmpty { return 0 }
        let t = Array(text.lowercased())
        var qi = 0, score = 0, streak = 0, last = -2
        for (i, c) in t.enumerated() where qi < q.count {
            if c == q[qi] {
                streak = (last == i - 1) ? streak + 1 : 1
                score += 10 + streak * 5
                if i == 0 || t[i - 1] == " " || t[i - 1] == "/" || t[i - 1] == "." || t[i - 1] == "-" { score += 8 }
                last = i
                qi += 1
            }
        }
        guard qi == q.count else { return nil }
        if text.lowercased().hasPrefix(query.lowercased()) { score += 30 }
        return score - t.count / 4
    }

    /// 按分数排序过滤。
    public static func filter<T>(_ items: [T], query: String, key: (T) -> String) -> [T] {
        if query.trimmingCharacters(in: .whitespaces).isEmpty { return items }
        return items.compactMap { it in score(query, key(it)).map { (it, $0) } }.sorted { $0.1 > $1.1 }.map { $0.0 }
    }
}

/// 按字节计量的 LRU 缓存（位图上限 32 MB、Scene 上限等，§14.8 / §19.3）。线程安全。
public final class LRUCache<Key: Hashable, Value>: @unchecked Sendable {
    private struct Entry { var value: Value; var cost: Int; var tick: UInt64 }
    private var map: [Key: Entry] = [:]
    private var tick: UInt64 = 0
    private let lock = NSLock()
    public let limit: Int
    public private(set) var total = 0

    public init(limit: Int) { self.limit = limit }

    public func get(_ k: Key) -> Value? {
        lock.lock(); defer { lock.unlock() }
        guard var e = map[k] else { return nil }
        tick += 1
        e.tick = tick
        map[k] = e
        return e.value
    }

    public func set(_ k: Key, _ v: Value, cost: Int) {
        lock.lock(); defer { lock.unlock() }
        if let old = map[k] { total -= old.cost }
        tick += 1
        map[k] = Entry(value: v, cost: cost, tick: tick)
        total += cost
        while total > limit, map.count > 1 {
            guard let victim = map.min(by: { $0.value.tick < $1.value.tick }) else { break }
            if victim.key == k { break }
            total -= victim.value.cost
            map[victim.key] = nil
        }
    }

    public func remove(_ k: Key) {
        lock.lock(); defer { lock.unlock() }
        if let old = map.removeValue(forKey: k) { total -= old.cost }
    }

    public func removeAll(where pred: (Key) -> Bool) {
        lock.lock(); defer { lock.unlock() }
        for k in map.keys where pred(k) { total -= map[k]!.cost; map[k] = nil }
    }

    public func removeAll() {
        lock.lock(); defer { lock.unlock() }
        map.removeAll()
        total = 0
    }

    public var count: Int { lock.lock(); defer { lock.unlock() }; return map.count }
}

/// 资源计数（§14.8 调试开关「资源计数」：存活的页面视图、块视图、Scene、位图数量，在「关于 → 诊断」里显示）。
public enum ResourceCounter {
    private static let lock = NSLock()
    nonisolated(unsafe) private static var counts: [String: Int] = [:]

    public static func inc(_ k: String) { lock.lock(); counts[k, default: 0] += 1; lock.unlock() }
    public static func dec(_ k: String) { lock.lock(); counts[k, default: 0] -= 1; lock.unlock() }
    public static func snapshot() -> [(String, Int)] {
        lock.lock(); defer { lock.unlock() }
        return counts.sorted { $0.key < $1.key }.map { ($0.key, $0.value) }
    }
    public static func value(_ k: String) -> Int { lock.lock(); defer { lock.unlock() }; return counts[k] ?? 0 }
}

/// 智能体消息的 Markdown（网页版 agent/Markdown.vue 用 markdown-it）：这里解析成块与行内片段，界面原生绘制。
/// 只覆盖对话里常见的语法：标题、段落、列表（含任务）、引用、代码块、表格、分隔线；行内粗体、斜体、行内代码、链接、删除线。
public enum MarkdownLite {
    public enum Block: Equatable {
        case heading(Int, [Span])
        case paragraph([Span])
        case list(ordered: Bool, items: [(checked: Bool?, spans: [Span], level: Int)])
        case quote([Span])
        case code(lang: String, text: String)
        case table(header: [[Span]], rows: [[[Span]]])
        case rule

        public static func == (a: Block, b: Block) -> Bool {
            switch (a, b) {
            case (.heading(let x, let y), .heading(let p, let q)): return x == p && y == q
            case (.paragraph(let x), .paragraph(let y)), (.quote(let x), .quote(let y)): return x == y
            case (.code(let x, let y), .code(let p, let q)): return x == p && y == q
            case (.rule, .rule): return true
            case (.list(let o1, let i1), .list(let o2, let i2)):
                return o1 == o2 && i1.count == i2.count && zip(i1, i2).allSatisfy { $0.checked == $1.checked && $0.spans == $1.spans && $0.level == $1.level }
            case (.table(let h1, let r1), .table(let h2, let r2)): return h1 == h2 && r1 == r2
            default: return false
            }
        }
    }

    public struct Span: Equatable {
        public var text: String
        public var bold = false
        public var italic = false
        public var code = false
        public var strike = false
        public var link: String?
        public init(_ text: String) { self.text = text }
    }

    public static func parse(_ src: String) -> [Block] {
        var out: [Block] = []
        let lines = src.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
        var i = 0
        var para: [String] = []
        func flushPara() {
            if !para.isEmpty { out.append(.paragraph(inline(para.joined(separator: "\n")))); para.removeAll() }
        }
        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.hasPrefix("```") {
                flushPara()
                let lang = String(trimmed.dropFirst(3)).trimmingCharacters(in: .whitespaces)
                var code: [String] = []
                i += 1
                while i < lines.count, !lines[i].trimmingCharacters(in: .whitespaces).hasPrefix("```") { code.append(lines[i]); i += 1 }
                out.append(.code(lang: lang, text: code.joined(separator: "\n")))
                i += 1
                continue
            }
            if trimmed.isEmpty { flushPara(); i += 1; continue }
            if let h = heading(trimmed) { flushPara(); out.append(.heading(h.0, inline(h.1))); i += 1; continue }
            if trimmed == "---" || trimmed == "***" || trimmed == "___" { flushPara(); out.append(.rule); i += 1; continue }
            if trimmed.hasPrefix(">") {
                flushPara()
                var q: [String] = []
                while i < lines.count, lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                    q.append(String(lines[i].trimmingCharacters(in: .whitespaces).dropFirst()).trimmingCharacters(in: .whitespaces))
                    i += 1
                }
                out.append(.quote(inline(q.joined(separator: "\n"))))
                continue
            }
            if trimmed.hasPrefix("|"), i + 1 < lines.count, isTableSep(lines[i + 1]) {
                flushPara()
                let header = cells(trimmed).map { inline($0) }
                i += 2
                var rows: [[[Span]]] = []
                while i < lines.count, lines[i].trimmingCharacters(in: .whitespaces).hasPrefix("|") {
                    rows.append(cells(lines[i].trimmingCharacters(in: .whitespaces)).map { inline($0) })
                    i += 1
                }
                out.append(.table(header: header, rows: rows))
                continue
            }
            if let _ = listItem(line) {
                flushPara()
                var items: [(Bool?, [Span], Int)] = []
                var ordered = false
                while i < lines.count, let it = listItem(lines[i]) {
                    ordered = it.ordered
                    items.append((it.checked, inline(it.text), it.level))
                    i += 1
                }
                out.append(.list(ordered: ordered, items: items.map { (checked: $0.0, spans: $0.1, level: $0.2) }))
                continue
            }
            para.append(line)
            i += 1
        }
        flushPara()
        return out
    }

    static func heading(_ s: String) -> (Int, String)? {
        var n = 0
        for c in s { if c == "#" { n += 1 } else { break } }
        guard n >= 1, n <= 6, s.count > n, s[s.index(s.startIndex, offsetBy: n)] == " " else { return nil }
        return (n, String(s.dropFirst(n + 1)))
    }

    static func isTableSep(_ s: String) -> Bool {
        let t = s.trimmingCharacters(in: .whitespaces)
        return t.hasPrefix("|") && t.contains("-") && t.allSatisfy { "|-: ".contains($0) }
    }

    static func cells(_ s: String) -> [String] {
        var t = s
        if t.hasPrefix("|") { t.removeFirst() }
        if t.hasSuffix("|") { t.removeLast() }
        return t.components(separatedBy: "|").map { $0.trimmingCharacters(in: .whitespaces) }
    }

    static func listItem(_ line: String) -> (ordered: Bool, checked: Bool?, text: String, level: Int)? {
        let indent = line.prefix { $0 == " " || $0 == "\t" }.count
        let s = line.trimmingCharacters(in: .whitespaces)
        var rest: String
        var ordered = false
        if s.hasPrefix("- ") || s.hasPrefix("* ") || s.hasPrefix("+ ") {
            rest = String(s.dropFirst(2))
        } else if let dot = s.firstIndex(where: { $0 == "." || $0 == ")" }), s[..<dot].allSatisfy(\.isNumber), !s[..<dot].isEmpty,
                  s.index(after: dot) < s.endIndex, s[s.index(after: dot)] == " " {
            ordered = true
            rest = String(s[s.index(dot, offsetBy: 2)...])
        } else {
            return nil
        }
        var checked: Bool? = nil
        if rest.hasPrefix("[ ] ") { checked = false; rest = String(rest.dropFirst(4)) } else if rest.hasPrefix("[x] ") || rest.hasPrefix("[X] ") { checked = true; rest = String(rest.dropFirst(4)) }
        return (ordered, checked, rest, indent / 2)
    }

    /// 行内：`code`、**粗体**、*斜体* / _斜体_、~~删除线~~、[文字](链接)。
    public static func inline(_ s: String) -> [Span] {
        var out: [Span] = []
        var cur = Span("")
        var bold = false, italic = false, strike = false
        let c = Array(s)
        var i = 0
        func push() {
            if !cur.text.isEmpty { out.append(cur) }
            cur = Span("")
            cur.bold = bold; cur.italic = italic; cur.strike = strike
        }
        while i < c.count {
            let ch = c[i]
            if ch == "\\", i + 1 < c.count { cur.text.append(c[i + 1]); i += 2; continue }
            if ch == "`" {
                if let end = c[(i + 1)...].firstIndex(of: "`") {
                    push()
                    var sp = Span(String(c[(i + 1)..<end]))
                    sp.code = true
                    out.append(sp)
                    i = end + 1
                    continue
                }
            }
            if ch == "*" || ch == "_", i + 1 < c.count, c[i + 1] == ch {
                push(); bold.toggle(); cur.bold = bold; i += 2; continue
            }
            if ch == "~", i + 1 < c.count, c[i + 1] == "~" {
                push(); strike.toggle(); cur.strike = strike; i += 2; continue
            }
            if ch == "*" || (ch == "_" && (i == 0 || c[i - 1] == " " || italic)) {
                push(); italic.toggle(); cur.italic = italic; i += 1; continue
            }
            if ch == "[", let close = c[(i + 1)...].firstIndex(of: "]"), close + 1 < c.count, c[close + 1] == "(",
               let paren = c[(close + 2)...].firstIndex(of: ")") {
                push()
                var sp = Span(String(c[(i + 1)..<close]))
                sp.link = String(c[(close + 2)..<paren])
                sp.bold = bold; sp.italic = italic
                out.append(sp)
                i = paren + 1
                continue
            }
            cur.text.append(ch)
            i += 1
        }
        push()
        return out
    }
}
