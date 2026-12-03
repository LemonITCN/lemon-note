package cn.lemonit.note.editor

import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import android.graphics.Typeface
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.TextPaint
import android.text.style.MetricAffectingSpan
import android.text.style.ReplacementSpan
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str

/** 编辑器里文字用到的颜色（ARGB），由当前主题给出。 */
data class SpanTheme(
    val text: Int,
    val text2: Int,
    val text3: Int,
    val accent: Int,
    val codeBg: Int,
    val codeText: Int,
    val chipBg: Int,
    val commentBg: Int,
    val named: Map<String, Int>,
    val density: Float,
)

/**
 * 一个标记（粗体、链接、颜色……）在 EditText 里的样子；类型与属性原样保存，读回时不丢信息。
 * 加粗等在末尾继续输入沿用格式（SPAN_EXCLUSIVE_INCLUSIVE），链接与评论不沿用（SPAN_EXCLUSIVE_EXCLUSIVE），与 §10.1 一致。
 */
class LnMarkSpan(val type: String, val attrs: JObj, private val theme: SpanTheme) : MetricAffectingSpan() {
    override fun updateDrawState(tp: TextPaint) {
        apply(tp)
        when (type) {
            "link" -> {
                tp.color = theme.text2
                tp.isUnderlineText = true
            }
            "underline" -> tp.isUnderlineText = true
            "strike" -> tp.isStrikeThruText = true
            "code" -> {
                tp.color = theme.codeText
                tp.bgColor = theme.codeBg
            }
            "textColor" -> theme.named["c-" + attrs.str("color")]?.let { tp.color = it }
            "highlight" -> theme.named["cb-" + attrs.str("color", "yellow")]?.let { tp.bgColor = it }
            "comment" -> {
                tp.bgColor = theme.commentBg
                tp.isUnderlineText = true
            }
        }
    }

    override fun updateMeasureState(tp: TextPaint) = apply(tp)

    private fun apply(tp: TextPaint) {
        when (type) {
            "bold" -> tp.isFakeBoldText = true
            "italic" -> tp.textSkewX = -0.2f
            "code" -> tp.typeface = Typeface.MONOSPACE
            "subscript" -> {
                val shift = (tp.ascent() / 3).toInt()
                tp.textSize = tp.textSize * 0.75f
                tp.baselineShift -= shift
            }
            "superscript" -> {
                val shift = (tp.ascent() / 2).toInt()
                tp.textSize = tp.textSize * 0.75f
                tp.baselineShift += shift
            }
        }
    }

    val inclusive get() = type in InlineCodec.INCLUSIVE
}

/** 代码块的语法着色（§12.6），不是标记，读回时忽略。 */
class SyntaxSpan(val color: Int) : android.text.style.CharacterStyle() {
    override fun updateDrawState(tp: TextPaint) {
        tp.color = color
    }
}

/** 远端光标与选区（§9.5）：画在 EditText 上的覆盖层由 BlockEditText 自己画，这里只记下要画什么。 */
data class RemoteCaret(val name: String, val color: Int, val anchor: Int, val head: Int)

/**
 * 行内原子（提及、行内公式）：一个 U+FFFC 字符，画成浅底的小胶囊。
 */
class LnAtomSpan(val node: JObj, private val label: String, private val theme: SpanTheme) : ReplacementSpan() {
    private val padH get() = 4f * theme.density

    override fun getSize(paint: Paint, text: CharSequence?, start: Int, end: Int, fm: Paint.FontMetricsInt?): Int {
        if (fm != null) paint.getFontMetricsInt(fm)
        return (measure(paint) + padH * 2).toInt()
    }

    private fun measure(paint: Paint): Float {
        val p = Paint(paint)
        if (node.str("type") == "mathInline") p.typeface = Typeface.MONOSPACE
        return p.measureText(label)
    }

    override fun draw(canvas: Canvas, text: CharSequence?, start: Int, end: Int, x: Float, top: Int, y: Int, bottom: Int, paint: Paint) {
        val w = measure(paint) + padH * 2
        val fm = paint.fontMetrics
        val r = RectF(x, y + fm.ascent - 1, x + w, y + fm.descent + 1)
        val bg = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = theme.chipBg }
        canvas.drawRoundRect(r, 4 * theme.density, 4 * theme.density, bg)
        val tp = Paint(paint).apply {
            color = when (node.str("type")) {
                "mention" -> if (node.obj("attrs").str("kind") == "date") theme.text2 else theme.text
                else -> theme.text
            }
            if (node.str("type") == "mathInline") typeface = Typeface.MONOSPACE
        }
        canvas.drawText(label, x + padH, y.toFloat(), tp)
    }
}

/** RichText ⇄ Spannable。 */
object SpanCodec {
    fun toSpannable(rt: RichText, theme: SpanTheme, atomLabel: (JObj) -> String): SpannableStringBuilder {
        val sb = SpannableStringBuilder(rt.text)
        for (m in rt.marks) {
            if (m.start < 0 || m.end > rt.text.length || m.end <= m.start) continue
            val span = LnMarkSpan(m.type, m.attrs, theme)
            sb.setSpan(span, m.start, m.end, if (span.inclusive) Spanned.SPAN_EXCLUSIVE_INCLUSIVE else Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        for ((pos, node) in rt.atoms) {
            if (pos < 0 || pos >= rt.text.length) continue
            sb.setSpan(LnAtomSpan(node, atomLabel(node), theme), pos, pos + 1, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        return sb
    }

    fun fromSpanned(text: Spanned): RichText {
        val s = text.toString()
        val marks = ArrayList<MarkRange>()
        for (sp in text.getSpans(0, text.length, LnMarkSpan::class.java)) {
            val a = text.getSpanStart(sp)
            val b = text.getSpanEnd(sp)
            if (a in 0 until b) InlineCodec.addMark(marks, MarkRange(a, b, sp.type, sp.attrs))
        }
        val atoms = HashMap<Int, JObj>()
        for (sp in text.getSpans(0, text.length, LnAtomSpan::class.java)) {
            val a = text.getSpanStart(sp)
            if (a >= 0 && a < s.length && s[a] == Doc.OBJ) atoms[a] = sp.node
        }
        return RichText(s, marks, atoms)
    }

    /** 切换某种标记（工具条按钮）：整段都有就去掉，否则加上。在 EditText 上直接改，之后照常走文字变化回调。 */
    fun toggle(text: android.text.Editable, from: Int, to: Int, type: String, attrs: JObj, theme: SpanTheme, on: Boolean) {
        if (from >= to) return
        val existing = text.getSpans(from, to, LnMarkSpan::class.java).filter { it.type == type }
        for (sp in existing) {
            val a = text.getSpanStart(sp)
            val b = text.getSpanEnd(sp)
            text.removeSpan(sp)
            // 保留区间外的部分
            if (a < from) text.setSpan(LnMarkSpan(type, sp.attrs, theme), a, from, flags(type))
            if (b > to) text.setSpan(LnMarkSpan(type, sp.attrs, theme), to, b, flags(type))
        }
        if (on) text.setSpan(LnMarkSpan(type, attrs, theme), from, to, flags(type))
    }

    private fun flags(type: String) = if (type in InlineCodec.INCLUSIVE) Spanned.SPAN_EXCLUSIVE_INCLUSIVE else Spanned.SPAN_EXCLUSIVE_EXCLUSIVE
}
