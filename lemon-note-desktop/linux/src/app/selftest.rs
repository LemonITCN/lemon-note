//! 界面自测（docs/desktop.md §14.8、§17）：`LemonNote --selftest-ui <输出目录> [--vault <测试仓库>]`。
//!
//! 用临时数据目录启动真实核心，打开测试仓库（没给就新建一个并经接口建示例页面：各种块、一个 400 块的大页面、
//! 子页面、数据库），然后：
//! 1. 依次截图主窗口（页面、大页面、深色、数据库、图谱、右侧面板）、设置窗口、快速切换、命令面板；
//! 2. 编辑冒烟：在第一个段落里输入文字、回车拆块（edit.apply），检查块数与提交；
//! 3. 内存：打开 / 关闭大页面 50 次、在两个仓库之间切换 20 次，前后各取资源计数与进程私有内存（先整理堆），
//!    判定 §14.8：内存差 < 10 MB、页面 / 块 / 文本视图与位图计数回到起点。
//!
//! 截图用 `gtk::WidgetPaintable` + `GskRenderer::render_texture`（只在 Xvfb 等虚拟显示上跑，不截真实屏幕）。

use std::path::{Path, PathBuf};
use std::rc::Rc;
use std::time::{Duration, Instant};

use gtk::prelude::*;
use gtk::{glib, graphene};
use serde_json::{json, Value};

use super::{MainWindow, VERSION};
use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{api, rescount, strings};
use crate::features::editor::fracidx;

struct Report {
    out: PathBuf,
    pages: Vec<Value>,
    checks: Vec<Value>,
    memory: Value,
}

impl Report {
    async fn shot(&mut self, name: &str, w: &impl IsA<gtk::Widget>) {
        let w = w.as_ref().clone();
        settle(&w, 300).await;
        let file = format!("{name}.png");
        match capture(&w, &self.out.join(&file)) {
            Ok((pw, ph)) => {
                eprintln!("selftest: shot {name} ok");
                self.pages.push(json!({"name": name, "file": file, "w": pw, "h": ph, "ok": true}));
            }
            Err(e) => {
                eprintln!("selftest: shot {name} FAIL {e}");
                self.pages.push(json!({"name": name, "ok": false, "error": e}));
            }
        }
    }

    fn check(&mut self, name: &str, r: Result<String, String>) {
        eprintln!("selftest: {name} {}", if r.is_ok() { "ok" } else { "FAIL" });
        match r {
            Ok(d) => self.checks.push(json!({"name": name, "ok": true, "detail": d})),
            Err(e) => self.checks.push(json!({"name": name, "ok": false, "error": e})),
        }
    }

    fn write(&self, started: Instant, fatal: Option<&str>) -> bool {
        let failed: Vec<&str> = self.pages.iter().chain(self.checks.iter()).filter(|p| p["ok"] != json!(true)).filter_map(|p| p["name"].as_str()).collect();
        let ok = fatal.is_none() && failed.is_empty();
        let rep = json!({
            "ok": ok,
            "ui": "linux",
            "version": VERSION,
            "gtk": format!("{}.{}.{}", gtk::major_version(), gtk::minor_version(), gtk::micro_version()),
            "install_kind": super::application::install_kind(),
            "duration_ms": started.elapsed().as_millis() as u64,
            "error": fatal,
            "failed": failed,
            "pages": self.pages,
            "checks": self.checks,
            "memory": self.memory,
            "resources": rescount::snapshot(),
            "missing_strings": strings::missing(),
        });
        let _ = std::fs::create_dir_all(&self.out);
        let _ = std::fs::write(self.out.join("report.json"), serde_json::to_vec_pretty(&rep).unwrap_or_default());
        ok
    }
}

pub fn fail(out: &Path, e: &str) {
    let _ = std::fs::create_dir_all(out);
    let _ = std::fs::write(out.join("report.json"), serde_json::to_vec_pretty(&json!({"ok": false, "error": e})).unwrap_or_default());
    eprintln!("selftest: 启动失败：{e}");
    std::process::exit(2);
}

/// 等 `ms` 毫秒，再等窗口画两帧。
async fn settle(w: &gtk::Widget, ms: u64) {
    if ms > 0 {
        glib::timeout_future(Duration::from_millis(ms)).await;
    }
    let (tx, rx) = async_channel::bounded::<()>(1);
    let n = Rc::new(std::cell::Cell::new(0));
    let id = w.add_tick_callback(move |_, _| {
        n.set(n.get() + 1);
        if n.get() >= 2 {
            let _ = tx.try_send(());
            return glib::ControlFlow::Break;
        }
        glib::ControlFlow::Continue
    });
    if glib::future_with_timeout(Duration::from_millis(1500), rx.recv()).await.is_err() {
        id.remove();
    }
}

