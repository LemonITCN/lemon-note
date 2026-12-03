//! 重内容（docs/desktop.md §12.3–§12.8、§14.4）：公式、Mermaid、Graphviz、图表、思维导图、白板、代码着色。
//! 排版与绘制指令全在核心（`render.*`、`mindmap.edit`、`whiteboard.*`、`code.tokens`），这里只用 Cairo 照 Scene 画、
//! 做命中与原生编辑控件。
//!
//! 对编辑器的接口：
//! - `block_widget(ws, page, node, editable, on_change)`：原子块控件（mathBlock / mermaid / graphviz / chart / mindmap /
//!   whiteboard），编辑后 `on_change(新 attrs)`；
//! - `math_inline(latex, size)`：行内公式（放进 GtkTextChildAnchor）；
//! - `highlight(buf, lang)`：代码块着色。

mod mindmap;
mod source;
mod whiteboard;

use std::rc::Rc;

use gtk::glib;
use gtk::prelude::*;
use serde_json::{json, Value};

use crate::core::rpc::{call, RpcError};
use crate::core::{palette, tr, utf16};
use crate::widgets::scene::Scene;
use crate::widgets::util;

/// 原子块控件。
pub fn block_widget(ws: &str, page: &str, node: &Value, editable: bool, on_change: Rc<dyn Fn(Value)>) -> gtk::Widget {
    let kind = node.get("type").and_then(Value::as_str).unwrap_or("");
    let attrs = node.get("attrs").cloned().unwrap_or_else(|| json!({}));
    match kind {
        "mathBlock" | "mermaid" | "graphviz" | "chart" => source::SourceBlock::build(ws, page, kind, &attrs, editable, on_change),
        "mindmap" => mindmap::block(ws, page, &attrs, editable, on_change),
        "whiteboard" => whiteboard::block(ws, page, &attrs, editable, on_change),
        _ => {
            let l = util::muted(kind);
            l.upcast()
        }
    }
}

/// 一次 `render.*` 的结果。
pub struct Rendered {
    pub scene: Option<Scene>,
    /// 原始返回（思维导图的 nodes、公式的 baseline 等）
    pub raw: Value,
    /// 语法错误（带行号时写成「第 N 行：…」）
    pub error: Option<String>,
}

/// 渲染失败的种类。
pub enum RenderFail {
    /// 核心还没接上这个方法
    Missing,
    Other(String),
}

/// 核心没接上方法：not_implemented，或旧核心回 bad_request（未知方法）。
pub fn is_missing(e: &RpcError) -> bool {
    e.code == "not_implemented" || (e.code == "bad_request" && (e.message.contains("unknown") || e.message.contains("未知")))
}

/// 调一个渲染方法：返回可以直接是 Scene，也可以是 `{scene, error, …}`；只有 `{error:{line,message}}` 时没有 Scene。
pub async fn render(method: &str, params: Value) -> Result<Rendered, RenderFail> {
    match call(method, params).await {
        Ok(v) => Ok(parse_rendered(v)),
        Err(e) if is_missing(&e) => Err(RenderFail::Missing),
        Err(e) => Err(RenderFail::Other(e.text())),
    }
}

pub fn parse_rendered(v: Value) -> Rendered {
    let error = v.get("error").filter(|e| !e.is_null()).map(|e| match e {
        Value::String(s) => s.clone(),
        o => {
            let msg = o.get("message").and_then(Value::as_str).unwrap_or("").to_string();
            match o.get("line").and_then(Value::as_i64) {
                Some(l) if l > 0 => crate::trf!("linux.heavy.error_line", line = l, message = msg),
                _ => msg,
            }
        }
    });
    let scene_v = if v.get("items").is_some() { Some(v.clone()) } else { v.get("scene").filter(|s| s.get("items").is_some()).cloned() };
    Rendered { scene: scene_v.map(|s| Scene::parse(&s)), raw: v, error }
}

/// 当前主题名（light / dark）。
pub fn theme() -> &'static str {
    crate::app::theme::theme_name()
}

/// 主题变了时回调（控件已释放则自动退订）。
pub fn on_theme_change<T: 'static>(owner: &Rc<T>, f: impl Fn(&Rc<T>) + 'static) {
    let w = Rc::downgrade(owner);
    crate::app::theme::on_change(move || match w.upgrade() {
        Some(o) => {
            f(&o);
            true
        }
        None => false,
    });
}

// ---------- 行内公式 ----------

