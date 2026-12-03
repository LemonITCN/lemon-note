package cn.lemonit.note.ui.page

import android.content.Context
import android.view.inputmethod.InputMethodManager
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.PageMeta
import cn.lemonit.note.data.Time
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.editor.InlineCodec
import cn.lemonit.note.editor.PageEditor
import cn.lemonit.note.editor.Sel
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.HLine
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.Sheet
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.screens.PageIconView
import cn.lemonit.note.ui.theme.COLOR_NAMES
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** 斜杠菜单项（核心 edit.slash_items，§11；没接上时用与网页版相同的内置清单）。 */
data class SlashEntry(val key: String, val icon: String, val name: String, val group: String, val keywords: String, val shortcut: String)

object SlashCatalog {
    private var items: List<SlashEntry>? = null

    suspend fun load(zh: Boolean, s: cn.lemonit.note.core.Strings): List<SlashEntry> {
        items?.let { return it }
        val list = try {
            LemonCore.obj("edit.slash_items", mapOf("query" to "")).arr("items").map {
                val o = it.asObj()
                SlashEntry(o.str("key"), o.str("icon"), if (zh) o.str("name_zh") else o.str("name_en"), if (zh) o.str("group_zh") else o.str("group_en"), o.str("keywords"), o.str("shortcut"))
            }
        } catch (_: RpcException) {
            builtin(s)
        }
        items = list
        return list
    }

    /** 与网页版 slash.ts 相同的清单（核心没接上编辑语义时只用于显示）。 */
    private fun builtin(s: cn.lemonit.note.core.Strings): List<SlashEntry> {
        val b = s["editor.basic"]
        val m = s["editor.media"]
        val d = s["editor.diagrams"]
        val a = s["editor.advanced"]
        fun e(k: String, label: String, icon: String, g: String, kw: String) = SlashEntry(k, icon, s[label], g, kw, "")
        return listOf(
            e("text", "editor.text", "text", b, "text paragraph"), e("h1", "editor.h1", "h1", b, "h1 heading"), e("h2", "editor.h2", "h2", b, "h2 heading"),
            e("h3", "editor.h3", "h3", b, "h3 heading"), e("bullet", "editor.bullet", "list-bullet", b, "bullet list"), e("numbered", "editor.numbered", "list-number", b, "number ordered"),
            e("todo", "editor.todo", "list-check", b, "todo task"), e("toggle", "editor.toggle", "toggle", b, "toggle"), e("quote", "editor.quote", "quote", b, "quote"),
            e("callout", "editor.callout", "callout", b, "callout"), e("divider", "editor.divider", "divider", b, "divider hr"), e("page", "editor.page", "page", b, "page subpage"),
            e("link", "editor.linkToPage", "arrow-up-right", b, "link page"), e("table", "editor.table", "table", a, "table"), e("columns2", "editor.columns", "columns", a, "columns"),
            e("code", "editor.code", "code", a, "code"), e("math", "editor.math", "math", a, "math latex"), e("toc", "editor.toc", "toc", a, "toc"),
            e("breadcrumb", "editor.breadcrumb", "arrow-right", a, "breadcrumb"), e("database", "editor.database", "database", a, "database"),
            e("image", "editor.image", "image", m, "image"), e("file", "editor.file", "paperclip", m, "file"), e("video", "editor.video", "video", m, "video"),
            e("audio", "editor.audio", "audio", m, "audio"), e("bookmark", "editor.bookmark", "bookmark", m, "bookmark url"), e("embed", "editor.embed", "globe", m, "embed"),
            e("mermaid", "editor.mermaid", "flowchart", d, "mermaid"), e("mindmap", "editor.mindmap", "mindmap", d, "mindmap"), e("whiteboard", "editor.whiteboard", "whiteboard", d, "whiteboard"),
            e("chart", "editor.chart", "chart", d, "chart"), e("graphviz", "editor.graphviz", "graph", d, "graphviz dot"),
        )
    }

    fun filter(list: List<SlashEntry>, q: String): List<SlashEntry> {
        val t = q.lowercase()
        return list.filter { t.isEmpty() || it.name.lowercase().contains(t) || it.keywords.contains(t) || it.key.contains(t) }.take(40)
    }
}

