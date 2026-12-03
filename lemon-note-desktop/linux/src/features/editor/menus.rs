//! 编辑器的浮层与交互（同网页版 Editor.vue / slash.ts / mention.ts / FormatBar.vue / BlockMenu.vue）：
//! 斜杠菜单、`@` 提及与 `[[` 链接选择器、浮动格式栏、块把手（加号、拖动、块菜单）、链接与颜色、拖放、
//! Ctrl 悬停页面预览，以及 edit.apply 的副作用（§11.3）。
//!
//! 浮层都是不抢焦点的 GtkPopover（autohide 关），键盘仍在文本视图里，上下键与回车由 `menu_key` 转给菜单。

use std::cell::{Cell, RefCell};
use std::rc::Rc;
use std::time::Duration;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use super::block::{BlockView, Leaf};
use super::text;
use super::PageEditor;
use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{api, icons, palette, tr};
use crate::widgets::menu::{self, Item};
use crate::widgets::util;

/// 选择器（斜杠 / 提及 / 链接）。
struct Picker {
    pop: gtk::Popover,
    list: gtk::Box,
    items: Vec<Value>,
    index: usize,
    kind: String,
    block: String,
    leaf: usize,
    range: Value,
}

#[derive(Default)]
pub struct MenuState {
    picker: RefCell<Option<Picker>>,
    formatbar: RefCell<Option<gtk::Popover>>,
    fb_timer: RefCell<Option<glib::SourceId>>,
    gen: Cell<u64>,
    hl_timer: RefCell<Option<glib::SourceId>>,
}

fn popover_on(w: &impl IsA<gtk::Widget>) -> gtk::Popover {
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_has_arrow(false);
    pop.set_autohide(false);
    pop.set_can_focus(false);
    pop.set_focusable(false);
    pop.set_parent(w);
    pop
}

/// 文本视图里某个字符位置的矩形（控件坐标）。
fn caret_rect(tv: &impl IsA<gtk::TextView>, off: i32) -> gdk::Rectangle {
    let tv: &gtk::TextView = tv.upcast_ref();
    let buf = tv.buffer();
    let r = tv.iter_location(&buf.iter_at_offset(off));
    let (x, y) = tv.buffer_to_window_coords(gtk::TextWindowType::Widget, r.x(), r.y());
    gdk::Rectangle::new(x, y, 1, r.height().max(16))
}

fn unparent_later(p: &gtk::Popover) {
    let p = p.clone();
    p.popdown();
    glib::idle_add_local_once(move || {
        if p.parent().is_some() {
            p.unparent();
        }
    });
}

pub fn hide_floating(ed: &PageEditor) {
    hide_floating_now(ed);
}

pub fn hide_floating_now(ed: &PageEditor) {
    if let Some(p) = ed.menu.picker.borrow_mut().take() {
        unparent_later(&p.pop);
    }
    if let Some(p) = ed.menu.formatbar.borrow_mut().take() {
        unparent_later(&p);
    }
}

// ---------- 选择器 ----------

/// 输入后检查是否在 `/`、`@`、`[[` 触发里（edit.trigger），打开 / 更新 / 关闭选择器。
pub fn check_trigger(ed: &Rc<PageEditor>, bid: &str, li: usize, lf: &Rc<Leaf>) {
    if lf.code {
        close_picker(ed);
        return;
    }
    let buf = lf.tv.buffer();
    let (a, h) = text::selection(&buf);
    if a != h {
        close_picker(ed);
        return;
    }
    // 没有打开选择器、刚输入的字符也不是触发符时不用问核心
    let prev: String = {
        let it = buf.iter_at_offset(h);
        let mut s = it.clone();
        s.backward_char();
        buf.slice(&s, &it, true).to_string()
    };
    if ed.menu.picker.borrow().is_none() && !matches!(prev.as_str(), "/" | "@" | "[") {
        return;
    }
    let node = ed.rows.borrow().iter().find(|r| r.id == bid).map(|r| r.node.clone());
    let Some(node) = node else { return };
    let sel = json!({"kind": "text", "block": bid, "leaf": li, "anchor": text::to_u16(&buf, h), "head": text::to_u16(&buf, h)});
    let gen = ed.menu.gen.get() + 1;
    ed.menu.gen.set(gen);
    let w = Rc::downgrade(ed);
    let (bid, lfw) = (bid.to_string(), Rc::downgrade(lf));
    glib::spawn_future_local(async move {
        let r = call("edit.trigger", json!({"block": node, "sel": sel})).await;
        let (Some(ed), Some(lf)) = (w.upgrade(), lfw.upgrade()) else { return };
        if ed.menu.gen.get() != gen {
            return;
        }
        let t = r.ok().and_then(|v| v.get("trigger").cloned()).filter(|t| !t.is_null());
        match t {
            Some(t) => {
                let kind = api::s(&t, "kind").to_string();
                let q = api::s(&t, "query").to_string();
                open_picker(&ed, &bid, li, &lf, &kind, &q, t.get("range").cloned().unwrap_or(Value::Null)).await;
            }
            None => close_picker(&ed),
        }
    });
}

fn close_picker(ed: &PageEditor) {
    if let Some(p) = ed.menu.picker.borrow_mut().take() {
        unparent_later(&p.pop);
    }
}

/// 打开（或更新）选择器。`kind`：slash | mention | link | link_to_page。
pub async fn open_picker(ed: &Rc<PageEditor>, bid: &str, li: usize, lf: &Rc<Leaf>, kind: &str, q: &str, range: Value) {
    let items = picker_items(ed, kind, q).await;
    let buf = lf.tv.buffer();
    let (_, h) = text::selection(&buf);
    let existing = ed.menu.picker.borrow().as_ref().map(|p| (p.kind.clone(), p.block.clone(), p.leaf)) == Some((kind.to_string(), bid.to_string(), li));
    if !existing {
        close_picker(ed);
        let pop = popover_on(&lf.tv);
        pop.set_position(gtk::PositionType::Bottom);
        pop.set_halign(gtk::Align::Start);
        let list = util::vbox(0);
        list.set_size_request(280, -1);
        let sw = gtk::ScrolledWindow::new();
        sw.set_hscrollbar_policy(gtk::PolicyType::Never);
        sw.set_propagate_natural_height(true);
        sw.set_max_content_height(360);
        sw.set_child(Some(&list));
        pop.set_child(Some(&sw));
        ed.menu.picker.replace(Some(Picker { pop, list, items: vec![], index: 0, kind: kind.to_string(), block: bid.to_string(), leaf: li, range: Value::Null }));
    }
    {
        let mut pk = ed.menu.picker.borrow_mut();
        let Some(p) = pk.as_mut() else { return };
        p.items = items;
        p.index = 0;
        p.range = range;
        p.pop.set_pointing_to(Some(&caret_rect(&lf.tv, h)));
    }
    render_picker(ed);
    let pop = ed.menu.picker.borrow().as_ref().map(|p| p.pop.clone());
    if let Some(pop) = pop {
        if !pop.is_visible() {
            pop.popup();
            lf.tv.grab_focus();
        }
    }
}

