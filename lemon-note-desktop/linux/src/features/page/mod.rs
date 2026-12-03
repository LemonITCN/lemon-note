//! 页面视图（同网页版 components/page/PageView.vue）：顶栏（面包屑 · 保存状态 · 协作者头像 · 同步状态 ·
//! 最后编辑 · 分享 · 评论 · 书签 · 历史 · 更多）、回收站横条、封面、图标、标题、属性（§13.1；数据库行为行属性）、
//! 正文编辑器或数据库视图。
//!
//! 资源：页面视图只在标签可见时存在；关闭时提交未保存的改动、退订页面频道、释放位图（§14.8）。

pub mod props;

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::ctx::{ctx, Topic};
use crate::core::model::PageMeta;
use crate::core::rescount::Tracker;
use crate::core::rpc::call;
use crate::core::{api, icons, tr};
use crate::features::editor::PageEditor;
use crate::features::workbench::TabView;
use crate::trf;
use crate::widgets::menu::{self, Item};
use crate::widgets::{dialogs, iconpicker, pageicon, util};

/// 块把手区宽度：内容列左边多留出来放加号与拖动把手（§14.3 把手在块左侧）。
pub const GUTTER: i32 = 48;

pub struct PageView {
    pub id: String,
    pub ws: String,
    root: gtk::Box,
    topbar: gtk::Box,
    crumbs: gtk::Box,
    save_label: gtk::Label,
    edited_label: gtk::Label,
    presence_box: gtk::Box,
    fav_btn: gtk::Button,
    comments_btn: gtk::Button,
    banner: gtk::Box,
    scroller: gtk::ScrolledWindow,
    column: gtk::Box,
    cover_box: gtk::Box,
    head: gtk::Box,
    title_view: gtk::TextView,
    props_box: gtk::Box,
    body_box: gtk::Box,
    pub data: RefCell<Value>,
    pub editor: RefCell<Option<Rc<PageEditor>>>,
    db_view: RefCell<Option<gtk::Widget>>,
    title_timer: RefCell<Option<glib::SourceId>>,
    title_dirty: Cell<bool>,
    subs: RefCell<Vec<u64>>,
    initial_state: Value,
    closed: Cell<bool>,
    me: RefCell<std::rc::Weak<PageView>>,
    _t: Tracker,
}

impl PageView {
    pub fn new(id: &str, state: &Value) -> Rc<dyn TabView> {
        let pv = Self::create(id, state);
        pv as Rc<dyn TabView>
    }

    pub fn create(id: &str, state: &Value) -> Rc<PageView> {
        let ws = ctx().active();
        let root = util::vbox(0);
        root.add_css_class("ln-page");
        let topbar = util::hbox(6);
        topbar.add_css_class("ln-topbar");
        let crumbs = util::hbox(2);
        crumbs.set_hexpand(true);
        topbar.append(&crumbs);
        let save_label = gtk::Label::new(None);
        save_label.add_css_class("ln-edited");
        topbar.append(&save_label);
        let presence_box = util::hbox(2);
        topbar.append(&presence_box);
        let edited_label = gtk::Label::new(None);
        edited_label.add_css_class("ln-edited");
        topbar.append(&edited_label);
        let share_btn = gtk::Button::with_label(&tr("page.share"));
        share_btn.add_css_class("ln-flat");
        topbar.append(&share_btn);
        let comments_btn = util::icon_button("comment", &tr("comments.title"));
        comments_btn.add_css_class("ln-flat");
        topbar.append(&comments_btn);
        let fav_btn = util::icon_button("star", &tr("page.favorite"));
        fav_btn.add_css_class("ln-flat");
        topbar.append(&fav_btn);
        let hist_btn = util::icon_button("history", &tr("page.history"));
        hist_btn.add_css_class("ln-flat");
        topbar.append(&hist_btn);
        let more_btn = util::icon_button("more", &tr("common.more"));
        more_btn.add_css_class("ln-flat");
        topbar.append(&more_btn);
        root.append(&topbar);
        let banner = util::hbox(10);
        banner.set_visible(false);
        root.append(&banner);

        let scroller = gtk::ScrolledWindow::new();
        scroller.set_vexpand(true);
        scroller.set_hscrollbar_policy(gtk::PolicyType::Never);
        let outer = util::vbox(0);
        let cover_box = util::vbox(0);
        outer.append(&cover_box);
        let column = util::vbox(0);
        column.set_halign(gtk::Align::Center);
        column.set_size_request(708 + GUTTER, -1);
        column.set_margin_bottom(240);
        outer.append(&column);
        scroller.set_child(Some(&outer));
        root.append(&scroller);

        let head = util::vbox(0);
        head.set_margin_top(80);
        head.set_margin_start(GUTTER);
        column.append(&head);
        let title_view = gtk::TextView::new();
        title_view.add_css_class("ln-page-title");
        title_view.set_wrap_mode(gtk::WrapMode::WordChar);
        title_view.set_accepts_tab(false);
        title_view.set_top_margin(4);
        title_view.set_bottom_margin(12);
        title_view.set_left_margin(2);
        title_view.buffer().set_enable_undo(false);
        let props_box = util::vbox(0);
        props_box.set_margin_start(GUTTER);
        let body_box = util::vbox(0);
        column.append(&props_box);
        column.append(&body_box);

        let pv = Rc::new(PageView {
            id: id.to_string(),
            ws,
            root,
            topbar,
            crumbs,
            save_label,
            edited_label,
            presence_box,
            fav_btn,
            comments_btn,
            banner,
            scroller,
            column,
            cover_box,
            head,
            title_view,
            props_box,
            body_box,
            data: RefCell::new(Value::Null),
            editor: RefCell::new(None),
            db_view: RefCell::new(None),
            title_timer: RefCell::new(None),
            title_dirty: Cell::new(false),
            subs: RefCell::new(Vec::new()),
            initial_state: state.clone(),
            closed: Cell::new(false),
            me: RefCell::new(std::rc::Weak::new()),
            _t: Tracker::new("page_view"),
        });
        pv.me.replace(Rc::downgrade(&pv));
        {
            let w = Rc::downgrade(&pv);
            share_btn.connect_clicked(move |_| {
                if let Some(p) = w.upgrade() {
                    p.command("share");
                }
            });
            let w = Rc::downgrade(&pv);
            hist_btn.connect_clicked(move |_| {
                if let Some(p) = w.upgrade() {
                    p.command("history");
                }
            });
            let w = Rc::downgrade(&pv);
            pv.comments_btn.connect_clicked(move |_| {
                if w.upgrade().is_some() {
                    if let Some(m) = crate::app::main() {
                        m.show_right("comments");
                    }
                }
            });
            let w = Rc::downgrade(&pv);
            pv.fav_btn.connect_clicked(move |_| {
                if let Some(p) = w.upgrade() {
                    p.command("bookmark");
                }
            });
            let w = Rc::downgrade(&pv);
            more_btn.connect_clicked(move |b| {
                if let Some(p) = w.upgrade() {
                    menu::popup_below(b, p.more_menu());
                }
            });
        }
        pv.wire_title();
        pv.subscribe();
        pv.load();
        pv
    }

