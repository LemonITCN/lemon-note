//! 在线升级（docs/desktop.md §16，照 Lemi §11.4）：`update.check` / `update.download` / `update.apply`。
//! 界面在「设置 → 关于」里：当前版本、检查更新、新版本说明、下载进度（`ws.task` 或 `file.progress`）、
//! 「安装并重启」（解压版）或安装命令（deb / rpm）。启动时按设置自动检查一次，有新版本时轻提示。

use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Value};

use crate::core::ctx::ctx;
use crate::core::rpc::{call, rpc};
use crate::core::{api, tr};
use crate::trf;
use crate::widgets::util;

/// 启动后的自动检查（不联网与否由核心按 check_update 与上次时间决定）。
/// 这个构建有没有在线升级（核心没有内置发布公钥时 hello 的 update_enabled 为假）。
pub fn enabled() -> bool {
    ctx().hello.borrow().get("update_enabled").and_then(Value::as_bool).unwrap_or(true)
}

pub fn startup_check() {
    if !ctx().setting_bool("check_update", true) || !enabled() {
        return;
    }
    glib::spawn_future_local(async move {
        glib::timeout_future(std::time::Duration::from_secs(8)).await;
        if let Ok(r) = call("update.check", json!({})).await {
            if api::b(&r, "newer") {
                util::toast_info(&trf!("linux.update.available", version = api::s(&r, "latest")));
            }
        }
    });
}

