package cn.lemonit.note.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asArr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.deepMutable
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.formatSize
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Avatar
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.Chip
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.LnSwitch
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.SectionLabel
import cn.lemonit.note.ui.components.Segmented
import cn.lemonit.note.ui.components.Sheet
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch

// ---------- 用户（与网页版 AdminUsers 一致） ----------

@Composable
fun ColumnScope.AdminUsersPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var users by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var menu by remember { mutableStateOf<JObj?>(null) }
    var resetPw by remember { mutableStateOf<JObj?>(null) }
    var creating by remember { mutableStateOf(false) }
    var form by remember { mutableStateOf(mapOf("username" to "", "display_name" to "", "password" to "", "role" to "member")) }
    suspend fun load() {
        users = store.api.get("/api/admin/users").arr("users").map { it.asObj() }
    }
    LaunchedEffect(Unit) { runCatching { load() } }
    Faint(s["settings.usersTip"], size = 13.sp)
    Spacer(Modifier.height(8.dp))
    Btn(s["settings.newUser"], { creating = true }, icon = "plus", small = true)
    for (u in users) ListRow(
        u.str("display_name").ifEmpty { u.str("username") },
        subtitle = u.str("username") + " · " + (if (u.str("role") == "admin") s["settings.makeAdmin"].let { _ -> "admin" } else "member") +
            (if (u.str("status") == "disabled") " · " + s["settings.disableUser"] else "") + (if (u.bool("totp_enabled")) " · 2FA" else ""),
        leading = { Avatar(u.str("display_name").ifEmpty { u.str("username") }, 28.dp) },
    ) { if (!u.bool("local_owner")) menu = u }
    menu?.let { u ->
        val id = u.str("id")
        ActionSheet(
            listOf(
                MenuItem(if (u.str("role") == "admin") s["settings.makeMember"] else s["settings.makeAdmin"], "shield") {
                    store.act(scope, s) { store.api.patch("/api/admin/users/$id", mapOf("role" to if (u.str("role") == "admin") "member" else "admin")); load() }
                },
                MenuItem(if (u.str("status") == "disabled") s["settings.enableUser"] else s["settings.disableUser"], "lock") {
                    store.act(scope, s) { store.api.patch("/api/admin/users/$id", mapOf("status" to if (u.str("status") == "disabled") "active" else "disabled")); load() }
                },
                MenuItem(s["settings.resetPassword"], "key") { resetPw = u },
                MenuItem(s["settings.reset2fa"], "shield") { store.act(scope, s, s["common.done"]) { store.api.post("/api/admin/users/$id/reset-2fa"); load() } },
            ),
            { menu = null }, u.str("username"),
        )
    }
    resetPw?.let { u ->
        PromptDialog(s["settings.resetPassword"], placeholder = s["settings.newPassword"], onDismiss = { resetPw = null }) { pw ->
            store.act(scope, s, s["common.saved"]) { store.api.post("/api/admin/users/${u.str("id")}/password", mapOf("password" to pw)) }
        }
    }
    if (creating) Sheet({ creating = false }, s["settings.newUser"]) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            Field(form["username"]!!, { form = form + ("username" to it) }, label = s["setup.username"])
            Spacer(Modifier.height(8.dp))
            Field(form["display_name"]!!, { form = form + ("display_name" to it) }, label = s["setup.displayName"])
            Spacer(Modifier.height(8.dp))
            Field(form["password"]!!, { form = form + ("password" to it) }, label = s["setup.password"], password = true)
            Spacer(Modifier.height(8.dp))
            Segmented(listOf("member" to "member", "admin" to "admin"), form["role"]!!, { form = form + ("role" to it) })
            Spacer(Modifier.height(12.dp))
            Btn(s["common.create"], {
                store.act(scope, s) {
                    store.api.post("/api/admin/users", form)
                    creating = false
                    form = mapOf("username" to "", "display_name" to "", "password" to "", "role" to "member")
                    load()
                }
            }, Modifier.fillMaxWidth(), kind = BtnKind.Primary)
            Spacer(Modifier.height(16.dp))
        }
    }
}

// ---------- 系统设置 ----------

