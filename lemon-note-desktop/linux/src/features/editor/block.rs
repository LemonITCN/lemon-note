//! 顶层块 → 原生控件（spec §5.2 全部节点）。文本块（段落、标题、代码块、折叠标题）各是一个 `LnTextView` 叶子，
//! 按文档先序编号（= edit.apply 的 leaf，§11.1）；原子块用块内子节点路径 `path` 定位。
//!
//! 控件只负责显示与把用户操作交给编辑器（`Act`）；所有结构改动都由编辑器经 `edit.apply` 完成。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use super::text::{self, Atoms, LnTextView};
use crate::core::ctx::ctx;
use crate::core::rescount::Tracker;
use crate::core::{api, icons, palette, tr};
use crate::widgets::{pageicon, util};

/// 块里的用户操作，交给编辑器执行。
pub enum Act {
    /// 改节点属性（`edit.apply set_attrs`，节点选区 path）
    SetAttrs(Vec<usize>, Value),
    /// 勾选待办（叶子编号）
    ToggleTask(usize),
    /// 展开 / 收起折叠块（标题叶子编号）
    ToggleOpen(usize),
    /// 选中原子块
    SelectNode(Vec<usize>),
    /// 选文件上传后写回节点（accept：image / video / audio / file）
    Upload(Vec<usize>, String),
    /// 打开页面（Ctrl 新标签）
    OpenPage(String, bool),
}

pub type ActFn = Rc<dyn Fn(Act)>;

/// 一个文本叶子。
pub struct Leaf {
    pub path: Vec<usize>,
    pub kind: String,
    pub tv: LnTextView,
    pub code: bool,
    pub atoms: RefCell<Atoms>,
}

/// 一个顶层块的控件。
pub struct BlockView {
    pub id: String,
    /// 整行：左侧把手区 + 内容
    pub root: gtk::Box,
    pub gutter: gtk::Box,
    pub content: gtk::Box,
    pub leaves: Vec<Rc<Leaf>>,
    /// 原子节点（路径 → 控件），节点选区高亮用
    pub atoms: Vec<(Vec<usize>, gtk::Widget)>,
    _t: Tracker,
}

impl Drop for BlockView {
    fn drop(&mut self) {
        // 内嵌数据库视图的订阅随控件释放；这里显式通知一下
        for (_, w) in &self.atoms {
            if w.widget_name() == "ln-db-embed" {
                crate::features::database::dispose(w);
            }
        }
    }
}

pub struct Ctx<'a> {
    pub ws: &'a str,
    pub page: &'a str,
    pub editable: bool,
    pub act: ActFn,
    pub leaves: Vec<Rc<Leaf>>,
    pub atoms: Vec<(Vec<usize>, gtk::Widget)>,
    pub list_depth: usize,
    pub small: bool,
}

fn attrs(n: &Value) -> Value {
    n.get("attrs").cloned().unwrap_or(Value::Null)
}

fn kids(n: &Value) -> &[Value] {
    api::arr(n, "content")
}

/// 建一个顶层块的控件。
pub fn build(ws: &str, page: &str, node: &Value, editable: bool, small: bool, act: ActFn) -> BlockView {
    let mut c = Ctx { ws, page, editable, act, leaves: Vec::new(), atoms: Vec::new(), list_depth: 0, small };
    let content = util::vbox(0);
    content.set_hexpand(true);
    let w = node_widget(&mut c, node, vec![]);
    content.append(&w);
    let root = util::hbox(0);
    root.add_css_class("ln-block");
    let gutter = util::hbox(0);
    gutter.set_size_request(48, -1);
    gutter.set_valign(gtk::Align::Start);
    gutter.set_halign(gtk::Align::End);
    gutter.set_opacity(0.0);
    root.append(&gutter);
    root.append(&content);
    BlockView { id: api::s(&attrs(node), "id").to_string(), root, gutter, content, leaves: c.leaves, atoms: c.atoms, _t: Tracker::new("block_view") }
}

/// 估算高度（虚拟化时未建控件的块用）。
pub fn estimate(node: &Value) -> i32 {
    let t = api::s(node, "type");
    let chars = plain(node).chars().count() as i32;
    let lines = (chars * 9 / 640).max(1);
    match t {
        "heading" => 44 + (lines - 1) * 30,
        "paragraph" => 26 * lines + 8,
        "codeBlock" => 24 * plain(node).lines().count().max(1) as i32 + 40,
        "image" | "video" => 320,
        "mermaid" | "graphviz" | "chart" | "mindmap" | "whiteboard" => 300,
        "mathBlock" => 80,
        "childDatabase" => 320,
        "table" => kids(node).len() as i32 * 38 + 10,
        "bulletList" | "orderedList" | "taskList" => kids(node).iter().map(|k| 28 + (plain(k).chars().count() as i32 * 9 / 640) * 26).sum::<i32>() + 4,
        "horizontalRule" => 30,
        _ => 30 + lines * 26,
    }
}

