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
    /// 大纲：(级别 1-3, 文字, 块 id)。
    pub fn outline(&self) -> Vec<(u8, String, String)> {
        vec![]
    }
    /// 字数、字符数（同 Obsidian 字数统计）。
    pub fn stats(&self) -> (usize, usize) {
        (0, 0)
    }
    /// 当前光标所在的顶层块。
    pub fn current_block_id(&self) -> Option<String> {
        None
    }
    /// 给新建的批注线程打上标记（原文变了就不打，返回 false）。
    pub fn apply_comment(&self, _block_id: &str, _quote: &str, _thread_id: &str) -> bool {
        false
    }
    /// 线程删除后去掉正文里对应的标记。
    pub fn remove_comment(&self, _thread_id: &str) {}
    /// 滚到线程的批注位置。
    pub fn reveal_comment(&self, _thread_id: &str) {}
    /// 在光标处（没有就末尾）插入块（模板、粘贴）。
    pub fn insert_blocks(&self, _blocks: &[Value]) {}
}

pub fn move_block_to_page(_page: &str, _block: &str, _target: &str) {}
