//! 数据库（docs/desktop.md §14.4 数据库一行，同网页版 components/database/* 与 lib/db.ts）：
//!
//! - `Db`：一个数据库的数据与操作（结构、视图、查询结果、改单元格、移动行、改结构、改视图），对应网页版 useDatabase；
//!   收到实时消息 `db`（结构或视图变了）重新加载，`page`（行变了）稍后重新查询。
//! - `DbView`：整页或内嵌的数据库视图（视图栏 + 七种视图之一 + 计数），对应 DatabaseView.vue。
//! - `RowProps`：数据库行页面顶部的属性面板，对应 RowProps.vue。
//!
//! 资源（§14.8）：界面结构挂在根控件的对象数据上，根控件释放时一起释放；所有回调只持弱引用；`dispose` 提前断开
//! 实时订阅与定时器。表格、列表、画廊一次最多建 50 行（整页 100 行），其余点「加载更多」再建。

pub mod cells;
pub mod editors;
pub mod views;

use std::cell::{Cell, RefCell};
use std::collections::{HashMap, HashSet};
use std::rc::{Rc, Weak};

use gtk::glib;
use gtk::prelude::*;
use serde_json::{json, Value};

use crate::core::ctx::ctx;
use crate::core::rescount::Tracker;
use crate::core::{api, icons, tr};
use crate::widgets::util;

/// 属性类型 → 图标（同网页版 TYPE_ICONS）。
pub fn type_icon(t: &str) -> &'static str {
    match t {
        "title" | "text" => "text",
        "number" => "number",
        "select" => "select",
        "multi_select" => "tags",
        "status" => "status",
        "date" => "calendar",
        "person" | "created_by" | "last_edited_by" => "person",
        "files" => "paperclip",
        "checkbox" => "checkbox",
        "url" => "link",
        "email" => "mail",
        "phone" => "phone",
        "formula" => "formula",
        "relation" => "relation",
        "rollup" => "rollup",
        "created_time" | "last_edited_time" => "clock",
        "unique_id" => "id",
        _ => "text",
    }
}

pub fn view_icon(t: &str) -> &'static str {
    match t {
        "board" => "board",
        "list" => "list",
        "gallery" => "gallery",
        "calendar" => "calendar",
        "timeline" => "timeline",
        "chart" => "chart",
        _ => "table",
    }
}

pub const VIEW_TYPES: [&str; 7] = ["table", "board", "list", "gallery", "calendar", "timeline", "chart"];

pub const PROP_TYPES: [&str; 20] = [
    "text", "number", "select", "multi_select", "status", "date", "person", "files", "checkbox", "url", "email", "phone", "formula", "relation", "rollup", "created_time", "created_by", "last_edited_time", "last_edited_by", "unique_id",
];

pub fn is_computed(t: &str) -> bool {
    matches!(t, "formula" | "rollup" | "created_time" | "created_by" | "last_edited_time" | "last_edited_by" | "unique_id")
}

fn rand_id(prefix: &str) -> String {
    let n = glib::random_int() as u64 ^ ((glib::monotonic_time() as u64) << 7);
    let mut s = String::from(prefix);
    let mut x = n;
    for _ in 0..6 {
        let d = (x % 36) as u8;
        s.push(if d < 10 { (b'0' + d) as char } else { (b'a' + d - 10) as char });
        x /= 36;
    }
    s
}

pub fn new_prop_id() -> String {
    rand_id("p")
}

pub fn new_option_id() -> String {
    rand_id("o")
}

// ---------- 用户目录（人员属性） ----------

thread_local! {
    static USERS: RefCell<(String, Vec<Value>, bool)> = const { RefCell::new((String::new(), Vec::new(), false)) };
}

/// 系统用户目录（按工作区缓存，`GET /api/users`）。
pub async fn users(ws: &str) -> Vec<Value> {
    let cached = USERS.with(|u| {
        let u = u.borrow();
        (u.0 == ws && u.2).then(|| u.1.clone())
    });
    if let Some(l) = cached {
        return l;
    }
    let list = api::get(ws, "/api/users").await.map(|r| api::arr(&r, "users").to_vec()).unwrap_or_default();
    USERS.with(|u| *u.borrow_mut() = (ws.to_string(), list.clone(), true));
    list
}

