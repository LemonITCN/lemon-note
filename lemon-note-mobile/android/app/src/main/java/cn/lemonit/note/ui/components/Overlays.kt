package cn.lemonit.note.ui.components

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.delay

/** 底部弹出面板（手机上的菜单、属性、反向链接等都用它，同 Notion 安卓版）。 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun Sheet(
    onDismiss: () -> Unit,
    title: String? = null,
    fullHeight: Boolean = false,
    scroll: Boolean = true,
    content: @Composable ColumnScope.() -> Unit,
) {
    val state = rememberModalBottomSheetState(skipPartiallyExpanded = fullHeight)
    val c = Ln.colors
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = state,
        containerColor = c.bgElev,
        contentColor = c.text,
        scrimColor = c.overlay,
        shape = RoundedCornerShape(topStart = 12.dp, topEnd = 12.dp),
        dragHandle = {
            Box(Modifier.padding(top = 8.dp, bottom = 4.dp).size(36.dp, 4.dp).clip(RoundedCornerShape(2.dp)).background(c.borderStrong))
        },
        contentWindowInsets = { WindowInsets(0, 0, 0, 0) },
    ) {
        Column(
            Modifier.fillMaxWidth()
                .let { if (fullHeight) it.fillMaxSize() else it }
                .navigationBarsPadding().imePadding(),
        ) {
            if (title != null) {
                Txt(title, Modifier.padding(horizontal = 16.dp, vertical = 10.dp), weight = FontWeight.SemiBold, size = 16.sp)
            }
            if (scroll && !fullHeight) Column(Modifier.verticalScroll(rememberScrollState()).padding(bottom = 12.dp), content = content)
            else Column(Modifier.weight(1f, fill = false).padding(bottom = 12.dp), content = content)
        }
    }
}

/** 菜单项。heading 与 separator 只用于分组。 */
data class MenuItem(
    val label: String = "",
    val icon: String? = null,
    val checked: Boolean = false,
    val danger: Boolean = false,
    val disabled: Boolean = false,
    val hint: String? = null,
    val heading: Boolean = false,
    val separator: Boolean = false,
    val run: (() -> Unit)? = null,
)

/** 动作面板：菜单在手机上以底部面板出现。点一项先关面板再执行。 */
@Composable
fun ActionSheet(items: List<MenuItem>, onDismiss: () -> Unit, title: String? = null) {
    Sheet(onDismiss, title) { MenuList(items, onDismiss) }
}

@Composable
fun MenuList(items: List<MenuItem>, onDismiss: () -> Unit) {
    val c = Ln.colors
    for (it in items) {
        when {
            it.separator -> HLine(Modifier.padding(vertical = 4.dp))
            it.heading -> SectionLabel(it.label)
            else -> ListRow(
                it.label, icon = it.icon, danger = it.danger,
                subtitle = it.hint,
                trailing = if (it.checked) ({ LnIcon("check", 18.dp, c.accent) }) else null,
                onClick = if (it.disabled) null else ({ onDismiss(); it.run?.invoke() }),
            )
        }
    }
}

// ---------- 对话框 ----------

@Composable
fun LnDialog(onDismiss: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    Dialog(onDismiss, DialogProperties(usePlatformDefaultWidth = false)) {
        Column(
            Modifier.padding(24.dp).widthIn(max = 440.dp).fillMaxWidth()
                .shadow(16.dp, RoundedCornerShape(10.dp)).clip(RoundedCornerShape(10.dp))
                .background(Ln.colors.bgElev).padding(20.dp),
            content = content,
        )
    }
}

data class ConfirmRequest(
    val title: String,
    val message: String = "",
    val ok: String = "",
    val danger: Boolean = false,
    val onOk: () -> Unit,
)

