//! 命令与快捷键（docs/desktop.md §13.5、§14.6）：命令面板、快捷键设置、菜单与竖条按钮都走同一张命令表。
//!
//! - 命令名、分类、默认快捷键以核心 `cmd.list` 为准（三端一致）；核心没给的命令用这里的内置表兜底。
//! - 每个命令是一个 `app.cmd-<id>` 动作；快捷键 = 客户端设置 `shortcuts.<id>`（用户改过的）或默认值。
//!   快捷键写法同核心：`Mod+Shift+P`（Linux 上 Mod 是 Ctrl）。
//! - 需要当前页面的命令在没有页面时提示一下。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gio, glib};
use serde_json::{json, Value};

use super::MainWindow;
use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{api, tr};
use crate::widgets::util;

#[derive(Clone, Debug)]
pub struct Command {
    pub id: String,
    pub name: String,
    pub category: String,
    pub keys: Vec<String>,
    pub needs_page: bool,
}

/// 内置命令表：(id, 文案键, 分类, 默认快捷键, 需要当前页面)。
const BUILTIN: &[(&str, &str, &str, &str, bool)] = &[
    ("quick_switcher", "linux.cmd.quick_switcher", "nav", "Mod+O", false),
    ("command_palette", "linux.cmd.command_palette", "nav", "Mod+P", false),
    ("search", "nav.search", "nav", "Mod+Shift+F", false),
    ("new_page", "nav.newPage", "page", "Mod+N", false),
    ("new_tab", "linux.tabs.new", "tabs", "Mod+T", false),
    ("close_tab", "linux.tabs.close", "tabs", "Mod+W", false),
    ("reopen_tab", "linux.tabs.reopen", "tabs", "Mod+Shift+T", false),
    ("next_tab", "linux.tabs.next", "tabs", "Ctrl+Tab", false),
    ("prev_tab", "linux.tabs.prev", "tabs", "Ctrl+Shift+Tab", false),
    ("split_right", "linux.tabs.split_right", "tabs", "", false),
    ("split_down", "linux.tabs.split_down", "tabs", "", false),
    ("pin_tab", "linux.tabs.pin", "tabs", "", false),
    ("go_back", "linux.cmd.go_back", "nav", "Alt+Left", false),
    ("go_forward", "linux.cmd.go_forward", "nav", "Alt+Right", false),
    ("toggle_sidebar", "nav.collapse", "view", "Mod+\\", false),
    ("toggle_agent", "nav.assistant", "view", "Mod+J", false),
    ("toggle_right", "linux.right.title", "view", "Mod+Shift+\\", false),
    ("outline", "linux.right.outline", "view", "", true),
    ("backlinks", "linux.right.backlinks", "view", "", true),
    ("outgoing", "linux.right.outgoing", "view", "", true),
    ("tags", "linux.right.tags", "view", "", false),
    ("local_graph", "linux.right.local_graph", "view", "", true),
    ("comments", "comments.title", "view", "", true),
    ("page_info", "linux.right.info", "view", "", true),
    ("open_graph", "linux.graph.title", "nav", "Mod+G", false),
    ("open_daily", "linux.daily.today", "daily", "", false),
    ("prev_daily", "linux.daily.prev", "daily", "", true),
    ("next_daily", "linux.daily.next", "daily", "", true),
    ("insert_template", "linux.templates.insert", "templates", "", true),
    ("new_from_template", "linux.templates.new_page", "templates", "", false),
    ("find", "linux.find.title", "editor", "Mod+F", true),
    ("find_replace", "linux.find.replace", "editor", "Mod+H", true),
    ("bookmark", "linux.bookmarks.toggle", "page", "", true),
    ("history", "page.history", "page", "", true),
    ("share", "page.share", "page", "", true),
    ("export", "io.export", "page", "", true),
    ("copy_link", "page.copyLink", "page", "", true),
    ("duplicate_page", "page.duplicate", "page", "", true),
    ("trash_page", "page.moveToTrash", "page", "", true),
    ("full_width", "page.fullWidth", "page", "", true),
    ("lock_page", "page.lock", "page", "", true),
    ("reveal_file", "linux.cmd.reveal", "page", "", true),
    ("open_external", "linux.cmd.open_external", "page", "", true),
    ("settings", "nav.settings", "app", "Mod+,", false),
    ("open_vault", "linux.ws.open_vault", "workspace", "", false),
    ("new_vault", "linux.ws.new_vault", "workspace", "", false),
    ("import_obsidian", "linux.ws.import_obsidian", "workspace", "", false),
    ("add_server", "linux.ws.add_server", "workspace", "", false),
    ("import", "io.import", "workspace", "", false),
    ("sync_now", "linux.sync.now", "workspace", "", false),
    ("sync_issues", "linux.sync.issues", "workspace", "", false),
    ("trash", "nav.trash", "nav", "", false),
    ("inbox", "inbox.title", "nav", "", false),
    ("theme_toggle", "linux.cmd.theme_toggle", "app", "", false),
    ("zoom_in", "linux.cmd.zoom_in", "app", "Mod+plus", false),
    ("zoom_out", "linux.cmd.zoom_out", "app", "Mod+minus", false),
    ("zoom_reset", "linux.cmd.zoom_reset", "app", "Mod+0", false),
    ("diagnostics", "linux.about.diagnostics", "app", "", false),
    ("quit", "linux.menu.quit", "app", "Mod+Q", false),
];

