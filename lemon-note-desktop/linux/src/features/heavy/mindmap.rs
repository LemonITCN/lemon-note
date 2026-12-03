//! 思维导图（docs/desktop.md §12.8）：块里显示核心排好的缩略图，点开是编辑窗口。
//!
//! 布局与渲染在核心：`render.mindmap {data, layout, theme, selected?}` → `{scene, nodes:[{id, x, y, w, h,
//! editable_text_rect}], links}`；编辑一律 `mindmap.edit {data, op, args}` → `{data}`（op：add_child、add_sibling、delete、
//! move、set_text、set_style、toggle_collapse、set_note）。界面负责命中、原生输入框改字与键盘操作：Tab 子节点、
//! 回车同级、Delete 删除、方向键移动选中、空格 / F2 / 双击编辑、拖动节点到另一个节点上改父节点；滚轮平移、Ctrl+滚轮缩放。
//! 关窗时有改动就把新 attrs 交给编辑器。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use super::{render, RenderFail, Rendered};
use crate::core::rpc::call;
use crate::core::{palette, tr};
use crate::widgets::scene::{self, Fit, Scene, SceneView};
use crate::widgets::util;

pub const LAYOUTS: [&str; 4] = ["logical", "mind", "org", "tree"];

fn default_data() -> Value {
    json!({"root": {"id": new_id(), "text": tr("editor.mindmap"), "children": []}, "layout": "logical"})
}

pub fn new_id() -> String {
    let t = crate::core::ctx::now_ms() as u64;
    let r = glib::random_int() as u64;
    format!("n{:x}{:06x}", t, r & 0xffffff)
}

fn data_of(attrs: &Value) -> Value {
    match attrs.get("data") {
        Some(Value::String(s)) => serde_json::from_str(s).unwrap_or_else(|_| default_data()),
        Some(v) if v.get("root").is_some() => v.clone(),
        _ => default_data(),
    }
}

fn layout_of(data: &Value) -> String {
    data.get("layout").and_then(Value::as_str).filter(|l| LAYOUTS.contains(l)).unwrap_or("logical").to_string()
}

struct BlockState {
    ws: String,
    attrs: RefCell<Value>,
    view: Rc<SceneView>,
    holder: glib::WeakRef<gtk::Box>,
    hint: gtk::Label,
    editable: bool,
    on_change: Rc<dyn Fn(Value)>,
}

pub fn block(ws: &str, _page: &str, attrs: &Value, editable: bool, on_change: Rc<dyn Fn(Value)>) -> gtk::Widget {
    let root = util::vbox(4);
    root.add_css_class("ln-atom");
    root.add_css_class("ln-heavy");
    let view = SceneView::new(Fit::Width);
    view.set_max_height(420.0);
    view.area.set_cursor_from_name(Some("pointer"));
    root.append(&view.area);
    let hint = super::missing_hint();
    hint.set_visible(false);
    root.append(&hint);
    let open = util::button(Some("mindmap"), &tr(if editable { "linux.heavy.open_mindmap" } else { "linux.heavy.view_mindmap" }));
    open.add_css_class("ln-flat");
    open.set_halign(gtk::Align::Start);
    root.append(&open);
    let st = Rc::new(BlockState { ws: ws.to_string(), attrs: RefCell::new(attrs.clone()), view, holder: root.downgrade(), hint, editable, on_change });
    {
        let w = Rc::downgrade(&st);
        open.connect_clicked(move |_| {
            if let Some(s) = w.upgrade() {
                open_editor(&s);
            }
        });
        let w = Rc::downgrade(&st);
        let click = gtk::GestureClick::new();
        click.connect_released(move |_, _, _, _| {
            if let Some(s) = w.upgrade() {
                open_editor(&s);
            }
        });
        st.view.area.add_controller(click);
    }
    super::on_theme_change(&st, refresh_thumb);
    refresh_thumb(&st);
    unsafe {
        root.set_data("ln-mindmap-block", st.clone());
    }
    root.upcast()
}

