//! 主区：多标签与分屏（docs/desktop.md §13.8）。
//!
//! - 布局是一棵二叉树：叶子是标签组（自己的标签栏 + 一个内容区），分支是横向或纵向分屏（GtkPaned），可任意嵌套。
//! - 每个标签组只为当前标签建视图；不可见的标签只留 `{kind, ws, page, scroll, sel}`，视图与页面数据全部释放（§14.8）。
//! - 标签：Ctrl+T 新标签、Ctrl+W 关闭、Ctrl+Shift+T 恢复、中键关闭、拖动排序、固定；拖到内容区四边 = 分屏，
//!   拖到另一组的标签栏 = 移过去；页面树节点拖进来 = 在那里打开。前进 / 后退按标签记历史。
//! - 布局按工作区记在客户端设置 `layouts.<工作区>`。

use std::cell::{Cell, RefCell};
use std::rc::{Rc, Weak};

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::ctx::ctx;
use crate::core::{api, icons, tr};
use crate::features::page::PageView;
use crate::widgets::util;

/// 标签里的视图。
pub trait TabView {
    fn widget(&self) -> gtk::Widget;
    fn title(&self) -> String;
    fn icon(&self) -> String;
    /// 轻量状态（滚动位置、选区），标签不可见或保存布局时记下。
    fn state(&self) -> Value {
        Value::Null
    }
    fn focus(&self) {}
    /// 视图将被丢弃：提交未保存的改动、断开信号与订阅。
    fn close(&self) {}
    fn page(&self) -> Option<Rc<PageView>> {
        None
    }
    fn reload(&self) {}
    fn external_change(&self, _pages: &[String]) {}
    fn shortcut(&self, _name: &str) -> bool {
        false
    }
}

/// 一个标签的轻量描述。
#[derive(Clone, Debug, Default)]
pub struct Tab {
    pub id: u64,
    /// page | graph | file | new
    pub kind: String,
    pub target: String,
    pub title: String,
    pub icon: String,
    pub pinned: bool,
    pub state: Value,
    pub extra: Value,
    pub back: Vec<(String, String, Value)>,
    pub forward: Vec<(String, String, Value)>,
}

impl Tab {
    fn to_json(&self) -> Value {
        json!({"kind": self.kind, "target": self.target, "title": self.title, "icon": self.icon, "pinned": self.pinned, "state": self.state, "extra": self.extra})
    }

    fn from_json(v: &Value) -> Tab {
        Tab {
            id: next_id(),
            kind: api::s(v, "kind").to_string(),
            target: api::s(v, "target").to_string(),
            title: api::s(v, "title").to_string(),
            icon: api::s(v, "icon").to_string(),
            pinned: api::b(v, "pinned"),
            state: v.get("state").cloned().unwrap_or(Value::Null),
            extra: v.get("extra").cloned().unwrap_or(Value::Null),
            ..Default::default()
        }
    }
}

thread_local! {
    static NEXT: Cell<u64> = const { Cell::new(0) };
}

fn next_id() -> u64 {
    NEXT.with(|n| {
        n.set(n.get() + 1);
        n.get()
    })
}

/// 标签组。
pub struct Group {
    pub id: u64,
    pub root: gtk::Box,
    strip: gtk::Box,
    strip_tabs: gtk::Box,
    content: gtk::Overlay,
    holder: gtk::Box,
    drop_hint: gtk::Box,
    end_controls: gtk::WindowControls,
    pub tabs: RefCell<Vec<Tab>>,
    pub active: Cell<usize>,
    view: RefCell<Option<Rc<dyn TabView>>>,
    wb: Weak<Workbench>,
}

enum Node {
    Leaf(Rc<Group>),
    Split { vertical: bool, ratio: f64, a: Box<Node>, b: Box<Node> },
}

pub struct Workbench {
    pub root: gtk::Box,
    tree: RefCell<Option<Node>>,
    focused: Cell<u64>,
    closed: RefCell<Vec<Tab>>,
    on_active: RefCell<Vec<Rc<dyn Fn()>>>,
    me: RefCell<Weak<Workbench>>,
    pub ws: RefCell<String>,
}

impl Workbench {
    pub fn new() -> Rc<Self> {
        let root = util::vbox(0);
        root.set_hexpand(true);
        root.set_vexpand(true);
        root.add_css_class("ln-pane");
        let wb = Rc::new(Workbench { root, tree: RefCell::new(None), focused: Cell::new(0), closed: RefCell::new(Vec::new()), on_active: RefCell::new(Vec::new()), me: RefCell::new(Weak::new()), ws: RefCell::new(String::new()) });
        wb.me.replace(Rc::downgrade(&wb));
        wb
    }

    pub fn connect_active_changed(&self, f: impl Fn() + 'static) {
        self.on_active.borrow_mut().push(Rc::new(f));
    }

    fn fire_active(&self) {
        let l: Vec<Rc<dyn Fn()>> = self.on_active.borrow().clone();
        for f in l {
            f();
        }
    }

