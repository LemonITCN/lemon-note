package cn.lemonit.note.ui.database

import android.app.DatePickerDialog
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asArr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.Time
import cn.lemonit.note.data.errorText
import cn.lemonit.note.ui.LocalNav
import cn.lemonit.note.ui.Route
import cn.lemonit.note.ui.components.ActionSheet
import cn.lemonit.note.ui.components.Btn
import cn.lemonit.note.ui.components.BtnKind
import cn.lemonit.note.ui.components.CheckBox
import cn.lemonit.note.ui.components.Chip
import cn.lemonit.note.ui.components.ConfirmDialog
import cn.lemonit.note.ui.components.ConfirmRequest
import cn.lemonit.note.ui.components.Faint
import cn.lemonit.note.ui.components.Field
import cn.lemonit.note.ui.components.IconBtn
import cn.lemonit.note.ui.components.ListRow
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.LnSwitch
import cn.lemonit.note.ui.components.MenuItem
import cn.lemonit.note.ui.components.SectionLabel
import cn.lemonit.note.ui.components.Sheet
import cn.lemonit.note.ui.components.Toasts
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.theme.COLOR_NAMES
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.Calendar

/** 打开系统日期选择器，结果是 yyyy-MM-dd。 */
fun pickDate(ctx: android.content.Context, initial: String?, onPick: (String) -> Unit) {
    val c = initial?.let { Time.parseDate(it) } ?: Calendar.getInstance()
    DatePickerDialog(ctx, { _, y, m, d -> onPick(String.format("%04d-%02d-%02d", y, m + 1, d)) }, c.get(Calendar.YEAR), c.get(Calendar.MONTH), c.get(Calendar.DAY_OF_MONTH)).show()
}

