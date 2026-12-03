//! 模板（docs/desktop.md §13.6）：`GET /api/templates?space=` 列模板（模板上级页面下的页面 + 标记为模板的页面），
//! 「插入模板」`POST /api/templates/apply {template, page, mode: append, tz}` 后重新加载当前页面；
//! 「从模板新建页面」`POST /api/templates/apply {template, new_page: {space_id, parent_id, title}}` → `{page}` 后打开。
//! 模板里的 `{{title}}`、`{{date}}`、`{{time}}`、`{{date:格式}}` 由服务端替换。

use gtk::glib;
use serde_json::{json, Value};

use super::switcher::{pick_from, PItem};
use crate::core::api;
use crate::core::ctx::ctx;
use crate::core::model::PageMeta;
use crate::core::tr;
use crate::widgets::util;

fn tz() -> String {
    api::s(&ctx().hello.borrow(), "timezone").to_string()
}

/// 选一个模板（没有模板时提示怎么设置）。
async fn pick_template(placeholder: &str) -> Option<String> {
    let ws = ctx().active();
    let sp = ctx().current_space()?;
    let r = match api::get_q(&ws, "/api/templates", json!({"space": sp.space.id})).await {
        Ok(r) => r,
        Err(e) => {
            util::toast_error(&e.text());
            return None;
        }
    };
    let items: Vec<PItem> = api::arr(&r, "templates")
        .iter()
        .map(|t| PItem { id: api::s(t, "id").to_string(), icon: api::s(t, "icon").to_string(), kind: "page".into(), title: api::s(t, "title").to_string(), sub: api::s(t, "path").to_string(), ..Default::default() })
        .collect();
    if items.is_empty() {
        util::toast_info(&tr("linux.templates.none"));
        return None;
    }
    pick_from(placeholder, items).await
}

/// 把模板内容追加到当前页面末尾。
pub fn insert_dialog() {
    let Some(pv) = crate::app::main().and_then(|m| m.workbench.active_page()) else {
        util::toast_info(&tr("linux.cmd.needs_page"));
        return;
    };
    if !pv.can_edit() || pv.is_db() {
        util::toast_info(&tr("linux.templates.cannot_insert"));
        return;
    }
    glib::spawn_future_local(async move {
        let Some(tid) = pick_template(&tr("linux.templates.insert")).await else { return };
        // 正文里还有没提交的改动：等它提交完（最多 3 秒），否则重新加载会丢掉
        for _ in 0..30 {
            let dirty = pv.editor.borrow().as_ref().map(|e| e.dirty()).unwrap_or(false);
            if !dirty {
                break;
            }
            glib::timeout_future(std::time::Duration::from_millis(100)).await;
        }
        match api::post(&pv.ws, "/api/templates/apply", json!({"template": tid, "page": pv.id, "mode": "append", "tz": tz()})).await {
            Ok(_) => pv.reload(),
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

/// 从模板新建页面（当前页面可编辑时放在它下面，否则放在空间根）。
pub fn new_page_dialog() {
    let ws = ctx().active();
    let Some(sp) = ctx().current_space() else { return };
    let parent = crate::app::main().and_then(|m| m.workbench.active_page()).filter(|p| p.can_edit() && !p.is_db() && api::s(&p.page(), "database_id").is_empty()).map(|p| p.id.clone()).unwrap_or_default();
    glib::spawn_future_local(async move {
        let Some(tid) = pick_template(&tr("linux.templates.new_page")).await else { return };
        match api::post(&ws, "/api/templates/apply", json!({"template": tid, "new_page": {"space_id": sp.space.id, "parent_id": parent, "title": ""}, "tz": tz()})).await {
            Ok(r) => {
                let meta = r.get("page").cloned().unwrap_or(Value::Null);
                let id = api::s(&meta, "id").to_string();
                if let Ok(m) = serde_json::from_value::<PageMeta>(meta) {
                    ctx().upsert(m);
                }
                if !parent.is_empty() {
                    ctx().set_expanded(&parent, true);
                }
                if let Some(w) = crate::app::main() {
                    w.workbench.open_page(&id, false);
                }
            }
            Err(e) => util::toast_error(&e.text()),
        }
    });
}
