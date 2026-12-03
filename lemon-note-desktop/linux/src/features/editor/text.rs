//! 文本叶子（docs/desktop.md §14.5）：一个文本块（段落、标题、代码块、折叠标题）= 一个 GtkTextView。
//!
//! - 行内内容 ⇄ 缓冲区：文字标记（加粗、斜体、下划线、删除线、行内代码、颜色、高亮、上下标、链接、批注）用
//!   GtkTextTag；硬换行是缓冲区里的 `\n`；行内节点（提及、行内公式）是 GtkTextChildAnchor（缓冲区里一个 U+FFFC），
//!   上面挂原生控件。这样缓冲区的每个字符对应契约里的一个位置（码点外的字符计 2 个 UTF-16 码元）。
//! - 打字时标记延续：加粗、斜体、删除线、下划线、行内代码、颜色、高亮、上下标在范围末尾继续输入沿用；链接、批注不延续（§10.1）。
//! - `#标签` 显示为标签胶囊（只是显示，存储仍是普通文字，§13.2）。
//! - `LnTextView` 子类在文字层上画占位提示与协作者光标（§9.5）。

use std::cell::{Cell, RefCell};

use gtk::glib;
use gtk::pango;
use gtk::prelude::*;
use gtk::subclass::prelude::*;
use serde_json::{json, Value};

use crate::core::{palette, rescount};

/// 内部标签（不进 JSON）。
pub const INTERNAL_TAGS: &[&str] = &["hashtag", "search", "search-cur", "done", "unresolved"];

/// 协作者光标：字符偏移 (anchor, head)、颜色、名字。
#[derive(Clone, Debug)]
pub struct RemoteCaret {
    pub anchor: i32,
    pub head: i32,
    pub color: gtk::gdk::RGBA,
    pub name: String,
}

mod imp {
    use super::*;

    #[derive(Default)]
    pub struct LnTextView {
        pub placeholder: RefCell<String>,
        pub always_placeholder: Cell<bool>,
        pub carets: RefCell<Vec<RemoteCaret>>,
        pub tracker: RefCell<Option<rescount::Tracker>>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for LnTextView {
        const NAME: &'static str = "LnTextView";
        type Type = super::LnTextView;
        type ParentType = gtk::TextView;
    }

    impl ObjectImpl for LnTextView {
        fn constructed(&self) {
            self.parent_constructed();
            self.tracker.replace(Some(rescount::Tracker::new("text_view")));
        }
    }

    impl WidgetImpl for LnTextView {}

