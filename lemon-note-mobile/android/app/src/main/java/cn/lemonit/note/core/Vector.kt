package cn.lemonit.note.core

import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.atan2
import kotlin.math.ceil
import kotlin.math.cos
import kotlin.math.sin
import kotlin.math.sqrt
import kotlin.math.tan

/** 路径命令（绝对坐标）：M、L（1 点）、Q（2 点）、C（3 点）、Z。与 Scene / 图标下发的格式一致（§12.4、Lemi §8.2）。 */
class Seg(val op: Char, val v: FloatArray) {
    override fun toString() = op + v.joinToString(",") { if (it == it.toInt().toFloat()) it.toInt().toString() else it.toString() }
}

/** 一个图标：w×h 视窗下的若干部件。 */
class VIcon(val w: Float, val h: Float, val parts: List<VIconPart>, val color: Int? = null)

class VIconPart(
    val segs: List<Seg>,
    val stroke: Boolean,
    val fill: Boolean,
    val opacity: Float = 1f,
    val dash: FloatArray? = null,
    val color: Int? = null,
    /** 线宽（24 视窗单位），缺省 1.6。 */
    val sw: Float = 1.6f,
)

object Colors {
    /** "#rgb" / "#rrggbb" / "#rrggbbaa" / "rgba(r,g,b,a)" → ARGB；解析不了返回 null。 */
    fun parse(s: String?): Int? {
        if (s.isNullOrBlank()) return null
        val t = s.trim()
        if (t.startsWith("#")) {
            val h = t.substring(1)
            return try {
                when (h.length) {
                    3 -> {
                        val r = h[0].digitToInt(16) * 17
                        val g = h[1].digitToInt(16) * 17
                        val b = h[2].digitToInt(16) * 17
                        argb(255, r, g, b)
                    }
                    6 -> (0xFF000000.toInt()) or h.toLong(16).toInt()
                    8 -> {
                        val rgb = h.substring(0, 6).toLong(16).toInt()
                        val a = h.substring(6, 8).toInt(16)
                        (a shl 24) or rgb
                    }
                    else -> null
                }
            } catch (_: Exception) {
                null
            }
        }
        if (t.startsWith("rgb")) {
            val nums = t.substringAfter('(').substringBefore(')').split(',').map { it.trim() }
            if (nums.size < 3) return null
            val r = nums[0].toFloatOrNull() ?: return null
            val g = nums[1].toFloatOrNull() ?: return null
            val b = nums[2].toFloatOrNull() ?: return null
            val a = nums.getOrNull(3)?.toFloatOrNull() ?: 1f
            return argb((a * 255).toInt().coerceIn(0, 255), r.toInt(), g.toInt(), b.toInt())
        }
        return null
    }

    fun argb(a: Int, r: Int, g: Int, b: Int) = (a shl 24) or (r shl 16) or (g shl 8) or b

    fun withAlpha(c: Int, alpha: Float): Int {
        val a = ((c ushr 24) * alpha).toInt().coerceIn(0, 255)
        return (a shl 24) or (c and 0xFFFFFF)
    }
}

