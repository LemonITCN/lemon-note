//! 日记（docs/desktop.md §13.6）：`POST /api/daily {space, date?, direction?: prev|next, tz?}` → `{page, created}`。
//! 页面不存在时服务端按日记设置（上级页面、日期格式、模板）新建；上一篇 / 下一篇按标题里的日期找最近的一篇。

use gtk::glib;
use serde_json::{json, Value};

use crate::core::api;
use crate::core::ctx::ctx;
use crate::core::model::PageMeta;
use crate::core::tr;
use crate::widgets::util;

/// 本机时区（核心握手时给的 IANA 名）。
fn tz() -> String {
    api::s(&ctx().hello.borrow(), "timezone").to_string()
}

fn today() -> String {
    glib::DateTime::now_local().ok().and_then(|d| d.format("%Y-%m-%d").ok()).map(|s| s.to_string()).unwrap_or_default()
}

/// 打开今天的日记（不存在则按模板新建）。
pub fn open_today(new_tab: bool) {
    open_date(&today(), "", new_tab);
}

fn open_date(date: &str, direction: &str, new_tab: bool) {
    let ws = ctx().active();
    let Some(sp) = ctx().current_space() else { return };
    let mut body = json!({"space": sp.space.id, "date": date, "tz": tz()});
    if !direction.is_empty() {
        body["direction"] = json!(direction);
    }
    let direction = direction.to_string();
    glib::spawn_future_local(async move {
        match api::post(&ws, "/api/daily", body).await {
            Ok(r) => {
                let meta = r.get("page").cloned().unwrap_or(Value::Null);
                let id = api::s(&meta, "id").to_string();
                if id.is_empty() {
                    return;
                }
                if let Ok(m) = serde_json::from_value::<PageMeta>(meta) {
                    ctx().upsert(m);
                }
                if let Some(w) = crate::app::main() {
                    w.workbench.open_page(&id, new_tab);
                }
            }
            Err(e) if e.status == 404 && !direction.is_empty() => util::toast_info(&tr(if direction == "prev" { "linux.daily.no_prev" } else { "linux.daily.no_next" })),
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

/// 从标题里找出日期（YYYY-MM-DD、YYYY/MM/DD、YYYY.MM.DD、YYYY年M月D日、YYYYMMDD）。
pub fn date_in_title(t: &str) -> Option<String> {
    let digits: Vec<(usize, char)> = t.char_indices().collect();
    let n = digits.len();
    let num = |from: usize, len: usize| -> Option<u32> {
        if from + len > n {
            return None;
        }
        let s: String = digits[from..from + len].iter().map(|(_, c)| *c).collect();
        if s.chars().all(|c| c.is_ascii_digit()) {
            s.parse().ok()
        } else {
            None
        }
    };
    for i in 0..n {
        let Some(y) = num(i, 4) else { continue };
        if !(1900..=2999).contains(&y) || (i > 0 && digits[i - 1].1.is_ascii_digit()) {
            continue;
        }
        // 紧凑写法 YYYYMMDD
        if let (Some(m), Some(d)) = (num(i + 4, 2), num(i + 6, 2)) {
            if (1..=12).contains(&m) && (1..=31).contains(&d) && num(i + 8, 1).is_none() {
                return Some(format!("{y:04}-{m:02}-{d:02}"));
            }
        }
        let mut j = i + 4;
        let sep = |j: usize| -> bool { j < n && matches!(digits[j].1, '-' | '/' | '.' | '年' | ' ') };
        if !sep(j) {
            continue;
        }
        j += 1;
        let ml = if num(j, 2).is_some() { 2 } else { 1 };
        let Some(m) = num(j, ml) else { continue };
        j += ml;
        if !(j < n && matches!(digits[j].1, '-' | '/' | '.' | '月' | ' ')) {
            continue;
        }
        j += 1;
        let dl = if num(j, 2).is_some() { 2 } else { 1 };
        let Some(d) = num(j, dl) else { continue };
        if (1..=12).contains(&m) && (1..=31).contains(&d) {
            return Some(format!("{y:04}-{m:02}-{d:02}"));
        }
    }
    None
}

/// 当前页是日记时打开上一篇 / 下一篇（dir < 0 上一篇）。当前页不是日记时以今天为基准。
pub fn step(dir: i32) {
    let title = crate::app::main().and_then(|m| m.workbench.active_page()).map(|p| api::s(&p.page(), "title").to_string()).unwrap_or_default();
    let date = date_in_title(&title).unwrap_or_else(today);
    open_date(&date, if dir < 0 { "prev" } else { "next" }, false);
}

#[cfg(test)]
mod tests {
    use super::date_in_title;
    #[test]
    fn dates() {
        assert_eq!(date_in_title("2026-12-03").as_deref(), Some("2026-12-03"));
        assert_eq!(date_in_title("2026年12月3日 星期三").as_deref(), Some("2026-12-03"));
        assert_eq!(date_in_title("日记 2026/1/9").as_deref(), Some("2026-01-09"));
        assert_eq!(date_in_title("20261203").as_deref(), Some("2026-12-03"));
        assert_eq!(date_in_title("会议纪要"), None);
    }
}
