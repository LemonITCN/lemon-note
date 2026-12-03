//! 导入导出（同网页版 components/io/ImportDialog.vue、ExportDialog.vue，docs/desktop.md §7.8 末条、§14.4）。
//!
//! - 导入：Obsidian 库（文件夹）/ Notion 导出包（zip）/ Markdown（文件夹或文件）/ CSV（文件）直接选本机路径，
//!   `import.start {ws, kind, source_path, parent_id, space_id}` → `{task}`，进度与报告走 `ws.task`
//!   （`workspace::task_dialog`）；Notion API 来源走服务端接口 `POST /api/import/notion-api`，再轮询 `/api/import/{id}`。
//! - 导出：Markdown / HTML、是否含子页面，选保存位置后取 `GET /api/pages/{id}/export` 的内容写到本机
//!   （zip 时按 `$base64` 解码；扩展名按返回的类型修正）。

use std::cell::RefCell;
use std::path::PathBuf;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Map, Value};

use crate::core::ctx::ctx;
use crate::core::model::PageMeta;
use crate::core::rpc::call;
use crate::core::{api, icons, tr};
use crate::trf;
use crate::widgets::{dialogs, util};

/// 来源：(kind, 图标, 选文件夹?, 文件过滤)
const SOURCES: [(&str, &str, bool, &[&str]); 5] = [
    ("obsidian", "graph", true, &[]),
    ("notion_zip", "archive", false, &["*.zip"]),
    ("notion_api", "plug", false, &[]),
    ("markdown", "markdown", true, &[]),
    ("csv", "table", false, &["*.csv", "*.zip"]),
];

/// 导入目标的选项：空间根 + 当前空间的普通页面（数据库与数据库行不能作为目标），按层级缩进。
fn target_options(space: &str) -> Vec<(String, String)> {
    let mut out = vec![(String::new(), format!("{}（{}）", ctx().current_space().map(|s| s.space.name).unwrap_or_default(), tr("io.spaceRoot")))];
    fn walk(space: &str, parent: &str, depth: usize, out: &mut Vec<(String, String)>) {
        for p in ctx().children(space, parent) {
            if p.is_db() || p.is_file() || out.len() > 400 {
                continue;
            }
            let t = if p.title.is_empty() { tr("common.untitled") } else { p.title.clone() };
            out.push((p.id.clone(), format!("{}{}", "    ".repeat(depth), t)));
            walk(space, &p.id, depth + 1, out);
        }
    }
    walk(space, "", 0, &mut out);
    out
}

