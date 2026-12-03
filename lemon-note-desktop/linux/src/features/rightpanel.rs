//! 右侧面板（docs/desktop.md §13.3）：针对当前标签的页面，分页切换
//! 大纲 / 反向链接（含未链接提及）/ 出链 / 标签 / 局部图谱 / 评论 / 页面信息。
//!
//! - 只在面板可见时请求数据；面板收起或切到别的页面时清空内容、释放旧数据（§14.8）。
//! - 反向链接、出链、标签：`GET /api/links/{页面}`、`GET /api/tags?space=`（模块 B 的链接索引接口）。
//! - 评论：同网页版 CommentsPanel.vue（段落批注与页面讨论、回复、编辑、删除、解决 / 重新打开、显示已解决），
//!   新建批注后给正文打标记（编辑器 apply_comment），删线程去标记，点线程滚到批注位置。
//! - 编辑时 `refresh_soon` 300 ms 防抖，只重画大纲与页面信息（不重新请求接口）。

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::api;
use crate::core::ctx::ctx;
use crate::core::{icons, tr};
use crate::features::page::PageView;
use crate::trf;
use crate::widgets::menu::{self, Item};
use crate::widgets::{dialogs, pageicon, util};

const TABS: &[(&str, &str, &str)] = &[
    ("outline", "toc", "linux.right.outline"),
    ("backlinks", "link", "linux.right.backlinks"),
    ("outgoing", "arrow-up-right", "linux.right.outgoing"),
    ("tags", "tags", "linux.right.tags"),
    ("local_graph", "graph", "linux.right.local_graph"),
    ("comments", "comment", "comments.title"),
    ("info", "info", "linux.right.info"),
];

/// 评论草稿（编辑器里选中文字点「评论」）。
#[derive(Clone, Debug)]
struct Draft {
    page: String,
    block_id: String,
    quote: String,
}

pub struct RightPanel {
    pub root: gtk::Box,
    cur: RefCell<String>,
    buttons: RefCell<Vec<(String, gtk::ToggleButton)>>,
    title: gtk::Label,
    content: gtk::Box,
    /// 当前内容对应的 (分页, 页面)；不同才重新请求
    loaded: RefCell<(String, String)>,
    timer: RefCell<Option<glib::SourceId>>,
    draft: RefCell<Option<Draft>>,
    comments: RefCell<Option<Rc<Comments>>>,
    /// 大纲行（块 id → 按钮），高亮当前标题用
    outline_rows: RefCell<Vec<(String, gtk::Button)>>,
    subs: RefCell<Vec<u64>>,
    me: RefCell<std::rc::Weak<RightPanel>>,
}

impl RightPanel {
    pub fn new() -> Rc<Self> {
        let root = util::vbox(0);
        root.add_css_class("ln-right");
        root.set_size_request(260, -1);
        let tabs = util::hbox(2);
        tabs.add_css_class("ln-right-tabs");
        tabs.set_margin_top(8);
        tabs.set_margin_bottom(4);
        tabs.set_margin_start(8);
        tabs.set_margin_end(8);
        root.append(&tabs);
        let head = util::hbox(4);
        head.set_margin_start(12);
        head.set_margin_end(8);
        let title = gtk::Label::new(None);
        title.add_css_class("ln-section-title");
        title.set_xalign(0.0);
        title.set_hexpand(true);
        head.append(&title);
        let reload = util::icon_button("refresh", &tr("linux.right.reload"));
        reload.add_css_class("ln-mini-btn");
        head.append(&reload);
        root.append(&head);
        let content = util::vbox(0);
        content.set_vexpand(true);
        root.append(&content);
        let rp = Rc::new(RightPanel {
            root,
            cur: RefCell::new("outline".into()),
            buttons: RefCell::new(Vec::new()),
            title,
            content,
            loaded: RefCell::new((String::new(), String::new())),
            timer: RefCell::new(None),
            draft: RefCell::new(None),
            comments: RefCell::new(None),
            outline_rows: RefCell::new(Vec::new()),
            subs: RefCell::new(Vec::new()),
            me: RefCell::new(std::rc::Weak::new()),
        });
        rp.me.replace(Rc::downgrade(&rp));
        let mut first: Option<gtk::ToggleButton> = None;
        for (id, icon, key) in TABS {
            let b = gtk::ToggleButton::new();
            b.set_child(Some(&icons::image(icon, 16)));
            b.set_tooltip_text(Some(&tr(key)));
            if let Some(f) = &first {
                b.set_group(Some(f));
            } else {
                first = Some(b.clone());
            }
            let w = Rc::downgrade(&rp);
            let tid = id.to_string();
            b.connect_toggled(move |b| {
                if b.is_active() {
                    if let Some(rp) = w.upgrade() {
                        if *rp.cur.borrow() != tid {
                            rp.cur.replace(tid.clone());
                            rp.refresh();
                        }
                    }
                }
            });
            tabs.append(&b);
            rp.buttons.borrow_mut().push((id.to_string(), b));
        }
        {
            let w = Rc::downgrade(&rp);
            reload.connect_clicked(move |_| {
                if let Some(rp) = w.upgrade() {
                    rp.loaded.replace((String::new(), String::new()));
                    rp.refresh();
                }
            });
        }
        // 面板收起：清空内容，释放数据
        {
            let w = Rc::downgrade(&rp);
            rp.root.connect_notify_local(Some("visible"), move |r, _| {
                if let Some(rp) = w.upgrade() {
                    if r.is_visible() {
                        rp.refresh();
                    } else {
                        rp.clear();
                    }
                }
            });
        }
        // 评论有变化（别人回复、解决）：当前页面的评论页刷新
        {
            let w = Rc::downgrade(&rp);
            let id = ctx().on_msg("comments", move |_, d| {
                let Some(rp) = w.upgrade() else { return };
                let c = rp.comments.borrow().clone();
                if let Some(c) = c {
                    if api::s(d, "page_id") == c.page {
                        c.load();
                    }
                }
            });
            rp.subs.borrow_mut().push(id);
        }
        rp.sync_buttons();
        rp
    }

    fn weak(&self) -> std::rc::Weak<RightPanel> {
        self.me.borrow().clone()
    }

    pub fn select(&self, tab: &str) {
        let tab = if TABS.iter().any(|(t, _, _)| *t == tab) { tab } else { "outline" };
        self.cur.replace(tab.to_string());
        self.sync_buttons();
    }

