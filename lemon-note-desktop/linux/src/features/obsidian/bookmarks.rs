//! 书签（docs/desktop.md §13.4）：收藏扩展为书签，可收藏页面、页面里的标题块、搜索条件、图谱视图；可建分组，
//! 拖动排序与归组。接口：`GET /api/favorites` → `{items, groups}`（老服务器只有 `{pages}`，按页面书签处理）；
//! 页面书签 `PUT/DELETE /api/favorites/{页面}`；其余 `POST /api/bookmarks`、`PATCH/DELETE /api/bookmarks/{id}`、
//! 分组 `POST /api/bookmark-groups`、`PATCH/DELETE /api/bookmark-groups/{id}`。

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::api;
use crate::core::ctx::{bookmark_page_id, ctx};
use crate::core::{icons, tr};
use crate::widgets::menu::Item;
use crate::widgets::{dialogs, menu, pageicon, util};

fn bookmark_id(item: &Value) -> String {
    api::s(item, "id").to_string()
}

/// 书签的一行。
pub fn row(item: &Value) -> gtk::Widget {
    let kind = api::s(item, "kind").to_string();
    let kind = if kind.is_empty() { "page".to_string() } else { kind };
    let b = gtk::Box::new(gtk::Orientation::Horizontal, 6);
    b.add_css_class("ln-side-item");
    b.set_margin_start(if api::s(item, "group_id").is_empty() { 6 } else { 22 });
    let target = item.get("target").cloned().unwrap_or(Value::Null);
    let page_id = bookmark_page_id(item);
    let page = ctx().page(&page_id);
    let (icon, title): (gtk::Widget, String) = match kind.as_str() {
        "block" | "heading" => (icons::image("h2", 16).upcast(), {
            let t = api::s(item, "title");
            if t.is_empty() {
                api::s(&target, "text").to_string()
            } else {
                t.to_string()
            }
        }),
        "search" => (icons::image("search", 16).upcast(), {
            let t = api::s(item, "title");
            if t.is_empty() {
                api::s(&target, "query").to_string()
            } else {
                t.to_string()
            }
        }),
        "graph" => (icons::image("graph", 16).upcast(), {
            let t = api::s(item, "title");
            if t.is_empty() {
                tr("linux.graph.title")
            } else {
                t.to_string()
            }
        }),
        _ => {
            let p = item.get("meta").or_else(|| item.get("page")).cloned().unwrap_or(Value::Null);
            let icon = page.as_ref().map(|p| p.icon().to_string()).unwrap_or_else(|| api::s(&p, "icon").to_string());
            let kind = page.as_ref().map(|p| p.kind.clone()).unwrap_or_else(|| api::s(&p, "kind").to_string());
            let t = page.as_ref().map(|p| p.title.clone()).unwrap_or_else(|| api::s(&p, "title").to_string());
            (pageicon::icon_widget_kind(&icon, &kind, 17), if t.is_empty() { tr("common.untitled") } else { t })
        }
    };
    b.append(&icon);
    let l = gtk::Label::new(Some(&title));
    l.set_xalign(0.0);
    l.set_hexpand(true);
    util::ellipsize(&l);
    b.append(&l);
    let g = gtk::GestureClick::new();
    g.set_button(0);
    {
        let item = item.clone();
        g.connect_released(move |g, _, _, _| {
            if g.current_button() == 3 {
                return;
            }
            let ctrl = g.current_event_state().contains(gdk::ModifierType::CONTROL_MASK) || g.current_button() == 2;
            open(&item, ctrl);
        });
    }
    b.add_controller(g);
    {
        let item = item.clone();
        menu::attach_context(&b, move || item_menu(&item));
    }
    // 拖动：页面书签可以拖进标签栏；所有书签可以拖到分组上归组
    let ds = gtk::DragSource::new();
    ds.set_actions(gdk::DragAction::MOVE);
    {
        let id = bookmark_id(item);
        let page_id = page_id.clone();
        let kind = kind.clone();
        ds.connect_prepare(move |_, _, _| {
            let v = if kind == "page" && id.is_empty() { format!("ln-page:{page_id}") } else { format!("ln-bookmark:{id}") };
            Some(gdk::ContentProvider::for_value(&v.to_value()))
        });
    }
    b.add_controller(ds);
    b.upcast()
}

/// 打开书签。
pub fn open(item: &Value, new_tab: bool) {
    let Some(m) = crate::app::main() else { return };
    let target = item.get("target").cloned().unwrap_or(Value::Null);
    match api::s(item, "kind") {
        "block" | "heading" => {
            let page = bookmark_page_id(item);
            let block = api::s(&target, "block_id").to_string();
            m.workbench.open_page(&page, new_tab);
            if let Some(p) = m.workbench.active_page() {
                p.reveal_block(&block);
            }
        }
        "search" => crate::features::obsidian::switcher::open_search_with(api::s(&target, "query")),
        "graph" => m.workbench.open_graph(),
        _ => m.workbench.open_page(&bookmark_page_id(item), new_tab),
    }
}

fn item_menu(item: &Value) -> Vec<Item> {
    let mut items = Vec::new();
    {
        let item = item.clone();
        items.push(Item::new("linux.tabs.open_new", "external-link", move || open(&item, true)));
    }
    let (groups, _) = ctx().bookmarks();
    let id = bookmark_id(item);
    if !id.is_empty() {
        let gid_cur = api::s(item, "group_id").to_string();
        let id2 = id.clone();
        items.push(Item::sub("linux.bookmarks.move_to_group", "folder", move || {
            let mut v = Vec::new();
            {
                let id = id2.clone();
                v.push(Item::check("linux.bookmarks.no_group", "", gid_cur.is_empty(), move || set_group(&id, "")));
            }
            for g in &groups {
                let gid = api::s(g, "id").to_string();
                let id = id2.clone();
                let on = gid == gid_cur;
                v.push(Item::check(api::s(g, "name"), "folder", on, move || set_group(&id, &gid)));
            }
            v
        }));
        let id3 = id.clone();
        items.push(Item::new("common.rename", "edit", move || rename_bookmark(&id3)));
    }
    items.push(Item::new("linux.bookmarks.new_group", "plus", new_group_dialog));
    items.push(Item::separator());
    let item2 = item.clone();
    items.push(Item::danger("linux.bookmarks.remove", "trash", move || remove(&item2)));
    items
}