/// 节点的纯文字（估算、查找、目录用）。
pub fn plain(n: &Value) -> String {
    match api::s(n, "type") {
        "text" => api::s(n, "text").to_string(),
        "hardBreak" => "\n".into(),
        "mention" => {
            let a = attrs(n);
            api::s(&a, "label").to_string()
        }
        _ => {
            let mut s = String::new();
            for k in kids(n) {
                s.push_str(&plain(k));
                if !matches!(api::s(k, "type"), "text" | "hardBreak" | "mention" | "mathInline") {
                    s.push('\n');
                }
            }
            s
        }
    }
}

/// 文本块的类型。
pub fn is_textblock(t: &str) -> bool {
    matches!(t, "paragraph" | "heading" | "codeBlock" | "toggleTitle")
}

/// 按先序列出顶层块里的文本叶子路径（与 edit.apply 的 leaf 编号一致）。
pub fn leaf_paths(node: &Value) -> Vec<Vec<usize>> {
    fn walk(n: &Value, p: Vec<usize>, out: &mut Vec<Vec<usize>>) {
        if is_textblock(api::s(n, "type")) {
            out.push(p);
            return;
        }
        for (i, k) in kids(n).iter().enumerate() {
            let mut q = p.clone();
            q.push(i);
            walk(k, q, out);
        }
    }
    let mut out = Vec::new();
    walk(node, vec![], &mut out);
    out
}

pub fn node_at<'a>(n: &'a Value, path: &[usize]) -> Option<&'a Value> {
    let mut cur = n;
    for &i in path {
        cur = cur.get("content")?.get(i)?;
    }
    Some(cur)
}

pub fn node_at_mut<'a>(n: &'a mut Value, path: &[usize]) -> Option<&'a mut Value> {
    let mut cur = n;
    for &i in path {
        cur = cur.get_mut("content")?.get_mut(i)?;
    }
    Some(cur)
}

fn child(p: &[usize], i: usize) -> Vec<usize> {
    let mut v = p.to_vec();
    v.push(i);
    v
}

fn color_css(w: &impl IsA<gtk::Widget>, color: &str) {
    if color.is_empty() {
        return;
    }
    let css = gtk::CssProvider::new();
    let rule = if let Some(base) = color.strip_suffix("_background") {
        palette::try_color(&format!("cb-{base}")).map(|c| format!("* {{ background: {}; border-radius: 4px; }}", palette::to_css(&c)))
    } else {
        palette::try_color(&format!("c-{color}")).map(|c| format!("* {{ color: {}; }} text {{ color: {}; }}", palette::to_css(&c), palette::to_css(&c)))
    };
    if let Some(r) = rule {
        css.load_from_data(&r);
        #[allow(deprecated)]
        w.style_context().add_provider(&css, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION + 1);
    }
}