/// 行内公式：`render.math {latex, display:false, size, color, theme}`，绘制区大小 = 公式外框（不超过 4 倍行高）。
/// 核心没接上时显示等宽原文。
pub fn math_inline(latex: &str, size: f64) -> gtk::Widget {
    let view = crate::widgets::scene::SceneView::new(crate::widgets::scene::Fit::Width);
    let area = view.area.clone();
    area.set_hexpand(false);
    area.set_valign(gtk::Align::Baseline);
    area.set_content_width(((latex.chars().count().max(1) as f64) * size * 0.5) as i32);
    area.set_content_height((size * 1.2) as i32);
    area.set_tooltip_text(Some(latex));
    let holder = util::hbox(0);
    holder.append(&area);
    let latex = latex.to_string();
    let hw = holder.downgrade();
    let color = palette::to_css(&palette::color("text"));
    glib::spawn_future_local(async move {
        let r = render("render.math", json!({"latex": latex, "display": false, "size": size, "color": color, "theme": theme()})).await;
        let Some(holder) = hw.upgrade() else { return };
        match r {
            Ok(Rendered { scene: Some(s), .. }) => {
                let (w, h) = (s.w.ceil().max(1.0) as i32, s.h.ceil().max(1.0) as i32);
                let h = h.min((size * 4.0) as i32);
                view.area.set_content_width(w);
                view.area.set_content_height(h);
                view.set_scene(s);
                // 视图跟着控件活：挂在控件数据上
                unsafe {
                    holder.set_data("ln-scene-view", view);
                }
            }
            _ => {
                util::clear_box(&holder);
                let l = gtk::Label::new(Some(&format!("${latex}$")));
                l.add_css_class("ln-inline-code");
                holder.append(&l);
            }
        }
    });
    holder.upcast()
}

// ---------- 代码着色 ----------

const SYNTAX: [&str; 8] = ["keyword", "string", "number", "comment", "function", "type", "operator", "punct"];

/// 代码块着色：`code.tokens {lang, text}` → `{tokens: [[开始, 长度, 类别]]}`（UTF-16 偏移），套 `syn-<类别>` 标签。
/// 结果回来时文本已经变了就丢弃（等下一次调用）。
pub fn highlight(buf: &gtk::TextBuffer, lang: &str) {
    let text = buf.text(&buf.start_iter(), &buf.end_iter(), false).to_string();
    let bw = buf.downgrade();
    let lang = lang.to_string();
    glib::spawn_future_local(async move {
        let Ok(r) = call("code.tokens", json!({"lang": lang, "text": text})).await else { return };
        let Some(buf) = bw.upgrade() else { return };
        let now = buf.text(&buf.start_iter(), &buf.end_iter(), false).to_string();
        if now != text {
            return;
        }
        apply_tokens(&buf, &text, r.get("tokens").unwrap_or(&r));
    });
}

/// 换主题后把缓冲区里 syn-* 标签的颜色改成新调色板的（每个缓冲区只登记一次，缓冲区释放后自动退订）。
fn follow_theme(buf: &gtk::TextBuffer) {
    const KEY: &str = "ln-syntax-follow";
    unsafe {
        if buf.data::<bool>(KEY).is_some() {
            return;
        }
        buf.set_data(KEY, true);
    }
    let w = buf.downgrade();
    crate::app::theme::on_change(move || {
        let Some(buf) = w.upgrade() else { return false };
        let table = buf.tag_table();
        for k in SYNTAX {
            if let Some(t) = table.lookup(&format!("syn-{k}")) {
                t.set_foreground_rgba(Some(&palette::color(&format!("syntax.{k}"))));
            }
        }
        true
    });
}

/// 套着色结果（先去掉旧的 syn-* 标签）。
pub fn apply_tokens(buf: &gtk::TextBuffer, text: &str, tokens: &Value) {
    follow_theme(buf);
    let table = buf.tag_table();
    for k in SYNTAX {
        let name = format!("syn-{k}");
        let tag = match table.lookup(&name) {
            Some(t) => t,
            None => {
                let t = gtk::TextTag::new(Some(&name));
                table.add(&t);
                t
            }
        };
        tag.set_foreground_rgba(Some(&palette::color(&format!("syntax.{k}"))));
        if k == "comment" {
            tag.set_style(gtk::pango::Style::Italic);
        }
        buf.remove_tag(&tag, &buf.start_iter(), &buf.end_iter());
    }
    let Some(list) = tokens.as_array() else { return };
    // UTF-16 偏移 → 字符偏移：按顺序推进，避免每个记号都从头数
    let chars: Vec<char> = text.chars().collect();
    let mut u16_at = Vec::with_capacity(chars.len() + 1);
    let mut acc = 0usize;
    for c in &chars {
        u16_at.push(acc);
        acc += c.len_utf16();
    }
    u16_at.push(acc);
    let to_char = |u: usize| -> usize { u16_at.partition_point(|&x| x < u).min(chars.len()) };
    let _ = utf16::len16;
    for t in list {
        let Some(a) = t.as_array() else { continue };
        let (Some(start), Some(len)) = (a.first().and_then(Value::as_u64), a.get(1).and_then(Value::as_u64)) else { continue };
        let class = a.get(2).and_then(Value::as_str).unwrap_or("");
        if !SYNTAX.contains(&class) {
            continue;
        }
        let s = to_char(start as usize);
        let e = to_char((start + len) as usize);
        if e <= s {
            continue;
        }
        buf.apply_tag_by_name(&format!("syn-{class}"), &buf.iter_at_offset(s as i32), &buf.iter_at_offset(e as i32));
    }
}

/// 「核心还没有这个功能」的一行提示。
pub fn missing_hint() -> gtk::Label {
    let l = util::muted(&tr("linux.heavy.not_available"));
    l.add_css_class("ln-small");
    l
}