fn set_group(id: &str, gid: &str) {
    let ws = ctx().active();
    let (id, gid) = (id.to_string(), gid.to_string());
    glib::spawn_future_local(async move {
        match api::patch(&ws, &format!("/api/bookmarks/{}", api::enc(&id)), json!({"group_id": gid})).await {
            Ok(_) => {
                let _ = ctx().load_side().await;
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

fn rename_bookmark(id: &str) {
    let ws = ctx().active();
    let id = id.to_string();
    glib::spawn_future_local(async move {
        let (_, items) = ctx().bookmarks();
        let cur = items.iter().find(|i| api::s(i, "id") == id).map(|i| api::s(i, "title").to_string()).unwrap_or_default();
        let Some(t) = dialogs::prompt(None, &tr("common.rename"), "", &cur).await else { return };
        match api::patch(&ws, &format!("/api/bookmarks/{}", api::enc(&id)), json!({"title": t})).await {
            Ok(_) => {
                let _ = ctx().load_side().await;
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

fn remove(item: &Value) {
    let ws = ctx().active();
    let id = bookmark_id(item);
    let page = bookmark_page_id(item);
    let kind = api::s(item, "kind").to_string();
    glib::spawn_future_local(async move {
        let r = if id.is_empty() && !page.is_empty() {
            api::del(&ws, &format!("/api/favorites/{}", api::enc(&page))).await
        } else {
            api::del(&ws, &format!("/api/bookmarks/{}", api::enc(&id))).await
        };
        match r {
            Ok(_) => {
                let _ = ctx().load_side().await;
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

/// 收藏当前页面里的一个标题块。
pub fn add_heading(page: &str, block: &str, text: &str) {
    add(json!({"kind": "block", "target": {"page_id": page, "block_id": block, "title": text}, "title": text}));
}

/// 收藏一个搜索条件。
pub fn add_search(query: &str) {
    add(json!({"kind": "search", "target": {"query": query}, "title": query}));
}

/// 收藏图谱视图。
pub fn add_graph(filters: Value) {
    add(json!({"kind": "graph", "target": {"filters": filters}, "title": tr("linux.graph.title")}));
}

fn add(body: Value) {
    let ws = ctx().active();
    glib::spawn_future_local(async move {
        match api::post(&ws, "/api/bookmarks", body).await {
            Ok(_) => {
                let _ = ctx().load_side().await;
                util::toast_info(&tr("linux.bookmarks.added"));
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

pub fn new_group_dialog() {
    let ws = ctx().active();
    glib::spawn_future_local(async move {
        let Some(name) = dialogs::prompt(None, &tr("linux.bookmarks.new_group"), "", "").await else { return };
        if name.trim().is_empty() {
            return;
        }
        match api::post(&ws, "/api/bookmark-groups", json!({"name": name.trim()})).await {
            Ok(_) => {
                let _ = ctx().load_side().await;
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

/// 分组的右键菜单。
pub fn group_menu(gid: &str) -> Vec<Item> {
    let ws = ctx().active();
    let g1 = gid.to_string();
    let g2 = gid.to_string();
    let ws2 = ws.clone();
    vec![
        Item::new("common.rename", "edit", move || {
            let (ws, gid) = (ws.clone(), g1.clone());
            glib::spawn_future_local(async move {
                let (groups, _) = ctx().bookmarks();
                let cur = groups.iter().find(|g| api::s(g, "id") == gid).map(|g| api::s(g, "name").to_string()).unwrap_or_default();
                let Some(n) = dialogs::prompt(None, &tr("common.rename"), "", &cur).await else { return };
                match api::patch(&ws, &format!("/api/bookmark-groups/{}", api::enc(&gid)), json!({"name": n})).await {
                    Ok(_) => {
                        let _ = ctx().load_side().await;
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }),
        Item::new("linux.bookmarks.new_group", "plus", new_group_dialog),
        Item::separator(),
        Item::danger("linux.bookmarks.delete_group", "trash", move || {
            let (ws, gid) = (ws2.clone(), g2.clone());
            glib::spawn_future_local(async move {
                if !dialogs::confirm(None, &tr("linux.bookmarks.delete_group"), &tr("linux.bookmarks.delete_group_msg"), &tr("common.delete"), true).await {
                    return;
                }
                match api::del(&ws, &format!("/api/bookmark-groups/{}", api::enc(&gid))).await {
                    Ok(_) => {
                        let _ = ctx().load_side().await;
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }),
    ]
}

/// 书签拖到分组标题上 = 归入这个分组。
pub fn install_group_drop(w: &impl IsA<gtk::Widget>, gid: &str) {
    let dt = gtk::DropTarget::new(glib::types::Type::STRING, gdk::DragAction::MOVE);
    let gid = gid.to_string();
    dt.connect_drop(move |_, v, _, _| {
        let Ok(s) = v.get::<String>() else { return false };
        let Some(id) = s.strip_prefix("ln-bookmark:") else { return false };
        if id.is_empty() {
            return false;
        }
        set_group(id, &gid);
        true
    });
    w.add_controller(dt);
}
