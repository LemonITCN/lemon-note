//! 白板（docs/desktop.md §12.7）：数据是 Excalidraw 的 `{elements, appState, files}`（spec §8.3）。
//!
//! - 块里显示缩略图（`render.whiteboard {data, theme}`，不带视口 = 全部内容），标题栏有「编辑」，双击也进入全屏编辑。
//! - 全屏编辑窗口：画布平移（空白处拖动、中键拖、滚轮）与缩放（Ctrl+滚轮），视口变化最多每 16 ms 请求一次
//!   `render.whiteboard {data, theme, viewport:{x, y, zoom, w, h}, selected, editing}`，新场景回来前把旧场景按视口差平移缩放先画着；
//!   命中 `whiteboard.hit {data, x, y, tolerance, selected}`（画布坐标）→ `{id, handle}`；
//!   一切修改 `whiteboard.edit {data, op, args}` → `{data, changed}`。拖动中只画原生的临时外框 / 线条，松手才提交。
//! - 工具与快捷键同 Excalidraw：V 选择、R 矩形、D 菱形、O 椭圆、A 箭头、L 线、P 画笔、T 文字、I 图片、E 橡皮；
//!   Delete 删除、Ctrl+D 复制、Ctrl+Z / Ctrl+Shift+Z 撤销重做（本窗口内的数据快照）、Esc 取消选择、Ctrl+0 适应内容。
//! - 改动停 800 ms 交给编辑器（同网页版），关窗时再交一次。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use super::{render, RenderFail, Rendered};
use crate::core::rpc::call;
use crate::core::{icons, palette, tr};
use crate::widgets::scene::{self, Fit, Scene, SceneView};
use crate::widgets::util;

fn empty_board() -> Value {
    json!({"elements": [], "appState": {"viewBackgroundColor": "#ffffff"}, "files": {}})
}

fn data_of(attrs: &Value) -> Value {
    match attrs.get("data") {
        Some(Value::String(s)) => serde_json::from_str(s).unwrap_or_else(|_| empty_board()),
        Some(v) if v.is_object() => v.clone(),
        _ => empty_board(),
    }
}

fn live_elements(data: &Value) -> Vec<Value> {
    data.get("elements").and_then(Value::as_array).map(|a| a.iter().filter(|e| !e.get("isDeleted").and_then(Value::as_bool).unwrap_or(false)).cloned().collect()).unwrap_or_default()
}

/// 元素外框（画布坐标）。线 / 箭头 / 画笔按点算。
fn elem_bounds(e: &Value) -> (f64, f64, f64, f64) {
    let f = |k: &str| e.get(k).and_then(Value::as_f64).unwrap_or(0.0);
    let (x, y) = (f("x"), f("y"));
    if let Some(pts) = e.get("points").and_then(Value::as_array).filter(|p| !p.is_empty()) {
        let (mut x0, mut y0, mut x1, mut y1) = (f64::MAX, f64::MAX, f64::MIN, f64::MIN);
        for p in pts {
            let px = p.get(0).and_then(Value::as_f64).unwrap_or(0.0) + x;
            let py = p.get(1).and_then(Value::as_f64).unwrap_or(0.0) + y;
            x0 = x0.min(px);
            y0 = y0.min(py);
            x1 = x1.max(px);
            y1 = y1.max(py);
        }
        return (x0, y0, (x1 - x0).max(1.0), (y1 - y0).max(1.0));
    }
    let (w, h) = (f("width"), f("height"));
    (x.min(x + w), y.min(y + h), w.abs().max(1.0), h.abs().max(1.0))
}

fn content_bounds(data: &Value) -> Option<(f64, f64, f64, f64)> {
    let els = live_elements(data);
    if els.is_empty() {
        return None;
    }
    let (mut x0, mut y0, mut x1, mut y1) = (f64::MAX, f64::MAX, f64::MIN, f64::MIN);
    for e in &els {
        let (x, y, w, h) = elem_bounds(e);
        x0 = x0.min(x);
        y0 = y0.min(y);
        x1 = x1.max(x + w);
        y1 = y1.max(y + h);
    }
    Some((x0, y0, x1 - x0, y1 - y0))
}

// ---------- 块（缩略图） ----------

struct BlockState {
    ws: String,
    page: String,
    attrs: RefCell<Value>,
    view: Rc<SceneView>,
    title: gtk::Label,
    empty: gtk::Label,
    hint: gtk::Label,
    editable: bool,
    on_change: Rc<dyn Fn(Value)>,
}

pub fn block(ws: &str, page: &str, attrs: &Value, editable: bool, on_change: Rc<dyn Fn(Value)>) -> gtk::Widget {
    let root = util::vbox(0);
    root.add_css_class("ln-atom");
    root.add_css_class("ln-heavy");
    root.add_css_class("ln-board");
    let bar = util::hbox(6);
    bar.add_css_class("ln-board-bar");
    bar.append(&icons::image("whiteboard", 14));
    let title = gtk::Label::new(None);
    title.set_xalign(0.0);
    util::ellipsize(&title);
    title.set_hexpand(true);
    bar.append(&title);
    let open = util::button(Some("expand"), &tr(if editable { "common.edit" } else { "linux.heavy.view" }));
    open.add_css_class("ln-flat");
    bar.append(&open);
    root.append(&bar);
    let view = SceneView::new(Fit::Width);
    view.set_max_height(360.0);
    root.append(&view.area);
    let empty = util::muted(&tr("editor.whiteboard"));
    empty.set_halign(gtk::Align::Center);
    empty.set_margin_top(40);
    empty.set_margin_bottom(40);
    empty.set_visible(false);
    root.append(&empty);
    let hint = super::missing_hint();
    hint.set_visible(false);
    root.append(&hint);
    let st = Rc::new(BlockState { ws: ws.to_string(), page: page.to_string(), attrs: RefCell::new(attrs.clone()), view, title, empty, hint, editable, on_change });
    {
        let w = Rc::downgrade(&st);
        open.connect_clicked(move |_| {
            if let Some(s) = w.upgrade() {
                open_editor(&s);
            }
        });
        let click = gtk::GestureClick::new();
        let w = Rc::downgrade(&st);
        click.connect_released(move |_, n, _, _| {
            if n == 2 {
                if let Some(s) = w.upgrade() {
                    open_editor(&s);
                }
            }
        });
        root.add_controller(click);
    }
    super::on_theme_change(&st, refresh_thumb);
    refresh_thumb(&st);
    unsafe {
        root.set_data("ln-whiteboard-block", st.clone());
    }
    root.upcast()
}