async fn picker_items(ed: &Rc<PageEditor>, kind: &str, q: &str) -> Vec<Value> {
    let zh = crate::core::strings::is_zh();
    match kind {
        "slash" => {
            let r = call("edit.slash_items", json!({"query": q})).await.unwrap_or(Value::Null);
            api::arr(&r, "items")
                .iter()
                .map(|it| {
                    let mut it = it.clone();
                    let name = if zh { api::s(&it, "name_zh") } else { api::s(&it, "name_en") }.to_string();
                    let group = if zh { api::s(&it, "group_zh") } else { api::s(&it, "group_en") }.to_string();
                    it["_label"] = json!(name);
                    it["_group"] = json!(group);
                    it["_kind"] = json!("slash");
                    it
                })
                .collect()
        }
        _ => {
            let mut out = Vec::new();
            let r = api::get_q(&ed.ws, "/api/search", json!({"mode": "titles", "q": q, "limit": 8})).await.unwrap_or(Value::Null);
            let mut pages: Vec<(String, String, String, String)> = api::arr(&r, "results")
                .iter()
                .map(|x| {
                    let m = x.get("meta").unwrap_or(x);
                    (api::s(m, "id").to_string(), api::s(m, "title").to_string(), api::s(m, "icon").to_string(), api::s(m, "kind").to_string())
                })
                .collect();
            if pages.is_empty() {
                let ql = q.to_lowercase();
                pages = ctx().all_pages().into_iter().filter(|p| ql.is_empty() || p.title.to_lowercase().contains(&ql)).take(8).map(|p| (p.id.clone(), p.title.clone(), p.icon().to_string(), p.kind.clone())).collect();
            }
            if !pages.is_empty() {
                out.push(json!({"_heading": tr("nav.pages")}));
            }
            for (id, title, icon, k) in pages {
                out.push(json!({"_kind": "page", "id": id, "_label": if title.is_empty() { tr("common.untitled") } else { title.clone() }, "title": title, "icon": icon, "page_kind": k}));
            }
            if kind == "mention" {
                let users = api::get(&ed.ws, "/api/users").await.unwrap_or(Value::Null);
                let ql = q.to_lowercase();
                let us: Vec<Value> = api::arr(&users, "users")
                    .iter()
                    .filter(|u| ql.is_empty() || api::s(u, "display_name").to_lowercase().contains(&ql) || api::s(u, "username").to_lowercase().contains(&ql))
                    .take(5)
                    .cloned()
                    .collect();
                if !us.is_empty() {
                    out.push(json!({"_heading": tr("linux.editor.people")}));
                }
                for u in us {
                    let name = if api::s(&u, "display_name").is_empty() { api::s(&u, "username") } else { api::s(&u, "display_name") };
                    out.push(json!({"_kind": "user", "id": api::s(&u, "id"), "_label": name, "title": name}));
                }
                out.push(json!({"_heading": tr("editor.date")}));
                let today = glib::DateTime::now_local().ok().and_then(|d| d.format("%Y-%m-%d").ok()).map(|s| s.to_string()).unwrap_or_default();
                out.push(json!({"_kind": "date", "date": today, "_label": format!("{}  {}", tr("linux.editor.today"), today)}));
            }
            if !q.trim().is_empty() && kind != "mention" {
                out.push(json!({"_kind": "new_page", "title": q.trim(), "_label": crate::trf!("linux.editor.new_page_named", title = q.trim())}));
            }
            out
        }
    }
}

fn render_picker(ed: &Rc<PageEditor>) {
    let pk = ed.menu.picker.borrow();
    let Some(p) = pk.as_ref() else { return };
    util::clear_box(&p.list);
    if p.items.iter().all(|i| i.get("_heading").is_some()) {
        let l = util::muted(&tr("editor.noResults"));
        l.set_margin_top(6);
        l.set_margin_bottom(6);
        l.set_margin_start(8);
        p.list.append(&l);
        return;
    }
    let mut last_group = String::new();
    let mut sel_i = 0;
    for (i, it) in p.items.iter().enumerate() {
        if let Some(h) = it.get("_heading").and_then(Value::as_str) {
            let l = gtk::Label::new(Some(h));
            l.set_xalign(0.0);
            l.add_css_class("ln-menu-head");
            p.list.append(&l);
            continue;
        }
        let g = api::s(it, "_group");
        if !g.is_empty() && g != last_group {
            last_group = g.to_string();
            let l = gtk::Label::new(Some(g));
            l.set_xalign(0.0);
            l.add_css_class("ln-menu-head");
            p.list.append(&l);
        }
        let b = gtk::Button::new();
        b.add_css_class("ln-menu-item");
        b.set_can_focus(false);
        b.set_focus_on_click(false);
        if sel_i == p.index {
            b.add_css_class("selected");
        }
        let h = util::hbox(8);
        let icon: gtk::Widget = match api::s(it, "_kind") {
            "page" => crate::widgets::pageicon::icon_widget_kind(api::s(it, "icon"), api::s(it, "page_kind"), 16),
            "user" => icons::image("user", 16).upcast(),
            "date" => icons::image("calendar", 16).upcast(),
            "new_page" => icons::image("plus", 16).upcast(),
            _ => icons::image(api::s(it, "icon"), 16).upcast(),
        };
        h.append(&icon);
        let l = gtk::Label::new(Some(api::s(it, "_label")));
        l.set_xalign(0.0);
        l.set_hexpand(true);
        util::ellipsize(&l);
        h.append(&l);
        let sc = api::s(it, "shortcut");
        if !sc.is_empty() {
            let k = gtk::Label::new(Some(sc));
            k.add_css_class("ln-hint");
            h.append(&k);
        }
        b.set_child(Some(&h));
        let w = Rc::downgrade(ed);
        let idx = i;
        b.connect_clicked(move |_| {
            if let Some(ed) = w.upgrade() {
                pick(&ed, idx);
            }
        });
        p.list.append(&b);
        sel_i += 1;
    }
}

