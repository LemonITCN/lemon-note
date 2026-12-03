//! 设置窗口（docs/desktop.md §14.2 最后一段、§14.7、§6.7）：独立原生窗口，左侧分类列表 + 右侧内容
//! （Notion 设置弹窗的样式）。分类与网页版设置中心逐项对应，另有客户端专属的分类：
//!
//! - 我的账号 / 外观 / 编辑器 / 文件与链接 / 日记与模板 / 快捷键 / 智能体 / 工作区与同步 / 本机 MCP / 关于；
//! - 云端工作区另有：安全 / 访问令牌 / 空间；是管理员时另有：成员与用户 / 系统设置 / 模型 / 备份 / 审计 / 运行状态。
//!
//! 每个分类页是一个函数，切换分类时整页重建；页面里的轮询定时器登记在 `timer()` 里，切换分类与关窗时一并取消，
//! 实时订阅同理（`sub()`），保证关窗后不留任何引用（§14.8）。
//!
//! 另外这里还提供页面级的两个对话框：历史版本（`history_dialog`）与分享（`share_dialog`）。

mod account;
mod admin;
mod backup;
mod client;
mod history;
mod share;
mod vault;

use std::cell::{Cell, RefCell};

use gtk::prelude::*;
use gtk::{gdk, glib};

use crate::core::ctx::ctx;
use crate::core::{icons, tr};
use crate::widgets::util;

pub use history::history_dialog;
pub use share::share_dialog;

thread_local! {
    static WINDOW: RefCell<Option<gtk::Window>> = const { RefCell::new(None) };
    static CONTENT: RefCell<Option<gtk::Box>> = const { RefCell::new(None) };
    static NAV: RefCell<Option<gtk::ListBox>> = const { RefCell::new(None) };
    static CURRENT: RefCell<String> = const { RefCell::new(String::new()) };
    static TIMERS: RefCell<Vec<glib::SourceId>> = const { RefCell::new(Vec::new()) };
    static SUBS: RefCell<Vec<u64>> = const { RefCell::new(Vec::new()) };
    /// 页面代数：切换分类或关窗时加一，异步回调据此判断自己是否还有效
    static GEN: Cell<u64> = const { Cell::new(0) };
}

