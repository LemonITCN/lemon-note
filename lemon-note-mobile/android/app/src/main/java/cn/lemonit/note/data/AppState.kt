package cn.lemonit.note.data

import android.content.Context
import android.content.SharedPreferences
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import cn.lemonit.note.core.CoreEvent
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.ui.theme.Appearance
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/**
 * 全局状态：工作区列表、当前工作区、外观、后台任务。所有字段都是 Compose 快照状态，界面直接读。
 * 只在主线程上改。
 */
object AppState {
    val workspaces = mutableStateListOf<Workspace>()
    var activeWs by mutableStateOf<String?>(null)
        private set
    var store by mutableStateOf<WorkspaceStore?>(null)
        private set
    var appearance by mutableStateOf(Appearance())
        private set
    var booted by mutableStateOf(false)
        private set
    var fatal by mutableStateOf<String?>(null)
    val tasks = mutableStateMapOf<String, JObj>()

    /** 资源计数（§14.8「关于 → 诊断」）：存活的页面视图、块视图、Scene、位图。 */
    val counters = mutableStateMapOf<String, Int>()

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private lateinit var sp: SharedPreferences
    private val serverSeq = HashMap<String, Long>()

    fun init(ctx: Context) {
        if (::sp.isInitialized) return
        sp = ctx.getSharedPreferences("lemon-note", Context.MODE_PRIVATE)
        appearance = Appearance(
            theme = sp.getString("theme", "system") ?: "system",
            accent = sp.getString("accent", "blue") ?: "blue",
            density = sp.getString("density", "default") ?: "default",
            font = sp.getString("font", "default") ?: "default",
            reduceMotion = sp.getBoolean("reduce_motion", false),
        )
        scope.launch { LemonCore.events.collect { onEvent(it) } }
    }

    fun prefs(): SharedPreferences = sp

    fun count(kind: String, delta: Int) {
        counters[kind] = (counters[kind] ?: 0) + delta
    }

    /** 核心就绪后：取工作区列表，打开上次的工作区。 */
    suspend fun boot() {
        try {
            val settings = LemonCore.hello.obj("settings")
            adoptSettings(settings)
            loadWorkspaces(LemonCore.hello.arr("workspaces").map { it.asObj() })
            val active = LemonCore.hello.str("active_ws").ifEmpty { workspaces.firstOrNull()?.id ?: "" }
            if (active.isNotEmpty() && workspaces.any { it.id == active }) activate(active)
        } finally {
            booted = true
        }
    }

    suspend fun refreshWorkspaces() {
        val r = LemonCore.obj("ws.list")
        loadWorkspaces(r.arr("workspaces").map { it.asObj() })
    }

    private fun loadWorkspaces(list: List<JObj>) {
        val ws = list.map { Workspace.from(it) }.filter { it.kind == "server" }
        workspaces.clear()
        workspaces.addAll(ws)
        store?.let { s -> ws.firstOrNull { it.id == s.ws.id }?.let { s.ws = it } }
    }

    fun upsertWorkspace(w: Workspace) {
        val i = workspaces.indexOfFirst { it.id == w.id }
        if (i >= 0) workspaces[i] = w else workspaces.add(w)
        store?.let { if (it.ws.id == w.id) it.ws = w }
    }

    suspend fun activate(id: String) {
        // 激活失败（离线、需要登录、引擎出错）也照样进入这个工作区：界面显示登录页或错误，用户能切换或重试
        val activateError = try {
            LemonCore.call("ws.activate", mapOf("ws" to id))
            null
        } catch (e: RpcException) {
            e
        }
        activeWs = id
        val w = workspaces.firstOrNull { it.id == id } ?: return
        store?.dispose()
        val s = WorkspaceStore(w)
        store = s
        sp.edit().putString("active_ws", id).apply()
        if (activateError != null && activateError.code != RpcException.SERVER_OFFLINE && activateError.code != RpcException.AUTH_REQUIRED) {
            s.loadError = activateError.message
        }
        if (!w.needsLogin) scope.launch { s.init() }
    }

    /** 登录完成后重新加载当前工作区。 */
    fun reloadActive() {
        val s = store ?: return
        scope.launch {
            runCatching { refreshWorkspaces() }
            s.init()
        }
    }

    suspend fun removeWorkspace(id: String, force: Boolean) {
        LemonCore.call("ws.remove", mapOf("ws" to id, "delete_files" to true, "force" to force))
        workspaces.removeAll { it.id == id }
        if (activeWs == id) {
            store?.dispose()
            store = null
            activeWs = null
            workspaces.firstOrNull()?.let { activate(it.id) }
        }
    }

    // ---------- 外观 ----------

    fun updateAppearance(a: Appearance) {
        appearance = a
        sp.edit().putString("theme", a.theme).putString("accent", a.accent).putString("density", a.density)
            .putString("font", a.font).putBoolean("reduce_motion", a.reduceMotion).apply()
        scope.launch {
            runCatching {
                LemonCore.call(
                    "core.settings.set",
                    mapOf("appearance" to mapOf("theme" to a.theme, "accent" to a.accent, "density" to a.density, "font" to a.font, "reduce_motion" to a.reduceMotion)),
                )
            }
        }
        LemonCore.setTheme(effectiveTheme(), a.accent)
        cn.lemonit.note.render.Renderer.clear()
    }

    fun effectiveTheme(): String = when (appearance.theme) {
        "dark" -> "dark"
        "light" -> "light"
        else -> LemonCore.systemTheme()
    }

    private fun adoptSettings(s: JObj) {
        val a = s.obj("appearance")
        if (a.isEmpty()) return
        appearance = Appearance(
            theme = a.str("theme", appearance.theme), accent = a.str("accent", appearance.accent),
            density = a.str("density", appearance.density), font = a.str("font", appearance.font),
            reduceMotion = a.bool("reduce_motion", appearance.reduceMotion),
        )
    }

    // ---------- 事件 ----------

    private fun onEvent(ev: CoreEvent) {
        val p = ev.p
        when (ev.ev) {
            "ws.state" -> {
                val i = workspaces.indexOfFirst { it.id == p.str("ws") }
                if (i >= 0) upsertWorkspace(workspaces[i].copy(state = p.str("state"), error = p.str("error")))
            }
            "server.state" -> {
                val id = p.str("ws", p.str("server"))
                val seq = p.long("seq")
                if (seq > 0 && seq < (serverSeq[id] ?: 0)) return
                if (seq > 0) serverSeq[id] = seq
                val i = workspaces.indexOfFirst { it.id == id }
                if (i >= 0) {
                    val old = workspaces[i]
                    val u = p.obj("user")
                    val nw = old.copy(
                        auth = p.str("state"), stage = p.str("stage"), error = p.str("error", old.error),
                        user = if (u.isNotEmpty()) UserLite.from(u) else if (p.str("state") == "connected") old.user else old.user,
                    )
                    upsertWorkspace(nw)
                    if (old.needsLogin && !nw.needsLogin && nw.auth == "connected" && store?.ws?.id == id) reloadActive()
                }
            }
            "sync.state" -> {
                val s = store
                if (s != null && s.ws.id == p.str("ws")) s.sync = SyncState.from(p)
            }
            "ws.event" -> {
                val s = store
                if (s != null && s.ws.id == p.str("ws")) s.onRealtime(p.obj("msg"))
            }
            "ws.task" -> tasks[p.str("task")] = p
            "core.fatal" -> fatal = p.str("message")
        }
    }

    fun activeStore(): WorkspaceStore? = store

    @Suppress("unused")
    private fun strList(o: JObj, k: String) = o.arr(k).map { it.asStr() }
}
