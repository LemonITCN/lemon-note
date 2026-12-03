package cn.lemonit.note.ui.heavy

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.graphics.nativeCanvas
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asObjOrNull
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.dbl
import cn.lemonit.note.core.deepMutable
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.data.roleAtLeast
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.render.Scene
import cn.lemonit.note.render.SceneDrawer
import cn.lemonit.note.render.themeName
import cn.lemonit.note.ui.LocalLayout
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.screens.TopBar
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * 全屏编辑的重内容块（白板、思维导图）：读取页面里的这一块，改完经块操作接口写回（带 base_seq，§9.7）。
 */
class BlockHost(private val store: WorkspaceStore, val pageId: String, val blockId: String) {
    var block by mutableStateOf<JObj?>(null)
    var editable by mutableStateOf(false)
    var error by mutableStateOf<String?>(null)
    private var position = ""
    private var version = 0L
    private var seq = 0L

    suspend fun load() {
        try {
            val r = store.api.get("/api/pages/$pageId")
            val b = r.arr("blocks").map { it.asObj() }.firstOrNull { it.str("id") == blockId }
            if (b == null) {
                error = Ln_notFound
                return
            }
            position = b.str("position")
            version = b.long("version")
            seq = b.long("seq", version)
            block = b.obj("data")
            editable = roleAtLeast(r.str("role"), "editor") && !r.obj("flags").bool("locked")
        } catch (e: RpcException) {
            error = e.message
        }
    }

    /** 数据（attrs.data，可能是 JSON 字符串或对象）。 */
    val data: Any? get() = block?.obj("attrs")?.get("data")?.let { if (it is String) Json.parseOrNull(it) else it }

    suspend fun save(newData: Any?) {
        val b = block ?: return
        val nb = Doc.withAttr(b, "data", newData)
        block = nb
        val r = store.api.post(
            "/api/pages/$pageId/ops",
            mapOf("ops" to listOf(mapOf("op" to "put", "id" to blockId, "type" to nb.str("type"), "data" to nb, "position" to position, "base_version" to version, "base_seq" to seq, "base_data" to b))),
        )
        r.arr("results").firstOrNull()?.asObj()?.let { x ->
            version = x.long("version", version)
            seq = x.long("seq", seq)
            x["data"].asObjOrNull()?.takeIf { it.isNotEmpty() }?.let { merged -> block = merged }
        }
    }

    companion object {
        var Ln_notFound = "not found"
    }
}

// ---------- 白板（§12.7） ----------

