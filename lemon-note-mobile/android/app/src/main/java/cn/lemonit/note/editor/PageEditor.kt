package cn.lemonit.note.editor

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asObjOrNull
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.BlockDoc
import cn.lemonit.note.data.WorkspaceStore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.lang.ref.WeakReference

/** 界面要把焦点与光标放到哪里（nonce 变了才执行一次）。 */
data class FocusRequest(val sel: Sel, val nonce: Long)

/**
 * 一个页面的编辑状态（§11、§14.5）：顶层块、选区、撤销栈、与引擎的块同步、远端改动合并。
 *
 * 文本叶子里的打字由原生 EditText 处理，改动同步进块 JSON；其余编辑命令一律经 `edit.apply`（核心 editcore）。
 */
class PageEditor(
    val store: WorkspaceStore,
    val pageId: String,
    initial: List<BlockDoc>,
    editable: Boolean,
) {
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    val blocks = mutableStateListOf<JObj>()

    /** 块内容被「外部」替换（命令结果、远端、撤销）时加一，块视图据此刷新 EditText；本地打字不加。 */
    val rev = mutableStateMapOf<String, Int>()
    var editable by mutableStateOf(editable)
    var sel by mutableStateOf<Sel?>(null)
        private set
    var focusReq by mutableStateOf<FocusRequest?>(null)
        private set
    var blockSelection by mutableStateOf<List<String>>(emptyList())
    var saveState by mutableStateOf(BlockSync.State.Saved)
        private set
    var trigger by mutableStateOf<Trigger?>(null)
        private set
    var triggerBlock: Pair<String, Int>? = null
        private set
    var canUndo by mutableStateOf(false)
        private set
    var canRedo by mutableStateOf(false)
        private set

    /** 编辑语义没接上（not_implemented）时只提示一次。 */
    var engineMissing by mutableStateOf(false)
        private set

    val undo = UndoStack()
    val sync: BlockSync
    private val deferred = HashMap<String, JObj>()
    private val views = HashMap<String, WeakReference<BlockEditText>>()
    private var nonce = 0L
    private var presenceJob: Job? = null

    /** 命令需要界面配合的事（§11 side_effects）。 */
    var onSideEffect: (JObj) -> Unit = {}
    var onConflict: () -> Unit = {}
    var onError: (Throwable) -> Unit = {}

    init {
        val docs = initial.sortedBy { it.position }
        for (b in docs) blocks.add(normalizeTop(b))
        if (blocks.isEmpty() && editable) {
            // 空页面给一个空段落（未提交，第一次输入时才建）
        }
        sync = BlockSync(
            docs.map { val n = normalizeTop(it); BlockSync.Known(it.id, it.position, Json.canonical(n), it.version, it.seq, n) },
            scope,
            current = { blocks.toList() },
            submit = { ops -> store.api.post("/api/pages/$pageId/ops", mapOf("ops" to ops)) },
        )
        sync.onState = { saveState = it }
        sync.onConflict = { onConflict() }
        sync.onError = { onError(it) }
        sync.onMerged = { id, data, seq, sent -> onMerged(id, data, seq, sent) }
    }

    private fun normalizeTop(b: BlockDoc): JObj {
        val d = b.data
        if (Doc.id(d) == b.id) return d
        return Doc.withAttr(if (d.isEmpty()) mapOf("type" to b.type) else d, "id", b.id)
    }

    fun dispose() {
        scope.launch { runCatching { sync.flush() } }.invokeOnCompletion {
            sync.destroy()
            scope.cancel()
        }
    }

    suspend fun flush() = sync.flush()

    // ---------- 查找 ----------

    fun indexOf(id: String) = blocks.indexOfFirst { Doc.id(it) == id }
    fun block(id: String): JObj? = blocks.firstOrNull { Doc.id(it) == id }
    fun ids(): List<String> = blocks.map { Doc.id(it) }

    fun register(view: BlockEditText) {
        views["${view.blockId}#${view.leaf}"] = WeakReference(view)
    }

    fun unregister(view: BlockEditText) {
        val k = "${view.blockId}#${view.leaf}"
        if (views[k]?.get() === view) views.remove(k)
    }

    fun view(block: String, leaf: Int): BlockEditText? = views["$block#$leaf"]?.get()

    private fun bump(id: String) {
        rev[id] = (rev[id] ?: 0) + 1
    }

    private fun snapshot(ids: Collection<String>): UndoStack.Snapshot =
        UndoStack.Snapshot(ids(), ids.associateWith { block(it) })

    private fun refreshUndo() {
        canUndo = undo.canUndo
        canRedo = undo.canRedo
    }

    fun requestFocus(s: Sel) {
        focusReq = FocusRequest(s, ++nonce)
        sel = s
    }

    // ---------- 文本叶子的回调 ----------

    fun leafEdited(view: BlockEditText, start: Int, removed: Int, inserted: String, before: RichText) {
        if (!editable) return
        val id = view.blockId
        val idx = indexOf(id)
        if (idx < 0) return
        val old = blocks[idx]
        val path = Doc.leafPaths(old).getOrNull(view.leaf) ?: return
        val rt = view.content()
        val now = Doc.update(old, path) { InlineCodec.toNode(it, rt) }
        if (Json.canonical(now) == Json.canonical(old)) return
        blocks[idx] = now
        val selBefore = Sel.text(id, view.leaf, start + removed, start + removed)
        val selAfter = Sel.text(id, view.leaf, view.selectionStart, view.selectionEnd)
        sel = selAfter
        undo.record(UndoStack.Snapshot(ids(), mapOf(id to old)), UndoStack.Snapshot(ids(), mapOf(id to now)), selBefore, selAfter, "$id#${view.leaf}")
        refreshUndo()
        sync.schedule()
        updateTrigger(view, rt)
        // Markdown 快捷输入（§11）：只对可能触发的字符问核心，结果有规则才替换
        if (removed == 0 && inserted.length == 1 && !view.code && Triggers.mayTriggerRule(before.text, start, inserted)) {
            val leafBefore = Doc.update(old, path) { InlineCodec.toNode(it, before) }
            scope.launch { inputRule(id, view.leaf, leafBefore, start, inserted, now) }
        }
    }

    private suspend fun inputRule(id: String, leaf: Int, beforeBlock: JObj, caret: Int, ch: String, expected: JObj) {
        if (!LemonCore.has("edit.apply")) return
        val r = try {
            requestApply(listOf(beforeBlock), id, Sel.text(id, leaf, caret, caret), "input", mapOf("text" to ch))
        } catch (_: RpcException) {
            return
        }
        if (r.str("rule").isEmpty() || r.bool("noop")) return
        // 等待期间又输入了：放弃这次快捷输入
        val cur = block(id) ?: return
        if (Json.canonical(cur) != Json.canonical(expected)) return
        applyResult(r, windowFor(id, listOf(id)), Sel.text(id, leaf, caret + 1, caret + 1))
    }

    private fun updateTrigger(view: BlockEditText, rt: RichText) {
        val caret = view.selectionStart
        val t = if (view.selectionStart == view.selectionEnd) Triggers.detect(rt.text, caret, view.code) else null
        trigger = t
        triggerBlock = if (t != null) view.blockId to view.leaf else null
    }

    fun closeTrigger() {
        trigger = null
        triggerBlock = null
    }

    fun selectionChanged(view: BlockEditText, start: Int, end: Int) {
        val s = Sel.text(view.blockId, view.leaf, start, end)
        if (s != sel) {
            sel = s
            undo.breakMerge()
            if (trigger != null) updateTrigger(view, view.content())
            sendPresence()
        }
    }

    fun focusChanged(view: BlockEditText, focused: Boolean) {
        if (focused) {
            sel = Sel.text(view.blockId, view.leaf, view.selectionStart, view.selectionEnd)
            blockSelection = emptyList()
            sendPresence()
        } else {
            val s = sel
            if (s != null && s.block == view.blockId && s.leaf == view.leaf) {
                scope.launch {
                    delay(50)
                    // 焦点没有转到别的叶子：认为离开了编辑（收起键盘）
                    if (sel === s) {
                        sel = null
                        closeTrigger()
                        sendPresence()
                    }
                }
            }
            scope.launch { runCatching { sync.flush() } }
        }
    }

    fun composingEnded(view: BlockEditText) {
        val data = deferred.remove(view.blockId) ?: return
        replaceBlock(view.blockId, data, keepCaret = true)
    }

    /**
     * 发在线状态（§9.5、§15.1）：偏移换算成块内序列偏移；停顿 300 ms 发一次，之后每 10 秒重发当心跳。
     * 失去焦点时仍保持页面在线（state 带块但不带选区时只显示头像）。
     */
    fun sendPresence(now: Boolean = false) {
        presenceJob?.cancel()
        presenceJob = scope.launch {
            if (!now) delay(300)
            while (true) {
                store.sendPresence(pageId, presenceState())
                delay(10_000)
            }
        }
    }

    private fun presenceState(): Map<String, Any?> {
        val me = store.me
        val base = mapOf("name" to (me?.name ?: ""), "color" to (me?.color ?: ""))
        val s = sel ?: return base + mapOf("block" to "", "anchor" to 0, "head" to 0)
        val b = block(s.block) ?: return base + mapOf("block" to "", "anchor" to 0, "head" to 0)
        val a = if (s.kind == "text") Doc.blockOffset(b, s.leaf, s.anchor) else 0
        val h = if (s.kind == "text") Doc.blockOffset(b, s.leaf, s.head) else 0
        return base + mapOf("block" to s.block, "anchor" to a, "head" to h)
    }

    /** 离开页面：停止心跳并发 state: null。 */
    fun leavePresence() {
        presenceJob?.cancel()
        store.sendPresence(pageId, null)
    }

    // ---------- 命令（§11 edit.apply） ----------

    /** 命令作用的窗口：选中的块（连续一段）加上前后各一块。 */
    private data class Window(val start: Int, val end: Int, val main: List<String>, val before: JObj?, val after: JObj?)

    private fun windowFor(anchorId: String, mainIds: List<String>): Window {
        val idxs = mainIds.map { indexOf(it) }.filter { it >= 0 }.sorted()
        val first = idxs.firstOrNull() ?: indexOf(anchorId)
        val last = idxs.lastOrNull() ?: first
        val before = if (first > 0) blocks[first - 1] else null
        val after = if (last >= 0 && last + 1 < blocks.size) blocks[last + 1] else null
        val main = (first..last).filter { it in blocks.indices }.map { Doc.id(blocks[it]) }
        return Window(if (before != null) first - 1 else first, if (after != null) last + 1 else last, main, before, after)
    }

    private suspend fun requestApply(mainBlocks: List<JObj>, anchorId: String, s: Sel, cmd: String, args: Map<String, Any?>): JObj {
        val w = windowFor(anchorId, mainBlocks.map { Doc.id(it) })
        val req = HashMap<String, Any?>()
        req["blocks"] = mainBlocks
        if (w.before != null) req["before"] = w.before
        if (w.after != null) req["after"] = w.after
        req["sel"] = s.toJson()
        req["cmd"] = cmd
        if (args.isNotEmpty()) req["args"] = args
        req["lang"] = LemonCore.strings.value.lang
        return LemonCore.obj("edit.apply", req)
    }

    /**
     * 执行一个编辑命令。[s] 缺省为当前选区（块选择优先）。返回 false 表示命令在这里不适用（noop）或失败。
     */
    suspend fun command(cmd: String, args: Map<String, Any?> = emptyMap(), s: Sel? = null): Boolean {
        if (!editable) return false
        val selection = s ?: if (blockSelection.isNotEmpty()) Sel.blocks(blockSelection) else sel ?: return false
        val mainIds = if (selection.kind == "blocks") selection.ids else listOf(selection.block)
        val main = mainIds.mapNotNull { block(it) }
        if (main.isEmpty()) return false
        // 连续一段：取最早到最晚之间全部块
        val idxs = main.map { indexOf(Doc.id(it)) }.sorted()
        val range = (idxs.first()..idxs.last()).map { blocks[it] }
        val anchor = Doc.id(range.first())
        val w = windowFor(anchor, range.map { Doc.id(it) })
        val r = try {
            requestApply(range, anchor, selection, cmd, args)
        } catch (e: RpcException) {
            if (e.code == RpcException.NOT_IMPLEMENTED) engineMissing = true
            onError(e)
            return false
        }
        if (r.bool("noop")) return false
        applyResult(r, w, null)
        return true
    }

    private fun applyResult(r: JObj, w: Window, fallbackSel: Sel?) {
        val newBlocks = r.arr("blocks").map { it.asObj() }
        if (w.start < 0 || w.end >= blocks.size || w.start > w.end) return
        val beforeIds = (w.start..w.end).map { Doc.id(blocks[it]) }
        val affected = LinkedHashSet<String>()
        affected.addAll(beforeIds)
        newBlocks.forEach { affected.add(Doc.id(it)) }
        val before = snapshot(affected)
        val oldSel = sel
        // 用结果整体替换窗口
        for (k in w.end downTo w.start) blocks.removeAt(k)
        blocks.addAll(w.start, newBlocks)
        val changed = r.arr("changed").map { it as? String ?: "" }.toSet()
        for (b in newBlocks) {
            val id = Doc.id(b)
            if (id in changed || !sync.isKnown(id)) bump(id)
        }
        val after = snapshot(affected)
        undo.breakMerge()
        undo.record(before, after, oldSel, Sel.from(r.obj("sel")))
        refreshUndo()
        val ns = Sel.from(r.obj("sel")) ?: fallbackSel
        if (ns != null) {
            if (ns.kind == "blocks") {
                blockSelection = ns.ids
            } else {
                blockSelection = emptyList()
                requestFocus(ns)
            }
        }
        r.obj("clipboard").takeIf { it.isNotEmpty() }?.let { clipboard ->
            ClipboardBridge.put(clipboard)
        }
        for (se in r.arr("side_effects")) onSideEffect(se.asObj())
        sync.schedule()
        closeTrigger()
    }

    /** 斜杠菜单、选择器选好后执行（区间是触发文字）。 */
    suspend fun pickSlash(key: String, extra: Map<String, Any?> = emptyMap()): Boolean {
        val t = trigger
        val tb = triggerBlock
        val args = HashMap<String, Any?>(extra)
        args["key"] = key
        var s = sel
        if (t != null && tb != null && t.kind == "/") {
            args["range"] = mapOf("from" to t.from, "to" to t.to)
            s = Sel.text(tb.first, tb.second, t.to, t.to)
        }
        closeTrigger()
        return command("slash", args, s)
    }

    suspend fun pick(kind: String, id: String = "", title: String = "", date: String = "", end: String = ""): Boolean {
        val t = trigger
        val tb = triggerBlock
        val args = HashMap<String, Any?>()
        args["kind"] = kind
        if (id.isNotEmpty()) args["id"] = id
        if (title.isNotEmpty()) args["title"] = title
        if (date.isNotEmpty()) args["date"] = date
        if (end.isNotEmpty()) args["end"] = end
        var s = sel
        if (t != null && tb != null && (t.kind == "@" || t.kind == "[[")) {
            args["range"] = mapOf("from" to t.from, "to" to t.to)
            s = Sel.text(tb.first, tb.second, t.to, t.to)
        }
        closeTrigger()
        return command("pick", args, s)
    }

    /** 在当前位置插入块（子页面 / 数据库建好后，§11 insert_block）。 */
    suspend fun insertBlock(node: JObj, at: Sel? = null): Boolean {
        val s = at ?: sel ?: blocks.lastOrNull()?.let { Sel.blocks(listOf(Doc.id(it))) }
        if (s == null) {
            // 空页面：直接追加
            val id = cn.lemonit.note.data.Ids.ulid()
            val n = Doc.withAttr(node, "id", Doc.id(node).ifEmpty { id })
            blocks.add(n)
            bump(Doc.id(n))
            sync.schedule()
            return true
        }
        return command("insert_block", mapOf("node" to node), s)
    }

    // ---------- 直接的结构改动 ----------

    /** 拖动排序（顶层块的顺序；位置由同步按最长递增子序列重新分配，§5.1 分数索引）。 */
    fun moveBlock(from: Int, to: Int) {
        if (!editable || from == to || from !in blocks.indices || to !in blocks.indices) return
        val before = snapshot(emptyList())
        val b = blocks.removeAt(from)
        blocks.add(to, b)
        undo.breakMerge()
        undo.record(before, snapshot(emptyList()), sel, sel)
        refreshUndo()
        sync.schedule()
    }

    /** 空页面点正文区域：建第一个段落并聚焦。 */
    fun ensureFirstBlock() {
        if (!editable || blocks.isNotEmpty()) return
        val id = cn.lemonit.note.data.Ids.ulid()
        blocks.add(Doc.paragraph(id))
        bump(id)
        requestFocus(Sel.text(id, 0, 0))
        sync.schedule()
    }

    /** 在最后加一个空段落（点正文末尾的空白）。 */
    fun appendParagraph() {
        if (!editable) return
        val last = blocks.lastOrNull()
        if (last != null && last.str("type") == "paragraph" && Doc.leafText(last).isEmpty()) {
            requestFocus(Sel.text(Doc.id(last), 0, 0))
            return
        }
        val id = cn.lemonit.note.data.Ids.ulid()
        val before = snapshot(emptyList())
        blocks.add(Doc.paragraph(id))
        bump(id)
        undo.record(before, snapshot(listOf(id)), sel, Sel.text(id, 0, 0))
        refreshUndo()
        requestFocus(Sel.text(id, 0, 0))
        sync.schedule()
    }

    // ---------- 撤销 / 重做 ----------

    /** 撤销没能完整恢复（期间合并进了别人的改动，§11.6）时回调，界面轻提示。 */
    var onPartialUndo: () -> Unit = {}

    fun undo() {
        val e = undo.popUndo() ?: return
        refreshUndo()
        scope.launch {
            restore(e.before, e.after)
            e.selBefore?.let { requestFocus(it) }
        }
    }

    fun redo() {
        val e = undo.popRedo() ?: return
        refreshUndo()
        scope.launch {
            restore(e.after, e.before)
            e.selAfter?.let { requestFocus(it) }
        }
    }

    /**
     * 把块恢复到 [target]（§11.6）：现在的内容与 [other]（这一步之后的状态）相同就直接换；不同说明期间合并进了别人的改动，
     * 调 edit.merge3 {base: other, ours: target, theirs: 现在} 三方合并，合并不干净就保留现状（不撤掉别人的字）。
     */
    private suspend fun restore(target: UndoStack.Snapshot, other: UndoStack.Snapshot) {
        var partial = false
        for ((id, json) in target.blocks) {
            val i = indexOf(id)
            val cur = if (i >= 0) blocks[i] else null
            val expected = other.blocks[id]
            val same = Json.canonical(cur) == Json.canonical(expected)
            if (json == null) {
                // 这一步新建了它：现在还是那时的样子才删
                if (cur != null && same) blocks.removeAt(i) else if (cur != null) partial = true
                continue
            }
            if (cur == null) {
                blocks.add(json)
                bump(id)
                continue
            }
            val next = if (same || expected == null) json else try {
                val r = LemonCore.obj("edit.merge3", mapOf("base" to expected, "ours" to json, "theirs" to cur))
                if (r.bool("clean")) r.obj("block").ifEmpty { null } else null
            } catch (_: RpcException) {
                null
            }
            if (next == null) {
                partial = true
                continue
            }
            blocks[indexOf(id)] = next
            bump(id)
        }
        // 按快照里的顺序排（快照之后新出现的块排在最后）
        val order = target.order.withIndex().associate { it.value to it.index }
        val sorted = blocks.sortedBy { order[Doc.id(it)] ?: Int.MAX_VALUE }
        if (sorted.map { Doc.id(it) } != ids()) {
            blocks.clear()
            blocks.addAll(sorted)
        }
        sync.schedule()
        if (partial) onPartialUndo()
    }

    // ---------- 远端改动 ----------

    /** 服务器推来的块变化（spec §5.3、§9.7：data 是合并后的内容）。 */
    fun applyRemote(ops: List<JObj>) {
        for (op in ops) {
            val id = op.str("id")
            val cur = block(id)
            if (op.str("op") == "del") {
                if (cur != null && sync.isDirty(id, cur)) continue
                val i = indexOf(id)
                if (i >= 0) blocks.removeAt(i)
                sync.acceptRemote(id, null, null, 0, 0)
                continue
            }
            val data = op["data"].asObjOrNull() ?: continue
            val json = if (Doc.id(data) == id) data else Doc.withAttr(data, "id", id)
            // 本地有没提交的改动：保留本地，提交时由核心按 base_seq 合并（§9.7）
            if (cur != null && sync.isDirty(id, cur)) continue
            val position = op.str("position").ifEmpty { sync.knownPosition(id) ?: "" }
            sync.acceptRemote(id, json, position, op.long("version"), op.long("seq", op.long("version")))
            if (cur == null) {
                // 按位置插入
                var at = blocks.size
                for ((k, b) in blocks.withIndex()) {
                    val p = sync.knownPosition(Doc.id(b)) ?: continue
                    if (p > position) {
                        at = k
                        break
                    }
                }
                blocks.add(at, json)
                bump(id)
            } else {
                replaceBlock(id, json, keepCaret = true)
            }
        }
    }

    /** 合并结果与提交内容不同：块在这期间没再改过就换成合并后的内容（光标按文字差异映射）。 */
    private fun onMerged(id: String, data: JObj, @Suppress("UNUSED_PARAMETER") seq: Long, sent: String) {
        val cur = block(id) ?: return
        if (Json.canonical(cur) != sent) return
        replaceBlock(id, if (Doc.id(data) == id) data else Doc.withAttr(data, "id", id), keepCaret = true)
    }

    private fun replaceBlock(id: String, json: JObj, keepCaret: Boolean) {
        val i = indexOf(id)
        if (i < 0) return
        val s = sel
        // 输入法组字期间不替换，组字结束再应用（§11）
        if (s != null && s.block == id && view(id, s.leaf)?.isComposing == true) {
            deferred[id] = json
            return
        }
        val old = blocks[i]
        blocks[i] = json
        bump(id)
        if (keepCaret && s != null && s.block == id && s.kind == "text") {
            val oldPath = Doc.leafPaths(old).getOrNull(s.leaf)
            val newPath = Doc.leafPaths(json).getOrNull(s.leaf)
            if (oldPath != null && newPath != null) {
                val ot = Doc.leafText(Doc.nodeAt(old, oldPath) ?: emptyMap())
                val nt = Doc.leafText(Doc.nodeAt(json, newPath) ?: emptyMap())
                requestFocus(Sel.text(id, s.leaf, TextMap.map(ot, nt, s.anchor), TextMap.map(ot, nt, s.head)))
            }
        }
    }

    // ---------- 读叶子 ----------

    fun leafRich(blockId: String, leaf: Int): RichText {
        val b = block(blockId) ?: return RichText("")
        val p = Doc.leafPaths(b).getOrNull(leaf) ?: return RichText("")
        return InlineCodec.fromNode(Doc.nodeAt(b, p) ?: return RichText(""))
    }

    /** 下一个 / 上一个可见文本叶子（方向键跨块）。 */
    fun neighbourLeaf(blockId: String, leaf: Int, up: Boolean): Pair<String, Int>? {
        val flat = ArrayList<Pair<String, Int>>()
        for (b in blocks) for (r in Doc.rows(b)) if (r.isText && !r.hidden) flat.add(Doc.id(b) to r.leaf)
        val i = flat.indexOf(blockId to leaf)
        if (i < 0) return null
        return flat.getOrNull(if (up) i - 1 else i + 1)
    }
}

/** 剪切 / 复制的结果交给系统剪贴板（界面层设置实际的写入函数）。 */
object ClipboardBridge {
    var writer: (markdown: String, text: String, html: String) -> Unit = { _, _, _ -> }
    fun put(c: JObj) = writer(c.str("markdown"), c.str("text"), c.str("html"))
}
