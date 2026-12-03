import CoreGraphics
import CoreText
import Foundation

/// 绘制指令（docs/desktop.md §12、Lemi §8.4，含 Lemon Note 扩展 §12.4：path 的 rule / rough、image、glyph、文字斜体与装饰线）。
/// 解析一次成为节点树，重画时不再解析 JSON；同时生成命中测试用的扁平列表（tips、acts、id）。
/// 从 Lemi macOS 端的 Scene.swift 移植，换成 CoreText 字体，iOS 与 macOS 共用。
public final class Scene: @unchecked Sendable {
    public enum Paint {
        case color(CGColor)
        case linear(CGPoint, CGPoint, CGGradient)
    }

    public struct TextSpec {
        public var lines: [String]
        public var x, y, size: CGFloat
        public var color: CGColor
        public var bold, mono, italic: Bool
        public var anchor, base, deco: String
        public var rot: CGFloat
        public var maxW: CGFloat?
        public var lh: CGFloat?
    }

    public struct ImageSpec {
        public var src: String
        public var rect: CGRect
        public var crop: CGRect?
        public var clip: CGRect?
        public var radius: CGFloat
        public var opacity: CGFloat
    }

    public final class Node {
        public enum Kind {
            case rect(CGRect, CGFloat)
            case line(CGPoint, CGPoint)
            case path(CGPath, evenOdd: Bool)
            case circle(CGPoint, CGFloat)
            case text(TextSpec)
            case group([Node], clip: CGRect?, opacity: CGFloat, tx: CGFloat, ty: CGFloat)
            case image(ImageSpec)
            case glyph(name: String, x: CGFloat, y: CGFloat, size: CGFloat)
        }
        public var kind: Kind
        public var fill: Paint?
        public var stroke: CGColor?
        public var sw: CGFloat = 1
        public var dash: [CGFloat] = []
        public var cap: CGLineCap = .butt
        public var join: CGLineJoin = .miter
        public var tip: Int?
        public var act: Int?
        public var id: String?
        init(kind: Kind) { self.kind = kind }
    }

    public struct Hit {
        public let path: CGPath
        public let tip: Int?
        public let act: Int?
        public let id: String?
        public let isText: Bool
    }

    public struct AxisTip {
        public let rect: CGRect
        public let lineX: CGFloat?
        public let lineY: CGFloat?
        public let tip: Int
    }

    public let width: CGFloat
    public let height: CGFloat
    public let background: CGColor?
    public private(set) var nodes: [Node] = []
    public let tips: [JSON]
    public let acts: [JSON]
    public let camera: JSON
    public private(set) var hits: [Hit] = []
    public private(set) var idBounds: [String: CGRect] = [:]
    public private(set) var glyphs: [String: CGPath] = [:]
    public private(set) var axisTips: [AxisTip] = []
    public let axisPointer: JSON
    /// 场景里用到的图片来源（file:<id> 等），界面据此预取
    public private(set) var imageSources: [String] = []
    /// 估算内存（字节），缓存计数用
    public let approxBytes: Int

    public init(_ j: JSON) {
        width = CGFloat(j["w"].double ?? 0)
        height = CGFloat(j["h"].double ?? 0)
        background = j["bg"].string.flatMap { RGBA(hex: $0)?.cgColor }
        tips = j["tips"].arrayValue
        acts = j["acts"].arrayValue
        camera = j["camera"]
        axisPointer = j["axis_pointer"]
        approxBytes = max(256, j["items"].arrayValue.count * 160)
        for (k, v) in j["glyphs"].object?.pairs ?? [] { glyphs[k] = IconSet.path(from: v) }
        for a in j["axis_tips"].arrayValue {
            let r = CGRect(x: a["x0"].double ?? 0, y: a["y0"].double ?? 0, width: (a["x1"].double ?? 0) - (a["x0"].double ?? 0), height: (a["y1"].double ?? 0) - (a["y0"].double ?? 0))
            axisTips.append(AxisTip(rect: r, lineX: a["line_x"].double.map { CGFloat($0) }, lineY: a["line_y"].double.map { CGFloat($0) }, tip: a["tip"].intValue))
        }
        var srcs: [String] = []
        nodes = j["items"].arrayValue.compactMap { Scene.parse($0, &srcs) }
        imageSources = srcs
        collectHits(nodes, dx: 0, dy: 0, inherited: nil)
    }

