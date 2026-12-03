package cn.lemonit.note.ui.screens

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.PageIconSpec
import cn.lemonit.note.data.PageMeta
import cn.lemonit.note.data.SyncState
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.data.roleAtLeast
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.media.NetImage
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch

/** 页面图标（与网页版 PageIcon.vue 一致：空 = 默认图标，icon:<名> = 自绘图标，file: / http = 图片，其余是字符或表情）。 */
@Composable
fun PageIconView(icon: String?, kind: String = "page", size: Dp = 18.dp, tint: Color = Ln.colors.text2) {
    when (val p = PageIconSpec.parse(icon)) {
        PageIconSpec.None -> LnIcon(if (kind == "database") "database" else if (kind == "file") "file" else "page", size, tint)
        is PageIconSpec.Svg -> LnIcon(p.name, size, Ln.colors.textColor(p.color) ?: tint)
        is PageIconSpec.Image -> NetImage(p.src, Modifier.size(size).clip(RoundedCornerShape(3.dp)), maxWidth = size)
        is PageIconSpec.Text -> Box(Modifier.size(size), contentAlignment = Alignment.Center) {
            androidx.compose.foundation.text.BasicText(p.text, style = TextStyle(fontSize = (size.value * 0.82f).sp))
        }
    }
}

/** 同步状态点（§8.3）：已同步不显示；同步中转圈；离线灰色云；出错红点。 */
@Composable
fun SyncDot(s: SyncState, onClick: (() -> Unit)? = null) {
    val c = Ln.colors
    val mod = Modifier.size(28.dp).let { if (onClick != null) it.clip(RoundedCornerShape(6.dp)).clickable(onClick = onClick) else it }
    when (s.state) {
        "syncing" -> Box(mod, contentAlignment = Alignment.Center) { Spinner(14.dp) }
        "offline" -> Box(mod, contentAlignment = Alignment.Center) { LnIcon("cloud", 17.dp, c.text3) }
        "error" -> Box(mod, contentAlignment = Alignment.Center) { Box(Modifier.size(8.dp).clip(CircleShape).background(c.danger)) }
        else -> if (s.pending > 0) Box(mod, contentAlignment = Alignment.Center) { LnIcon("cloud-up", 17.dp, c.text3) }
    }
}

fun copyText(ctx: Context, text: String) {
    (ctx.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager).setPrimaryClip(ClipData.newPlainText("Lemon Note", text))
}

/** 页面的链接（与网页版 /p/<id> 一致；同一服务器的网页版可以直接打开）。 */
fun pageLink(store: WorkspaceStore, id: String) = store.ws.url.trimEnd('/') + "/p/" + id

/**
 * 侧栏（手机是左侧抽屉，平板常驻）：工作区切换器、搜索 / 首页 / 收件箱 / 日记 / 图谱、书签、与我共享、页面树、回收站 / 设置。
 */
