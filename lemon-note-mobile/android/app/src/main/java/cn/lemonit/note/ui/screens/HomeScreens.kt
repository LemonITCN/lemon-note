package cn.lemonit.note.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.int
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.Bookmark
import cn.lemonit.note.data.BookmarkGroup
import cn.lemonit.note.data.PageMeta
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.data.metaList
import cn.lemonit.note.ui.LocalLayout
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.SectionLabel
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.Calendar

/** 顶栏：左边返回或打开侧栏，中间标题，右边动作。 */
@Composable
fun TopBar(title: String, onBack: (() -> Unit)?, onMenu: (() -> Unit)? = null, actions: @Composable () -> Unit = {}) {
    Row(Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        when {
            onBack != null -> IconBtn("chevron-left", onBack)
            onMenu != null -> IconBtn("menu", onMenu)
            else -> Spacer(Modifier.width(8.dp))
        }
        Txt(title, Modifier.weight(1f).padding(horizontal = 4.dp), size = 16.sp, weight = FontWeight.SemiBold, maxLines = 1)
        actions()
    }
}

/** 首页（Notion 手机版式）：问候、今天的日记、最近、书签。 */
@Composable
fun HomeScreen(store: WorkspaceStore, onMenu: (() -> Unit)?) {
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val zh = s.isZh
    val h = Calendar.getInstance().get(Calendar.HOUR_OF_DAY)
    val greeting = when {
        h < 6 -> if (zh) "夜深了" else "Good night"
        h < 12 -> if (zh) "早上好" else "Good morning"
        h < 18 -> if (zh) "下午好" else "Good afternoon"
        else -> if (zh) "晚上好" else "Good evening"
    }
    LaunchedEffect(store) { runCatching { store.loadSide() } }
    Column(Modifier.fillMaxSize()) {
        TopBar("", null, onMenu) {
            IconBtn("terminal", { nav.palette = "command" })
            IconBtn("search", { nav.palette = "quick" })
        }
        store.loadError?.let { err ->
            cn.lemonit.note.ui.components.Banner(err, Ln.colors.dangerBg, Ln.colors.danger) {
                Btn(s["common.retry"], { scope.launch { store.init() } }, kind = BtnKind.Ghost, small = true)
            }
        }
        LazyColumn(Modifier.fillMaxSize()) {
            item {
                Txt(
                    greeting + (store.me?.name?.let { if (zh) "，$it" else ", $it" } ?: ""),
                    Modifier.padding(horizontal = 20.dp, vertical = 8.dp), size = 26.sp, weight = FontWeight.Bold,
                )
                Row(Modifier.padding(horizontal = 16.dp, vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    QuickCard("calendar", s["android.daily.today"], Modifier.weight(1f)) {
                        scope.launch {
                            try {
                                nav.push(Route.Page(openDaily(store, null)))
                            } catch (e: RpcException) {
                                Toasts.error(errorText(e, s))
                            }
                        }
                    }
                    QuickCard("graph", s["android.graph.title"], Modifier.weight(1f)) { nav.push(Route.Graph()) }
                    QuickCard("assistant", s["nav.assistant"], Modifier.weight(1f)) { nav.push(Route.Agent) }
                }
            }
            if (store.recent.isNotEmpty()) {
                item { SectionLabel(s["nav.recent"]) }
                item {
                    LazyRow(contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        items(store.recent.take(20), key = { it.id }) { p -> RecentCard(p) { nav.push(Route.Page(p.id)) } }
                    }
                }
            }
            item { SectionLabel(s["android.bookmarks"]) { IconBtn("more", { nav.push(Route.Bookmarks) }, size = 30.dp, iconSize = 16.dp) } }
            if (store.bookmarks.isEmpty()) item { Faint(s["android.bookmarks.empty"], Modifier.padding(horizontal = 20.dp, vertical = 6.dp)) }
            items(store.bookmarks.take(30), key = { "b" + it.id }) { b -> BookmarkRow(b, store) { nav.push(it) } }
            item { Spacer(Modifier.height(96.dp)) }
        }
    }
}

@Composable
private fun QuickCard(icon: String, label: String, modifier: Modifier, onClick: () -> Unit) {
    val c = Ln.colors
    Column(
        modifier.height(76.dp).clip(RoundedCornerShape(8.dp)).border(1.dp, c.border, RoundedCornerShape(8.dp))
            .clickable(onClick = onClick).padding(12.dp),
        verticalArrangement = Arrangement.SpaceBetween,
    ) {
        LnIcon(icon, 20.dp, c.text2)
        Txt(label, size = 13.sp, maxLines = 1)
    }
}

@Composable
private fun RecentCard(p: PageMeta, onClick: () -> Unit) {
    val c = Ln.colors
    Column(
        Modifier.size(136.dp, 112.dp).clip(RoundedCornerShape(8.dp)).border(1.dp, c.border, RoundedCornerShape(8.dp))
            .background(c.bgSoft).clickable(onClick = onClick),
    ) {
        Box(Modifier.fillMaxWidth().height(40.dp).background(c.bgSunken))
        Column(Modifier.padding(horizontal = 10.dp).padding(top = 0.dp)) {
            Box(Modifier.padding(top = 0.dp).let { it }) { PageIconView(p.icon, p.kind, 24.dp) }
            Spacer(Modifier.height(4.dp))
            Txt(p.title.ifEmpty { Ln.s["common.untitled"] }, size = 13.sp, weight = FontWeight.Medium, maxLines = 2)
            Faint(Time.relative(p.updatedAt, Ln.s.isZh), size = 11.sp, maxLines = 1)
        }
    }
}

/** 书签一行：页面、标题块、搜索条件、图谱视图（§13.4）。 */
@Composable
fun BookmarkRow(b: Bookmark, store: WorkspaceStore, go: (Route) -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var menu by remember { mutableStateOf(false) }
    val (icon, title) = when (b.kind) {
        "block", "heading" -> "h1" to b.target.str("title", s["common.untitled"])
        "search" -> "search" to b.target.str("q")
        "graph" -> "graph" to b.target.str("title", s["android.graph.title"])
        else -> "page" to (b.page?.title?.ifEmpty { s["common.untitled"] } ?: b.title.ifEmpty { s["common.untitled"] })
    }
    ListRow(
        title,
        leading = { if (b.kind == "page") PageIconView(b.page?.icon, b.page?.kind ?: "page", 18.dp) else LnIcon(icon, 18.dp) },
        onLongClick = { menu = true },
    ) {
        when (b.kind) {
            "block", "heading" -> go(Route.Page(b.target.str("page_id"), b.target.str("block_id").ifEmpty { null }))
            "search" -> {
                SearchState.pending = b.target.str("q")
                go(Route.Search)
            }
            "graph" -> go(Route.Graph(b.target.str("page_id").ifEmpty { null }))
            else -> (b.page?.id ?: b.target.str("page_id")).takeIf { it.isNotEmpty() }?.let { go(Route.Page(it)) }
        }
    }
    if (menu) ActionSheet(
        listOf(
            MenuItem(s["page.unfavorite"], "star", danger = true) {
                scope.launch {
                    try {
                        store.removeBookmark(b)
                    } catch (e: RpcException) {
                        Toasts.error(errorText(e, s))
                    }
                }
            },
        ) + store.bookmarkGroups.filter { it.id != b.groupId }.map { g ->
            MenuItem(s.t("android.bookmarks.move_to", "name" to g.name), "folder") {
                scope.launch { runCatching { store.moveBookmark(b, g.id, null) } }
            }
        },
        onDismiss = { menu = false }, title = title,
    )
}

@Composable
fun BookmarkGroupRow(g: BookmarkGroup, store: WorkspaceStore, go: (Route) -> Unit) {
    var open by remember { mutableStateOf(true) }
    Column {
        Row(Modifier.fillMaxWidth().clickable { open = !open }.padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            LnIcon(if (open) "chevron-down" else "chevron-right", 13.dp, Ln.colors.text3)
            Spacer(Modifier.width(6.dp))
            LnIcon("folder", 17.dp)
            Spacer(Modifier.width(8.dp))
            Txt(g.name, color = Ln.colors.text2, maxLines = 1)
        }
        if (open) for (b in store.bookmarks.filter { it.groupId == g.id }) Box(Modifier.padding(start = 16.dp)) { BookmarkRow(b, store, go) }
    }
}

/** 书签管理（分组、移动）。 */
@Composable
fun BookmarksScreen(store: WorkspaceStore) {
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    var newGroup by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxSize()) {
        TopBar(s["android.bookmarks"], { nav.pop() }) { IconBtn("folder", { newGroup = true }) }
        LazyColumn(Modifier.fillMaxSize()) {
            items(store.bookmarks.filter { it.groupId.isEmpty() }, key = { it.id }) { BookmarkRow(it, store) { r -> nav.push(r) } }
            items(store.bookmarkGroups, key = { "g" + it.id }) { g -> BookmarkGroupRow(g, store) { r -> nav.push(r) } }
            if (store.bookmarks.isEmpty()) item { Empty(s["android.bookmarks.empty"], "star") }
        }
    }
    if (newGroup) PromptDialog(s["android.bookmarks.new_group"], onDismiss = { newGroup = false }) { name ->
        if (name.isNotBlank()) scope.launch {
            try {
                store.createBookmarkGroup(name.trim())
            } catch (e: RpcException) {
                Toasts.error(errorText(e, s))
            }
        }
    }
}

