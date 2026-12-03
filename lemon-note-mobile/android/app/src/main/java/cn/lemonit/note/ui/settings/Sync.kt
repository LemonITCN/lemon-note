package cn.lemonit.note.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.SyncState
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.SectionLabel
import cn.lemonit.note.ui.components.Segmented
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.screens.TopBar
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch

/** 同步状态与拒收列表（§8.3、§9.6）。 */
@Composable
fun SyncScreen(store: WorkspaceStore) {
    val nav = LocalNav.current
    Column(Modifier.fillMaxSize()) {
        TopBar(Ln.s["android.settings.sync"], { nav.pop() })
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 16.dp)) { SyncContent(store) }
    }
}

@Composable
fun ColumnScope.SyncContent(store: WorkspaceStore) {
    val s = Ln.s
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    var issues by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var issue by remember { mutableStateOf<JObj?>(null) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    var paused by remember { mutableStateOf(false) }
    val ws = store.ws
    var mode by remember { mutableStateOf(ws.cacheMode) }
    var limit by remember { mutableStateOf(ws.cacheLimitMb.takeIf { it > 0 }?.toString() ?: "2048") }
    suspend fun load() {
        runCatching { store.sync = SyncState.from(LemonCore.obj("sync.status", mapOf("ws" to ws.id))) }
        runCatching { issues = LemonCore.obj("sync.issues", mapOf("ws" to ws.id)).arr("issues").map { it.asObj() } }
    }
    LaunchedEffect(ws.id) { load() }
    LaunchedEffect(store.sync) { runCatching { issues = LemonCore.obj("sync.issues", mapOf("ws" to ws.id)).arr("issues").map { it.asObj() } } }
    val st = store.sync
    val stateLabel = when (st.state) {
        "online" -> s["android.sync.online"]
        "offline" -> s["android.sync.offline"]
        "syncing" -> s["android.sync.syncing"]
        "error" -> s["android.sync.error"]
        else -> s["common.unknown"]
    }
    SettingRow(s["android.sync.state"]) { Txt(stateLabel, color = if (st.state == "error") c.danger else c.text) }
    SettingRow(s["android.sync.pending"]) { Txt(st.pending.toString()) }
    SettingRow(s["android.sync.last"]) { Faint(if (st.lastSyncAt > 0) Time.relative(st.lastSyncAt, s.isZh) else "-") }
    if (st.error.isNotEmpty()) Txt(st.error, color = c.danger, size = 13.sp)
    Spacer(Modifier.height(8.dp))
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Btn(s["android.sync.now"], { store.act(scope, s) { LemonCore.call("sync.now", mapOf("ws" to ws.id)); load() } }, kind = BtnKind.Primary, small = true)
        Btn(if (paused) s["android.sync.resume"] else s["android.sync.pause"], {
            store.act(scope, s) {
                LemonCore.call(if (paused) "sync.resume" else "sync.pause", mapOf("ws" to ws.id))
                paused = !paused
            }
        }, small = true)
    }
    SectionLabel(s.t("android.sync.issues", "n" to issues.size), Modifier.padding(start = 0.dp))
    if (issues.isEmpty()) Faint(s["android.sync.no_issues"], size = 13.sp)
    for (i in issues) ListRow(
        i.str("title").ifEmpty { i.str("t") + " " + i.str("id").takeLast(6) },
        subtitle = i.str("code") + " · " + i.str("message") + " · " + Time.relative(i.long("at", i.long("created_at")), s.isZh),
        icon = "warning", iconTint = c.warning,
    ) { issue = i }
    SectionLabel(s["android.cache.title"], Modifier.padding(start = 0.dp))
    Segmented(listOf("full" to s["android.cache.full"], "ondemand" to s["android.cache.ondemand"]), mode, { mode = it })
    if (mode == "ondemand") Field(limit, { limit = it.filter(Char::isDigit) }, Modifier.padding(top = 8.dp), label = s["android.cache.limit"], keyboard = KeyboardType.Number)
    Spacer(Modifier.height(8.dp))
    Btn(s["common.save"], {
        store.act(scope, s, s["common.saved"]) {
            LemonCore.call("ws.update", mapOf("ws" to ws.id, "cache_mode" to mode, "cache_limit_mb" to if (mode == "ondemand") limit.toLongOrNull() else null))
            AppState.refreshWorkspaces()
        }
    }, small = true)
    SectionLabel(s["android.ws.title"], Modifier.padding(start = 0.dp))
    ListRow(s["android.ws.remove"], icon = "trash", danger = true) {
        confirm = ConfirmRequest(s["android.ws.remove"], s["android.ws.remove_hint"], s["common.remove"], true) {
            scope.launchRemove(ws.id, s, false) { n ->
                confirm = ConfirmRequest(s["android.ws.remove"], s.t("android.ws.pending_changes", "n" to n), s["common.remove"], true) {
                    scope.launchRemove(ws.id, s, true) {}
                }
            }
        }
    }
    issue?.let { i ->
        ActionSheet(
            listOf(
                MenuItem(s["android.sync.retry"], "refresh") { store.act(scope, s) { LemonCore.call("sync.resolve", mapOf("ws" to ws.id, "id" to i.str("id"), "action" to "retry")); load() } },
                MenuItem(s["android.sync.save_copy"], "duplicate") { store.act(scope, s) { LemonCore.call("sync.resolve", mapOf("ws" to ws.id, "id" to i.str("id"), "action" to "save_as_copy")); load() } },
                MenuItem(s["android.sync.discard"], "trash", danger = true) {
                    confirm = ConfirmRequest(s["android.sync.discard"], s["android.sync.discard_hint"], s["android.sync.discard"], true) {
                        store.act(scope, s) { LemonCore.call("sync.resolve", mapOf("ws" to ws.id, "id" to i.str("id"), "action" to "discard_local")); load() }
                    }
                },
            ),
            { issue = null }, i.str("message"),
        )
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

private fun kotlinx.coroutines.CoroutineScope.launchRemove(ws: String, s: cn.lemonit.note.core.Strings, force: Boolean, onPending: (Long) -> Unit) =
    launch {
        try {
            AppState.removeWorkspace(ws, force)
        } catch (e: RpcException) {
            if (e.code == RpcException.PENDING_CHANGES) onPending(e.extra.long("count")) else Toasts.error(cn.lemonit.note.data.errorText(e, s))
        }
    }

