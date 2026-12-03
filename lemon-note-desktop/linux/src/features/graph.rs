//! 图谱（docs/desktop.md §12.9）：核心从链接索引取图并做力导向布局，`graph.get {ws, scope, page_id?, depth?, filters,
//! size, pinned?}` → `{nodes:[{id, title, kind: page|tag|file|unresolved, x, y, r, color}], edges:[{a, b}], bounds}`；
//! 这里用 Cairo 原生绘制：平移（拖空白处）、缩放（滚轮）、悬停高亮邻居并显示标题、点击打开（Ctrl 新标签）、
//! 拖动节点本地移动，松手后带 `pinned` 重新请求布局。
//!
//! - 全库图谱是一个标签页（`GraphView::new_tab`），顶部有筛选与「收藏为书签」；
//! - 局部图谱放在右侧面板（`local_graph(page_id)`），可调深度。
//! 页面树变化时（合并 1 秒）重新请求；视图释放时退订。

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::ctx::{ctx, Topic};
use crate::core::rpc::call;
use crate::core::{icons, palette, tr};
use crate::features::workbench::TabView;
use crate::widgets::util;

#[derive(Clone, Debug)]
struct GNode {
    id: String,
    title: String,
    kind: String,
    x: f64,
    y: f64,
    r: f64,
    color: Option<gdk::RGBA>,
    /// 标签显示阈值（§12.9）：缩放 ≥ 它才画标题，0 总是画；老核心没有时为 None，按节点数与缩放自己判断
    label_zoom: Option<f64>,
}

#[derive(Clone, Debug, Default)]
struct Filters {
    tags: String,
    show_orphans: bool,
    show_attachments: bool,
    show_tags: bool,
    show_unresolved: bool,
}

impl Filters {
    fn to_json(&self) -> Value {
        let tags: Vec<String> = self.tags.split([',', ' ', '，']).map(|s| s.trim().trim_start_matches('#').to_string()).filter(|s| !s.is_empty()).collect();
        let mut f = json!({"show_orphans": self.show_orphans, "show_attachments": self.show_attachments, "show_tags": self.show_tags, "show_unresolved": self.show_unresolved});
        if !tags.is_empty() {
            f["tags"] = json!(tags);
        }
        f
    }
}

/// 画布：数据、视图变换、交互。全库与局部图谱共用。
pub struct GraphCanvas {
    pub area: gtk::DrawingArea,
    scope: String,
    page: String,
    depth: Cell<i64>,
    filters: RefCell<Filters>,
    nodes: RefCell<Vec<GNode>>,
    edges: RefCell<Vec<(usize, usize)>>,
    adj: RefCell<Vec<Vec<usize>>>,
    zoom: Cell<f64>,
    pan: Cell<(f64, f64)>,
    fitted: Cell<bool>,
    hover: Cell<Option<usize>>,
    drag: RefCell<Option<GDrag>>,
    pinned: RefCell<HashMap<String, (f64, f64)>>,
    status: gtk::Label,
    seq: Cell<u64>,
    reload_timer: RefCell<Option<glib::SourceId>>,
    sub: Cell<u64>,
    me: RefCell<std::rc::Weak<GraphCanvas>>,
    _t: crate::core::rescount::Tracker,
}

#[derive(Clone)]
enum GDrag {
    Pan((f64, f64)),
    Node { i: usize, x0: f64, y0: f64 },
}

impl Drop for GraphCanvas {
    fn drop(&mut self) {
        if self.sub.get() != 0 {
            ctx().off(self.sub.get());
        }
        if let Some(t) = self.reload_timer.borrow_mut().take() {
            t.remove();
        }
    }
}

