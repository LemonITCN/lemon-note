package cn.lemonit.note.render

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.DashPathEffect
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.Path
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.Shader
import android.graphics.Typeface
import android.text.TextUtils
import cn.lemonit.note.core.Seg

/**
 * 照绘制指令画（§12、Lemi §8.4 的约定：默认 sw=1、cap=butt、join=miter，只有描边没有 fill 的不填充；
 * 文字 base 对整块生效，多行行高按度量；group 先裁剪再平移，透明度作用于整组）。
 */
class SceneDrawer(private val images: (String) -> Bitmap?) {
    private val fill = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.FILL }
    private val stroke = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.STROKE }
    private val text = Paint(Paint.ANTI_ALIAS_FLAG)
    private val img = Paint(Paint.ANTI_ALIAS_FLAG or Paint.FILTER_BITMAP_FLAG)
    private val pathCache = HashMap<List<Seg>, Path>()

    fun draw(c: Canvas, s: Scene) {
        s.bg?.let { c.drawColor(it) }
        drawItems(c, s, s.items, 1f)
    }

    private fun path(segs: List<Seg>): Path = pathCache.getOrPut(segs) {
        Path().apply {
            for (sg in segs) {
                val v = sg.v
                when (sg.op) {
                    'M' -> moveTo(v[0], v[1])
                    'L' -> lineTo(v[0], v[1])
                    'Q' -> quadTo(v[0], v[1], v[2], v[3])
                    'C' -> cubicTo(v[0], v[1], v[2], v[3], v[4], v[5])
                    'Z' -> close()
                }
            }
        }
    }

    private fun alpha(color: Int, a: Float): Int {
        if (a >= 1f) return color
        val na = ((color ushr 24) * a).toInt().coerceIn(0, 255)
        return (na shl 24) or (color and 0xFFFFFF)
    }

    private fun setFill(p: SPaint, alpha: Float) {
        when (p) {
            is SPaint.Solid -> {
                fill.shader = null
                fill.color = alpha(p.color, alpha)
            }
            is SPaint.Linear -> {
                fill.color = 0xFF000000.toInt()
                val colors = p.stops.map { alpha(it.second, alpha) }.toIntArray()
                val pos = p.stops.map { it.first }.toFloatArray()
                fill.shader = if (colors.size >= 2) LinearGradient(p.x1, p.y1, p.x2, p.y2, colors, pos, Shader.TileMode.CLAMP) else null
                if (colors.size == 1) fill.color = colors[0]
            }
        }
    }

    private fun setStroke(color: Int, sw: Float, dash: FloatArray?, cap: String, join: String, a: Float) {
        stroke.color = alpha(color, a)
        stroke.strokeWidth = sw
        stroke.pathEffect = dash?.takeIf { it.size >= 2 }?.let { DashPathEffect(if (it.size % 2 == 0) it else it + it, 0f) }
        stroke.strokeCap = when (cap) {
            "round" -> Paint.Cap.ROUND
            "square" -> Paint.Cap.SQUARE
            else -> Paint.Cap.BUTT
        }
        stroke.strokeJoin = when (join) {
            "round" -> Paint.Join.ROUND
            "bevel" -> Paint.Join.BEVEL
            else -> Paint.Join.MITER
        }
    }

    private fun drawItems(c: Canvas, s: Scene, items: List<SItem>, a: Float) {
        for (it in items) {
            when (it) {
                is SItem.Rect -> {
                    val r = RectF(it.x, it.y, it.x + it.w, it.y + it.h)
                    it.fill?.let { f ->
                        setFill(f, a)
                        if (it.r > 0) c.drawRoundRect(r, it.r, it.r, fill) else c.drawRect(r, fill)
                    }
                    it.stroke?.let { sc ->
                        setStroke(sc, it.sw, it.dash, "butt", "miter", a)
                        if (it.r > 0) c.drawRoundRect(r, it.r, it.r, stroke) else c.drawRect(r, stroke)
                    }
                }
                is SItem.Line -> {
                    setStroke(it.stroke, it.sw, it.dash, it.cap, "miter", a)
                    c.drawLine(it.x1, it.y1, it.x2, it.y2, stroke)
                }
                is SItem.Path -> {
                    val p = path(it.segs)
                    p.fillType = if (it.evenOdd) Path.FillType.EVEN_ODD else Path.FillType.WINDING
                    it.fill?.let { f ->
                        setFill(f, a)
                        c.drawPath(p, fill)
                    }
                    it.stroke?.let { sc ->
                        setStroke(sc, it.sw, it.dash, it.cap, it.join, a)
                        c.drawPath(p, stroke)
                    }
                }
                is SItem.Circle -> {
                    it.fill?.let { f ->
                        setFill(f, a)
                        c.drawCircle(it.cx, it.cy, it.r, fill)
                    }
                    it.stroke?.let { sc ->
                        setStroke(sc, it.sw, null, "butt", "miter", a)
                        c.drawCircle(it.cx, it.cy, it.r, stroke)
                    }
                }
                is SItem.Text -> drawText(c, it, a)
                is SItem.Group -> {
                    c.save()
                    it.clip?.takeIf { cl -> cl.size >= 4 }?.let { cl -> c.clipRect(cl[0], cl[1], cl[0] + cl[2], cl[1] + cl[3]) }
                    c.translate(it.tx, it.ty)
                    drawItems(c, s, it.items, a * it.opacity)
                    c.restore()
                }
                is SItem.Image -> {
                    val bmp = images(it.src)
                    c.save()
                    it.clip?.takeIf { cl -> cl.size >= 4 }?.let { cl -> c.clipRect(cl[0], cl[1], cl[0] + cl[2], cl[1] + cl[3]) }
                    val dst = RectF(it.x, it.y, it.x + it.w, it.y + it.h)
                    if (it.r > 0) {
                        val clip = Path().apply { addRoundRect(dst, it.r, it.r, Path.Direction.CW) }
                        c.clipPath(clip)
                    }
                    if (bmp != null) {
                        img.alpha = (255 * a * it.opacity).toInt().coerceIn(0, 255)
                        // 取景框是原图像素（位图按显示尺寸解码时可能小于原图，超出部分截到位图范围）
                        val src = it.crop?.takeIf { cr -> cr.size >= 4 }?.let { cr ->
                            Rect(cr[0].toInt().coerceIn(0, bmp.width), cr[1].toInt().coerceIn(0, bmp.height),
                                (cr[0] + cr[2]).toInt().coerceIn(0, bmp.width), (cr[1] + cr[3]).toInt().coerceIn(0, bmp.height))
                        }
                        c.drawBitmap(bmp, src, dst, img)
                    } else {
                        fill.shader = null
                        fill.color = 0x14808080
                        c.drawRect(dst, fill)
                    }
                    c.restore()
                }
                is SItem.Glyph -> {
                    val segs = s.glyphs[it.g] ?: continue
                    c.save()
                    c.translate(it.x, it.y)
                    val k = it.size / 1000f
                    c.scale(k, k)
                    fill.shader = null
                    fill.color = alpha(it.fill, a)
                    c.drawPath(path(segs).also { p -> p.fillType = Path.FillType.WINDING }, fill)
                    c.restore()
                }
            }
        }
    }

    private fun drawText(c: Canvas, t: SItem.Text, a: Float) {
        text.textSize = t.size
        text.color = alpha(t.color, a)
        text.typeface = when {
            t.mono -> Typeface.MONOSPACE
            t.bold -> Typeface.DEFAULT_BOLD
            else -> Typeface.DEFAULT
        }
        text.textSkewX = if (t.italic) -0.2f else 0f
        text.isUnderlineText = t.deco == "underline"
        text.isStrikeThruText = t.deco == "line-through"
        text.textAlign = when (t.anchor) {
            "middle" -> Paint.Align.CENTER
            "end" -> Paint.Align.RIGHT
            else -> Paint.Align.LEFT
        }
        val fm = text.fontMetrics
        val lines = t.s.split('\n')
        val lh = if (t.lh > 0) t.lh else t.size * 1.3f
        val body = fm.descent - fm.ascent
        val total = lh * lines.size
        // 第一行基线位置
        val first = when (t.base) {
            "top" -> t.y + (lh - body) / 2 - fm.ascent
            "middle" -> t.y - total / 2 + (lh - body) / 2 - fm.ascent
            "bottom" -> t.y - total + (lh - body) / 2 - fm.ascent
            else -> t.y
        }
        c.save()
        if (t.rot != 0f) c.rotate(t.rot, t.x, t.y)
        lines.forEachIndexed { i, line ->
            val s = if (t.maxW > 0) TextUtils.ellipsize(line, android.text.TextPaint(text), t.maxW, TextUtils.TruncateAt.END).toString() else line
            c.drawText(s, t.x, first + i * lh, text)
        }
        c.restore()
    }
}
