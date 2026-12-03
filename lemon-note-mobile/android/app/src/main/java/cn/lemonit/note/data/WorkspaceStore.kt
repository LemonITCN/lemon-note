package cn.lemonit.note.data

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.int
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.launch

/** 实时消息（网页版 WebSocket 消息同形，§4.2 ws.event）。 */
data class RtMsg(val type: String, val data: JObj, val raw: JObj)

/** 协作者在某页面上的位置（§9.5）。 */
/** 协作者（§9.5）：anchor / head 是块内序列偏移（§15.1 口径），anchor 在另一块时 anchorBlock 给出。 */
data class Presence(val key: String, val userId: String, val name: String, val color: String, val block: String, val anchor: Int, val head: Int, val at: Long, val anchorBlock: String = "")

/** 书签（§13.4）：页面、标题块、搜索条件、图谱视图；可分组。 */
data class Bookmark(val id: String, val kind: String, val target: JObj, val groupId: String, val position: String, val page: PageMeta?) {
    val title get() = page?.title ?: target.str("title", target.str("q"))
}

data class BookmarkGroup(val id: String, val name: String, val position: String)

/**
 * 当前工作区的状态（与网页版 stores/workspace.ts 对应）：空间、页面树、书签、与我共享、收件箱未读、同步状态、在线协作者。
 */
class WorkspaceStore(initial: Workspace) {
    var ws by mutableStateOf(initial)
    val api = Api(initial.id)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    val spaces = mutableStateListOf<SpaceEntry>()
    var currentSpaceId by mutableStateOf("")
    val pages = mutableStateMapOf<String, PageMeta>()
    private val loadedSpaces = HashSet<String>()
    var favorites by mutableStateOf<List<PageMeta>>(emptyList())
    var bookmarks by mutableStateOf<List<Bookmark>>(emptyList())
    var bookmarkGroups by mutableStateOf<List<BookmarkGroup>>(emptyList())
    var shared by mutableStateOf<List<PageMeta>>(emptyList())
    var recent by mutableStateOf<List<PageMeta>>(emptyList())
    var me by mutableStateOf<UserLite?>(null)
    var isAdmin by mutableStateOf(false)
    var unread by mutableStateOf(0)
    var sync by mutableStateOf(SyncState())
    var loading by mutableStateOf(true)
    var loadError by mutableStateOf<String?>(null)
    val users = mutableStateMapOf<String, UserLite>()
    val expanded = mutableStateMapOf<String, Boolean>()

    /** 散落文件（§6.6、§13.7.1 tree?files=1 的 files）：所在页面 id → 文件。 */
    val looseFiles = mutableStateMapOf<String, List<JObj>>()

    /** 页面 id → 协作者（key = 连接或用户）。 */
    val presence = mutableStateMapOf<String, Map<String, Presence>>()

    private val _rt = MutableSharedFlow<RtMsg>(extraBufferCapacity = 128)
    val realtime: SharedFlow<RtMsg> = _rt

    private val prefKey get() = "expanded.${ws.id}"

    val currentSpace: SpaceEntry? get() = spaces.firstOrNull { it.space.id == currentSpaceId } ?: spaces.firstOrNull()

    suspend fun init() {
        loading = true
        loadError = null
        AppState.prefs().getStringSet(prefKey, emptySet())?.forEach { expanded[it] = true }
        try {
            loadMe()
            loadSpaces()
            currentSpace?.let { loadTree(it.space.id) }
            scope.launch { runCatching { loadSide() } }
            scope.launch { runCatching { loadUsers() } }
            scope.launch { runCatching { loadUnread() } }
            scope.launch { runCatching { sync = SyncState.from(LemonCore.obj("sync.status", mapOf("ws" to ws.id))) } }
        } catch (e: RpcException) {
            loadError = e.message
        } finally {
            loading = false
        }
    }

    fun dispose() {
        scope.cancel()
    }

    private suspend fun loadMe() {
        val r = try {
            LemonCore.obj("server.me", mapOf("ws" to ws.id))
        } catch (_: RpcException) {
            try {
                api.get("/api/bootstrap")
            } catch (_: RpcException) {
                emptyMap()
            }
        }
        val u = (r["user"] ?: r).asObj()
        if (u.str("id").isNotEmpty()) {
            me = UserLite.from(u)
            isAdmin = u.str("role") == "admin" || u["is_admin"] == true
        }
    }