    public var isEmpty: Bool { nodes.isEmpty }
    public var size: CGSize { CGSize(width: width, height: height) }

    // MARK: 解析

    static func cg(_ hex: String) -> CGColor? { RGBA(hex: hex)?.cgColor }

    static func paint(_ v: JSON) -> Paint? {
        if let s = v.string { return cg(s).map { .color($0) } }
        if v.isObject {
            let l = v["lin"].arrayValue.map { CGFloat($0.double ?? 0) }
            let stops = v["stops"].arrayValue
            guard l.count == 4, !stops.isEmpty else { return nil }
            let colors = stops.map { cg($0[1].str) ?? CGColor(gray: 0, alpha: 0) } as CFArray
            var locs = stops.map { CGFloat($0[0].double ?? 0) }
            guard let g = CGGradient(colorsSpace: CGColorSpace(name: CGColorSpace.sRGB), colors: colors, locations: &locs) else { return nil }
            return .linear(CGPoint(x: l[0], y: l[1]), CGPoint(x: l[2], y: l[3]), g)
        }
        return nil
    }

    static func num(_ j: JSON, _ k: String, _ d: CGFloat = 0) -> CGFloat { CGFloat(j[k].double ?? Double(d)) }

    static func rect4(_ v: JSON) -> CGRect? {
        let c = v.arrayValue.map { CGFloat($0.double ?? 0) }
        return c.count == 4 ? CGRect(x: c[0], y: c[1], width: c[2], height: c[3]) : nil
    }

    static func parse(_ j: JSON, _ srcs: inout [String]) -> Node? {
        let n: Node
        switch j["t"].str {
        case "rect":
            n = Node(kind: .rect(CGRect(x: num(j, "x"), y: num(j, "y"), width: num(j, "w"), height: num(j, "h")), num(j, "r")))
        case "line":
            n = Node(kind: .line(CGPoint(x: num(j, "x1"), y: num(j, "y1")), CGPoint(x: num(j, "x2"), y: num(j, "y2"))))
        case "path":
            n = Node(kind: .path(IconSet.path(from: j["d"]), evenOdd: j["rule"].str == "evenodd"))
        case "circle":
            n = Node(kind: .circle(CGPoint(x: num(j, "cx"), y: num(j, "cy")), num(j, "r")))
        case "text":
            let spec = TextSpec(lines: j["s"].str.components(separatedBy: "\n"), x: num(j, "x"), y: num(j, "y"), size: num(j, "size", 12),
                                color: cg(j["color"].str) ?? CGColor(gray: 0.2, alpha: 1), bold: (j["weight"].int ?? 400) >= 600,
                                mono: j["font"].str == "mono", italic: j["italic"].boolValue, anchor: j["anchor"].string ?? "start",
                                base: j["base"].string ?? "alphabetic", deco: j["deco"].str, rot: num(j, "rot"),
                                maxW: j["max_w"].double.map { CGFloat($0) }, lh: j["lh"].double.map { CGFloat($0) })
            n = Node(kind: .text(spec))
        case "group":
            let op = CGFloat(j["opacity"].double ?? 1)
            n = Node(kind: .group(j["items"].arrayValue.compactMap { parse($0, &srcs) }, clip: rect4(j["clip"]), opacity: op > 0 && op < 1 ? op : 1,
                                  tx: num(j, "tx"), ty: num(j, "ty")))
        case "image":
            let op = CGFloat(j["opacity"].double ?? 1)
            let src = j["src"].str
            srcs.append(src)
            n = Node(kind: .image(ImageSpec(src: src, rect: CGRect(x: num(j, "x"), y: num(j, "y"), width: num(j, "w"), height: num(j, "h")),
                                            crop: rect4(j["crop"]), clip: rect4(j["clip"]), radius: num(j, "r"), opacity: op > 0 && op < 1 ? op : 1)))
        case "glyph":
            n = Node(kind: .glyph(name: j["g"].str, x: num(j, "x"), y: num(j, "y"), size: num(j, "size", 16)))
        default:
            return nil
        }
        n.fill = paint(j["fill"])
        n.stroke = j["stroke"].string.flatMap { cg($0) }
        n.sw = CGFloat(j["sw"].double ?? 1)
        n.dash = j["dash"].arrayValue.map { CGFloat($0.double ?? 0) }
        switch j["cap"].str { case "round": n.cap = .round; case "square": n.cap = .square; default: n.cap = .butt }
        switch j["join"].str { case "round": n.join = .round; case "bevel": n.join = .bevel; default: n.join = .miter }
        n.tip = j["tip"].int
        n.act = j["act"].int
        n.id = j["id"].string
        return n
    }

