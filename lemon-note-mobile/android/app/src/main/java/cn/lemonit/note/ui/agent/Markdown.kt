package cn.lemonit.note.ui.agent

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.ClickableText
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.editor.openUrl
import cn.lemonit.note.ui.theme.Ln
import cn.lemonit.note.ui.theme.LnColors

/** 智能体消息的 Markdown 原生渲染（§14.4：流式消息用 Markdown 原生渲染）：标题、列表、引用、代码块、表格、行内格式与链接。 */
sealed class MdBlock {
    data class Para(val text: String) : MdBlock()
    data class Heading(val level: Int, val text: String) : MdBlock()
    data class Item(val marker: String, val depth: Int, val text: String) : MdBlock()
    data class Quote(val text: String) : MdBlock()
    data class Code(val lang: String, val text: String) : MdBlock()
    data class Table(val rows: List<List<String>>) : MdBlock()
    data object Rule : MdBlock()
}

object Md {
    fun parse(src: String): List<MdBlock> {
        val out = ArrayList<MdBlock>()
        val lines = src.replace("\r", "").split('\n')
        var i = 0
        val para = StringBuilder()
        fun flush() {
            if (para.isNotBlank()) out.add(MdBlock.Para(para.toString().trim()))
            para.setLength(0)
        }
        while (i < lines.size) {
            val l = lines[i]
            val t = l.trimStart()
            when {
                t.startsWith("```") -> {
                    flush()
                    val lang = t.removePrefix("```").trim()
                    val sb = StringBuilder()
                    i++
                    while (i < lines.size && !lines[i].trimStart().startsWith("```")) {
                        sb.append(lines[i]).append('\n')
                        i++
                    }
                    out.add(MdBlock.Code(lang, sb.toString().trimEnd()))
                }
                Regex("^#{1,6}\\s").containsMatchIn(t) -> {
                    flush()
                    val lv = t.takeWhile { it == '#' }.length
                    out.add(MdBlock.Heading(lv, t.drop(lv).trim()))
                }
                Regex("^([-*+]|\\d+[.)])\\s").containsMatchIn(t) -> {
                    flush()
                    val depth = (l.length - t.length) / 2
                    val m = Regex("^([-*+]|\\d+[.)])\\s+(.*)$").find(t)!!
                    var marker = m.groupValues[1]
                    var text = m.groupValues[2]
                    if (text.startsWith("[ ] ")) { marker = "[ ]"; text = text.drop(4) } else if (text.startsWith("[x] ", true)) { marker = "[x]"; text = text.drop(4) }
                    out.add(MdBlock.Item(if (marker in setOf("-", "*", "+")) "•" else marker, depth, text))
                }
                t.startsWith(">") -> {
                    flush()
                    out.add(MdBlock.Quote(t.removePrefix(">").trim()))
                }
                t.matches(Regex("^(-{3,}|\\*{3,}|_{3,})$")) -> {
                    flush()
                    out.add(MdBlock.Rule)
                }
                t.startsWith("|") && i + 1 < lines.size && lines[i + 1].trim().matches(Regex("^\\|?\\s*:?-{2,}.*")) -> {
                    flush()
                    val rows = ArrayList<List<String>>()
                    rows.add(cells(t))
                    i += 2
                    while (i < lines.size && lines[i].trim().startsWith("|")) {
                        rows.add(cells(lines[i].trim()))
                        i++
                    }
                    out.add(MdBlock.Table(rows))
                    continue
                }
                t.isEmpty() -> flush()
                else -> para.append(if (para.isEmpty()) "" else "\n").append(l)
            }
            i++
        }
        flush()
        return out
    }

    private fun cells(l: String) = l.trim().trim('|').split('|').map { it.trim() }