@Composable
fun ColumnScope.AdminSystemPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var st by remember { mutableStateOf<MutableMap<String, Any?>?>(null) }
    var tick by remember { mutableStateOf(0) }
    LaunchedEffect(Unit) {
        runCatching {
            @Suppress("UNCHECKED_CAST")
            st = deepMutable(store.api.get("/api/admin/settings").obj("settings")) as MutableMap<String, Any?>
        }
    }
    val m = st ?: return
    @Suppress("UNUSED_EXPRESSION") tick
    fun set(k: String, v: Any?) {
        m[k] = v
        tick++
    }
    SettingRow(s["settings.allowRegistration"], s["settings.allowRegistrationTip"]) { LnSwitch(m["allow_registration"] == true, { set("allow_registration", it) }) }
    SettingRow(s["settings.requireMfa"], s["settings.requireMfaTip"]) { LnSwitch(m["require_mfa"] == true, { set("require_mfa", it) }) }
    SettingRow(s["settings.publicSharing"], s["settings.publicSharingTip"]) { LnSwitch(m["public_sharing"] == true, { set("public_sharing", it) }) }
    for (k in listOf("session_idle_days" to "settings.sessionIdle", "session_max_days" to "settings.sessionMax", "max_upload_mb" to "settings.maxUpload",
        "trash_retain_days" to "settings.trashRetain", "history_retain_days" to "settings.historyRetain")) {
        Field(m[k.first].asStr(), { v -> set(k.first, v.filter(Char::isDigit).toLongOrNull()) }, label = s[k.second], keyboard = KeyboardType.Number)
        Spacer(Modifier.height(8.dp))
    }
    SectionLabel(s["settings.webSearch"], Modifier.padding(start = 0.dp))
    Faint(s["settings.webSearchTip"], size = 12.sp)
    @Suppress("UNCHECKED_CAST")
    val ws = (m["web_search"] as? MutableMap<String, Any?>) ?: LinkedHashMap<String, Any?>().also { m["web_search"] = it }
    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.padding(vertical = 6.dp)) {
        for ((k, label) in listOf("" to s["common.none"], "searxng" to "SearXNG", "tavily" to "Tavily", "bocha" to s["settings.bocha"])) {
            Chip(label, bg = if (ws["provider"].asStr() == k) Ln.colors.accentSoft else Ln.colors.bgActive) { ws["provider"] = k; tick++ }
        }
    }
    if (ws["provider"].asStr() == "searxng") Field(ws["url"].asStr(), { ws["url"] = it; tick++ }, label = "URL")
    if (ws["provider"].asStr() == "tavily" || ws["provider"].asStr() == "bocha") Field(ws["api_key"].asStr(), { ws["api_key"] = it; tick++ }, label = "API Key", password = true)
    Spacer(Modifier.height(12.dp))
    Btn(s["common.save"], {
        store.act(scope, s, s["common.saved"]) {
            @Suppress("UNCHECKED_CAST")
            st = deepMutable(store.api.put("/api/admin/settings", m).obj("settings")) as MutableMap<String, Any?>
        }
    }, kind = BtnKind.Primary)
}

// ---------- 模型（OpenCode Go） ----------

@Composable
fun ColumnScope.AdminAIPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var data by remember { mutableStateOf<JObj?>(null) }
    var key by remember { mutableStateOf("") }
    var enabled by remember { mutableStateOf(true) }
    var def by remember { mutableStateOf("") }
    var pick by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) {
        runCatching {
            val r = store.api.get("/api/admin/ai")
            data = r
            enabled = r.obj("provider").bool("enabled", true)
            def = r.str("default_model")
        }
    }
    val models = data?.arr("models")?.map { it.asObj() }?.filter { it.str("type", "chat") == "chat" } ?: emptyList()
    Txt("OpenCode Go")
    Faint(s["settings.opencodeTip"], size = 12.sp)
    Spacer(Modifier.height(8.dp))
    Field(key, { key = it }, label = "API Key", password = true, placeholder = if (data?.obj("provider")?.bool("has_key") == true) s["settings.keySet"] else "oc_…")
    SettingRow(s["common.enabled"]) { LnSwitch(enabled, { enabled = it }) }
    ListRow(models.firstOrNull { it.str("id") == def }?.str("name") ?: s["settings.autoPick"], subtitle = s["settings.defaultModel"], icon = "sparkle") { pick = true }
    data?.str("error")?.takeIf { it.isNotEmpty() }?.let { Txt(it, color = Ln.colors.danger, size = 13.sp) }
    if (models.isNotEmpty()) Faint(s.t("settings.modelsAvailable", "n" to models.size), size = 12.sp)
    Spacer(Modifier.height(10.dp))
    Btn(s["common.save"], {
        store.act(scope, s, s["common.saved"]) {
            data = store.api.put("/api/admin/ai", mapOf("api_key" to key, "enabled" to enabled, "default_model" to def))
            key = ""
        }
    }, kind = BtnKind.Primary)
    if (pick) ActionSheet(listOf(MenuItem(s["settings.autoPick"], checked = def.isEmpty()) { def = "" }) + models.map { m ->
        MenuItem(m.str("name"), checked = def == m.str("id")) { def = m.str("id") }
    }, { pick = false })
}