async fn wait_until(secs: u64, f: impl Fn() -> bool) -> bool {
    let end = Instant::now() + Duration::from_secs(secs);
    while Instant::now() < end {
        if f() {
            return true;
        }
        glib::timeout_future(Duration::from_millis(100)).await;
    }
    f()
}

fn capture(w: &gtk::Widget, path: &Path) -> Result<(i32, i32), String> {
    let (width, height) = (w.width(), w.height());
    if width <= 0 || height <= 0 {
        return Err("widget has no size (not mapped)".into());
    }
    let paintable = gtk::WidgetPaintable::new(Some(w));
    let snap = gtk::Snapshot::new();
    paintable.snapshot(&snap, width as f64, height as f64);
    let node = snap.to_node().ok_or("empty render node")?;
    let native = w.native().ok_or("widget has no native")?;
    let renderer = native.renderer().ok_or("no renderer")?;
    let tex = renderer.render_texture(&node, Some(&graphene::Rect::new(0.0, 0.0, width as f32, height as f32)));
    tex.save_to_png(path).map_err(|e| e.to_string())?;
    Ok((width, height))
}

fn toplevel(title: &str) -> Option<gtk::Window> {
    gtk::Window::list_toplevels().into_iter().filter_map(|w| w.downcast::<gtk::Window>().ok()).find(|w| w.is_visible() && w.title().map(|t| t.as_str() == title).unwrap_or(false))
}

fn visible_toplevels() -> Vec<gtk::Window> {
    gtk::Window::list_toplevels().into_iter().filter_map(|w| w.downcast::<gtk::Window>().ok()).filter(|w| w.is_visible()).collect()
}

// ---------- 示例内容 ----------

fn t(s: &str) -> Value {
    json!({"type": "text", "text": s})
}

fn para(id: usize, s: &str) -> Value {
    json!({"type": "paragraph", "attrs": {"id": format!("b{id:024}")}, "content": [t(s)]})
}

fn sample_blocks(child: &str) -> Vec<Value> {
    let mut n = 0;
    let mut id = || {
        n += 1;
        format!("s{n:025}")
    };
    vec![
        json!({"type": "heading", "attrs": {"id": id(), "level": 1}, "content": [t("柠檬笔记 Linux 客户端")]}),
        json!({"type": "paragraph", "attrs": {"id": id()}, "content": [t("这是自测页面：普通文字、"), {"type": "text", "text": "加粗", "marks": [{"type": "bold"}]}, t("、"), {"type": "text", "text": "斜体", "marks": [{"type": "italic"}]}, t("、"), {"type": "text", "text": "行内代码", "marks": [{"type": "code"}]}, t("、"), {"type": "text", "text": "高亮", "marks": [{"type": "highlight", "attrs": {"color": "yellow"}}]}, t("、链接与 #标签 。")]}),
        json!({"type": "callout", "attrs": {"id": id(), "icon": "icon:info/blue", "color": "blue_background"}, "content": [{"type": "paragraph", "attrs": {"id": id()}, "content": [t("标注框：每个文本块是一个原生文本视图，编辑命令走核心 edit.apply。")]}]}),
        json!({"type": "bulletList", "attrs": {"id": id()}, "content": [
            {"type": "listItem", "content": [{"type": "paragraph", "attrs": {"id": id()}, "content": [t("无序列表第一项")]}]},
            {"type": "listItem", "content": [{"type": "paragraph", "attrs": {"id": id()}, "content": [t("第二项")]}, {"type": "bulletList", "content": [{"type": "listItem", "content": [{"type": "paragraph", "attrs": {"id": id()}, "content": [t("嵌套项")]}]}]}]}
        ]}),
        json!({"type": "taskList", "attrs": {"id": id()}, "content": [
            {"type": "taskItem", "attrs": {"checked": true}, "content": [{"type": "paragraph", "attrs": {"id": id()}, "content": [t("已完成的待办")]}]},
            {"type": "taskItem", "attrs": {"checked": false}, "content": [{"type": "paragraph", "attrs": {"id": id()}, "content": [t("未完成的待办")]}]}
        ]}),
        json!({"type": "heading", "attrs": {"id": id(), "level": 2}, "content": [t("代码与表格")]}),
        json!({"type": "codeBlock", "attrs": {"id": id(), "language": "rust"}, "content": [t("fn main() {\n    println!(\"hello, lemon\");\n}")]}),
        json!({"type": "table", "attrs": {"id": id()}, "content": [
            {"type": "tableRow", "content": [{"type": "tableHeader", "content": [{"type": "paragraph", "content": [t("名称")]}]}, {"type": "tableHeader", "content": [{"type": "paragraph", "content": [t("说明")]}]}]},
            {"type": "tableRow", "content": [{"type": "tableCell", "content": [{"type": "paragraph", "content": [t("GTK 4")]}]}, {"type": "tableCell", "content": [{"type": "paragraph", "content": [t("界面")]}]}]}
        ]}),
        json!({"type": "toggle", "attrs": {"id": id(), "open": true}, "content": [{"type": "toggleTitle", "content": [t("折叠块（展开）")]}, {"type": "toggleBody", "content": [{"type": "paragraph", "attrs": {"id": id()}, "content": [t("折叠块里的内容")]}]}]}),
        json!({"type": "blockquote", "attrs": {"id": id()}, "content": [{"type": "paragraph", "attrs": {"id": id()}, "content": [t("引用：克制、留白、浅灰侧栏、内容居中。")]}]}),
        json!({"type": "horizontalRule", "attrs": {"id": id()}}),
        json!({"type": "mathBlock", "attrs": {"id": id(), "latex": "E = mc^2"}}),
        json!({"type": "mermaid", "attrs": {"id": id(), "code": "flowchart LR\n  A[开始] --> B{判断}\n  B -->|是| C[处理]\n  B -->|否| D[结束]"}}),
        json!({"type": "childPage", "attrs": {"id": id(), "pageId": child}}),
        json!({"type": "paragraph", "attrs": {"id": id()}}),
    ]
}