    fn sync_buttons(&self) {
        let cur = self.cur.borrow().clone();
        for (id, b) in self.buttons.borrow().iter() {
            if *id == cur && !b.is_active() {
                b.set_active(true);
            }
        }
        let key = TABS.iter().find(|(t, _, _)| *t == cur).map(|(_, _, k)| *k).unwrap_or("linux.right.outline");
        self.title.set_text(&tr(key));
    }

    pub fn current(&self) -> String {
        self.cur.borrow().clone()
    }

    fn clear(&self) {
        util::clear_box(&self.content);
        self.outline_rows.borrow_mut().clear();
        if let Some(c) = self.comments.borrow_mut().take() {
            c.dispose();
        }
        self.loaded.replace((String::new(), String::new()));
    }

    fn active_page() -> Option<Rc<PageView>> {
        crate::app::main().and_then(|m| m.workbench.active_page())
    }

    /// 编辑中防抖刷新（300 ms）：只重画大纲与页面信息，不重新请求接口。
    pub fn refresh_soon(&self) {
        if !self.root.is_visible() {
            return;
        }
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
        let w = self.weak();
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(300), move || {
            if let Some(rp) = w.upgrade() {
                rp.timer.replace(None);
                let cur = rp.cur.borrow().clone();
                if matches!(cur.as_str(), "outline" | "info") {
                    rp.loaded.replace((String::new(), String::new()));
                    rp.refresh();
                }
            }
        });
        self.timer.replace(Some(id));
    }

    /// 按当前分页与当前页面重建内容（分页与页面都没变时只更新大纲高亮）。
    pub fn refresh(&self) {
        self.sync_buttons();
        if !self.root.is_visible() {
            return;
        }
        let tab = self.cur.borrow().clone();
        let page = Self::active_page();
        let pid = page.as_ref().map(|p| p.id.clone()).unwrap_or_default();
        if *self.loaded.borrow() == (tab.clone(), pid.clone()) && tab != "outline" && tab != "info" {
            return;
        }
        if *self.loaded.borrow() == (tab.clone(), pid.clone()) && tab == "outline" {
            self.highlight_outline();
            return;
        }
        self.clear();
        self.loaded.replace((tab.clone(), pid.clone()));
        let Some(pv) = page else {
            if tab == "tags" {
                self.build_tags(None);
            } else {
                self.content.append(&util::empty_state("page", &tr("linux.right.no_page"), ""));
            }
            return;
        };
        match tab.as_str() {
            "outline" => self.build_outline(&pv),
            "backlinks" => self.build_links(&pv, true),
            "outgoing" => self.build_links(&pv, false),
            "tags" => self.build_tags(Some(&pv)),
            "local_graph" => {
                let g = crate::features::graph::local_graph(&pv.id);
                g.set_vexpand(true);
                self.content.append(&g);
            }
            "comments" => self.build_comments(&pv),
            _ => self.build_info(&pv),
        }
    }

    fn scroller(&self) -> gtk::Box {
        let sw = gtk::ScrolledWindow::new();
        sw.set_hscrollbar_policy(gtk::PolicyType::Never);
        sw.set_vexpand(true);
        let bx = util::vbox(2);
        bx.set_margin_start(8);
        bx.set_margin_end(8);
        bx.set_margin_bottom(12);
        sw.set_child(Some(&bx));
        self.content.append(&sw);
        bx
    }

    // ---------- 大纲 ----------

    fn build_outline(&self, pv: &Rc<PageView>) {
        let editor = pv.editor.borrow().clone();
        let Some(ed) = editor else {
            self.content.append(&util::empty_state("toc", &tr("linux.right.no_outline"), ""));
            return;
        };
        let items = ed.outline();
        if items.is_empty() {
            self.content.append(&util::empty_state("toc", &tr("linux.right.no_outline"), ""));
            return;
        }
        let bx = self.scroller();
        let min = items.iter().map(|(l, _, _)| *l).min().unwrap_or(1);
        let mut rows = Vec::new();
        for (level, text, id) in items {
            let b = gtk::Button::new();
            b.add_css_class("ln-outline-item");
            let l = gtk::Label::new(Some(if text.is_empty() { tr("common.untitled") } else { text.clone() }.as_str()));
            l.set_xalign(0.0);
            util::ellipsize(&l);
            b.set_child(Some(&l));
            b.set_margin_start(((level.saturating_sub(min)) as i32) * 14);
            let pw = Rc::downgrade(pv);
            let bid = id.clone();
            b.connect_clicked(move |_| {
                if let Some(pv) = pw.upgrade() {
                    pv.reveal_block(&bid);
                }
            });
            // 收藏标题块（§13.4）
            {
                let pid = pv.id.clone();
                let (bid, text) = (id.clone(), text.clone());
                menu::attach_context(&b, move || {
                    let (pid, bid, text) = (pid.clone(), bid.clone(), text.clone());
                    vec![Item::new("linux.bookmarks.add", "star", move || crate::features::obsidian::bookmarks::add_heading(&pid, &bid, &text))]
                });
            }
            bx.append(&b);
            rows.push((id, b));
        }
        self.outline_rows.replace(rows);
        self.highlight_outline();
    }

    /// 当前光标所在的标题高亮（光标不在标题上时高亮它前面最近的标题：按大纲顺序找不到就不高亮）。
    fn highlight_outline(&self) {
        let cur = Self::active_page().and_then(|p| p.editor.borrow().as_ref().and_then(|e| e.current_block_id()));
        for (id, b) in self.outline_rows.borrow().iter() {
            if Some(id) == cur.as_ref() {
                b.add_css_class("current");
            } else {
                b.remove_css_class("current");
            }
        }
    }

    // ---------- 反向链接 / 出链 ----------

    fn build_links(&self, pv: &Rc<PageView>, back: bool) {
        let bx = self.scroller();
        bx.append(&util::spinner());
        let (ws, id) = (pv.ws.clone(), pv.id.clone());
        let bw = bx.downgrade();
        let w = self.weak();
        glib::spawn_future_local(async move {
            let r = api::get(&ws, &format!("/api/links/{}", api::enc(&id))).await;
            let (Some(bx), Some(rp)) = (bw.upgrade(), w.upgrade()) else { return };
            if *rp.loaded.borrow() != (if back { "backlinks" } else { "outgoing" }.to_string(), id.clone()) {
                return;
            }
            util::clear_box(&bx);
            match r {
                Ok(v) => {
                    if back {
                        fill_backlinks(&bx, &v, &id);
                    } else {
                        fill_outgoing(&bx, &v);
                    }
                }
                Err(e) => {
                    let msg = if e.status == 404 && e.code != "not_found" { tr("linux.right.links_unavailable") } else { e.text() };
                    bx.append(&util::message_box("error", &msg));
                }
            }
        });
    }

    // ---------- 标签 ----------

    fn build_tags(&self, pv: Option<&Rc<PageView>>) {
        let bx = self.scroller();
        let ws = ctx().active();
        let space = pv.map(|p| p.space_id()).or_else(|| ctx().current_space().map(|s| s.space.id)).unwrap_or_default();
        let pid = pv.map(|p| p.id.clone());
        let bw = bx.downgrade();
        bx.append(&util::spinner());
        glib::spawn_future_local(async move {
            let own = match &pid {
                Some(id) => api::get(&ws, &format!("/api/links/{}", api::enc(id))).await.ok().map(|v| api::arr(&v, "tags").iter().filter_map(|x| x.as_str().map(String::from)).collect::<Vec<_>>()).unwrap_or_default(),
                None => Vec::new(),
            };
            let r = api::get_q(&ws, "/api/tags", json!({"space": space})).await;
            let Some(bx) = bw.upgrade() else { return };
            util::clear_box(&bx);
            if !own.is_empty() {
                let h = util::muted(&tr("linux.right.page_tags"));
                h.add_css_class("ln-section-title");
                bx.append(&h);
                let fb = gtk::FlowBox::new();
                fb.set_selection_mode(gtk::SelectionMode::None);
                fb.set_max_children_per_line(20);
                for t in own {
                    fb.insert(&tag_chip(&t, None), -1);
                }
                bx.append(&fb);
                let h2 = util::muted(&tr("linux.right.all_tags"));
                h2.add_css_class("ln-section-title");
                h2.set_margin_top(10);
                bx.append(&h2);
            }
            match r {
                Ok(v) => {
                    let tags = api::arr(&v, "tags");
                    if tags.is_empty() {
                        bx.append(&util::empty_state("tags", &tr("linux.right.no_tags"), ""));
                    }
                    for t in tags {
                        tag_tree(&bx, t, 0);
                    }
                }
                Err(e) => bx.append(&util::message_box("error", &e.text())),
            }
        });
    }

    // ---------- 评论 ----------

    fn build_comments(&self, pv: &Rc<PageView>) {
        let draft = self.draft.borrow_mut().take().filter(|d| d.page == pv.id);
        let c = Comments::new(pv, draft);
        self.content.append(&c.root);
        self.comments.replace(Some(c));
    }

    /// 打开评论页并开始一条批注草稿。
    fn begin_draft(&self, d: Draft) {
        let same = self.loaded.borrow().0 == "comments" && self.loaded.borrow().1 == d.page;
        if same {
            if let Some(c) = self.comments.borrow().clone() {
                c.set_draft(Some(d));
                return;
            }
        }
        self.draft.replace(Some(d));
        self.loaded.replace((String::new(), String::new()));
        self.select("comments");
        self.refresh();
    }

    // ---------- 页面信息 ----------

    fn build_info(&self, pv: &Rc<PageView>) {
        let bx = self.scroller();
        let g = util::FormGrid::new();
        let (words, chars) = pv.editor.borrow().as_ref().map(|e| e.stats()).unwrap_or((0, 0));
        g.add(&tr("linux.right.words"), "", &util::label(&words.to_string()));
        g.add(&tr("linux.right.chars"), "", &util::label(&chars.to_string()));
        let p = pv.page();
        let created = util::label(&util::format_time(api::i(&p, "created_at")));
        g.add(&tr("linux.right.created"), "", &created);
        let created_by = util::label("");
        g.add(&tr("linux.right.created_by"), "", &created_by);
        let updated = util::label(&util::format_time(api::i(&p, "updated_at")));
        g.add(&tr("linux.right.updated"), "", &updated);
        let updated_by = util::label("");
        g.add(&tr("linux.right.updated_by"), "", &updated_by);
        if let Some(sp) = ctx().spaces().into_iter().find(|s| s.space.id == pv.space_id()) {
            g.add(&tr("linux.right.space"), "", &util::label(&sp.space.name));
        }
        g.grid.set_margin_top(6);
        bx.append(&g.grid);
        let (cb, ub) = (api::s(&p, "created_by").to_string(), api::s(&p, "updated_by").to_string());
        let (cw, uw) = (created_by.downgrade(), updated_by.downgrade());
        glib::spawn_future_local(async move {
            let a = user_name(&cb).await;
            let b = user_name(&ub).await;
            if let Some(l) = cw.upgrade() {
                l.set_text(&a);
            }
            if let Some(l) = uw.upgrade() {
                l.set_text(&b);
            }
        });
    }
}