/** 搜索页给书签「搜索条件」预填用。 */
object SearchState {
    var pending: String? = null
}

/** 搜索（与网页版 SearchDialog 一致：本地标题即时匹配 + 服务端全文搜索）。 */
@Composable
fun SearchScreen(store: WorkspaceStore, onMenu: (() -> Unit)?) {
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    var q by remember { mutableStateOf(SearchState.pending ?: "") }
    var remote by remember { mutableStateOf<List<Pair<PageMeta, String>>>(emptyList()) }
    var busy by remember { mutableStateOf(false) }
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) {
        SearchState.pending = null
        runCatching { focus.requestFocus() }
    }
    LaunchedEffect(q) {
        if (q.isBlank()) {
            remote = emptyList()
            return@LaunchedEffect
        }
        delay(180)
        busy = true
        remote = try {
            store.api.get("/api/search", mapOf("q" to q, "limit" to 20)).arr("results").map {
                val o = it.asObj()
                PageMeta.from(o.obj("meta")) to o.str("snippet")
            }
        } catch (_: RpcException) {
            emptyList()
        }
        busy = false
    }
    val local = remember(q, store.pages.size) {
        val t = q.trim().lowercase()
        val all = store.pages.values.filter { it.trashedAt == 0L && !it.isFile }
        if (t.isEmpty()) all.sortedByDescending { it.updatedAt }.take(12) else all.filter { it.title.lowercase().contains(t) }.take(20)
    }
    val results = remember(local, remote) {
        val seen = HashSet<String>()
        (local.map { it to "" } + remote).filter { seen.add(it.first.id) }.take(40)
    }
    Column(Modifier.fillMaxSize()) {
        Row(Modifier.fillMaxWidth().padding(start = 4.dp, end = 8.dp, top = 6.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            if (onMenu != null && nav.stack.size == 1) IconBtn("menu", onMenu) else IconBtn("chevron-left", { nav.pop() })
            Field(q, { q = it }, Modifier.weight(1f), placeholder = s["common.search"], focus = focus, leadingIcon = "search")
            if (q.isNotBlank()) IconBtn("star", {
                scope.launch {
                    try {
                        store.addBookmark("search", mapOf("q" to q.trim()))
                        Toasts.ok(s["android.bookmarks.added"])
                    } catch (e: RpcException) {
                        Toasts.error(errorText(e, s))
                    }
                }
            })
        }
        if (busy) Box(Modifier.fillMaxWidth().padding(4.dp), contentAlignment = Alignment.Center) { Spinner(16.dp) }
        if (q.isBlank()) SectionLabel(s["nav.recent"])
        LazyColumn(Modifier.fillMaxSize()) {
            items(results, key = { it.first.id }) { (p, snippet) ->
                val path = store.breadcrumbs(p.id).joinToString(" / ") { it.title.ifEmpty { s["common.untitled"] } }
                ListRow(
                    p.title.ifEmpty { s["common.untitled"] },
                    subtitle = snippet.ifEmpty { path.ifEmpty { null } },
                    leading = { PageIconView(p.icon, p.kind, 20.dp) },
                ) { nav.push(Route.Page(p.id)) }
            }
            if (q.isNotBlank() && results.isEmpty() && !busy) item { Empty(s["android.search.none"], "search") }
        }
    }
}

