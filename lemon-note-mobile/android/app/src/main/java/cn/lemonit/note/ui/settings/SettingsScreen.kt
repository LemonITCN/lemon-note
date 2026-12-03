package cn.lemonit.note.ui.settings

import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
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
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.data.roleAtLeast
import cn.lemonit.note.render.Renderer
import cn.lemonit.note.ui.LocalLayout
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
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
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.LnSwitch
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.SectionLabel
import cn.lemonit.note.ui.components.Segmented
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.media.Images
import cn.lemonit.note.ui.screens.QrView
import cn.lemonit.note.ui.screens.TopBar
import cn.lemonit.note.ui.screens.copyText
import cn.lemonit.note.ui.theme.ACCENTS
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** 设置分类（§14.2：与网页版设置中心逐项一致，另加客户端专属；连服务器且是管理员时另有管理页）。 */
private data class Cat(val key: String, val icon: String, val label: String)

@Composable
fun SettingsScreen(store: WorkspaceStore, section: String?) {
    val s = Ln.s
    val nav = LocalNav.current
    val tablet = LocalLayout.current.tablet
    val cats = buildList {
        add(Cat("account", "user", s["settings.account"]))
        add(Cat("appearance", "palette", s["settings.appearance"]))
        add(Cat("editor", "edit", s["android.settings.editor"]))
        add(Cat("security", "shield", s["settings.security"]))
        add(Cat("tokens", "key", s["settings.tokens"]))
        add(Cat("spaces", "users", s["settings.spaces"]))
        add(Cat("agent", "assistant", s["settings.agentInstructions"]))
        add(Cat("daily", "calendar", s["android.settings.daily"]))
        add(Cat("sync", "cloud", s["android.settings.sync"]))
        add(Cat("import", "upload", s["io.import"]))
        add(Cat("about", "info", s["android.settings.about"]))
        if (store.isAdmin) {
            add(Cat("users", "users", s["settings.users"]))
            add(Cat("system", "settings", s["settings.system"]))
            add(Cat("ai", "sparkle", s["settings.ai"]))
            add(Cat("backup", "archive", s["settings.backup"]))
            add(Cat("audit", "list", s["settings.audit"]))
            add(Cat("status", "monitor", s["settings.status"]))
        }
    }
    var cur by remember { mutableStateOf(section ?: if (tablet) "account" else null) }
    val c = Ln.colors
    @Composable
    fun Index(modifier: Modifier) = Column(modifier.verticalScroll(rememberScrollState())) {
        for ((i, cat) in cats.withIndex()) {
            if (i == 11) SectionLabel(s["settings.admin"])
            ListRow(cat.label, icon = cat.icon, selected = tablet && cur == cat.key) { cur = cat.key }
        }
        Spacer(Modifier.height(40.dp))
    }
    if (tablet) {
        Column(Modifier.fillMaxSize()) {
            TopBar(s["settings.title"], { nav.pop() })
            Row(Modifier.fillMaxSize()) {
                Index(Modifier.width(240.dp).fillMaxHeight().background(c.bgSoft))
                Box(Modifier.weight(1f).fillMaxHeight()) { cur?.let { SettingsPage(store, it) } }
            }
        }
    } else {
        val k = cur
        if (k == null) Column(Modifier.fillMaxSize()) {
            TopBar(s["settings.title"], { nav.pop() })
            Index(Modifier.weight(1f))
        } else Column(Modifier.fillMaxSize()) {
            TopBar(cats.firstOrNull { it.key == k }?.label ?: "", { if (section != null) nav.pop() else cur = null })
            Box(Modifier.weight(1f)) { SettingsPage(store, k) }
        }
        androidx.activity.compose.BackHandler(enabled = k != null && section == null) { cur = null }
    }
}

