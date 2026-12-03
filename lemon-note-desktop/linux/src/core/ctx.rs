//! 客户端的全局状态：握手结果、客户端设置、工作区列表与当前工作区，以及当前工作区的空间、页面树、书签、
//! 同步状态。各界面按主题订阅变化；核心事件 `ws.event` 按消息类型分发给订阅者。只在 GTK 主线程上用。
//!
//! 内存：只保留当前工作区的页面树与书签；切换工作区时整份丢掉（§14.8），切回来重新加载。

use std::cell::{Cell, RefCell};
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

use serde_json::{json, Value};

use super::api;
use super::model::{PageMeta, SpaceEntry, Workspace};
use super::rpc::{call, RpcError};

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Topic {
    /// 工作区列表或某个工作区的状态变了
    Workspaces,
    /// 当前工作区换了
    Active,
    Settings,
    /// 空间列表 / 当前空间
    Spaces,
    /// 页面树（任一页面元数据变化）
    Tree,
    /// 书签、与我共享
    Side,
    /// 同步状态
    Sync,
    /// 收件箱未读数
    Inbox,
}

type MsgFn = Rc<dyn Fn(&str, &Value)>;

/// 当前工作区的数据。
#[derive(Default)]
pub struct WsData {
    pub ws: String,
    pub spaces: Vec<SpaceEntry>,
    pub current_space: String,
    pub pages: HashMap<String, PageMeta>,
    pub loaded_spaces: HashSet<String>,
    pub bookmarks: Value,
    pub shared: Vec<PageMeta>,
    pub me: Value,
    pub unread: i64,
}

pub struct Ctx {
    pub hello: RefCell<Value>,
    settings: RefCell<Value>,
    workspaces: RefCell<Vec<Workspace>>,
    active: RefCell<String>,
    pub data: RefCell<WsData>,
    expanded: RefCell<HashSet<String>>,
    observers: RefCell<Vec<(u64, Topic, Rc<dyn Fn()>)>>,
    msg_subs: RefCell<Vec<(u64, String, MsgFn)>>,
    next: Cell<u64>,
    /// 最近打开的页面（快速切换排序用，最多 50 个）
    recent: RefCell<Vec<String>>,
}

thread_local! {
    static CTX: Rc<Ctx> = Rc::new(Ctx {
        hello: RefCell::new(Value::Null),
        settings: RefCell::new(json!({})),
        workspaces: RefCell::new(Vec::new()),
        active: RefCell::new(String::new()),
        data: RefCell::new(WsData::default()),
        expanded: RefCell::new(HashSet::new()),
        observers: RefCell::new(Vec::new()),
        msg_subs: RefCell::new(Vec::new()),
        next: Cell::new(0),
        recent: RefCell::new(Vec::new()),
    });
}

pub fn ctx() -> Rc<Ctx> {
    CTX.with(|c| c.clone())
}

impl Ctx {
    // ---------- 订阅 ----------
    pub fn on(&self, topic: Topic, f: impl Fn() + 'static) -> u64 {
        let id = self.next.get() + 1;
        self.next.set(id);
        self.observers.borrow_mut().push((id, topic, Rc::new(f)));
        crate::core::rescount::inc("subscription");
        id
    }

    pub fn off(&self, id: u64) {
        let before = self.observers.borrow().len() + self.msg_subs.borrow().len();
        self.observers.borrow_mut().retain(|(i, _, _)| *i != id);
        self.msg_subs.borrow_mut().retain(|(i, _, _)| *i != id);
        let after = self.observers.borrow().len() + self.msg_subs.borrow().len();
        if after < before {
            crate::core::rescount::dec("subscription");
        }
    }

    pub fn notify(&self, topic: Topic) {
        let list: Vec<Rc<dyn Fn()>> = self.observers.borrow().iter().filter(|(_, t, _)| *t == topic).map(|(_, _, f)| f.clone()).collect();
        for f in list {
            f();
        }
    }

    /// 订阅当前工作区的实时消息（`ws.event` 的 msg.type，`*` 为全部）。回调参数：(类型, data)。
    pub fn on_msg(&self, kind: &str, f: impl Fn(&str, &Value) + 'static) -> u64 {
        let id = self.next.get() + 1;
        self.next.set(id);
        self.msg_subs.borrow_mut().push((id, kind.to_string(), Rc::new(f)));
        crate::core::rescount::inc("subscription");
        id
    }

