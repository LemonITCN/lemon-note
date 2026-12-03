package cn.lemonit.note.ui.agent

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asArr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.int
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Navigator
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.CheckBox
import cn.lemonit.note.ui.components.Chip
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.HLine
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.Sheet
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** 「添加到聊天」的引用（页面、数据库、选中的块，spec §9.4），智能体面板发消息时带上。 */
object ChatRefs {
    val pending = mutableStateListOf<JObj>()
    fun add(r: Map<String, Any?>) {
        val key = r["kind"].toString() + ":" + r["id"] + ":" + (r["text"] as? String)?.take(40)
        if (pending.none { it["kind"].toString() + ":" + it["id"] + ":" + (it["text"] as? String)?.take(40) == key }) pending.add(r)
    }
}

/**
 * 智能体的会话状态（与网页版 stores/agent.ts 一致）。运行事件经核心转发（agent.watch → ws.event 的 run_event）；
 * 核心没有 agent.watch 时退回每 1.5 秒拉一次会话。
 */
class AgentState(val store: WorkspaceStore, private val scope: CoroutineScope) {
    var conversations by mutableStateOf<List<JObj>>(emptyList())
    var currentId by mutableStateOf(cn.lemonit.note.data.AppState.prefs().getString("agent.conv.${store.ws.id}", "") ?: "")
    val messages = mutableStateListOf<JObj>()
    var title by mutableStateOf("")
    var model by mutableStateOf("")
    var effort by mutableStateOf("high")
    var mode by mutableStateOf("ask_destructive")
    var models by mutableStateOf<List<JObj>>(emptyList())
    var defaultModel by mutableStateOf("")
    var ready by mutableStateOf(true)
    var providerError by mutableStateOf("")
    var runId by mutableStateOf("")
    var running by mutableStateOf(false)
    var liveText by mutableStateOf("")
    var liveReasoning by mutableStateOf("")
    val liveTools = mutableStateListOf<JObj>()
    val toolStatus = mutableStateMapOf<String, JObj>()
    var notice by mutableStateOf("")
    var retry by mutableStateOf("")
    var compacting by mutableStateOf(false)
    var sub by mutableStateOf("")
    val interactions = mutableStateListOf<JObj>()
    var todos by mutableStateOf<List<JObj>>(emptyList())
    var context by mutableStateOf(0L)
    var budget by mutableStateOf(160_000L)
    var checkpoint by mutableStateOf<Pair<String, Int>?>(null)
    var error by mutableStateOf("")
    private var lastSeq = 0L
    private var poll: Job? = null

    val currentModel get() = models.firstOrNull { it.str("id") == model.ifEmpty { defaultModel } }

    suspend fun loadModels() {
        try {
            val r = store.api.get("/api/agent/models")
            ready = r.bool("ready", true)
            providerError = r.str("error")
            models = r.arr("models").map { it.asObj() }
            defaultModel = r.str("default")
        } catch (e: RpcException) {
            ready = false
            providerError = e.message
        }
    }

    suspend fun loadList() {
        conversations = store.api.get("/api/agent/conversations").arr("conversations").map { it.asObj() }
    }

    private fun resetLive() {
        liveText = ""; liveReasoning = ""; liveTools.clear(); notice = ""; retry = ""; compacting = false; sub = ""
    }

    suspend fun open(id: String) {
        stopWatch()
        resetLive()
        interactions.clear()
        error = ""
        checkpoint = null
        currentId = id
        cn.lemonit.note.data.AppState.prefs().edit().putString("agent.conv.${store.ws.id}", id).apply()
        messages.clear()
        if (id.isEmpty()) {
            title = ""; todos = emptyList(); context = 0; running = false
            return
        }
        val r = store.api.get("/api/agent/conversations/$id")
        messages.addAll(r.arr("messages").map { it.asObj() })
        val conv = r.obj("conversation")
        title = conv.str("title")
        val st = conv.obj("settings")
        model = st.str("model"); effort = st.str("effort", "high"); mode = st.str("mode", "ask_destructive")
        todos = r.arr("todos").map { it.asObj() }
        context = r.long("context")
        val last = r.arr("checkpoints").map { it.asObj() }.lastOrNull { it.long("reverted_at") == 0L }
        val ar = r.obj("active_run")
        if (last != null && ar.isEmpty()) checkpoint = last.str("id") to (Json.parseOrNull(last.str("changes")).asObj().obj("pages").size)
        if (ar.isNotEmpty()) {
            runId = ar.str("id")
            running = true
            interactions.addAll(ar.arr("pending").map { it.asObj() })
            watch(ar.str("id"), ar.long("resume_from"))
        } else running = false
    }