    pub fn page_id(&self) -> String {
        self.id.clone()
    }

    fn weak(&self) -> std::rc::Weak<PageView> {
        self.me.borrow().clone()
    }

    pub fn page(&self) -> Value {
        self.data.borrow().get("page").cloned().unwrap_or(Value::Null)
    }

    pub fn flags(&self) -> Value {
        self.data.borrow().get("flags").cloned().unwrap_or(Value::Null)
    }

    pub fn role(&self) -> String {
        api::s(&self.data.borrow(), "role").to_string()
    }

    pub fn can_edit(&self) -> bool {
        let p = self.page();
        api::role_at_least(&self.role(), "editor") && !api::b(&self.flags(), "locked") && p.get("trashed_at").map(|v| v.is_null() || v.as_i64() == Some(0)).unwrap_or(true)
    }

    pub fn is_db(&self) -> bool {
        api::s(&self.page(), "kind") == "database"
    }

    pub fn space_id(&self) -> String {
        api::s(&self.page(), "space_id").to_string()
    }

    // ---------- 加载 ----------

    fn load(self: &Rc<Self>) {
        let w = self.weak();
        let (ws, id) = (self.ws.clone(), self.id.clone());
        glib::spawn_future_local(async move {
            let r = api::get(&ws, &format!("/api/pages/{}", api::enc(&id))).await;
            let Some(pv) = w.upgrade() else { return };
            if pv.closed.get() {
                return;
            }
            match r {
                Ok(v) => {
                    pv.data.replace(v);
                    pv.render();
                    let _ = api::post(&ws, &format!("/api/pages/{}/visit", api::enc(&id)), json!({})).await;
                }
                Err(e) => {
                    util::clear_box(&pv.body_box);
                    let msg = if e.status == 404 { tr("page.notFound") } else if e.code == "not_cached" { tr("linux.sync.not_cached") } else { e.text() };
                    pv.body_box.append(&util::empty_state("warning", &msg, ""));
                    pv.head.set_visible(false);
                }
            }
        });
    }

    /// 重新加载（历史版本恢复后、外部改动读回后）。
    pub fn reload(self: &Rc<Self>) {
        if let Some(e) = self.editor.borrow_mut().take() {
            e.close();
        }
        self.load();
    }

    fn subscribe(self: &Rc<Self>) {
        let ws = self.ws.clone();
        let id = self.id.clone();
        glib::spawn_future_local(async move {
            let _ = call("page.open", json!({"ws": ws, "page": id})).await;
        });
        let w = self.weak();
        let sub = ctx().on_msg("page", move |_, d| {
            let Some(pv) = w.upgrade() else { return };
            let Some(meta) = d.get("meta") else { return };
            if api::s(meta, "id") != pv.id {
                return;
            }
            {
                let mut data = pv.data.borrow_mut();
                if let Some(p) = data.get_mut("page") {
                    for k in ["title", "icon", "updated_at", "updated_by", "trashed_at"] {
                        if let Some(v) = meta.get(k) {
                            p[k] = v.clone();
                        }
                    }
                }
            }
            if !pv.title_view.has_focus() && !pv.title_dirty.get() {
                let t = api::s(meta, "title").to_string();
                let buf = pv.title_view.buffer();
                if buf.text(&buf.start_iter(), &buf.end_iter(), false) != t {
                    buf.set_text(&t);
                }
            }
            pv.render_topbar();
        });
        self.subs.borrow_mut().push(sub);
        let w = self.weak();
        let sub = ctx().on_msg("blocks", move |_, d| {
            let Some(pv) = w.upgrade() else { return };
            if api::s(d, "page_id") != pv.id {
                return;
            }
            let e = pv.editor.borrow().clone();
            if let Some(e) = e {
                e.apply_remote(api::arr(d, "ops"), d.get("sel_fix"));
            }
        });
        self.subs.borrow_mut().push(sub);
        let w = self.weak();
        let sub = ctx().on_msg("presence", move |_, d| {
            let Some(pv) = w.upgrade() else { return };
            if api::s(d, "page") != pv.id && api::s(d, "page_id") != pv.id {
                return;
            }
            let e = pv.editor.borrow().clone();
            if let Some(e) = e {
                e.apply_presence(d);
            }
            pv.render_presence();
        });
        self.subs.borrow_mut().push(sub);
        let w = self.weak();
        let sub = ctx().on(Topic::Side, move || {
            if let Some(pv) = w.upgrade() {
                pv.render_fav();
            }
        });
        self.subs.borrow_mut().push(sub);
    }

    // ---------- 渲染 ----------

    fn render(self: &Rc<Self>) {
        let page = self.page();
        let flags = self.flags();
        // 页面元数据进页面树（同网页版 load 里的 ws.upsert），展开到这里
        if let Ok(mut m) = serde_json::from_value::<PageMeta>(page.clone()) {
            if let Some(old) = ctx().page(&m.id) {
                m.position = if m.position.is_empty() { old.position } else { m.position };
            }
            ctx().upsert(m);
        }
        ctx().reveal_path(&self.id);
        ctx().touch_recent(&self.id);
        let sid = self.space_id();
        if let Some(cur) = ctx().current_space() {
            if cur.space.id != sid && ctx().spaces().iter().any(|s| s.space.id == sid) {
                ctx().set_space(&sid);
            }
        }
        self.render_topbar();
        self.render_banner();
        // 宽度：全宽或数据库两侧 96 边距，否则 708 居中
        let wide = api::b(&flags, "full_width") || self.is_db();
        if wide {
            self.column.set_halign(gtk::Align::Fill);
            self.column.set_size_request(-1, -1);
            self.column.set_margin_start(96 - GUTTER);
            self.column.set_margin_end(96);
        } else {
            self.column.set_halign(gtk::Align::Center);
            self.column.set_size_request(708 + GUTTER, -1);
            self.column.set_margin_start(24);
            self.column.set_margin_end(24 + GUTTER);
        }
        if self.is_db() {
            self.body_box.set_margin_start(GUTTER);
        } else {
            self.body_box.set_margin_start(0);
        }
        self.render_cover();
        self.render_head();
        self.render_props();
        self.render_body();
    }

