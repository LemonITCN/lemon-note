package cn.lemonit.note.ui.page

import android.util.Base64
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asObjOrNull
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.BlockDoc
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.data.roleAtLeast
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.agent.ChatRefs
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Avatar
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.Chip
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.HLine
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.LnSwitch
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.SectionLabel
import cn.lemonit.note.ui.components.Segmented
import cn.lemonit.note.ui.components.Sheet
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.screens.copyText
import cn.lemonit.note.ui.screens.pageLink
import cn.lemonit.note.ui.theme.COLOR_NAMES
import cn.lemonit.note.ui.theme.Ln
import cn.lemonit.note.ui.theme.LocalIcons
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** 页面「更多」菜单（与网页版 PageView 的 moreMenu 一致，加上 Obsidian 面板入口）。 */
@Composable
fun PageMoreSheet(
    store: WorkspaceStore, id: String, page: JObj, flags: JObj, role: String, canEdit: Boolean,
    onDismiss: () -> Unit, onFlag: (String, Any?) -> Unit, onOpen: (String) -> Unit,
) {
    val s = Ln.s
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    val nav = LocalNav.current
    val fav = store.isFavorite(id)
    val items = buildList {
        add(MenuItem(s["page.fullWidth"], "full-width", checked = flags.bool("full_width")) { onFlag("full_width", !flags.bool("full_width")) })
        add(MenuItem(s["page.smallText"], "small-text", checked = flags.bool("small_text")) { onFlag("small_text", !flags.bool("small_text")) })
        add(MenuItem(s["page.font"], heading = true))
        for ((k, label) in listOf("default" to "page.fontDefault", "serif" to "page.fontSerif", "mono" to "page.fontMono")) {
            add(MenuItem(s[label], "font", checked = flags.str("font", "default").ifEmpty { "default" } == k) { onFlag("font", k) })
        }
        add(MenuItem(separator = true))
        add(MenuItem(if (fav) s["page.unfavorite"] else s["page.favorite"], if (fav) "star-filled" else "star") { scope.launch { runCatching { store.setFavorite(id, !fav) } } })
        add(MenuItem(s["page.share"], "share") { onOpen("share") })
        add(MenuItem(s["comments.title"], "comment") { onOpen("comments") })
        add(MenuItem(s["page.history"], "history") { onOpen("history") })
        add(MenuItem(s["android.panel.outline"], "toc") { onOpen("outline") })
        add(MenuItem(s["android.panel.backlinks"], "link") { onOpen("backlinks") })
        add(MenuItem(s["android.panel.outgoing"], "arrow-up-right") { onOpen("outgoing") })
        add(MenuItem(s["android.panel.tags"], "hash") { onOpen("tags") })
        add(MenuItem(s["android.panel.graph"], "graph") { onOpen("graph") })
        add(MenuItem(s["android.panel.info"], "info") { onOpen("info") })
        add(MenuItem(s["editor.addToChat"], "assistant") {
            ChatRefs.add(mapOf("kind" to if (page.str("kind") == "database") "database" else "page", "id" to id, "title" to page.str("title"), "icon" to page.str("icon")))
            Toasts.ok(s["android.agent.added"])
        })
        add(MenuItem(s["page.copyLink"], "link") { copyText(ctx, pageLink(store, id)); Toasts.ok(s["common.copied"]) })
        add(MenuItem(s["io.export"], "download") { onOpen("export") })
        if (canEdit) add(MenuItem(s["android.templates.insert"], "template") { onOpen("template") })
        add(MenuItem(s["android.cmd.title"], "terminal") { onOpen("command") })
        add(MenuItem(
            if (flags.bool("locked")) s["page.unlock"] else s["page.lock"], if (flags.bool("locked")) "unlock" else "lock",
            disabled = !roleAtLeast(role, "editor"),
        ) { onFlag("locked", !flags.bool("locked")) })
        if (canEdit) {
            add(MenuItem(s["page.duplicate"], "duplicate") {
                scope.launch {
                    try {
                        nav.push(cn.lemonit.note.ui.Route.Page(store.duplicatePage(id).id))
                    } catch (e: RpcException) {
                        Toasts.error(errorText(e, s))
                    }
                }
            })
            add(MenuItem(s["page.moveTo"], "move") { onOpen("move") })
            add(MenuItem(separator = true))
            add(MenuItem(s["page.moveToTrash"], "trash", danger = true) { onOpen("trash") })
        }
        add(MenuItem(separator = true))
        add(MenuItem(s["page.lastEdited"] + " " + Time.relative(page.long("updated_at"), s.isZh) + " · " + store.userName(page.str("updated_by")), disabled = true))
    }
    ActionSheet(items, onDismiss)
}

