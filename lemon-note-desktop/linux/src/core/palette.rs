//! 颜色表（docs/desktop.md §12.2、§14.3）：一律取核心的 `core.palette {theme, accent}`，保证三端与网页版一致。
//!
//! - 接受扁平键（`syntax.keyword`）或嵌套对象，统一按点号展平；键名里的 `_` 与 `-` 视为同一个（`bg_soft` = `bg-soft`）。
//! - 核心还没下发（或缺某个键）时用内置兜底：与网页版 `styles/tokens.css` 完全相同的浅色 / 深色两套与 7 种强调色，
//!   所以界面在任何时候都按设计令牌显示，不会出现全黑或系统默认色。

use std::cell::RefCell;
use std::collections::HashMap;

use gtk::gdk;
use serde_json::Value;

thread_local! {
    static COLORS: RefCell<HashMap<String, gdk::RGBA>> = RefCell::new(HashMap::new());
    static SERIES: RefCell<Vec<gdk::RGBA>> = const { RefCell::new(Vec::new()) };
    static ACCENT: RefCell<String> = RefCell::new(String::from("blue"));
}

/// 解析 `#rgb`、`#rrggbb`、`#rrggbbaa`、`rgba(r, g, b, a)`。
pub fn parse(s: &str) -> Option<gdk::RGBA> {
    let s = s.trim();
    if let Some(h) = s.strip_prefix('#') {
        let hex = |i: usize, n: usize| -> Option<f32> {
            let v = u8::from_str_radix(h.get(i..i + n)?, 16).ok()?;
            Some(if n == 1 { (v * 17) as f32 / 255.0 } else { v as f32 / 255.0 })
        };
        return match h.len() {
            3 => Some(gdk::RGBA::new(hex(0, 1)?, hex(1, 1)?, hex(2, 1)?, 1.0)),
            6 => Some(gdk::RGBA::new(hex(0, 2)?, hex(2, 2)?, hex(4, 2)?, 1.0)),
            8 => Some(gdk::RGBA::new(hex(0, 2)?, hex(2, 2)?, hex(4, 2)?, hex(6, 2)?)),
            _ => None,
        };
    }
    gdk::RGBA::parse(s).ok()
}

fn norm(k: &str) -> String {
    k.replace('_', "-").to_ascii_lowercase()
}

pub fn set_accent(name: &str) {
    ACCENT.with(|a| *a.borrow_mut() = if name.is_empty() { "blue".into() } else { name.to_string() });
}

pub fn accent_name() -> String {
    ACCENT.with(|a| a.borrow().clone())
}

pub fn load(v: &Value) {
    let mut map = HashMap::new();
    let mut series = Vec::new();
    let root = v.get("colors").unwrap_or(v);
    walk("", root, &mut map, &mut series);
    COLORS.with(|c| *c.borrow_mut() = map);
    SERIES.with(|c| *c.borrow_mut() = series);
}

fn walk(prefix: &str, v: &Value, map: &mut HashMap<String, gdk::RGBA>, series: &mut Vec<gdk::RGBA>) {
    match v {
        Value::Object(m) => {
            for (k, x) in m {
                let key = if prefix.is_empty() { k.clone() } else { format!("{prefix}.{k}") };
                walk(&key, x, map, series);
            }
        }
        Value::String(s) => {
            if let Some(c) = parse(s) {
                map.insert(norm(prefix), c);
            }
        }
        Value::Array(a) if norm(prefix) == "chart.series" => {
            series.extend(a.iter().filter_map(|x| x.as_str()).filter_map(parse));
        }
        _ => {}
    }
}

/// 取颜色；核心没有这个键时用设计令牌兜底。
pub fn color(key: &str) -> gdk::RGBA {
    let k = norm(key);
    COLORS.with(|c| c.borrow().get(&k).copied()).unwrap_or_else(|| fallback(&k))
}