/** 白板：核心排版与命中测试（render.whiteboard / whiteboard.hit / whiteboard.edit），界面平移缩放、工具栏、临时外框即时跟手。 */
@Composable
fun WhiteboardScreen(store: WorkspaceStore, pageId: String, blockId: String) {
    val s = Ln.s
    val c = Ln.colors
    val nav = LocalNav.current
    val tablet = LocalLayout.current.tablet
    val scope = rememberCoroutineScope()
    val host = remember { BlockHost(store, pageId, blockId) }
    BlockHost.Ln_notFound = s["page.notFound"]
    var scene by remember { mutableStateOf<Scene?>(null) }
    var unavailable by remember { mutableStateOf(false) }
    var vx by remember { mutableStateOf(0f) }
    var vy by remember { mutableStateOf(0f) }
    var zoom by remember { mutableStateOf(1f) }
    var tool by remember { mutableStateOf("hand") }
    var selected by remember { mutableStateOf<List<String>>(emptyList()) }
    var temp by remember { mutableStateOf<Pair<Offset, Offset>?>(null) }
    val pen = remember { mutableStateListOf<Offset>() }
    var textAt by remember { mutableStateOf<Offset?>(null) }
    var styleSheet by remember { mutableStateOf(false) }
    // 工具图标用核心统一的 wb:* 名字（§12.2）
    val tools = listOf(
        "hand" to "wb:hand", "select" to "wb:select", "rectangle" to "wb:rectangle", "diamond" to "wb:diamond", "ellipse" to "wb:ellipse",
        "arrow" to "wb:arrow", "line" to "wb:line", "freedraw" to "wb:pen", "text" to "wb:text", "eraser" to "wb:eraser",
    )
    LaunchedEffect(Unit) { host.load() }
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val density = LocalDensity.current.density
        val w = maxWidth.value
        val h = maxHeight.value
        // 视口变化 → 重新请求 Scene（限频 60 fps，最新的优先）
        LaunchedEffect(host.block, vx, vy, zoom, selected, c.dark, cn.lemonit.note.data.AppState.appearance.accent) {
            val d = host.data ?: return@LaunchedEffect
            delay(16)
            try {
                val r = LemonCore.obj(
                    "render.whiteboard",
                    mapOf(
                        "data" to d, "theme" to if (c.dark) "dark" else "light", "accent" to cn.lemonit.note.data.AppState.appearance.accent,
                        "viewport" to mapOf("x" to vx, "y" to vy, "zoom" to zoom, "w" to w, "h" to h), "selected" to selected,
                    ),
                )
                scene = Scene.parse((r["scene"] ?: r).asObj())
            } catch (e: RpcException) {
                unavailable = e.code == RpcException.NOT_IMPLEMENTED
                if (!unavailable) Toasts.error(errorText(e, s))
            }
        }
        fun toWorld(p: Offset) = Offset(vx + p.x / density / zoom, vy + p.y / density / zoom)
        fun edit(op: String, args: Map<String, Any?>) = scope.launch {
            val d = host.data ?: return@launch
            try {
                val r = LemonCore.obj("whiteboard.edit", mapOf("data" to d, "op" to op, "args" to args))
                host.save(r["data"])
                r.arr("changed").firstOrNull()?.let { if (op == "add") selected = listOf(it.toString()) }
            } catch (e: RpcException) {
                Toasts.error(errorText(e, s))
            }
        }
        val drawer = remember { SceneDrawer { null } }
        Column(Modifier.fillMaxSize()) {
            TopBar(host.block?.obj("attrs")?.str("title")?.ifEmpty { null } ?: s["editor.whiteboard"], { nav.pop() }) {
                if (selected.isNotEmpty() && host.editable) {
                    IconBtn("palette", { styleSheet = true })
                    IconBtn("duplicate", { edit("duplicate", mapOf("ids" to selected)) })
                    IconBtn("trash", { edit("delete", mapOf("ids" to selected)); selected = emptyList() })
                }
            }
            when {
                host.error != null -> Empty(host.error!!, "warning")
                unavailable -> Empty(s["android.render.unavailable"], "whiteboard")
                host.block == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { Spinner() }
                else -> Box(Modifier.weight(1f).fillMaxWidth().background(c.bg)) {
                    Canvas(
                        Modifier.fillMaxSize()
                            .pointerInput(tool) {
                                if (tool == "hand") detectTransformGestures { _, pan, z, _ ->
                                    zoom = (zoom * z).coerceIn(0.1f, 8f)
                                    vx -= pan.x / density / zoom
                                    vy -= pan.y / density / zoom
                                } else if (host.editable) detectDragGestures(
                                    onDragStart = { p ->
                                        if (tool == "freedraw") { pen.clear(); pen.add(p) } else temp = p to p
                                    },
                                    onDrag = { ch, _ ->
                                        if (tool == "freedraw") pen.add(ch.position) else temp = temp?.copy(second = ch.position)
                                        ch.consume()
                                    },
                                    onDragEnd = {
                                        if (tool == "freedraw") {
                                            // Excalidraw 的点相对元素原点（§12.7 add）
                                            val ws = pen.map { toWorld(it) }
                                            if (ws.size > 1) edit("add", mapOf("type" to "freedraw", "x" to ws[0].x, "y" to ws[0].y, "points" to ws.map { listOf(it.x - ws[0].x, it.y - ws[0].y) }))
                                            pen.clear()
                                        } else temp?.let { (a, b) ->
                                            val wa = toWorld(a)
                                            val wb = toWorld(b)
                                            if (tool == "select" && selected.isNotEmpty()) edit("move", mapOf("ids" to selected, "dx" to wb.x - wa.x, "dy" to wb.y - wa.y))
                                            else if (tool == "arrow" || tool == "line") edit(
                                                "add",
                                                mapOf("type" to tool, "x" to wa.x, "y" to wa.y, "points" to listOf(listOf(0f, 0f), listOf(wb.x - wa.x, wb.y - wa.y))),
                                            )
                                            else if (tool != "select" && tool != "eraser" && tool != "text") edit(
                                                "add",
                                                mapOf("type" to tool, "x" to minOf(wa.x, wb.x), "y" to minOf(wa.y, wb.y), "w" to kotlin.math.abs(wb.x - wa.x), "h" to kotlin.math.abs(wb.y - wa.y)),
                                            )
                                        }
                                        temp = null
                                    },
                                )
                            }
                            .pointerInput(tool, host.block) {
                                detectTapGestures { p ->
                                    val wp = toWorld(p)
                                    when (tool) {
                                        "text" -> if (host.editable) textAt = wp
                                        "select", "eraser", "hand" -> scope.launch {
                                            val d = host.data ?: return@launch
                                            val r = runCatching { LemonCore.obj("whiteboard.hit", mapOf("data" to d, "x" to wp.x, "y" to wp.y, "tolerance" to 6 / zoom)) }.getOrNull()
                                            val id = r?.str("id").orEmpty()
                                            if (tool == "eraser" && id.isNotEmpty() && host.editable) edit("delete", mapOf("ids" to listOf(id)))
                                            else selected = if (id.isEmpty()) emptyList() else listOf(id)
                                        }
                                    }
                                }
                            },
                    ) {
                        scene?.let { sc ->
                            drawIntoCanvas { cv ->
                                cv.nativeCanvas.save()
                                cv.nativeCanvas.scale(density, density)
                                drawer.draw(cv.nativeCanvas, sc)
                                cv.nativeCanvas.restore()
                            }
                        }
                        temp?.let { (a, b) ->
                            drawRect(c.accent, Offset(minOf(a.x, b.x), minOf(a.y, b.y)), Size(kotlin.math.abs(b.x - a.x), kotlin.math.abs(b.y - a.y)), style = Stroke(1.5f * density))
                        }
                        if (pen.size > 1) {
                            val path = Path().apply { moveTo(pen[0].x, pen[0].y); for (p in pen.drop(1)) lineTo(p.x, p.y) }
                            drawPath(path, c.text, style = Stroke(2f * density))
                        }
                    }
                }
            }
            if (host.editable && (tablet || true)) Row(
                Modifier.fillMaxWidth().background(c.bgElev).horizontalScroll(rememberScrollState()).padding(horizontal = 6.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                for ((k, icon) in tools) IconBtn(icon, { tool = k }, active = tool == k)
                Spacer(Modifier.width(8.dp))
                IconBtn("minus", { zoom = (zoom / 1.25f).coerceAtLeast(0.1f) })
                Txt("${(zoom * 100).toInt()}%", size = 12.sp, color = c.text2)
                IconBtn("plus", { zoom = (zoom * 1.25f).coerceAtMost(8f) })
                IconBtn("view:fit", { fitView(host.data, w, h, cover = false)?.let { (x, y, z) -> vx = x; vy = y; zoom = z } })
                IconBtn("view:fill", { fitView(host.data, w, h, cover = true)?.let { (x, y, z) -> vx = x; vy = y; zoom = z } })
            }
        }
    }
    textAt?.let { p ->
        PromptDialog(s["editor.text"], onDismiss = { textAt = null }) { t ->
            if (t.isNotBlank()) scope.launch {
                val d = host.data ?: return@launch
                try {
                    val r = LemonCore.obj("whiteboard.edit", mapOf("data" to d, "op" to "add", "args" to mapOf("type" to "text", "x" to p.x, "y" to p.y, "text" to t)))
                    host.save(r["data"])
                } catch (e: RpcException) {
                    Toasts.error(errorText(e, s))
                }
            }
        }
    }
    if (styleSheet) ActionSheet(
        listOf("#1e1e1e", "#e03131", "#2f9e44", "#1971c2", "#f08c00", "#9c36b5").map { col ->
            MenuItem(col, "palette") {
                scope.launch {
                    val d = host.data ?: return@launch
                    runCatching {
                        val r = LemonCore.obj("whiteboard.edit", mapOf("data" to d, "op" to "style", "args" to mapOf("ids" to selected, "strokeColor" to col)))
                        host.save(r["data"])
                    }
                }
            }
        },
        { styleSheet = false }, s["editor.color"],
    )
}