    pub fn dispatch_msg(&self, ws: &str, msg: &Value) {
        if ws != self.active() {
            return;
        }
        let kind = msg.get("type").and_then(Value::as_str).unwrap_or("").to_string();
        let data = msg.get("data").cloned().unwrap_or_else(|| msg.clone());
        self.apply_builtin_msg(&kind, &data);
        let list: Vec<MsgFn> = self.msg_subs.borrow().iter().filter(|(_, k, _)| *k == kind || k == "*").map(|(_, _, f)| f.clone()).collect();
        for f in list {
            f(&kind, &data);
        }
    }

    /// 页面树相关的消息由这里统一维护（同网页版 workspace store）。
    fn apply_builtin_msg(&self, kind: &str, data: &Value) {
        match kind {
            "page" => {
                if let Some(meta) = data.get("meta") {
                    if let Ok(m) = serde_json::from_value::<PageMeta>(meta.clone()) {
                        self.upsert(m);
                    }
                }
            }
            "page_removed" => {
                if let Some(id) = data.get("id").and_then(Value::as_str) {
                    self.data.borrow_mut().pages.remove(id);
                    self.notify(Topic::Tree);
                }
            }
            "tree" => {
                let me = ctx();
                gtk::glib::spawn_future_local(async move {
                    let spaces: Vec<String> = me.data.borrow().loaded_spaces.iter().cloned().collect();
                    for s in spaces {
                        let _ = me.load_tree(&s, true).await;
                    }
                });
            }
            "favorites" | "bookmarks" => {
                let me = ctx();
                gtk::glib::spawn_future_local(async move {
                    let _ = me.load_side().await;
                });
            }
            "shares" => {
                let me = ctx();
                gtk::glib::spawn_future_local(async move {
                    let _ = me.load_side().await;
                    let _ = me.load_spaces().await;
                });
            }
            "notifications" | "notification" => {
                let me = ctx();
                me.load_unread();
            }
            _ => {}
        }
    }

    // ---------- 客户端设置（§14.7） ----------
    pub fn settings(&self) -> Value {
        self.settings.borrow().clone()
    }

    pub fn set_settings_local(&self, v: Value) {
        *self.settings.borrow_mut() = v;
        self.notify(Topic::Settings);
    }

    pub fn setting(&self, path: &str) -> Value {
        let s = self.settings.borrow();
        let mut cur: &Value = &s;
        for k in path.split('.') {
            match cur.get(k) {
                Some(x) => cur = x,
                None => return Value::Null,
            }
        }
        cur.clone()
    }

    pub fn setting_str(&self, path: &str, def: &str) -> String {
        match self.setting(path) {
            Value::String(s) if !s.is_empty() => s,
            _ => def.to_string(),
        }
    }

    pub fn setting_f64(&self, path: &str, def: f64) -> f64 {
        self.setting(path).as_f64().unwrap_or(def)
    }

    pub fn setting_bool(&self, path: &str, def: bool) -> bool {
        self.setting(path).as_bool().unwrap_or(def)
    }

    /// 改设置：先改本地副本（界面立即生效），再交给核心持久化。
    pub fn update_settings(self: &Rc<Self>, patch: Value) {
        {
            let mut s = self.settings.borrow_mut();
            merge(&mut s, &patch);
        }
        self.notify(Topic::Settings);
        let me = self.clone();
        gtk::glib::spawn_future_local(async move {
            match call("core.settings.set", patch).await {
                Ok(v) if v.is_object() && !v.as_object().map(|o| o.is_empty()).unwrap_or(true) => {
                    *me.settings.borrow_mut() = v;
                }
                Ok(_) => {}
                Err(e) => eprintln!("lemon-note: 保存客户端设置失败：{}", e.text()),
            }
        });
    }

    // ---------- 工作区 ----------
    pub fn workspaces(&self) -> Vec<Workspace> {
        self.workspaces.borrow().clone()
    }

    pub fn workspace(&self, id: &str) -> Option<Workspace> {
        self.workspaces.borrow().iter().find(|w| w.id == id).cloned()
    }

    pub fn set_workspaces(&self, v: &Value) {
        let list: Vec<Workspace> = serde_json::from_value(v.clone()).unwrap_or_default();
        *self.workspaces.borrow_mut() = list;
        self.notify(Topic::Workspaces);
    }

    pub async fn reload_workspaces(&self) -> Result<(), RpcError> {
        let r = call("ws.list", json!({})).await?;
        self.set_workspaces(r.get("workspaces").unwrap_or(&Value::Null));
        Ok(())
    }

