//! Markdown 原生渲染（智能体回复、历史预览等只读场景）。
//!
//! Markdown 转换只在核心做一份：`md.parse {text}` → 块 JSON（ProseMirror 节点，spec §5.2），这里把块 JSON 用原生控件拼出来：
//! 段落与标题是带 Pango 标记的 GtkLabel（文字全部转义；`lemon://page/<id>` 链接在主窗口打开页面，Ctrl 点击新标签；
//! 外部链接只允许 http / https / mailto，用系统浏览器打开），列表、引用、标注框、折叠块、分栏、表格是嵌套的盒子与网格，
//! 代码块是只读 GtkTextView（按核心 `code.tokens` 着色，没有就纯等宽）。核心解析失败时原样显示文字。
//!
//! 接口：
//! - `MarkdownView::new()` + `set_text(text, streaming)`：可反复设置（流式输出），同样的文本不重复解析，
//!   只重建从第一个变化的顶层块开始的部分，前面的控件保留；
//! - `render(md)`：一次性渲染一段 Markdown，返回控件（解析完成后自动填充）；
//! - `render_blocks(&[块 JSON])`：直接渲染块 JSON（历史版本预览等已有块数据的场景）。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib, pango};
use serde_json::{json, Value};

use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{palette, tr, utf16};
use crate::widgets::util;

pub struct MarkdownView {
    pub root: gtk::Box,
    text: RefCell<String>,
    blocks: RefCell<Vec<Value>>,
    seq: Cell<u64>,
    /// 流式输出时合并解析请求（每 120 ms 最多一次）
    timer: RefCell<Option<glib::SourceId>>,
    pending: RefCell<Option<String>>,
}

impl MarkdownView {
    pub fn new() -> Rc<Self> {
        let root = util::vbox(6);
        root.set_hexpand(true);
        Rc::new(MarkdownView { root, text: RefCell::new(String::new()), blocks: RefCell::new(Vec::new()), seq: Cell::new(0), timer: RefCell::new(None), pending: RefCell::new(None) })
    }

    /// 设置正文。`streaming` 为真时合并频繁的更新（最多每 120 ms 解析一次）。
    pub fn set_text(self: &Rc<Self>, text: &str, streaming: bool) {
        if *self.text.borrow() == text {
            return;
        }
        self.text.replace(text.to_string());
        if !streaming {
            if let Some(t) = self.timer.borrow_mut().take() {
                t.remove();
            }
            self.parse(text.to_string());
            return;
        }
        self.pending.replace(Some(text.to_string()));
        if self.timer.borrow().is_some() {
            return;
        }
        let me = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(120), move || {
            if let Some(me) = me.upgrade() {
                me.timer.replace(None);
                if let Some(t) = me.pending.borrow_mut().take() {
                    me.parse(t);
                }
            }
        });
        self.timer.replace(Some(id));
    }

    fn parse(self: &Rc<Self>, text: String) {
        let seq = self.seq.get() + 1;
        self.seq.set(seq);
        let me = Rc::downgrade(self);
        glib::spawn_future_local(async move {
            let r = call("md.parse", json!({"text": text})).await;
            let Some(me) = me.upgrade() else { return };
            if me.seq.get() != seq {
                return;
            }
            let blocks = match r {
                Ok(v) => v.get("blocks").and_then(Value::as_array).cloned().unwrap_or_default(),
                // 核心不可用：按段落原样显示
                Err(_) => text.split("\n\n").map(|p| json!({"type": "paragraph", "content": [{"type": "text", "text": p}]})).collect(),
            };
            me.set_blocks(blocks);
        });
    }

    /// 清空（取消进行中的解析）。
    pub fn clear(&self) {
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
        self.pending.replace(None);
        self.seq.set(self.seq.get() + 1);
        self.text.replace(String::new());
        self.set_blocks(Vec::new());
    }

    /// 只重建从第一个不同的顶层块开始的部分。
    pub fn set_blocks(&self, blocks: Vec<Value>) {
        let old = self.blocks.borrow().clone();
        let mut same = 0;
        while same < old.len() && same < blocks.len() && old[same] == blocks[same] {
            same += 1;
        }
        let mut i = 0;
        let mut child = self.root.first_child();
        while let Some(c) = child {
            child = c.next_sibling();
            if i >= same {
                self.root.remove(&c);
            }
            i += 1;
        }
        for b in &blocks[same..] {
            self.root.append(&block(b));
        }
        self.blocks.replace(blocks);
    }
}