impl Drop for RightPanel {
    fn drop(&mut self) {
        for id in self.subs.borrow().iter() {
            ctx().off(*id);
        }
    }
}

/// 编辑器里选中文字点「评论」：打开右侧面板的评论页并开始一条批注草稿。
pub fn start_comment(page: &str, block_id: &str, quote: &str) {
    let Some(m) = crate::app::main() else { return };
    let d = Draft { page: page.to_string(), block_id: block_id.to_string(), quote: quote.to_string() };
    m.show_right("comments");
    m.right.begin_draft(d);
}

// ---------- 链接列表 ----------

fn open_page_at(page: &str, block: &str, ctrl: bool) {
    let Some(m) = crate::app::main() else { return };
    m.workbench.open_page(page, ctrl);
    if !block.is_empty() {
        let block = block.to_string();
        // 页面异步加载：稍后再定位
        glib::timeout_add_local_once(std::time::Duration::from_millis(500), move || {
            if let Some(pv) = crate::app::main().and_then(|m| m.workbench.active_page()) {
                pv.reveal_block(&block);
            }
        });
    }
}

fn click(w: &impl IsA<gtk::Widget>, f: impl Fn(bool) + 'static) {
    let g = gtk::GestureClick::new();
    g.set_button(0);
    g.connect_released(move |g, _, _, _| {
        let b = g.current_button();
        if b == 3 {
            return;
        }
        f(b == 2 || g.current_event_state().contains(gdk::ModifierType::CONTROL_MASK));
    });
    w.add_controller(g);
}

fn page_head(page: &str, title: &str, icon: &str, path: &str) -> gtk::Widget {
    let h = util::hbox(6);
    h.add_css_class("ln-outline-item");
    h.append(&pageicon::icon_widget(if icon.is_empty() { "page" } else { icon }, 16));
    let col = util::vbox(0);
    col.set_hexpand(true);
    let l = gtk::Label::new(Some(if title.is_empty() { tr("common.untitled") } else { title.to_string() }.as_str()));
    l.set_xalign(0.0);
    util::ellipsize(&l);
    col.append(&l);
    if !path.is_empty() && path != title {
        let p = gtk::Label::new(Some(path));
        p.add_css_class("ln-snippet");
        p.set_xalign(0.0);
        util::ellipsize(&p);
        col.append(&p);
    }
    h.append(&col);
    let page = page.to_string();
    {
        let page = page.clone();
        click(&h, move |ctrl| open_page_at(&page, "", ctrl));
    }
    crate::features::sidebar::page_drag_source(&h, &page);
    h.upcast()
}