impl GraphCanvas {
    fn new(scope: &str, page: &str) -> Rc<Self> {
        let area = gtk::DrawingArea::new();
        area.set_hexpand(true);
        area.set_vexpand(true);
        area.add_css_class("ln-canvas");
        let status = util::muted("");
        status.add_css_class("ln-small");
        status.set_wrap(false);
        status.set_single_line_mode(true);
        let g = Rc::new(GraphCanvas {
            area,
            scope: scope.to_string(),
            page: page.to_string(),
            depth: Cell::new(1),
            filters: RefCell::new(Filters { tags: String::new(), show_orphans: true, show_attachments: false, show_tags: false, show_unresolved: false }),
            nodes: RefCell::new(Vec::new()),
            edges: RefCell::new(Vec::new()),
            adj: RefCell::new(Vec::new()),
            zoom: Cell::new(1.0),
            pan: Cell::new((0.0, 0.0)),
            fitted: Cell::new(false),
            hover: Cell::new(None),
            drag: RefCell::new(None),
            pinned: RefCell::new(HashMap::new()),
            status,
            seq: Cell::new(0),
            reload_timer: RefCell::new(None),
            sub: Cell::new(0),
            me: RefCell::new(std::rc::Weak::new()),
            _t: crate::core::rescount::Tracker::new("graph_view"),
        });
        g.me.replace(Rc::downgrade(&g));
        {
            let w = Rc::downgrade(&g);
            g.area.set_draw_func(move |_, cr, width, height| {
                if let Some(g) = w.upgrade() {
                    g.draw(cr, width as f64, height as f64);
                }
            });
            let w = Rc::downgrade(&g);
            g.area.connect_resize(move |_, _, _| {
                if let Some(g) = w.upgrade() {
                    if !g.fitted.get() && !g.nodes.borrow().is_empty() {
                        g.fit();
                    }
                }
            });
        }
        g.install_input();
        // 节点颜色由核心按主题给：深浅色或强调色变了重新取
        crate::features::heavy::on_theme_change(&g, |g| g.load());
        let w = Rc::downgrade(&g);
        let sub = ctx().on(Topic::Tree, move || {
            if let Some(g) = w.upgrade() {
                g.reload_soon();
            }
        });
        g.sub.set(sub);
        g
    }

