package cn.lemonit.note.editor

import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.int
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str

/**
 * 块 JSON（ProseMirror，spec §5.2）的结构工具，规则与核心 internal/editcore 一致（§11.1、§11.8）：
 * 叶子编号只数文本块（paragraph、heading、codeBlock、toggleTitle，先序，收起的折叠块里的照样计数）；
 * 原子块没有编号，用块内子节点路径 path 定位（节点选区 {kind:"node", block, path}）。
 */
object Doc {
    val TEXTBLOCKS = setOf("paragraph", "heading", "codeBlock", "toggleTitle")
    val ATOMS = setOf(
        "horizontalRule", "image", "fileBlock", "video", "audio", "bookmark", "embed", "mathBlock", "mermaid",
        "graphviz", "mindmap", "whiteboard", "chart", "childPage", "childDatabase", "linkToPage", "tableOfContents", "breadcrumb",
    )
    val INLINE_ATOMS = setOf("hardBreak", "mention", "mathInline")
    const val OBJ = '￼'

    fun isAtom(n: JObj): Boolean {
        val t = n.str("type")
        return t in ATOMS || (t == "syncedBlock" && n.obj("attrs").str("sourceId").isNotEmpty())
    }

    fun isTextblock(n: JObj) = n.str("type") in TEXTBLOCKS
    fun isLeaf(n: JObj) = isTextblock(n) || isAtom(n)

    fun children(n: JObj): List<JObj> = n.arr("content").map { it.asObj() }

    fun nodeAt(root: JObj, path: List<Int>): JObj? {
        var cur = root
        for (i in path) cur = children(cur).getOrNull(i) ?: return null
        return cur
    }

    /** 文本叶子的路径，下标就是叶子编号（相对顶层块；顶层块本身是文本块时路径为空）。 */
    fun leafPaths(n: JObj): List<List<Int>> {
        val out = ArrayList<List<Int>>()
        fun walk(x: JObj, p: List<Int>) {
            if (isTextblock(x)) {
                out.add(p)
                return
            }
            if (isAtom(x)) return
            children(x).forEachIndexed { i, c -> walk(c, p + i) }
        }
        walk(n, emptyList())
        return out
    }

    /** 用 [f] 改写 path 处的节点，返回新的顶层块（不改原对象）。 */
    fun update(root: JObj, path: List<Int>, f: (JObj) -> JObj): JObj {
        if (path.isEmpty()) return f(root)
        val kids = children(root).toMutableList()
        val i = path[0]
        if (i !in kids.indices) return root
        kids[i] = update(kids[i], path.drop(1), f)
        return LinkedHashMap(root).also { it["content"] = kids }
    }

    fun withContent(n: JObj, content: List<Any?>): JObj = LinkedHashMap(n).also { m ->
        if (content.isEmpty()) m.remove("content") else m["content"] = content
    }

    fun withAttr(n: JObj, key: String, value: Any?): JObj {
        val attrs = LinkedHashMap(n.obj("attrs"))
        if (value == null) attrs.remove(key) else attrs[key] = value
        return LinkedHashMap(n).also { it["attrs"] = attrs }
    }

    fun withAttrs(n: JObj, patch: Map<String, Any?>): JObj {
        var x = n
        for ((k, v) in patch) x = withAttr(x, k, v)
        return x
    }

    fun id(n: JObj) = n.obj("attrs").str("id")

    /** 叶子的纯文本（行内原子记为 U+FFFC，hardBreak 记为换行）——与界面 EditText 里的文字逐字对应。 */
    fun leafText(n: JObj): String {
        val sb = StringBuilder()
        for (c in children(n)) {
            when (c.str("type")) {
                "text" -> sb.append(c.str("text"))
                "hardBreak" -> sb.append('\n')
                else -> sb.append(OBJ)
            }
        }
        return sb.toString()
    }

    /** 顶层块的可读文字（大纲、目录、搜索片段用）。 */
    fun plainText(n: JObj): String {
        val sb = StringBuilder()
        fun walk(x: JObj) {
            when (x.str("type")) {
                "text" -> sb.append(x.str("text"))
                "hardBreak" -> sb.append(' ')
                "mention" -> sb.append(x.obj("attrs").str("label", x.obj("attrs").str("date")))
                "mathInline" -> sb.append(x.obj("attrs").str("latex"))
                else -> {
                    val before = sb.length
                    children(x).forEach(::walk)
                    if (isTextblock(x) && sb.length > before) sb.append(' ')
                }
            }
        }
        walk(n)
        return sb.toString().trim()
    }

    // ---------- 显示用的扁平行 ----------

    enum class MarkerKind { None, Bullet, Number, Task, Toggle }

    /** 包着叶子的容器装饰（由外到内）。 */
    data class Deco(val type: String, val attrs: JObj, val path: List<Int>)

    data class Row(
        /** 文本叶子编号；原子块为 -1（用 [path]）。 */
        val leaf: Int,
        val path: List<Int>,
        val node: JObj,
        val indent: Int,
        val marker: MarkerKind,
        val markerNumber: Int,
        val markerDepth: Int,
        /** 列表项 / 任务项 / 折叠块的路径（勾选、展开收起改这里的属性）。 */
        val ownerPath: List<Int>?,
        val checked: Boolean,
        val open: Boolean,
        val decos: List<Deco>,
        /** 在表格里时：第几行、第几列。 */
        val cell: Pair<Int, Int>?,
        val hidden: Boolean,
    ) {
        val type get() = node.str("type")
        val isText get() = type in TEXTBLOCKS
    }

