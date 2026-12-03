import LemonNoteShared
import UIKit

/// 设计令牌（docs/desktop.md §14.3、§19.3）：颜色来自核心 core.palette（浅 / 深两套），用动态 UIColor 跟随系统深浅色；
/// 字号按平台习惯（手机正文 16、界面 15），支持动态字体（Dynamic Type）按比例缩放。
final class Theme {
    static let shared = Theme()

    private(set) var light = Palette(dark: false)
    private(set) var dark = Palette(dark: true)
    let changed = Signal<Void>()
    private var colorCache: [String: UIColor] = [:]

    /// 外观设置（同网页版 Appearance：theme / accent / font / density），存本机并同步到服务器的个人偏好
    var mode: String { get { UserDefaults.standard.string(forKey: "ln.theme") ?? "system" } set { UserDefaults.standard.set(newValue, forKey: "ln.theme"); applyMode() } }
    var accent: String { get { UserDefaults.standard.string(forKey: "ln.accent") ?? "blue" } set { UserDefaults.standard.set(newValue, forKey: "ln.accent") } }
    var contentFont: String { get { UserDefaults.standard.string(forKey: "ln.font") ?? "default" } set { UserDefaults.standard.set(newValue, forKey: "ln.font"); notify() } }
    var density: String { get { UserDefaults.standard.string(forKey: "ln.density") ?? "default" } set { UserDefaults.standard.set(newValue, forKey: "ln.density"); notify() } }
    var reduceMotion: Bool { UIAccessibility.isReduceMotionEnabled || UserDefaults.standard.bool(forKey: "ln.reduceMotion") }

    private init() {
        light = Palette(dark: false, accent: accent)
        dark = Palette(dark: true, accent: accent)
    }

    func apply(light l: JSON, dark d: JSON) {
        light = Palette(dark: false, accent: accent, json: l)
        dark = Palette(dark: true, accent: accent, json: d)
        notify()
    }

    func setAccent(_ a: String) {
        accent = a
        light = Palette(dark: false, accent: a, json: light.raw)
        dark = Palette(dark: true, accent: a, json: dark.raw)
        // 核心下发的表里也有 accent，换强调色后用本地算的覆盖
        notify()
        Task {
            guard AppCore.shared.isReady else { return }
            let l = try? await AppCore.shared.call("core.palette", ["theme": "light", "accent": JSON(a)])
            let dd = try? await AppCore.shared.call("core.palette", ["theme": "dark", "accent": JSON(a)])
            if l != nil || dd != nil { apply(light: l ?? .null, dark: dd ?? .null) }
        }
    }

    /// 动态字体等系统设置变化后重画。
    func refresh() {
        Icon.clearCache()
        notify()
    }

    private func notify() {
        colorCache.removeAll()
        changed.emit(())
    }

    /// 浅色 / 深色 / 跟随系统。
    func applyMode() {
        let style: UIUserInterfaceStyle = mode == "dark" ? .dark : (mode == "light" ? .light : .unspecified)
        for scene in UIApplication.shared.connectedScenes {
            for w in (scene as? UIWindowScene)?.windows ?? [] { w.overrideUserInterfaceStyle = style }
        }
        notify()
    }

    func palette(for traits: UITraitCollection) -> Palette { traits.userInterfaceStyle == .dark ? dark : light }

    /// 动态颜色（令牌名同 tokens.css：bg、bg-soft、text、text-2、border、accent、c-red、cb-red…）。
    func color(_ key: String) -> UIColor {
        if let c = colorCache[key] { return c }
        let c = UIColor { [weak self] traits in
            guard let self else { return .label }
            let p = self.palette(for: traits)
            return UIColor(p[key])
        }
        colorCache[key] = c
        return c
    }

    /// 块颜色名（red / red_background）。
    func blockColor(_ name: String?) -> UIColor? {
        guard let name, !name.isEmpty else { return nil }
        if name.hasSuffix("_background") { return color("cb-" + name.dropLast("_background".count)) }
        return color("c-" + name)
    }

    // MARK: 字体

    var isPhone: Bool { UIDevice.current.userInterfaceIdiom == .phone }

    private var densityDelta: CGFloat {
        switch density {
        case "compact": return -1
        case "comfortable": return 1
        default: return 0
        }
    }

