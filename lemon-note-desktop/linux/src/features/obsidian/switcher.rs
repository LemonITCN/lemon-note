//! 快速切换、命令面板、全文搜索、页面选择器（docs/desktop.md §13.5）。
//!
//! 四者共用一个浮层：无装饰的模态窗口（样式 .ln-palette），顶部输入框，下面是结果列表。
//! 上下键选择，回车执行，Esc 或窗口失去焦点时关闭；输入防抖 150 ms，并取消上一次还没回来的请求。
//!
//! - 快速切换（Ctrl+O）：`GET /api/search?mode=titles&q=`（标题、别名、路径、拼音首字母由服务端匹配），
//!   空输入列最近打开；回车打开，Ctrl+回车新标签打开，Shift+回车不存在则新建。
//! - 命令面板（Ctrl+P）：`app::commands::list()`，模糊匹配名字与 id，最近用过的排前，显示快捷键。
//! - 全文搜索：`GET /api/search?q=`（同网页版 SearchDialog.vue，`tag:#x` 这类查询原样传给服务端），
//!   可把当前搜索收藏为书签。
//! - 页面选择器 `pick_page`：给「移动到」等用，可带「空间根目录」一项。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::ctx::ctx;
use crate::core::model::PageMeta;
use crate::core::rpc::rpc;
use crate::core::{api, icons, tr};
use crate::widgets::{pageicon, util};

/// 列表里的一项。
#[derive(Clone, Debug, Default)]
pub struct PItem {
    /// 页面 id、命令 id 或特殊项（`__create`、`__root`）
    pub id: String,
    /// 页面图标字符串或核心图标名
    pub icon: String,
    pub kind: String,
    pub title: String,
    /// 第二行（路径、摘要）；`sub_markup` 为真时是 Pango 标记
    pub sub: String,
    pub sub_markup: bool,
    /// 右侧提示（快捷键、匹配方式）
    pub hint: String,
}

type QueryFn = Rc<dyn Fn(&Rc<Palette>, String)>;
type ActivateFn = Rc<dyn Fn(&Rc<Palette>, &PItem, gdk::ModifierType)>;

/// 浮层。
pub struct Palette {
    pub win: gtk::Window,
    pub entry: gtk::SearchEntry,
    list: gtk::ListBox,
    items: RefCell<Vec<PItem>>,
    query: QueryFn,
    activate: ActivateFn,
    timer: RefCell<Option<glib::SourceId>>,
    /// 递增的查询序号：回来的结果不是最新一次查询的就丢掉
    pub gen: Cell<u64>,
    pending: Cell<u64>,
    closed: Cell<bool>,
    on_close: RefCell<Option<Box<dyn FnOnce()>>>,
    _t: crate::core::rescount::Tracker,
}