    fn reload_soon(self: &Rc<Self>) {
        if let Some(t) = self.reload_timer.borrow_mut().take() {
            t.remove();
        }
        let w = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(1000), move || {
            if let Some(g) = w.upgrade() {
                g.reload_timer.replace(None);
                g.load();
            }
        });
        self.reload_timer.replace(Some(id));
    }

    pub fn load(self: &Rc<Self>) {
        let (w, h) = (self.area.width().max(600) as f64, self.area.height().max(400) as f64);
        let mut p = json!({"ws": ctx().active(), "scope": self.scope, "filters": self.filters.borrow().to_json(), "size": {"w": w, "h": h},
            "theme": crate::app::theme::theme_name(), "accent": crate::core::palette::accent_name()});
        if self.scope == "local" {
            p["page_id"] = json!(self.page);
            p["depth"] = json!(self.depth.get());
        }
        let pinned = self.pinned.borrow().clone();
        if !pinned.is_empty() {
            p["pinned"] = json!(pinned.iter().map(|(k, (x, y))| (k.clone(), json!([x, y]))).collect::<serde_json::Map<_, _>>());
        }
        let seq = self.seq.get() + 1;
        self.seq.set(seq);
        let w = Rc::downgrade(self);
        glib::spawn_future_local(async move {
            let r = call("graph.get", p).await;
            let Some(g) = w.upgrade() else { return };
            if g.seq.get() != seq {
                return;
            }
            match r {
                Ok(v) => {
                    g.set_data(&v);
                    g.status.set_text(&crate::trf!("linux.graph.count", nodes = g.nodes.borrow().len(), edges = g.edges.borrow().len()));
                }
                Err(e) if crate::features::heavy::is_missing(&e) => g.status.set_text(&tr("linux.heavy.not_available")),
                Err(e) => g.status.set_text(&e.text()),
            }
            g.area.queue_draw();
        });
    }

    fn set_data(&self, v: &Value) {
        let mut idx: HashMap<String, usize> = HashMap::new();
        let nodes: Vec<GNode> = v
            .get("nodes")
            .and_then(Value::as_array)
            .map(|a| {
                a.iter()
                    .enumerate()
                    .map(|(i, n)| {
                        let id = n.get("id").and_then(Value::as_str).unwrap_or("").to_string();
                        idx.insert(id.clone(), i);
                        let f = |k: &str| n.get(k).and_then(Value::as_f64).unwrap_or(0.0);
                        GNode {
                            id,
                            title: n.get("title").and_then(Value::as_str).unwrap_or("").to_string(),
                            kind: n.get("kind").and_then(Value::as_str).unwrap_or("page").to_string(),
                            x: f("x"),
                            y: f("y"),
                            r: n.get("r").and_then(Value::as_f64).unwrap_or(4.0).max(2.0),
                            color: n.get("color").and_then(Value::as_str).and_then(palette::parse),
                            label_zoom: n.get("label_zoom").and_then(Value::as_f64),
                        }
                    })
                    .collect()
            })
            .unwrap_or_default();
        let mut adj = vec![Vec::new(); nodes.len()];
        let edges: Vec<(usize, usize)> = v
            .get("edges")
            .and_then(Value::as_array)
            .map(|a| {
                a.iter()
                    .filter_map(|e| {
                        let get = |k: &str, i: usize| e.get(k).or_else(|| e.get(i)).and_then(Value::as_str).map(String::from);
                        let (a, b) = (get("a", 0)?, get("b", 1)?);
                        Some((*idx.get(&a)?, *idx.get(&b)?))
                    })
                    .collect()
            })
            .unwrap_or_default();
        for (a, b) in &edges {
            adj[*a].push(*b);
            adj[*b].push(*a);
        }
        let mut nodes = nodes;
        // 核心还没有布局（laid_out: false，或节点都挤在一点）时先在本地做一次力导向（同网页版的兜底）
        let laid = v.get("laid_out").and_then(Value::as_bool).unwrap_or(true);
        let spread = nodes.iter().map(|n| (n.x, n.y)).fold((f64::MAX, f64::MIN), |(lo, hi), (x, y)| (lo.min(x.min(y)), hi.max(x.max(y))));
        if nodes.len() > 1 && (!laid || spread.1 - spread.0 < 1.0) {
            fallback_layout(&mut nodes, &edges);
        }
        let first = self.nodes.borrow().is_empty();
        self.nodes.replace(nodes);
        self.edges.replace(edges);
        self.adj.replace(adj);
        self.hover.set(None);
        if first || !self.fitted.get() {
            self.fit();
        }
    }

    fn bounds(&self) -> Option<(f64, f64, f64, f64)> {
        let nodes = self.nodes.borrow();
        if nodes.is_empty() {
            return None;
        }
        let (mut x0, mut y0, mut x1, mut y1) = (f64::MAX, f64::MAX, f64::MIN, f64::MIN);
        for n in nodes.iter() {
            x0 = x0.min(n.x - n.r);
            y0 = y0.min(n.y - n.r);
            x1 = x1.max(n.x + n.r);
            y1 = y1.max(n.y + n.r);
        }
        Some((x0, y0, (x1 - x0).max(1.0), (y1 - y0).max(1.0)))
    }

    pub fn fit(&self) {
        let (w, h) = (self.area.width() as f64, self.area.height() as f64);
        let Some((x, y, bw, bh)) = self.bounds() else { return };
        if w <= 0.0 || h <= 0.0 {
            return;
        }
        let z = ((w - 60.0) / bw).min((h - 60.0) / bh).clamp(0.05, 3.0);
        self.zoom.set(z);
        self.pan.set((w / 2.0 - (x + bw / 2.0) * z, h / 2.0 - (y + bh / 2.0) * z));
        self.fitted.set(true);
        self.area.queue_draw();
    }

    fn to_world(&self, sx: f64, sy: f64) -> (f64, f64) {
        let (px, py) = self.pan.get();
        let z = self.zoom.get();
        ((sx - px) / z, (sy - py) / z)
    }

    fn node_at(&self, sx: f64, sy: f64) -> Option<usize> {
        let (wx, wy) = self.to_world(sx, sy);
        let z = self.zoom.get();
        self.nodes.borrow().iter().enumerate().rev().find(|(_, n)| ((n.x - wx).powi(2) + (n.y - wy).powi(2)).sqrt() <= n.r + 4.0 / z).map(|(i, _)| i)
    }

    fn color_of(&self, n: &GNode) -> gdk::RGBA {
        if let Some(c) = n.color {
            return c;
        }
        if self.scope == "local" && n.id == self.page {
            return palette::color("accent");
        }
        match n.kind.as_str() {
            "tag" => palette::color("c-green"),
            "file" => palette::color("c-orange"),
            "unresolved" => palette::color("text-3"),
            _ => palette::color("text-2"),
        }
    }

    fn draw(&self, cr: &gtk::cairo::Context, _w: f64, _h: f64) {
        let bg = palette::color("bg");
        cr.set_source_rgba(bg.red() as f64, bg.green() as f64, bg.blue() as f64, 1.0);
        let _ = cr.paint();
        let nodes = self.nodes.borrow();
        if nodes.is_empty() {
            return;
        }
        let (px, py) = self.pan.get();
        let z = self.zoom.get();
        let hover = self.hover.get();
        let adj = self.adj.borrow();
        let near = |i: usize| -> bool {
            match hover {
                Some(h) => h == i || adj.get(h).map(|l| l.contains(&i)).unwrap_or(false),
                None => true,
            }
        };
        let border = palette::color("border-strong");
        let accent = palette::color("accent");
        cr.set_line_width(1.0);
        for (a, b) in self.edges.borrow().iter() {
            let (na, nb) = (&nodes[*a], &nodes[*b]);
            let hl = hover.map(|h| h == *a || h == *b).unwrap_or(false);
            let c = if hl { accent } else { border };
            let alpha = if hover.is_some() && !hl { 0.25 } else { 1.0 };
            cr.set_source_rgba(c.red() as f64, c.green() as f64, c.blue() as f64, c.alpha() as f64 * alpha);
            cr.move_to(na.x * z + px, na.y * z + py);
            cr.line_to(nb.x * z + px, nb.y * z + py);
            let _ = cr.stroke();
        }
        let text = palette::color("text");
        let show_labels = z > 0.7 || nodes.len() < 60;
        for (i, n) in nodes.iter().enumerate() {
            let c = if hover == Some(i) { accent } else { self.color_of(n) };
            let alpha = if near(i) { 1.0 } else { 0.3 };
            let (sx, sy) = (n.x * z + px, n.y * z + py);
            let r = (n.r * z).clamp(2.5, 40.0);
            cr.set_source_rgba(c.red() as f64, c.green() as f64, c.blue() as f64, alpha);
            cr.arc(sx, sy, r, 0.0, std::f64::consts::TAU);
            if n.kind == "unresolved" {
                cr.set_dash(&[2.0, 2.0], 0.0);
                let _ = cr.stroke();
                cr.set_dash(&[], 0.0);
            } else {
                let _ = cr.fill();
            }
            let label_on = match n.label_zoom {
                Some(lz) => z >= lz,
                None => show_labels,
            };
            if (label_on && near(i)) || hover.map(|h| near(i) && hover.is_some() && (h == i || adj[h].contains(&i))).unwrap_or(false) {
                let title = if n.title.is_empty() { tr("common.untitled") } else if n.kind == "tag" { format!("#{}", n.title) } else { n.title.clone() };
                let layout = pangocairo::functions::create_layout(cr);
                let mut fd = gtk::pango::FontDescription::new();
                fd.set_family(&crate::core::metrics::fonts().family);
                fd.set_absolute_size(12.0 * gtk::pango::SCALE as f64);
                if hover == Some(i) {
                    fd.set_weight(gtk::pango::Weight::Bold);
                }
                layout.set_font_description(Some(&fd));
                layout.set_text(&title);
                layout.set_width((180.0 * gtk::pango::SCALE as f64) as i32);
                layout.set_ellipsize(gtk::pango::EllipsizeMode::End);
                let (_, lg) = layout.extents();
                let tw = lg.width() as f64 / gtk::pango::SCALE as f64;
                cr.move_to(sx - tw / 2.0, sy + r + 3.0);
                cr.set_source_rgba(text.red() as f64, text.green() as f64, text.blue() as f64, alpha);
                pangocairo::functions::show_layout(cr, &layout);
            }
        }
    }

    fn install_input(self: &Rc<Self>) {
        let motion = gtk::EventControllerMotion::new();
        {
            let w = Rc::downgrade(self);
            motion.connect_motion(move |_, x, y| {
                let Some(g) = w.upgrade() else { return };
                if g.drag.borrow().is_some() {
                    return;
                }
                let h = g.node_at(x, y);
                if h != g.hover.get() {
                    g.hover.set(h);
                    g.area.set_cursor_from_name(Some(if h.is_some() { "pointer" } else { "default" }));
                    if let Some(i) = h {
                        let t = g.nodes.borrow()[i].title.clone();
                        g.area.set_tooltip_text(Some(&t));
                    } else {
                        g.area.set_tooltip_text(None);
                    }
                    g.area.queue_draw();
                }
            });
            let w = Rc::downgrade(self);
            motion.connect_leave(move |_| {
                if let Some(g) = w.upgrade() {
                    g.hover.set(None);
                    g.area.queue_draw();
                }
            });
        }
        self.area.add_controller(motion);
        let click = gtk::GestureClick::new();
        {
            let w = Rc::downgrade(self);
            click.connect_released(move |c, n, x, y| {
                let Some(g) = w.upgrade() else { return };
                if n != 1 {
                    return;
                }
                let Some(i) = g.node_at(x, y) else { return };
                let ctrl = c.current_event_state().contains(gdk::ModifierType::CONTROL_MASK);
                let node = g.nodes.borrow()[i].clone();
                g.open_node(&node, ctrl);
            });
        }
        self.area.add_controller(click);
        let drag = gtk::GestureDrag::new();
        {
            let w = Rc::downgrade(self);
            drag.connect_drag_begin(move |_, x, y| {
                let Some(g) = w.upgrade() else { return };
                let d = match g.node_at(x, y) {
                    Some(i) => {
                        let n = &g.nodes.borrow()[i];
                        GDrag::Node { i, x0: n.x, y0: n.y }
                    }
                    None => GDrag::Pan(g.pan.get()),
                };
                g.drag.replace(Some(d));
            });
            let w = Rc::downgrade(self);
            drag.connect_drag_update(move |_, dx, dy| {
                let Some(g) = w.upgrade() else { return };
                let d = g.drag.borrow().clone();
                match d {
                    Some(GDrag::Pan(p0)) => g.pan.set((p0.0 + dx, p0.1 + dy)),
                    Some(GDrag::Node { i, x0, y0 }) => {
                        let z = g.zoom.get();
                        if let Some(n) = g.nodes.borrow_mut().get_mut(i) {
                            n.x = x0 + dx / z;
                            n.y = y0 + dy / z;
                        }
                    }
                    None => {}
                }
                g.area.queue_draw();
            });
            let w = Rc::downgrade(self);
            drag.connect_drag_end(move |_, dx, dy| {
                let Some(g) = w.upgrade() else { return };
                let d = g.drag.replace(None);
                if let Some(GDrag::Node { i, .. }) = d {
                    if dx.abs() + dy.abs() > 3.0 {
                        let n = g.nodes.borrow()[i].clone();
                        g.pinned.borrow_mut().insert(n.id, (n.x, n.y));
                        g.fitted.set(true);
                        g.load();
                    }
                }
            });
        }
        self.area.add_controller(drag);
        let scroll = gtk::EventControllerScroll::new(gtk::EventControllerScrollFlags::VERTICAL);
        {
            let w = Rc::downgrade(self);
            let pointer: Rc<Cell<(f64, f64)>> = Rc::new(Cell::new((0.0, 0.0)));
            let m2 = gtk::EventControllerMotion::new();
            {
                let p = pointer.clone();
                m2.connect_motion(move |_, x, y| p.set((x, y)));
            }
            self.area.add_controller(m2);
            scroll.connect_scroll(move |_, _, dy| {
                let Some(g) = w.upgrade() else { return glib::Propagation::Proceed };
                let (sx, sy) = pointer.get();
                let (wx, wy) = g.to_world(sx, sy);
                let z = (g.zoom.get() * if dy < 0.0 { 1.12 } else { 1.0 / 1.12 }).clamp(0.05, 6.0);
                g.zoom.set(z);
                g.pan.set((sx - wx * z, sy - wy * z));
                g.area.queue_draw();
                glib::Propagation::Stop
            });
        }
        self.area.add_controller(scroll);
    }

    fn open_node(&self, n: &GNode, new_tab: bool) {
        let Some(m) = crate::app::main() else { return };
        match n.kind.as_str() {
            "tag" => crate::features::obsidian::switcher::open_search_with(&format!("tag:#{}", n.title)),
            "file" => m.workbench.open_file(&json!({"id": n.id, "name": n.title}), new_tab),
            "unresolved" => util::toast_info(&crate::trf!("linux.graph.unresolved", title = n.title)),
            _ => m.workbench.open_page(&n.id, new_tab),
        }
    }
}

