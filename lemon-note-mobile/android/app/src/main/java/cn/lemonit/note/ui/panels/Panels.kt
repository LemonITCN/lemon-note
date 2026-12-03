package cn.lemonit.note.ui.panels

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asArr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.int
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.PageMeta
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.editor.PageEditor
import cn.lemonit.note.editor.Sel
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Avatar
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.CheckBox
import cn.lemonit.note.ui.components.Chip
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.HLine
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.SectionLabel
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.database.pickDate
import cn.lemonit.note.ui.graph.GraphView
import cn.lemonit.note.ui.screens.PageIconView
import cn.lemonit.note.ui.screens.TopBar
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch

/**
 * 页面右侧面板（§13.3）：大纲 / 反向链接 / 出链 / 标签 / 局部图谱 / 评论 / 页面信息。
 * 平板常驻在页面右侧，手机上从底部弹出（§19.3）。
 */
@Composable
fun PagePanels(
    store: WorkspaceStore, pageId: String, editor: PageEditor?, tab: String, onTab: (String) -> Unit, onClose: () -> Unit,
    commentDraft: JObj?, onDraftUsed: () -> Unit,
) {
    val s = Ln.s
    val c = Ln.colors
    val tabs = listOf(
        "outline" to "toc", "backlinks" to "link", "outgoing" to "arrow-up-right", "tags" to "hash", "graph" to "graph", "comments" to "comment", "info" to "info",
    )
    Column(Modifier.fillMaxSize().background(c.bg)) {
        Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 6.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            for ((k, icon) in tabs) IconBtn(icon, { onTab(k) }, active = tab == k, size = 36.dp, iconSize = 18.dp)
            Spacer(Modifier.width(8.dp))
            IconBtn("close", onClose, size = 36.dp, iconSize = 16.dp)
        }
        Txt(s[if (tab == "comments") "comments.title" else "android.panel.$tab"], Modifier.padding(horizontal = 14.dp, vertical = 4.dp), weight = FontWeight.SemiBold)
        HLine()
        Box(Modifier.weight(1f).fillMaxWidth()) {
            when (tab) {
                "outline" -> OutlinePanel(editor)
                "backlinks", "outgoing" -> LinksPanel(store, pageId, tab)
                "tags" -> TagsPanel(store, editor)
                "graph" -> GraphView(store, pageId, local = true, modifier = Modifier.fillMaxSize())
                "comments" -> CommentsPanel(store, pageId, editor, commentDraft, onDraftUsed)
                else -> InfoPanel(store, pageId, editor)
            }
        }
    }
}

@Composable
private fun OutlinePanel(editor: PageEditor?) {
    val c = Ln.colors
    val ed = editor ?: return
    val heads = ed.blocks.filter { it.str("type") == "heading" || (it.str("type") == "toggle" && it.obj("attrs").int("level") > 0) }
    if (heads.isEmpty()) {
        Empty(Ln.s["android.panel.outline_empty"], "toc")
        return
    }
    val cur = ed.sel?.block
    LazyColumn {
        items(heads, key = { Doc.id(it) }) { h ->
            val lvl = h.obj("attrs").int("level", 1)
            val on = Doc.id(h) == cur
            Txt(
                Doc.plainText(h).ifEmpty { Ln.s["common.untitled"] },
                Modifier.fillMaxWidth().background(if (on) c.bgActive else Color.Transparent).clickable { ed.requestFocus(Sel.text(Doc.id(h), 0, 0)) }
                    .padding(start = (14 + (lvl - 1) * 14).dp, end = 14.dp, top = 8.dp, bottom = 8.dp),
                size = 14.sp, color = if (on) c.text else c.text2, maxLines = 2,
            )
        }
    }
}

