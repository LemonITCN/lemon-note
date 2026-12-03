//! 文件预览（占位）。
use std::rc::Rc;
use crate::features::workbench::TabView;
use gtk::prelude::*;
use serde_json::Value;

pub struct FilePreview {
    root: gtk::Box,
    name: String,
}

impl FilePreview {
    pub fn new(file: &Value) -> Rc<dyn TabView> {
        Rc::new(FilePreview { root: gtk::Box::new(gtk::Orientation::Vertical, 0), name: crate::core::api::s(file, "name").to_string() })
    }
}

impl TabView for FilePreview {
    fn widget(&self) -> gtk::Widget {
        self.root.clone().upcast()
    }
    fn title(&self) -> String {
        self.name.clone()
    }
    fn icon(&self) -> String {
        "file".into()
    }
}

pub fn open_external(_f: &Value) {}
pub fn reveal(_f: &Value) {}
