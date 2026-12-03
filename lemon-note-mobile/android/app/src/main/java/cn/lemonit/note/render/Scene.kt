package cn.lemonit.note.render

import cn.lemonit.note.core.Colors
import cn.lemonit.note.core.IconSet
import cn.lemonit.note.core.JArr
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Seg
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asArr
import cn.lemonit.note.core.asFloat
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.dbl
import cn.lemonit.note.core.int
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str

/** 填充：纯色或线性渐变（Lemi §8.4）。 */
sealed class SPaint {
    data class Solid(val color: Int) : SPaint()
    data class Linear(val x1: Float, val y1: Float, val x2: Float, val y2: Float, val stops: List<Pair<Float, Int>>) : SPaint()
}

/** 绘制元素（公共字段：tip、act、id）。 */
sealed class SItem {
    var tip: Int = -1
    var act: Int = -1
    var id: String = ""

    class Rect(val x: Float, val y: Float, val w: Float, val h: Float, val r: Float, val fill: SPaint?, val stroke: Int?, val sw: Float, val dash: FloatArray?) : SItem()
    class Line(val x1: Float, val y1: Float, val x2: Float, val y2: Float, val stroke: Int, val sw: Float, val dash: FloatArray?, val cap: String) : SItem()
    class Path(val segs: List<Seg>, val fill: SPaint?, val stroke: Int?, val sw: Float, val dash: FloatArray?, val cap: String, val join: String, val evenOdd: Boolean) : SItem()
    class Circle(val cx: Float, val cy: Float, val r: Float, val fill: SPaint?, val stroke: Int?, val sw: Float) : SItem()
    class Text(
        val x: Float, val y: Float, val s: String, val size: Float, val color: Int, val bold: Boolean, val mono: Boolean,
        val anchor: String, val base: String, val rot: Float, val maxW: Float, val italic: Boolean, val deco: String, val lh: Float,
    ) : SItem()
    class Group(val items: List<SItem>, val clip: FloatArray?, val opacity: Float, val tx: Float, val ty: Float) : SItem()
    class Image(val src: String, val x: Float, val y: Float, val w: Float, val h: Float, val crop: FloatArray?, val clip: FloatArray?, val r: Float, val opacity: Float) : SItem()
    class Glyph(val g: String, val x: Float, val y: Float, val size: Float, val fill: Int) : SItem()
}

data class STip(val title: String, val rows: List<Triple<Int?, String, String>>)

class AxisTip(val x0: Float, val x1: Float, val y0: Float, val y1: Float, val lineX: Float?, val lineY: Float?, val tip: Int)

