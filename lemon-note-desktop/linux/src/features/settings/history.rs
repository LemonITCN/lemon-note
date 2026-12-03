//! 历史版本（同网页版 HistoryPanel.vue）：左侧预览、右侧版本列表（时间与原因），选一个版本可恢复。
//! 预览用只读标签粗略呈现块文字（标题加粗放大、列表加符号、代码等宽），不建编辑器。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Value};

use crate::core::{api, tr};
use crate::widgets::{dialogs, util};

/// 块 JSON 里的纯文字（行内节点：提及取标题、公式取源码）。
fn inline_text(v: &Value, out: &mut String) {
    match v.get("type").and_then(Value::as_str).unwrap_or("") {
        "text" => out.push_str(api::s(v, "text")),
        "hardBreak" => out.push('\n'),
        "mention" => {
            let a = v.get("attrs").cloned().unwrap_or(Value::Null);
            let label = api::s(&a, "label");
            out.push_str(if label.is_empty() { api::s(&a, "id") } else { label });
        }
        "mathInline" => out.push_str(&format!("${}$", v.get("attrs").map(|a| api::s(a, "latex")).unwrap_or(""))),
        _ => {
            for c in api::arr(v, "content") {
                inline_text(c, out);
            }
        }
    }
}

/// 一个块展开成若干行：(样式, 文字)。样式：h1/h2/h3/li/code/quote/p/atom。
fn block_lines(v: &Value, prefix: &str, out: &mut Vec<(String, String)>) {
    let t = v.get("type").and_then(Value::as_str).unwrap_or("");
    let attrs = v.get("attrs").cloned().unwrap_or(Value::Null);
    let text = || {
        let mut s = String::new();
        inline_text(v, &mut s);
        s
    };
    match t {
        "paragraph" => out.push(((if prefix.is_empty() { "p" } else { "li" }).into(), format!("{prefix}{}", text()))),
        "heading" => out.push((format!("h{}", api::i(&attrs, "level").clamp(1, 3)), text())),
        "codeBlock" => out.push(("code".into(), text())),
        "bulletList" | "orderedList" | "taskList" => {
            for (i, item) in api::arr(v, "content").iter().enumerate() {
                let mark = match t {
                    "orderedList" => format!("{}. ", api::i(&attrs, "start").max(1) as usize + i),
                    "taskList" => {
                        if item.get("attrs").map(|a| api::b(a, "checked")).unwrap_or(false) {
                            "[x] ".into()
                        } else {
                            "[ ] ".into()
                        }
                    }
                    _ => "• ".into(),
                };
                for (j, c) in api::arr(item, "content").iter().enumerate() {
                    let p = if j == 0 { format!("{prefix}{mark}") } else { format!("{prefix}    ") };
                    block_lines(c, &p, out);
                }
            }
        }
        "blockquote" | "callout" | "column" | "columns" | "toggleBody" | "syncedBlock" => {
            for c in api::arr(v, "content") {
                block_lines(c, prefix, out);
            }
        }
        "toggle" => {
            for c in api::arr(v, "content") {
                let p = if c.get("type").and_then(Value::as_str) == Some("toggleTitle") { format!("{prefix}▸ ") } else { format!("{prefix}    ") };
                block_lines(c, &p, out);
            }
        }
        "toggleTitle" => out.push(("p".into(), format!("{prefix}{}", text()))),
        "table" => {
            for r in api::arr(v, "content") {
                let cells: Vec<String> = api::arr(r, "content").iter().map(|c| {
                    let mut s = String::new();
                    inline_text(c, &mut s);
                    s
                }).collect();
                out.push(("code".into(), format!("| {} |", cells.join(" | "))));
            }
        }
        "horizontalRule" => out.push(("atom".into(), "———".into())),
        "mathBlock" => out.push(("code".into(), format!("$$ {} $$", api::s(&attrs, "latex")))),
        "mermaid" | "graphviz" => out.push(("code".into(), api::s(&attrs, "code").to_string())),
        "image" | "fileBlock" | "video" | "audio" | "bookmark" | "embed" | "whiteboard" | "mindmap" | "chart" | "childPage" | "childDatabase" | "linkToPage" | "tableOfContents" | "breadcrumb" => {
            let name = api::s(&attrs, "name");
            let label = if !name.is_empty() {
                name.to_string()
            } else if !api::s(&attrs, "url").is_empty() {
                api::s(&attrs, "url").to_string()
            } else {
                super::tr_or(&format!("editor.{}", match t {
                    "fileBlock" => "file",
                    "childPage" => "page",
                    "childDatabase" => "database",
                    "tableOfContents" => "toc",
                    other => other,
                }), t)
            };
            out.push(("atom".into(), format!("[{label}]")));
        }
        _ => {
            let s = text();
            if !s.is_empty() {
                out.push(("p".into(), format!("{prefix}{s}")));
            }
        }
    }
}