// ---------- 全库图谱标签页 ----------

pub struct GraphView {
    root: gtk::Box,
    canvas: Rc<GraphCanvas>,
}

impl GraphView {
    pub fn new_tab() -> Rc<dyn TabView> {
        let root = util::vbox(0);
        root.add_css_class("ln-page");
        let canvas = GraphCanvas::new("all", "");
        let bar = util::hbox(8);
        bar.add_css_class("ln-topbar");
        bar.append(&icons::image("graph", 16));
        let title = gtk::Label::new(Some(&tr("linux.graph.title")));
        title.add_css_class("ln-bold");
        bar.append(&title);
        bar.append(&canvas.status);
        bar.append(&util::spacer());
        let tags = util::entry("", &tr("linux.graph.filter_tags"));
        tags.set_width_chars(16);
        bar.append(&tags);
        let mk = |key: &str, on: bool| {
            let c = gtk::CheckButton::with_label(&tr(key));
            c.set_active(on);
            c
        };
        let f = canvas.filters.borrow().clone();
        let orphans = mk("linux.graph.orphans", f.show_orphans);
        let files = mk("linux.graph.attachments", f.show_attachments);
        let tagn = mk("linux.graph.tags", f.show_tags);
        let unres = mk("linux.graph.unresolved_links", f.show_unresolved);
        for c in [&orphans, &files, &tagn, &unres] {
            bar.append(c);
        }
        let fit = util::icon_button("view:fit", &tr("linux.heavy.fit"));
        bar.append(&fit);
        let star = util::icon_button("star", &tr("linux.graph.bookmark"));
        bar.append(&star);
        root.append(&bar);
        root.append(&canvas.area);
        let apply = {
            let w = Rc::downgrade(&canvas);
            let (tags, orphans, files, tagn, unres) = (tags.downgrade(), orphans.downgrade(), files.downgrade(), tagn.downgrade(), unres.downgrade());
            Rc::new(move || {
                let Some(g) = w.upgrade() else { return };
                let get = |c: &glib::WeakRef<gtk::CheckButton>| c.upgrade().map(|c| c.is_active()).unwrap_or(false);
                *g.filters.borrow_mut() = Filters {
                    tags: tags.upgrade().map(|t| t.text().to_string()).unwrap_or_default(),
                    show_orphans: get(&orphans),
                    show_attachments: get(&files),
                    show_tags: get(&tagn),
                    show_unresolved: get(&unres),
                };
                g.fitted.set(false);
                g.load();
            })
        };
        for c in [&orphans, &files, &tagn, &unres] {
            let a = apply.clone();
            c.connect_toggled(move |_| a());
        }
        {
            let a = apply.clone();
            tags.connect_activate(move |_| a());
        }
        {
            let w = Rc::downgrade(&canvas);
            fit.connect_clicked(move |_| {
                if let Some(g) = w.upgrade() {
                    g.fit();
                }
            });
            let w = Rc::downgrade(&canvas);
            star.connect_clicked(move |_| {
                if let Some(g) = w.upgrade() {
                    crate::features::obsidian::bookmarks::add_graph(g.filters.borrow().to_json());
                }
            });
        }
        canvas.load();
        Rc::new(GraphView { root, canvas })
    }
}

