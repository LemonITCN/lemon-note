//! 属性设置对话框（同网页版 PropertyEditor.vue）、筛选（FilterEditor.vue，并且 / 或者）、排序（SortEditor.vue）。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::glib;
use gtk::prelude::*;
use serde_json::{json, Value};

use super::{new_option_id, new_prop_id, type_icon, Db, PROP_TYPES};
use crate::core::ctx::ctx;
use crate::core::{api, icons, palette, tr};
use crate::widgets::{dialogs, util};

fn opts(list: &[(&str, String)]) -> Vec<(String, String)> {
    list.iter().map(|(a, b)| (a.to_string(), b.clone())).collect()
}

/// 属性设置：名称、类型、选项、数字格式、公式、关联、汇总、编号前缀；可删除。`pid` 为空时新建。
pub fn property_dialog(db: &Rc<Db>, pid: Option<&str>) {
    let cur = pid.and_then(|id| db.prop(id));
    let is_new = cur.is_none();
    let draft: Rc<RefCell<Value>> = Rc::new(RefCell::new(cur.unwrap_or_else(|| json!({"id": new_prop_id(), "name": "", "type": "text"}))));
    let db = db.clone();
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(None, &tr(if is_new { "db.newProperty" } else { "db.editProperty" }), 480);
        let name = util::entry(api::s(&draft.borrow(), "name"), &tr("db.property"));
        d.content.append(&util::label(&tr("common.name")));
        d.content.append(&name);
        let typ0 = api::s(&draft.borrow(), "type").to_string();
        let type_dd = {
            let o: Vec<(String, String)> = PROP_TYPES.iter().map(|t| (t.to_string(), tr(&format!("db.types.{t}")))).collect();
            let dd = util::dropdown(&o, &typ0);
            (dd, o)
        };
        let type_row = util::vbox(4);
        type_row.append(&util::label(&tr("db.type")));
        type_row.append(&type_dd.0);
        type_row.set_visible(typ0 != "title");
        d.content.append(&type_row);
        let extra = util::vbox(6);
        d.content.append(&extra);

        // 按类型画附加设置
        let render: Rc<RefCell<Option<Rc<dyn Fn()>>>> = Rc::new(RefCell::new(None));
        let r: Rc<dyn Fn()> = {
            let (extra, draft, db, render) = (extra.clone(), draft.clone(), db.clone(), render.clone());
            Rc::new(move || {
                util::clear_box(&extra);
                let typ = api::s(&draft.borrow(), "type").to_string();
                match typ.as_str() {
                    "select" | "multi_select" | "status" => {
                        extra.append(&util::label(&tr("db.options")));
                        let list = api::arr(&draft.borrow(), "options").to_vec();
                        for (i, o) in list.iter().enumerate() {
                            let row = util::hbox(6);
                            let colors: Vec<(String, String)> = palette::COLOR_NAMES.iter().map(|c| (c.to_string(), tr(&format!("colors.{c}")))).collect();
                            let cdd = util::dropdown(&colors, if api::s(o, "color").is_empty() { "gray" } else { api::s(o, "color") });
                            {
                                let (draft, colors) = (draft.clone(), colors.clone());
                                cdd.connect_selected_notify(move |dd| {
                                    draft.borrow_mut()["options"][i]["color"] = json!(util::dropdown_value(dd, &colors));
                                });
                            }
                            row.append(&cdd);
                            let e = util::entry(api::s(o, "name"), "");
                            e.set_hexpand(true);
                            {
                                let draft = draft.clone();
                                e.connect_changed(move |e| {
                                    draft.borrow_mut()["options"][i]["name"] = json!(e.text().to_string());
                                });
                            }
                            row.append(&e);
                            if typ == "status" {
                                let g = opts(&[("todo", tr("db.todo")), ("doing", tr("db.doing")), ("done", tr("db.done"))]);
                                let gdd = util::dropdown(&g, if api::s(o, "group").is_empty() { "todo" } else { api::s(o, "group") });
                                let draft = draft.clone();
                                gdd.connect_selected_notify(move |dd| {
                                    draft.borrow_mut()["options"][i]["group"] = json!(util::dropdown_value(dd, &g));
                                });
                                row.append(&gdd);
                            }
                            let x = util::icon_button("close", &tr("common.remove"));
                            x.add_css_class("ln-mini-btn");
                            {
                                let (draft, render) = (draft.clone(), render.clone());
                                x.connect_clicked(move |_| {
                                    if let Some(a) = draft.borrow_mut()["options"].as_array_mut() {
                                        if i < a.len() {
                                            a.remove(i);
                                        }
                                    }
                                    let r = render.borrow().clone();
                                    if let Some(r) = r {
                                        glib::idle_add_local_once(move || r());
                                    }
                                });
                            }
                            row.append(&x);
                            extra.append(&row);
                        }
                        let add = util::button(Some("plus"), &tr("db.addOption"));
                        add.add_css_class("ln-flat");
                        add.set_halign(gtk::Align::Start);
                        let (draft, render) = (draft.clone(), render.clone());
                        add.connect_clicked(move |_| {
                            {
                                let mut d = draft.borrow_mut();
                                let st = api::s(&d, "type") == "status";
                                if !d.get("options").map(Value::is_array).unwrap_or(false) {
                                    d["options"] = json!([]);
                                }
                                let n = d["options"].as_array().map(|a| a.len()).unwrap_or(0);
                                let mut o = json!({"id": new_option_id(), "name": format!("{} {}", tr("db.option"), n + 1), "color": palette::COLOR_NAMES[n % palette::COLOR_NAMES.len()]});
                                if st {
                                    o["group"] = json!("todo");
                                }
                                if let Some(a) = d["options"].as_array_mut() {
                                    a.push(o);
                                }
                            }
                            let r = render.borrow().clone();
                            if let Some(r) = r {
                                glib::idle_add_local_once(move || r());
                            }
                        });
                        extra.append(&add);
                    }
                    "number" => {
                        extra.append(&util::label(&tr("db.numberFormat")));
                        let o = opts(&[("", tr("db.fmt.number")), ("comma", tr("db.fmt.comma")), ("percent", tr("db.fmt.percent")), ("yuan", tr("db.fmt.yuan")), ("dollar", tr("db.fmt.dollar"))]);
                        let dd = util::dropdown(&o, api::s(&draft.borrow(), "format"));
                        let draft = draft.clone();
                        dd.connect_selected_notify(move |dd| {
                            draft.borrow_mut()["format"] = json!(util::dropdown_value(dd, &o));
                        });
                        extra.append(&dd);
                    }
                    "formula" => {
                        let h = util::label_with_tip(&tr("db.types.formula"), &tr("db.formulaTip"));
                        extra.append(&h);
                        let (sw, tv) = util::text_area(api::s(&draft.borrow(), "expression"), true, 3);
                        let draft = draft.clone();
                        tv.buffer().connect_changed(move |b| {
                            draft.borrow_mut()["expression"] = json!(b.text(&b.start_iter(), &b.end_iter(), false).to_string());
                        });
                        extra.append(&sw);
                    }
                    "relation" => {
                        extra.append(&util::label(&tr("db.relatedDb")));
                        let dbs: Vec<(String, String)> = ctx().all_pages().into_iter().filter(|p| p.kind == "database").map(|p| (p.id.clone(), if p.title.is_empty() { tr("common.untitled") } else { p.title.clone() })).collect();
                        let cur = api::s(&draft.borrow(), "database_id").to_string();
                        let dd = util::dropdown(&dbs, &cur);
                        if cur.is_empty() {
                            if let Some((id, _)) = dbs.first() {
                                draft.borrow_mut()["database_id"] = json!(id);
                            }
                        }
                        dd.set_sensitive(is_new || api::s(&draft.borrow(), "related_prop").is_empty());
                        {
                            let draft = draft.clone();
                            dd.connect_selected_notify(move |dd| {
                                draft.borrow_mut()["database_id"] = json!(util::dropdown_value(dd, &dbs));
                            });
                        }
                        extra.append(&dd);
                        let two = gtk::CheckButton::with_label(&tr("db.twoWay"));
                        two.set_active(api::b(&draft.borrow(), "two_way"));
                        two.set_sensitive(is_new);
                        {
                            let draft = draft.clone();
                            two.connect_toggled(move |c| {
                                draft.borrow_mut()["two_way"] = json!(c.is_active());
                            });
                        }
                        let h = util::hbox(2);
                        h.append(&two);
                        h.append(&util::info_tip(&tr("db.twoWayTip")));
                        extra.append(&h);
                    }
                    "rollup" => {
                        extra.append(&util::label(&tr("db.viaRelation")));
                        let rels: Vec<(String, String)> = db.props.borrow().iter().filter(|p| api::s(p, "type") == "relation").map(|p| (api::s(p, "id").to_string(), api::s(p, "name").to_string())).collect();
                        let cur = api::s(&draft.borrow(), "relation").to_string();
                        if cur.is_empty() {
                            if let Some((id, _)) = rels.first() {
                                draft.borrow_mut()["relation"] = json!(id);
                            }
                        }
                        let rdd = util::dropdown(&rels, api::s(&draft.borrow(), "relation"));
                        extra.append(&rdd);
                        extra.append(&util::label(&tr("db.targetProp")));
                        let tdd_box = util::hbox(0);
                        extra.append(&tdd_box);
                        let load_targets: Rc<dyn Fn()> = {
                            let (draft, db, tdd_box) = (draft.clone(), db.clone(), tdd_box.clone());
                            Rc::new(move || {
                                let rel = api::s(&draft.borrow(), "relation").to_string();
                                let target_db = db.prop(&rel).map(|p| api::s(&p, "database_id").to_string()).unwrap_or_default();
                                let (draft, tdd_box, ws) = (draft.clone(), tdd_box.clone(), db.ws.clone());
                                glib::spawn_future_local(async move {
                                    let props = if target_db.is_empty() {
                                        vec![]
                                    } else {
                                        api::get(&ws, &format!("/api/databases/{}", api::enc(&target_db))).await.ok().and_then(|r| r.get("schema").map(|s| api::arr(s, "properties").to_vec())).unwrap_or_default()
                                    };
                                    let o: Vec<(String, String)> = props.iter().map(|p| (api::s(p, "id").to_string(), api::s(p, "name").to_string())).collect();
                                    if api::s(&draft.borrow(), "target").is_empty() {
                                        if let Some((id, _)) = o.first() {
                                            draft.borrow_mut()["target"] = json!(id);
                                        }
                                    }
                                    let dd = util::dropdown(&o, api::s(&draft.borrow(), "target"));
                                    dd.connect_selected_notify(move |dd| {
                                        draft.borrow_mut()["target"] = json!(util::dropdown_value(dd, &o));
                                    });
                                    util::clear_box(&tdd_box);
                                    dd.set_hexpand(true);
                                    tdd_box.append(&dd);
                                });
                            })
                        };
                        {
                            let (draft, lt) = (draft.clone(), load_targets.clone());
                            rdd.connect_selected_notify(move |dd| {
                                draft.borrow_mut()["relation"] = json!(util::dropdown_value(dd, &rels));
                                draft.borrow_mut()["target"] = json!("");
                                lt();
                            });
                        }
                        load_targets();
                        extra.append(&util::label(&tr("db.calc")));
                        let fns = ["show_original", "count", "count_values", "unique", "empty", "not_empty", "percent_empty", "sum", "average", "median", "min", "max", "range", "earliest", "latest", "checked"];
                        let o: Vec<(String, String)> = fns.iter().map(|f| (f.to_string(), tr(&format!("db.fn.{f}")))).collect();
                        let cur = api::s(&draft.borrow(), "function").to_string();
                        if cur.is_empty() {
                            draft.borrow_mut()["function"] = json!("show_original");
                        }
                        let fdd = util::dropdown(&o, api::s(&draft.borrow(), "function"));
                        let draft = draft.clone();
                        fdd.connect_selected_notify(move |dd| {
                            draft.borrow_mut()["function"] = json!(util::dropdown_value(dd, &o));
                        });
                        extra.append(&fdd);
                    }
                    "unique_id" => {
                        extra.append(&util::label(&tr("db.prefix")));
                        let e = util::entry(api::s(&draft.borrow(), "prefix"), "");
                        let draft = draft.clone();
                        e.connect_changed(move |e| {
                            draft.borrow_mut()["prefix"] = json!(e.text().to_string());
                        });
                        extra.append(&e);
                    }
                    _ => {}
                }
            })
        };
        render.replace(Some(r.clone()));
        {
            let (draft, r, o) = (draft.clone(), r.clone(), type_dd.1.clone());
            type_dd.0.connect_selected_notify(move |dd| {
                draft.borrow_mut()["type"] = json!(util::dropdown_value(dd, &o));
                r();
            });
        }
        r();
        if !is_new && typ0 != "title" {
            let del = util::button(Some("trash"), &tr("common.delete"));
            del.add_css_class("ln-flat");
            let dd = d.clone();
            del.connect_clicked(move |_| dd.respond("delete"));
            d.footer_start.append(&del);
        }
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("common.save"), "ok", "primary");
        d.set_default(&ok);
        loop {
            let res = d.run().await;
            match res.as_deref() {
                Some("ok") => {
                    let mut dv = draft.borrow().clone();
                    let n = name.text().trim().to_string();
                    dv["name"] = json!(if n.is_empty() { tr("db.property") } else { n });
                    if api::s(&dv, "type") == "status" && api::arr(&dv, "options").is_empty() {
                        dv["options"] = json!([
                            {"id": new_option_id(), "name": tr("db.todo"), "color": "gray", "group": "todo"},
                            {"id": new_option_id(), "name": tr("db.doing"), "color": "blue", "group": "doing"},
                            {"id": new_option_id(), "name": tr("db.done"), "color": "green", "group": "done"}
                        ]);
                    }
                    let mut props = db.props.borrow().clone();
                    let id = api::s(&dv, "id").to_string();
                    match props.iter().position(|p| api::s(p, "id") == id) {
                        Some(i) => props[i] = dv,
                        None => props.push(dv),
                    }
                    ok.set_sensitive(false);
                    let saved = db.save_schema(props).await;
                    ok.set_sensitive(true);
                    if saved {
                        break;
                    }
                }
                Some("delete") => {
                    let title = api::s(&draft.borrow(), "name").to_string();
                    if !dialogs::confirm(Some(&d.window), &tr("db.deleteProperty"), &title, &tr("common.delete"), true).await {
                        continue;
                    }
                    let id = api::s(&draft.borrow(), "id").to_string();
                    let props: Vec<Value> = db.props.borrow().iter().filter(|p| api::s(p, "id") != id).cloned().collect();
                    if db.save_schema(props).await {
                        break;
                    }
                }
                _ => break,
            }
        }
        render.replace(None);
        d.close();
    });
}

