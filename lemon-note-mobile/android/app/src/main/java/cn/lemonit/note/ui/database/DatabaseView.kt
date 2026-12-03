package cn.lemonit.note.ui.database

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asArr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.errorText
import cn.lemonit.note.render.RenderedScene
import cn.lemonit.note.render.themeName
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.CheckBox
import cn.lemonit.note.ui.components.Chip
import cn.lemonit.note.ui.components.Empty
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.PromptDialog
import cn.lemonit.note.ui.components.Spinner
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.media.NetImage
import cn.lemonit.note.ui.screens.PageIconView
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch
import java.util.Calendar

/** 页面正文里的内嵌数据库（childDatabase）。 */
@Composable
fun DatabaseEmbed(store: WorkspaceStore, dbId: String, viewId: String, editable: Boolean, modifier: Modifier = Modifier) {
    if (dbId.isEmpty()) return
    Box(modifier) { DatabaseView(store, dbId, viewId.ifEmpty { null }, editable, full = false) }
}

/**
 * 数据库（七种视图、筛选排序分组、属性编辑、单元格编辑、行页面、公式关联汇总、图表视图），与网页版 DatabaseView 逐项对应。
 */
@Composable
fun DatabaseView(store: WorkspaceStore, dbId: String, initialView: String?, editable: Boolean, full: Boolean) {
    val scope = rememberCoroutineScope()
    val db = remember(dbId) { DbState(store, dbId, initialView, scope) }
    val s = Ln.s
    val c = Ln.colors
    val nav = LocalNav.current
    LaunchedEffect(dbId) {
        db.load()
        store.realtime.collect { m ->
            when (m.type) {
                "page" -> {
                    val meta = m.data.obj("meta")
                    if (meta.str("database_id") == dbId || meta.str("id") == dbId) db.requery(600)
                }
                "db" -> if (m.data.str("id") == dbId) db.load()
                "open" -> db.requery(0)
            }
        }
    }
    var sheet by remember { mutableStateOf<String?>(null) }
    var cell by remember { mutableStateOf<Pair<DbRow, DbProp>?>(null) }
    var propEdit by remember { mutableStateOf<String?>(null) }
    val canEdit = editable && db.canEdit
    fun act(block: suspend () -> Unit) = scope.launch {
        try {
            block()
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }
    Column(Modifier.fillMaxWidth().padding(vertical = 6.dp)) {
        if (!full) {
            Row(Modifier.fillMaxWidth().clickable { nav.push(Route.Page(dbId)) }.padding(vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                PageIconView(db.page.str("icon"), "database", 18.dp)
                Spacer(Modifier.width(6.dp))
                Txt(db.page.str("title").ifEmpty { s["common.untitled"] }, weight = FontWeight.SemiBold, size = 17.sp, maxLines = 1)
            }
        }
        // 视图条
        Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()), verticalAlignment = Alignment.CenterVertically) {
            for (v in db.views) {
                val on = v.id == db.view?.id
                Row(
                    Modifier.padding(end = 2.dp).clip(RoundedCornerShape(5.dp)).background(if (on) c.bgActive else Color.Transparent)
                        .combinedClickable(onClick = {
                            db.viewId = v.id
                            db.requery(0)
                        }, onLongClick = { if (canEdit) { db.viewId = v.id; sheet = "view" } })
                        .padding(horizontal = 8.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    LnIcon(DbState.VIEW_ICONS[v.type] ?: "table", 15.dp, if (on) c.text else c.text2)
                    Spacer(Modifier.width(4.dp))
                    Txt(v.name.ifEmpty { s["db.views.${v.type}"] }, size = 13.sp, color = if (on) c.text else c.text2, maxLines = 1)
                }
            }
            if (canEdit) IconBtn("plus", { sheet = "addView" }, size = 30.dp, iconSize = 15.dp)
            Spacer(Modifier.width(12.dp))
            IconBtn("filter", { sheet = "filter" }, size = 30.dp, iconSize = 15.dp, active = db.view?.config?.obj("filter")?.isNotEmpty() == true)
            IconBtn("sort", { sheet = "sort" }, size = 30.dp, iconSize = 15.dp, active = db.view?.config?.arr("sorts")?.isNotEmpty() == true)
            IconBtn("settings", { sheet = "view" }, size = 30.dp, iconSize = 15.dp)
            IconBtn("search", { sheet = "search" }, size = 30.dp, iconSize = 15.dp, active = db.search.isNotEmpty())
            if (canEdit) IconBtn("new-page", { act { db.addRow()?.let { nav.push(Route.Page(it.id)) } } }, size = 30.dp, iconSize = 15.dp)
        }
        Box(Modifier.fillMaxWidth().height(1.dp).background(c.border))
        when {
            db.loading -> Box(Modifier.fillMaxWidth().padding(20.dp), contentAlignment = Alignment.Center) { Spinner() }
            db.error != null && db.views.isEmpty() -> Faint(db.error ?: "", Modifier.padding(12.dp))
            else -> when (db.view?.type ?: "table") {
                "board" -> BoardView(db, canEdit, onCell = { r, p -> cell = r to p })
                "list" -> ListView(db, canEdit, onCell = { r, p -> cell = r to p })
                "gallery" -> GalleryView(db)
                "calendar" -> CalendarView(db, canEdit)
                "timeline" -> TimelineView(db)
                "chart" -> ChartView(db, canEdit)
                else -> TableView(db, canEdit, full, onCell = { r, p -> cell = r to p }, onProp = { propEdit = it })
            }
        }
    }
    cell?.let { (r, p) -> CellEditorSheet(db, r, p) { cell = null } }
    propEdit?.let { PropertyEditorSheet(db, it.ifEmpty { null }) { propEdit = null } }
    when (sheet) {
        "addView" -> ActionSheet(DbState.VIEW_TYPES.map { t -> MenuItem(s["db.views.$t"], DbState.VIEW_ICONS[t]) { act { db.addView(t, s["db.views.$t"]) } } }, { sheet = null }, s["android.db.add_view"])
        "filter" -> FilterSheet(db) { sheet = null }
        "sort" -> SortSheet(db) { sheet = null }
        "view" -> ViewSettingsSheet(db, canEdit, onProp = { propEdit = it }) { sheet = null }
        "search" -> PromptDialog(s["common.search"], db.search, onDismiss = { sheet = null }) {
            db.search = it
            db.requery(0)
        }
    }
}

// ---------- 单元格 ----------

/** 单元格显示（与网页版 CellValue 一致）。 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun CellValue(db: DbState, p: DbProp, row: DbRow, maxLines: Int = 1) {
    val c = Ln.colors
    val store = db.store
    val raw = row.props[p.id]
    when (p.type) {
        "title" -> Row(verticalAlignment = Alignment.CenterVertically) {
            if (row.icon.isNotEmpty()) {
                PageIconView(row.icon, "page", 16.dp)
                Spacer(Modifier.width(4.dp))
            }
            Txt(row.title.ifEmpty { Ln.s["common.untitled"] }, weight = FontWeight.Medium, maxLines = maxLines, size = 14.sp)
        }
        "select", "status", "multi_select" -> {
            val ids = if (p.type == "multi_select") raw.asArr().map { it.asStr() } else listOfNotNull(raw?.asStr()?.takeIf { it.isNotEmpty() })
            FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                for (id in ids) {
                    val o = p.options.firstOrNull { it.id == id || it.name == id }
                    Chip(o?.name ?: id, bg = c.bgColor(o?.color?.ifEmpty { "gray" } ?: "gray") ?: c.bgActive)
                }
            }
        }
        "checkbox" -> CheckBox(raw == true, null, 16.dp)
        "person", "created_by", "last_edited_by" -> {
            val ids = when (p.type) {
                "created_by" -> listOf(row.createdBy)
                "last_edited_by" -> listOf(row.updatedBy)
                else -> raw.asArr().map { it.asStr() }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                for (id in ids) Row(verticalAlignment = Alignment.CenterVertically) {
                    cn.lemonit.note.ui.components.Avatar(store.userName(id), 18.dp)
                    Spacer(Modifier.width(4.dp))
                    Txt(store.userName(id), size = 13.sp, maxLines = 1)
                }
            }
        }
        "url" -> Txt(raw.asStr(), size = 14.sp, color = c.text2, maxLines = maxLines)
        "formula", "rollup" -> {
            val comp = row.computed[p.id]
            if (comp is Boolean) CheckBox(comp, null, 16.dp)
            else Txt(DbState.cellText(p, row, store::userName) { store.pages[it]?.title }, size = 14.sp, maxLines = maxLines)
        }
        else -> Txt(DbState.cellText(p, row, store::userName) { store.pages[it]?.title }, size = 14.sp, maxLines = maxLines)
    }
}

// ---------- 表格 ----------

@Composable
private fun TableView(db: DbState, canEdit: Boolean, full: Boolean, onCell: (DbRow, DbProp) -> Unit, onProp: (String) -> Unit) {
    val c = Ln.colors
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val props = db.visibleProps
    val widths = db.view?.config?.obj("widths") ?: emptyMap()
    fun w(p: DbProp) = ((widths[p.id] as? Number)?.toInt() ?: if (p.type == "title") 220 else 160).coerceIn(80, 480)
    val rows = if (full) db.rows else db.rows.take(50)
    Box(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState())) {
        Column {
            Row(Modifier.height(36.dp)) {
                for (p in props) Row(
                    Modifier.width(w(p).dp).fillMaxHeight().border(0.5.dp, c.border).clickable(enabled = canEdit) { onProp(p.id) }.padding(horizontal = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    LnIcon(DbState.TYPE_ICONS[p.type] ?: "text", 14.dp, c.text3)
                    Spacer(Modifier.width(4.dp))
                    Txt(p.name, size = 13.sp, color = c.text2, maxLines = 1)
                }
                if (canEdit) Box(Modifier.width(44.dp).fillMaxHeight().border(0.5.dp, c.border).clickable { onProp("") }, contentAlignment = Alignment.Center) {
                    LnIcon("plus", 15.dp, c.text3)
                }
            }
            for (r in rows) Row(Modifier.height(IntrinsicSize.Min).heightIn(min = 38.dp)) {
                for (p in props) Box(
                    Modifier.width(w(p).dp).fillMaxHeight().border(0.5.dp, c.border).clickable {
                        if (p.type == "title") nav.push(Route.Page(r.id))
                        else if (p.type == "checkbox" && canEdit) scope.launch { runCatching { db.setProp(r, p.id, r.props[p.id] != true) } }
                        else if (canEdit && !p.computed) onCell(r, p)
                    }.padding(horizontal = 8.dp, vertical = 8.dp),
                    contentAlignment = Alignment.CenterStart,
                ) { CellValue(db, p, r) }
            }
            if (canEdit) Row(
                Modifier.height(36.dp).clickable { scope.launch { runCatching { db.addRow() } } }.padding(horizontal = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                LnIcon("plus", 15.dp, c.text3)
                Spacer(Modifier.width(6.dp))
                Txt(s["db.newRow"], size = 14.sp, color = c.text3)
            }
            if (!full && db.total > rows.size) Faint("${rows.size} / ${db.total}", Modifier.padding(8.dp))
        }
    }
}

// ---------- 列表 ----------

@Composable
private fun ListView(db: DbState, canEdit: Boolean, onCell: (DbRow, DbProp) -> Unit) {
    val nav = LocalNav.current
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    val extra = db.visibleProps.filter { it.type != "title" }.take(3)
    Column {
        for (r in db.rows) Row(
            Modifier.fillMaxWidth().clickable { nav.push(Route.Page(r.id)) }.padding(vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            PageIconView(r.icon, "page", 18.dp)
            Spacer(Modifier.width(8.dp))
            Txt(r.title.ifEmpty { Ln.s["common.untitled"] }, Modifier.weight(1f), maxLines = 1)
            for (p in extra) Box(Modifier.padding(start = 8.dp).clickable(enabled = canEdit && !p.computed) { onCell(r, p) }) { CellValue(db, p, r) }
        }
        if (canEdit) Row(Modifier.clickable { scope.launch { runCatching { db.addRow() } } }.padding(vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            LnIcon("plus", 15.dp, c.text3)
            Spacer(Modifier.width(6.dp))
            Txt(Ln.s["db.newRow"], size = 14.sp, color = c.text3)
        }
    }
}

// ---------- 看板 ----------

@Composable
private fun BoardView(db: DbState, canEdit: Boolean, onCell: (DbRow, DbProp) -> Unit) {
    val c = Ln.colors
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val groupProp = db.prop(db.view?.config?.obj("group_by")?.str("prop"))
    var moving by remember { mutableStateOf<DbRow?>(null) }
    val groups = db.groups
    if (groupProp == null || groups == null) {
        Faint(s["db.boardNeedsGroup"], Modifier.padding(12.dp))
        return
    }
    val cardProps = db.visibleProps.filter { it.type != "title" && it.id != groupProp.id }.take(4)
    fun valueFor(key: String): Any? = if (groupProp.type == "multi_select") (if (key.isEmpty()) emptyList<String>() else listOf(key)) else key.ifEmpty { null }
    Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(top = 8.dp)) {
        for (g in groups) Column(Modifier.width(260.dp).padding(end = 10.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(bottom = 6.dp)) {
                Chip(g.label.ifEmpty { s["db.noValue"] }, bg = c.bgColor(g.color.ifEmpty { "gray" }) ?: c.bgActive)
                Spacer(Modifier.width(6.dp))
                Faint(g.count.toString())
            }
            for (r in g.rows) Column(
                Modifier.fillMaxWidth().padding(bottom = 6.dp).clip(RoundedCornerShape(6.dp)).background(c.bgElev)
                    .border(1.dp, c.border, RoundedCornerShape(6.dp))
                    .combinedClickable(onClick = { nav.push(Route.Page(r.id)) }, onLongClick = { if (canEdit) moving = r }).padding(10.dp),
            ) {
                Txt(r.title.ifEmpty { s["common.untitled"] }, weight = FontWeight.Medium, size = 14.sp, maxLines = 3)
                for (p in cardProps) {
                    if (r.props[p.id] == null && r.computed[p.id] == null && p.type !in setOf("created_by", "created_time", "last_edited_by", "last_edited_time")) continue
                    Box(Modifier.padding(top = 4.dp).clickable(enabled = canEdit && !p.computed) { onCell(r, p) }) { CellValue(db, p, r) }
                }
            }
            if (canEdit) Row(
                Modifier.fillMaxWidth().clip(RoundedCornerShape(5.dp)).clickable { scope.launch { runCatching { db.addRow(mapOf(groupProp.id to valueFor(g.key))) } } }.padding(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                LnIcon("plus", 14.dp, c.text3)
                Spacer(Modifier.width(6.dp))
                Txt(s["db.newRow"], size = 13.sp, color = c.text3)
            }
        }
    }
    moving?.let { r ->
        ActionSheet(
            groups.map { g ->
                MenuItem(g.label.ifEmpty { s["db.noValue"] }, "board", checked = g.rows.any { it.id == r.id }) {
                    scope.launch { runCatching { db.moveRow(r, g.rows.lastOrNull { it.id != r.id }?.id, mapOf(groupProp.id to valueFor(g.key))) } }
                }
            },
            { moving = null }, s["page.moveTo"],
        )
    }
}

// ---------- 画廊 ----------

@Composable
private fun GalleryView(db: DbState) {
    val c = Ln.colors
    val nav = LocalNav.current
    val coverProp = db.view?.config?.str("card_cover") ?: ""
    val big = db.view?.config?.str("card_size") == "large"
    val extra = db.visibleProps.filter { it.type != "title" }.take(3)
    BoxWithConstraints(Modifier.fillMaxWidth().padding(top = 8.dp)) {
        val colW = if (big) 300f else 180f
        val cols = maxOf(1, (maxWidth.value / colW).toInt())
        val cardW = (maxWidth.value - (cols - 1) * 10) / cols
        Column {
            for (line in db.rows.chunked(cols)) {
                Row(Modifier.padding(bottom = 10.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    for (r in line) Column(
                        Modifier.width(cardW.dp).clip(RoundedCornerShape(6.dp)).border(1.dp, c.border, RoundedCornerShape(6.dp))
                            .clickable { nav.push(Route.Page(r.id)) },
                    ) {
                        val cover = when {
                            coverProp == "page_cover" || coverProp.isEmpty() -> r.cover
                            else -> r.props[coverProp].asArr().firstOrNull()?.asObj()?.str("file_id")?.let { "lemon://file/$it" } ?: ""
                        }
                        if (cover.isNotEmpty() && !cover.startsWith("gradient:")) NetImage(cover, Modifier.fillMaxWidth().height(if (big) 160.dp else 100.dp), maxWidth = cardW.dp, contentScale = ContentScale.Crop)
                        else Box(Modifier.fillMaxWidth().height(if (big) 120.dp else 64.dp).background(c.bgSunken))
                        Column(Modifier.padding(10.dp)) {
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                if (r.icon.isNotEmpty()) PageIconView(r.icon, "page", 16.dp)
                                Txt(r.title.ifEmpty { Ln.s["common.untitled"] }, weight = FontWeight.Medium, size = 14.sp, maxLines = 2)
                            }
                            for (p in extra) Box(Modifier.padding(top = 4.dp)) { CellValue(db, p, r) }
                        }
                    }
                }
            }
        }
    }
}

// ---------- 日历 ----------

@Composable
private fun CalendarView(db: DbState, canEdit: Boolean) {
    val c = Ln.colors
    val s = Ln.s
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val dp = db.prop(db.view?.config?.str("date_prop")) ?: db.props.firstOrNull { it.type == "date" }
    var month by remember { mutableStateOf(Calendar.getInstance().apply { set(Calendar.DAY_OF_MONTH, 1) }) }
    if (dp == null) {
        Faint(s["db.needDateProp"], Modifier.padding(12.dp))
        return
    }
    fun dateOf(r: DbRow): String = when (dp.type) {
        "created_time" -> Time.date(r.createdAt)
        "last_edited_time" -> Time.date(r.updatedAt)
        else -> {
            val v = r.props[dp.id]
            (if (v is Map<*, *>) v["start"]?.toString() else v?.toString())?.take(10) ?: ""
        }
    }
    val byDay = db.rows.groupBy { dateOf(it) }
    Column(Modifier.fillMaxWidth().padding(top = 8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Txt(String.format("%04d-%02d", month.get(Calendar.YEAR), month.get(Calendar.MONTH) + 1), Modifier.weight(1f), weight = FontWeight.SemiBold)
            IconBtn("chevron-left", { month = (month.clone() as Calendar).apply { add(Calendar.MONTH, -1) } }, size = 32.dp)
            Txt(s["db.today"], Modifier.clickable { month = Calendar.getInstance().apply { set(Calendar.DAY_OF_MONTH, 1) } }.padding(6.dp), size = 13.sp)
            IconBtn("chevron-right", { month = (month.clone() as Calendar).apply { add(Calendar.MONTH, 1) } }, size = 32.dp)
        }
        val first = (month.clone() as Calendar)
        val offset = (first.get(Calendar.DAY_OF_WEEK) + 5) % 7 // 周一开始
        val days = first.getActualMaximum(Calendar.DAY_OF_MONTH)
        val cells = offset + days
        val weeks = (cells + 6) / 7
        val today = Time.today()
        for (w in 0 until weeks) Row(Modifier.fillMaxWidth()) {
            for (d in 0 until 7) {
                val day = w * 7 + d - offset + 1
                val key = if (day in 1..days) String.format("%04d-%02d-%02d", month.get(Calendar.YEAR), month.get(Calendar.MONTH) + 1, day) else ""
                Column(
                    Modifier.weight(1f).heightIn(min = 64.dp).border(0.5.dp, c.border)
                        .clickable(enabled = key.isNotEmpty() && canEdit && dp.type == "date") {
                            scope.launch { runCatching { db.addRow(mapOf(dp.id to mapOf("start" to key))) } }
                        }.padding(3.dp),
                ) {
                    if (day in 1..days) Txt(day.toString(), size = 11.sp, color = if (key == today) c.accent else c.text3, weight = if (key == today) FontWeight.Bold else FontWeight.Normal)
                    for (r in byDay[key].orEmpty().take(3)) Txt(
                        r.title.ifEmpty { s["common.untitled"] },
                        Modifier.fillMaxWidth().padding(top = 2.dp).clip(RoundedCornerShape(3.dp)).background(c.bgActive)
                            .clickable { nav.push(Route.Page(r.id)) }.padding(horizontal = 3.dp, vertical = 1.dp),
                        size = 10.sp, maxLines = 1,
                    )
                    val more = (byDay[key]?.size ?: 0) - 3
                    if (more > 0) Faint("+$more", size = 10.sp)
                }
            }
        }
    }
}

// ---------- 时间线 ----------

@Composable
private fun TimelineView(db: DbState) {
    val c = Ln.colors
    val s = Ln.s
    val nav = LocalNav.current
    val dp = db.prop(db.view?.config?.str("date_prop")) ?: db.props.firstOrNull { it.type == "date" }
    if (dp == null) {
        Faint(s["db.needDateProp"], Modifier.padding(12.dp))
        return
    }
    val endProp = db.prop(db.view?.config?.str("end_prop"))
    data class Span(val row: DbRow, val start: Long, val end: Long)
    val day = 86_400_000L
    val spans = db.rows.mapNotNull { r ->
        val v = r.props[dp.id]
        val st = (if (v is Map<*, *>) v["start"]?.toString() else v?.toString())?.let { Time.parseDate(it)?.timeInMillis } ?: return@mapNotNull null
        val en = (endProp?.let { r.props[it.id] }?.let { if (it is Map<*, *>) it["start"]?.toString() else it.toString() }
            ?: (v as? Map<*, *>)?.get("end")?.toString())?.let { Time.parseDate(it)?.timeInMillis } ?: st
        Span(r, st, maxOf(st, en))
    }
    if (spans.isEmpty()) {
        Empty(s["common.none"], "timeline")
        return
    }
    val min = spans.minOf { it.start } - 2 * day
    val max = spans.maxOf { it.end } + 3 * day
    val dayW = 28f
    val totalDays = ((max - min) / day).toInt() + 1
    Box(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(top = 8.dp)) {
        Column(Modifier.width((totalDays * dayW).dp)) {
            Row {
                for (i in 0 until totalDays) {
                    val cal = Calendar.getInstance().apply { timeInMillis = min + i * day }
                    Box(Modifier.width(dayW.dp).height(22.dp), contentAlignment = Alignment.Center) {
                        Txt(cal.get(Calendar.DAY_OF_MONTH).toString(), size = 10.sp, color = if (cal.get(Calendar.DAY_OF_MONTH) == 1) c.text else c.text3)
                    }
                }
            }
            for (sp in spans) Box(Modifier.fillMaxWidth().height(34.dp)) {
                val x = ((sp.start - min) / day) * dayW
                val w = (((sp.end - sp.start) / day) + 1) * dayW
                Box(
                    Modifier.padding(start = x.dp, top = 4.dp).width(w.dp).height(26.dp).clip(RoundedCornerShape(5.dp))
                        .background(c.accentSoft).clickable { nav.push(Route.Page(sp.row.id)) }.padding(horizontal = 6.dp),
                    contentAlignment = Alignment.CenterStart,
                ) { Txt(sp.row.title.ifEmpty { s["common.untitled"] }, size = 12.sp, maxLines = 1) }
            }
        }
    }
}

// ---------- 图表视图 ----------

@Composable
private fun ChartView(db: DbState, canEdit: Boolean) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val cfg = db.view?.config?.obj("chart") ?: emptyMap()
    var pick by remember { mutableStateOf<String?>(null) }
    Column(Modifier.fillMaxWidth().padding(top = 8.dp)) {
        if (canEdit) Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Chip(s["db.chartTypes.${cfg.str("type", "bar")}"]) { pick = "type" }
            Chip(s["db.xAxis"] + "：" + (db.prop(cfg.str("x"))?.name ?: s["common.none"])) { pick = "x" }
            Chip(s["db.yAxis"] + "：" + (cfg.arr("y").firstOrNull()?.asObj()?.let { y -> db.prop(y.str("property"))?.name + " · " + y.str("agg") } ?: s["db.count"])) { pick = "y" }
        }
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val w = maxWidth.value.toInt()
            val y = cfg.arr("y").ifEmpty { listOf(mapOf("agg" to "count")) }
            val data = mapOf(
                "type" to cfg.str("type", "bar"),
                "source" to mapOf("kind" to "database", "databaseId" to db.dbId, "viewId" to db.viewId, "x" to cfg.str("x"), "y" to y),
            )
            RenderedScene("render.chart", mapOf("data" to data, "ws" to db.store.ws.id, "theme" to themeName(), "width" to w, "height" to (w * 0.62).toInt()), Modifier.fillMaxWidth()) { e ->
                Faint(if (e.notImplemented) s["android.render.unavailable"] else e.message, Modifier.padding(12.dp))
            }
        }
    }
    fun set(k: String, v: Any?) = scope.launch { runCatching { db.updateView(mapOf("chart" to (cfg + (k to v)))) } }
    when (pick) {
        "type" -> ActionSheet(listOf("bar", "line", "area", "pie").map { t -> MenuItem(s["db.chartTypes.$t"], "chart", checked = cfg.str("type", "bar") == t) { set("type", t) } }, { pick = null })
        "x" -> ActionSheet(db.props.filter { it.type !in setOf("title") }.map { p -> MenuItem(p.name, DbState.TYPE_ICONS[p.type]) { set("x", p.id) } }, { pick = null }, s["db.xAxis"])
        "y" -> ActionSheet(
            listOf(MenuItem(s["db.count"], "number") { set("y", listOf(mapOf("agg" to "count"))) }) +
                db.props.filter { it.type == "number" || it.type == "formula" || it.type == "rollup" }.flatMap { p ->
                    listOf("sum", "average", "min", "max").map { agg -> MenuItem(p.name + " · " + s["db.fn.$agg"], "number") { set("y", listOf(mapOf("property" to p.id, "agg" to agg))) } }
                },
            { pick = null }, s["db.yAxis"],
        )
    }
}