fn refresh_thumb(st: &Rc<BlockState>) {
    let a = st.attrs.borrow().clone();
    let t = a.get("title").and_then(Value::as_str).unwrap_or("");
    st.title.set_text(if t.is_empty() { tr("editor.whiteboard") } else { t.to_string() }.as_str());
    let data = data_of(&a);
    if live_elements(&data).is_empty() {
        st.view.clear();
        st.view.area.set_visible(false);
        st.empty.set_visible(true);
        st.hint.set_visible(false);
        return;
    }
    st.empty.set_visible(false);
    let w = Rc::downgrade(st);
    glib::spawn_future_local(async move {
        let r = render("render.whiteboard", json!({"data": data, "theme": super::theme()})).await;
        let Some(st) = w.upgrade() else { return };
        match r {
            Ok(Rendered { scene: Some(s), .. }) => {
                st.hint.set_visible(false);
                st.view.area.set_visible(true);
                st.view.set_scene(s);
            }
            Ok(Rendered { error, .. }) => {
                st.view.area.set_visible(false);
                st.hint.set_text(&error.unwrap_or_else(|| tr("editor.renderError")));
                st.hint.set_visible(true);
            }
            Err(RenderFail::Missing) => {
                st.view.area.set_visible(false);
                st.hint.set_text(&crate::trf!("linux.heavy.board_count", n = live_elements(&data_of(&st.attrs.borrow())).len()));
                st.hint.set_visible(true);
            }
            Err(RenderFail::Other(e)) => {
                st.view.area.set_visible(false);
                st.hint.set_text(&e);
                st.hint.set_visible(true);
            }
        }
    });
}

// ---------- 全屏编辑 ----------

#[derive(Clone, Copy, Debug, PartialEq)]
struct Viewport {
    x: f64,
    y: f64,
    zoom: f64,
    w: f64,
    h: f64,
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum Tool {
    Select,
    Rect,
    Diamond,
    Ellipse,
    Arrow,
    Line,
    Pen,
    Text,
    Image,
    Eraser,
}

const TOOLS: [(Tool, &str, &str, char); 10] = [
    (Tool::Select, "wb:select", "linux.heavy.tool_select", 'v'),
    (Tool::Rect, "wb:rectangle", "linux.heavy.tool_rect", 'r'),
    (Tool::Diamond, "wb:diamond", "linux.heavy.tool_diamond", 'd'),
    (Tool::Ellipse, "wb:ellipse", "linux.heavy.tool_ellipse", 'o'),
    (Tool::Arrow, "wb:arrow", "linux.heavy.tool_arrow", 'a'),
    (Tool::Line, "wb:line", "linux.heavy.tool_line", 'l'),
    (Tool::Pen, "wb:pen", "linux.heavy.tool_pen", 'p'),
    (Tool::Text, "wb:text", "linux.heavy.tool_text", 't'),
    (Tool::Image, "wb:image", "linux.heavy.tool_image", 'i'),
    (Tool::Eraser, "wb:eraser", "linux.heavy.tool_eraser", 'e'),
];

#[derive(Clone, Debug)]
enum Drag {
    Pan { vp0: Viewport },
    Move { ids: Vec<String>, x0: f64, y0: f64, dx: f64, dy: f64 },
    Handle { id: String, handle: String, x0: f64, y0: f64, dx: f64, dy: f64 },
    Create { x0: f64, y0: f64, x1: f64, y1: f64, start_id: String },
    Pen { pts: Vec<(f64, f64)> },
    Marquee { x0: f64, y0: f64, x1: f64, y1: f64 },
    Erase { ids: Vec<String> },
}

struct Editor {
    window: glib::WeakRef<gtk::Window>,
    area: gtk::DrawingArea,
    fixed: gtk::Fixed,
    entry: gtk::Entry,
    status: gtk::Label,
    zoom_label: gtk::Label,
    tool_buttons: RefCell<Vec<(Tool, gtk::ToggleButton)>>,
    title: gtk::Entry,
    data: RefCell<Value>,
    original: RefCell<Value>,
    undo: RefCell<Vec<Value>>,
    redo: RefCell<Vec<Value>>,
    vp: Cell<Viewport>,
    scene: RefCell<Option<(Scene, Viewport)>>,
    selected: RefCell<Vec<String>>,
    editing: RefCell<String>,
    text_at: Cell<(f64, f64)>,
    tool: Cell<Tool>,
    drag: RefCell<Option<Drag>>,
    style: RefCell<Value>,
    render_busy: Cell<bool>,
    render_pending: Cell<bool>,
    render_timer: RefCell<Option<glib::SourceId>>,
    save_timer: RefCell<Option<glib::SourceId>>,
    edit_busy: Cell<bool>,
    missing: Cell<bool>,
    fitted: Cell<bool>,
    block: std::rc::Weak<BlockState>,
    _t: crate::core::rescount::Tracker,
}

fn open_editor(st: &Rc<BlockState>) {
    let data = data_of(&st.attrs.borrow());
    let window = gtk::Window::builder().title(tr("editor.whiteboard")).default_width(1280).default_height(820).build();
    window.add_css_class("ln-window");
    if let Some(p) = crate::app::main_window() {
        window.set_transient_for(Some(&p));
    }
    let hb = gtk::HeaderBar::new();
    let title = gtk::Entry::new();
    title.set_placeholder_text(Some(&tr("editor.whiteboard")));
    title.set_text(st.attrs.borrow().get("title").and_then(Value::as_str).unwrap_or(""));
    title.set_width_chars(24);
    title.set_sensitive(st.editable);
    hb.set_title_widget(Some(&title));
    let tip = util::info_tip(&tr("linux.heavy.board_keys"));
    hb.pack_end(&tip);
    window.set_titlebar(Some(&hb));

    let area = gtk::DrawingArea::new();
    area.set_hexpand(true);
    area.set_vexpand(true);
    area.set_focusable(true);
    area.add_css_class("ln-canvas");
    let overlay = gtk::Overlay::new();
    overlay.set_child(Some(&area));
    let fixed = gtk::Fixed::new();
    let entry = gtk::Entry::new();
    entry.set_visible(false);
    fixed.put(&entry, 0.0, 0.0);
    fixed.set_can_target(false);
    overlay.add_overlay(&fixed);
    overlay.set_measure_overlay(&fixed, false);
    // 工具栏（顶部居中）
    let toolbar = util::hbox(2);
    toolbar.add_css_class("ln-toolbar");
    toolbar.set_halign(gtk::Align::Center);
    toolbar.set_valign(gtk::Align::Start);
    toolbar.set_margin_top(10);
    overlay.add_overlay(&toolbar);
    // 右下：缩放比例与适应
    let corner = util::hbox(4);
    corner.add_css_class("ln-toolbar");
    corner.set_halign(gtk::Align::End);
    corner.set_valign(gtk::Align::End);
    corner.set_margin_end(12);
    corner.set_margin_bottom(12);
    let zout = util::icon_button("minus", &tr("linux.cmd.zoom_out"));
    let zoom_label = gtk::Label::new(Some("100%"));
    zoom_label.set_width_chars(5);
    let zin = util::icon_button("plus", &tr("linux.cmd.zoom_in"));
    let fit = util::icon_button("view:fit", &tr("linux.heavy.fit"));
    corner.append(&zout);
    corner.append(&zoom_label);
    corner.append(&zin);
    corner.append(&fit);
    overlay.add_overlay(&corner);
    let col = util::vbox(0);
    col.append(&overlay);
    let status = util::muted("");
    status.add_css_class("ln-small");
    status.set_margin_start(10);
    status.set_margin_bottom(4);
    col.append(&status);
    window.set_child(Some(&col));

    let ed = Rc::new(Editor {
        window: window.downgrade(),
        area: area.clone(),
        fixed,
        entry,
        status,
        zoom_label,
        tool_buttons: RefCell::new(Vec::new()),
        title: title.clone(),
        data: RefCell::new(data.clone()),
        original: RefCell::new(data),
        undo: RefCell::new(Vec::new()),
        redo: RefCell::new(Vec::new()),
        vp: Cell::new(Viewport { x: 0.0, y: 0.0, zoom: 1.0, w: 1280.0, h: 780.0 }),
        scene: RefCell::new(None),
        selected: RefCell::new(Vec::new()),
        editing: RefCell::new(String::new()),
        text_at: Cell::new((0.0, 0.0)),
        tool: Cell::new(Tool::Select),
        drag: RefCell::new(None),
        style: RefCell::new(json!({"strokeColor": "#1e1e1e", "backgroundColor": "transparent", "strokeWidth": 2, "fillStyle": "hachure", "roughness": 1, "fontSize": 20})),
        render_busy: Cell::new(false),
        render_pending: Cell::new(false),
        render_timer: RefCell::new(None),
        save_timer: RefCell::new(None),
        edit_busy: Cell::new(false),
        missing: Cell::new(false),
        fitted: Cell::new(false),
        block: Rc::downgrade(st),
        _t: crate::core::rescount::Tracker::new("scene_editor"),
    });
    super::on_theme_change(&ed, |e| e.request_render());
    // 工具按钮
    let mut first: Option<gtk::ToggleButton> = None;
    for (tool, icon, key, sc) in TOOLS {
        let b = gtk::ToggleButton::new();
        b.set_child(Some(&icons::image(icon, 18)));
        b.set_tooltip_text(Some(&format!("{}  {}", tr(key), sc.to_ascii_uppercase())));
        if let Some(f) = &first {
            b.set_group(Some(f));
        } else {
            first = Some(b.clone());
            b.set_active(true);
        }
        b.set_sensitive(st.editable || tool == Tool::Select);
        let w = Rc::downgrade(&ed);
        b.connect_toggled(move |b| {
            if b.is_active() {
                if let Some(e) = w.upgrade() {
                    e.set_tool(tool);
                }
            }
        });
        toolbar.append(&b);
        ed.tool_buttons.borrow_mut().push((tool, b));
    }
    let sep = util::hbox(0);
    sep.set_size_request(1, 20);
    sep.add_css_class("ln-menu-sep");
    toolbar.append(&sep);
    let style_btn = util::icon_button("palette", &tr("editor.color"));
    style_btn.set_sensitive(st.editable);
    {
        let w = Rc::downgrade(&ed);
        style_btn.connect_clicked(move |b| {
            if let Some(e) = w.upgrade() {
                e.style_popup(b);
            }
        });
    }
    toolbar.append(&style_btn);
    let front = util::icon_button("arrow-up", &tr("linux.heavy.bring_front"));
    let back = util::icon_button("arrow-down", &tr("linux.heavy.send_back"));
    let dup = util::icon_button("duplicate", &tr("editor.duplicateBlock"));
    let del = util::icon_button("trash", &tr("common.delete"));
    for (b, op) in [(&front, "order_front"), (&back, "order_back"), (&dup, "duplicate"), (&del, "delete")] {
        b.set_sensitive(st.editable);
        let w = Rc::downgrade(&ed);
        b.connect_clicked(move |_| {
            if let Some(e) = w.upgrade() {
                e.op_selected(op);
            }
        });
        toolbar.append(b);
    }
    {
        let w = Rc::downgrade(&ed);
        zin.connect_clicked(move |_| {
            if let Some(e) = w.upgrade() {
                e.zoom_at(1.2, None);
            }
        });
        let w = Rc::downgrade(&ed);
        zout.connect_clicked(move |_| {
            if let Some(e) = w.upgrade() {
                e.zoom_at(1.0 / 1.2, None);
            }
        });
        let w = Rc::downgrade(&ed);
        fit.connect_clicked(move |_| {
            if let Some(e) = w.upgrade() {
                e.fit();
            }
        });
        let w = Rc::downgrade(&ed);
        title.connect_changed(move |_| {
            if let Some(e) = w.upgrade() {
                e.schedule_save();
            }
        });
    }
    {
        let w = Rc::downgrade(&ed);
        area.set_draw_func(move |_, cr, width, height| {
            if let Some(e) = w.upgrade() {
                e.draw(cr, width as f64, height as f64);
            }
        });
        let w = Rc::downgrade(&ed);
        area.connect_resize(move |_, width, height| {
            if let Some(e) = w.upgrade() {
                let mut vp = e.vp.get();
                let first = !e.fitted.replace(true);
                vp.w = width as f64;
                vp.h = height as f64;
                e.vp.set(vp);
                if first {
                    e.fit();
                } else {
                    e.request_render();
                }
            }
        });
    }
    ed.install_input(st.editable);
    {
        let w = Rc::downgrade(&ed);
        window.connect_close_request(move |_| {
            if let Some(e) = w.upgrade() {
                e.finish_text(true);
                e.save_now();
                for t in [e.render_timer.borrow_mut().take(), e.save_timer.borrow_mut().take()].into_iter().flatten() {
                    t.remove();
                }
                e.scene.replace(None);
            }
            glib::Propagation::Proceed
        });
    }
    unsafe {
        window.set_data("ln-whiteboard-editor", ed.clone());
    }
    window.maximize();
    window.present();
    area.grab_focus();
}

impl Editor {
    fn editable(&self) -> bool {
        self.block.upgrade().map(|b| b.editable).unwrap_or(false)
    }

