package cn.lemonit.note.data

import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.RpcException
import cn.lemonit.note.core.Strings
import cn.lemonit.note.core.asObj
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale

/**
 * 工作区的 REST 接口（§4.2 `api`）：与网页版用的是同一套接口，路由（副本引擎 / 直连服务器）由核心决定。
 * 返回响应体（JSON 已解析）；状态 ≥ 400 抛 [RpcException]（code 为服务端错误码）。
 */
class Api(val ws: String) {
    suspend fun request(method: String, path: String, body: Any? = null, query: Map<String, Any?>? = null, via: String? = null, timeoutMs: Long = 0): Any? {
        val p = HashMap<String, Any?>()
        p["ws"] = ws
        p["method"] = method
        p["path"] = path
        if (body != null) p["body"] = body
        if (!query.isNullOrEmpty()) p["query"] = query.filterValues { it != null }
        if (via != null) p["via"] = via
        if (timeoutMs > 0) p["timeout_ms"] = timeoutMs
        val r = LemonCore.call("api", p).asObj()
        return r["body"]
    }

    suspend fun get(path: String, query: Map<String, Any?>? = null): JObj = request("GET", path, query = query).asObj()
    suspend fun post(path: String, body: Any? = emptyMap<String, Any?>(), query: Map<String, Any?>? = null): JObj = request("POST", path, body, query).asObj()
    suspend fun put(path: String, body: Any? = emptyMap<String, Any?>()): JObj = request("PUT", path, body).asObj()
    suspend fun patch(path: String, body: Any? = emptyMap<String, Any?>()): JObj = request("PATCH", path, body).asObj()
    suspend fun del(path: String): JObj = request("DELETE", path).asObj()

    /** 上传本机文件为附件（§4.2 api.upload），返回 {file: {id, name, size, mime, width?, height?}} 的 file。 */
    suspend fun upload(localPath: String, pageId: String?, name: String?): JObj {
        val r = LemonCore.obj("api.upload", mapOf("ws" to ws, "local_path" to localPath, "page_id" to pageId, "name" to name))
        return (r["file"] ?: r).asObj()
    }

    /** 把附件取到本机，返回本机路径（副本里有就直接给）。 */
    suspend fun download(fileId: String): String =
        LemonCore.obj("api.download", mapOf("ws" to ws, "file_id" to fileId)).let { it["path"] as? String ?: "" }
}

/** 错误的显示文字：优先 errors.<code> 文案，其次服务端 message。 */
fun errorText(e: Throwable, s: Strings): String {
    if (e is RpcException) {
        val k = "errors.${e.code}"
        if (s.has(k)) return s[k]
        if (e.message.isNotEmpty()) return e.message
        return e.code
    }
    return e.message ?: e.javaClass.simpleName
}

object Time {
    /** 相对时间（与网页版 formatRelative 一致）。 */
    fun relative(ms: Long, zh: Boolean, now: Long = System.currentTimeMillis()): String {
        if (ms <= 0) return ""
        val m = (now - ms) / 60000
        if (m < 1) return if (zh) "刚刚" else "just now"
        if (m < 60) return if (zh) "$m 分钟前" else "${m}m ago"
        val h = m / 60
        if (h < 24) return if (zh) "$h 小时前" else "${h}h ago"
        val d = h / 24
        if (d < 7) return if (zh) "$d 天前" else "${d}d ago"
        return date(ms)
    }

    fun date(ms: Long, withTime: Boolean = false): String =
        SimpleDateFormat(if (withTime) "yyyy-MM-dd HH:mm" else "yyyy-MM-dd", Locale.ROOT).format(Date(ms))

    fun today(): String = SimpleDateFormat("yyyy-MM-dd", Locale.ROOT).format(Date())

    fun parseDate(s: String): Calendar? = try {
        val d = SimpleDateFormat("yyyy-MM-dd", Locale.ROOT).parse(s.take(10)) ?: return null
        Calendar.getInstance().apply { time = d }
    } catch (_: Exception) {
        null
    }

    fun ymd(c: Calendar) = String.format(Locale.ROOT, "%04d-%02d-%02d", c.get(Calendar.YEAR), c.get(Calendar.MONTH) + 1, c.get(Calendar.DAY_OF_MONTH))
}