    /**
     * 把顶层块展开成按文档顺序的行（每个叶子一行），带缩进、列表标记、折叠状态与容器装饰。
     * 关闭的折叠块里的叶子 hidden = true（仍占叶子序号，与核心的叶子计数一致）。
     */
    fun rows(top: JObj): List<Row> {
        val out = ArrayList<Row>()
        var leaf = 0
        fun walk(
            n: JObj, path: List<Int>, indent: Int, decos: List<Deco>, hidden: Boolean,
            pendingMarker: Triple<MarkerKind, Int, Int>?, owner: List<Int>?, checked: Boolean, open: Boolean, cell: Pair<Int, Int>?,
        ) {
            val type = n.str("type")
            if (isLeaf(n)) {
                val m = pendingMarker ?: Triple(MarkerKind.None, 0, 0)
                val no = if (isTextblock(n)) leaf++ else -1
                out.add(Row(no, path, n, indent, m.first, m.second, m.third, owner, checked, open, decos, cell, hidden))
                return
            }
            val kids = children(n)
            when (type) {
                "bulletList", "orderedList", "taskList" -> {
                    val start = n.obj("attrs").int("start", 1)
                    val depth = decos.count { it.type == "bulletList" || it.type == "orderedList" || it.type == "taskList" }
                    val d2 = decos + Deco(type, n.obj("attrs"), path)
                    val kind = when (type) {
                        "orderedList" -> MarkerKind.Number
                        "taskList" -> MarkerKind.Task
                        else -> MarkerKind.Bullet
                    }
                    kids.forEachIndexed { i, item ->
                        val chk = item.obj("attrs").bool("checked")
                        children(item).forEachIndexed { j, c ->
                            if (j == 0) walk(c, path + i + j, indent, d2, hidden, Triple(kind, start + i, depth), path + i, chk, open, cell)
                            else walk(c, path + i + j, indent + 1, d2, hidden, null, owner, checked, open, cell)
                        }
                    }
                }
                "toggle" -> {
                    val isOpen = n.obj("attrs").bool("open")
                    kids.forEachIndexed { i, c ->
                        if (c.str("type") == "toggleTitle") {
                            walk(c, path + i, indent, decos, hidden, Triple(MarkerKind.Toggle, 0, 0), path, false, isOpen, cell)
                        } else {
                            walk(c, path + i, indent + 1, decos, hidden || !isOpen, null, owner, checked, open, cell)
                        }
                    }
                }
                "table" -> kids.forEachIndexed { r, rowNode ->
                    children(rowNode).forEachIndexed { col, cellNode ->
                        children(cellNode).forEachIndexed { k, para ->
                            walk(para, path + r + col + k, indent, decos + Deco("table", n.obj("attrs"), path), hidden, null, owner, checked, open, r to col)
                        }
                    }
                }
                "blockquote", "callout", "column", "columns", "syncedBlock", "toggleBody" -> {
                    val d2 = if (type == "toggleBody" || type == "columns") decos else decos + Deco(type, n.obj("attrs"), path)
                    kids.forEachIndexed { i, c -> walk(c, path + i, indent, d2, hidden, null, owner, checked, open, cell) }
                }
                else -> kids.forEachIndexed { i, c -> walk(c, path + i, indent, decos, hidden, null, owner, checked, open, cell) }
            }
        }
        walk(top, emptyList(), 0, emptyList(), false, null, null, false, true, null)
        return out
    }

    // ---------- 在线状态的块内偏移（§9.5 / §15.1 口径，与 CRDT 序列一致） ----------

    /** 按文档顺序列出块内的叶子：文本块（带文字长度）与块内原子节点；容器开头结尾不计。 */
    private fun seqLeaves(top: JObj): List<Pair<Boolean, Int>> {
        val out = ArrayList<Pair<Boolean, Int>>()
        fun walk(x: JObj) {
            if (isTextblock(x)) {
                out.add(true to leafText(x).length)
                return
            }
            if (isAtom(x)) {
                out.add(false to 0)
                return
            }
            children(x).forEach(::walk)
        }
        walk(top)
        return out
    }

    /** 文本叶子 [leaf] 里的 UTF-16 偏移 → 块内序列偏移（每个文本块开头计 1、码元与行内节点各 1、块内原子 1；顶层原子块恒为 0）。 */
    fun blockOffset(top: JObj, leaf: Int, off: Int): Int {
        if (isAtom(top)) return 0
        var acc = 0
        var t = 0
        for ((text, len) in seqLeaves(top)) {
            if (text) {
                if (t == leaf) return acc + 1 + off.coerceIn(0, len)
                acc += 1 + len
                t++
            } else acc += 1
        }
        return acc
    }

    /** 块内序列偏移 → (文本叶子编号, 叶子内 UTF-16 偏移)；落在原子节点上时取下一个文本叶子的开头。 */
    fun leafOffset(top: JObj, pos: Int): Pair<Int, Int> {
        var acc = 0
        var t = 0
        var last = 0 to 0
        for ((text, len) in seqLeaves(top)) {
            if (text) {
                if (pos <= acc + 1 + len) return t to (pos - acc - 1).coerceIn(0, len)
                last = t to len
                acc += 1 + len
                t++
            } else acc += 1
        }
        return last
    }

    /** 空段落。 */
    fun paragraph(id: String, text: String = ""): JObj {
        val m = LinkedHashMap<String, Any?>()
        m["type"] = "paragraph"
        m["attrs"] = linkedMapOf<String, Any?>("id" to id)
        if (text.isNotEmpty()) m["content"] = listOf(linkedMapOf("type" to "text", "text" to text))
        return m
    }
}