impl Drop for MarkdownView {
    fn drop(&mut self) {
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
    }
}

/// 一次性渲染一段 Markdown（解析完成后填充返回的盒子）。
pub fn render(md: &str) -> gtk::Widget {
    let v = MarkdownView::new();
    let root = v.root.clone();
    let text = md.to_string();
    // 解析期间由这个 future 持有视图，完成后释放（控件只留在返回的盒子里）
    glib::spawn_future_local(async move {
        let r = call("md.parse", json!({"text": text})).await;
        let blocks = match r {
            Ok(x) => x.get("blocks").and_then(Value::as_array).cloned().unwrap_or_default(),
            Err(_) => vec![json!({"type": "paragraph", "content": [{"type": "text", "text": text}]})],
        };
        v.set_blocks(blocks);
    });
    root.upcast()
}

/// 直接渲染块 JSON。
pub fn render_blocks(blocks: &[Value]) -> gtk::Box {
    let bx = util::vbox(6);
    bx.set_hexpand(true);
    for b in blocks {
        bx.append(&block(b));
    }
    bx
}

// ---------- 块 ----------

fn esc(s: &str) -> String {
    glib::markup_escape_text(s).to_string()
}

fn attr<'a>(n: &'a Value, k: &str) -> &'a Value {
    n.get("attrs").and_then(|a| a.get(k)).unwrap_or(&Value::Null)
}

fn attr_s(n: &Value, k: &str) -> String {
    match attr(n, k) {
        Value::String(s) => s.clone(),
        Value::Number(x) => x.to_string(),
        _ => String::new(),
    }
}

fn kids(n: &Value) -> &[Value] {
    n.get("content").and_then(Value::as_array).map(|a| a.as_slice()).unwrap_or(&[])
}

/// 节点里的纯文字（未知节点的兜底、复制）。
pub fn plain_text(n: &Value) -> String {
    let mut s = n.get("text").and_then(Value::as_str).unwrap_or("").to_string();
    for k in kids(n) {
        let t = plain_text(k);
        if !t.is_empty() {
            if !s.is_empty() && k.get("text").is_none() {
                s.push('\n');
            }
            s.push_str(&t);
        }
    }
    s
}

fn hex(c: &gdk::RGBA) -> String {
    format!("#{:02x}{:02x}{:02x}{:02x}", (c.red() * 255.0).round() as u8, (c.green() * 255.0).round() as u8, (c.blue() * 255.0).round() as u8, (c.alpha() * 255.0).round() as u8)
}

fn page_title(id: &str) -> String {
    ctx().page(id).map(|p| if p.title.is_empty() { tr("common.untitled") } else { p.title }).unwrap_or_else(|| tr("common.untitled"))
}

/// 行内内容 → Pango 标记。
pub fn inline_markup(inl: &[Value]) -> String {
    let mut out = String::new();
    for n in inl {
        let t = n.get("type").and_then(Value::as_str).unwrap_or("");
        match t {
            "text" => {
                let mut s = esc(n.get("text").and_then(Value::as_str).unwrap_or(""));
                for m in n.get("marks").and_then(Value::as_array).into_iter().flatten() {
                    let mt = m.get("type").and_then(Value::as_str).unwrap_or("");
                    let ma = m.get("attrs").cloned().unwrap_or(Value::Null);
                    let ms = |k: &str| ma.get(k).and_then(Value::as_str).unwrap_or("").to_string();
                    s = match mt {
                        "bold" => format!("<b>{s}</b>"),
                        "italic" => format!("<i>{s}</i>"),
                        "underline" => format!("<u>{s}</u>"),
                        "strike" => format!("<s>{s}</s>"),
                        "subscript" => format!("<sub>{s}</sub>"),
                        "superscript" => format!("<sup>{s}</sup>"),
                        "code" => {
                            let bg = hex(&palette::color("code-bg"));
                            let fg = hex(&palette::color("code-text"));
                            format!("<span font_family=\"monospace\" background=\"{bg}\" foreground=\"{fg}\">{s}</span>")
                        }
                        "textColor" => match palette::named(&ms("color")) {
                            Some(c) => format!("<span foreground=\"{}\">{s}</span>", hex(&c)),
                            None => s,
                        },
                        "highlight" => match palette::highlight(&ms("color")) {
                            Some(c) => format!("<span background=\"{}\">{s}</span>", hex(&c)),
                            None => s,
                        },
                        "link" => {
                            let href = ms("href");
                            if safe_href(&href) {
                                format!("<a href=\"{}\">{s}</a>", esc(&href))
                            } else {
                                s
                            }
                        }
                        _ => s,
                    };
                }
                out.push_str(&s);
            }
            "hardBreak" => out.push('\n'),
            "mention" => {
                let kind = attr_s(n, "kind");
                let id = attr_s(n, "id");
                match kind.as_str() {
                    "page" => out.push_str(&format!("<a href=\"lemon://page/{}\">{}</a>", esc(&id), esc(&page_title(&id)))),
                    "date" => {
                        let d = attr_s(n, "date");
                        let e = attr_s(n, "endDate");
                        out.push_str(&esc(&if e.is_empty() { format!("@{d}") } else { format!("@{d} → {e}") }));
                    }
                    _ => {
                        let label = attr_s(n, "label");
                        out.push_str(&esc(&format!("@{}", if label.is_empty() { id } else { label })));
                    }
                }
            }
            "mathInline" => out.push_str(&format!("<span font_family=\"monospace\">{}</span>", esc(&attr_s(n, "latex")))),
            _ => out.push_str(&esc(&plain_text(n))),
        }
    }
    out
}