    fn set_tool(&self, t: Tool) {
        self.tool.set(t);
        let cursor = match t {
            Tool::Select => "default",
            Tool::Text => "text",
            Tool::Eraser => "cell",
            _ => "crosshair",
        };
        self.area.set_cursor_from_name(Some(cursor));
        if t == Tool::Image {
            if let Some(me) = self.weak_self() {
                me.insert_image();
            }
        }
    }

    fn weak_self(&self) -> Option<Rc<Editor>> {
        let w = self.window.upgrade()?;
        unsafe { w.data::<Rc<Editor>>("ln-whiteboard-editor").map(|p| p.as_ref().clone()) }
    }

    fn select_tool(&self, t: Tool) {
        for (tool, b) in self.tool_buttons.borrow().iter() {
            if *tool == t {
                b.set_active(true);
            }
        }
    }

    fn to_canvas(&self, sx: f64, sy: f64) -> (f64, f64) {
        let vp = self.vp.get();
        (sx / vp.zoom + vp.x, sy / vp.zoom + vp.y)
    }

    fn to_screen(&self, cx: f64, cy: f64) -> (f64, f64) {
        let vp = self.vp.get();
        ((cx - vp.x) * vp.zoom, (cy - vp.y) * vp.zoom)
    }

    // ---------- 渲染 ----------

    /// 视口或数据变了：最多每 16 ms 请求一次；进行中的请求回来后若又有变化再补一次。
    fn request_render(self: &Rc<Self>) {
        self.zoom_label.set_text(&format!("{}%", (self.vp.get().zoom * 100.0).round()));
        self.area.queue_draw();
        if self.render_busy.get() || self.render_timer.borrow().is_some() {
            self.render_pending.set(true);
            return;
        }
        let w = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(16), move || {
            if let Some(e) = w.upgrade() {
                e.render_timer.replace(None);
                e.do_render();
            }
        });
        self.render_timer.replace(Some(id));
    }

