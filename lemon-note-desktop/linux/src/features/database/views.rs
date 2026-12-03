//! 视图栏（同网页版 ViewBar.vue）与七种视图：表格（TableView）、看板（BoardView）、列表 / 画廊（GalleryView）、
//! 日历（CalendarView）、时间线（TimelineView）、图表（DbChart，经核心 render.chart 出 Scene 原生绘制）。

use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use super::cells::{cell_value, edit_cell, is_empty_value, option_tag};
use super::editors::{filter_popover, props_popover, property_dialog, sort_popover};
use super::{is_computed, open_row, type_icon, view_icon, Db, DbView, VIEW_TYPES};
use crate::core::rpc::call;
use crate::core::{api, icons, tr};
use crate::widgets::menu::{self, Item};
use crate::widgets::scene::{Fit, Scene, SceneView};
use crate::widgets::{dialogs, pageicon, util};

fn ctrl_of(g: &gtk::GestureClick) -> bool {
    g.current_event_state().contains(gdk::ModifierType::CONTROL_MASK) || g.current_button() == 2
}

/// 点击打开行（Ctrl / 中键新标签）。
fn click_open(w: &impl IsA<gtk::Widget>, id: &str) {
    let g = gtk::GestureClick::new();
    g.set_button(0);
    let id = id.to_string();
    g.connect_released(move |g, n, _, _| {
        if n == 1 && g.current_button() != 3 {
            open_row(&id, ctrl_of(g));
        }
    });
    w.add_controller(g);
}

fn title_of(r: &Value) -> String {
    let t = api::s(r, "title");
    if t.is_empty() {
        tr("common.untitled")
    } else {
        t.to_string()
    }
}

// ---------- 视图栏 ----------

pub fn viewbar(v: &Rc<DbView>) {
    let db = v.db.clone();
    let bar = &v.viewbar;
    let tabs = util::hbox(2);
    let cur = db.view().map(|x| api::s(&x, "id").to_string()).unwrap_or_default();
    for vw in db.views.borrow().clone() {
        let id = api::s(&vw, "id").to_string();
        let b = gtk::Button::new();
        b.add_css_class("view");
        let h = util::hbox(5);
        h.append(&icons::image(view_icon(api::s(&vw, "type")), 15));
        h.append(&gtk::Label::new(Some(api::s(&vw, "name"))));
        b.set_child(Some(&h));
        if id == cur {
            b.add_css_class("active");
        }
        let dbw = Rc::downgrade(&db);
        let is_cur = id == cur;
        b.connect_clicked(move |b| {
            let Some(db) = dbw.upgrade() else { return };
            if is_cur && db.can_edit() {
                menu::popup_below(b, view_menu(&db, &id));
            } else {
                db.set_view(&id);
            }
        });
        tabs.append(&b);
    }
    if db.can_edit() {
        let dbw = Rc::downgrade(&db);
        let add = menu::icon_button("plus", &tr("linux.db.addView"), move || {
            VIEW_TYPES
                .iter()
                .map(|t| {
                    let dbw = dbw.clone();
                    let t = t.to_string();
                    Item::new(&format!("db.views.{t}"), view_icon(&t), move || {
                        if let Some(db) = dbw.upgrade() {
                            db.add_view(&t, &tr(&format!("db.views.{t}")));
                        }
                    })
                })
                .collect()
        });
        tabs.append(&add);
    }
    let sc = gtk::ScrolledWindow::new();
    sc.set_vscrollbar_policy(gtk::PolicyType::Never);
    sc.set_propagate_natural_height(true);
    sc.set_hexpand(true);
    sc.set_child(Some(&tabs));
    bar.append(&sc);

    let cfg = db.config();
    let vtype = db.view_type();
    let tool = |icon: &str, tip: &str, count: usize| {
        let b = gtk::Button::new();
        b.add_css_class("ln-flat");
        let h = util::hbox(3);
        h.append(&icons::image(icon, 15));
        if count > 0 {
            h.append(&gtk::Label::new(Some(&count.to_string())));
            b.add_css_class("on");
        }
        b.set_child(Some(&h));
        b.set_tooltip_text(Some(tip));
        b
    };
    let f = cfg.get("filter").cloned().unwrap_or(Value::Null);
    let fc = f.get("and").or_else(|| f.get("or")).and_then(Value::as_array).map(|a| a.len()).unwrap_or(0);
    let fb = tool("filter", &tr("db.addFilter"), fc);
    {
        let dbw = Rc::downgrade(&db);
        fb.connect_clicked(move |b| {
            if let Some(db) = dbw.upgrade() {
                filter_popover(&db, b);
            }
        });
    }
    bar.append(&fb);
    let sb = tool("sort", &tr("db.addSort"), api::arr(&cfg, "sorts").len());
    {
        let dbw = Rc::downgrade(&db);
        sb.connect_clicked(move |b| {
            if let Some(db) = dbw.upgrade() {
                sort_popover(&db, b);
            }
        });
    }
    bar.append(&sb);
    if matches!(vtype.as_str(), "table" | "board" | "list" | "gallery") {
        let gb = tool("group", &tr("db.groupBy"), 0);
        if cfg.get("group_by").map(|g| !g.is_null()).unwrap_or(false) {
            gb.add_css_class("on");
        }
        let dbw = Rc::downgrade(&db);
        gb.connect_clicked(move |b| {
            let Some(db) = dbw.upgrade() else { return };
            let cur = db.config().get("group_by").map(|g| api::s(g, "prop").to_string()).unwrap_or_default();
            let mut items = vec![];
            {
                let dbw = Rc::downgrade(&db);
                items.push(Item::check("common.none", "", cur.is_empty(), move || {
                    if let Some(db) = dbw.upgrade() {
                        db.update_view(json!({"group_by": null}), None, None);
                    }
                }));
            }
            for p in db.props.borrow().iter().filter(|p| matches!(api::s(p, "type"), "select" | "status" | "multi_select" | "person" | "checkbox" | "date" | "text" | "relation")) {
                let dbw = Rc::downgrade(&db);
                let pid = api::s(p, "id").to_string();
                let on = pid == cur;
                items.push(Item::check(api::s(p, "name"), type_icon(api::s(p, "type")), on, move || {
                    if let Some(db) = dbw.upgrade() {
                        db.update_view(json!({"group_by": {"prop": pid}}), None, None);
                    }
                }));
            }
            menu::popup_below(b, items);
        });
        bar.append(&gb);
    }
    if matches!(vtype.as_str(), "calendar" | "timeline") {
        let db2 = Rc::downgrade(&db);
        let cb = menu::icon_button("calendar", &tr("db.dateProp"), move || {
            let Some(db) = db2.upgrade() else { return vec![] };
            let cur = api::s(&db.config(), "date_prop").to_string();
            let props = db.props.borrow().clone();
            let items: Vec<Item> = props
                .iter()
                .filter(|p| matches!(api::s(p, "type"), "date" | "created_time" | "last_edited_time"))
                .map(|p| {
                    let dbw = Rc::downgrade(&db);
                    let pid = api::s(p, "id").to_string();
                    let on = pid == cur;
                    Item::check(api::s(p, "name"), "calendar", on, move || {
                        if let Some(db) = dbw.upgrade() {
                            db.update_view(json!({"date_prop": pid}), None, None);
                        }
                    })
                })
                .collect();
            items
        });
        bar.append(&cb);
    }
    if matches!(vtype.as_str(), "gallery") {
        let db2 = Rc::downgrade(&db);
        let cb = menu::icon_button("image", &tr("linux.db.cardCover"), move || {
            let Some(db) = db2.upgrade() else { return vec![] };
            let cur = api::s(&db.config(), "card_cover").to_string();
            let props = db.props.borrow().clone();
            let items: Vec<Item> = props
                .iter()
                .filter(|p| api::s(p, "type") == "files")
                .map(|p| {
                    let dbw = Rc::downgrade(&db);
                    let pid = api::s(p, "id").to_string();
                    let on = pid == cur;
                    Item::check(api::s(p, "name"), "paperclip", on, move || {
                        if let Some(db) = dbw.upgrade() {
                            db.update_view(json!({"card_cover": pid}), None, None);
                        }
                    })
                })
                .collect();
            items
        });
        bar.append(&cb);
    }
    let more = tool("more", &tr("db.properties"), 0);
    {
        let dbw = Rc::downgrade(&db);
        more.connect_clicked(move |b| {
            if let Some(db) = dbw.upgrade() {
                props_popover(&db, b);
            }
        });
    }
    bar.append(&more);
    // 搜索
    if v.searching.get() || !db.search.borrow().is_empty() {
        let e = gtk::SearchEntry::new();
        e.set_text(&db.search.borrow());
        e.set_width_chars(14);
        let (dbw, vw) = (Rc::downgrade(&db), v.weak());
        e.connect_search_changed(move |e| {
            if let Some(db) = dbw.upgrade() {
                db.search.replace(e.text().to_string());
                db.requery(200);
            }
            if e.text().is_empty() {
                if let Some(v) = vw.upgrade() {
                    v.searching.set(false);
                }
            }
        });
        bar.append(&e);
        if v.searching.get() && db.search.borrow().is_empty() {
            let e2 = e.clone();
            glib::idle_add_local_once(move || {
                e2.grab_focus();
            });
        }
    } else {
        let s = tool("search", &tr("common.search"), 0);
        let vw = v.weak();
        s.connect_clicked(move |_| {
            if let Some(v) = vw.upgrade() {
                v.searching.set(true);
                v.render();
            }
        });
        bar.append(&s);
    }
    if db.can_edit() {
        let nb = util::primary(&tr("common.create"));
        let (dbw, vt) = (Rc::downgrade(&db), vtype.clone());
        nb.connect_clicked(move |_| {
            let (dbw, vt) = (dbw.clone(), vt.clone());
            glib::spawn_future_local(async move {
                let Some(db) = dbw.upgrade() else { return };
                if let Some(r) = db.add_row(json!({}), json!({})).await {
                    if vt != "table" {
                        open_row(api::s(&r, "id"), false);
                    }
                }
            });
        });
        bar.append(&nb);
    }
}