    impl TextViewImpl for LnTextView {
        fn snapshot_layer(&self, layer: gtk::TextViewLayer, snapshot: gtk::Snapshot) {
            self.parent_snapshot_layer(layer, snapshot.clone());
            if layer != gtk::TextViewLayer::AboveText {
                return;
            }
            let tv = self.obj();
            let buf = tv.buffer();
            // 占位提示：空的段落在获得焦点时、空标题总是显示
            let ph = self.placeholder.borrow().clone();
            if !ph.is_empty() && buf.char_count() == 0 && (self.always_placeholder.get() || tv.has_focus()) {
                let layout = tv.create_pango_layout(Some(&ph));
                let rect = tv.iter_location(&buf.start_iter());
                let c = palette::color("text-3");
                let cr = snapshot.append_cairo(&gtk::graphene::Rect::new(rect.x() as f32, rect.y() as f32, 2000.0, (rect.height().max(20) + 8) as f32));
                cr.set_source_rgba(c.red() as f64, c.green() as f64, c.blue() as f64, 0.85);
                cr.move_to(rect.x() as f64, rect.y() as f64);
                pangocairo::functions::show_layout(&cr, &layout);
            }
            // 协作者光标与选区
            let carets = self.carets.borrow().clone();
            if carets.is_empty() {
                return;
            }
            let n = buf.char_count();
            for c in carets {
                let (a, h) = (c.anchor.clamp(0, n), c.head.clamp(0, n));
                let (s, e) = (a.min(h), a.max(h));
                if e > s {
                    let mut it = buf.iter_at_offset(s);
                    let end = buf.iter_at_offset(e);
                    while it.offset() < end.offset() {
                        let r = tv.iter_location(&it);
                        snapshot.append_color(&palette::with_alpha(&c.color, 0.22), &gtk::graphene::Rect::new(r.x() as f32, r.y() as f32, r.width().max(4) as f32, r.height() as f32));
                        if !it.forward_char() {
                            break;
                        }
                    }
                }
                let r = tv.iter_location(&buf.iter_at_offset(h));
                snapshot.append_color(&c.color, &gtk::graphene::Rect::new(r.x() as f32, r.y() as f32, 2.0, r.height().max(16) as f32));
                let layout = tv.create_pango_layout(Some(&c.name));
                let mut fd = pango::FontDescription::new();
                fd.set_absolute_size(10.5 * pango::SCALE as f64);
                layout.set_font_description(Some(&fd));
                let (_, lr) = layout.pixel_extents();
                let (lw, lh) = (lr.width() as f32 + 8.0, lr.height() as f32 + 2.0);
                let y = (r.y() as f32 - lh).max(0.0);
                snapshot.append_color(&c.color, &gtk::graphene::Rect::new(r.x() as f32, y, lw, lh));
                let cr = snapshot.append_cairo(&gtk::graphene::Rect::new(r.x() as f32, y, lw, lh));
                cr.set_source_rgb(1.0, 1.0, 1.0);
                cr.move_to(r.x() as f64 + 4.0, y as f64 + 1.0);
                pangocairo::functions::show_layout(&cr, &layout);
            }
        }
    }
}

glib::wrapper! {
    pub struct LnTextView(ObjectSubclass<imp::LnTextView>) @extends gtk::TextView, gtk::Widget, @implements gtk::Scrollable, gtk::Accessible, gtk::Buildable, gtk::ConstraintTarget;
}

impl Default for LnTextView {
    fn default() -> Self {
        Self::new()
    }
}

impl LnTextView {
    pub fn new() -> Self {
        let tv: Self = glib::Object::new();
        tv.add_css_class("ln-text");
        tv.set_wrap_mode(gtk::WrapMode::WordChar);
        tv.set_accepts_tab(false);
        tv.set_top_margin(3);
        tv.set_bottom_margin(3);
        tv.set_left_margin(2);
        tv.set_right_margin(2);
        tv.set_hexpand(true);
        tv.buffer().set_enable_undo(false);
        tv.set_pixels_inside_wrap(2);
        tv
    }

    pub fn set_placeholder(&self, s: &str, always: bool) {
        self.imp().placeholder.replace(s.to_string());
        self.imp().always_placeholder.set(always);
        self.queue_draw();
    }

    /// 让文本布局重新校验一次（见 `revalidate`）。
    pub fn revalidate(&self) {
        revalidate(self.upcast_ref());
    }

