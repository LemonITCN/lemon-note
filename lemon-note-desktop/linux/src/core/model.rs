//! 数据结构：工作区（§5.1）、空间、页面元数据（同网页版 api/types.ts）。字段按核心与服务端的 JSON 原样反序列化，
//! 缺的字段用默认值，多出的字段忽略（核心新版本加字段不影响老界面）。

use serde::{Deserialize, Serialize};
use serde_json::Value;

/// 工作区：一个本地仓库，或一个服务器账号（`ws.list` 返回，带运行时字段）。
#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct Workspace {
    pub id: String,
    /// vault | server
    pub kind: String,
    pub name: String,
    pub path: String,
    pub url: String,
    pub icon: Option<String>,
    pub user_id: String,
    pub cache_mode: String,
    pub folder: String,
    pub cache_limit_mb: Option<i64>,
    pub hosted_from: Option<String>,
    pub opened_at: i64,
    /// closed | starting | ready | error
    pub state: String,
    /// `{code, message}`（核心的 RPC 错误）
    pub error: Value,
    pub mcp_enabled: bool,
    pub exists: Option<bool>,
    pub sync: Value,
    pub spaces: Value,
    pub user: Value,
    pub remote: Value,
    /// 服务器工作区的连接状态 `{seq, state: connected|connecting|offline|auth_required, stage, user, username, error}`（同 `server.state` 事件）
    pub server: Value,
}

impl Workspace {
    pub fn is_vault(&self) -> bool {
        self.kind == "vault"
    }

    pub fn display_name(&self) -> String {
        if !self.name.is_empty() {
            return self.name.clone();
        }
        if self.is_vault() {
            std::path::Path::new(&self.path).file_name().map(|s| s.to_string_lossy().to_string()).unwrap_or_else(|| self.path.clone())
        } else {
            self.url.trim_start_matches("https://").trim_start_matches("http://").to_string()
        }
    }

    /// 同步状态：online | offline | syncing | error（本地仓库没有托管时为空）。
    pub fn sync_state(&self) -> String {
        self.sync.get("state").and_then(Value::as_str).unwrap_or("").to_string()
    }

    /// 服务器连接状态词（本地仓库为空）。
    pub fn server_state(&self) -> String {
        self.server.get("state").and_then(Value::as_str).unwrap_or("").to_string()
    }

    pub fn pending(&self) -> i64 {
        self.sync.get("pending").and_then(Value::as_i64).unwrap_or(0)
    }

    pub fn error_text(&self) -> String {
        match &self.error {
            Value::String(s) => s.clone(),
            Value::Object(o) => o.get("message").and_then(Value::as_str).or_else(|| o.get("code").and_then(Value::as_str)).unwrap_or("").to_string(),
            _ => String::new(),
        }
    }

    /// 本地仓库托管到了服务器（vault.json.settings.remote）。
    pub fn hosted(&self) -> bool {
        !self.remote.is_null() || self.hosted_from.is_some()
    }
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct Space {
    pub id: String,
    pub kind: String,
    pub name: String,
    pub icon: String,
    pub owner_id: String,
    pub created_at: i64,
}

#[derive(Clone, Debug, Default, Deserialize, Serialize)]
#[serde(default)]
pub struct SpaceEntry {
    pub space: Space,
    pub role: String,
}

/// 页面树里的一项（同网页版 PageMeta）。
#[derive(Clone, Debug, Default, Deserialize, Serialize, PartialEq)]
#[serde(default)]
pub struct PageMeta {
    pub id: String,
    pub space_id: String,
    pub parent_id: Option<String>,
    pub database_id: Option<String>,
    pub kind: String,
    pub title: String,
    pub icon: Option<String>,
    pub position: String,
    pub inline: Option<bool>,
    pub is_template: Option<bool>,
    pub trashed_at: Option<i64>,
    pub trash_root: Option<String>,
    pub created_at: i64,
    pub created_by: String,
    pub updated_at: i64,
    pub updated_by: String,
    /// 散落文件（§6.6，`tree?files=1` 时返回）
    pub file: Option<Value>,
}

impl PageMeta {
    pub fn parent(&self) -> &str {
        self.parent_id.as_deref().unwrap_or("")
    }

    pub fn icon(&self) -> &str {
        self.icon.as_deref().unwrap_or("")
    }

    pub fn is_db(&self) -> bool {
        self.kind == "database"
    }

    pub fn is_file(&self) -> bool {
        self.kind == "file" || self.file.is_some()
    }

    pub fn trashed(&self) -> bool {
        self.trashed_at.map(|t| t > 0).unwrap_or(false)
    }
}

/// 值的展示文本（悬停提示里的数值等）。
pub fn value_text(v: &Value) -> String {
    match v {
        Value::Null => String::new(),
        Value::String(s) => s.clone(),
        Value::Number(n) => n.to_string(),
        Value::Bool(b) => b.to_string(),
        other => other.to_string(),
    }
}