/** 键盘上方的选择器面板：斜杠菜单 / @ 提及 / [[ 页面链接（§11）。 */
@Composable
fun TriggerPanel(editor: PageEditor) {
    val t = editor.trigger ?: return
    val s = Ln.s
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    var slash by remember { mutableStateOf<List<SlashEntry>>(emptyList()) }
    var pages by remember { mutableStateOf<List<PageMeta>>(emptyList()) }
    LaunchedEffect(t.kind) { if (t.kind == "/") slash = SlashCatalog.load(s.isZh, s) }
    LaunchedEffect(t.kind, t.query) {
        if (t.kind == "/") return@LaunchedEffect
        delay(120)
        val local = editor.store.pages.values.filter { it.trashedAt == 0L && !it.isFile && (t.query.isBlank() || it.title.contains(t.query, true)) }
            .sortedByDescending { it.updatedAt }.take(12)
        pages = local
        if (t.query.isNotBlank()) {
            val remote = runCatching {
                editor.store.api.get("/api/search", mapOf("q" to t.query, "mode" to "titles", "limit" to 12)).arr("results").map { PageMeta.from((it.asObj()["meta"] ?: it).asObj()) }
            }.getOrDefault(emptyList())
            val seen = local.map { it.id }.toMutableSet()
            pages = local + remote.filter { seen.add(it.id) }
        }
    }
    Column(Modifier.fillMaxWidth().heightIn(max = 260.dp).background(c.bgElev)) {
        HLine()
        LazyColumn(Modifier.fillMaxWidth()) {
            when (t.kind) {
                "/" -> {
                    val list = SlashCatalog.filter(slash, t.query)
                    if (list.isEmpty()) item { Faint(s["editor.noResults"], Modifier.padding(14.dp)) }
                    items(list, key = { it.key }) { e ->
                        ListRow(e.name, icon = e.icon, subtitle = e.shortcut.ifEmpty { null }) { scope.launch { editor.pickSlash(e.key) } }
                    }
                }
                else -> {
                    if (t.kind == "@") {
                        val users = editor.store.users.values.filter { t.query.isBlank() || it.name.contains(t.query, true) || it.username.contains(t.query, true) }.take(6)
                        if (users.isNotEmpty()) item { cn.lemonit.note.ui.components.SectionLabel(s["android.editor.people"]) }
                        items(users, key = { "u" + it.id }) { u ->
                            ListRow(u.name, leading = { cn.lemonit.note.ui.components.Avatar(u.name, 22.dp) }) { scope.launch { editor.pick("user", u.id, u.name) } }
                        }
                        item {
                            cn.lemonit.note.ui.components.SectionLabel(s["editor.date"])
                            ListRow(s["db.today"] + " · " + Time.today(), icon = "calendar") { scope.launch { editor.pick("date", date = Time.today()) } }
                        }
                    }
                    item { cn.lemonit.note.ui.components.SectionLabel(s["nav.pages"]) }
                    items(pages, key = { "p" + it.id }) { p ->
                        ListRow(p.title.ifEmpty { s["common.untitled"] }, leading = { PageIconView(p.icon, p.kind, 20.dp) }) {
                            scope.launch { editor.pick("page", p.id, p.title) }
                        }
                    }
                    if (t.query.isNotBlank()) item {
                        ListRow(s.t("android.editor.new_page_named", "name" to t.query), icon = "plus") { scope.launch { editor.pick("new_page", title = t.query) } }
                    }
                }
            }
        }
    }
}