    fn new_group(&self) -> Rc<Group> {
        let id = next_id();
        let root = util::vbox(0);
        root.set_hexpand(true);
        root.set_vexpand(true);
        let handle = gtk::WindowHandle::new();
        let strip = util::hbox(0);
        strip.add_css_class("ln-tabstrip");
        let sc = gtk::ScrolledWindow::new();
        sc.set_vscrollbar_policy(gtk::PolicyType::Never);
        sc.set_hscrollbar_policy(gtk::PolicyType::External);
        sc.set_hexpand(true);
        sc.set_propagate_natural_height(true);
        let strip_tabs = util::hbox(0);
        sc.set_child(Some(&strip_tabs));
        strip.append(&sc);
        let add = util::icon_button("plus", &tr("linux.tabs.new"));
        add.add_css_class("ln-mini-btn");
        add.set_valign(gtk::Align::Center);
        strip.append(&add);
        let end_controls = gtk::WindowControls::new(gtk::PackType::End);
        end_controls.set_visible(false);
        strip.append(&end_controls);
        handle.set_child(Some(&strip));
        root.append(&handle);
        let content = gtk::Overlay::new();
        content.set_vexpand(true);
        content.set_hexpand(true);
        let holder = util::vbox(0);
        holder.set_vexpand(true);
        holder.set_hexpand(true);
        content.set_child(Some(&holder));
        let drop_hint = util::vbox(0);
        drop_hint.add_css_class("ln-split-drop");
        drop_hint.set_can_target(false);
        drop_hint.set_visible(false);
        content.add_overlay(&drop_hint);
        root.append(&content);
        let g = Rc::new(Group {
            id,
            root,
            strip,
            strip_tabs,
            content,
            holder,
            drop_hint,
            end_controls,
            tabs: RefCell::new(Vec::new()),
            active: Cell::new(0),
            view: RefCell::new(None),
            wb: self.me.borrow().clone(),
        });
        {
            let gw = Rc::downgrade(&g);
            add.connect_clicked(move |_| {
                if let Some(g) = gw.upgrade() {
                    if let Some(wb) = g.wb.upgrade() {
                        wb.focused.set(g.id);
                        wb.new_tab();
                    }
                }
            });
        }
        // 点进内容区 = 这个组成为当前组
        let click = gtk::GestureClick::new();
        click.set_propagation_phase(gtk::PropagationPhase::Capture);
        {
            let gw = Rc::downgrade(&g);
            click.connect_pressed(move |_, _, _, _| {
                if let Some(g) = gw.upgrade() {
                    if let Some(wb) = g.wb.upgrade() {
                        if wb.focused.get() != g.id {
                            wb.focused.set(g.id);
                            wb.fire_active();
                        }
                    }
                }
            });
        }
        g.root.add_controller(click);
        g.install_drop();
        g
    }

    // ---------- 布局 ----------

    fn groups(&self) -> Vec<Rc<Group>> {
        fn walk(n: &Node, out: &mut Vec<Rc<Group>>) {
            match n {
                Node::Leaf(g) => out.push(g.clone()),
                Node::Split { a, b, .. } => {
                    walk(a, out);
                    walk(b, out);
                }
            }
        }
        let mut out = Vec::new();
        if let Some(t) = self.tree.borrow().as_ref() {
            walk(t, &mut out);
        }
        out
    }

    fn group(&self, id: u64) -> Option<Rc<Group>> {
        self.groups().into_iter().find(|g| g.id == id)
    }

    /// 当前组（没有就建一个）。
    pub fn current_group(&self) -> Rc<Group> {
        if let Some(g) = self.group(self.focused.get()) {
            return g;
        }
        if let Some(g) = self.groups().into_iter().next() {
            self.focused.set(g.id);
            return g;
        }
        let g = self.new_group();
        self.tree.replace(Some(Node::Leaf(g.clone())));
        self.focused.set(g.id);
        self.rebuild();
        g
    }

    /// 按树重建控件层级（分屏变化后）。各组的根控件先从旧父级上取下来再挂到新位置，视图不重建。
    fn rebuild(&self) {
        for g in self.groups() {
            if let Some(p) = g.root.parent() {
                if let Some(paned) = p.downcast_ref::<gtk::Paned>() {
                    if paned.start_child().as_ref() == Some(g.root.upcast_ref()) {
                        paned.set_start_child(None::<&gtk::Widget>);
                    } else {
                        paned.set_end_child(None::<&gtk::Widget>);
                    }
                } else if let Some(b) = p.downcast_ref::<gtk::Box>() {
                    b.remove(&g.root);
                }
            }
        }
        util::clear_box(&self.root);
        fn build(n: &Node) -> gtk::Widget {
            match n {
                Node::Leaf(g) => g.root.clone().upcast(),
                Node::Split { vertical, ratio, a, b } => {
                    let p = gtk::Paned::new(if *vertical { gtk::Orientation::Vertical } else { gtk::Orientation::Horizontal });
                    p.add_css_class("ln-split");
                    p.set_start_child(Some(&build(a)));
                    p.set_end_child(Some(&build(b)));
                    p.set_shrink_start_child(false);
                    p.set_shrink_end_child(false);
                    let r = *ratio;
                    let vert = *vertical;
                    p.connect_realize(move |p| {
                        let p = p.clone();
                        glib::idle_add_local_once(move || {
                            let total = if vert { p.height() } else { p.width() };
                            if total > 0 {
                                p.set_position((total as f64 * r) as i32);
                            }
                        });
                    });
                    p.upcast()
                }
            }
        }
        if let Some(t) = self.tree.borrow().as_ref() {
            let w = build(t);
            w.set_hexpand(true);
            w.set_vexpand(true);
            self.root.append(&w);
        }
        // 窗口按钮放在右上角的标签组
        fn top_right(n: &Node) -> Option<Rc<Group>> {
            match n {
                Node::Leaf(g) => Some(g.clone()),
                Node::Split { vertical, a, b, .. } => {
                    if *vertical {
                        top_right(a)
                    } else {
                        top_right(b)
                    }
                }
            }
        }
        let tr_id = self.tree.borrow().as_ref().and_then(top_right).map(|g| g.id);
        for g in self.groups() {
            g.end_controls.set_visible(Some(g.id) == tr_id);
        }
    }

