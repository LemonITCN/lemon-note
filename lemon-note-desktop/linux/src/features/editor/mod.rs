//! 编辑器（占位：接口已定，实现见后续提交）。
use std::rc::Rc;

use gtk::prelude::*;
use serde_json::Value;

pub struct PageEditor {
    pub root: gtk::Box,
}

impl PageEditor {
    pub fn new(_ws: &str, _page: &str, _space: &str, _blocks: &[Value], _editable: bool, _scroller: &gtk::ScrolledWindow, _flags: &Value) -> Rc<Self> {
        Rc::new(PageEditor { root: gtk::Box::new(gtk::Orientation::Vertical, 0) })
    }
    pub fn connect_save_state(&self, _f: impl Fn(&str) + 'static) {}
    pub fn connect_changed(&self, _f: impl Fn() + 'static) {}
    pub fn restore_state(&self, _st: &Value) {}
    pub fn close(&self) {}
    pub fn apply_remote(&self, _ops: &[Value], _sel_fix: Option<&Value>) {}
    pub fn apply_presence(&self, _d: &Value) {}
    pub fn collaborators(&self) -> Vec<(String, String, String, String)> {
        vec![]
    }
    pub fn reveal_block(&self, _id: &str) {}
    pub fn focus_start(&self) {}
    pub fn focus_current(&self) {}
    pub fn find(&self, _replace: bool) {}
    pub fn state(&self) -> Value {
        Value::Null
    }
    pub fn dirty(&self) -> bool {
        false
    }
}

pub fn move_block_to_page(_page: &str, _block: &str, _target: &str) {}