@Composable
private fun SettingsPage(store: WorkspaceStore, key: String) {
    Column(Modifier.fillMaxSize().imePadding().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 8.dp)) {
        when (key) {
            "account" -> AccountPage(store)
            "appearance" -> AppearancePage()
            "editor" -> EditorPrefsPage()
            "security" -> SecurityPage(store)
            "tokens" -> TokensPage(store)
            "spaces" -> SpacesPage(store)
            "agent" -> AgentPrefsPage(store)
            "daily" -> DailyPage(store)
            "sync" -> SyncContent(store)
            "import" -> ImportPage(store)
            "about" -> AboutPage(store)
            "users" -> AdminUsersPage(store)
            "system" -> AdminSystemPage(store)
            "ai" -> AdminAIPage(store)
            "backup" -> BackupPage(store)
            "audit" -> AuditPage(store)
            "status" -> StatusPage(store)
        }
        Spacer(Modifier.height(48.dp))
    }
}

@Composable
fun SettingRow(label: String, hint: String? = null, content: @Composable () -> Unit) {
    Row(Modifier.fillMaxWidth().padding(vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Txt(label)
            if (hint != null) Faint(hint, size = 12.sp)
        }
        content()
    }
}

/** 执行一个接口调用，失败弹轻提示。 */
fun WorkspaceStore.act(scope: kotlinx.coroutines.CoroutineScope, s: cn.lemonit.note.core.Strings, ok: String? = null, block: suspend () -> Unit) = scope.launch {
    try {
        block()
        if (ok != null) Toasts.ok(ok)
    } catch (e: RpcException) {
        Toasts.error(errorText(e, s))
    }
}

// ---------- 我的账号 ----------

@Composable
private fun ColumnScope.AccountPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var me by remember { mutableStateOf<JObj?>(null) }
    var name by remember { mutableStateOf("") }
    var email by remember { mutableStateOf("") }
    var lang by remember { mutableStateOf("zh-CN") }
    var oldPw by remember { mutableStateOf("") }
    var newPw by remember { mutableStateOf("") }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    LaunchedEffect(Unit) {
        runCatching {
            val r = store.api.get("/api/bootstrap")
            val u = r.obj("user")
            me = u
            name = u.str("display_name"); email = u.str("email"); lang = u.str("locale", "zh-CN")
        }
    }
    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = 8.dp)) {
        Avatar(store.me?.name ?: "?", 44.dp)
        Spacer(Modifier.width(12.dp))
        Column {
            Txt(store.me?.name ?: "", weight = FontWeight.SemiBold)
            Faint(store.ws.url)
        }
    }
    SectionLabel(s["settings.profile"], Modifier.padding(start = 0.dp))
    Field(name, { name = it }, label = s["setup.displayName"])
    Spacer(Modifier.height(8.dp))
    Field(email, { email = it }, label = "Email", keyboard = KeyboardType.Email)
    Spacer(Modifier.height(8.dp))
    Segmented(listOf("zh-CN" to "中文", "en" to "English"), lang, { lang = it })
    Spacer(Modifier.height(10.dp))
    Btn(s["common.save"], {
        store.act(scope, s, s["common.saved"]) {
            store.api.patch("/api/me", mapOf("display_name" to name, "email" to email, "locale" to lang))
            LemonCore.call("core.settings.set", mapOf("lang" to lang))
            LemonCore.loadStrings(lang)
        }
    }, kind = BtnKind.Primary)
    SectionLabel(s["settings.changePassword"], Modifier.padding(start = 0.dp))
    Field(oldPw, { oldPw = it }, label = s["settings.oldPassword"], password = true)
    Spacer(Modifier.height(8.dp))
    Field(newPw, { newPw = it }, label = s["settings.newPassword"], password = true)
    Spacer(Modifier.height(10.dp))
    Btn(s["settings.changePassword"], {
        store.act(scope, s, s["common.saved"]) {
            store.api.post("/api/me/password", mapOf("old_password" to oldPw, "new_password" to newPw))
            oldPw = ""; newPw = ""
        }
    }, enabled = oldPw.isNotEmpty() && newPw.isNotEmpty())
    SectionLabel(s["android.ws.title"], Modifier.padding(start = 0.dp))
    ListRow(s["android.ws.logout"], icon = "logout", danger = true) {
        confirm = ConfirmRequest(s["android.ws.logout"], s["android.ws.logout_hint"], s["android.ws.logout"], true) {
            store.act(scope, s) {
                LemonCore.call("server.logout", mapOf("ws" to store.ws.id))
                AppState.refreshWorkspaces()
            }
        }
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
    @Suppress("UNUSED_EXPRESSION") me
}