    /// 在当前组旁边分屏，把 `tab` 放进新组。
    fn split(&self, target: &Rc<Group>, zone: &str, tab: Tab) {
        let ng = self.new_group();
        let vertical = matches!(zone, "top" | "bottom");
        let new_first = matches!(zone, "left" | "top");
        fn replace(n: Node, target: u64, ng: &Rc<Group>, vertical: bool, new_first: bool) -> Node {
            match n {
                Node::Leaf(g) if g.id == target => {
                    let old = Box::new(Node::Leaf(g));
                    let new = Box::new(Node::Leaf(ng.clone()));
                    if new_first {
                        Node::Split { vertical, ratio: 0.5, a: new, b: old }
                    } else {
                        Node::Split { vertical, ratio: 0.5, a: old, b: new }
                    }
                }
                Node::Split { vertical: v, ratio, a, b } => Node::Split { vertical: v, ratio, a: Box::new(replace(*a, target, ng, vertical, new_first)), b: Box::new(replace(*b, target, ng, vertical, new_first)) },
                other => other,
            }
        }
        let t = self.tree.borrow_mut().take();
        if let Some(t) = t {
            self.tree.replace(Some(replace(t, target.id, &ng, vertical, new_first)));
        }
        self.rebuild();
        ng.tabs.borrow_mut().push(tab);
        ng.active.set(0);
        ng.show_active();
        self.focused.set(ng.id);
        self.fire_active();
    }

    /// 组里没有标签了：从树上去掉（最后一个组保留，显示新标签页）。
    fn remove_group(&self, gid: u64) {
        if self.groups().len() <= 1 {
            return;
        }
        fn prune(n: Node, gid: u64) -> Option<Node> {
            match n {
                Node::Leaf(g) if g.id == gid => {
                    g.drop_view();
                    None
                }
                Node::Split { vertical, ratio, a, b } => match (prune(*a, gid), prune(*b, gid)) {
                    (Some(a), Some(b)) => Some(Node::Split { vertical, ratio, a: Box::new(a), b: Box::new(b) }),
                    (Some(x), None) | (None, Some(x)) => Some(x),
                    (None, None) => None,
                },
                other => Some(other),
            }
        }
        let t = self.tree.borrow_mut().take();
        if let Some(t) = t {
            self.tree.replace(prune(t, gid));
        }
        if self.focused.get() == gid {
            self.focused.set(self.groups().first().map(|g| g.id).unwrap_or(0));
        }
        self.rebuild();
        self.fire_active();
    }

    // ---------- 打开 ----------

    /// 打开页面：`new_tab` 为真时新开标签，否则在当前标签里导航（记历史）。
    pub fn open_page(&self, page: &str, new_tab: bool) {
        self.open(Tab { id: next_id(), kind: "page".into(), target: page.into(), ..Default::default() }, new_tab);
    }

    pub fn open_graph(&self) {
        // 已经开着全库图谱就切过去
        for g in self.groups() {
            let idx = g.tabs.borrow().iter().position(|t| t.kind == "graph");
            if let Some(i) = idx {
                self.focused.set(g.id);
                g.activate(i);
                return;
            }
        }
        self.open(Tab { id: next_id(), kind: "graph".into(), title: tr("linux.graph.title"), icon: "graph".into(), ..Default::default() }, true);
    }

    pub fn open_file(&self, file: &Value, new_tab: bool) {
        let id = api::s(file, "id").to_string();
        let name = api::s(file, "name").to_string();
        self.open(Tab { id: next_id(), kind: "file".into(), target: id, title: name, icon: "file".into(), extra: file.clone(), ..Default::default() }, new_tab);
    }

    pub fn new_tab(&self) {
        self.open(Tab { id: next_id(), kind: "new".into(), title: tr("linux.tabs.new"), ..Default::default() }, true);
    }

