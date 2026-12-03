package cn.lemonit.note.ui.page

import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.zIndex
import androidx.core.content.FileProvider
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.BlockDoc
import cn.lemonit.note.data.PageMeta
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.data.roleAtLeast
import cn.lemonit.note.editor.BlockSync
import cn.lemonit.note.editor.ClipboardBridge
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.editor.FracIdx
import cn.lemonit.note.editor.PageEditor
import cn.lemonit.note.editor.Sel
import cn.lemonit.note.render.Renderer
import cn.lemonit.note.ui.LocalLayout
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.PageMemo
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.agent.ChatRefs
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Avatar
import cn.lemonit.note.ui.components.Banner
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.database.DatabaseView
import cn.lemonit.note.ui.database.RowProps
import cn.lemonit.note.ui.editor.BlockView
import cn.lemonit.note.ui.editor.EditorUi
import cn.lemonit.note.ui.editor.LocalEditorUi
import cn.lemonit.note.ui.editor.Syntax
import cn.lemonit.note.ui.editor.gripGestures
import cn.lemonit.note.ui.editor.spanTheme
import cn.lemonit.note.ui.media.Images
import cn.lemonit.note.ui.media.LocalImageOwner
import cn.lemonit.note.ui.media.NetImage
import cn.lemonit.note.ui.panels.PagePanels
import cn.lemonit.note.ui.panels.PageProps
import cn.lemonit.note.ui.screens.PageIconView
import cn.lemonit.note.ui.screens.PagePicker
import cn.lemonit.note.ui.screens.copyText
import cn.lemonit.note.ui.screens.pageLink
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

private val GRADIENTS = listOf(
    listOf(0xFFF6D365, 0xFFFDA085), listOf(0xFFA1C4FD, 0xFFC2E9FB), listOf(0xFFD4FC79, 0xFF96E6A1), listOf(0xFFE0C3FC, 0xFF8EC5FC),
    listOf(0xFFFBC2EB, 0xFFA6C1EE), listOf(0xFF434343, 0xFF000000), listOf(0xFF89F7FE, 0xFF66A6FF), listOf(0xFFFDFBFB, 0xFFEBEDEE),
)

