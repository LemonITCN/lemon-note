package cn.lemonit.note.ui.theme

import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.Colors
import cn.lemonit.note.core.IconSet
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.Strings

/**
 * 设计令牌（§14.3、§19.3）。颜色来自核心 core.palette，缺的键用与网页版 tokens.css 相同的内置值。
 * 字号按手机习惯：界面 15、正文 16；标题 h1 30 / h2 24 / h3 20，字重 600（安卓没有 650）。
 */
@Immutable
class LnColors(
    val dark: Boolean,
    val bg: Color, val bgElev: Color, val bgSoft: Color, val bgSunken: Color, val bgHover: Color, val bgActive: Color,
    val text: Color, val text2: Color, val text3: Color, val textInverse: Color,
    val border: Color, val borderStrong: Color, val overlay: Color,
    val danger: Color, val dangerBg: Color, val success: Color, val warning: Color,
    val codeBg: Color, val codeText: Color,
    val accent: Color, val accentHover: Color, val accentSoft: Color,
    /** 命名色：文字色 c-<名>、背景色 cb-<名>（gray brown orange yellow green blue purple pink red）。 */
    val named: Map<String, Color>,
    /** 代码着色：类名 → 颜色（§12.6，核心给几类就有几类）。 */
    val syntax: Map<String, Color>,
    /** 原始调色板（图表系列色等）。 */
    val raw: Map<String, Any?>,
) {
    fun textColor(name: String?): Color? = name?.let { named["c-$it"] }
    fun bgColor(name: String?): Color? = name?.let { named["cb-$it"] }

    /** 块颜色属性："red" → 文字色；"red_background" → 背景色。 */
    fun blockColor(attr: String?): Pair<Color?, Color?> {
        if (attr.isNullOrEmpty() || attr == "default") return null to null
        return if (attr.endsWith("_background")) null to bgColor(attr.removeSuffix("_background")) else textColor(attr) to null
    }
}

@Immutable
class LnType(
    val ui: TextUnit = 15.sp,
    val small: TextUnit = 13.sp,
    val tiny: TextUnit = 12.sp,
    val content: TextUnit = 16.sp,
    val h1: TextUnit = 30.sp,
    val h2: TextUnit = 24.sp,
    val h3: TextUnit = 20.sp,
    val title: TextUnit = 30.sp,
    val headingWeight: FontWeight = FontWeight.SemiBold,
    val contentFont: FontFamily = FontFamily.Default,
    val rowHeight: Dp = 40.dp,
)

val COLOR_NAMES = listOf("gray", "brown", "orange", "yellow", "green", "blue", "purple", "pink", "red")
val ACCENTS = listOf("blue", "green", "purple", "orange", "pink", "lemon", "graphite")

private fun c(hex: String) = Color(Colors.parse(hex) ?: 0xFF000000.toInt())

private val LIGHT = mapOf(
    "bg" to "#ffffff", "bg-elev" to "#ffffff", "bg-soft" to "#f8f8f7", "bg-sunken" to "#f2f1ee",
    "bg-hover" to "#37352f0f", "bg-active" to "#37352f1a", "text" to "#2b2b2a", "text-2" to "#64635f", "text-3" to "#9a9994",
    "text-inverse" to "#ffffff", "border" to "#37352f1a", "border-strong" to "#37352f2e", "overlay" to "#0f0f0f61",
    "danger" to "#d44c47", "danger-bg" to "#d44c471a", "success" to "#2f8a5b", "warning" to "#c27c0e",
    "code-bg" to "#87837824", "code-text" to "#c4554d",
    "c-gray" to "#787774", "c-brown" to "#9f6b53", "c-orange" to "#d9730d", "c-yellow" to "#cb912f", "c-green" to "#448361",
    "c-blue" to "#337ea9", "c-purple" to "#9065b0", "c-pink" to "#c14c8a", "c-red" to "#d44c47",
    "cb-gray" to "#f1f1ef", "cb-brown" to "#f4eeee", "cb-orange" to "#fbecdd", "cb-yellow" to "#fbf3db", "cb-green" to "#edf3ec",
    "cb-blue" to "#e7f3f8", "cb-purple" to "#f4f0f7", "cb-pink" to "#f9eef3", "cb-red" to "#fdebec",
    "syntax.keyword" to "#b5408a", "syntax.type" to "#b5408a", "syntax.variable" to "#7b5bd6", "syntax.function" to "#2f6fde",
    "syntax.string" to "#2f8a5b", "syntax.number" to "#c05a17", "syntax.comment" to "#9a9994", "syntax.operator" to "#2b2b2a", "syntax.punct" to "#2b2b2a",
)

