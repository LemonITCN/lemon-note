import AppKit

/// 图标：核心 core.icons 下发的图标（与网页版 components/icons/icons.ts 同一套 24×24 描边图标，docs/desktop.md §12.2），
/// 用 CGPath 画成任意尺寸的 NSImage。不用 SF Symbols、不用 emoji。
/// 核心给的格式同 Lemi：{name: {w, h, parts: [{d: [[命令, 数…]…] | "SVG 路径", stroke, fill, opacity, dash, color}]}}；
/// 也接受 {name: "<path d=…/><circle …/>"}（与网页版同一份 SVG 片段）。
public enum Icons {
    nonisolated struct Part { let path: CGPath; let stroke: Bool; let fill: Bool; let opacity: CGFloat; let dash: [CGFloat]; let color: NSColor? }
    nonisolated struct Def { let w: CGFloat; let h: CGFloat; let parts: [Part]; let color: NSColor?; var sw: CGFloat? = nil }

    // 只在启动时（主线程）写，绘制时可能在任意线程读
    nonisolated(unsafe) private static var defs: [String: Def] = [:]
    private static var cache: [String: NSImage] = [:]

    public static func load(_ j: JSON) {
        let root = j["icons"].isObject ? j["icons"] : j
        var out: [String: Def] = [:]
        for (name, v) in root.object?.pairs ?? [] {
            if let svg = v.string { out[name] = SVGMarkup.parse(svg); continue }
            var parts: [Part] = []
            for p in v["parts"].arrayValue {
                let op = CGFloat(p["opacity"].double ?? 1)
                let path = p["d"].isString ? SVGPath.parse(p["d"].str) : path(from: p["d"])
                parts.append(Part(path: path, stroke: p["stroke"].bool ?? true, fill: p["fill"].boolValue,
                                  opacity: op > 0 && op < 1 ? op : 1, dash: p["dash"].arrayValue.compactMap { $0.double.map { CGFloat($0) } },
                                  color: p["color"].string.flatMap { NSColor(css: $0) }))
            }
            if parts.isEmpty, let svg = v["svg"].string { out[name] = SVGMarkup.parse(svg); continue }
            let c = v["color"].string.flatMap { NSColor(css: $0) }
            // sw：图标自带线宽（Lucide 与文件类型图标为 2，§12.2），其余按网页版 1.6
            out[name] = Def(w: CGFloat(v["w"].double ?? 24), h: CGFloat(v["h"].double ?? 24), parts: parts, color: c, sw: v["sw"].double.map { CGFloat($0) })
        }
        defs.merge(out) { _, b in b }
        cache.removeAll()
    }

    /// 开发兜底：直接读网页版的 icons.ts（核心还没有 core.icons 时）。
    public static func loadWebSource(_ path: String) {
        guard let text = try? String(contentsOfFile: path, encoding: .utf8) else { return }
        var out: [String: Def] = [:]
        // 每行形如  name: '<path …/>',  或  'name-x': '…',
        for line in text.split(separator: "\n") {
            let s = line.trimmingCharacters(in: .whitespaces)
            guard let colon = s.range(of: ": '"), s.hasSuffix("',") || s.hasSuffix("'") else { continue }
            var key = String(s[..<colon.lowerBound]).trimmingCharacters(in: .whitespaces)
            key = key.trimmingCharacters(in: CharacterSet(charactersIn: "'\""))
            var body = String(s[colon.upperBound...])
            if body.hasSuffix(",") { body.removeLast() }
            if body.hasSuffix("'") { body.removeLast() }
            out[key] = SVGMarkup.parse(body)
        }
        defs.merge(out) { a, _ in a }
        cache.removeAll()
    }

    public static var isLoaded: Bool { !defs.isEmpty }
    public static func has(_ name: String) -> Bool { defs[name] != nil }
    public static var names: [String] { defs.keys.sorted() }

