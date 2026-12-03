import CoreGraphics
import Foundation

/// 一个颜色（sRGB，0~1）。
public struct RGBA: Equatable, Sendable, Hashable {
    public var r, g, b, a: CGFloat
    public init(_ r: CGFloat, _ g: CGFloat, _ b: CGFloat, _ a: CGFloat = 1) { self.r = r; self.g = g; self.b = b; self.a = a }

    /// #rgb、#rrggbb、#rrggbbaa。
    public init?(hex: String) {
        var s = hex.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("#") { s.removeFirst() }
        if s.count == 3 { s = s.map { "\($0)\($0)" }.joined() }
        guard s.count == 6 || s.count == 8, let v = UInt64(s, radix: 16) else { return nil }
        if s.count == 8 {
            self.init(CGFloat((v >> 24) & 0xFF) / 255, CGFloat((v >> 16) & 0xFF) / 255, CGFloat((v >> 8) & 0xFF) / 255, CGFloat(v & 0xFF) / 255)
        } else {
            self.init(CGFloat((v >> 16) & 0xFF) / 255, CGFloat((v >> 8) & 0xFF) / 255, CGFloat(v & 0xFF) / 255, 1)
        }
    }

    public var cgColor: CGColor { CGColor(srgbRed: r, green: g, blue: b, alpha: a) }
    public func with(alpha: CGFloat) -> RGBA { RGBA(r, g, b, alpha) }

    public var hex: String {
        func c(_ x: CGFloat) -> String { String(format: "%02x", Int((max(0, min(1, x)) * 255).rounded())) }
        return "#" + c(r) + c(g) + c(b) + (a < 1 ? c(a) : "")
    }
}

/// 阴影层（CSS box-shadow 的一项）。
public struct ShadowLayer: Equatable, Sendable {
    public var x, y, blur, spread: CGFloat
    public var color: RGBA
}

/// 设计令牌（docs/desktop.md §14.3、§12.2 core.palette）：键与网页版 tokens.css 的 CSS 变量同名（去掉 --）。
/// 核心下发前先用内置的同一份取值（与 lemon-note-service/internal/render/theme/tokens.go 一致）。
public struct Palette: Sendable {
    public let dark: Bool
    public private(set) var colors: [String: RGBA]
    public private(set) var shadows: [String: [ShadowLayer]]
    public private(set) var raw: JSON

    public init(dark: Bool, accent: String = "blue", json: JSON = .null) {
        self.dark = dark
        self.raw = json
        var m: [String: RGBA] = [:]
        for (k, v) in (dark ? Palette.darkDefaults : Palette.lightDefaults) { m[k] = RGBA(hex: v) }
        let a = Palette.accent(accent, dark: dark)
        m["accent"] = RGBA(hex: a.0); m["accent-hover"] = RGBA(hex: a.1); m["accent-soft"] = RGBA(hex: a.2)
        var sh: [String: [ShadowLayer]] = [
            "shadow-pop": dark ? Palette.darkPop : Palette.lightPop,
            "shadow-soft": dark ? Palette.darkSoft : Palette.lightSoft,
        ]
        if let o = json.object {
            for (k, v) in o.pairs {
                if let s = v.string, let c = RGBA(hex: s) { m[k] = c }
                if k.hasPrefix("shadow"), let arr = v.array {
                    sh[k] = arr.map { l in
                        ShadowLayer(x: CGFloat(l["x"].double ?? 0), y: CGFloat(l["y"].double ?? 0), blur: CGFloat(l["blur"].double ?? 0),
                                    spread: CGFloat(l["spread"].double ?? 0), color: RGBA(hex: l["color"].str) ?? RGBA(0, 0, 0, 0.1))
                    }
                }
            }
        }
        colors = m
        shadows = sh
    }

    public subscript(_ key: String) -> RGBA { colors[key] ?? (dark ? RGBA(1, 1, 1) : RGBA(0, 0, 0)) }

    /// 块颜色名（red / red_background）对应的颜色。
    public func blockColor(_ name: String) -> RGBA? {
        if name.hasSuffix("_background") { return colors["cb-" + name.dropLast("_background".count)] }
        return colors["c-" + name]
    }

    public static let colorNames = ["gray", "brown", "orange", "yellow", "green", "blue", "purple", "pink", "red"]
    public static let accentNames = ["blue", "green", "purple", "orange", "pink", "lemon", "graphite"]

    static func accent(_ name: String, dark: Bool) -> (String, String, String) {
        switch name {
        case "green": return ("#2f8a5b", "#287a50", "#2f8a5b21")
        case "purple": return ("#7b5bd6", "#6c4ec4", "#7b5bd621")
        case "orange": return ("#d9730d", "#c2660b", "#d9730d21")
        case "pink": return ("#c94f8b", "#b4457c", "#c94f8b21")
        case "lemon": return ("#b59a12", "#9f870f", "#b59a1226")
        case "graphite": return dark ? ("#c9c9c5", "#e0e0dc", "#c9c9c524") : ("#4a4a48", "#3a3a38", "#4a4a4821")
        default: return ("#2f6fde", "#2a62c4", "#2f6fde1f")
        }
    }