    suspend fun loadSpaces() {
        val r = api.get("/api/spaces")
        val list = r.arr("spaces").map { e ->
            val o = e.asObj()
            SpaceEntry(Space.from(o.obj("space")), o.str("role"))
        }
        spaces.clear()
        spaces.addAll(list)
        val saved = AppState.prefs().getString("space.${ws.id}", "")
        if (currentSpaceId.isEmpty() || list.none { it.space.id == currentSpaceId }) {
            currentSpaceId = list.firstOrNull { it.space.id == saved }?.space?.id ?: list.firstOrNull()?.space?.id ?: ""
        }
    }

    suspend fun loadTree(spaceId: String, force: Boolean = false) {
        if (spaceId.isEmpty() || (spaceId in loadedSpaces && !force)) return
        val r = api.get("/api/spaces/$spaceId/tree", mapOf("files" to 1))
        val keep = pages.values.filter { it.spaceId != spaceId || it.databaseId != null }.associateBy { it.id }
        val fresh = r.metaList()
        pages.clear()
        pages.putAll(keep)
        for (p in fresh) pages[p.id] = p
        val files = r.arr("files").map { it.asObj() }.groupBy { it.str("page_id") }
        for (k in looseFiles.keys.toList()) if (pages[k]?.spaceId == spaceId || k.isEmpty()) looseFiles.remove(k)
        looseFiles.putAll(files)
        loadedSpaces.add(spaceId)
    }

    suspend fun loadSide() {
        val f = api.get("/api/favorites")
        favorites = f.metaList()
        // 书签（§13.7.1 GET /api/bookmarks → {groups, items}）；旧服务器没有这个接口时只用页面收藏
        try {
            val b = api.get("/api/bookmarks")
            bookmarkGroups = b.arr("groups").map { val o = it.asObj(); BookmarkGroup(o.str("id"), o.str("name"), o.str("position")) }
            bookmarks = b.arr("items").map {
                val o = it.asObj()
                val target = o.obj("target") + (if (o.str("title").isNotEmpty()) mapOf("title" to o.str("title")) else emptyMap())
                val page = o.obj("page").takeIf { p -> p.isNotEmpty() }?.let(PageMeta::from)
                    ?: target.str("page_id").takeIf { o.str("kind", "page") == "page" }?.let { pid -> pages[pid] ?: favorites.firstOrNull { x -> x.id == pid } }
                Bookmark(o.str("id"), o.str("kind", "page"), target, o.str("group_id"), o.str("position"), page)
            }
        } catch (_: RpcException) {
            bookmarkGroups = emptyList()
            bookmarks = favorites.map { Bookmark(it.id, "page", mapOf("page_id" to it.id), "", it.position, it) }
        }
        shared = try {
            api.get("/api/shared-with-me").metaList()
        } catch (_: RpcException) {
            shared
        }
        recent = try {
            api.get("/api/recent").metaList()
        } catch (_: RpcException) {
            recent
        }
    }

    suspend fun loadUsers() {
        val r = api.get("/api/users")
        for (u in r.arr("users")) {
            val x = UserLite.from(u.asObj())
            users[x.id] = x
        }
    }

    suspend fun loadUnread() {
        val r = api.get("/api/notifications", mapOf("limit" to 50))
        unread = r.int("unread", r.arr("items").count { it.asObj().long("read_at") == 0L })
    }

    fun userName(id: String): String = users[id]?.name ?: if (id == me?.id) me?.name ?: id else id

    fun setSpace(id: String) {
        currentSpaceId = id
        AppState.prefs().edit().putString("space.${ws.id}", id).apply()
        scope.launch { runCatching { loadTree(id) } }
    }

    fun spaceRole(spaceId: String) = spaces.firstOrNull { it.space.id == spaceId }?.role ?: ""

    // ---------- 页面树 ----------

    fun upsert(meta: PageMeta) {
        pages[meta.id] = meta
        val i = favorites.indexOfFirst { it.id == meta.id }
        if (i >= 0) favorites = if (meta.trashedAt > 0) favorites.filter { it.id != meta.id } else favorites.toMutableList().also { it[i] = meta }
    }

