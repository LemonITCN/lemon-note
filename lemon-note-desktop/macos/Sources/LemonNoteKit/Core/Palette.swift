import AppKit

/// 颜色令牌（docs/desktop.md §14.3）：核心 core.palette {theme, accent} 下发浅色与深色两套，
/// 这里生成随外观切换的动态 NSColor。核心还没给（或没有这个键）时用内置的同一份值（与网页版 tokens.css 一致）。
/// 键名统一用连字符（bg-soft、text-2、c-blue、cb-blue），核心给下划线写法时自动转换。
public enum Palette {
    private static var light: [String: JSON] = [:]
    private static var dark: [String: JSON] = [:]
    private static var cache: [String: NSColor] = [:]
    public static let changed = Signal<Void>()
    /// 当前强调色名（blue / green / purple / orange / pink / lemon / graphite）
    public private(set) static var accentName = "blue"

    public static func load(light l: JSON, dark d: JSON) {
        var a: [String: JSON] = [:], b: [String: JSON] = [:]
        flatten(l["colors"].isObject ? l["colors"] : l, "", &a)
        flatten(d["colors"].isObject ? d["colors"] : d, "", &b)
        light = a
        dark = b
        cache.removeAll()
        changed.emit()
    }

    public static func setAccent(_ name: String) {
        let n = accents[name] == nil ? "blue" : name
        guard n != accentName else { return }
        accentName = n
        cache.removeAll()
        changed.emit()
        Theme.styleDidChange()
    }

    private static func flatten(_ j: JSON, _ prefix: String, _ out: inout [String: JSON]) {
        if case .object(let o) = j {
            for (k, v) in o.pairs {
                let key = (prefix.isEmpty ? k : prefix + "." + k).replacingOccurrences(of: "_", with: "-")
                if v.isObject { flatten(v, key, &out) } else { out[key] = v }
            }
        }
    }

    public static var isLoaded: Bool { !light.isEmpty }

    /// 动态颜色：随视图外观在浅色 / 深色之间切换。
    public static func color(_ key: String) -> NSColor {
        let k = key.replacingOccurrences(of: "_", with: "-")
        if let c = cache[k] { return c }
        let lc = value(k, dark: false)
        let dc = value(k, dark: true)
        let c: NSColor
        if let lc, let dc { c = dynamicColor(light: lc, dark: dc, name: "lemonnote." + k) } else { c = lc ?? dc ?? .labelColor }
        cache[k] = c
        return c
    }

    /// 只取一个主题下的值（离屏绘制、给核心传颜色时用）。
    public static func hex(_ key: String, dark isDark: Bool) -> String {
        guard let c = value(key, dark: isDark)?.usingColorSpace(.sRGB) else { return "#000000" }
        return String(format: "#%02x%02x%02x", Int(c.redComponent * 255), Int(c.greenComponent * 255), Int(c.blueComponent * 255))
    }

    private static func value(_ k: String, dark isDark: Bool) -> NSColor? {
        // 强调色：核心可能按 accent.<名> 或直接 accent 给；没给就用内置表
        if k.hasPrefix("accent") {
            let suffix = String(k.dropFirst("accent".count)) // "" / "-hover" / "-soft"
            let src = isDark ? dark : light
            if let v = src["accent." + accentName + suffix]?.string ?? (accentName == "blue" ? src[k]?.string : nil), let c = NSColor(css: v) { return c }
            let tbl = accents[accentName] ?? accents["blue"]!
            let s = isDark && accentName == "graphite" ? ["#c9c9c5", "#e0e0dc", "rgba(201,201,197,.14)"] : tbl
            switch suffix {
            case "-hover": return NSColor(css: s[1])
            case "-soft": return NSColor(css: s[2])
            default: return NSColor(css: s[0])
            }
        }
        let src = isDark ? dark : light
        if let v = src[k]?.string, let c = NSColor(css: v) { return c }
        if let v = (isDark ? builtinDark : builtinLight)[k] { return NSColor(css: v) }
        return nil
    }

    /// 浅色 / 深色两个值组成的动态颜色。提供方闭包可能在绘制线程调用，所以不带主线程隔离。
    public static func dynamicColor(light: NSColor, dark: NSColor, name: String? = nil) -> NSColor {
        let box = ColorPair(light: light, dark: dark)
        return NSColor(name: name.map { NSColor.Name($0) }, dynamicProvider: box.provider)
    }

