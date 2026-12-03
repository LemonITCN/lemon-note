import Foundation

/// 分数索引（与服务端 internal/fracidx、网页版 lib/fracidx.ts 同一算法：rocicorp/fractional-indexing），共用测试向量。
public enum FracIndex {
    static let digits = Array("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz")
    static let smallest = "A" + String(repeating: "0", count: 26)

    public struct Failure: Error {}

    static func idx(_ c: Character) -> Int { digits.firstIndex(of: c) ?? -1 }

    static func midpoint(_ a: String, _ b: String?) throws -> String {
        if let b, a >= b { throw Failure() }
        if a.last == "0" || b?.last == "0" { throw Failure() }
        if let b {
            let aa = Array(a), bb = Array(b)
            var n = 0
            while n < bb.count, (n < aa.count ? aa[n] : "0") == bb[n] { n += 1 }
            if n > 0 {
                return String(bb[0..<n]) + (try midpoint(String(aa.dropFirst(min(n, aa.count))), String(bb.dropFirst(n))))
            }
        }
        let digitA = a.isEmpty ? 0 : idx(a.first!)
        let digitB = b != nil ? idx(b!.first!) : digits.count
        if digitB - digitA > 1 { return String(digits[Int((0.5 * Double(digitA + digitB)).rounded())]) }
        if let b, b.count > 1 { return String(b.first!) }
        return String(digits[digitA]) + (try midpoint(String(a.dropFirst()), nil))
    }

    static func intLength(_ head: Character) throws -> Int {
        guard let v = head.asciiValue else { throw Failure() }
        if v >= 97 && v <= 122 { return Int(v) - 97 + 2 }
        if v >= 65 && v <= 90 { return 90 - Int(v) + 2 }
        throw Failure()
    }

    static func intPart(_ key: String) throws -> String {
        guard let h = key.first else { throw Failure() }
        let l = try intLength(h)
        if l > key.count { throw Failure() }
        return String(key.prefix(l))
    }

    public static func validate(_ key: String) -> Bool {
        guard !key.isEmpty, key != smallest, let i = try? intPart(key) else { return false }
        let f = key.dropFirst(i.count)
        if f.last == "0" { return false }
        return key.allSatisfy { idx($0) >= 0 }
    }

    static func increment(_ x: String) -> String? {
        var chars = Array(x)
        let head = chars.removeFirst()
        var carry = true
        var i = chars.count - 1
        while carry && i >= 0 {
            let d = idx(chars[i]) + 1
            if d == digits.count { chars[i] = "0" } else { chars[i] = digits[d]; carry = false }
            i -= 1
        }
        if carry {
            if head == "Z" { return "a0" }
            if head == "z" { return nil }
            let h = Character(UnicodeScalar(head.asciiValue! + 1))
            if h > "a" { chars.append("0") } else if !chars.isEmpty { chars.removeLast() }
            return String(h) + String(chars)
        }
        return String(head) + String(chars)
    }

    static func decrement(_ x: String) -> String? {
        var chars = Array(x)
        let head = chars.removeFirst()
        var borrow = true
        var i = chars.count - 1
        while borrow && i >= 0 {
            let d = idx(chars[i]) - 1
            if d == -1 { chars[i] = digits.last! } else { chars[i] = digits[d]; borrow = false }
            i -= 1
        }
        if borrow {
            if head == "a" { return "Z" + String(digits.last!) }
            if head == "A" { return nil }
            let h = Character(UnicodeScalar(head.asciiValue! - 1))
            if h < "Z" { chars.append(digits.last!) } else if !chars.isEmpty { chars.removeLast() }
            return String(h) + String(chars)
        }
        return String(head) + String(chars)
    }

    /// 严格位于 a 与 b 之间的键；nil 表示开头 / 结尾。
    public static func between(_ a0: String?, _ b0: String?) throws -> String {
        let a = (a0?.isEmpty ?? true) ? nil : a0
        let b = (b0?.isEmpty ?? true) ? nil : b0
        if let a, let b, a >= b { throw Failure() }
        guard let a else {
            guard let b else { return "a0" }
            let ib = try intPart(b)
            let fb = String(b.dropFirst(ib.count))
            if ib == smallest { return ib + (try midpoint("", fb)) }
            if ib < b { return ib }
            guard let r = decrement(ib) else { throw Failure() }
            return r
        }
        guard let b else {
            let ia = try intPart(a)
            let fa = String(a.dropFirst(ia.count))
            if let i = increment(ia) { return i }
            return ia + (try midpoint(fa, nil))
        }
        let ia = try intPart(a), fa = String(a.dropFirst(ia.count))
        let ib = try intPart(b), fb = String(b.dropFirst(ib.count))
        if ia == ib { return ia + (try midpoint(fa, fb)) }
        guard let i = increment(ia) else { throw Failure() }
        if i < b { return i }
        return ia + (try midpoint(fa, nil))
    }

    /// 尽量不失败的版本：a、b 不合法时退化成只看一边。
    public static func safeBetween(_ a: String?, _ b: String?) -> String {
        if let k = try? between(a, b) { return k }
        if let k = try? between(a, nil) { return k }
        if let k = try? between(nil, b) { return k }
        return "a0"
    }

    /// 最长严格递增子序列的下标。
    public static func lis(_ a: [String]) -> [Int] {
        var tails: [Int] = []
        var prev = [Int](repeating: -1, count: a.count)
        for i in 0..<a.count {
            var lo = 0, hi = tails.count
            while lo < hi {
                let mid = (lo + hi) >> 1
                if a[tails[mid]] < a[i] { lo = mid + 1 } else { hi = mid }
            }
            prev[i] = lo > 0 ? tails[lo - 1] : -1
            if lo == tails.count { tails.append(i) } else { tails[lo] = i }
        }
        var out: [Int] = []
        var k = tails.last ?? -1
        while k >= 0 { out.append(k); k = prev[k] }
        return out.reversed()
    }
}