/// 选择器打开时的键盘：上下选择、回车 / Tab 选中、Esc 关闭。
pub fn menu_key(ed: &Rc<PageEditor>, k: gdk::Key, _m: gdk::ModifierType) -> bool {
    let n = ed.menu.picker.borrow().as_ref().map(|p| p.items.iter().filter(|i| i.get("_heading").is_none()).count());
    let Some(n) = n else { return false };
    match k {
        gdk::Key::Up | gdk::Key::Down => {
            if n == 0 {
                return true;
            }
            if let Some(p) = ed.menu.picker.borrow_mut().as_mut() {
                p.index = if k == gdk::Key::Up { (p.index + n - 1) % n } else { (p.index + 1) % n };
            }
            render_picker(ed);
            true
        }
        gdk::Key::Return | gdk::Key::KP_Enter | gdk::Key::Tab => {
            if n == 0 {
                close_picker(ed);
                return false;
            }
            let sel = ed.menu.picker.borrow().as_ref().map(|p| p.index).unwrap_or(0);
            let real = ed.menu.picker.borrow().as_ref().and_then(|p| p.items.iter().enumerate().filter(|(_, i)| i.get("_heading").is_none()).nth(sel).map(|(i, _)| i));
            if let Some(i) = real {
                pick(ed, i);
            }
            true
        }
        gdk::Key::Escape => {
            close_picker(ed);
            true
        }
        _ => false,
    }
}

fn pick(ed: &Rc<PageEditor>, idx: usize) {
    let p = ed.menu.picker.borrow_mut().take();
    let Some(p) = p else { return };
    unparent_later(&p.pop);
    let Some(it) = p.items.get(idx).cloned() else { return };
    let Some(lf) = ed.leaf_of(&p.block, p.leaf) else { return };
    let buf = lf.tv.buffer();
    let (_, h) = text::selection(&buf);
    let at = text::to_u16(&buf, h);
    let sel = json!({"kind": "text", "block": p.block, "leaf": p.leaf, "anchor": at, "head": at});
    let range = if p.range.is_null() { Value::Null } else { p.range.clone() };
    match api::s(&it, "_kind") {
        "slash" => {
            let mut args = json!({"key": api::s(&it, "key")});
            if !range.is_null() {
                args["range"] = range;
            }
            ed.run(&p.block, sel, "slash", args);
        }
        "page" => {
            let kind = if p.kind == "link_to_page" { "link_to_page" } else { "page" };
            let mut args = json!({"kind": kind, "id": api::s(&it, "id"), "title": api::s(&it, "title")});
            if !range.is_null() {
                args["range"] = range;
            }
            ed.run(&p.block, sel, "pick", args);
        }
        "user" => {
            let mut args = json!({"kind": "user", "id": api::s(&it, "id"), "title": api::s(&it, "title")});
            if !range.is_null() {
                args["range"] = range;
            }
            ed.run(&p.block, sel, "pick", args);
        }
        "date" => {
            let mut args = json!({"kind": "date", "date": api::s(&it, "date")});
            if !range.is_null() {
                args["range"] = range;
            }
            ed.run(&p.block, sel, "pick", args);
        }
        "new_page" => {
            let mut args = json!({"kind": "new_page", "title": api::s(&it, "title")});
            if !range.is_null() {
                args["range"] = range;
            }
            ed.run(&p.block, sel, "pick", args);
        }
        _ => {}
    }
}

// ---------- 浮动格式栏 ----------

/// 选中文字时显示格式栏（150 ms 防抖），选区收起时隐藏。
pub fn update_formatbar(ed: &Rc<PageEditor>, bid: &str, li: usize) {
    if let Some(t) = ed.menu.fb_timer.borrow_mut().take() {
        t.remove();
    }
    let w = Rc::downgrade(ed);
    let bid = bid.to_string();
    let id = glib::timeout_add_local_once(Duration::from_millis(150), move || {
        let Some(ed) = w.upgrade() else { return };
        ed.menu.fb_timer.replace(None);
        let Some(lf) = ed.leaf_of(&bid, li) else { return };
        let buf = lf.tv.buffer();
        let (a, h) = text::selection(&buf);
        if a == h || lf.code || !ed.editable.get() || !lf.tv.has_focus() {
            if let Some(p) = ed.menu.formatbar.borrow_mut().take() {
                unparent_later(&p);
            }
            return;
        }
        let rect = caret_rect(&lf.tv, a.min(h));
        let existing = ed.menu.formatbar.borrow().as_ref().map(|p| p.parent().as_ref() == Some(lf.tv.upcast_ref())).unwrap_or(false);
        if existing {
            if let Some(p) = ed.menu.formatbar.borrow().as_ref() {
                p.set_pointing_to(Some(&rect));
            }
            return;
        }
        if let Some(p) = ed.menu.formatbar.borrow_mut().take() {
            unparent_later(&p);
        }
        let pop = popover_on(&lf.tv);
        pop.set_position(gtk::PositionType::Top);
        pop.set_pointing_to(Some(&rect));
        pop.set_child(Some(&formatbar(&ed, &bid, li)));
        pop.popup();
        lf.tv.grab_focus();
        ed.menu.formatbar.replace(Some(pop));
    });
    ed.menu.fb_timer.replace(Some(id));
}

