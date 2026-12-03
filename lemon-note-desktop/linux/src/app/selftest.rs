//! 自测（占位）。
use std::path::{Path, PathBuf};
use std::rc::Rc;

use super::MainWindow;

pub fn fail(_out: &Path, e: &str) {
    eprintln!("selftest: 启动失败：{e}");
    std::process::exit(2);
}

pub async fn run(_main: Rc<MainWindow>, _out: PathBuf, _data: PathBuf, _vault: Option<PathBuf>) {}
