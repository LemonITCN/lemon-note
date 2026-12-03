package cn.lemonit.note.ui.components

import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Fill
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.Seg
import cn.lemonit.note.core.VIcon
import cn.lemonit.note.ui.theme.Ln
import cn.lemonit.note.ui.theme.LocalIcons
import java.util.WeakHashMap

// ---------- 图标 ----------

private val pathCache = WeakHashMap<List<Seg>, Path>()

/** 路径命令转 Compose Path（按命令列表缓存，图标与 Scene 共用）。 */
fun segsToPath(segs: List<Seg>): Path = pathCache.getOrPut(segs) {
    Path().apply {
        for (s in segs) {
            val v = s.v
            when (s.op) {
                'M' -> moveTo(v[0], v[1])
                'L' -> lineTo(v[0], v[1])
                'Q' -> quadraticTo(v[0], v[1], v[2], v[3])
                'C' -> cubicTo(v[0], v[1], v[2], v[3], v[4], v[5])
                'Z' -> close()
            }
        }
    }
}

/** 核心下发的图标（§12.2）：描边线宽 1.6（24 视窗下），圆角端点与连接。 */
@Composable
fun LnIcon(name: String, size: Dp = 18.dp, tint: Color = Ln.colors.text2, modifier: Modifier = Modifier) {
    val icon = LocalIcons.current[name]
    Canvas(modifier.size(size)) {
        if (icon != null) drawVIcon(icon, tint)
    }
}

fun androidx.compose.ui.graphics.drawscope.DrawScope.drawVIcon(icon: VIcon, tint: Color) {
    val s = minOf(size.width / icon.w, size.height / icon.h)
    scale(s, s, pivot = Offset.Zero) {
        for (p in icon.parts) {
            val base = p.color?.let { Color(it) } ?: icon.color?.let { Color(it) } ?: tint
            val col = base.copy(alpha = base.alpha * p.opacity)
            val path = segsToPath(p.segs)
            if (p.fill) drawPath(path, col, style = Fill)
            if (p.stroke) drawPath(
                path, col,
                style = Stroke(
                    width = 1.6f, cap = StrokeCap.Round, join = StrokeJoin.Round,
                    pathEffect = p.dash?.let { PathEffect.dashPathEffect(it) },
                ),
            )
        }
    }
}

// ---------- 文字 ----------

@Composable
fun Txt(
    text: String,
    modifier: Modifier = Modifier,
    size: TextUnit = Ln.type.ui,
    color: Color = Ln.colors.text,
    weight: FontWeight = FontWeight.Normal,
    maxLines: Int = Int.MAX_VALUE,
    align: TextAlign = TextAlign.Start,
    lineHeight: TextUnit = TextUnit.Unspecified,
) {
    BasicText(
        text, modifier,
        style = TextStyle(fontSize = size, color = color, fontWeight = weight, textAlign = align, lineHeight = lineHeight),
        maxLines = maxLines, overflow = TextOverflow.Ellipsis,
    )
}

@Composable
fun Faint(text: String, modifier: Modifier = Modifier, size: TextUnit = Ln.type.small, maxLines: Int = Int.MAX_VALUE) =
    Txt(text, modifier, size = size, color = Ln.colors.text3, maxLines = maxLines)

// ---------- 按钮 ----------

@Composable
fun IconBtn(
    icon: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    size: Dp = 40.dp,
    iconSize: Dp = 20.dp,
    tint: Color = Ln.colors.text2,
    active: Boolean = false,
    enabled: Boolean = true,
    badge: Int = 0,
    onLongClick: (() -> Unit)? = null,
) {
    Box(
        modifier
            .size(size)
            .clip(RoundedCornerShape(6.dp))
            .background(if (active) Ln.colors.bgActive else Color.Transparent)
            .combinedClickable(enabled = enabled, onClick = onClick, onLongClick = onLongClick),
        contentAlignment = Alignment.Center,
    ) {
        LnIcon(icon, iconSize, if (enabled) tint else tint.copy(alpha = 0.4f))
        if (badge > 0) {
            Box(
                Modifier.align(Alignment.TopEnd).padding(top = 4.dp, end = 3.dp)
                    .heightIn(min = 15.dp).widthIn(min = 15.dp)
                    .clip(RoundedCornerShape(8.dp)).background(Ln.colors.accent).padding(horizontal = 3.dp),
                contentAlignment = Alignment.Center,
            ) { Txt(if (badge > 99) "99+" else badge.toString(), size = 10.sp, color = Color.White) }
        }
    }
}