fn formatbar(ed: &Rc<PageEditor>, bid: &str, li: usize) -> gtk::Box {
    let bar = util::hbox(0);
    bar.add_css_class("ln-formatbar");
    let mk = |icon: &str, tip: &str| -> gtk::Button {
        let b = gtk::Button::new();
        b.set_child(Some(&icons::image(icon, 16)));
        b.set_tooltip_text(Some(tip));
        b.set_can_focus(false);
        b.set_focus_on_click(false);
        b
    };
    let cur_sel = {
        let w = Rc::downgrade(ed);
        let bid = bid.to_string();
        move || -> Option<(Rc<PageEditor>, Value)> {
            let ed = w.upgrade()?;
            let lf = ed.leaf_of(&bid, li)?;
            let s = ed.text_sel(&bid, li, &lf.tv.buffer());
            Some((ed, s))
        }
    };
    // 添加到聊天
    {
        let b = gtk::Button::new();
        let h = util::hbox(4);
        h.append(&icons::image("assistant", 15));
        h.append(&gtk::Label::new(Some(&tr("editor.addToChat"))));
        b.set_child(Some(&h));
        b.set_can_focus(false);
        let cs = cur_sel.clone();
        let bid2 = bid.to_string();
        b.connect_clicked(move |_| {
            let Some((ed, _)) = cs() else { return };
            let Some(lf) = ed.leaf_of(&bid2, li) else { return };
            let buf = lf.tv.buffer();
            let (a, h) = text::selection(&buf);
            let t = buf.text(&buf.iter_at_offset(a.min(h)), &buf.iter_at_offset(a.max(h)), false).to_string();
            let title = ctx().page(&ed.page).map(|p| p.title).unwrap_or_default();
            crate::features::agent::add_ref(json!({"kind": "selection", "id": bid2, "pageId": ed.page, "blockIds": [bid2], "text": t.chars().take(4000).collect::<String>(), "title": title}));
        });
        bar.append(&b);
    }
    // 评论
    {
        let b = mk("comment", &tr("comments.add"));
        let cs = cur_sel.clone();
        let bid2 = bid.to_string();
        b.connect_clicked(move |_| {
            let Some((ed, _)) = cs() else { return };
            let Some(lf) = ed.leaf_of(&bid2, li) else { return };
            let buf = lf.tv.buffer();
            let (a, h) = text::selection(&buf);
            let q = buf.text(&buf.iter_at_offset(a.min(h)), &buf.iter_at_offset(a.max(h)), false).to_string();
            crate::features::rightpanel::start_comment(&ed.page, &bid2, &q);
        });
        bar.append(&b);
    }
    let sep = || {
        let s = gtk::Separator::new(gtk::Orientation::Vertical);
        s.set_margin_start(2);
        s.set_margin_end(2);
        s
    };
    bar.append(&sep());
    // 转换为
    {
        let b = gtk::Button::with_label(&tr("editor.turnInto"));
        b.set_can_focus(false);
        let cs = cur_sel.clone();
        let bid2 = bid.to_string();
        b.connect_clicked(move |b| {
            let cs = cs.clone();
            let bid2 = bid2.clone();
            menu::popup_below(b, turn_into_items(move |t| {
                if let Some((ed, s)) = cs() {
                    ed.run(&bid2, s, "turn_into", json!({"type": t}));
                }
            }));
        });
        bar.append(&b);
    }
    bar.append(&sep());
    for (mark, icon, tip) in [("bold", "bold", "editor.bold"), ("italic", "italic", "editor.italic"), ("underline", "underline", "editor.underline"), ("strike", "strike", "editor.strike"), ("code", "inline-code", "editor.inlineCode")] {
        let b = mk(icon, &tr(tip));
        // 当前选区开头的字有这个标记时高亮
        if let Some(lf) = ed.leaf_of(bid, li) {
            let buf = lf.tv.buffer();
            let (a, h) = text::selection(&buf);
            let it = buf.iter_at_offset(a.min(h));
            if it.tags().iter().any(|t| t.name().as_deref() == Some(mark)) {
                b.add_css_class("on");
            }
        }
        let cs = cur_sel.clone();
        let bid2 = bid.to_string();
        b.connect_clicked(move |_| {
            if let Some((ed, s)) = cs() {
                ed.run(&bid2, s, "toggle_mark", json!({"mark": mark}));
            }
        });
        bar.append(&b);
    }
    {
        let b = mk("math", &tr("editor.inlineMath"));
        let cs = cur_sel.clone();
        let bid2 = bid.to_string();
        b.connect_clicked(move |_| {
            if let Some((ed, s)) = cs() {
                ed.run(&bid2, s, "inline_math", json!({}));
            }
        });
        bar.append(&b);
    }
    {
        let b = mk("link", &tr("editor.link"));
        let w = Rc::downgrade(ed);
        let bid2 = bid.to_string();
        b.connect_clicked(move |_| {
            if let Some(ed) = w.upgrade() {
                link_popup(&ed, &bid2, li);
            }
        });
        bar.append(&b);
    }
    {
        let b = gtk::Button::with_label("A");
        b.set_tooltip_text(Some(&tr("editor.color")));
        b.set_can_focus(false);
        let cs = cur_sel.clone();
        let bid2 = bid.to_string();
        b.connect_clicked(move |b| {
            let cs = cs.clone();
            let bid2 = bid2.clone();
            color_popup(b, true, move |mark, color| {
                if let Some((ed, s)) = cs() {
                    let attrs = if color.is_empty() { Value::Null } else { json!({"color": color}) };
                    ed.run(&bid2, s, "set_mark", json!({"mark": mark, "attrs": attrs}));
                }
            });
        });
        bar.append(&b);
    }
    bar
}

/// 「转换为」菜单（edit.config.turn_into 的顺序）。
pub fn turn_into_items(f: impl Fn(&str) + 'static) -> Vec<Item> {
    let f = Rc::new(f);
    [
        ("text", "editor.text", "text"),
        ("h1", "editor.h1", "h1"),
        ("h2", "editor.h2", "h2"),
        ("h3", "editor.h3", "h3"),
        ("bullet", "editor.bullet", "list-bullet"),
        ("numbered", "editor.numbered", "list-number"),
        ("todo", "editor.todo", "list-check"),
        ("toggle", "editor.toggle", "toggle"),
        ("quote", "editor.quote", "quote"),
        ("callout", "editor.callout", "callout"),
        ("code", "editor.code", "code"),
    ]
    .into_iter()
    .map(|(t, k, icon)| {
        let f = f.clone();
        Item::new(k, icon, move || f(t))
    })
    .collect()
}

/// 颜色网格：文字色与背景色。回调 (标记 textColor|highlight 或块颜色, 颜色名；空串为默认)。
pub fn color_popup(anchor: &impl IsA<gtk::Widget>, inline: bool, on_pick: impl Fn(&str, &str) + 'static) {
    let on_pick = Rc::new(on_pick);
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_parent(anchor);
    let bx = util::vbox(6);
    util::margin(&bx, 6);
    for (title, mark, bg) in [("editor.textColor", "textColor", false), ("editor.background", "highlight", true)] {
        bx.append(&util::heading(&tr(title)));
        let grid = util::hbox(4);
        for c in std::iter::once("").chain(palette::COLOR_NAMES.iter().copied()) {
            let b = gtk::Button::with_label("A");
            b.add_css_class("ln-swatch");
            b.set_tooltip_text(Some(&tr(&format!("colors.{}", if c.is_empty() { "default" } else { c }))));
            let css = gtk::CssProvider::new();
            let rule = if bg {
                palette::try_color(&format!("cb-{c}")).map(|x| format!("button {{ background: {}; }}", palette::to_css(&x)))
            } else {
                palette::try_color(&format!("c-{c}")).map(|x| format!("button {{ color: {}; }}", palette::to_css(&x)))
            };
            if let Some(r) = rule {
                css.load_from_data(&r);
                #[allow(deprecated)]
                b.style_context().add_provider(&css, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION + 1);
            }
            let f = on_pick.clone();
            let pw = pop.downgrade();
            let value = if c.is_empty() { String::new() } else if !inline && bg { format!("{c}_background") } else { c.to_string() };
            b.connect_clicked(move |_| {
                f(mark, &value);
                if let Some(p) = pw.upgrade() {
                    p.popdown();
                }
            });
            grid.append(&b);
        }
        bx.append(&grid);
    }
    pop.set_child(Some(&bx));
    pop.connect_closed(|p| unparent_later(p));
    pop.popup();
}