fn with_positions(blocks: Vec<Value>) -> Vec<Value> {
    let mut prev: Option<String> = None;
    blocks
        .into_iter()
        .map(|b| {
            let pos = fracidx::between(prev.as_deref(), None);
            prev = Some(pos.clone());
            let id = b["attrs"]["id"].as_str().unwrap_or("").to_string();
            json!({"id": id, "type": b["type"], "position": pos, "data": b})
        })
        .collect()
}

async fn seed(ws: &str, space: &str) -> Result<(String, String, String), String> {
    let child = api::post(ws, "/api/pages", json!({"space_id": space, "title": "子页面"})).await.map_err(|e| e.text())?;
    let child_id = api::s(child.get("page").unwrap_or(&Value::Null), "id").to_string();
    let welcome = api::post(ws, "/api/pages", json!({"space_id": space, "title": "欢迎", "icon": "icon:logo/yellow", "blocks": with_positions(sample_blocks(&child_id))})).await.map_err(|e| e.text())?;
    let welcome_id = api::s(welcome.get("page").unwrap_or(&Value::Null), "id").to_string();
    let _ = api::post(ws, &format!("/api/pages/{}/move", api::enc(&child_id)), json!({"space_id": space, "parent_id": welcome_id})).await;
    let mut big = Vec::new();
    for i in 0..400 {
        if i % 40 == 0 {
            big.push(json!({"type": "heading", "attrs": {"id": format!("h{i:025}"), "level": 2}, "content": [t(&format!("第 {} 节", i / 40 + 1))]}));
        } else {
            big.push(para(i, &format!("第 {i} 段：大页面用来测试虚拟化——只为可见区域上下各多一屏建原生视图，滚出去的块视图释放，页面关闭后资源计数回到起点。")));
        }
    }
    let bigp = api::post(ws, "/api/pages", json!({"space_id": space, "title": "大页面（400 块）", "blocks": with_positions(big)})).await.map_err(|e| e.text())?;
    let big_id = api::s(bigp.get("page").unwrap_or(&Value::Null), "id").to_string();
    let icons = ["icon:calendar/green", "icon:bookmark/orange", "icon:comment/blue"];
    for (i, title) in ["项目计划", "读书笔记", "会议记录"].iter().enumerate() {
        let icon = icons[i];
        let _ = api::post(ws, "/api/pages", json!({"space_id": space, "title": title, "icon": icon})).await;
    }
    let db = api::post(ws, "/api/databases", json!({"space_id": space, "title": "任务看板"})).await.map_err(|e| e.text())?;
    let db_id = api::s(db.get("page").unwrap_or(&Value::Null), "id").to_string();
    for title in ["设计主窗口", "实现编辑器", "内存自测"] {
        let _ = api::post(ws, &format!("/api/databases/{}/rows", api::enc(&db_id)), json!({"title": title, "props": {}})).await;
    }
    Ok((welcome_id, big_id, db_id))
}

async fn open_ws(path: &Path) -> Result<String, String> {
    let r = match call("ws.open_vault", json!({"path": path.to_string_lossy(), "create": true, "activate": false})).await {
        // 测试仓库刚被另一台机器（宿主机上的转换）打开过：自测里直接接管
        Err(e) if e.code == "vault_locked" => call("ws.open_vault", json!({"path": path.to_string_lossy(), "create": true, "activate": false, "take_over": true})).await,
        r => r,
    }
    .map_err(|e| format!("{} ({})", e.text(), e.code))?;
    let id = r.get("ws").and_then(|w| w.get("id").or(Some(w))).and_then(Value::as_str).unwrap_or("").to_string();
    if id.is_empty() {
        return Err(format!("ws.open_vault 没有返回 id：{r}"));
    }
    Ok(id)
}