impl Palette {
    fn open(placeholder: &str, query: QueryFn, activate: ActivateFn, footer: Option<gtk::Widget>) -> Rc<Palette> {
        let parent = crate::app::main_window();
        let win = gtk::Window::builder().modal(true).decorated(false).resizable(false).default_width(640).default_height(440).build();
        if let Some(p) = &parent {
            win.set_transient_for(Some(p));
        }
        win.add_css_class("ln-palette");
        win.add_css_class("ln-window");
        let bx = util::vbox(0);
        bx.add_css_class("ln-palette");
        let bar = util::hbox(8);
        util::margin(&bar, 6);
        let entry = gtk::SearchEntry::new();
        entry.set_hexpand(true);
        entry.set_placeholder_text(Some(placeholder));
        bar.append(&entry);
        let esc = gtk::Label::new(Some("Esc"));
        esc.add_css_class("ln-key");
        esc.set_valign(gtk::Align::Center);
        bar.append(&esc);
        bx.append(&bar);
        let sep = util::hbox(0);
        sep.add_css_class("ln-menu-sep");
        bx.append(&sep);
        let list = gtk::ListBox::new();
        list.set_selection_mode(gtk::SelectionMode::Browse);
        list.set_activate_on_single_click(true);
        let sw = gtk::ScrolledWindow::new();
        sw.set_hscrollbar_policy(gtk::PolicyType::Never);
        sw.set_vexpand(true);
        sw.set_child(Some(&list));
        util::margin(&list, 6);
        bx.append(&sw);
        if let Some(f) = footer {
            let s2 = util::hbox(0);
            s2.add_css_class("ln-menu-sep");
            bx.append(&s2);
            util::margin(&f, 6);
            bx.append(&f);
        }
        win.set_child(Some(&bx));
        let p = Rc::new(Palette {
            win,
            entry,
            list,
            items: RefCell::new(Vec::new()),
            query,
            activate,
            timer: RefCell::new(None),
            gen: Cell::new(0),
            pending: Cell::new(0),
            closed: Cell::new(false),
            on_close: RefCell::new(None),
            _t: crate::core::rescount::Tracker::new("palette"),
        });
        {
            let w = Rc::downgrade(&p);
            p.entry.connect_search_changed(move |_| {
                if let Some(p) = w.upgrade() {
                    p.schedule();
                }
            });
        }
        {
            let w = Rc::downgrade(&p);
            p.list.connect_row_activated(move |_, row| {
                let Some(p) = w.upgrade() else { return };
                let i = row.index();
                let mods = gdk::ModifierType::empty();
                p.activate_index(i, mods);
            });
        }
        // 键盘：上下选择、回车执行（带修饰键）、Esc 关闭
        let key = gtk::EventControllerKey::new();
        key.set_propagation_phase(gtk::PropagationPhase::Capture);
        {
            let w = Rc::downgrade(&p);
            key.connect_key_pressed(move |_, k, _, mods| {
                let Some(p) = w.upgrade() else { return glib::Propagation::Proceed };
                match k {
                    gdk::Key::Escape => {
                        p.close();
                        glib::Propagation::Stop
                    }
                    gdk::Key::Down | gdk::Key::Up => {
                        p.move_sel(if k == gdk::Key::Down { 1 } else { -1 });
                        glib::Propagation::Stop
                    }
                    gdk::Key::Return | gdk::Key::KP_Enter => {
                        let i = p.list.selected_row().map(|r| r.index()).unwrap_or(0);
                        p.activate_index(i, mods);
                        glib::Propagation::Stop
                    }
                    _ => glib::Propagation::Proceed,
                }
            });
        }
        p.win.add_controller(key);
        {
            let w = Rc::downgrade(&p);
            p.win.connect_is_active_notify(move |win| {
                if !win.is_active() {
                    if let Some(p) = w.upgrade() {
                        // 失去焦点（点到窗口外）就关；稍等一下，避免弹出确认框时误关
                        let w2 = Rc::downgrade(&p);
                        glib::timeout_add_local_once(std::time::Duration::from_millis(120), move || {
                            if let Some(p) = w2.upgrade() {
                                if !p.win.is_active() && p.win.is_visible() {
                                    p.close();
                                }
                            }
                        });
                    }
                }
            });
        }
        {
            let w = Rc::downgrade(&p);
            p.win.connect_close_request(move |_| {
                if let Some(p) = w.upgrade() {
                    p.finish();
                }
                glib::Propagation::Proceed
            });
        }
        // 浮层存活期间由窗口持有自己（关窗时释放）
        keep(&p);
        p.win.present();
        p.entry.grab_focus();
        (p.query)(&p, String::new());
        p
    }