@Composable
fun Sidebar(store: WorkspaceStore, modifier: Modifier = Modifier, onClose: () -> Unit = {}) {
    val s = Ln.s
    val c = Ln.colors
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val ctx = LocalContext.current
    var wsSheet by remember { mutableStateOf(false) }
    var spaceSheet by remember { mutableStateOf(false) }
    var showFav by remember { mutableStateOf(true) }
    var showShared by remember { mutableStateOf(true) }
    var menuFor by remember { mutableStateOf<PageMeta?>(null) }
    val space = store.currentSpace
    val canEdit = roleAtLeast(space?.role ?: "", "editor")
    val roots = space?.let { store.children(it.space.id, null) } ?: emptyList()
    val topBookmarks = store.bookmarks.filter { it.groupId.isEmpty() }

    fun go(r: Route) {
        onClose()
        nav.push(r)
    }

    fun newPage(parent: String? = null) = scope.launch {
        try {
            val p = store.createPage(parentId = parent)
            go(Route.Page(p.id))
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }

    Column(modifier.fillMaxHeight().background(c.bgSoft).statusBarsPadding()) {
        // 工作区与空间
        Row(Modifier.fillMaxWidth().padding(start = 8.dp, end = 4.dp, top = 8.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            Row(
                Modifier.weight(1f).height(40.dp).clip(RoundedCornerShape(6.dp)).clickable { wsSheet = true }.padding(horizontal = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(Modifier.size(24.dp).clip(RoundedCornerShape(5.dp)).background(c.accent), contentAlignment = Alignment.Center) {
                    Txt(store.ws.name.ifEmpty { store.ws.url.substringAfter("//") }.take(1).uppercase(), size = 12.sp, color = Color.White)
                }
                Spacer(Modifier.width(10.dp))
                Column(Modifier.weight(1f)) {
                    Txt(store.ws.name.ifEmpty { store.ws.url.substringAfter("//") }, weight = FontWeight.SemiBold, maxLines = 1)
                    space?.let { Txt(it.space.name, size = 12.sp, color = c.text3, maxLines = 1) }
                }
                SyncDot(store.sync) { go(Route.Sync) }
                LnIcon("chevron-down", 14.dp, c.text3)
            }
            if (canEdit) IconBtn("new-page", { newPage() })
        }
        LazyColumn(Modifier.weight(1f).fillMaxWidth()) {
            item {
                SideItem("search", s["nav.search"]) { go(Route.Search) }
                SideItem("arrow-up-right", s["android.quick.title"]) { onClose(); nav.palette = "quick" }
                SideItem("terminal", s["android.cmd.title"]) { onClose(); nav.palette = "command" }
                SideItem("home", s["nav.home"]) { onClose(); nav.tab(Route.Home) }
                SideItem("inbox", s["android.nav.inbox"], badge = store.unread) { onClose(); nav.tab(Route.Inbox) }
                SideItem("calendar", s["android.daily.today"]) {
                    scope.launch {
                        try {
                            val id = openDaily(store, null)
                            go(Route.Page(id))
                        } catch (e: RpcException) {
                            Toasts.error(errorText(e, s))
                        }
                    }
                }
                SideItem("graph", s["android.graph.title"]) { go(Route.Graph()) }
                if (spaces(store) > 1) SideItem("users", s["nav.spaces"]) { spaceSheet = true }
            }
            if (store.bookmarks.isNotEmpty() || store.bookmarkGroups.isNotEmpty()) {
                item { SectionToggle(s["android.bookmarks"], showFav) { showFav = !showFav } }
                if (showFav) {
                    items(topBookmarks, key = { "bm-" + it.id }) { b ->
                        BookmarkRow(b, store) { r -> go(r) }
                    }
                    for (g in store.bookmarkGroups) {
                        item(key = "bg-" + g.id) { BookmarkGroupRow(g, store) { r -> go(r) } }
                    }
                }
            }
            if (store.shared.isNotEmpty()) {
                item { SectionToggle(s["nav.shared"], showShared) { showShared = !showShared } }
                if (showShared) items(store.shared, key = { "sh-" + it.id }) { p ->
                    SideItemPage(p, 0) { go(Route.Page(p.id)) }
                }
            }
            item {
                Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 6.dp, top = 14.dp, bottom = 2.dp), verticalAlignment = Alignment.CenterVertically) {
                    Txt(s["nav.pages"], Modifier.weight(1f), size = 12.sp, color = c.text3, weight = FontWeight.Medium)
                    if (canEdit) IconBtn("plus", { newPage() }, size = 28.dp, iconSize = 15.dp)
                }
            }
            tree(store, roots, 0, canEdit, onOpen = { go(Route.Page(it)) }, onMenu = { menuFor = it }, onAdd = { newPage(it) })
            if (roots.isEmpty() && !store.loading && canEdit) item { SideItem("plus", s["nav.newPage"], faint = true) { newPage() } }
            if (store.loading) item { Box(Modifier.fillMaxWidth().padding(16.dp), contentAlignment = Alignment.Center) { Spinner() } }
        }
        Box(Modifier.fillMaxWidth().height(1.dp).background(c.border))
        Column(Modifier.padding(vertical = 4.dp)) {
            SideItem("trash", s["nav.trash"]) { go(Route.Trash) }
            SideItem("settings", s["nav.settings"]) { go(Route.Settings()) }
        }
    }

    if (wsSheet) WorkspaceSheet(onDismiss = { wsSheet = false }, onAdd = { wsSheet = false; go(Route.AddServer) })
    if (spaceSheet) ActionSheet(
        store.spaces.map { e ->
            MenuItem(e.space.name, if (e.space.kind == "personal") "user" else "users", checked = e.space.id == store.currentSpaceId) { store.setSpace(e.space.id) }
        },
        onDismiss = { spaceSheet = false }, title = s["nav.spaces"],
    )
    menuFor?.let { p -> PageActions(store, p, canEdit, onDismiss = { menuFor = null }, onOpen = { go(Route.Page(it)) }) }
    @Suppress("UNUSED_VARIABLE") val unused = ctx
}

private fun spaces(store: WorkspaceStore) = store.spaces.size

private fun LazyListScope.tree(
    store: WorkspaceStore,
    list: List<PageMeta>,
    depth: Int,
    canEdit: Boolean,
    onOpen: (String) -> Unit,
    onMenu: (PageMeta) -> Unit,
    onAdd: (String) -> Unit,
) {
    for (p in list) {
        item(key = "t-" + p.id) {
            TreeRow(store, p, depth, canEdit, onOpen, onMenu, onAdd)
        }
        if (store.expanded[p.id] == true) {
            val kids = store.children(p.spaceId, p.id)
            val files = store.looseFiles[p.id].orEmpty()
            for (f in files) item(key = "f-" + f.str("id")) { FileRow(f, depth + 1) }
            if (kids.isEmpty() && files.isEmpty()) item(key = "e-" + p.id) {
                Txt(Ln.s["android.tree.empty"], Modifier.padding(start = (40 + depth * 14).dp, top = 4.dp, bottom = 4.dp), size = 13.sp, color = Ln.colors.text3)
            } else tree(store, kids, depth + 1, canEdit, onOpen, onMenu, onAdd)
        }
    }
}

@Composable
private fun TreeRow(store: WorkspaceStore, p: PageMeta, depth: Int, canEdit: Boolean, onOpen: (String) -> Unit, onMenu: (PageMeta) -> Unit, onAdd: (String) -> Unit) {
    val c = Ln.colors
    val nav = LocalNav.current
    val active = (nav.top as? Route.Page)?.id == p.id
    val open = store.expanded[p.id] == true
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 6.dp).height(36.dp).clip(RoundedCornerShape(5.dp))
            .background(if (active) c.bgActive else Color.Transparent)
            .combinedClickable(onClick = {
                if (p.isFile && p.fileId != null) nav.push(Route.File(p.fileId, p.title, p.mime ?: "", p.parentId)) else onOpen(p.id)
            }, onLongClick = { onMenu(p) })
            .padding(start = (depth * 14).dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(28.dp).clip(RoundedCornerShape(4.dp)).clickable { store.toggleExpanded(p.id) }, contentAlignment = Alignment.Center) {
            if (!p.isFile) LnIcon(if (open) "chevron-down" else "chevron-right", 14.dp, c.text3)
        }
        PageIconView(p.icon, p.kind, 18.dp)
        Spacer(Modifier.width(8.dp))
        Txt(p.title.ifEmpty { Ln.s["common.untitled"] }, Modifier.weight(1f), color = if (active) c.text else c.text2, maxLines = 1)
        if (canEdit && !p.isFile) IconBtn("plus", { onAdd(p.id) }, size = 30.dp, iconSize = 15.dp, tint = c.text3)
    }
}

