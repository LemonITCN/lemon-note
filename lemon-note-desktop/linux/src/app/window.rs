//! 主窗口（docs/desktop.md §14.2，参考 Notion，与网页版电脑布局一致）：
//!
//! ```text
//! 竖条 52 | 智能体面板（展开时挤窄右侧） | 侧栏 240 | 标签栏 + 分屏（主区） | 右侧面板 320
//! ```
//!
//! 客户端装饰：窗口没有单独的标题栏（`set_titlebar` 给一个空盒子），侧栏顶部（工作区切换器）与主区每个标签组的
//! 标签栏都包在 GtkWindowHandle 里，可拖动窗口、双击最大化；窗口按钮（GtkWindowControls）按系统的按钮布局放在
//! 竖条顶部（左侧按钮）与右上角标签栏末尾（右侧按钮）。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::ctx::{ctx, Topic};
use crate::core::{icons, tr};
use crate::features::agent::AgentPanel;
use crate::features::rightpanel::RightPanel;
use crate::features::sidebar::Sidebar;
use crate::features::workbench::Workbench;
use crate::widgets::util;

pub struct MainWindow {
    pub window: gtk::ApplicationWindow,
    pub rail: gtk::Box,
    agent_paned: gtk::Paned,
    side_paned: gtk::Paned,
    right_paned: gtk::Paned,
    pub sidebar: Rc<Sidebar>,
    pub workbench: Rc<Workbench>,
    pub agent: Rc<AgentPanel>,
    pub right: Rc<RightPanel>,
    banner: gtk::Revealer,
    banner_box: gtk::Box,
    agent_btn: gtk::ToggleButton,
    right_btn: gtk::ToggleButton,
    pub quitting: Cell<bool>,
    sticky: RefCell<Vec<u64>>,
    pub start_controls: gtk::WindowControls,
}

/// 窗口与布局状态（客户端设置 `ui.linux_window`；`ui` 只按第一层合并，所以每样东西用一个第一层键）。
#[derive(Clone, Debug, serde::Deserialize, serde::Serialize)]
#[serde(default)]
pub struct UiState {
    pub width: i32,
    pub height: i32,
    pub maximized: bool,
    pub sidebar_width: i32,
    pub sidebar_open: bool,
    pub agent_width: i32,
    pub agent_open: bool,
    pub right_width: i32,
    pub right_open: bool,
    pub right_tab: String,
}

impl Default for UiState {
    fn default() -> Self {
        UiState { width: 1280, height: 820, maximized: false, sidebar_width: 240, sidebar_open: true, agent_width: 400, agent_open: false, right_width: 320, right_open: false, right_tab: "outline".into() }
    }
}

pub fn load_ui() -> UiState {
    let v = ctx().setting("ui.linux_window");
    serde_json::from_value(v).unwrap_or_default()
}

pub fn save_ui(st: &UiState) {
    ctx().update_settings(json!({"ui": {"linux_window": st}}));
}

