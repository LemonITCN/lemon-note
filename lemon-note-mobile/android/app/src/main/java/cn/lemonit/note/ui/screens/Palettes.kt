package cn.lemonit.note.ui.screens

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.unit.dp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.str
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.PageMeta
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.ui.Navigator
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.Sheet
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** 模糊匹配（快速切换、命令面板）：子序列匹配，连续、词首命中得分高；中文按字逐个匹配。 */
object Fuzzy {
    fun score(text: String, q: String): Int {
        if (q.isEmpty()) return 1
        val t = text.lowercase()
        val p = q.lowercase().trim()
        if (t.contains(p)) return 1000 - t.indexOf(p) * 2 - (t.length - p.length) / 4
        var ti = 0
        var score = 0
        var streak = 0
        for (ch in p) {
            if (ch == ' ') continue
            var found = -1
            while (ti < t.length) {
                if (t[ti] == ch) {
                    found = ti
                    break
                }
                ti++
            }
            if (found < 0) return 0
            streak = if (found > 0 && t.getOrNull(found - 1) == p.getOrNull(p.indexOf(ch) - 1)) streak + 1 else 0
            score += 10 + streak * 5 + if (found == 0 || t[found - 1] == ' ' || t[found - 1] == '/') 8 else 0
            ti = found + 1
        }
        return score
    }
}

/** 快速切换（§13.5）：标题、别名、路径模糊匹配（服务端 mode=titles 还能按拼音首字母），最近打开的排前；没有就新建。 */
@Composable
fun QuickSwitcher(store: WorkspaceStore, nav: Navigator, onDismiss: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var q by remember { mutableStateOf("") }
    var remote by remember { mutableStateOf<List<PageMeta>>(emptyList()) }
    val focus = remember { FocusRequester() }
    LaunchedEffect(q) {
        if (q.isBlank()) {
            remote = emptyList()
            return@LaunchedEffect
        }
        delay(150)
        remote = try {
            store.api.get("/api/search", mapOf("q" to q, "mode" to "titles", "limit" to 30)).arr("results").map { PageMeta.from((it.asObj()["meta"] ?: it).asObj()) }
        } catch (_: RpcException) {
            emptyList()
        }
    }
    val recentIds = store.recent.map { it.id }
    val local = store.pages.values.filter { it.trashedAt == 0L && !it.isFile }
        .map { it to Fuzzy.score(it.title.ifEmpty { s["common.untitled"] }, q) + (if (it.id in recentIds) 50 - recentIds.indexOf(it.id) else 0) }
        .filter { q.isBlank() || it.second > 0 }.sortedByDescending { it.second }.map { it.first }.take(40)
    val seen = HashSet<String>()
    val results = (local + remote).filter { seen.add(it.id) }.take(50)
    Sheet(onDismiss, s["android.quick.title"], fullHeight = true, scroll = false) {
        Field(q, { q = it }, Modifier.padding(horizontal = 16.dp), placeholder = s["android.quick.placeholder"], focus = focus, leadingIcon = "search",
            onDone = { results.firstOrNull()?.let { onDismiss(); nav.push(Route.Page(it.id)) } })
        Spacer(Modifier.height(6.dp))
        LazyColumn(Modifier.fillMaxSize()) {
            items(results, key = { it.id }) { p ->
                val path = store.breadcrumbs(p.id).joinToString(" / ") { it.title.ifEmpty { s["common.untitled"] } }
                ListRow(p.title.ifEmpty { s["common.untitled"] }, subtitle = path.ifEmpty { null }, leading = { PageIconView(p.icon, p.kind, 20.dp) }) {
                    onDismiss()
                    nav.push(Route.Page(p.id))
                }
            }
            if (q.isNotBlank()) item {
                ListRow(s.t("android.editor.new_page_named", "name" to q.trim()), icon = "plus") {
                    scope.launch {
                        try {
                            val m = store.createPage(title = q.trim())
                            onDismiss()
                            nav.push(Route.Page(m.id))
                        } catch (e: RpcException) {
                            Toasts.error(errorText(e, s))
                        }
                    }
                }
            }
        }
    }
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
}

/** 一条命令（§13.5 cmd.list）。 */
data class Command(val id: String, val name: String, val category: String, val shortcut: String, val needsPage: Boolean)

/**
 * 命令面板（§13.5）：命令来自核心 cmd.list（没接上时用内置清单），模糊搜索，最近用过的排前。
 * 手机上没有快捷键，只按名字执行。
 */