pub fn try_color(key: &str) -> Option<gdk::RGBA> {
    let k = norm(key);
    COLORS.with(|c| c.borrow().get(&k).copied()).or_else(|| fallback_opt(&k).and_then(|s| parse(s)))
}

/// 图表系列色。
pub fn series() -> Vec<gdk::RGBA> {
    let s = SERIES.with(|c| c.borrow().clone());
    if !s.is_empty() {
        return s;
    }
    ["#5470c6", "#91cc75", "#fac858", "#ee6666", "#73c0de", "#3ba272", "#fc8452", "#9a60b4", "#ea7ccc"].iter().filter_map(|h| parse(h)).collect()
}

/// CSS 里直接用的颜色文本。
pub fn css(key: &str) -> String {
    to_css(&color(key))
}

pub fn to_css(c: &gdk::RGBA) -> String {
    format!("rgba({},{},{},{:.3})", (c.red() * 255.0).round() as u8, (c.green() * 255.0).round() as u8, (c.blue() * 255.0).round() as u8, c.alpha())
}

pub fn with_alpha(c: &gdk::RGBA, a: f32) -> gdk::RGBA {
    gdk::RGBA::new(c.red(), c.green(), c.blue(), a)
}

/// 网页版文字色 / 背景色名（`red`、`blue_background`）→ 颜色。
pub fn named(name: &str) -> Option<gdk::RGBA> {
    if name.is_empty() || name == "default" {
        return None;
    }
    if let Some(base) = name.strip_suffix("_background") {
        return try_color(&format!("cb-{base}"));
    }
    try_color(&format!("c-{name}"))
}

/// 高亮（mark）的底色：与网页版 `<mark color>` 一致，用 `cb-*`。
pub fn highlight(name: &str) -> Option<gdk::RGBA> {
    let base = name.trim_end_matches("_background");
    if base.is_empty() || base == "default" {
        return try_color("cb-yellow");
    }
    try_color(&format!("cb-{base}"))
}

/// 9 种命名颜色（与网页版 COLORS 同序）。
pub const COLOR_NAMES: [&str; 9] = ["gray", "brown", "orange", "yellow", "green", "blue", "purple", "pink", "red"];

/// 7 种强调色。
pub const ACCENTS: [&str; 7] = ["blue", "green", "purple", "orange", "pink", "lemon", "graphite"];

fn fallback(key: &str) -> gdk::RGBA {
    fallback_opt(key).and_then(parse).unwrap_or_else(|| parse("#9a9994").unwrap_or(gdk::RGBA::BLACK))
}