fn refresh_thumb(st: &Rc<BlockState>) {
    let data = data_of(&st.attrs.borrow());
    let layout = layout_of(&data);
    let w = Rc::downgrade(st);
    glib::spawn_future_local(async move {
        let r = render("render.mindmap", json!({"data": data, "layout": layout, "theme": super::theme()})).await;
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
                st.hint.set_text(&outline_text(&data));
                st.hint.set_visible(true);
            }
            Err(RenderFail::Other(e)) => {
                st.view.area.set_visible(false);
                st.hint.set_text(&e);
                st.hint.set_visible(true);
            }
        }
        let _ = st.holder.upgrade();
    });
}

/// 核心没接上时的纯文字大纲。
fn outline_text(data: &Value) -> String {
    fn walk(n: &Value, depth: usize, out: &mut String) {
        out.push_str(&"  ".repeat(depth));
        out.push_str("- ");
        out.push_str(n.get("text").and_then(Value::as_str).unwrap_or(""));
        out.push('\n');
        for c in n.get("children").and_then(Value::as_array).into_iter().flatten() {
            walk(c, depth + 1, out);
        }
    }
    let mut s = String::new();
    if let Some(r) = data.get("root") {
        walk(r, 0, &mut s);
    }
    format!("{}\n{}", tr("linux.heavy.not_available"), s.trim_end())
}

// ---------- 编辑窗口 ----------

#[derive(Clone, Debug)]
struct Node {
    id: String,
    x: f64,
    y: f64,
    w: f64,
    h: f64,
    text_rect: [f64; 4],
}

struct Editor {
    /// 弱引用：窗口的对象数据里存着本对象
    window: glib::WeakRef<gtk::Window>,
    area: gtk::DrawingArea,
    fixed: gtk::Fixed,
    entry: gtk::Entry,
    status: gtk::Label,
    data: RefCell<Value>,
    original: Value,
    scene: RefCell<Option<Scene>>,
    nodes: RefCell<Vec<Node>>,
    selected: RefCell<String>,
    editing: RefCell<String>,
    zoom: Cell<f64>,
    pan: Cell<(f64, f64)>,
    drag: RefCell<Option<Drag>>,
    seq: Cell<u64>,
    busy: Cell<bool>,
    editable: bool,
    block: std::rc::Weak<BlockState>,
    _t: crate::core::rescount::Tracker,
}

#[derive(Clone)]
enum Drag {
    Pan((f64, f64)),
    Node { id: String, sx: f64, sy: f64, cur: (f64, f64) },
}