    private suspend fun refreshMessages() {
        if (currentId.isEmpty()) return
        val r = store.api.get("/api/agent/conversations/$currentId")
        messages.clear()
        messages.addAll(r.arr("messages").map { it.asObj() })
        title = r.obj("conversation").str("title")
        if (r.obj("active_run").isEmpty() && running) {
            running = false
            resetLive()
        }
    }

    suspend fun send(text: String, currentPage: String?) {
        error = ""
        if (currentId.isEmpty()) {
            val r = store.api.post("/api/agent/conversations", mapOf("settings" to mapOf("model" to model, "effort" to effort, "mode" to mode)))
            currentId = r.obj("conversation").str("id")
            cn.lemonit.note.data.AppState.prefs().edit().putString("agent.conv.${store.ws.id}", currentId).apply()
        }
        val refs = ChatRefs.pending.toList()
        ChatRefs.pending.clear()
        val r = store.api.post(
            "/api/agent/conversations/$currentId/messages",
            mapOf("text" to text, "refs" to refs, "images" to emptyList<Any>(), "model" to model, "effort" to effort, "mode" to mode, "current_page" to (currentPage ?: "")),
        )
        if (!running || r.str("run_id") != runId) {
            messages.add(r.obj("message"))
            runId = r.str("run_id")
            running = true
            checkpoint = null
            resetLive()
            watch(runId, 0)
        }
        runCatching { loadList() }
    }

    /**
     * 订阅运行事件（§4.2 agent.watch）：核心从 after 补发再逐条实时推（正文、思考是增量）。
     * 只有核心没有这个方法（not_implemented）时才退回拉会话；运行不存在（not_found）说明早已结束，刷新一次即可。
     */
    private suspend fun watch(id: String, after: Long) {
        lastSeq = after
        try {
            LemonCore.call("agent.watch", mapOf("ws" to store.ws.id, "run_id" to id, "after" to after, "conversation_id" to currentId))
            return
        } catch (e: RpcException) {
            if (e.code == "not_found") {
                running = false
                runCatching { refreshMessages() }
                return
            }
            if (e.code != RpcException.NOT_IMPLEMENTED) {
                error = e.message
                return
            }
        }
        // 兜底：核心没有 agent.watch
        poll?.cancel()
        poll = scope.launch {
            while (running) {
                delay(1500)
                runCatching { refreshMessages() }
            }
        }
    }

    fun stopWatch() {
        poll?.cancel()
        if (runId.isNotEmpty()) scope.launch { runCatching { LemonCore.call("agent.unwatch", mapOf("ws" to store.ws.id, "run_id" to runId)) } }
    }