/** SVG 路径数据解析成绝对坐标的 M / L / Q / C / Z（弧线转三次贝塞尔）。只给图标兜底用，Scene 下发的已经是命令数组。 */
object SvgPath {
    fun parse(d: String): List<Seg> {
        val out = ArrayList<Seg>()
        val tok = Tokenizer(d)
        var cx = 0f
        var cy = 0f
        var sx = 0f
        var sy = 0f
        var lastCtrlX = 0f
        var lastCtrlY = 0f
        var lastOp = ' '
        var cmd = ' '
        while (true) {
            tok.skipSep()
            if (tok.eof()) break
            val c = tok.peek()
            if (c.isLetter()) {
                cmd = c
                tok.i++
            } else if (cmd == ' ') break
            val rel = cmd.isLowerCase()
            when (cmd.uppercaseChar()) {
                'M' -> {
                    var x = tok.num()
                    var y = tok.num()
                    if (rel) { x += cx; y += cy }
                    out.add(Seg('M', floatArrayOf(x, y)))
                    cx = x; cy = y; sx = x; sy = y
                    // M 之后的隐式坐标对是 L
                    cmd = if (rel) 'l' else 'L'
                    lastOp = 'M'
                }
                'L' -> {
                    var x = tok.num()
                    var y = tok.num()
                    if (rel) { x += cx; y += cy }
                    out.add(Seg('L', floatArrayOf(x, y)))
                    cx = x; cy = y; lastOp = 'L'
                }
                'H' -> {
                    var x = tok.num()
                    if (rel) x += cx
                    out.add(Seg('L', floatArrayOf(x, cy)))
                    cx = x; lastOp = 'L'
                }
                'V' -> {
                    var y = tok.num()
                    if (rel) y += cy
                    out.add(Seg('L', floatArrayOf(cx, y)))
                    cy = y; lastOp = 'L'
                }
                'C' -> {
                    val a = FloatArray(6) { tok.num() }
                    if (rel) for (k in 0 until 6) a[k] += if (k % 2 == 0) cx else cy
                    out.add(Seg('C', a))
                    lastCtrlX = a[2]; lastCtrlY = a[3]; cx = a[4]; cy = a[5]; lastOp = 'C'
                }
                'S' -> {
                    val a = FloatArray(4) { tok.num() }
                    if (rel) for (k in 0 until 4) a[k] += if (k % 2 == 0) cx else cy
                    val x1 = if (lastOp == 'C') 2 * cx - lastCtrlX else cx
                    val y1 = if (lastOp == 'C') 2 * cy - lastCtrlY else cy
                    out.add(Seg('C', floatArrayOf(x1, y1, a[0], a[1], a[2], a[3])))
                    lastCtrlX = a[0]; lastCtrlY = a[1]; cx = a[2]; cy = a[3]; lastOp = 'C'
                }
                'Q' -> {
                    val a = FloatArray(4) { tok.num() }
                    if (rel) for (k in 0 until 4) a[k] += if (k % 2 == 0) cx else cy
                    out.add(Seg('Q', a))
                    lastCtrlX = a[0]; lastCtrlY = a[1]; cx = a[2]; cy = a[3]; lastOp = 'Q'
                }
                'T' -> {
                    var x = tok.num()
                    var y = tok.num()
                    if (rel) { x += cx; y += cy }
                    val x1 = if (lastOp == 'Q') 2 * cx - lastCtrlX else cx
                    val y1 = if (lastOp == 'Q') 2 * cy - lastCtrlY else cy
                    out.add(Seg('Q', floatArrayOf(x1, y1, x, y)))
                    lastCtrlX = x1; lastCtrlY = y1; cx = x; cy = y; lastOp = 'Q'
                }
                'A' -> {
                    val rx = tok.num()
                    val ry = tok.num()
                    val rot = tok.num()
                    val large = tok.flag()
                    val sweep = tok.flag()
                    var x = tok.num()
                    var y = tok.num()
                    if (rel) { x += cx; y += cy }
                    arcToCubic(out, cx, cy, rx, ry, rot, large, sweep, x, y)
                    cx = x; cy = y; lastOp = 'A'
                }
                'Z' -> {
                    out.add(Seg('Z', FloatArray(0)))
                    cx = sx; cy = sy; lastOp = 'Z'
                    cmd = ' '
                }
                else -> break
            }
        }
        return out
    }

    /** SVG 弧线（端点参数化）转三次贝塞尔，每段不超过 90°。 */
    fun arcToCubic(out: MutableList<Seg>, x1: Float, y1: Float, rxIn: Float, ryIn: Float, angle: Float, large: Boolean, sweep: Boolean, x2: Float, y2: Float) {
        if (x1 == x2 && y1 == y2) return
        var rx = abs(rxIn).toDouble()
        var ry = abs(ryIn).toDouble()
        if (rx == 0.0 || ry == 0.0) {
            out.add(Seg('L', floatArrayOf(x2, y2)))
            return
        }
        val phi = angle * PI / 180
        val cosP = cos(phi)
        val sinP = sin(phi)
        val dx = (x1 - x2) / 2.0
        val dy = (y1 - y2) / 2.0
        val x1p = cosP * dx + sinP * dy
        val y1p = -sinP * dx + cosP * dy
        val lambda = (x1p * x1p) / (rx * rx) + (y1p * y1p) / (ry * ry)
        if (lambda > 1) {
            rx *= sqrt(lambda); ry *= sqrt(lambda)
        }
        val num = rx * rx * ry * ry - rx * rx * y1p * y1p - ry * ry * x1p * x1p
        val den = rx * rx * y1p * y1p + ry * ry * x1p * x1p
        var coef = if (den == 0.0) 0.0 else sqrt(maxOf(0.0, num / den))
        if (large == sweep) coef = -coef
        val cxp = coef * rx * y1p / ry
        val cyp = -coef * ry * x1p / rx
        val cxa = cosP * cxp - sinP * cyp + (x1 + x2) / 2.0
        val cya = sinP * cxp + cosP * cyp + (y1 + y2) / 2.0
        fun ang(ux: Double, uy: Double, vx: Double, vy: Double): Double {
            val a = atan2(ux * vy - uy * vx, ux * vx + uy * vy)
            return a
        }
        val t1 = ang(1.0, 0.0, (x1p - cxp) / rx, (y1p - cyp) / ry)
        var dt = ang((x1p - cxp) / rx, (y1p - cyp) / ry, (-x1p - cxp) / rx, (-y1p - cyp) / ry)
        if (!sweep && dt > 0) dt -= 2 * PI
        if (sweep && dt < 0) dt += 2 * PI
        val n = ceil(abs(dt) / (PI / 2)).toInt().coerceAtLeast(1)
        val step = dt / n
        val k = 4.0 / 3.0 * tan(step / 4)
        var t = t1
        for (i in 0 until n) {
            val c1 = cos(t)
            val s1 = sin(t)
            val c2 = cos(t + step)
            val s2 = sin(t + step)
            val p1x = c1 - k * s1
            val p1y = s1 + k * c1
            val p2x = c2 + k * s2
            val p2y = s2 - k * c2
            fun mapX(x: Double, y: Double) = (cosP * rx * x - sinP * ry * y + cxa).toFloat()
            fun mapY(x: Double, y: Double) = (sinP * rx * x + cosP * ry * y + cya).toFloat()
            out.add(Seg('C', floatArrayOf(mapX(p1x, p1y), mapY(p1x, p1y), mapX(p2x, p2y), mapY(p2x, p2y), mapX(c2, s2), mapY(c2, s2))))
            t += step
        }
    }

