//! 查找替换（Ctrl+F / Ctrl+H，客户端专属，§14.4）：在页面全部块（含没建视图的）的文字里找，
//! 命中处高亮，上一个 / 下一个会把块滚进视口；替换走 `edit.apply replace_text`（保留格式，提交与撤销同普通编辑）。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use super::block;
use super::text;
use super::PageEditor;
use crate::core::{api, tr};
use crate::widgets::util;

#[derive(Default)]
pub struct FindState {
    entry: RefCell<Option<gtk::SearchEntry>>,
    replace: RefCell<Option<gtk::Entry>>,
    replace_row: RefCell<Option<gtk::Box>>,
    count: RefCell<Option<gtk::Label>>,
    case: Cell<bool>,
    matches: RefCell<Vec<(String, usize, usize, usize)>>,
    cur: Cell<usize>,
    pinned: RefCell<String>,
    stale: Cell<bool>,
}

impl FindState {
    /// 当前命中所在的块（虚拟化时保持它的视图）。
    pub fn pinned(&self, id: &str) -> bool {
        *self.pinned.borrow() == id
    }

    pub fn invalidate(&self) {
        self.stale.set(true);
    }
}

/// 文本叶子的文字（与缓冲区一致：硬换行是 \n，行内节点是 U+FFFC）。
fn leaf_text(n: &Value) -> String {
    let mut s = String::new();
    for k in api::arr(n, "content") {
        match api::s(k, "type") {
            "text" => s.push_str(api::s(k, "text")),
            "hardBreak" => s.push('\n'),
            _ => s.push('\u{FFFC}'),
        }
    }
    s
}

pub fn install(ed: &Rc<PageEditor>) {
    let bar = util::hbox(6);
    bar.add_css_class("ln-findbar");
    bar.set_halign(gtk::Align::End);
    bar.set_margin_end(16);
    bar.set_margin_top(4);
    let col = util::vbox(4);
    let row1 = util::hbox(4);
    let entry = gtk::SearchEntry::new();
    entry.set_placeholder_text(Some(&tr("linux.find.placeholder")));
    entry.set_width_chars(24);
    row1.append(&entry);
    let count = gtk::Label::new(None);
    count.add_css_class("ln-muted");
    count.add_css_class("ln-small");
    count.set_width_chars(7);
    row1.append(&count);
    let case = gtk::ToggleButton::with_label("Aa");
    case.add_css_class("ln-flat");
    case.set_tooltip_text(Some(&tr("linux.find.match_case")));
    row1.append(&case);
    let prev = util::icon_button("chevron-up", &tr("linux.find.prev"));
    let next = util::icon_button("chevron-down", &tr("linux.find.next"));
    let close = util::icon_button("close", &tr("common.close"));
    row1.append(&prev);
    row1.append(&next);
    row1.append(&close);
    col.append(&row1);
    let row2 = util::hbox(4);
    let rep = util::entry("", &tr("linux.find.replace_with"));
    rep.set_width_chars(24);
    row2.append(&rep);
    let one = gtk::Button::with_label(&tr("linux.find.replace"));
    let all = gtk::Button::with_label(&tr("linux.find.replace_all"));
    row2.append(&one);
    row2.append(&all);
    row2.set_visible(false);
    col.append(&row2);
    bar.append(&col);
    ed.findbar.set_child(Some(&bar));
    ed.findbar.set_reveal_child(false);
    ed.find_state.entry.replace(Some(entry.clone()));
    ed.find_state.replace.replace(Some(rep.clone()));
    ed.find_state.replace_row.replace(Some(row2));
    ed.find_state.count.replace(Some(count));
    {
        let w = Rc::downgrade(ed);
        entry.connect_search_changed(move |_| {
            if let Some(ed) = w.upgrade() {
                search(&ed);
                go(&ed, 0);
            }
        });
    }
    {
        let w = Rc::downgrade(ed);
        entry.connect_activate(move |_| {
            if let Some(ed) = w.upgrade() {
                step(&ed, 1);
            }
        });
    }
    {
        let w = Rc::downgrade(ed);
        case.connect_toggled(move |b| {
            if let Some(ed) = w.upgrade() {
                ed.find_state.case.set(b.is_active());
                search(&ed);
                go(&ed, 0);
            }
        });
    }
    {
        let w = Rc::downgrade(ed);
        prev.connect_clicked(move |_| {
            if let Some(ed) = w.upgrade() {
                step(&ed, -1);
            }
        });
        let w = Rc::downgrade(ed);
        next.connect_clicked(move |_| {
            if let Some(ed) = w.upgrade() {
                step(&ed, 1);
            }
        });
        let w = Rc::downgrade(ed);
        close.connect_clicked(move |_| {
            if let Some(ed) = w.upgrade() {
                self::close(&ed);
            }
        });
    }
    {
        let w = Rc::downgrade(ed);
        one.connect_clicked(move |_| {
            if let Some(ed) = w.upgrade() {
                replace(&ed, false);
            }
        });
        let w = Rc::downgrade(ed);
        all.connect_clicked(move |_| {
            if let Some(ed) = w.upgrade() {
                replace(&ed, true);
            }
        });
    }
    let key = gtk::EventControllerKey::new();
    let w = Rc::downgrade(ed);
    key.connect_key_pressed(move |_, k, _, m| {
        let Some(ed) = w.upgrade() else { return glib::Propagation::Proceed };
        match k {
            gdk::Key::Escape => {
                self::close(&ed);
                glib::Propagation::Stop
            }
            gdk::Key::Return if m.contains(gdk::ModifierType::SHIFT_MASK) => {
                step(&ed, -1);
                glib::Propagation::Stop
            }
            _ => glib::Propagation::Proceed,
        }
    });
    bar.add_controller(key);
}

