package cn.lemonit.note.ui.editor

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.fileIdOf
import cn.lemonit.note.data.formatSize
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.editor.Sel
import cn.lemonit.note.render.RenderedScene
import cn.lemonit.note.render.themeName
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.media.NetImage
import cn.lemonit.note.ui.screens.PageIconView
import cn.lemonit.note.ui.theme.Ln

/**
 * 原子块（§5.2）全部原生显示：图片、附件、音视频、书签、嵌入、公式、Mermaid、Graphviz、图表、思维导图、白板、
 * 子页面、内嵌数据库、页面链接、同步块、目录、面包屑、分隔线。重内容由核心排版，界面照 Scene 画（§12）。
 */
@Composable
fun AtomBlock(block: JObj, r: Doc.Row) {
    val ui = LocalEditorUi.current ?: return
    val nav = LocalNav.current
    val c = Ln.colors
    val s = Ln.s
    val n = r.node
    val a = n.obj("attrs")
    val blockId = Doc.id(block)
    val selected = ui.editor.sel?.let { it.kind == "node" && it.block == blockId && it.leaf == r.leaf } == true
    fun edit() = ui.onAtom(n, blockId, r.leaf)
    val frame = Modifier.fillMaxWidth().padding(vertical = 4.dp)
        .let { if (selected) it.border(2.dp, c.accent.copy(alpha = 0.5f), RoundedCornerShape(4.dp)) else it }
    when (n.str("type")) {
        "horizontalRule" -> Box(frame.height(20.dp).clickable { edit() }, contentAlignment = Alignment.Center) {
            Box(Modifier.fillMaxWidth().height(1.dp).background(c.borderStrong))
        }
        "image" -> {
            val src = a.str("src")
            if (src.isEmpty()) Placeholder("image", s["editor.image"], frame) { edit() }
            else BoxWithConstraints(frame) {
                val w = a["width"]?.let { (it as? Number)?.toFloat() }
                val maxW = if (w != null && w > 0) minOf(w, maxWidth.value) else maxWidth.value
                val align = when (a.str("align")) {
                    "left" -> Alignment.CenterStart
                    "right" -> Alignment.CenterEnd
                    else -> Alignment.Center
                }
                Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
                    Box(Modifier.fillMaxWidth(), contentAlignment = align) {
                        NetImage(
                            src, Modifier.widthIn(max = maxW.dp).heightIn(min = 40.dp).clip(RoundedCornerShape(3.dp)).clickable {
                                val id = fileIdOf(src)
                                if (id != null) nav.push(Route.File(id, a.str("alt").ifEmpty { a.str("title") }, "image/*", ui.editor.pageId)) else edit()
                            },
                            maxWidth = maxW.dp, contentScale = ContentScale.FillWidth,
                        )
                    }
                    a.str("title").takeIf { it.isNotEmpty() }?.let { Faint(it, Modifier.padding(top = 4.dp), size = 13.sp) }
                }
            }
        }
        "fileBlock", "video", "audio" -> {
            val src = a.str("src")
            val type = n.str("type")
            val icon = when (type) {
                "video" -> "video"
                "audio" -> "audio"
                else -> "paperclip"
            }
            if (src.isEmpty()) Placeholder(icon, s[if (type == "fileBlock") "editor.file" else "editor.$type"], frame) { edit() }
            else Row(
                frame.clip(RoundedCornerShape(6.dp)).border(1.dp, c.border, RoundedCornerShape(6.dp)).clickable {
                    val id = fileIdOf(src)
                    if (id != null) nav.push(Route.File(id, a.str("name").ifEmpty { a.str("title") }, a.str("mime").ifEmpty { if (type == "fileBlock") "" else "$type/*" }, ui.editor.pageId))
                }.padding(12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                LnIcon(if (type == "fileBlock") "file" else icon, 22.dp, c.text2)
                Spacer(Modifier.width(10.dp))
                Column(Modifier.weight(1f)) {
                    Txt(a.str("name").ifEmpty { a.str("title").ifEmpty { src.substringAfterLast('/') } }, maxLines = 1)
                    val size = a.long("size")
                    if (size > 0) Faint(formatSize(size), size = 12.sp)
                }
                if (type != "fileBlock") LnIcon("chevron-right", 16.dp, c.text3)
            }
        }
        "bookmark" -> {
            val url = a.str("url")
            if (url.isEmpty()) Placeholder("bookmark", s["editor.bookmark"], frame) { edit() }
            else Row(
                frame.clip(RoundedCornerShape(6.dp)).border(1.dp, c.border, RoundedCornerShape(6.dp)).clickable { openUrl(nav, url) }.padding(12.dp),
            ) {
                Column(Modifier.weight(1f)) {
                    Txt(a.str("title").ifEmpty { url }, weight = FontWeight.Medium, maxLines = 2)
                    if (a.str("description").isNotEmpty()) Faint(a.str("description"), size = 12.sp, maxLines = 2)
                    Spacer(Modifier.height(4.dp))
                    Txt(url, size = 12.sp, color = c.text2, maxLines = 1)
                }
                if (a.str("image").isNotEmpty()) {
                    Spacer(Modifier.width(10.dp))
                    NetImage(a.str("image"), Modifier.size(72.dp).clip(RoundedCornerShape(4.dp)), maxWidth = 72.dp, contentScale = ContentScale.Crop)
                }
            }
        }
        "embed" -> {
            val url = a.str("url")
            if (url.isEmpty()) Placeholder("globe", s["editor.embed"], frame) { edit() }
            else Row(
                frame.clip(RoundedCornerShape(6.dp)).background(c.bgSunken).clickable { openUrl(nav, url) }.padding(14.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                LnIcon("globe", 20.dp)
                Spacer(Modifier.width(10.dp))
                Column(Modifier.weight(1f)) {
                    Txt(url, maxLines = 2, size = 14.sp)
                    Faint(s["android.embed.open"], size = 12.sp)
                }
                LnIcon("external-link", 16.dp, c.text3)
            }
        }
        "mathBlock" -> DiagramFrame(frame, onClick = { edit() }) {
            val latex = a.str("latex")
            if (latex.isBlank()) Faint(s["editor.math"], Modifier.padding(12.dp))
            else RenderedScene("render.math", mapOf("latex" to latex, "display" to true, "size" to 18, "color" to "", "theme" to themeName()), Modifier.fillMaxWidth().padding(8.dp)) { e ->
                SourceFallback(latex, e.message, e.notImplemented)
            }
        }
        "mermaid", "graphviz" -> DiagramFrame(frame, onClick = { edit() }) {
            val code = a.str("code")
            val params = if (n.str("type") == "mermaid") mapOf("code" to code, "theme" to themeName())
            else mapOf("code" to code, "engine" to a.str("engine").ifEmpty { "dot" }, "theme" to themeName())
            RenderedScene("render." + n.str("type"), params, Modifier.fillMaxWidth().padding(8.dp)) { e -> SourceFallback(code, e.message, e.notImplemented) }
        }
        "chart" -> DiagramFrame(frame, onClick = { edit() }) {
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                val w = maxWidth.value.toInt()
                val data = n.obj("attrs").obj("data").ifEmpty { a["data"].let { (it as? String)?.let { t -> Json.parseOrNull(t) as? JObj } ?: emptyMap() } }
                RenderedScene("render.chart", mapOf("data" to data, "ws" to ui.editor.store.ws.id, "theme" to themeName(), "width" to w, "height" to (w * 0.6).toInt()), Modifier.fillMaxWidth()) { e ->
                    SourceFallback(Json.stringify(data).take(400), e.message, e.notImplemented)
                }
            }
        }
        "mindmap" -> DiagramFrame(frame, onClick = { nav.push(Route.Mindmap(ui.editor.pageId, blockId)) }) {
            val data = a["data"].let { if (it is String) Json.parseOrNull(it) else it } ?: emptyMap<String, Any?>()
            RenderedScene("render.mindmap", mapOf("data" to data, "layout" to ((data as? Map<*, *>)?.get("layout") ?: "logical"), "theme" to themeName()), Modifier.fillMaxWidth().heightIn(max = 360.dp)) { e ->
                SourceFallback(mindmapOutline(data), e.message, e.notImplemented)
            }
        }
        "whiteboard" -> DiagramFrame(frame, onClick = { nav.push(Route.Whiteboard(ui.editor.pageId, blockId)) }) {
            val data = a["data"].let { if (it is String) Json.parseOrNull(it) else it } ?: emptyMap<String, Any?>()
            Column {
                RenderedScene(
                    "render.whiteboard",
                    mapOf("data" to data, "theme" to themeName(), "viewport" to mapOf("fit" to true, "w" to 640, "h" to 360)),
                    Modifier.fillMaxWidth().heightIn(max = 320.dp),
                ) { e -> SourceFallback(a.str("title").ifEmpty { s["editor.whiteboard"] }, e.message, e.notImplemented) }
            }
        }
        "childPage", "linkToPage" -> {
            val pid = a.str("pageId")
            val meta = ui.editor.store.pages[pid]
            Row(
                frame.clip(RoundedCornerShape(4.dp)).clickable { if (pid.isNotEmpty()) ui.onOpenPage(pid) }.padding(vertical = 6.dp, horizontal = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (n.str("type") == "linkToPage") LnIcon("arrow-up-right", 16.dp, c.text3)
                PageIconView(meta?.icon, meta?.kind ?: "page", 20.dp)
                Spacer(Modifier.width(8.dp))
                Txt(meta?.title?.ifEmpty { s["common.untitled"] } ?: s["common.untitled"], weight = FontWeight.Medium, maxLines = 2,
                    color = c.text)
            }
        }
        "childDatabase" -> cn.lemonit.note.ui.database.DatabaseEmbed(ui.editor.store, a.str("pageId"), a.str("viewId"), ui.editor.editable, frame)
        "syncedBlock" -> Row(frame.clip(RoundedCornerShape(4.dp)).border(1.dp, c.accent.copy(alpha = 0.4f), RoundedCornerShape(4.dp)).padding(12.dp)) {
            LnIcon("refresh", 16.dp, c.accent)
            Spacer(Modifier.width(8.dp))
            Txt(s["android.editor.synced_ref"], size = 14.sp, color = c.text2)
        }
        "tableOfContents" -> Column(frame.padding(vertical = 4.dp)) {
            val heads = ui.editor.blocks.filter { it.str("type") == "heading" }
            if (heads.isEmpty()) Faint(s["editor.toc"])
            for (h in heads) {
                val lvl = h.obj("attrs").str("level").toIntOrNull() ?: (h.obj("attrs")["level"] as? Number)?.toInt() ?: 1
                Txt(
                    Doc.plainText(h).ifEmpty { s["common.untitled"] },
                    Modifier.padding(start = ((lvl - 1) * 16).dp, top = 3.dp, bottom = 3.dp).clickable {
                        ui.editor.requestFocus(Sel.text(Doc.id(h), 0, 0))
                    },
                    color = c.text2, size = 14.sp, maxLines = 1,
                )
            }
        }
        "breadcrumb" -> Row(frame, horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
            val crumbs = ui.editor.store.breadcrumbs(ui.editor.pageId) + listOfNotNull(ui.editor.store.pages[ui.editor.pageId])
            for ((i, p) in crumbs.withIndex()) {
                if (i > 0) Txt("/", color = c.text3, size = 14.sp)
                Txt(p.title.ifEmpty { s["common.untitled"] }, Modifier.clickable { ui.onOpenPage(p.id) }, size = 14.sp, color = c.text2, maxLines = 1)
            }
        }
        else -> Faint(n.str("type"), frame)
    }
}

@Composable
private fun DiagramFrame(m: Modifier, onClick: () -> Unit, content: @Composable () -> Unit) {
    val c = Ln.colors
    Box(m.clip(RoundedCornerShape(6.dp)).border(1.dp, c.border, RoundedCornerShape(6.dp)).clickable(onClick = onClick).padding(4.dp)) { content() }
}

@Composable
private fun SourceFallback(src: String, message: String, notImplemented: Boolean) {
    val c = Ln.colors
    Column(Modifier.fillMaxWidth().padding(10.dp)) {
        Txt(src.take(600), size = 12.sp, color = c.text2)
        Spacer(Modifier.height(6.dp))
        Txt(if (notImplemented) Ln.s["android.render.unavailable"] else Ln.s["editor.renderError"] + "：" + message, size = 12.sp, color = if (notImplemented) c.text3 else c.danger)
    }
}

@Composable
private fun Placeholder(icon: String, label: String, m: Modifier, onClick: () -> Unit) {
    val c = Ln.colors
    Row(
        m.clip(RoundedCornerShape(6.dp)).background(c.bgSunken).clickable(onClick = onClick).padding(14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        LnIcon(icon, 20.dp, c.text3)
        Spacer(Modifier.width(10.dp))
        Txt(label, color = c.text3)
    }
}

private fun mindmapOutline(data: Any?): String {
    val sb = StringBuilder()
    fun walk(n: Map<*, *>, depth: Int) {
        sb.append("  ".repeat(depth)).append(n["text"] ?: "").append('\n')
        (n["children"] as? List<*>)?.forEach { (it as? Map<*, *>)?.let { c -> walk(c, depth + 1) } }
    }
    ((data as? Map<*, *>)?.get("root") as? Map<*, *>)?.let { walk(it, 0) }
    return sb.toString().trim()
}

/** 外部链接用系统浏览器打开（§1 唯一允许跳浏览器的情形）；站内页面链接直接打开页面。 */
fun openUrl(nav: cn.lemonit.note.ui.Navigator, url: String) {
    val pageId = Regex("""^lemon://page/([0-9a-z]{26})""").find(url)?.groupValues?.get(1)
        ?: Regex("""/p/([0-9a-z]{26})""").find(url)?.groupValues?.get(1)
    if (pageId != null) {
        nav.push(Route.Page(pageId, url.substringAfter('#', "").ifEmpty { null }))
        return
    }
    val ctx = cn.lemonit.note.core.LemonCore.app
    runCatching {
        ctx.startActivity(android.content.Intent(android.content.Intent.ACTION_VIEW, android.net.Uri.parse(url)).addFlags(android.content.Intent.FLAG_ACTIVITY_NEW_TASK))
    }
}