    /** 椭圆转 4 段三次贝塞尔。 */
    fun ellipse(cx: Float, cy: Float, rx: Float, ry: Float): List<Seg> {
        val k = 0.5522848f
        return listOf(
            Seg('M', floatArrayOf(cx + rx, cy)),
            Seg('C', floatArrayOf(cx + rx, cy + ry * k, cx + rx * k, cy + ry, cx, cy + ry)),
            Seg('C', floatArrayOf(cx - rx * k, cy + ry, cx - rx, cy + ry * k, cx - rx, cy)),
            Seg('C', floatArrayOf(cx - rx, cy - ry * k, cx - rx * k, cy - ry, cx, cy - ry)),
            Seg('C', floatArrayOf(cx + rx * k, cy - ry, cx + rx, cy - ry * k, cx + rx, cy)),
            Seg('Z', FloatArray(0)),
        )
    }

    fun roundRect(x: Float, y: Float, w: Float, h: Float, rIn: Float): List<Seg> {
        val r = minOf(rIn, w / 2, h / 2)
        if (r <= 0f) return listOf(
            Seg('M', floatArrayOf(x, y)), Seg('L', floatArrayOf(x + w, y)), Seg('L', floatArrayOf(x + w, y + h)),
            Seg('L', floatArrayOf(x, y + h)), Seg('Z', FloatArray(0)),
        )
        val k = 0.5522848f * r
        return listOf(
            Seg('M', floatArrayOf(x + r, y)),
            Seg('L', floatArrayOf(x + w - r, y)),
            Seg('C', floatArrayOf(x + w - r + k, y, x + w, y + r - k, x + w, y + r)),
            Seg('L', floatArrayOf(x + w, y + h - r)),
            Seg('C', floatArrayOf(x + w, y + h - r + k, x + w - r + k, y + h, x + w - r, y + h)),
            Seg('L', floatArrayOf(x + r, y + h)),
            Seg('C', floatArrayOf(x + r - k, y + h, x, y + h - r + k, x, y + h - r)),
            Seg('L', floatArrayOf(x, y + r)),
            Seg('C', floatArrayOf(x, y + r - k, x + r - k, y, x + r, y)),
            Seg('Z', FloatArray(0)),
        )
    }

    private class Tokenizer(val s: String) {
        var i = 0
        fun eof() = i >= s.length
        fun peek() = s[i]
        fun skipSep() {
            while (i < s.length && (s[i] == ' ' || s[i] == ',' || s[i] == '\n' || s[i] == '\t' || s[i] == '\r')) i++
        }

        fun flag(): Boolean {
            skipSep()
            if (i >= s.length) return false
            val c = s[i++]
            return c == '1'
        }

        fun num(): Float {
            skipSep()
            val start = i
            if (i < s.length && (s[i] == '-' || s[i] == '+')) i++
            var dot = false
            while (i < s.length) {
                val c = s[i]
                if (c.isDigit()) i++
                else if (c == '.' && !dot) { dot = true; i++ }
                else if ((c == 'e' || c == 'E') && i + 1 < s.length) {
                    i++
                    if (s[i] == '-' || s[i] == '+') i++
                } else break
            }
            return s.substring(start, i).toFloatOrNull() ?: 0f
        }
    }
}

