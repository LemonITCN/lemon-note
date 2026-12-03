package cn.lemonit.note.ui.screens

import android.util.Base64
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.int
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.Workspace
import cn.lemonit.note.data.errorText
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch

/**
 * 添加服务器（§8.1、§19.1）：填地址 → 选缓存模式 → 登录（口令 + 两步验证，必要时绑定两步验证、改口令）→ 完成。
 * 证书不受信时显示指纹，用户确认后 server.trust 再继续。
 */
@Composable
fun AddServerFlow(onDone: () -> Unit, onCancel: (() -> Unit)?) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var step by remember { mutableStateOf(0) }
    var url by remember { mutableStateOf("") }
    var mode by remember { mutableStateOf("ondemand") }
    var limit by remember { mutableStateOf("2048") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var tls by remember { mutableStateOf<JObj?>(null) }
    var ws by remember { mutableStateOf<String?>(null) }

    fun add() {
        busy = true
        error = null
        scope.launch {
            try {
                val r = LemonCore.obj(
                    "ws.add_server",
                    mapOf("url" to url.trim(), "cache_mode" to mode, "cache_limit_mb" to (if (mode == "ondemand") limit.toLongOrNull() else null)),
                )
                val w = Workspace.from(r.obj("ws"))
                AppState.upsertWorkspace(w)
                ws = w.id
                step = 2
            } catch (e: RpcException) {
                when (e.code) {
                    RpcException.TLS_UNTRUSTED -> tls = e.extra
                    "http_3xx" -> {
                        val loc = e.extra.str("location")
                        error = s.t("android.server.redirect", "url" to loc)
                        if (loc.startsWith("https://")) url = loc.split("/").take(3).joinToString("/")
                    }
                    else -> error = errorText(e, s)
                }
            } finally {
                busy = false
            }
        }
    }

    Column(Modifier.fillMaxSize().background(Ln.colors.bg).statusBarsPadding().imePadding()) {
        Row(Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            if (step == 1 || (step == 0 && onCancel != null)) IconBtn("chevron-left", { if (step == 1) step = 0 else onCancel?.invoke() })
        }
        Column(
            Modifier.fillMaxWidth().weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Column(Modifier.widthIn(max = 440.dp).fillMaxWidth()) {
                Spacer(Modifier.height(24.dp))
                LnIcon("logo", 44.dp, Ln.colors.text)
                Spacer(Modifier.height(16.dp))
                when (step) {
                    0 -> {
                        Txt(s["android.server.add_title"], size = 24.sp, weight = FontWeight.SemiBold)
                        Spacer(Modifier.height(6.dp))
                        Faint(s["android.server.add_hint"], size = 14.sp)
                        Spacer(Modifier.height(24.dp))
                        Field(
                            url, { url = it; error = null }, label = s["android.server.address"], placeholder = "https://note.example.com",
                            keyboard = KeyboardType.Uri, imeAction = ImeAction.Next, onDone = { if (url.isNotBlank()) step = 1 },
                        )
                        Spacer(Modifier.height(20.dp))
                        Btn(s["common.next"], { step = 1 }, Modifier.fillMaxWidth(), kind = BtnKind.Primary, enabled = url.isNotBlank())
                    }
                    1 -> {
                        Txt(s["android.cache.title"], size = 24.sp, weight = FontWeight.SemiBold)
                        Spacer(Modifier.height(20.dp))
                        ModeCard("full", mode == "full", s["android.cache.full"], s["android.cache.full_desc"]) { mode = "full" }
                        Spacer(Modifier.height(10.dp))
                        ModeCard("ondemand", mode == "ondemand", s["android.cache.ondemand"], s["android.cache.ondemand_desc"]) { mode = "ondemand" }
                        if (mode == "ondemand") {
                            Spacer(Modifier.height(14.dp))
                            Field(limit, { limit = it.filter(Char::isDigit) }, label = s["android.cache.limit"], keyboard = KeyboardType.Number)
                        }
                        Spacer(Modifier.height(20.dp))
                        Btn(s["common.next"], ::add, Modifier.fillMaxWidth(), kind = BtnKind.Primary, loading = busy)
                    }
                    else -> ws?.let { id -> LoginForm(id, onDone) }
                }
                error?.let {
                    Spacer(Modifier.height(14.dp))
                    Txt(it, color = Ln.colors.danger, size = 14.sp)
                }
                Spacer(Modifier.height(40.dp))
            }
        }
    }

    tls?.let { info ->
        TrustDialog(info, url, onCancel = { tls = null }) {
            tls = null
            add()
        }
    }
}