fn view_menu(db: &Rc<Db>, id: &str) -> Vec<Item> {
    let Some(view) = db.views.borrow().iter().find(|v| api::s(v, "id") == id).cloned() else { return vec![] };
    let mut items = Vec::new();
    {
        let dbw = Rc::downgrade(db);
        let (id, name) = (id.to_string(), api::s(&view, "name").to_string());
        items.push(Item::new("common.rename", "text", move || {
            let (dbw, id, name) = (dbw.clone(), id.clone(), name.clone());
            glib::spawn_future_local(async move {
                let Some(n) = dialogs::prompt(None, &tr("common.rename"), "", &name).await else { return };
                let n = n.trim().to_string();
                if n.is_empty() {
                    return;
                }
                if let Some(db) = dbw.upgrade() {
                    db.view_id.replace(id);
                    db.update_view(json!({}), Some(&n), None);
                }
            });
        }));
    }
    items.push(Item::heading("db.layout"));
    for t in VIEW_TYPES {
        let dbw = Rc::downgrade(db);
        let id = id.to_string();
        let on = api::s(&view, "type") == t;
        items.push(Item::check(&format!("db.views.{t}"), view_icon(t), on, move || {
            if let Some(db) = dbw.upgrade() {
                db.view_id.replace(id.clone());
                db.update_view(json!({}), None, Some(t));
            }
        }));
    }
    items.push(Item::separator());
    let dbw = Rc::downgrade(db);
    let (id, name) = (id.to_string(), api::s(&view, "name").to_string());
    let single = db.views.borrow().len() <= 1;
    items.push(
        Item::danger("common.delete", "trash", move || {
            let (dbw, id, name) = (dbw.clone(), id.clone(), name.clone());
            glib::spawn_future_local(async move {
                if dialogs::confirm(None, &tr("db.deleteView"), &name, &tr("common.delete"), true).await {
                    if let Some(db) = dbw.upgrade() {
                        db.delete_view(&id);
                    }
                }
            });
        })
        .disabled(single),
    );
    items
}

// ---------- 主体 ----------