pub fn open(ed: &Rc<PageEditor>, replace: bool) {
    if let Some(r) = ed.find_state.replace_row.borrow().as_ref() {
        r.set_visible(replace && ed.editable.get());
    }
    ed.findbar.set_reveal_child(true);
    let e = ed.find_state.entry.borrow().clone();
    if let Some(e) = e {
        // 有选中文字时作为查找词
        if let super::Sel::Text { block, leaf } = ed.sel.borrow().clone() {
            if let Some(lf) = ed.leaf_of(&block, leaf) {
                let buf = lf.tv.buffer();
                if let Some((s, t)) = buf.selection_bounds() {
                    let q = buf.text(&s, &t, false).to_string();
                    if !q.contains('\n') && !q.is_empty() {
                        e.set_text(&q);
                    }
                }
            }
        }
        e.grab_focus();
        search(ed);
    }
}

pub fn close(ed: &PageEditor) {
    ed.findbar.set_reveal_child(false);
    ed.find_state.matches.borrow_mut().clear();
    ed.find_state.pinned.replace(String::new());
    clear_tags(ed);
}

fn clear_tags(ed: &PageEditor) {
    for r in ed.rows.borrow().iter() {
        let Some(v) = &r.view else { continue };
        for lf in &v.leaves {
            let buf = lf.tv.buffer();
            for n in ["search", "search-cur"] {
                if let Some(t) = buf.tag_table().lookup(n) {
                    ed.suppress.set(ed.suppress.get() + 1);
                    buf.remove_tag(&t, &buf.start_iter(), &buf.end_iter());
                    ed.suppress.set(ed.suppress.get() - 1);
                }
            }
        }
    }
}