thread_local! {
    static COMMANDS: RefCell<Vec<Command>> = const { RefCell::new(Vec::new()) };
    static RECENT: RefCell<Vec<String>> = const { RefCell::new(Vec::new()) };
}

pub fn list() -> Vec<Command> {
    COMMANDS.with(|c| c.borrow().clone())
}

pub fn recent() -> Vec<String> {
    RECENT.with(|r| r.borrow().clone())
}

/// 命令当前生效的快捷键（用户改过的优先）。
pub fn keys_of(id: &str) -> Vec<String> {
    let custom = ctx().setting(&format!("shortcuts.{id}"));
    if let Some(a) = custom.as_array() {
        return a.iter().filter_map(|x| x.as_str().map(String::from)).filter(|s| !s.is_empty()).collect();
    }
    if let Some(s) = custom.as_str() {
        return if s.is_empty() { vec![] } else { vec![s.to_string()] };
    }
    list().into_iter().find(|c| c.id == id).map(|c| c.keys).unwrap_or_default()
}

/// `Mod+Shift+P` → GTK 加速键 `<Control><Shift>p`。
pub fn to_accel(k: &str) -> Option<String> {
    let mut out = String::new();
    let parts: Vec<&str> = k.split('+').collect();
    let (mods, key) = if k.ends_with("++") { (&parts[..parts.len().saturating_sub(2)], "plus") } else { (&parts[..parts.len().saturating_sub(1)], *parts.last()?) };
    for m in mods {
        match m.to_ascii_lowercase().as_str() {
            "mod" | "ctrl" | "control" | "cmd" => out.push_str("<Control>"),
            "shift" => out.push_str("<Shift>"),
            "alt" | "option" => out.push_str("<Alt>"),
            "super" | "meta" => out.push_str("<Super>"),
            _ => {}
        }
    }
    let key = match key {
        "\\" => "backslash".to_string(),
        "," => "comma".to_string(),
        "." => "period".to_string(),
        "/" => "slash".to_string(),
        "=" => "equal".to_string(),
        "-" => "minus".to_string(),
        "Left" | "left" => "Left".to_string(),
        "Right" | "right" => "Right".to_string(),
        "Up" | "up" => "Up".to_string(),
        "Down" | "down" => "Down".to_string(),
        "Enter" | "enter" => "Return".to_string(),
        "Esc" | "esc" => "Escape".to_string(),
        k if k.len() == 1 => k.to_ascii_lowercase(),
        k => k.to_string(),
    };
    out.push_str(&key);
    Some(out)
}

/// 显示用：`Mod+Shift+P` → `Ctrl+Shift+P`。
pub fn display_keys(k: &str) -> String {
    k.replace("Mod", "Ctrl").replace("plus", "+").replace("minus", "-")
}