    nonisolated final class ColorPair: @unchecked Sendable {
        let light: NSColor, dark: NSColor
        init(light: NSColor, dark: NSColor) { self.light = light; self.dark = dark }
        var provider: @Sendable (NSAppearance) -> NSColor {
            { [self] ap in
                let m = ap.bestMatch(from: [.aqua, .darkAqua, .vibrantLight, .vibrantDark])
                return (m == .darkAqua || m == .vibrantDark) ? self.dark : self.light
            }
        }
    }

    // MARK: 命名颜色（文字色、背景色，spec §5.2 的 color 属性）

    public static let colorNames = ["gray", "brown", "orange", "yellow", "green", "blue", "purple", "pink", "red"]

    /// 文字色名 → 颜色；"blue_background" → 背景色。
    public static func named(_ name: String) -> NSColor? {
        if name.isEmpty || name == "default" { return nil }
        if name.hasSuffix("_background") { return color("cb-" + name.replacingOccurrences(of: "_background", with: "")) }
        if colorNames.contains(name) { return color("c-" + name) }
        return NSColor(css: name)
    }

    /// 代码着色（spec §12.6 八类）。
    public static func syntax(_ cls: String) -> NSColor {
        if light["syntax." + cls] != nil || dark["syntax." + cls] != nil { return color("syntax." + cls) }
        switch cls {
        case "keyword": return dynamicColor(light: NSColor(css: "#d73a49")!, dark: NSColor(css: "#ff7b72")!)
        case "string": return dynamicColor(light: NSColor(css: "#032f62")!, dark: NSColor(css: "#a5d6ff")!)
        case "number": return dynamicColor(light: NSColor(css: "#005cc5")!, dark: NSColor(css: "#79c0ff")!)
        case "comment": return dynamicColor(light: NSColor(css: "#6a737d")!, dark: NSColor(css: "#8b949e")!)
        case "function": return dynamicColor(light: NSColor(css: "#6f42c1")!, dark: NSColor(css: "#d2a8ff")!)
        case "type": return dynamicColor(light: NSColor(css: "#e36209")!, dark: NSColor(css: "#ffa657")!)
        case "operator", "punct": return color("text-2")
        default: return color("text")
        }
    }

    // MARK: 内置值（与 lemon-note-console/src/styles/tokens.css 一致）

    static let accents: [String: [String]] = [
        "blue": ["#2f6fde", "#2a62c4", "rgba(47,111,222,.12)"],
        "green": ["#2f8a5b", "#287a50", "rgba(47,138,91,.13)"],
        "purple": ["#7b5bd6", "#6c4ec4", "rgba(123,91,214,.13)"],
        "orange": ["#d9730d", "#c2660b", "rgba(217,115,13,.13)"],
        "pink": ["#c94f8b", "#b4457c", "rgba(201,79,139,.13)"],
        "lemon": ["#b59a12", "#9f870f", "rgba(181,154,18,.15)"],
        "graphite": ["#4a4a48", "#3a3a38", "rgba(74,74,72,.13)"],
        "red": ["#d44c47", "#bf423d", "rgba(212,76,71,.12)"],
        "gray": ["#6b6a66", "#5b5a56", "rgba(107,106,102,.13)"],
    ]

    static let builtinLight: [String: String] = [
        "bg": "#ffffff", "bg-elev": "#ffffff", "bg-soft": "#f8f8f7", "bg-sunken": "#f2f1ee",
        "bg-hover": "rgba(55,53,47,.06)", "bg-active": "rgba(55,53,47,.1)",
        "text": "#2b2b2a", "text-2": "#64635f", "text-3": "#9a9994", "text-inverse": "#ffffff",
        "border": "rgba(55,53,47,.1)", "border-strong": "rgba(55,53,47,.18)", "overlay": "rgba(15,15,15,.38)",
        "shadow": "rgba(15,15,15,.14)",
        "danger": "#d44c47", "danger-bg": "rgba(212,76,71,.1)", "success": "#2f8a5b", "warning": "#c27c0e",
        "code-bg": "rgba(135,131,120,.14)", "code-text": "#c4554d",
        "c-gray": "#787774", "c-brown": "#9f6b53", "c-orange": "#d9730d", "c-yellow": "#cb912f", "c-green": "#448361",
        "c-blue": "#337ea9", "c-purple": "#9065b0", "c-pink": "#c14c8a", "c-red": "#d44c47",
        "cb-gray": "#f1f1ef", "cb-brown": "#f4eeee", "cb-orange": "#fbecdd", "cb-yellow": "#fbf3db", "cb-green": "#edf3ec",
        "cb-blue": "#e7f3f8", "cb-purple": "#f4f0f7", "cb-pink": "#f9eef3", "cb-red": "#fdebec",
    ]