impl MainWindow {
    pub fn new(app: &gtk::Application) -> Rc<Self> {
        let st = load_ui();
        let window = gtk::ApplicationWindow::new(app);
        window.set_title(Some("Lemon Note"));
        window.set_icon_name(Some(super::APP_ID));
        window.add_css_class("ln-main");
        window.set_default_size(st.width.max(900), st.height.max(600));
        if st.maximized {
            window.maximize();
        }
        // 客户端装饰：不要单独的标题栏
        let empty = gtk::Box::new(gtk::Orientation::Horizontal, 0);
        empty.set_visible(false);
        window.set_titlebar(Some(&empty));

        // 竖条
        let rail = util::vbox(4);
        rail.add_css_class("ln-rail");
        rail.set_size_request(52, -1);
        let start_controls = gtk::WindowControls::new(gtk::PackType::Start);
        start_controls.set_halign(gtk::Align::Center);
        let rail_handle = gtk::WindowHandle::new();
        let rail_top = util::vbox(4);
        rail_top.append(&start_controls);
        rail_handle.set_child(Some(&rail_top));
        rail.append(&rail_handle);
        let agent_btn = gtk::ToggleButton::new();
        agent_btn.set_child(Some(&icons::image("assistant", 20)));
        agent_btn.set_tooltip_text(Some(&format!("{}  Ctrl+J", tr("nav.assistant"))));
        agent_btn.set_halign(gtk::Align::Center);
        rail.append(&agent_btn);
        let rail_btn = |icon: &str, tip: &str, action: &str| {
            let b = gtk::Button::new();
            b.set_child(Some(&icons::image(icon, 18)));
            b.set_tooltip_text(Some(tip));
            b.set_halign(gtk::Align::Center);
            b.set_action_name(Some(action));
            b
        };
        rail.append(&rail_btn("search", &tr("linux.cmd.quick_switcher"), "app.cmd-quick_switcher"));
        rail.append(&rail_btn("graph", &tr("linux.graph.title"), "app.cmd-open_graph"));
        rail.append(&rail_btn("calendar", &tr("linux.daily.today"), "app.cmd-open_daily"));
        rail.append(&rail_btn("terminal", &tr("linux.cmd.command_palette"), "app.cmd-command_palette"));
        let right_btn = gtk::ToggleButton::new();
        right_btn.set_child(Some(&icons::image("panel-right", 18)));
        right_btn.set_tooltip_text(Some(&tr("linux.right.title")));
        right_btn.set_halign(gtk::Align::Center);
        rail.append(&right_btn);
        let sp = util::vbox(0);
        sp.set_vexpand(true);
        rail.append(&sp);
        rail.append(&rail_btn("sidebar", &tr("nav.collapse"), "app.cmd-toggle_sidebar"));
        rail.append(&rail_btn("settings", &tr("nav.settings"), "app.cmd-settings"));
        let avatar = crate::features::workspace::account_button();
        avatar.set_halign(gtk::Align::Center);
        avatar.set_margin_bottom(4);
        rail.append(&avatar);

        // 主体：竖条 | 智能体 | 侧栏 | 主区 | 右侧面板
        let sidebar = Sidebar::new();
        let workbench = Workbench::new();
        let agent = AgentPanel::new();
        let right = RightPanel::new();

        let right_paned = gtk::Paned::new(gtk::Orientation::Horizontal);
        right_paned.add_css_class("ln-split");
        right_paned.set_start_child(Some(&workbench.root));
        right_paned.set_end_child(Some(&right.root));
        right_paned.set_resize_start_child(true);
        right_paned.set_resize_end_child(false);
        right_paned.set_shrink_start_child(false);
        right_paned.set_shrink_end_child(false);

        let side_paned = gtk::Paned::new(gtk::Orientation::Horizontal);
        side_paned.add_css_class("ln-split");
        side_paned.set_start_child(Some(&sidebar.root));
        side_paned.set_end_child(Some(&right_paned));
        side_paned.set_resize_start_child(false);
        side_paned.set_shrink_start_child(false);
        side_paned.set_shrink_end_child(false);
        side_paned.set_position(st.sidebar_width.clamp(200, 480));

        let agent_paned = gtk::Paned::new(gtk::Orientation::Horizontal);
        agent_paned.add_css_class("ln-split");
        agent_paned.set_start_child(Some(&agent.root));
        agent_paned.set_end_child(Some(&side_paned));
        agent_paned.set_resize_start_child(false);
        agent_paned.set_shrink_start_child(false);
        agent_paned.set_shrink_end_child(false);
        agent_paned.set_position(st.agent_width.clamp(320, 760));
        agent_paned.set_hexpand(true);

        sidebar.root.set_visible(st.sidebar_open);
        agent.root.set_visible(st.agent_open);
        agent_btn.set_active(st.agent_open);
        right.root.set_visible(st.right_open);
        right_btn.set_active(st.right_open);
        right.select(&st.right_tab);

        let body = util::hbox(0);
        body.add_css_class("ln-root");
        body.append(&rail);
        body.append(&agent_paned);

        let banner = gtk::Revealer::new();
        let banner_box = util::hbox(8);
        banner_box.add_css_class("ln-banner");
        banner.set_child(Some(&banner_box));
        let col = util::vbox(0);
        col.append(&banner);
        body.set_vexpand(true);
        col.append(&body);

        let overlay = gtk::Overlay::new();
        overlay.set_child(Some(&col));
        let toasts = util::vbox(6);
        toasts.set_halign(gtk::Align::Center);
        toasts.set_valign(gtk::Align::End);
        toasts.set_margin_bottom(28);
        toasts.set_can_target(false);
        overlay.add_overlay(&toasts);
        util::set_toast_area(&toasts);
        // 把文件夹拖进窗口 = 打开为仓库
        let drop = gtk::DropTarget::new(gdk::FileList::static_type(), gdk::DragAction::COPY);
        drop.connect_drop(move |_, v, _, _| {
            let Ok(list) = v.get::<gdk::FileList>() else { return false };
            let dirs: Vec<std::path::PathBuf> = list.files().iter().filter_map(|f| f.path()).filter(|p| p.is_dir()).collect();
            if dirs.is_empty() {
                return false;
            }
            for d in dirs {
                crate::features::workspace::open_vault_path(d, false);
            }
            true
        });
        overlay.add_controller(drop);
        window.set_child(Some(&overlay));

        let mw = Rc::new(MainWindow {
            window,
            rail,
            agent_paned,
            side_paned,
            right_paned,
            sidebar,
            workbench,
            agent,
            right,
            banner,
            banner_box,
            agent_btn,
            right_btn,
            quitting: Cell::new(false),
            sticky: RefCell::new(Vec::new()),
            start_controls,
        });
        {
            let w = Rc::downgrade(&mw);
            let rw = st.right_width.clamp(260, 640);
            mw.right_paned.connect_realize(move |p| {
                let p = p.clone();
                let w = w.clone();
                glib::idle_add_local_once(move || {
                    if w.upgrade().is_some() {
                        let total = p.width();
                        if total > 0 {
                            p.set_position((total - rw).max(360));
                        }
                    }
                });
            });
        }
        super::commands::install(app, &mw);
        mw.connect_signals();
        mw.update_title();
        mw
    }