    /// `ws.state` 事件。
    pub fn apply_ws_state(&self, p: &Value) {
        let id = api::s(p, "ws").to_string();
        {
            let mut l = self.workspaces.borrow_mut();
            if let Some(w) = l.iter_mut().find(|w| w.id == id) {
                w.state = api::s(p, "state").to_string();
                w.error = p.get("error").cloned().unwrap_or(Value::Null);
            }
        }
        self.notify(Topic::Workspaces);
    }

    /// `server.state` 事件：`seq` 比已知的小时丢弃（§4.3）。返回状态是否变了。
    pub fn apply_server_state(&self, p: &Value) -> bool {
        let id = api::s(p, "ws").to_string();
        let changed = {
            let mut l = self.workspaces.borrow_mut();
            let Some(w) = l.iter_mut().find(|w| w.id == id) else { return false };
            let seq = api::i(p, "seq");
            let known = api::i(&w.server, "seq");
            if seq > 0 && seq < known {
                return false;
            }
            let changed = w.server_state() != api::s(p, "state");
            w.server = p.clone();
            if let Some(u) = p.get("user").filter(|u| u.is_object()) {
                w.user = u.clone();
            }
            changed
        };
        self.notify(Topic::Workspaces);
        changed
    }

    /// `sync.state` 事件。
    pub fn apply_sync_state(&self, p: &Value) {
        let id = api::s(p, "ws").to_string();
        {
            let mut l = self.workspaces.borrow_mut();
            if let Some(w) = l.iter_mut().find(|w| w.id == id) {
                w.sync = p.clone();
            }
        }
        self.notify(Topic::Sync);
        self.notify(Topic::Workspaces);
    }

    pub fn active(&self) -> String {
        self.active.borrow().clone()
    }

    pub fn active_ws(&self) -> Option<Workspace> {
        let a = self.active();
        self.workspace(&a)
    }

    /// 切到另一个工作区：`ws.activate` 后丢掉旧工作区的全部数据，加载新工作区的空间与页面树。
    pub async fn activate(self: &Rc<Self>, id: &str) -> Result<(), RpcError> {
        call("ws.activate", json!({"ws": id})).await?;
        *self.active.borrow_mut() = id.to_string();
        *self.data.borrow_mut() = WsData { ws: id.to_string(), ..Default::default() };
        self.expanded.replace(self.load_expanded(id));
        self.recent.replace(Vec::new());
        self.notify(Topic::Active);
        self.load_all().await
    }

    /// 只设置当前工作区（启动时 hello 已经给了 active_ws）。
    pub fn set_active_local(&self, id: &str) {
        *self.active.borrow_mut() = id.to_string();
        *self.data.borrow_mut() = WsData { ws: id.to_string(), ..Default::default() };
        self.expanded.replace(self.load_expanded(id));
    }

    pub async fn load_all(self: &Rc<Self>) -> Result<(), RpcError> {
        self.load_spaces().await?;
        let sid = self.data.borrow().current_space.clone();
        let (a, b, c) = (self.load_tree(&sid, false), self.load_side(), self.load_me());
        let r = a.await;
        let _ = b.await;
        let _ = c.await;
        self.load_unread();
        r
    }

    // ---------- 空间与页面树（同网页版 workspace store） ----------
    pub fn spaces(&self) -> Vec<SpaceEntry> {
        self.data.borrow().spaces.clone()
    }

    pub fn current_space(&self) -> Option<SpaceEntry> {
        let d = self.data.borrow();
        d.spaces.iter().find(|s| s.space.id == d.current_space).or(d.spaces.first()).cloned()
    }

    pub fn space_role(&self, space: &str) -> String {
        self.data.borrow().spaces.iter().find(|s| s.space.id == space).map(|s| s.role.clone()).unwrap_or_default()
    }

    pub async fn load_spaces(&self) -> Result<(), RpcError> {
        let ws = self.active();
        let r = api::get(&ws, "/api/spaces").await?;
        let list: Vec<SpaceEntry> = serde_json::from_value(r.get("spaces").cloned().unwrap_or(Value::Null)).unwrap_or_default();
        {
            let mut d = self.data.borrow_mut();
            if d.ws != ws {
                return Ok(());
            }
            let saved = self.setting_str(&format!("ui.linux_space_{ws}"), "");
            if d.current_space.is_empty() || !list.iter().any(|s| s.space.id == d.current_space) {
                d.current_space = list.iter().find(|s| s.space.id == saved).or(list.first()).map(|s| s.space.id.clone()).unwrap_or_default();
            }
            d.spaces = list;
        }
        self.notify(Topic::Spaces);
        Ok(())
    }

