//! 有源码的重内容块：公式（mathBlock.latex）、Mermaid（mermaid.code）、Graphviz（graphviz.code + engine）、
//! 图表（chart.data，JSON）。上面是核心排好的 Scene（按宽度缩小），可编辑时「编辑源码」在下方展开等宽编辑框：
//! 输入停 400 ms 重新渲染预览，失去焦点或收起时把新 attrs 交给编辑器。语法错误显示红色提示；核心没接上时显示源码与一行说明。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::glib;
use gtk::prelude::*;
use serde_json::{json, Value};

use super::{render, RenderFail, Rendered};
use crate::core::{icons, palette, tr};
use crate::widgets::scene::{Fit, SceneView};
use crate::widgets::util;

pub struct SourceBlock {
    ws: String,
    kind: String,
    attrs: RefCell<Value>,
    committed: RefCell<Value>,
    /// 弱引用：控件数据里存着本对象，强引用会成环
    root: glib::WeakRef<gtk::Box>,
    view: Rc<SceneView>,
    stage: gtk::Box,
    error: gtk::Label,
    hint: gtk::Label,
    raw: gtk::Label,
    editor_box: gtk::Box,
    text: gtk::TextView,
    engine: Option<gtk::DropDown>,
    timer: RefCell<Option<glib::SourceId>>,
    seq: Cell<u64>,
    on_change: Rc<dyn Fn(Value)>,
}

const ENGINES: [&str; 5] = ["dot", "neato", "circo", "twopi", "fdp"];

