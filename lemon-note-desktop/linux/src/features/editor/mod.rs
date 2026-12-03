//! 页面编辑器（docs/desktop.md §11、§14.5）。
//!
//! - 页面是一个虚拟化的纵向块列表：块多时只为可见区域上下各多一屏建原生视图，其余用占位间隔（高度先估算，
//!   建过的记下实测高度）；滚出去的块视图释放（焦点所在的块保留）。
//! - 每个文本块是一个 GtkTextView（`text::LnTextView`）。打字由 GTK 处理（输入法、拼写、查词都是系统的），
//!   缓冲区变化后把叶子的行内 JSON 写回块；其余全部编辑行为（回车、退格合并、缩进、快捷输入、斜杠菜单、
//!   格式、粘贴、拖动……）都调核心 `edit.apply`（§11），结果整体替换窗口里的块并按返回的选区放光标。
//! - 提交：变化的块 150 ms 后经 `POST /api/pages/{id}/ops` 提交，`put` 带 `base_data`（上次确认的内容，三方合并
//!   的基准，防丢字）、`base_seq` 与 `base_version`；响应里有合并后的 `data` 时换进视图（期间又打了字就用
//!   `edit.merge3` 三方合并）。
//! - 远端改动（`blocks` 消息）：`seq` 不新的丢掉；本地有未提交改动或正在提交的块先立即提交、以服务器合并结果为准；
//!   其余直接替换（光标按文字差异映射、输入法组字期间推迟）。
//! - 撤销 / 重做按 §11.6：一步记录块的前后 JSON 与选区，连续输入 500 ms 内合并；撤销结果同样提交。

pub mod block;
pub mod find;
pub mod fracidx;
pub mod menus;
pub mod text;

use std::cell::{Cell, RefCell};
use std::collections::{HashMap, HashSet};
use std::rc::{Rc, Weak};
use std::time::{Duration, Instant};

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use self::block::{Act, BlockView, Leaf};
use crate::core::ctx::ctx;
use crate::core::rpc::{call, RpcError};
use crate::core::{api, tr};
use crate::widgets::util;

/// 一个顶层块。
pub struct Row {
    pub id: String,
    pub node: Value,
    pub view: Option<Rc<BlockView>>,
    pub height: i32,
    pub measured: bool,
}

/// 服务器确认过的块状态。
#[derive(Clone)]
struct Known {
    version: i64,
    seq: i64,
    position: String,
    json: String,
    data: Value,
}

/// 撤销栈的一步（§11.6）。
#[derive(Clone)]
struct Step {
    blocks: Vec<(String, Option<Value>, Option<Value>, usize, usize)>,
    sel_before: Value,
    sel_after: Value,
    at: Instant,
    typing_leaf: Option<(String, usize)>,
}

/// 编辑器选区状态（界面这一侧）。
#[derive(Clone, Debug, Default, PartialEq)]
pub enum Sel {
    #[default]
    None,
    Text { block: String, leaf: usize },
    Node { block: String, path: Vec<usize> },
    Blocks(Vec<String>),
}

pub struct PageEditor {
    pub ws: String,
    pub page: String,
    pub space: String,
    pub editable: Cell<bool>,
    small: bool,
    pub root: gtk::Box,
    list: gtk::Box,
    pub findbar: gtk::Revealer,
    scroller: gtk::ScrolledWindow,
    pub rows: RefCell<Vec<Row>>,
    known: RefCell<HashMap<String, Known>>,
    dirty: RefCell<HashSet<String>>,
    inflight: RefCell<HashSet<String>>,
    commit_timer: RefCell<Option<glib::SourceId>>,
    committing: Cell<bool>,
    undo: RefCell<Vec<Step>>,
    redo: RefCell<Vec<Step>>,
    pub sel: RefCell<Sel>,
    /// 「继续输入标记」（按了 Ctrl+B 还没打字）
    pending_marks: RefCell<Option<Value>>,
    /// 程序写缓冲区时不当作用户输入
    suppress: Cell<u32>,
    /// insert-text 记下的插入位置与要延续的标记
    pending_insert: RefCell<Option<(i32, Vec<String>)>>,
    spacers: RefCell<Vec<gtk::Box>>,
    relayout_pending: Cell<bool>,
    virtualize: Cell<bool>,
    presence: RefCell<HashMap<String, Value>>,
    presence_timer: RefCell<Option<glib::SourceId>>,
    presence_ok: Cell<bool>,
    preedit: Cell<bool>,
    deferred_remote: RefCell<Vec<Value>>,
    on_save: RefCell<Vec<Rc<dyn Fn(&str)>>>,
    on_changed: RefCell<Vec<Rc<dyn Fn()>>>,
    config: RefCell<Value>,
    pub menu: menus::MenuState,
    pub find_state: find::FindState,
    drag: RefCell<Option<(f64, f64, usize, bool)>>,
    handlers: RefCell<Vec<glib::SignalHandlerId>>,
    closed: Cell<bool>,
    me: RefCell<Weak<PageEditor>>,
    _t: crate::core::rescount::Tracker,
}

fn bid(n: &Value) -> String {
    n.get("attrs").and_then(|a| a.get("id")).and_then(Value::as_str).unwrap_or("").to_string()
}

fn canon(v: &Value) -> String {
    v.to_string()
}

impl PageEditor {
    pub fn new(ws: &str, page: &str, space: &str, blocks: &[Value], editable: bool, scroller: &gtk::ScrolledWindow, flags: &Value) -> Rc<Self> {
        let root = util::vbox(0);
        root.add_css_class("ln-editor");
        root.set_focusable(true);
        let list = util::vbox(2);
        root.append(&list);
        // 页面末尾的空白：点一下在最后加一个段落（同 Notion）
        let tail = util::vbox(0);
        tail.set_size_request(-1, 160);
        root.append(&tail);
        let findbar = gtk::Revealer::new();
        let mut rows: Vec<Row> = Vec::new();
        let mut known = HashMap::new();
        for b in blocks {
            let data = b.get("data").cloned().unwrap_or(Value::Null);
            let id = b.get("id").and_then(Value::as_str).map(String::from).unwrap_or_else(|| bid(&data));
            known.insert(
                id.clone(),
                Known { version: api::i(b, "version"), seq: api::i(b, "seq"), position: api::s(b, "position").to_string(), json: canon(&data), data: data.clone() },
            );
            let h = block::estimate(&data);
            rows.push(Row { id, node: data, view: None, height: h, measured: false });
        }
        let ed = Rc::new(PageEditor {
            ws: ws.to_string(),
            page: page.to_string(),
            space: space.to_string(),
            editable: Cell::new(editable),
            small: api::b(flags, "small_text"),
            root,
            list,
            findbar,
            scroller: scroller.clone(),
            rows: RefCell::new(rows),
            known: RefCell::new(known),
            dirty: RefCell::new(HashSet::new()),
            inflight: RefCell::new(HashSet::new()),
            commit_timer: RefCell::new(None),
            committing: Cell::new(false),
            undo: RefCell::new(Vec::new()),
            redo: RefCell::new(Vec::new()),
            sel: RefCell::new(Sel::None),
            pending_marks: RefCell::new(None),
            suppress: Cell::new(0),
            pending_insert: RefCell::new(None),
            spacers: RefCell::new(Vec::new()),
            relayout_pending: Cell::new(false),
            virtualize: Cell::new(false),
            presence: RefCell::new(HashMap::new()),
            presence_timer: RefCell::new(None),
            presence_ok: Cell::new(true),
            preedit: Cell::new(false),
            deferred_remote: RefCell::new(Vec::new()),
            on_save: RefCell::new(Vec::new()),
            on_changed: RefCell::new(Vec::new()),
            config: RefCell::new(Value::Null),
            menu: menus::MenuState::default(),
            find_state: find::FindState::default(),
            drag: RefCell::new(None),
            handlers: RefCell::new(Vec::new()),
            closed: Cell::new(false),
            me: RefCell::new(Weak::new()),
            _t: crate::core::rescount::Tracker::new("editor"),
        });
        ed.me.replace(Rc::downgrade(&ed));
        // 空页面：本地放一个空段落（第一次输入时提交）
        if ed.rows.borrow().is_empty() && editable {
            let id = new_id();
            let node = json!({"type": "paragraph", "attrs": {"id": id}});
            ed.rows.borrow_mut().push(Row { id, node, view: None, height: 34, measured: false });
        }
        ed.virtualize.set(ed.rows.borrow().len() > 80);
        find::install(&ed);
        ed.wire_root(&tail);
        // 换深浅色 / 强调色：标签颜色、块颜色都是建视图时取的，重建已有的块视图
        {
            let w = ed.weak();
            crate::app::theme::on_change(move || {
                let Some(ed) = w.upgrade() else { return false };
                if ed.closed.get() {
                    return false;
                }
                let ids: Vec<String> = ed.rows.borrow().iter().filter(|r| r.view.is_some()).map(|r| r.id.clone()).collect();
                let w2 = Rc::downgrade(&ed);
                glib::timeout_add_local_once(Duration::from_millis(150), move || {
                    if let Some(ed) = w2.upgrade() {
                        ed.rebuild_rows(&ids);
                    }
                });
                true
            });
        }
        ed.relayout();
        ed.load_config();
        ed
    }

    fn weak(&self) -> Weak<PageEditor> {
        self.me.borrow().clone()
    }

    /// 从列表上摘下一个块视图（还没挂上去的不动）。
    fn detach(&self, w: &impl IsA<gtk::Widget>) {
        if w.parent().as_ref() == Some(self.list.upcast_ref()) {
            self.list.remove(w);
        }
    }

    // ---------- 回调 ----------

    pub fn connect_save_state(&self, f: impl Fn(&str) + 'static) {
        self.on_save.borrow_mut().push(Rc::new(f));
    }

    pub fn connect_changed(&self, f: impl Fn() + 'static) {
        self.on_changed.borrow_mut().push(Rc::new(f));
    }

    fn emit_save(&self, s: &str) {
        let l: Vec<Rc<dyn Fn(&str)>> = self.on_save.borrow().clone();
        for f in l {
            f(s);
        }
    }

    fn emit_changed(&self) {
        let l: Vec<Rc<dyn Fn()>> = self.on_changed.borrow().clone();
        for f in l {
            f();
        }
    }

    fn load_config(&self) {
        let w = self.weak();
        glib::spawn_future_local(async move {
            if let Ok(c) = call("edit.config", json!({})).await {
                if let Some(ed) = w.upgrade() {
                    ed.config.replace(c);
                }
            }
        });
    }

    /// 快捷输入的触发字符（edit.config 的 input_triggers；没有时用契约里的默认集合）。
    fn is_trigger(&self, s: &str) -> bool {
        let cfg = self.config.borrow();
        if let Some(a) = cfg.get("input_triggers").and_then(Value::as_array) {
            return a.iter().any(|x| x.as_str() == Some(s));
        }
        matches!(s, " " | "*" | "_" | "~" | "`" | "$" | "-" | "\u{a0}")
    }

    // ---------- 虚拟化与布局 ----------

    fn editor_top(&self) -> f64 {
        let Some(child) = self.scroller.child() else { return 0.0 };
        self.root.compute_point(&child, &gtk::graphene::Point::new(0.0, 0.0)).map(|p| p.y() as f64).unwrap_or(0.0)
    }

    /// 安排一次重新排布（滚动、尺寸变化、块增删后）。
    pub fn relayout_soon(&self) {
        if self.relayout_pending.replace(true) {
            return;
        }
        let w = self.weak();
        glib::idle_add_local_once(move || {
            if let Some(ed) = w.upgrade() {
                ed.relayout_pending.set(false);
                ed.relayout();
            }
        });
    }