/** 收件箱（与网页版 InboxButton 一致）。 */
@Composable
fun InboxScreen(store: WorkspaceStore, onMenu: (() -> Unit)?) {
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    var items by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    suspend fun load() {
        try {
            val r = store.api.get("/api/notifications", mapOf("limit" to 50))
            items = r.arr("items").map { it.asObj() }
            store.unread = r.int("unread")
        } catch (_: RpcException) {
        }
        loading = false
    }
    LaunchedEffect(store) {
        load()
        store.realtime.collect { if (it.type == "notifications" || it.type == "open") load() }
    }
    Column(Modifier.fillMaxSize()) {
        TopBar(s["inbox.title"], if (nav.stack.size > 1) ({ nav.pop() }) else null, onMenu) {
            if (store.unread > 0) Btn(s["inbox.readAll"], {
                scope.launch {
                    runCatching { store.api.post("/api/notifications/read", mapOf("all" to true)) }
                    load()
                }
            }, kind = BtnKind.Ghost, small = true)
        }
        if (loading) Box(Modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) { Spinner() }
        else if (items.isEmpty()) Empty(s["inbox.empty"], "inbox")
        LazyColumn(Modifier.fillMaxSize()) {
            items(items, key = { it.str("id") }) { it ->
                val name = it.str("actor_name")
                val text = when (it.str("kind")) {
                    "share" -> s.t("inbox.share", "name" to name, "role" to s["share.roles." + it.obj("detail").str("role", "viewer")])
                    "comment" -> s.t("inbox.comment", "name" to name)
                    "mention" -> s.t("inbox.mention", "name" to name)
                    else -> it.str("kind")
                }
                val unread = it.long("read_at") == 0L
                ListRow(
                    text,
                    subtitle = it.str("page_title").ifEmpty { s["common.untitled"] } + " · " + Time.relative(it.long("created_at"), s.isZh),
                    leading = {
                        Box {
                            PageIconView(it.str("page_icon"), it.str("page_kind", "page"), 22.dp)
                            if (unread) Box(Modifier.align(Alignment.TopEnd).size(7.dp).clip(RoundedCornerShape(4.dp)).background(Ln.colors.accent))
                        }
                    },
                ) {
                    if (unread) scope.launch {
                        runCatching { store.api.post("/api/notifications/read", mapOf("ids" to listOf(it.str("id")))) }
                        load()
                    }
                    it.str("page_id").takeIf { id -> id.isNotEmpty() }?.let { id -> nav.push(Route.Page(id)) }
                }
            }
        }
    }
}

