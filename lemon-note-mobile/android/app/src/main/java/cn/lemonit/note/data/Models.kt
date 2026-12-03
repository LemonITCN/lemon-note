package cn.lemonit.note.data

import androidx.compose.runtime.Immutable
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.asObj
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.long
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.core.strOrNull

/** 工作区（§5.1，ws.list 的一项，含运行时字段）。移动端只有 kind = server。 */
@Immutable
data class Workspace(
    val id: String,
    val kind: String,
    val name: String,
    val url: String,
    val cacheMode: String,
    val cacheLimitMb: Long,
    /** 引擎状态：closed / starting / ready / error（ws.state）。 */
    val state: String,
    val error: String,
    /** 服务器连接：connected / connecting / offline / auth_required / error（server.state）。 */
    val auth: String,
    val stage: String,
    val user: UserLite?,
    val username: String,
    val raw: JObj,
) {
    val needsLogin get() = auth == "auth_required" || (user == null && auth == "" && raw.bool("needs_login"))

    companion object {
        fun from(o: JObj): Workspace {
            val server = o.obj("server")
            val auth = server.str("state", o.str("server_state", o.str("auth")))
            val userObj = (server["user"] ?: o["user"]).asObj()
            return Workspace(
                id = o.str("id"), kind = o.str("kind", "server"), name = o.str("name"), url = o.str("url"),
                cacheMode = o.str("cache_mode", "ondemand"), cacheLimitMb = o.long("cache_limit_mb"),
                state = o.str("state"), error = server.str("error", o.str("error")),
                auth = auth, stage = server.str("stage", o.str("stage")),
                user = if (userObj.isNotEmpty()) UserLite.from(userObj) else null,
                username = server.str("username", o.str("username", userObj.str("username"))),
                raw = o,
            )
        }
    }
}

@Immutable
data class UserLite(val id: String, val username: String, val displayName: String, val avatar: String = "", val role: String = "", val color: String = "") {
    val name get() = displayName.ifEmpty { username }

    companion object {
        fun from(o: JObj) = UserLite(
            o.str("id"), o.str("username"), o.str("display_name", o.str("name")), o.str("avatar"),
            o.str("role", if (o.bool("is_admin")) "admin" else ""), o.str("color"),
        )
    }
}

@Immutable
data class Space(val id: String, val kind: String, val name: String, val icon: String, val ownerId: String) {
    companion object {
        fun from(o: JObj) = Space(o.str("id"), o.str("kind"), o.str("name"), o.str("icon"), o.str("owner_id"))
    }
}

@Immutable
data class SpaceEntry(val space: Space, val role: String)

/** 页面树里的一项（spec PageMeta）。 */
@Immutable
data class PageMeta(
    val id: String,
    val spaceId: String,
    val parentId: String?,
    val databaseId: String?,
    val kind: String,
    val title: String,
    val icon: String,
    val position: String,
    val inline: Boolean,
    val isTemplate: Boolean,
    val trashedAt: Long,
    val trashRoot: String?,
    val createdAt: Long,
    val createdBy: String,
    val updatedAt: Long,
    val updatedBy: String,
    /** 散落文件（§6.6、§13.7）：kind = file 时的附件 id 与类型。 */
    val fileId: String? = null,
    val mime: String? = null,
) {
    val isDatabase get() = kind == "database"
    val isFile get() = kind == "file"

    companion object {
        fun from(o: JObj) = PageMeta(
            id = o.str("id"), spaceId = o.str("space_id"), parentId = o.strOrNull("parent_id"), databaseId = o.strOrNull("database_id"),
            kind = o.str("kind", "page"), title = o.str("title"), icon = o.str("icon"), position = o.str("position"),
            inline = o.bool("inline"), isTemplate = o.bool("is_template"), trashedAt = o.long("trashed_at"), trashRoot = o.strOrNull("trash_root"),
            createdAt = o.long("created_at"), createdBy = o.str("created_by"), updatedAt = o.long("updated_at"), updatedBy = o.str("updated_by"),
            fileId = o.strOrNull("file_id"), mime = o.strOrNull("mime"),
        )
    }
}

/** 页面顶层块（spec §5.1，seq 为 §9.7 的块序号）。 */
data class BlockDoc(val id: String, val type: String, val position: String, val data: JObj, val version: Long, val seq: Long) {
    companion object {
        fun from(o: JObj) = BlockDoc(
            o.str("id"), o.str("type"), o.str("position"), o.obj("data"), o.long("version"), o.long("seq", o.long("version")),
        )
    }
}

/** 同步状态（§4.2 sync.status）。 */
@Immutable
data class SyncState(val state: String = "", val pending: Long = 0, val lastSyncAt: Long = 0, val error: String = "", val conflicts: Long = 0, val issues: Long = 0) {
    companion object {
        fun from(o: JObj) = SyncState(
            o.str("state"), o.long("pending"), o.long("last_sync_at"), o.str("error"), o.long("conflicts"), o.long("issues", o.long("conflicts")),
        )
    }
}

fun roleRank(r: String) = when (r) {
    "viewer" -> 1
    "commenter" -> 2
    "editor" -> 3
    "admin" -> 4
    "owner" -> 5
    else -> 0
}

fun roleAtLeast(r: String, need: String) = roleRank(r) >= roleRank(need)

/** 页面图标的写法（与网页版 pageIcon.ts 一致）。 */
sealed class PageIconSpec {
    data object None : PageIconSpec()
    data class Svg(val name: String, val color: String?) : PageIconSpec()
    data class Text(val text: String) : PageIconSpec()
    data class Image(val src: String) : PageIconSpec()

    companion object {
        fun parse(icon: String?): PageIconSpec {
            if (icon.isNullOrEmpty()) return None
            if (icon.startsWith("icon:")) {
                val parts = icon.removePrefix("icon:").split('/')
                return Svg(parts[0], parts.getOrNull(1))
            }
            // 仓库写法（§6.2）：lucide:<名>
            if (icon.startsWith("lucide:")) return Svg(icon.removePrefix("lucide:"), null)
            if (icon.startsWith("file:") || icon.startsWith("http")) return Image(icon)
            return Text(icon)
        }
    }
}

/** lemon://file/<id> 或 file:<id> → 附件 id；其他返回 null。 */
fun fileIdOf(src: String?): String? = when {
    src == null -> null
    src.startsWith("lemon://file/") -> src.removePrefix("lemon://file/").substringBefore('?').substringBefore('#')
    src.startsWith("file:") -> src.removePrefix("file:")
    src.startsWith("/api/files/") -> src.removePrefix("/api/files/").substringBefore('?')
    else -> null
}

fun formatSize(n: Long): String = when {
    n <= 0 -> ""
    n < 1024 -> "$n B"
    n < 1024 * 1024 -> String.format("%.1f KB", n / 1024.0)
    n < 1024L * 1024 * 1024 -> String.format("%.1f MB", n / 1024.0 / 1024)
    else -> String.format("%.2f GB", n / 1024.0 / 1024 / 1024)
}

fun Any?.metaList(key: String = "pages"): List<PageMeta> = this.asObj()[key].let { v ->
    // 有的接口每项是 {meta, visited_at} / {meta, snippet}，有的直接是 PageMeta
    (v as? List<*>)?.map { x -> val o = x.asObj(); PageMeta.from((o["meta"] ?: o).asObj()) } ?: emptyList()
}