/// 加 / 改链接（Ctrl+K）。
pub fn link_popup(ed: &Rc<PageEditor>, bid: &str, li: usize) {
    let Some(lf) = ed.leaf_of(bid, li) else { return };
    let buf = lf.tv.buffer();
    let (a, h) = text::selection(&buf);
    let cur = text::link_at(&buf.iter_at_offset(a.min(h))).unwrap_or_default();
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_parent(&lf.tv);
    pop.set_pointing_to(Some(&caret_rect(&lf.tv, a.min(h))));
    let row = util::hbox(6);
    util::margin(&row, 6);
    let e = util::entry(&cur, &tr("editor.linkPlaceholder"));
    e.set_width_chars(32);
    row.append(&e);
    let apply = gtk::Button::with_label(&tr("common.apply"));
    row.append(&apply);
    pop.set_child(Some(&row));
    let sel = ed.text_sel(bid, li, &buf);
    let go = {
        let w = Rc::downgrade(ed);
        let bid = bid.to_string();
        let pw = pop.downgrade();
        let e = e.clone();
        move || {
            let Some(ed) = w.upgrade() else { return };
            let href = e.text().trim().to_string();
            ed.run(&bid, sel.clone(), "set_link", json!({"href": href}));
            if let Some(p) = pw.upgrade() {
                p.popdown();
            }
        }
    };
    {
        let g = go.clone();
        apply.connect_clicked(move |_| g());
    }
    e.connect_activate(move |_| go());
    pop.connect_closed(|p| unparent_later(p));
    pop.popup();
    e.grab_focus();
}

// ---------- 块把手 ----------

/// 块左侧的加号与拖动把手（悬停才显示，§14.3：18×24，在块左侧）。
pub fn install_gutter(ed: &Rc<PageEditor>, v: &Rc<BlockView>) {
    if !ed.editable.get() {
        return;
    }
    let plus = gtk::Button::new();
    plus.add_css_class("ln-handle");
    plus.set_child(Some(&icons::image("plus", 16)));
    plus.set_tooltip_text(Some(&tr("linux.editor.add_below")));
    plus.set_focus_on_click(false);
    let grip = gtk::Button::new();
    grip.add_css_class("ln-handle");
    grip.set_child(Some(&icons::image("grip", 16)));
    grip.set_tooltip_text(Some(&tr("linux.editor.block_menu")));
    grip.set_focus_on_click(false);
    grip.set_margin_end(6);
    v.gutter.append(&plus);
    v.gutter.append(&grip);
    let id = v.id.clone();
    {
        let w = Rc::downgrade(ed);
        let id = id.clone();
        plus.connect_clicked(move |_| {
            if let Some(ed) = w.upgrade() {
                ed.run(&id, json!({"kind": "blocks", "ids": [id]}), "add_below", json!({}));
            }
        });
    }
    {
        let w = Rc::downgrade(ed);
        let id = id.clone();
        grip.connect_clicked(move |b| {
            if let Some(ed) = w.upgrade() {
                ed.set_block_selection(vec![id.clone()]);
                menu::popup_below(b, block_menu(&ed, &id));
            }
        });
    }
    let ds = gtk::DragSource::new();
    ds.set_actions(gdk::DragAction::MOVE);
    {
        let page = ed.page.clone();
        let id = id.clone();
        ds.connect_prepare(move |_, _, _| Some(gdk::ContentProvider::for_value(&format!("ln-block:{page}:{id}").to_value())));
    }
    grip.add_controller(ds);
    let motion = gtk::EventControllerMotion::new();
    {
        let g = v.gutter.downgrade();
        motion.connect_enter(move |_, _, _| {
            if let Some(g) = g.upgrade() {
                g.set_opacity(1.0);
            }
        });
        let g = v.gutter.downgrade();
        motion.connect_leave(move |_| {
            if let Some(g) = g.upgrade() {
                g.set_opacity(0.0);
            }
        });
    }
    v.root.add_controller(motion);
    // 右键块：同块菜单
    let w = Rc::downgrade(ed);
    let id2 = id.clone();
    let gw = v.gutter.downgrade();
    let g = gtk::GestureClick::new();
    g.set_button(gdk::BUTTON_SECONDARY);
    g.connect_pressed(move |g, _, x, _| {
        // 只在把手区域右键时弹块菜单；文字上的右键留给文本视图（复制、查词）
        let Some(gut) = gw.upgrade() else { return };
        if x > gut.width() as f64 {
            return;
        }
        g.set_state(gtk::EventSequenceState::Claimed);
        if let Some(ed) = w.upgrade() {
            ed.set_block_selection(vec![id2.clone()]);
            menu::popup_below(&gut, block_menu(&ed, &id2));
        }
    });
    v.root.add_controller(g);
}

