package cn.lemonit.note.ui.database

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.Json
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asArr
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.asStr
import cn.lemonit.note.core.deepMutable
import cn.lemonit.note.core.int
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.UserLite
import cn.lemonit.note.data.WorkspaceStore
import cn.lemonit.note.data.roleAtLeast
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.Locale

data class DbOption(val id: String, val name: String, val color: String, val group: String)

data class DbProp(val id: String, val name: String, val type: String, val raw: JObj) {
    val options: List<DbOption> get() = raw.arr("options").map { val o = it.asObj(); DbOption(o.str("id"), o.str("name"), o.str("color"), o.str("group")) }
    val format get() = raw.str("format")
    val computed get() = type in DbState.COMPUTED
}

data class DbView(val id: String, val name: String, val type: String, val position: String, val config: JObj)

data class DbRow(
    val id: String, val title: String, val icon: String, val position: String,
    val props: JObj, val computed: JObj, val createdAt: Long, val createdBy: String, val updatedAt: Long, val updatedBy: String,
    val cover: String = "",
) {
    companion object {
        fun from(o: JObj) = DbRow(
            o.str("id"), o.str("title"), o.str("icon"), o.str("position"), o.obj("props"), o.obj("computed"),
            o.long("created_at"), o.str("created_by"), o.long("updated_at"), o.str("updated_by"), o.str("cover"),
        )
    }
}

data class DbGroup(val key: String, val label: String, val color: String, val rows: List<DbRow>, val count: Int)

/**
 * 一个数据库的状态与操作（与网页版 useDatabase.ts 一致：查询、建行、改属性、移动行、改结构、改视图）。
 * 查询、公式、关联、汇总都在服务端（副本引擎）算，界面只显示。
 */
class DbState(val store: WorkspaceStore, val dbId: String, initialView: String?, private val scope: CoroutineScope) {
    var page by mutableStateOf<JObj>(emptyMap())
    var props by mutableStateOf<List<DbProp>>(emptyList())
    var schema by mutableStateOf<JObj>(emptyMap())
    var views by mutableStateOf<List<DbView>>(emptyList())
    var role by mutableStateOf("")
    var viewId by mutableStateOf(initialView ?: "")
    var rows by mutableStateOf<List<DbRow>>(emptyList())
    var groups by mutableStateOf<List<DbGroup>?>(null)
    var calcs by mutableStateOf<JObj>(emptyMap())
    var total by mutableStateOf(0)
    var loading by mutableStateOf(true)
    var error by mutableStateOf<String?>(null)
    var search by mutableStateOf("")
    private var qseq = 0
    private var timer: Job? = null

    val view: DbView? get() = views.firstOrNull { it.id == viewId } ?: views.firstOrNull()
    val canEdit get() = roleAtLeast(role, "editor")
    fun prop(id: String?) = props.firstOrNull { it.id == id }
    val titleProp get() = props.firstOrNull { it.type == "title" }

    val visibleProps: List<DbProp>
        get() {
            val v = view ?: return props
            val vis = v.config.arr("visible").map { it.asStr() }
            if (vis.isEmpty()) return props
            val list = vis.mapNotNull { prop(it) }
            val t = titleProp
            return if (t != null && t !in list) listOf(t) + list else list
        }

    suspend fun load() {
        try {
            val r = store.api.get("/api/databases/$dbId")
            page = r.obj("page")
            schema = r.obj("schema")
            props = schema.arr("properties").map { val o = it.asObj(); DbProp(o.str("id"), o.str("name"), o.str("type"), o) }
            views = r.arr("views").map { val o = it.asObj(); DbView(o.str("id"), o.str("name"), o.str("type"), o.str("position"), o.obj("config")) }.sortedBy { it.position }
            role = r.str("role")
            if (views.none { it.id == viewId }) viewId = views.firstOrNull()?.id ?: ""
            query()
            error = null
        } catch (e: RpcException) {
            error = e.message
        } finally {
            loading = false
        }
    }

    suspend fun query() {
        val my = ++qseq
        try {
            val r = store.api.post("/api/databases/$dbId/query", mapOf("view_id" to viewId, "search" to search))
            if (my != qseq) return
            for ((id, u) in r.obj("users")) store.users[id] = UserLite.from(u.asObj().let { o -> if (o.str("id").isEmpty()) o + ("id" to id) else o })
            rows = r.arr("rows").map { DbRow.from(it.asObj()) }
            groups = r["groups"]?.asArr()?.map { g ->
                val o = g.asObj()
                DbGroup(o.str("key"), o.str("label"), o.str("color"), o.arr("rows").map { DbRow.from(it.asObj()) }, o.int("count"))
            }
            total = r.int("total", rows.size)
            calcs = r.obj("calcs")
        } catch (e: RpcException) {
            error = e.message
        }
    }

