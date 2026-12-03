//! 工作区（docs/desktop.md §5、§7.8、§8）：侧栏左上角的工作区切换器（同 Notion）、欢迎页、新标签页，
//! 打开 / 新建仓库、导入 Obsidian 库、添加服务器与登录（照 Lemi §6：口令 → 两步验证 / 绑定两步验证 / 必须改口令）、
//! 证书指纹确认、同步状态与拒收列表（§9.6）、托管与取消托管（§8.4）、后台任务进度（`ws.task`）。

use std::cell::RefCell;
use std::path::PathBuf;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Value};

use crate::core::ctx::{ctx, Topic};
use crate::core::model::Workspace;
use crate::core::rpc::{call, RpcError};
use crate::core::{api, icons, tr};
use crate::features::workbench::TabView;
use crate::trf;
use crate::widgets::menu::{self, Item};
use crate::widgets::{dialogs, pageicon, util};

// ---------- 切换 ----------

/// 切换到某个工作区（保存旧布局、释放旧视图、打开新工作区的引擎与页面树、恢复它的标签布局）。
pub fn switch_to(id: &str) {
    let id = id.to_string();
    glib::spawn_future_local(async move {
        let Some(m) = crate::app::main() else { return };
        m.workbench.save_layout();
        m.workbench.clear();
        crate::widgets::image::clear();
        let mut r = ctx().activate(&id).await;
        // 服务器工作区还没登录或设备令牌失效：先登录再进
        if matches!(&r, Err(e) if e.code == "auth_required") && login_flow(&id, "").await {
            r = ctx().activate(&id).await;
        }
        match r {
            Ok(()) => m.on_workspace_opened(),
            Err(e) => {
                util::toast_error(&e.text());
                m.workbench.restore_layout(&id);
            }
        }
        crate::app::tray::refresh();
    });
}

thread_local! {
    static LOGIN_OPEN: std::cell::Cell<bool> = const { std::cell::Cell::new(false) };
}

/// 当前服务器工作区需要重新登录（`server.state` 变成 auth_required）：弹一次登录，同时只开一个。
pub fn prompt_login(ws: &str) {
    if LOGIN_OPEN.with(|o| o.replace(true)) {
        return;
    }
    let ws = ws.to_string();
    glib::spawn_future_local(async move {
        let user = ctx().workspaces().into_iter().find(|w| w.id == ws).map(|w| api::s(&w.server, "username").to_string()).unwrap_or_default();
        let ok = login_flow(&ws, &user).await;
        LOGIN_OPEN.with(|o| o.set(false));
        if ok && ws == ctx().active() {
            switch_to(&ws);
        }
    });
}

fn ws_subtitle(w: &Workspace) -> String {
    if w.is_vault() {
        let p = w.path.clone();
        let home = glib::home_dir().to_string_lossy().to_string();
        if !home.is_empty() && p.starts_with(&home) {
            format!("~{}", &p[home.len()..])
        } else {
            p
        }
    } else {
        let u = w.url.trim_start_matches("https://").trim_start_matches("http://").to_string();
        let user = w.user.get("display_name").or_else(|| w.user.get("username")).and_then(Value::as_str).unwrap_or("");
        let mut t = if user.is_empty() { u } else { format!("{user} · {u}") };
        match w.server_state().as_str() {
            "auth_required" => t = format!("{t} · {}", tr("desktop.server.auth_required")),
            "offline" => t = format!("{t} · {}", tr("desktop.server.offline")),
            _ => {}
        }
        t
    }
}

fn ws_badge(w: &Workspace, size: i32) -> gtk::Widget {
    if let Some(icon) = w.icon.as_deref().filter(|s| !s.is_empty()) {
        return pageicon::icon_widget(icon, size);
    }
    let l = gtk::Label::new(Some(&w.display_name().chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_default()));
    l.add_css_class("ln-ws-badge");
    l.set_size_request(size, size);
    l.upcast()
}

/// 工作区切换器弹层。
pub fn switcher_popup(anchor: &gtk::Button) {
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_has_arrow(false);
    pop.set_parent(anchor);
    pop.set_position(gtk::PositionType::Bottom);
    let bx = util::vbox(2);
    bx.set_size_request(300, -1);
    let active = ctx().active();
    for w in ctx().workspaces() {
        let row = gtk::Button::new();
        row.add_css_class("ln-menu-item");
        let h = util::hbox(10);
        h.append(&ws_badge(&w, 26));
        let col = util::vbox(0);
        let name = gtk::Label::new(Some(&w.display_name()));
        name.set_xalign(0.0);
        util::ellipsize(&name);
        col.append(&name);
        let sub = util::muted(&ws_subtitle(&w));
        sub.add_css_class("ln-small");
        util::ellipsize(&sub);
        sub.set_max_width_chars(34);
        col.append(&sub);
        col.set_hexpand(true);
        h.append(&col);
        let st = w.sync_state();
        if matches!(st.as_str(), "offline" | "error" | "syncing") {
            let dot = util::hbox(0);
            dot.add_css_class("ln-dot");
            dot.add_css_class(&st);
            dot.set_valign(gtk::Align::Center);
            h.append(&dot);
        }
        if w.state == "error" {
            let e = icons::image("warning", 14);
            e.add_css_class("ln-danger");
            e.set_tooltip_text(Some(&w.error_text()));
            h.append(&e);
        }
        if w.id == active {
            h.append(&icons::image("check", 15));
        }
        let more = util::icon_button("more", &tr("common.more"));
        more.add_css_class("ln-mini-btn");
        {
            let w2 = w.clone();
            let pw = pop.downgrade();
            more.connect_clicked(move |b| {
                let items = ws_menu(&w2, pw.clone());
                menu::popup_below(b, items);
            });
        }
        h.append(&more);
        row.set_child(Some(&h));
        let id = w.id.clone();
        let pw = pop.downgrade();
        row.connect_clicked(move |_| {
            if let Some(p) = pw.upgrade() {
                p.popdown();
            }
            if id != ctx().active() {
                switch_to(&id);
            }
        });
        bx.append(&row);
    }
    let sep = util::hbox(0);
    sep.add_css_class("ln-menu-sep");
    bx.append(&sep);
    let action = |icon: &str, key: &str, f: fn()| {
        let b = gtk::Button::new();
        b.add_css_class("ln-menu-item");
        let h = util::hbox(8);
        h.append(&icons::image(icon, 16));
        let l = gtk::Label::new(Some(&tr(key)));
        l.set_xalign(0.0);
        h.append(&l);
        b.set_child(Some(&h));
        let pw = pop.downgrade();
        b.connect_clicked(move |_| {
            if let Some(p) = pw.upgrade() {
                p.popdown();
            }
            glib::idle_add_local_once(f);
        });
        b
    };
    bx.append(&action("folder", "linux.ws.open_vault", open_vault_dialog));
    bx.append(&action("plus", "linux.ws.new_vault", new_vault_dialog));
    bx.append(&action("graph", "linux.ws.import_obsidian", import_obsidian_dialog));
    bx.append(&action("server", "linux.ws.add_server", add_server_dialog));
    pop.set_child(Some(&bx));
    pop.connect_closed(|p| {
        let p = p.clone();
        glib::idle_add_local_once(move || {
            if p.parent().is_some() {
                p.unparent();
            }
        });
    });
    pop.popup();
}