    fn open(&self, tab: Tab, new_tab: bool) {
        let g = self.current_group();
        let cur_kind = g.tabs.borrow().get(g.active.get()).map(|t| (t.kind.clone(), t.pinned));
        match cur_kind {
            Some((k, pinned)) if !new_tab && !pinned && k != "graph" => {
                g.navigate(tab);
            }
            _ => {
                let at = if g.tabs.borrow().is_empty() { 0 } else { g.active.get() + 1 };
                g.store_state();
                g.tabs.borrow_mut().insert(at, tab);
                g.active.set(at);
                g.show_active();
            }
        }
        self.fire_active();
    }

    /// 用打开页面的方式响应一个链接（Ctrl 点击新标签打开）。
    pub fn open_link(&self, page: &str, ctrl: bool) {
        self.open_page(page, ctrl);
    }

    pub fn active_group_view(&self) -> Option<Rc<dyn TabView>> {
        self.group(self.focused.get()).and_then(|g| g.view.borrow().clone())
    }

    /// 当前标签里的页面视图（右侧面板、命令用）。
    pub fn active_page(&self) -> Option<Rc<PageView>> {
        self.active_group_view().and_then(|v| v.page())
    }

    pub fn active_title(&self) -> String {
        self.active_group_view().map(|v| v.title()).unwrap_or_default()
    }

    pub fn close_active(&self) {
        let g = self.current_group();
        let i = g.active.get();
        g.close_tab(i);
    }

    pub fn reopen_closed(&self) {
        let t = self.closed.borrow_mut().pop();
        if let Some(mut t) = t {
            t.id = next_id();
            self.open(t, true);
        }
    }

    pub fn cycle(&self, dir: i32) {
        let g = self.current_group();
        let n = g.tabs.borrow().len() as i32;
        if n == 0 {
            return;
        }
        let i = (g.active.get() as i32 + dir).rem_euclid(n) as usize;
        g.activate(i);
    }

    pub fn split_active(&self, vertical: bool) {
        let g = self.current_group();
        let tab = g.tabs.borrow().get(g.active.get()).cloned().map(|mut t| {
            t.id = next_id();
            t.back.clear();
            t.forward.clear();
            t
        });
        let tab = tab.unwrap_or(Tab { id: next_id(), kind: "new".into(), title: tr("linux.tabs.new"), ..Default::default() });
        self.split(&g, if vertical { "bottom" } else { "right" }, tab);
    }

    pub fn go_back(&self) {
        self.current_group().history(true);
    }

    pub fn go_forward(&self) {
        self.current_group().history(false);
    }

    pub fn pin_active(&self) {
        let g = self.current_group();
        {
            let mut tabs = g.tabs.borrow_mut();
            if let Some(t) = tabs.get_mut(g.active.get()) {
                t.pinned = !t.pinned;
            }
        }
        g.refresh_strip();
    }

    /// 页面标题、图标变了：刷新所有组的标签栏。
    pub fn refresh_labels(&self) {
        for g in self.groups() {
            g.sync_title();
            g.refresh_strip();
        }
    }

    pub fn external_change(&self, pages: &[String]) {
        for g in self.groups() {
            if let Some(v) = g.view.borrow().clone() {
                v.external_change(pages);
            }
        }
    }

    pub fn reload_all(&self) {
        for g in self.groups() {
            if let Some(v) = g.view.borrow().clone() {
                v.reload();
            }
        }
    }

    /// 当前组的视图处理快捷键（查找、保存等）。
    pub fn shortcut(&self, name: &str) -> bool {
        self.active_group_view().map(|v| v.shortcut(name)).unwrap_or(false)
    }

    /// 页面被删除（移进回收站）：关闭指向它的标签。
    pub fn page_removed(&self, page: &str) {
        for g in self.groups() {
            let idx: Vec<usize> = g.tabs.borrow().iter().enumerate().filter(|(_, t)| t.kind == "page" && t.target == page).map(|(i, _)| i).collect();
            for i in idx.into_iter().rev() {
                g.close_tab(i);
            }
        }
    }

    // ---------- 持久化 ----------

    pub fn save_layout(&self) {
        let ws = self.ws.borrow().clone();
        // 已经清空（切换工作区时先保存再清空，恢复新工作区时又会走到这里）：不能把空布局写回去盖掉刚存的
        if ws.is_empty() || self.tree.borrow().is_none() {
            return;
        }
        fn ser(n: &Node, focused: u64) -> Value {
            match n {
                Node::Leaf(g) => {
                    g.store_state();
                    let tabs: Vec<Value> = g.tabs.borrow().iter().filter(|t| t.kind != "new").map(|t| t.to_json()).collect();
                    json!({"tabs": tabs, "active": g.active.get(), "focused": g.id == focused})
                }
                Node::Split { vertical, ratio, a, b } => json!({"split": if *vertical { "v" } else { "h" }, "ratio": ratio, "a": ser(a, focused), "b": ser(b, focused)}),
            }
        }
        let v = self.tree.borrow().as_ref().map(|t| ser(t, self.focused.get())).unwrap_or(Value::Null);
        ctx().update_settings(json!({"layouts": {ws: v}}));
    }