fn node_widget(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let t = api::s(n, "type").to_string();
    let a = attrs(n);
    match t.as_str() {
        "paragraph" | "heading" | "codeBlock" | "toggleTitle" => leaf(c, n, path),
        "bulletList" | "orderedList" | "taskList" => list(c, n, path),
        "blockquote" => {
            let bx = util::vbox(2);
            bx.add_css_class("ln-quote");
            for (i, k) in kids(n).iter().enumerate() {
                bx.append(&node_widget(c, k, child(&path, i)));
            }
            color_css(&bx, api::s(&a, "color"));
            bx.upcast()
        }
        "callout" => callout(c, n, path),
        "toggle" => toggle(c, n, path),
        "toggleBody" | "column" | "listItem" | "taskItem" | "syncedBlock" | "tableRow" | "tableCell" | "tableHeader" => {
            let bx = util::vbox(2);
            if t == "syncedBlock" {
                bx.add_css_class("ln-synced");
                if kids(n).is_empty() {
                    let l = util::muted(&tr("linux.editor.synced_ref"));
                    l.add_css_class("ln-small");
                    bx.append(&l);
                }
            }
            for (i, k) in kids(n).iter().enumerate() {
                bx.append(&node_widget(c, k, child(&path, i)));
            }
            bx.upcast()
        }
        "columns" => {
            let bx = util::hbox(28);
            bx.set_homogeneous(true);
            for (i, k) in kids(n).iter().enumerate() {
                let w = node_widget(c, k, child(&path, i));
                w.set_hexpand(true);
                bx.append(&w);
            }
            bx.upcast()
        }
        "table" => table(c, n, path),
        "horizontalRule" => {
            let w = util::hbox(0);
            w.add_css_class("ln-hr");
            atom(c, w.upcast(), path)
        }
        "image" => image(c, n, path),
        "fileBlock" | "video" | "audio" => file_block(c, n, path),
        "bookmark" | "embed" => bookmark(c, n, path),
        "mathBlock" | "mermaid" | "graphviz" | "chart" | "mindmap" | "whiteboard" => {
            let act = c.act.clone();
            let p = path.clone();
            let w = crate::features::heavy::block_widget(c.ws, c.page, n, c.editable, Rc::new(move |new_attrs: Value| act(Act::SetAttrs(p.clone(), new_attrs))));
            atom(c, w, path)
        }
        "childPage" | "linkToPage" => {
            let pid = api::s(&a, "pageId").to_string();
            let w = page_ref(&pid, t == "linkToPage", c.ws, c.act.clone());
            atom(c, w, path)
        }
        "childDatabase" => {
            let pid = api::s(&a, "pageId").to_string();
            let w = if pid.is_empty() { util::muted(&tr("share.noAccessOrDeleted")).upcast() } else { crate::features::database::database_view_with(c.ws, &pid, api::s(&a, "viewId"), c.editable, false) };
            w.set_widget_name("ln-db-embed");
            atom(c, w, path)
        }
        "tableOfContents" => {
            let bx = util::vbox(0);
            bx.set_widget_name("ln-toc");
            atom(c, bx.upcast(), path)
        }
        "breadcrumb" => {
            let bx = util::hbox(4);
            bx.set_widget_name("ln-breadcrumb");
            let mut cur = ctx().page(c.page);
            let mut crumbs = Vec::new();
            while let Some(p) = cur {
                crumbs.insert(0, p.clone());
                cur = p.parent_id.as_ref().and_then(|x| ctx().page(x));
                if crumbs.len() > 20 {
                    break;
                }
            }
            for (i, p) in crumbs.iter().enumerate() {
                if i > 0 {
                    bx.append(&util::muted("/"));
                }
                let b = gtk::Button::new();
                b.add_css_class("ln-crumb");
                let h = util::hbox(4);
                h.append(&pageicon::icon_widget_kind(p.icon(), &p.kind, 15));
                h.append(&gtk::Label::new(Some(if p.title.is_empty() { tr("common.untitled") } else { p.title.clone() }.as_str())));
                b.set_child(Some(&h));
                let act = c.act.clone();
                let id = p.id.clone();
                b.connect_clicked(move |_| act(Act::OpenPage(id.clone(), false)));
                bx.append(&b);
            }
            atom(c, bx.upcast(), path)
        }
        _ => {
            // 不认识的节点：显示类型名，保持原样
            let l = util::muted(&format!("<{t}>"));
            atom(c, l.upcast(), path)
        }
    }
}

/// 原子块：可点击选中，登记到 atoms。
fn atom(c: &mut Ctx, w: gtk::Widget, path: Vec<usize>) -> gtk::Widget {
    let frame = util::vbox(0);
    frame.add_css_class("ln-atom");
    frame.append(&w);
    let g = gtk::GestureClick::new();
    g.set_propagation_phase(gtk::PropagationPhase::Capture);
    let act = c.act.clone();
    let p = path.clone();
    g.connect_pressed(move |_, _, _, _| act(Act::SelectNode(p.clone())));
    frame.add_controller(g);
    c.atoms.push((path, frame.clone().upcast()));
    frame.upcast()
}

fn leaf(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let t = api::s(n, "type").to_string();
    let a = attrs(n);
    let tv = LnTextView::new();
    let code = t == "codeBlock";
    match t.as_str() {
        "heading" => {
            let lv = a.get("level").and_then(Value::as_i64).unwrap_or(1).clamp(1, 3);
            tv.add_css_class(&format!("h{lv}"));
            tv.set_top_margin(if lv == 1 { 14 } else { 10 });
            tv.set_placeholder(&tr(&format!("editor.h{lv}")), true);
        }
        "codeBlock" => {
            tv.add_css_class("code");
            tv.set_wrap_mode(gtk::WrapMode::Char);
            tv.set_accepts_tab(false);
        }
        "toggleTitle" => {}
        _ => {
            if c.small {
                tv.add_css_class("small");
            }
            tv.set_placeholder(&tr("page.placeholder"), false);
        }
    }
    match api::s(&a, "textAlign") {
        "center" => tv.set_justification(gtk::Justification::Center),
        "right" => tv.set_justification(gtk::Justification::Right),
        _ => {}
    }
    tv.set_editable(c.editable);
    tv.set_cursor_visible(c.editable);
    let mut atoms = Atoms::default();
    let ws = c.ws.to_string();
    let act = c.act.clone();
    text::fill(tv.upcast_ref(), kids(n), code, &mut atoms, &move |node| inline_atom(&ws, node, act.clone()));
    if !code {
        text::mark_hashtags(&tv.buffer());
    }
    let lf = Rc::new(Leaf { path: path.clone(), kind: t.clone(), tv: tv.clone(), code, atoms: RefCell::new(atoms) });
    c.leaves.push(lf);
    if code {
        let bx = util::vbox(4);
        bx.add_css_class("ln-codeblock");
        let bar = util::hbox(6);
        bar.add_css_class("ln-codeblock-bar");
        let lang = api::s(&a, "language").to_string();
        let lb = gtk::Button::with_label(if lang.is_empty() { "Plain Text" } else { &lang });
        lb.add_css_class("ln-flat");
        lb.add_css_class("ln-small");
        lb.set_sensitive(c.editable);
        let act = c.act.clone();
        let p = path.clone();
        lb.connect_clicked(move |b| {
            let act = act.clone();
            let p = p.clone();
            language_popup(b, move |l| act(Act::SetAttrs(p.clone(), json!({"language": l}))));
        });
        bar.append(&lb);
        bar.append(&util::spacer());
        let copy = util::icon_button("copy", &tr("common.copy"));
        copy.add_css_class("ln-mini-btn");
        let tvw = tv.downgrade();
        copy.connect_clicked(move |_| {
            if let Some(tv) = tvw.upgrade() {
                util::copy_text(&text::slice(&tv.buffer()));
                util::toast_info(&tr("common.copied"));
            }
        });
        bar.append(&copy);
        bx.append(&bar);
        bx.append(&tv);
        crate::features::heavy::highlight(&tv.buffer(), &lang);
        return bx.upcast();
    }
    color_css(&tv, api::s(&a, "color"));
    tv.upcast()
}

