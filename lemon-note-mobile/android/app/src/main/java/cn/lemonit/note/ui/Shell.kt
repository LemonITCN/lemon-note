package cn.lemonit.note.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.DrawerValue
import androidx.compose.material3.ModalNavigationDrawer
import androidx.compose.material3.rememberDrawerState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.CoreStatus
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.ToastHost
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.screens.AddServerFlow
import cn.lemonit.note.ui.screens.BookmarksScreen
import cn.lemonit.note.ui.screens.HomeScreen
import cn.lemonit.note.ui.screens.InboxScreen
import cn.lemonit.note.ui.screens.ReloginScreen
import cn.lemonit.note.ui.screens.SearchScreen
import cn.lemonit.note.ui.screens.Sidebar
import cn.lemonit.note.ui.screens.TrashScreen
import cn.lemonit.note.ui.screens.WorkspaceSheet
import cn.lemonit.note.ui.theme.Ln
import cn.lemonit.note.ui.theme.LemonTheme
import kotlinx.coroutines.launch

/** 界面根：核心状态 → 首次添加服务器 / 重新登录 / 主界面。 */
@Composable
fun Root(nav: Navigator) {
    val status by LemonCore.status.collectAsState()
    LemonTheme(AppState.appearance, isSystemInDarkTheme()) {
        val c = Ln.colors
        LaunchedEffect(status) {
            if (status == CoreStatus.Ready && !AppState.booted) {
                try {
                    AppState.boot()
                } catch (e: RpcException) {
                    Toasts.error(e.message)
                }
            }
        }
        Box(Modifier.fillMaxSize().background(c.bg)) {
            when (val st = status) {
                CoreStatus.Starting -> Splash()
                CoreStatus.Missing -> CoreProblem(Ln.s["android.core.missing"], Ln.s["android.core.missing_hint"]) { LemonCore.restart(AppState.effectiveTheme()) }
                is CoreStatus.Failed -> CoreProblem(Ln.s["android.core.failed"], st.message) { LemonCore.restart(AppState.effectiveTheme()) }
                CoreStatus.Ready -> Main(nav)
            }
            ToastHost(Modifier.align(Alignment.BottomCenter))
            AppState.fatal?.let { msg -> CoreProblem(Ln.s["android.core.failed"], msg) { AppState.fatal = null; LemonCore.restart(AppState.effectiveTheme()) } }
        }
    }
}

@Composable
private fun Splash() {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            LnIcon("logo", 48.dp, Ln.colors.text)
            Spacer(Modifier.height(20.dp))
            Spinner(20.dp)
        }
    }
}

@Composable
private fun CoreProblem(title: String, detail: String, onRetry: () -> Unit) {
    Box(Modifier.fillMaxSize().background(Ln.colors.bg).padding(32.dp), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.widthIn(max = 420.dp)) {
            LnIcon("warning", 36.dp, Ln.colors.warning)
            Spacer(Modifier.height(14.dp))
            Txt(title, size = 18.sp, weight = FontWeight.SemiBold)
            Spacer(Modifier.height(8.dp))
            Txt(detail, color = Ln.colors.text2, size = 14.sp)
            Spacer(Modifier.height(20.dp))
            Btn(Ln.s["boot.retry"], onRetry, kind = BtnKind.Primary)
        }
    }
}

@Composable
private fun Main(nav: Navigator) {
    if (!AppState.booted) return Splash()
    var adding by rememberSaveable { mutableStateOf(false) }
    val store = AppState.store
    if (AppState.workspaces.isEmpty() || adding) {
        AddServerFlow(onDone = { adding = false; nav.tab(Route.Home) }, onCancel = if (AppState.workspaces.isEmpty()) null else ({ adding = false }))
        return
    }
    if (store == null) {
        // 有工作区但还没激活（例如刚删掉当前工作区）
        LaunchedEffect(Unit) { AppState.workspaces.firstOrNull()?.let { runCatching { AppState.activate(it.id) } } }
        return Splash()
    }
    val ws = AppState.workspaces.firstOrNull { it.id == store.ws.id } ?: store.ws
    var switcher by remember { mutableStateOf(false) }
    if (ws.needsLogin) {
        ReloginScreen(ws) { switcher = true }
        if (switcher) WorkspaceSheet(onDismiss = { switcher = false }, onAdd = { switcher = false; adding = true })
        return
    }
    // 「添加服务器」在栈里时转到添加流程
    LaunchedEffect(nav.top) {
        if (nav.top == Route.AddServer) {
            nav.pop()
            adding = true
        }
    }
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val tablet = maxWidth >= 840.dp
        CompositionLocalProvider(LocalNav provides nav, LocalLayout provides LayoutInfo(tablet, maxWidth.value.toInt())) {
            if (tablet) TabletShell(store, nav) else PhoneShell(store, nav)
            val page = (nav.stack.lastOrNull { it is Route.Page } as? Route.Page)?.id
            when (nav.palette) {
                "quick" -> cn.lemonit.note.ui.screens.QuickSwitcher(store, nav) { nav.palette = null }
                "command" -> cn.lemonit.note.ui.screens.CommandPalette(store, nav, page, { nav.palette = null }) { nav.pageCommand = it }
                "template_new" -> cn.lemonit.note.ui.screens.TemplatePicker(store, nav, null, { nav.palette = null }) {}
            }
            cn.lemonit.note.ui.ShareHandler(store, nav)
            DailyOnStart(store, nav)
        }
    }
}