fn snippet_row(page: &str, block: &str, snippet: &str) -> gtk::Widget {
    let l = gtk::Label::new(Some(snippet));
    l.add_css_class("ln-snippet");
    l.set_xalign(0.0);
    l.set_wrap(true);
    l.set_wrap_mode(gtk::pango::WrapMode::WordChar);
    l.set_lines(3);
    l.set_ellipsize(gtk::pango::EllipsizeMode::End);
    l.set_margin_start(24);
    l.set_margin_bottom(4);
    let (page, block) = (page.to_string(), block.to_string());
    click(&l, move |ctrl| open_page_at(&page, &block, ctrl));
    l.upcast()
}

fn fill_backlinks(bx: &gtk::Box, v: &Value, me: &str) {
    let back = api::arr(v, "backlinks");
    if back.is_empty() {
        bx.append(&util::empty_state("link", &tr("linux.right.no_backlinks"), ""));
    }
    for g in back {
        let page = api::s(g, "page");
        bx.append(&page_head(page, api::s(g, "title"), api::s(g, "icon"), api::s(g, "path")));
        for b in api::arr(g, "blocks") {
            bx.append(&snippet_row(page, api::s(b, "id"), api::s(b, "snippet")));
        }
    }
    let unlinked = api::arr(v, "unlinked");
    if unlinked.is_empty() {
        return;
    }
    let exp = gtk::Expander::new(Some(&trf!("linux.right.unlinked", n = unlinked.len())));
    exp.set_margin_top(12);
    let ub = util::vbox(2);
    for u in unlinked {
        let page = api::s(u, "page");
        ub.append(&page_head(page, api::s(u, "title"), api::s(u, "icon"), api::s(u, "path")));
        let row = util::hbox(4);
        let s = snippet_row(page, api::s(u, "block"), api::s(u, "snippet"));
        s.set_hexpand(true);
        row.append(&s);
        let link = gtk::Button::with_label(&tr("linux.right.link"));
        link.add_css_class("ln-flat");
        link.set_valign(gtk::Align::Start);
        let (page, block, text) = (page.to_string(), api::s(u, "block").to_string(), api::s(u, "text").to_string());
        let target = me.to_string();
        link.connect_clicked(move |b| link_unlinked(b, &page, &block, &text, &target));
        row.append(&link);
        ub.append(&row);
    }
    exp.set_child(Some(&ub));
    bx.append(&exp);
}

/// 未链接提及「链接」：照 §15.1 在界面里做（同网页版 lib/linkify.ts）——取那一页，在那个块里把第一处标题或别名
/// （不在代码、链接、代码块、已有提及里）换成页面提及，带 base_version / base_seq / base_data 经块操作接口提交。
/// 找不到可链接的位置时打开那一处并提示手动加 [[ ]]。
fn link_unlinked(btn: &gtk::Button, page: &str, block: &str, text: &str, target: &str) {
    let ws = ctx().active();
    let (page, block, text, target) = (page.to_string(), block.to_string(), text.to_string(), target.to_string());
    let mut names = vec![text.clone()];
    if let Some(m) = ctx().page(&target) {
        names.push(m.title.clone());
    }
    let bw = btn.downgrade();
    glib::spawn_future_local(async move {
        if let Some(b) = bw.upgrade() {
            b.set_sensitive(false);
        }
        let r = link_in_block(&ws, &page, &block, &target, &names).await;
        let Some(b) = bw.upgrade() else { return };
        match r {
            Ok(true) => b.set_label(&tr("linux.right.linked")),
            Ok(false) => {
                b.set_sensitive(true);
                open_page_at(&page, &block, false);
                util::toast_info(&trf!("linux.right.link_manual", text = text));
            }
            Err(e) => {
                b.set_sensitive(true);
                util::toast_error(&e.text());
            }
        }
    });
}

async fn link_in_block(ws: &str, page: &str, block: &str, target: &str, names: &[String]) -> Result<bool, crate::core::rpc::RpcError> {
    let r = api::get(ws, &format!("/api/pages/{}", api::enc(page))).await?;
    let Some(b) = api::arr(&r, "blocks").iter().find(|b| api::s(b, "id") == block).cloned() else { return Ok(false) };
    let base = b.get("data").cloned().unwrap_or(Value::Null);
    let mut data = base.clone();
    let mut lower: Vec<String> = names.iter().filter(|n| !n.trim().is_empty()).map(|n| n.to_lowercase()).collect();
    lower.sort_by_key(|n| std::cmp::Reverse(n.chars().count()));
    lower.dedup();
    if lower.is_empty() || !replace_first(&mut data, &lower, target) {
        return Ok(false);
    }
    let op = json!({
        "op": "put", "id": block, "type": api::s(&b, "type"), "data": data, "position": api::s(&b, "position"),
        "base_version": api::i(&b, "version"), "base_seq": api::i(&b, "seq"), "base_data": base,
    });
    api::post(ws, &format!("/api/pages/{}/ops", api::enc(page)), json!({"ops": [op]})).await?;
    Ok(true)
}

/// 在节点树里把第一处匹配的文字换成页面提及；返回是否替换了。
fn replace_first(n: &mut Value, lower: &[String], target: &str) -> bool {
    if api::s(n, "type") == "codeBlock" {
        return false;
    }
    let Some(content) = n.get_mut("content").and_then(Value::as_array_mut) else { return false };
    for i in 0..content.len() {
        let k = &content[i];
        if api::s(k, "type") == "text" {
            let marked = api::arr(k, "marks").iter().any(|m| matches!(api::s(m, "type"), "code" | "link"));
            if marked {
                continue;
            }
            let t = api::s(k, "text").to_string();
            let Some((from, to)) = find_ci(&t, lower) else { continue };
            let mut parts = Vec::new();
            let marks = k.get("marks").cloned();
            let piece = |s: &str| {
                let mut v = json!({"type": "text", "text": s});
                if let Some(m) = &marks {
                    v["marks"] = m.clone();
                }
                v
            };
            if from > 0 {
                parts.push(piece(&t[..from]));
            }
            parts.push(json!({"type": "mention", "attrs": {"kind": "page", "id": target}}));
            if to < t.len() {
                parts.push(piece(&t[to..]));
            }
            content.splice(i..=i, parts);
            return true;
        }
        if replace_first(&mut content[i], lower, target) {
            return true;
        }
    }
    false
}