/// 行内原子：提及（页面 / 用户 / 日期）、行内公式。
fn inline_atom(ws: &str, n: &Value, act: ActFn) -> gtk::Widget {
    let a = attrs(n);
    match api::s(n, "type") {
        "mathInline" => crate::features::heavy::math_inline(api::s(&a, "latex"), 16.0),
        _ => {
            let kind = api::s(&a, "kind");
            let b = gtk::Button::new();
            b.add_css_class("ln-pageref");
            b.add_css_class("ln-mention");
            let h = util::hbox(3);
            match kind {
                "page" => {
                    let id = api::s(&a, "id").to_string();
                    let p = ctx().page(&id);
                    let title = p.as_ref().map(|p| p.title.clone()).filter(|t| !t.is_empty()).unwrap_or_else(|| {
                        let l = api::s(&a, "label");
                        if l.is_empty() {
                            tr("common.untitled")
                        } else {
                            l.to_string()
                        }
                    });
                    h.append(&pageicon::icon_widget_kind(p.as_ref().map(|p| p.icon()).unwrap_or(""), p.as_ref().map(|p| p.kind.as_str()).unwrap_or("page"), 15));
                    let l = gtk::Label::new(Some(&title));
                    h.append(&l);
                    let id2 = id.clone();
                    b.connect_clicked(move |_| {
                        let ctrl = gtk::gdk::Display::default().and_then(|d| d.default_seat()).and_then(|s| s.keyboard()).map(|k| k.modifier_state().contains(gdk::ModifierType::CONTROL_MASK)).unwrap_or(false);
                        act(Act::OpenPage(id2.clone(), ctrl));
                    });
                    // Ctrl 悬停：页面预览浮窗（§14.6）
                    super::menus::hover_preview(&b, ws, &id);
                }
                "user" => {
                    let l = gtk::Label::new(Some(&format!("@{}", if api::s(&a, "label").is_empty() { api::s(&a, "id") } else { api::s(&a, "label") })));
                    h.append(&l);
                }
                _ => {
                    h.append(&icons::image("calendar", 13));
                    let d = api::s(&a, "date");
                    let e = api::s(&a, "endDate");
                    let l = gtk::Label::new(Some(&if e.is_empty() { d.to_string() } else { format!("{d} → {e}") }));
                    h.append(&l);
                }
            }
            b.set_child(Some(&h));
            b.set_focus_on_click(false);
            b.upcast()
        }
    }
}

fn list(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let t = api::s(n, "type").to_string();
    let a = attrs(n);
    let bx = util::vbox(1);
    let start = a.get("start").and_then(Value::as_i64).unwrap_or(1);
    c.list_depth += 1;
    for (i, item) in kids(n).iter().enumerate() {
        let ip = child(&path, i);
        let row = util::hbox(6);
        let marker: gtk::Widget = match t.as_str() {
            "taskList" => {
                let cb = gtk::CheckButton::new();
                let checked = attrs(item).get("checked").and_then(Value::as_bool).unwrap_or(false);
                cb.set_active(checked);
                cb.set_sensitive(c.editable);
                cb.set_valign(gtk::Align::Start);
                cb.set_margin_top(4);
                // 勾选：这一项第一个叶子的编号
                let leaf_no = c.leaves.len();
                let act = c.act.clone();
                cb.connect_toggled(move |_| act(Act::ToggleTask(leaf_no)));
                cb.upcast()
            }
            "orderedList" => {
                let l = gtk::Label::new(Some(&format!("{}.", start + i as i64)));
                l.set_valign(gtk::Align::Start);
                l.set_margin_top(5);
                l.set_size_request(22, -1);
                l.set_xalign(1.0);
                l.upcast()
            }
            _ => {
                let glyph = ["•", "◦", "▪"][(c.list_depth - 1) % 3];
                let l = gtk::Label::new(Some(glyph));
                l.set_valign(gtk::Align::Start);
                l.set_margin_top(5);
                l.set_size_request(22, -1);
                l.upcast()
            }
        };
        row.append(&marker);
        let body = util::vbox(1);
        body.set_hexpand(true);
        let first_leaf = c.leaves.len();
        for (j, k) in kids(item).iter().enumerate() {
            body.append(&node_widget(c, k, child(&ip, j)));
        }
        if t == "taskList" && attrs(item).get("checked").and_then(Value::as_bool).unwrap_or(false) {
            if let Some(lf) = c.leaves.get(first_leaf) {
                lf.tv.add_css_class("done");
                let buf = lf.tv.buffer();
                let tg = text::tag(&buf, "done");
                buf.apply_tag(&tg, &buf.start_iter(), &buf.end_iter());
            }
        }
        row.append(&body);
        bx.append(&row);
    }
    c.list_depth -= 1;
    color_css(&bx, api::s(&a, "color"));
    bx.upcast()
}

