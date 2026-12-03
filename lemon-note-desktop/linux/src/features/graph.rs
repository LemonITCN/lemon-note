//! 图谱（占位）。
use std::rc::Rc;
use crate::features::workbench::TabView;
use gtk::prelude::*;

pub struct GraphView {
    root: gtk::Box,
}

impl GraphView {
    pub fn new_tab() -> Rc<dyn TabView> {
        Rc::new(GraphView { root: gtk::Box::new(gtk::Orientation::Vertical, 0) })
    }
}

impl TabView for GraphView {
    fn widget(&self) -> gtk::Widget {
        self.root.clone().upcast()
    }
    fn title(&self) -> String {
        crate::core::tr("linux.graph.title")
    }
    fn icon(&self) -> String {
        "graph".into()
    }
}