/// 不分大小写找第一处出现，返回原文里的字节范围（按字符逐个比较，避免小写化改变长度）。
fn find_ci(text: &str, lower: &[String]) -> Option<(usize, usize)> {
    let starts: Vec<usize> = text.char_indices().map(|(i, _)| i).collect();
    for &st in &starts {
        for name in lower {
            let mut it = text[st..].char_indices();
            let mut end = st;
            let mut ok = true;
            for nc in name.chars() {
                match it.next() {
                    Some((j, c)) if c.to_lowercase().eq(nc.to_lowercase()) => end = st + j + c.len_utf8(),
                    _ => {
                        ok = false;
                        break;
                    }
                }
            }
            if ok && end > st {
                return Some((st, end));
            }
        }
    }
    None
}

fn fill_outgoing(bx: &gtk::Box, v: &Value) {
    let out = api::arr(v, "outgoing");
    if out.is_empty() {
        bx.append(&util::empty_state("arrow-up-right", &tr("linux.right.no_outgoing"), ""));
        return;
    }
    for o in out {
        let kind = api::s(o, "kind");
        let target = api::s(o, "target").to_string();
        let title = api::s(o, "title").to_string();
        let h = util::hbox(6);
        h.add_css_class("ln-outline-item");
        let icon = match kind {
            "unresolved" => "page-empty",
            "file" => "paperclip",
            _ => "page",
        };
        let meta = ctx().page(&target);
        let iw: gtk::Widget = match (&meta, kind) {
            (Some(m), "page") => pageicon::icon_widget_kind(m.icon(), &m.kind, 16),
            _ => icons::image(icon, 16).upcast(),
        };
        h.append(&iw);
        let shown = if title.is_empty() { meta.as_ref().map(|m| m.title.clone()).unwrap_or_else(|| target.clone()) } else { title.clone() };
        let l = gtk::Label::new(Some(&shown));
        l.set_xalign(0.0);
        l.set_hexpand(true);
        util::ellipsize(&l);
        if kind == "unresolved" {
            l.add_css_class("ln-faint");
            l.set_tooltip_text(Some(&tr("linux.right.unresolved_tip")));
        }
        h.append(&l);
        let n = api::i(o, "count");
        if n > 1 {
            let c = gtk::Label::new(Some(&n.to_string()));
            c.add_css_class("ln-pill");
            h.append(&c);
        }
        let path = api::s(o, "path").to_string();
        match kind {
            "unresolved" => {
                // 点击「新建该页面」（同 Obsidian）
                let t = if shown.is_empty() { target.clone() } else { shown.clone() };
                click(&h, move |ctrl| {
                    let t = t.clone();
                    glib::spawn_future_local(async move {
                        match ctx().create_page("", "", &t, "", "").await {
                            Ok(m) => open_page_at(&m.id, "", ctrl),
                            Err(e) => util::toast_error(&e.text()),
                        }
                    });
                });
            }
            "file" => {
                let f = json!({"id": target, "name": if title.is_empty() { path.clone() } else { title.clone() }, "path": path});
                click(&h, move |ctrl| {
                    if let Some(m) = crate::app::main() {
                        m.workbench.open_file(&f, ctrl);
                    }
                });
            }
            _ => {
                let t = target.clone();
                click(&h, move |ctrl| open_page_at(&t, "", ctrl));
                crate::features::sidebar::page_drag_source(&h, &target);
            }
        }
        bx.append(&h);
    }
}

// ---------- 标签 ----------

fn tag_chip(tag: &str, count: Option<i64>) -> gtk::Widget {
    tag_chip_full(tag, tag, count)
}

/// 标签胶囊：显示 `label`，点击按完整路径 `tag` 搜索。
fn tag_chip_full(label: &str, tag: &str, count: Option<i64>) -> gtk::Widget {
    let b = gtk::Button::new();
    b.add_css_class("ln-flat");
    let h = util::hbox(4);
    let l = gtk::Label::new(Some(&format!("#{label}")));
    l.add_css_class("ln-tag");
    h.append(&l);
    if let Some(n) = count {
        let c = gtk::Label::new(Some(&n.to_string()));
        c.add_css_class("ln-faint");
        c.add_css_class("ln-small");
        h.append(&c);
    }
    b.set_child(Some(&h));
    let t = tag.to_string();
    b.connect_clicked(move |_| crate::features::obsidian::switcher::open_search_with(&format!("tag:#{t}")));
    b.upcast()
}

fn tag_tree(bx: &gtk::Box, node: &Value, depth: i32) {
    let tag = api::s(node, "tag");
    let name = api::s(node, "name");
    let kids = api::arr(node, "children");
    let row = util::hbox(4);
    row.set_margin_start(depth * 14);
    if kids.is_empty() {
        let sp = util::hbox(0);
        sp.set_size_request(16, -1);
        row.append(&sp);
    } else {
        row.append(&icons::image("chevron-down", 12));
    }
    let chip = tag_chip_full(if name.is_empty() { tag } else { name }, tag, Some(api::i(node, "count")));
    if !name.is_empty() && name != tag {
        chip.set_tooltip_text(Some(&format!("#{tag}")));
    }
    row.append(&chip);
    bx.append(&row);
    for k in kids {
        tag_tree(bx, k, depth + 1);
    }
}

// ---------- 用户名缓存（/api/users，按工作区） ----------

thread_local! {
    static USERS: RefCell<(String, HashMap<String, String>, bool)> = RefCell::new((String::new(), HashMap::new(), false));
}

async fn ensure_users() {
    let ws = ctx().active();
    let ok = USERS.with(|u| {
        let u = u.borrow();
        u.0 == ws && u.2
    });
    if ok {
        return;
    }
    let mut map = HashMap::new();
    if let Ok(r) = api::get(&ws, "/api/users").await {
        for u in api::arr(&r, "users") {
            let name = api::s(u, "display_name");
            let name = if name.is_empty() { api::s(u, "username") } else { name };
            map.insert(api::s(u, "id").to_string(), name.to_string());
        }
    }
    // 本机仓库只有「我」：/api/users 不一定有，补上自己
    let me = ctx().me();
    if let Some(id) = me.get("id").and_then(Value::as_str) {
        let n = me.get("display_name").or_else(|| me.get("username")).and_then(Value::as_str).unwrap_or("").to_string();
        map.entry(id.to_string()).or_insert(n);
    }
    USERS.with(|u| *u.borrow_mut() = (ws, map, true));
}