fn callout(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let a = attrs(n);
    let bx = util::hbox(10);
    bx.add_css_class("ln-callout");
    let icon = api::s(&a, "icon").to_string();
    let ib = gtk::Button::new();
    ib.add_css_class("ln-flat");
    ib.set_valign(gtk::Align::Start);
    let iw = if icon.is_empty() { icons::image("lightbulb", 20).upcast::<gtk::Widget>() } else { callout_icon(&icon) };
    ib.set_child(Some(&iw));
    ib.set_sensitive(c.editable);
    let act = c.act.clone();
    let p = path.clone();
    ib.connect_clicked(move |b| {
        let act = act.clone();
        let p = p.clone();
        crate::widgets::iconpicker::popup(b, false, move |v| act(Act::SetAttrs(p.clone(), json!({"icon": v}))));
    });
    bx.append(&ib);
    let body = util::vbox(2);
    body.set_hexpand(true);
    for (i, k) in kids(n).iter().enumerate() {
        body.append(&node_widget(c, k, child(&path, i)));
    }
    bx.append(&body);
    let color = api::s(&a, "color");
    let color = if color.is_empty() { "gray_background" } else { color };
    let bg = if color.ends_with("_background") { color.to_string() } else { format!("{color}_background") };
    color_css(&bx, &bg);
    bx.upcast()
}

/// 标注框图标：字符（表情）或图标名（`lightbulb`、`icon:x`）。
fn callout_icon(icon: &str) -> gtk::Widget {
    if icon.chars().all(|ch| ch.is_ascii_lowercase() || ch == '-') && icons::has(icon) {
        return icons::image(icon, 20).upcast();
    }
    pageicon::icon_widget(icon, 20)
}

fn toggle(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let a = attrs(n);
    let open = a.get("open").and_then(Value::as_bool).unwrap_or(false);
    let level = a.get("level").and_then(Value::as_i64).unwrap_or(0);
    let bx = util::vbox(0);
    let head = util::hbox(2);
    let tw = gtk::Button::new();
    tw.add_css_class("ln-twisty");
    tw.set_child(Some(&icons::image(if open { "chevron-down" } else { "chevron-right" }, 14)));
    tw.set_valign(gtk::Align::Start);
    tw.set_margin_top(match level {
        1 => 14,
        2 => 10,
        3 => 7,
        _ => 4,
    });
    tw.set_focus_on_click(false);
    let title_leaf = c.leaves.len();
    let act = c.act.clone();
    tw.connect_clicked(move |_| act(Act::ToggleOpen(title_leaf)));
    head.append(&tw);
    let items = kids(n);
    if let Some(title) = items.first() {
        let w = node_widget(c, title, child(&path, 0));
        if level > 0 {
            if let Some(lf) = c.leaves.get(title_leaf) {
                lf.tv.add_css_class(&format!("h{}", level.clamp(1, 3)));
            }
        }
        head.append(&w);
    }
    bx.append(&head);
    if let Some(body) = items.get(1) {
        let w = node_widget(c, body, child(&path, 1));
        w.set_margin_start(26);
        w.set_visible(open);
        bx.append(&w);
    }
    color_css(&bx, api::s(&a, "color"));
    bx.upcast()
}