/** 散落文件（§6.6、§13.7.1）：点开原生预览。 */
@Composable
private fun FileRow(f: cn.lemonit.note.core.JObj, depth: Int) {
    val nav = LocalNav.current
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 6.dp).height(34.dp).clip(RoundedCornerShape(5.dp))
            .clickable { nav.push(Route.File(f.str("id"), f.str("name"), f.str("mime"), f.str("page_id"))) }
            .padding(start = (depth * 14 + 28).dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        LnIcon(if (f.str("mime").startsWith("image/")) "image" else "file", 16.dp, Ln.colors.text3)
        Spacer(Modifier.width(8.dp))
        Txt(f.str("name"), color = Ln.colors.text2, size = 14.sp, maxLines = 1)
    }
}

@Composable
fun SideItem(icon: String, label: String, badge: Int = 0, faint: Boolean = false, onClick: () -> Unit) {
    val c = Ln.colors
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 6.dp).height(38.dp).clip(RoundedCornerShape(5.dp)).clickable(onClick = onClick).padding(horizontal = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        LnIcon(icon, 18.dp, if (faint) c.text3 else c.text2)
        Spacer(Modifier.width(10.dp))
        Txt(label, Modifier.weight(1f), color = if (faint) c.text3 else c.text2, maxLines = 1)
        if (badge > 0) Box(Modifier.clip(RoundedCornerShape(8.dp)).background(c.accent).padding(horizontal = 6.dp, vertical = 1.dp)) {
            Txt(if (badge > 99) "99+" else badge.toString(), size = 11.sp, color = Color.White)
        }
    }
}