pub async fn user_name(id: &str) -> String {
    if id.is_empty() {
        return String::new();
    }
    if id == "system" || id == "external" || id == "ai" {
        return tr(&format!("linux.right.actor.{id}"));
    }
    ensure_users().await;
    user_name_cached(id)
}

fn user_name_cached(id: &str) -> String {
    USERS.with(|u| u.borrow().1.get(id).cloned()).unwrap_or_else(|| id.chars().take(8).collect())
}

// ---------- 评论（同网页版 CommentsPanel.vue） ----------

struct Comments {
    page: String,
    ws: String,
    pv: std::rc::Weak<PageView>,
    root: gtk::Box,
    list: gtk::Box,
    footer: gtk::Box,
    threads: RefCell<Vec<Value>>,
    can_comment: Cell<bool>,
    can_moderate: Cell<bool>,
    show_resolved: Cell<bool>,
    active: RefCell<String>,
    draft: RefCell<Option<Draft>>,
    editing: RefCell<String>,
    disposed: Cell<bool>,
    me: RefCell<std::rc::Weak<Comments>>,
    _t: crate::core::rescount::Tracker,
}

impl Comments {
    fn new(pv: &Rc<PageView>, draft: Option<Draft>) -> Rc<Comments> {
        let root = util::vbox(0);
        root.set_vexpand(true);
        let bar = util::hbox(6);
        bar.set_margin_start(10);
        bar.set_margin_end(10);
        let resolved = gtk::ToggleButton::new();
        let rb = util::hbox(4);
        rb.append(&icons::image("check", 14));
        rb.append(&gtk::Label::new(Some(&tr("comments.showResolved"))));
        resolved.set_child(Some(&rb));
        resolved.add_css_class("ln-flat");
        bar.append(&util::spacer());
        bar.append(&resolved);
        root.append(&bar);
        let sw = gtk::ScrolledWindow::new();
        sw.set_hscrollbar_policy(gtk::PolicyType::Never);
        sw.set_vexpand(true);
        let list = util::vbox(8);
        util::margin(&list, 8);
        sw.set_child(Some(&list));
        root.append(&sw);
        let footer = util::vbox(6);
        util::margin(&footer, 8);
        root.append(&footer);
        let c = Rc::new(Comments {
            page: pv.id.clone(),
            ws: pv.ws.clone(),
            pv: Rc::downgrade(pv),
            root,
            list,
            footer,
            threads: RefCell::new(Vec::new()),
            can_comment: Cell::new(false),
            can_moderate: Cell::new(false),
            show_resolved: Cell::new(false),
            active: RefCell::new(String::new()),
            draft: RefCell::new(draft),
            editing: RefCell::new(String::new()),
            disposed: Cell::new(false),
            me: RefCell::new(std::rc::Weak::new()),
            _t: crate::core::rescount::Tracker::new("comments_panel"),
        });
        c.me.replace(Rc::downgrade(&c));
        {
            let w = Rc::downgrade(&c);
            resolved.connect_toggled(move |b| {
                if let Some(c) = w.upgrade() {
                    c.show_resolved.set(b.is_active());
                    c.render();
                }
            });
        }
        c.render();
        c.load();
        c
    }

    fn weak(&self) -> std::rc::Weak<Comments> {
        self.me.borrow().clone()
    }

    fn dispose(&self) {
        self.disposed.set(true);
        util::clear_box(&self.list);
        util::clear_box(&self.footer);
        self.threads.borrow_mut().clear();
    }

    fn load(&self) {
        let w = self.weak();
        let (ws, page) = (self.ws.clone(), self.page.clone());
        glib::spawn_future_local(async move {
            let r = api::get_q(&ws, &format!("/api/pages/{}/comments", api::enc(&page)), json!({"resolved": "1"})).await;
            ensure_users().await;
            let Some(c) = w.upgrade() else { return };
            if c.disposed.get() {
                return;
            }
            if let Ok(v) = r {
                c.threads.replace(api::arr(&v, "threads").to_vec());
                c.can_comment.set(api::b(&v, "can_comment"));
                c.can_moderate.set(api::b(&v, "can_moderate"));
            }
            c.render();
        });
    }

    fn set_draft(&self, d: Option<Draft>) {
        self.draft.replace(d);
        self.render();
    }

    fn replace(&self, th: &Value) {
        let id = api::s(th, "id").to_string();
        let mut list = self.threads.borrow_mut();
        match list.iter_mut().find(|x| api::s(x, "id") == id) {
            Some(x) => *x = th.clone(),
            None => list.push(th.clone()),
        }
    }