pub fn render_body(v: &Rc<DbView>) {
    let db = v.db.clone();
    let vtype = db.view_type();
    let groups: Option<Vec<Value>> = db.result.borrow().get("groups").and_then(Value::as_array).cloned();
    match vtype.as_str() {
        "board" => match groups {
            Some(g) => v.body.append(&board(v, &g)),
            None => v.body.append(&util::muted(&tr("db.boardNeedsGroup"))),
        },
        "calendar" => v.body.append(&calendar(v)),
        "timeline" => v.body.append(&timeline(v)),
        "chart" => v.body.append(&chart(v)),
        t => {
            let list_mode = t == "list";
            match groups {
                Some(gs) => {
                    for g in gs {
                        let key = api::s(&g, "key").to_string();
                        let collapsed = v.collapsed.borrow().contains(&key);
                        let gh = gtk::Button::new();
                        gh.add_css_class("ln-flat");
                        gh.set_halign(gtk::Align::Start);
                        let h = util::hbox(6);
                        h.append(&icons::image(if collapsed { "chevron-right" } else { "chevron-down" }, 14));
                        let label = api::s(&g, "label");
                        h.append(&option_tag(if label.is_empty() { tr("db.noValue") } else { label.to_string() }.as_str(), api::s(&g, "color"), false));
                        let cnt = gtk::Label::new(Some(&api::i(&g, "count").to_string()));
                        cnt.add_css_class("ln-faint");
                        h.append(&cnt);
                        gh.set_child(Some(&h));
                        let vw = v.weak();
                        gh.connect_clicked(move |_| {
                            if let Some(v) = vw.upgrade() {
                                {
                                    let mut c = v.collapsed.borrow_mut();
                                    if !c.remove(&key) {
                                        c.insert(key.clone());
                                    }
                                }
                                v.render();
                            }
                        });
                        v.body.append(&gh);
                        if !collapsed {
                            let rows = api::arr(&g, "rows").to_vec();
                            if t == "table" {
                                v.body.append(&table(v, &rows));
                            } else {
                                v.body.append(&gallery(v, &rows, list_mode));
                            }
                        }
                    }
                }
                None => {
                    let rows = api::arr(&db.result.borrow(), "rows").to_vec();
                    if t == "table" {
                        v.body.append(&table(v, &rows));
                    } else {
                        v.body.append(&gallery(v, &rows, list_mode));
                    }
                }
            }
        }
    }
}

/// 「加载更多」：超过上限的行先不建控件。
fn more_button(v: &Rc<DbView>, total: usize) -> Option<gtk::Button> {
    let shown = v.shown.get();
    if total <= shown {
        return None;
    }
    let b = gtk::Button::with_label(&crate::trf!("linux.db.loadMore", n = total - shown));
    b.add_css_class("ln-flat");
    b.set_halign(gtk::Align::Start);
    let vw = v.weak();
    b.connect_clicked(move |_| {
        if let Some(v) = vw.upgrade() {
            v.shown.set(v.shown.get() + if v.full { 100 } else { 50 });
            v.render();
        }
    });
    Some(b)
}

// ---------- 表格 ----------

fn col_width(v: &DbView, cfg: &Value, p: &Value) -> i32 {
    let pid = api::s(p, "id");
    if let Some(w) = v.widths.borrow().get(pid) {
        return *w;
    }
    if let Some(w) = cfg.get("widths").and_then(|w| w.get(pid)).and_then(Value::as_f64) {
        return w as i32;
    }
    match api::s(p, "type") {
        "title" => 260,
        "checkbox" => 90,
        _ => 180,
    }
}