    fn connect_signals(self: &Rc<Self>) {
        let w = Rc::downgrade(self);
        self.agent_btn.connect_toggled(move |b| {
            if let Some(m) = w.upgrade() {
                m.agent.root.set_visible(b.is_active());
                if b.is_active() {
                    m.agent.on_shown();
                }
            }
        });
        let w = Rc::downgrade(self);
        self.right_btn.connect_toggled(move |b| {
            if let Some(m) = w.upgrade() {
                m.right.root.set_visible(b.is_active());
                if b.is_active() {
                    m.right.refresh();
                    let total = m.right_paned.width();
                    if total > 0 && m.right_paned.position() > total - 200 {
                        m.right_paned.set_position((total - 320).max(360));
                    }
                }
            }
        });
        let w = Rc::downgrade(self);
        self.window.connect_close_request(move |_| {
            let Some(m) = w.upgrade() else { return glib::Propagation::Proceed };
            if m.quitting.get() {
                return glib::Propagation::Proceed;
            }
            m.save_state();
            super::close::on_close_request(&m)
        });
        let w = Rc::downgrade(self);
        let id = ctx().on(Topic::Active, move || {
            if let Some(m) = w.upgrade() {
                m.update_title();
            }
        });
        self.sticky.borrow_mut().push(id);
        let w = Rc::downgrade(self);
        self.workbench.connect_active_changed(move || {
            if let Some(m) = w.upgrade() {
                m.update_title();
                m.right.refresh();
                m.sidebar.refresh();
            }
        });
    }

    /// 窗口显示后：托盘、打开当前工作区、恢复标签布局、启动时打开（上次的标签 / 日记 / 指定页面）、检查更新。
    pub async fn after_present(self: &Rc<Self>) {
        super::tray::init();
        let c = ctx();
        let active = c.active();
        if active.is_empty() {
            self.workbench.show_welcome();
        } else {
            match c.activate(&active).await {
                Ok(()) => self.on_workspace_opened(),
                Err(e) => {
                    util::toast_error(&e.text());
                    self.workbench.show_welcome();
                }
            }
        }
        super::update::startup_check();
        let hello = c.hello.borrow().clone();
        if let Some(u) = hello.get("updated").filter(|v| !v.is_null()) {
            util::toast_ok(&crate::trf!("linux.update.updated_to", version = crate::core::api::s(u, "to")));
        }
        if let Some(u) = hello.get("update_error").filter(|v| !v.is_null()) {
            util::toast_error(&crate::trf!("linux.update.last_failed", reason = crate::core::api::s(u, "message")));
        }
    }

    /// 工作区打开后：恢复这个工作区的标签布局，按设置打开日记或指定页面。
    pub fn on_workspace_opened(self: &Rc<Self>) {
        let ws = ctx().active();
        self.workbench.restore_layout(&ws);
        let start = ctx().setting_str("startup_open", "last_tabs");
        match start.as_str() {
            "daily" => crate::features::obsidian::daily::open_today(false),
            "page" => {
                let sp = ctx().setting_str("startup_page", "");
                let p = sp.strip_prefix(&format!("{ws}:")).unwrap_or("").to_string();
                if !p.is_empty() {
                    self.workbench.open_page(&p, false);
                }
            }
            _ => {}
        }
        // 日记设置的「启动时打开今天的日记」（引擎的空间设置，§6.7；启动方式已是日记时不重复打开）
        if start != "daily" {
            let ws2 = ws.clone();
            glib::spawn_future_local(async move {
                let space = ctx().current_space().map(|s| s.space.id).unwrap_or_default();
                if let Ok(v) = crate::core::api::get(&ws2, &format!("/api/daily/settings?space={}", crate::core::api::enc(&space))).await {
                    let on = v.get("settings").and_then(|s| s.get("open_on_start")).and_then(Value::as_bool).unwrap_or(false);
                    if on && ws2 == ctx().active() {
                        crate::features::obsidian::daily::open_today(false);
                    }
                }
            });
        }
        self.update_title();
    }