/// 某个属性类型可用的筛选运算（同网页版 opsFor）。
fn ops_for(db: &Db, pid: &str) -> Vec<&'static str> {
    let ty = db.prop(pid).map(|p| api::s(&p, "type").to_string()).unwrap_or_else(|| "text".into());
    match ty.as_str() {
        "number" | "formula" | "rollup" => vec!["=", "!=", ">", "<", ">=", "<=", "is_empty", "is_not_empty"],
        "date" | "created_time" | "last_edited_time" => vec!["is", "before", "after", "on_or_before", "on_or_after", "is_empty", "is_not_empty"],
        "select" | "status" => vec!["is", "is_not", "is_empty", "is_not_empty"],
        "multi_select" | "person" | "relation" | "files" => vec!["contains", "not_contains", "is_empty", "is_not_empty"],
        "checkbox" => vec!["is"],
        _ => vec!["contains", "not_contains", "is", "is_not", "starts_with", "ends_with", "is_empty", "is_not_empty"],
    }
}

fn popover(anchor: &impl IsA<gtk::Widget>, db: &Rc<Db>) -> (gtk::Popover, gtk::Box) {
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_parent(anchor);
    pop.set_position(gtk::PositionType::Bottom);
    let bx = util::vbox(6);
    util::margin(&bx, 8);
    pop.set_child(Some(&bx));
    db.hold();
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
    (pop, bx)
}