// ---------- 外观（客户端设置 §14.7） ----------

@Composable
private fun ColumnScope.AppearancePage() {
    val s = Ln.s
    val c = Ln.colors
    val a = AppState.appearance
    SectionLabel(s["settings.theme"], Modifier.padding(start = 0.dp))
    Segmented(listOf("system" to s["settings.themeSystem"], "light" to s["settings.themeLight"], "dark" to s["settings.themeDark"]), a.theme, { AppState.updateAppearance(a.copy(theme = it)) })
    SectionLabel(s["settings.accent"], Modifier.padding(start = 0.dp))
    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        for (k in ACCENTS) {
            val col = cn.lemonit.note.ui.theme.buildColors(c.dark, k, emptyMap()).accent
            Box(
                Modifier.size(30.dp).clip(RoundedCornerShape(15.dp)).background(col).clickable { AppState.updateAppearance(a.copy(accent = k)) },
                contentAlignment = Alignment.Center,
            ) { if (a.accent == k) LnIcon("check", 16.dp, androidx.compose.ui.graphics.Color.White) }
        }
    }
    SectionLabel(s["settings.density"], Modifier.padding(start = 0.dp))
    Segmented(listOf("compact" to s["settings.densityCompact"], "default" to s["settings.densityDefault"], "comfortable" to s["settings.densityComfortable"]), a.density, { AppState.updateAppearance(a.copy(density = it)) })
    SectionLabel(s["settings.font"], Modifier.padding(start = 0.dp))
    Segmented(listOf("default" to s["page.fontDefault"], "serif" to s["page.fontSerif"], "mono" to s["page.fontMono"]), a.font, { AppState.updateAppearance(a.copy(font = it)) })
    SettingRow(s["android.settings.reduce_motion"]) { LnSwitch(a.reduceMotion, { AppState.updateAppearance(a.copy(reduceMotion = it)) }) }
}

// ---------- 编辑器（客户端设置 §14.7） ----------

@Composable
private fun ColumnScope.EditorPrefsPage() {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var prefs by remember { mutableStateOf<JObj>(emptyMap()) }
    LaunchedEffect(Unit) { prefs = runCatching { LemonCore.obj("core.settings.get").obj("editor") }.getOrDefault(emptyMap()) }
    fun set(k: String, v: Any?) {
        prefs = prefs + (k to v)
        scope.launch { runCatching { LemonCore.call("core.settings.set", mapOf("editor" to prefs)) } }
    }
    SettingRow(s["android.settings.spellcheck"]) { LnSwitch(prefs.bool("spellcheck", true), { set("spellcheck", it) }) }
    SettingRow(s["android.settings.smart_lists"]) { LnSwitch(prefs.bool("smart_lists", true), { set("smart_lists", it) }) }
    SettingRow(s["android.settings.show_handles"]) { LnSwitch(prefs.bool("show_handles", true), { set("show_handles", it) }) }
    SettingRow(s["android.settings.default_full_width"]) { LnSwitch(prefs.bool("default_full_width", false), { set("default_full_width", it) }) }
}

// ---------- 安全：两步验证、恢复码、登录设备 ----------