    /// 切换到某个工作区：先保存并清空旧布局（释放全部视图），再恢复这个工作区的布局。
    pub fn restore_layout(&self, ws: &str) {
        if *self.ws.borrow() != ws && !self.ws.borrow().is_empty() {
            self.save_layout();
        }
        self.clear();
        self.ws.replace(ws.to_string());
        let v = ctx().setting(&format!("layouts.{ws}"));
        let mut focus = 0;
        fn de(wb: &Workbench, v: &Value, focus: &mut u64) -> Option<Node> {
            if let Some(s) = v.get("split").and_then(Value::as_str) {
                let a = de(wb, v.get("a")?, focus);
                let b = de(wb, v.get("b")?, focus);
                return match (a, b) {
                    (Some(a), Some(b)) => Some(Node::Split { vertical: s == "v", ratio: v.get("ratio").and_then(Value::as_f64).unwrap_or(0.5).clamp(0.1, 0.9), a: Box::new(a), b: Box::new(b) }),
                    (Some(x), None) | (None, Some(x)) => Some(x),
                    _ => None,
                };
            }
            let tabs: Vec<Tab> = api::arr(v, "tabs").iter().map(Tab::from_json).filter(|t| !t.kind.is_empty()).collect();
            if tabs.is_empty() {
                return None;
            }
            let g = wb.new_group();
            let n = tabs.len();
            *g.tabs.borrow_mut() = tabs;
            g.active.set((api::i(v, "active").max(0) as usize).min(n - 1));
            if api::b(v, "focused") {
                *focus = g.id;
            }
            Some(Node::Leaf(g))
        }
        let restore = ctx().setting_str("startup_open", "last_tabs") == "last_tabs";
        let tree = if restore { de(self, &v, &mut focus) } else { None };
        match tree {
            Some(t) => {
                self.tree.replace(Some(t));
                self.rebuild();
                for g in self.groups() {
                    g.show_active();
                }
                if focus != 0 {
                    self.focused.set(focus);
                }
            }
            None => {
                let g = self.current_group();
                g.tabs.borrow_mut().push(Tab { id: next_id(), kind: "new".into(), title: tr("linux.tabs.new"), ..Default::default() });
                g.show_active();
            }
        }
        self.fire_active();
    }

    /// 释放全部标签视图（切换工作区、自测）。
    pub fn clear(&self) {
        for g in self.groups() {
            g.drop_view();
        }
        self.tree.replace(None);
        util::clear_box(&self.root);
        self.closed.borrow_mut().clear();
    }

    /// 没有任何工作区：显示欢迎页。
    pub fn show_welcome(&self) {
        self.clear();
        self.ws.replace(String::new());
        self.root.append(&crate::features::workspace::welcome_view());
    }

    /// 自测：所有标签数与存活视图数。
    pub fn counts(&self) -> (usize, usize) {
        let gs = self.groups();
        (gs.iter().map(|g| g.tabs.borrow().len()).sum(), gs.iter().filter(|g| g.view.borrow().is_some()).count())
    }
}

impl Group {
    /// 当前标签的视图状态记进标签。
    fn store_state(&self) {
        if let Some(v) = self.view.borrow().as_ref() {
            let st = v.state();
            let mut tabs = self.tabs.borrow_mut();
            if let Some(t) = tabs.get_mut(self.active.get()) {
                if !st.is_null() {
                    t.state = st;
                }
                let title = v.title();
                if !title.is_empty() {
                    t.title = title;
                }
                t.icon = v.icon();
            }
        }
    }

    fn drop_view(&self) {
        self.store_state();
        if let Some(v) = self.view.replace(None) {
            v.close();
            util::clear_box(&self.holder);
        }
    }

    fn sync_title(&self) {
        if let Some(v) = self.view.borrow().as_ref() {
            let mut tabs = self.tabs.borrow_mut();
            if let Some(t) = tabs.get_mut(self.active.get()) {
                t.title = v.title();
                t.icon = v.icon();
            }
        }
    }

    /// 显示当前标签：丢掉旧视图，建新视图。
    pub fn show_active(self: &Rc<Self>) {
        if let Some(v) = self.view.replace(None) {
            v.close();
        }
        util::clear_box(&self.holder);
        let tab = self.tabs.borrow().get(self.active.get()).cloned();
        let Some(tab) = tab else {
            self.refresh_strip();
            return;
        };
        let wb = self.wb.clone();
        let gid = self.id;
        let view: Rc<dyn TabView> = match tab.kind.as_str() {
            "page" => PageView::new(&tab.target, &tab.state),
            "graph" => crate::features::graph::GraphView::new_tab(),
            "file" => crate::features::preview::FilePreview::new(&tab.extra),
            _ => crate::features::workspace::NewTabView::new(),
        };
        let w = view.widget();
        w.set_vexpand(true);
        w.set_hexpand(true);
        self.holder.append(&w);
        self.view.replace(Some(view));
        self.refresh_strip();
        // 视图标题异步加载完以后刷新标签栏
        glib::timeout_add_local_once(std::time::Duration::from_millis(400), move || {
            if let Some(wb) = wb.upgrade() {
                if let Some(g) = wb.group(gid) {
                    g.sync_title();
                    g.refresh_strip();
                    wb.fire_active();
                }
            }
        });
    }