    fun requery(delayMs: Long = 250) {
        timer?.cancel()
        timer = scope.launch {
            delay(delayMs)
            query()
        }
    }

    suspend fun addRow(props: Map<String, Any?> = emptyMap(), title: String = "", afterId: String? = null, first: Boolean = false, templateId: String? = null): DbRow? {
        val body = HashMap<String, Any?>()
        body["title"] = title
        body["props"] = props
        if (afterId != null) body["after_id"] = afterId
        if (first) body["first"] = true
        if (templateId != null) body["template_id"] = templateId
        val r = store.api.post("/api/databases/$dbId/rows", body)
        query()
        return r.obj("row").takeIf { it.isNotEmpty() }?.let(DbRow::from)
    }

    suspend fun setProp(row: DbRow, pid: String, value: Any?) {
        val p = prop(pid)
        try {
            if (p?.type == "title") store.api.patch("/api/rows/${row.id}", mapOf("props" to mapOf("title" to value)))
            else store.api.patch("/api/rows/${row.id}", mapOf("props" to mapOf(pid to value)))
        } finally {
            requery(300)
        }
    }

    suspend fun moveRow(row: DbRow, afterId: String?, extraProps: Map<String, Any?>? = null) {
        val body = HashMap<String, Any?>()
        body["after_id"] = afterId ?: ""
        body["first"] = afterId == null
        if (extraProps != null) body["props"] = extraProps
        store.api.patch("/api/rows/${row.id}", body)
        query()
    }

    suspend fun saveSchema(next: JObj): Boolean {
        val r = store.api.put("/api/databases/$dbId/schema", next)
        schema = r.obj("schema").ifEmpty { next }
        props = schema.arr("properties").map { val o = it.asObj(); DbProp(o.str("id"), o.str("name"), o.str("type"), o) }
        query()
        return true
    }

    /** 改当前视图的配置（只读角色只在本机临时生效，同网页版）。 */
    suspend fun updateView(patch: Map<String, Any?>, name: String? = null, type: String? = null) {
        val v = view ?: return
        val cfg = LinkedHashMap(v.config)
        for ((k, x) in patch) if (x == null) cfg.remove(k) else cfg[k] = x
        views = views.map { if (it.id == v.id) it.copy(config = cfg, name = name ?: it.name, type = type ?: it.type) else it }
        requery(0)
        if (!canEdit) return
        val body = HashMap<String, Any?>()
        body["config"] = cfg
        if (name != null) body["name"] = name
        if (type != null) body["type"] = type
        store.api.patch("/api/views/${v.id}", body)
    }

    suspend fun addView(type: String, name: String) {
        val cfg = HashMap<String, Any?>()
        if (type == "board") (props.firstOrNull { it.type == "status" } ?: props.firstOrNull { it.type == "select" })?.let { cfg["group_by"] = mapOf("prop" to it.id) }
        if (type == "calendar" || type == "timeline") props.firstOrNull { it.type == "date" }?.let { cfg["date_prop"] = it.id }
        val r = store.api.post("/api/databases/$dbId/views", mapOf("name" to name, "type" to type, "config" to cfg))
        val o = r.obj("view")
        val v = DbView(o.str("id"), o.str("name"), o.str("type"), o.str("position"), o.obj("config"))
        views = views + v
        viewId = v.id
        query()
    }

    suspend fun deleteView(id: String) {
        store.api.del("/api/views/$id")
        views = views.filter { it.id != id }
        if (viewId == id) viewId = views.firstOrNull()?.id ?: ""
        query()
    }

    /** 可变副本（改结构用）。 */
    @Suppress("UNCHECKED_CAST")
    fun schemaCopy(): MutableMap<String, Any?> = (deepMutable(schema) as? MutableMap<String, Any?>) ?: linkedMapOf("properties" to ArrayList<Any?>())