/** 反向链接 / 出链 / 未链接提及（§13.2 GET /api/links/{page}）。 */
@Composable
private fun LinksPanel(store: WorkspaceStore, pageId: String, tab: String) {
    val s = Ln.s
    val nav = LocalNav.current
    var data by remember { mutableStateOf<JObj?>(null) }
    var err by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(pageId) {
        try {
            data = store.api.get("/api/links/$pageId")
        } catch (e: RpcException) {
            err = errorText(e, s)
        }
    }
    val d = data
    when {
        err != null -> Empty(err!!, "warning")
        d == null -> Box(Modifier.fillMaxWidth().padding(20.dp), contentAlignment = Alignment.Center) { Spinner() }
        else -> LazyColumn {
            val list = d.arr(if (tab == "backlinks") "backlinks" else "outgoing").map { it.asObj() }
            if (list.isEmpty()) item { Empty(s["android.panel.no_links"], "link") }
            items(list, key = { it.str("page") + it.str("kind") + it.str("target") }) { l ->
                // 反向链接：{page, title, icon, path, blocks}；出链：{kind, target, title, path, count}（§13.7.1）
                val kind = l.str("kind", "page")
                val pid = l.str("page").ifEmpty { if (kind == "page") l.str("target").substringBefore('#') else "" }
                Column(Modifier.fillMaxWidth().clickable {
                    when {
                        pid.isNotEmpty() -> nav.push(Route.Page(pid))
                        kind == "tag" -> nav.push(Route.Tag(l.str("target")))
                    }
                }.padding(horizontal = 14.dp, vertical = 8.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        if (kind == "page") PageIconView(l.str("icon").ifEmpty { store.pages[pid]?.icon }, "page", 16.dp)
                        else LnIcon(if (kind == "tag") "hash" else if (kind == "file") "paperclip" else "link", 16.dp, Ln.colors.text3)
                        Spacer(Modifier.width(6.dp))
                        Txt(l.str("title").ifEmpty { store.pages[pid]?.title ?: l.str("target").ifEmpty { s["common.untitled"] } }, weight = FontWeight.Medium, size = 14.sp, maxLines = 1,
                            color = if (kind == "unresolved") Ln.colors.text3 else Ln.colors.text)
                        if (l.long("count") > 1) Faint("  ×" + l.long("count"), size = 12.sp)
                    }
                    if (l.str("path").isNotEmpty()) Faint(l.str("path"), size = 11.sp, maxLines = 1)
                    for (b in l.arr("blocks").take(3)) Txt(b.asObj().str("snippet"), Modifier.padding(top = 3.dp, start = 22.dp), size = 13.sp, color = Ln.colors.text2, maxLines = 3)
                }
            }
            if (tab == "backlinks") {
                val un = d.arr("unlinked").map { it.asObj() }
                if (un.isNotEmpty()) {
                    item { SectionLabel(s["android.panel.unlinked"]) }
                    items(un, key = { "u" + it.str("page") + it.str("block") }) { u ->
                        ListRow(store.pages[u.str("page")]?.title ?: s["common.untitled"], subtitle = u.str("snippet")) { nav.push(Route.Page(u.str("page"), u.str("block"))) }
                    }
                }
            }
        }
    }
}

/** 正文里的标签（§13.2）与属性 tags；点击打开标签页。 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun TagsPanel(store: WorkspaceStore, editor: PageEditor?) {
    val nav = LocalNav.current
    val re = Regex("""(?:^|\s)#([^\s#.,;:!?，。；：！？、()（）\[\]{}"'`]+)""")
    val tags = remember(editor?.blocks?.toList()) {
        editor?.blocks?.flatMap { b -> re.findAll(Doc.plainText(b)).map { it.groupValues[1] }.filter { t -> !t.all(Char::isDigit) }.toList() }?.distinct() ?: emptyList()
    }
    var all by remember { mutableStateOf<List<JObj>>(emptyList()) }
    LaunchedEffect(store.currentSpaceId) {
        all = try {
            store.api.get("/api/tags", mapOf("space" to store.currentSpaceId)).arr("tags").map { it.asObj() }
        } catch (_: RpcException) {
            emptyList()
        }
    }
    Column(Modifier.padding(14.dp)) {
        if (tags.isEmpty()) Faint(Ln.s["android.panel.no_tags"])
        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            for (t in tags) Chip("#$t") { nav.push(Route.Tag(t)) }
        }
        if (all.isNotEmpty()) {
            Spacer(Modifier.height(16.dp))
            SectionLabel(Ln.s["android.panel.all_tags"], Modifier.padding(start = 0.dp))
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                for (t in flattenTags(all)) Chip("#${t.first} ${t.second}", bg = Ln.colors.bgSunken) { nav.push(Route.Tag(t.first)) }
            }
        }
    }
}

private fun flattenTags(list: List<JObj>, prefix: String = ""): List<Pair<String, Long>> = list.flatMap { t ->
    val full = t.str("tag").ifEmpty { val name = t.str("name"); if (prefix.isEmpty()) name else "$prefix/$name" }
    listOf(full to t.long("count")) + flattenTags(t.arr("children").map { it.asObj() }, full)
}

/** 页面信息（§13.3，同 Obsidian 字数统计）。 */
@Composable
private fun InfoPanel(store: WorkspaceStore, pageId: String, editor: PageEditor?) {
    val s = Ln.s
    val meta = store.pages[pageId]
    val text = editor?.blocks?.joinToString("\n") { Doc.plainText(it) } ?: ""
    val cjk = text.count { it.code in 0x4E00..0x9FFF || it.code in 0x3040..0x30FF || it.code in 0xAC00..0xD7AF }
    val words = cjk + Regex("""[A-Za-z0-9_'-]+""").findAll(text).count()
    val chars = text.count { !it.isWhitespace() }
    Column(Modifier.padding(14.dp)) {
        InfoRow(s["android.info.words"], words.toString())
        InfoRow(s["android.info.chars"], chars.toString())
        InfoRow(s["android.info.blocks"], (editor?.blocks?.size ?: 0).toString())
        if (meta != null) {
            InfoRow(s["android.info.created"], Time.date(meta.createdAt, true) + " · " + store.userName(meta.createdBy))
            InfoRow(s["android.info.updated"], Time.date(meta.updatedAt, true) + " · " + store.userName(meta.updatedBy))
        }
    }
}

