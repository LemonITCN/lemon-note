package cn.lemonit.note.ui.media

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Base64
import android.util.LruCache
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Dp
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.data.Api
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.fileIdOf
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest

/**
 * 位图（§14.8 / §19.3）：按显示尺寸解码（不把原图解进内存），LRU 总量上限 32 MB；
 * 离开页面时按「所属页面」释放它请求过的位图；收到内存警告时全部清空。
 */
object Images {
    private const val MAX_BYTES = 32 * 1024 * 1024

    private val cache = object : LruCache<String, Bitmap>(MAX_BYTES) {
        override fun sizeOf(key: String, value: Bitmap) = value.allocationByteCount
    }
    private val owners = HashMap<String, MutableSet<String>>()

    fun clear() {
        cache.evictAll()
        synchronized(owners) { owners.clear() }
    }

    /** 释放某个页面请求过的位图（页面关闭时调用）。 */
    fun release(owner: String) {
        val keys = synchronized(owners) { owners.remove(owner) } ?: return
        for (k in keys) cache.remove(k)
    }

    fun liveCount() = cache.snapshot().size

    suspend fun load(ws: String, src: String, maxPx: Int, owner: String?): Bitmap? {
        val key = "$ws|$src|$maxPx"
        cache.get(key)?.let { return it }
        val bmp = withContext(Dispatchers.IO) {
            try {
                val file = resolve(ws, src) ?: return@withContext null
                decodeSampled(file, maxPx)
            } catch (_: Throwable) {
                null
            }
        } ?: return null
        cache.put(key, bmp)
        if (owner != null) synchronized(owners) { owners.getOrPut(owner) { HashSet() }.add(key) }
        return bmp
    }

    /** 地址 → 本机文件：附件经核心 api.download；http(s) 下载到缓存目录；data: 写临时文件。 */
    private suspend fun resolve(ws: String, src: String): File? {
        val id = fileIdOf(src)
        if (id != null) {
            val p = Api(ws).download(id)
            return File(p).takeIf { it.isFile }
        }
        val dir = File(LemonCore.app.cacheDir, "img").apply { mkdirs() }
        if (src.startsWith("data:")) {
            val f = File(dir, sha(src))
            if (!f.isFile) f.writeBytes(Base64.decode(src.substringAfter(","), Base64.DEFAULT))
            return f
        }
        if (src.startsWith("http://") || src.startsWith("https://")) {
            val f = File(dir, sha(src))
            if (f.isFile && f.length() > 0) return f
            val conn = URL(src).openConnection() as HttpURLConnection
            conn.connectTimeout = 10_000
            conn.readTimeout = 20_000
            conn.setRequestProperty("User-Agent", "LemonNote-Android")
            conn.inputStream.use { input ->
                val tmp = File(dir, f.name + ".tmp")
                tmp.outputStream().use { out ->
                    val buf = ByteArray(16 * 1024)
                    var total = 0L
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        total += n
                        if (total > 20L * 1024 * 1024) throw IllegalStateException("图片太大")
                        out.write(buf, 0, n)
                    }
                }
                tmp.renameTo(f)
            }
            return f
        }
        if (src.startsWith("/")) return File(src).takeIf { it.isFile }
        return null
    }

    fun decodeSampled(file: File, maxPx: Int): Bitmap? {
        val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.path, o)
        if (o.outWidth <= 0) return null
        var sample = 1
        val longest = maxOf(o.outWidth, o.outHeight)
        while (longest / (sample * 2) >= maxPx) sample *= 2
        return BitmapFactory.decodeFile(file.path, BitmapFactory.Options().apply { inSampleSize = sample })
    }

    private fun sha(s: String): String = MessageDigest.getInstance("SHA-256").digest(s.toByteArray()).joinToString("") { "%02x".format(it) }.take(32)
}

/** 当前页面（位图的所属者），页面关闭时统一释放。 */
val LocalImageOwner = staticCompositionLocalOf<String?> { null }

/** 按显示宽度解码的图片；加载前与失败时画浅灰占位。 */
@Composable
fun NetImage(src: String, modifier: Modifier = Modifier, maxWidth: Dp, contentScale: ContentScale = ContentScale.Fit, ws: String? = null) {
    val wsId = ws ?: AppState.store?.ws?.id ?: ""
    val px = with(LocalDensity.current) { maxWidth.roundToPx() }.coerceIn(64, 2048)
    val owner = LocalImageOwner.current
    val img by produceState<ImageBitmap?>(null, src, px, wsId) {
        value = Images.load(wsId, src, px, owner)?.asImageBitmap()
    }
    DisposableEffect(Unit) {
        AppState.count("bitmap", 1)
        onDispose { AppState.count("bitmap", -1) }
    }
    val bmp = img
    if (bmp == null) Box(modifier.background(Ln.colors.bgSunken))
    else Image(bmp, null, modifier, contentScale = contentScale)
}
