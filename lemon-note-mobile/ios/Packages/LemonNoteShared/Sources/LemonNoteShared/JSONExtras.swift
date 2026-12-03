import Foundation

public extension JSON {
    /// 键排序后的紧凑编码（与网页版 lib/canonical.ts、服务端 Go 的 map 序列化顺序一致），用于比较块内容是否变化。
    func canonical() -> String {
        var out = ""
        JSON.writeCanonical(self, into: &out)
        return out
    }

    private static func writeCanonical(_ v: JSON, into out: inout String) {
        switch v {
        case .object(let o):
            out += "{"
            var first = true
            for k in o.keys.sorted() {
                guard let x = o.dict[k] else { continue }
                if !first { out += "," }
                first = false
                out += JSON.string(k).encoded()
                out += ":"
                writeCanonical(x, into: &out)
            }
            out += "}"
        case .array(let a):
            out += "["
            for (i, x) in a.enumerated() {
                if i > 0 { out += "," }
                writeCanonical(x, into: &out)
            }
            out += "]"
        default:
            out += v.encoded()
        }
    }

    /// 数组元素可写下标（越界忽略）。
    subscript(index i: Int) -> JSON {
        get { self[i] }
        set {
            guard case .array(var a) = self, i >= 0, i < a.count else { return }
            a[i] = newValue
            self = .array(a)
        }
    }

    /// 对象去掉一个键。
    mutating func remove(_ key: String) {
        guard case .object(var o) = self else { return }
        o[key] = nil
        self = .object(o)
    }

    /// 浅合并：other 里的键覆盖进来（都是对象时）。
    func merging(_ other: JSON) -> JSON {
        guard case .object(var o) = self, case .object(let b) = other else { return other.isNull ? self : other }
        for (k, v) in b.pairs { o[k] = v }
        return .object(o)
    }

    /// 便于从 Swift 字典构造（键序按字面顺序）。
    static func obj(_ pairs: [(String, JSON)]) -> JSON { .object(JSONObject(pairs)) }

    /// 数组追加（不是数组时变成单元素数组）。
    mutating func append(_ v: JSON) {
        if case .array(var a) = self { a.append(v); self = .array(a) } else { self = .array([v]) }
    }

    /// 从 Foundation 对象（JSONSerialization 结果）转换。
    init(foundation v: Any?) {
        switch v {
        case nil, is NSNull: self = .null
        case let b as Bool where type(of: b) == Bool.self: self = .bool(b)
        case let n as NSNumber:
            if CFGetTypeID(n) == CFBooleanGetTypeID() { self = .bool(n.boolValue) } else { self = .number(n.doubleValue) }
        case let s as String: self = .string(s)
        case let a as [Any]: self = .array(a.map { JSON(foundation: $0) })
        case let d as [String: Any]:
            var o = JSONObject()
            for k in d.keys.sorted() { o[k] = JSON(foundation: d[k]) }
            self = .object(o)
        default: self = .null
        }
    }
}