    /** 运行事件（与网页版 handle() 一致）。 */
    fun onRunEvent(d: JObj) {
        if (d.str("run_id").isNotEmpty() && d.str("run_id") != runId) return
        val seq = d.long("seq")
        if (seq in 1..lastSeq) return
        if (seq > 0) lastSeq = seq
        val data = d.obj("data")
        when (d.str("type")) {
            "user_message" -> if (messages.none { it.str("id") == data.str("id") }) messages.add(data)
            "assistant_start" -> { liveText = ""; liveReasoning = ""; liveTools.clear(); retry = "" }
            "text" -> liveText += data.str("text")
            "reasoning" -> liveReasoning += data.str("text")
            "step_reset" -> { liveText = ""; liveReasoning = ""; liveTools.clear() }
            "retry" -> retry = data.str("error")
            "tool_start" -> liveTools.add(data + ("status" to "preparing"))
            "tool_call" -> {
                val i = liveTools.indexOfFirst { it.str("call_id") == data.str("call_id") }
                if (i >= 0) liveTools[i] = liveTools[i] + ("args" to data["args"]) + ("status" to "running") else liveTools.add(data + ("status" to "running"))
                toolStatus[data.str("call_id")] = data + ("status" to "running")
            }
            "tool_result" -> toolStatus[data.str("call_id")] = (toolStatus[data.str("call_id")] ?: emptyMap()) + data
            "message_saved" -> scope.launch {
                runCatching { refreshMessages() }
                if (data.str("role") == "assistant") { liveText = ""; liveReasoning = ""; liveTools.clear() }
            }
            "approval", "question" -> if (interactions.none { it.str("id") == data.str("id") }) interactions.add(data + ("kind" to d.str("type")))
            "interaction_done" -> interactions.removeAll { it.str("id") == data.str("id") }
            "todos" -> todos = d["data"].asArr().map { it.asObj() }
            "usage" -> { context = data.long("context"); if (data.long("budget") > 0) budget = data.long("budget") }
            "notice" -> notice = data.str("text")
            "compaction_start" -> compacting = true
            "compaction_done" -> compacting = false
            "sub_start" -> sub = data.str("task")
            "sub_progress" -> sub = data.str("task") + " · " + data.str("title", data.str("tool"))
            "sub_done" -> sub = ""
            // 核心结束了这次订阅（例如实时连接断开）：运行还没结束就从最后的 seq 重新订阅
            "watch_end" -> if (running && runId.isNotEmpty()) scope.launch { watch(runId, lastSeq) }
            "run_done" -> {
                running = false
                interactions.clear()
                if (data.str("status") == "error") error = data.str("error")
                if (data.str("checkpoint_id").isNotEmpty()) checkpoint = data.str("checkpoint_id") to data.int("changed_pages")
                poll?.cancel()
                scope.launch {
                    runCatching { refreshMessages() }
                    resetLive()
                    runCatching { loadList() }
                }
            }
        }
    }

    suspend fun stop() {
        if (runId.isNotEmpty()) store.api.post("/api/agent/runs/$runId/stop")
    }

    suspend fun respond(id: String, approve: Boolean? = null, always: Boolean = false, answer: String = "") {
        val body = HashMap<String, Any?>()
        body["id"] = id
        if (approve != null) body["approve"] = approve
        if (always) body["always"] = true
        if (answer.isNotEmpty()) body["answer"] = answer
        store.api.post("/api/agent/runs/$runId/respond", body)
        interactions.removeAll { it.str("id") == id }
    }

    suspend fun revert(): Int {
        val cp = checkpoint ?: return 0
        val r = store.api.post("/api/agent/checkpoints/${cp.first}/revert")
        checkpoint = null
        return r.int("pages")
    }

    suspend fun saveSettings() {
        if (currentId.isNotEmpty()) store.api.patch("/api/agent/conversations/$currentId", mapOf("settings" to mapOf("model" to model, "effort" to effort, "mode" to mode)))
    }
}

