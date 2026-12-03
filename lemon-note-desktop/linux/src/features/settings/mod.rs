//! 设置窗口（占位：接口已定，实现由设置模块提供）。
pub fn open(_page: Option<&str>) {}

/// 历史版本对话框（同网页版 HistoryPanel.vue）。
pub fn history_dialog(_ws: &str, _page: &str, _editable: bool, _on_restored: impl Fn() + 'static) {}

/// 分享对话框（同网页版 ShareDialog.vue）。
pub fn share_dialog(_ws: &str, _page: &str, _title: &str, _role: &str) {}