fn open_editor(st: &Rc<BlockState>) {
    let data = data_of(&st.attrs.borrow());
    let window = gtk::Window::builder().title(tr("editor.mindmap")).default_width(1100).default_height(760).modal(false).build();
    window.add_css_class("ln-window");
    if let Some(p) = crate::app::main_window() {
        window.set_transient_for(Some(&p));
    }
    let hb = gtk::HeaderBar::new();
    let opts: Vec<(String, String)> = LAYOUTS.iter().map(|l| (l.to_string(), tr(&format!("linux.heavy.layout_{l}")))).collect();
    let layout_dd = util::dropdown(&opts, &layout_of(&data));
    layout_dd.set_sensitive(st.editable);
    hb.pack_start(&layout_dd);
    let add_child = util::icon_button("plus", &tr("linux.heavy.mm_add_child"));
    let add_sib = util::icon_button("list-bullet", &tr("linux.heavy.mm_add_sibling"));
    let del = util::icon_button("trash", &tr("common.delete"));
    let collapse = util::icon_button("collapse", &tr("linux.heavy.mm_toggle"));
    for b in [&add_child, &add_sib, &del, &collapse] {
        b.set_sensitive(st.editable);
        hb.pack_start(b);
    }
    let fit = util::icon_button("view:fit", &tr("linux.heavy.fit"));
    hb.pack_end(&fit);
    let tip = util::info_tip(&tr("linux.heavy.mm_keys"));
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
    fixed.set_can_target(true);
    let entry = gtk::Entry::new();
    entry.set_visible(false);
    fixed.put(&entry, 0.0, 0.0);
    fixed.set_halign(gtk::Align::Fill);
    fixed.set_valign(gtk::Align::Fill);
    overlay.add_overlay(&fixed);
    overlay.set_measure_overlay(&fixed, false);
    // 叠加层只让输入框接收事件
    fixed.set_can_target(false);
    entry.set_can_target(true);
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
        data: RefCell::new(data.clone()),
        original: data.clone(),
        scene: RefCell::new(None),
        nodes: RefCell::new(Vec::new()),
        selected: RefCell::new(data.get("root").and_then(|r| r.get("id")).and_then(Value::as_str).unwrap_or("").to_string()),
        editing: RefCell::new(String::new()),
        zoom: Cell::new(1.0),
        pan: Cell::new((40.0, 40.0)),
        drag: RefCell::new(None),
        seq: Cell::new(0),
        busy: Cell::new(false),
        editable: st.editable,
        block: Rc::downgrade(st),
        _t: crate::core::rescount::Tracker::new("scene_editor"),
    });
    {
        let w = Rc::downgrade(&ed);
        area.set_draw_func(move |_, cr, width, height| {
            if let Some(e) = w.upgrade() {
                e.draw(cr, width as f64, height as f64);
            }
        });
    }
    super::on_theme_change(&ed, |e| e.rerender(false));
    // 工具栏
    {
        let w = Rc::downgrade(&ed);
        layout_dd.connect_selected_notify(move |dd| {
            if let Some(e) = w.upgrade() {
                let l = LAYOUTS.get(dd.selected() as usize).copied().unwrap_or("logical");
                e.data.borrow_mut()["layout"] = json!(l);
                e.rerender(true);
            }
        });
        let bind = |b: &gtk::Button, op: &'static str, ed: &Rc<Editor>| {
            let w = Rc::downgrade(ed);
            b.connect_clicked(move |_| {
                if let Some(e) = w.upgrade() {
                    e.op_on_selected(op);
                }
            });
        };
        bind(&add_child, "add_child", &ed);
        bind(&add_sib, "add_sibling", &ed);
        bind(&del, "delete", &ed);
        bind(&collapse, "toggle_collapse", &ed);
        let w = Rc::downgrade(&ed);
        fit.connect_clicked(move |_| {
            if let Some(e) = w.upgrade() {
                e.fit();
            }
        });
    }
    ed.install_input();
    {
        let w = Rc::downgrade(&ed);
        window.connect_close_request(move |_| {
            if let Some(e) = w.upgrade() {
                e.finish_edit(true);
                e.save();
            }
            glib::Propagation::Proceed
        });
    }
    // 窗口持有编辑器；关窗即释放
    unsafe {
        window.set_data("ln-mindmap-editor", ed.clone());
    }
    window.present();
    area.grab_focus();
    ed.rerender(true);
}

impl Editor {
    fn save(&self) {
        let data = self.data.borrow().clone();
        if data == self.original || !self.editable {
            return;
        }
        if let Some(b) = self.block.upgrade() {
            let mut a = b.attrs.borrow().clone();
            if !a.is_object() {
                a = json!({});
            }
            a["data"] = data;
            b.attrs.replace(a.clone());
            (b.on_change)(a);
            refresh_thumb(&b);
        }
    }