/** 键盘上方编辑工具条（§19.3）：斜杠菜单、转换为、格式、缩进 / 取消缩进、@、[[、图片、撤销重做、收起键盘。 */
@Composable
fun KeyboardToolbar(editor: PageEditor, onTurnInto: () -> Unit, onColor: () -> Unit, onLink: () -> Unit, onImage: () -> Unit, onComment: () -> Unit, onBlockMenu: () -> Unit) {
    val c = Ln.colors
    val view = LocalView.current
    val scope = rememberCoroutineScope()
    val sel = editor.sel ?: return
    val rt = editor.leafRich(sel.block, sel.leaf)
    fun mark(m: String) = scope.launch { editor.command("toggle_mark", mapOf("mark" to m)) }
    fun on(m: String) = InlineCodec.hasMark(rt, sel.from, sel.to, m)
    fun type(text: String) {
        val v = editor.view(sel.block, sel.leaf) ?: return
        v.text?.replace(v.selectionStart, v.selectionEnd, text)
    }
    Column(Modifier.fillMaxWidth().background(c.bgElev)) {
        HLine()
        Row(Modifier.fillMaxWidth().height(46.dp), verticalAlignment = Alignment.CenterVertically) {
            Row(Modifier.weight(1f).horizontalScroll(rememberScrollState()), verticalAlignment = Alignment.CenterVertically) {
                IconBtn("plus", { type("/") })
                IconBtn("text", onTurnInto)
                IconBtn("grip", onBlockMenu)
                Sep()
                IconBtn("bold", { mark("bold") }, active = on("bold"))
                IconBtn("italic", { mark("italic") }, active = on("italic"))
                IconBtn("underline", { mark("underline") }, active = on("underline"))
                IconBtn("strike", { mark("strike") }, active = on("strike"))
                IconBtn("inline-code", { mark("code") }, active = on("code"))
                IconBtn("link", onLink, active = on("link"))
                IconBtn("palette", onColor)
                Sep()
                IconBtn("arrow-left", { scope.launch { editor.command("outdent") } })
                IconBtn("arrow-right", { scope.launch { editor.command("indent") } })
                Sep()
                IconBtn("at", { type("@") })
                Box(Modifier.size(40.dp).clip(RoundedCornerShape(6.dp)).clickable { type("[[") }, contentAlignment = Alignment.Center) {
                    Txt("[[", size = 15.sp, color = c.text2, weight = FontWeight.Medium)
                }
                IconBtn("image", onImage)
                IconBtn("comment", onComment, enabled = !sel.collapsed)
                Sep()
                IconBtn("undo", { editor.undo() }, enabled = editor.canUndo)
                IconBtn("redo", { editor.redo() }, enabled = editor.canRedo)
            }
            Box(Modifier.width(1.dp).height(24.dp).background(c.border))
            IconBtn("chevron-down", {
                (view.context.getSystemService(Context.INPUT_METHOD_SERVICE) as InputMethodManager).hideSoftInputFromWindow(view.windowToken, 0)
                view.findFocus()?.clearFocus()
            })
        }
    }
}

@Composable
private fun Sep() = Box(Modifier.padding(horizontal = 4.dp).width(1.dp).height(20.dp).background(Ln.colors.border))

/** 「转换为」（§11 turn_into，与核心 TurnIntoKinds 相同）。 */
@Composable
fun TurnIntoSheet(editor: PageEditor, target: Sel?, onDismiss: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val kinds = listOf(
        "text" to ("editor.text" to "text"), "h1" to ("editor.h1" to "h1"), "h2" to ("editor.h2" to "h2"), "h3" to ("editor.h3" to "h3"),
        "bullet" to ("editor.bullet" to "list-bullet"), "numbered" to ("editor.numbered" to "list-number"), "todo" to ("editor.todo" to "list-check"),
        "toggle" to ("editor.toggle" to "toggle"), "toggle_h1" to ("android.editor.toggle_h1" to "toggle"), "toggle_h2" to ("android.editor.toggle_h2" to "toggle"),
        "toggle_h3" to ("android.editor.toggle_h3" to "toggle"), "quote" to ("editor.quote" to "quote"), "callout" to ("editor.callout" to "callout"), "code" to ("editor.code" to "code"),
    )
    ActionSheet(kinds.map { (k, v) -> MenuItem(s[v.first], v.second) { scope.launch { editor.command("turn_into", mapOf("type" to k), target) } } }, onDismiss, s["editor.turnInto"])
}

/** 颜色：文字色 / 背景色（块颜色走 set_color，选中文字时走 set_mark）。 */
@Composable
fun ColorSheet(editor: PageEditor, target: Sel?, onDismiss: () -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    val inline = target?.kind == "text" && !target.collapsed
    fun apply(color: String?, background: Boolean) = scope.launch {
        if (inline) {
            if (background) editor.command("set_mark", mapOf("mark" to "highlight", "attrs" to color?.let { mapOf("color" to it) }), target)
            else editor.command("set_mark", mapOf("mark" to "textColor", "attrs" to color?.let { mapOf("color" to it) }), target)
        } else editor.command("set_color", mapOf("color" to (color?.let { if (background) "${it}_background" else it } ?: "")), target)
    }
    Sheet(onDismiss, s["editor.color"]) {
        cn.lemonit.note.ui.components.SectionLabel(s["editor.textColor"])
        ListRow(s["editor.default"], leading = { Swatch(c.text, Color.Transparent) }) { onDismiss(); apply(null, false) }
        for (n in COLOR_NAMES) ListRow(s["colors.$n"], leading = { Swatch(c.textColor(n) ?: c.text, Color.Transparent) }) { onDismiss(); apply(n, false) }
        cn.lemonit.note.ui.components.SectionLabel(s["editor.background"])
        ListRow(s["editor.default"], leading = { Swatch(c.text, c.bgSunken) }) { onDismiss(); apply(null, true) }
        for (n in COLOR_NAMES) ListRow(s["colors.$n"], leading = { Swatch(c.text, c.bgColor(n) ?: c.bgSunken) }) { onDismiss(); apply(n, true) }
    }
}