/** 手机：底部四个入口（首页 / 搜索 / 收件箱 / 新建），页面树在左侧抽屉，页面全屏。 */
@Composable
private fun PhoneShell(store: WorkspaceStore, nav: Navigator) {
    val drawer = rememberDrawerState(DrawerValue.Closed)
    val scope = rememberCoroutineScope()
    LaunchedEffect(nav) {
        snapshotFlow { nav.drawerOpen }.collect { if (it) drawer.open() else drawer.close() }
    }
    LaunchedEffect(drawer) {
        snapshotFlow { drawer.currentValue }.collect { nav.drawerOpen = it == DrawerValue.Open }
    }
    BackHandler(enabled = nav.drawerOpen || nav.stack.size > 1) {
        if (nav.drawerOpen) nav.drawerOpen = false else nav.pop()
    }
    val onMenu = { nav.drawerOpen = true }
    cn.lemonit.note.ui.agent.ClientTools(store, nav)
    ModalNavigationDrawer(
        drawerState = drawer,
        gesturesEnabled = nav.stack.size == 1 || nav.drawerOpen,
        scrimColor = Ln.colors.overlay,
        drawerContent = {
            Box(Modifier.fillMaxHeight().width(304.dp)) { Sidebar(store, Modifier.fillMaxSize()) { scope.launch { drawer.close() } } }
        },
    ) {
        Column(Modifier.fillMaxSize().background(Ln.colors.bg)) {
            Box(Modifier.weight(1f).fillMaxWidth().statusBarsPadding()) {
                RouteContent(store, nav.top, onMenu)
            }
            val root = nav.stack.size == 1 && nav.top in listOf(Route.Home, Route.Search, Route.Inbox)
            if (root) BottomBar(store, nav)
        }
    }
}

@Composable
private fun BottomBar(store: WorkspaceStore, nav: Navigator) {
    val c = Ln.colors
    val s = Ln.s
    val scope = rememberCoroutineScope()
    Column(Modifier.fillMaxWidth().background(c.bg).navigationBarsPadding()) {
        Box(Modifier.fillMaxWidth().height(1.dp).background(c.border))
        Row(Modifier.fillMaxWidth().height(56.dp), horizontalArrangement = Arrangement.SpaceAround, verticalAlignment = Alignment.CenterVertically) {
            TabItem("home", s["nav.home"], nav.top == Route.Home) { nav.tab(Route.Home) }
            TabItem("search", s["nav.search"], nav.top == Route.Search) { nav.tab(Route.Search) }
            TabItem("inbox", s["inbox.title"], nav.top == Route.Inbox, store.unread) { nav.tab(Route.Inbox) }
            TabItem("new-page", s["nav.newPage"], false) {
                scope.launch {
                    try {
                        nav.push(Route.Page(store.createPage().id))
                    } catch (e: RpcException) {
                        Toasts.error(errorText(e, s))
                    }
                }
            }
        }
    }
}