    pub fn set_space(self: &Rc<Self>, id: &str) {
        self.data.borrow_mut().current_space = id.to_string();
        let ws = self.active();
        self.update_settings(json!({"ui": {format!("linux_space_{ws}"): id}}));
        self.notify(Topic::Spaces);
        let me = self.clone();
        let id = id.to_string();
        gtk::glib::spawn_future_local(async move {
            let _ = me.load_tree(&id, false).await;
        });
    }

    pub async fn load_tree(&self, space: &str, force: bool) -> Result<(), RpcError> {
        if space.is_empty() {
            return Ok(());
        }
        let ws = self.active();
        if self.data.borrow().loaded_spaces.contains(space) && !force {
            return Ok(());
        }
        let files = if self.setting_bool("show_all_files", true) { "1" } else { "0" };
        let r = api::get_q(&ws, &format!("/api/spaces/{}/tree", api::enc(space)), json!({"files": files})).await?;
        {
            let mut d = self.data.borrow_mut();
            if d.ws != ws {
                return Ok(());
            }
            d.pages.retain(|_, p| !(p.space_id == space && p.database_id.is_none()));
            for p in api::arr(&r, "pages") {
                if let Ok(m) = serde_json::from_value::<PageMeta>(p.clone()) {
                    d.pages.insert(m.id.clone(), m);
                }
            }
            // 散落文件（§6.6）：有的实现单独放在 files 里
            for f in api::arr(&r, "files") {
                let mut m: PageMeta = serde_json::from_value(f.clone()).unwrap_or_default();
                if m.id.is_empty() {
                    continue;
                }
                m.kind = "file".into();
                if m.space_id.is_empty() {
                    m.space_id = space.to_string();
                }
                if m.title.is_empty() {
                    m.title = api::s(f, "name").to_string();
                }
                if m.parent_id.is_none() {
                    m.parent_id = f.get("page_id").and_then(Value::as_str).map(String::from);
                }
                m.file = Some(f.clone());
                d.pages.insert(m.id.clone(), m);
            }
            d.loaded_spaces.insert(space.to_string());
        }
        self.notify(Topic::Tree);
        Ok(())
    }

    /// 书签（§13.4，原收藏）与「与我共享」。
    pub async fn load_side(&self) -> Result<(), RpcError> {
        let ws = self.active();
        // 书签（§13.7.1）：新接口 /api/bookmarks，老服务器退回 /api/favorites
        let f = match api::get(&ws, "/api/bookmarks").await {
            Ok(v) => Ok(v),
            Err(_) => api::get(&ws, "/api/favorites").await,
        };
        let s = api::get(&ws, "/api/shared-with-me").await;
        {
            let mut d = self.data.borrow_mut();
            if d.ws != ws {
                return Ok(());
            }
            if let Ok(f) = f {
                d.bookmarks = f;
            }
            if let Ok(s) = s {
                d.shared = serde_json::from_value(s.get("pages").cloned().unwrap_or(Value::Null)).unwrap_or_default();
            }
        }
        self.notify(Topic::Side);
        Ok(())
    }

    pub async fn load_me(&self) -> Result<(), RpcError> {
        let ws = self.active();
        let r = api::get(&ws, "/api/auth/me").await?;
        let mut d = self.data.borrow_mut();
        if d.ws == ws {
            d.me = r.get("user").cloned().unwrap_or(r);
        }
        Ok(())
    }

    pub fn me(&self) -> Value {
        self.data.borrow().me.clone()
    }

    pub fn is_admin(&self) -> bool {
        self.data.borrow().me.get("role").and_then(Value::as_str) == Some("admin")
    }

    pub fn load_unread(self: &Rc<Self>) {
        let me = self.clone();
        let ws = self.active();
        gtk::glib::spawn_future_local(async move {
            if let Ok(r) = api::get_q(&ws, "/api/notifications", json!({"limit": 50})).await {
                let n = r.get("unread").and_then(Value::as_i64).unwrap_or(0);
                me.data.borrow_mut().unread = n;
                me.notify(Topic::Inbox);
            }
        });
    }

    pub fn unread(&self) -> i64 {
        self.data.borrow().unread
    }