    fn schedule(self: &Rc<Self>) {
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
        let w = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(150), move || {
            if let Some(p) = w.upgrade() {
                p.timer.replace(None);
                let q = p.entry.text().to_string();
                (p.query)(&p, q);
            }
        });
        self.timer.replace(Some(id));
    }

    /// 下一次查询的序号（同时取消上一次进行中的请求）。
    pub fn next_gen(&self) -> u64 {
        let g = self.gen.get() + 1;
        self.gen.set(g);
        let pend = self.pending.replace(0);
        if pend != 0 {
            rpc().cancel(pend);
        }
        g
    }

    /// 记下进行中的请求 id（下一次查询时取消）。
    pub fn set_pending(&self, id: u64) {
        self.pending.set(id);
    }

    /// 换结果列表，选中第一项。
    pub fn set_items(&self, items: Vec<PItem>) {
        util::clear_box_list(&self.list);
        for it in &items {
            self.list.append(&row_widget(it));
        }
        if items.is_empty() {
            let l = util::muted(&tr("editor.noResults"));
            l.set_margin_top(18);
            l.set_halign(gtk::Align::Center);
            let row = gtk::ListBoxRow::new();
            row.set_child(Some(&l));
            row.set_selectable(false);
            row.set_activatable(false);
            self.list.append(&row);
        }
        self.items.replace(items);
        if let Some(r) = self.list.row_at_index(0) {
            if r.is_selectable() {
                self.list.select_row(Some(&r));
            }
        }
    }

    fn move_sel(&self, d: i32) {
        let n = self.items.borrow().len() as i32;
        if n == 0 {
            return;
        }
        let cur = self.list.selected_row().map(|r| r.index()).unwrap_or(-1);
        let next = (cur + d).clamp(0, n - 1);
        if let Some(r) = self.list.row_at_index(next) {
            self.list.select_row(Some(&r));
            // 先让行获得焦点以便滚动到可见，再把焦点还给输入框（光标放回末尾）
            r.grab_focus();
            self.entry.grab_focus();
            self.entry.set_position(-1);
        }
    }

    fn activate_index(self: &Rc<Self>, i: i32, mods: gdk::ModifierType) {
        let it = self.items.borrow().get(i.max(0) as usize).cloned();
        // Shift+回车：没有结果也要能新建（快速切换），交给回调判断
        let it = it.unwrap_or_else(|| PItem { id: "__none".into(), ..Default::default() });
        let f = self.activate.clone();
        f(self, &it, mods);
    }

    pub fn close(&self) {
        if self.closed.replace(true) {
            return;
        }
        self.win.close();
    }

    fn finish(&self) {
        self.closed.set(true);
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
        let pend = self.pending.replace(0);
        if pend != 0 {
            rpc().cancel(pend);
        }
        if let Some(f) = self.on_close.borrow_mut().take() {
            f();
        }
        let me = self as *const Palette;
        glib::idle_add_local_once(move || release(me));
    }
}

thread_local! {
    static OPEN: RefCell<Vec<Rc<Palette>>> = const { RefCell::new(Vec::new()) };
}

fn keep(p: &Rc<Palette>) {
    OPEN.with(|o| o.borrow_mut().push(p.clone()));
}

fn release(me: *const Palette) {
    OPEN.with(|o| o.borrow_mut().retain(|p| !std::ptr::eq(Rc::as_ptr(p), me)));
}

/// 一行：图标、标题、第二行、右侧提示。
fn row_widget(it: &PItem) -> gtk::ListBoxRow {
    let row = gtk::ListBoxRow::new();
    let h = util::hbox(10);
    h.set_margin_top(4);
    h.set_margin_bottom(4);
    let icon: gtk::Widget = if it.icon.is_empty() && it.kind.is_empty() {
        icons::image("page", 17).upcast()
    } else if icons::has(&it.icon) && !it.icon.contains(':') {
        icons::image(&it.icon, 17).upcast()
    } else {
        pageicon::icon_widget_kind(&it.icon, &it.kind, 17)
    };
    icon.set_valign(gtk::Align::Center);
    h.append(&icon);
    let col = util::vbox(1);
    col.set_hexpand(true);
    let t = gtk::Label::new(Some(if it.title.is_empty() { tr("common.untitled") } else { it.title.clone() }.as_str()));
    t.set_xalign(0.0);
    util::ellipsize(&t);
    col.append(&t);
    if !it.sub.is_empty() {
        let s = gtk::Label::new(None);
        if it.sub_markup {
            s.set_markup(&it.sub);
        } else {
            s.set_text(&it.sub);
        }
        s.set_xalign(0.0);
        s.add_css_class("ln-muted");
        s.add_css_class("ln-small");
        util::ellipsize(&s);
        col.append(&s);
    }
    h.append(&col);
    if !it.hint.is_empty() {
        let k = gtk::Label::new(Some(&it.hint));
        k.add_css_class("ln-key");
        k.set_valign(gtk::Align::Center);
        h.append(&k);
    }
    row.set_child(Some(&h));
    row
}