@Composable
fun CommandPalette(store: WorkspaceStore, nav: Navigator, currentPage: String?, onDismiss: () -> Unit, onPageCommand: (String) -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var q by remember { mutableStateOf("") }
    var cmds by remember { mutableStateOf<List<Command>>(emptyList()) }
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) {
        cmds = try {
            LemonCore.obj("cmd.list").arr("commands").map {
                val o = it.asObj()
                Command(o.str("id"), if (s.isZh) o.str("name_zh", o.str("name")) else o.str("name_en", o.str("name")), o.str("category"), o.str("shortcut"), o.bool("needs_page"))
            }.filter { it.id in Commands.SUPPORTED || it.id.startsWith("page.") }
        } catch (_: RpcException) {
            Commands.builtin(s)
        }
        runCatching { focus.requestFocus() }
    }
    val recent = AppState.prefs().getString("cmd.recent", "")!!.split(',').filter { it.isNotEmpty() }
    val list = cmds.filter { !it.needsPage || currentPage != null }
        .map { it to Fuzzy.score(it.name, q) + (if (it.id in recent) 40 - recent.indexOf(it.id) else 0) }
        .filter { q.isBlank() || it.second > 0 }.sortedByDescending { it.second }.map { it.first }
    fun run(c: Command) {
        onDismiss()
        AppState.prefs().edit().putString("cmd.recent", (listOf(c.id) + recent.filter { it != c.id }).take(10).joinToString(",")).apply()
        scope.launch {
            try {
                Commands.run(c.id, store, nav, currentPage, onPageCommand)
            } catch (e: RpcException) {
                Toasts.error(errorText(e, s))
            }
        }
    }
    Sheet(onDismiss, s["android.cmd.title"], fullHeight = true, scroll = false) {
        Field(q, { q = it }, Modifier.padding(horizontal = 16.dp), placeholder = s["android.cmd.placeholder"], focus = focus, leadingIcon = "terminal",
            onDone = { list.firstOrNull()?.let(::run) })
        Spacer(Modifier.height(6.dp))
        LazyColumn(Modifier.fillMaxSize()) {
            items(list, key = { it.id }) { c -> ListRow(c.name, subtitle = c.category.ifEmpty { null }, icon = Commands.icon(c.id)) { run(c) } }
            if (list.isEmpty()) item { Faint(s["editor.noResults"], Modifier.padding(16.dp)) }
        }
    }
}

object Commands {
    /** 手机端能执行的命令 id（与核心 cmd.list 的 id 一致；页面类命令以 page. 开头，由页面处理）。 */
    val SUPPORTED = setOf(
        "app.quick_switcher", "app.search", "app.new_page", "app.new_database", "app.daily", "app.daily.prev", "app.daily.next",
        "app.graph", "app.agent", "app.settings", "app.trash", "app.bookmarks", "app.inbox", "app.sync_now", "app.theme.toggle", "app.template.new_page",
    )

    fun builtin(s: cn.lemonit.note.core.Strings): List<Command> = listOf(
        "app.quick_switcher" to "android.quick.title", "app.search" to "nav.search", "app.new_page" to "nav.newPage", "app.new_database" to "editor.database",
        "app.daily" to "android.daily.today", "app.daily.prev" to "android.daily.prev", "app.daily.next" to "android.daily.next", "app.graph" to "android.graph.title",
        "app.agent" to "nav.assistant", "app.settings" to "nav.settings", "app.trash" to "nav.trash", "app.bookmarks" to "android.bookmarks", "app.inbox" to "inbox.title",
        "app.sync_now" to "android.sync.now", "app.theme.toggle" to "android.cmd.toggle_theme", "app.template.new_page" to "android.templates.new_page",
        "page.insert_template" to "android.templates.insert", "page.history" to "page.history", "page.share" to "page.share", "page.export" to "io.export",
        "page.copy_link" to "page.copyLink", "page.backlinks" to "android.panel.backlinks", "page.outline" to "android.panel.outline", "page.local_graph" to "android.panel.graph",
        "page.bookmark" to "page.favorite", "page.full_width" to "page.fullWidth", "page.lock" to "page.lock", "page.move" to "page.moveTo", "page.trash" to "page.moveToTrash",
    ).map { (id, key) -> Command(id, s[key], if (id.startsWith("page.")) s["android.cmd.page"] else s["android.cmd.app"], "", id.startsWith("page.")) }

