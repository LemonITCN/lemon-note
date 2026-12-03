//! 页面属性（docs/desktop.md §13.1，同 Obsidian 属性面板 / Notion 页面属性）：普通页面（非数据库行）的
//! `props = {键: {type: text|list|number|checkbox|date|datetime|tags|aliases, value}}`，显示在标题下方，
//! 可增删改、改类型；`tags` 与 `aliases` 是保留键。保存用 `PATCH /api/pages/{id} {props}`（整份）。

use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Map, Value};

use super::PageView;
use crate::core::{api, icons, tr};
use crate::widgets::menu::{self, Item};
use crate::widgets::{dialogs, util};

pub const TYPES: &[(&str, &str)] = &[("text", "text"), ("list", "list"), ("number", "number"), ("checkbox", "checkbox"), ("date", "calendar"), ("datetime", "clock"), ("tags", "tags"), ("aliases", "link")];

fn type_icon(t: &str) -> &'static str {
    TYPES.iter().find(|(k, _)| *k == t).map(|(_, i)| *i).unwrap_or("text")
}

fn props_of(pv: &PageView) -> Map<String, Value> {
    pv.data.borrow().get("props").and_then(Value::as_object).cloned().unwrap_or_default()
}

fn save(pv: &Rc<PageView>, props: Map<String, Value>) {
    pv.data.borrow_mut()["props"] = Value::Object(props.clone());
    pv.patch(json!({"props": props}));
}

pub struct PropsPanel;

impl PropsPanel {
    pub fn build(pv: &Rc<PageView>) -> gtk::Widget {
        let bx = util::vbox(0);
        bx.set_margin_bottom(8);
        let props = props_of(pv);
        let editable = pv.can_edit();
        // tags、aliases 排前面
        let mut keys: Vec<&String> = props.keys().collect();
        keys.sort_by_key(|k| match k.as_str() {
            "tags" => 0,
            "aliases" => 1,
            _ => 2,
        });
        for k in keys {
            let p = props.get(k).cloned().unwrap_or(Value::Null);
            let (typ, val) = if p.is_object() && p.get("type").is_some() { (api::s(&p, "type").to_string(), p.get("value").cloned().unwrap_or(Value::Null)) } else { (guess_type(k, &p), p.clone()) };
            bx.append(&row(pv, k, &typ, &val, editable));
        }
        if editable && !props.is_empty() {
            let add = util::button(Some("plus"), &tr("linux.props.add"));
            add.add_css_class("ln-head-action");
            add.set_halign(gtk::Align::Start);
            let w = Rc::downgrade(pv);
            add.connect_clicked(move |b| {
                if let Some(pv) = w.upgrade() {
                    add_property_popup(b, &pv);
                }
            });
            bx.append(&add);
        }
        if !props.is_empty() {
            let sep = util::hbox(0);
            sep.add_css_class("ln-menu-sep");
            sep.set_margin_top(6);
            bx.append(&sep);
        }
        bx.upcast()
    }
}

fn guess_type(k: &str, v: &Value) -> String {
    match (k, v) {
        ("tags", _) => "tags".into(),
        ("aliases", _) => "aliases".into(),
        (_, Value::Bool(_)) => "checkbox".into(),
        (_, Value::Number(_)) => "number".into(),
        (_, Value::Array(_)) => "list".into(),
        _ => "text".into(),
    }
}

fn row(pv: &Rc<PageView>, key: &str, typ: &str, val: &Value, editable: bool) -> gtk::Widget {
    let r = util::hbox(8);
    r.add_css_class("ln-prop-row");
    let name = gtk::Button::new();
    name.add_css_class("ln-prop-name");
    name.add_css_class("ln-flat");
    let h = util::hbox(6);
    h.append(&icons::image(type_icon(typ), 14));
    let l = gtk::Label::new(Some(key));
    l.set_xalign(0.0);
    util::ellipsize(&l);
    h.append(&l);
    name.set_child(Some(&h));
    name.set_size_request(160, -1);
    if editable {
        let w = Rc::downgrade(pv);
        let key = key.to_string();
        name.connect_clicked(move |b| {
            let Some(pv) = w.upgrade() else { return };
            menu::popup_below(b, name_menu(&pv, &key));
        });
    }
    r.append(&name);
    let v = value_widget(pv, key, typ, val, editable);
    v.set_hexpand(true);
    r.append(&v);
    r.upcast()
}