    pub fn activate(self: &Rc<Self>, i: usize) {
        if i >= self.tabs.borrow().len() {
            return;
        }
        if i != self.active.get() || self.view.borrow().is_none() {
            self.store_state();
            self.active.set(i);
            self.show_active();
        }
        if let Some(wb) = self.wb.upgrade() {
            wb.focused.set(self.id);
            wb.fire_active();
        }
        if let Some(v) = self.view.borrow().clone() {
            v.focus();
        }
    }

    /// 当前标签里换一个目标（记历史）。
    fn navigate(self: &Rc<Self>, tab: Tab) {
        self.store_state();
        {
            let mut tabs = self.tabs.borrow_mut();
            let i = self.active.get();
            if let Some(cur) = tabs.get_mut(i) {
                if cur.kind == tab.kind && cur.target == tab.target {
                    return;
                }
                if cur.kind != "new" {
                    let entry = (cur.kind.clone(), cur.target.clone(), cur.state.clone());
                    cur.back.push(entry);
                    if cur.back.len() > 50 {
                        cur.back.remove(0);
                    }
                }
                cur.forward.clear();
                cur.kind = tab.kind;
                cur.target = tab.target;
                cur.title = tab.title;
                cur.icon = tab.icon;
                cur.state = Value::Null;
                cur.extra = tab.extra;
            }
        }
        self.show_active();
    }

    fn history(self: &Rc<Self>, back: bool) {
        self.store_state();
        let moved = {
            let mut tabs = self.tabs.borrow_mut();
            let i = self.active.get();
            let Some(cur) = tabs.get_mut(i) else { return };
            let next = if back { cur.back.pop() } else { cur.forward.pop() };
            match next {
                Some((k, t, s)) => {
                    let here = (cur.kind.clone(), cur.target.clone(), cur.state.clone());
                    if back {
                        cur.forward.push(here);
                    } else {
                        cur.back.push(here);
                    }
                    cur.kind = k;
                    cur.target = t;
                    cur.state = s;
                    true
                }
                None => false,
            }
        };
        if moved {
            self.show_active();
        }
    }

    fn close_tab(self: &Rc<Self>, i: usize) {
        let Some(wb) = self.wb.upgrade() else { return };
        let len = self.tabs.borrow().len();
        if i >= len {
            return;
        }
        if i == self.active.get() {
            self.store_state();
            if let Some(v) = self.view.replace(None) {
                v.close();
            }
            util::clear_box(&self.holder);
        }
        let t = self.tabs.borrow_mut().remove(i);
        if t.kind != "new" {
            let mut c = wb.closed.borrow_mut();
            c.push(t);
            if c.len() > 30 {
                c.remove(0);
            }
        }
        let n = self.tabs.borrow().len();
        if n == 0 {
            if wb.groups().len() > 1 {
                wb.remove_group(self.id);
                return;
            }
            self.tabs.borrow_mut().push(Tab { id: next_id(), kind: "new".into(), title: tr("linux.tabs.new"), ..Default::default() });
            self.active.set(0);
            self.show_active();
        } else {
            let a = self.active.get();
            if i < a {
                self.active.set(a - 1);
                self.refresh_strip();
            } else if i == a {
                self.active.set(a.min(n - 1));
                self.show_active();
            } else {
                self.refresh_strip();
            }
        }
        wb.fire_active();
    }