// ---------- 备份（目标列表、执行、测试、编辑，七种存储，与网页版 BackupSection / TargetEditor 一致） ----------

private val KINDS: Map<String, List<Triple<String, String, Any?>>> = mapOf(
    "local" to listOf(Triple("path", "text", "")),
    "s3" to listOf(Triple("endpoint", "text", ""), Triple("region", "text", ""), Triple("bucket", "text", ""), Triple("prefix", "text", ""), Triple("access_key", "text", ""), Triple("secret_key", "password", ""), Triple("use_ssl", "switch", true), Triple("path_style", "switch", false)),
    "cos" to listOf(Triple("region", "text", ""), Triple("bucket", "text", ""), Triple("prefix", "text", ""), Triple("secret_id", "text", ""), Triple("secret_key", "password", "")),
    "oss" to listOf(Triple("region", "text", ""), Triple("bucket", "text", ""), Triple("prefix", "text", ""), Triple("access_key_id", "text", ""), Triple("access_key_secret", "password", ""), Triple("endpoint", "text", ""), Triple("internal", "switch", false)),
    "webdav" to listOf(Triple("url", "text", ""), Triple("username", "text", ""), Triple("password", "password", ""), Triple("prefix", "text", "")),
    "sftp" to listOf(Triple("host", "text", ""), Triple("port", "number", 22L), Triple("username", "text", ""), Triple("password", "password", ""), Triple("private_key", "textarea", ""), Triple("passphrase", "password", ""), Triple("path", "text", ""), Triple("host_key_sha256", "text", "")),
    "baidu" to listOf(Triple("app_key", "text", ""), Triple("secret_key", "password", ""), Triple("app_name", "text", ""), Triple("prefix", "text", "")),
)

@Composable
fun ColumnScope.BackupPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var targets by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var runs by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var edit by remember { mutableStateOf<JObj?>(null) }
    var menu by remember { mutableStateOf<JObj?>(null) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    suspend fun load() {
        runCatching { targets = store.api.get("/api/admin/backup/targets").arr("targets").map { it.asObj() } }
        runCatching { runs = store.api.get("/api/admin/backup/runs", mapOf("limit" to 20)).arr("runs").map { it.asObj() } }
    }
    LaunchedEffect(Unit) {
        load()
        store.realtime.collect { if (it.type == "backup_progress" || it.type == "backup") load() }
    }
    Faint(s["backup.targetsTip"], size = 12.sp)
    Spacer(Modifier.height(8.dp))
    Btn(s["backup.newTarget"], { edit = emptyMap() }, small = true, icon = "plus")
    if (targets.isEmpty()) Faint(s["backup.noTargets"], Modifier.padding(vertical = 12.dp))
    for (t in targets) ListRow(
        t.str("name"), subtitle = s["backup.kinds.${t.str("kind")}"] + " · " + t.str("mode") + " · " +
            (t.long("last_run_at").takeIf { it > 0 }?.let { Time.relative(it, s.isZh) + " " + t.str("last_status") } ?: "-") + if (!t.bool("enabled")) " · " + s["common.disabled"] else "",
        icon = if (t.bool("running")) "refresh" else "archive",
    ) { menu = t }
    if (runs.isNotEmpty()) {
        SectionLabel(s["android.backup.runs"], Modifier.padding(start = 0.dp))
        for (r in runs) ListRow(
            r.str("target_name") + " · " + r.str("status"),
            subtitle = Time.date(r.long("started_at"), true) + " · " + formatSize(r.long("bytes")) + (r.str("error").takeIf { it.isNotEmpty() }?.let { " · $it" } ?: ""),
            icon = if (r.str("status") == "ok" || r.str("status") == "done") "success" else if (r.str("status") == "running") "refresh" else "error",
        )
    }
    menu?.let { t ->
        val id = t.str("id")
        ActionSheet(
            listOf(
                MenuItem(s["android.backup.run"], "refresh") { store.act(scope, s, s["common.done"]) { store.api.post("/api/admin/backup/targets/$id/run"); load() } },
                MenuItem(s["android.backup.test"], "check") {
                    store.act(scope, s) {
                        val r = store.api.post("/api/admin/backup/targets/$id/test")
                        cn.lemonit.note.ui.components.Toasts.show(if (r.bool("ok", true)) s["android.backup.test_ok"] else r.str("error"))
                    }
                },
                MenuItem(s["backup.editTarget"], "edit") { edit = t },
                MenuItem(if (t.bool("enabled")) s["common.disabled"] else s["common.enabled"], "lock") {
                    store.act(scope, s) { store.api.put("/api/admin/backup/targets/$id", t + ("enabled" to !t.bool("enabled"))); load() }
                },
                MenuItem(s["common.delete"], "trash", danger = true) {
                    confirm = ConfirmRequest(s["common.delete"], t.str("name"), s["common.delete"], true) { store.act(scope, s) { store.api.del("/api/admin/backup/targets/$id"); load() } }
                },
            ),
            { menu = null }, t.str("name"),
        )
    }
    edit?.let { t -> TargetEditor(store, t) { edit = null; scope.launch { runCatching { load() } } } }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}