    /// 窗口标题：当前页面 — 工作区。
    pub fn update_title(&self) {
        let ws = ctx().active_ws().map(|w| w.display_name()).unwrap_or_default();
        let page = self.workbench.active_title();
        let t = match (page.is_empty(), ws.is_empty()) {
            (false, false) => format!("{page} — {ws}"),
            (false, true) => page,
            (true, false) => format!("{ws} — Lemon Note"),
            _ => "Lemon Note".to_string(),
        };
        self.window.set_title(Some(&t));
    }

    pub fn banner_shown(&self) -> bool {
        self.banner.reveals_child()
    }

    /// 核心意外退出：顶部提示，可重启。
    pub fn show_core_exited(self: &Rc<Self>, code: Option<i32>, tail: &str) {
        util::clear_box(&self.banner_box);
        self.banner_box.add_css_class("danger");
        let l = util::label(&match code {
            Some(c) => format!("{} ({c})", tr("desktop.core.exited")),
            None => tr("desktop.core.exited"),
        });
        l.set_hexpand(true);
        self.banner_box.append(&l);
        if !tail.is_empty() {
            let details = gtk::Button::with_label(&tr("linux.core.details"));
            details.add_css_class("flat");
            let tail = tail.to_string();
            details.connect_clicked(move |_| {
                let tail = tail.clone();
                glib::spawn_future_local(async move {
                    crate::widgets::dialogs::alert(None, &tr("desktop.core.exited"), &tail).await;
                });
            });
            self.banner_box.append(&details);
        }
        let restart = gtk::Button::with_label(&tr("desktop.core.restart"));
        let w = Rc::downgrade(self);
        restart.connect_clicked(move |b| {
            b.set_sensitive(false);
            let w = w.clone();
            let b = b.clone();
            glib::spawn_future_local(async move {
                match super::application::restart_core().await {
                    Ok(()) => {
                        if let Some(m) = w.upgrade() {
                            m.banner.set_reveal_child(false);
                            m.workbench.reload_all();
                        }
                    }
                    Err(e) => {
                        util::toast_error(&e);
                        b.set_sensitive(true);
                    }
                }
            });
        });
        self.banner_box.append(&restart);
        self.banner.set_reveal_child(true);
    }

    pub fn on_settings_changed(&self) {
        super::application::apply_appearance(&ctx().settings(), true);
    }

    pub fn toggle_sidebar(&self) {
        let v = !self.sidebar.root.is_visible();
        self.sidebar.root.set_visible(v);
    }

    pub fn toggle_agent(&self) {
        self.agent_btn.set_active(!self.agent_btn.is_active());
    }

    pub fn show_agent(&self) {
        self.agent_btn.set_active(true);
    }

    /// 打开右侧面板的某个分页（大纲 / 反向链接 / 出链 / 标签 / 局部图谱 / 评论 / 页面信息）。
    pub fn show_right(&self, tab: &str) {
        self.right.select(tab);
        self.right_btn.set_active(true);
        self.right.refresh();
    }

    pub fn toggle_right(&self) {
        self.right_btn.set_active(!self.right_btn.is_active());
    }

    pub fn right_visible(&self) -> bool {
        self.right.root.is_visible()
    }

    /// 记住窗口大小、各栏宽度与开合、标签布局。
    pub fn save_state(&self) {
        let mut st = load_ui();
        if !self.window.is_maximized() {
            let (w, h) = self.window.default_size();
            st.width = w;
            st.height = h;
        }
        st.maximized = self.window.is_maximized();
        if self.sidebar.root.is_visible() {
            st.sidebar_width = self.side_paned.position();
        }
        st.sidebar_open = self.sidebar.root.is_visible();
        if self.agent.root.is_visible() {
            st.agent_width = self.agent_paned.position();
        }
        st.agent_open = self.agent.root.is_visible();
        let total = self.right_paned.width();
        if total > 0 && self.right.root.is_visible() {
            st.right_width = (total - self.right_paned.position()).max(260);
        }
        st.right_open = self.right.root.is_visible();
        st.right_tab = self.right.current();
        save_ui(&st);
        self.workbench.save_layout();
    }
}