/// 筛选弹层（同网页版 FilterEditor.vue：一层条件，并且 / 或者；更深的嵌套原样保留）。
pub fn filter_popover(db: &Rc<Db>, anchor: &impl IsA<gtk::Widget>) {
    let (pop, bx) = popover(anchor, db);
    bx.set_size_request(460, -1);
    let render: Rc<RefCell<Option<Rc<dyn Fn()>>>> = Rc::new(RefCell::new(None));
    let r: Rc<dyn Fn()> = {
        let (bx, dbw, render) = (bx.clone(), Rc::downgrade(db), render.clone());
        Rc::new(move || {
            util::clear_box(&bx);
            let Some(db) = dbw.upgrade() else { return };
            let cfg = db.config();
            let f = cfg.get("filter").cloned().unwrap_or(Value::Null);
            let mode = if f.get("or").is_some() { "or" } else { "and" };
            let conds: Vec<Value> = f.get(mode).and_then(Value::as_array).cloned().unwrap_or_default();
            let save = {
                let dbw = dbw.clone();
                let render = render.clone();
                move |list: Vec<Value>, m: &str| {
                    let Some(db) = dbw.upgrade() else { return };
                    let v = if list.is_empty() { Value::Null } else { json!({m: list}) };
                    db.update_view(json!({"filter": v}), None, None);
                    let r = render.borrow().clone();
                    if let Some(r) = r {
                        glib::idle_add_local_once(move || r());
                    }
                }
            };
            let props = db.props.borrow().clone();
            let prop_opts: Vec<(String, String)> = props.iter().map(|p| (api::s(p, "id").to_string(), api::s(p, "name").to_string())).collect();
            for (i, c) in conds.iter().enumerate() {
                let row = util::hbox(6);
                let w: gtk::Widget = if i == 0 {
                    let l = gtk::Label::new(Some(&tr("db.where")));
                    l.set_size_request(64, -1);
                    l.upcast()
                } else if i == 1 {
                    let o = opts(&[("and", tr("db.and")), ("or", tr("db.or"))]);
                    let dd = util::dropdown(&o, mode);
                    let (conds, save) = (conds.clone(), save.clone());
                    dd.connect_selected_notify(move |dd| save(conds.clone(), &util::dropdown_value(dd, &o)));
                    dd.upcast()
                } else {
                    let l = gtk::Label::new(Some(&tr(if mode == "or" { "db.or" } else { "db.and" })));
                    l.set_size_request(64, -1);
                    l.upcast()
                };
                row.append(&w);
                if c.get("prop").is_none() {
                    // 嵌套的条件组：只显示，不在这里编辑
                    let l = util::muted(&tr("linux.db.nestedGroup"));
                    l.set_hexpand(true);
                    row.append(&l);
                } else {
                    let pid = api::s(c, "prop").to_string();
                    let pdd = util::dropdown(&prop_opts, &pid);
                    {
                        let (conds, save, dbw, prop_opts) = (conds.clone(), save.clone(), dbw.clone(), prop_opts.clone());
                        let m = mode.to_string();
                        pdd.connect_selected_notify(move |dd| {
                            let Some(db) = dbw.upgrade() else { return };
                            let np = util::dropdown_value(dd, &prop_opts);
                            let mut l = conds.clone();
                            l[i] = json!({"prop": np, "op": ops_for(&db, &np)[0], "value": ""});
                            save(l, &m);
                        });
                    }
                    row.append(&pdd);
                    let ops: Vec<(String, String)> = ops_for(&db, &pid).iter().map(|o| (o.to_string(), tr(&format!("db.ops.{o}")))).collect();
                    let odd = util::dropdown(&ops, api::s(c, "op"));
                    {
                        let (conds, save, ops) = (conds.clone(), save.clone(), ops.clone());
                        let m = mode.to_string();
                        odd.connect_selected_notify(move |dd| {
                            let mut l = conds.clone();
                            l[i]["op"] = json!(util::dropdown_value(dd, &ops));
                            save(l, &m);
                        });
                    }
                    row.append(&odd);
                    let op = api::s(c, "op");
                    if op != "is_empty" && op != "is_not_empty" {
                        let p = db.prop(&pid).unwrap_or(Value::Null);
                        let ty = api::s(&p, "type").to_string();
                        let m = mode.to_string();
                        let vw: gtk::Widget = match ty.as_str() {
                            "select" | "status" | "multi_select" => {
                                let mut o: Vec<(String, String)> = vec![(String::new(), String::new())];
                                o.extend(api::arr(&p, "options").iter().map(|x| (api::s(x, "name").to_string(), api::s(x, "name").to_string())));
                                let dd = util::dropdown(&o, &crate::core::model::value_text(c.get("value").unwrap_or(&Value::Null)));
                                let (conds, save) = (conds.clone(), save.clone());
                                dd.connect_selected_notify(move |dd| {
                                    let mut l = conds.clone();
                                    l[i]["value"] = json!(util::dropdown_value(dd, &o));
                                    save(l, &m);
                                });
                                dd.upcast()
                            }
                            "checkbox" => {
                                let o = opts(&[("true", tr("common.yes")), ("false", tr("common.no"))]);
                                let cur = if c.get("value").and_then(Value::as_bool) == Some(false) { "false" } else { "true" };
                                let dd = util::dropdown(&o, cur);
                                let (conds, save) = (conds.clone(), save.clone());
                                dd.connect_selected_notify(move |dd| {
                                    let mut l = conds.clone();
                                    l[i]["value"] = json!(util::dropdown_value(dd, &o) == "true");
                                    save(l, &m);
                                });
                                dd.upcast()
                            }
                            _ => {
                                let e = util::entry(&crate::core::model::value_text(c.get("value").unwrap_or(&Value::Null)), if ty == "date" { "YYYY-MM-DD" } else { "" });
                                let (conds, save) = (conds.clone(), save.clone());
                                e.connect_activate(move |e| {
                                    let mut l = conds.clone();
                                    l[i]["value"] = json!(e.text().to_string());
                                    save(l, &m);
                                });
                                e.upcast()
                            }
                        };
                        vw.set_hexpand(true);
                        row.append(&vw);
                    }
                }
                let x = util::icon_button("close", &tr("common.remove"));
                x.add_css_class("ln-mini-btn");
                {
                    let (conds, save) = (conds.clone(), save.clone());
                    let m = mode.to_string();
                    x.connect_clicked(move |_| {
                        let mut l = conds.clone();
                        l.remove(i);
                        save(l, &m);
                    });
                }
                row.append(&x);
                bx.append(&row);
            }
            let add = util::button(Some("plus"), &tr("db.addFilter"));
            add.add_css_class("ln-flat");
            add.set_halign(gtk::Align::Start);
            {
                let (conds, save, dbw) = (conds.clone(), save.clone(), dbw.clone());
                let m = mode.to_string();
                add.connect_clicked(move |_| {
                    let Some(db) = dbw.upgrade() else { return };
                    let Some(p) = db.props.borrow().first().cloned() else { return };
                    let pid = api::s(&p, "id").to_string();
                    let mut l = conds.clone();
                    l.push(json!({"prop": pid, "op": ops_for(&db, &pid)[0], "value": ""}));
                    save(l, &m);
                });
            }
            bx.append(&add);
        })
    };
    render.replace(Some(r.clone()));
    r();
    let render2 = render.clone();
    pop.connect_closed(move |_| {
        render2.replace(None);
    });
    pop.popup();
}