fn safe_href(h: &str) -> bool {
    let l = h.trim().to_ascii_lowercase();
    l.starts_with("http://") || l.starts_with("https://") || l.starts_with("mailto:") || l.starts_with("lemon://page/")
}

/// 链接点击：站内页面在主窗口打开，外部链接用系统浏览器。
fn on_link(w: &impl IsA<gtk::Widget>, uri: &str) {
    if let Some(rest) = uri.strip_prefix("lemon://page/") {
        let id: String = rest.split(['#', '?', '/']).next().unwrap_or("").to_string();
        if let Some(m) = crate::app::main() {
            m.workbench.open_link(&id, false);
        }
        return;
    }
    util::open_uri(util::root_window(w).as_ref(), uri);
}

fn para(markup: &str) -> gtk::Label {
    let l = gtk::Label::new(None);
    l.set_markup(markup);
    l.set_wrap(true);
    l.set_wrap_mode(pango::WrapMode::WordChar);
    l.set_xalign(0.0);
    l.set_selectable(true);
    l.set_can_focus(false);
    l.set_hexpand(true);
    l.connect_activate_link(|l, uri| {
        on_link(l, uri);
        glib::Propagation::Stop
    });
    l
}

fn children_box(n: &Value, spacing: i32) -> gtk::Box {
    let bx = util::vbox(spacing);
    bx.set_hexpand(true);
    for k in kids(n) {
        bx.append(&block(k));
    }
    bx
}