    /// 决定哪些块需要原生视图，按顺序排好子控件（块视图与占位间隔）。
    fn relayout(self: &Rc<Self>) {
        if self.closed.get() {
            return;
        }
        self.measure();
        let n = self.rows.borrow().len();
        let virt = (self.virtualize.get() || n > 80) && std::env::var("LN_NO_VIRT").map(|v| v.is_empty()).unwrap_or(true);
        self.virtualize.set(virt);
        let mut want = vec![true; n];
        if virt {
            let vadj = self.scroller.vadjustment();
            let top = vadj.value() - self.editor_top();
            let page = vadj.page_size().max(600.0);
            let (lo, hi) = (top - page, top + page * 2.0);
            let mut y = 0.0;
            let focus_block = self.focused_block();
            let rows = self.rows.borrow();
            for (i, r) in rows.iter().enumerate() {
                let h = r.height as f64;
                want[i] = (y + h >= lo && y <= hi) || Some(&r.id) == focus_block.as_ref() || self.find_state.pinned(&r.id);
                y += h + 2.0;
            }
        }
        // 建 / 释放视图
        let to_build: Vec<usize> = {
            let rows = self.rows.borrow();
            (0..n).filter(|&i| want[i] && rows[i].view.is_none()).collect()
        };
        for i in to_build {
            self.build_row(i);
        }
        {
            let mut rows = self.rows.borrow_mut();
            for (i, r) in rows.iter_mut().enumerate() {
                if !want[i] {
                    if let Some(v) = r.view.take() {
                        if v.root.height() > 0 {
                            r.height = v.root.height();
                            r.measured = true;
                        }
                        self.detach(&v.root);
                    }
                }
            }
        }
        // 子控件顺序：块视图与合并后的间隔
        let mut desired: Vec<gtk::Widget> = Vec::new();
        let mut gap = 0;
        let mut si = 0;
        {
            let rows = self.rows.borrow();
            let mut spacers = self.spacers.borrow_mut();
            let mut flush = |gap: &mut i32, desired: &mut Vec<gtk::Widget>, si: &mut usize| {
                if *gap > 0 {
                    if spacers.len() <= *si {
                        spacers.push(gtk::Box::new(gtk::Orientation::Vertical, 0));
                    }
                    let s = spacers[*si].clone();
                    s.set_size_request(-1, *gap);
                    desired.push(s.upcast());
                    *si += 1;
                    *gap = 0;
                }
            };
            for r in rows.iter() {
                match &r.view {
                    Some(v) => {
                        flush(&mut gap, &mut desired, &mut si);
                        desired.push(v.root.clone().upcast());
                    }
                    None => gap += r.height + 2,
                }
            }
            flush(&mut gap, &mut desired, &mut si);
        }
        let mut prev: Option<gtk::Widget> = None;
        for w in &desired {
            if w.parent().as_ref() != Some(self.list.upcast_ref()) {
                if let Some(p) = w.parent() {
                    if let Some(b) = p.downcast_ref::<gtk::Box>() {
                        b.remove(w);
                    }
                }
                self.list.insert_child_after(w, prev.as_ref());
            } else if w.prev_sibling() != prev {
                self.list.reorder_child_after(w, prev.as_ref());
            }
            prev = Some(w.clone());
        }
        // 多出来的子控件（不再需要的间隔）
        let mut c = prev.as_ref().and_then(|p| p.next_sibling()).or_else(|| if desired.is_empty() { self.list.first_child() } else { None });
        while let Some(w) = c {
            c = w.next_sibling();
            self.list.remove(&w);
        }
        self.update_toc();
    }

    /// 记下已建视图的实测高度；视口上方的块高度变化时补偿滚动位置，内容不跳。
    fn measure(&self) {
        let vadj = self.scroller.vadjustment();
        let top = vadj.value() - self.editor_top();
        let mut y = 0.0;
        let mut delta = 0.0;
        let mut rows = self.rows.borrow_mut();
        for r in rows.iter_mut() {
            if let Some(v) = &r.view {
                let h = v.root.height();
                if h > 0 && h != r.height {
                    if y + (r.height as f64) < top {
                        delta += (h - r.height) as f64;
                    }
                    r.height = h;
                    r.measured = true;
                }
            }
            y += r.height as f64 + 2.0;
        }
        if delta.abs() >= 1.0 && self.virtualize.get() {
            vadj.set_value(vadj.value() + delta);
        }
    }

    fn wire_root(self: &Rc<Self>, tail: &gtk::Box) {
        let vadj = self.scroller.vadjustment();
        let w = self.weak();
        let h = vadj.connect_value_changed(move |_| {
            if let Some(ed) = w.upgrade() {
                if ed.virtualize.get() {
                    ed.relayout_soon();
                }
                menus::hide_floating(&ed);
            }
        });
        self.handlers.borrow_mut().push(h);
        // 末尾空白：点击 = 聚焦最后一个段落（最后一块不是空段落时新建一个）
        let g = gtk::GestureClick::new();
        let w = self.weak();
        g.connect_released(move |_, _, _, _| {
            if let Some(ed) = w.upgrade() {
                ed.click_tail();
            }
        });
        tail.add_controller(g);
        // 跨块拖选：在捕获阶段观察拖动，越出起始块时转为块选择（§14.5）
        let drag = gtk::GestureDrag::new();
        drag.set_propagation_phase(gtk::PropagationPhase::Capture);
        let w = self.weak();
        drag.connect_drag_begin(move |_, x, y| {
            if let Some(ed) = w.upgrade() {
                let r = ed.row_at_y(y);
                ed.drag.replace(r.map(|i| (x, y, i, false)));
                if !matches!(&*ed.sel.borrow(), Sel::Text { .. }) {
                    ed.clear_block_selection();
                }
            }
        });
        let w = self.weak();
        drag.connect_drag_update(move |g, _dx, dy| {
            let Some(ed) = w.upgrade() else { return };
            let st = *ed.drag.borrow();
            let Some((sx, sy, start, active)) = st else { return };
            let y = sy + dy;
            let cur = ed.row_at_y(y).unwrap_or(start);
            if cur != start || active {
                if !active {
                    g.set_state(gtk::EventSequenceState::Claimed);
                    ed.drag.replace(Some((sx, sy, start, true)));
                    ed.root.grab_focus();
                }
                let (a, b) = (start.min(cur), start.max(cur));
                let ids: Vec<String> = ed.rows.borrow()[a..=b].iter().map(|r| r.id.clone()).collect();
                ed.set_block_selection(ids);
            }
        });
        let w = self.weak();
        drag.connect_drag_end(move |_, _, _| {
            if let Some(ed) = w.upgrade() {
                ed.drag.replace(None);
            }
        });
        self.list.add_controller(drag);
        // 块选择 / 节点选择时的键盘（焦点在编辑器根上）
        let key = gtk::EventControllerKey::new();
        let w = self.weak();
        key.connect_key_pressed(move |_, k, _, m| {
            let Some(ed) = w.upgrade() else { return glib::Propagation::Proceed };
            if ed.root_key(k, m) {
                glib::Propagation::Stop
            } else {
                glib::Propagation::Proceed
            }
        });
        self.root.add_controller(key);
        // 拖放：块移动、系统文件、页面
        menus::install_drop(self);
        // 尺寸变化（窗口变宽变窄）时重新测量
        let w = self.weak();
        self.list.connect_notify_local(Some("width-request"), move |_, _| {
            if let Some(ed) = w.upgrade() {
                ed.relayout_soon();
            }
        });
        let w = self.weak();
        glib::timeout_add_local(Duration::from_millis(700), move || {
            let Some(ed) = w.upgrade() else { return glib::ControlFlow::Break };
            if ed.closed.get() {
                return glib::ControlFlow::Break;
            }
            if ed.virtualize.get() {
                ed.measure();
            }
            glib::ControlFlow::Continue
        });
    }

    /// 编辑器坐标 y 处的块序号。
    fn row_at_y(&self, y: f64) -> Option<usize> {
        let rows = self.rows.borrow();
        let mut cy = 0.0;
        for (i, r) in rows.iter().enumerate() {
            let h = match &r.view {
                Some(v) => {
                    if let Some(p) = v.root.compute_point(&self.list, &gtk::graphene::Point::new(0.0, 0.0)) {
                        cy = p.y() as f64;
                    }
                    v.root.height().max(1) as f64
                }
                None => r.height as f64,
            };
            if y >= cy && y < cy + h + 2.0 {
                return Some(i);
            }
            cy += h + 2.0;
        }
        if rows.is_empty() {
            None
        } else {
            Some(rows.len() - 1)
        }
    }

    fn click_tail(self: &Rc<Self>) {
        if !self.editable.get() {
            return;
        }
        let last = self.rows.borrow().last().map(|r| (r.id.clone(), r.node.clone()));
        if let Some((id, node)) = &last {
            if api::s(node, "type") == "paragraph" && api::arr(node, "content").is_empty() {
                self.focus_leaf(id, 0, Some(0));
                return;
            }
        }
        let id = new_id();
        let node = json!({"type": "paragraph", "attrs": {"id": id}});
        let before = self.sel_value();
        let idx = self.rows.borrow().len();
        self.rows.borrow_mut().push(Row { id: id.clone(), node: node.clone(), view: None, height: 34, measured: false });
        self.push_step(Step { blocks: vec![(id.clone(), None, Some(node), idx, idx)], sel_before: before, sel_after: Value::Null, at: Instant::now(), typing_leaf: None });
        self.mark_dirty(&id);
        self.relayout();
        self.focus_leaf(&id, 0, Some(0));
    }

    // ---------- 块视图 ----------

    fn build_row(self: &Rc<Self>, i: usize) {
        let (id, node) = {
            let rows = self.rows.borrow();
            (rows[i].id.clone(), rows[i].node.clone())
        };
        let w = self.weak();
        let bid2 = id.clone();
        let act: block::ActFn = Rc::new(move |a: Act| {
            if let Some(ed) = w.upgrade() {
                ed.on_act(&bid2, a);
            }
        });
        let v = Rc::new(block::build(&self.ws, &self.page, &node, self.editable.get(), self.small, act));
        for (li, lf) in v.leaves.iter().enumerate() {
            self.wire_leaf(&id, li, lf);
        }
        menus::install_gutter(self, &v);
        // 挂上去以后让每个文本视图重新校验一次布局
        {
            let vw = Rc::downgrade(&v);
            glib::idle_add_local_once(move || {
                if let Some(v) = vw.upgrade() {
                    for lf in &v.leaves {
                        lf.tv.revalidate();
                    }
                }
            });
        }
        self.rows.borrow_mut()[i].view = Some(v);
    }

    /// 重建某些块的视图（内容被 edit.apply、撤销或远端改动换掉后）。
    fn rebuild_rows(self: &Rc<Self>, ids: &[String]) {
        let idxs: Vec<usize> = {
            let rows = self.rows.borrow();
            rows.iter().enumerate().filter(|(_, r)| ids.contains(&r.id)).map(|(i, _)| i).collect()
        };
        for i in idxs {
            let old = self.rows.borrow_mut()[i].view.take();
            let had = old.is_some();
            if let Some(v) = old {
                self.detach(&v.root);
            }
            if had || !self.virtualize.get() {
                self.build_row(i);
            }
        }
        self.relayout();
    }

    fn view_of(&self, id: &str) -> Option<Rc<BlockView>> {
        self.rows.borrow().iter().find(|r| r.id == id).and_then(|r| r.view.clone())
    }

    fn row_index(&self, id: &str) -> Option<usize> {
        self.rows.borrow().iter().position(|r| r.id == id)
    }

    /// 确保某块有视图（键盘导航、查找、定位到块时）。
    fn ensure_view(self: &Rc<Self>, id: &str) -> Option<Rc<BlockView>> {
        if let Some(v) = self.view_of(id) {
            return Some(v);
        }
        let i = self.row_index(id)?;
        self.build_row(i);
        self.relayout();
        self.view_of(id)
    }

    fn leaf_of(&self, id: &str, leaf: usize) -> Option<Rc<Leaf>> {
        self.view_of(id).and_then(|v| v.leaves.get(leaf).cloned())
    }

    fn focused_block(&self) -> Option<String> {
        match &*self.sel.borrow() {
            Sel::Text { block, .. } | Sel::Node { block, .. } => Some(block.clone()),
            _ => None,
        }
    }

    // ---------- 文本叶子 ----------

