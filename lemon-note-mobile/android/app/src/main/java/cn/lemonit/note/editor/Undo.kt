package cn.lemonit.note.editor

import cn.lemonit.note.core.JObj

/** 选区（§11 Selection）：文本选区在一个叶子里；块选择是一组顶层块；节点选择是一个原子叶子。 */
data class Sel(
    val kind: String = "text",
    val block: String = "",
    val leaf: Int = 0,
    val anchor: Int = 0,
    val head: Int = 0,
    val ids: List<String> = emptyList(),
    /** 节点选区：原子块在顶层块里的子节点路径（§11.1）。 */
    val path: List<Int> = emptyList(),
) {
    fun toJson(): Map<String, Any?> = when (kind) {
        "blocks" -> mapOf("kind" to "blocks", "ids" to ids)
        "node" -> mapOf("kind" to "node", "block" to block, "path" to path)
        else -> mapOf("kind" to "text", "block" to block, "leaf" to leaf, "anchor" to anchor, "head" to head)
    }

    val collapsed get() = anchor == head
    val from get() = minOf(anchor, head)
    val to get() = maxOf(anchor, head)

    companion object {
        fun text(block: String, leaf: Int, anchor: Int, head: Int = anchor) = Sel("text", block, leaf, anchor, head)
        fun blocks(ids: List<String>) = Sel("blocks", ids = ids)
        fun node(block: String, path: List<Int>) = Sel("node", block, -1, path = path)

        fun from(o: JObj): Sel? {
            val kind = o["kind"] as? String ?: return null
            return Sel(
                kind, o["block"] as? String ?: "", (o["leaf"] as? Number)?.toInt() ?: 0,
                (o["anchor"] as? Number)?.toInt() ?: 0, (o["head"] as? Number)?.toInt() ?: 0,
                (o["ids"] as? List<*>)?.mapNotNull { it as? String } ?: emptyList(),
                (o["path"] as? List<*>)?.mapNotNull { (it as? Number)?.toInt() } ?: emptyList(),
            )
        }
    }
}

/**
 * 页面撤销栈（§14.5）：记录块级前后状态与选区，同一叶子里 500 ms 内的连续输入合并为一步。
 * 撤销 / 重做的结果同样经块操作接口提交（CRDT 下撤销是一次新的编辑，不会撤掉别人的字）。
 */
class UndoStack(private val clock: () -> Long = System::currentTimeMillis, private val mergeMs: Long = 500, private val limit: Int = 200) {
    /** 受影响的块（id → JSON，null 表示不存在）与当时的块顺序。 */
    data class Snapshot(val order: List<String>, val blocks: Map<String, JObj?>)

    data class Entry(val before: Snapshot, val after: Snapshot, val selBefore: Sel?, val selAfter: Sel?, val typingKey: String?, val at: Long)

    private val undo = ArrayList<Entry>()
    private val redo = ArrayList<Entry>()

    val canUndo get() = undo.isNotEmpty()
    val canRedo get() = redo.isNotEmpty()

    fun record(before: Snapshot, after: Snapshot, selBefore: Sel?, selAfter: Sel?, typingKey: String? = null) {
        val now = clock()
        val last = undo.lastOrNull()
        if (typingKey != null && last != null && last.typingKey == typingKey && now - last.at <= mergeMs) {
            // 合并：保留最早的「之前」，更新「之后」
            val mergedBefore = Snapshot(last.before.order, last.before.blocks + before.blocks.filterKeys { it !in last.before.blocks })
            undo[undo.size - 1] = Entry(mergedBefore, Snapshot(after.order, last.after.blocks + after.blocks), last.selBefore, selAfter, typingKey, now)
        } else {
            undo.add(Entry(before, after, selBefore, selAfter, typingKey, now))
            if (undo.size > limit) undo.removeAt(0)
        }
        redo.clear()
    }

    /** 结束当前的输入合并（换了块、执行了命令）。 */
    fun breakMerge() {
        val last = undo.lastOrNull() ?: return
        if (last.typingKey != null) undo[undo.size - 1] = last.copy(typingKey = null)
    }

    fun popUndo(): Entry? = undo.removeLastOrNull()?.also { redo.add(it) }
    fun popRedo(): Entry? = redo.removeLastOrNull()?.also { undo.add(it) }

    fun clear() {
        undo.clear()
        redo.clear()
    }
}
