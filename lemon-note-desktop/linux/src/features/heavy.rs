//! 重内容（占位：接口已定）。
use gtk::prelude::*;
use serde_json::Value;
use std::rc::Rc;

/// 原子块控件：mathBlock / mermaid / graphviz / chart / mindmap / whiteboard。`on_change(新 attrs)` 在编辑后回调。
pub fn block_widget(_ws: &str, _page: &str, _node: &Value, _editable: bool, _on_change: Rc<dyn Fn(Value)>) -> gtk::Widget {
    gtk::Box::new(gtk::Orientation::Vertical, 0).upcast()
}

/// 行内公式。
pub fn math_inline(_latex: &str, _size: f64) -> gtk::Widget {
    gtk::Box::new(gtk::Orientation::Horizontal, 0).upcast()
}

/// 代码着色：对缓冲区套 `code.tokens` 的结果（异步）。
pub fn highlight(_buf: &gtk::TextBuffer, _lang: &str) {}
