//! 资源计数（docs/desktop.md §14.8）：统计存活的页面视图、块视图、文本视图、Scene、位图、订阅等的数量，
//! 「关于 → 诊断」里显示，`--selftest-ui` 用它判断打开 / 关闭页面后有没有残留。
//! 计数在构造与 Drop 里加减；进程内存取 /proc/self/statm 的常驻集与 smaps_rollup 的私有脏页。

use std::cell::RefCell;
use std::collections::BTreeMap;

thread_local! {
    static COUNTS: RefCell<BTreeMap<&'static str, i64>> = const { RefCell::new(BTreeMap::new()) };
}

pub fn inc(kind: &'static str) {
    let _ = COUNTS.try_with(|c| *c.borrow_mut().entry(kind).or_insert(0) += 1);
}

pub fn dec(kind: &'static str) {
    let _ = COUNTS.try_with(|c| *c.borrow_mut().entry(kind).or_insert(0) -= 1);
}

pub fn add(kind: &'static str, n: i64) {
    let _ = COUNTS.try_with(|c| *c.borrow_mut().entry(kind).or_insert(0) += n);
}

pub fn get(kind: &str) -> i64 {
    COUNTS.with(|c| c.borrow().get(kind).copied().unwrap_or(0))
}

pub fn snapshot() -> BTreeMap<String, i64> {
    COUNTS.with(|c| c.borrow().iter().map(|(k, v)| (k.to_string(), *v)).collect())
}

/// 跟着某个对象一起活着的计数器：建的时候加一，Drop 时减一。
pub struct Tracker(&'static str);

impl Tracker {
    pub fn new(kind: &'static str) -> Self {
        inc(kind);
        Tracker(kind)
    }
}

impl Drop for Tracker {
    fn drop(&mut self) {
        dec(self.0);
    }
}

/// 进程常驻内存（字节）。
pub fn rss_bytes() -> u64 {
    let page = unsafe { libc::sysconf(libc::_SC_PAGESIZE) }.max(4096) as u64;
    std::fs::read_to_string("/proc/self/statm").ok().and_then(|s| s.split_whitespace().nth(1).and_then(|x| x.parse::<u64>().ok())).map(|p| p * page).unwrap_or(0)
}

/// 私有内存（Private_Clean + Private_Dirty，字节）：比常驻集更能反映自己分配了多少（不含共享库页面）。
pub fn private_bytes() -> u64 {
    let Ok(s) = std::fs::read_to_string("/proc/self/smaps_rollup") else { return rss_bytes() };
    let mut kb = 0u64;
    for l in s.lines() {
        if l.starts_with("Private_Clean:") || l.starts_with("Private_Dirty:") {
            kb += l.split_whitespace().nth(1).and_then(|x| x.parse::<u64>().ok()).unwrap_or(0);
        }
    }
    kb * 1024
}

/// 把 glibc 空闲的堆还给系统（自测量内存前调用，让数字反映真实占用）。
pub fn trim_heap() {
    extern "C" {
        fn malloc_trim(pad: usize) -> i32;
    }
    unsafe {
        malloc_trim(0);
    }
}