fn table(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let g = gtk::Grid::new();
    g.set_column_homogeneous(true);
    for (r, row) in kids(n).iter().enumerate() {
        let mut col = 0;
        for (ci, cell) in kids(row).iter().enumerate() {
            let ca = attrs(cell);
            let span = ca.get("colspan").and_then(Value::as_i64).unwrap_or(1).max(1) as i32;
            let rspan = ca.get("rowspan").and_then(Value::as_i64).unwrap_or(1).max(1) as i32;
            let cw = util::vbox(0);
            cw.add_css_class("ln-table-cell");
            if api::s(cell, "type") == "tableHeader" {
                cw.add_css_class("header");
            }
            let cp = child(&child(&path, r), ci);
            for (j, k) in kids(cell).iter().enumerate() {
                cw.append(&node_widget(c, k, child(&cp, j)));
            }
            g.attach(&cw, col, r as i32, span, rspan);
            col += span;
        }
    }
    let sw = gtk::ScrolledWindow::new();
    sw.set_vscrollbar_policy(gtk::PolicyType::Never);
    sw.set_propagate_natural_height(true);
    sw.set_child(Some(&g));
    sw.set_margin_top(6);
    sw.set_margin_bottom(6);
    sw.upcast()
}

fn image(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let a = attrs(n);
    let src = api::s(&a, "src").to_string();
    let bx = util::vbox(4);
    if src.is_empty() {
        let row = util::hbox(8);
        row.add_css_class("ln-card");
        util::margin(&row, 2);
        let b = util::button(Some("image"), &tr("editor.image"));
        b.add_css_class("ln-flat");
        b.set_sensitive(c.editable);
        let act = c.act.clone();
        let p = path.clone();
        b.connect_clicked(move |_| act(Act::Upload(p.clone(), "image".into())));
        row.append(&b);
        if c.editable {
            let e = util::entry("", "https://");
            e.set_hexpand(true);
            let act = c.act.clone();
            let p = path.clone();
            e.connect_activate(move |e| {
                let u = e.text().trim().to_string();
                if u.starts_with("http://") || u.starts_with("https://") {
                    act(Act::SetAttrs(p.clone(), json!({"src": u})));
                }
            });
            row.append(&e);
        }
        bx.append(&row);
        return atom(c, bx.upcast(), path);
    }
    let width = a.get("width").and_then(Value::as_i64).unwrap_or(0) as i32;
    let pic = gtk::Picture::new();
    pic.set_can_shrink(true);
    pic.set_keep_aspect_ratio(true);
    let disp_w = if width > 0 { width.min(708) } else { 708 };
    pic.set_size_request(-1, 60);
    pic.set_halign(match api::s(&a, "align") {
        "left" => gtk::Align::Start,
        "right" => gtk::Align::End,
        _ => gtk::Align::Center,
    });
    if src.starts_with("http://") || src.starts_with("https://") {
        let l = util::button(Some("globe"), &src);
        l.add_css_class("ln-flat");
        let s2 = src.clone();
        l.connect_clicked(move |b| util::open_uri(util::root_window(b).as_ref(), &s2));
        bx.append(&l);
    } else {
        let (ws, page) = (c.ws.to_string(), c.page.to_string());
        let pw = pic.downgrade();
        glib::spawn_future_local(async move {
            let scale = pw.upgrade().map(|p| p.scale_factor()).unwrap_or(1);
            if let Some(t) = crate::widgets::image::load(&ws, &src, disp_w, scale, &page).await {
                if let Some(p) = pw.upgrade() {
                    let h = (t.height() as f64 * disp_w as f64 / t.width().max(1) as f64 / scale as f64).round() as i32;
                    p.set_size_request(disp_w.min(t.width() / scale.max(1)), h.min(t.height() / scale.max(1)).max(20));
                    p.set_paintable(Some(&t));
                }
            }
        });
        bx.append(&pic);
    }
    let cap = api::s(&a, "title").to_string();
    if !cap.is_empty() || c.editable {
        let e = gtk::Entry::new();
        e.set_has_frame(false);
        e.set_text(&cap);
        e.set_placeholder_text(Some(&tr("editor.captionPlaceholder")));
        e.add_css_class("ln-muted");
        e.add_css_class("ln-small");
        e.set_editable(c.editable);
        gtk::prelude::EntryExt::set_alignment(&e, 0.5);
        let act = c.act.clone();
        let p = path.clone();
        e.connect_activate(move |e| act(Act::SetAttrs(p.clone(), json!({"title": e.text().to_string()}))));
        bx.append(&e);
    }
    atom(c, bx.upcast(), path)
}