fn name_menu(pv: &Rc<PageView>, key: &str) -> Vec<Item> {
    let mut items = Vec::new();
    if !matches!(key, "tags" | "aliases") {
        let w = Rc::downgrade(pv);
        let k = key.to_string();
        items.push(Item::new("common.rename", "edit", move || {
            let w = w.clone();
            let k = k.clone();
            glib::spawn_future_local(async move {
                let Some(n) = dialogs::prompt(None, &tr("common.rename"), "", &k).await else { return };
                let n = n.trim().to_string();
                let Some(pv) = w.upgrade() else { return };
                if n.is_empty() || n == k {
                    return;
                }
                let mut props = props_of(&pv);
                if let Some(v) = props.remove(&k) {
                    props.insert(n, v);
                }
                save(&pv, props);
            });
        }));
        let w = Rc::downgrade(pv);
        let k = key.to_string();
        items.push(Item::sub("linux.props.type", "settings", move || {
            TYPES
                .iter()
                .map(|(t, icon)| {
                    let w = w.clone();
                    let k = k.clone();
                    let t = t.to_string();
                    Item::new(&format!("linux.props.types.{t}"), icon, move || {
                        let Some(pv) = w.upgrade() else { return };
                        let mut props = props_of(&pv);
                        let old = props.get(&k).cloned().unwrap_or(Value::Null);
                        let v = if old.is_object() { old.get("value").cloned().unwrap_or(Value::Null) } else { old };
                        props.insert(k.clone(), json!({"type": t, "value": convert(&v, &t)}));
                        save(&pv, props);
                    })
                })
                .collect()
        }));
    }
    let w = Rc::downgrade(pv);
    let k = key.to_string();
    items.push(Item::danger("common.delete", "trash", move || {
        let Some(pv) = w.upgrade() else { return };
        let mut props = props_of(&pv);
        props.remove(&k);
        save(&pv, props);
    }));
    items
}

/// 换类型时尽量保留值。
fn convert(v: &Value, t: &str) -> Value {
    let text = match v {
        Value::String(s) => s.clone(),
        Value::Array(a) => a.iter().map(crate::core::model::value_text).collect::<Vec<_>>().join(", "),
        Value::Null => String::new(),
        o => o.to_string(),
    };
    match t {
        "number" => text.trim().parse::<f64>().map(|n| json!(n)).unwrap_or(Value::Null),
        "checkbox" => json!(matches!(text.trim(), "true" | "1" | "yes")),
        "list" | "tags" | "aliases" => match v {
            Value::Array(a) => Value::Array(a.clone()),
            _ if text.is_empty() => json!([]),
            _ => json!(text.split(',').map(|s| s.trim()).filter(|s| !s.is_empty()).collect::<Vec<_>>()),
        },
        _ => json!(text),
    }
}

fn set_value(pv: &Rc<PageView>, key: &str, typ: &str, v: Value) {
    let mut props = props_of(pv);
    props.insert(key.to_string(), json!({"type": typ, "value": v}));
    save(pv, props);
}