/** 适应窗口 / 放大到窗口（view:fit / view:fill）：按未删除元素的外框算视口。返回 (x, y, zoom)。 */
fun fitView(data: Any?, w: Float, h: Float, cover: Boolean): Triple<Float, Float, Float>? {
    val els = data.asObj().arr("elements").map { it.asObj() }.filter { !it.bool("isDeleted") }
    if (els.isEmpty()) return null
    val x0 = els.minOf { it.dbl("x") }.toFloat()
    val y0 = els.minOf { it.dbl("y") }.toFloat()
    val x1 = els.maxOf { it.dbl("x") + maxOf(0.0, it.dbl("width")) }.toFloat()
    val y1 = els.maxOf { it.dbl("y") + maxOf(0.0, it.dbl("height")) }.toFloat()
    val bw = maxOf(1f, x1 - x0 + 32)
    val bh = maxOf(1f, y1 - y0 + 32)
    val z = (if (cover) maxOf(w / bw, h / bh) else minOf(w / bw, h / bh)).coerceIn(0.1f, 8f)
    return Triple((x0 + x1) / 2 - w / z / 2, (y0 + y1) / 2 - h / z / 2, z)
}

// ---------- 思维导图（§12.8） ----------

/**
 * 思维导图：核心排版（render.mindmap 返回节点框），界面命中、原生文本框改字；增删拖拽走 mindmap.edit。
 * 核心没接上绘制时退回大纲视图（同一份 {root} 数据，可以直接编辑文字与层级）。
 */