    fun children(spaceId: String, parentId: String?): List<PageMeta> =
        pages.values.filter { it.spaceId == spaceId && (it.parentId ?: "") == (parentId ?: "") && it.trashedAt == 0L && it.databaseId == null }
            .sortedWith(compareBy<PageMeta> { it.position }.thenBy { it.id })

    fun hasChildren(id: String) = pages.values.any { it.parentId == id && it.trashedAt == 0L && it.databaseId == null }

    fun toggleExpanded(id: String, open: Boolean? = null) {
        val want = open ?: (expanded[id] != true)
        if (want) expanded[id] = true else expanded.remove(id)
        AppState.prefs().edit().putStringSet(prefKey, expanded.keys.toList().takeLast(500).toSet()).apply()
    }

    fun revealPath(id: String) {
        var p = pages[id]
        val seen = HashSet<String>()
        while (p?.parentId != null && seen.add(p.parentId!!)) {
            expanded[p.parentId!!] = true
            p = pages[p.parentId!!]
        }
    }

    fun breadcrumbs(id: String): List<PageMeta> {
        val out = ArrayList<PageMeta>()
        var p = pages[id]?.parentId?.let { pages[it] }
        val seen = HashSet<String>()
        while (p != null && seen.add(p.id)) {
            out.add(0, p)
            p = p.parentId?.let { pages[it] }
        }
        return out
    }

    suspend fun createPage(spaceId: String? = null, parentId: String? = null, title: String = "", afterId: String? = null, first: Boolean = false, templateId: String? = null): PageMeta {
        val r = api.post(
            "/api/pages",
            mapOf(
                "space_id" to (spaceId ?: currentSpaceId), "parent_id" to (parentId ?: ""), "title" to title,
                "after_id" to (afterId ?: ""), "first" to first, "template_id" to (templateId ?: ""),
            ),
        )
        val m = PageMeta.from(r.obj("meta"))
        upsert(m)
        if (parentId != null) toggleExpanded(parentId, true)
        return m
    }

    suspend fun createDatabase(spaceId: String? = null, parentId: String? = null, inline: Boolean = false): JObj {
        val r = api.post("/api/databases", mapOf("space_id" to (spaceId ?: currentSpaceId), "parent_id" to (parentId ?: ""), "title" to "", "inline" to inline))
        val p = r.obj("page")
        if (p.isNotEmpty()) upsert(PageMeta.from(p))
        return r
    }

    suspend fun movePage(id: String, spaceId: String? = null, parentId: String? = null, afterId: String? = null, first: Boolean = false): PageMeta {
        val r = api.post("/api/pages/$id/move", mapOf("space_id" to (spaceId ?: ""), "parent_id" to (parentId ?: ""), "after_id" to (afterId ?: ""), "first" to first))
        val m = PageMeta.from(r.obj("meta"))
        upsert(m)
        return m
    }

    suspend fun trashPage(id: String) {
        api.del("/api/pages/$id")
        pages[id]?.let { pages[id] = it.copy(trashedAt = System.currentTimeMillis(), trashRoot = id) }
    }

    suspend fun duplicatePage(id: String, withChildren: Boolean = true): PageMeta {
        val r = api.post("/api/pages/$id/duplicate", mapOf("with_children" to withChildren, "suffix" to ""))
        val m = PageMeta.from(r.obj("meta"))
        upsert(m)
        return m
    }

    fun isFavorite(id: String) = favorites.any { it.id == id } || bookmarks.any { it.kind == "page" && (it.page?.id == id || it.target.str("page_id") == id) }

    suspend fun setFavorite(id: String, on: Boolean) {
        if (on) api.put("/api/favorites/$id") else api.del("/api/favorites/$id")
        loadSide()
    }

    /** 书签（§13.4）：收藏标题块、搜索条件、图谱视图。 */
    suspend fun addBookmark(kind: String, target: Map<String, Any?>, groupId: String? = null) {
        api.post("/api/bookmarks", mapOf("kind" to kind, "target" to target, "title" to target["title"], "group_id" to (groupId ?: "")))
        loadSide()
    }

    suspend fun removeBookmark(b: Bookmark) {
        try {
            api.del("/api/bookmarks/${b.id}")
        } catch (e: RpcException) {
            // 旧服务器：页面书签按页面 id 删
            val pageId = b.page?.id ?: b.target.str("page_id")
            if (b.kind == "page" && pageId.isNotEmpty()) api.del("/api/favorites/$pageId") else throw e
        }
        loadSide()
    }

