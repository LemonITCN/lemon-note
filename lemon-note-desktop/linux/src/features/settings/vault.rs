//! 仓库与工作区相关的设置：文件与链接（§6.7 仓库设置、同步盘冲突、文件恢复）、日记与模板（§13.6）、
//! 工作区与同步（§8.3）、本机 MCP（§7.7）。
//!
//! 仓库设置：`vault.settings.get {ws}` → `{settings: {…}}`（也接受直接返回设置对象），
//! `vault.settings.set {ws, settings: {部分字段}}`（核心按字段合并）。云端工作区的日记与模板存空间级 settings。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Value};

use super::{code_row, row, section, spin, switch, tr_or, ws};
use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{api, tr};
use crate::trf;
use crate::widgets::{dialogs, pageicon, util};

fn vault_settings(r: &Value) -> Value {
    r.get("settings").cloned().filter(|v| v.is_object()).unwrap_or_else(|| r.clone())
}

/// 改一项或几项仓库设置（立即保存）。
fn save_vault(patch: Value) {
    let w = ws();
    glib::spawn_future_local(async move {
        if let Err(e) = call("vault.settings.set", json!({"ws": w, "settings": patch})).await {
            util::toast_error(&e.text());
        }
    });
}

fn seg_row(body: &gtk::Box, label: &str, tip: &str, opts: &[(&str, String)], cur: &str, key: &'static str) {
    let refs: Vec<(&str, &str)> = opts.iter().map(|(v, l)| (*v, l.as_str())).collect();
    let s = util::Segmented::new(&refs, cur);
    s.connect_changed(move |v| save_vault(json!({key: v})));
    body.append(&row(label, tip, &s.widget));
}

fn text_row(body: &gtk::Box, label: &str, tip: &str, cur: &str, ph: &str, save: impl Fn(String) + 'static) {
    let e = util::entry(cur, ph);
    e.set_width_chars(24);
    let save = Rc::new(save);
    let orig = Rc::new(RefCell::new(cur.to_string()));
    let commit = {
        let (save, orig) = (save.clone(), orig.clone());
        move |e: &gtk::Entry| {
            let v = e.text().trim().to_string();
            if *orig.borrow() != v {
                orig.replace(v.clone());
                save(v);
            }
        }
    };
    {
        let c = commit.clone();
        e.connect_activate(move |e| c(e));
    }
    let f = gtk::EventControllerFocus::new();
    let ew = e.downgrade();
    f.connect_leave(move |_| {
        if let Some(e) = ew.upgrade() {
            commit(&e);
        }
    });
    e.add_controller(f);
    body.append(&row(label, tip, &e));
}

// ---------- 文件与链接 ----------

