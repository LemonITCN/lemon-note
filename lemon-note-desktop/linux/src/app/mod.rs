//! 应用外壳：GApplication 单实例、启动握手、主窗口、托盘、关闭行为、在线升级、命令与快捷键、自测。

pub mod application;
pub mod close;
pub mod commands;
pub mod selftest;
pub mod theme;
pub mod tray;
pub mod update;
pub mod window;

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;

pub use window::MainWindow;

thread_local! {
    static MAIN: RefCell<Option<Rc<MainWindow>>> = const { RefCell::new(None) };
}

pub fn set_main(w: Option<Rc<MainWindow>>) {
    MAIN.with(|m| *m.borrow_mut() = w);
}

/// 主窗口（对话框的默认父窗口）。
pub fn main_window() -> Option<gtk::Window> {
    MAIN.with(|m| m.borrow().as_ref().map(|w| w.window.clone().upcast()))
}

pub fn main() -> Option<Rc<MainWindow>> {
    MAIN.with(|m| m.borrow().clone())
}

/// 版本号：打包时由构建脚本经环境变量 LEMON_NOTE_VERSION 传入，开发构建用 Cargo.toml 里的。
pub const VERSION: &str = match option_env!("LEMON_NOTE_VERSION") {
    Some(v) => v,
    None => env!("CARGO_PKG_VERSION"),
};
pub const APP_ID: &str = "cn.lemonit.LemonNote";
