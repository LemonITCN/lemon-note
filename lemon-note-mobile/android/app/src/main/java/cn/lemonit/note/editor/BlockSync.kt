package cn.lemonit.note.editor

import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * 页面块与工作区引擎之间的同步（§11、网页版 blockSync.ts 的原生版）：
 * 本地改动 150 ms 后（或立即 [flush]）按块 id 与上次确认的状态比对出 put / del 操作，
 * 经 `POST /api/pages/{id}/ops` 提交（带 base_seq，§9.7）；服务器回来的合并结果交给 [onMerged]。
 *
 * 云端工作区的写入先进副本引擎的外箱（§8.2），断网也照常成功，恢复连接后核心补传。
 */
class BlockSync(
    initial: List<Known>,
    private val scope: CoroutineScope,
    /** 当前页面的顶层块（按显示顺序）。 */
    private val current: () -> List<JObj>,
    /** 提交一批操作，返回响应体。 */
    private val submit: suspend (List<Map<String, Any?>>) -> JObj,
    private val debounceMs: Long = 150,
) {
    /** 已确认的块：内容（规范化 JSON 串与对象，对象作 put 的 base_data）、位置、版本与序号。 */
    data class Known(val id: String, val position: String, val json: String, val version: Long, val seq: Long, val data: JObj? = null)

    enum class State { Saved, Saving, Error, Offline }

    var onState: (State) -> Unit = {}
    var onConflict: () -> Unit = {}
    var onError: (Throwable) -> Unit = {}

    /** 服务器合并后的块内容与刚提交的不同（别人同时改了这一块，§9.7）。 */
    var onMerged: (id: String, data: JObj, seq: Long, sentJson: String) -> Unit = { _, _, _, _ -> }

    private val known = LinkedHashMap<String, Known>().apply { initial.forEach { put(it.id, it) } }
    private val lock = Mutex()
    private var timer: Job? = null
    private var pending = false
    private var destroyed = false

    @Volatile
    var inflight = false
        private set

    val dirty get() = pending || inflight

    fun knownJson(id: String): String? = known[id]?.json
    fun knownSeq(id: String): Long = known[id]?.seq ?: 0
    fun knownPosition(id: String): String? = known[id]?.position
    fun isKnown(id: String) = known.containsKey(id)

    /** 本地有没有提交的改动（没提交过的新块也算）。 */
    fun isDirty(id: String, json: JObj?): Boolean {
        val k = known[id] ?: return json != null
        return json != null && Json.canonical(json) != k.json
    }

    fun schedule() {
        if (destroyed) return
        pending = true
        onState(State.Saving)
        timer?.cancel()
        timer = scope.launch {
            delay(debounceMs)
            flush()
        }
    }

    /** 按当前块计算要提交的操作（纯函数部分，测试直接调用）。 */
    fun computeOps(nodes: List<JObj> = current()): List<MutableMap<String, Any?>> {
        val ops = ArrayList<MutableMap<String, Any?>>()
        val ids = nodes.map { Doc.id(it) }
        // 保持相对顺序不变的已有块沿用原位置（最长递增子序列）
        val idxs = ArrayList<Int>()
        val poss = ArrayList<String>()
        val seen = HashSet<String>()
        ids.forEachIndexed { i, id ->
            val k = known[id]
            if (k != null && seen.add(id)) {
                idxs.add(i)
                poss.add(k.position)
            }
        }
        val keep = FracIdx.lis(poss).map { idxs[it] }.toHashSet()
        seen.clear()
        var prev: String? = null
        val positions = ArrayList<String>(nodes.size)
        for (i in nodes.indices) {
            val id = ids[i]
            val pos: String = if (i in keep && seen.add(id)) known[id]!!.position else {
                seen.add(id)
                var next: String? = null
                for (j in i + 1 until nodes.size) if (j in keep) {
                    next = known[ids[j]]!!.position
                    break
                }
                try {
                    FracIdx.between(prev, next)
                } catch (_: Exception) {
                    FracIdx.between(prev, null)
                }
            }
            positions.add(pos)
            prev = pos
        }
        val present = HashSet<String>()
        nodes.forEachIndexed { i, n ->
            val id = ids[i]
            if (id.isEmpty() || !present.add(id)) return@forEachIndexed
            val cj = Json.canonical(n)
            val k = known[id]
            if (k != null && k.json == cj && k.position == positions[i]) return@forEachIndexed
            val op = linkedMapOf<String, Any?>(
                "op" to "put", "id" to id, "type" to n.str("type"), "data" to n, "position" to positions[i],
                "base_version" to (k?.version ?: 0L), "base_seq" to (k?.seq ?: 0L), "_json" to cj,
            )
            // 合并基准（§9.7 硬性约定）：上次确认的块内容。副本引擎上 base_seq 不可用，只认 base_data；
            // 不带基准时服务器以当前内容为基准做差异，后台刚合并进来的别人的字会被当成本地删掉的。
            if (k != null) op["base_data"] = k.data ?: Json.parse(k.json)
            ops.add(op)
        }
        for ((id, k) in known) if (id !in present) ops.add(linkedMapOf("op" to "del", "id" to id, "base_version" to k.version, "base_seq" to k.seq))
        return ops
    }

    suspend fun flush() {
        timer?.cancel()
        timer = null
        lock.withLock {
            if (!pending || destroyed) return
            pending = false
            val ops = computeOps()
            if (ops.isEmpty()) {
                onState(State.Saved)
                return
            }
            inflight = true
            try {
                val res = submit(ops.map { o -> o.filterKeys { it != "_json" } })
                applyResults(ops, res)
                onState(if (pending) State.Saving else State.Saved)
            } catch (e: Throwable) {
                pending = true
                val offline = e is RpcException && e.isOffline
                onState(if (offline) State.Offline else State.Error)
                onError(e)
                if (!destroyed) timer = scope.launch {
                    delay(if (offline) 5000 else 3000)
                    flush()
                }
            } finally {
                inflight = false
            }
        }
        if (pending && timer == null) schedule()
    }

    /** 记下服务器确认的版本；合并结果与提交内容不同时交给界面。 */
    fun applyResults(ops: List<Map<String, Any?>>, res: JObj) {
        var conflict = false
        val byId = ops.associateBy { it["id"] as String }
        for (r in res.arr("results")) {
            val ro = r.asObj()
            val id = ro.str("id")
            val op = byId[id] ?: continue
            if (ro.bool("conflict")) conflict = true
            if (op["op"] == "del" || ro.bool("deleted")) {
                known.remove(id)
                continue
            }
            val sent = op["_json"] as? String ?: Json.canonical(op["data"])
            val merged = ro["data"]?.asObj()?.takeIf { it.isNotEmpty() }
            val mergedJson = merged?.let { Json.canonical(it) } ?: sent
            val seq = ro.long("seq", ro.long("version"))
            @Suppress("UNCHECKED_CAST")
            known[id] = Known(id, op["position"] as String, mergedJson, ro.long("version"), seq, merged ?: (op["data"] as? JObj))
            if (merged != null && mergedJson != sent) onMerged(id, merged, seq, sent)
        }
        if (conflict) onConflict()
    }

    /** 远端推来的块（没有本地改动时由界面直接替换后调用，更新已确认状态）。 */
    fun acceptRemote(id: String, json: JObj?, position: String?, version: Long, seq: Long) {
        if (json == null) {
            known.remove(id)
            return
        }
        val old = known[id]
        known[id] = Known(id, position ?: old?.position ?: "", Json.canonical(json), version, seq, json)
    }

    fun destroy() {
        destroyed = true
        timer?.cancel()
    }
}
