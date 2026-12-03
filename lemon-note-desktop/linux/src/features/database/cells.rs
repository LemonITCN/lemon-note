//! 单元格（同网页版 CellValue.vue、CellEditor.vue）：各属性类型的显示与编辑弹层。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::glib;
use gtk::prelude::*;
use serde_json::{json, Value};

use super::{is_computed, user_name, Db};
use crate::core::ctx::ctx;
use crate::core::model::value_text;
use crate::core::rpc::call;
use crate::core::{api, icons, palette, tr};
use crate::widgets::{dialogs, pageicon, util};

/// 数字格式（同网页版 formatNumber）。
pub fn format_number(v: &Value, fmt: &str) -> String {
    let n = match v {
        Value::Null => return String::new(),
        Value::Number(n) => n.as_f64().unwrap_or(0.0),
        Value::String(s) if s.is_empty() => return String::new(),
        Value::String(s) => match s.trim().parse::<f64>() {
            Ok(n) => n,
            Err(_) => return s.clone(),
        },
        other => return value_text(other),
    };
    let group = |x: f64, decimals: usize| -> String {
        let s = format!("{:.*}", decimals, x.abs());
        let (int, frac) = match s.split_once('.') {
            Some((a, b)) => (a.to_string(), Some(b.to_string())),
            None => (s.clone(), None),
        };
        let mut out = String::new();
        for (i, c) in int.chars().enumerate() {
            if i > 0 && (int.len() - i) % 3 == 0 {
                out.push(',');
            }
            out.push(c);
        }
        if let Some(f) = frac {
            out.push('.');
            out.push_str(&f);
        }
        if x < 0.0 {
            format!("-{out}")
        } else {
            out
        }
    };
    match fmt {
        "comma" => {
            if n.fract() == 0.0 {
                group(n, 0)
            } else {
                group(n, 3).trim_end_matches('0').to_string()
            }
        }
        "percent" => {
            let s = format!("{:.1}", n * 100.0);
            format!("{}%", s.trim_end_matches(".0"))
        }
        "yuan" => format!("¥{}", group(n, 2)),
        "dollar" => format!("${}", group(n, 2)),
        "euro" => format!("€{}", group(n, 2)),
        _ => {
            if n.fract() == 0.0 && n.abs() < 1e15 {
                format!("{}", n as i64)
            } else {
                let r = (n * 1e6).round() / 1e6;
                format!("{r}")
            }
        }
    }
}

/// 日期值的文字（同网页版 dateText）。
pub fn date_text(v: &Value) -> String {
    match v {
        Value::String(s) => s.clone(),
        Value::Object(_) => {
            let s = api::s(v, "start");
            let e = api::s(v, "end");
            if e.is_empty() {
                s.to_string()
            } else {
                format!("{s} → {e}")
            }
        }
        _ => String::new(),
    }
}

fn raw<'a>(row: &'a Value, pid: &str) -> &'a Value {
    row.get("props").and_then(|p| p.get(pid)).unwrap_or(&Value::Null)
}

fn computed<'a>(row: &'a Value, pid: &str) -> Option<&'a Value> {
    row.get("computed").and_then(|c| c.get(pid))
}

/// 这一格是不是空的（看板、画廊卡片只显示有值的属性）。
pub fn is_empty_value(p: &Value, row: &Value) -> bool {
    let pid = api::s(p, "id");
    let v = computed(row, pid).unwrap_or_else(|| raw(row, pid));
    match api::s(p, "type") {
        "title" => api::s(row, "title").is_empty(),
        "created_time" | "last_edited_time" | "created_by" | "last_edited_by" => false,
        _ => match v {
            Value::Null => true,
            Value::Bool(b) => !b,
            Value::String(s) => s.is_empty(),
            Value::Array(a) => a.is_empty(),
            _ => false,
        },
    }
}

/// 选项胶囊（单选、多选、状态、分组标题）。
pub fn option_tag(name: &str, color: &str, status_dot: bool) -> gtk::Widget {
    let h = util::hbox(4);
    h.add_css_class("ln-option");
    let c = if color.is_empty() { "gray" } else { color };
    h.add_css_class(&format!("cb-{c}"));
    if status_dot {
        let d = util::hbox(0);
        d.add_css_class("ln-sdot");
        d.add_css_class(&format!("dot-{c}"));
        d.set_valign(gtk::Align::Center);
        h.append(&d);
    }
    let l = gtk::Label::new(Some(name));
    util::ellipsize(&l);
    h.append(&l);
    h.set_valign(gtk::Align::Center);
    h.upcast()
}