pub fn page_files() -> gtk::Widget {
    let page = util::vbox(0);
    let gen = super::generation();
    let holder = page.clone();
    glib::spawn_future_local(async move {
        let r = call("vault.settings.get", json!({"ws": ws()})).await;
        if !super::alive(gen) {
            return;
        }
        let s = match r {
            Ok(r) => vault_settings(&r),
            Err(e) => {
                holder.append(&util::message_box("error", &e.text()));
                return;
            }
        };
        let g = |k: &str, d: &str| -> String {
            let v = api::s(&s, k);
            if v.is_empty() {
                d.to_string()
            } else {
                v.to_string()
            }
        };
        let gb = |k: &str, d: bool| s.get(k).and_then(Value::as_bool).unwrap_or(d);
        let t = |k: &str| tr(&format!("linux.settings.vault.{k}"));

        // 链接
        let (sec, body) = section(&t("links"), "");
        seg_row(&body, &t("link_style"), &t("link_style_tip"), &[("wikilink", "[[Wikilink]]".into()), ("markdown", "[Markdown](…)".into())], &g("link_style", "wikilink"), "link_style");
        seg_row(
            &body,
            &t("link_path"),
            &t("link_path_tip"),
            &[("shortest", t("link_path_shortest")), ("relative", t("link_path_relative")), ("absolute", t("link_path_absolute"))],
            &g("link_path", "shortest"),
            "link_path",
        );
        body.append(&row(&t("update_links"), &t("update_links_tip"), &switch(gb("update_links_on_rename", true), |v| save_vault(json!({"update_links_on_rename": v})))));
        holder.append(&sec);

        // 文件与文件夹
        let (sec, body) = section(&t("files"), "");
        seg_row(&body, &t("folder_note"), &t("folder_note_tip"), &[("sibling", t("folder_note_sibling")), ("inside", t("folder_note_inside"))], &g("folder_note", "sibling"), "folder_note");
        seg_row(&body, &t("new_note_location"), &t("new_note_location_tip"), &[("current", t("loc_current")), ("root", t("loc_root")), ("folder", t("loc_folder"))], &g("new_note_location", "current"), "new_note_location");
        text_row(&body, &t("new_note_folder"), "", &g("new_note_folder", ""), "", |v| save_vault(json!({"new_note_folder": v})));
        seg_row(&body, &t("delete_to"), &t("delete_to_tip"), &[("system_trash", t("delete_system")), ("vault_trash", t("delete_vault")), ("permanent", t("delete_permanent"))], &g("delete_to", "system_trash"), "delete_to");
        let excluded: Vec<String> = api::arr(&s, "excluded").iter().filter_map(Value::as_str).map(String::from).collect();
        body.append(&util::label_with_tip(&t("excluded"), &t("excluded_tip")));
        let (sw, tv) = util::text_area(&excluded.join("\n"), true, 4);
        body.append(&sw);
        let exb = gtk::Button::with_label(&tr("common.save"));
        exb.set_halign(gtk::Align::Start);
        exb.connect_clicked(move |_| {
            let list: Vec<String> = util::text_of(&tv).lines().map(|l| l.trim().to_string()).filter(|l| !l.is_empty()).collect();
            save_vault(json!({"excluded": list}));
            util::toast_ok(&tr("common.saved"));
        });
        body.append(&exb);
        body.append(&row(&t("show_all_files"), &t("show_all_files_tip"), &switch(gb("show_all_files", true), |v| {
            save_vault(json!({"show_all_files": v}));
            // 页面树的散落文件跟着变
            ctx().update_settings(json!({"show_all_files": v}));
        })));
        seg_row(&body, &t("line_ending"), "", &[("lf", "LF".into()), ("crlf", "CRLF".into())], &g("line_ending", "lf"), "line_ending");
        body.append(&row(&t("auto_write_id"), &t("auto_write_id_tip"), &switch(gb("auto_write_id", true), |v| save_vault(json!({"auto_write_id": v})))));
        holder.append(&sec);

        // 附件
        let (sec, body) = section(&t("attachments"), "");
        seg_row(
            &body,
            &t("attachment_location"),
            &t("attachment_location_tip"),
            &[("root", t("att_root")), ("folder", t("att_folder")), ("same", t("att_same")), ("subfolder", t("att_subfolder"))],
            &g("attachment_location", "subfolder"),
            "attachment_location",
        );
        text_row(&body, &t("attachment_folder"), "", &g("attachment_folder", "attachments"), "attachments", |v| save_vault(json!({"attachment_folder": v})));
        text_row(&body, &t("attachment_subfolder"), "", &g("attachment_subfolder", "_attachments"), "_attachments", |v| save_vault(json!({"attachment_subfolder": v})));
        seg_row(&body, &t("attachment_name"), &t("attachment_name_tip"), &[("original", t("name_original")), ("timestamp", t("name_timestamp"))], &g("attachment_name", "original"), "attachment_name");
        holder.append(&sec);

        // 文件恢复
        let (sec, body) = section(&t("recovery"), &t("recovery_tip"));
        let mins = spin(s.get("file_recovery_minutes").and_then(Value::as_f64).unwrap_or(5.0), 1.0, 1440.0, 1.0);
        mins.connect_value_changed(|s| save_vault(json!({"file_recovery_minutes": s.value() as i64})));
        body.append(&row(&t("recovery_minutes"), "", &mins));
        let days = spin(s.get("file_recovery_keep_days").and_then(Value::as_f64).unwrap_or(7.0), 1.0, 3650.0, 1.0);
        days.connect_value_changed(|s| save_vault(json!({"file_recovery_keep_days": s.value() as i64})));
        body.append(&row(&t("recovery_days"), "", &days));
        let rec = gtk::Button::with_label(&t("recovery_open"));
        rec.set_halign(gtk::Align::Start);
        rec.connect_clicked(|_| recovery_dialog());
        body.append(&rec);
        holder.append(&sec);

        // 同步盘冲突
        let (sec, body) = section(&t("conflicts"), &t("conflicts_tip"));
        let list = util::vbox(6);
        body.append(&list);
        holder.append(&sec);
        load_conflicts(&list, gen);
    });
    page.upcast()
}