    pub fn set_unread(&self, n: i64) {
        self.data.borrow_mut().unread = n;
        self.notify(Topic::Inbox);
    }

    pub fn page(&self, id: &str) -> Option<PageMeta> {
        self.data.borrow().pages.get(id).cloned()
    }

    pub fn upsert(&self, m: PageMeta) {
        {
            let mut d = self.data.borrow_mut();
            // 散落文件的元数据只在树接口里有，别被页面消息盖掉
            if let Some(old) = d.pages.get(&m.id) {
                if old == &m {
                    return;
                }
            }
            d.pages.insert(m.id.clone(), m);
        }
        self.notify(Topic::Tree);
    }

    /// 某个上级下的子页面（不含回收站、数据库行），按位置排序；散落文件排在页面后面。
    pub fn children(&self, space: &str, parent: &str) -> Vec<PageMeta> {
        let d = self.data.borrow();
        let mut out: Vec<PageMeta> = d.pages.values().filter(|p| p.space_id == space && p.parent() == parent && !p.trashed() && p.database_id.is_none()).cloned().collect();
        out.sort_by(|a, b| a.is_file().cmp(&b.is_file()).then(a.position.cmp(&b.position)).then(a.id.cmp(&b.id)));
        out
    }

    pub fn has_children(&self, id: &str) -> bool {
        self.data.borrow().pages.values().any(|p| p.parent() == id && !p.trashed() && p.database_id.is_none())
    }

    /// 全部已加载的页面（快速切换的本地兜底、链接选择器）。
    pub fn all_pages(&self) -> Vec<PageMeta> {
        self.data.borrow().pages.values().filter(|p| !p.trashed() && !p.is_file()).cloned().collect()
    }

