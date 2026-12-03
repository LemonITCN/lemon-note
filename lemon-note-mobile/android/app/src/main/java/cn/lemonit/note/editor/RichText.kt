package cn.lemonit.note.editor

import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str

/** 一段标记：[start, end) 区间（UTF-16）。 */
data class MarkRange(val start: Int, val end: Int, val type: String, val attrs: JObj = emptyMap()) {
    val key: String get() = type + "|" + Json.canonical(attrs)
}

/**
 * 文本块内容的界面无关表示：纯文字 + 标记区间 + 行内原子（位置 → 节点 JSON）。
 * 与 EditText 里的 Spannable 一一对应（行内原子是 U+FFFC，hardBreak 是换行），偏移就是 §11 的 UTF-16 偏移。
 */
data class RichText(val text: String, val marks: List<MarkRange> = emptyList(), val atoms: Map<Int, JObj> = emptyMap()) {
    val length get() = text.length
}

object InlineCodec {
    /** 与核心 editcore 的 markRank、lnmd 的标记顺序一致（评论最后），保证往返后 JSON 规范化结果相同。 */
    val MARK_ORDER = listOf("link", "textColor", "highlight", "bold", "italic", "strike", "underline", "subscript", "superscript", "code", "comment")

    /** 在范围末尾继续输入沿用的标记（§10.1）；链接、评论不扩展。 */
    val INCLUSIVE = setOf("bold", "italic", "strike", "underline", "code", "textColor", "highlight", "subscript", "superscript")

    fun fromNode(leaf: JObj): RichText = fromInline(leaf.arr("content").map { it.asObj() }, leaf.str("type") == "codeBlock")

    fun fromInline(content: List<JObj>, code: Boolean): RichText {
        val sb = StringBuilder()
        val marks = ArrayList<MarkRange>()
        val atoms = HashMap<Int, JObj>()
        for (n in content) {
            when (n.str("type")) {
                "text" -> {
                    val t = n.str("text")
                    val start = sb.length
                    sb.append(t)
                    if (!code) for (m in n.arr("marks")) {
                        val mo = m.asObj()
                        addMark(marks, MarkRange(start, sb.length, mo.str("type"), mo.obj("attrs")))
                    }
                }
                "hardBreak" -> sb.append('\n')
                else -> {
                    atoms[sb.length] = n
                    sb.append(Doc.OBJ)
                }
            }
        }
        return RichText(sb.toString(), marks, atoms)
    }

    /** 加一段标记，和相邻 / 重叠的同种同属性标记合并。 */
    fun addMark(list: MutableList<MarkRange>, m: MarkRange) {
        if (m.end <= m.start) return
        val k = m.key
        var s = m.start
        var e = m.end
        val it = list.iterator()
        while (it.hasNext()) {
            val x = it.next()
            if (x.key == k && x.start <= e && x.end >= s) {
                s = minOf(s, x.start)
                e = maxOf(e, x.end)
                it.remove()
            }
        }
        list.add(MarkRange(s, e, m.type, m.attrs))
    }

    fun toNode(leaf: JObj, rt: RichText): JObj = Doc.withContent(leaf, toInline(rt, leaf.str("type") == "codeBlock"))

    fun toInline(rt: RichText, code: Boolean): List<JObj> {
        val out = ArrayList<JObj>()
        val text = rt.text
        if (code) {
            val t = text.replace(Doc.OBJ.toString(), "")
            if (t.isNotEmpty()) out.add(linkedMapOf("type" to "text", "text" to t))
            return out
        }
        // 每个字符上生效的标记（按标准顺序）
        val sorted = rt.marks.filter { it.end > it.start }.sortedWith(compareBy({ rank(it.type) }, { it.key }))
        var i = 0
        val buf = StringBuilder()
        var bufMarks: List<MarkRange>? = null
        fun flush() {
            if (buf.isEmpty()) return
            val node = linkedMapOf<String, Any?>("type" to "text", "text" to buf.toString())
            val ms = bufMarks.orEmpty()
            if (ms.isNotEmpty()) node["marks"] = ms.map { markJson(it) }
            out.add(node)
            buf.setLength(0)
        }
        while (i < text.length) {
            val ch = text[i]
            if (ch == '\n') {
                flush()
                out.add(linkedMapOf("type" to "hardBreak"))
                i++
                continue
            }
            if (ch == Doc.OBJ) {
                flush()
                rt.atoms[i]?.let { out.add(it) }
                i++
                continue
            }
            val active = activeAt(sorted, i)
            if (bufMarks == null || !sameMarks(bufMarks!!, active)) {
                flush()
                bufMarks = active
            }
            buf.append(ch)
            i++
        }
        flush()
        return out
    }