fn checkbox_mark(on: bool) -> gtk::Widget {
    let b = util::hbox(0);
    b.add_css_class("ln-cbx");
    if on {
        b.add_css_class("on");
        b.append(&icons::image("check", 11));
    }
    b.set_valign(gtk::Align::Center);
    b.set_halign(gtk::Align::Start);
    b.upcast()
}

fn text_label(s: &str) -> gtk::Widget {
    let l = gtk::Label::new(Some(s));
    l.set_xalign(0.0);
    util::ellipsize(&l);
    l.upcast()
}

fn person_chip(name: &str) -> gtk::Widget {
    let h = util::hbox(4);
    let a = gtk::Label::new(Some(&name.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_default()));
    a.add_css_class("ln-avatar");
    a.add_css_class("ln-avatar-sm");
    h.append(&a);
    h.append(&gtk::Label::new(Some(name)));
    h.upcast()
}

/// 单元格的显示控件。
pub fn cell_value(ws: &str, p: &Value, row: &Value) -> gtk::Widget {
    let pid = api::s(p, "id");
    let typ = api::s(p, "type");
    let v = raw(row, pid);
    let bx = util::hbox(4);
    bx.add_css_class("ln-cv");
    let opts: Vec<Value> = api::arr(p, "options").to_vec();
    let opt = |id: &str| opts.iter().find(|o| api::s(o, "id") == id).cloned();
    match typ {
        "title" => {
            let t = api::s(row, "title");
            bx.append(&text_label(if t.is_empty() { tr("common.untitled") } else { t.to_string() }.as_str()));
        }
        "select" | "status" => {
            if let Some(o) = v.as_str().and_then(opt) {
                bx.append(&option_tag(api::s(&o, "name"), api::s(&o, "color"), typ == "status"));
            }
        }
        "multi_select" => {
            for id in v.as_array().into_iter().flatten().filter_map(Value::as_str) {
                if let Some(o) = opt(id) {
                    bx.append(&option_tag(api::s(&o, "name"), api::s(&o, "color"), false));
                }
            }
        }
        "number" => bx.append(&text_label(&format_number(v, api::s(p, "format")))),
        "checkbox" => bx.append(&checkbox_mark(v.as_bool() == Some(true))),
        "date" => bx.append(&text_label(&date_text(v))),
        "url" | "email" => {
            if let Some(s) = v.as_str().filter(|s| !s.is_empty()) {
                let l = gtk::Label::new(None);
                let href = if typ == "email" { format!("mailto:{s}") } else { s.to_string() };
                l.set_markup(&format!("<a href=\"{}\">{}</a>", glib::markup_escape_text(&href), glib::markup_escape_text(s)));
                l.set_xalign(0.0);
                util::ellipsize(&l);
                l.connect_activate_link(|l, uri| {
                    util::open_uri(util::root_window(l).as_ref(), uri);
                    glib::Propagation::Stop
                });
                bx.append(&l);
            }
        }
        "person" => {
            for id in v.as_array().into_iter().flatten().filter_map(Value::as_str) {
                bx.append(&person_chip(&user_name(id)));
            }
        }
        "files" => {
            for f in v.as_array().into_iter().flatten() {
                let h = util::hbox(3);
                h.add_css_class("ln-option");
                h.add_css_class("cb-gray");
                h.append(&icons::image("paperclip", 11));
                h.append(&gtk::Label::new(Some(api::s(f, "name"))));
                bx.append(&h);
            }
        }
        "relation" => {
            let titles: Vec<String> = computed(row, pid).and_then(Value::as_array).map(|a| a.iter().map(value_text).collect()).unwrap_or_default();
            for (i, id) in v.as_array().into_iter().flatten().filter_map(Value::as_str).enumerate() {
                let t = titles.get(i).cloned().filter(|s| !s.is_empty()).or_else(|| ctx().page(id).map(|p| p.title)).unwrap_or_else(|| "…".into());
                let b = gtk::Button::new();
                b.add_css_class("ln-pageref");
                let h = util::hbox(4);
                h.append(&icons::image("page", 13));
                h.append(&gtk::Label::new(Some(&t)));
                b.set_child(Some(&h));
                let id = id.to_string();
                b.connect_clicked(move |_| super::open_row(&id, false));
                bx.append(&b);
            }
        }
        "created_time" => bx.append(&text_label(&util::format_time(api::i(row, "created_at")))),
        "last_edited_time" => bx.append(&text_label(&util::format_time(api::i(row, "updated_at")))),
        "created_by" => bx.append(&person_chip(&user_name(api::s(row, "created_by")))),
        "last_edited_by" => bx.append(&person_chip(&user_name(api::s(row, "updated_by")))),
        "formula" | "rollup" | "unique_id" => match computed(row, pid) {
            Some(Value::Bool(b)) => bx.append(&checkbox_mark(*b)),
            Some(Value::Array(a)) => bx.append(&text_label(&a.iter().map(value_text).collect::<Vec<_>>().join(", "))),
            Some(n @ Value::Number(_)) => bx.append(&text_label(&format_number(n, api::s(p, "format")))),
            Some(Value::Null) | None => {}
            Some(o) => bx.append(&text_label(&value_text(o))),
        },
        _ => {
            let s = value_text(v);
            if !s.is_empty() {
                bx.append(&text_label(&s.replace('\n', " ")));
            }
        }
    }
    let _ = ws;
    bx.upcast()
}

