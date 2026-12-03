package cn.lemonit.note.render

import android.graphics.Bitmap
import android.util.LruCache
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.nativeCanvas
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.AppState
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.media.Images
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch

/** 渲染结果：绘制指令，或核心给出的错误（例如 Mermaid 语法错 {error: {line, message}}）。 */
sealed class RenderResult {
    data class Ok(val scene: Scene, val raw: JObj) : RenderResult()
    data class Error(val message: String, val line: Int = 0, val notImplemented: Boolean = false) : RenderResult()
}

/**
 * 核心的绘制方法（§12.3 render.*）。结果按输入哈希缓存，只留最近的 24 张（§14.8：只缓存可见块的 Scene）。
 */
object Renderer {
    private val cache = LruCache<String, RenderResult>(24)

    fun clear() = cache.evictAll()
    fun liveCount() = cache.size()

    /**
     * 每个重内容请求都显式带上当前生效的主题与强调色（不依赖核心记下的 SetEnv，避免切换深浅色后请求与缓存用旧主题），
     * 调用方给了就以调用方为准。
     */
    fun withEnv(params: Map<String, Any?>, theme: String, accent: String): Map<String, Any?> {
        val p = LinkedHashMap(params)
        if (p["theme"] == null) p["theme"] = theme
        if (p["accent"] == null) p["accent"] = accent
        return p
    }

    /** 缓存键 = 方法 + 规范化参数（参数里已含主题与强调色，所以深浅色 / 强调色不同的结果互不混用）。 */
    fun keyOf(method: String, params: Map<String, Any?>): String = method + Json.canonical(params)

    fun cached(method: String, params: Map<String, Any?>): RenderResult? = cache.get(keyOf(method, params))

    suspend fun render(method: String, params: Map<String, Any?>): RenderResult {
        val key = keyOf(method, params)
        cache.get(key)?.let { return it }
        val r = try {
            val o = LemonCore.obj(method, params)
            val err = o.obj("error")
            if (err.isNotEmpty()) RenderResult.Error(err.str("message"), (err["line"] as? Number)?.toInt() ?: 0)
            else {
                val sceneObj = (o["scene"] ?: o).asObj()
                RenderResult.Ok(Scene.parse(sceneObj), o)
            }
        } catch (e: RpcException) {
            return RenderResult.Error(e.message, notImplemented = e.code == RpcException.NOT_IMPLEMENTED)
        }
        cache.put(key, r)
        return r
    }
}

/** 主题名（绘制指令按主题出色）：取界面当前实际显示的深浅色，不取核心记下的。 */
@Composable
fun themeName() = if (Ln.colors.dark) "dark" else "light"

/** 当前生效的强调色。 */
@Composable
fun accentName() = cn.lemonit.note.data.AppState.appearance.accent

/** 给重内容请求补上当前主题与强调色。 */
@Composable
fun renderParams(params: Map<String, Any?>): Map<String, Any?> = Renderer.withEnv(params, themeName(), accentName())

/**
 * 画一张绘制指令：宽度撑满（超过逻辑宽度时按比例缩小），点击元素回调 act / id；悬停提示在手机上改为点按显示。
 */
@Composable
fun SceneCanvas(
    scene: Scene,
    modifier: Modifier = Modifier,
    maxScale: Float = 1f,
    onAct: ((JObj) -> Unit)? = null,
    onTapItem: ((SItem?, Offset) -> Unit)? = null,
) {
    var tick by remember { mutableIntStateOf(0) }
    val ws = AppState.store?.ws?.id ?: ""
    val bitmaps = remember(scene) { HashMap<String, Bitmap?>() }
    val loading = remember(scene) { HashSet<String>() }
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    val drawer = remember(scene) {
        SceneDrawer { src ->
            bitmaps[src] ?: run {
                if (loading.add(src)) scope.launch {
                    val s = if (src.startsWith("file:")) "lemon://file/" + src.removePrefix("file:") else src
                    bitmaps[src] = Images.load(ws, s, 1024, null)
                    tick++
                }
                null
            }
        }
    }
    var tip by remember(scene) { mutableStateOf<Pair<STip, Offset>?>(null) }
    DisposableEffect(scene) {
        AppState.count("scene", 1)
        onDispose { AppState.count("scene", -1) }
    }
    BoxWithConstraints(modifier) {
        val density = LocalDensity.current.density
        val avail = constraints.maxWidth / density
        val scale = if (scene.w > 0) minOf(maxScale, avail / scene.w) else 1f
        val hDp = (scene.h * scale).dp
        Box(Modifier.width((scene.w * scale).dp).height(hDp)) {
            Canvas(
                Modifier.fillMaxSize().pointerInput(scene) {
                    detectTapGestures { pos ->
                        val x = pos.x / density / scale
                        val y = pos.y / density / scale
                        val hit = scene.hit(x, y)
                        val axis = scene.axisTipAt(x, y)
                        when {
                            hit != null && hit.act >= 0 && onAct != null -> scene.acts.getOrNull(hit.act)?.let(onAct)
                            hit != null && hit.tip >= 0 -> tip = scene.tips.getOrNull(hit.tip)?.let { it to pos }
                            axis != null -> tip = scene.tips.getOrNull(axis.tip)?.let { it to pos }
                            else -> tip = null
                        }
                        onTapItem?.invoke(hit, Offset(x, y))
                    }
                },
            ) {
                @Suppress("UNUSED_EXPRESSION") tick
                drawIntoCanvas { c ->
                    val nc = c.nativeCanvas
                    nc.save()
                    nc.scale(density * scale, density * scale)
                    drawer.draw(nc, scene)
                    nc.restore()
                }
            }
            tip?.let { (t, pos) ->
                val c = Ln.colors
                Column(
                    Modifier.padding(start = (pos.x / density).coerceAtMost(maxOf(0f, scene.w * scale - 160)).dp, top = (pos.y / density + 8).dp)
                        .clip(RoundedCornerShape(6.dp)).background(c.bgElev).padding(8.dp),
                ) {
                    if (t.title.isNotEmpty()) Txt(t.title, size = 12.sp, color = c.text2)
                    for ((_, label, value) in t.rows) Txt("$label  $value", size = 13.sp)
                }
            }
        }
    }
}

