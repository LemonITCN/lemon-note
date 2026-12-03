//! 页面图标（同网页版 lib/pageIcon.ts）：空 = 默认图标（页面 / 数据库）；`icon:<名字>[/<颜色>]` 与仓库里的
//! `lucide:<名字>` = 核心下发的图标；`file:<附件>` = 图片；其余是用户输入的字符（可以是表情）。

use gtk::prelude::*;
use gtk::glib;

use crate::core::ctx::ctx;
use crate::core::{icons, palette};

pub enum Parsed {
    None,
    Svg { name: String, color: String },
    Image(String),
    Text(String),
}

pub fn parse(icon: &str) -> Parsed {
    let icon = icon.trim();
    if icon.is_empty() {
        return Parsed::None;
    }
    if let Some(rest) = icon.strip_prefix("icon:").or_else(|| icon.strip_prefix("lucide:")) {
        let mut it = rest.splitn(2, '/');
        let name = it.next().unwrap_or("").to_string();
        let color = it.next().unwrap_or("").to_string();
        // 仓库里的 lucide 图标优先找 `lucide:<名字>`，没有再找同名的核心图标
        let full = format!("lucide:{name}");
        let name = if icons::has(&full) { full } else { name };
        return Parsed::Svg { name, color };
    }
    if icon.starts_with("file:") || icon.starts_with("lemon://file/") {
        return Parsed::Image(icon.to_string());
    }
    if icon.starts_with("http") {
        return Parsed::None;
    }
    Parsed::Text(icon.to_string())
}

/// 图标控件。`icon` 为页面图标字符串，或者直接是核心图标名（标签栏里的 graph / file 等）。
pub fn icon_widget(icon: &str, size: i32) -> gtk::Widget {
    icon_widget_kind(icon, "", size)
}

pub fn icon_widget_kind(icon: &str, kind: &str, size: i32) -> gtk::Widget {
    match parse(icon) {
        Parsed::None => icons::image(if kind == "database" { "database" } else { "page" }, size).upcast(),
        Parsed::Svg { name, color } => {
            let img = icons::image(&name, size);
            if !color.is_empty() {
                if let Some(c) = palette::named(&color) {
                    let css = gtk::CssProvider::new();
                    css.load_from_data(&format!("image {{ color: {}; }}", palette::to_css(&c)));
                    #[allow(deprecated)]
                    img.style_context().add_provider(&css, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION);
                }
            }
            img.upcast()
        }
        Parsed::Text(t) => {
            // 不是已知字符图标、而是核心图标名（例如 "graph"）时画图标
            if t.chars().all(|c| c.is_ascii_lowercase() || c == '-') && icons::has(&t) {
                return icons::image(&t, size).upcast();
            }
            let l = gtk::Label::new(Some(&t));
            let css = gtk::CssProvider::new();
            css.load_from_data(&format!("label {{ font-size: {}px; }}", (size as f64 * 0.86).round()));
            #[allow(deprecated)]
            l.style_context().add_provider(&css, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION);
            l.set_size_request(size, size);
            l.upcast()
        }
        Parsed::Image(src) => {
            let pic = gtk::Picture::new();
            pic.set_size_request(size, size);
            pic.set_can_shrink(true);
            let ws = ctx().active();
            let p = pic.downgrade();
            glib::spawn_future_local(async move {
                let scale = p.upgrade().map(|p| p.scale_factor()).unwrap_or(1);
                if let Some(t) = crate::widgets::image::load(&ws, &src, size, scale, "icons").await {
                    if let Some(p) = p.upgrade() {
                        p.set_paintable(Some(&t));
                    }
                }
            });
            pic.upcast()
        }
    }
}