/** 智能体（§14.4、spec §9）：会话列表、流式消息、思考、工具卡片、计划、提问 / 审批、权限模式、停止、撤销本轮、引用。 */
@Composable
fun AgentScreen(store: WorkspaceStore, embedded: Boolean, onClose: () -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val st = remember(store.ws.id) { AgentState(store, scope) }
    var text by remember { mutableStateOf("") }
    var listSheet by remember { mutableStateOf(false) }
    var modeSheet by remember { mutableStateOf(false) }
    var modelSheet by remember { mutableStateOf(false) }
    val listState = rememberLazyListState()
    LaunchedEffect(store.ws.id) {
        st.loadModels()
        runCatching { st.loadList() }
        runCatching { st.open(st.currentId) }
        store.realtime.collect { m -> if (m.type == "run_event") st.onRunEvent(m.data) }
    }
    LaunchedEffect(st.messages.size, st.liveText.length / 200) {
        val n = st.messages.size + 2
        if (n > 0) runCatching { listState.animateScrollToItem(n) }
    }
    val currentPage = (nav.stack.lastOrNull { it is Route.Page } as? Route.Page)?.id
    Column(Modifier.fillMaxSize().background(c.bg).imePadding()) {
        Row(Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            IconBtn(if (embedded) "close" else "chevron-left", onClose)
            Txt(st.title.ifEmpty { s["nav.assistant"] }, Modifier.weight(1f).padding(horizontal = 4.dp), size = 16.sp, weight = FontWeight.SemiBold, maxLines = 1)
            IconBtn("history", { listSheet = true })
            IconBtn("new-page", { scope.launch { st.open("") } })
        }
        HLine()
        LazyColumn(Modifier.weight(1f).fillMaxWidth(), state = listState) {
            if (!st.ready) item { Empty(s["agent.noProvider"] + if (st.providerError.isNotEmpty()) "：" + st.providerError else "", "assistant") }
            else if (st.messages.isEmpty() && !st.running) item { Empty(s["agent.welcome"], "assistant") }
            items(st.messages, key = { it.str("id") }) { m -> MessageView(m, st, nav) }
            if (st.running) item {
                Column(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 6.dp)) {
                    if (st.liveReasoning.isNotEmpty()) Collapsible(s["agent.thinking"], st.liveReasoning)
                    for (t in st.liveTools) ToolRow(t, st.toolStatus[t.str("call_id")])
                    if (st.liveText.isNotEmpty()) MarkdownText(st.liveText)
                    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(top = 6.dp)) {
                        Spinner(14.dp)
                        Spacer(Modifier.width(6.dp))
                        Faint(when {
                            st.compacting -> s["agent.compacting"]
                            st.sub.isNotEmpty() -> st.sub
                            st.retry.isNotEmpty() -> st.retry
                            else -> s["agent.working"]
                        }, size = 12.sp)
                    }
                }
            }
            if (st.todos.isNotEmpty()) item { TodosCard(st.todos) }
            items(st.interactions, key = { "i" + it.str("id") }) { InteractionCard(it, st) }
            st.checkpoint?.let { (_, n) ->
                if (!st.running) item {
                    Row(Modifier.padding(14.dp), verticalAlignment = Alignment.CenterVertically) {
                        Faint(s.t("agent.changedPages", "n" to n), Modifier.weight(1f))
                        Btn(s["agent.revert"], {
                            scope.launch {
                                try {
                                    Toasts.ok(s.t("agent.reverted", "n" to st.revert()))
                                } catch (e: RpcException) {
                                    Toasts.error(errorText(e, s))
                                }
                            }
                        }, small = true)
                    }
                }
            }
            if (st.error.isNotEmpty()) item { Txt(st.error, Modifier.padding(14.dp), color = c.danger, size = 13.sp) }
            item { Spacer(Modifier.height(12.dp)) }
        }
        HLine()
        // 发送区：引用、输入、模式与模型、发送 / 停止
        Column(Modifier.fillMaxWidth().padding(10.dp)) {
            if (ChatRefs.pending.isNotEmpty()) Row(Modifier.horizontalScroll(rememberScrollState()).padding(bottom = 6.dp)) {
                for (r in ChatRefs.pending.toList()) Chip((r.str("title").ifEmpty { r.str("text").take(20) }) + "  ×", modifier = Modifier.padding(end = 4.dp)) { ChatRefs.pending.remove(r) }
            }
            Field(text, { text = it }, placeholder = s["agent.placeholder"], singleLine = false, minLines = 2)
            Spacer(Modifier.height(6.dp))
            Row(verticalAlignment = Alignment.CenterVertically) {
                Chip(modeLabel(st.mode, s)) { modeSheet = true }
                Spacer(Modifier.width(6.dp))
                Chip(st.currentModel?.str("name") ?: st.model.ifEmpty { "…" }, modifier = Modifier.weight(1f, fill = false)) { modelSheet = true }
                Spacer(Modifier.weight(1f))
                val pct = (st.context * 100 / maxOf(1, st.budget)).toInt()
                if (pct > 0) Faint("$pct%", Modifier.padding(end = 6.dp), size = 11.sp)
                if (st.running) IconBtn("stop", { scope.launch { runCatching { st.stop() } } }, tint = c.danger)
                else IconBtn("send", {
                    val t = text.trim()
                    if (t.isEmpty()) return@IconBtn
                    text = ""
                    scope.launch {
                        try {
                            st.send(t, currentPage)
                        } catch (e: RpcException) {
                            st.error = errorText(e, s)
                            text = t
                        }
                    }
                }, tint = c.accent, enabled = st.ready)
            }
        }
    }
    if (listSheet) ConversationsSheet(st) { listSheet = false }
    if (modeSheet) ActionSheet(
        listOf("plan" to "eye", "ask_all" to "shield", "ask_destructive" to "warning", "auto" to "sparkle").map { (k, icon) ->
            MenuItem(modeLabel(k, s), icon, checked = st.mode == k) { st.mode = k; scope.launch { runCatching { st.saveSettings() } } }
        },
        { modeSheet = false },
    )
    if (modelSheet) {
        val efforts = st.currentModel?.arr("efforts")?.map { it.asStr() }?.filter { it != "default" } ?: emptyList()
        ActionSheet(
            (if (efforts.isNotEmpty()) listOf(MenuItem(s["agent.effort"], heading = true)) + efforts.map { e ->
                MenuItem(effortName(e, s), checked = st.effort == e) { st.effort = e; scope.launch { runCatching { st.saveSettings() } } }
            } + MenuItem(s["agent.model"], heading = true) else emptyList()) + st.models.map { m ->
                MenuItem(m.str("name"), checked = st.model.ifEmpty { st.defaultModel } == m.str("id"), hint = m.str("description").ifEmpty { null }) {
                    st.model = m.str("id"); scope.launch { runCatching { st.saveSettings() } }
                }
            },
            { modelSheet = false },
        )
    }
}