    fn rerender(self: &Rc<Self>, fit: bool) {
        let data = self.data.borrow().clone();
        let layout = layout_of(&data);
        let seq = self.seq.get() + 1;
        self.seq.set(seq);
        let sel = self.selected.borrow().clone();
        let w = Rc::downgrade(self);
        glib::spawn_future_local(async move {
            let r = render("render.mindmap", json!({"data": data, "layout": layout, "theme": super::theme(), "selected": sel})).await;
            let Some(e) = w.upgrade() else { return };
            if e.seq.get() != seq {
                return;
            }
            match r {
                Ok(Rendered { scene, raw, error }) => {
                    let nodes: Vec<Node> = raw
                        .get("nodes")
                        .and_then(Value::as_array)
                        .map(|a| {
                            a.iter()
                                .map(|n| {
                                    let f = |k: &str| n.get(k).and_then(Value::as_f64).unwrap_or(0.0);
                                    let tr4 = n.get("editable_text_rect").and_then(Value::as_array).filter(|a| a.len() == 4).map(|a| [a[0].as_f64().unwrap_or(0.0), a[1].as_f64().unwrap_or(0.0), a[2].as_f64().unwrap_or(0.0), a[3].as_f64().unwrap_or(0.0)]);
                                    let tr4 = tr4.or_else(|| {
                                        let r = n.get("editable_text_rect")?;
                                        Some([r.get("x")?.as_f64()?, r.get("y")?.as_f64()?, r.get("w")?.as_f64()?, r.get("h")?.as_f64()?])
                                    });
                                    Node { id: n.get("id").and_then(Value::as_str).unwrap_or("").to_string(), x: f("x"), y: f("y"), w: f("w"), h: f("h"), text_rect: tr4.unwrap_or([f("x"), f("y"), f("w"), f("h")]) }
                                })
                                .collect()
                        })
                        .unwrap_or_default();
                    e.nodes.replace(nodes);
                    e.scene.replace(scene);
                    e.status.set_text(&error.unwrap_or_default());
                }
                Err(RenderFail::Missing) => {
                    e.scene.replace(None);
                    e.nodes.replace(Vec::new());
                    e.status.set_text(&tr("linux.heavy.not_available"));
                }
                Err(RenderFail::Other(m)) => e.status.set_text(&m),
            }
            if fit {
                e.fit();
            }
            e.area.queue_draw();
        });
    }

    fn fit(&self) {
        let Some((sw, sh)) = self.scene.borrow().as_ref().map(|s| (s.w, s.h)) else { return };
        let (w, h) = (self.area.width() as f64, self.area.height() as f64);
        if sw <= 0.0 || sh <= 0.0 || w <= 0.0 || h <= 0.0 {
            return;
        }
        let z = ((w - 80.0) / sw).min((h - 80.0) / sh).clamp(0.2, 1.5);
        self.zoom.set(z);
        self.pan.set(((w - sw * z) / 2.0, (h - sh * z) / 2.0));
        self.area.queue_draw();
    }

    fn to_scene(&self, x: f64, y: f64) -> (f64, f64) {
        let (px, py) = self.pan.get();
        let z = self.zoom.get();
        ((x - px) / z, (y - py) / z)
    }

    fn node_at(&self, x: f64, y: f64) -> Option<Node> {
        let (sx, sy) = self.to_scene(x, y);
        self.nodes.borrow().iter().rev().find(|n| sx >= n.x && sy >= n.y && sx <= n.x + n.w && sy <= n.y + n.h).cloned()
    }

    fn draw(&self, cr: &gtk::cairo::Context, _w: f64, _h: f64) {
        let bg = palette::color("bg");
        cr.set_source_rgba(bg.red() as f64, bg.green() as f64, bg.blue() as f64, 1.0);
        let _ = cr.paint();
        let (px, py) = self.pan.get();
        let z = self.zoom.get();
        let _ = cr.save();
        cr.translate(px, py);
        cr.scale(z, z);
        if let Some(s) = self.scene.borrow().as_ref() {
            scene::render(cr, s, &std::collections::HashMap::new(), &|_| false);
        }
        let sel = self.selected.borrow().clone();
        let accent = palette::color("accent");
        cr.set_source_rgba(accent.red() as f64, accent.green() as f64, accent.blue() as f64, 1.0);
        cr.set_line_width(2.0 / z);
        for n in self.nodes.borrow().iter() {
            if n.id == sel {
                crate::core::icons::rounded_rect(cr, n.x - 3.0, n.y - 3.0, n.w + 6.0, n.h + 6.0, 6.0);
                let _ = cr.stroke();
            }
        }
        // 拖动节点：跟手画一个虚框，落点节点高亮
        if let Some(Drag::Node { id, cur, .. }) = self.drag.borrow().clone() {
            if let Some(n) = self.nodes.borrow().iter().find(|n| n.id == id) {
                let (cx, cy) = self.to_scene(cur.0, cur.1);
                cr.set_dash(&[4.0 / z, 3.0 / z], 0.0);
                crate::core::icons::rounded_rect(cr, cx - n.w / 2.0, cy - n.h / 2.0, n.w, n.h, 6.0);
                let _ = cr.stroke();
                cr.set_dash(&[], 0.0);
            }
            if let Some(t) = self.node_at(cur.0, cur.1).filter(|t| t.id != id) {
                let soft = palette::color("accent-soft");
                cr.set_source_rgba(soft.red() as f64, soft.green() as f64, soft.blue() as f64, soft.alpha() as f64);
                crate::core::icons::rounded_rect(cr, t.x - 3.0, t.y - 3.0, t.w + 6.0, t.h + 6.0, 6.0);
                let _ = cr.fill();
            }
        }
        let _ = cr.restore();
    }