    static let lightDefaults: [String: String] = [
        "bg": "#ffffff", "bg-elev": "#ffffff", "bg-soft": "#f8f8f7", "bg-sunken": "#f2f1ee",
        "bg-hover": "#37352f0f", "bg-active": "#37352f1a",
        "text": "#2b2b2a", "text-2": "#64635f", "text-3": "#9a9994", "text-inverse": "#ffffff",
        "border": "#37352f1a", "border-strong": "#37352f2e", "overlay": "#0f0f0f61",
        "danger": "#d44c47", "danger-bg": "#d44c471a", "success": "#2f8a5b", "warning": "#c27c0e",
        "code-bg": "#87837824", "code-text": "#c4554d",
        "c-gray": "#787774", "c-brown": "#9f6b53", "c-orange": "#d9730d", "c-yellow": "#cb912f", "c-green": "#448361",
        "c-blue": "#337ea9", "c-purple": "#9065b0", "c-pink": "#c14c8a", "c-red": "#d44c47",
        "cb-gray": "#f1f1ef", "cb-brown": "#f4eeee", "cb-orange": "#fbecdd", "cb-yellow": "#fbf3db", "cb-green": "#edf3ec",
        "cb-blue": "#e7f3f8", "cb-purple": "#f4f0f7", "cb-pink": "#f9eef3", "cb-red": "#fdebec",
        "syntax.keyword": "#d73a49", "syntax.string": "#032f62", "syntax.number": "#005cc5", "syntax.comment": "#6a737d",
        "syntax.function": "#6f42c1", "syntax.type": "#e36209", "syntax.operator": "#d73a49", "syntax.punct": "#24292e",
    ]

    static let darkDefaults: [String: String] = [
        "bg": "#191919", "bg-elev": "#252525", "bg-soft": "#202020", "bg-sunken": "#161616",
        "bg-hover": "#ffffff0e", "bg-active": "#ffffff17",
        "text": "#e6e6e3", "text-2": "#a3a29e", "text-3": "#73726e", "text-inverse": "#191919",
        "border": "#ffffff17", "border-strong": "#ffffff29", "overlay": "#0000008c",
        "danger": "#e66a64", "danger-bg": "#e66a6424", "success": "#4fb37f", "warning": "#e0a53a",
        "code-bg": "#87837833", "code-text": "#e8837b",
        "c-gray": "#9b9b9b", "c-brown": "#ba856f", "c-orange": "#c77d48", "c-yellow": "#ca9849", "c-green": "#529e72",
        "c-blue": "#5e87c9", "c-purple": "#9d68d3", "c-pink": "#d15796", "c-red": "#df5452",
        "cb-gray": "#2f2f2f", "cb-brown": "#4a3229", "cb-orange": "#5c3b23", "cb-yellow": "#56452f", "cb-green": "#243d30",
        "cb-blue": "#143a4e", "cb-purple": "#3c2d49", "cb-pink": "#4e2c3c", "cb-red": "#522e2a",
        "syntax.keyword": "#ff7b72", "syntax.string": "#a5d6ff", "syntax.number": "#79c0ff", "syntax.comment": "#8b949e",
        "syntax.function": "#d2a8ff", "syntax.type": "#ffa657", "syntax.operator": "#ff7b72", "syntax.punct": "#c9d1d9",
    ]

    static let lightPop = [ShadowLayer(x: 0, y: 0, blur: 0, spread: 1, color: RGBA(hex: "#0f0f0f0d")!),
                           ShadowLayer(x: 0, y: 3, blur: 6, spread: 0, color: RGBA(hex: "#0f0f0f14")!),
                           ShadowLayer(x: 0, y: 9, blur: 24, spread: 0, color: RGBA(hex: "#0f0f0f24")!)]
    static let lightSoft = [ShadowLayer(x: 0, y: 1, blur: 2, spread: 0, color: RGBA(hex: "#0f0f0f0f")!)]
    static let darkPop = [ShadowLayer(x: 0, y: 0, blur: 0, spread: 1, color: RGBA(hex: "#ffffff0f")!),
                          ShadowLayer(x: 0, y: 3, blur: 6, spread: 0, color: RGBA(hex: "#0000004d")!),
                          ShadowLayer(x: 0, y: 9, blur: 24, spread: 0, color: RGBA(hex: "#00000073")!)]
    static let darkSoft = [ShadowLayer(x: 0, y: 1, blur: 2, spread: 0, color: RGBA(hex: "#0000004d")!)]
}