private fun modeLabel(m: String, s: cn.lemonit.note.core.Strings) = when (m) {
    "plan" -> s["agent.modePlan"]
    "ask_all" -> s["agent.modeAskAll"]
    "auto" -> s["agent.modeAuto"]
    else -> s["agent.modeAskDestructive"]
}

private fun effortName(e: String, s: cn.lemonit.note.core.Strings) = when (e) {
    "none" -> s["agent.effortNone"]
    "minimal" -> s["agent.effortMin"]
    "low" -> s["agent.effortLow"]
    "medium" -> s["agent.effortMid"]
    "high" -> s["agent.effortHigh"]
    "xhigh" -> s["agent.effortXHigh"]
    "max" -> s["agent.effortMax"]
    else -> e
}

@Composable
private fun MessageView(m: JObj, st: AgentState, nav: Navigator) {
    val c = Ln.colors
    val role = m.str("role")
    if (role == "tool") return
    Column(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 6.dp), horizontalAlignment = if (role == "user") Alignment.End else Alignment.Start) {
        for (p in m.arr("parts").map { it.asObj() }) {
            when (p.str("type")) {
                "text" -> if (role == "user") {
                    Box(Modifier.clip(RoundedCornerShape(10.dp)).background(c.bgActive).padding(horizontal = 12.dp, vertical = 8.dp)) { Txt(p.str("text"), size = 15.sp) }
                    val refs = p.arr("refs").map { it.asObj() }
                    if (refs.isNotEmpty()) Row(Modifier.padding(top = 4.dp)) {
                        for (r in refs) Chip(r.str("title").ifEmpty { r.str("kind") }, modifier = Modifier.padding(start = 4.dp)) {
                            val id = r.str("pageId").ifEmpty { r.str("id") }
                            if (r.str("kind") != "selection" && id.isNotEmpty()) nav.push(Route.Page(id))
                        }
                    }
                } else MarkdownText(p.str("text"))
                "reasoning" -> Collapsible(Ln.s["agent.thinking"], p.str("text"))
                "tool_call" -> ToolRow(p, st.toolStatus[p.str("call_id")])
                "image" -> Faint("[image]")
            }
        }
    }
}

@Composable
private fun Collapsible(title: String, body: String) {
    var open by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth().padding(vertical = 3.dp)) {
        Row(Modifier.clickable { open = !open }, verticalAlignment = Alignment.CenterVertically) {
            LnIcon(if (open) "chevron-down" else "chevron-right", 13.dp, Ln.colors.text3)
            Spacer(Modifier.width(4.dp))
            Faint(title, size = 13.sp)
        }
        if (open) Txt(body, Modifier.padding(start = 17.dp, top = 4.dp), size = 13.sp, color = Ln.colors.text2)
    }
}