/** 图标：输入字符或表情、选一个自绘图标（可带颜色）、上传图片、移除。 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun IconPickerSheet(canRemove: Boolean, onDismiss: () -> Unit, onPick: (String) -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    var text by remember { mutableStateOf("") }
    var color by remember { mutableStateOf("") }
    val names = LocalIcons.current.icons.keys.sorted()
    Sheet(onDismiss, s["page.addIcon"], fullHeight = true) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Field(text, { text = it.take(4) }, Modifier.weight(1f), placeholder = s["android.icon.text"])
                Spacer(Modifier.width(8.dp))
                Btn(s["common.ok"], { if (text.isNotBlank()) { onDismiss(); onPick(text.trim()) } }, kind = BtnKind.Primary, small = true)
            }
            Spacer(Modifier.height(10.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Box(Modifier.size(22.dp).clip(RoundedCornerShape(11.dp)).background(c.text2).clickable { color = "" })
                for (n in COLOR_NAMES) Box(Modifier.size(22.dp).clip(RoundedCornerShape(11.dp)).background(c.textColor(n) ?: c.text).clickable { color = n })
            }
            Spacer(Modifier.height(10.dp))
            FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                for (n in names) Box(
                    Modifier.size(40.dp).clip(RoundedCornerShape(6.dp)).clickable {
                        onDismiss()
                        onPick("icon:$n" + if (color.isNotEmpty()) "/$color" else "")
                    },
                    contentAlignment = Alignment.Center,
                ) { LnIcon(n, 22.dp, c.textColor(color) ?: c.text2) }
            }
            if (canRemove) {
                Spacer(Modifier.height(12.dp))
                Btn(s["common.remove"], { onDismiss(); onPick("") }, Modifier.fillMaxWidth(), kind = BtnKind.Ghost, icon = "trash")
            }
            Spacer(Modifier.height(16.dp))
        }
    }
}

/** 分享（与网页版 ShareDialog 一致）：邀请用户与角色、发布到网页（口令、有效期、包含子页面、允许收录、重置链接）。 */
@Composable
fun ShareSheet(store: WorkspaceStore, pageId: String, title: String, onDismiss: () -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    var tab by remember { mutableStateOf("invite") }
    var data by remember { mutableStateOf<JObj?>(null) }
    var q by remember { mutableStateOf("") }
    var pickRole by remember { mutableStateOf("editor") }
    var pw by remember { mutableStateOf("") }
    var rolePick by remember { mutableStateOf<String?>(null) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    val base = "/api/pages/$pageId/sharing"
    suspend fun load() {
        try {
            data = store.api.get(base)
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
    LaunchedEffect(pageId) { load() }
    val d = data
    val manage = d?.bool("can_manage") == true
    Sheet(onDismiss, s["share.title"], fullHeight = true) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            Segmented(listOf("invite" to s["share.invite"], "publish" to s["share.publish"]), tab, { tab = it })
            Spacer(Modifier.height(12.dp))
            if (d == null) Box(Modifier.fillMaxWidth().padding(20.dp), contentAlignment = Alignment.Center) { Spinner() }
            else if (tab == "invite") {
                if (manage) {
                    Field(q, { q = it }, placeholder = s["share.invitePh"], leadingIcon = "search")
                    val existing = d.arr("users").map { it.asObj().obj("user").str("id") }.toSet()
                    val matches = if (q.isBlank()) emptyList() else store.users.values.filter { it.id !in existing && (it.name.contains(q, true) || it.username.contains(q, true)) }.take(6)
                    for (u in matches) ListRow(u.name, subtitle = u.username, leading = { Avatar(u.name, 26.dp) }, trailing = {
                        Chip(s["share.roles.$pickRole"]) { rolePick = "new" }
                        Spacer(Modifier.width(6.dp))
                        Btn(s["share.inviteBtn"], { run { store.api.put("$base/users/${u.id}", mapOf("role" to pickRole)); q = "" } }, small = true, kind = BtnKind.Primary)
                    })
                } else Faint(s["share.noManage"])
                Spacer(Modifier.height(8.dp))
                val sp = d.obj("space")
                ListRow(sp.str("name"), subtitle = if (sp.str("kind") == "personal") s["share.onlyYou"] else s.t("share.spaceMembers", "n" to sp.long("members")), icon = "users")
                for (u in d.arr("users").map { it.asObj() }) {
                    val user = u.obj("user")
                    val inherited = u.bool("inherited")
                    ListRow(
                        user.str("display_name").ifEmpty { user.str("username") } + if (user.str("id") == store.me?.id) s["share.you"] else "",
                        subtitle = if (inherited) s.t("share.inheritedFrom", "page" to u.str("page_title")) else null,
                        leading = { Avatar(user.str("display_name").ifEmpty { user.str("username") }, 26.dp) },
                        trailing = {
                            Chip(s["share.roles.${u.str("role")}"]) { if (manage && !inherited) rolePick = user.str("id") }
                        },
                    ) {
                        if (!inherited && (manage || user.str("id") == store.me?.id)) confirm = ConfirmRequest(
                            if (user.str("id") == store.me?.id) s["share.leave"] else s["share.removeAccess"], user.str("display_name"), s["common.remove"], true,
                        ) { run { store.api.del("$base/users/${user.str("id")}") } }
                    }
                }
            } else {
                val pub = d.obj("public")
                if (!d.bool("public_enabled", true)) Faint(s["share.disabledByAdmin"])
                else if (pub.isEmpty()) {
                    d.arr("inherited_public").firstOrNull()?.asObj()?.let { Faint(s.t("share.inheritedPublic", "page" to it.str("page_title"))) }
                    Txt(s["share.publishTitle"], weight = FontWeight.Medium)
                    Faint(s["share.publishTip"], size = 13.sp)
                    Spacer(Modifier.height(12.dp))
                    if (manage) Btn(s["share.publishBtn"], { run { store.api.put("$base/public", emptyMap<String, Any?>()) } }, Modifier.fillMaxWidth(), kind = BtnKind.Primary)
                } else {
                    val url = store.ws.url.trimEnd('/') + pub.str("path")
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Chip(if (pub.bool("expired")) s["share.expired"] else s["share.live"], bg = if (pub.bool("expired")) c.dangerBg else c.accentSoft)
                        Spacer(Modifier.width(8.dp))
                        Txt(url, Modifier.weight(1f), size = 12.sp, color = c.text2, maxLines = 2)
                    }
                    Spacer(Modifier.height(8.dp))
                    Btn(s["share.copyLink"], { copyText(ctx, url); Toasts.ok(s["common.copied"]) }, Modifier.fillMaxWidth(), icon = "link")
                    Spacer(Modifier.height(8.dp))
                    ToggleRow(s["share.includeChildren"], pub.bool("include_children"), manage) { v -> run { store.api.put("$base/public", mapOf("include_children" to v)) } }
                    ToggleRow(s["share.allowIndex"], pub.bool("allow_index"), manage && !pub.bool("has_password")) { v -> run { store.api.put("$base/public", mapOf("allow_index" to v)) } }
                    SectionLabel(s["share.password"] + " · " + (if (pub.bool("has_password")) s["share.passwordSet"] else s["share.passwordNone"]))
                    if (manage) Row(verticalAlignment = Alignment.CenterVertically) {
                        Field(pw, { pw = it }, Modifier.weight(1f), password = true, placeholder = s["share.passwordPh"])
                        Spacer(Modifier.width(6.dp))
                        Btn(s["share.setPassword"], {
                            if (pw.length < 4) Toasts.error(s["share.passwordShort"]) else run { store.api.put("$base/public", mapOf("password" to pw)); pw = "" }
                        }, small = true)
                        if (pub.bool("has_password")) Btn(s["common.remove"], { run { store.api.put("$base/public", mapOf("password" to "")) } }, small = true, kind = BtnKind.Ghost)
                    }
                    SectionLabel(s["share.expiry"])
                    if (manage) Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Chip(s["share.never"]) { run { store.api.put("$base/public", mapOf("set_expiry" to true, "expires_at" to null)) } }
                        for (n in listOf(1, 7, 30)) Chip(s.t("share.days", "n" to n)) {
                            run { store.api.put("$base/public", mapOf("set_expiry" to true, "expires_at" to System.currentTimeMillis() + n * 86_400_000L)) }
                        }
                    }
                    pub.long("expires_at").takeIf { it > 0 }?.let { Faint(Time.date(it, true), Modifier.padding(top = 4.dp)) }
                    Spacer(Modifier.height(12.dp))
                    if (manage) Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Btn(s["share.rotate"], { run { store.api.post("$base/public/rotate") } }, Modifier.weight(1f))
                        Btn(s["share.unpublish"], {
                            confirm = ConfirmRequest(s["share.unpublish"], s["share.unpublishMsg"], s["share.unpublish"], true) { run { store.api.del("$base/public") } }
                        }, Modifier.weight(1f), kind = BtnKind.Danger)
                    }
                }
            }
            Spacer(Modifier.height(20.dp))
        }
    }
    rolePick?.let { who ->
        ActionSheet(listOf("admin", "editor", "commenter", "viewer").map { r ->
            MenuItem(s["share.roles.$r"]) {
                if (who == "new") pickRole = r else run { store.api.put("$base/users/$who", mapOf("role" to r)) }
            }
        }, { rolePick = null })
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
    @Suppress("UNUSED_EXPRESSION") title
}