@Composable
private fun TargetEditor(store: WorkspaceStore, target: JObj, onDone: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var name by remember { mutableStateOf(target.str("name")) }
    var kind by remember { mutableStateOf(target.str("kind", "local")) }
    var config by remember { mutableStateOf<Map<String, Any?>>(KINDS.getValue(target.str("kind", "local").let { if (it in KINDS) it else "local" }).associate { it.first to it.third } + target.obj("config")) }
    var mode by remember { mutableStateOf(target.str("mode", "full")) }
    val sch0 = target.obj("schedule")
    var schKind by remember { mutableStateOf(sch0.str("kind", "daily")) }
    var at by remember { mutableStateOf(sch0.str("at", "03:00")) }
    var every by remember { mutableStateOf(sch0.long("every_hours", 6).toString()) }
    var keep by remember { mutableStateOf(target.obj("retention").long("keep_last", 7).toString()) }
    var enc by remember { mutableStateOf(target.obj("encryption").bool("enabled")) }
    var encPw by remember { mutableStateOf("") }
    var enabled by remember { mutableStateOf(target.bool("enabled", true)) }
    var test by remember { mutableStateOf<String?>(null) }
    fun body(): Map<String, Any?> {
        val sch = HashMap<String, Any?>()
        sch["kind"] = schKind
        if (schKind == "hourly") sch["every_hours"] = every.toLongOrNull() ?: 6
        if (schKind == "daily" || schKind == "weekly") sch["at"] = at
        if (schKind == "weekly") sch["weekdays"] = sch0["weekdays"] ?: listOf(0)
        val ret = LinkedHashMap(target.obj("retention").ifEmpty { mapOf("kind" to "last", "daily" to 7, "weekly" to 4, "monthly" to 6, "volume_mb" to 1024) })
        ret["keep_last"] = keep.toLongOrNull() ?: 7
        return mapOf(
            "name" to name.trim(), "kind" to kind, "config" to config, "mode" to mode, "schedule" to sch, "retention" to ret,
            "encryption" to mapOf("enabled" to enc, "password" to encPw.ifEmpty { if (target.obj("encryption").bool("has_password")) "********" else "" }),
            "enabled" to enabled,
        )
    }
    Sheet(onDone, s[if (target.isEmpty()) "backup.newTarget" else "backup.editTarget"], fullHeight = true) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            Field(name, { name = it }, label = s["common.name"], placeholder = s["backup.namePh"])
            SectionLabel(s["backup.kind"], Modifier.padding(start = 0.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp), modifier = Modifier.padding(bottom = 6.dp)) {
                for (k in KINDS.keys) Chip(s["backup.kinds.$k"], bg = if (k == kind) Ln.colors.accentSoft else Ln.colors.bgActive) {
                    if (k != kind) {
                        kind = k
                        config = KINDS.getValue(k).associate { it.first to it.third }
                    }
                }
            }
            for ((key, type, _) in KINDS.getValue(kind)) {
                val label = if (s.has("backup.f.$key")) s["backup.f.$key"] else key
                when (type) {
                    "switch" -> SettingRow(label) { LnSwitch(config[key] == true, { config = config + (key to it) }) }
                    else -> {
                        Field(
                            config[key].asStr(), { v -> config = config + (key to if (type == "number") v.toLongOrNull() ?: 0L else v) }, label = label,
                            password = type == "password", singleLine = type != "textarea", minLines = if (type == "textarea") 3 else 1,
                            keyboard = if (type == "number") KeyboardType.Number else KeyboardType.Text,
                        )
                        Spacer(Modifier.height(6.dp))
                    }
                }
            }
            SectionLabel(s["android.backup.mode"], Modifier.padding(start = 0.dp))
            Segmented(listOf("full" to s["backup.modeFull"], "mirror" to s["backup.modeMirror"]), mode, { mode = it })
            SectionLabel(s["android.backup.schedule"], Modifier.padding(start = 0.dp))
            Segmented(listOf("manual" to s["android.backup.manual"], "hourly" to s["android.backup.hourly"], "daily" to s["android.backup.daily"], "weekly" to s["android.backup.weekly"]), schKind, { schKind = it })
            Spacer(Modifier.height(6.dp))
            if (schKind == "hourly") Field(every, { every = it }, label = s["android.backup.every_hours"], keyboard = KeyboardType.Number)
            if (schKind == "daily" || schKind == "weekly") Field(at, { at = it }, label = "HH:mm")
            Spacer(Modifier.height(6.dp))
            Field(keep, { keep = it }, label = s["backup.keepLast"], keyboard = KeyboardType.Number)
            SettingRow(s["android.backup.encrypt"]) { LnSwitch(enc, { enc = it }) }
            if (enc) Field(encPw, { encPw = it }, label = s["android.backup.password"], password = true)
            SettingRow(s["common.enabled"]) { LnSwitch(enabled, { enabled = it }) }
            test?.let { Txt(it, size = 13.sp, color = Ln.colors.text2) }
            Spacer(Modifier.height(10.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Btn(s["android.backup.test"], {
                    store.act(scope, s) {
                        val r = store.api.post("/api/admin/backup/test", mapOf("id" to target.str("id"), "kind" to kind, "config" to config))
                        test = if (r.bool("ok")) s["android.backup.test_ok"] else r.str("error")
                    }
                }, Modifier.weight(1f))
                Btn(s["common.save"], {
                    store.act(scope, s) {
                        if (target.isEmpty()) store.api.post("/api/admin/backup/targets", body()) else store.api.put("/api/admin/backup/targets/${target.str("id")}", body())
                        onDone()
                    }
                }, Modifier.weight(1f), kind = BtnKind.Primary)
            }
            Spacer(Modifier.height(20.dp))
        }
    }
}