impl SourceBlock {
    pub fn build(ws: &str, _page: &str, kind: &str, attrs: &Value, editable: bool, on_change: Rc<dyn Fn(Value)>) -> gtk::Widget {
        let root = util::vbox(4);
        root.add_css_class("ln-atom");
        root.add_css_class("ln-heavy");
        let overlay = gtk::Overlay::new();
        let stage = util::vbox(0);
        stage.set_margin_top(6);
        stage.set_margin_bottom(6);
        let view = SceneView::new(Fit::Width);
        view.set_max_height(if kind == "chart" { 480.0 } else { 900.0 });
        stage.append(&view.area);
        let raw = gtk::Label::new(None);
        raw.add_css_class("ln-mono");
        raw.add_css_class("ln-hintbox");
        raw.set_xalign(0.0);
        raw.set_wrap(true);
        raw.set_selectable(true);
        raw.set_visible(false);
        stage.append(&raw);
        overlay.set_child(Some(&stage));
        let tools = util::hbox(2);
        tools.set_halign(gtk::Align::End);
        tools.set_valign(gtk::Align::Start);
        tools.add_css_class("ln-heavy-tools");
        tools.set_opacity(0.0);
        let copy = util::icon_button("copy", &tr("common.copy"));
        tools.append(&copy);
        let edit = gtk::ToggleButton::new();
        edit.set_child(Some(&icons::image("code", 16)));
        edit.add_css_class("flat");
        edit.add_css_class("ln-flat");
        edit.set_tooltip_text(Some(&tr("editor.editSource")));
        edit.set_visible(editable);
        tools.append(&edit);
        overlay.add_overlay(&tools);
        let motion = gtk::EventControllerMotion::new();
        {
            let t = tools.downgrade();
            motion.connect_enter(move |_, _, _| {
                if let Some(t) = t.upgrade() {
                    t.set_opacity(1.0);
                }
            });
            let t = tools.downgrade();
            motion.connect_leave(move |_| {
                if let Some(t) = t.upgrade() {
                    t.set_opacity(0.0);
                }
            });
        }
        root.add_controller(motion);
        root.append(&overlay);
        let error = util::message_box("error", "");
        error.set_visible(false);
        root.append(&error);
        let hint = super::missing_hint();
        hint.set_visible(false);
        root.append(&hint);

        // 源码编辑框
        let editor_box = util::vbox(4);
        editor_box.set_visible(false);
        let bar = util::hbox(6);
        let label = util::muted(&match kind {
            "mathBlock" => "LaTeX".to_string(),
            "mermaid" => "Mermaid".to_string(),
            "graphviz" => "DOT".to_string(),
            _ => "JSON".to_string(),
        });
        label.add_css_class("ln-small");
        bar.append(&label);
        bar.append(&util::spacer());
        let engine = if kind == "graphviz" {
            let opts: Vec<(String, String)> = ENGINES.iter().map(|e| (e.to_string(), e.to_string())).collect();
            let cur = attrs.get("engine").and_then(Value::as_str).unwrap_or("dot");
            let dd = util::dropdown(&opts, cur);
            bar.append(&dd);
            Some(dd)
        } else {
            None
        };
        editor_box.append(&bar);
        let (sw, text) = util::text_area(&source_of(kind, attrs), true, if kind == "mathBlock" { 3 } else { 8 });
        text.add_css_class("ln-codeblock");
        text.set_wrap_mode(gtk::WrapMode::None);
        sw.set_hscrollbar_policy(gtk::PolicyType::Automatic);
        editor_box.append(&sw);
        root.append(&editor_box);

        let me = Rc::new(SourceBlock {
            ws: ws.to_string(),
            kind: kind.to_string(),
            attrs: RefCell::new(attrs.clone()),
            committed: RefCell::new(attrs.clone()),
            root: root.downgrade(),
            view,
            stage,
            error,
            hint,
            raw,
            editor_box,
            text,
            engine,
            timer: RefCell::new(None),
            seq: Cell::new(0),
            on_change,
        });
        {
            let w = Rc::downgrade(&me);
            copy.connect_clicked(move |_| {
                if let Some(m) = w.upgrade() {
                    util::copy_text(&source_of(&m.kind, &m.attrs.borrow()));
                    util::toast_info(&tr("common.copied"));
                }
            });
        }
        {
            let w = Rc::downgrade(&me);
            edit.connect_toggled(move |b| {
                if let Some(m) = w.upgrade() {
                    m.editor_box.set_visible(b.is_active());
                    if b.is_active() {
                        m.text.grab_focus();
                    } else {
                        m.commit();
                    }
                }
            });
        }
        // 空公式、空图：可编辑时直接展开源码
        if editable && source_of(kind, attrs).trim().is_empty() {
            edit.set_active(true);
        }
        {
            let w = Rc::downgrade(&me);
            me.text.buffer().connect_changed(move |_| {
                if let Some(m) = w.upgrade() {
                    m.schedule();
                }
            });
        }
        if let Some(dd) = &me.engine {
            let w = Rc::downgrade(&me);
            dd.connect_selected_notify(move |_| {
                if let Some(m) = w.upgrade() {
                    m.schedule();
                }
            });
        }
        {
            let f = gtk::EventControllerFocus::new();
            let w = Rc::downgrade(&me);
            f.connect_leave(move |_| {
                if let Some(m) = w.upgrade() {
                    m.commit();
                }
            });
            me.text.add_controller(f);
        }
        super::on_theme_change(&me, |m| m.refresh());
        me.refresh();
        // 控件释放时一起释放（闭包里都是弱引用）
        unsafe {
            root.set_data("ln-source-block", me.clone());
        }
        {
            let w = Rc::downgrade(&me);
            root.connect_unrealize(move |_| {
                if let Some(m) = w.upgrade() {
                    m.commit();
                }
            });
        }
        root.upcast()
    }

    /// 编辑框当前内容 → attrs。
    fn attrs_from_editor(&self) -> Option<Value> {
        let src = util::text_of(&self.text);
        let mut a = self.attrs.borrow().clone();
        if !a.is_object() {
            a = json!({});
        }
        match self.kind.as_str() {
            "mathBlock" => a["latex"] = json!(src),
            "mermaid" => a["code"] = json!(src),
            "graphviz" => {
                a["code"] = json!(src);
                if let Some(dd) = &self.engine {
                    a["engine"] = json!(ENGINES.get(dd.selected() as usize).copied().unwrap_or("dot"));
                }
            }
            _ => {
                // 图表：JSON 不合法时不改
                let v: Value = serde_json::from_str(&src).ok()?;
                a["data"] = v;
            }
        }
        Some(a)
    }