/// 页面在树里的路径（上级标题，最多 6 层）。
fn page_path(p: &PageMeta) -> String {
    let c = ctx();
    let mut names = Vec::new();
    let mut cur = p.parent_id.clone();
    let mut guard = 0;
    while let Some(id) = cur {
        guard += 1;
        if guard > 6 {
            break;
        }
        match c.page(&id) {
            Some(m) => {
                names.insert(0, if m.title.is_empty() { tr("common.untitled") } else { m.title.clone() });
                cur = m.parent_id.clone();
            }
            None => break,
        }
    }
    names.join(" / ")
}

fn page_item(p: &PageMeta, sub: &str) -> PItem {
    PItem { id: p.id.clone(), icon: p.icon().to_string(), kind: p.kind.clone(), title: p.title.clone(), sub: if sub.is_empty() { page_path(p) } else { sub.to_string() }, ..Default::default() }
}

/// 空输入时的列表：最近打开的，不够再按最近修改补齐。
fn recent_items(limit: usize) -> Vec<PItem> {
    let c = ctx();
    let mut out: Vec<PItem> = Vec::new();
    for id in c.recent() {
        if let Some(p) = c.page(&id) {
            if !p.trashed() && !p.is_file() {
                out.push(page_item(&p, ""));
            }
        }
        if out.len() >= limit {
            return out;
        }
    }
    let mut rest = c.all_pages();
    rest.sort_by(|a, b| b.updated_at.cmp(&a.updated_at));
    for p in rest {
        if out.len() >= limit {
            break;
        }
        if out.iter().any(|x| x.id == p.id) || p.database_id.is_some() {
            continue;
        }
        out.push(page_item(&p, ""));
    }
    out
}

/// 标题搜索（快速切换、页面选择器共用）：结果交给 `done`。
fn title_search(p: &Rc<Palette>, q: String, limit: usize, done: Rc<dyn Fn(&Rc<Palette>, Vec<PItem>)>) {
    let g = p.next_gen();
    if q.trim().is_empty() {
        done(p, recent_items(limit));
        return;
    }
    let ws = ctx().active();
    let (id, fut) = api::api_cancellable(&ws, "GET", "/api/search", Some(json!({"mode": "titles", "q": q.trim(), "limit": limit})), None);
    p.set_pending(id);
    let w = Rc::downgrade(p);
    glib::spawn_future_local(async move {
        let r = fut.await;
        let Some(p) = w.upgrade() else { return };
        if p.gen.get() != g {
            return;
        }
        p.set_pending(0);
        let items = match r {
            Ok(v) => api::arr(&v, "results")
                .iter()
                .filter_map(|x| {
                    let meta: PageMeta = serde_json::from_value(x.get("meta").cloned().unwrap_or(Value::Null)).ok()?;
                    let mut sub = api::s(x, "path").to_string();
                    let alias = api::s(x, "alias");
                    if !alias.is_empty() {
                        sub = format!("{alias}  ·  {sub}");
                    }
                    let mut it = page_item(&meta, &sub);
                    if sub.is_empty() {
                        it.sub = page_path(&meta);
                    }
                    Some(it)
                })
                .collect(),
            // 服务器还没有标题搜索（老版本）或离线：用本机已加载的页面树按标题过滤
            Err(_) => {
                let s = q.trim().to_lowercase();
                ctx().all_pages().into_iter().filter(|m| m.title.to_lowercase().contains(&s)).take(limit).map(|m| page_item(&m, "")).collect()
            }
        };
        done(&p, items);
    });
}

// ---------- 快速切换 ----------