private val DARK = mapOf(
    "bg" to "#191919", "bg-elev" to "#252525", "bg-soft" to "#202020", "bg-sunken" to "#161616",
    "bg-hover" to "#ffffff0e", "bg-active" to "#ffffff17", "text" to "#e6e6e3", "text-2" to "#a3a29e", "text-3" to "#73726e",
    "text-inverse" to "#191919", "border" to "#ffffff17", "border-strong" to "#ffffff29", "overlay" to "#0000008c",
    "danger" to "#e66a64", "danger-bg" to "#e66a6424", "success" to "#4fb37f", "warning" to "#e0a53a",
    "code-bg" to "#87837833", "code-text" to "#e8837b",
    "c-gray" to "#9b9b9b", "c-brown" to "#ba856f", "c-orange" to "#c77d48", "c-yellow" to "#ca9849", "c-green" to "#529e72",
    "c-blue" to "#5e87c9", "c-purple" to "#9d68d3", "c-pink" to "#d15796", "c-red" to "#df5452",
    "cb-gray" to "#2f2f2f", "cb-brown" to "#4a3229", "cb-orange" to "#5c3b23", "cb-yellow" to "#56452f", "cb-green" to "#243d30",
    "cb-blue" to "#143a4e", "cb-purple" to "#3c2d49", "cb-pink" to "#4e2c3c", "cb-red" to "#522e2a",
    "syntax.keyword" to "#e480c2", "syntax.type" to "#e480c2", "syntax.variable" to "#b39af0", "syntax.function" to "#7aa7f0",
    "syntax.string" to "#7ccf9f", "syntax.number" to "#f0a46b", "syntax.comment" to "#73726e", "syntax.operator" to "#e6e6e3", "syntax.punct" to "#e6e6e3",
)

private val ACCENT_VALUES = mapOf(
    "blue" to Triple("#2f6fde", "#2a62c4", "#2f6fde1f"),
    "green" to Triple("#2f8a5b", "#287a50", "#2f8a5b21"),
    "purple" to Triple("#7b5bd6", "#6c4ec4", "#7b5bd621"),
    "orange" to Triple("#d9730d", "#c2660b", "#d9730d21"),
    "pink" to Triple("#c94f8b", "#b4457c", "#c94f8b21"),
    "lemon" to Triple("#b59a12", "#9f870f", "#b59a1226"),
    "graphite" to Triple("#4a4a48", "#3a3a38", "#4a4a4821"),
)