    fn do_render(self: &Rc<Self>) {
        if self.missing.get() {
            return;
        }
        self.render_busy.set(true);
        self.render_pending.set(false);
        let vp = self.vp.get();
        let p = json!({"data": *self.data.borrow(), "theme": super::theme(), "viewport": {"x": vp.x, "y": vp.y, "zoom": vp.zoom, "w": vp.w, "h": vp.h},
            "selected": *self.selected.borrow(), "editing": *self.editing.borrow()});
        let w = Rc::downgrade(self);
        glib::spawn_future_local(async move {
            let r = render("render.whiteboard", p).await;
            let Some(e) = w.upgrade() else { return };
            e.render_busy.set(false);
            match r {
                Ok(Rendered { scene: Some(s), .. }) => {
                    e.scene.replace(Some((s, vp)));
                    e.status.set_text("");
                }
                Ok(Rendered { error, .. }) => e.status.set_text(&error.unwrap_or_default()),
                Err(RenderFail::Missing) => {
                    e.missing.set(true);
                    e.status.set_text(&tr("linux.heavy.not_available"));
                }
                Err(RenderFail::Other(m)) => e.status.set_text(&m),
            }
            e.area.queue_draw();
            if e.render_pending.get() {
                e.request_render();
            }
        });
    }

    fn fit(self: &Rc<Self>) {
        let mut vp = self.vp.get();
        match content_bounds(&self.data.borrow()) {
            Some((x, y, w, h)) if vp.w > 0.0 && vp.h > 0.0 => {
                let z = ((vp.w - 120.0) / w).min((vp.h - 160.0) / h).clamp(0.1, 2.0);
                vp.zoom = z;
                vp.x = x + w / 2.0 - vp.w / 2.0 / z;
                vp.y = y + h / 2.0 - vp.h / 2.0 / z;
            }
            _ => {
                vp.zoom = 1.0;
                vp.x = -vp.w / 2.0;
                vp.y = -vp.h / 2.0;
            }
        }
        self.vp.set(vp);
        self.request_render();
    }

    fn zoom_at(self: &Rc<Self>, f: f64, at: Option<(f64, f64)>) {
        let mut vp = self.vp.get();
        let (sx, sy) = at.unwrap_or((vp.w / 2.0, vp.h / 2.0));
        let (cx, cy) = self.to_canvas(sx, sy);
        vp.zoom = (vp.zoom * f).clamp(0.1, 8.0);
        vp.x = cx - sx / vp.zoom;
        vp.y = cy - sy / vp.zoom;
        self.vp.set(vp);
        self.finish_text(true);
        self.request_render();
    }

    fn draw(&self, cr: &gtk::cairo::Context, _w: f64, _h: f64) {
        let bg = palette::color("bg");
        cr.set_source_rgba(bg.red() as f64, bg.green() as f64, bg.blue() as f64, 1.0);
        let _ = cr.paint();
        let vp = self.vp.get();
        if let Some((s, old)) = self.scene.borrow().as_ref() {
            let _ = cr.save();
            // 旧场景按视口差先变换过去，新场景回来前不跳
            cr.translate((old.x - vp.x) * vp.zoom, (old.y - vp.y) * vp.zoom);
            let k = vp.zoom / old.zoom;
            cr.scale(k, k);
            scene::render(cr, s, &std::collections::HashMap::new(), &|_| false);
            let _ = cr.restore();
        }
        let accent = palette::color("accent");
        let set_accent = |a: f64| cr.set_source_rgba(accent.red() as f64, accent.green() as f64, accent.blue() as f64, a);
        // 选中框（核心场景里也有；拖动时按偏移画临时外框）
        let drag = self.drag.borrow().clone();
        let data = self.data.borrow();
        let els = live_elements(&data);
        let sel = self.selected.borrow();
        let (mdx, mdy) = match &drag {
            Some(Drag::Move { dx, dy, .. }) => (*dx, *dy),
            _ => (0.0, 0.0),
        };
        cr.set_line_width(1.0);
        for e in els.iter().filter(|e| sel.iter().any(|s| Some(s.as_str()) == e.get("id").and_then(Value::as_str))) {
            let (x, y, w, h) = elem_bounds(e);
            let (sx, sy) = self.to_screen(x + mdx, y + mdy);
            set_accent(if drag.is_some() { 1.0 } else { 0.6 });
            cr.set_dash(&[4.0, 3.0], 0.0);
            cr.rectangle(sx - 4.0, sy - 4.0, w * vp.zoom + 8.0, h * vp.zoom + 8.0);
            let _ = cr.stroke();
            cr.set_dash(&[], 0.0);
        }
        match &drag {
            Some(Drag::Handle { id, dx, dy, .. }) => {
                if let Some(e) = els.iter().find(|e| e.get("id").and_then(Value::as_str) == Some(id)) {
                    let (x, y, w, h) = elem_bounds(e);
                    let (sx, sy) = self.to_screen(x, y);
                    set_accent(1.0);
                    cr.set_dash(&[4.0, 3.0], 0.0);
                    cr.rectangle(sx, sy, (w + dx) * vp.zoom, (h + dy) * vp.zoom);
                    let _ = cr.stroke();
                    cr.set_dash(&[], 0.0);
                }
            }
            Some(Drag::Create { x0, y0, x1, y1, .. }) => {
                let (a, b) = self.to_screen(*x0, *y0);
                let (c, d) = self.to_screen(*x1, *y1);
                set_accent(1.0);
                cr.set_line_width(2.0);
                match self.tool.get() {
                    Tool::Ellipse => {
                        let _ = cr.save();
                        let (cx, cy, rx, ry) = ((a + c) / 2.0, (b + d) / 2.0, ((c - a) / 2.0).abs().max(1.0), ((d - b) / 2.0).abs().max(1.0));
                        cr.translate(cx, cy);
                        cr.scale(rx, ry);
                        cr.arc(0.0, 0.0, 1.0, 0.0, std::f64::consts::TAU);
                        let _ = cr.restore();
                        let _ = cr.stroke();
                    }
                    Tool::Diamond => {
                        let (cx, cy) = ((a + c) / 2.0, (b + d) / 2.0);
                        cr.move_to(cx, b);
                        cr.line_to(c, cy);
                        cr.line_to(cx, d);
                        cr.line_to(a, cy);
                        cr.close_path();
                        let _ = cr.stroke();
                    }
                    Tool::Arrow | Tool::Line => {
                        cr.move_to(a, b);
                        cr.line_to(c, d);
                        let _ = cr.stroke();
                        if self.tool.get() == Tool::Arrow {
                            let ang = (d - b).atan2(c - a);
                            for s in [-0.5f64, 0.5] {
                                cr.move_to(c, d);
                                cr.line_to(c - 12.0 * (ang + s).cos(), d - 12.0 * (ang + s).sin());
                            }
                            let _ = cr.stroke();
                        }
                    }
                    _ => {
                        cr.rectangle(a.min(c), b.min(d), (c - a).abs(), (d - b).abs());
                        let _ = cr.stroke();
                    }
                }
            }
            Some(Drag::Pen { pts }) => {
                set_accent(1.0);
                cr.set_line_width(2.0);
                cr.set_line_cap(gtk::cairo::LineCap::Round);
                cr.set_line_join(gtk::cairo::LineJoin::Round);
                for (i, (x, y)) in pts.iter().enumerate() {
                    let (sx, sy) = self.to_screen(*x, *y);
                    if i == 0 {
                        cr.move_to(sx, sy);
                    } else {
                        cr.line_to(sx, sy);
                    }
                }
                let _ = cr.stroke();
            }
            Some(Drag::Marquee { x0, y0, x1, y1 }) => {
                let (a, b) = self.to_screen(*x0, *y0);
                let (c, d) = self.to_screen(*x1, *y1);
                set_accent(0.12);
                cr.rectangle(a.min(c), b.min(d), (c - a).abs(), (d - b).abs());
                let _ = cr.fill_preserve();
                set_accent(0.8);
                let _ = cr.stroke();
            }
            Some(Drag::Erase { ids }) => {
                let danger = palette::color("danger");
                cr.set_source_rgba(danger.red() as f64, danger.green() as f64, danger.blue() as f64, 0.8);
                for e in els.iter().filter(|e| ids.iter().any(|s| Some(s.as_str()) == e.get("id").and_then(Value::as_str))) {
                    let (x, y, w, h) = elem_bounds(e);
                    let (sx, sy) = self.to_screen(x, y);
                    cr.rectangle(sx, sy, w * vp.zoom, h * vp.zoom);
                    let _ = cr.stroke();
                }
            }
            _ => {}
        }
    }