/** 页面（§19.3 全屏编辑；平板带右侧面板）：封面、图标、标题、属性、正文编辑器或数据库、评论、分享、历史。 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun PageScreen(store: WorkspaceStore, id: String, block: String?) {
    val s = Ln.s
    val c = Ln.colors
    val nav = LocalNav.current
    val layout = LocalLayout.current
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    var data by remember { mutableStateOf<JObj?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var notCached by remember { mutableStateOf(false) }
    var editor by remember { mutableStateOf<PageEditor?>(null) }
    var title by remember { mutableStateOf("") }
    var sheet by remember { mutableStateOf<String?>(null) }
    var sheetSel by remember { mutableStateOf<Sel?>(null) }
    var blockMenu by remember { mutableStateOf<String?>(null) }
    var atomEdit by remember { mutableStateOf<Triple<JObj, String, List<Int>>?>(null) }
    var panel by remember { mutableStateOf<String?>(null) }
    var commentDraft by remember { mutableStateOf<JObj?>(null) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    var moveBlock by remember { mutableStateOf<String?>(null) }
    var commentCount by remember { mutableStateOf(0) }
    var conflictAt by remember { mutableStateOf(0L) }
    val list = rememberLazyListState(initialFirstVisibleItemIndex = nav.memos[id]?.index ?: 0, initialFirstVisibleItemScrollOffset = nav.memos[id]?.offset ?: 0)
    val page = data?.obj("page") ?: emptyMap()
    val flags = data?.obj("flags") ?: emptyMap()
    val role = data?.str("role") ?: ""
    val trashed = page.long("trashed_at") > 0
    val canEdit = roleAtLeast(role, "editor") && !flags.bool("locked") && !trashed
    val isDb = page.str("kind") == "database"

    suspend fun load() {
        try {
            val r = store.api.get("/api/pages/$id")
            data = r
            title = r.obj("page").str("title")
            error = null
            notCached = false
            store.upsert(PageMeta.from(r.obj("page")))
            store.revealPath(id)
            val sid = r.obj("page").str("space_id")
            if (store.currentSpaceId != sid && store.spaces.any { it.space.id == sid }) store.setSpace(sid)
            editor?.dispose()
            val ed = PageEditor(store, id, r.arr("blocks").map { BlockDoc.from(it.asObj()) }, roleAtLeast(r.str("role"), "editor") && !r.obj("flags").bool("locked") && r.obj("page").long("trashed_at") == 0L)
            ed.onError = { e -> if (e !is RpcException || e.code != RpcException.NOT_IMPLEMENTED) Toasts.error(errorText(e, s)) }
            ed.onConflict = { if (System.currentTimeMillis() - conflictAt > 10_000) { conflictAt = System.currentTimeMillis(); Toasts.info(s["android.page.conflict"]) } }
            ed.onPartialUndo = { Toasts.info(s["android.editor.undo_partial"]) }
            // 进页面先报一次在线（心跳每 10 秒），有新协作者出现时立即回发
            ed.sendPresence(now = true)
            store.onNewPeer = { p -> if (p == id) ed.sendPresence(now = true) }
            editor = ed
            runCatching { store.api.post("/api/pages/$id/visit") }
            if (block != null) {
                delay(200)
                ed.indexOf(block).takeIf { it >= 0 }?.let { list.scrollToItem(it + 1) }
            }
        } catch (e: RpcException) {
            notCached = e.code == RpcException.NOT_CACHED
            error = if (e.status == 404) s["page.notFound"] else errorText(e, s)
        }
    }

    LaunchedEffect(id) {
        AppState.count("page_view", 1)
        store.openPage(id)
        load()
    }
    DisposableEffect(id) {
        onDispose {
            AppState.count("page_view", -1)
            nav.memos[id] = PageMemo(list.firstVisibleItemIndex, list.firstVisibleItemScrollOffset)
            editor?.leavePresence()
            store.closePage(id)
            store.onNewPeer = null
            editor?.dispose()
            // §14.8：离开页面立即释放该页面的位图与绘制缓存
            Images.release(id)
            Renderer.clear()
        }
    }
    LaunchedEffect(id, editor) {
        store.realtime.collect { m ->
            when (m.type) {
                "blocks" -> if (m.data.str("page_id") == id) editor?.applyRemote(m.data.arr("ops").map { it.asObj() })
                "page" -> {
                    val meta = m.data.obj("meta")
                    if (meta.str("id") == id && data != null) {
                        val p = LinkedHashMap(data!!.obj("page"))
                        p["title"] = meta.str("title")
                        p["icon"] = meta.str("icon")
                        p["updated_at"] = meta.long("updated_at")
                        if (meta.long("trashed_at") > 0) p["trashed_at"] = meta.long("trashed_at")
                        data = data!! + ("page" to p)
                        if (editor?.sel == null) title = meta.str("title")
                    }
                }
                "comments" -> if (m.data.str("page_id") == id) commentCount++
            }
        }
    }
    // 标题：停顿 500 ms 保存
    LaunchedEffect(title) {
        val cur = data?.obj("page")?.str("title") ?: return@LaunchedEffect
        if (title == cur) return@LaunchedEffect
        delay(500)
        try {
            store.api.patch("/api/pages/$id", mapOf("title" to title))
            data = data!! + ("page" to (data!!.obj("page") + ("title" to title)))
            store.pages[id]?.let { store.upsert(it.copy(title = title)) }
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }
    ClipboardBridge.writer = { md, text, _ -> copyText(ctx, text.ifEmpty { md }) }

    fun patch(body: Map<String, Any?>) = scope.launch {
        try {
            val r = store.api.patch("/api/pages/$id", body)
            data = data!! + ("page" to r.obj("page").ifEmpty { data!!.obj("page") }) + ("flags" to r.obj("flags").ifEmpty { data!!.obj("flags") })
            store.pages[id]?.let { store.upsert(it.copy(title = r.obj("page").str("title", it.title), icon = r.obj("page").str("icon", it.icon))) }
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }

    // ---------- 附件：相册、相机、文件（§19：上传） ----------
    var uploadTarget by remember { mutableStateOf<Sel?>(null) }
    var cameraUri by remember { mutableStateOf<Uri?>(null) }
    fun upload(uri: Uri) {
        val ed = editor ?: return
        val target = uploadTarget
        scope.launch {
            try {
                Toasts.info(s["editor.uploading"])
                val (path, name, mime) = withContext(Dispatchers.IO) { copyToCache(ctx, uri) }
                val f = store.api.upload(path, id, name)
                val src = "lemon://file/" + f.str("id")
                val m = f.str("mime", mime)
                val attrs = mapOf("src" to src, "name" to f.str("name", name), "size" to f.long("size"), "mime" to m)
                if (target != null && target.kind == "node") ed.command("set_attrs", mapOf("attrs" to attrs), target)
                else {
                    val type = when {
                        m.startsWith("image/") -> "image"
                        m.startsWith("video/") -> "video"
                        m.startsWith("audio/") -> "audio"
                        else -> "fileBlock"
                    }
                    ed.insertBlock(mapOf("type" to type, "attrs" to attrs))
                }
                File(path).delete()
            } catch (e: Exception) {
                Toasts.error(if (e is RpcException) errorText(e, s) else s["editor.uploadFailed"])
            } finally {
                uploadTarget = null
            }
        }
    }
    val pickImage = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { it?.let(::upload) }
    val pickAny = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { it?.let(::upload) }
    val takePhoto = rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { ok -> if (ok) cameraUri?.let(::upload) }
    fun camera() {
        val dir = File(ctx.cacheDir, "capture").apply { mkdirs() }
        val f = File(dir, "IMG_" + System.currentTimeMillis() + ".jpg")
        val uri = FileProvider.getUriForFile(ctx, ctx.packageName + ".files", f)
        cameraUri = uri
        takePhoto.launch(uri)
    }

    // ---------- 编辑命令的副作用（§11 side_effects） ----------
    LaunchedEffect(editor) {
        val ed = editor ?: return@LaunchedEffect
        ed.onSideEffect = { se ->
            scope.launch {
                try {
                    when (se.str("kind")) {
                        "create_page" -> {
                            val m = store.createPage(spaceId = page.str("space_id"), parentId = id, title = se.str("title"))
                            when (se.str("then")) {
                                "pick" -> ed.pick("page", m.id, m.title)
                                else -> ed.insertBlock(mapOf("type" to "childPage", "attrs" to mapOf("pageId" to m.id)))
                            }
                            if (se.str("then") != "pick") {
                                ed.flush()
                                nav.push(Route.Page(m.id))
                            }
                        }
                        "create_database" -> {
                            val r = store.createDatabase(page.str("space_id"), id, inline = true)
                            val view = r.arr("views").firstOrNull()?.asObj()?.str("id") ?: ""
                            ed.insertBlock(mapOf("type" to "childDatabase", "attrs" to mapOf("pageId" to r.obj("page").str("id"), "viewId" to view)))
                        }
                        "open_picker" -> sheet = "picker:" + se.str("picker")
                        "choose_file" -> {
                            uploadTarget = Sel.node(se.str("block"), se.arr("path").map { (it as Number).toInt() })
                            val accept = se.str("accept").ifEmpty { "*/*" }
                            if (accept.startsWith("image")) sheet = "image" else pickAny.launch(accept)
                        }
                        "edit_node" -> {
                            val b = ed.block(se.str("block")) ?: return@launch
                            val p = se.arr("path").map { (it as Number).toInt() }
                            atomEdit = Triple(Doc.nodeAt(b, p) ?: return@launch, se.str("block"), p)
                        }
                        "move_to_page" -> moveBlocksTo(store, se.str("page_id"), se.arr("blocks").map { it.asObj() })
                        "duplicate_page" -> {
                            val m = store.duplicatePage(se.str("page_id"))
                            if (se.str("block").isNotEmpty()) ed.command("set_attrs", mapOf("attrs" to mapOf("pageId" to m.id)), Sel.node(se.str("block"), se.arr("path").map { (it as Number).toInt() }))
                        }
                        "open_page" -> nav.push(Route.Page(se.str("page_id")))
                    }
                } catch (e: RpcException) {
                    Toasts.error(errorText(e, s))
                }
            }
        }
    }

    val ed = editor
    val density = LocalDensity.current.density
    val theme = remember(c, density) { spanTheme(c, density) }
    Syntax.colors = c.syntax.mapValues { it.value.toArgb() }
    val ui = ed?.let {
        EditorUi(
            it, theme, c, Ln.type.content.value + (if (flags.bool("small_text")) -2f else 0f),
            when (flags.str("font")) { "serif" -> 1; "mono" -> 2; else -> 0 },
            !layout.tablet,
            onBlockMenu = { b -> blockMenu = b },
            onOpenPage = { p -> nav.push(Route.Page(p)) },
            onAtom = { n, b, l -> if (it.editable) atomEdit = Triple(n, b, l) },
        )
    }
    val imeVisible = WindowInsets.ime.getBottom(LocalDensity.current) > 0

    Row(Modifier.fillMaxSize()) {
        Column(Modifier.weight(1f).fillMaxHeight().imePadding()) {
            // 顶栏：返回、标题、同步状态、协作者、评论、更多
            Row(Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                if (nav.stack.size > 1) IconBtn("chevron-left", { nav.pop() })
                Row(Modifier.weight(1f).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (page.isNotEmpty()) PageIconView(page.str("icon"), page.str("kind", "page"), 18.dp)
                    Spacer(Modifier.width(6.dp))
                    Txt(title.ifEmpty { s["common.untitled"] }, size = 15.sp, weight = FontWeight.Medium, maxLines = 1)
                    if (flags.bool("locked")) LnIcon("lock", 14.dp, c.text3, Modifier.padding(start = 4.dp))
                }
                ed?.let { e ->
                    when (e.saveState) {
                        BlockSync.State.Saving -> Spinner(14.dp)
                        BlockSync.State.Offline -> LnIcon("cloud", 16.dp, c.text3)
                        BlockSync.State.Error -> LnIcon("error", 16.dp, c.danger)
                        else -> {}
                    }
                }
                Collaborators(store, id) { key ->
                    val p = store.presence[id]?.get(key) ?: return@Collaborators
                    editor?.indexOf(p.block)?.takeIf { it >= 0 }?.let { idx -> scope.launch { list.animateScrollToItem(idx + 1) } }
                }
                if (page.isNotEmpty()) {
                    IconBtn("comment", { if (layout.tablet) panel = if (panel == "comments") null else "comments" else sheet = "comments" }, badge = commentCount.takeIf { false } ?: 0)
                    IconBtn("more", { sheet = "more" })
                }
            }
            if (trashed) Banner(s["page.trashed"], c.danger) {
                Btn(s["page.restore"], {
                    scope.launch {
                        try {
                            store.api.post("/api/pages/$id/restore")
                            store.loadTree(page.str("space_id"), true)
                            load()
                        } catch (e: RpcException) {
                            Toasts.error(errorText(e, s))
                        }
                    }
                }, small = true)
                Spacer(Modifier.width(6.dp))
                Btn(s["page.deleteForever"], {
                    confirm = ConfirmRequest(s["page.deleteForever"], s["trash.confirmDelete"], s["page.deleteForever"], true) {
                        scope.launch { runCatching { store.api.del("/api/trash/$id") }; nav.pop() }
                    }
                }, small = true, kind = BtnKind.Danger)
            }
            if (ed?.engineMissing == true) Banner(s["android.editor.engine_missing"], c.warning)
            Box(Modifier.weight(1f).fillMaxWidth()) {
                when {
                    error != null -> Empty(if (notCached) s["android.page.not_cached"] else error!!, if (notCached) "cloud" else "warning")
                    data == null || (ed == null && !isDb) -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { Spinner() }
                    else -> androidx.compose.runtime.CompositionLocalProvider(LocalEditorUi provides ui, LocalImageOwner provides id) {
                        PageBody(store, id, data!!, ed, title, { title = it }, canEdit, isDb, list, layout.tablet, ::patch) { b -> blockMenu = b }
                    }
                }
            }
            if (ed != null && ed.editable && imeVisible && ed.sel != null) {
                TriggerPanel(ed)
                KeyboardToolbar(
                    ed,
                    onTurnInto = { sheetSel = ed.sel; sheet = "turn" },
                    onColor = { sheetSel = ed.sel; sheet = "color" },
                    onLink = { sheet = "link" },
                    onImage = { uploadTarget = null; sheet = "image" },
                    onComment = {
                        val sel = ed.sel ?: return@KeyboardToolbar
                        val rt = ed.leafRich(sel.block, sel.leaf)
                        commentDraft = mapOf("block" to sel.block, "leaf" to sel.leaf, "from" to sel.from, "to" to sel.to, "quote" to rt.text.substring(sel.from.coerceAtMost(rt.length), sel.to.coerceAtMost(rt.length)))
                        if (layout.tablet) panel = "comments" else sheet = "comments"
                    },
                    onBlockMenu = { blockMenu = ed.sel?.block },
                )
            }
        }
        if (layout.tablet && panel != null && page.isNotEmpty()) {
            Box(Modifier.width(1.dp).fillMaxHeight().background(c.border))
            Box(Modifier.width(320.dp).fillMaxHeight()) {
                PagePanels(store, id, ed, panel!!, { panel = it }, { panel = null }, commentDraft, { commentDraft = null })
            }
        }
    }

    // 命令面板里的页面命令
    LaunchedEffect(nav.pageCommand) {
        val cmd = nav.pageCommand ?: return@LaunchedEffect
        nav.pageCommand = null
        fun open(what: String) { if (layout.tablet && what in setOf("outline", "backlinks", "graph")) panel = what else sheet = what }
        when (cmd) {
            "page.insert_template" -> sheet = "template"
            "page.history" -> sheet = "history"
            "page.share" -> sheet = "share"
            "page.export" -> sheet = "export"
            "page.copy_link" -> { copyText(ctx, pageLink(store, id)); Toasts.ok(s["common.copied"]) }
            "page.backlinks" -> open("backlinks")
            "page.outline" -> open("outline")
            "page.local_graph" -> open("graph")
            "page.bookmark" -> runCatching { store.setFavorite(id, !store.isFavorite(id)) }
            "page.full_width" -> patch(mapOf("flags" to (flags + ("full_width" to !flags.bool("full_width")))))
            "page.lock" -> patch(mapOf("flags" to (flags + ("locked" to !flags.bool("locked")))))
            "page.move" -> sheet = "move"
            "page.trash" -> sheet = "trash"
        }
    }

    // ---------- 面板与菜单 ----------
    when (val sh = sheet) {
        "more" -> PageMoreSheet(store, id, page, flags, role, canEdit, onDismiss = { sheet = null }, onFlag = { k, v -> patch(mapOf("flags" to (flags + (k to v)))) }, onOpen = { what ->
            if (layout.tablet && what in setOf("outline", "backlinks", "outgoing", "tags", "graph", "info", "comments")) panel = what else sheet = what
        })
        "comments", "outline", "backlinks", "outgoing", "tags", "graph", "info" -> cn.lemonit.note.ui.components.Sheet({ sheet = null }, fullHeight = true, scroll = false) {
            PagePanels(store, id, ed, sh, { sheet = it }, { sheet = null }, commentDraft, { commentDraft = null })
        }
        "share" -> ShareSheet(store, id, title) { sheet = null }
        "template" -> cn.lemonit.note.ui.screens.TemplatePicker(store, nav, id, { sheet = null }) { scope.launch { load() } }
        "command" -> { sheet = null; nav.palette = "command" }
        "history" -> HistorySheet(store, id, canEdit, { sheet = null }) { scope.launch { load() } }
        "export" -> ExportSheet(store, id, data?.arr("children")?.isNotEmpty() == true) { sheet = null }
        "turn" -> ed?.let { TurnIntoSheet(it, sheetSel) { sheet = null } }
        "color" -> ed?.let { ColorSheet(it, sheetSel) { sheet = null } }
        "link" -> ed?.let { LinkDialog(it) { sheet = null } }
        "image" -> ActionSheet(
            listOf(
                MenuItem(s["android.upload.album"], "image") { pickImage.launch("image/*") },
                MenuItem(s["android.upload.camera"], "image") { camera() },
                MenuItem(s["android.upload.file"], "paperclip") { pickAny.launch("*/*") },
            ),
            { sheet = null }, s["editor.image"],
        )
        "move" -> PagePicker(store, s["page.moveTo"], exclude = id, onDismiss = { sheet = null }) { target ->
            scope.launch {
                try {
                    if (target == null) store.movePage(id, spaceId = store.currentSpaceId, parentId = "") else store.movePage(id, spaceId = target.spaceId, parentId = target.id)
                } catch (e: RpcException) {
                    Toasts.error(errorText(e, s))
                }
            }
        }
        "trash" -> confirm = ConfirmRequest(s["page.moveToTrash"], title.ifEmpty { s["common.untitled"] }, s["page.moveToTrash"], true) {
            scope.launch {
                try {
                    store.trashPage(id)
                    nav.pop()
                } catch (e: RpcException) {
                    Toasts.error(errorText(e, s))
                }
            }
        }.also { sheet = null }
        else -> if (sh != null && sh.startsWith("picker:") && ed != null) {
            val kind = sh.removePrefix("picker:")
            if (kind == "mention") ActionSheet(store.users.values.map { u -> MenuItem(u.name, "user") { scope.launch { ed.pick("user", u.id, u.name) } } }, { sheet = null })
            else PagePicker(store, s["editor.linkToPage"], allowRoot = false, onDismiss = { sheet = null }) { p ->
                if (p != null) scope.launch { ed.pick(if (kind == "link_to_page") "link_to_page" else "page", p.id, p.title) }
            }
        }
    }
    blockMenu?.let { b ->
        ed?.let { e ->
            BlockMenuSheet(
                e, b, onDismiss = { blockMenu = null },
                onTurnInto = { sel -> sheetSel = sel; sheet = "turn" },
                onColor = { sel -> sheetSel = sel; sheet = "color" },
                onMoveToPage = { moveBlock = it },
                onCopyLink = { copyText(ctx, pageLink(store, id) + "#" + it); Toasts.ok(s["common.copied"]) },
                onAddToChat = { bid ->
                    ChatRefs.add(mapOf("kind" to "selection", "id" to bid, "pageId" to id, "blockIds" to listOf(bid), "text" to Doc.plainText(e.block(bid) ?: emptyMap()).take(2000), "title" to title))
                    Toasts.ok(s["android.agent.added"])
                },
                onComment = { bid ->
                    commentDraft = mapOf("block" to bid, "leaf" to 0, "from" to 0, "to" to 0, "quote" to Doc.plainText(e.block(bid) ?: emptyMap()).take(200))
                    if (layout.tablet) panel = "comments" else sheet = "comments"
                },
            )
        }
    }
    moveBlock?.let { b ->
        PagePicker(store, s["page.moveTo"], exclude = id, allowRoot = false, onDismiss = { moveBlock = null }) { p ->
            if (p != null && ed != null) scope.launch {
                val json = ed.block(b) ?: return@launch
                try {
                    moveBlocksTo(store, p.id, listOf(json))
                    ed.command("delete_blocks", emptyMap(), Sel.blocks(listOf(b)))
                } catch (e: RpcException) {
                    Toasts.error(errorText(e, s))
                }
            }
        }
    }
    atomEdit?.let { (n, b, l) -> ed?.let { e -> AtomEditSheet(e, n, b, l, onUpload = { sel, _ -> uploadTarget = sel; sheet = "image" }) { atomEdit = null } } }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