fn rgba_key(c: &gtk::gdk::RGBA) -> String {
    format!("{:.0},{:.0},{:.0},{:.2}", c.red() * 255.0, c.green() * 255.0, c.blue() * 255.0, c.alpha())
}

/// 切换深浅色若干次：每次等新调色板到位、重内容重画后核对——本地调色板的 text 与核心 `core.palette` 一致；
/// 公式字形的颜色等于当前 text；同一主题两次出现时场景里的文字颜色集合相同，与另一主题的不同（没有残留旧主题的绘制）。
async fn theme_round_trip(m: &Rc<MainWindow>, rep: &mut Report) -> Result<String, String> {
    use crate::core::palette;
    use std::collections::{BTreeSet, HashMap};
    let mut want_text: HashMap<&str, String> = HashMap::new();
    for t in ["light", "dark"] {
        let p = call("core.palette", json!({"theme": t, "accent": palette::accent_name()})).await.map_err(|e| e.text())?;
        let c = p.get("colors").unwrap_or(&p).get("text").and_then(Value::as_str).and_then(palette::parse).ok_or("core.palette 没有 text")?;
        want_text.insert(t, rgba_key(&c));
    }
    let mut seen: HashMap<&str, BTreeSet<String>> = HashMap::new();
    let mut notes = Vec::new();
    for (i, t) in ["dark", "light", "dark", "light"].into_iter().enumerate() {
        ctx().update_settings(json!({"theme": t}));
        super::application::apply_appearance(&ctx().settings(), true);
        let want = want_text[t].clone();
        let other: &str = if t == "dark" { "light" } else { "dark" };
        let prev_other = seen.get(other).cloned();
        let ok = |w: &str| -> bool {
            if rgba_key(&palette::color("text")) != w {
                return false;
            }
            let cols = crate::widgets::scene::live_text_colors();
            let glyph_ok = cols.iter().filter(|(k, _)| *k == "glyph").all(|(_, c)| rgba_key(c) == w);
            let set: BTreeSet<String> = cols.iter().map(|(_, c)| rgba_key(c)).collect();
            glyph_ok && prev_other.as_ref().map(|p| *p != set || set.is_empty()).unwrap_or(true)
        };
        let done = wait_until(10, || ok(&want)).await;
        settle(m.window.upcast_ref(), 400).await;
        let cols = crate::widgets::scene::live_text_colors();
        let set: BTreeSet<String> = cols.iter().map(|(_, c)| rgba_key(c)).collect();
        let glyphs = cols.iter().filter(|(k, _)| *k == "glyph").count();
        if !done {
            return Err(format!("第 {} 次切到 {t}：10 秒内调色板或重内容颜色没有到位（text {} 应为 {want}，场景颜色 {:?}）", i + 1, rgba_key(&palette::color("text")), set));
        }
        if glyphs == 0 {
            return Err(format!("第 {} 次切到 {t}：页面上没有找到公式字形", i + 1));
        }
        if let Some(prev) = seen.get(t) {
            if *prev != set {
                return Err(format!("第 {} 次切到 {t}：场景文字颜色与上次同一主题不同（{:?} / {:?}）", i + 1, prev, set));
            }
        }
        if i == 0 {
            rep.shot("12-dark", &m.window).await;
        }
        notes.push(format!("{t}: {} 种文字颜色、{glyphs} 个公式字形", set.len()));
        seen.insert(t, set);
    }
    Ok(notes.join("；"))
}

async fn activate(m: &Rc<MainWindow>, id: &str) -> Result<(), String> {
    m.workbench.save_layout();
    m.workbench.clear();
    crate::widgets::image::clear();
    ctx().activate(id).await.map_err(|e| format!("{} ({})", e.text(), e.code))?;
    m.on_workspace_opened();
    Ok(())
}

fn mem() -> (u64, u64) {
    rescount::trim_heap();
    (rescount::private_bytes(), rescount::rss_bytes())
}

fn counts() -> Value {
    json!(rescount::snapshot())
}

/// 视图类计数（打开 / 关闭后应回到起点）。
fn view_counts() -> Vec<(String, i64)> {
    ["page_view", "editor", "block_view", "text_view", "scene", "bitmap", "db_view", "tab_view"].iter().map(|k| (k.to_string(), rescount::get(k))).collect()
}

