//! 智能体面板（占位，见 panel.rs）。
use gtk::prelude::*;
use serde_json::Value;
use std::rc::Rc;

pub struct AgentPanel {
    pub root: gtk::Box,
}

impl AgentPanel {
    pub fn new() -> Rc<Self> {
        let root = gtk::Box::new(gtk::Orientation::Vertical, 0);
        root.add_css_class("ln-agent");
        root.set_size_request(320, -1);
        Rc::new(AgentPanel { root })
    }
    pub fn on_shown(&self) {}
    pub fn is_running(&self) -> bool {
        false
    }
}

pub fn on_ws_event(_ws: &str, _msg: &Value) {}

/// 把引用加到聊天（页面树拖入、选中文字「添加到聊天」）。
pub fn add_ref(_r: Value) {}