// ---------- 审计 ----------

@Composable
fun ColumnScope.AuditPage(store: WorkspaceStore) {
    val s = Ln.s
    var logs by remember { mutableStateOf<List<JObj>>(emptyList()) }
    LaunchedEffect(Unit) { runCatching { logs = store.api.get("/api/admin/audit", mapOf("limit" to 300)).arr("logs").map { it.asObj() } } }
    for (l in logs) ListRow(
        s["audit.${l.str("action")}"].takeIf { s.has("audit.${l.str("action")}") } ?: l.str("action"),
        subtitle = Time.date(l.long("ts"), true) + " · " + store.userName(l.str("user_id")) + " · " + l.str("ip"),
    )
}

// ---------- 运行状态 ----------

@Composable
fun ColumnScope.StatusPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var st by remember { mutableStateOf<JObj?>(null) }
    suspend fun load() {
        runCatching { st = store.api.get("/api/admin/status") }
    }
    LaunchedEffect(Unit) { load() }
    val x = st ?: return
    val p = x.obj("persist")
    for ((k, v) in listOf(
        "version" to x.str("version"), "go" to x.str("go"), "os" to x.str("os") + "/" + x.str("arch"),
        "uptime" to (x.long("uptime_seconds") / 3600).toString() + " h", "memory" to formatSize(x.long("memory_bytes")),
        "connections" to x.long("connections").toString(), "engine" to p.str("engine"), "data_dir" to p.str("data_dir"),
        "journal" to p.long("journal_files").toString() + " · " + formatSize(p.long("journal_bytes")),
        "snapshot" to p.long("snapshot_at").takeIf { it > 0 }?.let { Time.date(it, true) }.orEmpty(),
    )) SettingRow(k) { Faint(v, size = 13.sp, maxLines = 2) }
    for (w in p.arr("warnings")) Txt(w.asStr(), color = Ln.colors.warning, size = 13.sp)
    Spacer(Modifier.height(10.dp))
    Btn(s["android.status.snapshot"], { store.act(scope, s, s["common.done"]) { store.api.post("/api/admin/snapshot"); load() } })
}
