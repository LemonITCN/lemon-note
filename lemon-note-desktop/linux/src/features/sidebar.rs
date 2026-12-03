//! 侧栏（docs/desktop.md §14.2，同网页版 components/layout/Sidebar.vue + TreeNode.vue）：
//!
//! - 顶部：工作区切换器（GtkWindowHandle 里，可拖动窗口）与新建页面按钮；
//! - 快捷入口：搜索、今天的日记、收件箱（未读数）、设置；
//! - 可滚动列表（GtkListView，只为可见行建控件）：书签（分组）、与我共享、当前空间的页面树（懒展开、散落文件）；
//! - 底部：导入、回收站。
//!
//! 页面树的每一行可点击打开（Ctrl 点击新标签打开）、右键菜单、拖动排序与改上级（落在行的上 28% / 中间 / 下 28%）、
//! 拖进标签栏或分屏区域打开；编辑器里的块拖到页面行上 = 移到那个页面。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::api;
use crate::core::ctx::{bookmark_page_id, ctx, Topic};
use crate::core::model::PageMeta;
use crate::core::{icons, tr};
use crate::widgets::menu::{self, Item};
use crate::widgets::{dialogs, pageicon, util};

pub struct Sidebar {
    pub root: gtk::Box,
    model: gtk::StringList,
    list: gtk::ListView,
    sections_open: RefCell<std::collections::HashMap<String, bool>>,
    rebuild_pending: Cell<bool>,
    inbox_badge: gtk::Label,
    ws_label: gtk::Label,
    ws_badge: gtk::Label,
    ws_dot: gtk::Box,
    subs: RefCell<Vec<u64>>,
}

impl Sidebar {
    pub fn new() -> Rc<Self> {
        let root = util::vbox(0);
        root.add_css_class("ln-sidebar");
        root.set_size_request(200, -1);

        // 工作区切换器
        let handle = gtk::WindowHandle::new();
        let top = util::hbox(4);
        top.add_css_class("ln-ws-switch");
        let ws_btn = gtk::Button::new();
        ws_btn.add_css_class("ln-ws-btn");
        ws_btn.set_hexpand(true);
        let wb = util::hbox(8);
        let ws_badge = gtk::Label::new(Some("?"));
        ws_badge.add_css_class("ln-ws-badge");
        let ws_label = gtk::Label::new(None);
        util::ellipsize(&ws_label);
        ws_label.set_xalign(0.0);
        let ws_dot = util::hbox(0);
        ws_dot.add_css_class("ln-dot");
        ws_dot.set_valign(gtk::Align::Center);
        ws_dot.set_visible(false);
        wb.append(&ws_badge);
        wb.append(&ws_label);
        wb.append(&ws_dot);
        wb.append(&icons::image("chevron-down", 13));
        ws_btn.set_child(Some(&wb));
        ws_btn.connect_clicked(|b| crate::features::workspace::switcher_popup(b));
        top.append(&ws_btn);
        let new_btn = menu::icon_button("new-page", &tr("nav.newPage"), || {
            vec![
                Item::new("nav.newPage", "page", || crate::features::page::new_page_here(true)),
                Item::new("editor.database", "database", || crate::features::page::new_database_here()),
                Item::new("linux.templates.new_page", "template", crate::features::obsidian::templates::new_page_dialog),
            ]
        });
        new_btn.set_valign(gtk::Align::Center);
        top.append(&new_btn);
        handle.set_child(Some(&top));
        root.append(&handle);

        // 快捷入口
        let quick = util::vbox(1);
        let item = |icon: &str, label: &str, action: &str| {
            let b = gtk::Button::new();
            b.add_css_class("ln-side-item");
            let h = util::hbox(8);
            h.append(&icons::image(icon, 17));
            let l = gtk::Label::new(Some(label));
            l.set_xalign(0.0);
            l.set_hexpand(true);
            h.append(&l);
            b.set_child(Some(&h));
            b.set_action_name(Some(action));
            (b, h)
        };
        let (b, _) = item("search", &tr("nav.search"), "app.cmd-quick_switcher");
        quick.append(&b);
        let (b, _) = item("calendar", &tr("linux.daily.today"), "app.cmd-open_daily");
        quick.append(&b);
        let (b, h) = item("inbox", &tr("inbox.title"), "app.cmd-inbox");
        let inbox_badge = gtk::Label::new(None);
        inbox_badge.add_css_class("ln-badge");
        inbox_badge.set_visible(false);
        inbox_badge.set_valign(gtk::Align::Center);
        h.append(&inbox_badge);
        quick.append(&b);
        let (b, _) = item("settings", &tr("nav.settings"), "app.cmd-settings");
        quick.append(&b);
        quick.set_margin_bottom(4);
        root.append(&quick);

        // 书签、与我共享、页面树：一个虚拟化列表
        let model = gtk::StringList::new(&[]);
        let sel = gtk::NoSelection::new(Some(model.clone()));
        let factory = gtk::SignalListItemFactory::new();
        let list = gtk::ListView::new(Some(sel), Some(factory.clone()));
        list.add_css_class("ln-sidebar");
        list.set_single_click_activate(false);
        let sw = gtk::ScrolledWindow::new();
        sw.set_hscrollbar_policy(gtk::PolicyType::Never);
        sw.set_vexpand(true);
        sw.set_child(Some(&list));
        root.append(&sw);

        // 底部
        let bottom = util::vbox(1);
        bottom.set_margin_top(4);
        bottom.set_margin_bottom(8);
        let (b, _) = item("upload", &tr("io.import"), "app.cmd-import");
        bottom.append(&b);
        let (b, _) = item("trash", &tr("nav.trash"), "app.cmd-trash");
        bottom.append(&b);
        root.append(&bottom);

        let sb = Rc::new(Sidebar {
            root,
            model,
            list,
            sections_open: RefCell::new(Default::default()),
            rebuild_pending: Cell::new(false),
            inbox_badge,
            ws_label,
            ws_badge,
            ws_dot,
            subs: RefCell::new(Vec::new()),
        });
        sb.setup_factory(&factory);
        for t in [Topic::Tree, Topic::Side, Topic::Spaces, Topic::Active] {
            let w = Rc::downgrade(&sb);
            let id = ctx().on(t, move || {
                if let Some(s) = w.upgrade() {
                    s.schedule_rebuild();
                }
            });
            sb.subs.borrow_mut().push(id);
        }
        for t in [Topic::Workspaces, Topic::Active, Topic::Sync] {
            let w = Rc::downgrade(&sb);
            let id = ctx().on(t, move || {
                if let Some(s) = w.upgrade() {
                    s.refresh_header();
                }
            });
            sb.subs.borrow_mut().push(id);
        }
        let w = Rc::downgrade(&sb);
        let id = ctx().on(Topic::Inbox, move || {
            if let Some(s) = w.upgrade() {
                let n = ctx().unread();
                s.inbox_badge.set_text(&n.to_string());
                s.inbox_badge.set_visible(n > 0);
            }
        });
        sb.subs.borrow_mut().push(id);
        sb.refresh_header();
        sb.rebuild();
        sb
    }