fn render_preview(bx: &gtk::Box, v: &Value) {
    util::clear_box(bx);
    let page = v.get("page").cloned().unwrap_or(Value::Null);
    let title = api::s(&page, "title");
    let t = gtk::Label::new(Some(if title.is_empty() { tr("common.untitled") } else { title.to_string() }.as_str()));
    t.add_css_class("ln-page-title");
    t.set_xalign(0.0);
    t.set_wrap(true);
    bx.append(&t);
    let mut lines = Vec::new();
    for b in api::arr(v, "blocks") {
        let data = b.get("data").unwrap_or(b);
        block_lines(data, "", &mut lines);
    }
    for (kind, text) in lines {
        let l = gtk::Label::new(Some(&text));
        l.set_xalign(0.0);
        l.set_wrap(true);
        l.set_wrap_mode(gtk::pango::WrapMode::WordChar);
        l.set_selectable(true);
        match kind.as_str() {
            "h1" | "h2" | "h3" => {
                let css = gtk::CssProvider::new();
                let size = match kind.as_str() {
                    "h1" => 30,
                    "h2" => 24,
                    _ => 20,
                };
                css.load_from_data(&format!("label {{ font-size: {size}px; font-weight: 650; }}"));
                #[allow(deprecated)]
                l.style_context().add_provider(&css, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION);
                l.set_margin_top(10);
            }
            "code" => {
                l.add_css_class("ln-md-code");
            }
            "atom" => l.add_css_class("ln-muted"),
            _ => {}
        }
        l.set_margin_top(2);
        bx.append(&l);
    }
}

/// 历史版本对话框。
pub fn history_dialog(ws: &str, page: &str, editable: bool, on_restored: impl Fn() + 'static) {
    let (ws, page) = (ws.to_string(), page.to_string());
    let on_restored: Rc<dyn Fn()> = Rc::new(on_restored);
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(None, &tr("history.title"), 1000);
        d.window.set_default_height(680);
        let paned = gtk::Paned::new(gtk::Orientation::Horizontal);
        paned.set_vexpand(true);
        paned.set_hexpand(true);
        let pv = util::vbox(4);
        util::margin(&pv, 24);
        let psw = gtk::ScrolledWindow::new();
        psw.set_hexpand(true);
        psw.set_hscrollbar_policy(gtk::PolicyType::Never);
        psw.set_child(Some(&pv));
        paned.set_start_child(Some(&psw));
        paned.set_resize_start_child(true);
        let list = gtk::ListBox::new();
        list.add_css_class("ln-settings-nav");
        let lsw = gtk::ScrolledWindow::new();
        lsw.set_size_request(260, -1);
        lsw.set_child(Some(&list));
        paned.set_end_child(Some(&lsw));
        paned.set_resize_end_child(false);
        paned.set_shrink_end_child(false);
        d.content.append(&paned);
        d.add_button(&tr("common.close"), "close", "");
        let restore = d.add_button(&tr("history.restore"), "restore", "primary");
        restore.set_sensitive(false);
        let versions: Rc<RefCell<Vec<Value>>> = Rc::new(RefCell::new(Vec::new()));
        let sel: Rc<RefCell<String>> = Rc::new(RefCell::new(String::new()));
        match api::get(&ws, &format!("/api/pages/{}/versions", api::enc(&page))).await {
            Ok(r) => {
                let v = api::arr(&r, "versions").to_vec();
                if v.is_empty() {
                    pv.append(&util::empty_state("history", &tr("history.empty"), ""));
                }
                for x in &v {
                    let row = gtk::ListBoxRow::new();
                    let c = util::vbox(2);
                    util::margin(&c, 6);
                    c.append(&util::label(&util::format_time(api::i(x, "created_at"))));
                    let reason = api::s(x, "reason");
                    let rl = util::muted(&super::tr_or(&format!("history.reasons.{reason}"), reason));
                    rl.add_css_class("ln-small");
                    c.append(&rl);
                    row.set_child(Some(&c));
                    list.append(&row);
                }
                versions.replace(v);
            }
            Err(e) => pv.append(&util::message_box("error", &e.text())),
        }
        {
            let (versions, sel, pv, restore, ws, page) = (versions.clone(), sel.clone(), pv.clone(), restore.clone(), ws.clone(), page.clone());
            list.connect_row_selected(move |_, row| {
                let Some(row) = row else { return };
                let Some(v) = versions.borrow().get(row.index() as usize).cloned() else { return };
                let id = api::s(&v, "id").to_string();
                sel.replace(id.clone());
                restore.set_sensitive(editable);
                let (pv, ws, page) = (pv.clone(), ws.clone(), page.clone());
                glib::spawn_future_local(async move {
                    match api::get(&ws, &format!("/api/pages/{}/versions/{}", api::enc(&page), api::enc(&id))).await {
                        Ok(r) => render_preview(&pv, &r),
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
        }
        if let Some(first) = list.row_at_index(0) {
            list.select_row(Some(&first));
        }
        loop {
            match d.run().await.as_deref() {
                Some("restore") => {
                    let id = sel.borrow().clone();
                    if id.is_empty() {
                        continue;
                    }
                    restore.set_sensitive(false);
                    match api::post(&ws, &format!("/api/pages/{}/versions/{}/restore", api::enc(&page), api::enc(&id)), json!({})).await {
                        Ok(_) => {
                            util::toast_ok(&tr("history.restored"));
                            on_restored();
                            break;
                        }
                        Err(e) => {
                            util::toast_error(&e.text());
                            restore.set_sensitive(true);
                        }
                    }
                }
                _ => break,
            }
        }
        d.close();
    });
}