    /** 行内：**粗体**、*斜体*、`代码`、~~删除线~~、[文字](链接)。 */
    fun inline(text: String, c: LnColors): AnnotatedString = buildAnnotatedString {
        val re = Regex("""(\*\*[^*]+\*\*|__[^_]+__|\*[^*\s][^*]*\*|`[^`]+`|~~[^~]+~~|\[[^\]]+]\([^)\s]+\))""")
        var last = 0
        for (m in re.findAll(text)) {
            append(text.substring(last, m.range.first))
            val v = m.value
            when {
                v.startsWith("**") || v.startsWith("__") -> withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { append(v.substring(2, v.length - 2)) }
                v.startsWith("`") -> withStyle(SpanStyle(fontFamily = FontFamily.Monospace, background = c.codeBg, color = c.codeText)) { append(v.substring(1, v.length - 1)) }
                v.startsWith("~~") -> withStyle(SpanStyle(textDecoration = TextDecoration.LineThrough)) { append(v.substring(2, v.length - 2)) }
                v.startsWith("[") -> {
                    val label = v.substring(1, v.indexOf("]("))
                    val url = v.substring(v.indexOf("](") + 2, v.length - 1)
                    pushStringAnnotation("url", url)
                    withStyle(SpanStyle(color = c.accent, textDecoration = TextDecoration.Underline)) { append(label) }
                    pop()
                }
                else -> withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { append(v.substring(1, v.length - 1)) }
            }
            last = m.range.last + 1
        }
        append(text.substring(last))
    }

    private fun AnnotatedString.Builder.withStyle(st: SpanStyle, block: AnnotatedString.Builder.() -> Unit) {
        pushStyle(st)
        block()
        pop()
    }
}

@Suppress("DEPRECATION")
@Composable
fun MarkdownText(src: String, modifier: Modifier = Modifier) {
    val c = Ln.colors
    val nav = LocalNav.current
    val blocks = remember(src) { Md.parse(src) }
    @Composable
    fun inline(t: String, style: TextStyle) {
        val a = remember(t, c) { Md.inline(t, c) }
        ClickableText(a, style = style) { off -> a.getStringAnnotations("url", off, off).firstOrNull()?.let { openUrl(nav, it.item) } }
    }
    val base = TextStyle(fontSize = 15.sp, color = c.text, lineHeight = 23.sp)
    Column(modifier) {
        for (b in blocks) when (b) {
            is MdBlock.Para -> Column(Modifier.padding(vertical = 3.dp)) { inline(b.text, base) }
            is MdBlock.Heading -> Column(Modifier.padding(top = 8.dp, bottom = 2.dp)) {
                inline(b.text, base.copy(fontSize = (20 - b.level * 1.5).coerceAtLeast(15.0).sp, fontWeight = FontWeight.SemiBold))
            }
            is MdBlock.Item -> Row(Modifier.padding(start = (b.depth * 16).dp, top = 2.dp, bottom = 2.dp)) {
                Txt(b.marker, Modifier.width(22.dp), size = 15.sp, color = c.text2)
                inline(b.text, base)
            }
            is MdBlock.Quote -> Row(Modifier.padding(vertical = 3.dp)) {
                androidx.compose.foundation.layout.Box(Modifier.width(3.dp).padding(vertical = 2.dp).background(c.border))
                Column(Modifier.padding(start = 10.dp)) { inline(b.text, base.copy(color = c.text2)) }
            }
            is MdBlock.Code -> Column(
                Modifier.fillMaxWidth().padding(vertical = 4.dp).clip(RoundedCornerShape(6.dp)).background(c.codeBg.copy(alpha = 0.6f))
                    .horizontalScroll(rememberScrollState()).padding(10.dp),
            ) { androidx.compose.foundation.text.BasicText(b.text, style = TextStyle(fontFamily = FontFamily.Monospace, fontSize = 13.sp, color = c.text)) }
            is MdBlock.Table -> Column(Modifier.horizontalScroll(rememberScrollState()).padding(vertical = 4.dp)) {
                for ((ri, r) in b.rows.withIndex()) Row {
                    for (cell in r) Column(Modifier.width(130.dp).background(if (ri == 0) c.bgSoft else c.bg).padding(6.dp)) {
                        inline(cell, base.copy(fontSize = 13.sp, fontWeight = if (ri == 0) FontWeight.SemiBold else FontWeight.Normal))
                    }
                }
            }
            MdBlock.Rule -> androidx.compose.foundation.layout.Box(Modifier.fillMaxWidth().padding(vertical = 8.dp).background(c.border).padding(top = 1.dp))
        }
    }
}