@Composable
private fun ToggleRow(label: String, on: Boolean, enabled: Boolean, onChange: (Boolean) -> Unit) {
    Row(Modifier.fillMaxWidth().padding(vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
        Txt(label, Modifier.weight(1f))
        LnSwitch(on, onChange, enabled)
    }
}

/** 历史版本（与网页版 HistoryPanel 一致）：列表、预览、恢复。 */
@Composable
fun HistorySheet(store: WorkspaceStore, pageId: String, canEdit: Boolean, onDismiss: () -> Unit, onRestored: () -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    var versions by remember { mutableStateOf<List<JObj>?>(null) }
    var sel by remember { mutableStateOf<String?>(null) }
    var preview by remember { mutableStateOf<JObj?>(null) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    LaunchedEffect(pageId) {
        versions = try {
            store.api.get("/api/pages/$pageId/versions").arr("versions").map { it.asObj() }
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s)); emptyList()
        }
        versions?.firstOrNull()?.let { sel = it.str("id") }
    }
    LaunchedEffect(sel) {
        val v = sel ?: return@LaunchedEffect
        preview = null
        preview = try {
            store.api.get("/api/pages/$pageId/versions/$v")
        } catch (_: RpcException) {
            null
        }
    }
    Sheet(onDismiss, s["history.title"], fullHeight = true, scroll = false) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            val list = versions
            if (list == null) Spinner()
            else if (list.isEmpty()) Empty(s["history.empty"], "history")
            else {
                Row(Modifier.fillMaxWidth().height(56.dp)) {
                    androidx.compose.foundation.lazy.LazyRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        items(list.size) { i ->
                            val v = list[i]
                            val on = v.str("id") == sel
                            Column(
                                Modifier.clip(RoundedCornerShape(6.dp)).background(if (on) c.accentSoft else c.bgSunken).clickable { sel = v.str("id") }.padding(horizontal = 10.dp, vertical = 6.dp),
                            ) {
                                Txt(Time.date(v.long("created_at"), true), size = 13.sp, weight = FontWeight.Medium)
                                Faint(s["history.reasons." + v.str("reason")] + " · " + store.userName(v.str("created_by")), size = 11.sp)
                            }
                        }
                    }
                }
                HLine()
                Column(Modifier.weight(1f, fill = false).padding(vertical = 8.dp).verticalScroll(rememberScrollState())) {
                    val p = preview
                    if (p == null) Spinner()
                    else {
                        val blocks = p.arr("blocks").map { BlockDoc.from(it.asObj()) }.sortedBy { it.position }
                        Txt(p.obj("page").str("title").ifEmpty { p.str("title") }, size = 22.sp, weight = FontWeight.Bold)
                        Spacer(Modifier.height(8.dp))
                        for (b in blocks) DocPreviewBlock(b.data)
                    }
                }
                if (canEdit && sel != null) Btn(s["history.restore"], {
                    confirm = ConfirmRequest(s["history.restore"], "", s["history.restore"]) {
                        scope.launch {
                            try {
                                store.api.post("/api/pages/$pageId/versions/$sel/restore")
                                Toasts.ok(s["history.restored"])
                                onDismiss()
                                onRestored()
                            } catch (e: RpcException) {
                                Toasts.error(errorText(e, s))
                            }
                        }
                    }
                }, Modifier.fillMaxWidth().padding(bottom = 12.dp), kind = BtnKind.Primary)
            }
        }
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