    static let builtinDark: [String: String] = [
        "bg": "#191919", "bg-elev": "#252525", "bg-soft": "#202020", "bg-sunken": "#161616",
        "bg-hover": "rgba(255,255,255,.055)", "bg-active": "rgba(255,255,255,.09)",
        "text": "#e6e6e3", "text-2": "#a3a29e", "text-3": "#73726e", "text-inverse": "#191919",
        "border": "rgba(255,255,255,.09)", "border-strong": "rgba(255,255,255,.16)", "overlay": "rgba(0,0,0,.55)",
        "shadow": "rgba(0,0,0,.45)",
        "danger": "#e66a64", "danger-bg": "rgba(230,106,100,.14)", "success": "#4fb37f", "warning": "#e0a53a",
        "code-bg": "rgba(135,131,120,.2)", "code-text": "#e8837b",
        "c-gray": "#9b9b9b", "c-brown": "#ba856f", "c-orange": "#c77d48", "c-yellow": "#ca9849", "c-green": "#529e72",
        "c-blue": "#5e87c9", "c-purple": "#9d68d3", "c-pink": "#d15796", "c-red": "#df5452",
        "cb-gray": "#2f2f2f", "cb-brown": "#4a3229", "cb-orange": "#5c3b23", "cb-yellow": "#56452f", "cb-green": "#243d30",
        "cb-blue": "#143a4e", "cb-purple": "#3c2d49", "cb-pink": "#4e2c3c", "cb-red": "#522e2a",
    ]
}

nonisolated public extension NSColor {
    /// #rgb、#rrggbb、#rrggbbaa。
    convenience init?(hex: String) {
        var s = hex.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("#") { s.removeFirst() }
        if s.count == 3 { s = s.map { "\($0)\($0)" }.joined() }
        guard s.count == 6 || s.count == 8, let v = UInt64(s, radix: 16) else { return nil }
        let r, g, b, a: CGFloat
        if s.count == 8 {
            r = CGFloat((v >> 24) & 0xFF) / 255; g = CGFloat((v >> 16) & 0xFF) / 255
            b = CGFloat((v >> 8) & 0xFF) / 255; a = CGFloat(v & 0xFF) / 255
        } else {
            r = CGFloat((v >> 16) & 0xFF) / 255; g = CGFloat((v >> 8) & 0xFF) / 255
            b = CGFloat(v & 0xFF) / 255; a = 1
        }
        self.init(srgbRed: r, green: g, blue: b, alpha: a)
    }

    /// CSS 颜色：#hex 或 rgba(r, g, b, a)。
    convenience init?(css: String) {
        let s = css.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("#") { self.init(hex: s); return }
        guard s.hasPrefix("rgb"), let l = s.firstIndex(of: "("), let r = s.lastIndex(of: ")") else { return nil }
        let parts = s[s.index(after: l)..<r].split(separator: ",").map { Double($0.trimmingCharacters(in: .whitespaces)) ?? 0 }
        guard parts.count >= 3 else { return nil }
        self.init(srgbRed: parts[0] / 255, green: parts[1] / 255, blue: parts[2] / 255, alpha: parts.count > 3 ? parts[3] : 1)
    }

}

public extension NSColor {
    /// 在当前外观下解析成固定颜色（离屏位图、CGColor 用）。
    func resolved(dark: Bool) -> NSColor {
        var out = self
        NSAppearance(named: dark ? .darkAqua : .aqua)?.performAsCurrentDrawingAppearance { out = self.usingColorSpace(.sRGB) ?? self }
        return out
    }
}