/// 导入对话框；`parent` 为预选的目标页面。
pub fn import_dialog(parent: Option<String>) {
    glib::spawn_future_local(async move {
        let ws = ctx().active();
        let Some(sp) = ctx().current_space() else { return };
        let space = sp.space.id.clone();
        let d = dialogs::Dialog::new(None, &tr("io.importTitle"), 560);
        // 来源
        let h = util::label(&tr("io.source"));
        h.add_css_class("ln-form-label");
        d.content.append(&h);
        let grid = gtk::FlowBox::new();
        grid.set_selection_mode(gtk::SelectionMode::None);
        grid.set_max_children_per_line(5);
        grid.set_homogeneous(true);
        let source: Rc<RefCell<String>> = Rc::new(RefCell::new("obsidian".into()));
        let mut first: Option<gtk::ToggleButton> = None;
        let mut buttons = Vec::new();
        for (kind, icon, _, _) in SOURCES {
            let b = gtk::ToggleButton::new();
            let v = util::vbox(4);
            util::margin(&v, 6);
            v.append(&icons::image(icon, 18));
            let l = gtk::Label::new(Some(&tr(&format!("io.sources.{kind}"))));
            util::ellipsize(&l);
            v.append(&l);
            b.set_child(Some(&v));
            if let Some(f) = &first {
                b.set_group(Some(f));
            } else {
                first = Some(b.clone());
            }
            b.set_active(kind == "obsidian");
            grid.insert(&b, -1);
            buttons.push((kind, b));
        }
        d.content.append(&grid);
        // 文件 / 文件夹
        let file_box = util::vbox(6);
        let fh = util::hbox(2);
        let fl = util::label(&tr("io.file"));
        fl.add_css_class("ln-form-label");
        fh.append(&fl);
        let tip_slot = util::hbox(0);
        fh.append(&tip_slot);
        file_box.append(&fh);
        let path: Rc<RefCell<Option<PathBuf>>> = Rc::new(RefCell::new(None));
        let choose = util::button(Some("upload"), &tr("linux.io.choose"));
        file_box.append(&choose);
        d.content.append(&file_box);
        // Notion API
        let api_box = util::vbox(6);
        let token = util::password_entry("ntn_…");
        let th = util::hbox(2);
        th.append(&util::label(&tr("io.token")));
        th.append(&util::info_tip(&tr("io.tips.notion_api")));
        api_box.append(&th);
        api_box.append(&token);
        let rh = util::hbox(2);
        rh.append(&util::label(&tr("io.rootPage")));
        rh.append(&util::info_tip(&tr("io.tips.rootPage")));
        api_box.append(&rh);
        let root = util::entry("", &tr("io.rootPagePh"));
        api_box.append(&root);
        api_box.set_visible(false);
        d.content.append(&api_box);
        // 目标
        let tl = util::label(&tr("io.target"));
        tl.add_css_class("ln-form-label");
        d.content.append(&tl);
        let topts = target_options(&space);
        let pre = parent.filter(|p| ctx().page(p).map(|m: PageMeta| !m.is_db() && m.database_id.is_none() && m.space_id == space).unwrap_or(false)).unwrap_or_default();
        let tdd = util::dropdown(&topts, &pre);
        tdd.set_enable_search(true);
        d.content.append(&tdd);
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("io.start"), "ok", "primary");
        ok.set_sensitive(false);
        d.set_default(&ok);
        // 来源切换：清空已选路径，更新说明与「选择」按钮
        let update: Rc<dyn Fn()> = {
            let (source, path, choose, tip_slot, file_box, api_box, ok, token) = (source.clone(), path.clone(), choose.clone(), tip_slot.clone(), file_box.clone(), api_box.clone(), ok.clone(), token.clone());
            Rc::new(move || {
                let s = source.borrow().clone();
                util::clear_box(&tip_slot);
                tip_slot.append(&util::info_tip(&super::io::tip_for(&s)));
                let is_api = s == "notion_api";
                file_box.set_visible(!is_api);
                api_box.set_visible(is_api);
                let label = match path.borrow().as_ref() {
                    Some(p) => p.to_string_lossy().to_string(),
                    None => tr(if SOURCES.iter().find(|x| x.0 == s).map(|x| x.2).unwrap_or(false) { "linux.io.choose_folder" } else { "linux.io.choose_file" }),
                };
                choose.set_label(&label);
                ok.set_sensitive(if is_api { !token.text().trim().is_empty() } else { path.borrow().is_some() });
            })
        };
        for (kind, b) in &buttons {
            let (source, path, update) = (source.clone(), path.clone(), update.clone());
            let kind = kind.to_string();
            b.connect_toggled(move |b| {
                if b.is_active() && *source.borrow() != kind {
                    source.replace(kind.clone());
                    path.replace(None);
                    update();
                }
            });
        }
        {
            let update = update.clone();
            token.connect_changed(move |_| update());
        }
        {
            let (source, path, update) = (source.clone(), path.clone(), update.clone());
            choose.connect_clicked(move |_| {
                let (source, path, update) = (source.clone(), path.clone(), update.clone());
                glib::spawn_future_local(async move {
                    let s = source.borrow().clone();
                    let Some((_, _, folder, filters)) = SOURCES.iter().find(|x| x.0 == s).copied() else { return };
                    let picked = if folder {
                        crate::features::workspace::choose_folder(&tr("io.importTitle")).await
                    } else {
                        let name = tr(&format!("io.sources.{s}"));
                        dialogs::open_file(None, &tr("io.importTitle"), &[(name.as_str(), filters)]).await
                    };
                    if picked.is_some() {
                        path.replace(picked);
                        update();
                    }
                });
            });
        }
        update();
        loop {
            if d.run().await.as_deref() != Some("ok") {
                d.close();
                return;
            }
            let s = source.borrow().clone();
            let parent_id = util::dropdown_value(&tdd, &topts);
            ok.set_sensitive(false);
            if s == "notion_api" {
                let body = json!({"token": token.text().trim(), "root_page_id": root.text().trim(), "space_id": space, "parent_id": parent_id});
                token.set_text("");
                match api::post(&ws, "/api/import/notion-api", body).await {
                    Ok(r) => {
                        d.close();
                        let job = r.get("job").cloned().unwrap_or(Value::Null);
                        job_dialog(&ws, &space, job);
                        return;
                    }
                    Err(e) => {
                        util::toast_error(&e.text());
                        ok.set_sensitive(true);
                    }
                }
                continue;
            }
            let Some(p) = path.borrow().clone() else { continue };
            let params = json!({"ws": ws, "kind": s, "source_path": p.to_string_lossy(), "parent_id": parent_id, "space_id": space});
            match call("import.start", params).await {
                Ok(r) => {
                    d.close();
                    let task = r.get("task").and_then(|t| t.as_str().map(String::from).or_else(|| t.get("id").and_then(Value::as_str).map(String::from))).unwrap_or_default();
                    crate::features::workspace::task_dialog(&task, &tr("io.importTitle"), false);
                    return;
                }
                Err(e) => {
                    util::toast_error(&e.text());
                    ok.set_sensitive(true);
                }
            }
        }
    });
}