fn value_widget(pv: &Rc<PageView>, key: &str, typ: &str, val: &Value, editable: bool) -> gtk::Widget {
    let k = key.to_string();
    let t = typ.to_string();
    match typ {
        "checkbox" => {
            let c = gtk::CheckButton::new();
            c.set_active(val.as_bool().unwrap_or(false));
            c.set_sensitive(editable);
            let w = Rc::downgrade(pv);
            c.connect_toggled(move |c| {
                if let Some(pv) = w.upgrade() {
                    set_value(&pv, &k, &t, json!(c.is_active()));
                }
            });
            c.upcast()
        }
        "list" | "tags" | "aliases" => {
            let fb = gtk::FlowBox::new();
            fb.set_selection_mode(gtk::SelectionMode::None);
            fb.set_max_children_per_line(30);
            fb.set_column_spacing(4);
            let items: Vec<String> = val.as_array().map(|a| a.iter().map(crate::core::model::value_text).collect()).unwrap_or_default();
            for (i, s) in items.iter().enumerate() {
                let chip = util::hbox(2);
                chip.add_css_class(if typ == "tags" { "ln-tag" } else { "ln-pill" });
                chip.append(&gtk::Label::new(Some(&if typ == "tags" { format!("#{s}") } else { s.clone() })));
                if typ == "tags" {
                    let g = gtk::GestureClick::new();
                    let tag = s.clone();
                    g.connect_released(move |_, _, _, _| crate::features::obsidian::switcher::open_search_with(&format!("tag:#{tag}")));
                    chip.add_controller(g);
                }
                if editable {
                    let x = util::icon_button("close", &tr("common.remove"));
                    x.add_css_class("ln-mini-btn");
                    let w = Rc::downgrade(pv);
                    let (k, t, items) = (k.clone(), t.clone(), items.clone());
                    x.connect_clicked(move |_| {
                        let Some(pv) = w.upgrade() else { return };
                        let mut v = items.clone();
                        v.remove(i);
                        set_value(&pv, &k, &t, json!(v));
                    });
                    chip.append(&x);
                }
                fb.insert(&chip, -1);
            }
            if editable {
                let e = gtk::Entry::new();
                e.set_placeholder_text(Some(&tr("linux.props.add_value")));
                e.set_has_frame(false);
                e.set_width_chars(10);
                let w = Rc::downgrade(pv);
                e.connect_activate(move |e| {
                    let s = e.text().trim().trim_start_matches('#').to_string();
                    if s.is_empty() {
                        return;
                    }
                    let Some(pv) = w.upgrade() else { return };
                    let mut v = items.clone();
                    if !v.contains(&s) {
                        v.push(s);
                    }
                    set_value(&pv, &k, &t, json!(v));
                });
                fb.insert(&e, -1);
            }
            fb.upcast()
        }
        "date" | "datetime" => {
            let text = val.as_str().unwrap_or("").to_string();
            let b = gtk::Button::with_label(if text.is_empty() { "—" } else { &text });
            b.add_css_class("ln-prop-value");
            b.add_css_class("ln-flat");
            b.set_halign(gtk::Align::Start);
            b.set_sensitive(editable);
            let w = Rc::downgrade(pv);
            b.connect_clicked(move |b| {
                let w = w.clone();
                let (k, t) = (k.clone(), t.clone());
                date_popup(b, &text, t == "datetime", move |v| {
                    if let Some(pv) = w.upgrade() {
                        set_value(&pv, &k, &t, json!(v));
                    }
                });
            });
            b.upcast()
        }
        _ => {
            let e = gtk::Entry::new();
            e.set_has_frame(false);
            e.add_css_class("ln-prop-value");
            e.set_text(&match val {
                Value::Null => String::new(),
                v => crate::core::model::value_text(v),
            });
            e.set_placeholder_text(Some(&tr("linux.props.empty")));
            e.set_editable(editable);
            let commit = {
                let w = Rc::downgrade(pv);
                let orig = crate::core::model::value_text(val);
                move |e: &gtk::Entry| {
                    let s = e.text().to_string();
                    if s == orig {
                        return;
                    }
                    let Some(pv) = w.upgrade() else { return };
                    let v = if t == "number" { s.trim().parse::<f64>().map(|n| json!(n)).unwrap_or(Value::Null) } else { json!(s) };
                    set_value(&pv, &k, &t, v);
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
            e.upcast()
        }
    }
}

/// 日期选择弹层（日历 + 可选时间）。回调 `YYYY-MM-DD` 或 `YYYY-MM-DDTHH:MM`；清除回调空串。
pub fn date_popup(anchor: &impl IsA<gtk::Widget>, cur: &str, with_time: bool, on_pick: impl Fn(String) + 'static) {
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_parent(anchor);
    let bx = util::vbox(6);
    util::margin(&bx, 6);
    let cal = gtk::Calendar::new();
    if cur.len() >= 10 {
        let p: Vec<i32> = cur[..10].split('-').filter_map(|x| x.parse().ok()).collect();
        if p.len() == 3 {
            if let Ok(d) = glib::DateTime::from_local(p[0], p[1], p[2], 0, 0, 0.0) {
                cal.select_day(&d);
            }
        }
    }
    bx.append(&cal);
    let time = gtk::Entry::new();
    time.set_placeholder_text(Some("HH:MM"));
    if cur.len() >= 16 {
        time.set_text(&cur[11..16]);
    }
    time.set_visible(with_time);
    bx.append(&time);
    let row = util::hbox(6);
    let clear = gtk::Button::with_label(&tr("linux.props.clear"));
    let ok = util::primary(&tr("common.ok"));
    row.append(&clear);
    row.append(&util::spacer());
    row.append(&ok);
    bx.append(&row);
    pop.set_child(Some(&bx));
    let on_pick = Rc::new(on_pick);
    {
        let on_pick = on_pick.clone();
        let p = pop.downgrade();
        clear.connect_clicked(move |_| {
            on_pick(String::new());
            if let Some(p) = p.upgrade() {
                p.popdown();
            }
        });
    }
    {
        let p = pop.downgrade();
        ok.connect_clicked(move |_| {
            let d = cal.date();
            let mut s = format!("{:04}-{:02}-{:02}", d.year(), d.month(), d.day_of_month());
            let t = time.text().trim().to_string();
            if with_time && t.len() == 5 {
                s.push('T');
                s.push_str(&t);
            }
            on_pick(s);
            if let Some(p) = p.upgrade() {
                p.popdown();
            }
        });
    }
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

/// 「添加属性」：名字 + 类型。
pub fn add_property_popup(anchor: &impl IsA<gtk::Widget>, pv: &Rc<PageView>) {
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_parent(anchor);
    let bx = util::vbox(6);
    util::margin(&bx, 6);
    let e = gtk::Entry::new();
    e.set_placeholder_text(Some(&tr("linux.props.name")));
    bx.append(&e);
    let opts: Vec<(String, String)> = TYPES.iter().map(|(t, _)| (t.to_string(), tr(&format!("linux.props.types.{t}")))).collect();
    let dd = util::dropdown(&opts, "text");
    bx.append(&dd);
    let ok = util::primary(&tr("common.create"));
    bx.append(&ok);
    pop.set_child(Some(&bx));
    let w = Rc::downgrade(pv);
    let p = pop.downgrade();
    let go = move || {
        let Some(pv) = w.upgrade() else { return };
        let name = e.text().trim().to_string();
        if name.is_empty() {
            return;
        }
        let t = util::dropdown_value(&dd, &opts);
        let t = match name.as_str() {
            "tags" => "tags".to_string(),
            "aliases" => "aliases".to_string(),
            _ => t,
        };
        let mut props = props_of(&pv);
        let empty = convert(&Value::Null, &t);
        props.entry(name).or_insert(json!({"type": t, "value": empty}));
        save(&pv, props);
        if let Some(p) = p.upgrade() {
            p.popdown();
        }
    };
    ok.connect_clicked(move |_| go());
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