/** 回收站（与网页版 TrashPanel 一致）：恢复、彻底删除（二次确认）。 */
@Composable
fun TrashScreen(store: WorkspaceStore) {
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    var items by remember { mutableStateOf<List<PageMeta>>(emptyList()) }
    var q by remember { mutableStateOf("") }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    var loading by remember { mutableStateOf(true) }
    suspend fun load() {
        val sid = store.currentSpace?.space?.id ?: return
        try {
            items = store.api.get("/api/spaces/$sid/trash").metaList().sortedByDescending { it.trashedAt }
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
        loading = false
    }
    LaunchedEffect(store.currentSpaceId) { load() }
    Column(Modifier.fillMaxSize()) {
        TopBar(s["trash.title"], { nav.pop() })
        Field(q, { q = it }, Modifier.padding(horizontal = 16.dp), placeholder = s["trash.searchPlaceholder"], leadingIcon = "search")
        Spacer(Modifier.height(6.dp))
        if (loading) Box(Modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) { Spinner() }
        val list = items.filter { q.isBlank() || it.title.contains(q, true) }
        if (!loading && list.isEmpty()) Empty(s["trash.empty"], "trash")
        LazyColumn(Modifier.fillMaxSize()) {
            items(list, key = { it.id }) { p ->
                ListRow(
                    p.title.ifEmpty { s["common.untitled"] }, subtitle = Time.relative(p.trashedAt, s.isZh),
                    leading = { PageIconView(p.icon, p.kind, 20.dp) },
                    trailing = {
                        IconBtn("undo", {
                            scope.launch {
                                try {
                                    store.api.post("/api/pages/${p.id}/restore")
                                    store.loadTree(p.spaceId, true)
                                    load()
                                } catch (e: RpcException) {
                                    Toasts.error(errorText(e, s))
                                }
                            }
                        })
                        IconBtn("trash", {
                            confirm = ConfirmRequest(s["page.deleteForever"], s["trash.confirmDelete"], s["page.deleteForever"], true) {
                                scope.launch {
                                    try {
                                        store.api.del("/api/trash/${p.id}")
                                        load()
                                    } catch (e: RpcException) {
                                        Toasts.error(errorText(e, s))
                                    }
                                }
                            }
                        }, tint = Ln.colors.danger)
                    },
                ) { nav.push(Route.Page(p.id)) }
            }
        }
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

@Suppress("unused")
private fun unusedLayout() = LocalLayout