/// 用户显示名（缓存里没有时返回 id）。查询结果带回的 `users` 也并进缓存。
pub fn user_name(id: &str) -> String {
    USERS.with(|u| u.borrow().1.iter().find(|x| api::s(x, "id") == id).map(|x| api::s(x, "display_name").to_string()))
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| id.to_string())
}

fn seed_users(ws: &str, m: Option<&Value>) {
    let Some(o) = m.and_then(Value::as_object) else { return };
    USERS.with(|u| {
        let mut u = u.borrow_mut();
        if u.0 != ws {
            *u = (ws.to_string(), Vec::new(), false);
        }
        for v in o.values() {
            let id = api::s(v, "id");
            if !id.is_empty() && !u.1.iter().any(|x| api::s(x, "id") == id) {
                u.1.push(v.clone());
            }
        }
    });
}

// ---------- 数据与操作 ----------

pub struct Db {
    pub ws: String,
    pub id: String,
    pub editable: bool,
    pub page: RefCell<Value>,
    pub props: RefCell<Vec<Value>>,
    pub views: RefCell<Vec<Value>>,
    pub role: RefCell<String>,
    pub view_id: RefCell<String>,
    pub result: RefCell<Value>,
    pub search: RefCell<String>,
    /// 行属性面板查询时不带视图条件
    pub no_view: Cell<bool>,
    pub loading: Cell<bool>,
    pub error: RefCell<String>,
    qseq: Cell<u64>,
    timer: RefCell<Option<glib::SourceId>>,
    subs: RefCell<Vec<u64>>,
    listeners: RefCell<Vec<Rc<dyn Fn()>>>,
    me: RefCell<Weak<Db>>,
    closed: Cell<bool>,
    /// 弹层打开期间不重画（重画会把弹层挂着的单元格换掉）
    hold: Cell<u32>,
    pending: Cell<bool>,
}

impl Db {
    pub fn new(ws: &str, id: &str, view_id: &str, editable: bool) -> Rc<Db> {
        let db = Rc::new(Db {
            ws: ws.to_string(),
            id: id.to_string(),
            editable,
            page: RefCell::new(Value::Null),
            props: RefCell::new(Vec::new()),
            views: RefCell::new(Vec::new()),
            role: RefCell::new(String::new()),
            view_id: RefCell::new(view_id.to_string()),
            result: RefCell::new(json!({"rows": [], "total": 0})),
            search: RefCell::new(String::new()),
            no_view: Cell::new(false),
            loading: Cell::new(true),
            error: RefCell::new(String::new()),
            qseq: Cell::new(0),
            timer: RefCell::new(None),
            subs: RefCell::new(Vec::new()),
            listeners: RefCell::new(Vec::new()),
            me: RefCell::new(Weak::new()),
            closed: Cell::new(false),
            hold: Cell::new(0),
            pending: Cell::new(false),
        });
        db.me.replace(Rc::downgrade(&db));
        let w = Rc::downgrade(&db);
        let s = ctx().on_msg("db", move |_, d| {
            if let Some(db) = w.upgrade() {
                if api::s(d, "id") == db.id {
                    db.load();
                }
            }
        });
        db.subs.borrow_mut().push(s);
        let w = Rc::downgrade(&db);
        let s = ctx().on_msg("page", move |_, d| {
            let Some(db) = w.upgrade() else { return };
            let Some(m) = d.get("meta") else { return };
            if api::s(m, "database_id") == db.id || api::s(m, "id") == db.id {
                db.requery(600);
            }
        });
        db.subs.borrow_mut().push(s);
        db
    }

    fn weak(&self) -> Weak<Db> {
        self.me.borrow().clone()
    }

    /// 数据变了时调用（界面重画）。
    pub fn on_change(&self, f: impl Fn() + 'static) {
        self.listeners.borrow_mut().push(Rc::new(f));
    }

    pub fn changed(&self) {
        if self.hold.get() > 0 {
            self.pending.set(true);
            return;
        }
        self.pending.set(false);
        let l: Vec<Rc<dyn Fn()>> = self.listeners.borrow().clone();
        for f in l {
            f();
        }
    }

    /// 弹层打开：暂停重画。
    pub fn hold(&self) {
        self.hold.set(self.hold.get() + 1);
    }

    /// 弹层关闭：恢复重画，期间有变化就补画一次。
    pub fn release(&self) {
        self.hold.set(self.hold.get().saturating_sub(1));
        if self.hold.get() == 0 && self.pending.get() {
            self.changed();
        }
    }

