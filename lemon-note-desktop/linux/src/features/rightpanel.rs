//! 右侧面板（占位）。
use gtk::prelude::*;
use std::cell::RefCell;
use std::rc::Rc;

pub struct RightPanel {
    pub root: gtk::Box,
    cur: RefCell<String>,
}

impl RightPanel {
    pub fn new() -> Rc<Self> {
        let root = gtk::Box::new(gtk::Orientation::Vertical, 0);
        root.add_css_class("ln-right");
        root.set_size_request(260, -1);
        Rc::new(RightPanel { root, cur: RefCell::new("outline".into()) })
    }
    pub fn select(&self, tab: &str) {
        self.cur.replace(tab.to_string());
    }
    pub fn current(&self) -> String {
        self.cur.borrow().clone()
    }
    pub fn refresh(&self) {}
}

impl RightPanel {
    pub fn refresh_soon(&self) {}
}