/** 图标集合（§12.2 core.icons）。 */
class IconSet(val icons: Map<String, VIcon>) {
    operator fun get(name: String): VIcon? = icons[name]

    companion object {
        val EMPTY = IconSet(emptyMap())

        /** 解析 core.icons 的返回 {icons: {名: {w, h, parts: [{d, stroke, fill, opacity?, dash?, color?}], color?}}}。 */
        fun fromCore(r: JObj): IconSet {
            val out = HashMap<String, VIcon>()
            for ((name, v) in r.obj("icons")) {
                val o = v.asObj()
                val parts = o.arr("parts").map { p ->
                    val po = p.asObj()
                    VIconPart(
                        segs = segsFromJson(po.arr("d")),
                        stroke = po.bool("stroke"),
                        fill = po.bool("fill"),
                        opacity = if (po.containsKey("opacity")) po.dbl("opacity").toFloat() else 1f,
                        dash = po.arr("dash").takeIf { it.isNotEmpty() }?.map { it.asFloat() }?.toFloatArray(),
                        color = Colors.parse(po.str("color")),
                        sw = if (po.containsKey("sw")) po.dbl("sw").toFloat() else if (o.containsKey("sw")) o.dbl("sw").toFloat() else 1.6f,
                    )
                }
                out[name] = VIcon(o.dbl("w", 24.0).toFloat(), o.dbl("h", 24.0).toFloat(), parts, Colors.parse(o.str("color")))
            }
            return IconSet(out)
        }

        /** [["M",x,y],["C",...],["Z"]] → Seg 列表。 */
        fun segsFromJson(d: JArr): List<Seg> = d.mapNotNull { c ->
            val a = c.asArr()
            val op = a.firstOrNull().asStr().firstOrNull() ?: return@mapNotNull null
            Seg(op, FloatArray(a.size - 1) { a[it + 1].asFloat() })
        }

        /**
         * 兜底：直接解析网页版 icons.ts（`名: '<path d="…"/>…'`），核心还没接上 core.icons 时用。
         * 元素只有 path / circle / rect / line / polyline / ellipse；默认描边，fill="currentColor" 为填充，stroke="none" 不描边。
         */
        fun fromIconsTs(src: String): IconSet {
            val out = HashMap<String, VIcon>()
            val line = Regex("""^\s*'?([a-z0-9-]+)'?\s*:\s*'(.*)',?\s*$""")
            for (l in src.lineSequence()) {
                val m = line.find(l) ?: continue
                out[m.groupValues[1]] = parseSvgBody(m.groupValues[2])
            }
            return IconSet(out)
        }

        private val elemRe = Regex("""<(path|circle|rect|line|polyline|polygon|ellipse)\s([^>]*?)/?>""")
        private val attrRe = Regex("""([a-zA-Z-]+)="([^"]*)"""")

        fun parseSvgBody(body: String): VIcon {
            val parts = ArrayList<VIconPart>()
            for (m in elemRe.findAll(body)) {
                val attrs = attrRe.findAll(m.groupValues[2]).associate { it.groupValues[1] to it.groupValues[2] }
                fun f(k: String) = attrs[k]?.toFloatOrNull() ?: 0f
                val segs: List<Seg> = when (m.groupValues[1]) {
                    "path" -> SvgPath.parse(attrs["d"] ?: "")
                    "circle" -> SvgPath.ellipse(f("cx"), f("cy"), f("r"), f("r"))
                    "ellipse" -> SvgPath.ellipse(f("cx"), f("cy"), f("rx"), f("ry"))
                    "rect" -> SvgPath.roundRect(f("x"), f("y"), f("width"), f("height"), attrs["rx"]?.toFloatOrNull() ?: 0f)
                    "line" -> listOf(Seg('M', floatArrayOf(f("x1"), f("y1"))), Seg('L', floatArrayOf(f("x2"), f("y2"))))
                    else -> {
                        val pts = (attrs["points"] ?: "").split(Regex("[\\s,]+")).mapNotNull { it.toFloatOrNull() }
                        val l = ArrayList<Seg>()
                        var k = 0
                        while (k + 1 < pts.size) {
                            l.add(Seg(if (k == 0) 'M' else 'L', floatArrayOf(pts[k], pts[k + 1])))
                            k += 2
                        }
                        if (m.groupValues[1] == "polygon") l.add(Seg('Z', FloatArray(0)))
                        l
                    }
                }
                val fill = attrs["fill"].let { it != null && it != "none" }
                val stroke = attrs["stroke"] != "none"
                parts.add(VIconPart(segs, stroke, fill, attrs["opacity"]?.toFloatOrNull() ?: 1f, null, null))
            }
            return VIcon(24f, 24f, parts)
        }
    }
}