    fn install_input(self: &Rc<Self>) {
        let click = gtk::GestureClick::new();
        {
            let w = Rc::downgrade(self);
            click.connect_pressed(move |_, n, x, y| {
                let Some(e) = w.upgrade() else { return };
                e.area.grab_focus();
                e.finish_edit(true);
                if let Some(node) = e.node_at(x, y) {
                    e.selected.replace(node.id.clone());
                    e.area.queue_draw();
                    if n == 2 && e.editable {
                        e.begin_edit(&node.id);
                    }
                }
            });
        }
        self.area.add_controller(click);
        let drag = gtk::GestureDrag::new();
        {
            let w = Rc::downgrade(self);
            drag.connect_drag_begin(move |_, x, y| {
                let Some(e) = w.upgrade() else { return };
                let d = match e.node_at(x, y) {
                    Some(n) if e.editable => Drag::Node { id: n.id, sx: x, sy: y, cur: (x, y) },
                    _ => Drag::Pan(e.pan.get()),
                };
                e.drag.replace(Some(d));
            });
            let w = Rc::downgrade(self);
            drag.connect_drag_update(move |_, dx, dy| {
                let Some(e) = w.upgrade() else { return };
                let d = e.drag.borrow().clone();
                match d {
                    Some(Drag::Pan(p0)) => {
                        e.pan.set((p0.0 + dx, p0.1 + dy));
                        e.area.queue_draw();
                    }
                    Some(Drag::Node { id, sx, sy, .. }) => {
                        if dx.abs() + dy.abs() > 4.0 {
                            e.drag.replace(Some(Drag::Node { id, sx, sy, cur: (sx + dx, sy + dy) }));
                            e.area.queue_draw();
                        }
                    }
                    None => {}
                }
            });
            let w = Rc::downgrade(self);
            drag.connect_drag_end(move |_, dx, dy| {
                let Some(e) = w.upgrade() else { return };
                let d = e.drag.replace(None);
                if let Some(Drag::Node { id, sx, sy, .. }) = d {
                    if dx.abs() + dy.abs() > 4.0 {
                        if let Some(t) = e.node_at(sx + dx, sy + dy).filter(|t| t.id != id) {
                            e.edit("move", json!({"id": id, "parent": t.id}));
                        }
                    }
                }
                e.area.queue_draw();
            });
        }
        self.area.add_controller(drag);
        let scroll = gtk::EventControllerScroll::new(gtk::EventControllerScrollFlags::BOTH_AXES);
        {
            let w = Rc::downgrade(self);
            scroll.connect_scroll(move |c, dx, dy| {
                let Some(e) = w.upgrade() else { return glib::Propagation::Proceed };
                if c.current_event_state().contains(gdk::ModifierType::CONTROL_MASK) {
                    let f = if dy < 0.0 { 1.1 } else { 1.0 / 1.1 };
                    let (aw, ah) = (e.area.width() as f64 / 2.0, e.area.height() as f64 / 2.0);
                    let (sx, sy) = e.to_scene(aw, ah);
                    let z = (e.zoom.get() * f).clamp(0.15, 4.0);
                    e.zoom.set(z);
                    e.pan.set((aw - sx * z, ah - sy * z));
                } else {
                    let (px, py) = e.pan.get();
                    e.pan.set((px - dx * 40.0, py - dy * 40.0));
                }
                e.finish_edit(true);
                e.area.queue_draw();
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
                match k {
                    gdk::Key::Tab if e.editable => e.op_on_selected("add_child"),
                    gdk::Key::Return | gdk::Key::KP_Enter if e.editable => e.op_on_selected("add_sibling"),
                    gdk::Key::Delete | gdk::Key::BackSpace if e.editable => e.op_on_selected("delete"),
                    gdk::Key::space | gdk::Key::F2 if e.editable => {
                        let id = e.selected.borrow().clone();
                        e.begin_edit(&id);
                    }
                    gdk::Key::Left | gdk::Key::Right | gdk::Key::Up | gdk::Key::Down => e.navigate(k),
                    gdk::Key::Escape => {
                        if let Some(w) = e.window.upgrade() {
                            w.close();
                        }
                    }
                    gdk::Key::_0 if ctrl => e.fit(),
                    _ => return glib::Propagation::Proceed,
                }
                glib::Propagation::Stop
            });
        }
        self.area.add_controller(key);
        // 输入框：回车确定、Esc 放弃、失焦确定
        {
            let w = Rc::downgrade(self);
            self.entry.connect_activate(move |_| {
                if let Some(e) = w.upgrade() {
                    e.finish_edit(true);
                    e.area.grab_focus();
                }
            });
            let k2 = gtk::EventControllerKey::new();
            let w = Rc::downgrade(self);
            k2.connect_key_pressed(move |_, k, _, _| {
                if k == gdk::Key::Escape {
                    if let Some(e) = w.upgrade() {
                        e.finish_edit(false);
                        e.area.grab_focus();
                    }
                    return glib::Propagation::Stop;
                }
                glib::Propagation::Proceed
            });
            self.entry.add_controller(k2);
            let f = gtk::EventControllerFocus::new();
            let w = Rc::downgrade(self);
            f.connect_leave(move |_| {
                if let Some(e) = w.upgrade() {
                    e.finish_edit(true);
                }
            });
            self.entry.add_controller(f);
        }
    }