    fn refresh_header(&self) {
        let ws = ctx().active_ws();
        let name = ws.as_ref().map(|w| w.display_name()).unwrap_or_else(|| "Lemon Note".into());
        self.ws_label.set_text(&name);
        self.ws_badge.set_text(&name.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_default());
        let state = ws.as_ref().map(|w| w.sync_state()).unwrap_or_default();
        for c in ["online", "error", "syncing"] {
            self.ws_dot.remove_css_class(c);
        }
        match state.as_str() {
            "offline" | "error" | "syncing" => {
                self.ws_dot.set_visible(true);
                self.ws_dot.add_css_class(if state == "offline" { "offline" } else { &state });
                let pending = ws.as_ref().map(|w| w.pending()).unwrap_or(0);
                let tip = match state.as_str() {
                    "offline" => crate::trf!("linux.sync.offline_pending", n = pending),
                    "syncing" => tr("linux.sync.syncing"),
                    _ => ws.as_ref().and_then(|w| w.sync.get("error").and_then(Value::as_str).map(String::from)).unwrap_or_else(|| tr("linux.sync.error")),
                };
                self.ws_dot.set_tooltip_text(Some(&tip));
            }
            _ => self.ws_dot.set_visible(false),
        }
    }

    fn schedule_rebuild(self: &Rc<Self>) {
        if self.rebuild_pending.replace(true) {
            return;
        }
        let w = Rc::downgrade(self);
        glib::idle_add_local_once(move || {
            if let Some(s) = w.upgrade() {
                s.rebuild_pending.set(false);
                s.rebuild();
            }
        });
    }

    fn section_open(&self, k: &str) -> bool {
        *self.sections_open.borrow().get(k).unwrap_or(&true)
    }

    /// 重新算一遍可见的行（行键），替换列表模型。
    fn rebuild(&self) {
        let c = ctx();
        let mut rows: Vec<String> = Vec::new();
        let (groups, items) = c.bookmarks();
        if !items.is_empty() {
            rows.push("sec:bookmarks".into());
            if self.section_open("bookmarks") {
                // 没分组的在前，再按分组
                for (i, it) in items.iter().enumerate() {
                    if api::s(it, "group_id").is_empty() {
                        rows.push(format!("bm:{i}"));
                    }
                }
                for g in &groups {
                    let gid = api::s(g, "id").to_string();
                    rows.push(format!("bmg:{gid}"));
                    if self.section_open(&format!("bmg:{gid}")) {
                        for (i, it) in items.iter().enumerate() {
                            if api::s(it, "group_id") == gid {
                                rows.push(format!("bm:{i}"));
                            }
                        }
                    }
                }
            }
        }
        let shared = c.shared();
        if !shared.is_empty() {
            rows.push("sec:shared".into());
            if self.section_open("shared") {
                for p in &shared {
                    rows.push(format!("sh:{}", p.id));
                }
            }
        }
        if let Some(sp) = c.current_space() {
            rows.push(format!("sec:pages|{}", sp.space.id));
            let roots = c.children(&sp.space.id, "");
            fn walk(rows: &mut Vec<String>, space: &str, list: &[PageMeta], depth: usize) {
                let c = ctx();
                for p in list {
                    rows.push(format!("pg:{depth}:{}:{}", p.id, if c.is_expanded(&p.id) { 1 } else { 0 }));
                    if c.is_expanded(&p.id) && !p.is_file() {
                        let kids = c.children(space, &p.id);
                        if kids.is_empty() {
                            rows.push(format!("none:{}", depth + 1));
                        } else {
                            walk(rows, space, &kids, depth + 1);
                        }
                    }
                }
            }
            if roots.is_empty() {
                rows.push("newroot".into());
            } else {
                walk(&mut rows, &sp.space.id, &roots, 0);
            }
        }
        // 只替换变化的部分：整份替换会把滚动位置拉回顶部
        let n = self.model.n_items();
        let old: Vec<String> = (0..n).filter_map(|i| self.model.string(i).map(|s| s.to_string())).collect();
        if old == rows {
            // 行键没变但内容（标题、图标）可能变了：重新绑定
            let refs: Vec<&str> = rows.iter().map(|s| s.as_str()).collect();
            self.model.splice(0, n, &refs);
            return;
        }
        let mut pre = 0;
        while pre < old.len() && pre < rows.len() && old[pre] == rows[pre] {
            pre += 1;
        }
        let mut suf = 0;
        while suf < old.len() - pre && suf < rows.len() - pre && old[old.len() - 1 - suf] == rows[rows.len() - 1 - suf] {
            suf += 1;
        }
        let add: Vec<&str> = rows[pre..rows.len() - suf].iter().map(|s| s.as_str()).collect();
        self.model.splice(pre as u32, (old.len() - pre - suf) as u32, &add);
    }