impl TabView for GraphView {
    fn widget(&self) -> gtk::Widget {
        self.root.clone().upcast()
    }
    fn title(&self) -> String {
        tr("linux.graph.title")
    }
    fn icon(&self) -> String {
        "graph".into()
    }
    fn reload(&self) {
        self.canvas.load();
    }
    fn close(&self) {
        // 释放数据；订阅在画布释放时退订
        self.canvas.nodes.replace(Vec::new());
        self.canvas.edges.replace(Vec::new());
        self.canvas.adj.replace(Vec::new());
        if self.canvas.sub.get() != 0 {
            ctx().off(self.canvas.sub.replace(0));
        }
    }
}

// ---------- 局部图谱（右侧面板） ----------

/// 局部图谱：当前页面与它 N 层以内的链接。
pub fn local_graph(page_id: &str) -> gtk::Widget {
    let root = util::vbox(4);
    let canvas = GraphCanvas::new("local", page_id);
    canvas.area.set_size_request(-1, 280);
    let bar = util::hbox(6);
    bar.append(&util::muted(&tr("linux.graph.depth")));
    let depth = gtk::SpinButton::with_range(1.0, 5.0, 1.0);
    depth.set_value(1.0);
    bar.append(&depth);
    bar.append(&util::spacer());
    let fit = util::icon_button("view:fit", &tr("linux.heavy.fit"));
    bar.append(&fit);
    let open_all = util::icon_button("external-link", &tr("linux.graph.title"));
    bar.append(&open_all);
    root.append(&bar);
    root.append(&canvas.area);
    root.append(&canvas.status);
    {
        let w = Rc::downgrade(&canvas);
        depth.connect_value_changed(move |s| {
            if let Some(g) = w.upgrade() {
                g.depth.set(s.value() as i64);
                g.fitted.set(false);
                g.load();
            }
        });
        let w = Rc::downgrade(&canvas);
        fit.connect_clicked(move |_| {
            if let Some(g) = w.upgrade() {
                g.fit();
            }
        });
        open_all.connect_clicked(|_| {
            if let Some(m) = crate::app::main() {
                m.workbench.open_graph();
            }
        });
    }
    canvas.load();
    unsafe {
        root.set_data("ln-graph-canvas", canvas);
    }
    root.upcast()
}