    fn render(&self) {
        if self.disposed.get() {
            return;
        }
        util::clear_box(&self.list);
        util::clear_box(&self.footer);
        let me_id = ctx().me().get("id").and_then(Value::as_str).unwrap_or("").to_string();
        if let Some(d) = self.draft.borrow().clone() {
            self.list.append(&self.draft_card(&d));
        }
        let threads = self.threads.borrow().clone();
        let shown: Vec<&Value> = threads.iter().filter(|t| self.show_resolved.get() || !resolved(t)).collect();
        if shown.is_empty() && self.draft.borrow().is_none() {
            self.list.append(&util::empty_state("comment", &tr("comments.empty"), ""));
        }
        for th in shown {
            self.list.append(&self.thread_card(th, &me_id));
        }
        if self.can_comment.get() {
            let (sw, tv) = area_with_placeholder(&tr("comments.addPage"), 2);
            let send = util::primary(&tr("comments.send"));
            send.set_halign(gtk::Align::End);
            let w = self.weak();
            let tvw = tv.downgrade();
            let submit = Rc::new(move || {
                let (Some(c), Some(tv)) = (w.upgrade(), tvw.upgrade()) else { return };
                let body = util::text_of(&tv);
                if body.trim().is_empty() {
                    return;
                }
                let (ws, page) = (c.ws.clone(), c.page.clone());
                let w = Rc::downgrade(&c);
                glib::spawn_future_local(async move {
                    match api::post(&ws, &format!("/api/pages/{}/comments", api::enc(&page)), json!({"body": body})).await {
                        Ok(r) => {
                            if let Some(c) = w.upgrade() {
                                if let Some(t) = r.get("thread") {
                                    c.replace(t);
                                }
                                c.render();
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
            {
                let s = submit.clone();
                send.connect_clicked(move |_| s());
            }
            ctrl_enter(&tv, submit);
            self.footer.append(&sw);
            self.footer.append(&send);
        }
    }

    fn draft_card(&self, d: &Draft) -> gtk::Widget {
        let card = util::vbox(6);
        card.add_css_class("ln-card");
        let inner = util::vbox(6);
        util::margin(&inner, 8);
        let q = gtk::Label::new(Some(&d.quote));
        q.add_css_class("ln-comment-quote");
        q.set_xalign(0.0);
        q.set_wrap(true);
        q.set_lines(3);
        q.set_ellipsize(gtk::pango::EllipsizeMode::End);
        inner.append(&q);
        let (sw, tv) = area_with_placeholder(&tr("comments.placeholder"), 3);
        inner.append(&sw);
        let row = util::hbox(6);
        row.set_halign(gtk::Align::End);
        let cancel = gtk::Button::with_label(&tr("common.cancel"));
        cancel.add_css_class("ln-flat");
        let send = util::primary(&tr("comments.send"));
        row.append(&cancel);
        row.append(&send);
        inner.append(&row);
        card.append(&inner);
        {
            let w = self.weak();
            cancel.connect_clicked(move |_| {
                if let Some(c) = w.upgrade() {
                    c.set_draft(None);
                }
            });
        }
        let w = self.weak();
        let tvw = tv.downgrade();
        let d = d.clone();
        let submit = Rc::new(move || {
            let (Some(c), Some(tv)) = (w.upgrade(), tvw.upgrade()) else { return };
            let body = util::text_of(&tv);
            if body.trim().is_empty() {
                return;
            }
            let (ws, page) = (c.ws.clone(), c.page.clone());
            let d = d.clone();
            let w = Rc::downgrade(&c);
            glib::spawn_future_local(async move {
                match api::post(&ws, &format!("/api/pages/{}/comments", api::enc(&page)), json!({"block_id": d.block_id, "anchor": d.quote, "body": body})).await {
                    Ok(r) => {
                        let Some(c) = w.upgrade() else { return };
                        let th = r.get("thread").cloned().unwrap_or(Value::Null);
                        let tid = api::s(&th, "id").to_string();
                        c.replace(&th);
                        c.draft.replace(None);
                        c.active.replace(tid.clone());
                        // 给正文里的那段文字打上批注标记（原文已经变了就不打，线程仍按原文保留）
                        if let Some(pv) = c.pv.upgrade() {
                            let ed = pv.editor.borrow().clone();
                            if let Some(ed) = ed {
                                ed.apply_comment(&d.block_id, &d.quote, &tid);
                            }
                        }
                        c.render();
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
        {
            let s = submit.clone();
            send.connect_clicked(move |_| s());
        }
        ctrl_enter(&tv, submit);
        let tv2 = tv.clone();
        glib::idle_add_local_once(move || {
            tv2.grab_focus();
        });
        card.upcast()
    }

    fn thread_card(&self, th: &Value, me_id: &str) -> gtk::Widget {
        let tid = api::s(th, "id").to_string();
        let card = util::vbox(6);
        card.add_css_class("ln-card");
        if *self.active.borrow() == tid {
            card.add_css_class("selected");
        }
        if resolved(th) {
            card.set_opacity(0.7);
        }
        let inner = util::vbox(6);
        util::margin(&inner, 8);
        let head = util::hbox(4);
        let anchor = api::s(th, "anchor");
        if !anchor.is_empty() {
            let q = gtk::Label::new(Some(anchor));
            q.add_css_class("ln-comment-quote");
            q.set_xalign(0.0);
            q.set_hexpand(true);
            q.set_wrap(true);
            q.set_lines(2);
            q.set_ellipsize(gtk::pango::EllipsizeMode::End);
            head.append(&q);
        } else {
            let pg = util::hbox(4);
            pg.append(&icons::image("page", 13));
            pg.append(&util::muted(&tr("comments.pageComment")));
            pg.set_hexpand(true);
            head.append(&pg);
        }
        if self.can_comment.get() {
            let is_res = resolved(th);
            let b = util::icon_button(if is_res { "undo" } else { "check" }, &tr(if is_res { "comments.reopen" } else { "comments.resolve" }));
            b.add_css_class("ln-mini-btn");
            let w = self.weak();
            let id = tid.clone();
            b.connect_clicked(move |_| {
                let Some(c) = w.upgrade() else { return };
                let (ws, id) = (c.ws.clone(), id.clone());
                let w = Rc::downgrade(&c);
                glib::spawn_future_local(async move {
                    match api::post(&ws, &format!("/api/comment-threads/{}/resolve", api::enc(&id)), json!({"resolved": !is_res})).await {
                        Ok(r) => {
                            if let Some(c) = w.upgrade() {
                                if let Some(t) = r.get("thread") {
                                    c.replace(t);
                                }
                                c.render();
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
            head.append(&b);
        }
        inner.append(&head);
        for cm in api::arr(th, "comments") {
            inner.append(&self.comment_row(cm, me_id));
        }
        if resolved(th) {
            let r = util::hbox(4);
            r.append(&icons::image("check", 13));
            r.append(&util::muted(&trf!("comments.resolvedBy", name = user_name_cached(api::s(th, "resolved_by")))));
            inner.append(&r);
        }
        if self.can_comment.get() {
            let row = util::hbox(4);
            let e = gtk::Entry::new();
            e.set_placeholder_text(Some(&tr("comments.reply")));
            e.set_hexpand(true);
            row.append(&e);
            let w = self.weak();
            let id = tid.clone();
            e.connect_activate(move |e| {
                let body = e.text().to_string();
                if body.trim().is_empty() {
                    return;
                }
                let Some(c) = w.upgrade() else { return };
                let (ws, page, id) = (c.ws.clone(), c.page.clone(), id.clone());
                let w = Rc::downgrade(&c);
                let ew = e.downgrade();
                glib::spawn_future_local(async move {
                    match api::post(&ws, &format!("/api/pages/{}/comments", api::enc(&page)), json!({"thread_id": id, "body": body})).await {
                        Ok(r) => {
                            if let Some(e) = ew.upgrade() {
                                e.set_text("");
                            }
                            if let Some(c) = w.upgrade() {
                                if let Some(t) = r.get("thread") {
                                    c.replace(t);
                                }
                                c.render();
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
            inner.append(&row);
        }
        card.append(&inner);
        // 点线程：高亮并滚到正文里的批注
        let g = gtk::GestureClick::new();
        {
            let w = self.weak();
            let has_anchor = !anchor.is_empty();
            g.connect_released(move |_, _, _, _| {
                let Some(c) = w.upgrade() else { return };
                c.active.replace(tid.clone());
                if has_anchor {
                    if let Some(pv) = c.pv.upgrade() {
                        let ed = pv.editor.borrow().clone();
                        if let Some(ed) = ed {
                            ed.reveal_comment(&tid);
                        }
                    }
                }
            });
        }
        card.add_controller(g);
        card.upcast()
    }

    fn comment_row(&self, cm: &Value, me_id: &str) -> gtk::Widget {
        let cid = api::s(cm, "id").to_string();
        let by = api::s(cm, "created_by").to_string();
        let row = util::hbox(8);
        let name = user_name_cached(&by);
        let av = gtk::Label::new(Some(&name.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_else(|| "?".into())));
        av.add_css_class("ln-avatar");
        av.set_valign(gtk::Align::Start);
        row.append(&av);
        let col = util::vbox(2);
        col.set_hexpand(true);
        let meta = util::hbox(6);
        let nl = gtk::Label::new(Some(&name));
        nl.add_css_class("ln-bold");
        meta.append(&nl);
        let (c_at, u_at) = (api::i(cm, "created_at"), api::i(cm, "updated_at"));
        let mut tm = util::format_relative(c_at);
        if u_at > c_at + 1000 {
            tm.push_str(" · ");
            tm.push_str(&tr("comments.edited"));
        }
        let tl = gtk::Label::new(Some(&tm));
        tl.add_css_class("ln-faint");
        tl.add_css_class("ln-small");
        tl.set_hexpand(true);
        tl.set_xalign(0.0);
        meta.append(&tl);
        let mine = by == me_id;
        if mine || self.can_moderate.get() {
            let w = self.weak();
            let c2 = cm.clone();
            let more = menu::icon_button("more", &tr("common.more"), move || {
                let mut items = Vec::new();
                if mine {
                    let w = w.clone();
                    let id = c2.get("id").and_then(Value::as_str).unwrap_or("").to_string();
                    items.push(Item::new("common.edit", "text", move || {
                        if let Some(c) = w.upgrade() {
                            c.editing.replace(id.clone());
                            c.render();
                        }
                    }));
                }
                let w = w.clone();
                let c3 = c2.clone();
                items.push(Item::danger("common.delete", "trash", move || {
                    if let Some(c) = w.upgrade() {
                        c.remove(&c3);
                    }
                }));
                items
            });
            more.add_css_class("ln-mini-btn");
            meta.append(&more);
        }
        col.append(&meta);
        if *self.editing.borrow() == cid {
            let (sw, tv) = util::text_area(api::s(cm, "body"), false, 3);
            col.append(&sw);
            let r = util::hbox(6);
            r.set_halign(gtk::Align::End);
            let cancel = gtk::Button::with_label(&tr("common.cancel"));
            cancel.add_css_class("ln-flat");
            let save = util::primary(&tr("common.save"));
            r.append(&cancel);
            r.append(&save);
            col.append(&r);
            {
                let w = self.weak();
                cancel.connect_clicked(move |_| {
                    if let Some(c) = w.upgrade() {
                        c.editing.replace(String::new());
                        c.render();
                    }
                });
            }
            let w = self.weak();
            let tvw = tv.downgrade();
            let submit = Rc::new(move || {
                let (Some(c), Some(tv)) = (w.upgrade(), tvw.upgrade()) else { return };
                let body = util::text_of(&tv);
                let (ws, id) = (c.ws.clone(), cid.clone());
                let w = Rc::downgrade(&c);
                glib::spawn_future_local(async move {
                    match api::patch(&ws, &format!("/api/comments/{}", api::enc(&id)), json!({"body": body})).await {
                        Ok(_) => {
                            if let Some(c) = w.upgrade() {
                                c.editing.replace(String::new());
                                c.load();
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
            {
                let s = submit.clone();
                save.connect_clicked(move |_| s());
            }
            ctrl_enter(&tv, submit);
        } else {
            let body = gtk::Label::new(Some(api::s(cm, "body")));
            body.set_xalign(0.0);
            body.set_wrap(true);
            body.set_wrap_mode(gtk::pango::WrapMode::WordChar);
            body.set_selectable(true);
            col.append(&body);
        }
        row.append(&col);
        row.upcast()
    }

    fn remove(&self, cm: &Value) {
        let w = self.weak();
        let (ws, id) = (self.ws.clone(), api::s(cm, "id").to_string());
        let tid = api::s(cm, "thread_id").to_string();
        let preview: String = api::s(cm, "body").chars().take(80).collect();
        glib::spawn_future_local(async move {
            if !dialogs::confirm(None, &tr("comments.deleteTitle"), &preview, &tr("common.delete"), true).await {
                return;
            }
            match api::del(&ws, &format!("/api/comments/{}", api::enc(&id))).await {
                Ok(r) => {
                    let Some(c) = w.upgrade() else { return };
                    if api::b(&r, "thread_deleted") {
                        c.threads.borrow_mut().retain(|x| api::s(x, "id") != tid);
                        if let Some(pv) = c.pv.upgrade() {
                            let ed = pv.editor.borrow().clone();
                            if let Some(ed) = ed {
                                ed.remove_comment(&tid);
                            }
                        }
                        c.render();
                    } else {
                        c.load();
                    }
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }
}

fn resolved(th: &Value) -> bool {
    th.get("resolved_at").and_then(Value::as_i64).unwrap_or(0) > 0
}

/// Ctrl+回车发送。
fn ctrl_enter(tv: &gtk::TextView, f: Rc<dyn Fn()>) {
    let k = gtk::EventControllerKey::new();
    k.connect_key_pressed(move |_, key, _, m| {
        if matches!(key, gdk::Key::Return | gdk::Key::KP_Enter) && m.contains(gdk::ModifierType::CONTROL_MASK) {
            f();
            return glib::Propagation::Stop;
        }
        glib::Propagation::Proceed
    });
    tv.add_controller(k);
}

/// 带占位提示的多行输入框（内容为空时显示提示）。
fn area_with_placeholder(text: &str, rows: i32) -> (gtk::Overlay, gtk::TextView) {
    let (sw, tv) = util::text_area("", false, rows);
    let ov = gtk::Overlay::new();
    ov.set_child(Some(&sw));
    let l = gtk::Label::new(Some(text));
    l.add_css_class("ln-faint");
    l.set_halign(gtk::Align::Start);
    l.set_valign(gtk::Align::Start);
    l.set_margin_start(10);
    l.set_margin_top(7);
    l.set_can_target(false);
    l.set_wrap(true);
    ov.add_overlay(&l);
    let lw = l.downgrade();
    tv.buffer().connect_changed(move |b| {
        if let Some(l) = lw.upgrade() {
            l.set_visible(b.char_count() == 0);
        }
    });
    (ov, tv)
}