@Composable
private fun ColumnScope.SecurityPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var enabled by remember { mutableStateOf<Boolean?>(null) }
    var sessions by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var pw by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var setup by remember { mutableStateOf<JObj?>(null) }
    var codes by remember { mutableStateOf<List<String>>(emptyList()) }
    suspend fun load() {
        runCatching { enabled = store.api.get("/api/bootstrap").obj("user").bool("totp_enabled") }
        runCatching { sessions = store.api.get("/api/me/sessions").arr("sessions").map { it.asObj() } }
    }
    LaunchedEffect(Unit) { load() }
    SectionLabel(s["settings.twoFactor"] + " · " + if (enabled == true) s["settings.twoFactorOn"] else s["settings.twoFactorOff"], Modifier.padding(start = 0.dp))
    Faint(s["settings.twoFactorTip"], size = 13.sp)
    Spacer(Modifier.height(8.dp))
    Field(pw, { pw = it }, label = s["login.password"], password = true)
    Spacer(Modifier.height(8.dp))
    if (enabled == true) {
        Field(code, { code = it }, label = s["settings.enterCode"], keyboard = KeyboardType.Number)
        Spacer(Modifier.height(8.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Btn(s["settings.disable"], { store.act(scope, s) { store.api.post("/api/me/totp/disable", mapOf("password" to pw, "code" to code)); pw = ""; code = ""; load() } }, kind = BtnKind.Danger)
            Btn(s["settings.regenerate"] + s["settings.recoveryCodes"], {
                store.act(scope, s) { codes = store.api.post("/api/me/recovery-codes", mapOf("password" to pw)).arr("recovery_codes").map { it.asStr() } }
            })
        }
    } else if (setup == null) {
        Btn(s["settings.enable"], { store.act(scope, s) { setup = store.api.post("/api/me/totp/setup", mapOf("password" to pw)) } }, kind = BtnKind.Primary, enabled = pw.isNotEmpty())
    } else {
        Faint(s["settings.scanQr"])
        Spacer(Modifier.height(8.dp))
        setup?.obj("qr")?.takeIf { it.isNotEmpty() }?.let { QrView(it, 180.dp) }
        SelectionContainer { Txt(setup?.str("secret") ?: "", size = 13.sp) }
        Spacer(Modifier.height(8.dp))
        Field(code, { code = it }, label = s["settings.enterCode"], keyboard = KeyboardType.Number)
        Spacer(Modifier.height(8.dp))
        Btn(s["login.verify"], {
            store.act(scope, s) {
                codes = store.api.post("/api/me/totp/enable", mapOf("code" to code)).arr("recovery_codes").map { it.asStr() }
                setup = null; code = ""; pw = ""; load()
            }
        }, kind = BtnKind.Primary)
    }
    if (codes.isNotEmpty()) {
        SectionLabel(s["settings.recoveryCodes"], Modifier.padding(start = 0.dp))
        Faint(s["settings.recoveryTip"], size = 13.sp)
        SelectionContainer { Column(Modifier.padding(vertical = 8.dp)) { for (c in codes) Txt(c) } }
        val ctx = LocalContext.current
        Btn(s["common.copy"], { copyText(ctx, codes.joinToString("\n")); Toasts.ok(s["common.copied"]) }, icon = "copy")
    }
    SectionLabel(s["settings.sessions"], Modifier.padding(start = 0.dp))
    for (x in sessions) {
        val client = x.obj("client")
        ListRow(
            if (client.isNotEmpty()) "Lemon Note · " + client.str("name") else x.str("user_agent", x.str("ua")).take(60),
            subtitle = x.str("ip") + " · " + Time.relative(x.long("last_seen_at", x.long("created_at")), s.isZh) + if (x.bool("current")) " · " + s["settings.current"] else "",
            icon = if (client.isNotEmpty()) "monitor" else "globe",
            trailing = { if (!x.bool("current")) Btn(s["settings.revoke"], { store.act(scope, s) { store.api.del("/api/me/sessions/${x.str("id")}"); load() } }, small = true, kind = BtnKind.Ghost) },
        )
    }
    if (sessions.size > 1) Btn(s["settings.revokeOthers"], { store.act(scope, s) { store.api.post("/api/me/sessions/revoke-others"); load() } }, kind = BtnKind.Ghost)
}

// ---------- 访问令牌 ----------