/// 块菜单（同网页版 BlockMenu.vue + 上下移动、收藏标题块）。
fn block_menu(ed: &Rc<PageEditor>, id: &str) -> Vec<Item> {
    let sel = json!({"kind": "blocks", "ids": [id]});
    let node = ed.rows.borrow().iter().find(|r| r.id == id).map(|r| r.node.clone()).unwrap_or(Value::Null);
    let mut items = Vec::new();
    {
        let (page, id, text) = (ed.page.clone(), id.to_string(), super::block::plain(&node));
        items.push(Item::new("editor.addToChat", "assistant", move || {
            let title = ctx().page(&page).map(|p| p.title).unwrap_or_default();
            crate::features::agent::add_ref(json!({"kind": "selection", "id": id, "pageId": page, "blockIds": [id], "text": text.chars().take(2000).collect::<String>(), "title": title}));
        }));
    }
    items.push(Item::separator());
    {
        let w = Rc::downgrade(ed);
        let (id, sel) = (id.to_string(), sel.clone());
        items.push(Item::sub("editor.turnInto", "refresh", move || {
            let w = w.clone();
            let (id, sel) = (id.clone(), sel.clone());
            turn_into_items(move |t| {
                if let Some(ed) = w.upgrade() {
                    ed.run(&id, sel.clone(), "turn_into", json!({"type": t}));
                }
            })
        }));
    }
    {
        let w = Rc::downgrade(ed);
        let (id, sel) = (id.to_string(), sel.clone());
        items.push(Item::new("editor.color", "palette", move || {
            let Some(ed) = w.upgrade() else { return };
            let Some(v) = ed.view_of(&id) else { return };
            let w = w.clone();
            let (id, sel) = (id.clone(), sel.clone());
            color_popup(&v.gutter, false, move |_, c| {
                if let Some(ed) = w.upgrade() {
                    ed.run(&id, sel.clone(), "set_color", json!({"color": if c.is_empty() { Value::Null } else { json!(c) }}));
                }
            });
        }));
    }
    for (cmd, key, icon, hint) in [("duplicate", "editor.duplicateBlock", "duplicate", "Ctrl+D"), ("move_up", "linux.editor.move_up", "arrow-up", "Ctrl+Shift+↑"), ("move_down", "linux.editor.move_down", "arrow-down", "Ctrl+Shift+↓")] {
        let w = Rc::downgrade(ed);
        let (id, sel) = (id.to_string(), sel.clone());
        items.push(
            Item::new(key, icon, move || {
                if let Some(ed) = w.upgrade() {
                    ed.run(&id, sel.clone(), cmd, json!({}));
                }
            })
            .with_hint(hint),
        );
    }
    {
        let link = format!("lemon://page/{}#{}", ed.page, id);
        items.push(Item::new("editor.copyBlockLink", "link", move || {
            util::copy_text(&link);
            util::toast_info(&tr("common.copied"));
        }));
    }
    if matches!(api::s(&node, "type"), "heading" | "toggle") {
        let (page, id, text) = (ed.page.clone(), id.to_string(), super::block::plain(&node));
        items.push(Item::new("linux.bookmarks.add", "star", move || crate::features::obsidian::bookmarks::add_heading(&page, &id, text.trim())));
    }
    items.push(Item::separator());
    {
        let w = Rc::downgrade(ed);
        let (id, sel) = (id.to_string(), sel);
        items.push(
            Item::danger("editor.deleteBlock", "trash", move || {
                if let Some(ed) = w.upgrade() {
                    ed.run(&id, sel.clone(), "delete_blocks", json!({}));
                }
            })
            .with_hint("Del"),
        );
    }
    items
}

// ---------- 拖放 ----------

/// 编辑器的拖放：块排序（上下半区）、页面（插页面链接块）、系统文件（上传为附件）。
pub fn install_drop(ed: &Rc<PageEditor>) {
    let dt = gtk::DropTarget::new(glib::types::Type::STRING, gdk::DragAction::MOVE | gdk::DragAction::COPY);
    let last: Rc<RefCell<Option<(String, bool)>>> = Rc::new(RefCell::new(None));
    {
        let w = Rc::downgrade(ed);
        let last = last.clone();
        dt.connect_motion(move |_, _, y| {
            let Some(ed) = w.upgrade() else { return gdk::DragAction::empty() };
            mark_drop(&ed, y, &last);
            gdk::DragAction::MOVE
        });
    }
    {
        let w = Rc::downgrade(ed);
        let last = last.clone();
        dt.connect_leave(move |_| {
            if let Some(ed) = w.upgrade() {
                clear_drop(&ed, &last);
            }
        });
    }
    {
        let w = Rc::downgrade(ed);
        let last = last.clone();
        dt.connect_drop(move |_, v, _, y| {
            let Some(ed) = w.upgrade() else { return false };
            clear_drop(&ed, &last);
            let Ok(s) = v.get::<String>() else { return false };
            let Some(i) = ed.row_at_y(y) else { return false };
            let (target, after) = {
                let rows = ed.rows.borrow();
                let t = rows[i].id.clone();
                let after = rows[i].view.as_ref().map(|v| v.root.compute_point(&ed.list, &gtk::graphene::Point::new(0.0, 0.0)).map(|p| y > p.y() as f64 + v.root.height() as f64 / 2.0).unwrap_or(true)).unwrap_or(true);
                (t, after)
            };
            if let Some(rest) = s.strip_prefix("ln-block:") {
                let mut it = rest.splitn(2, ':');
                let (Some(page), Some(blk)) = (it.next(), it.next()) else { return false };
                if page != ed.page || blk == target {
                    return false;
                }
                ed.run_window(&[blk.to_string(), target.clone()], json!({"kind": "blocks", "ids": [blk]}), "move_to", json!({"target": target, "side": if after { "after" } else { "before" }}));
                return true;
            }
            if let Some(pid) = s.strip_prefix("ln-page:") {
                ed.run(&target, json!({"kind": "blocks", "ids": [target]}), "insert_block", json!({"node": {"type": "linkToPage", "attrs": {"pageId": pid}}}));
                return true;
            }
            false
        });
    }
    ed.list.add_controller(dt);
    // 系统文件：上传为附件（同网页版 filedrop）
    let ft = gtk::DropTarget::new(gdk::FileList::static_type(), gdk::DragAction::COPY);
    let w = Rc::downgrade(ed);
    ft.connect_drop(move |_, v, _, y| {
        let Some(ed) = w.upgrade() else { return false };
        if !ed.editable.get() {
            return false;
        }
        let Ok(list) = v.get::<gdk::FileList>() else { return false };
        let files: Vec<Value> = list.files().iter().filter_map(|f| f.path()).map(|p| super::file_ref(&p)).collect();
        let Some(i) = ed.row_at_y(y) else { return false };
        let (target, node) = {
            let rows = ed.rows.borrow();
            (rows[i].id.clone(), rows[i].node.clone())
        };
        let leaves = super::block::leaf_paths(&node);
        let sel = if leaves.is_empty() {
            json!({"kind": "node", "block": target, "path": []})
        } else {
            let li = leaves.len() - 1;
            let len = ed.leaf_of(&target, li).map(|lf| text::to_u16(&lf.tv.buffer(), lf.tv.buffer().char_count())).unwrap_or(0);
            json!({"kind": "text", "block": target, "leaf": li, "anchor": len, "head": len})
        };
        ed.run(&target, sel, "paste", json!({"files": files}));
        true
    });
    ed.list.add_controller(ft);
}