@Composable
private fun SideItemPage(p: PageMeta, depth: Int, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 6.dp).height(36.dp).clip(RoundedCornerShape(5.dp)).clickable(onClick = onClick)
            .padding(start = (12 + depth * 14).dp, end = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        PageIconView(p.icon, p.kind, 18.dp)
        Spacer(Modifier.width(8.dp))
        Txt(p.title.ifEmpty { Ln.s["common.untitled"] }, color = Ln.colors.text2, maxLines = 1)
    }
}

@Composable
private fun SectionToggle(label: String, open: Boolean, onClick: () -> Unit) {
    Row(Modifier.fillMaxWidth().clickable(onClick = onClick).padding(start = 16.dp, end = 12.dp, top = 14.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Txt(label, size = 12.sp, color = Ln.colors.text3, weight = FontWeight.Medium)
        Spacer(Modifier.width(4.dp))
        LnIcon(if (open) "chevron-down" else "chevron-right", 11.dp, Ln.colors.text3)
    }
}

/** 页面的长按菜单（与网页版 TreeNode 的右键菜单一致，另加重命名、移动到、添加到书签）。 */
@Composable
fun PageActions(store: WorkspaceStore, p: PageMeta, canEdit: Boolean, onDismiss: () -> Unit, onOpen: (String) -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val ctx = LocalContext.current
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    var rename by remember { mutableStateOf(false) }
    var move by remember { mutableStateOf(false) }
    var sheet by remember { mutableStateOf(true) }
    fun act(block: suspend () -> Unit) = scope.launch {
        try {
            block()
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }
    val fav = store.isFavorite(p.id)
    val items = buildList {
        add(MenuItem(if (fav) s["page.unfavorite"] else s["page.favorite"], if (fav) "star-filled" else "star") { act { store.setFavorite(p.id, !fav) } })
        add(MenuItem(s["page.copyLink"], "link") { copyText(ctx, pageLink(store, p.id)); Toasts.ok(s["common.copied"]) })
        if (canEdit) {
            add(MenuItem(s["nav.addSubpage"], "plus") { act { onOpen(store.createPage(spaceId = p.spaceId, parentId = p.id).id) } })
            add(MenuItem(s["common.rename"], "edit") { rename = true })
            add(MenuItem(s["page.moveTo"], "move") { move = true })
            add(MenuItem(s["page.duplicate"], "duplicate") { act { onOpen(store.duplicatePage(p.id).id) } })
            add(MenuItem(separator = true))
            add(MenuItem(s["page.moveToTrash"], "trash", danger = true) {
                confirm = ConfirmRequest(s["page.moveToTrash"], p.title.ifEmpty { s["common.untitled"] }, s["page.moveToTrash"], danger = true) {
                    act { store.trashPage(p.id) }
                }
            })
        }
    }
    if (sheet) ActionSheet(items, onDismiss = {
        sheet = false
        if (confirm == null && !rename && !move) onDismiss()
    }, title = p.title.ifEmpty { s["common.untitled"] })
    if (rename) PromptDialog(s["common.rename"], p.title, onDismiss = { rename = false; onDismiss() }) { t ->
        act {
            val r = store.api.patch("/api/pages/${p.id}", mapOf("title" to t))
            store.upsert(p.copy(title = t))
            @Suppress("UNUSED_VARIABLE") val unused = r
        }
    }
    if (move) PagePicker(store, s["page.moveTo"], exclude = p.id, onDismiss = { move = false; onDismiss() }) { target ->
        act {
            if (target == null) store.movePage(p.id, spaceId = store.currentSpaceId, parentId = "")
            else store.movePage(p.id, spaceId = target.spaceId, parentId = target.id)
        }
    }
    confirm?.let { ConfirmDialog(it) { confirm = null; onDismiss() } }
}

/** 工作区切换器（§5.1：移动端只有服务器工作区）。 */
@Composable
fun WorkspaceSheet(onDismiss: () -> Unit, onAdd: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val items = AppState.workspaces.map { w ->
        MenuItem(w.name.ifEmpty { w.url }, "server", checked = w.id == AppState.activeWs, hint = w.url) {
            scope.launch {
                try {
                    AppState.activate(w.id)
                } catch (e: RpcException) {
                    Toasts.error(errorText(e, s))
                }
            }
        }
    } + MenuItem(separator = true) + MenuItem(s["android.server.add_title"], "plus") { onAdd() }
    ActionSheet(items, onDismiss, title = s["android.ws.title"])
}

/** 选择一个页面（移动到、插入页面链接等）；null 表示空间根。 */
@Composable
fun PagePicker(store: WorkspaceStore, title: String, exclude: String? = null, allowRoot: Boolean = true, onDismiss: () -> Unit, onPick: (PageMeta?) -> Unit) {
    var q by remember { mutableStateOf("") }
    val s = Ln.s
    cn.lemonit.note.ui.components.Sheet(onDismiss, title, fullHeight = true, scroll = false) {
        cn.lemonit.note.ui.components.Field(q, { q = it }, Modifier.padding(horizontal = 16.dp), placeholder = s["common.search"], leadingIcon = "search")
        Spacer(Modifier.height(8.dp))
        val list = store.pages.values.filter {
            it.trashedAt == 0L && it.databaseId == null && !it.isFile && it.id != exclude &&
                (exclude == null || !isDescendant(store, it.id, exclude)) &&
                (q.isBlank() || it.title.contains(q.trim(), ignoreCase = true))
        }.sortedByDescending { it.updatedAt }.take(200)
        LazyColumn(Modifier.fillMaxSize()) {
            if (allowRoot && q.isBlank()) item {
                cn.lemonit.note.ui.components.ListRow(store.currentSpace?.space?.name ?: s["nav.pages"], icon = "home") { onDismiss(); onPick(null) }
            }
            items(list, key = { it.id }) { p ->
                val path = store.breadcrumbs(p.id).joinToString(" / ") { it.title.ifEmpty { s["common.untitled"] } }
                cn.lemonit.note.ui.components.ListRow(
                    p.title.ifEmpty { s["common.untitled"] }, subtitle = path.ifEmpty { null },
                    leading = { PageIconView(p.icon, p.kind, 20.dp) },
                ) { onDismiss(); onPick(p) }
            }
        }
    }
}

private fun isDescendant(store: WorkspaceStore, id: String, ancestor: String): Boolean {
    var p = store.pages[id]
    val seen = HashSet<String>()
    while (p != null && seen.add(p.id)) {
        if (p.parentId == ancestor) return true
        p = p.parentId?.let { store.pages[it] }
    }
    return false
}

/** 打开某天的日记（§13.6 POST /api/daily），返回页面 id。 */
suspend fun openDaily(store: WorkspaceStore, date: String?, direction: String? = null): String {
    val r = store.api.post(
        "/api/daily",
        mapOf("space" to store.currentSpaceId, "date" to date, "direction" to direction, "tz" to java.util.TimeZone.getDefault().id),
    )
    val meta = (r["meta"] ?: r["page"] ?: r).asObj()
    val m = PageMeta.from(meta)
    if (m.id.isNotEmpty()) store.upsert(m)
    return m.id
}
