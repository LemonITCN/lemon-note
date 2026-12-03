package cn.lemonit.note.ui.media

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Color as AColor
import android.graphics.pdf.PdfRenderer
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.webkit.MimeTypeMap
import android.widget.MediaController
import android.widget.VideoView
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.FileProvider
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.screens.TopBar
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File

/**
 * 附件预览（§19）：图片（双指缩放）、PDF（PdfRenderer 逐页按屏宽渲染，滚出可见区即释放）、音视频（系统播放器组件 VideoView）、
 * 纯文本与代码；其他类型「用其他应用打开」。附件经核心 api.download 取到本机（副本里有就直接用）。
 */
@Composable
fun FilePreviewScreen(store: WorkspaceStore, route: Route.File) {
    val s = Ln.s
    val nav = LocalNav.current
    val ctx = LocalContext.current
    var path by remember { mutableStateOf<String?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(route.fileId) {
        try {
            path = store.api.download(route.fileId).ifEmpty { null } ?: throw RpcException("not_found", s["errors.not_found"])
        } catch (e: RpcException) {
            error = errorText(e, s)
        }
    }
    val p = path
    val ext = (route.name.substringAfterLast('.', "").ifEmpty { p?.substringAfterLast('.', "") ?: "" }).lowercase()
    val mime = route.mime.takeIf { it.isNotEmpty() && !it.endsWith("/*") } ?: MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) ?: route.mime
    fun shareUri(): Uri? {
        val src = File(p ?: return null)
        val dir = File(ctx.cacheDir, "core/share").apply { mkdirs() }
        val f = File(dir, route.name.ifEmpty { src.name }.replace('/', '_'))
        if (!f.exists() || f.length() != src.length()) src.copyTo(f, overwrite = true)
        return FileProvider.getUriForFile(ctx, ctx.packageName + ".files", f)
    }
    fun openWith(action: String) {
        val uri = runCatching { shareUri() }.getOrNull() ?: return
        val i = if (action == Intent.ACTION_SEND) Intent(action).setType(mime.ifEmpty { "*/*" }).putExtra(Intent.EXTRA_STREAM, uri)
        else Intent(action).setDataAndType(uri, mime.ifEmpty { "*/*" })
        i.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        runCatching { ctx.startActivity(Intent.createChooser(i, route.name)) }.onFailure { Toasts.error(s["android.file.no_app"]) }
    }
    Column(Modifier.fillMaxSize()) {
        TopBar(route.name.ifEmpty { s["editor.file"] }, { nav.pop() }) {
            if (p != null) {
                IconBtn("share", { openWith(Intent.ACTION_SEND) })
                IconBtn("external-link", { openWith(Intent.ACTION_VIEW) })
            }
        }
        Box(Modifier.weight(1f).fillMaxWidth()) {
            when {
                error != null -> Empty(error!!, "warning")
                p == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { Spinner() }
                mime.startsWith("image/") -> ZoomImage(p)
                mime == "application/pdf" || ext == "pdf" -> PdfView(p)
                mime.startsWith("video/") || mime.startsWith("audio/") -> MediaView(p, mime.startsWith("audio/"))
                mime.startsWith("text/") || ext in TEXT_EXT -> TextView(p)
                else -> Column(Modifier.fillMaxSize().padding(32.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                    Spacer(Modifier.height(60.dp))
                    LnIcon("file", 48.dp, Ln.colors.text3)
                    Spacer(Modifier.height(12.dp))
                    Txt(route.name)
                    Spacer(Modifier.height(20.dp))
                    Btn(s["android.file.open_with"], { openWith(Intent.ACTION_VIEW) }, icon = "external-link")
                }
            }
        }
    }
}

private val TEXT_EXT = setOf("txt", "md", "json", "csv", "log", "xml", "yaml", "yml", "go", "kt", "java", "js", "ts", "py", "sql", "sh", "c", "cpp", "h", "rs", "swift", "html", "css", "toml", "ini")

@Composable
private fun ZoomImage(path: String) {
    var scale by remember { mutableStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    val img by produceState<ImageBitmap?>(null, path) {
        value = withContext(Dispatchers.IO) { Images.decodeSampled(File(path), 2048)?.asImageBitmap() }
    }
    DisposableEffect(Unit) {
        cn.lemonit.note.data.AppState.count("bitmap", 1)
        onDispose { cn.lemonit.note.data.AppState.count("bitmap", -1) }
    }
    Box(
        Modifier.fillMaxSize().background(androidx.compose.ui.graphics.Color.Black).pointerInput(Unit) {
            detectTransformGestures { _, pan, zoom, _ ->
                scale = (scale * zoom).coerceIn(1f, 8f)
                offset = if (scale == 1f) Offset.Zero else offset + pan
            }
        },
        contentAlignment = Alignment.Center,
    ) {
        img?.let {
            Image(it, null, Modifier.fillMaxSize().graphicsLayer { scaleX = scale; scaleY = scale; translationX = offset.x; translationY = offset.y })
        } ?: Spinner()
    }
}

/** PDF：逐页渲染，页面视图离开可见区时释放位图（§14.8）。 */
@Composable
private fun PdfView(path: String) {
    val renderer = remember(path) {
        runCatching { PdfRenderer(ParcelFileDescriptor.open(File(path), ParcelFileDescriptor.MODE_READ_ONLY)) }.getOrNull()
    }
    DisposableEffect(renderer) { onDispose { runCatching { renderer?.close() } } }
    if (renderer == null) {
        Empty(Ln.s["android.file.pdf_failed"], "file")
        return
    }
    val lock = remember { Any() }
    BoxWithConstraints(Modifier.fillMaxSize().background(Ln.colors.bgSunken)) {
        val widthPx = with(LocalDensity.current) { maxWidth.roundToPx() }.coerceAtMost(1600)
        LazyColumn(Modifier.fillMaxSize()) {
            items(renderer.pageCount) { i ->
                val ratio = remember(i) { synchronized(lock) { renderer.openPage(i).use { it.height.toFloat() / it.width } } }
                val bmp by produceState<ImageBitmap?>(null, i, widthPx) {
                    value = withContext(Dispatchers.IO) {
                        synchronized(lock) {
                            renderer.openPage(i).use { page ->
                                val h = (widthPx * page.height.toFloat() / page.width).toInt().coerceAtLeast(1)
                                val b = Bitmap.createBitmap(widthPx, h, Bitmap.Config.ARGB_8888)
                                b.eraseColor(AColor.WHITE)
                                page.render(b, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                                b.asImageBitmap()
                            }
                        }
                    }
                }
                Box(Modifier.fillMaxWidth().aspectRatio(1f / ratio).padding(bottom = 6.dp).background(androidx.compose.ui.graphics.Color.White)) {
                    bmp?.let { Image(it, null, Modifier.fillMaxSize()) }
                }
            }
        }
    }
}


/** 音视频：系统的 VideoView + MediaController（不内嵌第三方播放器）。 */
@Composable
private fun MediaView(path: String, audio: Boolean) {
    Box(Modifier.fillMaxSize().background(androidx.compose.ui.graphics.Color.Black), contentAlignment = Alignment.Center) {
        if (audio) LnIcon("audio", 64.dp, androidx.compose.ui.graphics.Color.White)
        AndroidView(
            factory = { c ->
                VideoView(c).apply {
                    val mc = MediaController(c)
                    mc.setAnchorView(this)
                    setMediaController(mc)
                    setVideoURI(Uri.fromFile(File(path)))
                    setOnPreparedListener { start(); mc.show(0) }
                }
            },
            modifier = if (audio) Modifier.fillMaxWidth().height(120.dp) else Modifier.fillMaxSize(),
            onRelease = { it.stopPlayback() },
        )
    }
}

@Composable
private fun TextView(path: String) {
    val text by produceState<String?>(null, path) {
        value = withContext(Dispatchers.IO) {
            val f = File(path)
            if (f.length() > 1_000_000) f.inputStream().use { ins -> val buf = ByteArray(1_000_000); val n = ins.read(buf); String(buf, 0, maxOf(0, n)) } + "\n…" else f.readText()
        }
    }
    val t = text ?: return Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { Spinner() }
    SelectionContainer {
        Box(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).horizontalScroll(rememberScrollState()).padding(12.dp)) {
            BasicText(t, style = TextStyle(fontFamily = FontFamily.Monospace, fontSize = 13.sp, color = Ln.colors.text))
        }
    }
}