    fn schedule(self: &Rc<Self>) {
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
        let w = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(400), move || {
            if let Some(m) = w.upgrade() {
                m.timer.replace(None);
                match m.attrs_from_editor() {
                    Some(a) => {
                        m.attrs.replace(a);
                        m.refresh();
                    }
                    None => {
                        m.error.set_text(&tr("linux.heavy.bad_json"));
                        m.error.set_visible(true);
                    }
                }
            }
        });
        self.timer.replace(Some(id));
    }

    /// 有改动就交给编辑器。
    fn commit(&self) {
        if let Some(t) = self.timer.borrow_mut().take() {
            t.remove();
        }
        if self.editor_box.is_visible() || self.text.has_focus() {
            if let Some(a) = self.attrs_from_editor() {
                self.attrs.replace(a);
            }
        } else if let Some(a) = self.attrs_from_editor() {
            self.attrs.replace(a);
        }
        let cur = self.attrs.borrow().clone();
        if cur != *self.committed.borrow() {
            self.committed.replace(cur.clone());
            (self.on_change)(cur);
        }
    }

    /// 重新渲染预览。
    fn refresh(self: &Rc<Self>) {
        let a = self.attrs.borrow().clone();
        let src = source_of(&self.kind, &a);
        if src.trim().is_empty() {
            self.view.clear();
            self.view.area.set_visible(false);
            self.raw.set_text(&tr(match self.kind.as_str() {
                "mathBlock" => "linux.heavy.empty_math",
                _ => "linux.heavy.empty_diagram",
            }));
            self.raw.set_visible(true);
            self.error.set_visible(false);
            self.hint.set_visible(false);
            return;
        }
        let width = {
            let w = self.root.upgrade().map(|r| r.width()).unwrap_or(0);
            if w > 0 {
                w as f64
            } else {
                708.0
            }
        };
        let theme = super::theme();
        let (method, params) = match self.kind.as_str() {
            "mathBlock" => ("render.math", json!({"latex": src, "display": true, "size": 18, "color": palette::to_css(&palette::color("text")), "theme": theme})),
            "mermaid" => ("render.mermaid", json!({"code": src, "theme": theme, "width": width})),
            "graphviz" => ("render.graphviz", json!({"code": src, "engine": a.get("engine").and_then(Value::as_str).unwrap_or("dot"), "theme": theme})),
            _ => {
                let data = a.get("data").cloned().unwrap_or(Value::Null);
                let h = data.get("height").and_then(Value::as_f64).unwrap_or(360.0);
                ("render.chart", json!({"data": data, "ws": self.ws, "theme": theme, "width": width.min(1200.0), "height": h}))
            }
        };
        let seq = self.seq.get() + 1;
        self.seq.set(seq);
        let w = Rc::downgrade(self);
        glib::spawn_future_local(async move {
            let r = render(method, params).await;
            let Some(m) = w.upgrade() else { return };
            if m.seq.get() != seq {
                return;
            }
            m.hint.set_visible(false);
            match r {
                Ok(Rendered { scene, error, .. }) => {
                    match &error {
                        Some(e) => {
                            m.error.set_text(e);
                            m.error.set_visible(true);
                        }
                        None => m.error.set_visible(false),
                    }
                    match scene {
                        Some(s) => {
                            m.view.area.set_visible(true);
                            m.raw.set_visible(false);
                            if m.kind == "mathBlock" {
                                m.view.area.set_halign(gtk::Align::Center);
                                m.view.area.set_hexpand(false);
                                m.view.area.set_content_width(s.w.ceil() as i32);
                            }
                            m.view.set_scene(s);
                        }
                        None => {
                            m.view.clear();
                            m.view.area.set_visible(false);
                            m.raw.set_text(&src);
                            m.raw.set_visible(true);
                        }
                    }
                }
                Err(RenderFail::Missing) => {
                    m.view.clear();
                    m.view.area.set_visible(false);
                    m.raw.set_text(&src);
                    m.raw.set_visible(true);
                    m.error.set_visible(false);
                    m.hint.set_visible(true);
                }
                Err(RenderFail::Other(e)) => {
                    m.view.clear();
                    m.view.area.set_visible(false);
                    m.raw.set_text(&src);
                    m.raw.set_visible(true);
                    m.error.set_text(&format!("{}：{e}", tr("editor.renderError")));
                    m.error.set_visible(true);
                }
            }
            let _ = &m.stage;
        });
    }
}

/// 块的源码文本（图表是缩进 JSON）。
fn source_of(kind: &str, a: &Value) -> String {
    match kind {
        "mathBlock" => a.get("latex").and_then(Value::as_str).unwrap_or("").to_string(),
        "mermaid" | "graphviz" => a.get("code").and_then(Value::as_str).unwrap_or("").to_string(),
        _ => match a.get("data") {
            Some(Value::String(s)) => s.clone(),
            Some(v) if !v.is_null() => serde_json::to_string_pretty(v).unwrap_or_default(),
            _ => String::new(),
        },
    }
}