/// 来源的说明（网页版 io.tips.* 是按上传写的，客户端改成本机路径的说明）。
pub fn tip_for(kind: &str) -> String {
    let key = format!("linux.io.tips.{kind}");
    if crate::core::strings::has(&key) {
        tr(&key)
    } else {
        tr(&format!("io.tips.{kind}"))
    }
}

/// Notion API 导入的进度：轮询服务端任务，完成后显示报告。
fn job_dialog(ws: &str, space: &str, job: Value) {
    let (ws, space) = (ws.to_string(), space.to_string());
    glib::spawn_future_local(async move {
        let id = api::s(&job, "id").to_string();
        let d = dialogs::Dialog::new(None, &tr("io.importTitle"), 520);
        let phase = util::label(&tr("io.phase.queued"));
        let bar = gtk::ProgressBar::new();
        let current = util::muted("");
        util::ellipsize(&current);
        let result = util::vbox(8);
        d.content.append(&phase);
        d.content.append(&bar);
        d.content.append(&current);
        d.content.append(&result);
        d.content.append(&util::muted(&tr("io.background")));
        let close = d.add_button(&tr("io.hide"), "close", "");
        let open = d.add_button(&tr("io.openResult"), "open", "primary");
        open.set_visible(false);
        let alive = Rc::new(std::cell::Cell::new(true));
        let last: Rc<RefCell<Value>> = Rc::new(RefCell::new(job));
        {
            let (alive, last, ws, space, id) = (alive.clone(), last.clone(), ws.clone(), space.clone(), id.clone());
            let (phase, bar, current, result, open, close) = (phase.clone(), bar.clone(), current.clone(), result.clone(), open.clone(), close.clone());
            glib::spawn_future_local(async move {
                loop {
                    glib::timeout_future(std::time::Duration::from_secs(1)).await;
                    let r = api::get(&ws, &format!("/api/import/{}", api::enc(&id))).await;
                    let Ok(r) = r else { continue };
                    let j = r.get("job").cloned().unwrap_or(Value::Null);
                    last.replace(j.clone());
                    let p = j.get("progress").cloned().unwrap_or(Value::Null);
                    let status = api::s(&j, "status").to_string();
                    let done = status == "done" || status == "failed";
                    if alive.get() {
                        let ph = api::s(&p, "phase");
                        phase.set_text(&super::settings::tr_or(&format!("io.phase.{}", if ph.is_empty() { "queued" } else { ph }), ph));
                        let total = api::f(&p, "total");
                        if total > 0.0 {
                            bar.set_fraction((api::f(&p, "done") / total).clamp(0.0, 1.0));
                        } else {
                            bar.pulse();
                        }
                        current.set_text(api::s(&p, "current"));
                    }
                    if done {
                        let _ = ctx().load_tree(&space, true).await;
                        let report = j.get("report").cloned().unwrap_or(Value::Null);
                        if alive.get() {
                            phase.set_text(&tr(if status == "done" { "io.doneToast" } else { "io.failedToast" }));
                            bar.set_fraction(1.0);
                            crate::features::workspace::fill_report(&result, &report);
                            open.set_visible(status == "done");
                            close.set_label(&tr("common.close"));
                        } else if status == "done" {
                            util::toast_ok(&tr("io.doneToast"));
                        } else {
                            let e = api::s(&report, "error");
                            util::toast_error(&format!("{}{}", tr("io.failedToast"), if e.is_empty() { String::new() } else { format!("：{e}") }));
                        }
                        return;
                    }
                }
            });
        }
        let r = d.run().await;
        alive.set(false);
        d.close();
        if r.as_deref() == Some("open") {
            let rid = api::arr(&last.borrow().get("report").cloned().unwrap_or(Value::Null), "root_ids").first().and_then(Value::as_str).map(String::from);
            if let (Some(id), Some(m)) = (rid, crate::app::main()) {
                m.workbench.open_page(&id, false);
            }
        }
    });
}