    fn render_topbar(self: &Rc<Self>) {
        util::clear_box(&self.crumbs);
        let data = self.data.borrow().clone();
        for c in api::arr(&data, "breadcrumbs") {
            let b = gtk::Button::new();
            b.add_css_class("ln-crumb");
            let h = util::hbox(5);
            h.append(&pageicon::icon_widget_kind(api::s(c, "icon"), api::s(c, "kind"), 15));
            let t = api::s(c, "title");
            let l = gtk::Label::new(Some(if t.is_empty() { tr("common.untitled") } else { t.to_string() }.as_str()));
            util::ellipsize(&l);
            l.set_max_width_chars(20);
            h.append(&l);
            b.set_child(Some(&h));
            let id = api::s(c, "id").to_string();
            b.connect_clicked(move |_| {
                if let Some(m) = crate::app::main() {
                    m.workbench.open_page(&id, false);
                }
            });
            self.crumbs.append(&b);
            let s = gtk::Label::new(Some("/"));
            s.add_css_class("ln-faint");
            self.crumbs.append(&s);
        }
        let page = self.page();
        let cur = util::hbox(5);
        cur.add_css_class("ln-crumb");
        cur.add_css_class("cur");
        cur.append(&pageicon::icon_widget_kind(api::s(&page, "icon"), api::s(&page, "kind"), 15));
        let t = api::s(&page, "title");
        let l = gtk::Label::new(Some(if t.is_empty() { tr("common.untitled") } else { t.to_string() }.as_str()));
        util::ellipsize(&l);
        cur.append(&l);
        self.crumbs.append(&cur);
        if api::b(&self.flags(), "locked") {
            let li = icons::image("lock", 14);
            li.add_css_class("ln-faint");
            self.crumbs.append(&li);
        }
        let upd = api::i(&page, "updated_at");
        self.edited_label.set_text(&if upd > 0 { format!("{} {}", tr("page.lastEdited"), util::format_relative(upd)) } else { String::new() });
        self.render_fav();
        if let Some(m) = crate::app::main() {
            m.workbench.refresh_labels();
            m.update_title();
        }
    }

    fn render_fav(&self) {
        let fav = ctx().is_bookmarked(&self.id);
        self.fav_btn.set_child(Some(&icons::image(if fav { "star-filled" } else { "star" }, 16)));
        self.fav_btn.set_tooltip_text(Some(&tr(if fav { "page.unfavorite" } else { "page.favorite" })));
        if fav {
            self.fav_btn.add_css_class("fav");
        } else {
            self.fav_btn.remove_css_class("fav");
        }
    }

    /// 顶栏右侧的协作者头像（在线且打开同一页面的人），点击跳到对方光标（§8.3）。
    fn render_presence(&self) {
        util::clear_box(&self.presence_box);
        let Some(e) = self.editor.borrow().clone() else { return };
        for (uid, name, color, block) in e.collaborators() {
            let b = gtk::Button::new();
            let l = gtk::Label::new(Some(&name.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_default()));
            l.add_css_class("ln-avatar");
            if let Some(c) = crate::core::palette::parse(&color) {
                let css = gtk::CssProvider::new();
                css.load_from_data(&format!("label {{ background: {}; }}", crate::core::palette::to_css(&c)));
                #[allow(deprecated)]
                l.style_context().add_provider(&css, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION);
            }
            b.set_child(Some(&l));
            b.add_css_class("ln-flat");
            b.set_tooltip_text(Some(&name));
            let ew = Rc::downgrade(&e);
            b.connect_clicked(move |_| {
                if let Some(e) = ew.upgrade() {
                    e.reveal_block(&block);
                }
            });
            let _ = uid;
            self.presence_box.append(&b);
        }
    }