/// 装上全部命令动作与快捷键；随后向核心要 `cmd.list` 更新名字与默认快捷键。
pub fn install(app: &gtk::Application, m: &Rc<MainWindow>) {
    let builtin: Vec<Command> = BUILTIN
        .iter()
        .map(|(id, name, cat, keys, needs)| Command { id: id.to_string(), name: tr(name), category: cat.to_string(), keys: if keys.is_empty() { vec![] } else { vec![keys.to_string()] }, needs_page: *needs })
        .collect();
    COMMANDS.with(|c| *c.borrow_mut() = builtin.clone());
    for c in &builtin {
        add_action(app, m, &c.id);
    }
    apply_accels(app);
    let app = app.clone();
    let w = Rc::downgrade(m);
    glib::spawn_future_local(async move {
        let Ok(r) = call("cmd.list", json!({})).await else { return };
        let zh = crate::core::strings::is_zh();
        let mut list = list();
        for c in api::arr(&r, "commands") {
            let id = api::s(c, "id").to_string();
            if id.is_empty() {
                continue;
            }
            let name = c.get("name").map(|n| match n {
                Value::String(s) => s.clone(),
                Value::Object(o) => o.get(if zh { "zh-CN" } else { "en" }).or_else(|| o.get("zh")).and_then(Value::as_str).unwrap_or("").to_string(),
                _ => String::new(),
            });
            let name = name.filter(|s| !s.is_empty()).or_else(|| c.get(if zh { "name_zh" } else { "name_en" }).and_then(Value::as_str).map(String::from)).unwrap_or_else(|| id.clone());
            let keys: Vec<String> = match c.get("keys").or_else(|| c.get("shortcut")) {
                Some(Value::String(s)) if !s.is_empty() => vec![s.clone()],
                Some(Value::Array(a)) => a.iter().filter_map(|x| x.as_str().map(String::from)).collect(),
                _ => vec![],
            };
            let cmd = Command { id: id.clone(), name, category: api::s(c, "category").to_string(), keys, needs_page: api::b(c, "needs_page") };
            match list.iter_mut().find(|x| x.id == id) {
                Some(x) => *x = cmd,
                None => {
                    list.push(cmd);
                    if let Some(m) = w.upgrade() {
                        add_action(&app, &m, &id);
                    }
                }
            }
        }
        COMMANDS.with(|c| *c.borrow_mut() = list);
        apply_accels(&app);
    });
}

fn add_action(app: &gtk::Application, m: &Rc<MainWindow>, id: &str) {
    let name = format!("cmd-{id}");
    if app.lookup_action(&name).is_some() {
        return;
    }
    let a = gio::SimpleAction::new(&name, None);
    let w = Rc::downgrade(m);
    let id = id.to_string();
    a.connect_activate(move |_, _| {
        if let Some(m) = w.upgrade() {
            run(&m, &id);
        }
    });
    app.add_action(&a);
}

/// 按当前设置重新设置全部快捷键（快捷键设置页改完后调用）。
pub fn apply_accels(app: &gtk::Application) {
    for c in list() {
        let accels: Vec<String> = keys_of(&c.id).iter().filter_map(|k| to_accel(k)).collect();
        let refs: Vec<&str> = accels.iter().map(|s| s.as_str()).collect();
        app.set_accels_for_action(&format!("app.cmd-{}", c.id), &refs);
    }
    // 不进命令表的固定快捷键
    app.set_accels_for_action("app.cmd-zoom_in", &["<Control>plus", "<Control>equal", "<Control>KP_Add"]);
}

pub fn reapply() {
    if let Some(m) = super::main() {
        if let Some(app) = m.window.application() {
            apply_accels(&app);
        }
    }
}