    /// 断开实时订阅与定时器（视图丢弃时）。
    pub fn close(&self) {
        if self.closed.replace(true) {
            return;
        }
        for id in self.subs.borrow_mut().drain(..) {
            ctx().off(id);
        }
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
        self.listeners.borrow_mut().clear();
    }

    pub fn can_edit(&self) -> bool {
        self.editable && matches!(self.role.borrow().as_str(), "editor" | "admin" | "owner")
    }

    pub fn prop(&self, id: &str) -> Option<Value> {
        self.props.borrow().iter().find(|p| api::s(p, "id") == id).cloned()
    }

    pub fn view(&self) -> Option<Value> {
        let vid = self.view_id.borrow().clone();
        let views = self.views.borrow();
        views.iter().find(|v| api::s(v, "id") == vid).or(views.first()).cloned()
    }

    pub fn config(&self) -> Value {
        self.view().and_then(|v| v.get("config").cloned()).filter(|c| c.is_object()).unwrap_or_else(|| json!({}))
    }

    pub fn view_type(&self) -> String {
        self.view().map(|v| api::s(&v, "type").to_string()).filter(|s| !s.is_empty()).unwrap_or_else(|| "table".into())
    }

    /// 视图里显示的属性（标题始终在第一个）。
    pub fn visible_props(&self) -> Vec<Value> {
        let props = self.props.borrow().clone();
        let cfg = self.config();
        let vis: Vec<String> = api::arr(&cfg, "visible").iter().filter_map(|x| x.as_str().map(String::from)).collect();
        if vis.is_empty() {
            return props;
        }
        let mut list: Vec<Value> = vis.iter().filter_map(|id| props.iter().find(|p| api::s(p, "id") == id).cloned()).collect();
        if let Some(t) = props.iter().find(|p| api::s(p, "type") == "title") {
            if !list.iter().any(|p| api::s(p, "type") == "title") {
                list.insert(0, t.clone());
            }
        }
        list
    }

    pub fn rows(&self) -> Vec<Value> {
        let r = self.result.borrow();
        if let Some(g) = r.get("groups").and_then(Value::as_array) {
            return g.iter().flat_map(|g| api::arr(g, "rows").to_vec()).collect();
        }
        api::arr(&r, "rows").to_vec()
    }

    pub fn row(&self, id: &str) -> Option<Value> {
        self.rows().into_iter().find(|r| api::s(r, "id") == id)
    }

    /// 按 id 改结果里的一行（分组里与平铺里都改）。
    fn update_row(&self, id: &str, f: &dyn Fn(&mut Value)) {
        let mut r = self.result.borrow_mut();
        if let Some(rows) = r.get_mut("rows").and_then(Value::as_array_mut) {
            for x in rows.iter_mut().filter(|x| api::s(x, "id") == id) {
                f(x);
            }
        }
        if let Some(gs) = r.get_mut("groups").and_then(Value::as_array_mut) {
            for g in gs.iter_mut() {
                if let Some(rows) = g.get_mut("rows").and_then(Value::as_array_mut) {
                    for x in rows.iter_mut().filter(|x| api::s(x, "id") == id) {
                        f(x);
                    }
                }
            }
        }
    }

    pub fn load(&self) {
        let w = self.weak();
        let (ws, id) = (self.ws.clone(), self.id.clone());
        glib::spawn_future_local(async move {
            let r = api::get(&ws, &format!("/api/databases/{}", api::enc(&id))).await;
            let Some(db) = w.upgrade() else { return };
            if db.closed.get() {
                return;
            }
            match r {
                Ok(v) => {
                    db.page.replace(v.get("page").cloned().unwrap_or(Value::Null));
                    db.props.replace(v.get("schema").map(|s| api::arr(s, "properties").to_vec()).unwrap_or_default());
                    db.views.replace(api::arr(&v, "views").to_vec());
                    db.role.replace(api::s(&v, "role").to_string());
                    let vid = db.view_id.borrow().clone();
                    if !db.views.borrow().iter().any(|x| api::s(x, "id") == vid) {
                        let first = db.views.borrow().first().map(|x| api::s(x, "id").to_string()).unwrap_or_default();
                        db.view_id.replace(first);
                    }
                    db.error.replace(String::new());
                    db.query_now().await;
                }
                Err(e) => {
                    db.error.replace(e.text());
                    db.loading.set(false);
                    db.changed();
                }
            }
        });
    }