    // MARK: 命中测试

    private func collectHits(_ list: [Node], dx: CGFloat, dy: CGFloat, inherited: (Int?, Int?, String?)?) {
        for n in list {
            let tip = n.tip ?? inherited?.0, act = n.act ?? inherited?.1, id = n.id ?? inherited?.2
            if case .group(let kids, _, _, let tx, let ty) = n.kind {
                let before = hits.count
                collectHits(kids, dx: dx + tx, dy: dy + ty, inherited: (tip, act, id))
                if let nid = n.id {
                    var r = CGRect.null
                    for h in hits[before...] { r = r.union(h.path.boundingBoxOfPath) }
                    if !r.isNull { idBounds[nid] = r }
                }
                continue
            }
            guard tip != nil || act != nil || id != nil else { continue }
            var tr = CGAffineTransform(translationX: dx, y: dy)
            let p: CGPath
            var isText = false
            switch n.kind {
            case .rect(let r, _): p = CGPath(rect: r, transform: &tr)
            case .image(let s): p = CGPath(rect: s.rect, transform: &tr)
            case .circle(let c, let rad): p = CGPath(ellipseIn: CGRect(x: c.x - rad, y: c.y - rad, width: rad * 2, height: rad * 2), transform: &tr)
            case .line(let a, let b):
                let m = CGMutablePath(); m.move(to: a); m.addLine(to: b)
                p = m.copy(strokingWithWidth: max(10, n.sw), lineCap: .round, lineJoin: .round, miterLimit: 4, transform: tr)
            case .path(let path, _):
                if n.fill == nil { p = path.copy(strokingWithWidth: max(10, n.sw), lineCap: .round, lineJoin: .round, miterLimit: 4, transform: tr) } else {
                    p = path.copy(using: &tr) ?? path
                }
            case .text(let s):
                isText = true
                p = CGPath(rect: Scene.textBounds(s), transform: &tr)
            case .glyph(_, let x, let y, let size):
                p = CGPath(rect: CGRect(x: x, y: y - size, width: size, height: size * 1.2), transform: &tr)
            case .group: continue
            }
            hits.append(Hit(path: p, tip: tip, act: act, id: id, isText: isText))
            if let nid = id, n.id != nil {
                idBounds[nid] = (idBounds[nid] ?? .null).union(p.boundingBoxOfPath)
            }
        }
    }

    /// 倒序找第一个包含该点的、带 tip / act / id 的元素。
    public func hit(_ p: CGPoint) -> Hit? {
        for h in hits.reversed() where h.path.contains(p) || (h.isText && h.path.boundingBoxOfPath.contains(p)) { return h }
        return nil
    }

    public func axisTip(at p: CGPoint) -> AxisTip? { axisTips.first { $0.rect.contains(p) } }

    // MARK: 文字

    static func font(_ s: TextSpec) -> CTFont {
        Scene.font(size: s.size, bold: s.bold, mono: s.mono, italic: s.italic)
    }

    public static func font(size: CGFloat, bold: Bool = false, mono: Bool = false, italic: Bool = false) -> CTFont {
        var f: CTFont
        if mono {
            f = CTFontCreateWithName("Menlo-Regular" as CFString, size, nil)
            if bold, let b = CTFontCreateCopyWithSymbolicTraits(f, size, nil, .traitBold, .traitBold) { f = b }
        } else {
            f = CTFontCreateUIFontForLanguage(bold ? .emphasizedSystem : .system, size, nil) ?? CTFontCreateWithName("Helvetica" as CFString, size, nil)
        }
        if italic, let i = CTFontCreateCopyWithSymbolicTraits(f, size, nil, .traitItalic, .traitItalic) { f = i }
        return f
    }