/** 请求并画一张图；加载中转圈，失败显示原因（核心没接上公共引擎时显示 [fallback]）。 */
@Composable
fun RenderedScene(
    method: String,
    params: Map<String, Any?>,
    modifier: Modifier = Modifier,
    onAct: ((JObj) -> Unit)? = null,
    fallback: @Composable (RenderResult.Error) -> Unit,
) {
    // 主题、强调色进参数也进缓存键：切换深浅色后重组即按新主题请求，不会拿到旧主题的缓存
    val p = renderParams(params)
    val key = Json.canonical(p)
    val result by produceState<RenderResult?>(Renderer.cached(method, p), method, key) {
        value = Renderer.render(method, p)
    }
    when (val r = result) {
        null -> Box(modifier.fillMaxWidth().height(80.dp), contentAlignment = Alignment.Center) { Spinner(18.dp) }
        is RenderResult.Ok -> SceneCanvas(r.scene, modifier, onAct = onAct)
        is RenderResult.Error -> fallback(r)
    }
}

/** 全屏查看：双指缩放、拖动平移。 */
@Composable
fun ZoomableScene(scene: Scene, modifier: Modifier = Modifier, onTapItem: ((SItem?, Offset) -> Unit)? = null) {
    var scale by remember { mutableStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    Box(
        modifier.fillMaxSize().pointerInput(Unit) {
            detectTransformGestures { _, pan, zoom, _ ->
                scale = (scale * zoom).coerceIn(0.3f, 6f)
                offset += pan
            }
        },
    ) {
        Box(
            Modifier.fillMaxSize().padding(16.dp).graphicsLayer {
                scaleX = scale
                scaleY = scale
                translationX = offset.x
                translationY = offset.y
            },
            contentAlignment = Alignment.Center,
        ) { SceneCanvas(scene, Modifier.fillMaxWidth(), maxScale = 4f, onTapItem = onTapItem) }
    }
}


/**
 * 图表（§12.3 render.chart）：数据来源是数据库时先经工作区 `POST /api/charts/query` 取 ECharts option，再交给核心排版；
 * 静态来源核心直接用 `data.source.option`。
 */
@Composable
fun ChartScene(store: cn.lemonit.note.data.WorkspaceStore, data: Map<String, Any?>, width: Int, height: Int, modifier: Modifier = Modifier, fallback: @Composable (RenderResult.Error) -> Unit) {
    val source = data["source"] as? Map<*, *>
    val isDb = source?.get("kind") == "database"
    val key = Json.canonical(data)
    val option by produceState<Any?>(if (isDb) null else Unit, key) {
        if (!isDb) return@produceState
        value = try {
            store.api.post("/api/charts/query", data)["option"] ?: emptyMap<String, Any?>()
        } catch (e: RpcException) {
            RenderResult.Error(e.message)
        }
    }
    when (val o = option) {
        null -> Box(modifier.fillMaxWidth().height(80.dp), contentAlignment = Alignment.Center) { Spinner(18.dp) }
        is RenderResult.Error -> fallback(o)
        else -> {
            val p = HashMap<String, Any?>()
            p["data"] = data
            if (isDb) p["option"] = o
            p["theme"] = themeName()
            p["width"] = width
            p["height"] = height
            RenderedScene("render.chart", p, modifier, fallback = fallback)
        }
    }
}