    fn wire_leaf(self: &Rc<Self>, bid: &str, li: usize, lf: &Rc<Leaf>) {
        let buf = lf.tv.buffer();
        // 记下插入位置与要延续的标记（插入后在 changed 里套上）
        {
            let w = self.weak();
            buf.connect_insert_text(move |b, it, _| {
                let Some(ed) = w.upgrade() else { return };
                if ed.suppress.get() > 0 {
                    return;
                }
                let off = it.offset();
                let marks: Vec<String> = match ed.pending_marks.borrow().as_ref() {
                    Some(m) => m.as_array().map(|a| a.iter().filter_map(text::mark_tag).collect()).unwrap_or_default(),
                    None => {
                        let mut prev = it.clone();
                        if off > 0 && prev.backward_char() {
                            prev.tags().iter().filter_map(|t| t.name().map(|n| n.to_string())).filter(|n| text::extends(n) && text::tag_mark(n).is_some()).collect()
                        } else {
                            vec![]
                        }
                    }
                };
                let _ = b;
                ed.pending_insert.replace(Some((off, marks)));
            });
        }
        {
            let w = self.weak();
            let bid = bid.to_string();
            let lfw = Rc::downgrade(lf);
            buf.connect_changed(move |b| {
                let Some(ed) = w.upgrade() else { return };
                if ed.suppress.get() > 0 {
                    return;
                }
                let Some(lf) = lfw.upgrade() else { return };
                ed.on_leaf_changed(&bid, li, &lf, b);
            });
        }
        {
            let w = self.weak();
            let bid = bid.to_string();
            buf.connect_mark_set(move |b, _, m| {
                if m.name().as_deref() != Some("insert") {
                    return;
                }
                if let Some(ed) = w.upgrade() {
                    if ed.suppress.get() == 0 {
                        ed.on_caret_moved(&bid, li, b);
                    }
                }
            });
        }
        let key = gtk::EventControllerKey::new();
        key.set_propagation_phase(gtk::PropagationPhase::Capture);
        {
            let w = self.weak();
            let bid = bid.to_string();
            let lfw = Rc::downgrade(lf);
            key.connect_key_pressed(move |_, k, _, m| {
                let (Some(ed), Some(lf)) = (w.upgrade(), lfw.upgrade()) else { return glib::Propagation::Proceed };
                if ed.leaf_key(&bid, li, &lf, k, m) {
                    glib::Propagation::Stop
                } else {
                    glib::Propagation::Proceed
                }
            });
        }
        lf.tv.add_controller(key);
        let focus = gtk::EventControllerFocus::new();
        {
            let w = self.weak();
            let bid = bid.to_string();
            let tvw = lf.tv.downgrade();
            focus.connect_enter(move |_| {
                if let Some(ed) = w.upgrade() {
                    let was = ed.sel.replace(Sel::Text { block: bid.clone(), leaf: li });
                    if matches!(was, Sel::Blocks(_) | Sel::Node { .. }) {
                        ed.clear_block_selection();
                    }
                    if let Some(tv) = tvw.upgrade() {
                        tv.queue_draw();
                    }
                    ed.send_presence();
                }
            });
            let tvw = lf.tv.downgrade();
            focus.connect_leave(move |_| {
                if let Some(tv) = tvw.upgrade() {
                    tv.queue_draw();
                }
            });
        }
        lf.tv.add_controller(focus);
        // 输入法组字：组字期间推迟远端替换
        {
            let w = self.weak();
            lf.tv.connect_preedit_changed(move |_, s| {
                if let Some(ed) = w.upgrade() {
                    let on = !s.is_empty();
                    ed.preedit.set(on);
                    if !on {
                        let pend: Vec<Value> = ed.deferred_remote.borrow_mut().drain(..).collect();
                        if !pend.is_empty() {
                            ed.apply_remote(&pend, None);
                        }
                    }
                }
            });
        }
        // 点击：链接、标签胶囊、批注
        let click = gtk::GestureClick::new();
        {
            let w = self.weak();
            let tvw = lf.tv.downgrade();
            click.connect_released(move |g, n, x, y| {
                let (Some(ed), Some(tv)) = (w.upgrade(), tvw.upgrade()) else { return };
                if n != 1 {
                    return;
                }
                let (bx, by) = tv.window_to_buffer_coords(gtk::TextWindowType::Widget, x as i32, y as i32);
                let Some(it) = tv.iter_at_location(bx, by) else { return };
                let ctrl = g.current_event_state().contains(gdk::ModifierType::CONTROL_MASK);
                if let Some(href) = text::link_at(&it) {
                    if ctrl || !ed.editable.get() {
                        ed.open_href(&href, ctrl);
                    }
                    return;
                }
                if let Some(tag) = text::hashtag_at(&tv.buffer(), &it) {
                    if ctrl || !ed.editable.get() {
                        crate::features::obsidian::switcher::open_search_with(&format!("tag:{tag}"));
                    }
                    return;
                }
                if let Some(th) = text::comment_at(&it) {
                    if let Some(m) = crate::app::main() {
                        m.show_right("comments");
                    }
                    let _ = th;
                }
            });
        }
        lf.tv.add_controller(click);
        if !self.editable.get() {
            lf.tv.set_editable(false);
        }
    }