/** 把块追加到另一个页面末尾（§11 move_to_page）。 */
suspend fun moveBlocksTo(store: WorkspaceStore, pageId: String, blocks: List<JObj>) {
    val r = store.api.get("/api/pages/$pageId")
    var last = r.arr("blocks").map { it.asObj().str("position") }.maxOrNull()
    val ops = blocks.map { b ->
        val pos = FracIdx.between(last, null)
        last = pos
        mapOf("op" to "put", "id" to Doc.id(b), "type" to b.str("type"), "data" to b, "position" to pos, "base_version" to 0, "base_seq" to 0)
    }
    store.api.post("/api/pages/$pageId/ops", mapOf("ops" to ops))
}

/** 把选中的文件复制到缓存目录（核心按本机路径上传，§4.2 api.upload）。 */
fun copyToCache(ctx: android.content.Context, uri: Uri): Triple<String, String, String> {
    val cr = ctx.contentResolver
    var name = "file"
    cr.query(uri, arrayOf(android.provider.OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cur ->
        if (cur.moveToFirst()) cur.getString(0)?.let { name = it }
    }
    if (name == "file") name = uri.lastPathSegment?.substringAfterLast('/') ?: "file"
    val mime = cr.getType(uri) ?: "application/octet-stream"
    val dir = File(ctx.cacheDir, "core/upload").apply { mkdirs() }
    val f = File(dir, System.currentTimeMillis().toString() + "_" + name.replace('/', '_'))
    cr.openInputStream(uri)?.use { input -> f.outputStream().use { input.copyTo(it) } } ?: throw IllegalStateException("无法读取文件")
    return Triple(f.absolutePath, name, mime)
}

/** 页面顶栏的协作者头像（§8.3，点击跳到对方光标）。 */
@Composable
private fun Collaborators(store: WorkspaceStore, pageId: String, onClick: (String) -> Unit) {
    val list = store.presence[pageId]?.values?.filter { it.userId != store.me?.id }?.take(4) ?: return
    Row(Modifier.padding(horizontal = 4.dp)) {
        for (p in list) Box(Modifier.padding(start = 2.dp).clickable { onClick(p.key) }) {
            Avatar(p.name.ifEmpty { store.userName(p.userId) }, 24.dp, cn.lemonit.note.core.Colors.parse(p.color)?.let { Color(it) })
        }
    }
}

/** 正文：封面、图标、标题、属性，下面是块列表（虚拟化 LazyColumn）或数据库。 */
@Composable
private fun PageBody(
    store: WorkspaceStore, id: String, data: JObj, ed: PageEditor?, title: String, onTitle: (String) -> Unit,
    canEdit: Boolean, isDb: Boolean, list: androidx.compose.foundation.lazy.LazyListState, tablet: Boolean,
    patch: (Map<String, Any?>) -> kotlinx.coroutines.Job, onBlockMenu: (String) -> Unit,
) {
    val c = Ln.colors
    val s = Ln.s
    val page = data.obj("page")
    val flags = data.obj("flags")
    val scope = rememberCoroutineScope()
    var dragId by remember { mutableStateOf<String?>(null) }
    var dragDy by remember { mutableFloatStateOf(0f) }
    var iconSheet by remember { mutableStateOf(false) }
    var coverSheet by remember { mutableStateOf(false) }
    val wide = flags.bool("full_width") || isDb || !tablet
    val focusReq = ed?.focusReq
    // 聚焦请求的块不在屏幕上时先滚过去（虚拟化列表里它的视图可能还没创建）
    LaunchedEffect(focusReq) {
        val r = focusReq ?: return@LaunchedEffect
        val idx = ed.indexOf(r.sel.block)
        if (idx < 0) return@LaunchedEffect
        val visible = list.layoutInfo.visibleItemsInfo.any { it.index == idx + 1 }
        if (!visible) list.scrollToItem(idx + 1)
    }
    LazyColumn(
        state = list,
        modifier = Modifier.fillMaxSize(),
    ) {
        item(key = "head") {
            Column(Modifier.fillMaxWidth()) {
                val cover = page.str("cover")
                if (cover.isNotEmpty()) Box(Modifier.fillMaxWidth().height(if (tablet) 220.dp else 150.dp).clickable(enabled = canEdit) { coverSheet = true }) {
                    if (cover.startsWith("gradient:")) {
                        val g = GRADIENTS[((cover.removePrefix("gradient:").toIntOrNull() ?: 1) - 1).mod(GRADIENTS.size)]
                        Box(Modifier.fillMaxSize().background(Brush.linearGradient(g.map { Color(it) })))
                    } else NetImage(cover, Modifier.fillMaxSize(), maxWidth = 900.dp, contentScale = ContentScale.Crop)
                }
                Column(Modifier.fillMaxWidth().padding(horizontal = if (wide) 18.dp else 96.dp).let { if (!wide) it.widthIn(max = 900.dp) else it }) {
                    Spacer(Modifier.height(if (cover.isNotEmpty()) 8.dp else 24.dp))
                    if (page.str("icon").isNotEmpty()) Box(Modifier.clip(RoundedCornerShape(8.dp)).clickable(enabled = canEdit) { iconSheet = true }.padding(4.dp)) {
                        PageIconView(page.str("icon"), page.str("kind"), 60.dp)
                    }
                    if (canEdit) Row {
                        if (page.str("icon").isEmpty()) HeadAction("sparkle", s["page.addIcon"]) { iconSheet = true }
                        if (cover.isEmpty()) HeadAction("image", s["page.addCover"]) { patch(mapOf("cover" to "gradient:1")) }
                    }
                    BasicTextField(
                        value = title, onValueChange = { if (canEdit) onTitle(it.replace("\n", "")) }, readOnly = !canEdit,
                        textStyle = TextStyle(fontSize = Ln.type.title, fontWeight = FontWeight.Bold, color = c.text, lineHeight = (Ln.type.title.value * 1.2f).sp),
                        cursorBrush = SolidColor(c.accent),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
                        keyboardActions = KeyboardActions(onNext = {
                            ed?.let { e ->
                                val first = e.blocks.firstOrNull()
                                if (first == null) e.ensureFirstBlock() else e.requestFocus(Sel.text(Doc.id(first), 0, 0))
                            }
                        }),
                        modifier = Modifier.fillMaxWidth().padding(vertical = 6.dp),
                        decorationBox = { inner ->
                            if (title.isEmpty()) Txt(s["page.untitled"], size = Ln.type.title, weight = FontWeight.Bold, color = c.text3)
                            inner()
                        },
                    )
                    val dbId = page.str("database_id")
                    if (dbId.isNotEmpty()) RowProps(store, dbId, id, canEdit)
                    else if (!isDb) PageProps(store, id, data.obj("props"), canEdit) { newProps -> patch(mapOf("props" to newProps)) }
                    Spacer(Modifier.height(8.dp))
                }
            }
        }
        if (isDb) {
            item(key = "db") { Box(Modifier.padding(horizontal = 12.dp)) { DatabaseView(store, id, null, canEdit, full = true) } }
        } else if (ed != null) {
            itemsIndexed(ed.blocks, key = { _, b -> Doc.id(b) }) { index, b ->
                val bid = Doc.id(b)
                val dragging = dragId == bid
                Box(
                    Modifier.fillMaxWidth()
                        .zIndex(if (dragging) 1f else 0f)
                        .graphicsLayer { translationY = if (dragging) dragDy else 0f }
                        .let { if (dragging) it.shadow(8.dp).background(c.bg) else it }
                        .padding(horizontal = if (wide) 0.dp else 72.dp),
                ) {
                    BlockView(
                        b, ed.rev[bid] ?: 0,
                        selected = bid in ed.blockSelection,
                        showGrip = canEdit && (ed.sel?.block == bid || bid in ed.blockSelection || dragging),
                        dragModifier = if (!canEdit) Modifier else Modifier.gripGestures(
                            onTap = { onBlockMenu(bid) },
                            onDragStart = { dragId = bid; dragDy = 0f },
                            onDrag = { dy -> dragDy += dy },
                            onDragEnd = {
                                val from = ed.indexOf(bid)
                                val info = list.layoutInfo.visibleItemsInfo
                                val me = info.firstOrNull { it.key == bid }
                                if (me != null && from >= 0) {
                                    val center = me.offset + me.size / 2 + dragDy
                                    val target = info.filter { it.key is String && it.key != "head" && it.key != "foot" }
                                        .minByOrNull { kotlin.math.abs((it.offset + it.size / 2) - center) }
                                    val to = target?.let { ed.indexOf(it.key as String) } ?: from
                                    if (to >= 0 && to != from) ed.moveBlock(from, to)
                                }
                                dragId = null
                                dragDy = 0f
                            },
                        ),
                    )
                }
                @Suppress("UNUSED_EXPRESSION") index
            }
            item(key = "foot") {
                Box(
                    Modifier.fillMaxWidth().height(if (ed.blocks.isEmpty()) 240.dp else 160.dp).clickable(enabled = canEdit) {
                        if (ed.blocks.isEmpty()) ed.ensureFirstBlock() else ed.appendParagraph()
                    },
                ) {
                    if (ed.blocks.isEmpty() && canEdit) Txt(s["page.emptyHint"], Modifier.padding(start = if (wide) 40.dp else 96.dp, top = 8.dp), color = c.text3)
                }
            }
        }
    }
    if (iconSheet) IconPickerSheet(canRemove = page.str("icon").isNotEmpty(), onDismiss = { iconSheet = false }) { patch(mapOf("icon" to it)) }
    if (coverSheet) ActionSheet(
        GRADIENTS.indices.map { i -> MenuItem(s["page.changeCover"] + " " + (i + 1), "palette") { patch(mapOf("cover" to "gradient:${i + 1}")) } } +
            MenuItem(s["page.removeCover"], "trash", danger = true) { patch(mapOf("cover" to "")) },
        { coverSheet = false }, s["page.changeCover"],
    )
}

@Composable
private fun HeadAction(icon: String, label: String, onClick: () -> Unit) {
    val c = Ln.colors
    Row(Modifier.clip(RoundedCornerShape(5.dp)).clickable(onClick = onClick).padding(horizontal = 6.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        LnIcon(icon, 15.dp, c.text3)
        Spacer(Modifier.width(4.dp))
        Txt(label, size = 13.sp, color = c.text3)
    }
}