/** 只读预览一个块（历史版本、页面预览用）：按叶子显示文字与原子块的类型。 */
@Composable
fun DocPreviewBlock(b: JObj) {
    val c = Ln.colors
    for (r in Doc.rows(b)) {
        if (r.hidden) continue
        val text = if (r.isText) Doc.leafText(r.node).replace(Doc.OBJ.toString(), "·") else "[" + r.type + "]"
        val size = when (r.node.obj("attrs")["level"]) {
            1L -> 22.sp
            2L -> 19.sp
            3L -> 17.sp
            else -> 15.sp
        }
        val prefix = when (r.marker) {
            Doc.MarkerKind.Bullet -> "•  "
            Doc.MarkerKind.Number -> "${r.markerNumber}.  "
            Doc.MarkerKind.Task -> if (r.checked) "[x]  " else "[ ]  "
            Doc.MarkerKind.Toggle -> "▸  "
            else -> ""
        }
        Txt(prefix + text, Modifier.padding(start = (r.indent * 18).dp, top = 2.dp, bottom = 2.dp), size = size,
            color = if (r.isText) c.text else c.text3, weight = if (r.type == "heading") FontWeight.SemiBold else FontWeight.Normal)
    }
}

/** 导出 Markdown / HTML（含子页面时是 zip），保存到用户选的位置。 */
@Composable
fun ExportSheet(store: WorkspaceStore, pageId: String, hasChildren: Boolean, onDismiss: () -> Unit) {
    val s = Ln.s
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    var format by remember { mutableStateOf("md") }
    var children by remember { mutableStateOf(hasChildren) }
    var busy by remember { mutableStateOf(false) }
    var bytes by remember { mutableStateOf<ByteArray?>(null) }
    val save = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("*/*")) { uri ->
        val b = bytes ?: return@rememberLauncherForActivityResult
        if (uri != null) scope.launch {
            withContext(Dispatchers.IO) { ctx.contentResolver.openOutputStream(uri)?.use { it.write(b) } }
            Toasts.ok(s["common.saved"])
        }
        bytes = null
        onDismiss()
    }
    Sheet(onDismiss, s["io.exportTitle"]) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            Segmented(listOf("md" to "Markdown", "html" to "HTML"), format, { format = it })
            if (hasChildren) ToggleRow(s["android.export.children"], children, true) { children = it }
            Spacer(Modifier.height(12.dp))
            Btn(s["io.export"], {
                busy = true
                scope.launch {
                    try {
                        val r = LemonCore.obj(
                            "api",
                            mapOf("ws" to store.ws.id, "method" to "GET", "path" to "/api/pages/$pageId/export", "query" to mapOf("format" to format, "children" to if (children) 1 else 0), "via" to "server"),
                        )
                        val body = r["body"]
                        val b64 = body.asObjOrNull()?.str("\$base64")
                        val text = body.asObjOrNull()?.str("\$text")
                        bytes = when {
                            !b64.isNullOrEmpty() -> Base64.decode(b64, Base64.DEFAULT)
                            text != null -> text.toByteArray()
                            body is String -> body.toByteArray()
                            else -> cn.lemonit.note.core.Json.stringify(body).toByteArray()
                        }
                        val cd = r.obj("headers").str("content-disposition")
                        val name = Regex("filename\\*?=(?:UTF-8'')?\"?([^\";]+)").find(cd)?.groupValues?.get(1)?.let { java.net.URLDecoder.decode(it, "UTF-8") }
                            ?: ("export." + if (!b64.isNullOrEmpty() && children) "zip" else format)
                        save.launch(name)
                    } catch (e: RpcException) {
                        Toasts.error(errorText(e, s))
                    } finally {
                        busy = false
                    }
                }
            }, Modifier.fillMaxWidth(), kind = BtnKind.Primary, loading = busy)
            Spacer(Modifier.height(16.dp))
        }
    }
}
