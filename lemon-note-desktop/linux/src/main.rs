//! Lemon Note（柠檬笔记）原生客户端 · Linux 界面（Rust + GTK 4）。
//!
//! 全部逻辑在 Go 公共核心（`lemon-note-core desktop --rpc stdio`），界面经标准输入输出上的 NDJSON RPC 调用它
//! （docs/desktop.md）。代码结构：core（RPC / 接口 / 文案 / 图标 / 颜色 / 全局状态 / 资源计数）、widgets（通用组件、
//! 绘制指令）、features（各功能：标签分屏、侧栏、页面、编辑器、数据库、重内容、智能体、设置……）、app（窗口 / 托盘 /
//! 主题 / 命令 / 升级 / 自测）。
//!
//! 用法：
//!   LemonNote [文件夹…]                 打开文件夹作为仓库（已运行时交给运行中的实例）
//!   LemonNote --selftest-ui <输出目录> [--vault <测试仓库>]
//!                                       离屏自测：遍历页面、打开 / 关闭标签 50 次、切换工作区 20 次，
//!                                       截图并输出资源计数与内存（§14.8、§17）
//!   LemonNote --lang zh-CN|en           这次启动用的界面语言（不改客户端设置；自测用）
//!   LemonNote --version

#![allow(clippy::type_complexity, clippy::too_many_arguments, clippy::new_ret_no_self)]

mod app;
mod core;
mod features;
mod widgets;

use std::path::PathBuf;

fn main() -> gtk::glib::ExitCode {
    let mut opts = app::application::Options::default();
    let mut args = std::env::args().skip(1);
    while let Some(a) = args.next() {
        match a.as_str() {
            "--version" | "-v" => {
                println!("Lemon Note {} (linux)", app::VERSION);
                return gtk::glib::ExitCode::SUCCESS;
            }
            "--selftest-ui" | "--selftest" => match args.next() {
                Some(dir) => opts.selftest = Some(PathBuf::from(dir)),
                None => {
                    eprintln!("--selftest-ui <输出目录>");
                    return gtk::glib::ExitCode::FAILURE;
                }
            },
            s if s.starts_with("--selftest-ui=") => opts.selftest = Some(PathBuf::from(&s["--selftest-ui=".len()..])),
            "--vault" => opts.vault = args.next().map(PathBuf::from),
            "--lang" => {
                if let Some(l) = args.next() {
                    core::strings::set_lang_override(&l);
                }
            }
            s if s.starts_with("--lang=") => core::strings::set_lang_override(&s["--lang=".len()..]),
            s if s.starts_with('-') => {}
            file => opts.files.push(file.to_string()),
        }
    }
    app::application::run(opts)
}