@Composable
private fun InfoRow(k: String, v: String) {
    Row(Modifier.fillMaxWidth().padding(vertical = 6.dp)) {
        Txt(k, Modifier.width(110.dp), color = Ln.colors.text2, size = 14.sp)
        Txt(v, size = 14.sp)
    }
}

/**
 * 评论（与网页版 CommentsPanel 一致）：段落批注与页面讨论、回复、编辑删除、解决与重新打开。
 * 新建批注线程后给选中文字打上 comment 标记（§11 set_mark）。
 */
@Composable
fun CommentsPanel(store: WorkspaceStore, pageId: String, editor: PageEditor?, draft: JObj?, onDraftUsed: () -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    var threads by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var canComment by remember { mutableStateOf(false) }
    var canModerate by remember { mutableStateOf(false) }
    var showResolved by remember { mutableStateOf(false) }
    var body by remember { mutableStateOf("") }
    var replies by remember { mutableStateOf(mapOf<String, String>()) }
    var editing by remember { mutableStateOf<JObj?>(null) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    suspend fun load() {
        try {
            val r = store.api.get("/api/pages/$pageId/comments", mapOf("resolved" to 1))
            threads = r.arr("threads").map { it.asObj() }
            canComment = r.bool("can_comment")
            canModerate = r.bool("can_moderate")
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }
    fun run(block: suspend () -> Unit) = scope.launch {
        try {
            block()
            load()
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }
    LaunchedEffect(pageId) {
        load()
        store.realtime.collect { if (it.type == "comments" && it.data.str("page_id") == pageId) load() }
    }
    val visible = threads.filter { showResolved || it.long("resolved_at") == 0L }
    Column(Modifier.fillMaxSize()) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Faint("${visible.size}", Modifier.weight(1f))
            Txt(s["comments.showResolved"], size = 13.sp, color = c.text2)
            Spacer(Modifier.width(6.dp))
            cn.lemonit.note.ui.components.LnSwitch(showResolved, { showResolved = it })
        }
        LazyColumn(Modifier.weight(1f)) {
            if (visible.isEmpty()) item { Empty(s["comments.empty"], "comment") }
            items(visible, key = { it.str("id") }) { th ->
                val resolved = th.long("resolved_at") > 0
                Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp).clip(RoundedCornerShape(8.dp)).background(c.bgSoft).padding(10.dp)) {
                    if (th.str("anchor").isNotEmpty()) Row(Modifier.clickable {
                        if (th.str("block_id").isNotEmpty()) editor?.requestFocus(Sel.text(th.str("block_id"), 0, 0))
                    }) {
                        Box(Modifier.width(3.dp).height(18.dp).background(c.named["c-yellow"] ?: c.warning))
                        Spacer(Modifier.width(6.dp))
                        Txt(th.str("anchor"), size = 13.sp, color = c.text2, maxLines = 2)
                    } else Faint(s["comments.pageComment"], size = 12.sp)
                    for (cm in th.arr("comments").map { it.asObj() }) {
                        Row(Modifier.padding(top = 8.dp)) {
                            Avatar(store.userName(cm.str("created_by")), 22.dp)
                            Spacer(Modifier.width(8.dp))
                            Column(Modifier.weight(1f)) {
                                Row {
                                    Txt(store.userName(cm.str("created_by")), size = 13.sp, weight = FontWeight.Medium)
                                    Spacer(Modifier.width(6.dp))
                                    Faint(Time.relative(cm.long("created_at"), s.isZh) + if (cm.long("updated_at") > cm.long("created_at")) " · " + s["comments.edited"] else "", size = 11.sp)
                                }
                                Txt(cm.str("body"), size = 14.sp)
                            }
                            if (cm.str("created_by") == store.me?.id || canModerate) IconBtn("more-v", { editing = cm }, size = 28.dp, iconSize = 14.dp)
                        }
                    }
                    if (resolved) Faint(s.t("comments.resolvedBy", "name" to store.userName(th.str("resolved_by"))), Modifier.padding(top = 6.dp), size = 12.sp)
                    if (canComment) Row(Modifier.padding(top = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                        Field(replies[th.str("id")] ?: "", { replies = replies + (th.str("id") to it) }, Modifier.weight(1f), placeholder = s["comments.reply"])
                        IconBtn("send", {
                            val txt = replies[th.str("id")]?.trim().orEmpty()
                            if (txt.isNotEmpty()) run {
                                store.api.post("/api/pages/$pageId/comments", mapOf("thread_id" to th.str("id"), "body" to txt))
                                replies = replies - th.str("id")
                            }
                        }, size = 36.dp)
                        IconBtn(if (resolved) "refresh" else "check", { run { store.api.post("/api/comment-threads/${th.str("id")}/resolve", mapOf("resolved" to !resolved)) } }, size = 36.dp)
                    }
                }
            }
        }
        if (canComment) {
            HLine()
            Column(Modifier.padding(12.dp)) {
                draft?.let { Txt(s["editor.comment"] + "：" + it.str("quote"), size = 12.sp, color = c.text2, maxLines = 2) }
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Field(body, { body = it }, Modifier.weight(1f), placeholder = if (draft != null) s["comments.placeholder"] else s["comments.addPage"], singleLine = false)
                    IconBtn("send", {
                        val txt = body.trim()
                        if (txt.isEmpty()) return@IconBtn
                        val d = draft
                        run {
                            if (d != null) {
                                val r = store.api.post("/api/pages/$pageId/comments", mapOf("block_id" to d.str("block"), "anchor" to d.str("quote"), "body" to txt))
                                val tid = r.obj("thread").str("id")
                                val from = d.int("from")
                                val to = d.int("to")
                                if (tid.isNotEmpty() && to > from && editor != null) editor.command(
                                    "set_mark", mapOf("mark" to "comment", "attrs" to mapOf("threadId" to tid)), Sel.text(d.str("block"), d.int("leaf"), from, to),
                                )
                                onDraftUsed()
                            } else store.api.post("/api/pages/$pageId/comments", mapOf("body" to txt))
                            body = ""
                        }
                    })
                }
            }
        }
    }
    editing?.let { cm ->
        ActionSheet(
            listOf(
                MenuItem(s["common.edit"], "edit") { editing = cm + ("_edit" to true) },
                MenuItem(s["common.delete"], "trash", danger = true) {
                    confirm = ConfirmRequest(s["comments.deleteTitle"], cm.str("body").take(80), s["common.delete"], true) { run { store.api.del("/api/comments/${cm.str("id")}") } }
                },
            ),
            { if (editing?.bool("_edit") != true) editing = null },
        )
        if (cm.bool("_edit")) PromptDialog(s["common.edit"], cm.str("body"), onDismiss = { editing = null }) { v ->
            run { store.api.patch("/api/comments/${cm.str("id")}", mapOf("body" to v)) }
        }
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

/**
 * 页面属性（§13.1）：显示在标题下方，可增删改、改类型；tags 与 aliases 是保留键。
 * 存储格式 {键: {type, value}}，经 PATCH /api/pages/{id} {props} 整体保存。
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun PageProps(store: WorkspaceStore, pageId: String, props: JObj, editable: Boolean, onSave: (Map<String, Any?>) -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val ctx = LocalContext.current
    var adding by remember { mutableStateOf(false) }
    var editKey by remember { mutableStateOf<String?>(null) }
    var typePick by remember { mutableStateOf<String?>(null) }
    if (props.isEmpty() && !editable) return
    val types = listOf("text", "list", "number", "checkbox", "date", "datetime", "tags", "aliases")
    fun save(k: String, v: Map<String, Any?>?) {
        val next = LinkedHashMap(props)
        if (v == null) next.remove(k) else next[k] = v
        onSave(next)
    }
    Column(Modifier.fillMaxWidth().padding(bottom = 4.dp)) {
        for ((k, raw) in props) {
            val p = raw.asObj()
            val type = p.str("type", "text")
            val v = p["value"]
            Row(Modifier.fillMaxWidth().heightIn(min = 34.dp).clickable(enabled = editable) {
                when (type) {
                    "checkbox" -> save(k, mapOf("type" to type, "value" to (v != true)))
                    "date", "datetime" -> pickDate(ctx, v.asStr()) { d -> save(k, mapOf("type" to type, "value" to d)) }
                    else -> editKey = k
                }
            }.padding(vertical = 5.dp), verticalAlignment = Alignment.CenterVertically) {
                Row(Modifier.width(120.dp).clickable(enabled = editable) { typePick = k }, verticalAlignment = Alignment.CenterVertically) {
                    LnIcon(propIcon(type), 15.dp, c.text3)
                    Spacer(Modifier.width(6.dp))
                    Txt(k, size = 14.sp, color = c.text2, maxLines = 1)
                }
                Box(Modifier.weight(1f)) {
                    when (type) {
                        "checkbox" -> CheckBox(v == true, null, 16.dp)
                        "tags", "aliases", "list" -> FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            for (x in v.asArr()) Chip(if (type == "tags") "#" + x.asStr() else x.asStr())
                        }
                        else -> Txt(v.asStr().ifEmpty { s["common.none"] }, size = 14.sp, color = if (v.asStr().isEmpty()) c.text3 else c.text)
                    }
                }
            }
        }
        if (editable) Row(Modifier.clickable { adding = true }.padding(vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            LnIcon("plus", 15.dp, c.text3)
            Spacer(Modifier.width(6.dp))
            Txt(s["android.props.add"], size = 14.sp, color = c.text3)
        }
    }
    if (adding) PromptDialog(s["android.props.add"], placeholder = s["common.name"], onDismiss = { adding = false }) { k ->
        val key = k.trim()
        if (key.isNotEmpty() && !props.containsKey(key)) save(key, mapOf("type" to if (key == "tags" || key == "aliases") key else "text", "value" to if (key == "tags" || key == "aliases") emptyList<String>() else ""))
    }
    editKey?.let { k ->
        val p = props[k].asObj()
        val type = p.str("type", "text")
        val listy = type == "tags" || type == "aliases" || type == "list"
        val init = if (listy) p["value"].asArr().joinToString(", ") { it.asStr() } else p["value"].asStr()
        PromptDialog(k, init, placeholder = if (listy) s["android.props.list_hint"] else "", onDismiss = { editKey = null }) { v ->
            val value: Any? = when {
                listy -> v.split(',', '，').map { it.trim().removePrefix("#") }.filter { it.isNotEmpty() }
                type == "number" -> v.trim().toDoubleOrNull()
                else -> v
            }
            save(k, mapOf("type" to type, "value" to value))
        }
    }
    typePick?.let { k ->
        ActionSheet(
            types.map { t -> MenuItem(s["android.props.type.$t"], propIcon(t), checked = props[k].asObj().str("type") == t) { save(k, mapOf("type" to t, "value" to props[k].asObj()["value"])) } } +
                MenuItem(separator = true) + MenuItem(s["common.delete"], "trash", danger = true) { save(k, null) },
            { typePick = null }, k,
        )
    }
    @Suppress("UNUSED_EXPRESSION") pageId to store
}

private fun propIcon(t: String) = when (t) {
    "number" -> "number"
    "checkbox" -> "checkbox"
    "date", "datetime" -> "calendar"
    "tags" -> "hash"
    "aliases" -> "link"
    "list" -> "list"
    else -> "text"
}

/** 标签页（§13.2 GET /api/tags/{tag}/pages）。 */
@Composable
fun TagScreen(store: WorkspaceStore, tag: String) {
    val s = Ln.s
    val nav = LocalNav.current
    var pages by remember { mutableStateOf<List<PageMeta>?>(null) }
    LaunchedEffect(tag) {
        pages = try {
            store.api.get("/api/tags/pages", mapOf("tag" to tag, "space" to store.currentSpaceId)).let { r ->
                r.arr("pages").map { val o = it.asObj(); PageMeta.from((o["meta"] ?: o).asObj()) }
            }
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s)); emptyList()
        }
    }
    Column(Modifier.fillMaxSize()) {
        TopBar("#$tag", { nav.pop() })
        val list = pages
        if (list == null) Box(Modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) { Spinner() }
        else if (list.isEmpty()) Empty(s["android.panel.no_links"], "hash")
        else LazyColumn {
            items(list, key = { it.id }) { p ->
                ListRow(p.title.ifEmpty { s["common.untitled"] }, leading = { PageIconView(p.icon, p.kind, 20.dp) }, subtitle = Time.relative(p.updatedAt, s.isZh)) { nav.push(Route.Page(p.id)) }
            }
        }
    }
}
