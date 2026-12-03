//! 快速切换与命令面板（占位）。
pub fn open_quick_switcher() {}
pub fn open_command_palette() {}
pub fn open_search() {}
pub fn open_search_with(_q: &str) {}

/// 选一个页面（移动到、链接选择）。`allow_root` 时多一个「空间根目录」选项（返回空串）。
pub async fn pick_page(_title: &str, _allow_root: bool) -> Option<String> {
    None
}
