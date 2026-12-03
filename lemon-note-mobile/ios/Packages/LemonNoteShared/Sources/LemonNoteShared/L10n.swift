import Foundation

/// 界面文案（docs/desktop.md §12.2）：全部来自核心 core.strings（网页版词条 + 客户端通用 + ios 专属合并后的扁平表）。
/// 核心还没就绪时用应用包里带的同一份 JSON 兜底。占位符写 {name}。
public enum L10n {
    private static let lock = NSLock()
    nonisolated(unsafe) private static var table: [String: String] = [:]
    nonisolated(unsafe) private static var _lang = "zh-CN"
    nonisolated(unsafe) private static var _hash = ""

    public static var lang: String { lock.lock(); defer { lock.unlock() }; return _lang }
    public static var hash: String { lock.lock(); defer { lock.unlock() }; return _hash }
    public static var isEnglish: Bool { lang == "en" }

    /// 整表替换（core.strings 的结果）。
    public static func load(_ strings: [String: String], lang: String, hash: String = "") {
        lock.lock(); defer { lock.unlock() }
        table = strings
        _lang = lang
        _hash = hash
    }

    /// 合并若干层（后面的覆盖前面的），用于兜底文件：web → desktop → ios。
    public static func loadLayers(_ layers: [[String: String]], lang: String) {
        var m: [String: String] = [:]
        for l in layers { for (k, v) in l { m[k] = v } }
        load(m, lang: lang)
    }

    public static func has(_ key: String) -> Bool {
        lock.lock(); defer { lock.unlock() }
        return table[key] != nil
    }

    public static var count: Int { lock.lock(); defer { lock.unlock() }; return table.count }

    public static func t(_ key: String, _ args: [String: String] = [:]) -> String {
        lock.lock()
        var s = table[key]
        lock.unlock()
        if s == nil {
            // 网页版的嵌套键在扁平表里就是带点的键；最后退回键名的末段，避免界面出现空白
            s = key.split(separator: ".").last.map(String.init) ?? key
        }
        guard var out = s, !args.isEmpty else { return s ?? key }
        for (k, v) in args { out = out.replacingOccurrences(of: "{\(k)}", with: v) }
        return out
    }

    /// 解析 JSON 文件内容为扁平表（值不是字符串的跳过）。
    public static func parseFlat(_ data: Data) -> [String: String] {
        guard let j = try? JSON.parse(data), let o = j.object else { return [:] }
        var m: [String: String] = [:]
        for (k, v) in o.pairs { if let s = v.string { m[k] = s } }
        return m
    }
}

/// 取文案的简写。
public func tr(_ key: String, _ args: [String: String] = [:]) -> String { L10n.t(key, args) }

/// 相对时间与日期格式（同网页版 lib/time.ts）。
public enum TimeText {
    public static func relative(_ ms: Double, now: Date = Date()) -> String {
        let zh = !L10n.isEnglish
        let d = now.timeIntervalSince1970 * 1000 - ms
        let m = Int(floor(d / 60000))
        if m < 1 { return zh ? "刚刚" : "just now" }
        if m < 60 { return zh ? "\(m) 分钟前" : "\(m)m ago" }
        let h = m / 60
        if h < 24 { return zh ? "\(h) 小时前" : "\(h)h ago" }
        let days = h / 24
        if days < 7 { return zh ? "\(days) 天前" : "\(days)d ago" }
        return date(ms)
    }

    public static func date(_ ms: Double, withTime: Bool = false) -> String {
        let d = Date(timeIntervalSince1970: ms / 1000)
        let c = Calendar.current.dateComponents([.year, .month, .day, .hour, .minute], from: d)
        let s = String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
        return withTime ? s + String(format: " %02d:%02d", c.hour ?? 0, c.minute ?? 0) : s
    }

    /// yyyy-MM-dd（本地日期）。
    public static func dayKey(_ d: Date) -> String {
        let c = Calendar.current.dateComponents([.year, .month, .day], from: d)
        return String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
    }

    public static func size(_ n: Double) -> String {
        if n <= 0 { return "" }
        if n < 1024 { return "\(Int(n)) B" }
        if n < 1024 * 1024 { return String(format: "%.1f KB", n / 1024) }
        if n < 1024 * 1024 * 1024 { return String(format: "%.1f MB", n / 1024 / 1024) }
        return String(format: "%.2f GB", n / 1024 / 1024 / 1024)
    }
}