    private fun activeAt(sorted: List<MarkRange>, i: Int): List<MarkRange> {
        val seen = HashSet<String>()
        val out = ArrayList<MarkRange>()
        for (m in sorted) if (i >= m.start && i < m.end) {
            // 同一种标记只保留一个（例如两个颜色重叠时取后者），评论按线程 id 各算一种
            val k = if (m.type == "comment") "comment:" + m.attrs.str("threadId") else m.type
            if (seen.add(k)) out.add(m) else {
                out.removeAll { (if (it.type == "comment") "comment:" + it.attrs.str("threadId") else it.type) == k }
                out.add(m)
            }
        }
        return out.sortedWith(compareBy({ rank(it.type) }, { it.key }))
    }

    private fun sameMarks(a: List<MarkRange>, b: List<MarkRange>): Boolean {
        if (a.size != b.size) return false
        for (k in a.indices) if (a[k].key != b[k].key) return false
        return true
    }

    private fun rank(t: String) = MARK_ORDER.indexOf(t).let { if (it < 0) 99 else it }

    private fun markJson(m: MarkRange): JObj {
        val o = linkedMapOf<String, Any?>("type" to m.type)
        if (m.attrs.isNotEmpty()) o["attrs"] = m.attrs
        return o
    }

    /** 区间 [from, to) 是否整段都有某种标记（工具条按钮的选中态）。 */
    fun hasMark(rt: RichText, from: Int, to: Int, type: String): Boolean {
        if (from >= to) {
            // 光标：看前一个字符
            val p = from - 1
            return p >= 0 && rt.marks.any { it.type == type && p >= it.start && p < it.end }
        }
        for (i in from until to) {
            if (rt.text.getOrNull(i) == Doc.OBJ || rt.text.getOrNull(i) == '\n') continue
            if (rt.marks.none { it.type == type && i >= it.start && i < it.end }) return false
        }
        return true
    }

    /** 某位置上的链接地址（光标在链接里时工具条显示「打开链接」）。 */
    fun linkAt(rt: RichText, pos: Int): String? =
        rt.marks.firstOrNull { it.type == "link" && pos >= it.start && pos <= it.end && it.end > it.start }?.attrs?.str("href")?.takeIf { it.isNotEmpty() }
}

/** 文字替换后把旧偏移映射到新文字上（远端改动替换正在编辑的块时保持光标，§11）。按公共前后缀判断改动区间。 */
object TextMap {
    data class Change(val start: Int, val oldEnd: Int, val newEnd: Int)

    fun diff(old: String, new: String): Change? {
        if (old == new) return null
        var p = 0
        val max = minOf(old.length, new.length)
        while (p < max && old[p] == new[p]) p++
        var so = old.length
        var sn = new.length
        while (so > p && sn > p && old[so - 1] == new[sn - 1]) {
            so--
            sn--
        }
        return Change(p, so, sn)
    }

    fun map(old: String, new: String, offset: Int): Int {
        val c = diff(old, new) ?: return offset.coerceIn(0, new.length)
        return when {
            offset <= c.start -> offset
            offset >= c.oldEnd -> (offset - c.oldEnd + c.newEnd).coerceIn(0, new.length)
            else -> c.newEnd
        }.coerceIn(0, new.length)
    }
}