/// 排序弹层（同网页版 SortEditor.vue）。
pub fn sort_popover(db: &Rc<Db>, anchor: &impl IsA<gtk::Widget>) {
    let (pop, bx) = popover(anchor, db);
    bx.set_size_request(340, -1);
    let render: Rc<RefCell<Option<Rc<dyn Fn()>>>> = Rc::new(RefCell::new(None));
    let r: Rc<dyn Fn()> = {
        let (bx, dbw, render) = (bx.clone(), Rc::downgrade(db), render.clone());
        Rc::new(move || {
            util::clear_box(&bx);
            let Some(db) = dbw.upgrade() else { return };
            let sorts: Vec<Value> = api::arr(&db.config(), "sorts").to_vec();
            let save = {
                let (dbw, render) = (dbw.clone(), render.clone());
                move |l: Vec<Value>| {
                    let Some(db) = dbw.upgrade() else { return };
                    db.update_view(json!({"sorts": if l.is_empty() { Value::Null } else { json!(l) }}), None, None);
                    let r = render.borrow().clone();
                    if let Some(r) = r {
                        glib::idle_add_local_once(move || r());
                    }
                }
            };
            let prop_opts: Vec<(String, String)> = db.props.borrow().iter().map(|p| (api::s(p, "id").to_string(), api::s(p, "name").to_string())).collect();
            for (i, s) in sorts.iter().enumerate() {
                let row = util::hbox(6);
                let pdd = util::dropdown(&prop_opts, api::s(s, "prop"));
                pdd.set_hexpand(true);
                {
                    let (sorts, save, po) = (sorts.clone(), save.clone(), prop_opts.clone());
                    pdd.connect_selected_notify(move |dd| {
                        let mut l = sorts.clone();
                        l[i]["prop"] = json!(util::dropdown_value(dd, &po));
                        save(l);
                    });
                }
                row.append(&pdd);
                let o = opts(&[("asc", tr("db.asc")), ("desc", tr("db.desc"))]);
                let ddd = util::dropdown(&o, api::s(s, "dir"));
                {
                    let (sorts, save) = (sorts.clone(), save.clone());
                    ddd.connect_selected_notify(move |dd| {
                        let mut l = sorts.clone();
                        l[i]["dir"] = json!(util::dropdown_value(dd, &o));
                        save(l);
                    });
                }
                row.append(&ddd);
                let x = util::icon_button("close", &tr("common.remove"));
                x.add_css_class("ln-mini-btn");
                {
                    let (sorts, save) = (sorts.clone(), save.clone());
                    x.connect_clicked(move |_| {
                        let mut l = sorts.clone();
                        l.remove(i);
                        save(l);
                    });
                }
                row.append(&x);
                bx.append(&row);
            }
            let add = util::button(Some("plus"), &tr("db.addSort"));
            add.add_css_class("ln-flat");
            add.set_halign(gtk::Align::Start);
            {
                let (sorts, save, dbw) = (sorts.clone(), save.clone(), dbw.clone());
                add.connect_clicked(move |_| {
                    let Some(db) = dbw.upgrade() else { return };
                    let Some(p) = db.props.borrow().first().cloned() else { return };
                    let mut l = sorts.clone();
                    l.push(json!({"prop": api::s(&p, "id"), "dir": "asc"}));
                    save(l);
                });
            }
            bx.append(&add);
        })
    };
    render.replace(Some(r.clone()));
    r();
    let render2 = render.clone();
    pop.connect_closed(move |_| {
        render2.replace(None);
    });
    pop.popup();
}

