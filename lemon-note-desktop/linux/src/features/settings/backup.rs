//! 备份（管理员，同网页版 BackupSection 与 backup/*）：备份目标列表（立即备份、备份列表、编辑、测试、
//! 百度授权、启用 / 停用、删除）、最近运行；目标编辑器（七种存储、模式、计划、保留、分卷、加密）、
//! 目标上的备份列表（校验、恢复到新目录）、运行详情（进度、日志、结果，可取消）、百度网盘设备码授权。
//! 有运行中的任务时每 2 秒刷新、否则 15 秒；定时器登记在设置窗口里，切页 / 关窗即取消。

use std::cell::RefCell;
use std::collections::HashMap;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Map, Value};

use super::{row, section, spin, switch, tr_or, ws};
use crate::core::rpc::call;
use crate::core::{api, icons, tr};
use crate::trf;
use crate::widgets::menu::{self, Item};
use crate::widgets::{dialogs, util};

const MASK: &str = "********";
const KIND_ORDER: [&str; 7] = ["local", "s3", "cos", "oss", "webdav", "sftp", "baidu"];

/// 字段：(键, 类型 text/password/number/switch/textarea, 占位, 可选, 有说明)
type Field = (&'static str, &'static str, &'static str, bool, bool);

fn fields(kind: &str) -> Vec<Field> {
    match kind {
        "local" => vec![("path", "text", "/mnt/nas/lemon-note-backup", false, true)],
        "s3" => vec![
            ("endpoint", "text", "s3.amazonaws.com / minio.example.com:9000", false, false),
            ("region", "text", "us-east-1", true, false),
            ("bucket", "text", "", false, false),
            ("prefix", "text", "lemon-note", true, false),
            ("access_key", "text", "", false, false),
            ("secret_key", "password", "", false, false),
            ("use_ssl", "switch", "", false, false),
            ("path_style", "switch", "", false, true),
        ],
        "cos" => vec![
            ("region", "text", "ap-guangzhou", false, false),
            ("bucket", "text", "backup-1250000000", false, false),
            ("prefix", "text", "lemon-note", true, false),
            ("secret_id", "text", "", false, false),
            ("secret_key", "password", "", false, false),
        ],
        "oss" => vec![
            ("region", "text", "cn-hangzhou", false, false),
            ("bucket", "text", "", false, false),
            ("prefix", "text", "lemon-note", true, false),
            ("access_key_id", "text", "", false, false),
            ("access_key_secret", "password", "", false, false),
            ("endpoint", "text", "", true, true),
            ("internal", "switch", "", false, true),
        ],
        "webdav" => vec![
            ("url", "text", "https://dav.jianguoyun.com/dav/", false, false),
            ("username", "text", "", false, false),
            ("password", "password", "", false, false),
            ("prefix", "text", "lemon-note", true, false),
        ],
        "sftp" => vec![
            ("host", "text", "", false, false),
            ("port", "number", "", false, false),
            ("username", "text", "", false, false),
            ("password", "password", "", true, false),
            ("private_key", "textarea", "", true, true),
            ("passphrase", "password", "", true, false),
            ("path", "text", "backup/lemon-note", true, false),
            ("host_key_sha256", "text", "", true, true),
        ],
        "baidu" => vec![("app_key", "text", "", false, true), ("secret_key", "password", "", false, false), ("app_name", "text", "", false, true), ("prefix", "text", "lemon-note", true, false)],
        _ => vec![],
    }
}

fn defaults(kind: &str) -> Map<String, Value> {
    let mut c = Map::new();
    for (k, t, ..) in fields(kind) {
        let v = match (k, t) {
            ("use_ssl", _) => json!(true),
            ("port", _) => json!(22),
            (_, "switch") => json!(false),
            (_, "number") => json!(0),
            _ => json!(""),
        };
        c.insert(k.into(), v);
    }
    c
}

fn sched_text(s: &Value) -> String {
    match api::s(s, "kind") {
        "hourly" => trf!("backup.schHourly", n = api::i(s, "every_hours")),
        "daily" => trf!("backup.schDaily", at = api::s(s, "at")),
        "weekly" => {
            let days: Vec<String> = api::arr(s, "weekdays").iter().filter_map(Value::as_i64).map(|d| tr(&format!("backup.wd.{d}"))).collect();
            trf!("backup.schWeekly", days = days.join(" "), at = api::s(s, "at"))
        }
        _ => tr("backup.sch.manual"),
    }
}

fn pct(p: &Value) -> f64 {
    let (bt, ft) = (api::f(p, "bytes_total"), api::f(p, "files_total"));
    if bt > 0.0 {
        (api::f(p, "bytes_done") / bt).clamp(0.0, 1.0)
    } else if ft > 0.0 {
        (api::f(p, "files_done") / ft).clamp(0.0, 1.0)
    } else {
        0.0
    }
}

fn base(id: &str) -> String {
    format!("/api/admin/backup/targets/{}", api::enc(id))
}

pub fn page_backup() -> gtk::Widget {
    let page = util::vbox(0);
    let (sec, body) = section(&tr("backup.targets"), &tr("backup.targetsTip"));
    let list = util::vbox(8);
    body.append(&list);
    let newb = util::button(Some("plus"), &tr("backup.newTarget"));
    newb.add_css_class("suggested-action");
    newb.set_halign(gtk::Align::Start);
    body.append(&newb);
    page.append(&sec);
    let (rsec, rbody) = section(&tr("backup.recentRuns"), "");
    let runs = gtk::Grid::new();
    runs.set_column_spacing(16);
    runs.set_row_spacing(4);
    rbody.append(&runs);
    rsec.set_visible(false);
    page.append(&rsec);
    let load: Rc<RefCell<Option<Rc<dyn Fn()>>>> = Rc::new(RefCell::new(None));
    let f: Rc<dyn Fn()> = {
        let load_ref = load.clone();
        let gen = super::generation();
        Rc::new(move || {
            let (list, runs, rsec) = (list.clone(), runs.clone(), rsec.clone());
            let load_ref = load_ref.clone();
            glib::spawn_future_local(async move {
                let w = ws();
                let a = api::get(&w, "/api/admin/backup/targets").await;
                let b = api::get_q(&w, "/api/admin/backup/runs", json!({"limit": 20})).await;
                if !super::alive(gen) {
                    return;
                }
                let targets = match a {
                    Ok(r) => api::arr(&r, "targets").to_vec(),
                    Err(e) => {
                        util::clear_box(&list);
                        list.append(&util::message_box("error", &e.text()));
                        return;
                    }
                };
                let rs = b.map(|r| api::arr(&r, "runs").to_vec()).unwrap_or_default();
                let reload = load_ref.borrow().clone();
                render_targets(&list, &targets, reload.clone());
                while let Some(c) = runs.first_child() {
                    runs.remove(&c);
                }
                rsec.set_visible(!rs.is_empty());
                for (i, r) in rs.iter().enumerate() {
                    let i = i as i32;
                    let t = util::muted(&util::format_time(api::i(r, "started_at")));
                    t.add_css_class("ln-small");
                    runs.attach(&t, 0, i, 1, 1);
                    runs.attach(&util::label(api::s(r, "target_name")), 1, i, 1, 1);
                    runs.attach(&util::label(&tr(&format!("backup.runKinds.{}", api::s(r, "kind")))), 2, i, 1, 1);
                    let st = util::label(&tr(&format!("backup.status.{}", api::s(r, "status"))));
                    if api::s(r, "status") == "failed" {
                        st.add_css_class("ln-danger");
                    }
                    runs.attach(&st, 3, i, 1, 1);
                    let by = api::f(r, "bytes");
                    runs.attach(&util::muted(&if by > 0.0 { util::format_bytes(by) } else { String::new() }), 4, i, 1, 1);
                    let open = util::icon_button("eye", &tr("common.open"));
                    let id = api::s(r, "id").to_string();
                    let reload = reload.clone();
                    open.connect_clicked(move |_| run_dialog(&id, reload.clone()));
                    runs.attach(&open, 5, i, 1, 1);
                }
                let busy = targets.iter().any(|x| x.get("running").map(|r| !r.is_null()).unwrap_or(false)) || rs.iter().any(|x| api::b(x, "running"));
                if let Some(reload) = reload {
                    super::timer(if busy { 2000 } else { 15000 }, move || reload());
                }
            });
        })
    };
    load.replace(Some(f.clone()));
    {
        let f = f.clone();
        newb.connect_clicked(move |_| target_editor(None, f.clone()));
    }
    f();
    page.upcast()
}

fn render_targets(list: &gtk::Box, targets: &[Value], reload: Option<Rc<dyn Fn()>>) {
    util::clear_box(list);
    if targets.is_empty() {
        list.append(&util::empty_state("cloud-up", &tr("backup.noTargets"), ""));
        return;
    }
    let reload = reload.unwrap_or_else(|| Rc::new(|| {}));
    for x in targets {
        let card = util::vbox(6);
        card.add_css_class("ln-card");
        let inner = util::vbox(6);
        util::margin(&inner, 10);
        card.append(&inner);
        let enabled = api::b(x, "enabled");
        if !enabled {
            card.set_opacity(0.65);
        }
        let head = util::hbox(8);
        let col = util::vbox(2);
        let n = util::hbox(6);
        n.append(&util::label(api::s(x, "name")));
        n.append(&util::badge(&tr(&format!("backup.kinds.{}", api::s(x, "kind"))), ""));
        n.append(&util::badge(&tr(if api::s(x, "mode") == "mirror" { "backup.modeMirror" } else { "backup.modeFull" }), ""));
        if x.get("encryption").map(|e| api::b(e, "enabled")).unwrap_or(false) {
            n.append(&util::badge(&tr("backup.encrypted"), "accent"));
        }
        if !enabled {
            n.append(&util::badge(&tr("backup.disabled"), ""));
        }
        col.append(&n);
        let mut meta = sched_text(x.get("schedule").unwrap_or(&Value::Null));
        let last = api::i(x, "last_run_at");
        if last > 0 {
            let st = api::s(x, "last_status");
            meta.push_str(&format!(" · {} {}", tr(&format!("backup.status.{}", if st.is_empty() { "success" } else { st })), util::format_relative(last)));
        }
        let next = api::i(x, "next_run_at");
        if next > 0 && enabled {
            meta.push_str(&format!(" · {}", trf!("backup.next", at = util::format_time(next))));
        }
        let m = util::muted(&meta);
        m.add_css_class("ln-small");
        col.append(&m);
        col.set_hexpand(true);
        head.append(&col);
        let running = x.get("running").cloned().filter(|r| !r.is_null());
        let id = api::s(x, "id").to_string();
        let runb = gtk::Button::with_label(&tr("backup.runNow"));
        runb.set_sensitive(running.is_none());
        {
            let (id, reload) = (id.clone(), reload.clone());
            runb.connect_clicked(move |_| {
                let (id, reload) = (id.clone(), reload.clone());
                glib::spawn_future_local(async move {
                    match api::post(&ws(), &format!("{}/run", base(&id)), json!({})).await {
                        Ok(r) => {
                            reload();
                            run_dialog(api::s(&r, "run_id"), Some(reload.clone()));
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
        }
        head.append(&runb);
        let lb = gtk::Button::with_label(&tr("backup.backups"));
        lb.add_css_class("ln-flat");
        {
            let (x2, reload) = (x.clone(), reload.clone());
            lb.connect_clicked(move |_| backup_list(&x2, reload.clone()));
        }
        head.append(&lb);
        let eb = util::icon_button("edit", &tr("common.edit"));
        {
            let (x2, reload) = (x.clone(), reload.clone());
            eb.connect_clicked(move |_| target_editor(Some(x2.clone()), reload.clone()));
        }
        head.append(&eb);
        {
            let (x2, reload) = (x.clone(), reload.clone());
            head.append(&menu::icon_button("more", &tr("common.more"), move || target_menu(&x2, reload.clone())));
        }
        inner.append(&head);
        if let Some(r) = running {
            let prog = r.get("progress").cloned().unwrap_or(Value::Null);
            let pr = util::hbox(8);
            let ph = util::muted(api::s(&prog, "phase"));
            ph.add_css_class("ln-small");
            pr.append(&ph);
            let bar = gtk::ProgressBar::new();
            bar.set_fraction(pct(&prog));
            bar.set_hexpand(true);
            bar.set_valign(gtk::Align::Center);
            pr.append(&bar);
            pr.append(&util::muted(&format!("{}%", (pct(&prog) * 100.0).round())));
            let g = gtk::GestureClick::new();
            let (rid, reload) = (api::s(&r, "id").to_string(), reload.clone());
            g.connect_released(move |_, _, _, _| run_dialog(&rid, Some(reload.clone())));
            pr.add_controller(g);
            inner.append(&pr);
        }
        list.append(&card);
    }
}

fn target_menu(x: &Value, reload: Rc<dyn Fn()>) -> Vec<Item> {
    let id = api::s(x, "id").to_string();
    let mut items = Vec::new();
    {
        let id = id.clone();
        items.push(Item::new("backup.test", "refresh", move || {
            let id = id.clone();
            glib::spawn_future_local(async move {
                match api::post(&ws(), &format!("{}/test", base(&id)), json!({})).await {
                    Ok(r) if api::b(&r, "ok") => {
                        let w = api::s(&r, "warning");
                        util::toast_ok(&format!("{}{}", tr("backup.testOk"), if w.is_empty() { String::new() } else { format!("：{w}") }));
                    }
                    Ok(r) => {
                        let hk = api::s(&r, "host_key");
                        util::toast_error(&if hk.is_empty() { api::s(&r, "error").to_string() } else { format!("{} {hk}", tr("backup.hostKey")) });
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }));
    }
    if api::s(x, "kind") == "baidu" {
        let (id, reload) = (id.clone(), reload.clone());
        items.push(Item::new("backup.baiduAuth", "key", move || baidu_auth(&id, reload.clone())));
    }
    let enabled = api::b(x, "enabled");
    {
        let (id, reload) = (id.clone(), reload.clone());
        items.push(Item::new(if enabled { "backup.disable" } else { "backup.enable" }, if enabled { "eye-off" } else { "eye" }, move || {
            let (id, reload) = (id.clone(), reload.clone());
            glib::spawn_future_local(async move {
                match api::put(&ws(), &base(&id), json!({"enabled": !enabled})).await {
                    Ok(_) => reload(),
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }));
    }
    let name = api::s(x, "name").to_string();
    items.push(Item::danger("common.delete", "trash", move || {
        let (id, name, reload) = (id.clone(), name.clone(), reload.clone());
        glib::spawn_future_local(async move {
            if !dialogs::confirm(super::window().as_ref(), &tr("backup.deleteTarget"), &trf!("backup.deleteTargetMsg", name = name), &tr("common.delete"), true).await {
                return;
            }
            match api::del(&ws(), &base(&id)).await {
                Ok(_) => reload(),
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }));
    items
}

/// 新建 / 编辑备份目标。
fn target_editor(target: Option<Value>, reload: Rc<dyn Fn()>) {
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(super::window().as_ref(), &tr(if target.is_some() { "backup.editTarget" } else { "backup.newTarget" }), 620);
        d.window.set_default_height(680);
        let sw = gtk::ScrolledWindow::new();
        sw.set_vexpand(true);
        sw.set_min_content_height(520);
        sw.set_hscrollbar_policy(gtk::PolicyType::Never);
        let bx = util::vbox(10);
        sw.set_child(Some(&bx));
        d.content.append(&sw);
        let t = target.clone().unwrap_or(Value::Null);
        let kind: Rc<RefCell<String>> = Rc::new(RefCell::new(if t.is_null() { "local".into() } else { api::s(&t, "kind").to_string() }));
        let config: Rc<RefCell<Map<String, Value>>> = Rc::new(RefCell::new({
            let mut c = defaults(&kind.borrow());
            if let Some(o) = t.get("config").and_then(Value::as_object) {
                for (k, v) in o {
                    c.insert(k.clone(), v.clone());
                }
            }
            c
        }));
        let name = util::entry(api::s(&t, "name"), &tr("backup.namePh"));
        bx.append(&row(&tr("common.name"), "", &name));
        // 存储位置
        let kopts: Vec<(&str, String)> = KIND_ORDER.iter().map(|k| (*k, tr(&format!("backup.kinds.{k}")))).collect();
        let kref: Vec<(&str, &str)> = kopts.iter().map(|(k, l)| (*k, l.as_str())).collect();
        let kseg = util::Segmented::new(&kref, &kind.borrow());
        kseg.widget.set_sensitive(target.is_none());
        bx.append(&util::label(&tr("backup.kind")));
        let ksw = gtk::ScrolledWindow::new();
        ksw.set_vscrollbar_policy(gtk::PolicyType::Never);
        ksw.set_child(Some(&kseg.widget));
        bx.append(&ksw);
        let fields_box = util::vbox(8);
        bx.append(&fields_box);
        let render_fields: Rc<dyn Fn()> = {
            let (fields_box, kind, config) = (fields_box.clone(), kind.clone(), config.clone());
            Rc::new(move || {
                util::clear_box(&fields_box);
                let k = kind.borrow().clone();
                for (key, typ, ph, optional, tip) in fields(&k) {
                    let label = format!("{}{}", tr_or(&format!("backup.f.{key}"), key), if optional { format!("（{}）", tr("common.optional")) } else { String::new() });
                    let tipt = if tip { tr(&format!("backup.tip.{key}")) } else { String::new() };
                    let cur = config.borrow().get(key).cloned().unwrap_or(Value::Null);
                    let w: gtk::Widget = match typ {
                        "switch" => {
                            let c = config.clone();
                            switch(cur.as_bool().unwrap_or(false), move |v| {
                                c.borrow_mut().insert(key.into(), json!(v));
                            })
                            .upcast()
                        }
                        "number" => {
                            let s = spin(cur.as_f64().unwrap_or(0.0), 0.0, 65535.0, 1.0);
                            let c = config.clone();
                            s.connect_value_changed(move |s| {
                                c.borrow_mut().insert(key.into(), json!(s.value() as i64));
                            });
                            s.upcast()
                        }
                        "textarea" => {
                            let (sw, tv) = util::text_area(if cur.as_str() == Some(MASK) { "" } else { cur.as_str().unwrap_or("") }, true, 3);
                            let c = config.clone();
                            tv.buffer().connect_changed(move |b| {
                                c.borrow_mut().insert(key.into(), json!(b.text(&b.start_iter(), &b.end_iter(), false).to_string()));
                            });
                            sw.set_hexpand(true);
                            sw.upcast()
                        }
                        _ => {
                            let e = util::entry(cur.as_str().unwrap_or(""), ph);
                            if typ == "password" {
                                e.set_visibility(false);
                            }
                            if key == "host_key_sha256" {
                                e.add_css_class("ln-mono");
                            }
                            e.set_hexpand(true);
                            let c = config.clone();
                            e.connect_changed(move |e| {
                                c.borrow_mut().insert(key.into(), json!(e.text().to_string()));
                            });
                            e.upcast()
                        }
                    };
                    fields_box.append(&row(&label, &tipt, &w));
                }
            })
        };
        render_fields();
        {
            let (kind, config, render_fields) = (kind.clone(), config.clone(), render_fields.clone());
            kseg.connect_changed(move |v| {
                if *kind.borrow() == v {
                    return;
                }
                kind.replace(v.to_string());
                config.replace(defaults(v));
                render_fields();
            });
        }
        // 测试连接
        let test_row = util::hbox(8);
        let test_btn = util::button(Some("refresh"), &tr("backup.test"));
        test_row.append(&test_btn);
        let test_res = util::hbox(6);
        test_row.append(&test_res);
        bx.append(&test_row);
        {
            let (kind, config, render_fields, test_res) = (kind.clone(), config.clone(), render_fields.clone(), test_res.clone());
            let tid = api::s(&t, "id").to_string();
            let test_fn: Rc<RefCell<Option<Rc<dyn Fn()>>>> = Rc::new(RefCell::new(None));
            let tf: Rc<dyn Fn()> = {
                let test_fn = test_fn.clone();
                Rc::new(move || {
                    let (kind, config, render_fields, test_res, tid, test_fn) = (kind.clone(), config.clone(), render_fields.clone(), test_res.clone(), tid.clone(), test_fn.clone());
                    util::clear_box(&test_res);
                    test_res.append(&util::spinner());
                    glib::spawn_future_local(async move {
                        let body = json!({"id": tid, "kind": *kind.borrow(), "config": Value::Object(config.borrow().clone())});
                        let r = api::post(&ws(), "/api/admin/backup/test", body).await;
                        util::clear_box(&test_res);
                        match r {
                            Ok(r) if api::b(&r, "ok") => {
                                let l = util::label(&tr("backup.testOk"));
                                l.add_css_class("ln-success");
                                test_res.append(&l);
                            }
                            Ok(r) if !api::s(&r, "host_key").is_empty() => {
                                let hk = api::s(&r, "host_key").to_string();
                                let l = util::label(&format!("{} {hk}", tr("backup.hostKey")));
                                l.add_css_class("ln-warning");
                                l.set_selectable(true);
                                test_res.append(&l);
                                let trust = gtk::Button::with_label(&tr("backup.trust"));
                                let tf = test_fn.borrow().clone();
                                trust.connect_clicked(move |_| {
                                    config.borrow_mut().insert("host_key_sha256".into(), json!(hk));
                                    render_fields();
                                    if let Some(f) = tf.clone() {
                                        f();
                                    }
                                });
                                test_res.append(&trust);
                            }
                            Ok(r) => {
                                let l = util::label(api::s(&r, "error"));
                                l.add_css_class("ln-danger");
                                l.set_wrap(true);
                                test_res.append(&l);
                            }
                            Err(e) => {
                                let l = util::label(&e.text());
                                l.add_css_class("ln-danger");
                                test_res.append(&l);
                            }
                        }
                    });
                })
            };
            test_fn.replace(Some(tf.clone()));
            test_btn.connect_clicked(move |_| tf());
        }
        // 模式、计划、保留
        let mode = util::Segmented::new(&[("full", &tr("backup.modeFull")), ("mirror", &tr("backup.modeMirror"))], if api::s(&t, "mode").is_empty() { "full" } else { api::s(&t, "mode") });
        bx.append(&row(&tr("backup.mode"), &tr("backup.modeTip"), &mode.widget));
        let sch = t.get("schedule").cloned().unwrap_or(json!({"kind": "daily", "at": "03:00"}));
        let sopts: Vec<(String, String)> = ["manual", "hourly", "daily", "weekly"].iter().map(|k| (k.to_string(), tr(&format!("backup.sch.{k}")))).collect();
        let sdd = util::dropdown(&sopts, if api::s(&sch, "kind").is_empty() { "daily" } else { api::s(&sch, "kind") });
        bx.append(&row(&tr("backup.schedule"), "", &sdd));
        let every = spin(if api::i(&sch, "every_hours") > 0 { api::f(&sch, "every_hours") } else { 6.0 }, 1.0, 168.0, 1.0);
        let every_row = row(&tr("backup.everyHours"), "", &every);
        bx.append(&every_row);
        let at = util::entry(if api::s(&sch, "at").is_empty() { "03:00" } else { api::s(&sch, "at") }, "03:00");
        at.set_width_chars(6);
        let at_row = row(&tr("backup.at"), "", &at);
        bx.append(&at_row);
        let days = util::hbox(4);
        let cur_days: Vec<i64> = api::arr(&sch, "weekdays").iter().filter_map(Value::as_i64).collect();
        let mut day_btns = Vec::new();
        for dnum in [1i64, 2, 3, 4, 5, 6, 0] {
            let b = gtk::ToggleButton::with_label(&tr(&format!("backup.wd.{dnum}")));
            b.set_active(cur_days.contains(&dnum) || (cur_days.is_empty() && dnum == 0));
            days.append(&b);
            day_btns.push((dnum, b));
        }
        bx.append(&days);
        let sched_vis = {
            let (every_row, at_row, days) = (every_row.clone(), at_row.clone(), days.clone());
            move |k: &str| {
                every_row.set_visible(k == "hourly");
                at_row.set_visible(k == "daily" || k == "weekly");
                days.set_visible(k == "weekly");
            }
        };
        sched_vis(&util::dropdown_value(&sdd, &sopts));
        {
            let sopts = sopts.clone();
            let sched_vis = sched_vis.clone();
            sdd.connect_selected_notify(move |d| sched_vis(&util::dropdown_value(d, &sopts)));
        }
        let ret = t.get("retention").cloned().unwrap_or(Value::Null);
        let geti = |k: &str, d: f64| if ret.get(k).is_some() { api::f(&ret, k) } else { d };
        let ret_box = util::vbox(8);
        let rkind = util::Segmented::new(&[("last", &tr("backup.keepLast")), ("tiered", &tr("backup.tiered"))], if api::s(&ret, "kind").is_empty() { "last" } else { api::s(&ret, "kind") });
        ret_box.append(&row(&tr("backup.retention"), "", &rkind.widget));
        let keep = spin(geti("keep_last", 7.0), 1.0, 1000.0, 1.0);
        let keep_row = row(&tr("backup.keepCount"), "", &keep);
        ret_box.append(&keep_row);
        let rd = spin(geti("daily", 7.0), 0.0, 1000.0, 1.0);
        let rw = spin(geti("weekly", 4.0), 0.0, 1000.0, 1.0);
        let rm = spin(geti("monthly", 6.0), 0.0, 1000.0, 1.0);
        let tiered = util::vbox(8);
        tiered.append(&row(&tr("backup.daily"), "", &rd));
        tiered.append(&row(&tr("backup.weekly"), "", &rw));
        tiered.append(&row(&tr("backup.monthly"), "", &rm));
        ret_box.append(&tiered);
        let vol = spin(geti("volume_mb", 1024.0), 16.0, 4096.0, 16.0);
        ret_box.append(&row(&tr("backup.volume"), &tr("backup.volumeTip"), &vol));
        bx.append(&ret_box);
        {
            let (keep_row, tiered) = (keep_row.clone(), tiered.clone());
            let v = move |k: &str| {
                keep_row.set_visible(k == "last");
                tiered.set_visible(k == "tiered");
            };
            v(&rkind.value());
            rkind.connect_changed(v);
        }
        {
            let ret_box = ret_box.clone();
            ret_box.set_visible(mode.value() == "full");
            mode.connect_changed(move |m| ret_box.set_visible(m == "full"));
        }
        // 加密
        let enc = t.get("encryption").cloned().unwrap_or(Value::Null);
        let has_pw = api::b(&enc, "has_password");
        let enc_on = gtk::Switch::new();
        enc_on.set_active(api::b(&enc, "enabled"));
        bx.append(&row(&tr("backup.encrypt"), &tr("backup.encryptTip"), &enc_on));
        let enc_pw = util::password_entry(&tr(if has_pw { "backup.passwordKeep" } else { "backup.passwordPh" }));
        enc_pw.set_visible(enc_on.is_active());
        bx.append(&enc_pw);
        {
            let enc_pw = enc_pw.clone();
            enc_on.connect_active_notify(move |s| enc_pw.set_visible(s.is_active()));
        }
        let en = gtk::Switch::new();
        en.set_active(t.is_null() || api::b(&t, "enabled"));
        bx.append(&row(&tr("backup.enabled"), "", &en));
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("common.save"), "ok", "primary");
        d.set_default(&ok);
        loop {
            if d.run().await.as_deref() != Some("ok") {
                break;
            }
            if name.text().trim().is_empty() {
                continue;
            }
            let pw = enc_pw.text().to_string();
            if enc_on.is_active() && !has_pw && pw.len() < 8 {
                util::toast_error(&tr("backup.passwordShort"));
                continue;
            }
            let sk = util::dropdown_value(&sdd, &sopts);
            let mut s = json!({"kind": sk});
            if sk == "hourly" {
                s["every_hours"] = json!(every.value() as i64);
            }
            if sk == "daily" || sk == "weekly" {
                s["at"] = json!(at.text().trim());
            }
            if sk == "weekly" {
                let mut ds: Vec<i64> = day_btns.iter().filter(|(_, b)| b.is_active()).map(|(d, _)| *d).collect();
                ds.sort();
                if ds.is_empty() {
                    ds.push(0);
                }
                s["weekdays"] = json!(ds);
            }
            let body = json!({
                "name": name.text().trim(),
                "kind": *kind.borrow(),
                "config": Value::Object(config.borrow().clone()),
                "mode": mode.value(),
                "schedule": s,
                "retention": {"kind": rkind.value(), "keep_last": keep.value() as i64, "daily": rd.value() as i64, "weekly": rw.value() as i64, "monthly": rm.value() as i64, "volume_mb": vol.value() as i64},
                "encryption": {"enabled": enc_on.is_active(), "password": if !pw.is_empty() { pw } else if has_pw { MASK.to_string() } else { String::new() }},
                "enabled": en.is_active(),
            });
            let r = match &target {
                Some(t) => api::put(&ws(), &base(api::s(t, "id")), body).await,
                None => api::post(&ws(), "/api/admin/backup/targets", body).await,
            };
            match r {
                Ok(v) => {
                    util::toast_ok(&tr("common.saved"));
                    reload();
                    if target.is_none() && *kind.borrow() == "baidu" {
                        let id = v.get("target").map(|t| api::s(t, "id").to_string()).unwrap_or_else(|| api::s(&v, "id").to_string());
                        if !id.is_empty() {
                            baidu_auth(&id, reload.clone());
                        }
                    }
                    break;
                }
                Err(e) => util::toast_error(&e.text()),
            }
        }
        d.close();
    });
}

/// 目标上的备份列表：校验、恢复。
fn backup_list(target: &Value, reload: Rc<dyn Fn()>) {
    let target = target.clone();
    glib::spawn_future_local(async move {
        let id = api::s(&target, "id").to_string();
        let d = dialogs::Dialog::new(super::window().as_ref(), &trf!("backup.backupsOf", name = api::s(&target, "name")), 680);
        d.window.set_default_height(520);
        let pwrow = util::hbox(6);
        let pw = util::password_entry(&tr("backup.password"));
        pw.set_hexpand(true);
        pwrow.append(&pw);
        let unlock = gtk::Button::with_label(&tr("backup.unlockList"));
        pwrow.append(&unlock);
        pwrow.set_visible(false);
        let err = util::message_box("error", "");
        err.set_visible(false);
        d.content.append(&err);
        d.content.append(&pwrow);
        let list = util::vbox(6);
        let sw = gtk::ScrolledWindow::new();
        sw.set_vexpand(true);
        sw.set_child(Some(&list));
        d.content.append(&sw);
        let restore_box = util::vbox(8);
        restore_box.set_visible(false);
        d.content.append(&restore_box);
        let load: Rc<dyn Fn(String)> = {
            let (id, list, err, pwrow, restore_box, pw, reload) = (id.clone(), list.clone(), err.clone(), pwrow.clone(), restore_box.clone(), pw.clone(), reload.clone());
            let dw = d.window.downgrade();
            Rc::new(move |password: String| {
                let (id, list, err, pwrow, restore_box, pw, reload, dw) = (id.clone(), list.clone(), err.clone(), pwrow.clone(), restore_box.clone(), pw.clone(), reload.clone(), dw.clone());
                util::clear_box(&list);
                list.append(&util::spinner());
                glib::spawn_future_local(async move {
                    let w = ws();
                    let r = if password.is_empty() { api::get(&w, &format!("{}/backups", base(&id))).await } else { api::post(&w, &format!("{}/backups", base(&id)), json!({"password": password})).await };
                    util::clear_box(&list);
                    let items = match r {
                        Ok(r) => {
                            err.set_visible(false);
                            api::arr(&r, "backups").to_vec()
                        }
                        Err(e) => {
                            err.set_text(&e.text());
                            err.set_visible(true);
                            pwrow.set_visible(true);
                            return;
                        }
                    };
                    if items.is_empty() {
                        list.append(&util::empty_state("database", &tr("backup.noBackups"), ""));
                    }
                    for b in items {
                        let r = util::hbox(8);
                        r.append(&icons::image(if api::s(&b, "mode") == "mirror" { "refresh" } else { "database" }, 18));
                        let col = util::vbox(2);
                        let n = util::hbox(6);
                        let nl = util::label(api::s(&b, "name"));
                        util::ellipsize(&nl);
                        n.append(&nl);
                        n.append(&util::badge(&tr(if api::s(&b, "mode") == "mirror" { "backup.modeMirror" } else { "backup.modeFull" }), ""));
                        if api::b(&b, "encrypted") {
                            n.append(&util::badge(&tr("backup.encrypted"), "accent"));
                        }
                        if !api::b(&b, "current") {
                            n.append(&util::badge(&trf!("backup.otherInstance", id = api::s(&b, "instance")), "warning"));
                        }
                        col.append(&n);
                        let mut sub = util::format_time(api::i(&b, "created_at"));
                        if api::f(&b, "size") > 0.0 {
                            sub.push_str(&format!(" · {}", util::format_bytes(api::f(&b, "size"))));
                        }
                        if api::i(&b, "volumes") > 1 {
                            sub.push_str(&format!(" · {}", trf!("backup.volumes", n = api::i(&b, "volumes"))));
                        }
                        if !api::s(&b, "note").is_empty() {
                            sub.push_str(&format!(" · {}", api::s(&b, "note")));
                        }
                        let sl = util::muted(&sub);
                        sl.add_css_class("ln-small");
                        col.append(&sl);
                        col.set_hexpand(true);
                        r.append(&col);
                        let vb = gtk::Button::with_label(&tr("backup.verify"));
                        vb.add_css_class("ln-flat");
                        {
                            let (id, name, pw, reload, dw) = (id.clone(), api::s(&b, "name").to_string(), pw.clone(), reload.clone(), dw.clone());
                            vb.connect_clicked(move |_| {
                                let (id, name, pwv, reload, dw) = (id.clone(), name.clone(), pw.text().to_string(), reload.clone(), dw.clone());
                                glib::spawn_future_local(async move {
                                    match api::post(&ws(), &format!("{}/verify", base(&id)), json!({"backup": name, "password": pwv})).await {
                                        Ok(r) => {
                                            if let Some(d) = dw.upgrade() {
                                                d.close();
                                            }
                                            run_dialog(api::s(&r, "run_id"), Some(reload));
                                        }
                                        Err(e) => util::toast_error(&e.text()),
                                    }
                                });
                            });
                        }
                        r.append(&vb);
                        let rb = gtk::Button::with_label(&tr("backup.restore"));
                        {
                            let (id, b2, restore_box, pw, reload, dw) = (id.clone(), b.clone(), restore_box.clone(), pw.clone(), reload.clone(), dw.clone());
                            rb.connect_clicked(move |_| restore_form(&restore_box, &id, &b2, &pw.text(), reload.clone(), dw.clone()));
                        }
                        r.append(&rb);
                        list.append(&r);
                    }
                });
            })
        };
        load(String::new());
        {
            let (load, pw) = (load.clone(), pw.clone());
            unlock.connect_clicked(move |_| load(pw.text().to_string()));
        }
        d.add_button(&tr("common.close"), "close", "");
        let _ = d.run().await;
        d.close();
    });
}

fn restore_form(bx: &gtk::Box, id: &str, b: &Value, list_pw: &str, reload: Rc<dyn Fn()>, dw: glib::WeakRef<gtk::Window>) {
    util::clear_box(bx);
    bx.set_visible(true);
    let h = util::hbox(2);
    h.append(&util::heading(&trf!("backup.restoreTitle", name = api::s(b, "name"))));
    h.append(&util::info_tip(&tr("backup.restoreTip")));
    bx.append(&h);
    let to = util::entry("", &tr("backup.restoreToPh"));
    to.add_css_class("ln-mono");
    bx.append(&row(&tr("backup.restoreTo"), "", &to));
    let rpw = util::password_entry("");
    if api::b(b, "encrypted") {
        bx.append(&row(&tr("backup.password"), "", &rpw));
    }
    let acts = util::hbox(8);
    acts.set_halign(gtk::Align::End);
    let cancel = gtk::Button::with_label(&tr("common.cancel"));
    {
        let bx = bx.clone();
        cancel.connect_clicked(move |_| bx.set_visible(false));
    }
    acts.append(&cancel);
    let start = util::primary(&tr("backup.startRestore"));
    let (id, name, list_pw) = (id.to_string(), api::s(b, "name").to_string(), list_pw.to_string());
    start.connect_clicked(move |btn| {
        let dir = to.text().trim().to_string();
        if dir.is_empty() {
            return;
        }
        btn.set_sensitive(false);
        let pw = if rpw.text().is_empty() { list_pw.clone() } else { rpw.text().to_string() };
        let (id, name, reload, dw, btn) = (id.clone(), name.clone(), reload.clone(), dw.clone(), btn.clone());
        glib::spawn_future_local(async move {
            match api::post(&ws(), &format!("{}/restore", base(&id)), json!({"backup": name, "to": dir, "password": pw})).await {
                Ok(r) => {
                    if let Some(d) = dw.upgrade() {
                        d.close();
                    }
                    run_dialog(api::s(&r, "run_id"), Some(reload));
                }
                Err(e) => {
                    util::toast_error(&e.text());
                    btn.set_sensitive(true);
                }
            }
        });
    });
    acts.append(&start);
    bx.append(&acts);
}

/// 一次运行的进度、日志与结果；运行中每 1.5 秒刷新（对话框关掉就停）。
fn run_dialog(run_id: &str, on_finished: Option<Rc<dyn Fn()>>) {
    if run_id.is_empty() {
        return;
    }
    let run_id = run_id.to_string();
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(super::window().as_ref(), &tr("backup.recentRuns"), 640);
        let bx = util::vbox(8);
        d.content.append(&bx);
        let cancel = d.add_button(&tr("backup.cancelRun"), "cancel_run", "danger");
        cancel.set_visible(false);
        d.add_button(&tr("common.close"), "close", "");
        let open = Rc::new(std::cell::Cell::new(true));
        let was_running = Rc::new(std::cell::Cell::new(false));
        let load: Rc<RefCell<Option<Rc<dyn Fn()>>>> = Rc::new(RefCell::new(None));
        let f: Rc<dyn Fn()> = {
            let (bx, cancel, open, was_running, load2, run_id, dw) = (bx.clone(), cancel.clone(), open.clone(), was_running.clone(), load.clone(), run_id.clone(), d.window.downgrade());
            let on_finished = on_finished.clone();
            Rc::new(move || {
                let (bx, cancel, open, was_running, load2, run_id, dw, on_finished) = (bx.clone(), cancel.clone(), open.clone(), was_running.clone(), load2.clone(), run_id.clone(), dw.clone(), on_finished.clone());
                glib::spawn_future_local(async move {
                    let r = api::get(&ws(), &format!("/api/admin/backup/runs/{}", api::enc(&run_id))).await;
                    if !open.get() {
                        return;
                    }
                    let run = match r {
                        Ok(r) => r,
                        Err(e) => {
                            util::toast_error(&e.text());
                            return;
                        }
                    };
                    if let Some(w) = dw.upgrade() {
                        w.set_title(Some(&format!("{} · {}", tr(&format!("backup.runKinds.{}", api::s(&run, "kind"))), api::s(&run, "target_name"))));
                    }
                    let running = api::b(&run, "running");
                    if was_running.get() && !running {
                        if let Some(f) = &on_finished {
                            f();
                        }
                    }
                    was_running.set(running);
                    cancel.set_visible(running);
                    util::clear_box(&bx);
                    let meta = util::hbox(10);
                    let st = util::label(&tr(&format!("backup.status.{}", api::s(&run, "status"))));
                    st.add_css_class("ln-bold");
                    meta.append(&st);
                    meta.append(&util::muted(&util::format_time(api::i(&run, "started_at"))));
                    if api::i(&run, "files") > 0 {
                        meta.append(&util::muted(&format!("{} {} · {}", api::i(&run, "files"), tr("backup.files"), util::format_bytes(api::f(&run, "bytes")))));
                    }
                    bx.append(&meta);
                    if running {
                        let p = run.get("progress").cloned().unwrap_or(Value::Null);
                        let ph = util::hbox(6);
                        ph.append(&util::muted(api::s(&p, "phase")));
                        ph.append(&util::spacer());
                        ph.append(&util::muted(&format!("{}%", (pct(&p) * 100.0).round())));
                        bx.append(&ph);
                        let bar = gtk::ProgressBar::new();
                        bar.set_fraction(pct(&p));
                        bx.append(&bar);
                    }
                    let e = api::s(&run, "error");
                    if !e.is_empty() {
                        bx.append(&util::message_box("error", e));
                    }
                    if let Some(res) = run.get("result").filter(|v| !v.is_null()) {
                        if api::s(&run, "kind") == "restore" && !api::s(res, "hint").is_empty() {
                            bx.append(&util::message_box("info", &format!("{}\n{}", api::s(res, "hint"), api::s(res, "dir"))));
                        }
                        if api::s(&run, "kind") == "verify" {
                            let ok = api::b(res, "ok");
                            bx.append(&util::message_box(if ok { "ok" } else { "error" }, &if ok { trf!("backup.verifyOk", n = api::i(res, "files")) } else { tr("backup.verifyBad") }));
                        }
                        for k in ["problems", "warnings"] {
                            for p in api::arr(res, k) {
                                let l = util::muted(&format!("· {}", p.as_str().unwrap_or("")));
                                l.add_css_class("ln-small");
                                bx.append(&l);
                            }
                        }
                    }
                    let log = api::s(&run, "log");
                    if !log.is_empty() {
                        let (sw, tv) = util::text_area(log, true, 10);
                        tv.set_editable(false);
                        bx.append(&sw);
                    }
                    if running {
                        let f = load2.borrow().clone();
                        glib::timeout_add_local_once(std::time::Duration::from_millis(1500), move || {
                            if let Some(f) = f {
                                f();
                            }
                        });
                    }
                });
            })
        };
        load.replace(Some(f.clone()));
        f();
        loop {
            match d.run().await.as_deref() {
                Some("cancel_run") => {
                    if let Err(e) = api::post(&ws(), &format!("/api/admin/backup/runs/{}/cancel", api::enc(&run_id)), json!({})).await {
                        util::toast_error(&e.text());
                    }
                    f();
                }
                _ => break,
            }
        }
        open.set(false);
        load.replace(None);
        d.close();
    });
}

/// 百度网盘设备码授权：二维码 + 用户码，按服务器给的间隔轮询。
fn baidu_auth(target_id: &str, reload: Rc<dyn Fn()>) {
    let id = target_id.to_string();
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(super::window().as_ref(), &tr("backup.baiduAuth"), 420);
        let bx = util::vbox(10);
        bx.append(&util::spinner());
        d.content.append(&bx);
        let close = d.add_button(&tr("common.close"), "close", "");
        let open = Rc::new(std::cell::Cell::new(true));
        let w = ws();
        match api::post(&w, &format!("{}/baidu/device", base(&id)), json!({})).await {
            Ok(dev) => {
                util::clear_box(&bx);
                let url = api::s(&dev, "verification_url").to_string();
                let code = api::s(&dev, "user_code").to_string();
                let link = format!("{url}{}code={}", if url.contains('?') { "&" } else { "?" }, api::enc(&code));
                let qr = gtk::DrawingArea::new();
                qr.set_content_width(180);
                qr.set_content_height(180);
                qr.set_halign(gtk::Align::Center);
                qr.add_css_class("ln-qr");
                if let Ok(q) = call("qr.encode", json!({"text": link})).await {
                    util::draw_qr(&qr, &q);
                }
                bx.append(&qr);
                let c = gtk::Label::new(Some(&code));
                c.add_css_class("ln-title");
                c.add_css_class("ln-mono");
                c.set_selectable(true);
                bx.append(&c);
                bx.append(&util::muted(&tr("backup.baiduTip")));
                let lb = gtk::Button::with_label(&url);
                lb.add_css_class("ln-flat");
                {
                    let url = url.clone();
                    lb.connect_clicked(move |b| util::open_uri(util::root_window(b).as_ref(), &url));
                }
                bx.append(&lb);
                let wait = util::hbox(6);
                wait.append(&util::spinner());
                wait.append(&util::muted(&tr("backup.baiduWaiting")));
                bx.append(&wait);
                let interval = Rc::new(std::cell::Cell::new(api::i(&dev, "interval").max(3) as u64));
                // 轮询：对话框关掉即停
                let (open2, id2, bx2, close2, reload2) = (open.clone(), id.clone(), bx.clone(), close.clone(), reload.clone());
                glib::spawn_future_local(async move {
                    loop {
                        glib::timeout_future(std::time::Duration::from_secs(interval.get())).await;
                        if !open2.get() {
                            return;
                        }
                        match api::post(&ws(), &format!("{}/baidu/poll", base(&id2)), json!({})).await {
                            Ok(r) if api::s(&r, "status") == "authorized" => {
                                util::clear_box(&bx2);
                                bx2.append(&util::message_box("ok", &tr("backup.baiduOk")));
                                close2.set_label(&tr("common.done"));
                                reload2();
                                return;
                            }
                            Ok(r) => {
                                if api::b(&r, "slow_down") {
                                    interval.set(interval.get() + 5);
                                }
                            }
                            Err(e) => {
                                util::clear_box(&bx2);
                                bx2.append(&util::message_box("error", &e.text()));
                                return;
                            }
                        }
                    }
                });
            }
            Err(e) => {
                util::clear_box(&bx);
                bx.append(&util::message_box("error", &e.text()));
            }
        }
        let _ = d.run().await;
        open.set(false);
        d.close();
        let _ = HashMap::<(), ()>::new();
    });
}