    // ---------- 输入 ----------

    fn install_input(self: &Rc<Self>, editable: bool) {
        let drag = gtk::GestureDrag::new();
        drag.set_button(0);
        {
            let w = Rc::downgrade(self);
            drag.connect_drag_begin(move |g, x, y| {
                let Some(e) = w.upgrade() else { return };
                e.area.grab_focus();
                e.finish_text(true);
                let btn = g.current_button();
                if btn == 2 || btn == 3 {
                    e.drag.replace(Some(Drag::Pan { vp0: e.vp.get() }));
                    return;
                }
                let (cx, cy) = e.to_canvas(x, y);
                let shift = g.current_event_state().contains(gdk::ModifierType::SHIFT_MASK);
                e.begin_drag(cx, cy, x, y, shift, editable);
            });
            let w = Rc::downgrade(self);
            drag.connect_drag_update(move |g, dx, dy| {
                let Some(e) = w.upgrade() else { return };
                let Some((sx, sy)) = g.start_point() else { return };
                e.update_drag(sx + dx, sy + dy, dx, dy);
            });
            let w = Rc::downgrade(self);
            drag.connect_drag_end(move |g, dx, dy| {
                let Some(e) = w.upgrade() else { return };
                let Some((sx, sy)) = g.start_point() else { return };
                e.end_drag(sx + dx, sy + dy, dx, dy);
            });
        }
        self.area.add_controller(drag);
        let click = gtk::GestureClick::new();
        {
            let w = Rc::downgrade(self);
            click.connect_pressed(move |_, n, x, y| {
                let Some(e) = w.upgrade() else { return };
                if n == 2 && editable && e.tool.get() == Tool::Select {
                    let (cx, cy) = e.to_canvas(x, y);
                    e.edit_text_at(cx, cy);
                }
            });
        }
        self.area.add_controller(click);
        let scroll = gtk::EventControllerScroll::new(gtk::EventControllerScrollFlags::BOTH_AXES);
        {
            let w = Rc::downgrade(self);
            let pointer: Rc<Cell<(f64, f64)>> = Rc::new(Cell::new((0.0, 0.0)));
            let motion = gtk::EventControllerMotion::new();
            {
                let p = pointer.clone();
                motion.connect_motion(move |_, x, y| p.set((x, y)));
            }
            self.area.add_controller(motion);
            scroll.connect_scroll(move |c, dx, dy| {
                let Some(e) = w.upgrade() else { return glib::Propagation::Proceed };
                if c.current_event_state().contains(gdk::ModifierType::CONTROL_MASK) {
                    e.zoom_at(if dy < 0.0 { 1.1 } else { 1.0 / 1.1 }, Some(pointer.get()));
                } else {
                    let mut vp = e.vp.get();
                    vp.x += dx * 40.0 / vp.zoom;
                    vp.y += dy * 40.0 / vp.zoom;
                    e.vp.set(vp);
                    e.finish_text(true);
                    e.request_render();
                }
                glib::Propagation::Stop
            });
        }
        self.area.add_controller(scroll);
        let key = gtk::EventControllerKey::new();
        {
            let w = Rc::downgrade(self);
            key.connect_key_pressed(move |_, k, _, st| {
                let Some(e) = w.upgrade() else { return glib::Propagation::Proceed };
                if !e.editing.borrow().is_empty() {
                    return glib::Propagation::Proceed;
                }
                let ctrl = st.contains(gdk::ModifierType::CONTROL_MASK);
                let shift = st.contains(gdk::ModifierType::SHIFT_MASK);
                if ctrl {
                    match k.to_lower() {
                        gdk::Key::z if shift => e.redo(),
                        gdk::Key::z => e.undo(),
                        gdk::Key::y => e.redo(),
                        gdk::Key::d if editable => e.op_selected("duplicate"),
                        gdk::Key::a => {
                            let ids: Vec<String> = live_elements(&e.data.borrow()).iter().filter_map(|x| x.get("id").and_then(Value::as_str).map(String::from)).collect();
                            e.selected.replace(ids);
                            e.request_render();
                        }
                        gdk::Key::_0 => e.fit(),
                        _ => return glib::Propagation::Proceed,
                    }
                    return glib::Propagation::Stop;
                }
                match k {
                    gdk::Key::Delete | gdk::Key::BackSpace if editable => e.op_selected("delete"),
                    gdk::Key::Escape => {
                        if e.selected.borrow().is_empty() {
                            if let Some(w) = e.window.upgrade() {
                                w.close();
                            }
                        } else {
                            e.selected.replace(Vec::new());
                            e.request_render();
                        }
                    }
                    _ => {
                        let ch = k.to_unicode().map(|c| c.to_ascii_lowercase());
                        match TOOLS.iter().find(|t| Some(t.3) == ch) {
                            Some(t) if editable || t.0 == Tool::Select => e.select_tool(t.0),
                            _ => return glib::Propagation::Proceed,
                        }
                    }
                }
                glib::Propagation::Stop
            });
        }
        self.area.add_controller(key);
        {
            let w = Rc::downgrade(self);
            self.entry.connect_activate(move |_| {
                if let Some(e) = w.upgrade() {
                    e.finish_text(true);
                    e.area.grab_focus();
                }
            });
            let k2 = gtk::EventControllerKey::new();
            let w = Rc::downgrade(self);
            k2.connect_key_pressed(move |_, k, _, _| {
                if k == gdk::Key::Escape {
                    if let Some(e) = w.upgrade() {
                        e.finish_text(false);
                        e.area.grab_focus();
                    }
                    return glib::Propagation::Stop;
                }
                glib::Propagation::Proceed
            });
            self.entry.add_controller(k2);
        }
    }