@Composable
private fun TabItem(icon: String, label: String, active: Boolean, badge: Int = 0, onClick: () -> Unit) {
    val c = Ln.colors
    Column(
        Modifier.width(72.dp).clip(RoundedCornerShape(8.dp)).clickable(onClick = onClick).padding(vertical = 4.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Box {
            LnIcon(icon, 22.dp, if (active) c.text else c.text3)
            if (badge > 0) Box(Modifier.align(Alignment.TopEnd).size(8.dp).clip(RoundedCornerShape(4.dp)).background(c.accent))
        }
        Spacer(Modifier.height(2.dp))
        Txt(label, size = 11.sp, color = if (active) c.text else c.text3, maxLines = 1)
    }
}

/** 平板（§19.3 同桌面 §14.2）：最左竖条 → 智能体面板（展开时挤窄右侧）→ 侧栏 → 主区（页面自带右侧面板）。无多标签分屏。 */
@Composable
private fun TabletShell(store: WorkspaceStore, nav: Navigator) {
    val c = Ln.colors
    var sidebar by rememberSaveable { mutableStateOf(true) }
    var agent by rememberSaveable { mutableStateOf(false) }
    BackHandler(enabled = nav.stack.size > 1) { nav.pop() }
    cn.lemonit.note.ui.agent.ClientTools(store, nav)
    Row(Modifier.fillMaxSize().background(c.bg)) {
        Column(
            Modifier.width(52.dp).fillMaxHeight().background(c.bgSoft).statusBarsPadding().padding(vertical = 8.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            IconBtn("sidebar", { sidebar = !sidebar }, active = sidebar)
            Spacer(Modifier.height(6.dp))
            IconBtn("assistant", { agent = !agent }, active = agent)
            IconBtn("graph", { nav.push(Route.Graph()) })
            IconBtn("search", { nav.push(Route.Search) })
            Spacer(Modifier.weight(1f))
            IconBtn("settings", { nav.push(Route.Settings()) })
        }
        Box(Modifier.width(1.dp).fillMaxHeight().background(c.border))
        AnimatedVisibility(agent, enter = slideInHorizontally { -it }, exit = slideOutHorizontally { -it }) {
            Row {
                Box(Modifier.width(380.dp).fillMaxHeight().statusBarsPadding()) {
                    cn.lemonit.note.ui.agent.AgentScreen(store, embedded = true) { agent = false }
                }
                Box(Modifier.width(1.dp).fillMaxHeight().background(c.border))
            }
        }
        if (sidebar) {
            Box(Modifier.width(272.dp).fillMaxHeight()) { Sidebar(store, Modifier.fillMaxSize()) }
            Box(Modifier.width(1.dp).fillMaxHeight().background(c.border))
        }
        Box(Modifier.weight(1f).fillMaxHeight().statusBarsPadding().navigationBarsPadding()) {
            RouteContent(store, nav.top, null)
        }
    }
}

/** 主区里显示栈顶的那个位置。 */
@Composable
fun RouteContent(store: WorkspaceStore, route: Route, onMenu: (() -> Unit)?) {
    val nav = LocalNav.current
    androidx.compose.runtime.key(route) {
        when (route) {
            Route.Home -> HomeScreen(store, onMenu)
            Route.Search -> SearchScreen(store, onMenu)
            Route.Inbox -> InboxScreen(store, onMenu)
            Route.Trash -> TrashScreen(store)
            Route.Bookmarks -> BookmarksScreen(store)
            is Route.Page -> cn.lemonit.note.ui.page.PageScreen(store, route.id, route.block)
            is Route.Settings -> cn.lemonit.note.ui.settings.SettingsScreen(store, route.section)
            Route.Sync -> cn.lemonit.note.ui.settings.SyncScreen(store)
            Route.Agent -> cn.lemonit.note.ui.agent.AgentScreen(store, embedded = false) { nav.pop() }
            is Route.Graph -> cn.lemonit.note.ui.graph.GraphScreen(store, route.pageId)
            is Route.Tag -> cn.lemonit.note.ui.panels.TagScreen(store, route.tag)
            is Route.File -> cn.lemonit.note.ui.media.FilePreviewScreen(store, route)
            is Route.Whiteboard -> cn.lemonit.note.ui.heavy.WhiteboardScreen(store, route.pageId, route.blockId)
            is Route.Mindmap -> cn.lemonit.note.ui.heavy.MindmapScreen(store, route.pageId, route.blockId)
            Route.AddServer, Route.Workspaces -> HomeScreen(store, onMenu)
        }
    }
}

/** 启动时打开今天的日记（日记设置里的「启动时打开」，§13.6）。 */
@Composable
private fun DailyOnStart(store: WorkspaceStore, nav: Navigator) {
    LaunchedEffect(store.ws.id) {
        if (AppState.prefs().getBoolean("daily.open.${store.ws.id}", false) && nav.stack.size == 1) {
            runCatching { nav.push(Route.Page(cn.lemonit.note.ui.screens.openDaily(store, null))) }
        }
    }
}

@Suppress("unused")
private val transparent = Color.Transparent
