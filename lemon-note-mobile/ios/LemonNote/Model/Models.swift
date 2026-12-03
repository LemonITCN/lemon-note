import Foundation
import LemonNoteShared

/// 页面树里的一项（spec 的 PageMeta，网页版 api/types.ts）。字段只取界面用到的，原样 JSON 另存。
struct PageMeta: Equatable {
    var id: String
    var spaceID: String
    var parentID: String?
    var databaseID: String?
    var kind: String
    var title: String
    var icon: String
    var position: String
    var inline: Bool
    var isTemplate: Bool
    var trashedAt: Double?
    var createdAt: Double
    var updatedAt: Double
    var raw: JSON

    init(_ j: JSON) {
        id = j["id"].str
        spaceID = j["space_id"].str
        parentID = j["parent_id"].string.flatMap { $0.isEmpty ? nil : $0 }
        databaseID = j["database_id"].string.flatMap { $0.isEmpty ? nil : $0 }
        kind = j["kind"].string ?? "page"
        title = j["title"].str
        icon = j["icon"].str
        position = j["position"].str
        inline = j["inline"].boolValue
        isTemplate = j["is_template"].boolValue
        trashedAt = j["trashed_at"].double.flatMap { $0 > 0 ? $0 : nil }
        createdAt = j["created_at"].double ?? 0
        updatedAt = j["updated_at"].double ?? 0
        raw = j
    }

    var displayTitle: String { title.isEmpty ? tr("common.untitled") : title }
    var isDatabase: Bool { kind == "database" }
    /// 散落文件（§13.7 页面树里显示的非笔记文件）
    var isFile: Bool { kind == "file" }
}

struct Space: Equatable {
    var id: String
    var kind: String
    var name: String
    var icon: String
    var ownerID: String
    var settings: JSON

    init(_ j: JSON) {
        id = j["id"].str
        kind = j["kind"].str
        name = j["name"].str
        icon = j["icon"].str
        ownerID = j["owner_id"].str
        settings = j["settings"]
    }
}

struct SpaceEntry: Equatable {
    var space: Space
    var role: String
    var settings: JSON

    init(_ j: JSON) {
        space = Space(j["space"])
        role = j["role"].str
        settings = j["settings"].isNull ? j["space"]["settings"] : j["settings"]
    }
}

struct UserInfo: Equatable {
    var id: String
    var username: String
    var displayName: String
    var email: String
    var avatar: String
    var role: String
    var status: String
    var locale: String
    var totpEnabled: Bool
    var prefs: JSON
    var raw: JSON

    init(_ j: JSON) {
        id = j["id"].str
        username = j["username"].str
        displayName = j["display_name"].string ?? j["username"].str
        email = j["email"].str
        avatar = j["avatar"].str
        role = j["role"].str
        status = j["status"].str
        locale = j["locale"].str
        totpEnabled = j["totp_enabled"].boolValue
        prefs = j["prefs"]
        raw = j
    }

    var isAdmin: Bool { role == "admin" }
}

/// 空间与页面角色（spec §7）。
enum Role {
    static let rank: [String: Int] = ["": 0, "viewer": 1, "commenter": 2, "editor": 3, "admin": 4, "owner": 5]
    static func atLeast(_ r: String, _ need: String) -> Bool { (rank[r] ?? 0) >= (rank[need] ?? 0) }
}

/// 工作区（ws.list 的一项，§5.1）。移动端只有服务器工作区（§19.1）。
struct Workspace: Equatable {
    var id: String
    var kind: String
    var name: String
    var url: String
    var cacheMode: String
    var cacheLimitMB: Int?
    var state: String
    var sync: JSON
    var userName: String
    var raw: JSON

    init(_ j: JSON) {
        id = j["id"].str
        kind = j["kind"].str
        name = j["name"].str
        url = j["url"].str
        cacheMode = j["cache_mode"].string ?? "ondemand"
        cacheLimitMB = j["cache_limit_mb"].int
        state = j["state"].str
        sync = j["sync"]
        userName = j["user"]["display_name"].string ?? j["username"].str
        raw = j
    }

    var displayName: String {
        if !name.isEmpty { return name }
        return URL(string: url)?.host ?? url
    }

    var needsLogin: Bool { raw["needs_login"].boolValue || state == "auth_required" || raw["auth_required"].boolValue }
}

/// 同步状态（§4.2 sync.status / sync.state）。
struct SyncStatus: Equatable {
    var state: String
    var pending: Int
    var lastSyncAt: Double?
    var error: String
    var conflicts: Int

    init(_ j: JSON) {
        state = j["state"].string ?? "online"
        pending = j["pending"].intValue
        lastSyncAt = j["last_sync_at"].double
        error = j["error"].string ?? j["error"]["message"].str
        conflicts = j["conflicts"].intValue
    }

    static let unknown = SyncStatus(.null)
}
