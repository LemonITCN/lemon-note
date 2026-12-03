import AppKit

/// 设计令牌（docs/desktop.md §14.3）：字体、字号、间距、圆角、动画。三端同一张表，颜色走 Palette。
public enum Theme {
    /// 外观、强调色、密度、正文字体变了：各视图重新取字体、重新布局。
    public static let changed = Signal<Void>()

    /// 设置里改了外观：true = 字号 / 密度 / 字体变了，要重新排版（标签内容重建）；false 只重画。
    public static let refresh = Signal<Bool>()

    /// 外观、强调色、密度、正文字体变了：所有窗口重画，必要时重新排版。
    public static func refreshAll(relayout: Bool) {
        // 字号 / 字体变了核心的字体度量也要更新；主题、强调色变化交给统一入口
        Task { _ = try? await Core.shared.call("core.set_theme", ["theme": JSON(themeName), "accent": JSON(Palette.accentName), "metrics": Metrics.current()]) }
        SceneCache.shared.clear()
        lastStyle = themeName + "|" + Palette.accentName
        changed.emit()
        refresh.emit(relayout)
        relayoutPending = relayout
        for w in NSApp.windows { w.contentView.map(markDirty) }
    }

    private static func markDirty(_ v: NSView) {
        v.needsDisplay = true
        if relayoutPending { v.needsLayout = true }
        v.subviews.forEach(markDirty)
    }
    private static var relayoutPending = false

    /// 当前是否深色：一律按应用实际外观（NSApp.effectiveAppearance）取，不看单个视图或窗口，
    /// 否则外观刚改时子视图还是旧外观，重内容会按旧主题请求（§12）。
    public static var isDark: Bool {
        let ap = NSApp?.effectiveAppearance ?? NSAppearance.currentDrawing()
        return ap.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
    }

    /// 重内容请求用的主题名
    public static var themeName: String { isDark ? "dark" : "light" }

    /// 设置值对应的深浅（核心握手时应用外观还没设，按设置算；system 看系统）
    public static func isDark(setting: String) -> Bool {
        switch setting {
        case "light": return false
        case "dark": return true
        default: return UserDefaults.standard.string(forKey: "AppleInterfaceStyle") == "Dark"
        }
    }

    /// 设置里的外观：system / light / dark。改完立即走统一入口（不等 KVO）。
    public static func applyAppearance(_ mode: String) {
        switch mode {
        case "light": NSApp.appearance = NSAppearance(named: .aqua)
        case "dark": NSApp.appearance = NSAppearance(named: .darkAqua)
        default: NSApp.appearance = nil
        }
        styleDidChange()
    }

    // MARK: 主题 / 强调色变化的统一入口（系统外观、应用外观、强调色三种变化都走这里）

    private static var lastStyle = ""
    private static var appearanceObservation: NSKeyValueObservation?

    /// 监听应用实际外观（系统深浅色切换、设置里改外观都会变）
    public static func startObserving() {
        guard appearanceObservation == nil else { return }
        appearanceObservation = NSApp.observe(\.effectiveAppearance, options: [.new]) { _, _ in
            DispatchQueue.main.async { MainActor.assumeIsolated { styleDidChange() } }
        }
    }

    /// 主题或强调色变了：告诉核心（core.set_theme）→ 清空重内容缓存 → 通知可见内容按新主题重新请求并重画。
    /// 重内容请求另外在发出时盖上当前 theme 与 accent（SceneCache），不依赖 set_theme 的先后。
    public static func styleDidChange(force: Bool = false) {
        let key = themeName + "|" + Palette.accentName
        guard force || key != lastStyle else { return }
        lastStyle = key
        let theme = themeName, accent = Palette.accentName
        Task { _ = try? await Core.shared.call("core.set_theme", ["theme": JSON(theme), "accent": JSON(accent), "metrics": Metrics.current()]) }
        SceneCache.shared.clear()
        changed.emit()
        for w in NSApp.windows { w.contentView.map(markDirtyOnly) }
    }

    private static func markDirtyOnly(_ v: NSView) {
        v.needsDisplay = true
        v.subviews.forEach(markDirtyOnly)
    }

    /// 兼容旧代码的缩放函数（客户端不做整体缩放，密度通过字号与行高体现）。
    public static func s(_ v: CGFloat) -> CGFloat { v.rounded(.toNearestOrAwayFromZero) }

    // MARK: 密度（compact / comfortable（标准）/ spacious）
    public static var density: String { ClientSettings.shared.density }

    /// 界面字号 14（紧凑 13 / 宽松 14.5）
    public static var uiSize: CGFloat { density == "compact" ? 13 : (density == "spacious" ? 14.5 : 14) }
    /// 正文字号 16（紧凑 15 / 宽松 17）；页面「小字号」时 14
    public static var contentSize: CGFloat { density == "compact" ? 15 : (density == "spacious" ? 17 : 16) }
    public static var smallSize: CGFloat { 12 }
    /// 侧栏行高 28（紧凑 26 / 宽松 30）
    public static var rowHeight: CGFloat { density == "compact" ? 26 : (density == "spacious" ? 30 : 28) }