    fn setup_factory(self: &Rc<Self>, f: &gtk::SignalListItemFactory) {
        f.connect_setup(|_, item| {
            let Some(item) = item.downcast_ref::<gtk::ListItem>() else { return };
            let bx = util::hbox(0);
            item.set_child(Some(&bx));
            item.set_activatable(false);
            item.set_selectable(false);
        });
        let w = Rc::downgrade(self);
        f.connect_bind(move |_, item| {
            let Some(item) = item.downcast_ref::<gtk::ListItem>() else { return };
            let Some(bx) = item.child().and_downcast::<gtk::Box>() else { return };
            let key = item.item().and_downcast::<gtk::StringObject>().map(|s| s.string().to_string()).unwrap_or_default();
            util::clear_box(&bx);
            let Some(sb) = w.upgrade() else { return };
            let row = sb.build_row(&key);
            row.set_hexpand(true);
            bx.append(&row);
        });
        f.connect_unbind(|_, item| {
            if let Some(bx) = item.downcast_ref::<gtk::ListItem>().and_then(|i| i.child()).and_downcast::<gtk::Box>() {
                util::clear_box(&bx);
            }
        });
    }

    fn build_row(self: &Rc<Self>, key: &str) -> gtk::Widget {
        let c = ctx();
        if let Some(sec) = key.strip_prefix("sec:") {
            let (name, label) = match sec {
                "bookmarks" => ("bookmarks".to_string(), tr("linux.bookmarks.title")),
                "shared" => ("shared".to_string(), tr("nav.shared")),
                s if s.starts_with("pages|") => ("pages".to_string(), c.current_space().map(|s| s.space.name).unwrap_or_else(|| tr("nav.pages"))),
                _ => (sec.to_string(), sec.to_string()),
            };
            let b = gtk::Button::new();
            b.add_css_class("ln-side-sec");
            let h = util::hbox(4);
            let l = gtk::Label::new(Some(&label));
            l.set_xalign(0.0);
            util::ellipsize(&l);
            h.append(&l);
            let open = self.section_open(&name);
            if name != "pages" {
                h.append(&icons::image(if open { "chevron-down" } else { "chevron-right" }, 12));
            } else {
                h.append(&icons::image("chevron-down", 12));
            }
            let sp = util::spacer();
            h.append(&sp);
            b.set_child(Some(&h));
            if name == "pages" {
                // 空间菜单：切换空间、新建共享空间、空间设置
                b.connect_clicked(|b| {
                    let mut items: Vec<Item> = ctx()
                        .spaces()
                        .into_iter()
                        .map(|s| {
                            let id = s.space.id.clone();
                            let cur = ctx().current_space().map(|c| c.space.id == id).unwrap_or(false);
                            Item::check(&s.space.name, if s.space.kind == "personal" { "user" } else { "users" }, cur, move || ctx().set_space(&id))
                        })
                        .collect();
                    items.push(Item::separator());
                    items.push(Item::new("nav.newSpace", "plus", crate::features::workspace::new_space_dialog));
                    items.push(Item::new("settings.spaces", "settings", || crate::features::settings::open(Some("spaces"))));
                    menu::popup_below(b, items);
                });
                let row = util::hbox(0);
                row.append(&b);
                b.set_hexpand(true);
                let can = api::role_at_least(&c.current_space().map(|s| s.role).unwrap_or_default(), "editor");
                if can {
                    let add = util::icon_button("plus", &tr("nav.newPage"));
                    add.add_css_class("ln-mini-btn");
                    add.set_margin_end(10);
                    add.set_valign(gtk::Align::Center);
                    add.set_margin_top(10);
                    add.connect_clicked(|_| crate::features::page::new_page_here(true));
                    row.append(&add);
                }
                // 拖到「页面」标题上 = 移到空间根
                let dt = gtk::DropTarget::new(glib::types::Type::STRING, gdk::DragAction::MOVE);
                dt.connect_drop(|_, v, _, _| {
                    let Ok(s) = v.get::<String>() else { return false };
                    let Some(id) = s.strip_prefix("ln-page:").map(String::from) else { return false };
                    let Some(sp) = ctx().current_space() else { return false };
                    let last = ctx().children(&sp.space.id, "").into_iter().filter(|p| p.id != id && !p.is_file()).last().map(|p| p.id).unwrap_or_default();
                    glib::spawn_future_local(async move {
                        if let Err(e) = ctx().move_page(&id, &sp.space.id, "", &last, last.is_empty()).await {
                            util::toast_error(&e.text());
                        }
                    });
                    true
                });
                row.add_controller(dt);
                return row.upcast();
            }
            let w = Rc::downgrade(self);
            b.connect_clicked(move |_| {
                if let Some(s) = w.upgrade() {
                    let cur = s.section_open(&name);
                    s.sections_open.borrow_mut().insert(name.clone(), !cur);
                    s.rebuild();
                }
            });
            return b.upcast();
        }
        if let Some(gid) = key.strip_prefix("bmg:") {
            let (groups, _) = c.bookmarks();
            let g = groups.iter().find(|g| api::s(g, "id") == gid).cloned().unwrap_or(Value::Null);
            let b = gtk::Button::new();
            b.add_css_class("ln-side-item");
            let h = util::hbox(6);
            let open = self.section_open(&format!("bmg:{gid}"));
            h.append(&icons::image(if open { "chevron-down" } else { "chevron-right" }, 13));
            h.append(&icons::image("folder", 16));
            let l = gtk::Label::new(Some(api::s(&g, "name")));
            l.set_xalign(0.0);
            util::ellipsize(&l);
            h.append(&l);
            b.set_child(Some(&h));
            let w = Rc::downgrade(self);
            let key = format!("bmg:{gid}");
            b.connect_clicked(move |_| {
                if let Some(s) = w.upgrade() {
                    let cur = s.section_open(&key);
                    s.sections_open.borrow_mut().insert(key.clone(), !cur);
                    s.rebuild();
                }
            });
            let gid2 = gid.to_string();
            menu::attach_context(&b, move || crate::features::obsidian::bookmarks::group_menu(&gid2));
            crate::features::obsidian::bookmarks::install_group_drop(&b, gid);
            return b.upcast();
        }
        if let Some(i) = key.strip_prefix("bm:").and_then(|x| x.parse::<usize>().ok()) {
            let (_, items) = c.bookmarks();
            let Some(it) = items.get(i).cloned() else { return util::hbox(0).upcast() };
            return crate::features::obsidian::bookmarks::row(&it);
        }
        if let Some(id) = key.strip_prefix("sh:") {
            let p = c.shared().into_iter().find(|p| p.id == id).unwrap_or_default();
            return simple_page_row(&p, 0);
        }
        if let Some(d) = key.strip_prefix("none:") {
            let depth: i32 = d.parse().unwrap_or(0);
            let l = gtk::Label::new(Some(&tr("common.none")));
            l.add_css_class("ln-faint");
            l.add_css_class("ln-small");
            l.set_xalign(0.0);
            l.set_margin_start(32 + depth * 12);
            l.set_margin_top(3);
            l.set_margin_bottom(3);
            return l.upcast();
        }
        if key == "newroot" {
            let b = gtk::Button::new();
            b.add_css_class("ln-side-item");
            let h = util::hbox(8);
            h.append(&icons::image("plus", 16));
            h.append(&gtk::Label::new(Some(&tr("nav.newPage"))));
            b.set_child(Some(&h));
            b.connect_clicked(|_| crate::features::page::new_page_here(true));
            return b.upcast();
        }
        if let Some(rest) = key.strip_prefix("pg:") {
            let mut it = rest.splitn(3, ':');
            let depth: i32 = it.next().and_then(|x| x.parse().ok()).unwrap_or(0);
            let id = it.next().unwrap_or("");
            let Some(p) = c.page(id) else { return util::hbox(0).upcast() };
            return tree_row(&p, depth);
        }
        util::hbox(0).upcast()
    }