fn load_conflicts(list: &gtk::Box, gen: u64) {
    let list = list.clone();
    glib::spawn_future_local(async move {
        let r = call("vault.conflicts", json!({"ws": ws()})).await;
        if !super::alive(gen) {
            return;
        }
        util::clear_box(&list);
        let items = match r {
            Ok(r) => api::arr(&r, "conflicts").to_vec(),
            Err(e) => {
                list.append(&util::muted(&e.text()));
                return;
            }
        };
        if items.is_empty() {
            list.append(&util::muted(&tr("linux.settings.vault.no_conflicts")));
        }
        for c in items {
            let r = util::hbox(8);
            let col = util::vbox(2);
            let l = util::label(api::s(&c, "path"));
            l.add_css_class("ln-mono");
            util::ellipsize(&l);
            col.append(&l);
            let orig = api::s(&c, "original");
            if !orig.is_empty() {
                let m = util::muted(&trf!("linux.settings.vault.conflict_of", path = orig));
                m.add_css_class("ln-small");
                col.append(&m);
            }
            col.set_hexpand(true);
            r.append(&col);
            for (action, key, danger) in [("merge", "linux.settings.vault.conflict_merge", false), ("keep_copy", "linux.settings.vault.conflict_keep", false), ("discard", "linux.settings.vault.conflict_discard", true)] {
                let b = gtk::Button::with_label(&tr(key));
                if danger {
                    b.add_css_class("destructive-action");
                } else {
                    b.add_css_class("ln-flat");
                }
                let id = c.get("id").and_then(Value::as_str).map(String::from).unwrap_or_else(|| api::s(&c, "path").to_string());
                let lw = list.downgrade();
                b.connect_clicked(move |_| {
                    let (id, lw) = (id.clone(), lw.clone());
                    glib::spawn_future_local(async move {
                        if danger && !dialogs::confirm(super::window().as_ref(), &tr(key), &id, &tr(key), true).await {
                            return;
                        }
                        match call("vault.resolve_conflict", json!({"ws": ws(), "id": id, "action": action})).await {
                            Ok(_) => {
                                if let Some(l) = lw.upgrade() {
                                    load_conflicts(&l, super::generation());
                                }
                            }
                            Err(e) => util::toast_error(&e.text()),
                        }
                    });
                });
                r.append(&b);
            }
            list.append(&r);
        }
    });
}