    fn render_banner(self: &Rc<Self>) {
        util::clear_box(&self.banner);
        let page = self.page();
        let trashed = page.get("trashed_at").and_then(Value::as_i64).unwrap_or(0) > 0;
        if !trashed {
            self.banner.set_visible(false);
            return;
        }
        self.banner.set_visible(true);
        for c in ["warning", "info"] {
            self.banner.remove_css_class(c);
        }
        self.banner.add_css_class("ln-banner");
        self.banner.add_css_class("danger");
        self.banner.set_halign(gtk::Align::Fill);
        let l = gtk::Label::new(Some(&tr("page.trashed")));
        l.set_hexpand(true);
        l.set_xalign(1.0);
        self.banner.append(&l);
        let restore = gtk::Button::with_label(&tr("page.restore"));
        let w = self.weak();
        restore.connect_clicked(move |_| {
            let Some(pv) = w.upgrade() else { return };
            let (ws, id, sid) = (pv.ws.clone(), pv.id.clone(), pv.space_id());
            glib::spawn_future_local(async move {
                match api::post(&ws, &format!("/api/pages/{}/restore", api::enc(&id)), json!({})).await {
                    Ok(_) => {
                        let _ = ctx().load_tree(&sid, true).await;
                        pv.reload();
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
        self.banner.append(&restore);
        let purge = gtk::Button::with_label(&tr("page.deleteForever"));
        purge.add_css_class("destructive-action");
        let w = self.weak();
        purge.connect_clicked(move |_| {
            let Some(pv) = w.upgrade() else { return };
            let (ws, id) = (pv.ws.clone(), pv.id.clone());
            glib::spawn_future_local(async move {
                if !dialogs::confirm(None, &tr("page.deleteForever"), &tr("trash.confirmDelete"), &tr("page.deleteForever"), true).await {
                    return;
                }
                match api::del(&ws, &format!("/api/trash/{}", api::enc(&id))).await {
                    Ok(_) => {
                        if let Some(m) = crate::app::main() {
                            m.workbench.page_removed(&id);
                        }
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
        self.banner.append(&purge);
        let sp = util::spacer();
        self.banner.append(&sp);
    }

    /// 顶部提示条（外部改动读回、冲突）。
    pub fn show_notice(&self, text: &str, kind: &str) {
        util::clear_box(&self.banner);
        for c in ["danger", "warning", "info"] {
            self.banner.remove_css_class(c);
        }
        self.banner.add_css_class("ln-banner");
        self.banner.add_css_class(kind);
        let l = gtk::Label::new(Some(text));
        l.set_hexpand(true);
        l.set_xalign(0.0);
        l.set_wrap(true);
        self.banner.append(&l);
        let x = util::icon_button("close", &tr("common.close"));
        x.add_css_class("ln-mini-btn");
        let bw = self.banner.downgrade();
        x.connect_clicked(move |_| {
            if let Some(b) = bw.upgrade() {
                b.set_visible(false);
            }
        });
        self.banner.append(&x);
        self.banner.set_visible(true);
    }

    fn render_cover(self: &Rc<Self>) {
        util::clear_box(&self.cover_box);
        let page = self.page();
        let cover = api::s(&page, "cover").to_string();
        if cover.is_empty() {
            self.head.set_margin_top(80);
            return;
        }
        self.head.set_margin_top(30);
        let area = gtk::DrawingArea::new();
        area.set_content_height(200);
        area.set_hexpand(true);
        let tex: Rc<RefCell<Option<gdk::Texture>>> = Rc::new(RefCell::new(None));
        {
            let cover = cover.clone();
            let tex = tex.clone();
            area.set_draw_func(move |_, cr, w, h| draw_cover(cr, &cover, tex.borrow().as_ref(), w as f64, h as f64));
        }
        if !cover.starts_with("gradient:") {
            let (ws, id) = (self.ws.clone(), self.id.clone());
            let aw = area.downgrade();
            glib::spawn_future_local(async move {
                if let Some(t) = crate::widgets::image::load(&ws, &cover, 1600, 1, &id).await {
                    tex.replace(Some(t));
                    if let Some(a) = aw.upgrade() {
                        a.queue_draw();
                    }
                }
            });
        }
        let ov = gtk::Overlay::new();
        ov.set_child(Some(&area));
        if self.can_edit() {
            let w = self.weak();
            let b = menu::button(&gtk::Label::new(Some(&tr("page.changeCover"))), "", move || w.upgrade().map(|p| p.cover_menu()).unwrap_or_default());
            b.add_css_class("ln-card");
            b.set_halign(gtk::Align::End);
            b.set_valign(gtk::Align::End);
            b.set_margin_end(24);
            b.set_margin_bottom(10);
            ov.add_overlay(&b);
        }
        self.cover_box.append(&ov);
    }

    fn cover_menu(self: &Rc<Self>) -> Vec<Item> {
        let mut items = Vec::new();
        for i in 1..=8 {
            let w = self.weak();
            items.push(Item::text(&format!("{} {i}", tr("page.changeCover")), "palette", move || {
                if let Some(p) = w.upgrade() {
                    p.patch(json!({"cover": format!("gradient:{i}")}));
                }
            }));
        }
        items.push(Item::separator());
        let w = self.weak();
        items.push(Item::new("editor.image", "upload", move || {
            let w = w.clone();
            glib::spawn_future_local(async move {
                let Some(path) = dialogs::open_file(None, &tr("editor.image"), &[(&tr("editor.image"), &["*.png", "*.jpg", "*.jpeg", "*.gif", "*.webp"])]).await else { return };
                let Some(p) = w.upgrade() else { return };
                match call("api.upload", json!({"ws": p.ws, "local_path": path.to_string_lossy(), "page_id": p.id})).await {
                    Ok(r) => {
                        let id = api::s(&r, "id").to_string();
                        let id = if id.is_empty() { r.get("file").map(|f| api::s(f, "id").to_string()).unwrap_or_default() } else { id };
                        p.patch(json!({"cover": format!("lemon://file/{id}")}));
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }));
        let w = self.weak();
        items.push(Item::danger("page.removeCover", "trash", move || {
            if let Some(p) = w.upgrade() {
                p.patch(json!({"cover": ""}));
            }
        }));
        items
    }

    fn render_head(self: &Rc<Self>) {
        util::clear_box(&self.head);
        self.head.set_visible(true);
        let page = self.page();
        let icon = api::s(&page, "icon").to_string();
        let can = self.can_edit();
        if !icon.is_empty() {
            let b = gtk::Button::new();
            b.add_css_class("ln-flat");
            b.set_halign(gtk::Align::Start);
            b.set_child(Some(&pageicon::icon_widget_kind(&icon, api::s(&page, "kind"), 64)));
            b.set_size_request(78, 78);
            if can {
                let w = self.weak();
                b.connect_clicked(move |b| {
                    let w = w.clone();
                    iconpicker::popup(b, true, move |v| {
                        if let Some(p) = w.upgrade() {
                            p.patch(json!({"icon": v}));
                        }
                    });
                });
            }
            self.head.append(&b);
        }
        if can {
            // 「添加图标」「添加封面」：悬停标题区才显示
            let actions = util::hbox(4);
            actions.set_margin_bottom(4);
            if icon.is_empty() {
                let b = util::button(Some("sparkle"), &tr("page.addIcon"));
                b.add_css_class("ln-head-action");
                let w = self.weak();
                b.connect_clicked(move |b| {
                    let w = w.clone();
                    iconpicker::popup(b, false, move |v| {
                        if let Some(p) = w.upgrade() {
                            p.patch(json!({"icon": v}));
                        }
                    });
                });
                actions.append(&b);
            }
            if api::s(&page, "cover").is_empty() {
                let b = util::button(Some("image"), &tr("page.addCover"));
                b.add_css_class("ln-head-action");
                let w = self.weak();
                b.connect_clicked(move |_| {
                    if let Some(p) = w.upgrade() {
                        p.patch(json!({"cover": "gradient:1"}));
                    }
                });
                actions.append(&b);
            }
            if !self.is_db() && api::s(&page, "database_id").is_empty() {
                let b = util::button(Some("tags"), &tr("linux.props.add"));
                b.add_css_class("ln-head-action");
                let w = self.weak();
                b.connect_clicked(move |b| {
                    if let Some(p) = w.upgrade() {
                        props::add_property_popup(b, &p);
                    }
                });
                actions.append(&b);
            }
            actions.set_opacity(0.0);
            let motion = gtk::EventControllerMotion::new();
            {
                let a = actions.downgrade();
                motion.connect_enter(move |_, _, _| {
                    if let Some(a) = a.upgrade() {
                        a.set_opacity(1.0);
                    }
                });
                let a = actions.downgrade();
                motion.connect_leave(move |_| {
                    if let Some(a) = a.upgrade() {
                        a.set_opacity(0.0);
                    }
                });
            }
            self.head.add_controller(motion);
            self.head.append(&actions);
        }
        let buf = self.title_view.buffer();
        let t = api::s(&page, "title").to_string();
        if buf.text(&buf.start_iter(), &buf.end_iter(), false) != t {
            buf.set_text(&t);
        }
        self.title_view.set_editable(can);
        self.title_view.set_cursor_visible(can);
        if self.title_view.parent().is_some() {
            self.title_view.unparent();
        }
        let ov = gtk::Overlay::new();
        ov.set_child(Some(&self.title_view));
        let ph = gtk::Label::new(Some(&tr("page.untitled")));
        ph.add_css_class("ln-page-title");
        ph.set_opacity(0.35);
        ph.set_xalign(0.0);
        ph.set_valign(gtk::Align::Start);
        ph.set_margin_start(2);
        ph.set_margin_top(4);
        ph.set_can_target(false);
        ph.set_visible(t.is_empty());
        ov.add_overlay(&ph);
        let phw = ph.downgrade();
        buf.connect_changed(move |b| {
            if let Some(p) = phw.upgrade() {
                p.set_visible(b.char_count() == 0);
            }
        });
        self.head.append(&ov);
        {
            let tv = self.title_view.clone();
            glib::idle_add_local_once(move || crate::features::editor::text::revalidate(&tv));
        }
        if t.is_empty() && can && api::arr(&self.data.borrow(), "blocks").is_empty() {
            let tv = self.title_view.clone();
            glib::idle_add_local_once(move || {
                tv.grab_focus();
            });
        }
    }

    fn wire_title(self: &Rc<Self>) {
        let buf = self.title_view.buffer();
        let w = self.weak();
        buf.connect_changed(move |b| {
            let Some(pv) = w.upgrade() else { return };
            let text = b.text(&b.start_iter(), &b.end_iter(), false).to_string();
            // 标题里不允许换行（粘贴进来的换行换成空格）
            if text.contains('\n') {
                let t = text.replace('\n', " ");
                let pv2 = pv.clone();
                glib::idle_add_local_once(move || pv2.title_view.buffer().set_text(&t));
                return;
            }
            if text == api::s(&pv.page(), "title") {
                return;
            }
            pv.title_dirty.set(true);
            if let Some(t) = pv.title_timer.borrow_mut().take() {
                t.remove();
            }
            let w2 = Rc::downgrade(&pv);
            let id = glib::timeout_add_local_once(std::time::Duration::from_millis(500), move || {
                if let Some(pv) = w2.upgrade() {
                    pv.title_timer.replace(None);
                    pv.save_title();
                }
            });
            pv.title_timer.replace(Some(id));
        });
        let key = gtk::EventControllerKey::new();
        let w = self.weak();
        key.connect_key_pressed(move |_, k, _, _| {
            if matches!(k, gdk::Key::Return | gdk::Key::KP_Enter | gdk::Key::Down) {
                if let Some(pv) = w.upgrade() {
                    let e = pv.editor.borrow().clone();
                    if let Some(e) = e {
                        e.focus_start();
                    }
                }
                return glib::Propagation::Stop;
            }
            glib::Propagation::Proceed
        });
        self.title_view.add_controller(key);
        let focus = gtk::EventControllerFocus::new();
        let w = self.weak();
        focus.connect_leave(move |_| {
            if let Some(pv) = w.upgrade() {
                pv.save_title();
            }
        });
        self.title_view.add_controller(focus);
    }

    fn save_title(self: &Rc<Self>) {
        if let Some(t) = self.title_timer.borrow_mut().take() {
            t.remove();
        }
        let buf = self.title_view.buffer();
        let text = buf.text(&buf.start_iter(), &buf.end_iter(), false).to_string();
        if text == api::s(&self.page(), "title") {
            self.title_dirty.set(false);
            return;
        }
        let w = self.weak();
        let (ws, id) = (self.ws.clone(), self.id.clone());
        glib::spawn_future_local(async move {
            match api::patch(&ws, &format!("/api/pages/{}", api::enc(&id)), json!({"title": text})).await {
                Ok(r) => {
                    let Some(pv) = w.upgrade() else { return };
                    pv.title_dirty.set(false);
                    if let Some(p) = r.get("page") {
                        pv.data.borrow_mut()["page"]["title"] = p.get("title").cloned().unwrap_or(json!(text));
                        if let Some(mut m) = ctx().page(&id) {
                            m.title = api::s(p, "title").to_string();
                            ctx().upsert(m);
                        }
                    }
                    pv.render_topbar();
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    fn render_props(self: &Rc<Self>) {
        util::clear_box(&self.props_box);
        let page = self.page();
        let dbid = api::s(&page, "database_id").to_string();
        if !dbid.is_empty() {
            let w = crate::features::database::row_props(&self.ws, &dbid, &self.id, self.can_edit());
            self.props_box.append(&w);
        } else if !self.is_db() {
            let p = props::PropsPanel::build(self);
            self.props_box.append(&p);
        }
    }

    fn render_body(self: &Rc<Self>) {
        if let Some(e) = self.editor.borrow_mut().take() {
            e.close();
            if let Some(p) = e.findbar.parent().and_downcast::<gtk::Box>() {
                p.remove(&e.findbar);
            }
        }
        util::clear_box(&self.body_box);
        self.db_view.replace(None);
        let page = self.page();
        let editable = self.can_edit();
        if self.is_db() {
            let v = crate::features::database::database_view(&self.ws, &self.id, editable, true);
            self.body_box.append(&v);
            self.db_view.replace(Some(v));
            return;
        }
        let blocks: Vec<Value> = api::arr(&self.data.borrow(), "blocks").to_vec();
        let flags = self.flags();
        let ed = PageEditor::new(&self.ws, &self.id, &api::s(&page, "space_id").to_string(), &blocks, editable, &self.scroller, &flags);
        {
            let lw = self.save_label.downgrade();
            ed.connect_save_state(move |s| {
                if let Some(l) = lw.upgrade() {
                    l.set_text(&match s {
                        "saving" => tr("common.loading"),
                        "error" => tr("linux.page.save_failed"),
                        "offline" => tr("linux.sync.offline_saved"),
                        _ => String::new(),
                    });
                    if s == "error" {
                        l.add_css_class("ln-danger");
                    } else {
                        l.remove_css_class("ln-danger");
                    }
                }
            });
        }
        {
            let w = self.weak();
            ed.connect_changed(move || {
                if let Some(pv) = w.upgrade() {
                    if let Some(m) = crate::app::main() {
                        if m.right_visible() && m.workbench.active_page().map(|p| p.id == pv.id).unwrap_or(false) {
                            m.right.refresh_soon();
                        }
                    }
                }
            });
        }
        self.body_box.append(&ed.root);
        // 查找栏放在滚动区上方（不随页面滚动）
        if let Some(sc_parent) = self.scroller.parent().and_downcast::<gtk::Box>() {
            if ed.findbar.parent().is_none() {
                sc_parent.insert_child_after(&ed.findbar, Some(&self.banner));
            }
        }
        ed.restore_state(&self.initial_state);
        self.editor.replace(Some(ed));
        self.render_presence();
    }

    /// PATCH 页面（标题、图标、封面、开关），成功后刷新相应部分。
    pub fn patch(self: &Rc<Self>, body: Value) {
        let w = self.weak();
        let (ws, id) = (self.ws.clone(), self.id.clone());
        glib::spawn_future_local(async move {
            match api::patch(&ws, &format!("/api/pages/{}", api::enc(&id)), body).await {
                Ok(r) => {
                    let Some(pv) = w.upgrade() else { return };
                    let flags_changed = r.get("flags").map(|f| *f != pv.flags()).unwrap_or(false);
                    {
                        let mut d = pv.data.borrow_mut();
                        if let Some(p) = r.get("page") {
                            d["page"] = p.clone();
                        }
                        if let Some(f) = r.get("flags") {
                            d["flags"] = f.clone();
                        }
                    }
                    if let Some(p) = r.get("page") {
                        if let Some(mut m) = ctx().page(&id) {
                            m.title = api::s(p, "title").to_string();
                            m.icon = Some(api::s(p, "icon").to_string());
                            ctx().upsert(m);
                        }
                    }
                    if flags_changed {
                        pv.render();
                    } else {
                        pv.render_topbar();
                        pv.render_cover();
                        pv.render_head();
                    }
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    fn set_flag(self: &Rc<Self>, k: &str, v: Value) {
        let mut f = self.flags();
        if !f.is_object() {
            f = json!({});
        }
        f[k] = v;
        self.patch(json!({"flags": f}));
    }

    fn more_menu(self: &Rc<Self>) -> Vec<Item> {
        let f = self.flags();
        let mut items = Vec::new();
        let full = api::b(&f, "full_width");
        let small = api::b(&f, "small_text");
        let font = api::s(&f, "font").to_string();
        let w = self.weak();
        items.push(Item::check("page.fullWidth", "full-width", full, move || {
            if let Some(p) = w.upgrade() {
                p.set_flag("full_width", json!(!full));
            }
        }));
        let w = self.weak();
        items.push(Item::check("page.smallText", "small-text", small, move || {
            if let Some(p) = w.upgrade() {
                p.set_flag("small_text", json!(!small));
            }
        }));
        items.push(Item::heading("page.font"));
        for (v, k) in [("default", "page.fontDefault"), ("serif", "page.fontSerif"), ("mono", "page.fontMono")] {
            let on = font == v || (font.is_empty() && v == "default");
            let w = self.weak();
            items.push(Item::check(k, "font", on, move || {
                if let Some(p) = w.upgrade() {
                    p.set_flag("font", json!(v));
                }
            }));
        }
        items.push(Item::separator());
        let locked = api::b(&f, "locked");
        let w = self.weak();
        items.push(
            Item::new(if locked { "page.unlock" } else { "page.lock" }, if locked { "unlock" } else { "lock" }, move || {
                if let Some(p) = w.upgrade() {
                    p.set_flag("locked", json!(!locked));
                }
            })
            .disabled(!api::role_at_least(&self.role(), "editor")),
        );
        for (cmd, key, icon) in [("history", "page.history", "history"), ("add_to_chat", "editor.addToChat", "assistant"), ("copy_link", "page.copyLink", "link"), ("export", "io.export", "download"), ("import_here", "io.import", "upload"), ("insert_template", "linux.templates.insert", "template")] {
            let w = self.weak();
            items.push(Item::new(key, icon, move || {
                if let Some(p) = w.upgrade() {
                    p.command(cmd);
                }
            }));
        }
        if ctx().active_ws().map(|w| w.is_vault() || !w.folder.is_empty()).unwrap_or(false) {
            for (cmd, key, icon) in [("reveal_file", "linux.cmd.reveal", "folder"), ("open_external", "linux.cmd.open_external", "external-link")] {
                let w = self.weak();
                items.push(Item::new(key, icon, move || {
                    if let Some(p) = w.upgrade() {
                        p.command(cmd);
                    }
                }));
            }
        }
        let w = self.weak();
        items.push(Item::new("linux.page.word_count", "info", move || {
            if w.upgrade().is_some() {
                if let Some(m) = crate::app::main() {
                    m.show_right("info");
                }
            }
        }));
        if self.can_edit() {
            items.push(Item::separator());
            let w = self.weak();
            items.push(Item::new("page.duplicate", "duplicate", move || {
                if let Some(p) = w.upgrade() {
                    p.command("duplicate_page");
                }
            }));
            let w = self.weak();
            items.push(Item::new("page.moveTo", "move", move || {
                if let Some(p) = w.upgrade() {
                    move_to_dialog(&p.id);
                }
            }));
            let w = self.weak();
            items.push(Item::danger("page.moveToTrash", "trash", move || {
                if let Some(p) = w.upgrade() {
                    p.command("trash_page");
                }
            }));
        }
        items
    }

    /// 页面命令（命令面板、菜单、快捷键）。
    pub fn command(self: &Rc<Self>, id: &str) {
        let pid = self.id.clone();
        match id {
            "bookmark" => {
                let on = !ctx().is_bookmarked(&pid);
                glib::spawn_future_local(async move {
                    if let Err(e) = ctx().set_bookmark(&pid, on).await {
                        util::toast_error(&e.text());
                    }
                });
            }
            "history" => {
                let w = self.weak();
                crate::features::settings::history_dialog(&self.ws, &pid, self.can_edit(), move || {
                    if let Some(p) = w.upgrade() {
                        p.reload();
                    }
                });
            }
            "share" => crate::features::settings::share_dialog(&self.ws, &pid, &api::s(&self.page(), "title").to_string(), &self.role()),
            "export" => crate::features::io::export_dialog(&pid, !api::arr(&self.data.borrow(), "children").is_empty()),
            "import_here" => crate::features::io::import_dialog(Some(pid)),
            "copy_link" => {
                util::copy_text(&page_link(&pid));
                util::toast_info(&tr("common.copied"));
            }
            "add_to_chat" => {
                let p = self.page();
                crate::features::agent::add_ref(json!({"kind": if self.is_db() { "database" } else { "page" }, "id": pid, "title": api::s(&p, "title"), "icon": api::s(&p, "icon")}));
                if let Some(m) = crate::app::main() {
                    m.show_agent();
                }
            }
            "duplicate_page" => {
                glib::spawn_future_local(async move {
                    match ctx().duplicate_page(&pid).await {
                        Ok(m) => {
                            if let Some(w) = crate::app::main() {
                                w.workbench.open_page(&m.id, false);
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            }
            "trash_page" => {
                if let Some(m) = ctx().page(&pid) {
                    crate::features::sidebar::trash_with_confirm(&m);
                }
            }
            "full_width" => {
                let v = !api::b(&self.flags(), "full_width");
                self.set_flag("full_width", json!(v));
            }
            "lock_page" => {
                let v = !api::b(&self.flags(), "locked");
                self.set_flag("locked", json!(v));
            }
            "reveal_file" => reveal(&pid),
            "open_external" => {
                let ws = self.ws.clone();
                glib::spawn_future_local(async move {
                    if let Err(e) = call("ws.open_external", json!({"ws": ws, "page_id": pid})).await {
                        util::toast_error(&e.text());
                    }
                });
            }
            "insert_template" => crate::features::obsidian::templates::insert_dialog(),
            "find" | "replace" => {
                if let Some(e) = self.editor.borrow().clone() {
                    e.find(id == "replace");
                }
            }
            _ => {}
        }
    }

    pub fn reveal_block(&self, block: &str) {
        if let Some(e) = self.editor.borrow().clone() {
            e.reveal_block(block);
        }
    }

    /// 滚到页面的某个比例处（0 顶部，1 底部）；自测截图用。
    pub fn scroll_fraction(&self, f: f64) {
        let adj = self.scroller.vadjustment();
        let max = (adj.upper() - adj.page_size()).max(0.0);
        adj.set_value(max * f.clamp(0.0, 1.0));
    }

    /// 外部编辑器改了这个页面的文件：已读回，重新加载并提示（§4.2 `ws.external_change`）。
    pub fn on_external_change(self: &Rc<Self>) {
        let dirty = self.editor.borrow().as_ref().map(|e| e.dirty()).unwrap_or(false);
        self.reload();
        self.show_notice(&tr(if dirty { "linux.page.conflict_reloaded" } else { "linux.page.external_reloaded" }), if dirty { "warning" } else { "info" });
    }
}

impl TabView for PageView {
    fn widget(&self) -> gtk::Widget {
        self.root.clone().upcast()
    }

    fn title(&self) -> String {
        let t = api::s(&self.page(), "title").to_string();
        if t.is_empty() {
            ctx().page(&self.id).map(|p| p.title).filter(|s| !s.is_empty()).unwrap_or_else(|| tr("common.untitled"))
        } else {
            t
        }
    }

    fn icon(&self) -> String {
        let p = self.page();
        let i = api::s(&p, "icon").to_string();
        if !i.is_empty() {
            return i;
        }
        if api::s(&p, "kind") == "database" {
            "database".into()
        } else {
            "page".into()
        }
    }

    fn state(&self) -> Value {
        let mut st = json!({"scroll": self.scroller.vadjustment().value()});
        if let Some(e) = self.editor.borrow().as_ref() {
            st["sel"] = e.state();
        }
        st
    }

    fn focus(&self) {
        if let Some(e) = self.editor.borrow().as_ref() {
            e.focus_current();
        }
    }

    fn close(&self) {
        if self.closed.replace(true) {
            return;
        }
        if self.title_dirty.get() {
            if let Some(pv) = self.me.borrow().upgrade() {
                pv.save_title();
            }
        }
        if let Some(e) = self.editor.borrow_mut().take() {
            e.close();
        }
        if let Some(v) = self.db_view.borrow_mut().take() {
            crate::features::database::dispose(&v);
        }
        for id in self.subs.borrow_mut().drain(..) {
            ctx().off(id);
        }
        let (ws, id) = (self.ws.clone(), self.id.clone());
        glib::spawn_future_local(async move {
            let _ = call("page.close", json!({"ws": ws, "page": id})).await;
        });
        crate::widgets::image::release_owner(&self.id);
        util::clear_box(&self.body_box);
        util::clear_box(&self.props_box);
        util::clear_box(&self.cover_box);
    }

    fn page(&self) -> Option<Rc<PageView>> {
        self.me.borrow().upgrade()
    }

    fn reload(&self) {
        if let Some(pv) = self.me.borrow().upgrade() {
            pv.reload();
        }
    }

    fn external_change(&self, pages: &[String]) {
        if pages.iter().any(|p| *p == self.id) {
            if let Some(pv) = self.me.borrow().upgrade() {
                pv.on_external_change();
            }
        }
    }

    fn shortcut(&self, name: &str) -> bool {
        match name {
            "find" | "replace" => {
                if let Some(e) = self.editor.borrow().clone() {
                    e.find(name == "replace");
                    return true;
                }
                false
            }
            _ => false,
        }
    }
}

/// 画封面：渐变（与网页版 8 种渐变一致）或图片（铺满居中裁剪）。
fn draw_cover(cr: &gtk::cairo::Context, cover: &str, tex: Option<&gdk::Texture>, w: f64, h: f64) {
    if let Some(n) = cover.strip_prefix("gradient:") {
        let grads: [(&str, &str, f64); 8] = [("#f6d365", "#fda085", 120.0), ("#a1c4fd", "#c2e9fb", 120.0), ("#d4fc79", "#96e6a1", 120.0), ("#e0c3fc", "#8ec5fc", 120.0), ("#fbc2eb", "#a6c1ee", 120.0), ("#434343", "#000000", 135.0), ("#89f7fe", "#66a6ff", 120.0), ("#fdfbfb", "#ebedee", 120.0)];
        let i = n.parse::<usize>().unwrap_or(1).max(1);
        let (a, b, deg) = grads[(i - 1) % grads.len()];
        // CSS 的角度：0deg 向上，顺时针
        let rad = (deg - 90.0f64).to_radians();
        let (dx, dy) = (rad.cos(), rad.sin());
        let half = (w * dx.abs() + h * dy.abs()) / 2.0;
        let (cx, cy) = (w / 2.0, h / 2.0);
        let g = gtk::cairo::LinearGradient::new(cx - dx * half, cy - dy * half, cx + dx * half, cy + dy * half);
        let ca = crate::core::palette::parse(a).unwrap_or(gdk::RGBA::WHITE);
        let cb = crate::core::palette::parse(b).unwrap_or(gdk::RGBA::WHITE);
        g.add_color_stop_rgb(0.0, ca.red() as f64, ca.green() as f64, ca.blue() as f64);
        g.add_color_stop_rgb(1.0, cb.red() as f64, cb.green() as f64, cb.blue() as f64);
        let _ = cr.set_source(&g);
        cr.rectangle(0.0, 0.0, w, h);
        let _ = cr.fill();
        return;
    }
    let bg = crate::core::palette::color("bg-sunken");
    cr.set_source_rgba(bg.red() as f64, bg.green() as f64, bg.blue() as f64, 1.0);
    cr.rectangle(0.0, 0.0, w, h);
    let _ = cr.fill();
    let Some(t) = tex else { return };
    let (tw, th) = (t.width() as f64, t.height() as f64);
    if tw <= 0.0 || th <= 0.0 {
        return;
    }
    let s = (w / tw).max(h / th);
    let _ = cr.save();
    cr.rectangle(0.0, 0.0, w, h);
    cr.clip();
    cr.translate((w - tw * s) / 2.0, (h - th * s) / 2.0);
    cr.scale(s, s);
    let snap_surface = texture_surface(t);
    if let Some(surf) = snap_surface {
        let _ = cr.set_source_surface(&surf, 0.0, 0.0);
        let _ = cr.paint();
    }
    let _ = cr.restore();
}

/// 纹理 → cairo 位图（封面、图片块用 cairo 画时）。
pub fn texture_surface(t: &gdk::Texture) -> Option<gtk::cairo::ImageSurface> {
    let (w, h) = (t.width(), t.height());
    let mut surf = gtk::cairo::ImageSurface::create(gtk::cairo::Format::ARgb32, w, h).ok()?;
    let stride = surf.stride() as usize;
    {
        let mut data = surf.data().ok()?;
        t.download(&mut data, stride);
    }
    surf.mark_dirty();
    Some(surf)
}

// ---------- 页面相关的公共操作 ----------

/// 页面链接（复制链接）：本地仓库与云端工作区都用 `lemon://page/<id>`，粘贴进正文就是页面链接。
pub fn page_link(id: &str) -> String {
    if let Some(w) = ctx().active_ws() {
        if !w.is_vault() && !w.url.is_empty() {
            return format!("{}/p/{}", w.url.trim_end_matches('/'), id);
        }
    }
    format!("lemon://page/{id}")
}

/// 新建页面：当前页面的子页面（仓库设置 new_note_location = current，Notion 式）或空间根。
pub fn new_page_here(root: bool) {
    let parent = if root {
        String::new()
    } else {
        crate::app::main().and_then(|m| m.workbench.active_page()).filter(|p| p.can_edit() && !p.is_db()).map(|p| p.id.clone()).unwrap_or_default()
    };
    glib::spawn_future_local(async move {
        match ctx().create_page("", &parent, "", "", "").await {
            Ok(m) => {
                if let Some(w) = crate::app::main() {
                    w.workbench.open_page(&m.id, false);
                }
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

pub fn new_database_here() {
    let ws = ctx().active();
    let Some(sp) = ctx().current_space() else { return };
    glib::spawn_future_local(async move {
        match api::post(&ws, "/api/databases", json!({"space_id": sp.space.id, "title": ""})).await {
            Ok(r) => {
                if let Ok(m) = serde_json::from_value::<PageMeta>(r.get("page").cloned().unwrap_or(Value::Null)) {
                    let id = m.id.clone();
                    ctx().upsert(m);
                    if let Some(w) = crate::app::main() {
                        w.workbench.open_page(&id, false);
                    }
                }
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

/// 在右侧分屏打开。
pub fn open_split(id: &str) {
    if let Some(m) = crate::app::main() {
        m.workbench.split_active(false);
        m.workbench.open_page(id, false);
    }
}

/// 在文件管理器里显示页面文件。
pub fn reveal(id: &str) {
    let ws = ctx().active();
    let id = id.to_string();
    glib::spawn_future_local(async move {
        if let Err(e) = call("ws.reveal", json!({"ws": ws, "page_id": id})).await {
            util::toast_error(&e.text());
        }
    });
}

/// 移动到：选一个目标页面（或空间根）。
pub fn move_to_dialog(id: &str) {
    let id = id.to_string();
    glib::spawn_future_local(async move {
        let Some(target) = crate::features::obsidian::switcher::pick_page(&tr("page.moveTo"), true).await else { return };
        let c = ctx();
        let Some(sp) = c.current_space() else { return };
        let (space, parent) = match target.as_str() {
            "" => (sp.space.id.clone(), String::new()),
            t => (c.page(t).map(|p| p.space_id).unwrap_or(sp.space.id.clone()), t.to_string()),
        };
        if parent == id {
            return;
        }
        match c.move_page(&id, &space, &parent, "", false).await {
            Ok(_) => util::toast_info(&trf!("linux.page.moved", title = c.page(&parent).map(|p| p.title).unwrap_or_else(|| tr("io.spaceRoot")))),
            Err(e) => util::toast_error(&e.text()),
        }
    });
}