@Composable
private fun ColumnScope.TokensPage(store: WorkspaceStore) {
    val s = Ln.s
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    var list by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var grants by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var name by remember { mutableStateOf("") }
    var write by remember { mutableStateOf(false) }
    var created by remember { mutableStateOf<String?>(null) }
    suspend fun load() {
        runCatching { list = store.api.get("/api/me/tokens").arr("tokens").map { it.asObj() } }
        runCatching { grants = store.api.get("/api/me/oauth-grants").arr("grants").map { it.asObj() } }
    }
    LaunchedEffect(Unit) { load() }
    Faint(s["settings.mcpTip"], size = 13.sp)
    SectionLabel(s["settings.newToken"], Modifier.padding(start = 0.dp))
    Field(name, { name = it }, label = s["settings.tokenName"])
    SettingRow(s["settings.tokenWrite"]) { LnSwitch(write, { write = it }) }
    Btn(s["common.create"], {
        store.act(scope, s) {
            val r = store.api.post("/api/me/tokens", mapOf("name" to name, "write" to write, "spaces" to emptyList<String>()))
            created = r.str("token", r.obj("token").str("token"))
            name = ""
            load()
        }
    }, kind = BtnKind.Primary, enabled = name.isNotBlank())
    created?.let {
        Spacer(Modifier.height(8.dp))
        Faint(s["settings.tokenCreated"])
        SelectionContainer { Txt(it, size = 13.sp) }
        Btn(s["common.copy"], { copyText(ctx, it); Toasts.ok(s["common.copied"]) }, small = true, icon = "copy")
    }
    SectionLabel(s["settings.tokens"], Modifier.padding(start = 0.dp))
    for (t in list) ListRow(
        t.str("name"), subtitle = (if (t.bool("write")) s["settings.readWrite"] else s["settings.readOnly"]) + " · " +
            (t.long("last_used_at").takeIf { it > 0 }?.let { Time.relative(it, s.isZh) } ?: s["settings.neverUsed"]),
        icon = "key",
        trailing = { Btn(s["settings.revoke"], { store.act(scope, s) { store.api.del("/api/me/tokens/${t.str("id")}"); load() } }, small = true, kind = BtnKind.Ghost) },
    )
    if (grants.isNotEmpty()) {
        SectionLabel(s["android.settings.oauth_grants"], Modifier.padding(start = 0.dp))
        for (g in grants) ListRow(g.str("client_name", g.str("client_id")), subtitle = Time.relative(g.long("created_at"), s.isZh), icon = "plug",
            trailing = { Btn(s["settings.revoke"], { store.act(scope, s) { store.api.del("/api/me/oauth-grants/" + java.net.URLEncoder.encode(g.str("client_id"), "UTF-8")); load() } }, small = true, kind = BtnKind.Ghost) })
    }
}

// ---------- 空间 ----------