    fn begin_drag(self: &Rc<Self>, cx: f64, cy: f64, sx: f64, sy: f64, shift: bool, editable: bool) {
        let _ = (sx, sy);
        match self.tool.get() {
            Tool::Select => {
                // 先看是否点在选中元素的控制点或元素上（核心命中）
                let tol = 6.0 / self.vp.get().zoom;
                let p = json!({"data": *self.data.borrow(), "x": cx, "y": cy, "tolerance": tol, "selected": *self.selected.borrow()});
                // 命中是异步的：先按本地外框猜一个拖动方式，命中结果回来再修正
                let local = self.local_hit(cx, cy);
                let start = match &local {
                    Some(id) if editable => {
                        if !self.selected.borrow().contains(id) {
                            if shift {
                                self.selected.borrow_mut().push(id.clone());
                            } else {
                                self.selected.replace(vec![id.clone()]);
                            }
                            self.request_render();
                        }
                        Drag::Move { ids: self.selected.borrow().clone(), x0: cx, y0: cy, dx: 0.0, dy: 0.0 }
                    }
                    Some(id) => {
                        self.selected.replace(vec![id.clone()]);
                        self.request_render();
                        Drag::Pan { vp0: self.vp.get() }
                    }
                    None => {
                        if !shift {
                            self.selected.replace(Vec::new());
                            self.request_render();
                        }
                        Drag::Marquee { x0: cx, y0: cy, x1: cx, y1: cy }
                    }
                };
                self.drag.replace(Some(start));
                let w = Rc::downgrade(self);
                glib::spawn_future_local(async move {
                    let Ok(r) = call("whiteboard.hit", p).await else { return };
                    let Some(e) = w.upgrade() else { return };
                    let id = r.get("id").and_then(Value::as_str).unwrap_or("").to_string();
                    let handle = r.get("handle").and_then(Value::as_str).unwrap_or("").to_string();
                    if id.is_empty() || !editable {
                        return;
                    }
                    let cur = e.drag.borrow().clone();
                    match cur {
                        Some(Drag::Move { dx, dy, .. }) if !handle.is_empty() => {
                            e.drag.replace(Some(Drag::Handle { id, handle, x0: cx, y0: cy, dx, dy }));
                        }
                        Some(Drag::Marquee { .. }) if handle.is_empty() => {
                            // 本地外框没命中（线、细箭头）但核心命中了：改成移动
                            e.selected.replace(vec![id.clone()]);
                            e.drag.replace(Some(Drag::Move { ids: vec![id], x0: cx, y0: cy, dx: 0.0, dy: 0.0 }));
                            e.request_render();
                        }
                        _ => {}
                    }
                });
            }
            Tool::Pen => {
                self.drag.replace(Some(Drag::Pen { pts: vec![(cx, cy)] }));
            }
            Tool::Eraser => {
                let ids = self.local_hit(cx, cy).into_iter().collect();
                self.drag.replace(Some(Drag::Erase { ids }));
                self.area.queue_draw();
            }
            Tool::Text => {
                self.drag.replace(None);
                self.start_text(cx, cy, "", "");
            }
            Tool::Image => {}
            _ => {
                let start_id = if matches!(self.tool.get(), Tool::Arrow | Tool::Line) { self.local_hit(cx, cy).unwrap_or_default() } else { String::new() };
                self.drag.replace(Some(Drag::Create { x0: cx, y0: cy, x1: cx, y1: cy, start_id }));
            }
        }
    }

    fn update_drag(self: &Rc<Self>, sx: f64, sy: f64, dx: f64, dy: f64) {
        let (cx, cy) = self.to_canvas(sx, sy);
        let z = self.vp.get().zoom;
        let cur = self.drag.borrow().clone();
        let next = match cur {
            Some(Drag::Pan { vp0 }) => {
                let mut vp = self.vp.get();
                vp.x = vp0.x - dx / vp0.zoom;
                vp.y = vp0.y - dy / vp0.zoom;
                self.vp.set(vp);
                self.request_render();
                Some(Drag::Pan { vp0 })
            }
            Some(Drag::Move { ids, x0, y0, .. }) => Some(Drag::Move { ids, x0, y0, dx: dx / z, dy: dy / z }),
            Some(Drag::Handle { id, handle, x0, y0, .. }) => Some(Drag::Handle { id, handle, x0, y0, dx: dx / z, dy: dy / z }),
            Some(Drag::Create { x0, y0, start_id, .. }) => Some(Drag::Create { x0, y0, x1: cx, y1: cy, start_id }),
            Some(Drag::Pen { mut pts }) => {
                if pts.last().map(|(x, y)| (x - cx).abs() + (y - cy).abs() > 1.0 / z).unwrap_or(true) {
                    pts.push((cx, cy));
                }
                Some(Drag::Pen { pts })
            }
            Some(Drag::Marquee { x0, y0, .. }) => Some(Drag::Marquee { x0, y0, x1: cx, y1: cy }),
            Some(Drag::Erase { mut ids }) => {
                if let Some(id) = self.local_hit(cx, cy) {
                    if !ids.contains(&id) {
                        ids.push(id);
                    }
                }
                Some(Drag::Erase { ids })
            }
            None => None,
        };
        self.drag.replace(next);
        self.area.queue_draw();
    }

    fn end_drag(self: &Rc<Self>, sx: f64, sy: f64, dx: f64, dy: f64) {
        let (cx, cy) = self.to_canvas(sx, sy);
        let moved = dx.abs() + dy.abs() > 3.0;
        let d = self.drag.replace(None);
        let style = self.style.borrow().clone();
        match d {
            Some(Drag::Move { ids, dx, dy, .. }) if moved && !ids.is_empty() => self.edit("move", json!({"ids": ids, "dx": dx, "dy": dy})),
            Some(Drag::Handle { id, handle, x0, y0, dx, dy }) if moved => {
                if handle == "rotation" {
                    let els = live_elements(&self.data.borrow());
                    if let Some(e) = els.iter().find(|e| e.get("id").and_then(Value::as_str) == Some(id.as_str())) {
                        let (x, y, w, h) = elem_bounds(e);
                        let ang = (y0 + dy - (y + h / 2.0)).atan2(x0 + dx - (x + w / 2.0)) + std::f64::consts::FRAC_PI_2;
                        self.edit("rotate", json!({"id": id, "angle": ang}));
                    }
                } else {
                    self.edit("resize", json!({"id": id, "handle": handle, "dx": dx, "dy": dy}));
                }
            }
            Some(Drag::Create { x0, y0, start_id, .. }) => {
                let (x1, y1) = if moved { (cx, cy) } else { (x0 + 160.0, y0 + 100.0) };
                let kind = match self.tool.get() {
                    Tool::Rect => "rectangle",
                    Tool::Diamond => "diamond",
                    Tool::Ellipse => "ellipse",
                    Tool::Arrow => "arrow",
                    _ => "line",
                };
                let mut args = json!({"type": kind});
                if kind == "arrow" || kind == "line" {
                    args["x"] = json!(x0);
                    args["y"] = json!(y0);
                    args["points"] = json!([[0.0, 0.0], [x1 - x0, y1 - y0]]);
                    let end_id = self.local_hit(x1, y1).unwrap_or_default();
                    if !start_id.is_empty() {
                        args["start_id"] = json!(start_id);
                    }
                    if !end_id.is_empty() && end_id != start_id {
                        args["end_id"] = json!(end_id);
                    }
                } else {
                    args["x"] = json!(x0.min(x1));
                    args["y"] = json!(y0.min(y1));
                    args["width"] = json!((x1 - x0).abs().max(8.0));
                    args["height"] = json!((y1 - y0).abs().max(8.0));
                }
                merge_style(&mut args, &style);
                self.edit("add", args);
                self.select_tool(Tool::Select);
            }
            Some(Drag::Pen { pts }) if pts.len() > 1 => {
                let (x0, y0) = pts[0];
                let rel: Vec<Value> = pts.iter().map(|(x, y)| json!([x - x0, y - y0])).collect();
                let mut args = json!({"type": "freedraw", "x": x0, "y": y0, "points": rel});
                merge_style(&mut args, &style);
                self.edit("add", args);
            }
            Some(Drag::Marquee { x0, y0, x1, y1 }) => {
                let (a, b, c, d) = (x0.min(x1), y0.min(y1), x0.max(x1), y0.max(y1));
                if (c - a) > 2.0 && (d - b) > 2.0 {
                    let mut ids: Vec<String> = self.selected.borrow().clone();
                    for e in live_elements(&self.data.borrow()) {
                        let (x, y, w, h) = elem_bounds(&e);
                        if x >= a && y >= b && x + w <= c && y + h <= d {
                            if let Some(id) = e.get("id").and_then(Value::as_str) {
                                if !ids.iter().any(|s| s == id) {
                                    ids.push(id.to_string());
                                }
                            }
                        }
                    }
                    self.selected.replace(ids);
                }
                self.request_render();
            }
            Some(Drag::Erase { ids }) if !ids.is_empty() => {
                self.edit("delete", json!({"ids": ids}));
            }
            _ => {}
        }
        self.area.queue_draw();
    }