    async fn query_now(&self) {
        let my = self.qseq.get() + 1;
        self.qseq.set(my);
        let mut body = json!({"search": self.search.borrow().clone()});
        if !self.no_view.get() {
            body["view_id"] = json!(self.view_id.borrow().clone());
        }
        let r = api::post(&self.ws, &format!("/api/databases/{}/query", api::enc(&self.id)), body).await;
        if my != self.qseq.get() || self.closed.get() {
            return;
        }
        match r {
            Ok(v) => {
                seed_users(&self.ws, v.get("users"));
                self.result.replace(v);
            }
            Err(e) => {
                self.error.replace(e.text());
            }
        }
        self.loading.set(false);
        self.changed();
    }

    pub fn query(&self) {
        let w = self.weak();
        glib::spawn_future_local(async move {
            if let Some(db) = w.upgrade() {
                db.query_now().await;
            }
        });
    }

    pub fn requery(&self, delay: u64) {
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
        let w = self.weak();
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(delay), move || {
            if let Some(db) = w.upgrade() {
                db.timer.replace(None);
                db.query();
            }
        });
        self.timer.replace(Some(id));
    }

    pub async fn add_row(&self, props: Value, extra: Value) -> Option<Value> {
        let mut body = json!({"title": "", "props": props});
        if let Some(o) = extra.as_object() {
            for (k, v) in o {
                body[k] = v.clone();
            }
        }
        match api::post(&self.ws, &format!("/api/databases/{}/rows", api::enc(&self.id)), body).await {
            Ok(r) => {
                self.query_now().await;
                r.get("row").cloned()
            }
            Err(e) => {
                util::toast_error(&e.text());
                None
            }
        }
    }

    /// 改一个单元格（标题写 props.title）。
    pub fn set_prop(&self, row: &str, pid: &str, value: Value) {
        let is_title = self.prop(pid).map(|p| api::s(&p, "type") == "title").unwrap_or(false);
        let body = if is_title { json!({"props": {"title": value}}) } else { json!({"props": {pid: value}}) };
        // 先在本地改掉，界面立即反映
        {
            let pid = pid.to_string();
            let v = value.clone();
            self.update_row(row, &move |x| {
                if is_title {
                    x["title"] = v.clone();
                } else {
                    if !x.get("props").map(Value::is_object).unwrap_or(false) {
                        x["props"] = json!({});
                    }
                    x["props"][&pid] = v.clone();
                }
            });
        }
        self.changed();
        let w = self.weak();
        let (ws, row) = (self.ws.clone(), row.to_string());
        glib::spawn_future_local(async move {
            let r = api::patch(&ws, &format!("/api/rows/{}", api::enc(&row)), body).await;
            let Some(db) = w.upgrade() else { return };
            match r {
                Ok(v) => {
                    if let Some(nr) = v.get("row").filter(|r| r.is_object()) {
                        let nr = nr.clone();
                        db.update_row(&row, &move |x| {
                            if let (Some(o), Some(n)) = (x.as_object_mut(), nr.as_object()) {
                                for (k, v) in n {
                                    o.insert(k.clone(), v.clone());
                                }
                            }
                        });
                    }
                    db.requery(400);
                }
                Err(e) => {
                    util::toast_error(&e.text());
                    db.requery(0);
                }
            }
        });
    }

    pub async fn move_row(&self, row: &str, after: Option<String>, extra_props: Option<Value>) {
        let mut body = json!({"after_id": after.clone().unwrap_or_default(), "first": after.is_none()});
        if let Some(p) = extra_props {
            body["props"] = p;
        }
        match api::patch(&self.ws, &format!("/api/rows/{}", api::enc(row)), body).await {
            Ok(_) => self.query_now().await,
            Err(e) => util::toast_error(&e.text()),
        }
    }

    /// 保存结构（整份属性列表）。
    pub async fn save_schema(&self, props: Vec<Value>) -> bool {
        match api::put(&self.ws, &format!("/api/databases/{}/schema", api::enc(&self.id)), json!({"properties": props})).await {
            Ok(r) => {
                let list = r.get("schema").map(|s| api::arr(s, "properties").to_vec()).unwrap_or(props);
                self.props.replace(list);
                self.query_now().await;
                true
            }
            Err(e) => {
                util::toast_error(&e.text());
                false
            }
        }
    }

    /// 改当前视图的配置（合并进 config）与名字、类型。只读时只在本地生效。
    pub fn update_view(&self, patch: Value, name: Option<&str>, typ: Option<&str>) {
        let vid = self.view().map(|v| api::s(&v, "id").to_string()).unwrap_or_default();
        if vid.is_empty() {
            return;
        }
        let mut config = self.config();
        if let (Some(c), Some(p)) = (config.as_object_mut(), patch.as_object()) {
            for (k, v) in p {
                if v.is_null() {
                    c.remove(k);
                } else {
                    c.insert(k.clone(), v.clone());
                }
            }
        }
        {
            let mut views = self.views.borrow_mut();
            if let Some(v) = views.iter_mut().find(|v| api::s(v, "id") == vid) {
                v["config"] = config.clone();
                if let Some(n) = name {
                    v["name"] = json!(n);
                }
                if let Some(t) = typ {
                    v["type"] = json!(t);
                }
            }
        }
        self.changed();
        self.requery(0);
        if !self.can_edit() {
            return;
        }
        let mut body = json!({"config": config});
        if let Some(n) = name {
            body["name"] = json!(n);
        }
        if let Some(t) = typ {
            body["type"] = json!(t);
        }
        let ws = self.ws.clone();
        glib::spawn_future_local(async move {
            if let Err(e) = api::patch(&ws, &format!("/api/views/{}", api::enc(&vid)), body).await {
                util::toast_error(&e.text());
            }
        });
    }

    pub fn set_view(&self, id: &str) {
        self.view_id.replace(id.to_string());
        self.changed();
        self.query();
    }

    pub fn add_view(&self, typ: &str, name: &str) {
        let mut cfg = json!({});
        let props = self.props.borrow().clone();
        if typ == "board" {
            if let Some(g) = props.iter().find(|p| api::s(p, "type") == "status").or_else(|| props.iter().find(|p| api::s(p, "type") == "select")) {
                cfg["group_by"] = json!({"prop": api::s(g, "id")});
            }
        }
        if typ == "calendar" || typ == "timeline" {
            if let Some(d) = props.iter().find(|p| api::s(p, "type") == "date") {
                cfg["date_prop"] = json!(api::s(d, "id"));
            }
        }
        let w = self.weak();
        let (ws, id) = (self.ws.clone(), self.id.clone());
        let body = json!({"name": name, "type": typ, "config": cfg});
        glib::spawn_future_local(async move {
            match api::post(&ws, &format!("/api/databases/{}/views", api::enc(&id)), body).await {
                Ok(r) => {
                    let Some(db) = w.upgrade() else { return };
                    if let Some(v) = r.get("view") {
                        db.views.borrow_mut().push(v.clone());
                        db.view_id.replace(api::s(v, "id").to_string());
                    }
                    db.changed();
                    db.query_now().await;
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    pub fn delete_view(&self, vid: &str) {
        let w = self.weak();
        let (ws, vid) = (self.ws.clone(), vid.to_string());
        glib::spawn_future_local(async move {
            match api::del(&ws, &format!("/api/views/{}", api::enc(&vid))).await {
                Ok(_) => {
                    let Some(db) = w.upgrade() else { return };
                    db.views.borrow_mut().retain(|v| api::s(v, "id") != vid);
                    if *db.view_id.borrow() == vid {
                        let first = db.views.borrow().first().map(|x| api::s(x, "id").to_string()).unwrap_or_default();
                        db.view_id.replace(first);
                    }
                    db.changed();
                    db.query_now().await;
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }
}

impl Drop for Db {
    fn drop(&mut self) {
        self.close();
    }
}

/// 打开一行（行页面）。Ctrl 点击新标签打开。
pub fn open_row(id: &str, new_tab: bool) {
    if let Some(m) = crate::app::main() {
        m.workbench.open_page(id, new_tab);
    }
}

// ---------- 数据库视图 ----------

pub struct DbView {
    pub db: Rc<Db>,
    pub full: bool,
    title: gtk::Box,
    pub viewbar: gtk::Box,
    pub body: gtk::Box,
    count: gtk::Label,
    /// 分组折叠
    pub collapsed: RefCell<HashSet<String>>,
    /// 已建控件的行数（加载更多）
    pub shown: Cell<usize>,
    /// 日历当前月（年, 月）
    pub month: Cell<(i32, i32)>,
    /// 表格列宽拖动中的临时值
    pub widths: RefCell<HashMap<String, i32>>,
    /// 视图栏里的搜索框是否展开
    pub searching: Cell<bool>,
    /// 图表视图的绘制控件（跟视图一起活着）
    pub chart: RefCell<Option<Rc<crate::widgets::scene::SceneView>>>,
    pub me: RefCell<Weak<DbView>>,
    _t: Tracker,
}

const DATA_KEY: &str = "ln-db-view";

impl DbView {
    pub fn weak(&self) -> Weak<DbView> {
        self.me.borrow().clone()
    }

    /// 重画视图栏与主体。
    pub fn render(&self) {
        let Some(me) = self.me.borrow().upgrade() else { return };
        util::clear_box(&self.title);
        if !self.full {
            let page = self.db.page.borrow().clone();
            if !page.is_null() {
                let b = gtk::Button::new();
                b.add_css_class("ln-flat");
                let h = util::hbox(6);
                h.append(&crate::widgets::pageicon::icon_widget_kind(api::s(&page, "icon"), "database", 16));
                let t = api::s(&page, "title");
                let l = gtk::Label::new(Some(if t.is_empty() { tr("common.untitled") } else { t.to_string() }.as_str()));
                l.add_css_class("ln-bold");
                h.append(&l);
                b.set_child(Some(&h));
                b.set_halign(gtk::Align::Start);
                let id = self.db.id.clone();
                b.connect_clicked(move |_| open_row(&id, false));
                self.title.append(&b);
            }
        }
        util::clear_box(&self.viewbar);
        util::clear_box(&self.body);
        self.chart.replace(None);
        let err = self.db.error.borrow().clone();
        if !err.is_empty() {
            self.body.append(&util::message_box("error", &err));
            self.count.set_visible(false);
            return;
        }
        if self.db.loading.get() {
            let sp = util::spinner();
            sp.set_halign(gtk::Align::Start);
            self.body.append(&sp);
            self.count.set_visible(false);
            return;
        }
        views::viewbar(&me);
        views::render_body(&me);
        let total = api::i(&self.db.result.borrow(), "total");
        self.count.set_text(&format!("{} {}", tr("db.count"), total));
        self.count.set_visible(true);
    }
}

/// 整页或内嵌的数据库视图。
pub fn database_view(ws: &str, db: &str, editable: bool, full: bool) -> gtk::Widget {
    database_view_with(ws, db, "", editable, full)
}

/// 指定视图打开（正文里内嵌的数据库块带 viewId）。
pub fn database_view_with(ws: &str, db: &str, view_id: &str, editable: bool, full: bool) -> gtk::Widget {
    let root = util::vbox(6);
    root.add_css_class("ln-db");
    let title = util::hbox(0);
    let viewbar = util::hbox(4);
    viewbar.add_css_class("ln-db-viewbar");
    let body = util::vbox(0);
    let count = gtk::Label::new(None);
    count.add_css_class("ln-faint");
    count.add_css_class("ln-small");
    count.set_xalign(0.0);
    count.set_margin_top(4);
    root.append(&title);
    root.append(&viewbar);
    root.append(&body);
    root.append(&count);
    let d = Db::new(ws, db, view_id, editable);
    let now = glib::DateTime::now_local().ok();
    let v = Rc::new(DbView {
        db: d.clone(),
        full,
        title,
        viewbar,
        body,
        count,
        collapsed: RefCell::new(HashSet::new()),
        shown: Cell::new(if full { 100 } else { 50 }),
        month: Cell::new(now.map(|n| (n.year(), n.month())).unwrap_or((2026, 1))),
        widths: RefCell::new(HashMap::new()),
        searching: Cell::new(false),
        chart: RefCell::new(None),
        me: RefCell::new(Weak::new()),
        _t: Tracker::new("db_view"),
    });
    v.me.replace(Rc::downgrade(&v));
    {
        let w = Rc::downgrade(&v);
        d.on_change(move || {
            if let Some(v) = w.upgrade() {
                v.render();
            }
        });
    }
    // 图表视图的绘制指令按主题出：深浅色变了重画（表格等其余视图走样式表，自动跟着变）
    crate::features::heavy::on_theme_change(&v, |v| {
        if v.db.view_type() == "chart" {
            v.render();
        }
    });
    v.render();
    d.load();
    // 界面结构挂在根控件上：根控件释放时一起释放（结构只弱引用根控件）
    unsafe {
        root.set_data(DATA_KEY, v);
    }
    root.upcast()
}

/// 视图将被丢弃：断开实时订阅与定时器。
pub fn dispose(w: &gtk::Widget) {
    let v: Option<Rc<DbView>> = unsafe { w.data::<Rc<DbView>>(DATA_KEY).map(|p| p.as_ref().clone()) };
    if let Some(v) = v {
        v.db.close();
    }
    let r: Option<Rc<RowProps>> = unsafe { w.data::<Rc<RowProps>>(ROW_KEY).map(|p| p.as_ref().clone()) };
    if let Some(r) = r {
        r.db.close();
    }
}

// ---------- 行属性面板 ----------

pub struct RowProps {
    pub db: Rc<Db>,
    row: String,
    bx: gtk::Box,
    me: RefCell<Weak<RowProps>>,
    _t: Tracker,
}

const ROW_KEY: &str = "ln-db-rowprops";

impl RowProps {
    fn render(&self) {
        let Some(me) = self.me.borrow().upgrade() else { return };
        util::clear_box(&self.bx);
        let Some(row) = self.db.row(&self.row) else { return };
        let can = self.db.can_edit();
        for p in self.db.props.borrow().clone().iter().filter(|p| api::s(p, "type") != "title") {
            let r = util::hbox(8);
            r.add_css_class("ln-prop-row");
            let name = gtk::Button::new();
            name.add_css_class("ln-prop-name");
            name.add_css_class("ln-flat");
            let h = util::hbox(6);
            h.append(&icons::image(type_icon(api::s(p, "type")), 14));
            let l = gtk::Label::new(Some(api::s(p, "name")));
            l.set_xalign(0.0);
            util::ellipsize(&l);
            h.append(&l);
            name.set_child(Some(&h));
            name.set_size_request(160, -1);
            if can {
                let w = Rc::downgrade(&me);
                let pid = api::s(p, "id").to_string();
                name.connect_clicked(move |_| {
                    if let Some(me) = w.upgrade() {
                        editors::property_dialog(&me.db, Some(&pid));
                    }
                });
            }
            r.append(&name);
            let val = gtk::Button::new();
            val.add_css_class("ln-prop-value");
            val.add_css_class("ln-flat");
            val.set_hexpand(true);
            let cv = cells::cell_value(&self.db.ws, p, &row);
            let empty = cells::is_empty_value(p, &row);
            if empty && !is_computed(api::s(p, "type")) && api::s(p, "type") != "checkbox" {
                let ph = gtk::Label::new(Some(&tr("db.empty")));
                ph.add_css_class("ln-faint");
                val.set_child(Some(&ph));
            } else {
                val.set_child(Some(&cv));
            }
            if let Some(c) = val.child() {
                c.set_halign(gtk::Align::Start);
            }
            if can {
                let w = Rc::downgrade(&me);
                let p = p.clone();
                let rid = self.row.clone();
                val.connect_clicked(move |b| {
                    if let Some(me) = w.upgrade() {
                        cells::edit_cell(&me.db, b, &p, &rid);
                    }
                });
            }
            r.append(&val);
            self.bx.append(&r);
        }
        if can {
            let add = util::button(Some("plus"), &tr("db.newProperty"));
            add.add_css_class("ln-head-action");
            add.set_halign(gtk::Align::Start);
            let w = Rc::downgrade(&me);
            add.connect_clicked(move |_| {
                if let Some(me) = w.upgrade() {
                    editors::property_dialog(&me.db, None);
                }
            });
            self.bx.append(&add);
        }
        let sep = util::hbox(0);
        sep.add_css_class("ln-menu-sep");
        sep.set_margin_top(6);
        self.bx.append(&sep);
    }
}

/// 数据库行页面顶部的属性面板。
pub fn row_props(ws: &str, db: &str, row: &str, editable: bool) -> gtk::Widget {
    let bx = util::vbox(0);
    bx.set_margin_bottom(8);
    let d = Db::new(ws, db, "", editable);
    d.no_view.set(true);
    let rp = Rc::new(RowProps { db: d.clone(), row: row.to_string(), bx: bx.clone(), me: RefCell::new(Weak::new()), _t: Tracker::new("db_rowprops") });
    rp.me.replace(Rc::downgrade(&rp));
    {
        let w = Rc::downgrade(&rp);
        d.on_change(move || {
            if let Some(r) = w.upgrade() {
                r.render();
            }
        });
    }
    d.load();
    unsafe {
        bx.set_data(ROW_KEY, rp);
    }
    bx.upcast()
}