    public static var font: NSFont { .systemFont(ofSize: uiSize) }
    public static var smallFont: NSFont { .systemFont(ofSize: smallSize) }
    public static var boldFont: NSFont { .systemFont(ofSize: uiSize, weight: .semibold) }
    public static func font(_ size: CGFloat, _ weight: NSFont.Weight = .regular) -> NSFont { .systemFont(ofSize: size, weight: weight) }
    public static func mono(_ size: CGFloat) -> NSFont { .monospacedSystemFont(ofSize: size, weight: .regular) }

    /// 正文字体：default（同界面）/ serif（New York）/ mono（SF Mono）。
    public static func contentFont(_ size: CGFloat, weight: NSFont.Weight = .regular, family: String = "default") -> NSFont {
        let fam = family.isEmpty || family == "default" ? ClientSettings.shared.contentFont : family
        switch fam {
        case "serif":
            let base = NSFont.systemFont(ofSize: size, weight: weight)
            if let d = base.fontDescriptor.withDesign(.serif), let f = NSFont(descriptor: d, size: size) { return f }
            return NSFont(name: "Songti SC", size: size) ?? base
        case "mono": return .monospacedSystemFont(ofSize: size, weight: weight)
        default: return .systemFont(ofSize: size, weight: weight)
        }
    }

    /// 标题字重 650（系统字体没有 650，取 semibold 与 bold 之间：semibold）
    public static let headingWeight: NSFont.Weight = .semibold

    // MARK: 版面（§14.3）
    public static let pageWidth: CGFloat = 708
    public static let fullWidthMargin: CGFloat = 96
    public static let pageTitleSize: CGFloat = 40
    public static let pageTitleTop: CGFloat = 80
    public static let pageTitleTopWithCover: CGFloat = 30
    public static let pageIconSize: CGFloat = 78
    public static let sidebarWidth: CGFloat = 240
    public static let railWidth: CGFloat = 52
    public static let rightPanelWidth: CGFloat = 320
    public static let blockPadding: CGFloat = 3
    public static let blockGap: CGFloat = 2
    public static let handleSize = CGSize(width: 18, height: 24)
    public static let handleOffset: CGFloat = 24
    public static let indent: CGFloat = 12
    public static let radiusXS: CGFloat = 3, radiusS: CGFloat = 4, radiusM: CGFloat = 6, radiusL: CGFloat = 10
    public static let menuItemHeight: CGFloat = 28
    public static let tabBarHeight: CGFloat = 36
    public static let topBarHeight: CGFloat = 44

    /// 动画时长；系统或设置「减少动态效果」时为 0。
    public static var animation: TimeInterval {
        if NSWorkspace.shared.accessibilityDisplayShouldReduceMotion || ClientSettings.shared.reduceMotion { return 0 }
        return 0.16
    }

    /// 弹出层阴影（shadow-pop）
    public static func applyPopShadow(_ v: NSView) {
        v.wantsLayer = true
        v.shadow = NSShadow()
        v.layer?.shadowColor = Palette.color("shadow").cgColor
        v.layer?.shadowOpacity = 1
        v.layer?.shadowRadius = 12
        v.layer?.shadowOffset = CGSize(width: 0, height: -4)
    }
}

/// 界面字体的度量，交给核心排版用（core.hello metrics，同 Lemi）。
public enum Metrics {
    public static func current() -> JSON {
        let size = Theme.uiSize
        let font = NSFont.systemFont(ofSize: size)
        let attrs: [NSAttributedString.Key: Any] = [.font: font]
        var ascii: [JSON] = []
        for c in 32...126 {
            let s = String(UnicodeScalar(UInt8(c)))
            ascii.append(JSON(round2((s as NSString).size(withAttributes: attrs).width)))
        }
        let cjk = ("中" as NSString).size(withAttributes: attrs).width
        let avg = ("abcdefghijklmnopqrstuvwxyz" as NSString).size(withAttributes: attrs).width / 26
        let mono = NSFont.monospacedSystemFont(ofSize: 13, weight: .regular)
        let monoW = ("0" as NSString).size(withAttributes: [.font: mono]).width
        let lm = NSLayoutManager()
        return [
            "font": JSON(font.fontName),
            "size": JSON(round2(size)),
            "line_height": JSON(round2(lm.defaultLineHeight(for: font))),
            "ascent": JSON(round2(font.ascender)),
            "descent": JSON(round2(abs(font.descender))),
            "ascii": .array(ascii),
            "cjk": JSON(round2(cjk)),
            "default": JSON(round2(avg)),
            "mono": ["font": JSON(mono.fontName), "char": JSON(round2(monoW))],
        ]
    }

    private static func round2(_ v: CGFloat) -> Double { (Double(v) * 100).rounded() / 100 }
}