pub fn open_quick_switcher() {
    if ctx().active().is_empty() {
        return;
    }
    let query: QueryFn = Rc::new(|p, q| {
        let q2 = q.clone();
        title_search(
            p,
            q,
            30,
            Rc::new(move |p, mut items| {
                let t = q2.trim().to_string();
                if !t.is_empty() && !items.iter().any(|i| i.title.eq_ignore_ascii_case(&t)) {
                    items.push(PItem { id: "__create".into(), icon: "plus".into(), title: crate::trf!("linux.switcher.create", title = t), hint: "Shift+Enter".into(), ..Default::default() });
                }
                p.set_items(items);
            }),
        );
    });
    let activate: ActivateFn = Rc::new(|p, it, mods| {
        let q = p.entry.text().trim().to_string();
        let shift = mods.contains(gdk::ModifierType::SHIFT_MASK);
        let ctrl = mods.contains(gdk::ModifierType::CONTROL_MASK);
        if it.id == "__create" || (shift && !q.is_empty()) || (it.id == "__none" && shift) {
            if q.is_empty() {
                return;
            }
            p.close();
            glib::spawn_future_local(async move {
                match ctx().create_page("", "", &q, "", "").await {
                    Ok(m) => {
                        if let Some(w) = crate::app::main() {
                            w.workbench.open_page(&m.id, ctrl);
                        }
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
            return;
        }
        if it.id.starts_with("__") {
            return;
        }
        let id = it.id.clone();
        p.close();
        if let Some(w) = crate::app::main() {
            w.workbench.open_page(&id, ctrl);
        }
    });
    let hint = util::muted(&tr("linux.switcher.hint"));
    hint.add_css_class("ln-small");
    Palette::open(&tr("linux.switcher.placeholder"), query, activate, Some(hint.upcast()));
}

// ---------- 命令面板 ----------

/// 模糊匹配：按顺序出现的子序列，连续与开头匹配得分高；不匹配返回 None。
pub fn fuzzy(hay: &str, needle: &str) -> Option<i32> {
    if needle.is_empty() {
        return Some(0);
    }
    let h: Vec<char> = hay.to_lowercase().chars().collect();
    let n: Vec<char> = needle.to_lowercase().chars().filter(|c| !c.is_whitespace()).collect();
    if n.is_empty() {
        return Some(0);
    }
    let hs: String = h.iter().collect();
    let ns: String = n.iter().collect();
    if let Some(pos) = hs.find(&ns) {
        return Some(1000 - pos as i32);
    }
    let mut score = 0;
    let mut hi = 0;
    let mut last: Option<usize> = None;
    for c in &n {
        let mut found = false;
        while hi < h.len() {
            if h[hi] == *c {
                score += if last.map(|l| l + 1 == hi).unwrap_or(hi == 0) { 8 } else { 2 };
                last = Some(hi);
                hi += 1;
                found = true;
                break;
            }
            hi += 1;
        }
        if !found {
            return None;
        }
    }
    Some(score)
}

pub fn open_command_palette() {
    let query: QueryFn = Rc::new(|p, q| {
        let _ = p.next_gen();
        let recent = crate::app::commands::recent();
        let mut scored: Vec<(i32, PItem)> = Vec::new();
        for c in crate::app::commands::list() {
            let s1 = fuzzy(&c.name, &q);
            let s2 = fuzzy(&c.id, &q).map(|s| s - 5);
            let Some(mut s) = s1.max(s2) else { continue };
            if let Some(ri) = recent.iter().position(|r| *r == c.id) {
                s += if q.is_empty() { 10_000 - ri as i32 } else { 50 };
            }
            let keys = crate::app::commands::keys_of(&c.id);
            let hint = keys.first().map(|k| crate::app::commands::display_keys(k)).unwrap_or_default();
            let cat_key = format!("linux.cmd.cat.{}", c.category);
            let sub = if crate::core::strings::has(&cat_key) { tr(&cat_key) } else { String::new() };
            scored.push((s, PItem { id: c.id.clone(), icon: cmd_icon(&c.category).into(), title: c.name.clone(), sub, hint, ..Default::default() }));
        }
        scored.sort_by(|a, b| b.0.cmp(&a.0));
        p.set_items(scored.into_iter().map(|(_, i)| i).collect());
    });
    let activate: ActivateFn = Rc::new(|p, it, _| {
        if it.id.starts_with("__") {
            return;
        }
        let id = it.id.clone();
        p.close();
        glib::idle_add_local_once(move || {
            if let Some(m) = crate::app::main() {
                crate::app::commands::run(&m, &id);
            }
        });
    });
    Palette::open(&tr("linux.switcher.command_placeholder"), query, activate, None);
}

fn cmd_icon(cat: &str) -> &'static str {
    match cat {
        "nav" => "arrow-right",
        "page" => "page",
        "tabs" => "columns",
        "view" => "panel-right",
        "daily" => "calendar",
        "templates" => "template",
        "editor" => "edit",
        "workspace" => "folder",
        "app" => "settings",
        _ => "terminal",
    }
}

// ---------- 全文搜索 ----------

pub fn open_search() {
    open_search_with("");
}

/// 搜索摘要里的 `<mark>` 高亮转成 Pango 标记，其余一律转义。
fn snippet_markup(s: &str) -> String {
    let mut out = String::new();
    let mut rest = s;
    while let Some(i) = rest.find('<') {
        out.push_str(&glib::markup_escape_text(&decode_entities(&rest[..i])));
        let tail = &rest[i..];
        let end = tail.find('>').map(|e| e + 1).unwrap_or(tail.len());
        let tag = &tail[..end];
        match tag {
            "<mark>" | "<b>" => out.push_str("<b>"),
            "</mark>" | "</b>" => out.push_str("</b>"),
            _ => {}
        }
        rest = &tail[end..];
    }
    out.push_str(&glib::markup_escape_text(&decode_entities(rest)));
    // 标签不配对时 Pango 会拒绝：数一下
    if out.matches("<b>").count() != out.matches("</b>").count() {
        return glib::markup_escape_text(&s.replace("<mark>", "").replace("</mark>", "")).to_string();
    }
    out
}

fn decode_entities(s: &str) -> String {
    s.replace("&lt;", "<").replace("&gt;", ">").replace("&quot;", "\"").replace("&#39;", "'").replace("&amp;", "&")
}

pub fn open_search_with(q: &str) {
    if ctx().active().is_empty() {
        return;
    }
    let query: QueryFn = Rc::new(|p, q| {
        let g = p.next_gen();
        let s = q.trim().to_lowercase();
        // 先给本机页面树里标题匹配的（同网页版 local），再补全文结果
        let mut local: Vec<PItem> = if s.is_empty() {
            recent_items(12)
        } else if s.starts_with("tag:") {
            Vec::new()
        } else {
            ctx().all_pages().into_iter().filter(|m| m.title.to_lowercase().contains(&s)).take(20).map(|m| page_item(&m, "")).collect()
        };
        p.set_items(local.clone());
        if s.is_empty() {
            return;
        }
        let ws = ctx().active();
        let (id, fut) = api::api_cancellable(&ws, "GET", "/api/search", Some(json!({"q": q.trim(), "limit": 30})), None);
        p.set_pending(id);
        let w = Rc::downgrade(p);
        glib::spawn_future_local(async move {
            let r = fut.await;
            let Some(p) = w.upgrade() else { return };
            if p.gen.get() != g {
                return;
            }
            p.set_pending(0);
            if let Ok(v) = r {
                for x in api::arr(&v, "results") {
                    let Ok(meta) = serde_json::from_value::<PageMeta>(x.get("meta").cloned().unwrap_or(Value::Null)) else { continue };
                    let snip = api::s(x, "snippet");
                    if let Some(it) = local.iter_mut().find(|i| i.id == meta.id) {
                        if !snip.is_empty() {
                            it.sub = snippet_markup(snip);
                            it.sub_markup = true;
                        }
                        continue;
                    }
                    let mut it = page_item(&meta, "");
                    if !snip.is_empty() {
                        it.sub = snippet_markup(snip);
                        it.sub_markup = true;
                    }
                    local.push(it);
                }
                local.truncate(40);
                p.set_items(local);
            }
        });
    });
    let activate: ActivateFn = Rc::new(|p, it, mods| {
        if it.id.starts_with("__") {
            return;
        }
        let id = it.id.clone();
        p.close();
        if let Some(w) = crate::app::main() {
            w.workbench.open_page(&id, mods.contains(gdk::ModifierType::CONTROL_MASK));
        }
    });
    let foot = util::hbox(8);
    let hint = util::muted(&tr("linux.switcher.search_hint"));
    hint.add_css_class("ln-small");
    hint.set_hexpand(true);
    foot.append(&hint);
    let star = util::button(Some("star"), &tr("linux.switcher.bookmark_search"));
    star.add_css_class("ln-flat");
    foot.append(&star);
    let p = Palette::open(&tr("nav.search"), query, activate, Some(foot.upcast()));
    {
        let w = Rc::downgrade(&p);
        star.connect_clicked(move |_| {
            let Some(p) = w.upgrade() else { return };
            let q = p.entry.text().trim().to_string();
            if q.is_empty() {
                return;
            }
            crate::features::obsidian::bookmarks::add_search(&q);
        });
    }
    if !q.is_empty() {
        p.entry.set_text(q);
        p.entry.set_position(-1);
    }
}

// ---------- 页面选择器 ----------

/// 选一个页面（移动到、链接选择）。`allow_root` 时多一个「空间根目录」选项（返回空串）；取消返回 None。
pub async fn pick_page(title: &str, allow_root: bool) -> Option<String> {
    let (tx, rx) = async_channel::bounded::<Option<String>>(1);
    let query: QueryFn = Rc::new(move |p, q| {
        let root = allow_root && q.trim().is_empty();
        title_search(
            p,
            q,
            30,
            Rc::new(move |p, items| {
                let mut v = Vec::new();
                if root {
                    v.push(PItem { id: "__root".into(), icon: "home".into(), title: tr("io.spaceRoot"), ..Default::default() });
                }
                // 数据库行不能当上级
                v.extend(items);
                p.set_items(v);
            }),
        );
    });
    let tx2 = tx.clone();
    let activate: ActivateFn = Rc::new(move |p, it, _| {
        let r = match it.id.as_str() {
            "__root" => Some(String::new()),
            "__none" | "__create" => return,
            id => Some(id.to_string()),
        };
        let _ = tx2.try_send(r);
        p.close();
    });
    let p = Palette::open(title, query, activate, None);
    {
        let tx = tx.clone();
        p.on_close.replace(Some(Box::new(move || {
            let _ = tx.try_send(None);
        })));
    }
    drop(p);
    rx.recv().await.ok().flatten()
}

/// 从一组现成的条目里选一个（模板等），返回选中项的 id。
pub async fn pick_from(placeholder: &str, items: Vec<PItem>) -> Option<String> {
    let (tx, rx) = async_channel::bounded::<Option<String>>(1);
    let items = Rc::new(items);
    let query: QueryFn = {
        let items = items.clone();
        Rc::new(move |p, q| {
            let _ = p.next_gen();
            let mut v: Vec<(i32, PItem)> = items.iter().filter_map(|i| fuzzy(&format!("{} {}", i.title, i.sub), &q).map(|s| (s, i.clone()))).collect();
            if !q.is_empty() {
                v.sort_by(|a, b| b.0.cmp(&a.0));
            }
            p.set_items(v.into_iter().map(|(_, i)| i).collect());
        })
    };
    let tx2 = tx.clone();
    let activate: ActivateFn = Rc::new(move |p, it, _| {
        if it.id.starts_with("__") {
            return;
        }
        let _ = tx2.try_send(Some(it.id.clone()));
        p.close();
    });
    let p = Palette::open(placeholder, query, activate, None);
    {
        let tx = tx.clone();
        p.on_close.replace(Some(Box::new(move || {
            let _ = tx.try_send(None);
        })));
    }
    drop(p);
    rx.recv().await.ok().flatten()
}