/// 一个块。
pub fn block(n: &Value) -> gtk::Widget {
    let t = n.get("type").and_then(Value::as_str).unwrap_or("");
    match t {
        "paragraph" => {
            let m = inline_markup(kids(n));
            let l = para(&m);
            if let Some(c) = palette::named(&attr_s(n, "color")) {
                if attr_s(n, "color").ends_with("_background") {
                    l.set_markup(&format!("<span background=\"{}\">{}</span>", hex(&c), m));
                } else {
                    l.set_markup(&format!("<span foreground=\"{}\">{}</span>", hex(&c), m));
                }
            }
            l.upcast()
        }
        "heading" => {
            let level = attr(n, "level").as_i64().unwrap_or(1);
            let size = match level {
                1 => "x-large",
                2 => "large",
                _ => "medium",
            };
            let l = para(&format!("<span size=\"{size}\" weight=\"bold\">{}</span>", inline_markup(kids(n))));
            l.set_margin_top(if level <= 2 { 6 } else { 2 });
            l.upcast()
        }
        "bulletList" | "orderedList" | "taskList" => {
            let list = util::vbox(3);
            let start = attr(n, "start").as_i64().unwrap_or(1);
            for (i, item) in kids(n).iter().enumerate() {
                let row = util::hbox(6);
                if t == "taskList" {
                    let cb = gtk::CheckButton::new();
                    cb.set_active(attr(item, "checked").as_bool().unwrap_or(false));
                    cb.set_sensitive(false);
                    cb.set_valign(gtk::Align::Start);
                    row.append(&cb);
                } else {
                    let mark = if t == "orderedList" { format!("{}.", start + i as i64) } else { "•".to_string() };
                    let l = gtk::Label::new(Some(&mark));
                    l.set_valign(gtk::Align::Start);
                    l.set_width_chars(if t == "orderedList" { 3 } else { 2 });
                    l.set_xalign(1.0);
                    row.append(&l);
                }
                row.append(&children_box(item, 3));
                list.append(&row);
            }
            list.upcast()
        }
        "listItem" | "taskItem" | "column" | "toggleBody" => children_box(n, 3).upcast(),
        "blockquote" => {
            let q = children_box(n, 4);
            q.add_css_class("ln-md-quote");
            q.upcast()
        }
        "callout" => {
            let h = util::hbox(10);
            h.add_css_class("ln-callout");
            let icon = attr_s(n, "icon");
            h.append(&crate::widgets::pageicon::icon_widget(if icon.is_empty() { "icon:info" } else { &icon }, 18));
            h.append(&children_box(n, 4));
            h.upcast()
        }
        "toggle" => {
            let title = kids(n).iter().find(|k| k.get("type").and_then(Value::as_str) == Some("toggleTitle")).map(|k| inline_markup(kids(k))).unwrap_or_default();
            let ex = gtk::Expander::new(None);
            let l = gtk::Label::new(None);
            l.set_markup(&title);
            l.set_xalign(0.0);
            ex.set_label_widget(Some(&l));
            ex.set_expanded(attr(n, "open").as_bool().unwrap_or(false));
            let body = util::vbox(3);
            for k in kids(n).iter().filter(|k| k.get("type").and_then(Value::as_str) == Some("toggleBody")) {
                body.append(&block(k));
            }
            body.set_margin_start(18);
            ex.set_child(Some(&body));
            ex.upcast()
        }
        "codeBlock" => code_block(&plain_text(n), &attr_s(n, "language")).upcast(),
        "mermaid" | "graphviz" => code_block(&attr_s(n, "code"), if t == "mermaid" { "mermaid" } else { "dot" }).upcast(),
        "mathBlock" => code_block(&attr_s(n, "latex"), "latex").upcast(),
        "chart" => code_block(&serde_json::to_string_pretty(attr(n, "data")).unwrap_or_default(), "json").upcast(),
        "horizontalRule" => {
            let s = gtk::Separator::new(gtk::Orientation::Horizontal);
            s.set_margin_top(6);
            s.set_margin_bottom(6);
            s.upcast()
        }
        "table" => table(n).upcast(),
        "columns" => {
            let h = util::hbox(20);
            h.set_homogeneous(true);
            for c in kids(n) {
                h.append(&block(c));
            }
            h.upcast()
        }
        "image" => image(n),
        "childPage" | "linkToPage" | "childDatabase" => {
            let id = attr_s(n, "pageId");
            para(&format!("<a href=\"lemon://page/{}\">{}</a>", esc(&id), esc(&page_title(&id)))).upcast()
        }
        "bookmark" | "embed" => {
            let url = attr_s(n, "url");
            para(&format!("<a href=\"{}\">{}</a>", esc(&url), esc(&url))).upcast()
        }
        "syncedBlock" => children_box(n, 4).upcast(),
        _ => {
            let s = plain_text(n);
            para(&esc(&s)).upcast()
        }
    }
}

fn image(n: &Value) -> gtk::Widget {
    let src = attr_s(n, "src");
    let alt = attr_s(n, "alt");
    if crate::widgets::image::file_id(&src).is_none() {
        return para(&format!("<a href=\"{}\">{}</a>", esc(&src), esc(if alt.is_empty() { &src } else { &alt }))).upcast();
    }
    let pic = gtk::Picture::new();
    pic.set_can_shrink(true);
    pic.set_halign(gtk::Align::Start);
    pic.set_size_request(-1, 120);
    let ws = ctx().active();
    let pw = pic.downgrade();
    glib::spawn_future_local(async move {
        let scale = pw.upgrade().map(|p| p.scale_factor()).unwrap_or(1);
        if let Some(t) = crate::widgets::image::load(&ws, &src, 560, scale, "markdown").await {
            if let Some(p) = pw.upgrade() {
                let h = (t.height() as f64 * 560.0 / t.width().max(1) as f64).min(420.0) as i32;
                p.set_size_request(-1, h.max(24));
                p.set_paintable(Some(&t));
            }
        }
    });
    pic.upcast()
}