    companion object {
        val PROP_TYPES = listOf(
            "text", "number", "select", "multi_select", "status", "date", "person", "files", "checkbox", "url", "email", "phone",
            "formula", "relation", "rollup", "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id",
        )
        val COMPUTED = setOf("formula", "rollup", "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id")
        val TYPE_ICONS = mapOf(
            "title" to "text", "text" to "text", "number" to "number", "select" to "select", "multi_select" to "tags", "status" to "status",
            "date" to "calendar", "person" to "person", "files" to "paperclip", "checkbox" to "checkbox", "url" to "link", "email" to "mail",
            "phone" to "phone", "formula" to "formula", "relation" to "relation", "rollup" to "rollup", "created_time" to "clock",
            "created_by" to "person", "last_edited_time" to "clock", "last_edited_by" to "person", "unique_id" to "id",
        )
        val VIEW_ICONS = mapOf("table" to "table", "board" to "board", "list" to "list", "gallery" to "gallery", "calendar" to "calendar", "timeline" to "timeline", "chart" to "chart")
        val VIEW_TYPES = listOf("table", "board", "list", "gallery", "calendar", "timeline", "chart")

        fun newPropId() = "p" + randomId()
        fun newOptionId() = "o" + randomId()
        private fun randomId() = (1..6).map { "abcdefghijklmnopqrstuvwxyz0123456789".random() }.joinToString("")

        /** 数字格式（与网页版 formatNumber 一致）。 */
        fun formatNumber(v: Any?, fmt: String): String {
            if (v == null || v == "") return ""
            val n = (v as? Number)?.toDouble() ?: v.toString().toDoubleOrNull() ?: return v.toString()
            return when (fmt) {
                "comma" -> String.format(Locale.US, "%,.${decimals(n)}f", n)
                "percent" -> (Math.round(n * 1000) / 10.0).let { if (it == Math.rint(it)) "${it.toLong()}%" else "$it%" }
                "yuan" -> "¥" + String.format(Locale.US, "%,.2f", n)
                "dollar" -> "$" + String.format(Locale.US, "%,.2f", n)
                "euro" -> "€" + String.format(Locale.US, "%,.2f", n)
                else -> if (n == Math.rint(n) && kotlin.math.abs(n) < 1e15) n.toLong().toString() else (Math.round(n * 1e6) / 1e6).toString()
            }
        }

        private fun decimals(n: Double): Int = if (n == Math.rint(n)) 0 else 2

        fun dateText(v: Any?): String = when (v) {
            null -> ""
            is String -> v
            is Map<*, *> -> {
                val s = v["start"]?.toString() ?: ""
                val e = v["end"]?.toString() ?: ""
                if (e.isNotEmpty()) "$s → $e" else s
            }
            else -> v.toString()
        }

        /** 单元格的纯文字（列表、日历、时间线、复制用）。 */
        fun cellText(p: DbProp, row: DbRow, userName: (String) -> String, pageTitle: (String) -> String?): String {
            if (p.type == "title") return row.title
            val raw = row.props[p.id]
            val comp = row.computed[p.id]
            return when (p.type) {
                "number" -> formatNumber(raw, p.format)
                "select", "status" -> p.options.firstOrNull { it.id == raw || it.name == raw }?.name ?: raw.asStr()
                "multi_select" -> raw.asArr().mapNotNull { x -> p.options.firstOrNull { it.id == x || it.name == x }?.name }.joinToString(", ")
                "date" -> dateText(raw)
                "person" -> raw.asArr().joinToString(", ") { userName(it.asStr()) }
                "checkbox" -> ""
                "files" -> raw.asArr().joinToString(", ") { it.asObj().str("name") }
                "relation" -> raw.asArr().mapIndexed { i, x -> comp.asArr().getOrNull(i)?.asStr() ?: pageTitle(x.asStr()) ?: "…" }.joinToString(", ")
                "created_time" -> cn.lemonit.note.data.Time.date(row.createdAt, true)
                "last_edited_time" -> cn.lemonit.note.data.Time.date(row.updatedAt, true)
                "created_by" -> userName(row.createdBy)
                "last_edited_by" -> userName(row.updatedBy)
                "formula", "rollup", "unique_id" -> when (comp) {
                    is List<*> -> comp.joinToString(", ") { it.asStr() }
                    is Number -> formatNumber(comp, p.format)
                    is Boolean -> ""
                    else -> comp.asStr()
                }
                else -> raw.asStr()
            }
        }

        fun canonical(o: Any?) = Json.canonical(o)
    }
}