/// 执行命令。
pub fn run(m: &Rc<MainWindow>, id: &str) {
    RECENT.with(|r| {
        let mut r = r.borrow_mut();
        r.retain(|x| x != id);
        r.insert(0, id.to_string());
        r.truncate(20);
    });
    let needs = list().iter().find(|c| c.id == id).map(|c| c.needs_page).unwrap_or(false);
    let page = m.workbench.active_page();
    if needs && page.is_none() && !matches!(id, "find" | "find_replace") {
        util::toast_info(&tr("linux.cmd.needs_page"));
        return;
    }
    let ws = ctx().active();
    use crate::features as f;
    match id {
        "quick_switcher" => f::obsidian::switcher::open_quick_switcher(),
        "command_palette" => f::obsidian::switcher::open_command_palette(),
        "search" => f::obsidian::switcher::open_search(),
        "new_page" => f::page::new_page_here(false),
        "new_tab" => m.workbench.new_tab(),
        "close_tab" => m.workbench.close_active(),
        "reopen_tab" => m.workbench.reopen_closed(),
        "next_tab" => m.workbench.cycle(1),
        "prev_tab" => m.workbench.cycle(-1),
        "split_right" => m.workbench.split_active(false),
        "split_down" => m.workbench.split_active(true),
        "pin_tab" => m.workbench.pin_active(),
        "go_back" => m.workbench.go_back(),
        "go_forward" => m.workbench.go_forward(),
        "toggle_sidebar" => m.toggle_sidebar(),
        "toggle_agent" => m.toggle_agent(),
        "toggle_right" => m.toggle_right(),
        "outline" | "backlinks" | "outgoing" | "tags" | "local_graph" | "comments" => m.show_right(id),
        "page_info" => m.show_right("info"),
        "open_graph" => m.workbench.open_graph(),
        "open_daily" => f::obsidian::daily::open_today(true),
        "prev_daily" => f::obsidian::daily::step(-1),
        "next_daily" => f::obsidian::daily::step(1),
        "insert_template" => f::obsidian::templates::insert_dialog(),
        "new_from_template" => f::obsidian::templates::new_page_dialog(),
        "find" | "find_replace" => {
            if !m.workbench.shortcut(if id == "find" { "find" } else { "replace" }) {
                util::toast_info(&tr("linux.cmd.needs_page"));
            }
        }
        "bookmark" | "history" | "share" | "export" | "copy_link" | "duplicate_page" | "trash_page" | "full_width" | "lock_page" | "reveal_file" | "open_external" => {
            if let Some(p) = page {
                p.command(id);
            }
        }
        "settings" => f::settings::open(None),
        "open_vault" => f::workspace::open_vault_dialog(),
        "new_vault" => f::workspace::new_vault_dialog(),
        "import_obsidian" => f::workspace::import_obsidian_dialog(),
        "add_server" => f::workspace::add_server_dialog(),
        "import" => f::io::import_dialog(None),
        "sync_now" => {
            glib::spawn_future_local(async move {
                match call("sync.now", json!({"ws": ws})).await {
                    Ok(_) => util::toast_info(&tr("linux.sync.started")),
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }
        "sync_issues" => f::workspace::sync_issues_dialog(),
        "trash" => f::sidebar::open_trash(),
        "inbox" => f::sidebar::open_inbox(),
        "theme_toggle" => {
            let dark = super::theme::is_dark();
            ctx().update_settings(json!({"appearance": {"theme": if dark { "light" } else { "dark" }}}));
        }
        "zoom_in" | "zoom_out" | "zoom_reset" => {
            let levels = super::theme::ZOOM_LEVELS;
            let z = super::theme::zoom();
            let i = levels.iter().position(|l| (l - z).abs() < 0.01).unwrap_or(4) as i32;
            let n = match id {
                "zoom_in" => (i + 1).min(levels.len() as i32 - 1),
                "zoom_out" => (i - 1).max(0),
                _ => 4,
            } as usize;
            ctx().update_settings(json!({"appearance": {"zoom": levels[n]}}));
        }
        "diagnostics" => f::settings::open(Some("about")),
        "quit" => super::close::quit(m),
        other => {
            // 核心新增、界面还不认识的命令：交给当前视图试试
            if !m.workbench.shortcut(other) {
                util::toast_info(&tr("linux.cmd.unsupported"));
            }
        }
    }
}