/// 在全部块里找（UTF-16 偏移）。
fn search(ed: &PageEditor) {
    let q = ed.find_state.entry.borrow().as_ref().map(|e| e.text().to_string()).unwrap_or_default();
    let case = ed.find_state.case.get();
    let mut out = Vec::new();
    if !q.is_empty() {
        let ql = if case { q.clone() } else { q.to_lowercase() };
        for r in ed.rows.borrow().iter() {
            for (li, p) in block::leaf_paths(&r.node).iter().enumerate() {
                let Some(n) = block::node_at(&r.node, p) else { continue };
                let t = leaf_text(n);
                let hay = if case { t.clone() } else { t.to_lowercase() };
                // 小写化可能改变长度：只在长度不变时用小写比较
                let hay = if hay.len() == t.len() { hay } else { t.clone() };
                let mut start = 0;
                while let Some(pos) = hay[start..].find(&ql) {
                    let b = start + pos;
                    let from = crate::core::utf16::len16(&t[..b]);
                    let to = from + crate::core::utf16::len16(&t[b..b + ql.len().min(t.len() - b)]);
                    out.push((r.id.clone(), li, from, to));
                    start = b + ql.len().max(1);
                    if start >= hay.len() {
                        break;
                    }
                }
            }
        }
    }
    ed.find_state.matches.replace(out);
    ed.find_state.stale.set(false);
    paint(ed);
}

fn paint(ed: &PageEditor) {
    clear_tags(ed);
    let ms = ed.find_state.matches.borrow().clone();
    let cur = ed.find_state.cur.get();
    for (i, (b, li, from, to)) in ms.iter().enumerate() {
        let Some(lf) = ed.leaf_of(b, *li) else { continue };
        let buf = lf.tv.buffer();
        let (s, e) = (text::from_u16(&buf, *from), text::from_u16(&buf, *to));
        ed.suppress.set(ed.suppress.get() + 1);
        buf.apply_tag(&text::tag(&buf, if i == cur { "search-cur" } else { "search" }), &buf.iter_at_offset(s), &buf.iter_at_offset(e));
        ed.suppress.set(ed.suppress.get() - 1);
    }
    let n = ms.len();
    if let Some(c) = ed.find_state.count.borrow().as_ref() {
        c.set_text(&if n == 0 { "0/0".into() } else { format!("{}/{}", cur + 1, n) });
    }
}

fn go(ed: &Rc<PageEditor>, i: usize) {
    let n = ed.find_state.matches.borrow().len();
    if n == 0 {
        paint(ed);
        return;
    }
    let i = i % n;
    ed.find_state.cur.set(i);
    let m = ed.find_state.matches.borrow()[i].clone();
    ed.find_state.pinned.replace(m.0.clone());
    ed.ensure_view(&m.0);
    paint(ed);
    ed.scroll_into_view(&m.0);
}

fn step(ed: &Rc<PageEditor>, d: i32) {
    if ed.find_state.stale.get() {
        search(ed);
    }
    let n = ed.find_state.matches.borrow().len() as i32;
    if n == 0 {
        return;
    }
    let i = (ed.find_state.cur.get() as i32 + d).rem_euclid(n) as usize;
    go(ed, i);
}

/// 替换当前一处或全部（每个块从后往前，偏移不受前面替换影响）。
fn replace(ed: &Rc<PageEditor>, all: bool) {
    if !ed.editable.get() {
        return;
    }
    search(ed);
    let with = ed.find_state.replace.borrow().as_ref().map(|e| e.text().to_string()).unwrap_or_default();
    let ms = ed.find_state.matches.borrow().clone();
    if ms.is_empty() {
        return;
    }
    let targets: Vec<(String, usize, usize, usize)> = if all { ms.into_iter().rev().collect() } else { vec![ms[ed.find_state.cur.get().min(ms.len() - 1)].clone()] };
    let w = Rc::downgrade(ed);
    glib::spawn_future_local(async move {
        let mut n = 0;
        for (b, li, from, to) in targets {
            let Some(ed) = w.upgrade() else { return };
            let sel = json!({"kind": "text", "block": b, "leaf": li, "anchor": from, "head": to});
            if let Ok(res) = ed.apply_cmd_window(&[b.clone()], None, sel, "replace_text", json!({"from": from, "to": to, "text": with})).await {
                if !api::b(&res, "noop") {
                    ed.apply_result(&res, false);
                    n += 1;
                }
            }
        }
        if let Some(ed) = w.upgrade() {
            search(&ed);
            go(&ed, ed.find_state.cur.get());
            if all {
                util::toast_info(&crate::trf!("linux.find.replaced", n = n));
            }
        }
    });
}