/** 单元格编辑器（与网页版 CellEditor 一致）：文字类、选项（可新建）、日期（可带结束）、人员、关联、文件、复选框。 */
@Composable
fun CellEditorSheet(db: DbState, row: DbRow, p: DbProp, onDismiss: () -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val ctx = LocalContext.current
    val scope = rememberCoroutineScope()
    val raw = row.props[p.id]
    var text by remember { mutableStateOf(if (p.type == "title") row.title else raw?.asStr() ?: "") }
    var q by remember { mutableStateOf("") }
    var selected by remember { mutableStateOf(if (p.type == "multi_select" || p.type == "person" || p.type == "relation") raw.asArr().map { it.asStr() } else listOfNotNull(raw?.asStr()?.takeIf { it.isNotEmpty() })) }
    var relRows by remember { mutableStateOf<List<Pair<String, String>>>(emptyList()) }
    fun set(v: Any?) = scope.launch {
        try {
            db.setProp(row, p.id, v)
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }
    Sheet(onDismiss, p.name) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            when (p.type) {
                "title", "text", "url", "email", "phone", "number" -> {
                    Field(
                        text, { text = it }, singleLine = p.type != "text" && p.type != "title", minLines = if (p.type == "text") 3 else 1,
                        keyboard = when (p.type) {
                            "number" -> KeyboardType.Decimal
                            "url" -> KeyboardType.Uri
                            "email" -> KeyboardType.Email
                            "phone" -> KeyboardType.Phone
                            else -> KeyboardType.Text
                        },
                    )
                    Spacer(Modifier.height(12.dp))
                    Btn(s["common.save"], {
                        val v = text.trim()
                        set(if (v.isEmpty()) null else if (p.type == "number") v.toDoubleOrNull() else v)
                        onDismiss()
                    }, Modifier.fillMaxWidth(), kind = BtnKind.Primary)
                }
                "select", "multi_select", "status" -> {
                    Field(q, { q = it }, placeholder = s["db.searchOrCreate"])
                    Spacer(Modifier.height(8.dp))
                    val opts = p.options.filter { q.isBlank() || it.name.contains(q, true) }
                    for (o in opts) Row(
                        Modifier.fillMaxWidth().clip(RoundedCornerShape(5.dp)).clickable {
                            if (p.type == "multi_select") {
                                selected = if (o.id in selected) selected - o.id else selected + o.id
                                set(selected)
                            } else {
                                set(if (selected.firstOrNull() == o.id) null else o.id)
                                onDismiss()
                            }
                        }.padding(vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Chip(o.name, bg = c.bgColor(o.color.ifEmpty { "gray" }) ?: c.bgActive)
                        Spacer(Modifier.weight(1f))
                        if (o.id in selected || o.name in selected) LnIcon("check", 16.dp, c.accent)
                    }
                    if (q.isNotBlank() && p.options.none { it.name == q.trim() } && p.type != "status") {
                        cn.lemonit.note.ui.components.ListRow(s.t("db.createOption", "name" to q.trim()), icon = "plus") {
                            scope.launch {
                                try {
                                    val next = db.schemaCopy()
                                    @Suppress("UNCHECKED_CAST")
                                    val props = next["properties"] as MutableList<Any?>
                                    val idx = props.indexOfFirst { it.asObj().str("id") == p.id }
                                    @Suppress("UNCHECKED_CAST")
                                    val prop = props[idx] as MutableMap<String, Any?>
                                    @Suppress("UNCHECKED_CAST")
                                    val options = (prop["options"] as? MutableList<Any?>) ?: ArrayList<Any?>().also { prop["options"] = it }
                                    val o = linkedMapOf<String, Any?>("id" to DbState.newOptionId(), "name" to q.trim(), "color" to COLOR_NAMES[options.size % COLOR_NAMES.size])
                                    options.add(o)
                                    db.saveSchema(next)
                                    val id = o["id"] as String
                                    if (p.type == "multi_select") {
                                        selected = selected + id
                                        db.setProp(row, p.id, selected)
                                    } else {
                                        db.setProp(row, p.id, id)
                                        onDismiss()
                                    }
                                    q = ""
                                } catch (e: RpcException) {
                                    Toasts.error(errorText(e, s))
                                }
                            }
                        }
                    }
                }
                "date" -> {
                    val v = raw as? Map<*, *>
                    var start by remember { mutableStateOf(v?.get("start")?.toString() ?: (raw as? String) ?: "") }
                    var end by remember { mutableStateOf(v?.get("end")?.toString() ?: "") }
                    var withEnd by remember { mutableStateOf(end.isNotEmpty()) }
                    ListRow(start.ifEmpty { s["common.none"] }, icon = "calendar") { pickDate(ctx, start) { start = it } }
                    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = 6.dp)) {
                        Txt(s["db.endDate"], Modifier.weight(1f))
                        LnSwitch(withEnd, { withEnd = it })
                    }
                    if (withEnd) ListRow(end.ifEmpty { s["common.none"] }, icon = "calendar") { pickDate(ctx, end.ifEmpty { start }) { end = it } }
                    Spacer(Modifier.height(12.dp))
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Btn(s["common.remove"], { set(null); onDismiss() }, Modifier.weight(1f))
                        Btn(s["common.save"], {
                            set(if (start.isEmpty()) null else if (withEnd && end.isNotEmpty()) mapOf("start" to start, "end" to end) else mapOf("start" to start))
                            onDismiss()
                        }, Modifier.weight(1f), kind = BtnKind.Primary)
                    }
                }
                "person" -> {
                    for (u in db.store.users.values.sortedBy { it.name }) ListRow(u.name, leading = { cn.lemonit.note.ui.components.Avatar(u.name, 24.dp) },
                        trailing = { if (u.id in selected) LnIcon("check", 16.dp, c.accent) }) {
                        selected = if (u.id in selected) selected - u.id else selected + u.id
                        set(selected)
                    }
                }
                "relation" -> {
                    val target = p.raw.str("database_id")
                    LaunchedEffect(q) {
                        delay(150)
                        relRows = try {
                            db.store.api.post("/api/databases/$target/query", mapOf("search" to q, "limit" to 30)).arr("rows").map { val o = it.asObj(); o.str("id") to o.str("title") }
                        } catch (_: RpcException) {
                            emptyList()
                        }
                    }
                    Field(q, { q = it }, placeholder = s["common.search"], leadingIcon = "search")
                    for ((id, title) in relRows) ListRow(title.ifEmpty { s["common.untitled"] }, icon = "page",
                        trailing = { if (id in selected) LnIcon("check", 16.dp, c.accent) }) {
                        selected = if (id in selected) selected - id else selected + id
                        set(selected)
                    }
                }
                "files" -> {
                    val list = raw.asArr().map { it.asObj() }
                    val nav = LocalNav.current
                    for ((i, f) in list.withIndex()) ListRow(f.str("name"), icon = "paperclip", trailing = {
                        IconBtn("close", { set(list.filterIndexed { k, _ -> k != i }) }, size = 32.dp)
                    }) { nav.push(Route.File(f.str("file_id"), f.str("name"), "", row.id)) }
                    Faint(s["android.db.files_hint"], Modifier.padding(vertical = 8.dp))
                }
                "checkbox" -> Row(verticalAlignment = Alignment.CenterVertically) {
                    CheckBox(raw == true, { set(it); onDismiss() })
                }
                else -> Faint(s["db.computed"])
            }
            Spacer(Modifier.height(12.dp))
        }
    }
}