fn file_block(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let t = api::s(n, "type").to_string();
    let a = attrs(n);
    let src = api::s(&a, "src").to_string();
    let card = util::hbox(8);
    card.add_css_class("ln-card");
    let inner = util::hbox(8);
    util::margin(&inner, 8);
    card.append(&inner);
    let icon = match t.as_str() {
        "video" => "video",
        "audio" => "audio",
        _ => "paperclip",
    };
    inner.append(&icons::image(icon, 17));
    if src.is_empty() {
        let b = gtk::Button::with_label(&tr(match t.as_str() {
            "video" => "editor.video",
            "audio" => "editor.audio",
            _ => "editor.file",
        }));
        b.add_css_class("ln-flat");
        b.set_sensitive(c.editable);
        let act = c.act.clone();
        let p = path.clone();
        let accept = match t.as_str() {
            "video" => "video",
            "audio" => "audio",
            _ => "file",
        }
        .to_string();
        b.connect_clicked(move |_| act(Act::Upload(p.clone(), accept.clone())));
        inner.append(&b);
        return atom(c, card.upcast(), path);
    }
    let name = {
        let n = api::s(&a, "name");
        if !n.is_empty() {
            n.to_string()
        } else if !api::s(&a, "title").is_empty() {
            api::s(&a, "title").to_string()
        } else {
            src.rsplit('/').next().unwrap_or(&src).to_string()
        }
    };
    let l = gtk::Label::new(Some(&name));
    util::ellipsize(&l);
    l.set_hexpand(true);
    l.set_xalign(0.0);
    inner.append(&l);
    let size = a.get("size").and_then(Value::as_f64).unwrap_or(0.0);
    if size > 0.0 {
        inner.append(&util::muted(&util::format_bytes(size)));
    }
    let f = json!({"id": crate::widgets::image::file_id(&src).unwrap_or_default(), "name": name, "size": size, "mime": api::s(&a, "mime")});
    let g = gtk::GestureClick::new();
    g.connect_released(move |g, n, _, _| {
        if n == 2 || g.current_event_state().contains(gdk::ModifierType::CONTROL_MASK) {
            if let Some(m) = crate::app::main() {
                m.workbench.open_file(&f, true);
            }
        }
    });
    card.add_controller(g);
    let open = util::icon_button("eye", &tr("common.open"));
    open.add_css_class("ln-mini-btn");
    let f2 = json!({"id": crate::widgets::image::file_id(&src).unwrap_or_default(), "name": name});
    open.connect_clicked(move |_| {
        if let Some(m) = crate::app::main() {
            m.workbench.open_file(&f2, true);
        }
    });
    inner.append(&open);
    if t == "video" || t == "audio" {
        // 音视频：取到本机路径后用 GtkVideo 播放（没有媒体后端时只留卡片）
        let bx = util::vbox(4);
        bx.append(&card);
        let video = gtk::Video::new();
        video.set_autoplay(false);
        video.set_size_request(-1, if t == "video" { 360 } else { 48 });
        video.set_visible(false);
        bx.append(&video);
        let ws = c.ws.to_string();
        let vw = video.downgrade();
        if let Some(id) = crate::widgets::image::file_id(&src) {
            glib::spawn_future_local(async move {
                if let Some(p) = crate::widgets::image::local_path(&ws, &id).await {
                    if let Some(v) = vw.upgrade() {
                        v.set_filename(Some(&p));
                        v.set_visible(true);
                    }
                }
            });
        }
        return atom(c, bx.upcast(), path);
    }
    atom(c, card.upcast(), path)
}

fn bookmark(c: &mut Ctx, n: &Value, path: Vec<usize>) -> gtk::Widget {
    let t = api::s(n, "type").to_string();
    let a = attrs(n);
    let url = api::s(&a, "url").to_string();
    if url.is_empty() {
        let row = util::hbox(8);
        row.add_css_class("ln-card");
        let inner = util::hbox(8);
        util::margin(&inner, 8);
        inner.append(&icons::image(if t == "embed" { "globe" } else { "bookmark" }, 17));
        let e = util::entry("", &tr("editor.linkPlaceholder"));
        e.set_hexpand(true);
        e.set_sensitive(c.editable);
        let act = c.act.clone();
        let p = path.clone();
        let ws = c.ws.to_string();
        let is_embed = t == "embed";
        e.connect_activate(move |e| {
            let u = e.text().trim().to_string();
            if !(u.starts_with("http://") || u.starts_with("https://")) {
                return;
            }
            act(Act::SetAttrs(p.clone(), json!({"url": u})));
            if is_embed {
                return;
            }
            let (act, p, ws) = (act.clone(), p.clone(), ws.clone());
            glib::spawn_future_local(async move {
                if let Ok(r) = api::post(&ws, "/api/unfurl", json!({"url": u})).await {
                    act(Act::SetAttrs(p, json!({"title": api::s(&r, "title"), "description": api::s(&r, "description"), "image": api::s(&r, "image")})));
                }
            });
        });
        inner.append(&e);
        row.append(&inner);
        return atom(c, row.upcast(), path);
    }
    let card = util::vbox(2);
    card.add_css_class("ln-card");
    let inner = util::vbox(2);
    util::margin(&inner, 10);
    let host = url.split("://").nth(1).and_then(|r| r.split('/').next()).unwrap_or(&url).to_string();
    let title = api::s(&a, "title");
    let tl = gtk::Label::new(Some(if title.is_empty() { &host } else { title }));
    tl.set_xalign(0.0);
    util::ellipsize(&tl);
    inner.append(&tl);
    let d = api::s(&a, "description");
    if !d.is_empty() {
        let dl = util::muted(d);
        dl.add_css_class("ln-small");
        dl.set_lines(2);
        dl.set_ellipsize(gtk::pango::EllipsizeMode::End);
        inner.append(&dl);
    }
    let ur = util::hbox(4);
    ur.append(&icons::image("globe", 13));
    let ul = util::muted(&url);
    ul.add_css_class("ln-small");
    util::ellipsize(&ul);
    ur.append(&ul);
    if t == "embed" {
        // 不嵌网页（§1）：给「在浏览器中打开」
        let open = gtk::Button::with_label(&tr("linux.editor.open_in_browser"));
        open.add_css_class("ln-flat");
        let u2 = url.clone();
        open.connect_clicked(move |b| util::open_uri(util::root_window(b).as_ref(), &u2));
        ur.append(&util::spacer());
        ur.append(&open);
    }
    inner.append(&ur);
    card.append(&inner);
    let g = gtk::GestureClick::new();
    let u3 = url.clone();
    let cw = card.downgrade();
    g.connect_released(move |_, n, _, _| {
        if n == 2 {
            if let Some(cw) = cw.upgrade() {
                util::open_uri(util::root_window(&cw).as_ref(), &u3);
            }
        }
    });
    card.add_controller(g);
    atom(c, card.upcast(), path)
}