    fn open_href(&self, href: &str, new_tab: bool) {
        if let Some(rest) = href.strip_prefix("lemon://page/") {
            let mut it = rest.splitn(2, '#');
            let page = it.next().unwrap_or("").to_string();
            let blk = it.next().map(String::from);
            if let Some(m) = crate::app::main() {
                m.workbench.open_page(&page, new_tab);
                if let (Some(b), Some(p)) = (blk, m.workbench.active_page()) {
                    p.reveal_block(&b);
                }
            }
        } else if let Some(t) = href.strip_prefix("lemon://unresolved/") {
            // 未解析链接：点击新建该页面（同 Obsidian）
            let t = t.to_string();
            let page = self.page.clone();
            glib::spawn_future_local(async move {
                match ctx().create_page("", &page, &t, "", "").await {
                    Ok(m) => {
                        if let Some(w) = crate::app::main() {
                            w.workbench.open_page(&m.id, false);
                        }
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        } else if let Some(id) = href.strip_prefix("lemon://file/") {
            if let Some(m) = crate::app::main() {
                m.workbench.open_file(&json!({"id": id, "name": id}), true);
            }
        } else {
            util::open_uri(util::root_window(&self.root).as_ref(), href);
        }
    }

    /// 缓冲区内容变了（用户输入、粘贴纯文字、删除）：写回块 JSON、提交、撤销合并、快捷输入与选择器触发。
    fn on_leaf_changed(self: &Rc<Self>, bid: &str, li: usize, lf: &Rc<Leaf>, buf: &gtk::TextBuffer) {
        // 套上延续的标记
        let ins = self.pending_insert.take();
        let cursor = buf.iter_at_mark(&buf.get_insert()).offset();
        let mut inserted = String::new();
        if let Some((off, marks)) = ins {
            if cursor > off {
                let (s, e) = (buf.iter_at_offset(off), buf.iter_at_offset(cursor));
                inserted = buf.slice(&s, &e, true).to_string();
                if !lf.code {
                    self.suppress.set(self.suppress.get() + 1);
                    for t in s.tags() {
                        if let Some(n) = t.name() {
                            if text::tag_mark(&n).is_some() && !marks.iter().any(|m| m == n.as_str()) {
                                buf.remove_tag(&t, &s, &e);
                            }
                        }
                    }
                    for m in &marks {
                        buf.apply_tag(&text::tag(buf, m), &s, &e);
                    }
                    self.suppress.set(self.suppress.get() - 1);
                }
            }
        }
        if !lf.code {
            self.suppress.set(self.suppress.get() + 1);
            text::mark_hashtags(buf);
            self.suppress.set(self.suppress.get() - 1);
        } else {
            menus::rehighlight_soon(self, lf);
        }
        let content = text::read(buf, lf.code, &lf.atoms.borrow());
        let (old, new) = {
            let mut rows = self.rows.borrow_mut();
            let Some(r) = rows.iter_mut().find(|r| r.id == bid) else { return };
            let old = r.node.clone();
            if let Some(n) = block::node_at_mut(&mut r.node, &lf.path) {
                if content.is_empty() {
                    if let Some(o) = n.as_object_mut() {
                        o.remove("content");
                    }
                } else {
                    n["content"] = json!(content);
                }
            }
            (old, r.node.clone())
        };
        if old == new {
            return;
        }
        self.record_typing(bid, li, &old, &new);
        self.mark_dirty(bid);
        self.pending_marks.replace(None);
        // 快捷输入（§11.5 input_triggers）：本地已经插入，再问核心有没有触发规则
        if !lf.code && inserted.chars().count() == 1 && self.is_trigger(&inserted) {
            self.try_input_rule(bid, li, &old, cursor, &inserted);
        }
        // 选择器触发（/、@、[[）
        menus::check_trigger(self, bid, li, lf);
        self.find_state.invalidate();
        self.emit_changed();
        if lf.tv.height() > 0 {
            self.relayout_soon();
        }
    }

    /// 输入了触发字符：用插入前的块调 edit.apply input，有规则触发且期间没再输入时整块替换。
    fn try_input_rule(self: &Rc<Self>, bid: &str, li: usize, old: &Value, cursor_after: i32, ch: &str) {
        let Some(lf) = self.leaf_of(bid, li) else { return };
        let buf = lf.tv.buffer();
        let at = text::to_u16(&buf, cursor_after - 1);
        let gen = text::slice(&buf);
        let sel = json!({"kind": "text", "block": bid, "leaf": li, "anchor": at, "head": at});
        let w = self.weak();
        let (bid, ch, old) = (bid.to_string(), ch.to_string(), old.clone());
        glib::spawn_future_local(async move {
            let Some(ed) = w.upgrade() else { return };
            let Ok(res) = ed.apply_cmd_on(&bid, Some(old), sel, "input", json!({"text": ch})).await else { return };
            if api::s(&res, "rule").is_empty() || api::b(&res, "noop") {
                return;
            }
            // 期间又输入了：放弃（本地输入与不触发规则时结果相同）
            let Some(lf) = ed.leaf_of(&bid, li) else { return };
            if text::slice(&lf.tv.buffer()) != gen {
                return;
            }
            ed.apply_result(&res, false);
        });
    }

    fn on_caret_moved(self: &Rc<Self>, bid: &str, li: usize, _buf: &gtk::TextBuffer) {
        self.sel.replace(Sel::Text { block: bid.to_string(), leaf: li });
        menus::update_formatbar(self, bid, li);
        self.send_presence_soon();
    }

    // ---------- 键盘 ----------

    fn leaf_key(self: &Rc<Self>, bid: &str, li: usize, lf: &Rc<Leaf>, k: gdk::Key, m: gdk::ModifierType) -> bool {
        if menus::menu_key(self, k, m) {
            return true;
        }
        let ctrl = m.contains(gdk::ModifierType::CONTROL_MASK);
        let shift = m.contains(gdk::ModifierType::SHIFT_MASK);
        let alt = m.contains(gdk::ModifierType::ALT_MASK);
        let buf = lf.tv.buffer();
        let (anchor, head) = text::selection(&buf);
        let collapsed = anchor == head;
        let len = buf.char_count();
        let editable = self.editable.get();
        // 撤销 / 重做
        if ctrl && matches!(k, gdk::Key::z | gdk::Key::Z) {
            if shift {
                self.redo_step();
            } else {
                self.undo_step();
            }
            return true;
        }
        if ctrl && matches!(k, gdk::Key::y | gdk::Key::Y) {
            self.redo_step();
            return true;
        }
        if ctrl && !shift && matches!(k, gdk::Key::c | gdk::Key::C | gdk::Key::x | gdk::Key::X) {
            if !collapsed {
                self.copy(k == gdk::Key::x || k == gdk::Key::X);
                return true;
            }
            return false;
        }
        if ctrl && matches!(k, gdk::Key::v | gdk::Key::V) {
            if editable {
                self.paste(shift);
            }
            return true;
        }
        if !editable {
            return false;
        }
        // 方向键在块间移动
        match k {
            gdk::Key::Up | gdk::Key::Down if !ctrl && !alt => {
                let up = k == gdk::Key::Up;
                let it = buf.iter_at_mark(&buf.get_insert());
                let mut probe = it.clone();
                let at_edge = if up { !lf.tv.backward_display_line(&mut probe) } else { !lf.tv.forward_display_line(&mut probe) };
                if at_edge {
                    if shift {
                        self.set_block_selection(vec![bid.to_string()]);
                        self.root.grab_focus();
                        return true;
                    }
                    let x = lf.tv.iter_location(&it).x();
                    return self.move_vertical(bid, li, up, x);
                }
                return false;
            }
            gdk::Key::Left if !shift && !ctrl && collapsed && head == 0 => return self.move_horizontal(bid, li, true),
            gdk::Key::Right if !shift && !ctrl && collapsed && head == len => return self.move_horizontal(bid, li, false),
            _ => {}
        }
        let sel_now = self.text_sel(bid, li, &buf);
        let cmd: Option<(&str, Value)> = match k {
            gdk::Key::Return | gdk::Key::KP_Enter if ctrl => {
                // Ctrl+回车：待办勾选（同 Notion）
                Some(("toggle_task", json!({})))
            }
            gdk::Key::Return | gdk::Key::KP_Enter => Some((if shift { "soft_break" } else { "split" }, json!({}))),
            gdk::Key::BackSpace if collapsed && head == 0 && !ctrl => Some(("backspace", json!({}))),
            gdk::Key::Delete | gdk::Key::KP_Delete if collapsed && head == len && !ctrl => Some(("delete", json!({}))),
            gdk::Key::Tab | gdk::Key::ISO_Left_Tab => Some((if shift || k == gdk::Key::ISO_Left_Tab { "outdent" } else { "indent" }, json!({}))),
            gdk::Key::Escape => {
                self.set_block_selection(vec![bid.to_string()]);
                self.root.grab_focus();
                return true;
            }
            _ if ctrl && !alt => match k {
                gdk::Key::b | gdk::Key::B => Some(("toggle_mark", json!({"mark": "bold"}))),
                gdk::Key::i | gdk::Key::I => Some(("toggle_mark", json!({"mark": "italic"}))),
                gdk::Key::u | gdk::Key::U => Some(("toggle_mark", json!({"mark": "underline"}))),
                gdk::Key::e | gdk::Key::E => Some(("toggle_mark", json!({"mark": "code"}))),
                gdk::Key::s | gdk::Key::S if shift => Some(("toggle_mark", json!({"mark": "strike"}))),
                gdk::Key::x | gdk::Key::X if shift => Some(("toggle_mark", json!({"mark": "strike"}))),
                gdk::Key::m | gdk::Key::M if shift => Some(("inline_math", json!({}))),
                gdk::Key::backslash => Some(("clear_format", json!({}))),
                gdk::Key::a | gdk::Key::A => Some(("select_all", json!({}))),
                gdk::Key::d | gdk::Key::D => Some(("duplicate", json!({}))),
                gdk::Key::Up if shift => Some(("move_up", json!({}))),
                gdk::Key::Down if shift => Some(("move_down", json!({}))),
                gdk::Key::k | gdk::Key::K => {
                    menus::link_popup(self, bid, li);
                    return true;
                }
                _ => None,
            },
            _ if ctrl && alt => {
                let t = match k {
                    gdk::Key::_0 => "text",
                    gdk::Key::_1 => "h1",
                    gdk::Key::_2 => "h2",
                    gdk::Key::_3 => "h3",
                    gdk::Key::_4 => "todo",
                    gdk::Key::_5 => "bullet",
                    gdk::Key::_6 => "numbered",
                    gdk::Key::_7 => "toggle",
                    gdk::Key::_8 => "code",
                    _ => "",
                };
                if t.is_empty() {
                    None
                } else {
                    Some(("turn_into", json!({"type": t})))
                }
            }
            _ => None,
        };
        let Some((cmd, args)) = cmd else { return false };
        // Tab 在代码块里由编辑语义插入缩进；空块回车等都交给核心
        self.run(bid, sel_now, cmd, args);
        true
    }

    /// 当前叶子的文本选区（UTF-16）。
    fn text_sel(&self, bid: &str, li: usize, buf: &gtk::TextBuffer) -> Value {
        let (a, h) = text::selection(buf);
        json!({"kind": "text", "block": bid, "leaf": li, "anchor": text::to_u16(buf, a), "head": text::to_u16(buf, h)})
    }

    /// 上下方向键越过叶子边界：移到上 / 下一个叶子的对应水平位置。
    fn move_vertical(self: &Rc<Self>, bid: &str, li: usize, up: bool, x: i32) -> bool {
        let Some((nb, nl)) = self.neighbor_leaf(bid, li, up) else { return false };
        let Some(lf) = self.leaf_of(&nb, nl) else { return false };
        let buf = lf.tv.buffer();
        lf.tv.grab_focus();
        let y = if up {
            let end = buf.end_iter();
            let r = lf.tv.iter_location(&end);
            r.y() + 1
        } else {
            1
        };
        let it = lf.tv.iter_at_location(x, y).unwrap_or_else(|| if up { buf.end_iter() } else { buf.start_iter() });
        buf.place_cursor(&it);
        lf.tv.scroll_to_iter(&mut it.clone(), 0.0, false, 0.0, 0.0);
        self.scroll_into_view(&nb);
        true
    }

    fn move_horizontal(self: &Rc<Self>, bid: &str, li: usize, left: bool) -> bool {
        let Some((nb, nl)) = self.neighbor_leaf(bid, li, left) else { return false };
        let Some(lf) = self.leaf_of(&nb, nl) else { return false };
        let buf = lf.tv.buffer();
        lf.tv.grab_focus();
        buf.place_cursor(&if left { buf.end_iter() } else { buf.start_iter() });
        self.scroll_into_view(&nb);
        true
    }

    /// 文档顺序里的前一个 / 后一个文本叶子（跳过原子块与收起的折叠内容）。
    fn neighbor_leaf(self: &Rc<Self>, bid: &str, li: usize, prev: bool) -> Option<(String, usize)> {
        let idx = self.row_index(bid)?;
        let n_rows = self.rows.borrow().len();
        let visible = |v: &BlockView, l: usize| v.leaves.get(l).map(|lf| lf.tv.is_drawable() || lf.tv.is_visible() && lf.tv.parent().map(|p| p.is_visible()).unwrap_or(true)).unwrap_or(false);
        if let Some(v) = self.view_of(bid) {
            if prev {
                let mut l = li;
                while l > 0 {
                    l -= 1;
                    if visible(&v, l) {
                        return Some((bid.to_string(), l));
                    }
                }
            } else {
                let mut l = li + 1;
                while l < v.leaves.len() {
                    if visible(&v, l) {
                        return Some((bid.to_string(), l));
                    }
                    l += 1;
                }
            }
        }
        let mut i = idx as i64;
        loop {
            i += if prev { -1 } else { 1 };
            if i < 0 || i as usize >= n_rows {
                return None;
            }
            let id = self.rows.borrow()[i as usize].id.clone();
            let v = self.ensure_view(&id)?;
            if v.leaves.is_empty() {
                continue;
            }
            let l = if prev { v.leaves.len() - 1 } else { 0 };
            return Some((id, l));
        }
    }

    fn scroll_into_view(&self, bid: &str) {
        let Some(v) = self.view_of(bid) else { return };
        let Some(child) = self.scroller.child() else { return };
        let Some(p) = v.root.compute_point(&child, &gtk::graphene::Point::new(0.0, 0.0)) else { return };
        let vadj = self.scroller.vadjustment();
        let (y, h) = (p.y() as f64, v.root.height() as f64);
        if y < vadj.value() + 40.0 {
            vadj.set_value((y - 80.0).max(0.0));
        } else if y + h > vadj.value() + vadj.page_size() - 40.0 {
            vadj.set_value(y + h - vadj.page_size() + 80.0);
        }
    }

    /// 块选择 / 节点选择时的键盘。
    fn root_key(self: &Rc<Self>, k: gdk::Key, m: gdk::ModifierType) -> bool {
        let sel = self.sel.borrow().clone();
        let ctrl = m.contains(gdk::ModifierType::CONTROL_MASK);
        let shift = m.contains(gdk::ModifierType::SHIFT_MASK);
        let (ids, sel_v) = match &sel {
            Sel::Blocks(ids) if !ids.is_empty() => (ids.clone(), json!({"kind": "blocks", "ids": ids})),
            Sel::Node { block, path } => (vec![block.clone()], json!({"kind": "node", "block": block, "path": path})),
            _ => return false,
        };
        if ctrl && matches!(k, gdk::Key::z | gdk::Key::Z) {
            if shift {
                self.redo_step();
            } else {
                self.undo_step();
            }
            return true;
        }
        if ctrl && matches!(k, gdk::Key::c | gdk::Key::C) {
            self.copy(false);
            return true;
        }
        if ctrl && matches!(k, gdk::Key::x | gdk::Key::X) {
            self.copy(true);
            return true;
        }
        if ctrl && matches!(k, gdk::Key::v | gdk::Key::V) {
            self.paste(shift);
            return true;
        }
        let first = ids[0].clone();
        match k {
            gdk::Key::Escape => {
                self.clear_block_selection();
                true
            }
            gdk::Key::BackSpace | gdk::Key::Delete => {
                if self.editable.get() {
                    self.run_window(&ids, sel_v, "delete_blocks", json!({}));
                }
                true
            }
            gdk::Key::Return => {
                if let Sel::Node { .. } = sel {
                    self.run_window(&ids, sel_v, "split", json!({}));
                } else {
                    self.focus_leaf(&first, 0, None);
                }
                true
            }
            gdk::Key::d | gdk::Key::D if ctrl => {
                self.run_window(&ids, sel_v, "duplicate", json!({}));
                true
            }
            gdk::Key::Up | gdk::Key::Down if ctrl && shift => {
                self.run_window(&ids, sel_v, if k == gdk::Key::Up { "move_up" } else { "move_down" }, json!({}));
                true
            }
            gdk::Key::Up | gdk::Key::Down => {
                let rows: Vec<String> = self.rows.borrow().iter().map(|r| r.id.clone()).collect();
                let lo = rows.iter().position(|r| *r == ids[0]).unwrap_or(0);
                let hi = rows.iter().position(|r| *r == *ids.last().unwrap()).unwrap_or(lo);
                if shift {
                    let (a, b) = if k == gdk::Key::Up { (lo.saturating_sub(1), hi) } else { (lo, (hi + 1).min(rows.len() - 1)) };
                    self.set_block_selection(rows[a..=b].to_vec());
                } else {
                    let i = if k == gdk::Key::Up { lo.saturating_sub(1) } else { (hi + 1).min(rows.len() - 1) };
                    self.set_block_selection(vec![rows[i].clone()]);
                    self.scroll_into_view(&rows[i]);
                }
                true
            }
            gdk::Key::a | gdk::Key::A if ctrl => {
                let all: Vec<String> = self.rows.borrow().iter().map(|r| r.id.clone()).collect();
                self.set_block_selection(all);
                true
            }
            _ => false,
        }
    }

    // ---------- 选区 ----------

    pub fn set_block_selection(&self, ids: Vec<String>) {
        self.clear_marks();
        for r in self.rows.borrow().iter() {
            if let Some(v) = &r.view {
                if ids.contains(&r.id) {
                    v.root.add_css_class("selected");
                }
            }
        }
        self.sel.replace(Sel::Blocks(ids));
        menus::hide_floating_now(self);
    }

    fn clear_marks(&self) {
        for r in self.rows.borrow().iter() {
            if let Some(v) = &r.view {
                v.root.remove_css_class("selected");
                for (_, w) in &v.atoms {
                    w.remove_css_class("selected");
                }
            }
        }
    }

    pub fn clear_block_selection(&self) {
        self.clear_marks();
        if matches!(&*self.sel.borrow(), Sel::Blocks(_) | Sel::Node { .. }) {
            self.sel.replace(Sel::None);
        }
    }

    fn select_node(self: &Rc<Self>, bid: &str, path: &[usize]) {
        self.clear_marks();
        if let Some(v) = self.view_of(bid) {
            for (p, w) in &v.atoms {
                if p.as_slice() == path {
                    w.add_css_class("selected");
                }
            }
        }
        self.sel.replace(Sel::Node { block: bid.to_string(), path: path.to_vec() });
        self.root.grab_focus();
    }

    /// 当前选区（契约 Selection JSON）。
    fn sel_value(&self) -> Value {
        match &*self.sel.borrow() {
            Sel::Text { block, leaf } => {
                if let Some(lf) = self.leaf_of(block, *leaf) {
                    self.text_sel(block, *leaf, &lf.tv.buffer())
                } else {
                    json!({"kind": "text", "block": block, "leaf": leaf, "anchor": 0, "head": 0})
                }
            }
            Sel::Node { block, path } => json!({"kind": "node", "block": block, "path": path}),
            Sel::Blocks(ids) => json!({"kind": "blocks", "ids": ids}),
            Sel::None => Value::Null,
        }
    }

    /// 把光标放到某块的某个叶子（UTF-16 偏移；None = 末尾）。
    pub fn focus_leaf(self: &Rc<Self>, bid: &str, leaf: usize, at: Option<usize>) {
        let Some(v) = self.ensure_view(bid) else { return };
        let Some(lf) = v.leaves.get(leaf.min(v.leaves.len().saturating_sub(1))).cloned() else { return };
        let buf = lf.tv.buffer();
        let it = match at {
            Some(u) => buf.iter_at_offset(text::from_u16(&buf, u)),
            None => buf.end_iter(),
        };
        self.suppress.set(self.suppress.get() + 1);
        buf.place_cursor(&it);
        self.suppress.set(self.suppress.get() - 1);
        lf.tv.grab_focus();
        self.sel.replace(Sel::Text { block: bid.to_string(), leaf });
        let w = self.weak();
        let bid = bid.to_string();
        glib::idle_add_local_once(move || {
            if let Some(ed) = w.upgrade() {
                ed.scroll_into_view(&bid);
            }
        });
    }

    /// 按 edit.apply 返回的选区放光标。
    fn place_sel(self: &Rc<Self>, sel: &Value) {
        match api::s(sel, "kind") {
            "text" | "" => {
                let b = api::s(sel, "block").to_string();
                if b.is_empty() {
                    return;
                }
                let leaf = api::i(sel, "leaf").max(0) as usize;
                let Some(v) = self.ensure_view(&b) else { return };
                let Some(lf) = v.leaves.get(leaf).cloned() else { return };
                let buf = lf.tv.buffer();
                let a = text::from_u16(&buf, api::i(sel, "anchor").max(0) as usize);
                let h = text::from_u16(&buf, api::i(sel, "head").max(0) as usize);
                self.suppress.set(self.suppress.get() + 1);
                buf.select_range(&buf.iter_at_offset(h), &buf.iter_at_offset(a));
                self.suppress.set(self.suppress.get() - 1);
                lf.tv.grab_focus();
                self.sel.replace(Sel::Text { block: b.clone(), leaf });
                let w = self.weak();
                glib::idle_add_local_once(move || {
                    if let Some(ed) = w.upgrade() {
                        ed.scroll_into_view(&b);
                    }
                });
            }
            "node" => {
                let b = api::s(sel, "block").to_string();
                let path: Vec<usize> = api::arr(sel, "path").iter().filter_map(|x| x.as_u64().map(|v| v as usize)).collect();
                self.ensure_view(&b);
                self.select_node(&b, &path);
            }
            "blocks" => {
                let ids: Vec<String> = api::arr(sel, "ids").iter().filter_map(|x| x.as_str().map(String::from)).collect();
                self.set_block_selection(ids);
                self.root.grab_focus();
            }
            _ => {}
        }
    }

    // ---------- edit.apply ----------

    /// 以当前选区执行命令（窗口 = 选区所在块 + 前后各一块）。
    pub fn run(self: &Rc<Self>, bid: &str, sel: Value, cmd: &str, args: Value) {
        self.run_window(&[bid.to_string()], sel, cmd, args);
    }

    /// 以给定的一段块为窗口执行命令。
    pub fn run_window(self: &Rc<Self>, ids: &[String], sel: Value, cmd: &str, args: Value) {
        let w = self.weak();
        let (ids, cmd) = (ids.to_vec(), cmd.to_string());
        glib::spawn_future_local(async move {
            let Some(ed) = w.upgrade() else { return };
            match ed.apply_cmd_window(&ids, None, sel, &cmd, args).await {
                Ok(res) => {
                    if api::b(&res, "noop") {
                        return;
                    }
                    ed.apply_result(&res, false);
                }
                Err(e) => {
                    if e.code == "bad_request" && e.message.contains("未知") || e.code == "not_implemented" {
                        util::toast_error(&tr("linux.editor.core_missing"));
                    } else {
                        util::toast_error(&e.text());
                    }
                }
            }
        });
    }

    async fn apply_cmd_on(&self, bid: &str, override_node: Option<Value>, sel: Value, cmd: &str, args: Value) -> Result<Value, RpcError> {
        self.apply_cmd_window(&[bid.to_string()], override_node, sel, cmd, args).await
    }

    /// 组装窗口请求：blocks 是连续的一段（ids 在页面里的最小到最大），before / after 是前后各一块。
    async fn apply_cmd_window(&self, ids: &[String], override_node: Option<Value>, sel: Value, cmd: &str, args: Value) -> Result<Value, RpcError> {
        let req = {
            let rows = self.rows.borrow();
            let idx: Vec<usize> = ids.iter().filter_map(|id| rows.iter().position(|r| r.id == *id)).collect();
            if idx.is_empty() {
                return Err(RpcError::new("bad_request", "block not found"));
            }
            let (lo, hi) = (*idx.iter().min().unwrap(), *idx.iter().max().unwrap());
            let blocks: Vec<Value> = (lo..=hi)
                .map(|i| {
                    if i == lo && hi == lo {
                        if let Some(n) = &override_node {
                            return n.clone();
                        }
                    }
                    rows[i].node.clone()
                })
                .collect();
            let mut req = json!({"blocks": blocks, "sel": sel, "cmd": cmd, "args": args, "lang": if crate::core::strings::is_zh() { "zh-CN" } else { "en" }});
            if lo > 0 {
                req["before"] = rows[lo - 1].node.clone();
            }
            if hi + 1 < rows.len() {
                req["after"] = rows[hi + 1].node.clone();
            }
            if let Some(m) = self.pending_marks.borrow().as_ref() {
                req["marks"] = m.clone();
            }
            req
        };
        call("edit.apply", req).await
    }

    /// 应用 edit.apply 的结果：整体替换窗口、记撤销、提交、放选区、处理副作用。
    fn apply_result(self: &Rc<Self>, res: &Value, from_undo: bool) {
        let new_blocks: Vec<Value> = api::arr(res, "blocks").to_vec();
        if new_blocks.is_empty() && api::arr(res, "removed").is_empty() {
            self.after_result(res);
            return;
        }
        let new_ids: Vec<String> = new_blocks.iter().map(bid).collect();
        let removed: Vec<String> = api::arr(res, "removed").iter().filter_map(|x| x.as_str().map(String::from)).collect();
        let sel_before = self.sel_value();
        let mut step = Step { blocks: Vec::new(), sel_before, sel_after: res.get("sel").cloned().unwrap_or(Value::Null), at: Instant::now(), typing_leaf: None };
        let mut changed_ids: Vec<String> = Vec::new();
        {
            let mut rows = self.rows.borrow_mut();
            // 窗口 = 结果里出现的已有块与被删的块所在的连续区间
            let positions: Vec<usize> = rows.iter().enumerate().filter(|(_, r)| new_ids.contains(&r.id) || removed.contains(&r.id)).map(|(i, _)| i).collect();
            let (lo, hi) = match (positions.iter().min(), positions.iter().max()) {
                (Some(&a), Some(&b)) => (a, b),
                _ => {
                    // 全是新块：插到当前块后面
                    let at = self.focused_block().and_then(|b| rows.iter().position(|r| r.id == b)).map(|i| i + 1).unwrap_or(rows.len());
                    (at, at.wrapping_sub(1))
                }
            };
            let old: Vec<Row> = if hi >= lo && hi != usize::MAX { rows.drain(lo..=hi).collect() } else { Vec::new() };
            let mut old_map: HashMap<String, (usize, Row)> = old.into_iter().enumerate().map(|(i, r)| (r.id.clone(), (lo + i, r))).collect();
            let mut new_rows: Vec<Row> = Vec::new();
            for (k, n) in new_blocks.iter().enumerate() {
                let id = bid(n);
                match old_map.remove(&id) {
                    Some((oi, r)) => {
                        if r.node != *n {
                            step.blocks.push((id.clone(), Some(r.node.clone()), Some(n.clone()), oi, lo + k));
                            changed_ids.push(id.clone());
                            new_rows.push(Row { id, node: n.clone(), view: r.view, height: r.height, measured: r.measured });
                        } else {
                            new_rows.push(r);
                        }
                    }
                    None => {
                        step.blocks.push((id.clone(), None, Some(n.clone()), lo + k, lo + k));
                        changed_ids.push(id.clone());
                        new_rows.push(Row { id, node: n.clone(), view: None, height: block::estimate(n), measured: false });
                    }
                }
            }
            // 剩下的旧块被删掉了
            for (id, (oi, r)) in old_map {
                step.blocks.push((id.clone(), Some(r.node.clone()), None, oi, oi));
                if let Some(v) = r.view {
                    self.detach(&v.root);
                }
            }
            for (k, r) in new_rows.into_iter().enumerate() {
                rows.insert(lo + k, r);
            }
        }
        for id in changed_ids.iter().chain(removed.iter()) {
            self.mark_dirty(id);
        }
        for (id, _, after, _, _) in &step.blocks {
            if after.is_none() {
                self.mark_dirty(id);
            }
        }
        if !from_undo && !step.blocks.is_empty() {
            self.push_step(step);
        }
        self.rebuild_rows(&changed_ids);
        self.after_result(res);
        self.emit_changed();
    }

    fn after_result(self: &Rc<Self>, res: &Value) {
        if let Some(s) = res.get("sel").filter(|s| !s.is_null()) {
            self.place_sel(s);
        }
        if let Some(m) = res.get("marks") {
            self.pending_marks.replace(if m.is_null() { None } else { Some(m.clone()) });
        }
        if let Some(c) = res.get("clipboard").filter(|c| !c.is_null()) {
            set_clipboard(c);
        }
        for se in api::arr(res, "side_effects").to_vec() {
            menus::side_effect(self, &se);
        }
    }

    /// 块里的用户操作（勾选、折叠、改属性、上传……）。
    fn on_act(self: &Rc<Self>, bid: &str, a: Act) {
        match a {
            Act::SetAttrs(path, attrs) => {
                if !self.editable.get() {
                    return;
                }
                self.run(bid, json!({"kind": "node", "block": bid, "path": path}), "set_attrs", json!({"attrs": attrs}));
            }
            Act::ToggleTask(leaf) => self.run(bid, json!({"kind": "text", "block": bid, "leaf": leaf, "anchor": 0, "head": 0}), "toggle_task", json!({})),
            Act::ToggleOpen(leaf) => {
                if self.editable.get() {
                    self.run(bid, json!({"kind": "text", "block": bid, "leaf": leaf, "anchor": 0, "head": 0}), "toggle_open", json!({}));
                } else {
                    // 只读页面：只在本地展开 / 收起
                    let mut rows = self.rows.borrow_mut();
                    if let Some(r) = rows.iter_mut().find(|r| r.id == bid) {
                        let paths = block::leaf_paths(&r.node);
                        if let Some(p) = paths.get(leaf) {
                            let tp = &p[..p.len().saturating_sub(1)];
                            if let Some(t) = block::node_at_mut(&mut r.node, tp) {
                                let open = t.get("attrs").and_then(|a| a.get("open")).and_then(Value::as_bool).unwrap_or(false);
                                t["attrs"]["open"] = json!(!open);
                            }
                        }
                    }
                    drop(rows);
                    self.rebuild_rows(&[bid.to_string()]);
                }
            }
            Act::SelectNode(path) => self.select_node(bid, &path),
            Act::Upload(path, accept) => menus::choose_and_upload(self, bid, path, &accept),
            Act::OpenPage(id, new_tab) => {
                if let Some(m) = crate::app::main() {
                    m.workbench.open_page(&id, new_tab);
                }
            }
        }
    }

    // ---------- 撤销 / 重做（§11.6） ----------

    fn push_step(&self, s: Step) {
        let mut u = self.undo.borrow_mut();
        u.push(s);
        if u.len() > 200 {
            u.remove(0);
        }
        self.redo.borrow_mut().clear();
    }

    /// 连续输入：同一叶子 500 ms 内并成一步。
    fn record_typing(&self, bid: &str, li: usize, old: &Value, new: &Value) {
        let now = Instant::now();
        let idx = self.row_index(bid).unwrap_or(0);
        {
            let mut u = self.undo.borrow_mut();
            if let Some(last) = u.last_mut() {
                if last.typing_leaf.as_ref() == Some(&(bid.to_string(), li)) && now.duration_since(last.at) < Duration::from_millis(500) {
                    if let Some(b) = last.blocks.iter_mut().find(|b| b.0 == bid) {
                        b.2 = Some(new.clone());
                    }
                    last.at = now;
                    last.sel_after = self.sel_value();
                    self.redo.borrow_mut().clear();
                    return;
                }
            }
        }
        self.push_step(Step { blocks: vec![(bid.to_string(), Some(old.clone()), Some(new.clone()), idx, idx)], sel_before: self.sel_value(), sel_after: self.sel_value(), at: now, typing_leaf: Some((bid.to_string(), li)) });
    }

    pub fn undo_step(self: &Rc<Self>) {
        let s = self.undo.borrow_mut().pop();
        if let Some(s) = s {
            let inv = Step { blocks: s.blocks.iter().map(|(id, b, a, pb, pa)| (id.clone(), a.clone(), b.clone(), *pa, *pb)).collect(), sel_before: s.sel_after.clone(), sel_after: s.sel_before.clone(), at: Instant::now(), typing_leaf: None };
            self.replay(&s.blocks, true, s.sel_before.clone(), inv, true);
        }
    }

    pub fn redo_step(self: &Rc<Self>) {
        let s = self.redo.borrow_mut().pop();
        if let Some(s) = s {
            let inv = Step { blocks: s.blocks.iter().map(|(id, b, a, pb, pa)| (id.clone(), a.clone(), b.clone(), *pa, *pb)).collect(), sel_before: s.sel_after.clone(), sel_after: s.sel_before.clone(), at: Instant::now(), typing_leaf: None };
            self.replay(&s.blocks, true, s.sel_before.clone(), inv, false);
        }
    }

    /// 把一步的块换回 before（undo）。块在此期间被别人改过时用 edit.merge3 三方合并，合不了的保留别人的。
    fn replay(self: &Rc<Self>, blocks: &[(String, Option<Value>, Option<Value>, usize, usize)], to_before: bool, sel: Value, inverse: Step, is_undo: bool) {
        let w = self.weak();
        let blocks = blocks.to_vec();
        glib::spawn_future_local(async move {
            let Some(ed) = w.upgrade() else { return };
            let mut partial = false;
            let mut changed = Vec::new();
            for (id, before, after, pos_before, _) in blocks.iter().rev() {
                let target = if to_before { before.clone() } else { after.clone() };
                let expect = if to_before { after.clone() } else { before.clone() };
                let cur = ed.rows.borrow().iter().find(|r| r.id == *id).map(|r| r.node.clone());
                match (target, cur) {
                    (None, Some(cur)) => {
                        if Some(&cur) == expect.as_ref() {
                            let mut rows = ed.rows.borrow_mut();
                            if let Some(i) = rows.iter().position(|r| r.id == *id) {
                                let r = rows.remove(i);
                                if let Some(v) = r.view {
                                    ed.detach(&v.root);
                                }
                            }
                            drop(rows);
                            ed.mark_dirty(id);
                        } else {
                            partial = true;
                        }
                    }
                    (Some(t), None) => {
                        let mut rows = ed.rows.borrow_mut();
                        let at = (*pos_before).min(rows.len());
                        rows.insert(at, Row { id: id.clone(), node: t.clone(), view: None, height: block::estimate(&t), measured: false });
                        drop(rows);
                        ed.mark_dirty(id);
                        changed.push(id.clone());
                    }
                    (Some(t), Some(cur)) => {
                        let next = if Some(&cur) == expect.as_ref() {
                            Some(t)
                        } else {
                            match call("edit.merge3", json!({"base": expect, "ours": t, "theirs": cur})).await {
                                Ok(r) if api::b(&r, "clean") => r.get("block").cloned(),
                                _ => None,
                            }
                        };
                        match next {
                            Some(n) => {
                                if let Some(r) = ed.rows.borrow_mut().iter_mut().find(|r| r.id == *id) {
                                    r.node = n;
                                }
                                ed.mark_dirty(id);
                                changed.push(id.clone());
                            }
                            None => partial = true,
                        }
                    }
                    (None, None) => {}
                }
            }
            if is_undo {
                ed.redo.borrow_mut().push(inverse);
            } else {
                ed.undo.borrow_mut().push(inverse);
            }
            ed.rebuild_rows(&changed);
            if !sel.is_null() {
                ed.place_sel(&sel);
            }
            if partial {
                util::toast_info(&tr("linux.editor.undo_partial"));
            }
            ed.emit_changed();
        });
    }

    // ---------- 提交（§11.9、§9.7） ----------

    fn mark_dirty(&self, id: &str) {
        self.dirty.borrow_mut().insert(id.to_string());
        self.schedule_commit();
    }

    fn schedule_commit(&self) {
        if let Some(t) = self.commit_timer.borrow_mut().take() {
            t.remove();
        }
        self.emit_save("saving");
        let w = self.weak();
        let id = glib::timeout_add_local_once(Duration::from_millis(150), move || {
            if let Some(ed) = w.upgrade() {
                ed.commit_timer.replace(None);
                ed.commit();
            }
        });
        self.commit_timer.replace(Some(id));
    }

    /// 有未提交或正在提交的改动。
    pub fn dirty(&self) -> bool {
        !self.dirty.borrow().is_empty() || self.committing.get()
    }

    /// 算出要提交的操作（同网页版 blockSync：保持相对顺序的已有块沿用原位置，其余在前后之间插入）。
    fn compute_ops(&self) -> Vec<Value> {
        let rows = self.rows.borrow();
        let known = self.known.borrow();
        let dirty = self.dirty.borrow();
        let mut idxs = Vec::new();
        let mut poss = Vec::new();
        for (i, r) in rows.iter().enumerate() {
            if let Some(k) = known.get(&r.id) {
                if !k.position.is_empty() {
                    idxs.push(i);
                    poss.push(k.position.clone());
                }
            }
        }
        let keep: HashSet<usize> = fracidx::lis(&poss).into_iter().map(|k| idxs[k]).collect();
        let mut positions: Vec<String> = Vec::with_capacity(rows.len());
        let mut prev: Option<String> = None;
        for i in 0..rows.len() {
            let pos = if keep.contains(&i) {
                known[&rows[i].id].position.clone()
            } else {
                let next = (i + 1..rows.len()).find(|j| keep.contains(j)).map(|j| known[&rows[j].id].position.clone());
                fracidx::between(prev.as_deref(), next.as_deref())
            };
            prev = Some(pos.clone());
            positions.push(pos);
        }
        let mut ops = Vec::new();
        let mut present = HashSet::new();
        for (i, r) in rows.iter().enumerate() {
            present.insert(r.id.clone());
            let k = known.get(&r.id);
            let cj = canon(&r.node);
            let pos_changed = k.map(|k| k.position != positions[i]).unwrap_or(true);
            let content_changed = k.map(|k| k.json != cj).unwrap_or(true);
            if !(pos_changed || content_changed) {
                continue;
            }
            // 空页面里本地放的空段落：用户没动过就不提交
            if k.is_none() && !dirty.contains(&r.id) {
                continue;
            }
            let mut op = json!({"op": "put", "id": r.id, "type": api::s(&r.node, "type"), "data": r.node, "position": positions[i]});
            if let Some(k) = k {
                op["base_version"] = json!(k.version);
                op["base_seq"] = json!(k.seq);
                op["base_data"] = k.data.clone();
            } else {
                op["base_version"] = json!(0);
            }
            ops.push(op);
        }
        for (id, k) in known.iter() {
            if !present.contains(id) {
                ops.push(json!({"op": "del", "id": id, "base_version": k.version}));
            }
        }
        ops
    }

    fn commit(self: &Rc<Self>) {
        if self.committing.get() || self.closed.get() && self.dirty.borrow().is_empty() {
            return;
        }
        if self.dirty.borrow().is_empty() {
            self.emit_save("saved");
            return;
        }
        let ops = self.compute_ops();
        self.dirty.borrow_mut().clear();
        if ops.is_empty() {
            self.emit_save("saved");
            return;
        }
        self.committing.set(true);
        let sent: HashMap<String, Value> = ops.iter().map(|o| (api::s(o, "id").to_string(), o.clone())).collect();
        *self.inflight.borrow_mut() = sent.keys().cloned().collect();
        let w = self.weak();
        let (ws, page) = (self.ws.clone(), self.page.clone());
        glib::spawn_future_local(async move {
            let r = api::post(&ws, &format!("/api/pages/{}/ops", api::enc(&page)), json!({"ops": ops})).await;
            let Some(ed) = w.upgrade() else { return };
            ed.committing.set(false);
            ed.inflight.borrow_mut().clear();
            match r {
                Ok(v) => {
                    let mut replace: Vec<(String, Value, Value)> = Vec::new();
                    for res in api::arr(&v, "results") {
                        let id = api::s(res, "id").to_string();
                        let Some(op) = sent.get(&id) else { continue };
                        if api::s(op, "op") == "del" || api::b(res, "deleted") {
                            ed.known.borrow_mut().remove(&id);
                            continue;
                        }
                        let sent_data = op.get("data").cloned().unwrap_or(Value::Null);
                        let merged = res.get("data").cloned().filter(|d| !d.is_null());
                        let confirmed = merged.clone().unwrap_or_else(|| sent_data.clone());
                        ed.known.borrow_mut().insert(
                            id.clone(),
                            Known { version: api::i(res, "version"), seq: api::i(res, "seq"), position: api::s(op, "position").to_string(), json: canon(&confirmed), data: confirmed.clone() },
                        );
                        if let Some(m) = merged {
                            if m != sent_data {
                                replace.push((id, sent_data, m));
                            }
                        }
                        if api::b(res, "conflict") {
                            util::toast_info(&tr("linux.editor.structural_conflict"));
                        }
                    }
                    for (id, sent, merged) in replace {
                        ed.merge_confirmed(&id, &sent, &merged).await;
                    }
                    if ed.dirty.borrow().is_empty() {
                        ed.emit_save("saved");
                    } else {
                        ed.schedule_commit();
                    }
                }
                Err(e) => {
                    // 失败：全部重新标脏，稍后重试（离线时更慢）
                    for id in sent.keys() {
                        ed.dirty.borrow_mut().insert(id.clone());
                    }
                    let offline = matches!(e.code.as_str(), "server_offline" | "network" | "timeout");
                    ed.emit_save(if offline { "offline" } else { "error" });
                    if !offline && !ed.closed.get() {
                        util::toast_error(&e.text());
                    }
                    let w2 = Rc::downgrade(&ed);
                    glib::timeout_add_local_once(Duration::from_millis(if offline { 5000 } else { 3000 }), move || {
                        if let Some(ed) = w2.upgrade() {
                            ed.commit();
                        }
                    });
                }
            }
        });
    }

    /// 服务器合并进了别人的字：没再打字就直接换；又打了字就三方合并（§15.1 同网页版）。
    async fn merge_confirmed(self: &Rc<Self>, id: &str, sent: &Value, merged: &Value) {
        let cur = self.rows.borrow().iter().find(|r| r.id == id).map(|r| r.node.clone());
        let Some(cur) = cur else { return };
        let next = if cur == *sent {
            Some(merged.clone())
        } else {
            match call("edit.merge3", json!({"base": sent, "ours": cur, "theirs": merged})).await {
                Ok(r) if api::b(&r, "clean") => {
                    self.mark_dirty(id);
                    r.get("block").cloned()
                }
                _ => {
                    util::toast_info(&tr("linux.editor.structural_conflict"));
                    None
                }
            }
        };
        if let Some(n) = next {
            self.replace_node_keep_caret(id, n);
        }
    }

    /// 立即提交（关闭页面、插入模板前）。
    pub fn flush(self: &Rc<Self>) {
        if let Some(t) = self.commit_timer.borrow_mut().take() {
            t.remove();
        }
        self.commit();
    }

    // ---------- 远端改动 ----------

    pub fn apply_remote(&self, ops: &[Value], _sel_fix: Option<&Value>) {
        let Some(me) = self.me.borrow().upgrade() else { return };
        if self.preedit.get() {
            self.deferred_remote.borrow_mut().extend(ops.iter().cloned());
            return;
        }
        let mut need_flush = false;
        let mut rebuild = Vec::new();
        for op in ops {
            let id = api::s(op, "id").to_string();
            let seq = api::i(op, "seq");
            let known_seq = self.known.borrow().get(&id).map(|k| k.seq).unwrap_or(0);
            if seq > 0 && seq <= known_seq {
                continue;
            }
            if self.dirty.borrow().contains(&id) || self.inflight.borrow().contains(&id) {
                // 本地有未提交改动：立即提交，以服务器合并结果为准
                need_flush = true;
                continue;
            }
            if api::s(op, "op") == "del" {
                self.known.borrow_mut().remove(&id);
                let mut rows = self.rows.borrow_mut();
                if let Some(i) = rows.iter().position(|r| r.id == id) {
                    let r = rows.remove(i);
                    if let Some(v) = r.view {
                        self.detach(&v.root);
                    }
                }
                continue;
            }
            let data = op.get("data").cloned().unwrap_or(Value::Null);
            let position = api::s(op, "position").to_string();
            let position = if position.is_empty() { self.known.borrow().get(&id).map(|k| k.position.clone()).unwrap_or_default() } else { position };
            self.known.borrow_mut().insert(id.clone(), Known { version: api::i(op, "version"), seq, position: position.clone(), json: canon(&data), data: data.clone() });
            let exists = self.row_index(&id).is_some();
            if exists {
                me.replace_node_keep_caret(&id, data);
            } else {
                // 新块：按位置插入
                let at = {
                    let rows = self.rows.borrow();
                    let known = self.known.borrow();
                    rows.iter().position(|r| known.get(&r.id).map(|k| k.position.as_str() > position.as_str()).unwrap_or(false)).unwrap_or(rows.len())
                };
                self.rows.borrow_mut().insert(at, Row { id: id.clone(), node: data.clone(), view: None, height: block::estimate(&data), measured: false });
                rebuild.push(id);
            }
        }
        if !rebuild.is_empty() {
            me.rebuild_rows(&rebuild);
        } else {
            self.relayout_soon();
        }
        if need_flush {
            me.flush();
        }
        self.emit_changed();
    }

    /// 换掉块内容并尽量保持光标（按文字差异映射偏移）。
    fn replace_node_keep_caret(self: &Rc<Self>, id: &str, node: Value) {
        let caret = match &*self.sel.borrow() {
            Sel::Text { block, leaf } if block == id => self.leaf_of(block, *leaf).map(|lf| {
                let buf = lf.tv.buffer();
                (*leaf, text::slice(&buf), text::selection(&buf))
            }),
            _ => None,
        };
        if let Some(r) = self.rows.borrow_mut().iter_mut().find(|r| r.id == id) {
            if r.node == node {
                return;
            }
            r.node = node;
        }
        self.rebuild_rows(&[id.to_string()]);
        if let Some((leaf, old_text, (a, h))) = caret {
            if let Some(lf) = self.leaf_of(id, leaf) {
                let buf = lf.tv.buffer();
                let new_text = text::slice(&buf);
                let map = |o: i32| map_offset(&old_text, &new_text, o);
                self.suppress.set(self.suppress.get() + 1);
                buf.select_range(&buf.iter_at_offset(map(h)), &buf.iter_at_offset(map(a)));
                self.suppress.set(self.suppress.get() - 1);
                lf.tv.grab_focus();
            }
        }
    }

    // ---------- 在线状态（§9.5、§15.1） ----------

    fn send_presence_soon(&self) {
        if self.presence_timer.borrow().is_some() {
            return;
        }
        let w = self.weak();
        let id = glib::timeout_add_local_once(Duration::from_millis(200), move || {
            if let Some(ed) = w.upgrade() {
                ed.presence_timer.replace(None);
                ed.send_presence();
            }
        });
        self.presence_timer.replace(Some(id));
    }

    /// 发自己的光标：块内偏移按 §15.1 的口径（每个文本块开头计 1，UTF-16 码元与行内节点各计 1，块内原子计 1）。
    fn send_presence(&self) {
        if !self.presence_ok.get() || self.closed.get() {
            return;
        }
        let state = match &*self.sel.borrow() {
            Sel::Text { block, leaf } => {
                let Some(lf) = self.leaf_of(block, *leaf) else { return };
                let buf = lf.tv.buffer();
                let (a, h) = text::selection(&buf);
                let base = self.rows.borrow().iter().find(|r| r.id == *block).map(|r| leaf_base(&r.node, *leaf)).unwrap_or(0);
                let me = ctx().me();
                json!({"block": block, "leaf": leaf, "anchor": base + text::to_u16(&buf, a), "head": base + text::to_u16(&buf, h), "name": me.get("display_name").or_else(|| me.get("username")).and_then(Value::as_str).unwrap_or(""), "color": crate::core::palette::css("accent")})
            }
            _ => Value::Null,
        };
        let w = self.weak();
        let (ws, page) = (self.ws.clone(), self.page.clone());
        glib::spawn_future_local(async move {
            if let Err(e) = call("presence.send", json!({"ws": ws, "page": page, "state": state})).await {
                if matches!(e.code.as_str(), "bad_request" | "not_implemented") {
                    if let Some(ed) = w.upgrade() {
                        ed.presence_ok.set(false);
                    }
                }
            }
        });
    }

    /// 收到协作者的在线状态：记下并在对应文本视图里画光标。
    pub fn apply_presence(&self, d: &Value) {
        let conn = d.get("conn").or_else(|| d.get("conn_id")).or_else(|| d.get("user_id")).and_then(Value::as_str).unwrap_or("").to_string();
        if conn.is_empty() {
            return;
        }
        let state = d.get("state").cloned().unwrap_or(Value::Null);
        {
            let mut p = self.presence.borrow_mut();
            if state.is_null() {
                p.remove(&conn);
            } else {
                let mut s = state.clone();
                s["_at"] = json!(crate::core::ctx::now_ms());
                p.insert(conn, s);
            }
        }
        self.draw_presence();
    }

    fn draw_presence(&self) {
        let now = crate::core::ctx::now_ms();
        self.presence.borrow_mut().retain(|_, s| now - api::i(s, "_at") < 30_000);
        let list: Vec<Value> = self.presence.borrow().values().cloned().collect();
        let rows = self.rows.borrow();
        for r in rows.iter() {
            let Some(v) = &r.view else { continue };
            for (li, lf) in v.leaves.iter().enumerate() {
                let base = leaf_base(&r.node, li);
                let len = text::to_u16(&lf.tv.buffer(), lf.tv.buffer().char_count());
                let mut carets = Vec::new();
                for s in &list {
                    if api::s(s, "block") != r.id {
                        continue;
                    }
                    let (a, h) = (api::i(s, "anchor") as usize, api::i(s, "head") as usize);
                    let (a, h) = if let Some(l) = s.get("leaf").and_then(Value::as_u64) {
                        if l as usize != li {
                            continue;
                        }
                        (a.saturating_sub(base), h.saturating_sub(base))
                    } else {
                        if h < base || h > base + len {
                            continue;
                        }
                        (a.saturating_sub(base).min(len), h - base)
                    };
                    let buf = lf.tv.buffer();
                    carets.push(text::RemoteCaret {
                        anchor: text::from_u16(&buf, a),
                        head: text::from_u16(&buf, h),
                        color: crate::core::palette::parse(api::s(s, "color")).unwrap_or_else(|| crate::core::palette::color("accent")),
                        name: api::s(s, "name").to_string(),
                    });
                }
                lf.tv.set_carets(carets);
            }
        }
    }

    /// 协作者：(连接, 名字, 颜色, 块)。
    pub fn collaborators(&self) -> Vec<(String, String, String, String)> {
        let mut seen = HashSet::new();
        self.presence
            .borrow()
            .iter()
            .filter(|(_, s)| seen.insert(api::s(s, "name").to_string()))
            .map(|(k, s)| (k.clone(), api::s(s, "name").to_string(), api::s(s, "color").to_string(), api::s(s, "block").to_string()))
            .collect()
    }

    // ---------- 剪贴板 ----------

    fn copy(self: &Rc<Self>, cut: bool) {
        let sel = self.sel_value();
        if sel.is_null() {
            return;
        }
        let ids: Vec<String> = match api::s(&sel, "kind") {
            "blocks" => api::arr(&sel, "ids").iter().filter_map(|x| x.as_str().map(String::from)).collect(),
            _ => vec![api::s(&sel, "block").to_string()],
        };
        if cut {
            if self.editable.get() {
                self.run_window(&ids, sel, "cut", json!({"titles": page_titles()}));
            }
            return;
        }
        let blocks: Vec<Value> = {
            let rows = self.rows.borrow();
            rows.iter().filter(|r| ids.contains(&r.id)).map(|r| r.node.clone()).collect()
        };
        glib::spawn_future_local(async move {
            match call("edit.copy", json!({"blocks": blocks, "sel": sel, "titles": page_titles()})).await {
                Ok(c) => set_clipboard(&c),
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    /// 粘贴：本程序的块 > HTML > 纯文本；图片与文件作为附件（edit.paste）。
    fn paste(self: &Rc<Self>, plain: bool) {
        let Some(display) = gdk::Display::default() else { return };
        let cb = display.clipboard();
        let sel = self.sel_value();
        if sel.is_null() {
            return;
        }
        let ids: Vec<String> = match api::s(&sel, "kind") {
            "blocks" => api::arr(&sel, "ids").iter().filter_map(|x| x.as_str().map(String::from)).collect(),
            _ => vec![api::s(&sel, "block").to_string()],
        };
        let w = self.weak();
        glib::spawn_future_local(async move {
            let formats = cb.formats();
            let mut args = json!({"mode": if plain { "plain" } else { "auto" }});
            if formats.contain_mime_type("application/x-lemon-blocks") && !plain {
                if let Some(s) = read_mime(&cb, "application/x-lemon-blocks").await {
                    if let Ok(v) = serde_json::from_str::<Value>(&s) {
                        args["blocks"] = v.get("blocks").cloned().unwrap_or(v.clone());
                        args["inline"] = json!(api::b(&v, "inline"));
                    }
                }
            }
            if formats.contains_type(gdk::FileList::static_type()) {
                if let Ok(v) = cb.read_value_future(gdk::FileList::static_type(), glib::Priority::DEFAULT).await {
                    if let Ok(list) = v.get::<gdk::FileList>() {
                        let files: Vec<Value> = list.files().iter().filter_map(|f| f.path()).map(|p| file_ref(&p)).collect();
                        if !files.is_empty() {
                            args["files"] = json!(files);
                        }
                    }
                }
            }
            if args.get("files").is_none() && args.get("blocks").is_none() {
                if formats.contain_mime_type("image/png") && !formats.contain_mime_type("text/plain") {
                    if let Ok(t) = cb.read_texture_future().await {
                        if let Some(t) = t {
                            let dir = glib::user_cache_dir().join("lemon-note-desktop").join("paste");
                            let _ = std::fs::create_dir_all(&dir);
                            let name = format!("Pasted image {}.png", glib::DateTime::now_local().ok().and_then(|d| d.format("%Y%m%d%H%M%S").ok()).map(|s| s.to_string()).unwrap_or_default());
                            let p = dir.join(&name);
                            if t.save_to_png(&p).is_ok() {
                                args["files"] = json!([file_ref(&p)]);
                            }
                        }
                    }
                }
                if !plain && formats.contain_mime_type("text/html") {
                    if let Some(h) = read_mime(&cb, "text/html").await {
                        args["html"] = json!(h);
                    }
                }
                if let Ok(Some(t)) = cb.read_text_future().await {
                    args["text"] = json!(t.to_string());
                }
            }
            let Some(ed) = w.upgrade() else { return };
            match ed.apply_cmd_window(&ids, None, sel, "paste", args).await {
                Ok(res) => {
                    if !api::b(&res, "noop") {
                        ed.apply_result(&res, false);
                    }
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    // ---------- 对外接口 ----------

    pub fn set_editable(&self, on: bool) {
        self.editable.set(on);
    }

    pub fn restore_state(self: &Rc<Self>, st: &Value) {
        let scroll = st.get("scroll").and_then(Value::as_f64).unwrap_or(0.0);
        let sel = st.get("sel").cloned().unwrap_or(Value::Null);
        let w = self.weak();
        glib::timeout_add_local_once(Duration::from_millis(60), move || {
            if let Some(ed) = w.upgrade() {
                if scroll > 0.0 {
                    ed.scroller.vadjustment().set_value(scroll);
                    ed.relayout();
                }
                if !sel.is_null() && api::s(&sel, "kind") == "text" {
                    ed.place_sel(&sel);
                }
            }
        });
    }

    pub fn state(&self) -> Value {
        self.sel_value()
    }

    /// 页面关闭：提交未保存的改动，断开信号、定时器，释放全部块视图（§14.8）。
    pub fn close(&self) {
        if self.closed.replace(true) {
            return;
        }
        if let Some(me) = self.me.borrow().upgrade() {
            if let Some(t) = me.commit_timer.borrow_mut().take() {
                t.remove();
            }
            if !me.dirty.borrow().is_empty() {
                me.committing.set(false);
                me.commit();
            }
        }
        if let Some(t) = self.presence_timer.borrow_mut().take() {
            t.remove();
        }
        if self.presence_ok.get() {
            let (ws, page) = (self.ws.clone(), self.page.clone());
            glib::spawn_future_local(async move {
                let _ = call("presence.send", json!({"ws": ws, "page": page, "state": null})).await;
            });
        }
        let vadj = self.scroller.vadjustment();
        for h in self.handlers.borrow_mut().drain(..) {
            vadj.disconnect(h);
        }
        menus::hide_floating_now(self);
        find::close(self);
        for r in self.rows.borrow_mut().iter_mut() {
            if let Some(v) = r.view.take() {
                self.detach(&v.root);
            }
        }
        util::clear_box(&self.list);
        self.undo.borrow_mut().clear();
        self.redo.borrow_mut().clear();
    }

    pub fn focus_start(self: &Rc<Self>) {
        let first = self.rows.borrow().iter().find(|r| !block::leaf_paths(&r.node).is_empty()).map(|r| r.id.clone());
        if let Some(id) = first {
            self.focus_leaf(&id, 0, Some(0));
        } else {
            self.click_tail();
        }
    }

    pub fn focus_current(self: &Rc<Self>) {
        if let Sel::Text { block, leaf } = self.sel.borrow().clone() {
            if let Some(lf) = self.leaf_of(&block, leaf) {
                lf.tv.grab_focus();
            }
        }
    }

    pub fn reveal_block(self: &Rc<Self>, id: &str) {
        if id.is_empty() {
            return;
        }
        if self.ensure_view(id).is_none() {
            return;
        }
        let w = self.weak();
        let id = id.to_string();
        glib::idle_add_local_once(move || {
            if let Some(ed) = w.upgrade() {
                if let (Some(v), Some(child)) = (ed.view_of(&id), ed.scroller.child()) {
                    if let Some(p) = v.root.compute_point(&child, &gtk::graphene::Point::new(0.0, 0.0)) {
                        ed.scroller.vadjustment().set_value((p.y() as f64 - 80.0).max(0.0));
                    }
                    v.root.add_css_class("selected");
                    let vw = Rc::downgrade(&v);
                    glib::timeout_add_local_once(Duration::from_millis(1500), move || {
                        if let Some(v) = vw.upgrade() {
                            v.root.remove_css_class("selected");
                        }
                    });
                }
            }
        });
    }

    pub fn find(self: &Rc<Self>, replace: bool) {
        find::open(self, replace);
    }

    /// 大纲：(级别, 文字, 块 id)。折叠标题也算。
    pub fn outline(&self) -> Vec<(u8, String, String)> {
        let mut out = Vec::new();
        for r in self.rows.borrow().iter() {
            let t = api::s(&r.node, "type");
            let a = r.node.get("attrs").cloned().unwrap_or(Value::Null);
            let level = match t {
                "heading" => a.get("level").and_then(Value::as_u64).unwrap_or(1) as u8,
                "toggle" if a.get("level").and_then(Value::as_u64).unwrap_or(0) > 0 => a.get("level").and_then(Value::as_u64).unwrap_or(1) as u8,
                _ => continue,
            };
            out.push((level, block::plain(&r.node).trim().to_string(), r.id.clone()));
        }
        out
    }

    /// 字数（中日韩每字一个、其余按空白分词）与字符数（不含空白）。
    pub fn stats(&self) -> (usize, usize) {
        let mut words = 0;
        let mut chars = 0;
        for r in self.rows.borrow().iter() {
            let s = block::plain(&r.node);
            chars += s.chars().filter(|c| !c.is_whitespace()).count();
            let mut in_word = false;
            for c in s.chars() {
                if matches!(c as u32, 0x3040..=0x30FF | 0x3400..=0x4DBF | 0x4E00..=0x9FFF | 0xAC00..=0xD7AF) {
                    words += 1;
                    in_word = false;
                } else if c.is_alphanumeric() {
                    if !in_word {
                        words += 1;
                        in_word = true;
                    }
                } else {
                    in_word = false;
                }
            }
        }
        (words, chars)
    }

    pub fn current_block_id(&self) -> Option<String> {
        self.focused_block()
    }

    /// 给新建的批注线程打上标记：在块里找到原文，经 set_mark 加 comment 标记。
    pub fn apply_comment(&self, block_id: &str, quote: &str, thread_id: &str) -> bool {
        let Some(me) = self.me.borrow().upgrade() else { return false };
        let Some(v) = self.view_of(block_id) else { return false };
        for (li, lf) in v.leaves.iter().enumerate() {
            let s = text::slice(&lf.tv.buffer());
            if let Some(pos) = s.find(quote) {
                let from = crate::core::utf16::len16(&s[..pos]);
                let to = from + crate::core::utf16::len16(quote);
                me.run(block_id, json!({"kind": "text", "block": block_id, "leaf": li, "anchor": from, "head": to}), "set_mark", json!({"mark": "comment", "attrs": {"threadId": thread_id}}));
                return true;
            }
        }
        false
    }

    /// 线程删除后去掉正文里对应的标记。
    pub fn remove_comment(&self, thread_id: &str) {
        let Some(me) = self.me.borrow().upgrade() else { return };
        let name = format!("comment:{thread_id}");
        let targets: Vec<(String, usize, usize, usize)> = {
            let rows = self.rows.borrow();
            let mut v = Vec::new();
            for r in rows.iter() {
                let Some(view) = &r.view else { continue };
                for (li, lf) in view.leaves.iter().enumerate() {
                    let buf = lf.tv.buffer();
                    if let Some(t) = buf.tag_table().lookup(&name) {
                        let mut it = buf.start_iter();
                        if it.has_tag(&t) || it.forward_to_tag_toggle(Some(&t)) {
                            let s = it.offset();
                            let mut e = it.clone();
                            e.forward_to_tag_toggle(Some(&t));
                            v.push((r.id.clone(), li, text::to_u16(&buf, s), text::to_u16(&buf, e.offset())));
                        }
                    }
                }
            }
            v
        };
        for (b, li, from, to) in targets {
            me.run(&b, json!({"kind": "text", "block": b, "leaf": li, "anchor": from, "head": to}), "set_mark", json!({"mark": "comment", "attrs": null}));
        }
    }

    /// 滚到线程的批注位置。
    pub fn reveal_comment(&self, thread_id: &str) {
        let Some(me) = self.me.borrow().upgrade() else { return };
        let marker = format!("\"threadId\":\"{thread_id}\"");
        let id = self.rows.borrow().iter().find(|r| r.node.to_string().contains(&marker)).map(|r| r.id.clone());
        if let Some(id) = id {
            me.reveal_block(&id);
        }
    }

    /// 在光标处（没有就末尾）插入块（模板、拖入页面）。
    pub fn insert_blocks(&self, blocks: &[Value]) {
        let Some(me) = self.me.borrow().upgrade() else { return };
        let target = self.focused_block().or_else(|| self.rows.borrow().last().map(|r| r.id.clone()));
        let Some(t) = target else { return };
        let sel = self.sel_value();
        let sel = if sel.is_null() { json!({"kind": "blocks", "ids": [t]}) } else { sel };
        me.run(&t, sel, "insert_block", json!({"nodes": blocks}));
    }

    /// 目录块：按当前标题重画。
    fn update_toc(&self) {
        let outline = self.outline();
        for r in self.rows.borrow().iter() {
            let Some(v) = &r.view else { continue };
            for (_, w) in &v.atoms {
                let Some(bx) = w.first_child().and_downcast::<gtk::Box>() else { continue };
                if bx.widget_name() != "ln-toc" {
                    continue;
                }
                util::clear_box(&bx);
                for (lv, t, id) in &outline {
                    let b = gtk::Button::with_label(if t.is_empty() { "—" } else { t });
                    b.add_css_class("ln-outline-item");
                    b.set_halign(gtk::Align::Start);
                    b.set_margin_start((*lv as i32 - 1) * 16);
                    let id = id.clone();
                    let w = self.weak();
                    b.connect_clicked(move |_| {
                        if let Some(ed) = w.upgrade() {
                            ed.reveal_block(&id);
                        }
                    });
                    bx.append(&b);
                }
            }
        }
    }
}

/// 叶子在块内偏移的起点（§15.1 的口径）。
fn leaf_base(node: &Value, leaf: usize) -> usize {
    fn walk(n: &Value, target: usize, count: &mut usize, acc: &mut usize) -> bool {
        let t = api::s(n, "type");
        if block::is_textblock(t) {
            *acc += 1;
            if *count == target {
                return true;
            }
            *count += 1;
            for k in api::arr(n, "content") {
                *acc += match api::s(k, "type") {
                    "text" => crate::core::utf16::len16(api::s(k, "text")),
                    _ => 1,
                };
            }
            return false;
        }
        let kids = api::arr(n, "content");
        if kids.is_empty() && !t.is_empty() && !matches!(t, "bulletList" | "orderedList" | "taskList" | "listItem" | "taskItem" | "blockquote" | "callout" | "toggle" | "toggleBody" | "columns" | "column" | "table" | "tableRow" | "tableCell" | "tableHeader" | "syncedBlock") {
            *acc += 1;
            return false;
        }
        for k in kids {
            if walk(k, target, count, acc) {
                return true;
            }
        }
        false
    }
    let mut count = 0;
    let mut acc = 0;
    if walk(node, leaf, &mut count, &mut acc) {
        acc
    } else {
        0
    }
}

/// 文字变了以后旧偏移在新文字里的位置（公共前缀 / 后缀）。
fn map_offset(old: &str, new: &str, o: i32) -> i32 {
    let a: Vec<char> = old.chars().collect();
    let b: Vec<char> = new.chars().collect();
    let mut p = 0;
    while p < a.len() && p < b.len() && a[p] == b[p] {
        p += 1;
    }
    let mut s = 0;
    while s < a.len() - p && s < b.len() - p && a[a.len() - 1 - s] == b[b.len() - 1 - s] {
        s += 1;
    }
    let o = o.max(0) as usize;
    if o <= p {
        o as i32
    } else if o >= a.len() - s {
        (o + b.len() - a.len()) as i32
    } else {
        (b.len() - s) as i32
    }
}

/// 新块 id（ULID 格式：26 位 Crockford base32，时间 + 随机）。
pub fn new_id() -> String {
    const A: &[u8] = b"0123456789abcdefghjkmnpqrstvwxyz";
    let mut t = crate::core::ctx::now_ms() as u128;
    let mut out = [0u8; 26];
    for i in (0..10).rev() {
        out[i] = A[(t % 32) as usize];
        t /= 32;
    }
    let mut r: u128 = 0;
    let mut buf = [0u8; 16];
    if let Ok(mut f) = std::fs::File::open("/dev/urandom") {
        use std::io::Read;
        let _ = f.read_exact(&mut buf);
    }
    for b in buf {
        r = (r << 8) | b as u128;
    }
    for c in out.iter_mut().skip(10) {
        *c = A[(r % 32) as usize];
        r /= 32;
    }
    String::from_utf8_lossy(&out).to_string()
}

fn page_titles() -> Value {
    let mut m = serde_json::Map::new();
    for p in ctx().all_pages() {
        m.insert(p.id.clone(), json!(p.title));
    }
    Value::Object(m)
}

fn file_ref(p: &std::path::Path) -> Value {
    let name = p.file_name().map(|s| s.to_string_lossy().to_string()).unwrap_or_default();
    let size = std::fs::metadata(p).map(|m| m.len()).unwrap_or(0);
    let (ct, _) = gtk::gio::content_type_guess(Some(name.as_str()), None);
    let mime = gtk::gio::content_type_get_mime_type(&ct).map(|s| s.to_string()).unwrap_or_default();
    json!({"name": name, "size": size, "mime": mime, "path": p.to_string_lossy(), "token": p.to_string_lossy()})
}

async fn read_mime(cb: &gdk::Clipboard, mime: &str) -> Option<String> {
    let (stream, _) = cb.read_future(&[mime], glib::Priority::DEFAULT).await.ok()?;
    let mut out = Vec::new();
    loop {
        let b = stream.read_bytes_future(65536, glib::Priority::DEFAULT).await.ok()?;
        if b.is_empty() {
            break;
        }
        out.extend_from_slice(&b);
        if out.len() > 32 * 1024 * 1024 {
            break;
        }
    }
    Some(String::from_utf8_lossy(&out).to_string())
}

/// 复制结果放进剪贴板：纯文本、HTML、Markdown 与本程序的块 JSON。
pub fn set_clipboard(c: &Value) {
    let Some(display) = gdk::Display::default() else { return };
    let mut providers: Vec<gdk::ContentProvider> = Vec::new();
    let text = api::s(c, "text");
    let html = api::s(c, "html");
    let md = api::s(c, "markdown");
    if !text.is_empty() || !md.is_empty() {
        let t = if text.is_empty() { md } else { text };
        providers.push(gdk::ContentProvider::for_bytes("text/plain;charset=utf-8", &glib::Bytes::from(t.as_bytes())));
    }
    if !html.is_empty() {
        providers.push(gdk::ContentProvider::for_bytes("text/html", &glib::Bytes::from(html.as_bytes())));
    }
    if !md.is_empty() {
        providers.push(gdk::ContentProvider::for_bytes("text/markdown", &glib::Bytes::from(md.as_bytes())));
    }
    let blocks = json!({"blocks": c.get("blocks").cloned().unwrap_or(Value::Null), "inline": api::b(c, "inline")});
    providers.push(gdk::ContentProvider::for_bytes("application/x-lemon-blocks", &glib::Bytes::from(blocks.to_string().as_bytes())));
    let union = gdk::ContentProvider::new_union(&providers);
    let _ = display.clipboard().set_content(Some(&union));
}

/// 把编辑器里拖到页面树上的块移到那个页面（§11 拖动块）：交给当前页面的编辑器执行 move_to。
pub fn move_block_to_page(page: &str, block: &str, target: &str) {
    let Some(m) = crate::app::main() else { return };
    let Some(pv) = m.workbench.active_page() else { return };
    if pv.id != page {
        return;
    }
    let ed = pv.editor.borrow().clone();
    if let Some(ed) = ed {
        ed.run(block, json!({"kind": "blocks", "ids": [block]}), "move_to", json!({"target": block, "side": "after", "page_id": target}));
    }
}