@Composable
private fun ColumnScope.SpacesPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var sel by remember { mutableStateOf(store.currentSpaceId) }
    var members by remember { mutableStateOf<List<JObj>>(emptyList()) }
    var name by remember { mutableStateOf("") }
    var instr by remember { mutableStateOf("") }
    var pickRole by remember { mutableStateOf<String?>(null) }
    var addUser by remember { mutableStateOf(false) }
    var newSpace by remember { mutableStateOf(false) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    val entry = store.spaces.firstOrNull { it.space.id == sel }
    val manage = roleAtLeast(entry?.role ?: "", "admin")
    suspend fun load() {
        runCatching { members = store.api.get("/api/spaces/$sel/members").arr("members").map { it.asObj() } }
        runCatching {
            val all = store.api.get("/api/spaces").arr("spaces").map { it.asObj() }.firstOrNull { it.obj("space").str("id") == sel }
            instr = all?.obj("space")?.obj("settings")?.str("agent_instructions") ?: all?.obj("settings")?.str("agent_instructions") ?: ""
        }
        name = entry?.space?.name ?: ""
    }
    LaunchedEffect(sel) { load() }
    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.padding(vertical = 6.dp)) {
        for (e in store.spaces) Chip(e.space.name, bg = if (e.space.id == sel) Ln.colors.accentSoft else Ln.colors.bgActive) { sel = e.space.id }
        Chip("+ " + s["nav.newSpace"]) { newSpace = true }
    }
    if (entry == null) return
    if (manage && entry.space.kind != "personal") {
        Field(name, { name = it }, label = s["common.name"])
        Spacer(Modifier.height(8.dp))
    }
    Field(instr, { instr = it }, label = s["settings.spaceInstructions"], placeholder = s["settings.spaceInstructionsPh"], singleLine = false, minLines = 3, enabled = manage)
    Spacer(Modifier.height(8.dp))
    if (manage) Btn(s["common.save"], {
        store.act(scope, s, s["common.saved"]) {
            store.api.patch("/api/spaces/$sel", mapOf("name" to name, "settings" to mapOf("agent_instructions" to instr)))
            store.loadSpaces()
        }
    }, kind = BtnKind.Primary)
    if (entry.space.kind != "personal") {
        SectionLabel(s["settings.members"], Modifier.padding(start = 0.dp)) { if (manage) IconBtn("plus", { addUser = true }, size = 30.dp) }
        for (m in members) {
            val u = m.obj("user")
            val uid = u.str("id", m.str("user_id"))
            ListRow(
                u.str("display_name").ifEmpty { u.str("username").ifEmpty { store.userName(uid) } }, leading = { Avatar(store.userName(uid), 26.dp) },
                trailing = { Chip(s["share.roles.${m.str("role")}"].takeIf { m.str("role") != "owner" } ?: m.str("role")) { if (manage && m.str("role") != "owner") pickRole = uid } },
            )
        }
        Spacer(Modifier.height(12.dp))
        if (entry.role == "owner") Btn(s["settings.deleteSpace"], {
            confirm = ConfirmRequest(s["settings.deleteSpace"], entry.space.name, s["common.delete"], true) {
                store.act(scope, s) { store.api.del("/api/spaces/$sel"); store.loadSpaces(); sel = store.spaces.firstOrNull()?.space?.id ?: "" }
            }
        }, kind = BtnKind.Danger)
        else Btn(s["settings.leave"], {
            confirm = ConfirmRequest(s["settings.leave"], entry.space.name, s["settings.leave"], true) {
                store.act(scope, s) { store.api.del("/api/spaces/$sel/members/${store.me?.id}"); store.loadSpaces() }
            }
        }, kind = BtnKind.Ghost)
    }
    pickRole?.let { uid ->
        ActionSheet(
            listOf("admin", "editor", "commenter", "viewer").map { r -> MenuItem(s["share.roles.$r"]) { store.act(scope, s) { store.api.put("/api/spaces/$sel/members/$uid", mapOf("role" to r)); load() } } } +
                MenuItem(separator = true) + MenuItem(s["common.remove"], "trash", danger = true) { store.act(scope, s) { store.api.del("/api/spaces/$sel/members/$uid"); load() } },
            { pickRole = null },
        )
    }
    if (addUser) ActionSheet(store.users.values.filter { u -> members.none { it.obj("user").str("id", it.str("user_id")) == u.id } }.map { u ->
        MenuItem(u.name, "user") { store.act(scope, s) { store.api.put("/api/spaces/$sel/members/${u.id}", mapOf("role" to "editor")); load() } }
    }, { addUser = false }, s["settings.pickUser"])
    if (newSpace) PromptDialog(s["nav.newSpace"], onDismiss = { newSpace = false }) { n ->
        if (n.isNotBlank()) store.act(scope, s) {
            val r = store.api.post("/api/spaces", mapOf("name" to n.trim()))
            store.loadSpaces()
            sel = r.obj("space").str("id", sel)
        }
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

// ---------- 智能体指令 ----------

@Composable
private fun ColumnScope.AgentPrefsPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var text by remember { mutableStateOf("") }
    LaunchedEffect(Unit) { runCatching { text = store.api.get("/api/agent/instructions").str("instructions") } }
    Faint(s["settings.agentInstructionsTip"], size = 13.sp)
    Spacer(Modifier.height(8.dp))
    Field(text, { text = it }, placeholder = s["settings.agentInstructionsPh"], singleLine = false, minLines = 6)
    Spacer(Modifier.height(10.dp))
    Btn(s["common.save"], { store.act(scope, s, s["common.saved"]) { store.api.put("/api/agent/instructions", mapOf("instructions" to text)) } }, kind = BtnKind.Primary)
}

