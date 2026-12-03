//! 工具调用的一句话描述（同网页版 components/agent/toolLabel.ts）与界面工具（同网页版 lib/clientTools.ts）。

use gtk::glib;
use serde_json::{json, Value};

use crate::core::api;
use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{strings, tr};

fn page_title(id: &str) -> String {
    if id.is_empty() {
        return String::new();
    }
    match ctx().page(id) {
        Some(p) => {
            if p.title.is_empty() {
                tr("common.untitled")
            } else {
                p.title
            }
        }
        None => id.chars().rev().take(6).collect::<Vec<_>>().into_iter().rev().collect(),
    }
}

fn host(u: &str) -> String {
    let rest = u.split("://").nth(1).unwrap_or(u);
    rest.split(['/', '?', '#']).next().unwrap_or(rest).to_string()
}

/// 「读取 「读书笔记」」这类描述。
pub fn label(name: &str, args: &Value, title: &str) -> String {
    let zh = strings::is_zh();
    let q = |s: &str| if zh { format!("「{s}」") } else { format!("\"{s}\"") };
    let title = if title.is_empty() { name } else { title };
    let s = |k: &str| api::s(args, k).to_string();
    let ids = |k: &str| api::arr(args, k).iter().filter_map(Value::as_str).map(|id| q(&page_title(id))).collect::<Vec<_>>().join(" ");
    match name {
        "search" | "web_search" => format!("{title} {}", q(&s("query"))),
        "read_page" | "write_page" | "update_page" | "duplicate_page" | "page_history" | "restore_page_version" => format!("{title} {}", q(&page_title(&s("page_id")))),
        "edit_page" => {
            let n = api::arr(args, "edits").len();
            format!("{title} {}{}", q(&page_title(&s("page_id"))), if n > 1 { format!(" · {n}") } else { String::new() })
        }
        "create_pages" => format!("{title} {}", api::arr(args, "pages").iter().map(|p| q(api::s(p, "title"))).collect::<Vec<_>>().join(" ")),
        "grep_pages" => format!("{title} {}", q(&s("pattern"))),
        "list_pages" => {
            if s("parent_id").is_empty() {
                title.to_string()
            } else {
                format!("{title} {}", q(&page_title(&s("parent_id"))))
            }
        }
        "move_pages" | "delete_pages" | "restore_pages" => format!("{title} {}", ids("page_ids")),
        "web_fetch" => format!("{title} {}", host(&s("url"))),
        "task" => format!("{title} · {}", s("description")),
        "render_check" => format!("{title} · {}", s("kind")),
        _ => title.to_string(),
    }
}

/// 界面工具（`client_tool` 消息）：ui_open 在主窗口打开页面并定位；render_check 由核心直接做，这里收到就回「跳过」。
/// 结果按网页版 `realtime.send('client_tool_result', {call_id, result})` 回给服务端。
pub fn handle_client_tool(ws: &str, d: &Value) {
    let call_id = api::s(d, "call_id").to_string();
    let tool = api::s(d, "tool").to_string();
    let args = d.get("args").cloned().unwrap_or(Value::Null);
    let ws = ws.to_string();
    glib::spawn_future_local(async move {
        let result = match tool.as_str() {
            "ui_open" => {
                let page = api::s(&args, "page_id").to_string();
                match crate::app::main() {
                    Some(m) if !page.is_empty() => {
                        m.workbench.open_page(&page, false);
                        let block = api::s(&args, "block_id").to_string();
                        if !block.is_empty() {
                            // 页面加载完再定位
                            glib::timeout_future(std::time::Duration::from_millis(600)).await;
                            if let Some(p) = m.workbench.active_page() {
                                p.reveal_block(&block);
                            }
                        }
                        json!({"ok": true})
                    }
                    _ => json!({"ok": false, "error": "no page"}),
                }
            }
            "render_check" => json!({"ok": true, "skipped": true}),
            other => json!({"ok": false, "error": format!("unknown tool {other}")}),
        };
        reply(&ws, &call_id, result).await;
    });
}

async fn reply(ws: &str, call_id: &str, result: Value) {
    // 核心的实时通道发送（同网页版 WebSocket 消息）；没有这个方法时退回 Lemi 式的 client_result
    let r = call("ws.send", json!({"ws": ws, "type": "client_tool_result", "data": {"call_id": call_id, "result": result}})).await;
    if let Err(e) = r {
        if matches!(e.code.as_str(), "bad_request" | "not_implemented") {
            let _ = call("client_result", json!({"ws": ws, "id": call_id, "result": result})).await;
        }
    }
}