@Composable
private fun ModeCard(@Suppress("UNUSED_PARAMETER") key: String, selected: Boolean, title: String, desc: String, onClick: () -> Unit) {
    val c = Ln.colors
    Row(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp))
            .border(if (selected) 1.5.dp else 1.dp, if (selected) c.accent else c.border, RoundedCornerShape(8.dp))
            .background(if (selected) c.accentSoft else Color.Transparent).clickable(onClick = onClick).padding(14.dp),
    ) {
        Box(Modifier.size(18.dp).clip(RoundedCornerShape(9.dp)).border(1.5.dp, if (selected) c.accent else c.text3, RoundedCornerShape(9.dp)), contentAlignment = Alignment.Center) {
            if (selected) Box(Modifier.size(9.dp).clip(RoundedCornerShape(5.dp)).background(c.accent))
        }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Txt(title, weight = FontWeight.Medium)
            Spacer(Modifier.height(3.dp))
            Faint(desc, size = 13.sp)
        }
    }
}

/** 证书指纹确认（同 Lemi §4.4：指纹是证书 DER 的 SHA-256）。 */
@Composable
fun TrustDialog(info: JObj, url: String, onCancel: () -> Unit, onTrusted: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var busy by remember { mutableStateOf(false) }
    cn.lemonit.note.ui.components.LnDialog(onCancel) {
        Txt(s[if (info["changed"] == true) "android.tls.changed_title" else "android.tls.title"], size = 17.sp, weight = FontWeight.SemiBold)
        Spacer(Modifier.height(8.dp))
        Txt(s["android.tls.hint"], color = Ln.colors.text2, size = 14.sp)
        Spacer(Modifier.height(12.dp))
        SelectionContainer {
            Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(6.dp)).background(Ln.colors.bgSunken).padding(10.dp)) {
                Txt(info.str("fingerprint"), size = 12.sp, color = Ln.colors.text)
                if (info.str("subject").isNotEmpty()) Faint(info.str("subject"), size = 12.sp)
            }
        }
        Spacer(Modifier.height(18.dp))
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
            Btn(s["common.cancel"], onCancel, kind = BtnKind.Ghost)
            Spacer(Modifier.width(8.dp))
            Btn(s["android.tls.trust"], {
                busy = true
                scope.launch {
                    try {
                        LemonCore.call("server.trust", mapOf("url" to url, "fingerprint" to info.str("fingerprint")))
                        onTrusted()
                    } catch (e: RpcException) {
                        Toasts.error(errorText(e, s))
                    } finally {
                        busy = false
                    }
                }
            }, kind = BtnKind.Primary, loading = busy)
        }
    }
}

/**
 * 登录（照 Lemi §6 的阶段：totp / totp_setup / must_change_password / done）。
 * 也用于令牌失效后的重新登录（用户名预填）。
 */