/// 导出对话框。
pub fn export_dialog(page: &str, has_children: bool) {
    let page = page.to_string();
    glib::spawn_future_local(async move {
        let ws = ctx().active();
        let d = dialogs::Dialog::new(None, &tr("io.exportTitle"), 420);
        let fmt = util::Segmented::new(&[("md", "Markdown"), ("html", "HTML")], "md");
        d.content.append(&super::settings::row(&tr("io.format"), "", &fmt.widget));
        let children = gtk::Switch::new();
        children.set_active(has_children);
        d.content.append(&super::settings::row(&tr("io.includeChildren"), &tr("io.exportTip"), &children));
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("io.download"), "ok", "primary");
        d.set_default(&ok);
        if d.run().await.as_deref() != Some("ok") {
            d.close();
            return;
        }
        let f = fmt.value();
        let with_children = children.is_active();
        d.close();
        let title = ctx().page(&page).map(|p| p.title).filter(|t| !t.is_empty()).unwrap_or_else(|| tr("common.untitled"));
        let safe: String = title.chars().map(|c| if "/\\:*?\"<>|".contains(c) || c.is_control() { '_' } else { c }).collect();
        let zip = with_children && has_children;
        let suggested = format!("{safe}.{}", if zip { "zip" } else { &f });
        let Some(dest) = dialogs::save_file(None, &tr("io.exportTitle"), &suggested, &[]).await else { return };
        let mut q = Map::new();
        q.insert("format".into(), json!(f));
        if with_children {
            q.insert("children".into(), json!("1"));
        }
        // 核心的 api.save 把接口响应流式写到本机文件夹（大导出不经 RPC 传内容）；保存对话框已确认覆盖，先删旧文件，免得核心另存为「 (2)」
        let dir = dest.parent().map(|p| p.to_path_buf()).unwrap_or_default();
        let name = dest.file_name().map(|n| n.to_string_lossy().to_string()).unwrap_or_default();
        if dest.exists() {
            let _ = std::fs::remove_file(&dest);
        }
        let path = format!("/api/pages/{}/export", api::enc(&page));
        match call("api.save", json!({"ws": ws, "path": path, "query": Value::Object(q.clone()), "to": dir.to_string_lossy(), "name": name})).await {
            Ok(r) => {
                let p = api::s(&r, "path");
                util::toast_ok(&trf!("linux.io.exported", path = if p.is_empty() { dest.to_string_lossy().to_string() } else { p.to_string() }));
                return;
            }
            // 老核心没有 api.save（bad_request：未知方法）时退回经 RPC 取内容
            Err(e) if e.code != "bad_request" && e.code != "not_implemented" => {
                util::toast_error(&e.text());
                return;
            }
            Err(_) => {}
        }
        let r = call("api", json!({"ws": ws, "method": "GET", "path": format!("/api/pages/{}/export", api::enc(&page)), "query": Value::Object(q), "timeout_ms": 600000})).await;
        let r = match r {
            Ok(r) => r,
            Err(e) => {
                util::toast_error(&e.text());
                return;
            }
        };
        let body = r.get("body").cloned().unwrap_or(Value::Null);
        let ctype = r.get("headers").map(|h| api::s(h, "content-type").to_string()).unwrap_or_default();
        let bytes: Vec<u8> = if let Some(b) = body.get("$base64").and_then(Value::as_str) {
            glib::base64_decode(b)
        } else if let Some(t) = body.get("$text").and_then(Value::as_str) {
            t.as_bytes().to_vec()
        } else if let Some(t) = body.as_str() {
            t.as_bytes().to_vec()
        } else {
            body.to_string().into_bytes()
        };
        let mut dest = dest;
        if ctype.contains("zip") && dest.extension().map(|e| e != "zip").unwrap_or(true) {
            dest.set_extension("zip");
        }
        match std::fs::write(&dest, &bytes) {
            Ok(()) => util::toast_ok(&trf!("linux.io.exported", path = dest.to_string_lossy())),
            Err(e) => util::toast_error(&e.to_string()),
        }
    });
}