/** 工具调用卡片：名称、参数摘要、状态、结果（可展开）。 */
@Composable
private fun ToolRow(call: JObj, status: JObj?) {
    val c = Ln.colors
    var open by remember { mutableStateOf(false) }
    val st = status?.str("status") ?: call.str("status")
    Column(Modifier.fillMaxWidth().padding(vertical = 3.dp).clip(RoundedCornerShape(6.dp)).border(1.dp, c.border, RoundedCornerShape(6.dp)).clickable { open = !open }.padding(8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            when (st) {
                "running", "preparing" -> Spinner(13.dp)
                "error", "denied", "interrupted" -> LnIcon("error", 14.dp, c.danger)
                else -> LnIcon("check", 14.dp, c.success)
            }
            Spacer(Modifier.width(6.dp))
            Txt(call.str("title").ifEmpty { call.str("name") }, size = 13.sp, weight = FontWeight.Medium, maxLines = 1)
            val arg = call.obj("args").let { a -> a.str("query", a.str("title", a.str("page_id", a.str("pattern")))) }
            if (arg.isNotEmpty()) Faint("  " + arg, size = 12.sp, maxLines = 1)
            (status?.long("duration") ?: 0L).takeIf { it > 0 }?.let { Faint("  ${it}ms", size = 11.sp) }
        }
        if (open) {
            Txt(Json.stringify(call["args"]).take(1200), Modifier.padding(top = 6.dp), size = 11.sp, color = c.text2)
            status?.str("text")?.takeIf { it.isNotEmpty() }?.let { Txt(it.take(2000), Modifier.padding(top = 6.dp), size = 11.sp, color = c.text2) }
        }
    }
}

@Composable
private fun TodosCard(todos: List<JObj>) {
    val c = Ln.colors
    Column(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 6.dp).clip(RoundedCornerShape(8.dp)).background(c.bgSoft).padding(10.dp)) {
        Txt(Ln.s["agent.plan"], size = 13.sp, weight = FontWeight.SemiBold)
        for (t in todos) Row(Modifier.padding(top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            when (t.str("status")) {
                "completed" -> CheckBox(true, null, 15.dp)
                "in_progress" -> Spinner(14.dp)
                else -> CheckBox(false, null, 15.dp)
            }
            Spacer(Modifier.width(8.dp))
            Txt(t.str("content"), size = 13.sp, color = if (t.str("status") == "completed") c.text3 else c.text)
        }
    }
}

/** 审批卡片与提问卡片（与网页版 InteractionCard 一致）。 */
@Composable
private fun InteractionCard(it: JObj, st: AgentState) {
    val s = Ln.s
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    var reason by remember { mutableStateOf("") }
    val picks = remember { mutableStateMapOf<Int, List<String>>() }
    val others = remember { mutableStateMapOf<Int, String>() }
    fun act(b: suspend () -> Unit) = scope.launch {
        try {
            b()
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }
    Column(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 6.dp).clip(RoundedCornerShape(8.dp)).border(1.dp, c.accent.copy(alpha = 0.4f), RoundedCornerShape(8.dp)).padding(12.dp)) {
        if (it.str("kind") == "approval") {
            Txt(s["agent.approveTitle"], weight = FontWeight.SemiBold, size = 14.sp)
            Txt(it.str("title").ifEmpty { it.str("name") }, Modifier.padding(top = 4.dp), size = 14.sp, color = if (it.bool("destructive")) c.danger else c.text)
            Txt(Json.stringify(it["args"]).take(600), Modifier.padding(top = 4.dp), size = 11.sp, color = c.text2)
            Field(reason, { reason = it }, Modifier.padding(top = 8.dp), placeholder = s["agent.denyReason"])
            Row(Modifier.padding(top = 8.dp)) {
                Btn(s["agent.deny"], { act { st.respond(it.str("id"), false, answer = reason) } }, small = true, kind = BtnKind.Ghost)
                Spacer(Modifier.width(6.dp))
                Btn(s["agent.alwaysAllow"], { act { st.respond(it.str("id"), true, always = true) } }, small = true)
                Spacer(Modifier.width(6.dp))
                Btn(s["agent.allow"], { act { st.respond(it.str("id"), true) } }, small = true, kind = BtnKind.Primary)
            }
        } else {
            val qs = it.arr("questions").map { q -> q.asObj() }
            for ((qi, q) in qs.withIndex()) {
                Txt(q.str("question", q.str("header")), weight = FontWeight.Medium, size = 14.sp, modifier = Modifier.padding(top = 4.dp))
                val multi = q.bool("multiSelect") || q.bool("multi")
                for (o in q.arr("options")) {
                    val label = o.asObj().str("label").ifEmpty { o.asStr() }
                    val on = label in (picks[qi] ?: emptyList())
                    ListRow(label, subtitle = o.asObj().str("description").ifEmpty { null }, trailing = { if (on) LnIcon("check", 16.dp, c.accent) }) {
                        val cur = picks[qi] ?: emptyList()
                        picks[qi] = if (multi) (if (on) cur - label else cur + label) else (if (on) emptyList() else listOf(label))
                    }
                }
                Field(others[qi] ?: "", { others[qi] = it }, placeholder = s["agent.otherAnswer"])
            }
            val ok = qs.indices.all { i -> (picks[i]?.isNotEmpty() == true) || (others[i] ?: "").isNotBlank() }
            Btn(s["agent.submit"], {
                val answer = qs.mapIndexed { i, q ->
                    val a = (picks[i] ?: emptyList()) + listOfNotNull(others[i]?.trim()?.takeIf { x -> x.isNotEmpty() })
                    q.str("header", q.str("question")) + "：" + a.joinToString("、")
                }.joinToString("\n")
                act { st.respond(it.str("id"), answer = answer) }
            }, Modifier.padding(top = 8.dp), kind = BtnKind.Primary, enabled = ok, small = true)
        }
    }
}