/** 一张图的绘制指令（§12、Lemi §8.4 + Lemon Note 扩展 image / glyph / path 的 rule、rough）。 */
class Scene(
    val w: Float,
    val h: Float,
    val bg: Int?,
    val items: List<SItem>,
    val tips: List<STip>,
    val acts: List<JObj>,
    val glyphs: Map<String, List<Seg>>,
    val axisTips: List<AxisTip>,
    val pointerColor: Int?,
    val raw: JObj,
) {
    /** 元素总数（资源计数用）。 */
    val size: Int by lazy {
        fun count(l: List<SItem>): Int = l.sumOf { if (it is SItem.Group) 1 + count(it.items) else 1 }
        count(items)
    }

    /** 命中测试：倒序找第一个包含该点、带 tip / act / id 的元素（group 带的话命中组内任何元素都算）。 */
    fun hit(x: Float, y: Float): SItem? {
        fun inside(it: SItem, px: Float, py: Float): Boolean = when (it) {
            is SItem.Rect -> px >= it.x && px <= it.x + it.w && py >= it.y && py <= it.y + it.h
            is SItem.Circle -> (px - it.cx) * (px - it.cx) + (py - it.cy) * (py - it.cy) <= it.r * it.r
            is SItem.Path -> bounds(it.segs).let { b -> px >= b[0] && px <= b[2] && py >= b[1] && py <= b[3] }
            is SItem.Text -> {
                val w = it.s.length * it.size * 0.6f
                val left = when (it.anchor) { "middle" -> it.x - w / 2; "end" -> it.x - w; else -> it.x }
                px >= left && px <= left + w && py >= it.y - it.size && py <= it.y + it.size * 0.3f
            }
            is SItem.Image -> px >= it.x && px <= it.x + it.w && py >= it.y && py <= it.y + it.h
            is SItem.Line -> false
            is SItem.Glyph -> false
            is SItem.Group -> it.items.any { c -> inside(c, px - it.tx, py - it.ty) }
        }
        fun walk(list: List<SItem>, px: Float, py: Float): SItem? {
            for (k in list.indices.reversed()) {
                val it = list[k]
                val tagged = it.tip >= 0 || it.act >= 0 || it.id.isNotEmpty()
                if (it is SItem.Group) {
                    if (tagged && inside(it, px, py)) return it
                    walk(it.items, px - it.tx, py - it.ty)?.let { r -> return r }
                } else if (tagged && inside(it, px, py)) return it
            }
            return null
        }
        return walk(items, x, y)
    }

    fun axisTipAt(x: Float, y: Float): AxisTip? = axisTips.firstOrNull { x >= it.x0 && x <= it.x1 && y >= it.y0 && y <= it.y1 }

    companion object {
        /** 解析绘制指令；不认识的元素类型忽略（新版核心可能增加类型）。 */
        fun parse(o: JObj): Scene {
            val glyphs = HashMap<String, List<Seg>>()
            for ((k, v) in o.obj("glyphs")) glyphs[k] = IconSet.segsFromJson(v.asArr())
            val ap = o.obj("axis_pointer")
            return Scene(
                o.dbl("w").toFloat(), o.dbl("h").toFloat(), Colors.parse(o.str("bg")),
                items(o.arr("items"), 0),
                o.arr("tips").map { t ->
                    val to = t.asObj()
                    STip(to.str("title"), to.arr("rows").map { r -> val ro = r.asObj(); Triple(Colors.parse(ro.str("color")), ro.str("label"), ro.str("value")) })
                },
                o.arr("acts").map { it.asObj() },
                glyphs,
                o.arr("axis_tips").map { a ->
                    val x = a.asObj()
                    AxisTip(
                        x.dbl("x0").toFloat(), x.dbl("x1").toFloat(), x.dbl("y0").toFloat(), x.dbl("y1").toFloat(),
                        x["line_x"]?.asFloat(), x["line_y"]?.asFloat(), x.int("tip"),
                    )
                },
                Colors.parse(ap.str("color")),
                o,
            )
        }

        private fun nums(v: Any?): FloatArray? = (v as? List<*>)?.takeIf { it.isNotEmpty() }?.map { it.asFloat() }?.toFloatArray()

        private fun paint(v: Any?): SPaint? = when (v) {
            is String -> Colors.parse(v)?.let { SPaint.Solid(it) }
            is Map<*, *> -> {
                val o = v.asObj()
                val l = nums(o["lin"]) ?: floatArrayOf(0f, 0f, 0f, 0f)
                SPaint.Linear(
                    l.getOrElse(0) { 0f }, l.getOrElse(1) { 0f }, l.getOrElse(2) { 0f }, l.getOrElse(3) { 0f },
                    o.arr("stops").mapNotNull { s -> val a = s.asArr(); Colors.parse(a.getOrNull(1) as? String)?.let { a.getOrNull(0).asFloat() to it } },
                )
            }
            else -> null
        }

        private fun items(list: JArr, depth: Int): List<SItem> {
            if (depth > 64) return emptyList()
            val out = ArrayList<SItem>(list.size)
            for (raw in list) {
                val o = raw.asObj()
                fun f(k: String, d: Float = 0f) = o[k]?.asFloat() ?: d
                val sw = f("sw", 1f).let { if (it == 0f) 1f else it }
                val it: SItem = when (o.str("t", o.str("k"))) {
                    "rect" -> SItem.Rect(f("x"), f("y"), f("w"), f("h"), f("r"), paint(o["fill"]), Colors.parse(o.str("stroke")), sw, nums(o["dash"]))
                    "line" -> SItem.Line(f("x1"), f("y1"), f("x2"), f("y2"), Colors.parse(o.str("stroke")) ?: 0xFF000000.toInt(), sw, nums(o["dash"]), o.str("cap", "butt"))
                    "path" -> SItem.Path(
                        IconSet.segsFromJson(o.arr("d")), paint(o["fill"]), Colors.parse(o.str("stroke")), sw, nums(o["dash"]),
                        o.str("cap", "butt"), o.str("join", "miter"), o.str("rule") == "evenodd",
                    )
                    "circle" -> SItem.Circle(f("cx"), f("cy"), f("r"), paint(o["fill"]), Colors.parse(o.str("stroke")), sw)
                    "text" -> SItem.Text(
                        f("x"), f("y"), o.str("s"), f("size", 12f), Colors.parse(o.str("color")) ?: 0xFF000000.toInt(),
                        o.int("weight", 400) >= 600, o.str("font") == "mono", o.str("anchor", "start"), o.str("base", "alphabetic"),
                        f("rot"), f("max_w"), o.bool("italic"), o.str("deco"), f("lh"),
                    )
                    "group" -> SItem.Group(items(o.arr("items"), depth + 1), nums(o["clip"]), f("opacity", 1f).let { if (it <= 0f) 1f else it }, f("tx"), f("ty"))
                    "image" -> SItem.Image(o.str("src"), f("x"), f("y"), f("w"), f("h"), nums(o["crop"]), nums(o["clip"]), f("r"), f("opacity", 1f).let { if (it <= 0f) 1f else it })
                    "glyph" -> SItem.Glyph(o.str("g"), f("x"), f("y"), f("size", 16f), Colors.parse(o.str("fill")) ?: 0xFF000000.toInt())
                    else -> continue
                }
                if (o.containsKey("tip")) it.tip = o.int("tip", -1)
                if (o.containsKey("act")) it.act = o.int("act", -1)
                it.id = o.str("id")
                out.add(it)
            }
            return out
        }

        fun bounds(segs: List<Seg>): FloatArray {
            var x0 = Float.MAX_VALUE
            var y0 = Float.MAX_VALUE
            var x1 = -Float.MAX_VALUE
            var y1 = -Float.MAX_VALUE
            for (s in segs) {
                var k = 0
                while (k + 1 < s.v.size) {
                    x0 = minOf(x0, s.v[k]); x1 = maxOf(x1, s.v[k])
                    y0 = minOf(y0, s.v[k + 1]); y1 = maxOf(y1, s.v[k + 1])
                    k += 2
                }
            }
            return floatArrayOf(x0, y0, x1, y1)
        }
    }
}