    /// 绘制指令里的路径命令（M L C Q Z，绝对坐标）。
    nonisolated public static func path(from d: JSON) -> CGPath {
        if let s = d.string { return SVGPath.parse(s) }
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

    /// 在给定矩形里画图标（y 向下的坐标系）。不认识的名字画 page-empty（同网页版 Icon.vue）。
    nonisolated public static func draw(_ name: String, in rect: CGRect, color: NSColor, ctx: CGContext, lineWidth: CGFloat = 1.6) {
        guard let d = defs[name] ?? defs["page-empty"] else { return }
        ctx.saveGState()
        let s = min(rect.width / d.w, rect.height / d.h)
        ctx.translateBy(x: rect.minX + (rect.width - d.w * s) / 2, y: rect.minY + (rect.height - d.h * s) / 2)
        ctx.scaleBy(x: s, y: s)
        ctx.setLineWidth(lineWidth * (d.sw ?? 1.6) / 1.6 * 24 / max(d.w, 1) * (rect.width < 15 ? 1.08 : 1))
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

    /// 图标图片。color 为空时是模板图（跟随控件状态着色）。
    public static func image(_ name: String, size: CGFloat = 16, color: NSColor? = nil) -> NSImage {
        let key = "\(name)|\(size)|\(color.map { $0.description } ?? "t")"
        if let im = cache[key] { return im }
        let def = defs[name]
        let template = color == nil && def?.color == nil && !(def?.parts.contains { $0.color != nil } ?? false)
        let im = NSImage(size: NSSize(width: size, height: size), flipped: true) { rect in
            guard let ctx = NSGraphicsContext.current?.cgContext else { return false }
            Icons.draw(name, in: rect, color: color ?? .black, ctx: ctx)
            return true
        }
        im.isTemplate = template
        im.accessibilityDescription = name
        if cache.count > 600 { cache.removeAll() }
        cache[key] = im
        return im
    }

    /// 文件类型图标（按扩展名，§6.6）。
    public static func fileIcon(_ name: String) -> String {
        let ext = (name as NSString).pathExtension.lowercased()
        switch ext {
        case "png", "jpg", "jpeg", "gif", "webp", "heic", "bmp", "svg", "tiff": return has("image") ? "image" : "file"
        case "mp4", "mov", "m4v", "webm", "avi", "mkv": return has("video") ? "video" : "file"
        case "mp3", "wav", "m4a", "aac", "flac", "ogg": return has("audio") ? "audio" : "file"
        case "pdf": return has("file-pdf") ? "file-pdf" : "file"
        case "zip", "rar", "7z", "gz", "tar", "bz2", "xz": return has("archive") ? "archive" : "file"
        case "md", "txt", "csv", "json", "yaml", "yml", "xml", "log": return has("file-text") ? "file-text" : "file"
        default: return "file"
        }
    }
}

// MARK: - SVG 片段与路径解析

/// 网页版图标的 SVG 片段：<path d>、<circle>、<rect>、<line>、<polyline>、<polygon>、<ellipse>，
/// 属性 fill="currentColor"、stroke="none"、opacity。
enum SVGMarkup {
    nonisolated static func parse(_ s: String) -> Icons.Def {
        var parts: [Icons.Part] = []
        var i = s.startIndex
        while let lt = s[i...].firstIndex(of: "<") {
            guard let gt = s[lt...].firstIndex(of: ">") else { break }
            let tag = String(s[s.index(after: lt)..<gt])
            i = s.index(after: gt)
            if tag.hasPrefix("/") { continue }
            let name = String(tag.prefix { $0 != " " && $0 != "/" })
            let a = attrs(tag)
            let p = CGMutablePath()
            func n(_ k: String) -> CGFloat { CGFloat(Double(a[k] ?? "") ?? 0) }
            switch name {
            case "path": p.addPath(SVGPath.parse(a["d"] ?? ""))
            case "circle": p.addEllipse(in: CGRect(x: n("cx") - n("r"), y: n("cy") - n("r"), width: n("r") * 2, height: n("r") * 2))
            case "ellipse": p.addEllipse(in: CGRect(x: n("cx") - n("rx"), y: n("cy") - n("ry"), width: n("rx") * 2, height: n("ry") * 2))
            case "rect":
                let r = CGRect(x: n("x"), y: n("y"), width: n("width"), height: n("height"))
                let rx = a["rx"] != nil ? n("rx") : n("ry")
                if rx > 0 { p.addRoundedRect(in: r, cornerWidth: min(rx, r.width / 2), cornerHeight: min(rx, r.height / 2)) } else { p.addRect(r) }
            case "line": p.move(to: CGPoint(x: n("x1"), y: n("y1"))); p.addLine(to: CGPoint(x: n("x2"), y: n("y2")))
            case "polyline", "polygon":
                let nums = SVGPath.numbers(a["points"] ?? "")
                var k = 0
                while k + 1 < nums.count {
                    let pt = CGPoint(x: nums[k], y: nums[k + 1])
                    if k == 0 { p.move(to: pt) } else { p.addLine(to: pt) }
                    k += 2
                }
                if name == "polygon" { p.closeSubpath() }
            default: continue
            }
            let fill = a["fill"].map { $0 != "none" } ?? false
            let stroke = a["stroke"].map { $0 != "none" } ?? true
            let op = CGFloat(Double(a["opacity"] ?? a["fill-opacity"] ?? "1") ?? 1)
            let dash = SVGPath.numbers(a["stroke-dasharray"] ?? "")
            let col = a["fill"].flatMap { $0.hasPrefix("#") ? NSColor(hex: $0) : nil } ?? a["stroke"].flatMap { $0.hasPrefix("#") ? NSColor(hex: $0) : nil }
            parts.append(Icons.Part(path: p, stroke: stroke, fill: fill, opacity: op > 0 && op < 1 ? op : 1, dash: dash, color: col))
        }
        return Icons.Def(w: 24, h: 24, parts: parts, color: nil)
    }

    nonisolated static func attrs(_ tag: String) -> [String: String] {
        var out: [String: String] = [:]
        var rest = Substring(tag)
        while let eq = rest.firstIndex(of: "=") {
            let key = rest[..<eq].split(separator: " ").last.map(String.init) ?? ""
            let after = rest[rest.index(after: eq)...]
            guard let q = after.first, q == "\"" || q == "'" else { break }
            let body = after.dropFirst()
            guard let end = body.firstIndex(of: q) else { break }
            out[key] = String(body[..<end])
            rest = body[body.index(after: end)...]
        }
        return out
    }
}

/// SVG 路径数据（M L H V C S Q T A Z，大小写都认）→ CGPath。
enum SVGPath {
    nonisolated static func numbers(_ s: String) -> [CGFloat] {
        var out: [CGFloat] = []
        var cur = ""
        var hasDot = false
        var hasExp = false
        func flush() { if let d = Double(cur) { out.append(CGFloat(d)) }; cur = ""; hasDot = false; hasExp = false }
        for ch in s {
            if ch.isNumber { cur.append(ch); continue }
            if ch == "." {
                if hasDot || hasExp { flush() }
                hasDot = true; cur.append(ch); continue
            }
            if ch == "-" || ch == "+" {
                if let l = cur.last, l == "e" || l == "E" { cur.append(ch); continue }
                flush(); cur.append(ch); continue
            }
            if ch == "e" || ch == "E" { hasExp = true; cur.append(ch); continue }
            flush()
        }
        flush()
        return out
    }

    nonisolated static func parse(_ d: String) -> CGPath {
        let p = CGMutablePath()
        var cmds: [(Character, [CGFloat])] = []
        var curCmd: Character?
        var buf = ""
        for ch in d {
            if ch.isLetter && ch != "e" && ch != "E" {
                if let c = curCmd { cmds.append((c, numbers(buf))) }
                curCmd = ch
                buf = ""
            } else {
                buf.append(ch)
            }
        }
        if let c = curCmd { cmds.append((c, numbers(buf))) }
        var cur = CGPoint.zero, start = CGPoint.zero, lastCtrl: CGPoint?
        var lastQ: CGPoint?
        for (c, n) in cmds {
            let rel = c.isLowercase
            let C = Character(c.uppercased())
            func pt(_ x: CGFloat, _ y: CGFloat) -> CGPoint { rel ? CGPoint(x: cur.x + x, y: cur.y + y) : CGPoint(x: x, y: y) }
            var k = 0
            switch C {
            case "M":
                var first = true
                while k + 1 < n.count {
                    let q = pt(n[k], n[k + 1])
                    if first { p.move(to: q); start = q; first = false } else { p.addLine(to: q) }
                    cur = q; k += 2
                }
                lastCtrl = nil; lastQ = nil
            case "L":
                while k + 1 < n.count { let q = pt(n[k], n[k + 1]); if p.isEmpty { p.move(to: q) } else { p.addLine(to: q) }; cur = q; k += 2 }
                lastCtrl = nil; lastQ = nil
            case "H":
                while k < n.count { let q = CGPoint(x: rel ? cur.x + n[k] : n[k], y: cur.y); p.addLine(to: q); cur = q; k += 1 }
                lastCtrl = nil; lastQ = nil
            case "V":
                while k < n.count { let q = CGPoint(x: cur.x, y: rel ? cur.y + n[k] : n[k]); p.addLine(to: q); cur = q; k += 1 }
                lastCtrl = nil; lastQ = nil
            case "C":
                while k + 5 < n.count {
                    let c1 = pt(n[k], n[k + 1]), c2 = pt(n[k + 2], n[k + 3]), e = pt(n[k + 4], n[k + 5])
                    if p.isEmpty { p.move(to: cur) }
                    p.addCurve(to: e, control1: c1, control2: c2)
                    lastCtrl = c2; cur = e; k += 6
                }
                lastQ = nil
            case "S":
                while k + 3 < n.count {
                    let c1 = lastCtrl.map { CGPoint(x: 2 * cur.x - $0.x, y: 2 * cur.y - $0.y) } ?? cur
                    let c2 = pt(n[k], n[k + 1]), e = pt(n[k + 2], n[k + 3])
                    p.addCurve(to: e, control1: c1, control2: c2)
                    lastCtrl = c2; cur = e; k += 4
                }
                lastQ = nil
            case "Q":
                while k + 3 < n.count {
                    let c1 = pt(n[k], n[k + 1]), e = pt(n[k + 2], n[k + 3])
                    p.addQuadCurve(to: e, control: c1)
                    lastQ = c1; cur = e; k += 4
                }
                lastCtrl = nil
            case "T":
                while k + 1 < n.count {
                    let c1 = lastQ.map { CGPoint(x: 2 * cur.x - $0.x, y: 2 * cur.y - $0.y) } ?? cur
                    let e = pt(n[k], n[k + 1])
                    p.addQuadCurve(to: e, control: c1)
                    lastQ = c1; cur = e; k += 2
                }
                lastCtrl = nil
            case "A":
                while k + 6 < n.count {
                    let e = pt(n[k + 5], n[k + 6])
                    arc(p, from: cur, to: e, rx: n[k], ry: n[k + 1], rot: n[k + 2], large: n[k + 3] != 0, sweep: n[k + 4] != 0)
                    cur = e; k += 7
                }
                lastCtrl = nil; lastQ = nil
            case "Z":
                if !p.isEmpty { p.closeSubpath() }
                cur = start; lastCtrl = nil; lastQ = nil
            default: break
            }
        }
        return p
    }

    /// 椭圆弧（SVG 端点参数化 → 中心参数化，再拆成三次贝塞尔）。
    nonisolated static func arc(_ p: CGMutablePath, from a: CGPoint, to b: CGPoint, rx rx0: CGFloat, ry ry0: CGFloat, rot: CGFloat, large: Bool, sweep: Bool) {
        var rx = abs(rx0), ry = abs(ry0)
        if rx == 0 || ry == 0 || a == b { p.addLine(to: b); return }
        let phi = rot * .pi / 180
        let cosP = cos(phi), sinP = sin(phi)
        let dx = (a.x - b.x) / 2, dy = (a.y - b.y) / 2
        let x1 = cosP * dx + sinP * dy, y1 = -sinP * dx + cosP * dy
        let lam = (x1 * x1) / (rx * rx) + (y1 * y1) / (ry * ry)
        if lam > 1 { rx *= sqrt(lam); ry *= sqrt(lam) }
        let num = rx * rx * ry * ry - rx * rx * y1 * y1 - ry * ry * x1 * x1
        let den = rx * rx * y1 * y1 + ry * ry * x1 * x1
        var co = sqrt(max(0, num / den))
        if large == sweep { co = -co }
        let cx1 = co * rx * y1 / ry, cy1 = -co * ry * x1 / rx
        let cx = cosP * cx1 - sinP * cy1 + (a.x + b.x) / 2
        let cy = sinP * cx1 + cosP * cy1 + (a.y + b.y) / 2
        func ang(_ ux: CGFloat, _ uy: CGFloat, _ vx: CGFloat, _ vy: CGFloat) -> CGFloat {
            let d = (ux * vx + uy * vy) / (hypot(ux, uy) * hypot(vx, vy))
            let s: CGFloat = (ux * vy - uy * vx) < 0 ? -1 : 1
            return s * acos(max(-1, min(1, d)))
        }
        let t1 = ang(1, 0, (x1 - cx1) / rx, (y1 - cy1) / ry)
        var dt = ang((x1 - cx1) / rx, (y1 - cy1) / ry, (-x1 - cx1) / rx, (-y1 - cy1) / ry)
        if !sweep && dt > 0 { dt -= 2 * .pi } else if sweep && dt < 0 { dt += 2 * .pi }
        let segs = max(1, Int(ceil(abs(dt) / (.pi / 2))))
        let delta = dt / CGFloat(segs)
        let t = 4 / 3 * tan(delta / 4)
        var th = t1
        for _ in 0..<segs {
            let c1 = cos(th), s1 = sin(th), c2 = cos(th + delta), s2 = sin(th + delta)
            func map(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: cx + rx * x * cosP - ry * y * sinP, y: cy + rx * x * sinP + ry * y * cosP) }
            let p1 = map(c1 - t * s1, s1 + t * c1), p2 = map(c2 + t * s2, s2 - t * c2), e = map(c2, s2)
            p.addCurve(to: e, control1: p1, control2: p2)
            th += delta
        }
    }
}