    /// 方向键：选中这个方向上最近的节点。
    fn navigate(&self, k: gdk::Key) {
        let sel = self.selected.borrow().clone();
        let nodes = self.nodes.borrow();
        let Some(cur) = nodes.iter().find(|n| n.id == sel) else {
            if let Some(n) = nodes.first() {
                self.selected.replace(n.id.clone());
                self.area.queue_draw();
            }
            return;
        };
        let (cx, cy) = (cur.x + cur.w / 2.0, cur.y + cur.h / 2.0);
        let best = nodes
            .iter()
            .filter(|n| n.id != cur.id)
            .filter_map(|n| {
                let (dx, dy) = (n.x + n.w / 2.0 - cx, n.y + n.h / 2.0 - cy);
                let ok = match k {
                    gdk::Key::Left => dx < -1.0 && dx.abs() >= dy.abs() * 0.5,
                    gdk::Key::Right => dx > 1.0 && dx.abs() >= dy.abs() * 0.5,
                    gdk::Key::Up => dy < -1.0 && dy.abs() >= dx.abs() * 0.5,
                    _ => dy > 1.0 && dy.abs() >= dx.abs() * 0.5,
                };
                ok.then(|| (n.id.clone(), dx * dx + dy * dy))
            })
            .min_by(|a, b| a.1.partial_cmp(&b.1).unwrap_or(std::cmp::Ordering::Equal));
        drop(nodes);
        if let Some((id, _)) = best {
            self.selected.replace(id);
            self.area.queue_draw();
        }
    }

    fn op_on_selected(self: &Rc<Self>, op: &str) {
        let id = self.selected.borrow().clone();
        if id.is_empty() {
            return;
        }
        let args = match op {
            "add_child" | "add_sibling" => json!({"id": id, "new_id": new_id(), "text": ""}),
            _ => json!({"id": id}),
        };
        let start_edit = matches!(op, "add_child" | "add_sibling");
        let new_id = args.get("new_id").and_then(Value::as_str).unwrap_or("").to_string();
        self.edit_then(op, args, if start_edit { Some(new_id) } else { None });
    }