fn table(v: &Rc<DbView>, rows: &[Value]) -> gtk::Widget {
    let db = v.db.clone();
    let cols = db.visible_props();
    let cfg = db.config();
    let can = db.can_edit();
    let tbl = util::vbox(0);
    // 表头
    let hr = util::hbox(0);
    hr.add_css_class("ln-db-head");
    for p in &cols {
        let w = col_width(v, &cfg, p);
        let hc = gtk::Overlay::new();
        hc.set_size_request(w, 32);
        let hb = gtk::Button::new();
        hb.add_css_class("ln-flat");
        hb.add_css_class("ln-db-hbtn");
        let h = util::hbox(6);
        h.append(&icons::image(type_icon(api::s(p, "type")), 14));
        let l = gtk::Label::new(Some(api::s(p, "name")));
        util::ellipsize(&l);
        h.append(&l);
        hb.set_child(Some(&h));
        {
            let (dbw, p) = (Rc::downgrade(&db), p.clone());
            hb.connect_clicked(move |b| {
                if let Some(db) = dbw.upgrade() {
                    menu::popup_below(b, header_menu(&db, &p));
                }
            });
        }
        hc.set_child(Some(&hb));
        // 拖动右边缘改列宽
        let grip = util::hbox(0);
        grip.add_css_class("ln-db-resize");
        grip.set_size_request(6, -1);
        grip.set_halign(gtk::Align::End);
        grip.set_cursor_from_name(Some("col-resize"));
        let drag = gtk::GestureDrag::new();
        {
            let (vw, pid, hcw) = (v.weak(), api::s(p, "id").to_string(), hc.downgrade());
            let start = std::rc::Rc::new(std::cell::Cell::new(w));
            let s2 = start.clone();
            drag.connect_drag_begin(move |_, _, _| {
                if let Some(h) = hcw.upgrade() {
                    s2.set(h.width());
                }
            });
            let (vw2, pid2, hcw2) = (vw.clone(), pid.clone(), hc.downgrade());
            let s3 = start.clone();
            drag.connect_drag_update(move |_, dx, _| {
                let nw = (s3.get() as f64 + dx).clamp(60.0, 800.0) as i32;
                if let Some(h) = hcw2.upgrade() {
                    h.set_size_request(nw, 32);
                }
                if let Some(v) = vw2.upgrade() {
                    v.widths.borrow_mut().insert(pid2.clone(), nw);
                }
            });
            drag.connect_drag_end(move |_, _, _| {
                let Some(v) = vw.upgrade() else { return };
                let mut widths = v.db.config().get("widths").cloned().filter(|w| w.is_object()).unwrap_or_else(|| json!({}));
                if let Some(nw) = v.widths.borrow().get(&pid) {
                    widths[&pid] = json!(nw);
                }
                v.widths.borrow_mut().clear();
                v.db.update_view(json!({"widths": widths}), None, None);
            });
        }
        grip.add_controller(drag);
        hc.add_overlay(&grip);
        hr.append(&hc);
    }
    if can {
        let add = util::icon_button("plus", &tr("db.newProperty"));
        add.add_css_class("ln-flat");
        let dbw = Rc::downgrade(&db);
        add.connect_clicked(move |_| {
            if let Some(db) = dbw.upgrade() {
                property_dialog(&db, None);
            }
        });
        hr.append(&add);
    }
    tbl.append(&hr);
    let limit = v.shown.get();
    for r in rows.iter().take(limit) {
        let tr_ = util::hbox(0);
        tr_.add_css_class("ln-db-row");
        let rid = api::s(r, "id").to_string();
        for p in &cols {
            let w = col_width(v, &cfg, p);
            let typ = api::s(p, "type");
            let cell = gtk::Button::new();
            cell.add_css_class("ln-db-cell");
            cell.add_css_class("ln-flat");
            cell.set_size_request(w, 33);
            if typ == "title" {
                cell.add_css_class("title");
                let h = util::hbox(6);
                if !api::s(r, "icon").is_empty() {
                    h.append(&pageicon::icon_widget(api::s(r, "icon"), 15));
                }
                let l = gtk::Label::new(Some(&title_of(r)));
                l.set_xalign(0.0);
                l.set_hexpand(true);
                util::ellipsize(&l);
                h.append(&l);
                let open = gtk::Button::with_label(&tr("common.open"));
                open.add_css_class("ln-db-open");
                {
                    let rid = rid.clone();
                    open.connect_clicked(move |_| open_row(&rid, false));
                }
                h.append(&open);
                cell.set_child(Some(&h));
            } else {
                let cv = cell_value(&db.ws, p, r);
                cv.set_halign(gtk::Align::Start);
                cell.set_child(Some(&cv));
            }
            {
                let (dbw, p, rid) = (Rc::downgrade(&db), p.clone(), rid.clone());
                cell.connect_clicked(move |b| {
                    if let Some(db) = dbw.upgrade() {
                        edit_cell(&db, b, &p, &rid);
                    }
                });
            }
            tr_.append(&cell);
        }
        // 行的右键菜单：打开、新标签打开、删除
        {
            let (dbw, rid) = (Rc::downgrade(&db), rid.clone());
            menu::attach_context(&tr_, move || row_menu(&dbw, &rid));
        }
        tbl.append(&tr_);
    }
    if let Some(b) = more_button(v, rows.len()) {
        tbl.append(&b);
    }
    if can {
        let nb = util::button(Some("plus"), &tr("db.newRow"));
        nb.add_css_class("ln-flat");
        nb.set_halign(gtk::Align::Start);
        let dbw = Rc::downgrade(&db);
        nb.connect_clicked(move |_| {
            let dbw = dbw.clone();
            glib::spawn_future_local(async move {
                if let Some(db) = dbw.upgrade() {
                    db.add_row(json!({}), json!({})).await;
                }
            });
        });
        tbl.append(&nb);
    }
    // 计算行
    if let Some(calcs) = db.result.borrow().get("calcs").filter(|c| c.is_object()) {
        let cr = util::hbox(0);
        for p in &cols {
            let l = gtk::Label::new(Some(&crate::core::model::value_text(calcs.get(api::s(p, "id")).unwrap_or(&Value::Null))));
            l.add_css_class("ln-faint");
            l.set_xalign(1.0);
            l.set_size_request(col_width(v, &cfg, p), 28);
            cr.append(&l);
        }
        tbl.append(&cr);
    }
    let sw = gtk::ScrolledWindow::new();
    sw.set_vscrollbar_policy(gtk::PolicyType::Never);
    sw.set_propagate_natural_height(true);
    sw.set_child(Some(&tbl));
    sw.upcast()
}

