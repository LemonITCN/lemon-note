import CoreGraphics
import Foundation

/// 图标：核心 core.icons 下发的路径命令（与网页版同一套 24×24 描边图标，docs/desktop.md §12.2、Lemi §8.2），
/// 这里只负责解析与画进 CGContext（y 向下的坐标系）；应用里再包成 UIImage。不用 SF Symbols、不用 emoji。
public final class IconSet: @unchecked Sendable {
    public struct Part: @unchecked Sendable {
        public let path: CGPath
        public let stroke: Bool
        public let fill: Bool
        public let opacity: CGFloat
        public let dash: [CGFloat]
        public let color: RGBA?
    }

    public struct Def: @unchecked Sendable {
        public let w: CGFloat
        public let h: CGFloat
        public let parts: [Part]
        public let color: RGBA?
    }

    public static let shared = IconSet()

    private let lock = NSLock()
    private var defs: [String: Def] = [:]
    public private(set) var generation = 0

    public init() {}

    public func load(_ j: JSON) {
        let root = j["icons"].isObject ? j["icons"] : j
        var out: [String: Def] = [:]
        for (name, v) in root.object?.pairs ?? [] {
            var parts: [Part] = []
            for p in v["parts"].arrayValue {
                let op = CGFloat(p["opacity"].double ?? 1)
                parts.append(Part(path: IconSet.path(from: p["d"]), stroke: p["stroke"].bool ?? true, fill: p["fill"].boolValue,
                                  opacity: op > 0 && op < 1 ? op : 1, dash: p["dash"].arrayValue.compactMap { $0.double.map { CGFloat($0) } },
                                  color: p["color"].string.flatMap { RGBA(hex: $0) }))
            }
            out[name] = Def(w: CGFloat(v["w"].double ?? 24), h: CGFloat(v["h"].double ?? 24), parts: parts, color: v["color"].string.flatMap { RGBA(hex: $0) })
        }
        lock.lock()
        defs = out
        generation += 1
        lock.unlock()
    }

    public var isLoaded: Bool { lock.lock(); defer { lock.unlock() }; return !defs.isEmpty }
    public var names: [String] { lock.lock(); defer { lock.unlock() }; return defs.keys.sorted() }
    public func has(_ name: String) -> Bool { lock.lock(); defer { lock.unlock() }; return defs[name] != nil }
    public func def(_ name: String) -> Def? { lock.lock(); defer { lock.unlock() }; return defs[name] }

    /// 图标或部件自带颜色（这类图标不能当模板图统一着色）。
    public func hasOwnColor(_ name: String) -> Bool {
        guard let d = def(name) else { return false }
        return d.color != nil || d.parts.contains { $0.color != nil }
    }

    /// 绘制指令与图标里的路径命令（M L C Q Z，绝对坐标）。
    public static func path(from d: JSON) -> CGPath {
        let p = CGMutablePath()
        for cmd in d.arrayValue {
            let a = cmd.arrayValue
            guard let op = a.first?.string else { continue }
            let n = a.dropFirst().map { CGFloat($0.double ?? 0) }
            switch op {
            case "M" where n.count >= 2: p.move(to: CGPoint(x: n[0], y: n[1]))
            case "L" where n.count >= 2:
                if p.isEmpty { p.move(to: CGPoint(x: n[0], y: n[1])) } else { p.addLine(to: CGPoint(x: n[0], y: n[1])) }
            case "C" where n.count >= 6:
                if p.isEmpty { p.move(to: CGPoint(x: n[0], y: n[1])) }
                p.addCurve(to: CGPoint(x: n[4], y: n[5]), control1: CGPoint(x: n[0], y: n[1]), control2: CGPoint(x: n[2], y: n[3]))
            case "Q" where n.count >= 4:
                if p.isEmpty { p.move(to: CGPoint(x: n[0], y: n[1])) }
                p.addQuadCurve(to: CGPoint(x: n[2], y: n[3]), control: CGPoint(x: n[0], y: n[1]))
            case "Z": if !p.isEmpty { p.closeSubpath() }
            default: break
            }
        }
        return p
    }

    /// 在矩形里画图标（y 向下）。不认识的名字画 page-empty（同网页版 Icon.vue）；连 page-empty 都没有时画一个空心方块。
    public func draw(_ name: String, in rect: CGRect, color: RGBA, ctx: CGContext, lineWidth: CGFloat = 1.6) {
        guard let d = def(name) ?? def("page-empty") else {
            ctx.saveGState()
            ctx.setStrokeColor(color.with(alpha: color.a * 0.5).cgColor)
            ctx.setLineWidth(1)
            ctx.stroke(rect.insetBy(dx: rect.width * 0.2, dy: rect.height * 0.2))
            ctx.restoreGState()
            return
        }
        ctx.saveGState()
        let s = min(rect.width / d.w, rect.height / d.h)
        ctx.translateBy(x: rect.minX + (rect.width - d.w * s) / 2, y: rect.minY + (rect.height - d.h * s) / 2)
        ctx.scaleBy(x: s, y: s)
        ctx.setLineWidth(lineWidth * 24 / max(d.w, 1))
        ctx.setLineCap(.round)
        ctx.setLineJoin(.round)
        for p in d.parts {
            ctx.saveGState()
            let c = (p.color ?? d.color ?? color).cgColor
            ctx.setStrokeColor(c)
            ctx.setFillColor(c)
            if p.opacity < 1 { ctx.setAlpha(p.opacity) }
            if !p.dash.isEmpty { ctx.setLineDash(phase: 0, lengths: p.dash) }
            if p.fill { ctx.addPath(p.path); ctx.fillPath() }
            if p.stroke { ctx.addPath(p.path); ctx.strokePath() }
            ctx.restoreGState()
        }
        ctx.restoreGState()
    }
}

/// 页面图标的写法（同网页版 lib/pageIcon.ts）：空 = 默认图标；"icon:<名字>[/<颜色>]" = 自绘图标；
/// "file:<附件 id>" 或 http 地址 = 图片；其余是用户输入的字符（可以是表情，属于用户内容）。
public enum PageIconSpec: Equatable, Sendable {
    case none
    case svg(name: String, color: String?)
    case image(src: String)
    case text(String)

    public init(_ icon: String?) {
        guard let icon, !icon.isEmpty else { self = .none; return }
        if icon.hasPrefix("icon:") {
            let parts = icon.dropFirst(5).split(separator: "/", maxSplits: 1).map(String.init)
            self = .svg(name: parts.first ?? "page", color: parts.count > 1 ? parts[1] : nil)
        } else if icon.hasPrefix("lucide:") {
            self = .svg(name: String(icon.dropFirst(7)), color: nil)
        } else if icon.hasPrefix("file:") || icon.hasPrefix("http") {
            self = .image(src: icon)
        } else {
            self = .text(icon)
        }
    }

    /// 附件 id（file:<id>）。
    public var fileID: String? {
        if case .image(let s) = self, s.hasPrefix("file:") { return String(s.dropFirst(5)) }
        return nil
    }
}

/// lemon://file/<id> 与 file:<id> 里的附件 id。
public func fileID(fromSrc src: String) -> String? {
    if src.hasPrefix("lemon://file/") { return String(src.dropFirst("lemon://file/".count)) }
    if src.hasPrefix("file:") { return String(src.dropFirst(5)) }
    if src.hasPrefix("/api/files/") { return String(src.dropFirst("/api/files/".count)).components(separatedBy: "?").first }
    return nil
}