    /// 重新绑定全部行（当前页面变了，高亮跟着变）。
    pub fn refresh(&self) {
        self.rebuild();
    }

    /// 自测：当前列表的行数。
    pub fn row_count(&self) -> u32 {
        self.model.n_items()
    }
}

impl Drop for Sidebar {
    fn drop(&mut self) {
        for id in self.subs.borrow().iter() {
            ctx().off(*id);
        }
    }
}

/// 当前打开的页面（高亮用）。
fn active_page() -> String {
    crate::app::main().and_then(|m| m.workbench.active_page()).map(|p| p.page_id()).unwrap_or_default()
}

/// 书签、与我共享里的简单页面行。
pub fn simple_page_row(p: &PageMeta, depth: i32) -> gtk::Widget {
    let b = gtk::Box::new(gtk::Orientation::Horizontal, 6);
    b.add_css_class("ln-side-item");
    b.set_margin_start(6 + depth * 12);
    if p.id == active_page() {
        b.add_css_class("active");
    }
    b.append(&pageicon::icon_widget_kind(p.icon(), &p.kind, 17));
    let title = if p.title.is_empty() { tr("common.untitled") } else { p.title.clone() };
    let l = gtk::Label::new(Some(&title));
    l.set_xalign(0.0);
    l.set_hexpand(true);
    util::ellipsize(&l);
    b.append(&l);
    attach_open(&b, &p.id);
    page_drag_source(&b, &p.id);
    b.upcast()
}

/// 点击打开（Ctrl / 中键新标签打开）。
pub fn attach_open(w: &impl IsA<gtk::Widget>, page: &str) {
    let g = gtk::GestureClick::new();
    g.set_button(0);
    let page = page.to_string();
    g.connect_released(move |g, n, _, _| {
        let btn = g.current_button();
        if btn == 3 || n != 1 {
            return;
        }
        let ctrl = g.current_event_state().contains(gdk::ModifierType::CONTROL_MASK) || btn == 2;
        if let Some(m) = crate::app::main() {
            m.workbench.open_link(&page, ctrl);
        }
    });
    w.add_controller(g);
}

