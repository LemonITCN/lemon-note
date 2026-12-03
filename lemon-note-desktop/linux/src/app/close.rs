//! 关闭窗口的行为（docs/desktop.md §14.6，照 Lemi §9.5）：设置项 `close_action` = quit（直接退出，Linux 默认）
//! 或 tray（最小化到系统托盘）。桌面不支持托盘（会话总线上没有 org.kde.StatusNotifierWatcher）时只能退出。
//! 云端工作区有外箱时退出前提示「还有 N 项改动未上传，下次联网自动上传」，不阻止退出。

use std::rc::Rc;

use gtk::glib;
use gtk::prelude::*;

use super::{tray, MainWindow};
use crate::core::ctx::ctx;
use crate::core::tr;
use crate::trf;

pub fn on_close_request(m: &Rc<MainWindow>) -> glib::Propagation {
    let action = ctx().setting_str("close_action", "quit");
    if action == "tray" && tray::available() {
        m.window.set_visible(false);
        tray::refresh();
        return glib::Propagation::Stop;
    }
    quit(m);
    glib::Propagation::Stop
}

/// 退出：提交所有打开页面的未保存改动、保存布局，有未上传的改动时提示一下（不阻止），然后正常关闭核心。
pub fn quit(m: &Rc<MainWindow>) {
    let pending: i64 = ctx().workspaces().iter().filter(|w| !w.is_vault() || w.hosted()).map(|w| w.pending()).sum();
    m.save_state();
    m.workbench.clear();
    let m = m.clone();
    glib::spawn_future_local(async move {
        if pending > 0 {
            crate::widgets::util::toast_info(&trf!("linux.quit.pending", n = pending));
            // 让提示在窗口上停留一会儿
            glib::timeout_future(std::time::Duration::from_millis(1200)).await;
        }
        let _ = tr("common.ok");
        m.quitting.set(true);
        tray::shutdown();
        if let Some(app) = m.window.application() {
            app.quit();
        }
    });
}