@Composable
fun ConfirmDialog(req: ConfirmRequest, onDismiss: () -> Unit) {
    val s = Ln.s
    LnDialog(onDismiss) {
        Txt(req.title, size = 17.sp, weight = FontWeight.SemiBold)
        if (req.message.isNotEmpty()) {
            Spacer(Modifier.height(8.dp))
            Txt(req.message, color = Ln.colors.text2)
        }
        Spacer(Modifier.height(20.dp))
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
            Btn(s["common.cancel"], onDismiss, kind = BtnKind.Ghost)
            Spacer(Modifier.width(8.dp))
            Btn(req.ok.ifEmpty { s["common.ok"] }, { onDismiss(); req.onOk() }, kind = if (req.danger) BtnKind.Danger else BtnKind.Primary)
        }
    }
}

/** 单行输入对话框（重命名、新建空间、输入链接等）。 */
@Composable
fun PromptDialog(title: String, initial: String = "", placeholder: String = "", ok: String = "", onDismiss: () -> Unit, onOk: (String) -> Unit) {
    var v by remember { mutableStateOf(initial) }
    val focus = remember { FocusRequester() }
    val s = Ln.s
    LnDialog(onDismiss) {
        Txt(title, size = 17.sp, weight = FontWeight.SemiBold)
        Spacer(Modifier.height(14.dp))
        Field(v, { v = it }, placeholder = placeholder, focus = focus, onDone = { onDismiss(); onOk(v) })
        Spacer(Modifier.height(20.dp))
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
            Btn(s["common.cancel"], onDismiss, kind = BtnKind.Ghost)
            Spacer(Modifier.width(8.dp))
            Btn(ok.ifEmpty { s["common.ok"] }, { onDismiss(); onOk(v) }, kind = BtnKind.Primary)
        }
    }
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
}

// ---------- 轻提示（§14.6：底部居中，3 秒消失） ----------

enum class ToastKind { Info, Success, Error }

object Toasts {
    data class T(val id: Long, val text: String, val kind: ToastKind)

    val items = mutableStateListOf<T>()
    private var seq = 0L

    fun show(text: String, kind: ToastKind = ToastKind.Info) {
        if (text.isBlank()) return
        if (items.any { it.text == text }) return
        items.add(T(++seq, text, kind))
        if (items.size > 3) items.removeAt(0)
    }

    fun info(t: String) = show(t, ToastKind.Info)
    fun ok(t: String) = show(t, ToastKind.Success)
    fun error(t: String) = show(t, ToastKind.Error)
}

@Composable
fun ToastHost(modifier: Modifier = Modifier) {
    val c = Ln.colors
    Column(modifier.fillMaxWidth().padding(bottom = 88.dp, start = 24.dp, end = 24.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        for (t in Toasts.items.toList()) {
            key(t.id) {
                var visible by remember { mutableStateOf(true) }
                LaunchedEffect(t.id) {
                    delay(3000)
                    visible = false
                    delay(200)
                    Toasts.items.remove(t)
                }
                AnimatedVisibility(visible, enter = fadeIn(), exit = fadeOut()) {
                    Row(
                        Modifier.padding(top = 6.dp).heightIn(min = 40.dp).widthIn(max = 480.dp)
                            .shadow(8.dp, RoundedCornerShape(8.dp)).clip(RoundedCornerShape(8.dp))
                            .background(if (c.dark) Color(0xFF353535) else Color(0xFF2B2B2A))
                            .padding(horizontal = 14.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        val (icon, tint) = when (t.kind) {
                            ToastKind.Success -> "success" to c.success
                            ToastKind.Error -> "error" to c.danger
                            ToastKind.Info -> "info" to Color(0xFFBDBDBA)
                        }
                        LnIcon(icon, 17.dp, tint)
                        Spacer(Modifier.width(8.dp))
                        Txt(t.text, size = 14.sp, color = Color.White, maxLines = 4)
                    }
                }
            }
        }
    }
}

@Composable
private fun key(k: Any, content: @Composable () -> Unit) = androidx.compose.runtime.key(k) { content() }