/// 属性显示开关（视图栏「…」）。
pub fn props_popover(db: &Rc<Db>, anchor: &impl IsA<gtk::Widget>) {
    let (pop, bx) = popover(anchor, db);
    bx.set_size_request(260, -1);
    let all: Vec<Value> = db.props.borrow().clone();
    let cfg = db.config();
    let vis: Vec<String> = api::arr(&cfg, "visible").iter().filter_map(|x| x.as_str().map(String::from)).collect();
    for p in &all {
        let row = util::hbox(6);
        row.append(&icons::image(type_icon(api::s(p, "type")), 14));
        let l = gtk::Label::new(Some(api::s(p, "name")));
        l.set_xalign(0.0);
        l.set_hexpand(true);
        util::ellipsize(&l);
        row.append(&l);
        let sw = gtk::CheckButton::new();
        let pid = api::s(p, "id").to_string();
        sw.set_active(vis.is_empty() || vis.contains(&pid));
        sw.set_sensitive(api::s(p, "type") != "title");
        let dbw = Rc::downgrade(db);
        sw.connect_toggled(move |_| {
            let Some(db) = dbw.upgrade() else { return };
            let all: Vec<String> = db.props.borrow().iter().map(|p| api::s(p, "id").to_string()).collect();
            let cfg = db.config();
            let cur: Vec<String> = api::arr(&cfg, "visible").iter().filter_map(|x| x.as_str().map(String::from)).collect();
            let cur = if cur.is_empty() { all } else { cur };
            let next: Vec<String> = if cur.contains(&pid) { cur.into_iter().filter(|x| *x != pid).collect() } else { cur.into_iter().chain(std::iter::once(pid.clone())).collect() };
            db.update_view(json!({"visible": next}), None, None);
        });
        row.append(&sw);
        bx.append(&row);
    }
    if db.can_edit() {
        let add = util::button(Some("plus"), &tr("db.newProperty"));
        add.add_css_class("ln-flat");
        add.set_halign(gtk::Align::Start);
        let (dbw, pw) = (Rc::downgrade(db), pop.downgrade());
        add.connect_clicked(move |_| {
            if let Some(p) = pw.upgrade() {
                p.popdown();
            }
            if let Some(db) = dbw.upgrade() {
                property_dialog(&db, None);
            }
        });
        bx.append(&add);
    }
    pop.popup();
}
