package cn.lemonit.note.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.editor.FracIdx
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.page.copyToCache
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * 从别的应用分享进来：文字存成新页面（标题取主题或第一行），文件上传后放进新页面（图片显示为图片块）。
 */
@Composable
fun ShareHandler(store: WorkspaceStore, nav: Navigator) {
    val shared = ShareIntake.pending ?: return
    val s = Ln.s
    val ctx = cn.lemonit.note.core.LemonCore.app
    LaunchedEffect(shared) {
        ShareIntake.pending = null
        try {
            val text = shared.text.orEmpty()
            val title = shared.subject?.takeIf { it.isNotBlank() } ?: text.lineSequence().firstOrNull()?.take(60) ?: ""
            val page = store.createPage(title = title)
            val blocks = ArrayList<Map<String, Any?>>()
            if (text.isNotBlank()) for (line in text.split('\n').filter { it.isNotBlank() }) blocks.add(Doc.paragraph(cn.lemonit.note.data.Ids.ulid(), line))
            shared.uri?.let { uri ->
                val (path, name, mime) = withContext(Dispatchers.IO) { copyToCache(ctx, uri) }
                val f = store.api.upload(path, page.id, name)
                val src = "lemon://file/" + (f["id"] ?: "")
                val type = when {
                    mime.startsWith("image/") -> "image"
                    mime.startsWith("video/") -> "video"
                    mime.startsWith("audio/") -> "audio"
                    else -> "fileBlock"
                }
                blocks.add(mapOf("type" to type, "attrs" to mapOf("id" to cn.lemonit.note.data.Ids.ulid(), "src" to src, "name" to name, "mime" to mime)))
                java.io.File(path).delete()
            }
            var pos: String? = null
            val ops = blocks.map { b ->
                pos = FracIdx.between(pos, null)
                mapOf("op" to "put", "id" to Doc.id(b), "type" to b["type"], "data" to b, "position" to pos, "base_version" to 0, "base_seq" to 0)
            }
            if (ops.isNotEmpty()) store.api.post("/api/pages/${page.id}/ops", mapOf("ops" to ops))
            nav.push(Route.Page(page.id))
            Toasts.ok(s["android.share.saved"])
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        } catch (e: Exception) {
            Toasts.error(e.message ?: s["editor.uploadFailed"])
        }
    }
}