@Composable
fun MindmapScreen(store: WorkspaceStore, pageId: String, blockId: String) {
    val s = Ln.s
    val c = Ln.colors
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val host = remember { BlockHost(store, pageId, blockId) }
    BlockHost.Ln_notFound = s["page.notFound"]
    var scene by remember { mutableStateOf<Scene?>(null) }
    var nodes by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var unavailable by remember { mutableStateOf(false) }
    var selected by remember { mutableStateOf<String?>(null) }
    var editing by remember { mutableStateOf<String?>(null) }
    var layoutSheet by remember { mutableStateOf(false) }
    var scale by remember { mutableStateOf(1f) }
    var pan by remember { mutableStateOf(Offset.Zero) }
    LaunchedEffect(Unit) { host.load() }
    val data = host.data.asObj()
    val layout = data.str("layout", "logical")
    LaunchedEffect(host.block, selected, c.dark, cn.lemonit.note.data.AppState.appearance.accent) {
        if (host.block == null) return@LaunchedEffect
        try {
            val r = LemonCore.obj("render.mindmap", mapOf("data" to data, "layout" to layout, "theme" to themeName(c.dark), "accent" to cn.lemonit.note.data.AppState.appearance.accent, "selected" to selected))
            scene = Scene.parse(r.obj("scene"))
            nodes = r.arr("nodes").map { it.asObj() }
        } catch (e: RpcException) {
            unavailable = e.code == RpcException.NOT_IMPLEMENTED
        }
    }
    fun edit(op: String, args: Map<String, Any?>) = scope.launch {
        try {
            val r = LemonCore.obj("mindmap.edit", mapOf("data" to data, "op" to op, "args" to args))
            host.save(r["data"])
            r.str("selected").takeIf { it.isNotEmpty() }?.let { selected = it }
        } catch (e: RpcException) {
            if (e.code == RpcException.NOT_IMPLEMENTED) {
                // 大纲模式：本地改 JSON
                host.save(MindmapOutline.apply(data, op, args))
            } else Toasts.error(errorText(e, s))
        }
    }
    val drawer = remember { SceneDrawer { null } }
    Column(Modifier.fillMaxSize()) {
        TopBar(s["editor.mindmap"], { nav.pop() }) {
            IconBtn("board", { layoutSheet = true })
        }
        Box(Modifier.weight(1f).fillMaxWidth()) {
            when {
                host.error != null -> Empty(host.error!!, "warning")
                host.block == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { Spinner() }
                unavailable || scene == null -> MindmapOutlineView(data, host.editable, selected, { selected = it }, { editing = it })
                else -> {
                    val density = LocalDensity.current.density
                    val sc = scene!!
                    Canvas(
                        Modifier.fillMaxSize()
                            .pointerInput(Unit) { detectTransformGestures { _, p, z, _ -> scale = (scale * z).coerceIn(0.3f, 4f); pan += p } }
                            .pointerInput(nodes, scale, pan) {
                                detectTapGestures(
                                    onTap = { p ->
                                        val x = (p.x - pan.x) / density / scale
                                        val y = (p.y - pan.y) / density / scale
                                        val hit = nodes.firstOrNull { n -> x >= n.dbl("x") && x <= n.dbl("x") + n.dbl("w") && y >= n.dbl("y") && y <= n.dbl("y") + n.dbl("h") }
                                        selected = hit?.str("id")
                                    },
                                    onDoubleTap = { p ->
                                        val x = (p.x - pan.x) / density / scale
                                        val y = (p.y - pan.y) / density / scale
                                        nodes.firstOrNull { n -> x >= n.dbl("x") && x <= n.dbl("x") + n.dbl("w") && y >= n.dbl("y") && y <= n.dbl("y") + n.dbl("h") }?.let { if (host.editable) editing = it.str("id") }
                                    },
                                )
                            },
                    ) {
                        drawIntoCanvas { cv ->
                            cv.nativeCanvas.save()
                            cv.nativeCanvas.translate(pan.x, pan.y)
                            cv.nativeCanvas.scale(density * scale, density * scale)
                            drawer.draw(cv.nativeCanvas, sc)
                            cv.nativeCanvas.restore()
                        }
                    }
                }
            }
        }
        val sel = selected
        if (host.editable && sel != null) Row(Modifier.fillMaxWidth().background(c.bgElev).padding(horizontal = 6.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            IconBtn("plus", { edit("add_child", mapOf("id" to sel, "text" to "")) })
            IconBtn("arrow-down", { edit("add_sibling", mapOf("id" to sel, "text" to "")) })
            IconBtn("edit", { editing = sel })
            IconBtn("collapse", { edit("toggle_collapse", mapOf("id" to sel)) })
            IconBtn("trash", { selected = null; edit("delete", mapOf("ids" to listOf(sel))) })
        }
    }
    editing?.let { id ->
        PromptDialog(s["common.edit"], MindmapOutline.find(data.obj("root"), id)?.str("text") ?: "", onDismiss = { editing = null }) { t -> edit("set_text", mapOf("id" to id, "text" to t)) }
    }
    if (layoutSheet) ActionSheet(
        listOf("logical" to "android.mindmap.logical", "mind" to "android.mindmap.mind", "org" to "android.mindmap.org", "tree" to "android.mindmap.tree").map { (k, label) ->
            MenuItem(s[label], checked = layout == k) { edit("set_layout", mapOf("layout" to k)) }
        },
        { layoutSheet = false },
    )
}

private fun themeName(dark: Boolean) = if (dark) "dark" else "light"

/** 思维导图的大纲（核心没接上时的编辑方式，也是 Markdown 表示的缩进列表）。 */
@Composable
private fun MindmapOutlineView(data: JObj, editable: Boolean, selected: String?, onSelect: (String) -> Unit, onEdit: (String) -> Unit) {
    val c = Ln.colors
    val flat = remember(data) {
        val out = ArrayList<Pair<Int, JObj>>()
        fun walk(n: JObj, d: Int) {
            out.add(d to n)
            if (!n.bool("collapsed")) for (k in n.arr("children")) walk(k.asObj(), d + 1)
        }
        data.obj("root").takeIf { it.isNotEmpty() }?.let { walk(it, 0) }
        out
    }
    LazyColumn(Modifier.fillMaxSize().padding(8.dp)) {
        items(flat, key = { it.second.str("id") }) { (d, n) ->
            Row(
                Modifier.fillMaxWidth().background(if (n.str("id") == selected) c.accentSoft else c.bg).clickable { onSelect(n.str("id")) }
                    .padding(start = (d * 20 + 8).dp, top = 8.dp, bottom = 8.dp, end = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                LnIcon(if (n.arr("children").isEmpty()) "dot" else if (n.bool("collapsed")) "chevron-right" else "chevron-down", 14.dp, c.text3)
                Spacer(Modifier.width(6.dp))
                Txt(n.str("text").ifEmpty { "…" }, Modifier.weight(1f).clickable(enabled = editable) { onEdit(n.str("id")) }, size = if (d == 0) 17.sp else 15.sp)
            }
        }
    }
}

/** 大纲模式下对思维导图数据的本地修改（与 mindmap.edit 同样的操作名）。 */
object MindmapOutline {
    fun find(n: JObj, id: String): JObj? {
        if (n.str("id") == id) return n
        for (k in n.arr("children")) find(k.asObj(), id)?.let { return it }
        return null
    }

    @Suppress("UNCHECKED_CAST")
    fun apply(data: JObj, op: String, args: Map<String, Any?>): JObj {
        val d = deepMutable(data) as MutableMap<String, Any?>
        val root = d["root"] as? MutableMap<String, Any?> ?: return data
        val id = (args["id"] ?: (args["ids"] as? List<*>)?.firstOrNull())?.toString() ?: ""
        fun parentOf(n: MutableMap<String, Any?>): MutableMap<String, Any?>? {
            for (k in (n["children"] as? MutableList<Any?>).orEmpty()) {
                val km = k as MutableMap<String, Any?>
                if (km["id"] == id) return n
                parentOf(km)?.let { return it }
            }
            return null
        }
        fun node(n: MutableMap<String, Any?>): MutableMap<String, Any?>? {
            if (n["id"] == id) return n
            for (k in (n["children"] as? MutableList<Any?>).orEmpty()) node(k as MutableMap<String, Any?>)?.let { return it }
            return null
        }
        fun newNode() = linkedMapOf<String, Any?>("id" to cn.lemonit.note.data.Ids.ulid(), "text" to (args["text"] ?: ""), "children" to ArrayList<Any?>())
        when (op) {
            "set_text" -> node(root)?.set("text", args["text"])
            "toggle_collapse" -> node(root)?.let { it["collapsed"] = it["collapsed"] != true }
            "set_layout" -> d["layout"] = args["layout"]
            "add_child" -> node(root)?.let { n -> ((n["children"] as? MutableList<Any?>) ?: ArrayList<Any?>().also { n["children"] = it }).add(newNode()) }
            "add_sibling" -> parentOf(root)?.let { p ->
                val list = p["children"] as MutableList<Any?>
                val i = list.indexOfFirst { (it as Map<*, *>)["id"] == id }
                list.add(i + 1, newNode())
            }
            "delete" -> parentOf(root)?.let { p -> (p["children"] as MutableList<Any?>).removeAll { (it as Map<*, *>)["id"] == id } }
        }
        return d
    }
}