    // ---------- 页面树展开状态（按工作区记在客户端设置里） ----------
    fn load_expanded(&self, ws: &str) -> HashSet<String> {
        self.setting(&format!("ui.linux_expanded_{ws}")).as_array().map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect()).unwrap_or_default()
    }

    pub fn is_expanded(&self, id: &str) -> bool {
        self.expanded.borrow().contains(id)
    }

    pub fn set_expanded(self: &Rc<Self>, id: &str, open: bool) {
        let changed = {
            let mut e = self.expanded.borrow_mut();
            if open {
                e.insert(id.to_string())
            } else {
                e.remove(id)
            }
        };
        if changed {
            self.persist_expanded();
            self.notify(Topic::Tree);
        }
    }

    fn persist_expanded(self: &Rc<Self>) {
        let ws = self.active();
        let list: Vec<String> = self.expanded.borrow().iter().take(500).cloned().collect();
        self.update_settings(json!({"ui": {format!("linux_expanded_{ws}"): list}}));
    }

    /// 展开到某个页面（打开页面时）。
    pub fn reveal_path(self: &Rc<Self>, id: &str) {
        let mut changed = false;
        {
            let d = self.data.borrow();
            let mut cur = d.pages.get(id).and_then(|p| p.parent_id.clone());
            let mut seen = HashSet::new();
            let mut e = self.expanded.borrow_mut();
            while let Some(pid) = cur {
                if !seen.insert(pid.clone()) {
                    break;
                }
                if e.insert(pid.clone()) {
                    changed = true;
                }
                cur = d.pages.get(&pid).and_then(|p| p.parent_id.clone());
            }
        }
        if changed {
            self.persist_expanded();
            self.notify(Topic::Tree);
        }
    }

    // ---------- 页面操作（同网页版 store 里的 createPage / movePage …） ----------
    pub async fn create_page(self: &Rc<Self>, space: &str, parent: &str, title: &str, after: &str, template: &str) -> Result<PageMeta, RpcError> {
        let ws = self.active();
        let space = if space.is_empty() { self.current_space().map(|s| s.space.id).unwrap_or_default() } else { space.to_string() };
        let r = api::post(&ws, "/api/pages", json!({"space_id": space, "parent_id": parent, "title": title, "after_id": after, "first": false, "template_id": template})).await?;
        let m: PageMeta = serde_json::from_value(r.get("meta").cloned().unwrap_or(Value::Null)).map_err(|e| RpcError::new("bad_request", &e.to_string()))?;
        self.upsert(m.clone());
        if !parent.is_empty() {
            self.set_expanded(parent, true);
        }
        Ok(m)
    }

    pub async fn move_page(self: &Rc<Self>, id: &str, space: &str, parent: &str, after: &str, first: bool) -> Result<PageMeta, RpcError> {
        let ws = self.active();
        let r = api::post(&ws, &format!("/api/pages/{}/move", api::enc(id)), json!({"space_id": space, "parent_id": parent, "after_id": after, "first": first})).await?;
        let m: PageMeta = serde_json::from_value(r.get("meta").cloned().unwrap_or(Value::Null)).map_err(|e| RpcError::new("bad_request", &e.to_string()))?;
        self.upsert(m.clone());
        Ok(m)
    }

    pub async fn trash_page(self: &Rc<Self>, id: &str) -> Result<(), RpcError> {
        let ws = self.active();
        api::del(&ws, &format!("/api/pages/{}", api::enc(id))).await?;
        let p = self.page(id);
        if let Some(mut p) = p {
            p.trashed_at = Some(now_ms());
            p.trash_root = Some(id.to_string());
            self.upsert(p);
        }
        Ok(())
    }

    pub async fn duplicate_page(self: &Rc<Self>, id: &str) -> Result<PageMeta, RpcError> {
        let ws = self.active();
        let r = api::post(&ws, &format!("/api/pages/{}/duplicate", api::enc(id)), json!({"with_children": true, "suffix": ""})).await?;
        let m: PageMeta = serde_json::from_value(r.get("meta").cloned().unwrap_or(Value::Null)).map_err(|e| RpcError::new("bad_request", &e.to_string()))?;
        self.upsert(m.clone());
        Ok(m)
    }

    // ---------- 书签 ----------
    /// 书签列表：兼容老的 `{pages}` 与新的 `{items, groups}`（§13.4）。返回 (分组, 条目)。
    pub fn bookmarks(&self) -> (Vec<Value>, Vec<Value>) {
        let d = self.data.borrow();
        let b = &d.bookmarks;
        let groups = api::arr(b, "groups").to_vec();
        let mut items: Vec<Value> = api::arr(b, "items").to_vec();
        if items.is_empty() {
            items = api::arr(b, "pages").iter().map(|p| json!({"kind": "page", "target": {"page_id": p.get("id")}, "page": p, "id": p.get("id")})).collect();
        }
        (groups, items)
    }

    pub fn is_bookmarked(&self, page: &str) -> bool {
        let (_, items) = self.bookmarks();
        items.iter().any(|i| bookmark_page_id(i) == page && matches!(api::s(i, "kind"), "" | "page"))
    }

    pub async fn set_bookmark(&self, page: &str, on: bool) -> Result<(), RpcError> {
        let ws = self.active();
        if on {
            api::put(&ws, &format!("/api/favorites/{}", api::enc(page)), json!({})).await?;
        } else {
            api::del(&ws, &format!("/api/favorites/{}", api::enc(page))).await?;
        }
        self.load_side().await
    }

    pub fn shared(&self) -> Vec<PageMeta> {
        self.data.borrow().shared.clone()
    }

    // ---------- 最近打开 ----------
    pub fn touch_recent(&self, page: &str) {
        let mut r = self.recent.borrow_mut();
        r.retain(|x| x != page);
        r.insert(0, page.to_string());
        r.truncate(50);
    }

    pub fn recent(&self) -> Vec<String> {
        self.recent.borrow().clone()
    }
}

/// 书签条目指向的页面 id。
pub fn bookmark_page_id(item: &Value) -> String {
    item.get("target")
        .and_then(|t| t.get("page_id").or_else(|| t.get("page")))
        .and_then(Value::as_str)
        .or_else(|| item.get("meta").and_then(|p| p.get("id")).and_then(Value::as_str))
        .or_else(|| item.get("page").and_then(|p| p.get("id")).and_then(Value::as_str))
        .or_else(|| item.get("page_id").and_then(Value::as_str))
        .unwrap_or("")
        .to_string()
}

pub fn now_ms() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map(|d| d.as_millis() as i64).unwrap_or(0)
}

/// 把 patch 合并进 base：对象按键递归，其余整体替换。
pub fn merge(base: &mut Value, patch: &Value) {
    match (base, patch) {
        (Value::Object(b), Value::Object(p)) => {
            for (k, v) in p {
                match b.get_mut(k) {
                    Some(bv) if bv.is_object() && v.is_object() => merge(bv, v),
                    _ => {
                        b.insert(k.clone(), v.clone());
                    }
                }
            }
        }
        (b, p) => *b = p.clone(),
    }
}