/** 由核心调色板（可为空）与主题、强调色得出界面颜色。核心的键名用连字符或下划线都认。 */
fun buildColors(dark: Boolean, accent: String, core: Map<String, Any?>): LnColors {
    val base = if (dark) DARK else LIGHT
    fun pick(k: String): Color {
        val v = core[k] ?: core[k.replace('-', '_')]
        (v as? String)?.let { Colors.parse(it) }?.let { return Color(it) }
        return c(base[k] ?: "#ff00ff")
    }
    val acc = ACCENT_VALUES[accent] ?: ACCENT_VALUES.getValue("blue")
    val accDark = dark && accent == "graphite"
    fun pickAccent(k: String, def: String): Color {
        val v = core[k] ?: core[k.replace('-', '_')]
        (v as? String)?.let { Colors.parse(it) }?.let { return Color(it) }
        return c(def)
    }
    val named = HashMap<String, Color>()
    for (n in COLOR_NAMES) {
        named["c-$n"] = pick("c-$n")
        named["cb-$n"] = pick("cb-$n")
    }
    // 代码着色按类名动态取色（§12.6）：内置的 9 类打底，核心调色板里有的 syntax.* 颜色都覆盖 / 补充进来（不是颜色的键如 comment_italic 忽略）
    val syntax = HashMap<String, Color>()
    for (k in base.keys) if (k.startsWith("syntax.")) syntax[k.removePrefix("syntax.")] = pick(k)
    for ((k, v) in core) if (k.startsWith("syntax.") && v is String) Colors.parse(v)?.let { syntax[k.removePrefix("syntax.")] = Color(it) }
    return LnColors(
        dark = dark,
        bg = pick("bg"), bgElev = pick("bg-elev"), bgSoft = pick("bg-soft"), bgSunken = pick("bg-sunken"),
        bgHover = pick("bg-hover"), bgActive = pick("bg-active"),
        text = pick("text"), text2 = pick("text-2"), text3 = pick("text-3"), textInverse = pick("text-inverse"),
        border = pick("border"), borderStrong = pick("border-strong"), overlay = pick("overlay"),
        danger = pick("danger"), dangerBg = pick("danger-bg"), success = pick("success"), warning = pick("warning"),
        codeBg = pick("code-bg"), codeText = pick("code-text"),
        accent = pickAccent("accent", if (accDark) "#c9c9c5" else acc.first),
        accentHover = pickAccent("accent-hover", if (accDark) "#e0e0dc" else acc.second),
        accentSoft = pickAccent("accent-soft", if (accDark) "#c9c9c524" else acc.third),
        named = named, syntax = syntax, raw = core,
    )
}

val LocalColors = staticCompositionLocalOf { buildColors(false, "blue", emptyMap()) }
val LocalType = staticCompositionLocalOf { LnType() }
val LocalStrings = staticCompositionLocalOf { Strings.EMPTY }
val LocalIcons = staticCompositionLocalOf { IconSet.EMPTY }

/** 当前主题的令牌、文案与图标。 */
object Ln {
    val colors: LnColors @Composable get() = LocalColors.current
    val type: LnType @Composable get() = LocalType.current
    val s: Strings @Composable get() = LocalStrings.current
}

/** 外观设置（client 设置里的 appearance，§14.7）。 */
@Immutable
data class Appearance(
    val theme: String = "system", // system | light | dark
    val accent: String = "blue",
    val density: String = "default", // compact | default | comfortable
    val font: String = "default", // default | serif | mono
    val reduceMotion: Boolean = false,
)

@Composable
fun LemonTheme(appearance: Appearance, systemDark: Boolean, content: @Composable () -> Unit) {
    val dark = when (appearance.theme) {
        "dark" -> true
        "light" -> false
        else -> systemDark
    }
    val core by LemonCore.palette.collectAsState()
    val strings by LemonCore.strings.collectAsState()
    val icons by LemonCore.icons.collectAsState()
    // 核心的调色板是按某个主题取的；主题不一致时（系统刚切换、核心还没回新调色板）先用内置值
    val coreTheme = core["\$theme"] as? String
    val palette = if (coreTheme == null || coreTheme == (if (dark) "dark" else "light")) core else emptyMap()
    val colors = remember(dark, appearance.accent, palette) { buildColors(dark, appearance.accent, palette) }
    val type = remember(appearance.density, appearance.font) {
        val font = when (appearance.font) {
            "serif" -> FontFamily.Serif
            "mono" -> FontFamily.Monospace
            else -> FontFamily.Default
        }
        when (appearance.density) {
            "compact" -> LnType(ui = 14.sp, content = 15.sp, rowHeight = 36.dp, contentFont = font)
            "comfortable" -> LnType(ui = 15.5.sp, content = 17.sp, rowHeight = 44.dp, contentFont = font)
            else -> LnType(contentFont = font)
        }
    }
    CompositionLocalProvider(
        LocalColors provides colors,
        LocalType provides type,
        LocalStrings provides strings,
        LocalIcons provides icons,
    ) { content() }
}
