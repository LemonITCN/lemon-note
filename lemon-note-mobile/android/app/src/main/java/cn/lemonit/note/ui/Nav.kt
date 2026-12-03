package cn.lemonit.note.ui

import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf

/** 界面上的一个位置。只存轻量状态（§13.8、§14.8：不可见的页面只留 id 与滚动位置）。 */
sealed interface Route {
    data object Home : Route
    data object Search : Route
    data object Inbox : Route
    data class Page(val id: String, val block: String? = null) : Route
    data object Trash : Route
    data class Settings(val section: String? = null) : Route
    data object Sync : Route
    data object Agent : Route
    data class Graph(val pageId: String? = null) : Route
    data class Tag(val tag: String) : Route
    data class File(val fileId: String, val name: String, val mime: String, val pageId: String? = null) : Route
    data class Whiteboard(val pageId: String, val blockId: String) : Route
    data class Mindmap(val pageId: String, val blockId: String) : Route
    data object AddServer : Route
    data object Workspaces : Route
    data object Bookmarks : Route
}

/** 页面里滚动位置等轻量状态（离开页面时记下，回来时恢复）。 */
@Immutable
data class PageMemo(val index: Int = 0, val offset: Int = 0)

/**
 * 简单的返回栈：手机底部三个主页签各是栈底；平板主区也用同一个栈。
 */
class Navigator {
    val stack = mutableStateListOf<Route>(Route.Home)
    val memos = HashMap<String, PageMemo>()
    var drawerOpen by mutableStateOf(false)

    /** 打开的全局面板：quick（快速切换）/ command（命令面板）/ template_new（从模板新建）。 */
    var palette by mutableStateOf<String?>(null)

    /** 命令面板里的页面命令（page.*），由当前页面处理后清空。 */
    var pageCommand by mutableStateOf<String?>(null)

    val top: Route get() = stack.last()
    val root: Route get() = stack.first()

    fun push(r: Route) {
        if (stack.lastOrNull() == r) return
        // 同一页面已经在栈里：退回到那里（避免链接来回点出很深的栈）
        if (r is Route.Page) {
            val i = stack.indexOfLast { it is Route.Page && it.id == r.id }
            if (i >= 0 && r.block == null) {
                while (stack.size > i + 1) stack.removeAt(stack.size - 1)
                return
            }
        }
        stack.add(r)
        drawerOpen = false
    }

    fun replace(r: Route) {
        if (stack.size > 1) stack[stack.size - 1] = r else push(r)
    }

    fun pop(): Boolean {
        if (stack.size <= 1) return false
        stack.removeAt(stack.size - 1)
        return true
    }

    fun tab(r: Route) {
        stack.clear()
        stack.add(r)
        drawerOpen = false
    }

    fun openPage(id: String, block: String? = null) = push(Route.Page(id, block))
}

val LocalNav = staticCompositionLocalOf { Navigator() }

/** 版式：手机 / 平板（宽 ≥ 840dp 用桌面式三栏，§19.3）。 */
@Immutable
data class LayoutInfo(val tablet: Boolean, val widthDp: Int)

val LocalLayout = staticCompositionLocalOf { LayoutInfo(false, 400) }