/// 打开单元格编辑弹层（同网页版 CellEditor.vue）。复选框直接切换；计算属性不能编辑。
pub fn edit_cell(db: &Rc<Db>, anchor: &impl IsA<gtk::Widget>, p: &Value, row_id: &str) {
    let typ = api::s(p, "type").to_string();
    let pid = api::s(p, "id").to_string();
    let Some(row) = db.row(row_id) else { return };
    if !db.can_edit() || is_computed(&typ) {
        return;
    }
    if typ == "checkbox" {
        let on = raw(&row, &pid).as_bool() == Some(true);
        db.set_prop(row_id, &pid, json!(!on));
        return;
    }
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_parent(anchor);
    pop.set_position(gtk::PositionType::Bottom);
    let bx = util::vbox(6);
    util::margin(&bx, 6);
    bx.set_size_request(280, -1);
    pop.set_child(Some(&bx));
    db.hold();
    {
        let dbw = Rc::downgrade(db);
        pop.connect_closed(move |p| {
            let p = p.clone();
            let dbw = dbw.clone();
            glib::idle_add_local_once(move || {
                if p.parent().is_some() {
                    p.unparent();
                }
                if let Some(db) = dbw.upgrade() {
                    db.release();
                }
            });
        });
    }
    let close = {
        let pw = pop.downgrade();
        move || {
            if let Some(p) = pw.upgrade() {
                p.popdown();
            }
        }
    };
    let dbw = Rc::downgrade(db);
    let rid = row_id.to_string();
    let cur = raw(&row, &pid).clone();
    match typ.as_str() {
        "title" | "text" | "url" | "email" | "phone" | "number" => {
            let init = if typ == "title" { api::s(&row, "title").to_string() } else { value_text(&cur) };
            let commit: Rc<dyn Fn(String)> = {
                let (dbw, rid, pid, typ) = (dbw.clone(), rid.clone(), pid.clone(), typ.clone());
                Rc::new(move |s: String| {
                    let Some(db) = dbw.upgrade() else { return };
                    let s = s.trim().to_string();
                    let v = if s.is_empty() {
                        Value::Null
                    } else if typ == "number" {
                        s.parse::<f64>().map(|n| json!(n)).unwrap_or(Value::Null)
                    } else {
                        json!(s)
                    };
                    db.set_prop(&rid, &pid, v);
                })
            };
            if typ == "text" || typ == "title" {
                let (sw, tv) = util::text_area(&init, false, 3);
                tv.set_wrap_mode(gtk::WrapMode::WordChar);
                bx.append(&sw);
                let key = gtk::EventControllerKey::new();
                let tvw = tv.downgrade();
                let c2 = commit.clone();
                let cl = close.clone();
                key.connect_key_pressed(move |_, k, _, m| {
                    if (k == gtk::gdk::Key::Return || k == gtk::gdk::Key::KP_Enter) && !m.contains(gtk::gdk::ModifierType::SHIFT_MASK) {
                        if let Some(t) = tvw.upgrade() {
                            c2(util::text_of(&t));
                        }
                        cl();
                        return glib::Propagation::Stop;
                    }
                    glib::Propagation::Proceed
                });
                tv.add_controller(key);
                let tvw = tv.downgrade();
                let init2 = init.clone();
                pop.connect_closed(move |_| {
                    if let Some(t) = tvw.upgrade() {
                        let s = util::text_of(&t);
                        if s != init2 {
                            commit(s);
                        }
                    }
                });
                let tv2 = tv.clone();
                glib::idle_add_local_once(move || {
                    tv2.grab_focus();
                });
            } else {
                let e = util::entry(&init, "");
                if typ == "number" {
                    e.set_input_purpose(gtk::InputPurpose::Number);
                }
                bx.append(&e);
                let cl = close.clone();
                e.connect_activate(move |_| cl());
                let ew = e.downgrade();
                pop.connect_closed(move |_| {
                    if let Some(e) = ew.upgrade() {
                        let s = e.text().to_string();
                        if s != init {
                            commit(s);
                        }
                    }
                });
                let e2 = e.clone();
                glib::idle_add_local_once(move || {
                    e2.grab_focus();
                });
            }
        }
        "select" | "multi_select" | "status" => {
            let q = gtk::SearchEntry::new();
            q.set_placeholder_text(Some(&tr("db.searchOrCreate")));
            bx.append(&q);
            let list = util::vbox(1);
            let sw = gtk::ScrolledWindow::new();
            sw.set_hscrollbar_policy(gtk::PolicyType::Never);
            sw.set_propagate_natural_height(true);
            sw.set_max_content_height(300);
            sw.set_child(Some(&list));
            bx.append(&sw);
            let multi = typ == "multi_select";
            let selected: Rc<RefCell<Vec<String>>> = Rc::new(RefCell::new(match &cur {
                Value::Array(a) => a.iter().filter_map(|x| x.as_str().map(String::from)).collect(),
                Value::String(s) if !s.is_empty() => vec![s.clone()],
                _ => vec![],
            }));
            let render: Rc<RefCell<Option<Rc<dyn Fn()>>>> = Rc::new(RefCell::new(None));
            let pick: Rc<dyn Fn(String)> = {
                let (dbw, rid, pid, selected, close, render) = (dbw.clone(), rid.clone(), pid.clone(), selected.clone(), close.clone(), render.clone());
                Rc::new(move |oid: String| {
                    let Some(db) = dbw.upgrade() else { return };
                    if multi {
                        let mut s = selected.borrow_mut();
                        if s.contains(&oid) {
                            s.retain(|x| *x != oid);
                        } else {
                            s.push(oid);
                        }
                        db.set_prop(&rid, &pid, json!(*s));
                        drop(s);
                        if let Some(r) = render.borrow().clone() {
                            r();
                        }
                    } else {
                        let same = selected.borrow().first() == Some(&oid);
                        db.set_prop(&rid, &pid, if same { Value::Null } else { json!(oid) });
                        close();
                    }
                })
            };
            let create: Rc<dyn Fn(String)> = {
                let (dbw, pid, pick) = (dbw.clone(), pid.clone(), pick.clone());
                Rc::new(move |name: String| {
                    let name = name.trim().to_string();
                    if name.is_empty() {
                        return;
                    }
                    let Some(db) = dbw.upgrade() else { return };
                    let mut props = db.props.borrow().clone();
                    let mut new_id = String::new();
                    if let Some(p) = props.iter_mut().find(|p| api::s(p, "id") == pid) {
                        let n = api::arr(p, "options").len();
                        new_id = super::new_option_id();
                        let o = json!({"id": new_id, "name": name, "color": palette::COLOR_NAMES[n % palette::COLOR_NAMES.len()]});
                        if !p.get("options").map(Value::is_array).unwrap_or(false) {
                            p["options"] = json!([]);
                        }
                        if let Some(a) = p["options"].as_array_mut() {
                            a.push(o);
                        }
                    }
                    let pick = pick.clone();
                    glib::spawn_future_local(async move {
                        if db.save_schema(props).await {
                            pick(new_id);
                        }
                    });
                })
            };
            let r: Rc<dyn Fn()> = {
                let (dbw, pid, q, list, selected, pick, create) = (dbw.clone(), pid.clone(), q.clone(), list.clone(), selected.clone(), pick.clone(), create.clone());
                let typ = typ.clone();
                Rc::new(move || {
                    util::clear_box(&list);
                    let Some(db) = dbw.upgrade() else { return };
                    let Some(p) = db.prop(&pid) else { return };
                    let qs = q.text().trim().to_string();
                    let ql = qs.to_lowercase();
                    let opts: Vec<Value> = api::arr(&p, "options").iter().filter(|o| ql.is_empty() || api::s(o, "name").to_lowercase().contains(&ql)).cloned().collect();
                    for o in &opts {
                        let b = gtk::Button::new();
                        b.add_css_class("ln-menu-item");
                        let h = util::hbox(6);
                        h.append(&option_tag(api::s(o, "name"), api::s(o, "color"), typ == "status"));
                        h.append(&util::spacer());
                        if selected.borrow().iter().any(|x| x == api::s(o, "id")) {
                            h.append(&icons::image("check", 14));
                        }
                        b.set_child(Some(&h));
                        let oid = api::s(o, "id").to_string();
                        let pick = pick.clone();
                        b.connect_clicked(move |_| pick(oid.clone()));
                        list.append(&b);
                    }
                    if !qs.is_empty() && typ != "status" && !opts.iter().any(|o| api::s(o, "name") == qs) {
                        let b = gtk::Button::new();
                        b.add_css_class("ln-menu-item");
                        let h = util::hbox(6);
                        h.append(&icons::image("plus", 14));
                        h.append(&gtk::Label::new(Some(&tr("db.createOption").replace("{name}", &qs))));
                        b.set_child(Some(&h));
                        let create = create.clone();
                        b.connect_clicked(move |_| create(qs.clone()));
                        list.append(&b);
                    }
                })
            };
            render.replace(Some(r.clone()));
            {
                let r = r.clone();
                q.connect_search_changed(move |_| r());
            }
            {
                let (dbw, pid, pick, create) = (dbw.clone(), pid.clone(), pick.clone(), create.clone());
                q.connect_activate(move |q| {
                    let Some(db) = dbw.upgrade() else { return };
                    let Some(p) = db.prop(&pid) else { return };
                    let ql = q.text().trim().to_lowercase();
                    let first = api::arr(&p, "options").iter().find(|o| ql.is_empty() || api::s(o, "name").to_lowercase().contains(&ql)).map(|o| api::s(o, "id").to_string());
                    match first {
                        Some(id) => pick(id),
                        None => create(q.text().to_string()),
                    }
                });
            }
            r();
            // 弹层关掉时打断循环引用
            let render2 = render.clone();
            pop.connect_closed(move |_| {
                render2.replace(None);
            });
            let q2 = q.clone();
            glib::idle_add_local_once(move || {
                q2.grab_focus();
            });
        }
        "date" => {
            let start0 = cur.get("start").and_then(Value::as_str).unwrap_or("").to_string();
            let end0 = cur.get("end").and_then(Value::as_str).unwrap_or("").to_string();
            let cal = gtk::Calendar::new();
            set_cal(&cal, &start0);
            bx.append(&cal);
            let with_end = gtk::CheckButton::with_label(&tr("db.endDate"));
            with_end.set_active(!end0.is_empty());
            bx.append(&with_end);
            let cal2 = gtk::Calendar::new();
            set_cal(&cal2, if end0.is_empty() { &start0 } else { &end0 });
            cal2.set_visible(!end0.is_empty());
            bx.append(&cal2);
            let row2 = util::hbox(6);
            let clear = gtk::Button::with_label(&tr("common.remove"));
            let ok = util::primary(&tr("common.ok"));
            row2.append(&clear);
            row2.append(&util::spacer());
            row2.append(&ok);
            bx.append(&row2);
            {
                let c2 = cal2.clone();
                with_end.connect_toggled(move |c| c2.set_visible(c.is_active()));
            }
            {
                let (dbw, rid, pid, cl) = (dbw.clone(), rid.clone(), pid.clone(), close.clone());
                clear.connect_clicked(move |_| {
                    if let Some(db) = dbw.upgrade() {
                        db.set_prop(&rid, &pid, Value::Null);
                    }
                    cl();
                });
            }
            {
                let (dbw, rid, pid, cl) = (dbw.clone(), rid.clone(), pid.clone(), close.clone());
                ok.connect_clicked(move |_| {
                    let Some(db) = dbw.upgrade() else { return };
                    let s = cal_text(&cal);
                    let v = if with_end.is_active() { json!({"start": s, "end": cal_text(&cal2)}) } else { json!({"start": s}) };
                    db.set_prop(&rid, &pid, v);
                    cl();
                });
            }
        }
        "person" => {
            let list = util::vbox(1);
            let sw = gtk::ScrolledWindow::new();
            sw.set_hscrollbar_policy(gtk::PolicyType::Never);
            sw.set_propagate_natural_height(true);
            sw.set_max_content_height(320);
            sw.set_child(Some(&list));
            bx.append(&sw);
            let selected: Rc<RefCell<Vec<String>>> = Rc::new(RefCell::new(cur.as_array().map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect()).unwrap_or_default()));
            let ws = db.ws.clone();
            let (dbw, rid, pid) = (dbw.clone(), rid.clone(), pid.clone());
            glib::spawn_future_local(async move {
                let us = super::users(&ws).await;
                for u in us {
                    let b = gtk::Button::new();
                    b.add_css_class("ln-menu-item");
                    let h = util::hbox(6);
                    h.append(&gtk::Label::new(Some(api::s(&u, "display_name"))));
                    let sub = util::muted(&format!("@{}", api::s(&u, "username")));
                    sub.add_css_class("ln-small");
                    h.append(&sub);
                    h.append(&util::spacer());
                    let check = icons::image("check", 14);
                    let uid = api::s(&u, "id").to_string();
                    check.set_visible(selected.borrow().contains(&uid));
                    h.append(&check);
                    b.set_child(Some(&h));
                    let (dbw, rid, pid, selected) = (dbw.clone(), rid.clone(), pid.clone(), selected.clone());
                    b.connect_clicked(move |_| {
                        let Some(db) = dbw.upgrade() else { return };
                        let mut s = selected.borrow_mut();
                        if s.contains(&uid) {
                            s.retain(|x| *x != uid);
                        } else {
                            s.push(uid.clone());
                        }
                        check.set_visible(s.contains(&uid));
                        db.set_prop(&rid, &pid, json!(*s));
                    });
                    list.append(&b);
                }
            });
        }
        "relation" => {
            let target = api::s(p, "database_id").to_string();
            let q = gtk::SearchEntry::new();
            bx.append(&q);
            let list = util::vbox(1);
            let sw = gtk::ScrolledWindow::new();
            sw.set_hscrollbar_policy(gtk::PolicyType::Never);
            sw.set_propagate_natural_height(true);
            sw.set_max_content_height(320);
            sw.set_child(Some(&list));
            bx.append(&sw);
            let selected: Rc<RefCell<Vec<String>>> = Rc::new(RefCell::new(cur.as_array().map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect()).unwrap_or_default()));
            let search: Rc<dyn Fn(String)> = {
                let (ws, list, selected, dbw, rid, pid) = (db.ws.clone(), list.clone(), selected.clone(), dbw.clone(), rid.clone(), pid.clone());
                Rc::new(move |qs: String| {
                    if target.is_empty() {
                        return;
                    }
                    let (ws, list, selected, dbw, rid, pid, target) = (ws.clone(), list.clone(), selected.clone(), dbw.clone(), rid.clone(), pid.clone(), target.clone());
                    glib::spawn_future_local(async move {
                        let rows = api::post(&ws, &format!("/api/databases/{}/query", api::enc(&target)), json!({"search": qs, "limit": 30})).await.map(|r| api::arr(&r, "rows").to_vec()).unwrap_or_default();
                        util::clear_box(&list);
                        for r in rows {
                            let b = gtk::Button::new();
                            b.add_css_class("ln-menu-item");
                            let h = util::hbox(6);
                            h.append(&pageicon::icon_widget(api::s(&r, "icon"), 14));
                            let t = api::s(&r, "title");
                            let l = gtk::Label::new(Some(if t.is_empty() { tr("common.untitled") } else { t.to_string() }.as_str()));
                            util::ellipsize(&l);
                            h.append(&l);
                            h.append(&util::spacer());
                            let id = api::s(&r, "id").to_string();
                            let check = icons::image("check", 14);
                            check.set_visible(selected.borrow().contains(&id));
                            h.append(&check);
                            b.set_child(Some(&h));
                            let (dbw, rid, pid, selected) = (dbw.clone(), rid.clone(), pid.clone(), selected.clone());
                            b.connect_clicked(move |_| {
                                let Some(db) = dbw.upgrade() else { return };
                                let mut s = selected.borrow_mut();
                                if s.contains(&id) {
                                    s.retain(|x| *x != id);
                                } else {
                                    s.push(id.clone());
                                }
                                check.set_visible(s.contains(&id));
                                db.set_prop(&rid, &pid, json!(*s));
                            });
                            list.append(&b);
                        }
                    });
                })
            };
            {
                let search = search.clone();
                q.connect_search_changed(move |q| search(q.text().to_string()));
            }
            search(String::new());
            let q2 = q.clone();
            glib::idle_add_local_once(move || {
                q2.grab_focus();
            });
        }
        "files" => {
            let list = util::vbox(2);
            bx.append(&list);
            let files: Rc<RefCell<Vec<Value>>> = Rc::new(RefCell::new(cur.as_array().cloned().unwrap_or_default()));
            let render: Rc<RefCell<Option<Rc<dyn Fn()>>>> = Rc::new(RefCell::new(None));
            let r: Rc<dyn Fn()> = {
                let (list, files, dbw, rid, pid, render) = (list.clone(), files.clone(), dbw.clone(), rid.clone(), pid.clone(), render.clone());
                Rc::new(move || {
                    util::clear_box(&list);
                    for (i, f) in files.borrow().iter().enumerate() {
                        let h = util::hbox(6);
                        h.add_css_class("ln-menu-item");
                        h.append(&icons::image("paperclip", 14));
                        let open = gtk::Button::with_label(api::s(f, "name"));
                        open.add_css_class("ln-flat");
                        open.set_hexpand(true);
                        let fv = json!({"id": f.get("file_id").cloned().unwrap_or(Value::Null), "name": api::s(f, "name")});
                        open.connect_clicked(move |_| {
                            if let Some(m) = crate::app::main() {
                                m.workbench.open_file(&fv, true);
                            }
                        });
                        h.append(&open);
                        let x = util::icon_button("close", &tr("common.remove"));
                        x.add_css_class("ln-mini-btn");
                        let (files, dbw, rid, pid, render) = (files.clone(), dbw.clone(), rid.clone(), pid.clone(), render.clone());
                        x.connect_clicked(move |_| {
                            let Some(db) = dbw.upgrade() else { return };
                            files.borrow_mut().remove(i);
                            db.set_prop(&rid, &pid, json!(*files.borrow()));
                            if let Some(r) = render.borrow().clone() {
                                r();
                            }
                        });
                        h.append(&x);
                        list.append(&h);
                    }
                })
            };
            render.replace(Some(r.clone()));
            r();
            let add = util::button(Some("upload"), &tr("editor.file"));
            add.add_css_class("ln-flat");
            {
                let (ws, files, dbw, rid, pid, render) = (db.ws.clone(), files.clone(), dbw.clone(), rid.clone(), pid.clone(), render.clone());
                add.connect_clicked(move |_| {
                    let (ws, files, dbw, rid, pid, render) = (ws.clone(), files.clone(), dbw.clone(), rid.clone(), pid.clone(), render.clone());
                    glib::spawn_future_local(async move {
                        let Some(path) = dialogs::open_file(None, &tr("editor.file"), &[]).await else { return };
                        match call("api.upload", json!({"ws": ws, "local_path": path.to_string_lossy(), "page_id": rid})).await {
                            Ok(r) => {
                                let f = r.get("file").cloned().unwrap_or(r);
                                files.borrow_mut().push(json!({"file_id": api::s(&f, "id"), "name": api::s(&f, "name")}));
                                if let Some(db) = dbw.upgrade() {
                                    db.set_prop(&rid, &pid, json!(*files.borrow()));
                                }
                                if let Some(r) = render.borrow().clone() {
                                    r();
                                }
                            }
                            Err(e) => util::toast_error(&e.text()),
                        }
                    });
                });
            }
            bx.append(&add);
            let render2 = render.clone();
            pop.connect_closed(move |_| {
                render2.replace(None);
            });
        }
        _ => {
            bx.append(&util::muted(&tr("db.computed")));
        }
    }
    pop.popup();
}

fn set_cal(cal: &gtk::Calendar, s: &str) {
    if s.len() >= 10 {
        let p: Vec<i32> = s[..10].split('-').filter_map(|x| x.parse().ok()).collect();
        if p.len() == 3 {
            if let Ok(d) = glib::DateTime::from_local(p[0], p[1], p[2], 0, 0, 0.0) {
                cal.select_day(&d);
            }
        }
    }
}

fn cal_text(cal: &gtk::Calendar) -> String {
    let d = cal.date();
    format!("{:04}-{:02}-{:02}", d.year(), d.month(), d.day_of_month())
}