/** 属性设置（与网页版 PropertyEditor 一致）：名称、类型、选项、数字格式、公式、关联（可双向）、汇总、编号前缀。 */
@Composable
fun PropertyEditorSheet(db: DbState, propId: String?, onDismiss: () -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    val cur = db.prop(propId)
    @Suppress("UNCHECKED_CAST")
    var draft by remember {
        mutableStateOf<MutableMap<String, Any?>>(
            (cn.lemonit.note.core.deepMutable(cur?.raw) as? MutableMap<String, Any?>) ?: linkedMapOf("id" to DbState.newPropId(), "name" to "", "type" to "text"),
        )
    }
    var typeSheet by remember { mutableStateOf(false) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    var tick by remember { mutableStateOf(0) }
    fun put(k: String, v: Any?) {
        draft[k] = v
        tick++
    }
    val type = draft["type"].asStr()
    Sheet(onDismiss, s[if (cur == null) "db.newProperty" else "db.editProperty"]) {
        @Suppress("UNUSED_EXPRESSION") tick
        Column(Modifier.padding(horizontal = 16.dp)) {
            Field(draft["name"].asStr(), { put("name", it) }, label = s["db.property"])
            Spacer(Modifier.height(12.dp))
            if (type != "title") ListRow(s["db.types.$type"], icon = DbState.TYPE_ICONS[type], subtitle = s["db.type"]) { typeSheet = true }
            when (type) {
                "select", "multi_select", "status" -> {
                    SectionLabel(s["db.options"])
                    @Suppress("UNCHECKED_CAST")
                    val opts = (draft["options"] as? MutableList<Any?>) ?: ArrayList<Any?>().also { draft["options"] = it }
                    for ((i, o) in opts.withIndex()) {
                        @Suppress("UNCHECKED_CAST")
                        val om = o as MutableMap<String, Any?>
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Box(Modifier.size(18.dp).clip(RoundedCornerShape(4.dp)).background(c.bgColor(om["color"].asStr().ifEmpty { "gray" }) ?: c.bgActive).clickable {
                                val k = COLOR_NAMES.indexOf(om["color"].asStr())
                                om["color"] = COLOR_NAMES[(k + 1) % COLOR_NAMES.size]
                                tick++
                            })
                            Spacer(Modifier.width(8.dp))
                            Field(om["name"].asStr(), { om["name"] = it; tick++ }, Modifier.weight(1f))
                            IconBtn("close", { opts.removeAt(i); tick++ }, size = 34.dp)
                        }
                        Spacer(Modifier.height(6.dp))
                    }
                    Btn(s["db.addOption"], {
                        opts.add(linkedMapOf("id" to DbState.newOptionId(), "name" to s["db.option"] + " " + (opts.size + 1), "color" to COLOR_NAMES[opts.size % COLOR_NAMES.size],
                            "group" to if (type == "status") "todo" else null))
                        tick++
                    }, small = true, icon = "plus")
                }
                "number" -> {
                    SectionLabel(s["db.numberFormat"])
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        for (f in listOf("number", "comma", "percent", "yuan", "dollar")) Chip(s["db.fmt.$f"], bg = if (draft["format"].asStr("number") == f) c.accentSoft else c.bgActive) { put("format", f) }
                    }
                }
                "formula" -> {
                    SectionLabel("Formula")
                    Field(draft["expression"].asStr(), { put("expression", it) }, singleLine = false, minLines = 3, placeholder = "prop(\"…\")")
                    Faint(s["db.formulaTip"], Modifier.padding(top = 6.dp), size = 12.sp)
                }
                "relation" -> {
                    SectionLabel(s["db.relatedDb"])
                    for (p in db.store.pages.values.filter { it.isDatabase && it.trashedAt == 0L }) ListRow(
                        p.title.ifEmpty { s["common.untitled"] }, icon = "database",
                        trailing = { if (draft["database_id"] == p.id) LnIcon("check", 16.dp, c.accent) },
                    ) { put("database_id", p.id) }
                    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = 8.dp)) {
                        Txt(s["db.twoWay"], Modifier.weight(1f))
                        LnSwitch(draft["two_way"] == true, { put("two_way", it) })
                    }
                }
                "rollup" -> {
                    SectionLabel(s["db.viaRelation"])
                    for (p in db.props.filter { it.type == "relation" }) ListRow(p.name, icon = "relation", trailing = { if (draft["relation"] == p.id) LnIcon("check", 16.dp, c.accent) }) { put("relation", p.id) }
                    var targets by remember { mutableStateOf<List<Pair<String, String>>>(emptyList()) }
                    val relDb = db.prop(draft["relation"].asStr())?.raw?.str("database_id") ?: ""
                    LaunchedEffect(relDb) {
                        targets = if (relDb.isEmpty()) emptyList() else try {
                            db.store.api.get("/api/databases/$relDb").obj("schema").arr("properties").map { val o = it.asObj(); o.str("id") to o.str("name") }
                        } catch (_: RpcException) {
                            emptyList()
                        }
                    }
                    SectionLabel(s["db.targetProp"])
                    for ((id, name) in targets) ListRow(name, trailing = { if (draft["target"] == id) LnIcon("check", 16.dp, c.accent) }) { put("target", id) }
                    SectionLabel(s["db.calc"])
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.padding(bottom = 6.dp)) {
                        for (f in listOf("show_original", "count", "sum", "average", "min", "max")) Chip(s["db.fn.$f"], bg = if (draft["function"].asStr("show_original") == f) c.accentSoft else c.bgActive) { put("function", f) }
                    }
                }
                "unique_id" -> Field(draft["prefix"].asStr(), { put("prefix", it) }, label = s["db.prefix"])
            }
            Spacer(Modifier.height(16.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (cur != null && type != "title") Btn(s["db.deleteProperty"], {
                    confirm = ConfirmRequest(s["db.deleteProperty"], cur.name, s["common.delete"], true) {
                        scope.launch {
                            try {
                                val next = db.schemaCopy()
                                @Suppress("UNCHECKED_CAST")
                                (next["properties"] as MutableList<Any?>).removeAll { it.asObj().str("id") == cur.id }
                                db.saveSchema(next)
                                onDismiss()
                            } catch (e: RpcException) {
                                Toasts.error(errorText(e, s))
                            }
                        }
                    }
                }, Modifier.weight(1f), kind = BtnKind.Danger)
                Btn(s["common.save"], {
                    scope.launch {
                        try {
                            val next = db.schemaCopy()
                            @Suppress("UNCHECKED_CAST")
                            val props = next["properties"] as MutableList<Any?>
                            val d = LinkedHashMap(draft)
                            if (d["name"].asStr().isBlank()) d["name"] = s["db.property"]
                            if (d["type"] == "status" && (d["options"] as? List<*>).isNullOrEmpty()) d["options"] = listOf(
                                mapOf("id" to DbState.newOptionId(), "name" to s["db.todo"], "color" to "gray", "group" to "todo"),
                                mapOf("id" to DbState.newOptionId(), "name" to s["db.doing"], "color" to "blue", "group" to "doing"),
                                mapOf("id" to DbState.newOptionId(), "name" to s["db.done"], "color" to "green", "group" to "done"),
                            )
                            val i = props.indexOfFirst { it.asObj().str("id") == d["id"] }
                            if (i >= 0) props[i] = d else props.add(d)
                            db.saveSchema(next)
                            onDismiss()
                        } catch (e: RpcException) {
                            Toasts.error(errorText(e, s))
                        }
                    }
                }, Modifier.weight(1f), kind = BtnKind.Primary)
            }
            Spacer(Modifier.height(12.dp))
        }
    }
    if (typeSheet) ActionSheet(DbState.PROP_TYPES.map { t -> MenuItem(s["db.types.$t"], DbState.TYPE_ICONS[t], checked = t == type) { put("type", t) } }, { typeSheet = false }, s["db.type"])
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