/// 一个分类：(id, 文案键, 图标)。
type Cat = (&'static str, &'static str, &'static str);

fn categories() -> Vec<(String, Vec<Cat>)> {
    let ws = ctx().active_ws();
    let is_server = ws.as_ref().map(|w| !w.is_vault()).unwrap_or(false);
    let is_vault = ws.as_ref().map(|w| w.is_vault()).unwrap_or(false);
    let me = ctx().me();
    let name = me.get("display_name").and_then(|v| v.as_str()).unwrap_or("").to_string();
    let mut personal: Vec<Cat> = vec![("account", "settings.account", "user"), ("appearance", "settings.appearance", "palette"), ("editor", "linux.settings.editor", "edit")];
    if is_vault {
        personal.push(("files", "linux.settings.files", "folder"));
    }
    personal.push(("daily", "linux.settings.daily", "calendar"));
    personal.push(("shortcuts", "linux.settings.shortcuts", "key"));
    personal.push(("agent", "linux.settings.agent", "assistant"));
    if is_server {
        personal.push(("security", "settings.security", "shield"));
        personal.push(("tokens", "settings.tokens", "key"));
        personal.push(("spaces", "settings.spaces", "users"));
    }
    personal.push(("workspace", "linux.settings.workspace", "cloud"));
    if is_vault {
        personal.push(("mcp", "linux.settings.mcp", "plug"));
    }
    personal.push(("about", "linux.settings.about", "info"));
    let mut groups = vec![(if name.is_empty() { tr("settings.title") } else { name }, personal)];
    if is_server && ctx().is_admin() {
        groups.push((
            tr("settings.admin"),
            vec![("users", "settings.users", "users"), ("system", "settings.system", "settings"), ("ai", "settings.ai", "sparkle"), ("backup", "settings.backup", "cloud-up"), ("audit", "settings.audit", "history"), ("status", "settings.status", "server")],
        ));
    }
    groups
}

/// 打开设置窗口（已打开时切到指定分类）。
pub fn open(page: Option<&str>) {
    let page = page.unwrap_or("account").to_string();
    if let Some(w) = WINDOW.with(|w| w.borrow().clone()) {
        rebuild_nav(&page);
        if CURRENT.with(|c| *c.borrow() != page) {
            show(&page);
        }
        w.present();
        return;
    }
    let win = gtk::Window::builder().title(tr("settings.title")).default_width(980).default_height(680).build();
    win.add_css_class("ln-window");
    if let Some(p) = crate::app::main_window() {
        win.set_transient_for(Some(&p));
    }
    let hb = gtk::HeaderBar::new();
    win.set_titlebar(Some(&hb));
    let root = util::hbox(0);
    root.add_css_class("ln-root");
    let side = util::vbox(0);
    side.add_css_class("ln-settings-nav");
    side.set_size_request(220, -1);
    let nav = gtk::ListBox::new();
    nav.set_selection_mode(gtk::SelectionMode::Single);
    nav.add_css_class("ln-settings-nav");
    let nsw = gtk::ScrolledWindow::new();
    nsw.set_hscrollbar_policy(gtk::PolicyType::Never);
    nsw.set_vexpand(true);
    nsw.set_child(Some(&nav));
    side.append(&nsw);
    root.append(&side);
    let sw = gtk::ScrolledWindow::new();
    sw.set_hexpand(true);
    sw.set_vexpand(true);
    sw.set_hscrollbar_policy(gtk::PolicyType::Never);
    let content = util::vbox(0);
    content.set_margin_top(20);
    content.set_margin_bottom(40);
    content.set_margin_start(36);
    content.set_margin_end(36);
    sw.set_child(Some(&content));
    root.append(&sw);
    win.set_child(Some(&root));
    nav.connect_row_activated(|_, row| {
        let id = row.widget_name().to_string();
        if !id.is_empty() && id != CURRENT.with(|c| c.borrow().clone()) {
            show(&id);
        }
    });
    nav.connect_row_selected(|_, row| {
        if let Some(row) = row {
            let id = row.widget_name().to_string();
            if !id.is_empty() && id != CURRENT.with(|c| c.borrow().clone()) {
                show(&id);
            }
        }
    });
    let key = gtk::EventControllerKey::new();
    let ww = win.downgrade();
    key.connect_key_pressed(move |_, k, _, _| {
        if k == gdk::Key::Escape {
            if let Some(w) = ww.upgrade() {
                w.close();
            }
            return glib::Propagation::Stop;
        }
        glib::Propagation::Proceed
    });
    win.add_controller(key);
    win.connect_close_request(|_| {
        cleanup_page();
        WINDOW.with(|w| *w.borrow_mut() = None);
        CONTENT.with(|c| *c.borrow_mut() = None);
        NAV.with(|n| *n.borrow_mut() = None);
        CURRENT.with(|c| c.borrow_mut().clear());
        glib::Propagation::Proceed
    });
    WINDOW.with(|w| *w.borrow_mut() = Some(win.clone()));
    CONTENT.with(|c| *c.borrow_mut() = Some(content));
    NAV.with(|n| *n.borrow_mut() = Some(nav));
    rebuild_nav(&page);
    if CURRENT.with(|c| *c.borrow() != page) {
        show(&page);
    }
    win.present();
    // 别让第一个可选中的文字（版本号等）拿到焦点被全选
    gtk::prelude::GtkWindowExt::set_focus(&win, None::<&gtk::Widget>);
}

fn rebuild_nav(selected: &str) {
    let Some(nav) = NAV.with(|n| n.borrow().clone()) else { return };
    while let Some(c) = nav.first_child() {
        nav.remove(&c);
    }
    for (title, items) in categories() {
        let head = gtk::ListBoxRow::new();
        head.set_selectable(false);
        head.set_activatable(false);
        let l = gtk::Label::new(Some(&title));
        l.set_xalign(0.0);
        l.add_css_class("ln-menu-head");
        l.set_margin_top(10);
        util::ellipsize(&l);
        head.set_child(Some(&l));
        nav.append(&head);
        for (id, key, icon) in items {
            let row = gtk::ListBoxRow::new();
            row.set_widget_name(id);
            let h = util::hbox(8);
            h.append(&icons::image(icon, 16));
            let l = gtk::Label::new(Some(&tr(key)));
            l.set_xalign(0.0);
            util::ellipsize(&l);
            h.append(&l);
            row.set_child(Some(&h));
            nav.append(&row);
            if id == selected {
                nav.select_row(Some(&row));
            }
        }
    }
}

/// 当前分类页的代数（异步回调用来判断页面是否还在）。
pub(crate) fn generation() -> u64 {
    GEN.with(|g| g.get())
}

pub(crate) fn alive(gen: u64) -> bool {
    generation() == gen && WINDOW.with(|w| w.borrow().is_some())
}

/// 登记一个属于当前分类页的一次性定时器（切换分类、关窗时取消）。
pub(crate) fn timer(ms: u64, f: impl FnOnce() + 'static) {
    let gen = generation();
    let cell: std::rc::Rc<RefCell<Option<Box<dyn FnOnce()>>>> = std::rc::Rc::new(RefCell::new(Some(Box::new(f))));
    let id = glib::timeout_add_local_once(std::time::Duration::from_millis(ms), move || {
        if let Some(f) = cell.borrow_mut().take() {
            if alive(gen) {
                f();
            }
        }
    });
    TIMERS.with(|t| {
        let mut t = t.borrow_mut();
        // 已经触发过的定时器 id 不再有效：只保留最近的一些，取消时容错
        if t.len() > 64 {
            t.drain(..32);
        }
        t.push(id);
    });
}

/// 登记一个属于当前分类页的订阅（`ctx().on` / `on_msg` 的 id）。
pub(crate) fn sub(id: u64) {
    SUBS.with(|s| s.borrow_mut().push(id));
}

fn cleanup_page() {
    GEN.with(|g| g.set(g.get() + 1));
    vault::clear_state();
    TIMERS.with(|t| {
        for id in t.borrow_mut().drain(..) {
            // 已触发的一次性定时器 remove 会报警告：先看源还在不在
            if glib::MainContext::default().find_source_by_id(&id).is_some() {
                id.remove();
            }
        }
    });
    SUBS.with(|s| {
        for id in s.borrow_mut().drain(..) {
            ctx().off(id);
        }
    });
}

/// 切到某个分类。
pub(crate) fn show(id: &str) {
    let Some(content) = CONTENT.with(|c| c.borrow().clone()) else { return };
    cleanup_page();
    CURRENT.with(|c| *c.borrow_mut() = id.to_string());
    util::clear_box(&content);
    let title = categories().into_iter().flat_map(|(_, v)| v).find(|(k, _, _)| *k == id).map(|(_, key, _)| tr(key)).unwrap_or_default();
    let h = gtk::Label::new(Some(&title));
    h.add_css_class("ln-title");
    h.set_xalign(0.0);
    h.set_margin_bottom(8);
    content.append(&h);
    let page: gtk::Widget = match id {
        "account" => account::page_account(),
        "appearance" => client::page_appearance(),
        "editor" => client::page_editor(),
        "files" => vault::page_files(),
        "daily" => vault::page_daily(),
        "shortcuts" => client::page_shortcuts(),
        "agent" => account::page_agent(),
        "security" => account::page_security(),
        "tokens" => account::page_tokens(),
        "spaces" => account::page_spaces(),
        "workspace" => vault::page_workspace(),
        "mcp" => vault::page_mcp(),
        "about" => client::page_about(),
        "users" => admin::page_users(),
        "system" => admin::page_system(),
        "ai" => admin::page_ai(),
        "backup" => backup::page_backup(),
        "audit" => admin::page_audit(),
        "status" => admin::page_status(),
        _ => account::page_account(),
    };
    page.set_size_request(560, -1);
    content.append(&page);
}

/// 刷新当前分类页（保存后需要重新加载时）。
pub(crate) fn refresh() {
    let id = CURRENT.with(|c| c.borrow().clone());
    if !id.is_empty() {
        show(&id);
    }
}

/// 设置窗口（对话框的父窗口）。
pub(crate) fn window() -> Option<gtk::Window> {
    WINDOW.with(|w| w.borrow().clone()).or_else(crate::app::main_window)
}

// ---------- 页面里共用的排版小部件 ----------

/// 一个分组：标题（可带说明气泡）+ 内容。返回 (外框, 内容盒子)。
pub(crate) fn section(title: &str, tip: &str) -> (gtk::Box, gtk::Box) {
    let outer = util::vbox(8);
    outer.add_css_class("ln-settings-group");
    if !title.is_empty() {
        let h = util::hbox(2);
        let l = gtk::Label::new(Some(title));
        l.add_css_class("ln-heading");
        l.set_xalign(0.0);
        h.append(&l);
        if !tip.is_empty() {
            h.append(&util::info_tip(tip));
        }
        outer.append(&h);
    }
    let body = util::vbox(10);
    outer.append(&body);
    (outer, body)
}

/// 一行：左边标签（可带说明气泡），右边控件。
pub(crate) fn row(label: &str, tip: &str, w: &impl IsA<gtk::Widget>) -> gtk::Box {
    let r = util::hbox(12);
    let l = util::label_with_tip(label, tip);
    l.set_hexpand(true);
    l.set_valign(gtk::Align::Center);
    r.append(&l);
    w.set_valign(gtk::Align::Center);
    r.append(w);
    r
}

/// 开关。
pub(crate) fn switch(on: bool, f: impl Fn(bool) + 'static) -> gtk::Switch {
    let s = gtk::Switch::new();
    s.set_active(on);
    s.set_valign(gtk::Align::Center);
    s.connect_active_notify(move |s| f(s.is_active()));
    s
}

/// 数字输入。
pub(crate) fn spin(v: f64, min: f64, max: f64, step: f64) -> gtk::SpinButton {
    let s = gtk::SpinButton::with_range(min, max, step);
    s.set_value(v);
    s.set_valign(gtk::Align::Center);
    s
}

/// 只读的等宽代码行 + 复制按钮。
pub(crate) fn code_row(text: &str) -> gtk::Box {
    let h = util::hbox(6);
    let l = gtk::Label::new(Some(text));
    l.add_css_class("ln-mono");
    l.add_css_class("ln-hintbox");
    l.set_selectable(true);
    l.set_wrap(true);
    l.set_wrap_mode(gtk::pango::WrapMode::Char);
    l.set_xalign(0.0);
    l.set_hexpand(true);
    h.append(&l);
    let b = util::icon_button("copy", &tr("common.copy"));
    let t = text.to_string();
    b.connect_clicked(move |_| {
        util::copy_text(&t);
        util::toast_info(&tr("common.copied"));
    });
    b.set_valign(gtk::Align::Start);
    h.append(&b);
    h
}

/// 文案：键存在就翻译，否则用给出的原文。
pub(crate) fn tr_or(key: &str, fallback: &str) -> String {
    if crate::core::strings::has(key) {
        tr(key)
    } else {
        fallback.to_string()
    }
}

/// 当前工作区 id。
pub(crate) fn ws() -> String {
    ctx().active()
}

/// 当前工作区是不是本地仓库。
pub(crate) fn is_vault() -> bool {
    ctx().active_ws().map(|w| w.is_vault()).unwrap_or(false)
}