fn ws_menu(w: &Workspace, pop: glib::WeakRef<gtk::Popover>) -> Vec<Item> {
    let mut items = Vec::new();
    let close = move || {
        if let Some(p) = pop.upgrade() {
            p.popdown();
        }
    };
    {
        let w = w.clone();
        let close = close.clone();
        items.push(Item::new("common.rename", "edit", move || {
            close();
            let w = w.clone();
            glib::spawn_future_local(async move {
                let Some(n) = dialogs::prompt(None, &tr("common.rename"), "", &w.display_name()).await else { return };
                if let Err(e) = call("ws.update", json!({"ws": w.id, "name": n})).await {
                    util::toast_error(&e.text());
                }
                let _ = ctx().reload_workspaces().await;
            });
        }));
    }
    if w.is_vault() {
        let id = w.id.clone();
        let close2 = close.clone();
        items.push(Item::new("linux.cmd.reveal", "folder", move || {
            close2();
            let id = id.clone();
            glib::spawn_future_local(async move {
                if let Err(e) = call("ws.reveal", json!({"ws": id})).await {
                    util::toast_error(&e.text());
                }
            });
        }));
        if w.hosted() {
            let id = w.id.clone();
            let close3 = close.clone();
            items.push(Item::new("linux.host.unhost", "cloud", move || {
                close3();
                unhost(&id);
            }));
        } else {
            let id = w.id.clone();
            let close3 = close.clone();
            items.push(Item::new("linux.host.title", "cloud-up", move || {
                close3();
                host_dialog(&id);
            }));
        }
    } else {
        let id = w.id.clone();
        let close2 = close.clone();
        items.push(Item::new("linux.sync.settings", "refresh", move || {
            close2();
            let _ = &id;
            crate::features::settings::open(Some("workspace"));
        }));
        let id = w.id.clone();
        let close3 = close.clone();
        items.push(Item::new("linux.ws.logout", "logout", move || {
            close3();
            let id = id.clone();
            glib::spawn_future_local(async move {
                if let Err(e) = call("server.logout", json!({"ws": id})).await {
                    util::toast_error(&e.text());
                }
                let _ = ctx().reload_workspaces().await;
            });
        }));
    }
    items.push(Item::separator());
    {
        let w = w.clone();
        items.push(Item::danger("linux.ws.remove", "trash", move || {
            close();
            remove_workspace(&w);
        }));
    }
    items
}

fn remove_workspace(w: &Workspace) {
    let w = w.clone();
    glib::spawn_future_local(async move {
        let msg = if w.is_vault() { trf!("linux.ws.remove_vault_msg", path = w.path) } else { trf!("linux.ws.remove_server_msg", name = w.display_name()) };
        if !dialogs::confirm(None, &tr("linux.ws.remove"), &msg, &tr("common.remove"), true).await {
            return;
        }
        match call("ws.remove", json!({"ws": w.id})).await {
            Ok(_) => {}
            Err(e) if e.code == "pending_changes" => {
                let n = api::i(&e.extra, "count");
                if !dialogs::confirm(None, &tr("linux.ws.remove"), &trf!("linux.ws.pending_changes", n = n), &tr("common.remove"), true).await {
                    return;
                }
                if let Err(e) = call("ws.remove", json!({"ws": w.id, "force": true})).await {
                    util::toast_error(&e.text());
                    return;
                }
            }
            Err(e) => {
                util::toast_error(&e.text());
                return;
            }
        }
        let _ = ctx().reload_workspaces().await;
        if ctx().active() == w.id {
            match ctx().workspaces().first() {
                Some(n) => switch_to(&n.id),
                None => {
                    if let Some(m) = crate::app::main() {
                        m.workbench.show_welcome();
                    }
                }
            }
        }
    });
}

// ---------- 打开 / 新建仓库 ----------

pub fn open_vault_dialog() {
    glib::spawn_future_local(async move {
        if let Some(p) = choose_folder(&tr("linux.ws.open_vault")).await {
            open_vault_path(p, false);
        }
    });
}

pub fn new_vault_dialog() {
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(None, &tr("linux.ws.new_vault"), 460);
        let g = util::FormGrid::new();
        let name = util::entry(&tr("linux.ws.default_vault_name"), "");
        g.add(&tr("common.name"), "", &name);
        let loc = util::entry(&glib::home_dir().join("Documents").to_string_lossy(), "");
        let lrow = util::hbox(6);
        lrow.append(&loc);
        loc.set_hexpand(true);
        let browse = gtk::Button::with_label(&tr("linux.ws.browse"));
        lrow.append(&browse);
        {
            let loc = loc.clone();
            browse.connect_clicked(move |_| {
                let loc = loc.clone();
                glib::spawn_future_local(async move {
                    if let Some(p) = choose_folder(&tr("linux.ws.location")).await {
                        loc.set_text(&p.to_string_lossy());
                    }
                });
            });
        }
        g.add(&tr("linux.ws.location"), &tr("linux.ws.location_tip"), &lrow);
        d.content.append(&g.grid);
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("common.create"), "ok", "primary");
        d.set_default(&ok);
        if d.run().await.as_deref() != Some("ok") {
            d.close();
            return;
        }
        let path = PathBuf::from(loc.text().to_string()).join(name.text().trim());
        d.close();
        open_vault_path(path, true);
    });
}

