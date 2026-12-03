package cn.lemonit.note.ui.graph

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.graphics.nativeCanvas
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import cn.lemonit.note.core.Colors
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.dbl
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.LnSwitch
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.screens.TopBar
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch

/** 图谱数据（§12.9 graph.get）：节点坐标与大小由核心布局，界面只画。 */
class GraphData(val nodes: List<GNode>, val edges: List<Pair<Int, Int>>, val bounds: FloatArray)

/** labelZoom：缩放比例（屏幕逻辑像素 / 图谱坐标单位）≥ 它时才画标题，0 表示总是画（§12.3）。 */
class GNode(val id: String, val title: String, val kind: String, var x: Float, var y: Float, val r: Float, val color: Int?, val labelZoom: Float = 0f)

fun parseGraph(o: cn.lemonit.note.core.JObj): GraphData {
    val nodes = o.arr("nodes").map {
        val n = it.asObj()
        // 半径缺省按连接数（§13.7.1 nodes[].links）
        val r = if (n.containsKey("r")) n.dbl("r").toFloat() else (3.0 + kotlin.math.sqrt(n.dbl("links"))).toFloat()
        GNode(n.str("id"), n.str("title"), n.str("kind", "page"), n.dbl("x").toFloat(), n.dbl("y").toFloat(), r, Colors.parse(n.str("color")), n.dbl("label_zoom").toFloat())
    }
    // 布局没注入时（laid_out: false）先排成一个圆，至少能看能点
    if (o["laid_out"] == false && nodes.size > 1 && nodes.all { it.x == 0f && it.y == 0f }) {
        val rad = 40f * kotlin.math.sqrt(nodes.size.toFloat())
        nodes.forEachIndexed { i, n ->
            val a = 2 * Math.PI * i / nodes.size
            n.x = (rad * kotlin.math.cos(a)).toFloat()
            n.y = (rad * kotlin.math.sin(a)).toFloat()
        }
    }
    val idx = nodes.withIndex().associate { it.value.id to it.index }
    val edges = o.arr("edges").mapNotNull { val e = it.asObj(); val a = idx[e.str("a")]; val b = idx[e.str("b")]; if (a != null && b != null) a to b else null }
    // bounds：[minX, minY, maxX, maxY]（§12.3）或 {x, y, w, h}；统一成 x, y, w, h
    val ba = o["bounds"] as? List<*>
    val b = o.obj("bounds")
    val bounds = if (ba != null && ba.size >= 4) {
        val v = ba.map { (it as? Number)?.toFloat() ?: 0f }
        floatArrayOf(v[0], v[1], maxOf(1f, v[2] - v[0]), maxOf(1f, v[3] - v[1]))
    } else if (b.isNotEmpty()) floatArrayOf(b.dbl("x").toFloat(), b.dbl("y").toFloat(), b.dbl("w", 1.0).toFloat(), b.dbl("h", 1.0).toFloat()) else {
        val xs = nodes.map { it.x }
        val ys = nodes.map { it.y }
        floatArrayOf(xs.minOrNull() ?: 0f, ys.minOrNull() ?: 0f, maxOf(1f, (xs.maxOrNull() ?: 1f) - (xs.minOrNull() ?: 0f)), maxOf(1f, (ys.maxOrNull() ?: 1f) - (ys.minOrNull() ?: 0f)))
    }
    return GraphData(nodes, edges, bounds)
}

/**
 * 图谱视图：原生绘制、双指缩放平移、点按节点高亮邻居并打开页面（§12.9）。
 * [local] 为真时是某页面的局部图谱（右侧面板 / 底部面板）。
 */