/// 与 tokens.css 相同的兜底值。
fn fallback_opt(key: &str) -> Option<&'static str> {
    let dark = crate::app::theme::is_dark();
    let accent = accent_name();
    let acc = |light: &'static str| -> &'static str { light };
    Some(match key {
        "accent" => match (accent.as_str(), dark) {
            ("green", _) => "#2f8a5b",
            ("purple", _) => "#7b5bd6",
            ("orange", _) => "#d9730d",
            ("pink", _) => "#c94f8b",
            ("lemon", _) => "#b59a12",
            ("graphite", false) => "#4a4a48",
            ("graphite", true) => "#c9c9c5",
            _ => acc("#2f6fde"),
        },
        "accent-hover" => match accent.as_str() {
            "green" => "#287a50",
            "purple" => "#6c4ec4",
            "orange" => "#c2660b",
            "pink" => "#b4457c",
            "lemon" => "#9f870f",
            "graphite" => {
                if dark {
                    "#e0e0dc"
                } else {
                    "#3a3a38"
                }
            }
            _ => "#2a62c4",
        },
        "accent-soft" => match accent.as_str() {
            "green" => "#2f8a5b21",
            "purple" => "#7b5bd621",
            "orange" => "#d9730d21",
            "pink" => "#c94f8b21",
            "lemon" => "#b59a1226",
            "graphite" => {
                if dark {
                    "#c9c9c524"
                } else {
                    "#4a4a4821"
                }
            }
            _ => "#2f6fde1f",
        },
        _ if dark => match key {
            "bg" => "#191919",
            "bg-elev" => "#252525",
            "bg-soft" => "#202020",
            "bg-sunken" => "#161616",
            "bg-hover" => "#ffffff0e",
            "bg-active" => "#ffffff17",
            "text" => "#e6e6e3",
            "text-2" | "text-secondary" => "#a3a29e",
            "text-3" | "text-tertiary" => "#73726e",
            "text-inverse" => "#191919",
            "border" => "#ffffff17",
            "border-strong" => "#ffffff29",
            "overlay" => "#0000008c",
            "danger" => "#e66a64",
            "danger-bg" => "#e66a6424",
            "success" => "#4fb37f",
            "warning" => "#e0a53a",
            "code-bg" => "#87837833",
            "code-text" => "#e8837b",
            "c-gray" => "#9b9b9b",
            "c-brown" => "#ba856f",
            "c-orange" => "#c77d48",
            "c-yellow" => "#ca9849",
            "c-green" => "#529e72",
            "c-blue" => "#5e87c9",
            "c-purple" => "#9d68d3",
            "c-pink" => "#d15796",
            "c-red" => "#df5452",
            "cb-gray" => "#2f2f2f",
            "cb-brown" => "#4a3229",
            "cb-orange" => "#5c3b23",
            "cb-yellow" => "#56452f",
            "cb-green" => "#243d30",
            "cb-blue" => "#143a4e",
            "cb-purple" => "#3c2d49",
            "cb-pink" => "#4e2c3c",
            "cb-red" => "#522e2a",
            "syntax.keyword" => "#d77bb6",
            "syntax.string" => "#6cc08f",
            "syntax.number" => "#e2925a",
            "syntax.comment" => "#73726e",
            "syntax.function" => "#6fa3f7",
            "syntax.type" => "#d77bb6",
            "syntax.operator" => "#a3a29e",
            "syntax.punct" => "#a3a29e",
            _ => return None,
        },
        _ => match key {
            "bg" => "#ffffff",
            "bg-elev" => "#ffffff",
            "bg-soft" => "#f8f8f7",
            "bg-sunken" => "#f2f1ee",
            "bg-hover" => "#37352f0f",
            "bg-active" => "#37352f1a",
            "text" => "#2b2b2a",
            "text-2" | "text-secondary" => "#64635f",
            "text-3" | "text-tertiary" => "#9a9994",
            "text-inverse" => "#ffffff",
            "border" => "#37352f1a",
            "border-strong" => "#37352f2e",
            "overlay" => "#0f0f0f61",
            "danger" => "#d44c47",
            "danger-bg" => "#d44c471a",
            "success" => "#2f8a5b",
            "warning" => "#c27c0e",
            "code-bg" => "#87837824",
            "code-text" => "#c4554d",
            "c-gray" => "#787774",
            "c-brown" => "#9f6b53",
            "c-orange" => "#d9730d",
            "c-yellow" => "#cb912f",
            "c-green" => "#448361",
            "c-blue" => "#337ea9",
            "c-purple" => "#9065b0",
            "c-pink" => "#c14c8a",
            "c-red" => "#d44c47",
            "cb-gray" => "#f1f1ef",
            "cb-brown" => "#f4eeee",
            "cb-orange" => "#fbecdd",
            "cb-yellow" => "#fbf3db",
            "cb-green" => "#edf3ec",
            "cb-blue" => "#e7f3f8",
            "cb-purple" => "#f4f0f7",
            "cb-pink" => "#f9eef3",
            "cb-red" => "#fdebec",
            "syntax.keyword" => "#b5408a",
            "syntax.string" => "#2f8a5b",
            "syntax.number" => "#c05a17",
            "syntax.comment" => "#9a9994",
            "syntax.function" => "#2f6fde",
            "syntax.type" => "#b5408a",
            "syntax.operator" => "#64635f",
            "syntax.punct" => "#64635f",
            _ => return None,
        },
    })
}