fn mark_drop(ed: &PageEditor, y: f64, last: &Rc<RefCell<Option<(String, bool)>>>) {
    let Some(i) = ed.row_at_y(y) else { return };
    let rows = ed.rows.borrow();
    let r = &rows[i];
    let Some(v) = &r.view else { return };
    let after = v.root.compute_point(&ed.list, &gtk::graphene::Point::new(0.0, 0.0)).map(|p| y > p.y() as f64 + v.root.height() as f64 / 2.0).unwrap_or(true);
    if last.borrow().as_ref() == Some(&(r.id.clone(), after)) {
        return;
    }
    drop(rows);
    clear_drop(ed, last);
    let rows = ed.rows.borrow();
    if let Some(v) = &rows[i].view {
        v.root.add_css_class(if after { "drop-after" } else { "drop-before" });
    }
    last.replace(Some((rows[i].id.clone(), after)));
}

fn clear_drop(ed: &PageEditor, last: &Rc<RefCell<Option<(String, bool)>>>) {
    if let Some((id, _)) = last.borrow_mut().take() {
        if let Some(v) = ed.view_of(&id) {
            v.root.remove_css_class("drop-after");
            v.root.remove_css_class("drop-before");
        }
    }
}

// ---------- 副作用（§11.3） ----------

pub fn side_effect(ed: &Rc<PageEditor>, se: &Value) {
    let kind = api::s(se, "kind");
    let block = api::s(se, "block").to_string();
    let path: Vec<usize> = api::arr(se, "path").iter().filter_map(|x| x.as_u64().map(|v| v as usize)).collect();
    match kind {
        "choose_file" => choose_and_upload(ed, &block, path, api::s(se, "accept")),
        "upload" => {
            let file = se.get("file").cloned().unwrap_or(Value::Null);
            let p = if api::s(&file, "path").is_empty() { api::s(&file, "token").to_string() } else { api::s(&file, "path").to_string() };
            if !p.is_empty() {
                upload_into(ed, &block, path, std::path::PathBuf::from(p));
            } else if !api::s(se, "data").is_empty() {
                // HTML 里的 data: 图片：解码到临时文件再上传
                let data = api::s(se, "data").to_string();
                if let Some((_, b64)) = data.split_once(";base64,") {
                    let bytes = glib::base64_decode(b64);
                    let dir = glib::user_cache_dir().join("lemon-note-desktop").join("paste");
                    let _ = std::fs::create_dir_all(&dir);
                    let f = dir.join(format!("pasted-{}.png", super::new_id()));
                    if std::fs::write(&f, &bytes).is_ok() {
                        upload_into(ed, &block, path, f);
                    }
                }
            }
        }
        "open_slash" | "open_picker" => {
            let leaf = se.get("leaf").and_then(Value::as_u64).map(|v| v as usize).unwrap_or(0);
            let picker = if kind == "open_slash" { "slash".to_string() } else { api::s(se, "picker").to_string() };
            let range = se.get("range").cloned().unwrap_or(Value::Null);
            let w = Rc::downgrade(ed);
            glib::idle_add_local_once(move || {
                let Some(ed) = w.upgrade() else { return };
                let Some(lf) = ed.leaf_of(&block, leaf) else { return };
                glib::spawn_future_local(async move {
                    open_picker(&ed, &block, leaf, &lf, &picker, "", range).await;
                });
            });
        }
        "create_page" | "create_database" => {
            let title = api::s(se, "title").to_string();
            let then = api::s(se, "then").to_string();
            let w = Rc::downgrade(ed);
            let db = kind == "create_database";
            glib::spawn_future_local(async move {
                let Some(ed) = w.upgrade() else { return };
                let created = if db {
                    api::post(&ed.ws, "/api/databases", json!({"space_id": ed.space, "parent_id": ed.page, "title": title, "inline": true})).await.map(|r| (api::s(r.get("page").unwrap_or(&Value::Null), "id").to_string(), r.get("views").and_then(|v| v.get(0)).map(|v| api::s(v, "id").to_string()).unwrap_or_default()))
                } else {
                    ctx().create_page(&ed.space, &ed.page, &title, "", "").await.map(|m| (m.id, String::new()))
                };
                match created {
                    Ok((pid, view)) => {
                        let sel = ed.sel_value();
                        let target = if block.is_empty() { ed.focused_block().unwrap_or_default() } else { block.clone() };
                        if target.is_empty() {
                            return;
                        }
                        if then == "pick" {
                            ed.run(&target, sel, "pick", json!({"kind": "page", "id": pid, "title": title}));
                        } else {
                            let node = if db { json!({"type": "childDatabase", "attrs": {"pageId": pid, "viewId": view}}) } else { json!({"type": "childPage", "attrs": {"pageId": pid}}) };
                            ed.run(&target, sel, "insert_block", json!({"node": node}));
                        }
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }
        "duplicate_page" => {
            let pid = api::s(se, "page_id").to_string();
            let w = Rc::downgrade(ed);
            glib::spawn_future_local(async move {
                let Some(ed) = w.upgrade() else { return };
                if let Ok(m) = ctx().duplicate_page(&pid).await {
                    ed.run(&block, json!({"kind": "node", "block": block, "path": path}), "set_attrs", json!({"attrs": {"pageId": m.id}}));
                }
            });
        }
        "move_to_page" => {
            let pid = api::s(se, "page_id").to_string();
            let blocks = api::arr(se, "blocks").to_vec();
            let ws = ed.ws.clone();
            glib::spawn_future_local(async move {
                if let Err(e) = append_blocks(&ws, &pid, &blocks).await {
                    util::toast_error(&e.text());
                } else {
                    util::toast_info(&tr("linux.editor.moved_to_page"));
                }
            });
        }
        "edit_node" => {
            // 原子块的编辑器（公式、图的源码、网址）在块控件里，点一下即可编辑；这里只选中它
            if !block.is_empty() {
                ed.place_sel(&json!({"kind": "node", "block": block, "path": path}));
            }
        }
        _ => {}
    }
}

/// 把块追加到另一个页面末尾（块操作接口）。
async fn append_blocks(ws: &str, page: &str, blocks: &[Value]) -> Result<(), crate::core::rpc::RpcError> {
    let r = api::get(ws, &format!("/api/pages/{}", api::enc(page))).await?;
    let mut last = api::arr(&r, "blocks").iter().map(|b| api::s(b, "position").to_string()).max();
    let mut ops = Vec::new();
    for b in blocks {
        let pos = super::fracidx::between(last.as_deref(), None);
        ops.push(json!({"op": "put", "id": super::bid(b), "type": api::s(b, "type"), "data": b, "position": pos, "base_version": 0}));
        last = Some(pos);
    }
    api::post(ws, &format!("/api/pages/{}/ops", api::enc(page)), json!({"ops": ops})).await?;
    Ok(())
}

/// 选文件 → 上传 → 写回节点属性。
pub fn choose_and_upload(ed: &Rc<PageEditor>, bid: &str, path: Vec<usize>, accept: &str) {
    let w = Rc::downgrade(ed);
    let bid = bid.to_string();
    let pats: &[&str] = match accept {
        "image" => &["*.png", "*.jpg", "*.jpeg", "*.gif", "*.webp", "*.svg", "*.bmp"],
        "video" => &["*.mp4", "*.webm", "*.mov", "*.mkv"],
        "audio" => &["*.mp3", "*.wav", "*.ogg", "*.m4a", "*.flac"],
        _ => &[],
    };
    let title = tr(match accept {
        "image" => "editor.image",
        "video" => "editor.video",
        "audio" => "editor.audio",
        _ => "editor.file",
    });
    glib::spawn_future_local(async move {
        let filters: Vec<(&str, &[&str])> = if pats.is_empty() { vec![] } else { vec![(title.as_str(), pats)] };
        let Some(p) = crate::widgets::dialogs::open_file(None, &title, &filters).await else { return };
        if let Some(ed) = w.upgrade() {
            upload_into(&ed, &bid, path, p);
        }
    });
}

fn upload_into(ed: &Rc<PageEditor>, bid: &str, path: Vec<usize>, file: std::path::PathBuf) {
    let w = Rc::downgrade(ed);
    let (ws, page, bid) = (ed.ws.clone(), ed.page.clone(), bid.to_string());
    util::toast_info(&tr("editor.uploading"));
    glib::spawn_future_local(async move {
        match call("api.upload", json!({"ws": ws, "local_path": file.to_string_lossy(), "page_id": page})).await {
            Ok(r) => {
                let f = r.get("file").cloned().unwrap_or(r);
                let id = api::s(&f, "id").to_string();
                let Some(ed) = w.upgrade() else { return };
                ed.run(
                    &bid,
                    json!({"kind": "node", "block": bid, "path": path}),
                    "set_attrs",
                    json!({"attrs": {"src": format!("lemon://file/{id}"), "name": api::s(&f, "name"), "size": f.get("size").cloned().unwrap_or(Value::Null), "mime": api::s(&f, "mime"), "alt": api::s(&f, "name")}}),
                );
            }
            Err(e) => util::toast_error(&format!("{}：{}", tr("editor.uploadFailed"), e.text())),
        }
    });
}

// ---------- 代码着色 ----------

pub fn rehighlight_soon(ed: &Rc<PageEditor>, lf: &Rc<Leaf>) {
    if let Some(t) = ed.menu.hl_timer.borrow_mut().take() {
        t.remove();
    }
    let w = Rc::downgrade(ed);
    let lfw = Rc::downgrade(lf);
    let id = glib::timeout_add_local_once(Duration::from_millis(400), move || {
        let (Some(ed), Some(lf)) = (w.upgrade(), lfw.upgrade()) else { return };
        ed.menu.hl_timer.replace(None);
        // 语言在代码块属性里
        let lang = ed
            .rows
            .borrow()
            .iter()
            .find_map(|r| r.view.as_ref().filter(|v| v.leaves.iter().any(|l| Rc::ptr_eq(l, &lf))).map(|_| super::block::node_at(&r.node, &lf.path).and_then(|n| n.get("attrs")).map(|a| api::s(a, "language").to_string()).unwrap_or_default()))
            .unwrap_or_default();
        ed.suppress.set(ed.suppress.get() + 1);
        crate::features::heavy::highlight(&lf.tv.buffer(), &lang);
        ed.suppress.set(ed.suppress.get() - 1);
    });
    ed.menu.hl_timer.replace(Some(id));
}

// ---------- 悬停预览（§14.6） ----------

/// 按住 Ctrl 悬停在页面链接上：浮窗显示页面标题与开头几段。
pub fn hover_preview(w: &impl IsA<gtk::Widget>, ws: &str, page: &str) {
    let motion = gtk::EventControllerMotion::new();
    let timer: Rc<RefCell<Option<glib::SourceId>>> = Rc::new(RefCell::new(None));
    let pop: Rc<RefCell<Option<gtk::Popover>>> = Rc::new(RefCell::new(None));
    {
        let (timer, pop) = (timer.clone(), pop.clone());
        let ww = w.as_ref().downgrade();
        let (ws, page) = (ws.to_string(), page.to_string());
        motion.connect_enter(move |c, _, _| {
            if !c.current_event_state().contains(gdk::ModifierType::CONTROL_MASK) {
                return;
            }
            let (ww, ws, page, pop2) = (ww.clone(), ws.clone(), page.clone(), pop.clone());
            let id = glib::timeout_add_local_once(Duration::from_millis(350), move || {
                let Some(w) = ww.upgrade() else { return };
                let p = gtk::Popover::new();
                p.add_css_class("ln-pop");
                p.set_autohide(false);
                p.set_parent(&w);
                let bx = util::vbox(6);
                util::margin(&bx, 10);
                bx.set_size_request(360, -1);
                bx.append(&util::spinner());
                p.set_child(Some(&bx));
                p.popup();
                pop2.replace(Some(p));
                glib::spawn_future_local(async move {
                    let r = api::get(&ws, &format!("/api/pages/{}", api::enc(&page))).await;
                    util::clear_box(&bx);
                    match r {
                        Ok(v) => {
                            let pg = v.get("page").cloned().unwrap_or(Value::Null);
                            let t = util::heading(if api::s(&pg, "title").is_empty() { "—" } else { api::s(&pg, "title") });
                            bx.append(&t);
                            let mut shown = 0;
                            for b in api::arr(&v, "blocks") {
                                let s = super::block::plain(b.get("data").unwrap_or(&Value::Null));
                                let s = s.trim();
                                if s.is_empty() {
                                    continue;
                                }
                                let l = util::muted(&s.chars().take(200).collect::<String>());
                                l.set_max_width_chars(48);
                                bx.append(&l);
                                shown += 1;
                                if shown >= 6 {
                                    break;
                                }
                            }
                        }
                        Err(e) => bx.append(&util::muted(&e.text())),
                    }
                });
            });
            timer.replace(Some(id));
        });
    }
    motion.connect_leave(move |_| {
        if let Some(t) = timer.borrow_mut().take() {
            t.remove();
        }
        if let Some(p) = pop.borrow_mut().take() {
            unparent_later(&p);
        }
    });
    w.add_controller(motion);
}