@Composable
fun GraphView(store: WorkspaceStore, pageId: String?, local: Boolean, modifier: Modifier = Modifier, filters: Map<String, Any?> = emptyMap()) {
    val c = Ln.colors
    val s = Ln.s
    val nav = LocalNav.current
    var data by remember { mutableStateOf<GraphData?>(null) }
    var err by remember { mutableStateOf<String?>(null) }
    var scale by remember { mutableStateOf(1f) }
    var pan by remember { mutableStateOf(Offset.Zero) }
    var focus by remember { mutableStateOf<Int?>(null) }
    BoxWithConstraints(modifier.background(c.bg)) {
        val w = maxWidth.value.toInt().coerceAtLeast(100)
        val h = maxHeight.value.toInt().coerceAtLeast(100)
        // 深浅色 / 强调色变了也重新取（节点颜色由核心按调色板给）
        val accent = cn.lemonit.note.data.AppState.appearance.accent
        LaunchedEffect(pageId, local, filters, c.dark, accent) {
            try {
                val p = HashMap<String, Any?>()
                p["ws"] = store.ws.id
                p["scope"] = if (local) "local" else "all"
                if (pageId != null) p["page_id"] = pageId
                if (local) p["depth"] = 1
                p["filters"] = mapOf("show_orphans" to true, "show_attachments" to false, "show_tags" to false, "show_unresolved" to false) + filters
                p["theme"] = if (c.dark) "dark" else "light"
                p["accent"] = accent
                p["size"] = mapOf("w" to w, "h" to h)
                data = parseGraph(
                    try {
                        LemonCore.obj("graph.get", p)
                    } catch (e: RpcException) {
                        if (e.code != RpcException.NOT_IMPLEMENTED) throw e
                        // 核心没有 graph.get 时直接问服务器（§13.7.1 GET /api/graph，布局由服务端算）
                        val f = p["filters"] as Map<*, *>
                        store.api.get(
                            "/api/graph",
                            mapOf(
                                "space" to store.currentSpaceId, "page" to pageId, "depth" to if (local) 1 else null, "w" to w, "h" to h,
                                "show_orphans" to f["show_orphans"], "show_tags" to f["show_tags"], "show_attachments" to f["show_attachments"], "show_unresolved" to f["show_unresolved"],
                            ),
                        )
                    },
                )
                err = null
            } catch (e: RpcException) {
                err = if (e.code == RpcException.NOT_IMPLEMENTED) s["android.render.unavailable"] else errorText(e, s)
            }
        }
        val g = data
        when {
            err != null -> Empty(err!!, "graph")
            g == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { Spinner() }
            g.nodes.isEmpty() -> Empty(s["android.panel.no_links"], "graph")
            else -> {
                val density = LocalDensity.current.density
                val fit = minOf(w / g.bounds[2], h / g.bounds[3]) * 0.9f
                fun screen(n: GNode): Offset {
                    val cx = (n.x - g.bounds[0] - g.bounds[2] / 2) * fit * scale
                    val cy = (n.y - g.bounds[1] - g.bounds[3] / 2) * fit * scale
                    return Offset((w / 2f + cx) * density + pan.x, (h / 2f + cy) * density + pan.y)
                }
                val neighbours = focus?.let { f -> g.edges.filter { it.first == f || it.second == f }.flatMap { listOf(it.first, it.second) }.toSet() } ?: emptySet()
                Canvas(
                    Modifier.fillMaxSize()
                        .pointerInput(g) {
                            detectTransformGestures { _, p, z, _ ->
                                scale = (scale * z).coerceIn(0.2f, 8f)
                                pan += p
                            }
                        }
                        .pointerInput(g, scale, pan) {
                            detectTapGestures { pos ->
                                val hit = g.nodes.indices.minByOrNull { (screen(g.nodes[it]) - pos).getDistance() }
                                if (hit != null && (screen(g.nodes[hit]) - pos).getDistance() < 24 * density) {
                                    if (focus == hit) {
                                        val n = g.nodes[hit]
                                        if (n.kind == "page") nav.push(Route.Page(n.id)) else if (n.kind == "tag") nav.push(Route.Tag(n.title.removePrefix("#")))
                                    } else focus = hit
                                } else focus = null
                            }
                        },
                ) {
                    for ((a, b) in g.edges) {
                        val on = focus == null || focus == a || focus == b
                        drawLine(if (on) c.borderStrong else c.border.copy(alpha = 0.3f), screen(g.nodes[a]), screen(g.nodes[b]), strokeWidth = density)
                    }
                    val paint = android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG).apply {
                        textSize = 11 * density
                        color = c.text2.toArgb()
                        textAlign = android.graphics.Paint.Align.CENTER
                    }
                    for ((i, n) in g.nodes.withIndex()) {
                        val p = screen(n)
                        val dim = focus != null && i != focus && i !in neighbours
                        val col = when {
                            i == focus || n.id == pageId -> c.accent
                            n.kind == "tag" -> c.success
                            n.kind == "unresolved" -> c.text3
                            else -> n.color?.let { Color(it) } ?: c.text2
                        }
                        drawCircle(if (dim) col.copy(alpha = 0.25f) else col, n.r * density * minOf(1.6f, maxOf(0.7f, scale)), p)
                        // 标题按核心给的 label_zoom 决定显示（缩放比例 = 屏幕逻辑像素 / 图谱单位）
                        if (fit * scale >= n.labelZoom || i == focus || i in neighbours) drawIntoCanvas { cv ->
                            paint.alpha = if (dim) 70 else 255
                            cv.nativeCanvas.drawText(n.title.take(24), p.x, p.y + (n.r + 12) * density, paint)
                        }
                    }
                }
            }
        }
    }
}

/** 全库图谱（§12.9，一个独立页面）：筛选孤立页面、附件、标签、未解析链接；可收藏为书签。 */
@Composable
fun GraphScreen(store: WorkspaceStore, pageId: String?) {
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    var orphans by remember { mutableStateOf(true) }
    var tags by remember { mutableStateOf(false) }
    var attachments by remember { mutableStateOf(false) }
    var unresolved by remember { mutableStateOf(false) }
    var menu by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxSize()) {
        TopBar(s["android.graph.title"], { nav.pop() }) {
            IconBtn("filter", { menu = true })
            IconBtn("star", {
                scope.launch {
                    try {
                        store.addBookmark("graph", mapOf("page_id" to pageId, "title" to s["android.graph.title"]))
                        Toasts.ok(s["android.bookmarks.added"])
                    } catch (e: RpcException) {
                        Toasts.error(errorText(e, s))
                    }
                }
            })
        }
        GraphView(
            store, pageId, local = pageId != null, modifier = Modifier.weight(1f),
            filters = mapOf("show_orphans" to orphans, "show_tags" to tags, "show_attachments" to attachments, "show_unresolved" to unresolved),
        )
    }
    if (menu) cn.lemonit.note.ui.components.Sheet({ menu = false }, s["android.graph.filters"]) {
        @Composable
        fun row(label: String, v: Boolean, set: (Boolean) -> Unit) = Row(Modifier.padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Txt(label, Modifier.weight(1f))
            LnSwitch(v, set)
        }
        row(s["android.graph.orphans"], orphans) { orphans = it }
        row(s["android.graph.tags"], tags) { tags = it }
        row(s["android.graph.attachments"], attachments) { attachments = it }
        row(s["android.graph.unresolved"], unresolved) { unresolved = it }
    }
}