    fn edit(self: &Rc<Self>, op: &str, args: Value) {
        self.edit_then(op, args, None);
    }

    /// `mindmap.edit`，成功后重新排版；`focus_new` 为新节点 id（核心另给了 id 时以返回的为准）并进入改字。
    fn edit_then(self: &Rc<Self>, op: &str, args: Value, focus_new: Option<String>) {
        if self.busy.get() || !self.editable {
            return;
        }
        self.busy.set(true);
        let data = self.data.borrow().clone();
        let before: Vec<String> = self.nodes.borrow().iter().map(|n| n.id.clone()).collect();
        let w = Rc::downgrade(self);
        let op = op.to_string();
        glib::spawn_future_local(async move {
            let r = call("mindmap.edit", json!({"data": data, "op": op, "args": args})).await;
            let Some(e) = w.upgrade() else { return };
            e.busy.set(false);
            match r {
                Ok(v) => {
                    let nd = v.get("data").cloned().unwrap_or(v.clone());
                    e.data.replace(nd);
                    if op == "delete" {
                        e.selected.replace(v.get("selected").and_then(Value::as_str).unwrap_or("").to_string());
                    }
                    let wanted = v.get("id").or_else(|| v.get("selected")).and_then(Value::as_str).map(String::from).or(focus_new.clone());
                    e.rerender(false);
                    if let Some(want) = wanted.filter(|_| focus_new.is_some()) {
                        // 等排版回来：新节点出现后选中并改字
                        let w2 = Rc::downgrade(&e);
                        glib::timeout_add_local_once(std::time::Duration::from_millis(120), move || {
                            if let Some(e) = w2.upgrade() {
                                let id = if e.nodes.borrow().iter().any(|n| n.id == want) {
                                    want
                                } else {
                                    e.nodes.borrow().iter().map(|n| n.id.clone()).find(|id| !before.contains(id)).unwrap_or_default()
                                };
                                if !id.is_empty() {
                                    e.selected.replace(id.clone());
                                    e.begin_edit(&id);
                                }
                            }
                        });
                    }
                }
                Err(err) if super::is_missing(&err) => util::toast_error(&tr("linux.heavy.not_available")),
                Err(err) => util::toast_error(&err.text()),
            }
        });
    }

    fn node_text(&self, id: &str) -> String {
        fn find(n: &Value, id: &str) -> Option<String> {
            if n.get("id").and_then(Value::as_str) == Some(id) {
                return Some(n.get("text").and_then(Value::as_str).unwrap_or("").to_string());
            }
            for c in n.get("children").and_then(Value::as_array).into_iter().flatten() {
                if let Some(t) = find(c, id) {
                    return Some(t);
                }
            }
            None
        }
        self.data.borrow().get("root").and_then(|r| find(r, id)).unwrap_or_default()
    }

    /// 在节点的文字框位置放一个原生输入框。
    fn begin_edit(&self, id: &str) {
        let Some(n) = self.nodes.borrow().iter().find(|n| n.id == id).cloned() else { return };
        let (px, py) = self.pan.get();
        let z = self.zoom.get();
        let [x, y, w, h] = n.text_rect;
        self.editing.replace(id.to_string());
        self.entry.set_text(&self.node_text(id));
        self.entry.set_size_request(((w * z).max(80.0)) as i32, (h * z).max(28.0) as i32);
        self.fixed.move_(&self.entry, px + x * z, py + y * z);
        self.fixed.set_can_target(true);
        self.entry.set_visible(true);
        self.entry.grab_focus();
        self.entry.select_region(0, -1);
    }

    fn finish_edit(self: &Rc<Self>, apply: bool) {
        let id = self.editing.replace(String::new());
        if id.is_empty() {
            return;
        }
        self.entry.set_visible(false);
        self.fixed.set_can_target(false);
        let text = self.entry.text().to_string();
        if apply && text != self.node_text(&id) {
            self.edit("set_text", json!({"id": id, "text": text}));
        }
    }
}