    /// 本地按外框找最上面的元素（拖动开始时先用它，核心命中回来再修正）。
    fn local_hit(&self, cx: f64, cy: f64) -> Option<String> {
        let tol = 4.0 / self.vp.get().zoom;
        live_elements(&self.data.borrow()).iter().rev().find_map(|e| {
            let (x, y, w, h) = elem_bounds(e);
            (cx >= x - tol && cy >= y - tol && cx <= x + w + tol && cy <= y + h + tol).then(|| e.get("id").and_then(Value::as_str).unwrap_or("").to_string()).filter(|s| !s.is_empty())
        })
    }

    // ---------- 文字 ----------

    fn edit_text_at(self: &Rc<Self>, cx: f64, cy: f64) {
        match self.local_hit(cx, cy) {
            Some(id) => {
                let els = live_elements(&self.data.borrow());
                let e = els.iter().find(|e| e.get("id").and_then(Value::as_str) == Some(id.as_str())).cloned().unwrap_or(Value::Null);
                let (x, y, _, _) = elem_bounds(&e);
                let text = e.get("text").or_else(|| e.get("originalText")).and_then(Value::as_str).unwrap_or("").to_string();
                self.start_text(x, y, &id, &text);
            }
            None => self.start_text(cx, cy, "", ""),
        }
    }

    fn start_text(self: &Rc<Self>, cx: f64, cy: f64, id: &str, text: &str) {
        self.editing.replace(if id.is_empty() { "__new".into() } else { id.to_string() });
        self.text_at.set((cx, cy));
        let (sx, sy) = self.to_screen(cx, cy);
        self.entry.set_text(text);
        self.entry.set_size_request(220, -1);
        self.fixed.move_(&self.entry, sx, sy);
        self.fixed.set_can_target(true);
        self.entry.set_visible(true);
        self.entry.grab_focus();
        self.request_render();
    }

    fn finish_text(self: &Rc<Self>, apply: bool) {
        let id = self.editing.replace(String::new());
        if id.is_empty() {
            return;
        }
        self.entry.set_visible(false);
        self.fixed.set_can_target(false);
        let text = self.entry.text().to_string();
        if apply && !text.trim().is_empty() {
            if id == "__new" {
                let (x, y) = self.text_at.get();
                let mut args = json!({"type": "text", "x": x, "y": y, "text": text});
                merge_style(&mut args, &self.style.borrow());
                self.edit("add", args);
                self.select_tool(Tool::Select);
            } else {
                self.edit("text", json!({"id": id, "text": text}));
            }
        } else {
            self.request_render();
        }
    }

    // ---------- 图片 ----------

    fn insert_image(self: &Rc<Self>) {
        let w = Rc::downgrade(self);
        glib::spawn_future_local(async move {
            let parent = w.upgrade().and_then(|e| e.window.upgrade());
            let pics = tr("editor.image");
            let path = crate::widgets::dialogs::open_file(parent.as_ref(), &pics, &[(&pics, &["*.png", "*.jpg", "*.jpeg", "*.gif", "*.webp", "*.svg"])]).await;
            let Some(e) = w.upgrade() else { return };
            e.select_tool(Tool::Select);
            let Some(path) = path else { return };
            let Some(b) = e.block.upgrade() else { return };
            let r = call("api.upload", json!({"ws": b.ws, "local_path": path.to_string_lossy(), "page_id": b.page})).await;
            match r {
                Ok(v) => {
                    let id = v.get("id").or_else(|| v.get("file").and_then(|f| f.get("id"))).and_then(Value::as_str).unwrap_or("").to_string();
                    let (iw, ih) = gtk::gdk_pixbuf::Pixbuf::file_info(&path).map(|(_, w, h)| (w as f64, h as f64)).unwrap_or((320.0, 240.0));
                    let k = (400.0 / iw.max(1.0)).min(1.0);
                    let vp = e.vp.get();
                    let (cx, cy) = (vp.x + vp.w / 2.0 / vp.zoom, vp.y + vp.h / 2.0 / vp.zoom);
                    e.edit("add", json!({"type": "image", "file_id": id, "x": cx - iw * k / 2.0, "y": cy - ih * k / 2.0, "width": iw * k, "height": ih * k}));
                }
                Err(err) => util::toast_error(&err.text()),
            }
        });
    }

    // ---------- 样式 ----------