/// 拖动页面：值为 `ln-page:<id>`（拖进标签栏 / 分屏 / 别的页面行 / 智能体输入框）。
pub fn page_drag_source(w: &impl IsA<gtk::Widget>, page: &str) {
    let ds = gtk::DragSource::new();
    ds.set_actions(gdk::DragAction::MOVE | gdk::DragAction::COPY);
    let page = page.to_string();
    ds.connect_prepare(move |_, _, _| Some(gdk::ContentProvider::for_value(&format!("ln-page:{page}").to_value())));
    w.add_controller(ds);
}

/// 页面树的一行。
fn tree_row(p: &PageMeta, depth: i32) -> gtk::Widget {
    let row = gtk::Box::new(gtk::Orientation::Horizontal, 4);
    row.add_css_class("ln-side-item");
    row.set_margin_start(6 + depth * 12);
    if p.id == active_page() {
        row.add_css_class("active");
    }
    let c = ctx();
    let can_edit = api::role_at_least(&c.space_role(&p.space_id), "editor");
    if p.is_file() {
        let sp = util::hbox(0);
        sp.set_size_request(20, -1);
        row.append(&sp);
        row.append(&icons::image(&file_icon(&p.title), 16));
    } else {
        let tw = gtk::Button::new();
        tw.add_css_class("ln-twisty");
        let open = c.is_expanded(&p.id);
        tw.set_child(Some(&icons::image(if open { "chevron-down" } else { "chevron-right" }, 13)));
        if !c.has_children(&p.id) {
            tw.set_opacity(0.45);
        }
        let id = p.id.clone();
        tw.connect_clicked(move |_| {
            let c = ctx();
            c.set_expanded(&id, !c.is_expanded(&id));
        });
        tw.set_valign(gtk::Align::Center);
        row.append(&tw);
        row.append(&pageicon::icon_widget_kind(p.icon(), &p.kind, 17));
    }
    let title = if p.title.is_empty() { tr("common.untitled") } else { p.title.clone() };
    let l = gtk::Label::new(Some(&title));
    l.set_xalign(0.0);
    l.set_hexpand(true);
    util::ellipsize(&l);
    row.append(&l);
    if !p.is_file() {
        let actions = util::hbox(0);
        actions.add_css_class("ln-row-actions");
        let pid = p.id.clone();
        let more = util::icon_button("more", &tr("common.more"));
        more.remove_css_class("ln-flat");
        more.add_css_class("ln-mini-btn");
        more.connect_clicked(move |b| {
            if let Some(p) = ctx().page(&pid) {
                menu::popup_below(b, page_menu(&p));
            }
        });
        actions.append(&more);
        if can_edit {
            let add = util::icon_button("plus", &tr("nav.addSubpage"));
            add.remove_css_class("ln-flat");
            add.add_css_class("ln-mini-btn");
            let (sid, pid) = (p.space_id.clone(), p.id.clone());
            add.connect_clicked(move |_| {
                let (sid, pid) = (sid.clone(), pid.clone());
                glib::spawn_future_local(async move {
                    match ctx().create_page(&sid, &pid, "", "", "").await {
                        Ok(m) => {
                            if let Some(w) = crate::app::main() {
                                w.workbench.open_page(&m.id, false);
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
            actions.append(&add);
        }
        // 悬停才显示（不占标题的宽度）
        actions.set_visible(false);
        let motion = gtk::EventControllerMotion::new();
        let aw = actions.downgrade();
        motion.connect_enter(move |_, _, _| {
            if let Some(a) = aw.upgrade() {
                a.set_visible(true);
            }
        });
        let aw = actions.downgrade();
        motion.connect_leave(move |_| {
            if let Some(a) = aw.upgrade() {
                a.set_visible(false);
            }
        });
        row.add_controller(motion);
        row.append(&actions);
    }
    if p.is_file() {
        let f = p.file.clone().unwrap_or_else(|| json!({"id": p.id, "name": p.title}));
        let g = gtk::GestureClick::new();
        g.connect_released(move |g, _, _, _| {
            let ctrl = g.current_event_state().contains(gdk::ModifierType::CONTROL_MASK);
            if let Some(m) = crate::app::main() {
                m.workbench.open_file(&f, ctrl);
            }
        });
        row.add_controller(g);
        let pp = p.clone();
        menu::attach_context(&row, move || file_menu(&pp));
    } else {
        attach_open(&row, &p.id);
        let pp = p.clone();
        menu::attach_context(&row, move || match ctx().page(&pp.id) {
            Some(p) => page_menu(&p),
            None => vec![],
        });
        page_drag_source(&row, &p.id);
        if can_edit {
            install_page_drop(&row, p);
        }
    }
    row.upcast()
}

/// 按扩展名选文件图标。
pub fn file_icon(name: &str) -> String {
    let ext = name.rsplit('.').next().unwrap_or("").to_ascii_lowercase();
    match ext.as_str() {
        "png" | "jpg" | "jpeg" | "gif" | "webp" | "bmp" | "svg" | "heic" => "image",
        "mp4" | "mov" | "mkv" | "webm" | "avi" => "video",
        "mp3" | "wav" | "flac" | "ogg" | "m4a" | "aac" => "audio",
        "zip" | "rar" | "7z" | "tar" | "gz" | "xz" | "bz2" => "archive",
        "md" | "markdown" => "markdown",
        "js" | "ts" | "py" | "go" | "rs" | "java" | "c" | "cpp" | "h" | "sh" | "json" | "yaml" | "yml" | "toml" | "html" | "css" | "sql" => "code",
        _ => "file",
    }
    .to_string()
}

/// 落点：上 28% 之前、下 28% 之后、中间成为子页面；编辑器里拖来的块 = 移到这个页面。
fn install_page_drop(row: &gtk::Box, p: &PageMeta) {
    let dt = gtk::DropTarget::new(glib::types::Type::STRING, gdk::DragAction::MOVE | gdk::DragAction::COPY);
    let pos: Rc<RefCell<String>> = Rc::new(RefCell::new(String::new()));
    {
        let pos = pos.clone();
        let rw = row.downgrade();
        dt.connect_motion(move |_, _, y| {
            let Some(r) = rw.upgrade() else { return gdk::DragAction::empty() };
            let h = r.height() as f64;
            let z = if y < h * 0.28 {
                "before"
            } else if y > h * 0.72 {
                "after"
            } else {
                "inside"
            };
            for c in ["drop-before", "drop-after", "drop-inside"] {
                r.remove_css_class(c);
            }
            r.add_css_class(&format!("drop-{z}"));
            *pos.borrow_mut() = z.to_string();
            gdk::DragAction::MOVE
        });
    }
    {
        let rw = row.downgrade();
        dt.connect_leave(move |_| {
            if let Some(r) = rw.upgrade() {
                for c in ["drop-before", "drop-after", "drop-inside"] {
                    r.remove_css_class(c);
                }
            }
        });
    }
    let target = p.clone();
    let rw = row.downgrade();
    dt.connect_drop(move |_, v, _, _| {
        if let Some(r) = rw.upgrade() {
            for c in ["drop-before", "drop-after", "drop-inside"] {
                r.remove_css_class(c);
            }
        }
        let Ok(s) = v.get::<String>() else { return false };
        if let Some(rest) = s.strip_prefix("ln-block:") {
            // 编辑器里拖来的块：移到这个页面（§11 拖动块）
            let mut it = rest.splitn(2, ':');
            let (Some(page), Some(block)) = (it.next(), it.next()) else { return false };
            crate::features::editor::move_block_to_page(page, block, &target.id);
            return true;
        }
        let Some(id) = s.strip_prefix("ln-page:").map(String::from) else { return false };
        if id == target.id {
            return false;
        }
        let z = pos.borrow().clone();
        let target = target.clone();
        glib::spawn_future_local(async move {
            let c = ctx();
            let r = if z == "inside" {
                let r = c.move_page(&id, &target.space_id, &target.id, "", false).await;
                c.set_expanded(&target.id, true);
                r
            } else {
                let sibs: Vec<PageMeta> = c.children(&target.space_id, target.parent()).into_iter().filter(|p| p.id != id && !p.is_file()).collect();
                let idx = sibs.iter().position(|p| p.id == target.id).unwrap_or(0);
                if z == "before" {
                    let prev = if idx > 0 { sibs.get(idx - 1).map(|p| p.id.clone()) } else { None };
                    c.move_page(&id, &target.space_id, target.parent(), prev.as_deref().unwrap_or(""), prev.is_none()).await
                } else {
                    c.move_page(&id, &target.space_id, target.parent(), &target.id, false).await
                }
            };
            if let Err(e) = r {
                util::toast_error(&e.text());
            }
        });
        true
    });
    row.add_controller(dt);
}

/// 页面的右键菜单（同网页版 TreeNode 菜单 + 客户端专属项）。
pub fn page_menu(p: &PageMeta) -> Vec<Item> {
    let c = ctx();
    let can_edit = api::role_at_least(&c.space_role(&p.space_id), "editor");
    let id = p.id.clone();
    let mut items = Vec::new();
    {
        let id = id.clone();
        items.push(Item::new("linux.tabs.open_new", "external-link", move || {
            if let Some(m) = crate::app::main() {
                m.workbench.open_page(&id, true);
            }
        }));
    }
    {
        let id = id.clone();
        items.push(Item::new("linux.tabs.open_right", "columns", move || crate::features::page::open_split(&id)));
    }
    items.push(Item::separator());
    let fav = c.is_bookmarked(&id);
    {
        let id = id.clone();
        items.push(Item::new(if fav { "linux.bookmarks.remove" } else { "linux.bookmarks.add" }, "star", move || {
            let id = id.clone();
            glib::spawn_future_local(async move {
                if let Err(e) = ctx().set_bookmark(&id, !fav).await {
                    util::toast_error(&e.text());
                }
            });
        }));
    }
    {
        let id = id.clone();
        items.push(Item::new("page.copyLink", "link", move || {
            util::copy_text(&crate::features::page::page_link(&id));
            util::toast_info(&tr("common.copied"));
        }));
    }
    {
        let r = json!({"kind": if p.is_db() { "database" } else { "page" }, "id": id, "title": p.title, "icon": p.icon()});
        items.push(Item::new("editor.addToChat", "assistant", move || crate::features::agent::add_ref(r.clone())));
    }
    if c.active_ws().map(|w| w.is_vault() || !w.folder.is_empty()).unwrap_or(false) {
        let id = id.clone();
        items.push(Item::new("linux.cmd.reveal", "folder", move || crate::features::page::reveal(&id)));
    }
    if can_edit {
        items.push(Item::separator());
        {
            let p = p.clone();
            items.push(Item::new("common.rename", "edit", move || rename_dialog(&p)));
        }
        {
            let id = id.clone();
            items.push(Item::new("page.duplicate", "duplicate", move || {
                let id = id.clone();
                glib::spawn_future_local(async move {
                    match ctx().duplicate_page(&id).await {
                        Ok(m) => {
                            if let Some(w) = crate::app::main() {
                                w.workbench.open_page(&m.id, false);
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            }));
        }
        {
            let id = id.clone();
            items.push(Item::new("page.moveTo", "move", move || crate::features::page::move_to_dialog(&id)));
        }
        items.push(Item::separator());
        let p2 = p.clone();
        items.push(Item::danger("page.moveToTrash", "trash", move || trash_with_confirm(&p2)));
    }
    items
}

fn file_menu(p: &PageMeta) -> Vec<Item> {
    let f = p.file.clone().unwrap_or_else(|| json!({"id": p.id, "name": p.title}));
    let f2 = f.clone();
    let f3 = f.clone();
    vec![
        Item::new("common.open", "eye", move || {
            if let Some(m) = crate::app::main() {
                m.workbench.open_file(&f, true);
            }
        }),
        Item::new("linux.cmd.open_external", "external-link", move || crate::features::preview::open_external(&f2)),
        Item::new("linux.cmd.reveal", "folder", move || crate::features::preview::reveal(&f3)),
    ]
}

pub fn rename_dialog(p: &PageMeta) {
    let p = p.clone();
    glib::spawn_future_local(async move {
        let Some(t) = dialogs::prompt(None, &tr("common.rename"), "", &p.title).await else { return };
        let ws = ctx().active();
        match api::patch(&ws, &format!("/api/pages/{}", api::enc(&p.id)), json!({"title": t})).await {
            Ok(r) => {
                if let Ok(m) = serde_json::from_value::<PageMeta>(r.get("page").cloned().unwrap_or(Value::Null)) {
                    let mut cur = ctx().page(&p.id).unwrap_or(m.clone());
                    cur.title = m.title;
                    ctx().upsert(cur);
                }
                if let Some(m) = crate::app::main() {
                    m.workbench.refresh_labels();
                }
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

pub fn trash_with_confirm(p: &PageMeta) {
    let p = p.clone();
    glib::spawn_future_local(async move {
        let title = if p.title.is_empty() { tr("common.untitled") } else { p.title.clone() };
        if !dialogs::confirm(None, &tr("page.moveToTrash"), &title, &tr("page.moveToTrash"), true).await {
            return;
        }
        match ctx().trash_page(&p.id).await {
            Ok(()) => {
                if let Some(m) = crate::app::main() {
                    m.workbench.page_removed(&p.id);
                }
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

// ---------- 回收站（同网页版 TrashPanel.vue） ----------

pub fn open_trash() {
    let ws = ctx().active();
    let Some(sp) = ctx().current_space() else { return };
    let d = dialogs::Dialog::new(None, &tr("trash.title"), 520);
    d.window.set_default_height(560);
    let search = gtk::SearchEntry::new();
    search.set_placeholder_text(Some(&tr("trash.searchPlaceholder")));
    d.content.append(&search);
    let list = util::vbox(2);
    let sw = gtk::ScrolledWindow::new();
    sw.set_vexpand(true);
    sw.set_child(Some(&list));
    d.content.append(&sw);
    let items: Rc<RefCell<Vec<Value>>> = Rc::new(RefCell::new(Vec::new()));
    let dwin = d.window.downgrade();
    let render: Rc<dyn Fn()> = {
        let list = list.clone();
        let items = items.clone();
        let search = search.clone();
        let ws = ws.clone();
        let space = sp.space.id.clone();
        Rc::new(move || {
            util::clear_box(&list);
            let q = search.text().to_lowercase();
            let shown: Vec<Value> = items.borrow().iter().filter(|p| q.is_empty() || api::s(p, "title").to_lowercase().contains(&q)).cloned().collect();
            if shown.is_empty() {
                list.append(&util::empty_state("trash", &tr("trash.empty"), ""));
                return;
            }
            for p in shown {
                let row = util::hbox(8);
                row.add_css_class("ln-side-item");
                row.append(&pageicon::icon_widget_kind(api::s(&p, "icon"), api::s(&p, "kind"), 17));
                let t = api::s(&p, "title");
                let l = gtk::Label::new(Some(if t.is_empty() { "—" } else { t }));
                l.set_xalign(0.0);
                l.set_hexpand(true);
                util::ellipsize(&l);
                row.append(&l);
                let id = api::s(&p, "id").to_string();
                let restore = util::icon_button("undo", &tr("page.restore"));
                restore.add_css_class("ln-mini-btn");
                {
                    let (ws, id, items, space) = (ws.clone(), id.clone(), items.clone(), space.clone());
                    let rw = row.downgrade();
                    restore.connect_clicked(move |_| {
                        let (ws, id, items, space) = (ws.clone(), id.clone(), items.clone(), space.clone());
                        let rw = rw.clone();
                        glib::spawn_future_local(async move {
                            match api::post(&ws, &format!("/api/pages/{}/restore", api::enc(&id)), json!({})).await {
                                Ok(_) => {
                                    items.borrow_mut().retain(|x| api::s(x, "id") != id);
                                    if let Some(r) = rw.upgrade() {
                                        r.set_visible(false);
                                    }
                                    let _ = ctx().load_tree(&space, true).await;
                                }
                                Err(e) => util::toast_error(&e.text()),
                            }
                        });
                    });
                }
                row.append(&restore);
                let del = util::icon_button("trash", &tr("page.deleteForever"));
                del.add_css_class("ln-mini-btn");
                {
                    let (ws, id, items) = (ws.clone(), id.clone(), items.clone());
                    let rw = row.downgrade();
                    del.connect_clicked(move |_| {
                        let (ws, id, items) = (ws.clone(), id.clone(), items.clone());
                        let rw = rw.clone();
                        glib::spawn_future_local(async move {
                            if !dialogs::confirm(None, &tr("page.deleteForever"), &tr("trash.confirmDelete"), &tr("page.deleteForever"), true).await {
                                return;
                            }
                            match api::del(&ws, &format!("/api/trash/{}", api::enc(&id))).await {
                                Ok(_) => {
                                    items.borrow_mut().retain(|x| api::s(x, "id") != id);
                                    if let Some(r) = rw.upgrade() {
                                        r.set_visible(false);
                                    }
                                }
                                Err(e) => util::toast_error(&e.text()),
                            }
                        });
                    });
                }
                row.append(&del);
                let g = gtk::GestureClick::new();
                let id2 = id.clone();
                let dw = dwin.clone();
                g.connect_released(move |_, n, _, _| {
                    if n == 2 {
                        if let Some(m) = crate::app::main() {
                            m.workbench.open_page(&id2, true);
                        }
                        if let Some(d) = dw.upgrade() {
                            d.close();
                        }
                    }
                });
                row.add_controller(g);
                list.append(&row);
            }
        })
    };
    {
        let render = render.clone();
        search.connect_search_changed(move |_| render());
    }
    d.add_button(&tr("common.close"), "close", "");
    let dd = d.clone();
    glib::spawn_future_local(async move {
        if let Ok(r) = api::get(&ws, &format!("/api/spaces/{}/trash", api::enc(&sp.space.id))).await {
            *items.borrow_mut() = api::arr(&r, "pages").to_vec();
        }
        render();
        let _ = dd.run().await;
        dd.close();
    });
}

// ---------- 收件箱（同网页版 InboxButton.vue） ----------

pub fn open_inbox() {
    let ws = ctx().active();
    let d = dialogs::Dialog::new(None, &tr("inbox.title"), 480);
    d.window.set_default_height(520);
    let list = util::vbox(4);
    let sw = gtk::ScrolledWindow::new();
    sw.set_vexpand(true);
    sw.set_child(Some(&list));
    d.content.append(&sw);
    let read_all = d.add_button(&tr("inbox.readAll"), "readall", "");
    d.add_button(&tr("common.close"), "close", "");
    let dd = d.clone();
    glib::spawn_future_local(async move {
        let r = api::get_q(&ws, "/api/notifications", json!({"limit": 50})).await.unwrap_or(Value::Null);
        let items = api::arr(&r, "items").to_vec();
        if items.is_empty() {
            list.append(&util::empty_state("inbox", &tr("inbox.empty"), ""));
        }
        for n in &items {
            let kind = api::s(n, "kind");
            let actor = api::s(n, "actor_name");
            let detail = n.get("detail").cloned().unwrap_or(Value::Null);
            let text = match kind {
                "share" => crate::trf!("inbox.share", name = actor, role = tr(&format!("share.roles.{}", if api::s(&detail, "role").is_empty() { "viewer" } else { api::s(&detail, "role") }))),
                "comment" => crate::trf!("inbox.comment", name = actor),
                _ => crate::trf!("inbox.mention", name = actor),
            };
            let row = util::vbox(2);
            row.add_css_class("ln-side-item");
            let unread = n.get("read_at").map(|v| v.is_null() || v.as_i64() == Some(0)).unwrap_or(true);
            let l = gtk::Label::new(Some(&text));
            l.set_xalign(0.0);
            l.set_wrap(true);
            if unread {
                l.add_css_class("ln-bold");
            }
            row.append(&l);
            let pt = api::s(n, "page_title");
            let ph = util::hbox(6);
            ph.append(&pageicon::icon_widget_kind(api::s(n, "page_icon"), api::s(n, "page_kind"), 14));
            let sub = util::muted(&format!("{}  ·  {}", if pt.is_empty() { tr("common.untitled") } else { pt.to_string() }, util::format_time(api::i(n, "created_at"))));
            sub.add_css_class("ln-small");
            ph.append(&sub);
            row.append(&ph);
            if kind == "comment" && !api::s(&detail, "excerpt").is_empty() {
                let ex = util::muted(api::s(&detail, "excerpt"));
                ex.add_css_class("ln-small");
                row.append(&ex);
            }
            let pid = api::s(n, "page_id").to_string();
            let nid = api::s(n, "id").to_string();
            let ws2 = ws.clone();
            let g = gtk::GestureClick::new();
            let dw = dd.window.downgrade();
            g.connect_released(move |_, _, _, _| {
                let ws2 = ws2.clone();
                let nid = nid.clone();
                if unread {
                    ctx().set_unread((ctx().unread() - 1).max(0));
                }
                glib::spawn_future_local(async move {
                    let _ = api::post(&ws2, "/api/notifications/read", json!({"ids": [nid]})).await;
                });
                if !pid.is_empty() {
                    if let Some(m) = crate::app::main() {
                        m.workbench.open_page(&pid, false);
                    }
                }
                if let Some(d) = dw.upgrade() {
                    d.close();
                }
            });
            row.add_controller(g);
            list.append(&row);
        }
        {
            let ws = ws.clone();
            read_all.connect_clicked(move |_| {
                let ws = ws.clone();
                glib::spawn_future_local(async move {
                    if api::post(&ws, "/api/notifications/read", json!({"all": true})).await.is_ok() {
                        ctx().set_unread(0);
                    }
                });
            });
        }
        let _ = dd.run().await;
        dd.close();
    });
}