private fun opsFor(type: String): List<String> = when (type) {
    "number", "formula", "rollup" -> listOf("=", "!=", ">", "<", ">=", "<=", "is_empty", "is_not_empty")
    "date", "created_time", "last_edited_time" -> listOf("is", "before", "after", "on_or_before", "on_or_after", "is_empty", "is_not_empty")
    "select", "status" -> listOf("is", "is_not", "is_empty", "is_not_empty")
    "multi_select", "person", "relation", "files" -> listOf("contains", "not_contains", "is_empty", "is_not_empty")
    "checkbox" -> listOf("is")
    else -> listOf("contains", "not_contains", "is", "is_not", "starts_with", "ends_with", "is_empty", "is_not_empty")
}

/** 筛选（与网页版 FilterEditor 一致：同一层「并且 / 或者」）。 */
@Composable
fun FilterSheet(db: DbState, onDismiss: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    val ctx = LocalContext.current
    val f = db.view?.config?.obj("filter") ?: emptyMap()
    val mode = if (f.containsKey("or")) "or" else "and"
    var conds by remember { mutableStateOf((f.arr("and").ifEmpty { f.arr("or") }).map { LinkedHashMap(it.asObj()) as MutableMap<String, Any?> }) }
    var m by remember { mutableStateOf(mode) }
    var pick by remember { mutableStateOf<Pair<Int, String>?>(null) }
    fun save() = scope.launch {
        runCatching { db.updateView(mapOf("filter" to if (conds.isEmpty()) null else mapOf(m to conds))) }
    }
    Sheet(onDismiss, s["db.where"]) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            if (conds.size > 1) cn.lemonit.note.ui.components.Segmented(listOf("and" to s["db.and"], "or" to s["db.or"]), m, { m = it; save() })
            for ((i, cnd) in conds.withIndex()) {
                val p = db.prop(cnd["prop"].asStr())
                val op = cnd["op"].asStr()
                Column(Modifier.padding(vertical = 6.dp)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        Chip(p?.name ?: "?") { pick = i to "prop" }
                        Chip(s["db.ops.$op"]) { pick = i to "op" }
                        Spacer(Modifier.weight(1f))
                        IconBtn("close", { conds = conds.filterIndexed { k, _ -> k != i }; save() }, size = 32.dp)
                    }
                    if (op != "is_empty" && op != "is_not_empty") {
                        when (p?.type) {
                            "select", "status", "multi_select" -> Chip(cnd["value"].asStr().ifEmpty { s["common.none"] }) { pick = i to "value" }
                            "checkbox" -> CheckBox(cnd["value"] == true, { cnd["value"] = it; conds = conds.toList(); save() })
                            "date", "created_time", "last_edited_time" -> Chip(cnd["value"].asStr().ifEmpty { s["common.none"] }) {
                                pickDate(ctx, cnd["value"].asStr()) { d -> cnd["value"] = d; conds = conds.toList(); save() }
                            }
                            else -> Field(cnd["value"].asStr(), { cnd["value"] = it; conds = conds.toList() }, onDone = { save() })
                        }
                    }
                }
            }
            Spacer(Modifier.height(8.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Btn(s["db.addFilter"], {
                    val p = db.props.first()
                    conds = conds + mutableMapOf<String, Any?>("prop" to p.id, "op" to opsFor(p.type).first(), "value" to "")
                    save()
                }, small = true, icon = "plus")
                Btn(s["common.apply"], { save(); onDismiss() }, small = true, kind = BtnKind.Primary)
            }
            Spacer(Modifier.height(12.dp))
        }
    }
    pick?.let { (i, what) ->
        val cnd = conds[i]
        val p = db.prop(cnd["prop"].asStr())
        val items = when (what) {
            "prop" -> db.props.map { x -> MenuItem(x.name, DbState.TYPE_ICONS[x.type]) { cnd["prop"] = x.id; cnd["op"] = opsFor(x.type).first(); cnd["value"] = ""; conds = conds.toList(); save() } }
            "op" -> opsFor(p?.type ?: "text").map { o -> MenuItem(s["db.ops.$o"], checked = cnd["op"] == o) { cnd["op"] = o; conds = conds.toList(); save() } }
            else -> (p?.options ?: emptyList()).map { o -> MenuItem(o.name, checked = cnd["value"] == o.name) { cnd["value"] = o.name; conds = conds.toList(); save() } }
        }
        ActionSheet(items, { pick = null })
    }
}