    pub fn set_carets(&self, c: Vec<RemoteCaret>) {
        self.imp().carets.replace(c);
        self.queue_draw();
    }
}

/// GtkTextView 在分配尺寸的过程中校验文本布局，布局高度变了以后发的重新排版请求会被丢掉（实测：测量高度已经是
/// 48，分到的仍是只有上下边距的 13，页面一片空白，长页面必现）。挂上去以后在空闲时（不在分配过程中）补一次
/// queue_resize，稍后再补一次，让父级按新的测量高度重新分配。
pub fn revalidate(tv: &gtk::TextView) {
    tv.queue_resize();
    let w = tv.downgrade();
    glib::timeout_add_local_once(std::time::Duration::from_millis(60), move || {
        if let Some(tv) = w.upgrade() {
            tv.queue_resize();
        }
    });
}

// ---------- 标签 ----------

/// 取（没有就建）一个文字标签。
pub fn tag(buf: &gtk::TextBuffer, name: &str) -> gtk::TextTag {
    let table = buf.tag_table();
    if let Some(t) = table.lookup(name) {
        return t;
    }
    let t = gtk::TextTag::new(Some(name));
    match name {
        "bold" => t.set_weight(650),
        "italic" => t.set_style(pango::Style::Italic),
        "underline" => t.set_underline(pango::Underline::Single),
        "strike" | "done" => t.set_strikethrough(true),
        "code" => {
            t.set_family(Some(&crate::app::theme::mono_family().replace('"', "")));
            t.set_scale(0.86);
            let bg = palette::color("code-bg");
            t.set_background_rgba(Some(&bg));
            t.set_foreground_rgba(Some(&palette::color("code-text")));
        }
        "subscript" => {
            t.set_rise(-4 * pango::SCALE);
            t.set_scale(0.75);
        }
        "superscript" => {
            t.set_rise(6 * pango::SCALE);
            t.set_scale(0.75);
        }
        "hashtag" => {
            t.set_foreground_rgba(Some(&palette::color("accent")));
            t.set_background_rgba(Some(&palette::color("accent-soft")));
        }
        "search" => t.set_background_rgba(Some(&palette::with_alpha(&palette::color("c-yellow"), 0.35))),
        "search-cur" => t.set_background_rgba(Some(&palette::with_alpha(&palette::color("c-orange"), 0.55))),
        "unresolved" => {
            t.set_foreground_rgba(Some(&palette::color("text-3")));
            t.set_underline(pango::Underline::Single);
        }
        n if n.starts_with("fg:") => {
            if let Some(c) = palette::named(&n[3..]) {
                t.set_foreground_rgba(Some(&c));
            }
        }
        n if n.starts_with("bg:") => {
            if let Some(c) = palette::highlight(&n[3..]) {
                t.set_background_rgba(Some(&c));
            }
        }
        n if n.starts_with("link:") => {
            t.set_underline(pango::Underline::Single);
            if n.contains("lemon://unresolved/") {
                t.set_foreground_rgba(Some(&palette::color("text-3")));
            }
        }
        n if n.starts_with("comment:") => {
            t.set_background_rgba(Some(&palette::with_alpha(&palette::color("c-yellow"), 0.28)));
            t.set_underline(pango::Underline::Single);
            t.set_underline_rgba(Some(&palette::color("c-orange")));
        }
        n if n.starts_with("syn:") => {
            t.set_foreground_rgba(Some(&palette::color(&format!("syntax.{}", &n[4..]))));
            if &n[4..] == "comment" {
                t.set_style(pango::Style::Italic);
            }
        }
        _ => {}
    }
    table.add(&t);
    t
}

/// 标记 JSON → 标签名。
pub fn mark_tag(m: &Value) -> Option<String> {
    let t = m.get("type").and_then(Value::as_str)?;
    let a = m.get("attrs").cloned().unwrap_or(Value::Null);
    let s = |k: &str| a.get(k).and_then(Value::as_str).unwrap_or("").to_string();
    Some(match t {
        "bold" | "italic" | "underline" | "strike" | "code" | "subscript" | "superscript" => t.to_string(),
        "textColor" => format!("fg:{}", s("color")),
        "highlight" => format!("bg:{}", if s("color").is_empty() { "yellow".into() } else { s("color") }),
        "link" => format!("link:{}", s("href")),
        "comment" => format!("comment:{}", s("threadId")),
        _ => return None,
    })
}

/// 标签名 → 标记 JSON。
pub fn tag_mark(name: &str) -> Option<Value> {
    Some(match name {
        "bold" | "italic" | "underline" | "strike" | "code" | "subscript" | "superscript" => json!({"type": name}),
        n if n.starts_with("fg:") => json!({"type": "textColor", "attrs": {"color": &n[3..]}}),
        n if n.starts_with("bg:") => json!({"type": "highlight", "attrs": {"color": &n[3..]}}),
        n if n.starts_with("link:") => json!({"type": "link", "attrs": {"href": &n[5..]}}),
        n if n.starts_with("comment:") => json!({"type": "comment", "attrs": {"threadId": &n[8..]}}),
        _ => return None,
    })
}

/// 标记的固定顺序（生成的 JSON 稳定）。
fn mark_rank(name: &str) -> usize {
    let order = ["bold", "italic", "underline", "strike", "code", "subscript", "superscript", "fg:", "bg:", "link:", "comment:"];
    order.iter().position(|o| if o.ends_with(':') { name.starts_with(o) } else { name == *o }).unwrap_or(99)
}

/// 打字时是否延续这个标记。
pub fn extends(name: &str) -> bool {
    !(name.starts_with("link:") || name.starts_with("comment:") || INTERNAL_TAGS.contains(&name) || name.starts_with("syn:"))
}

// ---------- 行内内容 → 缓冲区 ----------

/// 行内原子（提及、行内公式）：锚点与节点 JSON。
#[derive(Default)]
pub struct Atoms {
    pub list: Vec<(gtk::TextChildAnchor, Value)>,
}

impl Atoms {
    pub fn get(&self, a: &gtk::TextChildAnchor) -> Option<Value> {
        self.list.iter().find(|(x, _)| x == a).map(|(_, v)| v.clone())
    }
}

/// 把行内 JSON 写进缓冲区（清空后重写）。`make_atom` 为行内节点建控件。
pub fn fill(tv: &gtk::TextView, content: &[Value], code: bool, atoms: &mut Atoms, make_atom: &dyn Fn(&Value) -> gtk::Widget) {
    let buf = tv.buffer();
    buf.set_text("");
    atoms.list.clear();
    for n in content {
        let t = n.get("type").and_then(Value::as_str).unwrap_or("");
        match t {
            "text" => {
                let s = n.get("text").and_then(Value::as_str).unwrap_or("");
                let tags: Vec<gtk::TextTag> = if code { vec![] } else { n.get("marks").and_then(Value::as_array).map(|a| a.iter().filter_map(mark_tag).map(|nm| tag(&buf, &nm)).collect()).unwrap_or_default() };
                let mut end = buf.end_iter();
                let refs: Vec<&gtk::TextTag> = tags.iter().collect();
                buf.insert_with_tags(&mut end, s, &refs);
            }
            "hardBreak" => {
                let mut end = buf.end_iter();
                buf.insert(&mut end, "\n");
            }
            _ => {
                let mut end = buf.end_iter();
                let a = buf.create_child_anchor(&mut end);
                tv.add_child_at_anchor(&make_atom(n), &a);
                atoms.list.push((a, n.clone()));
            }
        }
    }
    buf.place_cursor(&buf.start_iter());
}

// ---------- 缓冲区 → 行内内容 ----------

/// 从缓冲区生成行内 JSON（代码块只有一个 text 节点，不带标记）。
pub fn read(buf: &gtk::TextBuffer, code: bool, atoms: &Atoms) -> Vec<Value> {
    let mut out: Vec<Value> = Vec::new();
    if code {
        let s = buf.text(&buf.start_iter(), &buf.end_iter(), false).to_string();
        if !s.is_empty() {
            out.push(json!({"type": "text", "text": s}));
        }
        return out;
    }
    let mut it = buf.start_iter();
    let end = buf.end_iter();
    while it.offset() < end.offset() {
        let mut next = it.clone();
        if !next.forward_to_tag_toggle(None::<&gtk::TextTag>) || next.offset() > end.offset() {
            next = end.clone();
        }
        if next.offset() <= it.offset() {
            next = it.clone();
            next.forward_char();
        }
        let mut names: Vec<String> = it.tags().iter().filter_map(|t| t.name().map(|n| n.to_string())).filter(|n| tag_mark(n).is_some()).collect();
        names.sort_by_key(|n| mark_rank(n));
        let marks: Vec<Value> = names.iter().filter_map(|n| tag_mark(n)).collect();
        // 段内再按换行与锚点切开
        let mut run = String::new();
        let mut cur = it.clone();
        while cur.offset() < next.offset() {
            let ch = cur.char();
            if ch == '\u{FFFC}' {
                flush(&mut out, &mut run, &marks);
                if let Some(a) = cur.child_anchor() {
                    if let Some(v) = atoms.get(&a) {
                        out.push(v);
                    }
                }
            } else if ch == '\n' {
                flush(&mut out, &mut run, &marks);
                out.push(json!({"type": "hardBreak"}));
            } else {
                run.push(ch);
            }
            cur.forward_char();
        }
        flush(&mut out, &mut run, &marks);
        it = next;
    }
    // 相邻同标记的文字合并
    let mut merged: Vec<Value> = Vec::new();
    for n in out {
        if let (Some(last), true) = (merged.last_mut(), n.get("type").and_then(Value::as_str) == Some("text")) {
            if last.get("type").and_then(Value::as_str) == Some("text") && last.get("marks") == n.get("marks") {
                let s = format!("{}{}", last["text"].as_str().unwrap_or(""), n["text"].as_str().unwrap_or(""));
                last["text"] = json!(s);
                continue;
            }
        }
        merged.push(n);
    }
    merged
}

fn flush(out: &mut Vec<Value>, run: &mut String, marks: &[Value]) {
    if run.is_empty() {
        return;
    }
    let mut n = json!({"type": "text", "text": std::mem::take(run)});
    if !marks.is_empty() {
        n["marks"] = json!(marks);
    }
    out.push(n);
}

// ---------- 偏移 ----------

/// 缓冲区全文（锚点是 U+FFFC）。
pub fn slice(buf: &gtk::TextBuffer) -> String {
    buf.slice(&buf.start_iter(), &buf.end_iter(), true).to_string()
}

/// 字符偏移 → UTF-16。
pub fn to_u16(buf: &gtk::TextBuffer, chars: i32) -> usize {
    crate::core::utf16::char_to_u16(&slice(buf), chars.max(0) as usize)
}

/// UTF-16 → 字符偏移。
pub fn from_u16(buf: &gtk::TextBuffer, units: usize) -> i32 {
    crate::core::utf16::u16_to_char(&slice(buf), units) as i32
}

/// 光标与选区（字符偏移）：(anchor, head)。
pub fn selection(buf: &gtk::TextBuffer) -> (i32, i32) {
    let ins = buf.iter_at_mark(&buf.get_insert()).offset();
    let sb = buf.iter_at_mark(&buf.selection_bound()).offset();
    (sb, ins)
}

// ---------- 标签胶囊 ----------

/// 重新标出 `#标签`（规则同 Obsidian：# 前是行首或空白，后接非空白、非标点开头，可含 / - _ 与中日韩文字，纯数字不算）。
pub fn mark_hashtags(buf: &gtk::TextBuffer) {
    let t = tag(buf, "hashtag");
    buf.remove_tag(&t, &buf.start_iter(), &buf.end_iter());
    let s: Vec<char> = slice(buf).chars().collect();
    let mut i = 0;
    while i < s.len() {
        if s[i] == '#' && (i == 0 || s[i - 1].is_whitespace()) {
            let mut j = i + 1;
            while j < s.len() && (s[j].is_alphanumeric() || matches!(s[j], '/' | '-' | '_') || is_cjk(s[j])) {
                j += 1;
            }
            let body: String = s[i + 1..j].iter().collect();
            if j > i + 1 && !body.chars().all(|c| c.is_ascii_digit()) && !matches!(s[i + 1], '/' | '-' | '_') {
                buf.apply_tag(&t, &buf.iter_at_offset(i as i32), &buf.iter_at_offset(j as i32));
            }
            i = j;
        } else {
            i += 1;
        }
    }
}

fn is_cjk(c: char) -> bool {
    matches!(c as u32, 0x3040..=0x30FF | 0x3400..=0x4DBF | 0x4E00..=0x9FFF | 0xAC00..=0xD7AF | 0xF900..=0xFAFF)
}

/// 光标处的 `#标签` 文字（点击打开标签搜索）。
pub fn hashtag_at(buf: &gtk::TextBuffer, it: &gtk::TextIter) -> Option<String> {
    let t = buf.tag_table().lookup("hashtag")?;
    if !it.has_tag(&t) {
        return None;
    }
    let mut s = it.clone();
    if !s.starts_tag(Some(&t)) {
        s.backward_to_tag_toggle(Some(&t));
    }
    let mut e = it.clone();
    e.forward_to_tag_toggle(Some(&t));
    Some(buf.text(&s, &e, false).to_string())
}

/// 光标处的链接地址。
pub fn link_at(it: &gtk::TextIter) -> Option<String> {
    it.tags().iter().filter_map(|t| t.name()).find_map(|n| n.strip_prefix("link:").map(String::from))
}

/// 光标处的批注线程。
pub fn comment_at(it: &gtk::TextIter) -> Option<String> {
    it.tags().iter().filter_map(|t| t.name()).find_map(|n| n.strip_prefix("comment:").map(String::from))
}
