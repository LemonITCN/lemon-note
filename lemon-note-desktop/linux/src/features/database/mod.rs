//! 数据库（占位：接口已定，实现由数据库模块提供）。
use gtk::prelude::*;

/// 整页或内嵌的数据库视图。
pub fn database_view(_ws: &str, _db: &str, _editable: bool, _full: bool) -> gtk::Widget {
    gtk::Box::new(gtk::Orientation::Vertical, 0).upcast()
}

/// 数据库行页面顶部的属性面板。
pub fn row_props(_ws: &str, _db: &str, _row: &str, _editable: bool) -> gtk::Widget {
    gtk::Box::new(gtk::Orientation::Vertical, 0).upcast()
}

/// 视图将被丢弃：断开信号与订阅。
pub fn dispose(_w: &gtk::Widget) {}