fn table(n: &Value) -> gtk::ScrolledWindow {
    let grid = gtk::Grid::new();
    for (r, row) in kids(n).iter().enumerate() {
        for (c, cell) in kids(row).iter().enumerate() {
            let head = cell.get("type").and_then(Value::as_str) == Some("tableHeader");
            let inner = children_box(cell, 2);
            inner.add_css_class("ln-table-cell");
            if head {
                inner.add_css_class("header");
            }
            grid.attach(&inner, c as i32, r as i32, 1, 1);
        }
    }
    let sw = gtk::ScrolledWindow::new();
    sw.set_child(Some(&grid));
    sw.set_vscrollbar_policy(gtk::PolicyType::Never);
    sw.set_propagate_natural_height(true);
    sw.set_propagate_natural_width(true);
    sw.set_hexpand(false);
    sw.set_halign(gtk::Align::Start);
    sw
}

/// 只读代码块：语言 + 复制按钮 + 等宽文字（核心 `code.tokens` 着色，偏移是 UTF-16）。
pub fn code_block(text: &str, lang: &str) -> gtk::Box {
    let text = text.trim_end_matches('\n').to_string();
    let frame = util::vbox(0);
    frame.add_css_class("ln-codeblock");
    let head = util::hbox(4);
    let ll = gtk::Label::new(Some(lang));
    ll.add_css_class("ln-codeblock-bar");
    ll.set_xalign(0.0);
    ll.set_hexpand(true);
    head.append(&ll);
    let copy = util::icon_button("copy", &tr("common.copy"));
    copy.add_css_class("ln-mini-btn");
    {
        let text = text.clone();
        copy.connect_clicked(move |_| {
            util::copy_text(&text);
            util::toast_info(&tr("common.copied"));
        });
    }
    head.append(&copy);
    frame.append(&head);
    let tv = gtk::TextView::new();
    tv.add_css_class("ln-text");
    tv.add_css_class("code");
    tv.set_editable(false);
    tv.set_cursor_visible(false);
    tv.set_monospace(true);
    tv.set_wrap_mode(gtk::WrapMode::None);
    let buf = tv.buffer();
    buf.set_text(&text);
    let sw = gtk::ScrolledWindow::new();
    sw.set_child(Some(&tv));
    sw.set_vscrollbar_policy(gtk::PolicyType::Never);
    sw.set_hscrollbar_policy(gtk::PolicyType::Automatic);
    sw.set_propagate_natural_height(true);
    frame.append(&sw);
    if !lang.is_empty() && !text.is_empty() {
        let bw = buf.downgrade();
        let lang = lang.to_string();
        glib::spawn_future_local(async move {
            let Ok(r) = call("code.tokens", json!({"lang": lang, "text": text})).await else { return };
            let Some(buf) = bw.upgrade() else { return };
            apply_tokens(&buf, &text, r.get("tokens").unwrap_or(&r));
        });
    }
    frame
}

/// 把 `[[开始, 长度, 类别]]`（UTF-16）着色到缓冲区上。
pub fn apply_tokens(buf: &gtk::TextBuffer, text: &str, tokens: &Value) {
    let table = buf.tag_table();
    let total = buf.char_count();
    let mut tags: std::collections::HashMap<String, gtk::TextTag> = std::collections::HashMap::new();
    for tk in tokens.as_array().into_iter().flatten() {
        let Some(a) = tk.as_array() else { continue };
        let s = a.first().and_then(Value::as_u64).unwrap_or(0) as usize;
        let l = a.get(1).and_then(Value::as_u64).unwrap_or(0) as usize;
        let kind = a.get(2).and_then(Value::as_str).unwrap_or("");
        let Some(c) = palette::try_color(&format!("syntax.{kind}")) else { continue };
        let tag = tags
            .entry(kind.to_string())
            .or_insert_with(|| {
                let t = gtk::TextTag::new(None);
                t.set_foreground_rgba(Some(&c));
                if kind == "comment" {
                    t.set_style(pango::Style::Italic);
                }
                table.add(&t);
                t
            })
            .clone();
        let cs = utf16::u16_to_char(text, s) as i32;
        let ce = (utf16::u16_to_char(text, s + l) as i32).min(total);
        if cs < ce {
            buf.apply_tag(&tag, &buf.iter_at_offset(cs), &buf.iter_at_offset(ce));
        }
    }
}