    fn style_popup(self: &Rc<Self>, anchor: &gtk::Button) {
        let pop = gtk::Popover::new();
        pop.add_css_class("ln-pop");
        pop.set_parent(anchor);
        let bx = util::vbox(6);
        util::margin(&bx, 8);
        let row = |title: &str, items: Vec<(String, gtk::Widget)>, key: &'static str, me: &Rc<Self>| {
            bx.append(&util::muted(title));
            let h = util::hbox(4);
            for (val, wdg) in items {
                let b = gtk::Button::new();
                b.add_css_class("ln-swatch");
                b.set_child(Some(&wdg));
                let w = Rc::downgrade(me);
                b.connect_clicked(move |_| {
                    if let Some(e) = w.upgrade() {
                        let v: Value = serde_json::from_str(&val).unwrap_or(json!(val));
                        e.style.borrow_mut()[key] = v.clone();
                        let ids = e.selected.borrow().clone();
                        if !ids.is_empty() {
                            e.edit("style", json!({"ids": ids, "props": {key: v}}));
                        }
                    }
                });
                h.append(&b);
            }
            bx.append(&h);
        };
        let swatch = |c: &str| -> gtk::Widget {
            let a = gtk::DrawingArea::new();
            a.set_content_width(16);
            a.set_content_height(16);
            let c = c.to_string();
            a.set_draw_func(move |_, cr, w, h| {
                if c == "transparent" {
                    cr.set_source_rgb(0.6, 0.6, 0.6);
                    cr.set_line_width(1.0);
                    cr.rectangle(1.0, 1.0, w as f64 - 2.0, h as f64 - 2.0);
                    cr.move_to(1.0, h as f64 - 1.0);
                    cr.line_to(w as f64 - 1.0, 1.0);
                    let _ = cr.stroke();
                    return;
                }
                let rgba = palette::parse(&c).unwrap_or(gdk::RGBA::BLACK);
                cr.set_source_rgba(rgba.red() as f64, rgba.green() as f64, rgba.blue() as f64, 1.0);
                crate::core::icons::rounded_rect(cr, 0.0, 0.0, w as f64, h as f64, 3.0);
                let _ = cr.fill();
            });
            a.upcast()
        };
        let strokes = ["#1e1e1e", "#e03131", "#2f9e44", "#1971c2", "#f08c00", "#9c36b5"];
        row(&tr("linux.heavy.stroke"), strokes.iter().map(|c| (json!(c).to_string(), swatch(c))).collect(), "strokeColor", self);
        let fills = ["transparent", "#ffc9c9", "#b2f2bb", "#a5d8ff", "#ffec99", "#eebefa"];
        row(&tr("editor.background"), fills.iter().map(|c| (json!(c).to_string(), swatch(c))).collect(), "backgroundColor", self);
        row(&tr("linux.heavy.stroke_width"), [1, 2, 4].iter().map(|n| (n.to_string(), gtk::Label::new(Some(&n.to_string())).upcast())).collect(), "strokeWidth", self);
        row(
            &tr("linux.heavy.fill_style"),
            [("hachure", "linux.heavy.fill_hachure"), ("cross-hatch", "linux.heavy.fill_cross"), ("solid", "linux.heavy.fill_solid")].iter().map(|(v, k)| (json!(v).to_string(), gtk::Label::new(Some(&tr(k))).upcast())).collect(),
            "fillStyle",
            self,
        );
        row(&tr("linux.heavy.roughness"), [0, 1, 2].iter().map(|n| (n.to_string(), gtk::Label::new(Some(&n.to_string())).upcast())).collect(), "roughness", self);
        row(&tr("linux.heavy.font_size"), [16, 20, 28, 36].iter().map(|n| (n.to_string(), gtk::Label::new(Some(&n.to_string())).upcast())).collect(), "fontSize", self);
        let align = util::hbox(4);
        for (how, icon) in [("left", "align-left"), ("center", "align-center"), ("right", "align-right"), ("top", "arrow-up"), ("bottom", "arrow-down")] {
            let b = util::icon_button(icon, &tr(&format!("linux.heavy.align_{how}")));
            let w = Rc::downgrade(self);
            b.connect_clicked(move |_| {
                if let Some(e) = w.upgrade() {
                    let ids = e.selected.borrow().clone();
                    if ids.len() > 1 {
                        e.edit("align", json!({"ids": ids, "how": how}));
                    }
                }
            });
            align.append(&b);
        }
        for (op, icon) in [("group", "folder"), ("ungroup", "list")] {
            let b = util::icon_button(icon, &tr(&format!("linux.heavy.{op}")));
            let w = Rc::downgrade(self);
            b.connect_clicked(move |_| {
                if let Some(e) = w.upgrade() {
                    e.op_selected(op);
                }
            });
            align.append(&b);
        }
        bx.append(&util::muted(&tr("linux.heavy.arrange")));
        bx.append(&align);
        pop.set_child(Some(&bx));
        pop.connect_closed(|p| {
            let p = p.clone();
            glib::idle_add_local_once(move || {
                if p.parent().is_some() {
                    p.unparent();
                }
            });
        });
        pop.popup();
    }

    // ---------- 编辑与撤销 ----------

    fn op_selected(self: &Rc<Self>, op: &str) {
        let ids = self.selected.borrow().clone();
        if ids.is_empty() {
            return;
        }
        match op {
            "order_front" => self.edit("order", json!({"ids": ids, "to": "front"})),
            "order_back" => self.edit("order", json!({"ids": ids, "to": "back"})),
            "delete" => {
                self.selected.replace(Vec::new());
                self.edit("delete", json!({"ids": ids}));
            }
            other => self.edit(other, json!({"ids": ids})),
        }
    }

    fn edit(self: &Rc<Self>, op: &str, args: Value) {
        if self.edit_busy.get() || !self.editable() {
            return;
        }
        self.edit_busy.set(true);
        let data = self.data.borrow().clone();
        let w = Rc::downgrade(self);
        let op = op.to_string();
        glib::spawn_future_local(async move {
            let r = call("whiteboard.edit", json!({"data": data, "op": op, "args": args})).await;
            let Some(e) = w.upgrade() else { return };
            e.edit_busy.set(false);
            match r {
                Ok(v) => {
                    let nd = v.get("data").cloned().unwrap_or(Value::Null);
                    if !nd.is_object() {
                        return;
                    }
                    e.push_undo(data);
                    e.data.replace(nd);
                    if op == "add" || op == "duplicate" {
                        let changed: Vec<String> = v.get("changed").and_then(Value::as_array).map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect()).unwrap_or_default();
                        if !changed.is_empty() {
                            e.selected.replace(changed);
                        }
                    }
                    e.request_render();
                    e.schedule_save();
                }
                Err(err) if super::is_missing(&err) => util::toast_error(&tr("linux.heavy.not_available")),
                Err(err) => util::toast_error(&err.text()),
            }
        });
    }

    fn push_undo(&self, snap: Value) {
        let mut u = self.undo.borrow_mut();
        u.push(snap);
        if u.len() > 50 {
            u.remove(0);
        }
        self.redo.borrow_mut().clear();
    }

    fn undo(self: &Rc<Self>) {
        let Some(prev) = self.undo.borrow_mut().pop() else { return };
        let cur = self.data.replace(prev);
        self.redo.borrow_mut().push(cur);
        self.selected.replace(Vec::new());
        self.request_render();
        self.schedule_save();
    }

    fn redo(self: &Rc<Self>) {
        let Some(next) = self.redo.borrow_mut().pop() else { return };
        let cur = self.data.replace(next);
        self.undo.borrow_mut().push(cur);
        self.request_render();
        self.schedule_save();
    }

    /// 停 800 ms 交给编辑器（同网页版）。
    fn schedule_save(self: &Rc<Self>) {
        if let Some(t) = self.save_timer.borrow_mut().take() {
            t.remove();
        }
        let w = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(800), move || {
            if let Some(e) = w.upgrade() {
                e.save_timer.replace(None);
                e.save_now();
            }
        });
        self.save_timer.replace(Some(id));
    }

    fn save_now(&self) {
        let Some(b) = self.block.upgrade() else { return };
        if !b.editable {
            return;
        }
        let data = self.data.borrow().clone();
        let title = self.title.text().to_string();
        let old_title = b.attrs.borrow().get("title").and_then(Value::as_str).unwrap_or("").to_string();
        if data == *self.original.borrow() && title == old_title {
            return;
        }
        self.original.replace(data.clone());
        let mut a = b.attrs.borrow().clone();
        if !a.is_object() {
            a = json!({});
        }
        a["data"] = data;
        a["title"] = json!(title);
        b.attrs.replace(a.clone());
        (b.on_change)(a);
        refresh_thumb(&b);
    }
}

/// 新元素带上当前样式。
fn merge_style(args: &mut Value, style: &Value) {
    if let (Some(a), Some(s)) = (args.as_object_mut(), style.as_object()) {
        for (k, v) in s {
            a.entry(k.clone()).or_insert(v.clone());
        }
    }
}