// ---------- 日记与模板（§13.6，空间级设置） ----------

@Composable
private fun ColumnScope.DailyPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var format by remember { mutableStateOf("YYYY-MM-DD") }
    var parent by remember { mutableStateOf("") }
    var template by remember { mutableStateOf("") }
    var tplParent by remember { mutableStateOf("") }
    var openOnStart by remember { mutableStateOf(false) }
    var pick by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(store.currentSpaceId) {
        runCatching {
            val d = store.api.get("/api/daily/settings", mapOf("space" to store.currentSpaceId)).let { it.obj("settings").ifEmpty { it } }
            format = d.str("format", "YYYY-MM-DD"); parent = d.str("parent_id"); template = d.str("template_id")
            openOnStart = d.bool("open_on_start")
        }
        runCatching {
            val t = store.api.get("/api/templates/settings", mapOf("space" to store.currentSpaceId)).let { it.obj("settings").ifEmpty { it } }
            tplParent = t.str("parent_id")
        }
    }
    fun title(id: String) = store.pages[id]?.title?.ifEmpty { s["common.untitled"] } ?: s["common.none"]
    SectionLabel(s["android.daily.title"], Modifier.padding(start = 0.dp))
    Field(format, { format = it }, label = s["android.daily.format"])
    ListRow(title(parent), subtitle = s["android.daily.parent"], icon = "folder") { pick = "parent" }
    ListRow(title(template), subtitle = s["android.daily.template"], icon = "template") { pick = "template" }
    SettingRow(s["android.daily.open_on_start"]) { LnSwitch(openOnStart, { openOnStart = it }) }
    SectionLabel(s["android.templates.title"], Modifier.padding(start = 0.dp))
    ListRow(title(tplParent), subtitle = s["android.templates.parent"], icon = "folder") { pick = "tpl" }
    Spacer(Modifier.height(10.dp))
    Btn(s["common.save"], {
        store.act(scope, s, s["common.saved"]) {
            // §13.7.1：GET|PUT /api/daily/settings?space=、/api/templates/settings?space=（要空间管理员）
            store.api.request("PUT", "/api/daily/settings", mapOf("parent_id" to parent, "format" to format, "template_id" to template, "open_on_start" to openOnStart), mapOf("space" to store.currentSpaceId))
            store.api.request("PUT", "/api/templates/settings", mapOf("parent_id" to tplParent), mapOf("space" to store.currentSpaceId))
            AppState.prefs().edit().putBoolean("daily.open.${store.ws.id}", openOnStart).apply()
        }
    }, kind = BtnKind.Primary)
    pick?.let { what ->
        cn.lemonit.note.ui.screens.PagePicker(store, s["android.daily.pick"], onDismiss = { pick = null }) { p ->
            val id = p?.id ?: ""
            when (what) {
                "parent" -> parent = id
                "template" -> template = id
                else -> tplParent = id
            }
        }
    }
}

// ---------- 导入（§7.8：手机上从文件选择器选导出包） ----------