    /// 重画标签栏。
    fn refresh_strip(self: &Rc<Self>) {
        util::clear_box(&self.strip_tabs);
        let tabs = self.tabs.borrow().clone();
        let active = self.active.get();
        for (i, t) in tabs.iter().enumerate() {
            let tb = util::hbox(6);
            tb.add_css_class("ln-tab");
            if i == active {
                tb.add_css_class("active");
            }
            if t.pinned {
                tb.add_css_class("pinned");
            }
            let icon = if t.icon.is_empty() {
                match t.kind.as_str() {
                    "graph" => "graph".to_string(),
                    "file" => "file".to_string(),
                    "new" => "plus".to_string(),
                    _ => "page".to_string(),
                }
            } else {
                t.icon.clone()
            };
            tb.append(&crate::widgets::pageicon::icon_widget(&icon, 15));
            if !t.pinned {
                let title = if t.title.is_empty() { tr("common.untitled") } else { t.title.clone() };
                let l = gtk::Label::new(Some(&title));
                util::ellipsize(&l);
                l.set_max_width_chars(22);
                tb.append(&l);
                let x = util::icon_button("close", &tr("common.close"));
                x.add_css_class("ln-mini-btn");
                let gw = Rc::downgrade(self);
                let tid = t.id;
                x.connect_clicked(move |_| {
                    if let Some(g) = gw.upgrade() {
                        let idx = g.tabs.borrow().iter().position(|t| t.id == tid);
                        if let Some(i) = idx {
                            g.close_tab(i);
                        }
                    }
                });
                tb.append(&x);
            } else {
                tb.set_tooltip_text(Some(&t.title));
            }
            let click = gtk::GestureClick::new();
            click.set_button(0);
            {
                let gw = Rc::downgrade(self);
                let tid = t.id;
                click.connect_released(move |c, _, _, _| {
                    let Some(g) = gw.upgrade() else { return };
                    let Some(i) = g.tabs.borrow().iter().position(|t| t.id == tid) else { return };
                    match c.current_button() {
                        2 => g.close_tab(i),
                        3 => {}
                        _ => g.activate(i),
                    }
                });
            }
            tb.add_controller(click);
            // 右键菜单：固定、关闭其他、向右 / 向下分屏
            {
                let gw = Rc::downgrade(self);
                let tid = t.id;
                let pinned = t.pinned;
                crate::widgets::menu::attach_context(&tb, move || {
                    let gw = gw.clone();
                    let mut items = Vec::new();
                    let g1 = gw.clone();
                    items.push(crate::widgets::menu::Item::new(if pinned { "linux.tabs.unpin" } else { "linux.tabs.pin" }, "pin", move || {
                        if let Some(g) = g1.upgrade() {
                            if let Some(t) = g.tabs.borrow_mut().iter_mut().find(|t| t.id == tid) {
                                t.pinned = !t.pinned;
                            }
                            g.refresh_strip();
                        }
                    }));
                    let g2 = gw.clone();
                    items.push(crate::widgets::menu::Item::new("linux.tabs.split_right", "columns", move || {
                        if let Some(g) = g2.upgrade() {
                            if let (Some(wb), Some(t)) = (g.wb.upgrade(), g.tabs.borrow().iter().find(|t| t.id == tid).cloned()) {
                                let mut t = t;
                                t.id = next_id();
                                wb.split(&g, "right", t);
                            }
                        }
                    }));
                    let g3 = gw.clone();
                    items.push(crate::widgets::menu::Item::new("linux.tabs.split_down", "table", move || {
                        if let Some(g) = g3.upgrade() {
                            if let (Some(wb), Some(t)) = (g.wb.upgrade(), g.tabs.borrow().iter().find(|t| t.id == tid).cloned()) {
                                let mut t = t;
                                t.id = next_id();
                                wb.split(&g, "bottom", t);
                            }
                        }
                    }));
                    items.push(crate::widgets::menu::Item::separator());
                    let g4 = gw.clone();
                    items.push(crate::widgets::menu::Item::new("linux.tabs.close_others", "close", move || {
                        if let Some(g) = g4.upgrade() {
                            loop {
                                let idx = g.tabs.borrow().iter().position(|t| t.id != tid && !t.pinned);
                                match idx {
                                    Some(i) => g.close_tab(i),
                                    None => break,
                                }
                            }
                        }
                    }));
                    let g5 = gw.clone();
                    items.push(crate::widgets::menu::Item::new("common.close", "close", move || {
                        if let Some(g) = g5.upgrade() {
                            let idx = g.tabs.borrow().iter().position(|t| t.id == tid);
                            if let Some(i) = idx {
                                g.close_tab(i);
                            }
                        }
                    }));
                    items
                });
            }
            // 拖动标签：排序、移到别的组、拖到内容区边缘分屏
            let ds = gtk::DragSource::new();
            ds.set_actions(gdk::DragAction::MOVE);
            {
                let gid = self.id;
                let tid = t.id;
                ds.connect_prepare(move |_, _, _| Some(gdk::ContentProvider::for_value(&format!("ln-tab:{gid}:{tid}").to_value())));
            }
            tb.add_controller(ds);
            let dt = gtk::DropTarget::new(glib::types::Type::STRING, gdk::DragAction::MOVE | gdk::DragAction::COPY);
            {
                let gw = Rc::downgrade(self);
                let at = i;
                let tbw = tb.downgrade();
                dt.connect_enter(move |_, _, _| {
                    if let Some(t) = tbw.upgrade() {
                        t.add_css_class("drop-target");
                    }
                    gdk::DragAction::MOVE
                });
                let tbw2 = tb.downgrade();
                dt.connect_leave(move |_| {
                    if let Some(t) = tbw2.upgrade() {
                        t.remove_css_class("drop-target");
                    }
                });
                dt.connect_drop(move |_, v, _, _| {
                    let Some(g) = gw.upgrade() else { return false };
                    let Ok(s) = v.get::<String>() else { return false };
                    g.accept_drop(&s, Some(at), "center")
                });
            }
            tb.add_controller(dt);
            self.strip_tabs.append(&tb);
        }
    }