pub async fn run(m: Rc<MainWindow>, out: PathBuf, data: PathBuf, vault: Option<PathBuf>) {
    let started = Instant::now();
    let _ = std::fs::create_dir_all(&out);
    let mut rep = Report { out: out.clone(), pages: vec![], checks: vec![], memory: Value::Null };
    m.window.set_default_size(1440, 900);
    m.window.present();
    crate::app::tray::init();

    // 两个仓库：A（测试仓库或新建示例），B（空仓库，切换工作区用）
    let given = vault.is_some();
    let path_a = vault.clone().unwrap_or_else(|| data.join("vault-a"));
    let path_b = data.join("vault-b");
    let a = match open_ws(&path_a).await {
        Ok(a) => a,
        Err(e) => {
            rep.check("open_vault", Err(e.clone()));
            rep.write(started, Some(&e));
            quit(&m);
            return;
        }
    };
    let b = open_ws(&path_b).await;
    rep.check("open_vault", Ok(format!("{}", path_a.display())));
    let _ = ctx().reload_workspaces().await;
    if let Err(e) = activate(&m, &a).await {
        rep.check("activate", Err(e.clone()));
        rep.write(started, Some(&e));
        quit(&m);
        return;
    }
    let space = ctx().current_space().map(|s| s.space.id).unwrap_or_default();
    let (welcome, big, db) = if given {
        // 真实仓库：取页面树里正文最长的一页当大页面，第一个页面当首页
        let pages = ctx().all_pages();
        let first = ctx().children(&space, "").into_iter().find(|p| !p.is_file() && !p.is_db()).map(|p| p.id).unwrap_or_default();
        let dbp = pages.iter().find(|p| p.is_db()).map(|p| p.id.clone()).unwrap_or_default();
        let mut best = (first.clone(), 0usize);
        for p in pages.iter().filter(|p| !p.is_db()).take(400) {
            if let Ok(v) = api::get(&ctx().active(), &format!("/api/pages/{}", api::enc(&p.id))).await {
                let n = api::arr(&v, "blocks").len();
                if n > best.1 {
                    best = (p.id.clone(), n);
                }
            }
        }
        rep.check("vault_pages", Ok(format!("{} pages, biggest {} blocks", pages.len(), best.1)));
        (first, best.0, dbp)
    } else {
        match seed(&a, &space).await {
            Ok(x) => {
                let _ = ctx().load_tree(&space, true).await;
                rep.check("seed", Ok("示例页面已建".into()));
                x
            }
            Err(e) => {
                rep.check("seed", Err(e));
                (String::new(), String::new(), String::new())
            }
        }
    };

    // ---------- 截图 ----------
    if flag("LN_BIG_FIRST") && !big.is_empty() {
        m.workbench.open_page(&big, false);
        wait_until(6, || m.workbench.active_page().map(|p| p.editor.borrow().is_some()).unwrap_or(false)).await;
        settle(m.window.upcast_ref(), 800).await;
        if let Some(p) = m.workbench.active_page() {
            let e = p.editor.borrow().clone();
            if let Some(lf) = e.and_then(|e| e.rows.borrow()[0].view.as_ref().and_then(|v| v.leaves.first().cloned())) {
                let b = lf.tv.buffer();
                let (y, h) = lf.tv.line_yrange(&b.start_iter());
                let vr = lf.tv.visible_rect();
                let loc = lf.tv.iter_location(&b.start_iter());
                let (_, nat, _, _) = lf.tv.measure(gtk::Orientation::Vertical, 708);
                eprintln!("selftest: BIGFIRST leaf tv {}x{} yrange {y},{h} visible {:?} loc {:?} measure_nat {nat} realized {} drawable {}", lf.tv.width(), lf.tv.height(), (vr.x(), vr.y(), vr.width(), vr.height()), (loc.x(), loc.y(), loc.width(), loc.height()), lf.tv.is_realized(), lf.tv.is_drawable());
            }
        }
        rep.shot("00-big-first", &m.window).await;
    }
    if !welcome.is_empty() {
        ctx().set_expanded(&welcome, true);
        m.workbench.open_page(&welcome, false);
        wait_until(6, || m.workbench.active_page().map(|p| p.editor.borrow().is_some()).unwrap_or(false)).await;
        rep.shot("01-page", &m.window).await;
        // 编辑冒烟：第一个段落末尾输入文字，再回车拆块
        if !flag("LN_SKIP_EDIT") {
            let r = edit_smoke(&m).await;
            rep.check("edit_smoke", r);
        }
        rep.shot("02-page-edited", &m.window).await;
        // 页面后半段：重内容（公式、Mermaid）由核心公共引擎绘制
        if let Some(p) = m.workbench.active_page() {
            p.scroll_fraction(1.0);
            wait_until(3, || false).await;
            rep.shot("02b-page-heavy", &m.window).await;
            p.scroll_fraction(0.0);
        }
        if !flag("LN_SKIP_RIGHT") {
            m.show_right("outline");
            rep.shot("03-right-outline", &m.window).await;
            m.show_right("info");
            rep.shot("04-right-info", &m.window).await;
            m.toggle_right();
        }
    }
    if !big.is_empty() {
        m.workbench.open_page(&big, !flag("LN_BIG_SAME_TAB"));
        wait_until(6, || m.workbench.active_page().map(|p| p.editor.borrow().is_some()).unwrap_or(false)).await;
        rep.shot("05-big-page", &m.window).await;
        if let Some(p) = m.workbench.active_page() {
            let e = p.editor.borrow().clone();
            if let Some(e) = e {
                let v = e.root.parent().map(|x| (x.width(), x.height())).unwrap_or_default();
                let sc = e.root.ancestor(gtk::ScrolledWindow::static_type()).and_downcast::<gtk::ScrolledWindow>();
                let va = sc.map(|s| { let a = s.vadjustment(); (a.value(), a.upper(), a.page_size()) });
                let built: Vec<usize> = e.rows.borrow().iter().enumerate().filter(|(_, r)| r.view.is_some()).map(|(i, _)| i).collect();
                eprintln!("selftest: big page editor root {}x{} parent {:?} rows {} vadj {:?} built {:?}", e.root.width(), e.root.height(), v, e.rows.borrow().len(), va, &built[..built.len().min(60)]);
                if flag("LN_DEBUG_SHOTS") {
                    let first = e.rows.borrow()[0].view.as_ref().map(|v| v.root.clone());
                    if let Some(f) = first {
                        let hit = Rc::new(std::cell::Cell::new(false));
                        let h2 = hit.clone();
                        glib::idle_add_local_full(glib::Priority::from(119), move || {
                            h2.set(true);
                            glib::ControlFlow::Break
                        });
                        let hit_d = Rc::new(std::cell::Cell::new(false));
                        let h3 = hit_d.clone();
                        glib::idle_add_local_once(move || h3.set(true));
                        glib::timeout_future(Duration::from_millis(300)).await;
                        eprintln!("selftest: idle119 ran {} idle200 ran {}", hit.get(), hit_d.get());
                        for k in 0..2 {
                            glib::timeout_future(Duration::from_millis(500)).await;
                            eprintln!("selftest: t+{}ms first block {}x{} title-ish {:?}", (k + 1) * 500, f.width(), f.height(), p.page().get("title"));
                        }
                        if let Some(lf) = e.rows.borrow()[0].view.as_ref().and_then(|v| v.leaves.first().cloned()) {
                            let b = lf.tv.buffer();
                            eprintln!("selftest: leaf tv {}x{} text {:?} classes {:?} mapped {} parent {:?} {}x{}", lf.tv.width(), lf.tv.height(), b.text(&b.start_iter(), &b.end_iter(), true), lf.tv.css_classes(), lf.tv.is_mapped(), lf.tv.parent().map(|p| p.type_().name()), lf.tv.parent().map(|p| p.width()).unwrap_or(0), lf.tv.parent().map(|p| p.height()).unwrap_or(0));
                        }
                        eprintln!("selftest: first block {}x{} mapped {} visible {} child_visible {}", f.width(), f.height(), f.is_mapped(), f.is_visible(), f.is_child_visible());
                        rep.shot("dbg-first-block", &f).await;
                    }
                    if let Some(sc) = e.root.ancestor(gtk::ScrolledWindow::static_type()) {
                        rep.shot("dbg-scroller", &sc).await;
                        let mut c = sc.first_child();
                        while let Some(w) = c { eprintln!("selftest: scroller child {} {}x{} mapped {}", w.type_().name(), w.width(), w.height(), w.is_mapped()); c = w.next_sibling(); }
                    }
                }
            }
        }
        let built = rescount::get("block_view");
        let total = m.workbench.active_page().and_then(|p| p.editor.borrow().as_ref().map(|e| e.rows.borrow().len())).unwrap_or(0);
        rep.check("virtualization", if total > 100 && built < total as i64 { Ok(format!("{built} of {total} blocks have views")) } else { Err(format!("{built} of {total} blocks have views")) });
        m.workbench.close_active();
    }
    if !db.is_empty() {
        m.workbench.open_page(&db, true);
        settle(m.window.upcast_ref(), 1200).await;
        rep.shot("06-database", &m.window).await;
        m.workbench.close_active();
    }
    m.workbench.open_graph();
    settle(m.window.upcast_ref(), 1500).await;
    rep.shot("07-graph", &m.window).await;
    m.workbench.close_active();

    crate::features::obsidian::switcher::open_quick_switcher();
    settle(m.window.upcast_ref(), 800).await;
    if let Some(w) = visible_toplevels().into_iter().find(|w| w != m.window.upcast_ref::<gtk::Window>()) {
        rep.shot("08-quick-switcher", &w).await;
        w.close();
    }
    crate::features::obsidian::switcher::open_command_palette();
    settle(m.window.upcast_ref(), 800).await;
    if let Some(w) = visible_toplevels().into_iter().find(|w| w != m.window.upcast_ref::<gtk::Window>()) {
        rep.shot("09-command-palette", &w).await;
        w.close();
    }
    crate::features::settings::open(Some("appearance"));
    settle(m.window.upcast_ref(), 800).await;
    if let Some(w) = toplevel(&crate::core::tr("settings.title")) {
        rep.shot("10-settings-appearance", &w).await;
        crate::features::settings::open(Some("daily"));
        settle(m.window.upcast_ref(), 800).await;
        rep.shot("10b-settings-daily", &w).await;
        crate::features::settings::open(Some("about"));
        rep.shot("11-settings-about", &w).await;
        w.close();
    }
    // 深色 → 浅色 → 深色 → 浅色：每次切换后抽查调色板与重内容颜色（§14.8 跨端自查：浅色页面里不能按深色画）
    if !welcome.is_empty() {
        m.workbench.open_page(&welcome, false);
        wait_until(6, || m.workbench.active_page().map(|p| p.editor.borrow().is_some()).unwrap_or(false)).await;
        if let Some(p) = m.workbench.active_page() {
            p.scroll_fraction(1.0);
        }
        settle(m.window.upcast_ref(), 800).await;
    }
    let r = theme_round_trip(&m, &mut rep).await;
    rep.check("theme_switch_colors", r);
    if let Some(p) = m.workbench.active_page() {
        p.scroll_fraction(0.0);
    }
    settle(m.window.upcast_ref(), 600).await;

    // ---------- 内存：打开 / 关闭大页面 50 次 ----------
    let target = if big.is_empty() { welcome.clone() } else { big.clone() };
    let mut memory = json!({});
    if !target.is_empty() {
        for _ in 0..3 {
            open_close(&m, &target).await;
        }
        let before_counts = view_counts();
        let (p0, r0) = mem();
        let t0 = Instant::now();
        for i in 0..50 {
            open_close(&m, &target).await;
            if i % 10 == 9 {
                eprintln!("selftest: open/close {}", i + 1);
            }
        }
        settle(m.window.upcast_ref(), 500).await;
        let after_counts = view_counts();
        let (p1, r1) = mem();
        let leaked: Vec<String> = before_counts.iter().zip(after_counts.iter()).filter(|(a, b)| b.1 > a.1).map(|(a, b)| format!("{} {}→{}", a.0, a.1, b.1)).collect();
        let delta = p1 as i64 - p0 as i64;
        memory["open_close_50"] = json!({"private_before": p0, "private_after": p1, "private_delta": delta, "rss_before": r0, "rss_after": r1, "rss_delta": r1 as i64 - r0 as i64, "ms": t0.elapsed().as_millis() as u64, "counts_before": counts_map(&before_counts), "counts_after": counts_map(&after_counts)});
        rep.check("memory_open_close_50", if delta < 10 * 1024 * 1024 && leaked.is_empty() { Ok(format!("私有内存差 {:.2} MB", delta as f64 / 1048576.0)) } else { Err(format!("私有内存差 {:.2} MB；计数没回到起点：{}", delta as f64 / 1048576.0, leaked.join("，"))) });
    }

    // ---------- 内存：切换工作区 20 次 ----------
    match b {
        Ok(bid) => {
            let _ = activate(&m, &bid).await;
            let _ = activate(&m, &a).await;
            // 恢复标签是异步的：等计数连续两次不变再取起点，免得把还没建好的标签算成泄漏
            let mut before_counts = view_counts();
            for _ in 0..10 {
                settle(m.window.upcast_ref(), 300).await;
                let now = view_counts();
                if now == before_counts {
                    break;
                }
                before_counts = now;
            }
            let (p0, r0) = mem();
            let t0 = Instant::now();
            let mut errs = Vec::new();
            for i in 0..20 {
                let id = if i % 2 == 0 { &bid } else { &a };
                if let Err(e) = activate(&m, id).await {
                    errs.push(e);
                }
                settle(m.window.upcast_ref(), 150).await;
            }
            let mut after_counts = view_counts();
            for _ in 0..10 {
                settle(m.window.upcast_ref(), 300).await;
                let now = view_counts();
                if now == after_counts {
                    break;
                }
                after_counts = now;
            }
            let (p1, r1) = mem();
            let delta = p1 as i64 - p0 as i64;
            let leaked: Vec<String> = before_counts.iter().zip(after_counts.iter()).filter(|(a, b)| b.1 > a.1).map(|(a, b)| format!("{} {}→{}", a.0, a.1, b.1)).collect();
            memory["switch_ws_20"] = json!({"private_before": p0, "private_after": p1, "private_delta": delta, "rss_before": r0, "rss_after": r1, "rss_delta": r1 as i64 - r0 as i64, "ms": t0.elapsed().as_millis() as u64, "errors": errs, "counts_before": counts_map(&before_counts), "counts_after": counts_map(&after_counts)});
            rep.check("memory_switch_ws_20", if delta < 10 * 1024 * 1024 && errs.is_empty() && leaked.is_empty() { Ok(format!("私有内存差 {:.2} MB", delta as f64 / 1048576.0)) } else { Err(format!("私有内存差 {:.2} MB；{}；{}", delta as f64 / 1048576.0, leaked.join("，"), errs.join("；"))) });
            rep.shot("13-after-switch", &m.window).await;
        }
        Err(e) => rep.check("memory_switch_ws_20", Err(e)),
    }
    rep.memory = memory;
    let ok = rep.write(started, None);
    eprintln!("selftest: done {}", if ok { "ok" } else { "FAIL" });
    quit(&m);
}