/** 排序。 */
@Composable
fun SortSheet(db: DbState, onDismiss: () -> Unit) {
    val s = Ln.s
    val scope = rememberCoroutineScope()
    var sorts by remember { mutableStateOf<List<JObj>>(db.view?.config?.arr("sorts")?.map { it.asObj() } ?: emptyList()) }
    var pick by remember { mutableStateOf<Int?>(null) }
    fun save() = scope.launch { runCatching { db.updateView(mapOf("sorts" to sorts.ifEmpty { null })) } }
    Sheet(onDismiss, s["db.addSort"]) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            for ((i, so) in sorts.withIndex()) Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = 4.dp)) {
                Chip(db.prop(so.str("prop"))?.name ?: "?") { pick = i }
                Spacer(Modifier.width(6.dp))
                Chip(s[if (so.str("dir") == "desc") "db.desc" else "db.asc"]) {
                    sorts = sorts.mapIndexed { k, x -> if (k == i) x + ("dir" to if (x.str("dir") == "desc") "asc" else "desc") else x }
                    save()
                }
                Spacer(Modifier.weight(1f))
                IconBtn("close", { sorts = sorts.filterIndexed { k, _ -> k != i }; save() }, size = 32.dp)
            }
            Btn(s["db.addSort"], { sorts = sorts + mapOf("prop" to db.props.first().id, "dir" to "asc"); save() }, small = true, icon = "plus")
            Spacer(Modifier.height(12.dp))
        }
    }
    pick?.let { i -> ActionSheet(db.props.map { p -> MenuItem(p.name, DbState.TYPE_ICONS[p.type]) { sorts = sorts.mapIndexed { k, x -> if (k == i) x + ("prop" to p.id) else x }; save() } }, { pick = null }) }
}