    suspend fun createBookmarkGroup(name: String) {
        api.post("/api/bookmark-groups", mapOf("name" to name))
        loadSide()
    }

    suspend fun moveBookmark(b: Bookmark, groupId: String, afterId: String?) {
        api.patch("/api/bookmarks/${b.id}", mapOf("group_id" to groupId, "after_id" to (afterId ?: ""), "move" to true))
        loadSide()
    }

    // ---------- 实时消息 ----------

    fun onRealtime(msg: JObj) {
        val type = msg.str("type")
        val data = (msg["data"] ?: msg).asObj()
        when (type) {
            "page" -> data.obj("meta").takeIf { it.isNotEmpty() }?.let { upsert(PageMeta.from(it)) }
            "page_removed" -> pages.remove(data.str("id"))
            "shares" -> scope.launch { runCatching { loadSide(); loadSpaces() } }
            "notifications" -> scope.launch { runCatching { loadUnread() } }
            "tree" -> {
                val sid = data.str("space_id", data.str("space"))
                scope.launch { runCatching { loadTree(sid.ifEmpty { currentSpaceId }, force = true) } }
            }
            "open" -> scope.launch {
                runCatching {
                    for (sid in loadedSpaces.toList()) loadTree(sid, true)
                    loadSide()
                }
            }
            "presence" -> onPresence(data)
            "presence.list" -> for (p in data.arr("peers")) onPresence(p.asObj() + ("page" to data.str("page")))
        }
        _rt.tryEmit(RtMsg(type, data, msg))
    }

    private fun onPresence(d: JObj) {
        val page = d.str("page")
        val st = d.obj("state")
        val user = d.obj("user")
        val key = d.str("conn", d.str("conn_id", user.str("id")))
        if (page.isEmpty() || key.isEmpty()) return
        val cur = presence[page].orEmpty().toMutableMap()
        val isNew = key !in cur
        if (st.isEmpty()) cur.remove(key)
        else cur[key] = Presence(
            key, user.str("id", d.str("user_id")), st.str("name", user.str("name", user.str("display_name"))), st.str("color"), st.str("block"),
            st.int("anchor"), st.int("head"), System.currentTimeMillis(), st.str("anchor_block"),
        )
        if (isNew && st.isNotEmpty()) onNewPeer?.invoke(page)
        // 30 秒无更新视为离开
        val now = System.currentTimeMillis()
        cur.entries.removeAll { now - it.value.at > 30_000 }
        presence[page] = cur
    }

    // ---------- 订阅与在线状态 ----------

    private val openPages = HashMap<String, Int>()

    /** 实时订阅一页（§4.2 page.open，引用计数：同一页最后一个视图关闭才 page.close）。 */
    fun openPage(page: String) {
        val n = (openPages[page] ?: 0) + 1
        openPages[page] = n
        if (n == 1) scope.launch { runCatching { LemonCore.call("page.open", mapOf("ws" to ws.id, "page" to page)) } }
    }

    fun closePage(page: String) {
        val n = (openPages[page] ?: 1) - 1
        if (n > 0) {
            openPages[page] = n
            return
        }
        openPages.remove(page)
        presence.remove(page)
        scope.launch { runCatching { LemonCore.call("page.close", mapOf("ws" to ws.id, "page" to page)) } }
    }

    /** 发送在线状态（§4.2 presence.send；state 为 null 表示离开）。 */
    fun sendPresence(page: String, state: Map<String, Any?>?) {
        scope.launch { runCatching { LemonCore.call("presence.send", mapOf("ws" to ws.id, "page" to page, "state" to state)) } }
    }

    /** 有新的连接出现时回调（立即回发一次自己的在线状态，§15.1）。 */
    var onNewPeer: ((page: String) -> Unit)? = null

    /** 发一条实时消息（presence、client_tool_result 等，§9.5）。 */
    fun send(type: String, data: Map<String, Any?>) {
        scope.launch { runCatching { LemonCore.call("ws.send", mapOf("ws" to ws.id, "type" to type, "data" to data)) } }
    }

    fun launch(block: suspend () -> Unit) = scope.launch { block() }

    @Suppress("unused")
    private fun ids(o: JObj, k: String) = o.arr(k).map { it.asStr() }
}