    /// 行高与字号之比：与 core.hello 交给核心的 metrics（line_height / size）一致。
    public static let lineRatio: CGFloat = {
        let f = font(size: 13)
        return (CTFontGetAscent(f) + CTFontGetDescent(f) + CTFontGetLeading(f)) / 13
    }()

    static func textLayout(_ s: TextSpec, _ f: CTFont) -> (top: CGFloat, lh: CGFloat, baseline: CGFloat) {
        let lh = s.lh ?? s.size * lineRatio
        let asc = CTFontGetAscent(f), desc = CTFontGetDescent(f)
        let baseline = (lh - (asc + desc)) / 2 + asc
        let n = CGFloat(s.lines.count)
        let top: CGFloat
        switch s.base {
        case "top": top = 0
        case "middle": top = -n * lh / 2
        case "bottom": top = -n * lh
        default: top = -baseline
        }
        return (top, lh, baseline)
    }

    static func lineWidth(_ text: String, _ f: CTFont) -> CGFloat {
        let attr = NSAttributedString(string: text, attributes: [NSAttributedString.Key(kCTFontAttributeName as String): f])
        return CGFloat(CTLineGetTypographicBounds(CTLineCreateWithAttributedString(attr), nil, nil, nil))
    }

    static func textBounds(_ s: TextSpec) -> CGRect {
        let f = font(s)
        var w: CGFloat = 0
        for l in s.lines { w = max(w, lineWidth(l, f)) }
        if let m = s.maxW { w = min(w, m) }
        let lay = textLayout(s, f)
        let h = lay.lh * CGFloat(s.lines.count)
        let x: CGFloat = s.anchor == "middle" ? s.x - w / 2 : (s.anchor == "end" ? s.x - w : s.x)
        let r = CGRect(x: x, y: s.y + lay.top, width: w, height: h)
        guard s.rot != 0 else { return r }
        var t = CGAffineTransform(translationX: s.x, y: s.y).rotated(by: s.rot * .pi / 180).translatedBy(x: -s.x, y: -s.y)
        return CGPath(rect: r, transform: &t).boundingBoxOfPath
    }

    // MARK: 绘制

    /// 图片来源 → 已解码的位图（界面按显示尺寸解码，§14.8）。没有时画占位。
    public typealias ImageProvider = (String) -> CGImage?

    /// 在 y 向下的上下文里画整个场景（ctx 已按需要缩放、平移）。visible：只画与这个矩形相交的顶层元素（白板、图谱视口裁剪）。
    public func draw(in ctx: CGContext, images: ImageProvider? = nil, placeholder: CGColor? = nil, visible: CGRect? = nil,
                     offsets: [String: CGPoint] = [:]) {
        if let bg = background {
            ctx.setFillColor(bg)
            ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
        }
        let env = Env(images: images, placeholder: placeholder ?? CGColor(gray: 0.5, alpha: 0.12), glyphs: glyphs, offsets: offsets)
        for n in nodes {
            if let v = visible, let b = Scene.roughBounds(n), !b.isNull, !b.intersects(v) { continue }
            Scene.draw(n, ctx, env)
        }
    }

    struct Env {
        let images: ImageProvider?
        let placeholder: CGColor
        let glyphs: [String: CGPath]
        let offsets: [String: CGPoint]
    }

    static func roughBounds(_ n: Node) -> CGRect? {
        switch n.kind {
        case .rect(let r, _): return r.insetBy(dx: -n.sw, dy: -n.sw)
        case .circle(let c, let r): return CGRect(x: c.x - r, y: c.y - r, width: r * 2, height: r * 2)
        case .line(let a, let b): return CGRect(x: min(a.x, b.x), y: min(a.y, b.y), width: abs(a.x - b.x), height: abs(a.y - b.y)).insetBy(dx: -n.sw, dy: -n.sw)
        case .path(let p, _): return p.boundingBoxOfPath.insetBy(dx: -n.sw, dy: -n.sw)
        case .image(let s): return s.rect
        default: return nil
        }
    }