@Composable
fun LoginForm(wsId: String, onDone: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val wsInfo = AppState.workspaces.firstOrNull { it.id == wsId }
    var stage by remember { mutableStateOf("") }
    var username by remember { mutableStateOf(wsInfo?.username ?: "") }
    var password by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var newPw by remember { mutableStateOf("") }
    var newPw2 by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var setup by remember { mutableStateOf<JObj?>(null) }
    var recovery by remember { mutableStateOf<List<String>>(emptyList()) }
    val clip = LocalClipboardManager.current

    fun next(r: JObj) {
        stage = r.str("stage", "done")
        code = ""
        if (stage == "done" && recovery.isEmpty()) {
            AppState.reloadActive()
            onDone()
        }
        if (stage == "totp_setup") scope.launch {
            try {
                setup = LemonCore.obj("server.totp_setup", mapOf("ws" to wsId))
            } catch (e: RpcException) {
                error = errorText(e, s)
            }
        }
    }

    fun run(block: suspend () -> Unit) {
        busy = true
        error = null
        scope.launch {
            try {
                block()
            } catch (e: RpcException) {
                error = if (e.code == "too_many_attempts" && e.extra.int("retry_after") > 0)
                    s.t("android.login.retry_after", "n" to e.extra.int("retry_after")) else errorText(e, s)
            } finally {
                busy = false
            }
        }
    }

    Column(Modifier.fillMaxWidth()) {
        Txt(wsInfo?.name?.ifEmpty { null } ?: wsInfo?.url ?: "", size = 13.sp, color = Ln.colors.text3)
        Spacer(Modifier.height(4.dp))
        when {
            recovery.isNotEmpty() -> {
                Txt(s["settings.recoveryCodes"], size = 24.sp, weight = FontWeight.SemiBold)
                Spacer(Modifier.height(8.dp))
                Faint(s["settings.recoveryTip"], size = 14.sp)
                Spacer(Modifier.height(14.dp))
                SelectionContainer {
                    Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(6.dp)).background(Ln.colors.bgSunken).padding(12.dp)) {
                        for (rc in recovery) Txt(rc, size = 15.sp)
                    }
                }
                Spacer(Modifier.height(12.dp))
                Btn(s["common.copy"], { clip.setText(AnnotatedString(recovery.joinToString("\n"))); Toasts.ok(s["common.copied"]) }, Modifier.fillMaxWidth(), icon = "copy")
                Spacer(Modifier.height(10.dp))
                Btn(s["common.done"], {
                    recovery = emptyList()
                    if (stage == "done") {
                        AppState.reloadActive()
                        onDone()
                    }
                }, Modifier.fillMaxWidth(), kind = BtnKind.Primary)
            }
            stage == "totp" -> {
                Txt(s["login.mfaTitle"], size = 24.sp, weight = FontWeight.SemiBold)
                Spacer(Modifier.height(6.dp))
                Faint(s["login.mfaHint"], size = 14.sp)
                Spacer(Modifier.height(20.dp))
                Field(code, { code = it.trim() }, placeholder = "123456", keyboard = KeyboardType.Ascii, imeAction = ImeAction.Done,
                    onDone = { run { next(LemonCore.obj("server.mfa", mapOf("ws" to wsId, "code" to code))) } })
                Spacer(Modifier.height(20.dp))
                Btn(s["login.verify"], { run { next(LemonCore.obj("server.mfa", mapOf("ws" to wsId, "code" to code))) } },
                    Modifier.fillMaxWidth(), kind = BtnKind.Primary, loading = busy, enabled = code.isNotEmpty())
            }
            stage == "totp_setup" -> {
                Txt(s["android.login.totp_setup"], size = 24.sp, weight = FontWeight.SemiBold)
                Spacer(Modifier.height(6.dp))
                Faint(s["android.login.totp_setup_hint"], size = 14.sp)
                Spacer(Modifier.height(16.dp))
                setup?.let { st ->
                    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { QrView(st.obj("qr"), 200.dp) }
                    Spacer(Modifier.height(10.dp))
                    SelectionContainer { Txt(st.str("secret"), size = 13.sp, color = Ln.colors.text2) }
                }
                Spacer(Modifier.height(16.dp))
                Field(code, { code = it.trim() }, placeholder = "123456", keyboard = KeyboardType.Number)
                Spacer(Modifier.height(20.dp))
                Btn(s["login.verify"], {
                    run {
                        val r = LemonCore.obj("server.totp_confirm", mapOf("ws" to wsId, "code" to code))
                        recovery = r.arr("recovery_codes").map { it.asStr() }
                        next(r)
                    }
                }, Modifier.fillMaxWidth(), kind = BtnKind.Primary, loading = busy, enabled = code.length >= 6)
            }
            stage == "must_change_password" -> {
                Txt(s["android.login.change_password"], size = 24.sp, weight = FontWeight.SemiBold)
                Spacer(Modifier.height(20.dp))
                Field(newPw, { newPw = it }, label = s["android.login.new_password"], password = true)
                Spacer(Modifier.height(12.dp))
                Field(newPw2, { newPw2 = it }, label = s["setup.password2"], password = true)
                Spacer(Modifier.height(20.dp))
                Btn(s["common.save"], {
                    if (newPw != newPw2) error = s["setup.mismatch"] else run {
                        next(LemonCore.obj("server.change_password", mapOf("ws" to wsId, "old" to password, "new" to newPw)))
                    }
                }, Modifier.fillMaxWidth(), kind = BtnKind.Primary, loading = busy, enabled = newPw.isNotEmpty())
            }
            else -> {
                Txt(s["login.title"], size = 24.sp, weight = FontWeight.SemiBold)
                Spacer(Modifier.height(20.dp))
                Field(username, { username = it }, label = s["login.username"], imeAction = ImeAction.Next)
                Spacer(Modifier.height(12.dp))
                Field(password, { password = it }, label = s["login.password"], password = true, imeAction = ImeAction.Done,
                    onDone = { run { next(LemonCore.obj("server.login", mapOf("ws" to wsId, "username" to username.trim(), "password" to password, "device_name" to LemonCore.deviceName()))) } })
                Spacer(Modifier.height(20.dp))
                Btn(s["login.submit"], {
                    run { next(LemonCore.obj("server.login", mapOf("ws" to wsId, "username" to username.trim(), "password" to password, "device_name" to LemonCore.deviceName()))) }
                }, Modifier.fillMaxWidth(), kind = BtnKind.Primary, loading = busy, enabled = username.isNotBlank() && password.isNotEmpty())
            }
        }
        error?.let {
            Spacer(Modifier.height(14.dp))
            Txt(it, color = Ln.colors.danger, size = 14.sp)
        }
    }
}