/// 文件恢复：最近被删除或覆盖的文件快照（§7.4），可预览与恢复。
fn recovery_dialog() {
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(super::window().as_ref(), &tr("linux.settings.vault.recovery"), 720);
        d.window.set_default_height(560);
        let paned = gtk::Paned::new(gtk::Orientation::Horizontal);
        paned.set_vexpand(true);
        let list = gtk::ListBox::new();
        let lsw = gtk::ScrolledWindow::new();
        lsw.set_child(Some(&list));
        lsw.set_size_request(260, -1);
        paned.set_start_child(Some(&lsw));
        let (psw, ptv) = util::text_area("", true, 20);
        ptv.set_editable(false);
        paned.set_end_child(Some(&psw));
        d.content.append(&paned);
        let restore = d.add_button(&tr("page.restore"), "restore", "primary");
        restore.set_sensitive(false);
        d.add_button(&tr("common.close"), "close", "");
        let items: Rc<RefCell<Vec<Value>>> = Rc::new(RefCell::new(Vec::new()));
        let sel: Rc<RefCell<Option<Value>>> = Rc::new(RefCell::new(None));
        match call("vault.recovery", json!({"ws": ws()})).await {
            Ok(r) => {
                let v = api::arr(&r, "items").to_vec();
                let v = if v.is_empty() { api::arr(&r, "snapshots").to_vec() } else { v };
                for it in &v {
                    let row = gtk::ListBoxRow::new();
                    let c = util::vbox(2);
                    util::margin(&c, 6);
                    let l = util::label(api::s(it, "path"));
                    util::ellipsize(&l);
                    c.append(&l);
                    let m = util::muted(&format!("{} · {}", util::format_time(api::i(it, "at").max(api::i(it, "created_at"))), tr_or(&format!("linux.settings.vault.reason_{}", api::s(it, "reason")), api::s(it, "reason"))));
                    m.add_css_class("ln-small");
                    c.append(&m);
                    row.set_child(Some(&c));
                    list.append(&row);
                }
                if v.is_empty() {
                    ptv.buffer().set_text(&tr("linux.settings.vault.no_recovery"));
                }
                items.replace(v);
            }
            Err(e) => ptv.buffer().set_text(&e.text()),
        }
        {
            let (items, sel, ptv, restore) = (items.clone(), sel.clone(), ptv.clone(), restore.clone());
            list.connect_row_selected(move |_, row| {
                let Some(row) = row else { return };
                let it = items.borrow().get(row.index() as usize).cloned();
                let Some(it) = it else { return };
                sel.replace(Some(it.clone()));
                restore.set_sensitive(true);
                let ptv = ptv.clone();
                let content = api::s(&it, "content").to_string();
                if !content.is_empty() {
                    ptv.buffer().set_text(&content);
                    return;
                }
                let id = api::s(&it, "id").to_string();
                glib::spawn_future_local(async move {
                    if let Ok(r) = call("vault.recovery", json!({"ws": ws(), "id": id})).await {
                        ptv.buffer().set_text(api::s(&r, "content"));
                    }
                });
            });
        }
        loop {
            match d.run().await.as_deref() {
                Some("restore") => {
                    let Some(it) = sel.borrow().clone() else { continue };
                    match call("vault.recovery", json!({"ws": ws(), "id": api::s(&it, "id"), "action": "restore"})).await {
                        Ok(_) => util::toast_ok(&tr("history.restored")),
                        Err(e) => util::toast_error(&e.text()),
                    }
                }
                _ => break,
            }
        }
        d.close();
    });
}

// ---------- 日记与模板（§13.6） ----------