    /// 界面字体（手机 15、平板 14）。
    func ui(_ size: CGFloat? = nil, _ weight: UIFont.Weight = .regular, style: UIFont.TextStyle = .body) -> UIFont {
        let s = (size ?? (isPhone ? 15 : 14)) + densityDelta
        return UIFontMetrics(forTextStyle: style).scaledFont(for: .systemFont(ofSize: s, weight: weight), maximumPointSize: s * 1.8)
    }

    /// 正文字体（默认 / 衬线 / 等宽，同网页版 font 设置与页面 font 开关）。
    func content(_ size: CGFloat, weight: UIFont.Weight = .regular, family: String? = nil, italic: Bool = false) -> UIFont {
        let fam = family ?? contentFont
        var f: UIFont
        switch fam {
        case "serif":
            let base = UIFont.systemFont(ofSize: size, weight: weight)
            f = base.fontDescriptor.withDesign(.serif).map { UIFont(descriptor: $0, size: size) } ?? base
        case "mono":
            f = .monospacedSystemFont(ofSize: size * 0.94, weight: weight)
        default:
            f = .systemFont(ofSize: size, weight: weight)
        }
        if italic, let d = f.fontDescriptor.withSymbolicTraits(f.fontDescriptor.symbolicTraits.union(.traitItalic)) { f = UIFont(descriptor: d, size: f.pointSize) }
        return UIFontMetrics(forTextStyle: .body).scaledFont(for: f, maximumPointSize: size * 2)
    }

    func mono(_ size: CGFloat, weight: UIFont.Weight = .regular) -> UIFont {
        UIFontMetrics(forTextStyle: .body).scaledFont(for: .monospacedSystemFont(ofSize: size, weight: weight), maximumPointSize: size * 2)
    }

    /// 正文字号（§19.3 手机 16；小字号 14；密度微调）。
    func bodySize(small: Bool = false) -> CGFloat { (small ? 14 : 16) + densityDelta }

    /// 标题字号：平板 30 / 24 / 20（§14.3），手机略小。
    func headingSize(_ level: Int) -> CGFloat {
        let pad: [CGFloat] = [30, 24, 20]
        let phone: [CGFloat] = [26, 21, 18]
        let i = max(0, min(2, level - 1))
        return (isPhone ? phone[i] : pad[i]) + densityDelta
    }

    var rowHeight: CGFloat {
        switch density {
        case "compact": return isPhone ? 36 : 26
        case "comfortable": return isPhone ? 44 : 30
        default: return isPhone ? 40 : 28
        }
    }

    var animationDuration: TimeInterval { reduceMotion ? 0 : 0.18 }
}

extension UIColor {
    convenience init(_ c: RGBA) {
        self.init(red: c.r, green: c.g, blue: c.b, alpha: c.a)
    }

    convenience init?(hex: String) {
        guard let c = RGBA(hex: hex) else { return nil }
        self.init(c)
    }
}

/// 常用颜色的简写。
enum C {
    static var bg: UIColor { Theme.shared.color("bg") }
    static var bgElev: UIColor { Theme.shared.color("bg-elev") }
    static var bgSoft: UIColor { Theme.shared.color("bg-soft") }
    static var bgSunken: UIColor { Theme.shared.color("bg-sunken") }
    static var bgHover: UIColor { Theme.shared.color("bg-hover") }
    static var bgActive: UIColor { Theme.shared.color("bg-active") }
    static var text: UIColor { Theme.shared.color("text") }
    static var text2: UIColor { Theme.shared.color("text-2") }
    static var text3: UIColor { Theme.shared.color("text-3") }
    static var border: UIColor { Theme.shared.color("border") }
    static var borderStrong: UIColor { Theme.shared.color("border-strong") }
    static var accent: UIColor { Theme.shared.color("accent") }
    static var accentSoft: UIColor { Theme.shared.color("accent-soft") }
    static var danger: UIColor { Theme.shared.color("danger") }
    static var dangerBg: UIColor { Theme.shared.color("danger-bg") }
    static var success: UIColor { Theme.shared.color("success") }
    static var warning: UIColor { Theme.shared.color("warning") }
    static var codeBg: UIColor { Theme.shared.color("code-bg") }
    static var codeText: UIColor { Theme.shared.color("code-text") }
    static var overlay: UIColor { Theme.shared.color("overlay") }
}