/// 子页面 / 页面链接块：图标 + 标题，点击打开。
fn page_ref(pid: &str, link: bool, ws: &str, act: ActFn) -> gtk::Widget {
    let b = gtk::Button::new();
    b.add_css_class("ln-pageref");
    let h = util::hbox(6);
    if link {
        h.append(&icons::image("arrow-up-right", 14));
    }
    let meta = ctx().page(pid);
    let icon = gtk::Box::new(gtk::Orientation::Horizontal, 0);
    icon.append(&pageicon::icon_widget_kind(meta.as_ref().map(|m| m.icon()).unwrap_or(""), meta.as_ref().map(|m| m.kind.as_str()).unwrap_or("page"), 19));
    h.append(&icon);
    let l = gtk::Label::new(Some(&meta.as_ref().map(|m| if m.title.is_empty() { tr("common.untitled") } else { m.title.clone() }).unwrap_or_else(|| tr("common.loading"))));
    l.set_xalign(0.0);
    h.append(&l);
    b.set_child(Some(&h));
    if pid.is_empty() {
        l.set_text(&tr("share.noAccessOrDeleted"));
    } else if meta.is_none() {
        let (ws, pid2) = (ws.to_string(), pid.to_string());
        let lw = l.downgrade();
        let iw = icon.downgrade();
        glib::spawn_future_local(async move {
            let r = api::get(&ws, &format!("/api/pages/{}", api::enc(&pid2))).await;
            let Some(l) = lw.upgrade() else { return };
            match r {
                Ok(v) => {
                    let p = v.get("page").cloned().unwrap_or(Value::Null);
                    let t = api::s(&p, "title").to_string();
                    l.set_text(&if t.is_empty() { tr("common.untitled") } else { t });
                    if let Some(i) = iw.upgrade() {
                        util::clear_box(&i);
                        i.append(&pageicon::icon_widget_kind(api::s(&p, "icon"), api::s(&p, "kind"), 19));
                    }
                }
                Err(_) => {
                    l.set_text(&tr("share.noAccessOrDeleted"));
                    l.add_css_class("ln-faint");
                }
            }
        });
    }
    let pid2 = pid.to_string();
    b.connect_clicked(move |_| {
        let ctrl = gtk::gdk::Display::default().and_then(|d| d.default_seat()).and_then(|s| s.keyboard()).map(|k| k.modifier_state().contains(gdk::ModifierType::CONTROL_MASK)).unwrap_or(false);
        if !pid2.is_empty() {
            act(Act::OpenPage(pid2.clone(), ctrl));
        }
    });
    crate::features::sidebar::page_drag_source(&b, pid);
    b.upcast()
}

/// 代码语言选择（与网页版 lowlight 常用语言一致）。
fn language_popup(anchor: &gtk::Button, on_pick: impl Fn(String) + 'static) {
    const LANGS: &[&str] = &[
        "plaintext", "bash", "c", "cpp", "csharp", "css", "diff", "dockerfile", "go", "graphql", "html", "ini", "java", "javascript", "json", "kotlin", "less", "lua", "makefile", "markdown", "objectivec", "perl", "php", "python", "r", "ruby", "rust", "scss", "shell", "sql", "swift",
        "toml", "typescript", "vbnet", "wasm", "xml", "yaml",
    ];
    let on_pick = Rc::new(on_pick);
    let items: Vec<crate::widgets::menu::Item> = LANGS
        .iter()
        .map(|l| {
            let f = on_pick.clone();
            let v = if *l == "plaintext" { String::new() } else { l.to_string() };
            crate::widgets::menu::Item::text(l, "", move || f(v.clone()))
        })
        .collect();
    crate::widgets::menu::popup_below(anchor, items);
}