pub fn page_daily() -> gtk::Widget {
    // 日记与模板设置只有一个真源：引擎的空间设置（§6.7），本地仓库与服务器一样走 /api/daily/settings、
    // /api/templates/settings；vault.json 里的 daily / templates 由核心投影，不在这里写。
    let page = util::vbox(0);
    let gen = super::generation();
    let holder = page.clone();
    glib::spawn_future_local(async move {
        let space = ctx().current_space().map(|s| s.space.id).unwrap_or_default();
        let q = format!("?space={}", api::enc(&space));
        let (d, t) = (api::get(&ws(), &format!("/api/daily/settings{q}")).await, api::get(&ws(), &format!("/api/templates/settings{q}")).await);
        if !super::alive(gen) {
            return;
        }
        let (daily, tpl) = match (d, t) {
            (Ok(d), Ok(t)) => (d.get("settings").cloned().unwrap_or(json!({})), t.get("settings").cloned().unwrap_or(json!({}))),
            (Err(e), _) | (_, Err(e)) => {
                holder.append(&util::message_box("error", &e.text()));
                return;
            }
        };
        // 改一项就整体 PUT（接口是整体替换），成功后以返回的设置为准
        let put: Rc<dyn Fn(&'static str, Rc<RefCell<Value>>, &str, Value)> = {
            let q = q.clone();
            Rc::new(move |kind: &'static str, st: Rc<RefCell<Value>>, key: &str, v: Value| {
                st.borrow_mut()[key] = v;
                let body = st.borrow().clone();
                let path = format!("/api/{kind}/settings{q}");
                glib::spawn_future_local(async move {
                    match api::put(&ws(), &path, body).await {
                        Ok(r) => {
                            if let Some(s) = r.get("settings").filter(|s| s.is_object()) {
                                *st.borrow_mut() = s.clone();
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            })
        };
        let t = |k: &str| tr(&format!("linux.settings.daily.{k}"));
        let ds = Rc::new(RefCell::new(if daily.is_object() { daily } else { json!({}) }));
        let ts = Rc::new(RefCell::new(if tpl.is_object() { tpl } else { json!({}) }));

        let (sec, body) = section(&tr("linux.daily.title"), &t("tip"));
        {
            let (put, st) = (put.clone(), ds.clone());
            let cur = api::s(&ds.borrow(), "parent_id").to_string();
            body.append(&row(&t("parent"), &t("parent_tip"), &page_button(&cur, &tr("io.spaceRoot"), true, move |id| put("daily", st.clone(), "parent_id", json!(id)))));
        }
        {
            let (put, st) = (put.clone(), ds.clone());
            let cur = api::s(&ds.borrow(), "format").to_string();
            text_row(&body, &t("format"), &t("format_tip"), if cur.is_empty() { "YYYY-MM-DD" } else { &cur }, "YYYY-MM-DD", move |v| put("daily", st.clone(), "format", json!(v)));
        }
        {
            let (put, st) = (put.clone(), ds.clone());
            let cur = api::s(&ds.borrow(), "template_id").to_string();
            body.append(&row(&t("template"), &t("template_tip"), &page_button(&cur, &t("no_template"), true, move |id| put("daily", st.clone(), "template_id", json!(id)))));
        }
        {
            let (put, st) = (put.clone(), ds.clone());
            let on = api::b(&ds.borrow(), "open_on_start");
            body.append(&row(&t("open_on_start"), "", &switch(on, move |v| put("daily", st.clone(), "open_on_start", json!(v)))));
        }
        holder.append(&sec);

        let (sec, body) = section(&tr("linux.templates.title"), &t("templates_tip"));
        {
            let (put, st) = (put.clone(), ts.clone());
            let cur = api::s(&ts.borrow(), "parent_id").to_string();
            body.append(&row(&t("templates_parent"), "", &page_button(&cur, &tr("io.spaceRoot"), true, move |id| put("templates", st.clone(), "parent_id", json!(id)))));
        }
        {
            let (put, st) = (put.clone(), ts.clone());
            let cur = api::s(&ts.borrow(), "date_format").to_string();
            text_row(&body, &t("date_format"), &t("vars_tip"), if cur.is_empty() { "YYYY-MM-DD" } else { &cur }, "YYYY-MM-DD", move |v| put("templates", st.clone(), "date_format", json!(v)));
        }
        {
            let (put, st) = (put.clone(), ts.clone());
            let cur = api::s(&ts.borrow(), "time_format").to_string();
            text_row(&body, &t("time_format"), "", if cur.is_empty() { "HH:mm" } else { &cur }, "HH:mm", move |v| put("templates", st.clone(), "time_format", json!(v)));
        }
        holder.append(&sec);
    });
    page.upcast()
}

/// 页面选择按钮：显示所选页面的图标与标题，点击用页面选择器重选；`empty_label` 是没选时的文字（选「空间根目录」即清空）。
fn page_button(cur: &str, empty_label: &str, allow_clear: bool, on_pick: impl Fn(String) + 'static) -> gtk::Button {
    let b = gtk::Button::new();
    b.add_css_class("ln-flat");
    let h = util::hbox(6);
    b.set_child(Some(&h));
    let show = {
        let h = h.clone();
        let empty_label = empty_label.to_string();
        move |id: &str| {
            while let Some(c) = h.first_child() {
                h.remove(&c);
            }
            match ctx().page(id).filter(|_| !id.is_empty()) {
                Some(m) => {
                    h.append(&pageicon::icon_widget_kind(m.icon(), &m.kind, 16));
                    let l = util::label(if m.title.is_empty() { &empty_label } else { &m.title });
                    util::ellipsize(&l);
                    h.append(&l);
                }
                None => {
                    let l = util::muted(if id.is_empty() { &empty_label } else { id });
                    h.append(&l);
                }
            }
        }
    };
    show(cur);
    let on_pick = Rc::new(on_pick);
    let show = Rc::new(show);
    b.connect_clicked(move |_| {
        let (on_pick, show) = (on_pick.clone(), show.clone());
        glib::spawn_future_local(async move {
            if let Some(id) = crate::features::obsidian::switcher::pick_page(&tr("linux.settings.daily.choose_page"), allow_clear).await {
                show(&id);
                on_pick(id);
            }
        });
    });
    b
}

// ---------- 工作区与同步（§8.3） ----------

pub fn page_workspace() -> gtk::Widget {
    let page = util::vbox(0);
    let (sec, body) = section(&tr("linux.settings.workspaces"), "");
    let active = ctx().active();
    for w in ctx().workspaces() {
        let r = util::hbox(8);
        let col = util::vbox(2);
        let n = util::hbox(6);
        n.append(&util::label(&w.display_name()));
        if w.id == active {
            n.append(&util::badge(&tr("settings.current"), "accent"));
        }
        n.append(&util::badge(&tr(if w.is_vault() { "linux.settings.kind_vault" } else { "linux.settings.kind_server" }), ""));
        col.append(&n);
        let m = util::muted(if w.is_vault() { &w.path } else { &w.url });
        m.add_css_class("ln-small");
        util::ellipsize(&m);
        col.append(&m);
        col.set_hexpand(true);
        r.append(&col);
        if w.id != active {
            let b = gtk::Button::with_label(&tr("linux.settings.switch_to"));
            b.add_css_class("ln-flat");
            let id = w.id.clone();
            b.connect_clicked(move |_| {
                crate::features::workspace::switch_to(&id);
                if let Some(win) = super::window() {
                    win.close();
                }
            });
            r.append(&b);
        }
        body.append(&r);
    }
    page.append(&sec);

    let Some(w) = ctx().active_ws() else { return page.upcast() };
    let synced = !w.is_vault() || w.hosted();
    if !w.is_vault() {
        let (sec, body) = section(&tr("linux.server.cache_mode"), &tr("linux.server.cache_mode_tip"));
        let mode = util::Segmented::new(&[("full", &tr("linux.server.mode_full")), ("ondemand", &tr("linux.server.mode_ondemand"))], if w.cache_mode.is_empty() { "full" } else { &w.cache_mode });
        {
            let id = w.id.clone();
            mode.connect_changed(move |v| {
                let (id, v) = (id.clone(), v.to_string());
                glib::spawn_future_local(async move {
                    let mut p = json!({"ws": id, "cache_mode": v});
                    if v == "full" {
                        let Some(f) = crate::features::workspace::choose_folder(&tr("linux.server.folder")).await else {
                            super::refresh();
                            return;
                        };
                        p["folder"] = json!(f.to_string_lossy());
                    }
                    match call("ws.update", p).await {
                        Ok(_) => {
                            let _ = ctx().reload_workspaces().await;
                            util::toast_info(&tr("linux.settings.cache_migrating"));
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                    super::refresh();
                });
            });
        }
        body.append(&row(&tr("linux.server.cache_mode"), "", &mode.widget));
        if w.cache_mode == "ondemand" {
            let lim = spin(w.cache_limit_mb.unwrap_or(2048) as f64, 0.0, 1_000_000.0, 256.0);
            let id = w.id.clone();
            lim.connect_value_changed(move |s| {
                let (id, v) = (id.clone(), s.value() as i64);
                glib::spawn_future_local(async move {
                    if let Err(e) = call("ws.update", json!({"ws": id, "cache_limit_mb": v})).await {
                        util::toast_error(&e.text());
                    }
                });
            });
            body.append(&row(&tr("linux.server.cache_limit"), &tr("linux.server.cache_limit_tip"), &lim));
        } else if !w.folder.is_empty() {
            let l = util::label(&w.folder);
            l.add_css_class("ln-mono");
            l.set_selectable(true);
            util::ellipsize(&l);
            body.append(&row(&tr("linux.server.folder"), "", &l));
        }
        page.append(&sec);
    }

    if synced {
        let (sec, body) = section(&tr("linux.sync.settings"), "");
        let status = util::label("");
        status.set_wrap(true);
        body.append(&status);
        let btns = util::hbox(8);
        let now = util::primary(&tr("linux.sync.now"));
        let pause = gtk::Button::with_label(&tr("linux.sync.pause"));
        let resume = gtk::Button::with_label(&tr("linux.sync.resume"));
        let issues = gtk::Button::with_label(&tr("linux.sync.issues"));
        btns.append(&now);
        btns.append(&pause);
        btns.append(&resume);
        btns.append(&issues);
        body.append(&btns);
        page.append(&sec);
        let load: Rc<dyn Fn()> = {
            let status = status.clone();
            let gen = super::generation();
            Rc::new(move || {
                let status = status.clone();
                glib::spawn_future_local(async move {
                    let r = call("sync.status", json!({"ws": ws()})).await;
                    if !super::alive(gen) {
                        return;
                    }
                    status.set_text(&match r {
                        Ok(s) => crate::features::workspace::sync_text(&s),
                        Err(e) => e.text(),
                    });
                });
            })
        };
        load();
        // 同步状态变化时刷新这一行
        {
            let load = load.clone();
            super::sub(ctx().on(crate::core::ctx::Topic::Sync, move || load()));
        }
        for (b, m) in [(&now, "sync.now"), (&pause, "sync.pause"), (&resume, "sync.resume")] {
            let load = load.clone();
            b.connect_clicked(move |_| {
                let load = load.clone();
                glib::spawn_future_local(async move {
                    if let Err(e) = call(m, json!({"ws": ws()})).await {
                        util::toast_error(&e.text());
                    }
                    load();
                });
            });
        }
        issues.connect_clicked(|_| crate::features::workspace::sync_issues_dialog());
    } else {
        let (sec, body) = section(&tr("linux.host.title"), &tr("linux.host.tip"));
        let b = gtk::Button::with_label(&tr("linux.host.title"));
        b.set_halign(gtk::Align::Start);
        let id = w.id.clone();
        b.connect_clicked(move |_| crate::features::workspace::host_dialog(&id));
        body.append(&b);
        page.append(&sec);
    }
    page.upcast()
}

// ---------- 本机 MCP（§7.7） ----------

pub fn page_mcp() -> gtk::Widget {
    let page = util::vbox(0);
    let (sec, body) = section(&tr("linux.settings.mcp"), &tr("linux.settings.mcp_tip"));
    let en = gtk::Switch::new();
    body.append(&row(&tr("linux.settings.mcp_enable"), "", &en));
    let port = spin(ctx().setting_f64("mcp_port", 47310.0), 1024.0, 65535.0, 1.0);
    body.append(&row(&tr("linux.settings.mcp_port"), &tr("linux.settings.mcp_port_tip"), &port));
    let detail = util::vbox(8);
    body.append(&detail);
    page.append(&sec);
    let token: Rc<RefCell<String>> = Rc::new(RefCell::new(String::new()));
    let render: Rc<dyn Fn(&Value)> = {
        let (detail, en, token) = (detail.clone(), en.clone(), token.clone());
        Rc::new(move |st: &Value| {
            util::clear_box(&detail);
            let on = api::b(st, "enabled");
            en.set_active(on);
            if !on {
                return;
            }
            let url = {
                let u = api::s(st, "url");
                if u.is_empty() {
                    format!("http://127.0.0.1:{}{}", api::i(st, "port"), api::s(st, "path"))
                } else {
                    u.to_string()
                }
            };
            detail.append(&row("MCP", "", &code_row(&url)));
            let t = {
                let fresh = api::s(st, "token");
                if !fresh.is_empty() {
                    token.replace(fresh.to_string());
                }
                token.borrow().clone()
            };
            if !t.is_empty() {
                detail.append(&util::message_box("info", &tr("settings.tokenCreated")));
                detail.append(&code_row(&t));
            } else {
                let pre = api::s(st, "token_prefix");
                let l = util::muted(&if pre.is_empty() { tr("linux.settings.mcp_token_hidden") } else { format!("{pre}…  {}", tr("linux.settings.mcp_token_hidden")) });
                l.add_css_class("ln-small");
                detail.append(&l);
            }
            let tok = if t.is_empty() { "<token>".to_string() } else { t.clone() };
            detail.append(&util::label("Claude Code"));
            detail.append(&code_row(&format!("claude mcp add --transport http lemon-note {url} --header \"Authorization: Bearer {tok}\"")));
            detail.append(&util::label("Cursor"));
            detail.append(&code_row(&format!("{{\n  \"mcpServers\": {{\n    \"lemon-note\": {{\n      \"url\": \"{url}\",\n      \"headers\": {{ \"Authorization\": \"Bearer {tok}\" }}\n    }}\n  }}\n}}")));
            detail.append(&util::label("Codex"));
            detail.append(&code_row(&format!("[mcp_servers.lemon-note]\nurl = \"{url}\"\nhttp_headers = {{ Authorization = \"Bearer {tok}\" }}")));
            let reset = gtk::Button::with_label(&tr("linux.settings.mcp_reset"));
            reset.set_halign(gtk::Align::Start);
            let token = token.clone();
            reset.connect_clicked(move |_| {
                let token = token.clone();
                glib::spawn_future_local(async move {
                    if !dialogs::confirm(super::window().as_ref(), &tr("linux.settings.mcp_reset"), &tr("linux.settings.mcp_reset_msg"), &tr("linux.settings.mcp_reset"), true).await {
                        return;
                    }
                    match call("mcp.reset_token", json!({"ws": ws()})).await {
                        Ok(r) => {
                            token.replace(api::s(&r, "token").to_string());
                            // 令牌只显示这一次：重画本页（令牌保存在本页的状态里）
                            if let Ok(st) = call("mcp.status", json!({"ws": ws()})).await {
                                let mut st = st;
                                st["token"] = json!(token.borrow().clone());
                                MCP_RENDER.with(|f| {
                                    if let Some(f) = f.borrow().as_ref() {
                                        f(&st);
                                    }
                                });
                            }
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
            detail.append(&reset);
        })
    };
    MCP_RENDER.with(|f| *f.borrow_mut() = Some(render.clone()));
    // 载入与开关切换期间不响应开关的状态变化（程序设置开关也会触发 state-set）
    let busy = Rc::new(std::cell::Cell::new(true));
    {
        let render = render.clone();
        let gen = super::generation();
        let busy = busy.clone();
        glib::spawn_future_local(async move {
            match call("mcp.status", json!({"ws": ws()})).await {
                Ok(st) if super::alive(gen) => render(&st),
                Err(e) if super::alive(gen) => util::toast_error(&e.text()),
                _ => {}
            }
            busy.set(false);
        });
    }
    {
        let render = render.clone();
        en.connect_state_set(move |_, on| {
            if busy.get() {
                return glib::Propagation::Proceed;
            }
            busy.set(true);
            let (render, busy) = (render.clone(), busy.clone());
            glib::spawn_future_local(async move {
                match call("mcp.set", json!({"ws": ws(), "enabled": on})).await {
                    Ok(st) => render(&if st.get("enabled").is_some() { st } else { json!({"enabled": on}) }),
                    Err(e) => util::toast_error(&e.text()),
                }
                busy.set(false);
            });
            glib::Propagation::Proceed
        });
    }
    port.connect_value_changed(|s| ctx().update_settings(json!({"mcp_port": s.value() as i64})));
    page.upcast()
}

thread_local! {
    /// 本机 MCP 页的重画函数（重置令牌后用新令牌重画；关窗 / 切页时随页面一起丢弃）
    static MCP_RENDER: RefCell<Option<Rc<dyn Fn(&Value)>>> = const { RefCell::new(None) };
}

/// 设置窗口切页 / 关窗时清掉本页的全局状态。
pub fn clear_state() {
    MCP_RENDER.with(|f| *f.borrow_mut() = None);
}