    fun icon(id: String) = when (id) {
        "app.quick_switcher", "app.search" -> "search"
        "app.new_page" -> "new-page"
        "app.new_database" -> "database"
        "app.daily", "app.daily.prev", "app.daily.next" -> "calendar"
        "app.graph", "page.local_graph" -> "graph"
        "app.agent" -> "assistant"
        "app.settings" -> "settings"
        "app.trash", "page.trash" -> "trash"
        "app.bookmarks", "page.bookmark" -> "star"
        "app.inbox" -> "inbox"
        "app.sync_now" -> "refresh"
        "app.theme.toggle" -> "moon"
        "app.template.new_page", "page.insert_template" -> "template"
        "page.history" -> "history"
        "page.share" -> "share"
        "page.export" -> "download"
        "page.copy_link", "page.backlinks" -> "link"
        "page.outline" -> "toc"
        else -> "terminal"
    }

    suspend fun run(id: String, store: WorkspaceStore, nav: Navigator, currentPage: String?, onPageCommand: (String) -> Unit) {
        when (id) {
            "app.quick_switcher" -> nav.palette = "quick"
            "app.search" -> nav.push(Route.Search)
            "app.new_page" -> nav.push(Route.Page(store.createPage().id))
            "app.new_database" -> store.createDatabase().let { r -> nav.push(Route.Page(r.asObj()["page"].asObj().str("id"))) }
            "app.daily" -> nav.push(Route.Page(openDaily(store, null)))
            "app.daily.prev", "app.daily.next" -> {
                // §13.7.1：按当前日记标题解析日期，找最近的上一篇 / 下一篇
                val cur = currentPage?.let { store.pages[it]?.title }?.let { Time.parseDate(it) } ?: java.util.Calendar.getInstance()
                nav.push(Route.Page(openDaily(store, Time.ymd(cur), if (id.endsWith("prev")) "prev" else "next")))
            }
            "app.graph" -> nav.push(Route.Graph())
            "app.agent" -> nav.push(Route.Agent)
            "app.settings" -> nav.push(Route.Settings())
            "app.trash" -> nav.push(Route.Trash)
            "app.bookmarks" -> nav.push(Route.Bookmarks)
            "app.inbox" -> nav.tab(Route.Inbox)
            "app.sync_now" -> LemonCore.call("sync.now", mapOf("ws" to store.ws.id))
            "app.theme.toggle" -> AppState.updateAppearance(AppState.appearance.copy(theme = if (AppState.effectiveTheme() == "dark") "light" else "dark"))
            "app.template.new_page" -> nav.palette = "template_new"
            else -> if (id.startsWith("page.")) onPageCommand(id)
        }
    }
}

/** 模板（§13.6）：列出模板页面；插入到当前页面或从模板新建页面。 */
@Composable
fun TemplatePicker(store: WorkspaceStore, nav: Navigator, intoPage: String?, onDismiss: () -> Unit, onApplied: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var list by remember { mutableStateOf<List<PageMeta>?>(null) }
    LaunchedEffect(Unit) {
        list = try {
            store.api.get("/api/templates", mapOf("space" to store.currentSpaceId)).arr("templates").ifEmpty { store.api.get("/api/templates", mapOf("space" to store.currentSpaceId)).arr("pages") }
                .map { PageMeta.from((it.asObj()["meta"] ?: it).asObj()) }
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s)); emptyList()
        }
    }
    Sheet(onDismiss, s[if (intoPage != null) "android.templates.insert" else "android.templates.new_page"], fullHeight = true) {
        val l = list
        if (l != null && l.isEmpty()) Faint(s["android.templates.empty"], Modifier.padding(16.dp))
        for (t in l.orEmpty()) ListRow(t.title.ifEmpty { s["common.untitled"] }, leading = { PageIconView(t.icon, t.kind, 20.dp) }) {
            onDismiss()
            scope.launch {
                try {
                    if (intoPage != null) {
                        store.api.post("/api/templates/apply", mapOf("page" to intoPage, "template" to t.id, "mode" to "append", "tz" to java.util.TimeZone.getDefault().id))
                        onApplied()
                    } else {
                        val r = store.api.post(
                            "/api/templates/apply",
                            mapOf("template" to t.id, "new_page" to mapOf("space_id" to store.currentSpaceId, "parent_id" to "", "title" to ""), "tz" to java.util.TimeZone.getDefault().id),
                        )
                        val pid = (r["page"] ?: r["meta"]).asObj().str("id").ifEmpty { r.str("page_id") }
                        runCatching { store.loadTree(store.currentSpaceId, true) }
                        if (pid.isNotEmpty()) nav.push(Route.Page(pid))
                    }
                } catch (e: RpcException) {
                    Toasts.error(errorText(e, s))
                }
            }
        }
    }
}