enum class BtnKind { Primary, Default, Ghost, Danger }

@Composable
fun Btn(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    kind: BtnKind = BtnKind.Default,
    enabled: Boolean = true,
    loading: Boolean = false,
    icon: String? = null,
    small: Boolean = false,
) {
    val c = Ln.colors
    val (bg, fg, border) = when (kind) {
        BtnKind.Primary -> Triple(c.accent, Color.White, Color.Transparent)
        BtnKind.Danger -> Triple(c.danger, Color.White, Color.Transparent)
        BtnKind.Ghost -> Triple(Color.Transparent, c.text2, Color.Transparent)
        BtnKind.Default -> Triple(c.bgElev, c.text, c.borderStrong)
    }
    Row(
        modifier
            .height(if (small) 32.dp else 42.dp)
            .clip(RoundedCornerShape(6.dp))
            .background(if (enabled) bg else bg.copy(alpha = bg.alpha * 0.5f))
            .border(1.dp, border, RoundedCornerShape(6.dp))
            .clickable(enabled = enabled && !loading, onClick = onClick)
            .padding(horizontal = if (small) 10.dp else 14.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.Center,
    ) {
        if (loading) {
            Spinner(16.dp, fg)
            Spacer(Modifier.width(8.dp))
        } else if (icon != null) {
            LnIcon(icon, 16.dp, fg)
            Spacer(Modifier.width(6.dp))
        }
        Txt(text, size = if (small) 13.sp else Ln.type.ui, color = if (enabled) fg else fg.copy(alpha = 0.6f), weight = FontWeight.Medium, maxLines = 1)
    }
}

@Composable
fun Spinner(size: Dp = 20.dp, color: Color = Ln.colors.text3) {
    val t = rememberInfiniteTransition(label = "spin")
    val a by t.animateFloat(0f, 360f, infiniteRepeatable(tween(900, easing = LinearEasing), RepeatMode.Restart), label = "a")
    Canvas(Modifier.size(size)) {
        drawArc(color, a, 270f, false, style = Stroke(width = size.toPx() / 9f, cap = StrokeCap.Round))
    }
}

// ---------- 输入 ----------

@Composable
fun Field(
    value: String,
    onChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    placeholder: String = "",
    label: String? = null,
    password: Boolean = false,
    singleLine: Boolean = true,
    keyboard: KeyboardType = KeyboardType.Text,
    imeAction: ImeAction = ImeAction.Default,
    onDone: (() -> Unit)? = null,
    focus: FocusRequester? = null,
    enabled: Boolean = true,
    minLines: Int = 1,
    leadingIcon: String? = null,
) {
    val c = Ln.colors
    Column(modifier) {
        if (label != null) {
            Txt(label, size = 13.sp, color = c.text2, weight = FontWeight.Medium)
            Spacer(Modifier.height(6.dp))
        }
        Row(
            Modifier.fillMaxWidth().heightIn(min = 42.dp)
                .clip(RoundedCornerShape(6.dp)).background(c.bgSunken.copy(alpha = if (c.dark) 1f else 0.6f))
                .border(1.dp, c.border, RoundedCornerShape(6.dp)).padding(horizontal = 12.dp, vertical = 10.dp),
            verticalAlignment = if (singleLine) Alignment.CenterVertically else Alignment.Top,
        ) {
            if (leadingIcon != null) {
                LnIcon(leadingIcon, 17.dp, c.text3)
                Spacer(Modifier.width(8.dp))
            }
            Box(Modifier.weight(1f)) {
                if (value.isEmpty() && placeholder.isNotEmpty()) Txt(placeholder, color = c.text3, maxLines = if (singleLine) 1 else 3)
                BasicTextField(
                    value = value, onValueChange = onChange, enabled = enabled,
                    singleLine = singleLine, minLines = minLines,
                    textStyle = TextStyle(fontSize = Ln.type.ui, color = c.text),
                    cursorBrush = SolidColor(c.accent),
                    visualTransformation = if (password) PasswordVisualTransformation() else VisualTransformation.None,
                    keyboardOptions = KeyboardOptions(keyboardType = if (password) KeyboardType.Password else keyboard, imeAction = imeAction),
                    keyboardActions = KeyboardActions(onAny = { onDone?.invoke() }),
                    modifier = Modifier.fillMaxWidth().let { if (focus != null) it.focusRequester(focus) else it },
                )
            }
        }
    }
}

@Composable
fun LnSwitch(checked: Boolean, onChange: (Boolean) -> Unit, enabled: Boolean = true) {
    val c = Ln.colors
    Box(
        Modifier.size(40.dp, 24.dp).clip(RoundedCornerShape(12.dp))
            .background(if (checked) c.accent else c.borderStrong)
            .clickable(enabled = enabled) { onChange(!checked) }
            .padding(3.dp),
        contentAlignment = if (checked) Alignment.CenterEnd else Alignment.CenterStart,
    ) { Box(Modifier.size(18.dp).clip(CircleShape).background(Color.White)) }
}

@Composable
fun Segmented(options: List<Pair<String, String>>, selected: String, onSelect: (String) -> Unit, modifier: Modifier = Modifier) {
    val c = Ln.colors
    Row(modifier.clip(RoundedCornerShape(6.dp)).background(c.bgSunken).padding(2.dp)) {
        for ((k, label) in options) {
            val on = k == selected
            Box(
                Modifier.weight(1f).height(32.dp).clip(RoundedCornerShape(5.dp))
                    .background(if (on) c.bgElev else Color.Transparent).clickable { onSelect(k) },
                contentAlignment = Alignment.Center,
            ) { Txt(label, size = 13.sp, color = if (on) c.text else c.text2, weight = if (on) FontWeight.Medium else FontWeight.Normal, maxLines = 1) }
        }
    }
}

@Composable
fun CheckBox(checked: Boolean, onChange: ((Boolean) -> Unit)?, size: Dp = 18.dp) {
    val c = Ln.colors
    Box(
        Modifier.size(size).clip(RoundedCornerShape(3.dp))
            .background(if (checked) c.accent else Color.Transparent)
            .border(if (checked) 0.dp else 1.5.dp, c.text3, RoundedCornerShape(3.dp))
            .let { if (onChange != null) it.clickable { onChange(!checked) } else it },
        contentAlignment = Alignment.Center,
    ) { if (checked) LnIcon("check", size - 4.dp, Color.White) }
}

// ---------- 列表行 ----------

@Composable
fun ListRow(
    title: String,
    modifier: Modifier = Modifier,
    icon: String? = null,
    iconTint: Color = Ln.colors.text2,
    leading: (@Composable () -> Unit)? = null,
    subtitle: String? = null,
    trailing: (@Composable RowScope.() -> Unit)? = null,
    danger: Boolean = false,
    selected: Boolean = false,
    onLongClick: (() -> Unit)? = null,
    onClick: (() -> Unit)? = null,
) {
    val c = Ln.colors
    Row(
        modifier.fillMaxWidth().heightIn(min = if (subtitle != null) 52.dp else 44.dp)
            .background(if (selected) c.bgActive else Color.Transparent)
            .let { if (onClick != null || onLongClick != null) it.combinedClickable(onClick = { onClick?.invoke() }, onLongClick = onLongClick) else it }
            .padding(horizontal = 16.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (leading != null) {
            leading()
            Spacer(Modifier.width(12.dp))
        } else if (icon != null) {
            LnIcon(icon, 20.dp, if (danger) c.danger else iconTint)
            Spacer(Modifier.width(12.dp))
        }
        Column(Modifier.weight(1f)) {
            Txt(title, color = if (danger) c.danger else c.text, maxLines = 2)
            if (subtitle != null) Faint(subtitle, maxLines = 2)
        }
        if (trailing != null) {
            Spacer(Modifier.width(8.dp))
            trailing()
        }
    }
}

@Composable
fun SectionLabel(text: String, modifier: Modifier = Modifier, trailing: (@Composable RowScope.() -> Unit)? = null) {
    Row(modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 16.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Txt(text, Modifier.weight(1f), size = 12.sp, color = Ln.colors.text3, weight = FontWeight.Medium)
        trailing?.invoke(this)
    }
}

@Composable
fun HLine(modifier: Modifier = Modifier) = Box(modifier.fillMaxWidth().height(1.dp).background(Ln.colors.border))

@Composable
fun Empty(text: String, icon: String = "info", modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth().padding(vertical = 48.dp, horizontal = 24.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        LnIcon(icon, 32.dp, Ln.colors.text3)
        Spacer(Modifier.height(10.dp))
        Txt(text, color = Ln.colors.text3, align = TextAlign.Center)
    }
}

/** 头像：有图片地址时由调用方传 [image]；否则取名字首字，底色按名字哈希或给定颜色。 */
@Composable
fun Avatar(name: String, size: Dp = 26.dp, color: Color? = null, ring: Color? = null) {
    val palette = listOf(0xFF2F6FDE, 0xFF2F8A5B, 0xFF7B5BD6, 0xFFD9730D, 0xFFC94F8B, 0xFFB59A12, 0xFF337EA9, 0xFF9F6B53)
    val bg = color ?: Color(palette[(name.hashCode() and 0x7fffffff) % palette.size])
    Box(
        Modifier.size(size).clip(CircleShape).background(bg)
            .let { if (ring != null) it.border(2.dp, ring, CircleShape) else it },
        contentAlignment = Alignment.Center,
    ) { Txt(name.trim().take(1).uppercase(), size = (size.value * 0.45f).sp, color = Color.White, weight = FontWeight.Medium) }
}

/** 浅色胶囊（标签、选项值）。 */
@Composable
fun Chip(text: String, bg: Color = Ln.colors.bgActive, fg: Color = Ln.colors.text, modifier: Modifier = Modifier, onClick: (() -> Unit)? = null) {
    Box(
        modifier.clip(RoundedCornerShape(4.dp)).background(bg)
            .let { if (onClick != null) it.clickable(onClick = onClick) else it }
            .padding(horizontal = 7.dp, vertical = 2.dp),
    ) { Txt(text, size = 13.sp, color = fg, maxLines = 1) }
}

/** 一条细的状态横条（页面顶部的提示）。 */
@Composable
fun Banner(text: String, bg: Color, fg: Color = Color.White, actions: @Composable RowScope.() -> Unit = {}) {
    Row(Modifier.fillMaxWidth().background(bg).padding(horizontal = 12.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        Txt(text, Modifier.weight(1f), size = 13.sp, color = fg)
        actions()
    }
}

/** 统一的内容边距。 */
val ScreenPadding = PaddingValues(horizontal = 16.dp)

/** 点击不出波纹（自绘的按下背景已经足够）。 */
@Composable
fun Modifier.plainClick(onClick: () -> Unit): Modifier =
    this.clickable(interactionSource = remember { MutableInteractionSource() }, indication = null, onClick = onClick)

/** 折叠状态的简单记忆。 */
@Composable
fun rememberToggle(initial: Boolean = false) = remember { mutableStateOf(initial) }

@Suppress("unused")
private fun unusedSize() = Size.Zero