/** 二维码位图（Lemi §4.4 QR：{size, bits}，按行每格一位，高位在前，四周留 4 格白边）。 */
@Composable
fun QrView(qr: JObj, size: androidx.compose.ui.unit.Dp) {
    val n = qr.int("size")
    val bits = remember(qr) { runCatching { Base64.decode(qr.str("bits"), Base64.DEFAULT) }.getOrNull() }
    Canvas(Modifier.size(size).background(Color.White)) {
        if (n <= 0 || bits == null) return@Canvas
        val cells = n + 8
        val cell = this.size.width / cells
        for (y in 0 until n) for (x in 0 until n) {
            if (QrBits.isDark(bits, n, x, y)) drawRect(Color.Black, Offset((x + 4) * cell, (y + 4) * cell), Size(cell + 0.5f, cell + 0.5f))
        }
    }
}

object QrBits {
    fun isDark(bits: ByteArray, size: Int, x: Int, y: Int): Boolean {
        val i = y * size + x
        val b = bits.getOrNull(i / 8)?.toInt() ?: return false
        return (b shr (7 - i % 8)) and 1 == 1
    }
}

/** 重新登录（设备令牌失效时，§8.1）：外箱保留，登录后自动补传。 */
@Composable
fun ReloginScreen(ws: Workspace, onSwitch: () -> Unit) {
    val s = Ln.s
    Column(Modifier.fillMaxSize().background(Ln.colors.bg).statusBarsPadding().imePadding().verticalScroll(rememberScrollState()).padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally) {
        Column(Modifier.widthIn(max = 440.dp).fillMaxWidth()) {
            Spacer(Modifier.height(32.dp))
            LnIcon("logo", 44.dp, Ln.colors.text)
            Spacer(Modifier.height(16.dp))
            Faint(s["android.login.expired"], size = 14.sp)
            Spacer(Modifier.height(12.dp))
            LoginForm(ws.id) {}
            Spacer(Modifier.height(24.dp))
            if (AppState.workspaces.size > 1) Btn(s["android.ws.switch"], onSwitch, Modifier.fillMaxWidth(), kind = BtnKind.Ghost)
        }
    }
}