/// 打开（或新建）一个文件夹作为仓库；文件夹是 Obsidian 库时提示走导入（§7.8）。
pub fn open_vault_path(path: PathBuf, create: bool) {
    glib::spawn_future_local(async move {
        let p = path.to_string_lossy().to_string();
        match call("ws.open_vault", json!({"path": p, "create": create})).await {
            Ok(r) => {
                let _ = ctx().reload_workspaces().await;
                let id = r.get("ws").and_then(|w| w.get("id").or(Some(w))).and_then(Value::as_str).unwrap_or("").to_string();
                if !id.is_empty() {
                    switch_to(&id);
                }
            }
            Err(e) if e.code == "obsidian_vault" => {
                if dialogs::confirm(None, &tr("linux.ws.obsidian_detected"), &tr("linux.ws.obsidian_detected_msg"), &tr("linux.ws.import_obsidian"), false).await {
                    import_obsidian_from(path);
                }
            }
            Err(e) if e.code == "vault_locked" => {
                let host = api::s(&e.extra, "hostname").to_string();
                if dialogs::confirm(None, &tr("linux.ws.locked"), &trf!("linux.ws.locked_msg", host = host), &tr("linux.ws.take_over"), true).await {
                    match call("ws.open_vault", json!({"path": p, "create": create, "take_over": true})).await {
                        Ok(r) => {
                            let _ = ctx().reload_workspaces().await;
                            let id = r.get("ws").and_then(|w| w.get("id").or(Some(w))).and_then(Value::as_str).unwrap_or("").to_string();
                            switch_to(&id);
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                }
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

pub async fn choose_folder(title: &str) -> Option<PathBuf> {
    #[allow(deprecated)]
    {
        let parent = crate::app::main_window();
        let fc = gtk::FileChooserNative::new(Some(title), parent.as_ref(), gtk::FileChooserAction::SelectFolder, Some(&tr("common.open")), Some(&tr("common.cancel")));
        fc.set_modal(true);
        let (tx, rx) = async_channel::bounded::<Option<PathBuf>>(1);
        let keep: Rc<RefCell<Option<gtk::FileChooserNative>>> = Rc::new(RefCell::new(Some(fc.clone())));
        let keep2 = keep.clone();
        fc.connect_response(move |fc, resp| {
            let p = if resp == gtk::ResponseType::Accept { fc.file().and_then(|f| f.path()) } else { None };
            let _ = tx.try_send(p);
            keep2.borrow_mut().take();
        });
        fc.show();
        let r = rx.recv().await.ok().flatten();
        drop(keep);
        r
    }
}

// ---------- 导入 Obsidian 库（§7.8） ----------

pub fn import_obsidian_dialog() {
    glib::spawn_future_local(async move {
        if let Some(src) = choose_folder(&tr("linux.ws.import_obsidian_source")).await {
            import_obsidian_from(src);
        }
    });
}

pub fn import_obsidian_from(src: PathBuf) {
    glib::spawn_future_local(async move {
        let name = src.file_name().map(|s| s.to_string_lossy().to_string()).unwrap_or_else(|| "Vault".into());
        let default_target = src.parent().map(|p| p.join(trf!("linux.ws.import_target_name", name = name))).unwrap_or_else(|| src.clone());
        let d = dialogs::Dialog::new(None, &tr("linux.ws.import_obsidian"), 520);
        let g = util::FormGrid::new();
        let srcl = util::label(&src.to_string_lossy());
        srcl.set_selectable(true);
        util::ellipsize(&srcl);
        g.add(&tr("linux.ws.import_obsidian_source"), &tr("linux.ws.import_source_tip"), &srcl);
        let target = util::entry(&default_target.to_string_lossy(), "");
        let trow = util::hbox(6);
        target.set_hexpand(true);
        trow.append(&target);
        let browse = gtk::Button::with_label(&tr("linux.ws.browse"));
        {
            let target = target.clone();
            let name = name.clone();
            browse.connect_clicked(move |_| {
                let target = target.clone();
                let name = name.clone();
                glib::spawn_future_local(async move {
                    if let Some(p) = choose_folder(&tr("linux.ws.location")).await {
                        target.set_text(&p.join(trf!("linux.ws.import_target_name", name = name)).to_string_lossy());
                    }
                });
            });
        }
        trow.append(&browse);
        g.add(&tr("linux.ws.import_target"), "", &trow);
        d.content.append(&g.grid);
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("io.start"), "ok", "primary");
        d.set_default(&ok);
        if d.run().await.as_deref() != Some("ok") {
            d.close();
            return;
        }
        let tp = target.text().to_string();
        d.close();
        match call("import.obsidian_to_vault", json!({"source_path": src.to_string_lossy(), "target_path": tp})).await {
            Ok(r) => {
                let task = r.get("task").and_then(|t| t.as_str().map(String::from).or_else(|| t.get("id").and_then(Value::as_str).map(String::from))).unwrap_or_default();
                task_dialog(&task, &tr("linux.ws.import_obsidian"), true);
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

// ---------- 后台任务（ws.task） ----------

struct TaskWatch {
    task: String,
    on: Rc<dyn Fn(&Value)>,
}

thread_local! {
    static WATCHES: RefCell<Vec<TaskWatch>> = const { RefCell::new(Vec::new()) };
}

/// `ws.task` 事件：交给正在看这个任务的对话框；没人看的任务完成时轻提示。
pub fn on_task(p: &Value) {
    let task = api::s(p, "task").to_string();
    let list: Vec<Rc<dyn Fn(&Value)>> = WATCHES.with(|w| w.borrow().iter().filter(|x| x.task == task).map(|x| x.on.clone()).collect());
    if list.is_empty() {
        match api::s(p, "status") {
            "done" => {
                util::toast_ok(&trf!("linux.task.done", kind = task_kind_name(api::s(p, "kind"))));
                refresh_after_task(p);
            }
            "failed" => util::toast_error(&trf!("linux.task.failed", kind = task_kind_name(api::s(p, "kind")))),
            _ => {}
        }
        return;
    }
    for f in list {
        f(p);
    }
}

fn task_kind_name(kind: &str) -> String {
    let key = format!("linux.task.kind.{kind}");
    if crate::core::strings::has(&key) {
        tr(&key)
    } else {
        kind.to_string()
    }
}

fn refresh_after_task(p: &Value) {
    let ws = api::s(p, "ws").to_string();
    glib::spawn_future_local(async move {
        let _ = ctx().reload_workspaces().await;
        if ws == ctx().active() {
            let spaces: Vec<String> = ctx().spaces().iter().map(|s| s.space.id.clone()).collect();
            for s in spaces {
                let _ = ctx().load_tree(&s, true).await;
            }
        }
    });
}

/// 后台任务进度对话框：进度条、当前项、完成后显示报告（页面数、数据库、附件、降级项）。
pub fn task_dialog(task: &str, title: &str, open_result_vault: bool) {
    let d = dialogs::Dialog::new(None, title, 520);
    let phase = util::label(&tr("io.phase.queued"));
    let bar = gtk::ProgressBar::new();
    bar.set_pulse_step(0.1);
    let current = util::muted("");
    util::ellipsize(&current);
    d.content.append(&phase);
    d.content.append(&bar);
    d.content.append(&current);
    let result = util::vbox(8);
    result.set_visible(false);
    d.content.append(&result);
    let hide = d.add_button(&tr("io.hide"), "hide", "");
    let open_btn = d.add_button(&tr("io.openResult"), "open", "primary");
    open_btn.set_visible(false);
    let task = task.to_string();
    let pulse = glib::timeout_add_local(std::time::Duration::from_millis(120), {
        let bar = bar.clone();
        move || {
            if bar.fraction() <= 0.0 {
                bar.pulse();
            }
            glib::ControlFlow::Continue
        }
    });
    let pulse = Rc::new(RefCell::new(Some(pulse)));
    let last: Rc<RefCell<Value>> = Rc::new(RefCell::new(Value::Null));
    let on: Rc<dyn Fn(&Value)> = {
        let (phase, bar, current, result, open_btn, hide, last, pulse) = (phase.clone(), bar.clone(), current.clone(), result.clone(), open_btn.clone(), hide.clone(), last.clone(), pulse.clone());
        Rc::new(move |p: &Value| {
            last.replace(p.clone());
            let prog = p.get("progress").cloned().unwrap_or(Value::Null);
            let ph = api::s(&prog, "phase");
            if !ph.is_empty() {
                let key = format!("io.phase.{ph}");
                phase.set_text(&if crate::core::strings::has(&key) { tr(&key) } else { ph.to_string() });
            }
            let (done, total) = (api::f(&prog, "done"), api::f(&prog, "total"));
            if total > 0.0 {
                bar.set_fraction((done / total).clamp(0.0, 1.0));
            } else if let Some(f) = prog.as_f64() {
                bar.set_fraction(f.clamp(0.0, 1.0));
            }
            current.set_text(api::s(&prog, "current"));
            let status = api::s(p, "status");
            if status == "done" || status == "failed" {
                if let Some(id) = pulse.borrow_mut().take() {
                    id.remove();
                }
                bar.set_fraction(1.0);
                phase.set_text(&tr(if status == "done" { "io.doneToast" } else { "io.failedToast" }));
                util::clear_box(&result);
                let report = p.get("report").cloned().unwrap_or(Value::Null);
                fill_report(&result, &report);
                result.set_visible(true);
                hide.set_label(&tr("common.close"));
                open_btn.set_visible(status == "done");
                refresh_after_task(p);
            }
        })
    };
    WATCHES.with(|w| w.borrow_mut().push(TaskWatch { task: task.clone(), on }));
    let dd = d.clone();
    glib::spawn_future_local(async move {
        let r = dd.run().await;
        WATCHES.with(|w| w.borrow_mut().retain(|x| x.task != task));
        if let Some(id) = pulse.borrow_mut().take() {
            id.remove();
        }
        dd.close();
        if r.as_deref() == Some("open") {
            let p = last.borrow().clone();
            let report = p.get("report").cloned().unwrap_or(Value::Null);
            if open_result_vault {
                let ws = report.get("ws").and_then(Value::as_str).or_else(|| p.get("ws").and_then(Value::as_str)).unwrap_or("").to_string();
                let _ = ctx().reload_workspaces().await;
                if !ws.is_empty() && ws != ctx().active() {
                    switch_to(&ws);
                }
            } else if let Some(id) = api::arr(&report, "root_ids").first().and_then(Value::as_str) {
                if let Some(m) = crate::app::main() {
                    m.workbench.open_page(id, false);
                }
            }
        }
    });
}

/// 导入报告（与服务端导入报告同结构）。
pub fn fill_report(bx: &gtk::Box, r: &Value) {
    let counts = util::hbox(16);
    for (k, icon) in [("pages", "page"), ("databases", "database"), ("rows", "list"), ("files", "paperclip")] {
        let n = api::i(r, k);
        if n > 0 {
            let h = util::hbox(4);
            h.append(&icons::image(icon, 15));
            h.append(&gtk::Label::new(Some(&format!("{} {}", n, tr(&format!("linux.report.{k}"))))));
            counts.append(&h);
        }
    }
    bx.append(&counts);
    let err = api::s(r, "error");
    if !err.is_empty() {
        bx.append(&util::message_box("error", err));
    }
    let warnings = api::arr(r, "warnings");
    if !warnings.is_empty() {
        bx.append(&util::label(&trf!("io.warnings", n = warnings.len())));
        let list = util::vbox(2);
        for w in warnings.iter().take(300) {
            let code = api::s(w, "code");
            let key = format!("io.warn.{code}");
            let text = if crate::core::strings::has(&key) { tr(&key).replace("{detail}", api::s(w, "detail")) } else { api::s(w, "message").to_string() };
            let l = util::muted(&format!("{}  {}", api::s(w, "path"), text));
            l.add_css_class("ln-small");
            l.set_selectable(true);
            list.append(&l);
        }
        let om = api::i(r, "omitted_warnings");
        if om > 0 {
            list.append(&util::muted(&trf!("io.omitted", n = om)));
        }
        let sw = gtk::ScrolledWindow::new();
        sw.set_min_content_height(160);
        sw.set_max_content_height(260);
        sw.set_child(Some(&list));
        bx.append(&sw);
    }
}

// ---------- 添加服务器与登录（§8.1，照 Lemi §6） ----------

pub fn add_server_dialog() {
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(None, &tr("linux.ws.add_server"), 480);
        let g = util::FormGrid::new();
        let url = util::entry("", "https://note.example.com");
        g.add(&tr("linux.server.url"), "", &url);
        let mode = util::Segmented::new(&[("full", &tr("linux.server.mode_full")), ("ondemand", &tr("linux.server.mode_ondemand"))], "full");
        g.add(&tr("linux.server.cache_mode"), &tr("linux.server.cache_mode_tip"), &mode.widget);
        let folder = util::entry(&glib::home_dir().join("Lemon Note").to_string_lossy(), "");
        let frow = util::hbox(6);
        folder.set_hexpand(true);
        frow.append(&folder);
        let browse = gtk::Button::with_label(&tr("linux.ws.browse"));
        {
            let folder = folder.clone();
            browse.connect_clicked(move |_| {
                let folder = folder.clone();
                glib::spawn_future_local(async move {
                    if let Some(p) = choose_folder(&tr("linux.server.folder")).await {
                        folder.set_text(&p.to_string_lossy());
                    }
                });
            });
        }
        frow.append(&browse);
        g.add(&tr("linux.server.folder"), &tr("linux.server.folder_tip"), &frow);
        let limit = gtk::SpinButton::with_range(0.0, 1_000_000.0, 256.0);
        limit.set_value(2048.0);
        g.add(&tr("linux.server.cache_limit"), &tr("linux.server.cache_limit_tip"), &limit);
        {
            let frow = frow.clone();
            let limit = limit.clone();
            let set = move |v: &str| {
                frow.set_sensitive(v == "full");
                limit.set_sensitive(v == "ondemand");
            };
            set("full");
            mode.connect_changed(set);
        }
        d.content.append(&g.grid);
        let err = util::message_box("error", "");
        err.set_visible(false);
        d.content.append(&err);
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("common.next"), "ok", "primary");
        d.set_default(&ok);
        loop {
            if d.run().await.as_deref() != Some("ok") {
                d.close();
                return;
            }
            let u = url.text().trim().to_string();
            let m = mode.value();
            let mut p = json!({"url": u, "cache_mode": m});
            if m == "full" {
                p["folder"] = json!(folder.text().to_string());
            } else {
                p["cache_limit_mb"] = json!(limit.value() as i64);
            }
            ok.set_sensitive(false);
            let r = add_with_trust(p).await;
            ok.set_sensitive(true);
            match r {
                Ok(r) => {
                    d.close();
                    let id = r.get("ws").and_then(|w| w.get("id").or(Some(w))).and_then(Value::as_str).unwrap_or("").to_string();
                    let _ = ctx().reload_workspaces().await;
                    if login_flow(&id, "").await {
                        let _ = ctx().reload_workspaces().await;
                        switch_to(&id);
                    }
                    return;
                }
                Err(e) => {
                    err.set_text(&e.text());
                    err.set_visible(true);
                }
            }
        }
    });
}

/// `ws.add_server`；证书不受信时显示指纹确认后用 `server.trust` 固定再试。
async fn add_with_trust(p: Value) -> Result<Value, RpcError> {
    match call("ws.add_server", p.clone()).await {
        Err(e) if e.code == "tls_untrusted" => {
            let fp = api::s(&e.extra, "fingerprint").to_string();
            let msg = trf!("linux.server.tls_msg", subject = api::s(&e.extra, "subject"), fingerprint = fp);
            if !dialogs::confirm(None, &tr("linux.server.tls_title"), &msg, &tr("linux.server.trust"), true).await {
                return Err(RpcError::canceled());
            }
            call("server.trust", json!({"url": p.get("url"), "fingerprint": fp})).await?;
            call("ws.add_server", p).await
        }
        r => r,
    }
}

/// 登录流程：口令 → 两步验证 / 绑定两步验证（扫码）/ 必须改口令。成功返回 true。
pub async fn login_flow(ws: &str, username: &str) -> bool {
    let d = dialogs::Dialog::new(None, &tr("login.title"), 400);
    let stack = gtk::Stack::new();
    d.content.append(&stack);
    let err = util::message_box("error", "");
    err.set_visible(false);
    d.content.append(&err);
    // 口令
    let pg = util::FormGrid::new();
    let user = util::entry(username, "");
    let pass = util::password_entry("");
    pg.add(&tr("login.username"), "", &user);
    pg.add(&tr("login.password"), "", &pass);
    stack.add_named(&pg.grid, Some("password"));
    // 两步验证
    let mbox = util::vbox(8);
    mbox.append(&util::muted(&tr("login.mfaHint")));
    let code = util::entry("", "123456");
    code.set_activates_default(true);
    mbox.append(&code);
    stack.add_named(&mbox, Some("totp"));
    // 绑定两步验证
    let sbox = util::vbox(8);
    sbox.append(&util::muted(&tr("settings.scanQr")));
    let qr = gtk::DrawingArea::new();
    qr.set_content_width(180);
    qr.set_content_height(180);
    qr.set_halign(gtk::Align::Center);
    qr.add_css_class("ln-qr");
    sbox.append(&qr);
    let secret = gtk::Label::new(None);
    secret.add_css_class("ln-mono");
    secret.set_selectable(true);
    sbox.append(&secret);
    let scode = util::entry("", &tr("settings.enterCode"));
    sbox.append(&scode);
    stack.add_named(&sbox, Some("totp_setup"));
    // 恢复码
    let rbox = util::vbox(8);
    rbox.append(&util::muted(&tr("settings.recoveryTip")));
    let codes = gtk::Label::new(None);
    codes.add_css_class("ln-mono");
    codes.set_selectable(true);
    rbox.append(&codes);
    stack.add_named(&rbox, Some("recovery"));
    // 改口令
    let cg = util::FormGrid::new();
    let old = util::password_entry("");
    let new1 = util::password_entry("");
    let new2 = util::password_entry("");
    cg.add(&tr("settings.oldPassword"), "", &old);
    cg.add(&tr("settings.newPassword"), "", &new1);
    cg.add(&tr("setup.password2"), "", &new2);
    stack.add_named(&cg.grid, Some("must_change_password"));

    d.add_button(&tr("common.cancel"), "cancel", "");
    let ok = d.add_button(&tr("login.submit"), "ok", "primary");
    d.set_default(&ok);
    if username.is_empty() {
        user.grab_focus();
    } else {
        pass.grab_focus();
    }
    let mut stage = "password".to_string();
    loop {
        stack.set_visible_child_name(&stage);
        if d.run().await.as_deref() != Some("ok") {
            d.close();
            return false;
        }
        err.set_visible(false);
        ok.set_sensitive(false);
        let r = match stage.as_str() {
            "password" => call("server.login", json!({"ws": ws, "username": user.text().trim(), "password": pass.text().to_string(), "device_name": glib::host_name().to_string()})).await,
            "totp" => call("server.mfa", json!({"ws": ws, "code": code.text().trim()})).await,
            "totp_setup" => call("server.totp_confirm", json!({"ws": ws, "code": scode.text().trim()})).await,
            "recovery" => Ok(json!({"stage": "done"})),
            "must_change_password" => {
                if new1.text() != new2.text() {
                    Err(RpcError::new("mismatch", &tr("setup.mismatch")))
                } else {
                    call("server.change_password", json!({"ws": ws, "old": old.text().to_string(), "new": new1.text().to_string()})).await
                }
            }
            _ => Ok(json!({"stage": "done"})),
        };
        ok.set_sensitive(true);
        match r {
            Ok(v) => {
                let codes_v = api::arr(&v, "recovery_codes");
                if !codes_v.is_empty() {
                    codes.set_text(&codes_v.iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n"));
                    stage = "recovery".into();
                    ok.set_label(&tr("common.done"));
                    continue;
                }
                let next = api::s(&v, "stage").to_string();
                match next.as_str() {
                    "totp" | "mfa" => {
                        stage = "totp".into();
                        ok.set_label(&tr("login.verify"));
                        code.grab_focus();
                    }
                    "totp_setup" => {
                        match call("server.totp_setup", json!({"ws": ws})).await {
                            Ok(s) => {
                                secret.set_text(api::s(&s, "secret"));
                                let q = s.get("qr").cloned().unwrap_or(Value::Null);
                                crate::widgets::util::draw_qr(&qr, &q);
                            }
                            Err(e) => {
                                err.set_text(&e.text());
                                err.set_visible(true);
                            }
                        }
                        stage = "totp_setup".into();
                        ok.set_label(&tr("login.verify"));
                    }
                    "must_change_password" => {
                        stage = "must_change_password".into();
                        ok.set_label(&tr("common.save"));
                    }
                    _ => {
                        d.close();
                        let _ = ctx().reload_workspaces().await;
                        return true;
                    }
                }
            }
            Err(e) => {
                err.set_text(&e.text());
                err.set_visible(true);
            }
        }
    }
}

// ---------- 同步状态与拒收列表（§8.3、§9.6） ----------

pub fn sync_issues_dialog() {
    let ws = ctx().active();
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(None, &tr("linux.sync.issues"), 560);
        d.window.set_default_height(480);
        let status = util::muted("");
        d.content.append(&status);
        let list = util::vbox(6);
        let sw = gtk::ScrolledWindow::new();
        sw.set_vexpand(true);
        sw.set_child(Some(&list));
        d.content.append(&sw);
        let reload: Rc<dyn Fn()> = {
            let ws = ws.clone();
            let list = list.clone();
            let status = status.clone();
            Rc::new(move || {
                let ws = ws.clone();
                let list = list.clone();
                let status = status.clone();
                glib::spawn_future_local(async move {
                    if let Ok(s) = call("sync.status", json!({"ws": ws})).await {
                        status.set_text(&sync_text(&s));
                    }
                    util::clear_box(&list);
                    let r = call("sync.issues", json!({"ws": ws})).await.unwrap_or(Value::Null);
                    let items = api::arr(&r, "issues").to_vec();
                    if items.is_empty() {
                        list.append(&util::empty_state("success", &tr("linux.sync.no_issues"), ""));
                    }
                    for it in items {
                        list.append(&issue_row(&ws, &it, &list));
                    }
                });
            })
        };
        reload();
        let now = d.add_button(&tr("linux.sync.now"), "now", "");
        {
            let ws = ws.clone();
            let reload = reload.clone();
            now.connect_clicked(move |_| {
                let ws = ws.clone();
                let reload = reload.clone();
                glib::spawn_future_local(async move {
                    if let Err(e) = call("sync.now", json!({"ws": ws})).await {
                        util::toast_error(&e.text());
                    }
                    reload();
                });
            });
        }
        d.add_button(&tr("common.close"), "close", "");
        let _ = d.run().await;
        d.close();
    });
}

fn issue_row(ws: &str, it: &Value, list: &gtk::Box) -> gtk::Widget {
    let card = util::vbox(4);
    card.add_css_class("ln-card");
    util::margin(&card, 2);
    let inner = util::vbox(4);
    util::margin(&inner, 8);
    let title = format!("{} · {}", api::s(it, "t"), api::s(it, "title"));
    inner.append(&util::label(&title));
    let msg = util::muted(&format!("{} {}", api::s(it, "code"), api::s(it, "message")));
    msg.add_css_class("ln-small");
    inner.append(&msg);
    let row = util::hbox(6);
    let id = api::s(it, "id").to_string();
    for (action, key, style) in [("retry", "linux.sync.retry", ""), ("save_as_copy", "linux.sync.save_copy", ""), ("discard_local", "linux.sync.discard", "danger")] {
        let b = gtk::Button::with_label(&tr(key));
        if style == "danger" {
            b.add_css_class("destructive-action");
        }
        let (ws, id) = (ws.to_string(), id.clone());
        let cw = card.downgrade();
        b.connect_clicked(move |_| {
            let (ws, id) = (ws.clone(), id.clone());
            let cw = cw.clone();
            glib::spawn_future_local(async move {
                if action == "discard_local" && !dialogs::confirm(None, &tr("linux.sync.discard"), &tr("linux.sync.discard_msg"), &tr("linux.sync.discard"), true).await {
                    return;
                }
                match call("sync.resolve", json!({"ws": ws, "id": id, "action": action})).await {
                    Ok(_) => {
                        if let Some(c) = cw.upgrade() {
                            c.set_visible(false);
                        }
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
        row.append(&b);
    }
    inner.append(&row);
    card.append(&inner);
    let _ = list;
    card.upcast()
}

/// 同步状态的一句话。
pub fn sync_text(s: &Value) -> String {
    let pending = api::i(s, "pending");
    let last = api::i(s, "last_sync_at");
    let mut t = match api::s(s, "state") {
        "online" => tr("linux.sync.online"),
        "offline" => trf!("linux.sync.offline_pending", n = pending),
        "syncing" => tr("linux.sync.syncing"),
        "error" => format!("{}：{}", tr("linux.sync.error"), api::s(s, "error")),
        _ => String::new(),
    };
    if last > 0 {
        t.push_str("  ·  ");
        t.push_str(&trf!("linux.sync.last", time = util::format_time(last)));
    }
    if pending > 0 && api::s(s, "state") != "offline" {
        t.push_str("  ·  ");
        t.push_str(&trf!("linux.sync.pending", n = pending));
    }
    let c = api::i(s, "conflicts");
    if c > 0 {
        t.push_str("  ·  ");
        t.push_str(&trf!("linux.sync.issue_count", n = c));
    }
    t
}

// ---------- 托管与取消托管（§8.4） ----------

pub fn host_dialog(vault_ws: &str) {
    let vault_ws = vault_ws.to_string();
    glib::spawn_future_local(async move {
        let servers: Vec<Workspace> = ctx().workspaces().into_iter().filter(|w| !w.is_vault()).collect();
        if servers.is_empty() {
            if dialogs::confirm(None, &tr("linux.host.title"), &tr("linux.host.need_server"), &tr("linux.ws.add_server"), false).await {
                add_server_dialog();
            }
            return;
        }
        let d = dialogs::Dialog::new(None, &tr("linux.host.title"), 500);
        d.content.append(&util::muted(&tr("linux.host.tip")));
        let g = util::FormGrid::new();
        let opts: Vec<(String, String)> = servers.iter().map(|w| (w.id.clone(), w.display_name())).collect();
        let sdd = util::dropdown(&opts, &opts[0].0);
        g.add(&tr("linux.host.server"), "", &sdd);
        let target = util::Segmented::new(&[("new_space", &tr("linux.host.new_space")), ("space", &tr("linux.host.space_root")), ("page", &tr("linux.host.under_page"))], "new_space");
        g.add(&tr("linux.host.target"), "", &target.widget);
        let name = util::entry(&ctx().workspace(&vault_ws).map(|w| w.display_name()).unwrap_or_default(), "");
        g.add(&tr("common.name"), "", &name);
        let space_id = util::entry("", &tr("linux.host.space_id_ph"));
        g.add(&tr("linux.host.space_or_page"), &tr("linux.host.space_or_page_tip"), &space_id);
        d.content.append(&g.grid);
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("linux.host.start"), "ok", "primary");
        d.set_default(&ok);
        if d.run().await.as_deref() != Some("ok") {
            d.close();
            return;
        }
        let server_ws = util::dropdown_value(&sdd, &opts);
        let kind = target.value();
        let mut t = json!({"kind": kind});
        match kind.as_str() {
            "new_space" => t["name"] = json!(name.text().to_string()),
            "space" => t["space_id"] = json!(space_id.text().trim()),
            _ => t["page_id"] = json!(space_id.text().trim()),
        }
        d.close();
        match call("ws.host", json!({"ws": vault_ws, "server_ws": server_ws, "target": t})).await {
            Ok(r) => {
                let task = r.get("task").and_then(|t| t.as_str().map(String::from).or_else(|| t.get("id").and_then(Value::as_str).map(String::from))).unwrap_or_default();
                task_dialog(&task, &tr("linux.host.title"), false);
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

fn unhost(ws: &str) {
    let ws = ws.to_string();
    glib::spawn_future_local(async move {
        if !dialogs::confirm(None, &tr("linux.host.unhost"), &tr("linux.host.unhost_msg"), &tr("linux.host.unhost"), true).await {
            return;
        }
        match call("ws.unhost", json!({"ws": ws})).await {
            Ok(_) => {
                let _ = ctx().reload_workspaces().await;
                util::toast_ok(&tr("linux.host.unhosted"));
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

// ---------- 新建共享空间（同网页版 NewSpaceDialog.vue） ----------

pub fn new_space_dialog() {
    let ws = ctx().active();
    glib::spawn_future_local(async move {
        let Some(name) = dialogs::prompt(None, &tr("nav.newSpace"), &tr("common.name"), "").await else { return };
        if name.trim().is_empty() {
            return;
        }
        match api::post(&ws, "/api/spaces", json!({"name": name.trim(), "icon": ""})).await {
            Ok(r) => {
                let _ = ctx().load_spaces().await;
                if let Some(id) = r.get("space").and_then(|s| s.get("id")).and_then(Value::as_str) {
                    ctx().set_space(id);
                }
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

// ---------- 竖条底部的账号按钮 ----------

pub fn account_button() -> gtk::Button {
    let b = gtk::Button::new();
    let l = gtk::Label::new(Some("?"));
    l.add_css_class("ln-avatar");
    b.set_child(Some(&l));
    let lw = l.downgrade();
    let bw = b.downgrade();
    let refresh = move || {
        let me = ctx().me();
        let name = me.get("display_name").or_else(|| me.get("username")).and_then(Value::as_str).unwrap_or("").to_string();
        if let Some(l) = lw.upgrade() {
            l.set_text(&name.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_else(|| "·".into()));
        }
        if let Some(b) = bw.upgrade() {
            b.set_tooltip_text(Some(&name));
        }
    };
    ctx().on(Topic::Active, refresh.clone());
    ctx().on(Topic::Spaces, refresh);
    b.connect_clicked(|b| {
        let is_server = ctx().active_ws().map(|w| !w.is_vault()).unwrap_or(false);
        let mut items = vec![
            Item::new("settings.account", "user", || crate::features::settings::open(Some("account"))),
            Item::new("settings.appearance", "palette", || crate::features::settings::open(Some("appearance"))),
        ];
        if is_server {
            items.push(Item::separator());
            items.push(Item::new("linux.ws.logout", "logout", || {
                let ws = ctx().active();
                glib::spawn_future_local(async move {
                    let _ = call("server.logout", json!({"ws": ws})).await;
                    let _ = ctx().reload_workspaces().await;
                    if login_flow(&ws, "").await {
                        switch_to(&ws);
                    }
                });
            }));
        }
        items.push(Item::separator());
        items.push(Item::new("linux.menu.quit", "logout", || {
            if let Some(m) = crate::app::main() {
                crate::app::close::quit(&m);
            }
        }));
        let pop = menu::build(b, items);
        pop.set_position(gtk::PositionType::Right);
        pop.popup();
    });
    b
}

// ---------- 欢迎页（没有任何工作区）与新标签页 ----------

pub fn welcome_view() -> gtk::Widget {
    let bx = util::vbox(14);
    bx.set_valign(gtk::Align::Center);
    bx.set_halign(gtk::Align::Center);
    let logo = gtk::DrawingArea::new();
    logo.set_content_width(64);
    logo.set_content_height(64);
    logo.set_draw_func(|_, cr, w, _| icons::draw_brand(cr, w as f64));
    logo.set_halign(gtk::Align::Center);
    bx.append(&logo);
    let t = gtk::Label::new(Some(&tr("linux.welcome.title")));
    t.add_css_class("ln-title");
    bx.append(&t);
    let s = util::muted(&tr("linux.welcome.subtitle"));
    s.set_justify(gtk::Justification::Center);
    s.set_max_width_chars(48);
    bx.append(&s);
    let grid = gtk::Grid::new();
    grid.set_row_spacing(8);
    grid.set_column_spacing(8);
    grid.set_halign(gtk::Align::Center);
    let card = |icon: &str, key: &str, f: fn()| {
        let b = gtk::Button::new();
        b.add_css_class("ln-card");
        let v = util::vbox(6);
        util::margin(&v, 14);
        v.append(&icons::image(icon, 24));
        let l = gtk::Label::new(Some(&tr(key)));
        v.append(&l);
        b.set_child(Some(&v));
        b.set_size_request(170, 96);
        b.connect_clicked(move |_| f());
        b
    };
    grid.attach(&card("folder", "linux.ws.open_vault", open_vault_dialog), 0, 0, 1, 1);
    grid.attach(&card("plus", "linux.ws.new_vault", new_vault_dialog), 1, 0, 1, 1);
    grid.attach(&card("graph", "linux.ws.import_obsidian", import_obsidian_dialog), 0, 1, 1, 1);
    grid.attach(&card("server", "linux.ws.add_server", add_server_dialog), 1, 1, 1, 1);
    bx.append(&grid);
    bx.upcast()
}

/// 新标签页：最近打开的页面 + 快捷操作。
pub struct NewTabView {
    root: gtk::Box,
    _sub: crate::core::rescount::Tracker,
}

impl NewTabView {
    pub fn new() -> Rc<dyn TabView> {
        let root = util::vbox(16);
        root.add_css_class("ln-page");
        let inner = util::vbox(10);
        inner.set_halign(gtk::Align::Center);
        inner.set_valign(gtk::Align::Center);
        inner.set_vexpand(true);
        inner.set_size_request(420, -1);
        let t = gtk::Label::new(Some(&tr("linux.tabs.new")));
        t.add_css_class("ln-title");
        t.set_xalign(0.0);
        inner.append(&t);
        let actions = util::hbox(8);
        for (icon, key, action) in [("page", "nav.newPage", "app.cmd-new_page"), ("search", "linux.cmd.quick_switcher", "app.cmd-quick_switcher"), ("calendar", "linux.daily.today", "app.cmd-open_daily"), ("graph", "linux.graph.title", "app.cmd-open_graph")] {
            let b = util::button(Some(icon), &tr(key));
            b.set_action_name(Some(action));
            actions.append(&b);
        }
        inner.append(&actions);
        let recent = ctx().recent();
        let mut shown = 0;
        let list = util::vbox(1);
        for id in recent {
            let Some(p) = ctx().page(&id) else { continue };
            list.append(&crate::features::sidebar::simple_page_row(&p, 0));
            shown += 1;
            if shown >= 10 {
                break;
            }
        }
        if shown > 0 {
            let h = util::muted(&tr("nav.recent"));
            h.add_css_class("ln-section-title");
            inner.append(&h);
            inner.append(&list);
        }
        root.append(&inner);
        Rc::new(NewTabView { root, _sub: crate::core::rescount::Tracker::new("tab_view") })
    }
}

impl TabView for NewTabView {
    fn widget(&self) -> gtk::Widget {
        self.root.clone().upcast()
    }
    fn title(&self) -> String {
        tr("linux.tabs.new")
    }
    fn icon(&self) -> String {
        "plus".into()
    }
}