@Composable
private fun ColumnScope.ImportPage(store: WorkspaceStore) {
    val s = Ln.s
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    var kind by remember { mutableStateOf("notion_zip") }
    var parent by remember { mutableStateOf<cn.lemonit.note.data.PageMeta?>(null) }
    var pickParent by remember { mutableStateOf(false) }
    var job by remember { mutableStateOf<JObj?>(null) }
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        store.act(scope, s) {
            val (path, _, _) = withContext(Dispatchers.IO) { cn.lemonit.note.ui.page.copyToCache(ctx, uri) }
            val r = try {
                LemonCore.obj("import.start", mapOf("ws" to store.ws.id, "kind" to kind, "source_path" to path, "parent_id" to parent?.id, "space_id" to store.currentSpaceId))
            } catch (e: RpcException) {
                if (e.code != RpcException.NOT_IMPLEMENTED) throw e
                // 核心没接上 import.start：作为附件上传后走服务器的导入任务不可行（需要 multipart），提示用户
                throw RpcException("not_implemented", s["android.import.unavailable"])
            }
            job = r
        }
    }
    LaunchedEffect(job?.str("task", job?.str("job") ?: "")) {
        val id = job?.str("task", job?.str("id") ?: "") ?: return@LaunchedEffect
        while (true) {
            kotlinx.coroutines.delay(1500)
            val t = AppState.tasks[id] ?: continue
            job = t
            if (t.str("status") == "done" || t.str("status") == "failed") break
        }
    }
    Segmented(listOf("notion_zip" to "Notion", "obsidian" to "Obsidian", "markdown" to "Markdown", "csv" to "CSV"), kind, { kind = it })
    Spacer(Modifier.height(8.dp))
    ListRow(parent?.title ?: s["io.spaceRoot"], subtitle = s["io.target"], icon = "folder") { pickParent = true }
    Spacer(Modifier.height(8.dp))
    Btn(s["android.import.choose"], { launcher.launch(if (kind == "csv") "text/*" else "*/*") }, Modifier.fillMaxWidth(), kind = BtnKind.Primary, icon = "upload")
    job?.let { j ->
        Spacer(Modifier.height(12.dp))
        val p = j.obj("progress")
        Txt(j.str("status") + " · " + p.str("phase") + " " + p.long("done") + "/" + p.long("total"), size = 13.sp)
        j.obj("report").takeIf { it.isNotEmpty() }?.let { r ->
            Faint("pages ${r.long("pages")} · databases ${r.long("databases")} · files ${r.long("files")}", size = 12.sp)
            for (w in r.arr("warnings").take(30)) Faint(w.asObj().str("message").ifEmpty { w.asObj().str("code") } + " " + w.asObj().str("path"), size = 11.sp)
        }
    }
    if (pickParent) cn.lemonit.note.ui.screens.PagePicker(store, s["io.target"], onDismiss = { pickParent = false }) { parent = it }
}

// ---------- 关于与诊断（§14.8 资源计数） ----------

@Composable
private fun ColumnScope.AboutPage(store: WorkspaceStore) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var logs by remember { mutableStateOf<List<JObj>>(emptyList()) }
    SettingRow("Lemon Note") { Faint(LemonCore.uiVersion()) }
    SettingRow(s["android.about.core"]) { Faint(LemonCore.hello.str("version").ifEmpty { "-" }) }
    SettingRow(s["android.about.server"]) { Faint(store.ws.url) }
    SettingRow(s["android.about.device"]) { Faint("Android ${Build.VERSION.RELEASE} · ${LemonCore.deviceName()}") }
    SectionLabel(s["android.about.diagnostics"], Modifier.padding(start = 0.dp))
    val counters = AppState.counters
    for (k in listOf("page_view", "block_view", "scene", "bitmap")) SettingRow(s["android.about.count.$k"]) { Txt((counters[k] ?: 0).toString()) }
    SettingRow(s["android.about.bitmap_cache"]) { Txt(Images.liveCount().toString()) }
    SettingRow(s["android.about.scene_cache"]) { Txt(Renderer.liveCount().toString()) }
    val rt = Runtime.getRuntime()
    SettingRow(s["android.about.memory"]) { Txt(((rt.totalMemory() - rt.freeMemory()) / 1048576).toString() + " MB") }
    Spacer(Modifier.height(8.dp))
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Btn(s["android.about.trim"], { cn.lemonit.note.MainActivity.onMemoryPressure(android.content.ComponentCallbacks2.TRIM_MEMORY_UI_HIDDEN) }, small = true)
        Btn(s["android.about.logs"], { scope.launch { logs = runCatching { LemonCore.obj("core.logs", mapOf("tail" to 200)).arr("lines").map { it.asObj() } }.getOrDefault(emptyList()) } }, small = true)
    }
    for (l in logs.takeLast(200)) Txt(l.str("level") + " " + l.str("text"), Modifier.padding(top = 2.dp), size = 11.sp, color = if (l.str("level") == "error") Ln.colors.danger else Ln.colors.text2)
}