/// 调试开关（环境变量非空才算开）。
fn flag(name: &str) -> bool {
    std::env::var(name).map(|v| !v.is_empty()).unwrap_or(false)
}

fn counts_map(c: &[(String, i64)]) -> Value {
    let mut m = serde_json::Map::new();
    for (k, v) in c {
        m.insert(k.clone(), json!(v));
    }
    Value::Object(m)
}

async fn open_close(m: &Rc<MainWindow>, page: &str) {
    m.workbench.open_page(page, true);
    let _ = wait_until(5, || m.workbench.active_page().map(|p| p.editor.borrow().is_some() || p.is_db()).unwrap_or(false)).await;
    settle(m.window.upcast_ref(), 60).await;
    // 滚到中间再关：让虚拟化建 / 释放一批块视图
    if let Some(p) = m.workbench.active_page() {
        let e = p.editor.borrow().clone();
        if let Some(e) = e {
            let id = e.rows.borrow().get(e.rows.borrow().len() / 2).map(|r| r.id.clone());
            if let Some(id) = id {
                e.reveal_block(&id);
            }
        }
    }
    settle(m.window.upcast_ref(), 60).await;
    m.workbench.close_active();
    settle(m.window.upcast_ref(), 30).await;
}

/// 编辑冒烟：第一个段落末尾输入文字（GTK 缓冲区插入，同用户打字），回车拆块走 edit.apply，等提交完成。
async fn edit_smoke(m: &Rc<MainWindow>) -> Result<String, String> {
    let p = m.workbench.active_page().ok_or("没有打开的页面")?;
    let e = p.editor.borrow().clone().ok_or("页面没有编辑器")?;
    let (bid, before) = {
        let rows = e.rows.borrow();
        let r = rows.iter().find(|r| api::s(&r.node, "type") == "paragraph").ok_or("没有段落")?;
        (r.id.clone(), rows.len())
    };
    e.focus_leaf(&bid, 0, None);
    settle(m.window.upcast_ref(), 100).await;
    let lf = e.rows.borrow().iter().find(|r| r.id == bid).and_then(|r| r.view.as_ref().and_then(|v| v.leaves.first().cloned())).ok_or("段落没有视图")?;
    let buf = lf.tv.buffer();
    buf.insert_at_cursor(" 自测输入");
    settle(m.window.upcast_ref(), 100).await;
    let txt = e.rows.borrow().iter().find(|r| r.id == bid).map(|r| r.node.to_string()).unwrap_or_default();
    if !txt.contains("自测输入") {
        return Err("输入没有写回块".into());
    }
    let sel = json!({"kind": "text", "block": bid, "leaf": 0, "anchor": crate::features::editor::text::to_u16(&buf, buf.char_count()), "head": crate::features::editor::text::to_u16(&buf, buf.char_count())});
    e.run(&bid, sel, "split", json!({}));
    let ok = wait_until(5, || e.rows.borrow().len() == before + 1).await;
    let committed = wait_until(8, || !e.dirty()).await;
    if !ok {
        return Err(format!("回车没有拆出新块（{} 块）", e.rows.borrow().len()));
    }
    Ok(format!("输入写回、回车拆块（{} → {} 块），提交{}", before, before + 1, if committed { "完成" } else { "未完成" }))
}

fn quit(m: &Rc<MainWindow>) {
    m.quitting.set(true);
    super::tray::shutdown();
    if let Some(app) = m.window.application() {
        app.quit();
    }
}