@Composable
private fun Swatch(fg: Color, bg: Color) {
    Box(Modifier.size(24.dp).clip(RoundedCornerShape(4.dp)).background(bg), contentAlignment = Alignment.Center) { Txt("A", size = 14.sp, color = fg, weight = FontWeight.SemiBold) }
}

/** 块菜单（长按 / 点把手，与网页版 BlockMenu 一致，另加上下移动、移到别的页面、添加到聊天、评论）。 */
@Composable
fun BlockMenuSheet(
    editor: PageEditor,
    blockId: String,
    onDismiss: () -> Unit,
    onTurnInto: (Sel) -> Unit,
    onColor: (Sel) -> Unit,
    onMoveToPage: (String) -> Unit,
    onCopyLink: (String) -> Unit,
    onAddToChat: (String) -> Unit,
    onComment: (String) -> Unit,
) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val b = editor.block(blockId) ?: return
    val sel = Sel.blocks(listOf(blockId))
    val items = buildList {
        if (editor.editable) {
            add(MenuItem(s["editor.turnInto"], "text") { onTurnInto(sel) })
            add(MenuItem(s["editor.color"], "palette") { onColor(sel) })
            add(MenuItem(s["editor.duplicateBlock"], "duplicate") { scope.launch { editor.command("duplicate", emptyMap(), sel) } })
            add(MenuItem(s["android.editor.move_up"], "arrow-up") { scope.launch { editor.command("move_up", emptyMap(), sel) } })
            add(MenuItem(s["android.editor.move_down"], "arrow-down") { scope.launch { editor.command("move_down", emptyMap(), sel) } })
            add(MenuItem(s["page.moveTo"], "move") { onMoveToPage(blockId) })
        }
        add(MenuItem(s["editor.copyBlockLink"], "link") { onCopyLink(blockId) })
        add(MenuItem(s["editor.comment"], "comment") { onComment(blockId) })
        add(MenuItem(s["editor.addToChat"], "assistant") { onAddToChat(blockId) })
        if (editor.editable) {
            add(MenuItem(separator = true))
            add(MenuItem(s["editor.deleteBlock"], "trash", danger = true) { scope.launch { editor.command("delete_blocks", emptyMap(), sel) } })
        }
    }
    ActionSheet(items, onDismiss, Doc.plainText(b).take(40).ifEmpty { s["editor.text"] })
}