    /// 内容区接收拖放：标签（分屏 / 移动）与页面树节点（打开）。
    fn install_drop(self: &Rc<Self>) {
        let dt = gtk::DropTarget::new(glib::types::Type::STRING, gdk::DragAction::MOVE | gdk::DragAction::COPY);
        let zone: Rc<RefCell<String>> = Rc::new(RefCell::new(String::new()));
        {
            let gw = Rc::downgrade(self);
            let zone = zone.clone();
            dt.connect_motion(move |_, x, y| {
                let Some(g) = gw.upgrade() else { return gdk::DragAction::empty() };
                let (w, h) = (g.content.width() as f64, g.content.height() as f64);
                let z = if x < w * 0.22 {
                    "left"
                } else if x > w * 0.78 {
                    "right"
                } else if y < h * 0.22 {
                    "top"
                } else if y > h * 0.78 {
                    "bottom"
                } else {
                    "center"
                };
                *zone.borrow_mut() = z.to_string();
                g.show_hint(z);
                gdk::DragAction::MOVE
            });
        }
        {
            let gw = Rc::downgrade(self);
            dt.connect_leave(move |_| {
                if let Some(g) = gw.upgrade() {
                    g.drop_hint.set_visible(false);
                }
            });
        }
        {
            let gw = Rc::downgrade(self);
            let zone = zone.clone();
            dt.connect_drop(move |_, v, _, _| {
                let Some(g) = gw.upgrade() else { return false };
                g.drop_hint.set_visible(false);
                let Ok(s) = v.get::<String>() else { return false };
                let z = zone.borrow().clone();
                g.accept_drop(&s, None, &z)
            });
        }
        self.content.add_controller(dt);
    }

    fn show_hint(&self, zone: &str) {
        let (w, h) = (self.content.width(), self.content.height());
        let hint = &self.drop_hint;
        hint.set_visible(true);
        hint.set_halign(gtk::Align::Fill);
        hint.set_valign(gtk::Align::Fill);
        hint.set_size_request(-1, -1);
        match zone {
            "left" => {
                hint.set_halign(gtk::Align::Start);
                hint.set_size_request(w / 2, -1);
            }
            "right" => {
                hint.set_halign(gtk::Align::End);
                hint.set_size_request(w / 2, -1);
            }
            "top" => {
                hint.set_valign(gtk::Align::Start);
                hint.set_size_request(-1, h / 2);
            }
            "bottom" => {
                hint.set_valign(gtk::Align::End);
                hint.set_size_request(-1, h / 2);
            }
            _ => {}
        }
    }

    /// `ln-tab:<组>:<标签>` 或 `ln-page:<页面 id>`。
    fn accept_drop(self: &Rc<Self>, s: &str, at: Option<usize>, zone: &str) -> bool {
        let Some(wb) = self.wb.upgrade() else { return false };
        if let Some(rest) = s.strip_prefix("ln-page:") {
            let tab = Tab { id: next_id(), kind: "page".into(), target: rest.to_string(), ..Default::default() };
            if zone == "center" {
                wb.focused.set(self.id);
                wb.open(tab, true);
            } else {
                wb.split(self, zone, tab);
            }
            return true;
        }
        let Some(rest) = s.strip_prefix("ln-tab:") else { return false };
        let mut parts = rest.split(':');
        let (Some(gid), Some(tid)) = (parts.next().and_then(|x| x.parse::<u64>().ok()), parts.next().and_then(|x| x.parse::<u64>().ok())) else { return false };
        let Some(src) = wb.group(gid) else { return false };
        let Some(si) = src.tabs.borrow().iter().position(|t| t.id == tid) else { return false };
        if zone != "center" {
            if src.id == self.id && src.tabs.borrow().len() == 1 {
                return false;
            }
            let tab = src.tabs.borrow()[si].clone();
            src.close_tab(si);
            if let Some(t) = wb.closed.borrow_mut().last() {
                if t.id == tab.id {
                    wb.closed.borrow_mut().pop();
                }
            }
            let target = wb.group(self.id).unwrap_or_else(|| self.clone());
            wb.split(&target, zone, Tab { id: next_id(), ..tab });
            return true;
        }
        if src.id == self.id {
            // 同组排序
            let to = at.unwrap_or(self.tabs.borrow().len() - 1);
            if to == si {
                return false;
            }
            self.store_state();
            let t = self.tabs.borrow_mut().remove(si);
            let to = to.min(self.tabs.borrow().len());
            self.tabs.borrow_mut().insert(to, t);
            self.active.set(to);
            self.refresh_strip();
            return true;
        }
        let tab = src.tabs.borrow()[si].clone();
        src.close_tab(si);
        if let Some(t) = wb.closed.borrow_mut().last() {
            if t.id == tab.id {
                wb.closed.borrow_mut().pop();
            }
        }
        if wb.group(self.id).is_none() {
            return false;
        }
        self.store_state();
        let to = at.map(|a| a + 1).unwrap_or(self.tabs.borrow().len()).min(self.tabs.borrow().len());
        self.tabs.borrow_mut().insert(to, Tab { id: next_id(), ..tab });
        self.active.set(to);
        self.show_active();
        wb.focused.set(self.id);
        wb.fire_active();
        true
    }
}

/// 标签栏的图标：页面图标（emoji、lucide、核心图标）。
pub fn tab_icon(icon: &str) -> gtk::Widget {
    if icon.is_empty() {
        return icons::image("page", 15).upcast();
    }
    crate::widgets::pageicon::icon_widget(icon, 15)
}