/** 视图设置：名称、布局、分组、日期属性、显示的属性、卡片封面、删除视图。 */
@Composable
fun ViewSettingsSheet(db: DbState, canEdit: Boolean, onProp: (String) -> Unit, onDismiss: () -> Unit) {
    val s = Ln.s
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    val v = db.view ?: return
    var pick by remember { mutableStateOf<String?>(null) }
    var name by remember { mutableStateOf(v.name) }
    var confirm by remember { mutableStateOf<ConfirmRequest?>(null) }
    fun upd(patch: Map<String, Any?>, n: String? = null, t: String? = null) = scope.launch {
        try {
            db.updateView(patch, n, t)
        } catch (e: RpcException) {
            Toasts.error(errorText(e, s))
        }
    }
    Sheet(onDismiss, s["db.layout"]) {
        Column(Modifier.padding(horizontal = 16.dp)) {
            if (canEdit) Field(name, { name = it }, label = s["common.name"], onDone = { upd(emptyMap(), name) })
            Spacer(Modifier.height(8.dp))
        }
        ListRow(s["db.views.${v.type}"], icon = DbState.VIEW_ICONS[v.type], subtitle = s["db.layout"]) { pick = "type" }
        if (v.type == "board" || v.type == "table" || v.type == "list") ListRow(
            db.prop(v.config.obj("group_by").str("prop"))?.name ?: s["common.none"], icon = "group", subtitle = s["db.groupBy"],
        ) { pick = "group" }
        if (v.type == "calendar" || v.type == "timeline") ListRow(db.prop(v.config.str("date_prop"))?.name ?: s["common.none"], icon = "calendar", subtitle = s["db.dateProp"]) { pick = "date" }
        if (v.type == "gallery") ListRow(db.prop(v.config.str("card_cover"))?.name ?: s["android.db.page_cover"], icon = "image", subtitle = s["android.db.card_cover"]) { pick = "cover" }
        SectionLabel(s["db.properties"])
        val visible = v.config.arr("visible").map { it.asStr() }
        for (p in db.props) Row(
            Modifier.fillMaxWidth().clickable(enabled = canEdit) { onProp(p.id) }.padding(horizontal = 16.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            LnIcon(DbState.TYPE_ICONS[p.type] ?: "text", 16.dp, c.text3)
            Spacer(Modifier.width(10.dp))
            Txt(p.name, Modifier.weight(1f))
            if (p.type != "title") LnSwitch(visible.isEmpty() || p.id in visible, { on ->
                val base = visible.ifEmpty { db.props.map { it.id } }
                upd(mapOf("visible" to if (on) base + p.id else base - p.id))
            })
        }
        if (canEdit) ListRow(s["db.newProperty"], icon = "plus") { onProp("") }
        if (canEdit && db.views.size > 1) ListRow(s["db.deleteView"], icon = "trash", danger = true) {
            confirm = ConfirmRequest(s["db.deleteView"], v.name, s["common.delete"], true) { scope.launch { runCatching { db.deleteView(v.id) }; onDismiss() } }
        }
        Spacer(Modifier.height(8.dp))
    }
    when (pick) {
        "type" -> ActionSheet(DbState.VIEW_TYPES.map { t -> MenuItem(s["db.views.$t"], DbState.VIEW_ICONS[t], checked = v.type == t) { upd(emptyMap(), t = t) } }, { pick = null })
        "group" -> ActionSheet(
            listOf(MenuItem(s["common.none"]) { upd(mapOf("group_by" to null)) }) +
                db.props.filter { it.type in setOf("select", "status", "multi_select", "person", "checkbox", "date") }.map { p -> MenuItem(p.name, DbState.TYPE_ICONS[p.type]) { upd(mapOf("group_by" to mapOf("prop" to p.id))) } },
            { pick = null },
        )
        "date" -> ActionSheet(db.props.filter { it.type in setOf("date", "created_time", "last_edited_time") }.map { p -> MenuItem(p.name, "calendar") { upd(mapOf("date_prop" to p.id)) } }, { pick = null })
        "cover" -> ActionSheet(
            listOf(MenuItem(s["android.db.page_cover"]) { upd(mapOf("card_cover" to "page_cover")) }) +
                db.props.filter { it.type == "files" }.map { p -> MenuItem(p.name, "paperclip") { upd(mapOf("card_cover" to p.id)) } },
            { pick = null },
        )
    }
    confirm?.let { ConfirmDialog(it) { confirm = null } }
}

/** 行页面的属性面板（与网页版 RowProps 一致）。 */
@Composable
fun RowProps(store: cn.lemonit.note.data.WorkspaceStore, databaseId: String, rowId: String, editable: Boolean) {
    val scope = rememberCoroutineScope()
    val db = remember(databaseId) { DbState(store, databaseId, null, scope) }
    var row by remember { mutableStateOf<DbRow?>(null) }
    var cell by remember { mutableStateOf<DbProp?>(null) }
    var propEdit by remember { mutableStateOf<String?>(null) }
    suspend fun loadRow() {
        row = try {
            val r = store.api.get("/api/rows/$rowId")
            DbRow.from(r.obj("row").ifEmpty { r })
        } catch (_: RpcException) {
            // 没有单行接口时从查询结果里找
            db.rows.firstOrNull { it.id == rowId }
        }
    }
    LaunchedEffect(databaseId, rowId) {
        db.load()
        loadRow()
        store.realtime.collect { m -> if (m.type == "page" && m.data.obj("meta").str("id") == rowId) loadRow() }
    }
    val c = Ln.colors
    val r = row ?: return
    Column(Modifier.fillMaxWidth().padding(bottom = 12.dp)) {
        for (p in db.props.filter { it.type != "title" }) Row(
            Modifier.fillMaxWidth().heightIn(min = 36.dp).clip(RoundedCornerShape(4.dp))
                .clickable(enabled = editable && !p.computed) {
                    if (p.type == "checkbox") scope.launch { runCatching { db.setProp(r, p.id, r.props[p.id] != true); loadRow() } } else cell = p
                }.padding(vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(Modifier.width(130.dp), verticalAlignment = Alignment.CenterVertically) {
                LnIcon(DbState.TYPE_ICONS[p.type] ?: "text", 15.dp, c.text3)
                Spacer(Modifier.width(6.dp))
                Txt(p.name, size = 14.sp, color = c.text2, maxLines = 1)
            }
            Box(Modifier.weight(1f)) { CellValue(db, p, r, maxLines = 3) }
        }
        if (editable && db.canEdit) Row(Modifier.clickable { propEdit = "" }.padding(vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            LnIcon("plus", 15.dp, c.text3)
            Spacer(Modifier.width(6.dp))
            Txt(Ln.s["db.newProperty"], size = 14.sp, color = c.text3)
        }
        Box(Modifier.fillMaxWidth().height(1.dp).background(c.border))
    }
    cell?.let { p -> CellEditorSheet(db, r, p) { cell = null; scope.launch { delay(400); loadRow() } } }
    propEdit?.let { PropertyEditorSheet(db, it.ifEmpty { null }) { propEdit = null } }
    @Suppress("UNUSED_VARIABLE") val u = FontWeight.Normal to Arrangement.Top
}

@Suppress("unused")
private fun JObj.flag(k: String) = bool(k)