/** 原子块的编辑（公式、Mermaid、Graphviz、代码语言、图片说明与宽度、书签 / 嵌入地址、图表 JSON）。 */
@Composable
fun AtomEditSheet(editor: PageEditor, node: JObj, blockId: String, path: List<Int>, onUpload: (Sel, String) -> Unit, onDismiss: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val a = node.obj("attrs")
    val sel = Sel.node(blockId, path)
    val type = node.str("type")
    // 代码块是文本叶子：用文本选区（叶子编号由路径换算）
    val codeLeaf = editor.block(blockId)?.let { b -> Doc.leafPaths(b).indexOf(path) } ?: 0
    fun setAttrs(m: Map<String, Any?>) = scope.launch { editor.command("set_attrs", mapOf("attrs" to m), if (type == "codeBlock") Sel.text(blockId, codeLeaf, 0) else sel) }
    Sheet(onDismiss, s["editor.editSource"], fullHeight = type in setOf("mermaid", "graphviz", "chart", "mathBlock")) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            when (type) {
                "mathBlock", "mermaid", "graphviz", "chart" -> {
                    val key = when (type) {
                        "mathBlock" -> "latex"
                        "chart" -> "data"
                        else -> "code"
                    }
                    var v by remember { mutableStateOf(if (type == "chart") cn.lemonit.note.core.Json.stringify(a["data"]) else a.str(key)) }
                    if (type == "graphviz") {
                        var engine by remember { mutableStateOf(a.str("engine", "dot")) }
                        cn.lemonit.note.ui.components.Segmented(listOf("dot" to "dot", "neato" to "neato", "circo" to "circo", "twopi" to "twopi", "fdp" to "fdp"), engine, { engine = it; setAttrs(mapOf("engine" to it)) })
                        Spacer(Modifier.height(8.dp))
                    }
                    Field(v, { v = it }, singleLine = false, minLines = 8)
                    Spacer(Modifier.height(12.dp))
                    Btn(s["common.save"], {
                        onDismiss()
                        if (type == "chart") cn.lemonit.note.core.Json.parseOrNull(v)?.let { setAttrs(mapOf("data" to it)) } else setAttrs(mapOf(key to v))
                    }, Modifier.fillMaxWidth(), kind = BtnKind.Primary)
                }
                "codeBlock" -> {
                    var lang by remember { mutableStateOf(a.str("language")) }
                    Field(lang, { lang = it }, label = s["editor.language"], onDone = { onDismiss(); setAttrs(mapOf("language" to lang)) })
                    Spacer(Modifier.height(8.dp))
                    Row { for (l in listOf("kotlin", "go", "python", "javascript", "typescript", "sql", "bash", "json")) cn.lemonit.note.ui.components.Chip(l, modifier = Modifier.padding(end = 4.dp)) { onDismiss(); setAttrs(mapOf("language" to l)) } }
                    Spacer(Modifier.height(12.dp))
                    Btn(s["common.save"], { onDismiss(); setAttrs(mapOf("language" to lang)) }, Modifier.fillMaxWidth(), kind = BtnKind.Primary)
                }
                "bookmark", "embed" -> {
                    var url by remember { mutableStateOf(a.str("url")) }
                    Field(url, { url = it }, label = "URL", keyboard = androidx.compose.ui.text.input.KeyboardType.Uri)
                    Spacer(Modifier.height(12.dp))
                    Btn(s["common.save"], {
                        onDismiss()
                        scope.launch {
                            val extra = HashMap<String, Any?>()
                            extra["url"] = url.trim()
                            if (type == "bookmark") runCatching {
                                val u = editor.store.api.post("/api/unfurl", mapOf("url" to url.trim()))
                                extra["title"] = u.str("title")
                                extra["description"] = u.str("description")
                                extra["image"] = u.str("image")
                            }
                            editor.command("set_attrs", mapOf("attrs" to extra), sel)
                        }
                    }, Modifier.fillMaxWidth(), kind = BtnKind.Primary)
                }
                "image", "fileBlock", "video", "audio" -> {
                    if (type == "image") {
                        var caption by remember { mutableStateOf(a.str("title")) }
                        Field(caption, { caption = it }, label = s["editor.captionPlaceholder"], onDone = { setAttrs(mapOf("title" to caption)) })
                        Spacer(Modifier.height(8.dp))
                        Row {
                            for ((k, icon) in listOf("left" to "align-left", "center" to "align-center", "right" to "align-right")) IconBtn(icon, { setAttrs(mapOf("align" to k)) }, active = a.str("align", "center") == k)
                        }
                        Spacer(Modifier.height(8.dp))
                        Btn(s["common.save"], { onDismiss(); setAttrs(mapOf("title" to caption)) }, Modifier.fillMaxWidth(), kind = BtnKind.Primary)
                        Spacer(Modifier.height(8.dp))
                    }
                    Btn(s["android.editor.replace_file"], { onDismiss(); onUpload(sel, if (type == "image") "image/*" else if (type == "fileBlock") "*/*" else "$type/*") }, Modifier.fillMaxWidth(), icon = "upload")
                }
                else -> Faint(type)
            }
            Spacer(Modifier.height(8.dp))
            Btn(s["editor.deleteBlock"], { onDismiss(); scope.launch { editor.command("delete_blocks", emptyMap(), Sel.blocks(listOf(blockId))) } }, Modifier.fillMaxWidth(), kind = BtnKind.Ghost, icon = "trash")
            Spacer(Modifier.height(12.dp))
        }
    }
}

/** 链接输入（§11 set_link）。 */
@Composable
fun LinkDialog(editor: PageEditor, onDismiss: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val sel = editor.sel
    val cur = sel?.let { InlineCodec.linkAt(editor.leafRich(it.block, it.leaf), it.from) } ?: ""
    PromptDialog(s["editor.link"], cur, placeholder = s["editor.linkPlaceholder"], onDismiss = onDismiss) { href ->
        scope.launch { editor.command("set_link", mapOf("href" to href.trim()), sel) }
    }
}

@Suppress("unused")
private fun unusedCtx(c: Context) = c to LocalContext