    static func draw(_ n: Node, _ ctx: CGContext, _ env: Env) {
        ctx.saveGState()
        defer { ctx.restoreGState() }
        if let id = n.id, let o = env.offsets[id] { ctx.translateBy(x: o.x, y: o.y) }
        switch n.kind {
        case .group(let kids, let clip, let opacity, let tx, let ty):
            if let c = clip { ctx.clip(to: c) }
            ctx.translateBy(x: tx, y: ty)
            if opacity < 1 { ctx.setAlpha(opacity); ctx.beginTransparencyLayer(auxiliaryInfo: nil) }
            for k in kids { draw(k, ctx, env) }
            if opacity < 1 { ctx.endTransparencyLayer() }
        case .text(let s):
            drawText(s, ctx)
        case .image(let s):
            drawImage(s, ctx, env)
        case .glyph(let name, let x, let y, let size):
            guard let p = env.glyphs[name] else { return }
            ctx.translateBy(x: x, y: y)
            ctx.scaleBy(x: size / 1000, y: size / 1000)
            ctx.addPath(p)
            if case .color(let c)? = n.fill { ctx.setFillColor(c) } else { ctx.setFillColor(CGColor(gray: 0.15, alpha: 1)) }
            ctx.fillPath()
        default:
            let path = CGMutablePath()
            var evenOdd = false
            switch n.kind {
            case .rect(let r, let rad):
                if rad > 0 { path.addRoundedRect(in: r, cornerWidth: min(rad, r.width / 2), cornerHeight: min(rad, r.height / 2)) } else { path.addRect(r) }
            case .circle(let c, let rad): path.addEllipse(in: CGRect(x: c.x - rad, y: c.y - rad, width: rad * 2, height: rad * 2))
            case .line(let a, let b): path.move(to: a); path.addLine(to: b)
            case .path(let p, let eo): path.addPath(p); evenOdd = eo
            default: break
            }
            if let f = n.fill {
                switch f {
                case .color(let c):
                    ctx.addPath(path); ctx.setFillColor(c); ctx.fillPath(using: evenOdd ? .evenOdd : .winding)
                case .linear(let a, let b, let g):
                    ctx.saveGState(); ctx.addPath(path); ctx.clip(using: evenOdd ? .evenOdd : .winding)
                    ctx.drawLinearGradient(g, start: a, end: b, options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
                    ctx.restoreGState()
                }
            }
            if let s = n.stroke, n.sw > 0 {
                ctx.addPath(path)
                ctx.setStrokeColor(s)
                ctx.setLineWidth(n.sw)
                ctx.setLineCap(n.cap)
                ctx.setLineJoin(n.join)
                if !n.dash.isEmpty { ctx.setLineDash(phase: 0, lengths: n.dash) }
                ctx.strokePath()
            }
        }
    }

    static func drawImage(_ s: ImageSpec, _ ctx: CGContext, _ env: Env) {
        ctx.saveGState()
        defer { ctx.restoreGState() }
        if let c = s.clip { ctx.clip(to: c) }
        if s.radius > 0 {
            ctx.addPath(CGPath(roundedRect: s.rect, cornerWidth: min(s.radius, s.rect.width / 2), cornerHeight: min(s.radius, s.rect.height / 2), transform: nil))
            ctx.clip()
        }
        if s.opacity < 1 { ctx.setAlpha(s.opacity) }
        guard var img = env.images?(s.src) else {
            ctx.setFillColor(env.placeholder)
            ctx.fill(s.rect)
            return
        }
        if let c = s.crop, let cropped = img.cropping(to: c) { img = cropped }
        // y 向下的上下文里画位图要先翻转
        ctx.translateBy(x: s.rect.minX, y: s.rect.maxY)
        ctx.scaleBy(x: 1, y: -1)
        ctx.interpolationQuality = .high
        ctx.draw(img, in: CGRect(x: 0, y: 0, width: s.rect.width, height: s.rect.height))
    }

    static func drawText(_ s: TextSpec, _ ctx: CGContext) {
        let f = font(s)
        let fromCtx = NSAttributedString.Key(kCTForegroundColorFromContextAttributeName as String)
        let fontKey = NSAttributedString.Key(kCTFontAttributeName as String)
        ctx.saveGState()
        ctx.translateBy(x: s.x, y: s.y)
        if s.rot != 0 { ctx.rotate(by: s.rot * .pi / 180) }
        ctx.setFillColor(s.color)
        ctx.setStrokeColor(s.color)
        ctx.textMatrix = CGAffineTransform(scaleX: 1, y: -1)
        let lay = textLayout(s, f)
        let firstBaseline = lay.top + lay.baseline
        for (i, text) in s.lines.enumerated() {
            var line = CTLineCreateWithAttributedString(NSAttributedString(string: text, attributes: [fontKey: f, fromCtx: true]))
            var w = CGFloat(CTLineGetTypographicBounds(line, nil, nil, nil))
            if let m = s.maxW, w > m {
                let ell = CTLineCreateWithAttributedString(NSAttributedString(string: "…", attributes: [fontKey: f, fromCtx: true]))
                if let t = CTLineCreateTruncatedLine(line, Double(m), .end, ell) { line = t; w = m }
            }
            let x: CGFloat = s.anchor == "middle" ? -w / 2 : (s.anchor == "end" ? -w : 0)
            let baseY = firstBaseline + CGFloat(i) * lay.lh
            ctx.textPosition = CGPoint(x: x, y: baseY)
            CTLineDraw(line, ctx)
            if !s.deco.isEmpty {
                let y: CGFloat = s.deco == "underline" ? baseY + max(1, s.size * 0.08) : baseY - CTFontGetXHeight(f) / 2
                ctx.setLineWidth(max(1, s.size / 16))
                ctx.move(to: CGPoint(x: x, y: y))
                ctx.addLine(to: CGPoint(x: x + w, y: y))
                ctx.strokePath()
            }
        }
        ctx.restoreGState()
    }

    /// 画到位图（导出、测试用）。
    public func render(scale: CGFloat = 2, background fallback: CGColor? = nil, images: ImageProvider? = nil) -> CGImage? {
        let w = Int(ceil(width * scale)), h = Int(ceil(height * scale))
        guard w > 0, h > 0, w * h < 64_000_000,
              let ctx = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                                  bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
        ctx.translateBy(x: 0, y: CGFloat(h))
        ctx.scaleBy(x: scale, y: -scale)
        if let fb = fallback, background == nil { ctx.setFillColor(fb); ctx.fill(CGRect(x: 0, y: 0, width: width, height: height)) }
        draw(in: ctx, images: images)
        return ctx.makeImage()
    }
}

/// 界面字体度量（core.hello 的 metrics，Lemi §4.3）：核心排版用它测量文字。
public enum FontMetrics {
    public static func json(size: CGFloat = 14) -> JSON {
        let f = Scene.font(size: size)
        let asc = CTFontGetAscent(f), desc = CTFontGetDescent(f), lead = CTFontGetLeading(f)
        var ascii: [JSON] = []
        for c in 32...126 {
            let w = Scene.lineWidth(String(UnicodeScalar(UInt8(c))), f)
            ascii.append(JSON(Double((w * 100).rounded() / 100)))
        }
        let mono = Scene.font(size: size, mono: true)
        return [
            "font": JSON(CTFontCopyFamilyName(f) as String),
            "size": JSON(Double(size)),
            "line_height": JSON(Double(((asc + desc + lead) * 100).rounded() / 100)),
            "ascent": JSON(Double(asc)),
            "descent": JSON(Double(desc)),
            "ascii": .array(ascii),
            "cjk": JSON(Double(Scene.lineWidth("中", f))),
            "default": JSON(Double(Scene.lineWidth("n", f))),
            "mono": ["font": JSON(CTFontCopyFamilyName(mono) as String), "char": JSON(Double(Scene.lineWidth("m", mono)))],
        ]
    }
}