@Composable
private fun ConversationsSheet(st: AgentState, onDismiss: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var menu by remember { mutableStateOf<JObj?>(null) }
    var rename by remember { mutableStateOf<JObj?>(null) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    Sheet(onDismiss, s["agent.history"], fullHeight = true) {
        ListRow(s["agent.newChat"], icon = "plus") { onDismiss(); scope.launch { st.open("") } }
        for (cv in st.conversations) ListRow(
            cv.str("title").ifEmpty { s["common.untitled"] }, subtitle = Time.relative(cv.long("updated_at"), s.isZh), icon = if (cv.bool("running")) "refresh" else "comment",
            selected = cv.str("id") == st.currentId, onLongClick = { menu = cv },
        ) { onDismiss(); scope.launch { runCatching { st.open(cv.str("id")) } } }
    }
    menu?.let { cv ->
        ActionSheet(
            listOf(
                MenuItem(s["common.rename"], "edit") { rename = cv },
                MenuItem(s["common.delete"], "trash", danger = true) {
                    confirm = ConfirmRequest(s["common.delete"], cv.str("title"), s["common.delete"], true) {
                        scope.launch {
                            runCatching {
                                st.store.api.del("/api/agent/conversations/${cv.str("id")}")
                                if (cv.str("id") == st.currentId) st.open("")
                                st.loadList()
                            }
                        }
                    }
                },
            ),
            { menu = null },
        )
    }
    rename?.let { cv ->
        PromptDialog(s["common.rename"], cv.str("title"), onDismiss = { rename = null }) { t ->
            scope.launch {
                runCatching {
                    st.store.api.patch("/api/agent/conversations/${cv.str("id")}", mapOf("title" to t))
                    if (cv.str("id") == st.currentId) st.title = t
                    st.loadList()
                }
            }
        }
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

/**
 * 智能体的界面工具（spec §9.5 ui_open）：服务器经实时连接发来 client_tool，界面执行后回 client_tool_result。
 * render_check 由核心自己排版检查（§7.6），不到界面。
 */
@Composable
fun ClientTools(store: WorkspaceStore, nav: Navigator) {
    LaunchedEffect(store.ws.id) {
        store.realtime.collect { m ->
            if (m.type != "client_tool" && !(m.type == "agent.client_tool")) return@collect
            val d = m.data
            val args = d.obj("args")
            val result: Map<String, Any?> = when (d.str("tool")) {
                "ui_open" -> {
                    val pid = args.str("page_id")
                    if (pid.isNotEmpty()) {
                        nav.push(Route.Page(pid, args.str("block_id").ifEmpty { null }))
                        mapOf("ok" to true)
                    } else mapOf("error" to "page_id required")
                }
                else -> mapOf("error" to "unsupported on android")
            }
            store.send("client_tool_result", mapOf("call_id" to d.str("call_id"), "result" to result))
        }
    }
}