fn row_menu(dbw: &std::rc::Weak<Db>, rid: &str) -> Vec<Item> {
    let mut items = Vec::new();
    {
        let rid = rid.to_string();
        items.push(Item::new("common.open", "page", move || open_row(&rid, false)));
    }
    {
        let rid = rid.to_string();
        items.push(Item::new("linux.db.openNewTab", "external-link", move || open_row(&rid, true)));
    }
    if dbw.upgrade().map(|d| d.can_edit()).unwrap_or(false) {
        items.push(Item::separator());
        let (dbw, rid) = (dbw.clone(), rid.to_string());
        items.push(Item::danger("page.moveToTrash", "trash", move || {
            let (dbw, rid) = (dbw.clone(), rid.clone());
            glib::spawn_future_local(async move {
                let Some(db) = dbw.upgrade() else { return };
                match api::del(&db.ws, &format!("/api/pages/{}", api::enc(&rid))).await {
                    Ok(_) => db.requery(0),
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }));
    }
    items
}

fn header_menu(db: &Rc<Db>, p: &Value) -> Vec<Item> {
    let pid = api::s(p, "id").to_string();
    let mut items = Vec::new();
    {
        let (dbw, pid) = (Rc::downgrade(db), pid.clone());
        items.push(
            Item::new("db.editProperty", "settings", move || {
                if let Some(db) = dbw.upgrade() {
                    property_dialog(&db, Some(&pid));
                }
            })
            .disabled(!db.can_edit()),
        );
    }
    for (dir, key, icon) in [("asc", "db.asc", "arrow-up"), ("desc", "db.desc", "arrow-down")] {
        let (dbw, pid) = (Rc::downgrade(db), pid.clone());
        items.push(Item::new(key, icon, move || {
            if let Some(db) = dbw.upgrade() {
                db.update_view(json!({"sorts": [{"prop": pid, "dir": dir}]}), None, None);
            }
        }));
    }
    if api::s(p, "type") != "title" {
        let (dbw, pid) = (Rc::downgrade(db), pid.clone());
        items.push(Item::new("db.hide", "eye-off", move || {
            if let Some(db) = dbw.upgrade() {
                let next: Vec<String> = db.visible_props().iter().map(|c| api::s(c, "id").to_string()).filter(|c| *c != pid).collect();
                db.update_view(json!({"visible": next}), None, None);
            }
        }));
    }
    items
}

// ---------- 看板 ----------

fn group_value(db: &Db, key: &str) -> Value {
    let gp = api::s(&db.config().get("group_by").cloned().unwrap_or(Value::Null), "prop").to_string();
    let Some(p) = db.prop(&gp) else { return Value::Null };
    match api::s(&p, "type") {
        "checkbox" => json!(key == "true"),
        "multi_select" | "person" | "relation" => {
            if key.is_empty() {
                json!([])
            } else {
                json!([key])
            }
        }
        _ => {
            if key.is_empty() {
                Value::Null
            } else {
                json!(key)
            }
        }
    }
}

fn board(v: &Rc<DbView>, groups: &[Value]) -> gtk::Widget {
    let db = v.db.clone();
    let can = db.can_edit();
    let gp = db.config().get("group_by").map(|g| api::s(g, "prop").to_string()).unwrap_or_default();
    let card_props: Vec<Value> = db.visible_props().into_iter().filter(|p| api::s(p, "type") != "title" && api::s(p, "id") != gp).collect();
    let cols = util::hbox(10);
    cols.set_margin_bottom(8);
    for g in groups {
        let key = api::s(g, "key").to_string();
        let col = util::vbox(6);
        col.add_css_class("ln-db-col");
        col.set_size_request(260, -1);
        col.set_valign(gtk::Align::Start);
        let ch = util::hbox(6);
        let label = api::s(g, "label");
        ch.append(&option_tag(if label.is_empty() { tr("db.noValue") } else { label.to_string() }.as_str(), api::s(g, "color"), false));
        let cnt = gtk::Label::new(Some(&api::i(g, "count").to_string()));
        cnt.add_css_class("ln-faint");
        ch.append(&cnt);
        col.append(&ch);
        let rows = api::arr(g, "rows").to_vec();
        for (i, r) in rows.iter().take(v.shown.get()).enumerate() {
            let card = util::vbox(4);
            card.add_css_class("ln-db-card");
            let th = util::hbox(6);
            if !api::s(r, "icon").is_empty() {
                th.append(&pageicon::icon_widget(api::s(r, "icon"), 15));
            }
            let t = gtk::Label::new(Some(&title_of(r)));
            t.set_xalign(0.0);
            t.set_wrap(true);
            t.add_css_class("ln-bold");
            th.append(&t);
            card.append(&th);
            for p in card_props.iter().filter(|p| !is_empty_value(p, r)) {
                let cv = cell_value(&db.ws, p, r);
                cv.set_halign(gtk::Align::Start);
                card.append(&cv);
            }
            let rid = api::s(r, "id").to_string();
            click_open(&card, &rid);
            {
                let (dbw, rid) = (Rc::downgrade(&db), rid.clone());
                menu::attach_context(&card, move || row_menu(&dbw, &rid));
            }
            if can {
                let ds = gtk::DragSource::new();
                ds.set_actions(gdk::DragAction::MOVE);
                let rid2 = rid.clone();
                ds.connect_prepare(move |_, _, _| Some(gdk::ContentProvider::for_value(&format!("ln-dbrow:{rid2}").to_value())));
                card.add_controller(ds);
                // 落在卡片上 = 插到它前面
                card.add_controller(board_drop(&db, g, i));
            }
            col.append(&card);
        }
        if can {
            let add = util::button(Some("plus"), &tr("db.newRow"));
            add.add_css_class("ln-flat");
            add.set_halign(gtk::Align::Start);
            let (dbw, key2) = (Rc::downgrade(&db), key.clone());
            add.connect_clicked(move |_| {
                let (dbw, key2) = (dbw.clone(), key2.clone());
                glib::spawn_future_local(async move {
                    let Some(db) = dbw.upgrade() else { return };
                    let gp = db.config().get("group_by").map(|g| api::s(g, "prop").to_string()).unwrap_or_default();
                    let props = if gp.is_empty() { json!({}) } else { json!({gp: group_value(&db, &key2)}) };
                    db.add_row(props, json!({})).await;
                });
            });
            col.append(&add);
            col.add_controller(board_drop(&db, g, rows.len()));
        }
        cols.append(&col);
    }
    let sw = gtk::ScrolledWindow::new();
    sw.set_vscrollbar_policy(gtk::PolicyType::Never);
    sw.set_propagate_natural_height(true);
    sw.set_child(Some(&cols));
    sw.upcast()
}

/// 看板落点：移到分组 `g` 的第 `before` 张卡片之前（换组时改分组属性）。
fn board_drop(db: &Rc<Db>, g: &Value, before: usize) -> gtk::DropTarget {
    let dt = gtk::DropTarget::new(glib::types::Type::STRING, gdk::DragAction::MOVE);
    let (dbw, g) = (Rc::downgrade(db), g.clone());
    dt.connect_drop(move |_, val, _, _| {
        let Ok(s) = val.get::<String>() else { return false };
        let Some(rid) = s.strip_prefix("ln-dbrow:").map(String::from) else { return false };
        let Some(db) = dbw.upgrade() else { return false };
        let rows: Vec<Value> = api::arr(&g, "rows").iter().filter(|r| api::s(r, "id") != rid).cloned().collect();
        let after = if before == 0 { None } else { rows.get(before.min(rows.len()) - 1).map(|r| api::s(r, "id").to_string()) };
        let same = api::arr(&g, "rows").iter().any(|r| api::s(r, "id") == rid);
        let gp = db.config().get("group_by").map(|x| api::s(x, "prop").to_string()).unwrap_or_default();
        let extra = if !same && !gp.is_empty() { Some(json!({gp: group_value(&db, api::s(&g, "key"))})) } else { None };
        glib::spawn_future_local(async move {
            db.move_row(&rid, after, extra).await;
        });
        true
    });
    dt
}

// ---------- 列表 / 画廊 ----------

fn gallery(v: &Rc<DbView>, rows: &[Value], list: bool) -> gtk::Widget {
    let db = v.db.clone();
    let cfg = db.config();
    let shown: Vec<Value> = db.visible_props().into_iter().filter(|p| api::s(p, "type") != "title").collect();
    let cover_prop = {
        let cid = api::s(&cfg, "card_cover").to_string();
        let props = db.props.borrow();
        props.iter().find(|p| api::s(p, "id") == cid).or_else(|| props.iter().find(|p| api::s(p, "type") == "files")).map(|p| api::s(p, "id").to_string())
    };
    let container: gtk::Widget;
    let fb = gtk::FlowBox::new();
    let lb = util::vbox(0);
    if list {
        container = lb.clone().upcast();
    } else {
        fb.set_selection_mode(gtk::SelectionMode::None);
        fb.set_homogeneous(true);
        fb.set_min_children_per_line(1);
        fb.set_max_children_per_line(6);
        fb.set_column_spacing(12);
        fb.set_row_spacing(12);
        container = fb.clone().upcast();
    }
    for r in rows.iter().take(v.shown.get()) {
        let item = util::vbox(4);
        let rid = api::s(r, "id").to_string();
        if list {
            item.add_css_class("ln-db-listrow");
            let h = util::hbox(8);
            h.append(&pageicon::icon_widget(api::s(r, "icon"), 15));
            let t = gtk::Label::new(Some(&title_of(r)));
            t.set_xalign(0.0);
            t.set_hexpand(true);
            util::ellipsize(&t);
            h.append(&t);
            for p in shown.iter().filter(|p| !is_empty_value(p, r)) {
                h.append(&cell_value(&db.ws, p, r));
            }
            item.append(&h);
        } else {
            item.add_css_class("ln-db-card");
            item.set_size_request(220, -1);
            let cover = gtk::Overlay::new();
            let area = gtk::Picture::new();
            area.set_can_shrink(true);
            area.set_keep_aspect_ratio(true);
            area.set_size_request(-1, 120);
            area.add_css_class("ln-db-cover");
            cover.set_child(Some(&area));
            let file = cover_prop.as_ref().and_then(|cp| r.get("props").and_then(|p| p.get(cp)).and_then(Value::as_array).and_then(|a| a.first()).cloned());
            match file.as_ref().and_then(|f| f.get("file_id")).and_then(Value::as_str) {
                Some(fid) => {
                    let (ws, fid, owner, aw) = (db.ws.clone(), fid.to_string(), db.id.clone(), area.downgrade());
                    glib::spawn_future_local(async move {
                        let scale = aw.upgrade().map(|a| a.scale_factor()).unwrap_or(1);
                        if let Some(t) = crate::widgets::image::load(&ws, &format!("lemon://file/{fid}"), 240, scale, &owner).await {
                            if let Some(a) = aw.upgrade() {
                                a.set_paintable(Some(&t));
                            }
                        }
                    });
                }
                None => {
                    let ic = pageicon::icon_widget(api::s(r, "icon"), 28);
                    ic.set_halign(gtk::Align::Center);
                    ic.set_valign(gtk::Align::Center);
                    cover.add_overlay(&ic);
                }
            }
            item.append(&cover);
            let h = util::hbox(6);
            if file.is_some() {
                h.append(&pageicon::icon_widget(api::s(r, "icon"), 15));
            }
            let t = gtk::Label::new(Some(&title_of(r)));
            t.set_xalign(0.0);
            t.add_css_class("ln-bold");
            util::ellipsize(&t);
            h.append(&t);
            item.append(&h);
            for p in shown.iter().filter(|p| !is_empty_value(p, r)) {
                let cv = cell_value(&db.ws, p, r);
                cv.set_halign(gtk::Align::Start);
                item.append(&cv);
            }
        }
        click_open(&item, &rid);
        {
            let (dbw, rid) = (Rc::downgrade(&db), rid.clone());
            menu::attach_context(&item, move || row_menu(&dbw, &rid));
        }
        if list {
            lb.append(&item);
        } else {
            fb.insert(&item, -1);
        }
    }
    let outer = util::vbox(6);
    outer.append(&container);
    if let Some(b) = more_button(v, rows.len()) {
        outer.append(&b);
    }
    if db.can_edit() {
        let add = util::button(Some("plus"), &tr("db.newRow"));
        add.add_css_class("ln-flat");
        add.set_halign(gtk::Align::Start);
        let dbw = Rc::downgrade(&db);
        add.connect_clicked(move |_| {
            let dbw = dbw.clone();
            glib::spawn_future_local(async move {
                if let Some(db) = dbw.upgrade() {
                    db.add_row(json!({}), json!({})).await;
                }
            });
        });
        outer.append(&add);
    }
    outer.upcast()
}

// ---------- 日历 ----------

/// 视图的日期属性（没设就取第一个日期属性）。
fn date_prop(db: &Db) -> Option<Value> {
    let id = api::s(&db.config(), "date_prop").to_string();
    db.prop(&id).or_else(|| db.props.borrow().iter().find(|p| api::s(p, "type") == "date").cloned())
}

fn ymd_of_ms(ms: i64) -> String {
    glib::DateTime::from_unix_local(ms / 1000).ok().and_then(|d| d.format("%Y-%m-%d").ok()).map(|s| s.to_string()).unwrap_or_default()
}

fn row_date(dp: &Value, r: &Value) -> (String, String) {
    match api::s(dp, "type") {
        "created_time" => {
            let d = ymd_of_ms(api::i(r, "created_at"));
            (d.clone(), d)
        }
        "last_edited_time" => {
            let d = ymd_of_ms(api::i(r, "updated_at"));
            (d.clone(), d)
        }
        _ => {
            let v = r.get("props").and_then(|p| p.get(api::s(dp, "id"))).cloned().unwrap_or(Value::Null);
            let s: String = api::s(&v, "start").chars().take(10).collect();
            let e: String = api::s(&v, "end").chars().take(10).collect();
            let e = if e.is_empty() { s.clone() } else { e };
            (s, e)
        }
    }
}

fn calendar(v: &Rc<DbView>) -> gtk::Widget {
    let db = v.db.clone();
    let bx = util::vbox(6);
    let (y, m) = v.month.get();
    let head = util::hbox(6);
    let title = gtk::Label::new(Some(&if crate::core::strings::is_zh() { format!("{y} 年 {m} 月") } else { format!("{y}-{m:02}") }));
    title.add_css_class("ln-title");
    head.append(&title);
    head.append(&util::spacer());
    let nav = |icon: &str, tip: &str, delta: i32| {
        let b = util::icon_button(icon, tip);
        b.add_css_class("ln-flat");
        let vw = v.weak();
        b.connect_clicked(move |_| {
            if let Some(v) = vw.upgrade() {
                let (y, m) = v.month.get();
                let t = y * 12 + (m - 1) + delta;
                v.month.set((t.div_euclid(12), t.rem_euclid(12) + 1));
                v.render();
            }
        });
        b
    };
    head.append(&nav("chevron-left", &tr("db.prev"), -1));
    let today_btn = gtk::Button::with_label(&tr("db.today"));
    today_btn.add_css_class("ln-flat");
    {
        let vw = v.weak();
        today_btn.connect_clicked(move |_| {
            if let Some(v) = vw.upgrade() {
                if let Ok(n) = glib::DateTime::now_local() {
                    v.month.set((n.year(), n.month()));
                }
                v.render();
            }
        });
    }
    head.append(&today_btn);
    head.append(&nav("chevron-right", &tr("db.next"), 1));
    bx.append(&head);
    let dp = date_prop(&db);
    if dp.is_none() {
        bx.append(&util::muted(&tr("db.needDateProp")));
    }
    // 按天归行
    let mut by_day: std::collections::HashMap<String, Vec<Value>> = Default::default();
    if let Some(dp) = &dp {
        for r in db.rows() {
            let (s, _) = row_date(dp, &r);
            if !s.is_empty() {
                by_day.entry(s).or_default().push(r);
            }
        }
    }
    let grid = gtk::Grid::new();
    grid.set_column_homogeneous(true);
    let names: Vec<String> = if crate::core::strings::is_zh() { ["一", "二", "三", "四", "五", "六", "日"].iter().map(|s| s.to_string()).collect() } else { ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"].iter().map(|s| s.to_string()).collect() };
    for (i, n) in names.iter().enumerate() {
        let l = gtk::Label::new(Some(n));
        l.add_css_class("ln-faint");
        l.add_css_class("ln-small");
        grid.attach(&l, i as i32, 0, 1, 1);
    }
    let Ok(first) = glib::DateTime::from_local(y, m, 1, 0, 0, 0.0) else { return bx.upcast() };
    let offset = (first.day_of_week() - 1).rem_euclid(7);
    let start = first.add_days(-offset).unwrap_or(first.clone());
    let today = glib::DateTime::now_local().ok().and_then(|d| d.format("%Y-%m-%d").ok()).map(|s| s.to_string()).unwrap_or_default();
    let can_add = db.can_edit() && dp.as_ref().map(|p| api::s(p, "type") == "date").unwrap_or(false);
    for i in 0..42 {
        let Ok(d) = start.add_days(i) else { continue };
        let key = d.format("%Y-%m-%d").map(|s| s.to_string()).unwrap_or_default();
        let cell = util::vbox(2);
        cell.add_css_class("ln-cal-day");
        if d.month() != m {
            cell.add_css_class("other");
        }
        if key == today {
            cell.add_css_class("today");
        }
        let num = gtk::Label::new(Some(&d.day_of_month().to_string()));
        num.add_css_class("num");
        num.set_halign(gtk::Align::End);
        cell.append(&num);
        for r in by_day.get(&key).into_iter().flatten().take(4) {
            let ev = gtk::Button::with_label(&title_of(r));
            ev.add_css_class("ln-db-event");
            if let Some(c) = ev.child().and_downcast::<gtk::Label>() {
                util::ellipsize(&c);
                c.set_xalign(0.0);
            }
            let rid = api::s(r, "id").to_string();
            ev.connect_clicked(move |_| open_row(&rid, false));
            cell.append(&ev);
        }
        let n = by_day.get(&key).map(|l| l.len()).unwrap_or(0);
        if n > 4 {
            let more = gtk::Label::new(Some(&format!("+{}", n - 4)));
            more.add_css_class("ln-faint");
            more.add_css_class("ln-small");
            cell.append(&more);
        }
        if can_add {
            let g = gtk::GestureClick::new();
            let (dbw, key2, pid) = (Rc::downgrade(&db), key.clone(), dp.as_ref().map(|p| api::s(p, "id").to_string()).unwrap_or_default());
            g.connect_pressed(move |_, n, _, _| {
                if n != 2 {
                    return;
                }
                let (dbw, key2, pid) = (dbw.clone(), key2.clone(), pid.clone());
                glib::spawn_future_local(async move {
                    if let Some(db) = dbw.upgrade() {
                        db.add_row(json!({pid: {"start": key2}}), json!({})).await;
                    }
                });
            });
            cell.add_controller(g);
        }
        grid.attach(&cell, (i % 7) as i32, (i / 7 + 1) as i32, 1, 1);
    }
    bx.append(&grid);
    bx.upcast()
}

// ---------- 时间线 ----------

fn day_index(s: &str) -> Option<i64> {
    let p: Vec<i32> = s.get(..10)?.split('-').filter_map(|x| x.parse().ok()).collect();
    if p.len() != 3 {
        return None;
    }
    let d = glib::DateTime::from_utc(p[0], p[1], p[2], 0, 0, 0.0).ok()?;
    Some(d.to_unix() / 86400)
}

fn timeline(v: &Rc<DbView>) -> gtk::Widget {
    const COL: i32 = 32;
    let db = v.db.clone();
    let bx = util::vbox(4);
    let Some(dp) = date_prop(&db) else {
        bx.append(&util::muted(&tr("db.needDateProp")));
        return bx.upcast();
    };
    let items: Vec<(Value, i64, i64)> = db
        .rows()
        .into_iter()
        .filter_map(|r| {
            let (s, e) = row_date(&dp, &r);
            let s = day_index(&s)?;
            let e = day_index(&e).unwrap_or(s).max(s);
            Some((r, s, e))
        })
        .collect();
    let today = glib::DateTime::now_utc().map(|d| d.to_unix() / 86400).unwrap_or(0);
    let (min, max) = if items.is_empty() { (today - 7, today + 21) } else { (items.iter().map(|x| x.1).min().unwrap_or(today) - 3, items.iter().map(|x| x.2).max().unwrap_or(today) + 4) };
    let days = (max - min).max(1) as i32;
    let fixed = gtk::Fixed::new();
    fixed.set_size_request(days * COL, 32 + items.len() as i32 * 34 + 8);
    for i in 0..days {
        let d = glib::DateTime::from_unix_utc((min + i as i64) * 86400).ok();
        let Some(d) = d else { continue };
        let txt = if d.day_of_month() == 1 || i == 0 { format!("{}/{}", d.month(), d.day_of_month()) } else { d.day_of_month().to_string() };
        let l = gtk::Label::new(Some(&txt));
        l.add_css_class("ln-faint");
        l.add_css_class("ln-small");
        if d.day_of_week() == 1 {
            l.add_css_class("ln-db-tick-mon");
        }
        l.set_size_request(COL, 24);
        fixed.put(&l, (i * COL) as f64, 0.0);
    }
    if today >= min && today < max {
        let now = util::vbox(0);
        now.add_css_class("ln-db-now");
        now.set_size_request(2, 32 + items.len() as i32 * 34);
        fixed.put(&now, ((today - min) as i32 * COL + COL / 2) as f64, 0.0);
    }
    for (i, (r, s, e)) in items.iter().enumerate() {
        let b = gtk::Button::with_label(&title_of(r));
        b.add_css_class("ln-db-bar");
        if let Some(c) = b.child().and_downcast::<gtk::Label>() {
            util::ellipsize(&c);
            c.set_xalign(0.0);
        }
        let w = (((e - s) as i32 + 1) * COL).max(COL);
        b.set_size_request(w, 28);
        let rid = api::s(r, "id").to_string();
        b.connect_clicked(move |_| open_row(&rid, false));
        fixed.put(&b, ((s - min) as i32 * COL) as f64, (32 + i as i32 * 34) as f64);
    }
    let sw = gtk::ScrolledWindow::new();
    sw.set_vscrollbar_policy(gtk::PolicyType::Never);
    sw.set_propagate_natural_height(true);
    sw.set_child(Some(&fixed));
    bx.append(&sw);
    bx.upcast()
}

// ---------- 图表 ----------

fn chart(v: &Rc<DbView>) -> gtk::Widget {
    let db = v.db.clone();
    let bx = util::vbox(8);
    let cfg = db.config().get("chart").cloned().filter(|c| c.is_object()).unwrap_or_else(|| json!({}));
    let set = {
        let dbw = Rc::downgrade(&db);
        move |k: &str, val: Value| {
            let Some(db) = dbw.upgrade() else { return };
            let mut c = db.config().get("chart").cloned().filter(|c| c.is_object()).unwrap_or_else(|| json!({}));
            c[k] = val;
            db.update_view(json!({"chart": c}), None, None);
        }
    };
    let opts = util::hbox(8);
    let types: Vec<(String, String)> = ["bar", "line", "area", "pie"].iter().map(|t| (t.to_string(), tr(&format!("db.chartTypes.{t}")))).collect();
    let tdd = util::dropdown(&types, if api::s(&cfg, "type").is_empty() { "bar" } else { api::s(&cfg, "type") });
    {
        let set = set.clone();
        let types = types.clone();
        tdd.connect_selected_notify(move |dd| set("type", json!(util::dropdown_value(dd, &types))));
    }
    opts.append(&tdd);
    opts.append(&gtk::Label::new(Some(&tr("db.xAxis"))));
    let xs: Vec<(String, String)> = db.props.borrow().iter().filter(|p| matches!(api::s(p, "type"), "select" | "status" | "multi_select" | "person" | "checkbox" | "date" | "text" | "title" | "created_time")).map(|p| (api::s(p, "id").to_string(), api::s(p, "name").to_string())).collect();
    let xdd = util::dropdown(&xs, api::s(&cfg, "x"));
    {
        let set = set.clone();
        let xs = xs.clone();
        xdd.connect_selected_notify(move |dd| set("x", json!(util::dropdown_value(dd, &xs))));
    }
    opts.append(&xdd);
    opts.append(&gtk::Label::new(Some(&tr("db.yAxis"))));
    let mut ys: Vec<(String, String)> = vec![(String::new(), tr("db.count"))];
    ys.extend(db.props.borrow().iter().filter(|p| matches!(api::s(p, "type"), "number" | "formula" | "rollup")).map(|p| (api::s(p, "id").to_string(), api::s(p, "name").to_string())));
    let ydd = util::dropdown(&ys, api::s(&cfg, "y"));
    {
        let set = set.clone();
        let ys = ys.clone();
        ydd.connect_selected_notify(move |dd| set("y", json!(util::dropdown_value(dd, &ys))));
    }
    opts.append(&ydd);
    if !api::s(&cfg, "y").is_empty() {
        let aggs: Vec<(String, String)> = ["sum", "average", "min", "max", "median"].iter().map(|a| (a.to_string(), tr(&format!("db.fn.{a}")))).collect();
        let add = util::dropdown(&aggs, if api::s(&cfg, "agg").is_empty() { "sum" } else { api::s(&cfg, "agg") });
        let set = set.clone();
        add.connect_selected_notify(move |dd| set("agg", json!(util::dropdown_value(dd, &aggs))));
        opts.append(&add);
    }
    let _ = is_computed;
    bx.append(&opts);
    let holder = util::vbox(0);
    holder.set_size_request(-1, 320);
    bx.append(&holder);
    let view = SceneView::new(Fit::Width);
    let keep = Rc::downgrade(&view);
    holder.append(&view.area);
    v.chart.replace(Some(view));
    let y = api::s(&cfg, "y").to_string();
    let data = json!({
        "type": if api::s(&cfg, "type").is_empty() { "bar" } else { api::s(&cfg, "type") },
        "source": {
            "kind": "database",
            "databaseId": db.id,
            "viewId": db.view_id.borrow().clone(),
            "x": api::s(&cfg, "x"),
            "y": if y.is_empty() { json!([]) } else { json!([{"property": y, "agg": if api::s(&cfg, "agg").is_empty() { "sum" } else { api::s(&cfg, "agg") }}]) }
        }
    });
    let width = if v.full { 900 } else { 680 };
    let p = json!({"data": data, "ws": db.ws, "theme": crate::app::theme::theme_name(), "width": width, "height": 320});
    let hw = holder.downgrade();
    glib::spawn_future_local(async move {
        let r = call("render.chart", p).await;
        let Some(h) = hw.upgrade() else { return };
        match r {
            Ok(s) if s.get("error").map(|e| !e.is_null()).unwrap_or(false) => {
                util::clear_box(&h);
                let e = s.get("error").cloned().unwrap_or(Value::Null);
                let msg = if e.is_string() { e.as_str().unwrap_or("").to_string() } else { api::s(&e, "message").to_string() };
                h.append(&util::message_box("error", &format!("{}：{msg}", tr("editor.renderError"))));
            }
            Ok(s) => {
                let sc = s.get("scene").cloned().unwrap_or(s);
                if let Some(v) = keep.upgrade() {
                    v.set_scene(Scene::parse(&sc));
                }
            }
            Err(e) => {
                util::clear_box(&h);
                h.append(&util::message_box("error", &format!("{}：{}", tr("editor.renderError"), e.text())));
            }
        }
    });
    bx.upcast()
}