/// 「关于」页里的升级区块。
pub fn section() -> gtk::Box {
    let bx = util::vbox(8);
    let status = util::muted("");
    let notes = gtk::Label::new(None);
    notes.set_wrap(true);
    notes.set_xalign(0.0);
    notes.set_selectable(true);
    let progress = gtk::ProgressBar::new();
    progress.set_visible(false);
    let row = util::hbox(8);
    let check = gtk::Button::with_label(&tr("linux.update.check"));
    let download = util::primary(&tr("linux.update.download"));
    download.set_visible(false);
    let install = util::primary(&tr("linux.update.install"));
    install.set_visible(false);
    let browser = gtk::Button::with_label(&tr("linux.update.view"));
    browser.set_visible(false);
    row.append(&check);
    row.append(&download);
    row.append(&install);
    row.append(&browser);
    let cmd_box = util::hbox(6);
    cmd_box.set_visible(false);
    bx.append(&status);
    bx.append(&notes);
    bx.append(&progress);
    bx.append(&row);
    bx.append(&cmd_box);

    if !enabled() {
        status.set_text(&format!("{}\n{}", trf!("linux.update.current", version = super::VERSION), tr("linux.update.unavailable")));
        row.set_visible(false);
        return bx;
    }
    let state: Rc<std::cell::RefCell<Value>> = Rc::new(std::cell::RefCell::new(Value::Null));
    let path: Rc<std::cell::RefCell<String>> = Rc::new(std::cell::RefCell::new(String::new()));

    let show = {
        let status = status.clone();
        let notes = notes.clone();
        let download = download.clone();
        let install = install.clone();
        let browser = browser.clone();
        let state = state.clone();
        let path = path.clone();
        Rc::new(move |r: &Value| {
            state.replace(r.clone());
            let cur = api::s(r, "current");
            let latest = api::s(r, "latest");
            let mut s = trf!("linux.update.current", version = if cur.is_empty() { super::VERSION } else { cur });
            if api::b(r, "newer") {
                s.push_str("  ·  ");
                s.push_str(&trf!("linux.update.available", version = latest));
                notes.set_text(api::s(r, "notes"));
                browser.set_visible(!api::s(r, "url").is_empty());
                let can = api::b(r, "can_install");
                let downloaded = api::s(r, "downloaded").to_string();
                if !downloaded.is_empty() {
                    path.replace(downloaded);
                }
                download.set_visible(can && path.borrow().is_empty());
                install.set_visible(can && !path.borrow().is_empty());
                if !can {
                    let reason = api::s(r, "reason");
                    if !reason.is_empty() {
                        s.push_str("\n");
                        s.push_str(reason);
                    }
                }
            } else if !latest.is_empty() {
                s.push_str("  ·  ");
                s.push_str(&tr("linux.update.latest"));
            }
            let err = api::s(r, "error");
            if !err.is_empty() {
                s.push_str("\n");
                s.push_str(&trf!("linux.update.check_failed", reason = err));
            }
            status.set_text(&s);
        })
    };
    {
        let show = show.clone();
        glib::spawn_future_local(async move {
            if let Ok(r) = call("update.check", json!({})).await {
                show(&r);
            }
        });
    }
    {
        let show = show.clone();
        let status = status.clone();
        check.connect_clicked(move |b| {
            b.set_sensitive(false);
            let b = b.clone();
            let show = show.clone();
            let status = status.clone();
            glib::spawn_future_local(async move {
                match call("update.check", json!({"refresh": true})).await {
                    Ok(r) => show(&r),
                    Err(e) => status.set_text(&trf!("linux.update.check_failed", reason = e.text())),
                }
                b.set_sensitive(true);
            });
        });
    }
    {
        let state = state.clone();
        browser.connect_clicked(move |b| {
            let url = api::s(&state.borrow(), "url").to_string();
            util::open_uri(util::root_window(b).as_ref(), &url);
        });
    }
    {
        let progress = progress.clone();
        let path = path.clone();
        let install = install.clone();
        let status = status.clone();
        download.connect_clicked(move |b| {
            b.set_sensitive(false);
            progress.set_visible(true);
            progress.set_fraction(0.0);
            let op = format!("update-{}", std::process::id());
            let p2 = progress.clone();
            let op2 = op.clone();
            let sub = rpc().on("file.progress", move |p| {
                if api::s(p, "op") == op2 {
                    let total = api::f(p, "total");
                    if total > 0.0 {
                        p2.set_fraction((api::f(p, "done") / total).clamp(0.0, 1.0));
                    }
                }
            });
            let b = b.clone();
            let progress = progress.clone();
            let path = path.clone();
            let install = install.clone();
            let status = status.clone();
            glib::spawn_future_local(async move {
                let r = call("update.download", json!({"op": op})).await;
                rpc().off(sub);
                progress.set_visible(false);
                match r {
                    Ok(v) => {
                        path.replace(api::s(&v, "path").to_string());
                        b.set_visible(false);
                        install.set_visible(true);
                    }
                    Err(e) => {
                        b.set_sensitive(true);
                        let msg = if e.code == "update_bad_signature" { tr("linux.update.bad_signature") } else { e.text() };
                        status.set_text(&msg);
                        util::toast_error(&msg);
                    }
                }
            });
        });
    }
    {
        let path = path.clone();
        let cmd_box = cmd_box.clone();
        install.connect_clicked(move |b| {
            let p = path.borrow().clone();
            let cmd_box = cmd_box.clone();
            let b = b.clone();
            glib::spawn_future_local(async move {
                match call("update.apply", json!({"path": p, "pid": std::process::id()})).await {
                    Ok(r) if api::s(&r, "action") == "quit" => {
                        // 替换程序已由核心启动：立即退出（不再确认）
                        if let Some(m) = super::main() {
                            m.save_state();
                            m.workbench.clear();
                            m.quitting.set(true);
                            super::tray::shutdown();
                            if let Some(app) = m.window.application() {
                                app.quit();
                            }
                        }
                    }
                    Ok(r) => {
                        util::clear_box(&cmd_box);
                        let cmd = api::s(&r, "command").to_string();
                        let l = gtk::Label::new(Some(&cmd));
                        l.add_css_class("ln-mono");
                        l.set_selectable(true);
                        l.set_wrap(true);
                        l.set_hexpand(true);
                        l.set_xalign(0.0);
                        cmd_box.append(&l);
                        let copy = gtk::Button::with_label(&tr("linux.update.copy_command"));
                        copy.connect_clicked(move |_| {
                            util::copy_text(&cmd);
                            util::toast_info(&tr("common.copied"));
                        });
                        cmd_box.append(&copy);
                        cmd_box.set_visible(true);
                        let msg = api::s(&r, "message");
                        if !msg.is_empty() {
                            util::toast_info(msg);
                        }
                        b.set_visible(false);
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
    }
    bx
}