/// 本地兜底布局：圆周起步的简单力导向（Fruchterman–Reingold），节点多时少迭代几轮。
fn fallback_layout(nodes: &mut [GNode], edges: &[(usize, usize)]) {
    let n = nodes.len();
    let area = (n as f64).sqrt() * 120.0;
    for (i, nd) in nodes.iter_mut().enumerate() {
        let a = i as f64 / n as f64 * std::f64::consts::TAU;
        nd.x = a.cos() * area / 2.0;
        nd.y = a.sin() * area / 2.0;
    }
    let k = area / (n as f64).sqrt().max(1.0);
    let iters = if n > 1500 { 30 } else if n > 300 { 80 } else { 200 };
    let mut temp = area / 10.0;
    for _ in 0..iters {
        let mut disp = vec![(0.0f64, 0.0f64); n];
        for i in 0..n {
            for j in (i + 1)..n {
                let (dx, dy) = (nodes[i].x - nodes[j].x, nodes[i].y - nodes[j].y);
                let d = (dx * dx + dy * dy).sqrt().max(0.01);
                let f = k * k / d;
                disp[i].0 += dx / d * f;
                disp[i].1 += dy / d * f;
                disp[j].0 -= dx / d * f;
                disp[j].1 -= dy / d * f;
            }
        }
        for &(a, b) in edges {
            let (dx, dy) = (nodes[a].x - nodes[b].x, nodes[a].y - nodes[b].y);
            let d = (dx * dx + dy * dy).sqrt().max(0.01);
            let f = d * d / k;
            disp[a].0 -= dx / d * f;
            disp[a].1 -= dy / d * f;
            disp[b].0 += dx / d * f;
            disp[b].1 += dy / d * f;
        }
        for (i, nd) in nodes.iter_mut().enumerate() {
            // 向中心的弱引力，孤立节点不会飞走
            disp[i].0 -= nd.x * 0.05;
            disp[i].1 -= nd.y * 0.05;
            let d = (disp[i].0 * disp[i].0 + disp[i].1 * disp[i].1).sqrt().max(0.01);
            nd.x += disp[i].0 / d * d.min(temp);
            nd.y += disp[i].1 / d * d.min(temp);
        }
        temp *= 0.96;
    }
}
