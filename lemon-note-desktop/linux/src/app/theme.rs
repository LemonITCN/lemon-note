//! 深浅色、程序内缩放与应用样式。
//!
//! - 深浅色：设置为「跟随系统」时读桌面门户 `org.freedesktop.appearance color-scheme`（并监听变化）；
//!   门户不可用时看 GTK 设置（`gtk-application-prefer-dark-theme`、主题名带 dark）。强制浅色 / 深色直接设置
//!   `gtk-application-prefer-dark-theme`。
//! - 程序内缩放（67%–200%）：按比例改本程序的 `gtk-xft-dpi`，所有文字随之放大；图标尺寸由 CSS 类
//!   `li<尺寸>` 控制，重新生成样式即可整体生效。缩放或深浅色变化后重新测字体度量并通知核心（`core.set_theme`）。
//! - 颜色一律取核心颜色表（§14.3 设计令牌），字号、间距、圆角按 §14.3 的表，生成一份应用级 CSS；界面密度与正文字体按客户端设置。

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, gio, glib};

use crate::core::palette::{self, css};

thread_local! {
    static DARK: Cell<bool> = const { Cell::new(false) };
    static MODE: RefCell<String> = RefCell::new(String::from("system"));
    static PORTAL: Cell<Option<bool>> = const { Cell::new(None) };
    static SYSTEM_PREFER: Cell<Option<bool>> = const { Cell::new(None) };
    static BASE_DPI: Cell<i32> = const { Cell::new(0) };
    static ZOOM: Cell<f64> = const { Cell::new(1.0) };
    static DENSITY: RefCell<String> = RefCell::new(String::from("comfortable"));
    static CONTENT_FONT: RefCell<String> = RefCell::new(String::from("default"));
    static UI_FONT: RefCell<String> = RefCell::new(String::new());
    static REDUCE_MOTION: Cell<bool> = const { Cell::new(false) };
    static PROVIDER: RefCell<Option<gtk::CssProvider>> = const { RefCell::new(None) };
    static LISTENERS: RefCell<Vec<Rc<dyn Fn() -> bool>>> = const { RefCell::new(Vec::new()) };
    static PROXY: RefCell<Option<gio::DBusProxy>> = const { RefCell::new(None) };
    /// 深浅色变了时调用（应用层设置：先 core.set_theme、取新调色板，再重载样式并通知重绘）；没设置时直接重载并通知
    static THEME_HOOK: RefCell<Option<Rc<dyn Fn()>>> = const { RefCell::new(None) };
}

/// 设置深浅色变化的处理（启动握手完成后由应用层调用一次）。
pub fn set_theme_hook(f: impl Fn() + 'static) {
    THEME_HOOK.with(|h| *h.borrow_mut() = Some(Rc::new(f)));
}

pub const ZOOM_LEVELS: [f64; 10] = [0.67, 0.75, 0.8, 0.9, 1.0, 1.1, 1.25, 1.5, 1.75, 2.0];

pub fn is_dark() -> bool {
    DARK.with(|d| d.get())
}

pub fn theme_name() -> &'static str {
    if is_dark() {
        "dark"
    } else {
        "light"
    }
}

pub fn zoom() -> f64 {
    ZOOM.with(|z| z.get())
}

/// 主题或缩放变化时调用（编辑器换配色、图表重新请求、通知核心）。回调返回 false 表示监听者已经不在了，随即移除。
pub fn on_change(f: impl Fn() -> bool + 'static) {
    LISTENERS.with(|l| l.borrow_mut().push(Rc::new(f)));
}

/// 颜色表换了（核心按新主题重发 core.palette 之后）：让编辑器配色、表格、图表再按新颜色刷新一次。
pub fn palette_changed() {
    fire();
}

fn fire() {
    let list: Vec<Rc<dyn Fn() -> bool>> = LISTENERS.with(|l| l.borrow().clone());
    let mut dead = Vec::new();
    for f in list {
        if !f() {
            dead.push(f);
        }
    }
    if !dead.is_empty() {
        LISTENERS.with(|l| l.borrow_mut().retain(|x| !dead.iter().any(|d| Rc::ptr_eq(x, d))));
    }
}

/// 启动时调用一次：记住系统原始的 DPI 与深色偏好，订阅门户的深浅色变化。
pub fn init() {
    if let Some(s) = gtk::Settings::default() {
        let dpi = s.gtk_xft_dpi();
        BASE_DPI.with(|b| b.set(if dpi > 0 { dpi } else { 96 * 1024 }));
        let name = s.gtk_theme_name().map(|n| n.to_lowercase()).unwrap_or_default();
        SYSTEM_PREFER.with(|p| p.set(Some(s.is_gtk_application_prefer_dark_theme() || name.contains("dark"))));
    }
    gio::DBusProxy::for_bus(
        gio::BusType::Session,
        gio::DBusProxyFlags::DO_NOT_AUTO_START,
        None,
        "org.freedesktop.portal.Desktop",
        "/org/freedesktop/portal/desktop",
        "org.freedesktop.portal.Settings",
        None::<&gio::Cancellable>,
        |res| {
            let Ok(proxy) = res else { return };
            proxy.call(
                "Read",
                Some(&("org.freedesktop.appearance", "color-scheme").to_variant()),
                gio::DBusCallFlags::NONE,
                2000,
                None::<&gio::Cancellable>,
                |r| {
                    if let Ok(v) = r {
                        if let Some(n) = unwrap_u32(&v) {
                            set_portal(n);
                        }
                    }
                },
            );
            proxy.connect_local("g-signal", false, |args| {
                let signal: String = args.get(2).and_then(|v| v.get::<String>().ok()).unwrap_or_default();
                if signal != "SettingChanged" {
                    return None;
                }
                let params: glib::Variant = args.get(3).and_then(|v| v.get::<glib::Variant>().ok())?;
                let ns: String = params.try_child_value(0).and_then(|v| v.get::<String>()).unwrap_or_default();
                let key: String = params.try_child_value(1).and_then(|v| v.get::<String>()).unwrap_or_default();
                if ns == "org.freedesktop.appearance" && key == "color-scheme" {
                    if let Some(n) = params.try_child_value(2).and_then(|v| unwrap_u32(&v)) {
                        set_portal(n);
                    }
                }
                None
            });
            PROXY.with(|p| *p.borrow_mut() = Some(proxy));
        },
    );
}

/// 门户的值可能被包了一层或两层 variant（`v` 里套 `v`）。
fn unwrap_u32(v: &glib::Variant) -> Option<u32> {
    let mut cur = v.clone();
    for _ in 0..4 {
        if let Some(n) = cur.get::<u32>() {
            return Some(n);
        }
        cur = if cur.is_container() && cur.n_children() > 0 { cur.child_value(0) } else { cur.as_variant()? };
    }
    None
}

fn set_portal(n: u32) {
    // 0 无偏好、1 深色、2 浅色
    PORTAL.with(|p| {
        p.set(match n {
            1 => Some(true),
            2 => Some(false),
            _ => None,
        })
    });
    if MODE.with(|m| m.borrow().as_str() == "system") {
        apply_mode("system");
    }
}

/// 应用外观设置：`system` / `light` / `dark`。
pub fn apply_mode(mode: &str) {
    MODE.with(|m| *m.borrow_mut() = mode.to_string());
    let dark = match mode {
        "dark" => true,
        "light" => false,
        _ => PORTAL.with(|p| p.get()).or_else(|| SYSTEM_PREFER.with(|p| p.get())).unwrap_or(false),
    };
    if let Some(s) = gtk::Settings::default() {
        s.set_gtk_application_prefer_dark_theme(dark);
    }
    let changed = DARK.with(|d| d.replace(dark)) != dark;
    if changed {
        // 不能在新调色板到之前就通知重绘：重内容会拿旧调色板的颜色（例如公式的 color）按新主题请求，
        // 浅色页面里画出深色主题的字。有钩子时由钩子在 core.set_theme + core.palette 之后再重载与通知。
        match THEME_HOOK.with(|h| h.borrow().clone()) {
            Some(h) => h(),
            None => {
                reload_css();
                fire();
            }
        }
    }
}

/// 程序内缩放：0.67–2.0。
pub fn set_zoom(z: f64) {
    let z = z.clamp(0.5, 3.0);
    let changed = (ZOOM.with(|c| c.replace(z)) - z).abs() > 1e-6;
    let base = BASE_DPI.with(|b| b.get());
    if base > 0 {
        if let Some(s) = gtk::Settings::default() {
            s.set_gtk_xft_dpi((base as f64 * z).round() as i32);
        }
    }
    if changed {
        reload_css();
        fire();
    }
}


/// 界面密度：compact / default / comfortable（§14.3 侧栏行高 26 / 28 / 30）。
/// 核心的取值：compact | comfortable（标准）| spacious（宽松）。
pub fn set_density(d: &str) {
    let d = match d {
        "compact" | "spacious" => d.to_string(),
        _ => "comfortable".to_string(),
    };
    let changed = DENSITY.with(|x| x.replace(d.clone())) != d;
    if changed {
        reload_css();
        fire();
    }
}

pub fn density() -> String {
    DENSITY.with(|d| d.borrow().clone())
}

/// 正文字体：default / serif / mono；界面字体（空为系统默认）。
pub fn set_fonts(content: &str, ui: &str) {
    let c = CONTENT_FONT.with(|x| x.replace(content.to_string())) != content;
    let u = UI_FONT.with(|x| x.replace(ui.to_string())) != ui;
    if c || u {
        reload_css();
        fire();
    }
}

pub fn set_reduce_motion(on: bool) {
    REDUCE_MOTION.with(|r| r.set(on));
    if let Some(s) = gtk::Settings::default() {
        s.set_gtk_enable_animations(!on);
    }
}

pub fn reduce_motion() -> bool {
    REDUCE_MOTION.with(|r| r.get())
}

/// 界面字号与正文字号（逻辑像素，未乘缩放：GTK 已按 xft-dpi 缩放）。
pub fn sizes() -> (f64, f64, i32) {
    match density().as_str() {
        "compact" => (13.0, 15.0, 26),
        "spacious" => (14.5, 17.0, 30),
        _ => (14.0, 16.0, 28),
    }
}

/// 正文字体族（CSS font-family 写法）。
pub fn content_family(kind: &str) -> String {
    match kind {
        "serif" => "\"Noto Serif CJK SC\", \"Source Han Serif SC\", \"Noto Serif\", serif".into(),
        "mono" => mono_family(),
        _ => ui_family(),
    }
}

pub fn ui_family() -> String {
    let u = UI_FONT.with(|x| x.borrow().clone());
    if !u.is_empty() {
        return format!("\"{u}\", \"Noto Sans CJK SC\", sans-serif");
    }
    "\"Cantarell\", \"Noto Sans CJK SC\", \"Noto Sans\", sans-serif".into()
}

pub fn mono_family() -> String {
    "\"JetBrains Mono\", \"Noto Sans Mono\", \"DejaVu Sans Mono\", monospace".into()
}

/// 正文字体族的第一个名字（Pango 用）。
pub fn content_font_name(kind: &str) -> String {
    match kind {
        "serif" => "Noto Serif CJK SC".into(),
        "mono" => "JetBrains Mono, Noto Sans Mono, DejaVu Sans Mono, Monospace".into(),
        _ => {
            let u = UI_FONT.with(|x| x.borrow().clone());
            if u.is_empty() {
                crate::core::metrics::fonts().family
            } else {
                u
            }
        }
    }
}

/// 根据颜色表、密度与缩放重新生成应用样式。
pub fn reload_css() {
    let Some(display) = gdk::Display::default() else { return };
    let provider = PROVIDER.with(|p| {
        p.borrow_mut()
            .get_or_insert_with(|| {
                let p = gtk::CssProvider::new();
                gtk::style_context_add_provider_for_display(&display, &p, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION);
                p
            })
            .clone()
    });
    provider.load_from_data(&build_css());
}

fn build_css() -> String {
    let z = zoom();
    let mut s = String::with_capacity(16384);
    for size in crate::core::icons::SIZES {
        s.push_str(&format!(".li{size} {{ -gtk-icon-size: {}px; }}\n", (size as f64 * z).round()));
    }
    let (ui, content, row) = sizes();
    let c = |k: &str| css(k);
    let accent = c("accent");
    let accent_soft = c("accent-soft");
    let bg = c("bg");
    let bg_elev = c("bg-elev");
    let bg_soft = c("bg-soft");
    let bg_sunken = c("bg-sunken");
    let bg_hover = c("bg-hover");
    let bg_active = c("bg-active");
    let text = c("text");
    let text2 = c("text-2");
    let text3 = c("text-3");
    let border = c("border");
    let border_strong = c("border-strong");
    let danger = c("danger");
    let danger_bg = c("danger-bg");
    let success = c("success");
    let warning = c("warning");
    let code_bg = c("code-bg");
    let code_text = c("code-text");
    let ui_font = ui_family();
    let mono = mono_family();
    let content_font = content_family(&CONTENT_FONT.with(|x| x.borrow().clone()));
    let wsoft = palette::to_css(&palette::with_alpha(&palette::color("warning"), 0.14));
    let ssoft = palette::to_css(&palette::with_alpha(&palette::color("success"), 0.14));
    let trans = if reduce_motion() { "none" } else { "all 160ms cubic-bezier(.2,.8,.2,1)" };
    s.push_str(&format!(
        r#"
window.ln-main, window.ln-window, .ln-root {{ background: {bg}; color: {text}; font-family: {ui_font}; font-size: {ui}px; }}
.ln-root label, .ln-root button, .ln-root entry {{ font-size: {ui}px; }}
.ln-muted {{ color: {text2}; }}
.ln-faint {{ color: {text3}; }}
.ln-accent {{ color: {accent}; }}
.ln-danger, .ln-error {{ color: {danger}; }}
.ln-warning {{ color: {warning}; }}
.ln-success {{ color: {success}; }}
.ln-small {{ font-size: {small}px; }}
.ln-mono {{ font-family: {mono}; }}
.ln-bold {{ font-weight: 600; }}
.ln-heading {{ font-weight: 600; }}
.ln-title {{ font-weight: 600; font-size: {title}px; }}
.ln-section-title {{ font-weight: 600; font-size: {small}px; color: {text3}; }}
.ln-hidden {{ opacity: 0; }}

/* 最左竖条（52px） */
.ln-rail {{ background: {bg_soft}; border-right: 1px solid {border}; padding: 8px 0; min-width: 52px; }}
.ln-rail button {{ min-width: 34px; min-height: 34px; padding: 0; border-radius: 6px; color: {text2}; background: transparent; box-shadow: none; border: none; }}
.ln-rail button:hover {{ background: {bg_hover}; color: {text}; }}
.ln-rail button.on, .ln-rail button:checked {{ background: {accent_soft}; color: {accent}; }}
.ln-avatar {{ border-radius: 999px; background: {accent}; color: white; font-weight: 600; font-size: {small}px; min-width: 26px; min-height: 26px; }}

/* 侧栏（240px，bg-soft，行高 {row}） */
.ln-sidebar {{ background: {bg_soft}; border-right: 1px solid {border}; }}
.ln-sidebar .ln-ws-switch {{ min-height: 44px; padding: 0 8px; }}
.ln-ws-btn {{ padding: 2px 6px; border-radius: 6px; background: transparent; box-shadow: none; border: none; color: {text}; font-weight: 600; }}
.ln-ws-btn:hover {{ background: {bg_hover}; }}
.ln-ws-badge {{ border-radius: 4px; min-width: 22px; min-height: 22px; background: {accent}; color: white; font-weight: 700; font-size: {small}px; }}
.ln-side-item {{ min-height: {row}px; padding: 0 8px; margin: 0 6px; border-radius: 5px; color: {text2}; background: transparent; border: none; box-shadow: none; }}
.ln-side-item:hover {{ background: {bg_hover}; color: {text}; }}
.ln-side-item.active {{ background: {bg_active}; color: {text}; font-weight: 500; }}
.ln-side-item.drop-before {{ box-shadow: inset 0 2px {accent}; }}
.ln-side-item.drop-after {{ box-shadow: inset 0 -2px {accent}; }}
.ln-side-item.drop-inside {{ background: {accent_soft}; }}
.ln-side-sec {{ min-height: 24px; padding: 0 14px; margin-top: 10px; color: {text3}; font-size: {small}px; font-weight: 600; background: transparent; border: none; box-shadow: none; }}
.ln-side-sec:hover {{ color: {text2}; }}
.ln-side-item .ln-row-actions {{ opacity: 0; }}
.ln-side-item:hover .ln-row-actions, .ln-side-item.menu-open .ln-row-actions {{ opacity: 1; }}
.ln-twisty {{ min-width: 20px; min-height: 20px; padding: 0; border-radius: 4px; color: {text3}; background: transparent; border: none; box-shadow: none; }}
.ln-twisty:hover {{ background: {bg_active}; }}
button.ln-mini-btn {{ min-width: 22px; min-height: 22px; padding: 0; border-radius: 4px; color: {text3}; background: transparent; border: none; box-shadow: none; }}
button.ln-mini-btn:hover {{ background: {bg_active}; color: {text}; }}
.ln-badge {{ border-radius: 8px; padding: 0 5px; font-size: {tiny}px; background: {accent}; color: white; min-height: 15px; }}
.ln-pill {{ border-radius: 4px; padding: 0 5px; font-size: {small}px; background: {bg_active}; color: {text2}; }}
.ln-pill.accent {{ background: {accent_soft}; color: {accent}; }}
.ln-pill.danger {{ background: {danger_bg}; color: {danger}; }}
.ln-pill.warning {{ background: {wsoft}; color: {warning}; }}
.ln-pill.success {{ background: {ssoft}; color: {success}; }}
.ln-dot {{ min-width: 7px; min-height: 7px; border-radius: 4px; background: {text3}; }}
.ln-dot.online {{ background: {success}; }}
.ln-dot.error {{ background: {danger}; }}
.ln-dot.syncing {{ background: {accent}; }}

/* 标签栏与分屏 */
.ln-tabstrip {{ min-height: 38px; background: {bg_soft}; border-bottom: 1px solid {border}; padding: 0 4px; }}
.ln-tab {{ min-height: 30px; padding: 0 6px 0 10px; margin: 4px 1px 0 1px; border-radius: 6px 6px 0 0; color: {text2}; background: transparent; }}
.ln-tab:hover {{ background: {bg_hover}; color: {text}; }}
.ln-tab.active {{ background: {bg}; color: {text}; box-shadow: 0 0 0 1px {border}; }}
.ln-tab.pinned {{ padding: 0 8px; }}
.ln-tab .ln-mini-btn {{ opacity: 0; }}
.ln-tab:hover .ln-mini-btn, .ln-tab.active .ln-mini-btn {{ opacity: 1; }}
.ln-tab.drop-target {{ box-shadow: inset 2px 0 {accent}; }}
.ln-split-drop {{ background: {accent_soft}; border: 2px solid {accent}; border-radius: 6px; }}
.ln-pane {{ background: {bg}; }}
.ln-pane.focused .ln-tabstrip {{ background: {bg_soft}; }}
paned.ln-split > separator {{ background: {border}; min-width: 1px; min-height: 1px; }}

/* 页面顶栏 */
.ln-topbar {{ min-height: 44px; padding: 0 10px 0 14px; }}
.ln-crumb {{ padding: 3px 6px; border-radius: 4px; color: {text2}; background: transparent; border: none; box-shadow: none; }}
.ln-crumb:hover {{ background: {bg_hover}; color: {text}; }}
.ln-crumb.cur {{ color: {text}; }}
.ln-flat {{ background: transparent; border: none; box-shadow: none; color: {text2}; border-radius: 5px; min-height: 28px; min-width: 28px; padding: 0 6px; }}
.ln-flat:hover {{ background: {bg_hover}; color: {text}; }}
.ln-flat:checked, .ln-flat.on {{ background: {bg_active}; color: {text}; }}
.ln-flat.fav {{ color: {fav}; }}
.ln-edited {{ color: {text3}; font-size: {small}px; }}
.ln-banner {{ padding: 6px 12px; }}
.ln-banner.danger {{ background: {danger}; color: white; }}
.ln-banner.warning {{ background: {wsoft}; color: {text}; }}
.ln-banner.info {{ background: {accent_soft}; color: {text}; }}

/* 页面 */
.ln-page {{ background: {bg}; }}
.ln-page-title {{ font-size: 40px; font-weight: 700; color: {text}; background: transparent; font-family: {content_font}; }}
.ln-page-title text {{ background: transparent; }}
.ln-head-action {{ color: {text3}; font-size: 13px; background: transparent; border: none; box-shadow: none; padding: 2px 8px; border-radius: 5px; }}
.ln-head-action:hover {{ background: {bg_hover}; color: {text2}; }}
.ln-cover {{ min-height: 200px; }}
.ln-prop-row {{ min-height: 32px; }}
.ln-prop-name {{ color: {text2}; padding: 0 6px; border-radius: 4px; }}
.ln-prop-name:hover {{ background: {bg_hover}; }}
.ln-prop-value {{ padding: 0 6px; border-radius: 4px; }}
.ln-prop-value:hover {{ background: {bg_hover}; }}

/* 编辑器：正文 {content}px，行高 1.5，标题 30/24/20 字重 650 */
.ln-editor {{ background: {bg}; }}
.ln-block {{ padding: 0; }}
.ln-block.selected {{ background: {accent_soft}; border-radius: 4px; }}
.ln-block.drop-before {{ box-shadow: inset 0 3px {accent}; }}
.ln-block.drop-after {{ box-shadow: inset 0 -3px {accent}; }}
textview.ln-text, textview.ln-text text {{ background: transparent; color: {text}; font-family: {content_font}; font-size: {content}px; caret-color: {text}; }}
textview.ln-text text selection {{ background: {accent_soft}; color: {text}; }}
textview.ln-text.h1, textview.ln-text.h1 text {{ font-size: 30px; font-weight: 650; }}
textview.ln-text.h2, textview.ln-text.h2 text {{ font-size: 24px; font-weight: 650; }}
textview.ln-text.h3, textview.ln-text.h3 text {{ font-size: 20px; font-weight: 650; }}
textview.ln-text.small, textview.ln-text.small text {{ font-size: {content_small}px; }}
textview.ln-text.code, textview.ln-text.code text {{ font-family: {mono}; font-size: 13.5px; }}
textview.ln-text.done, textview.ln-text.done text {{ color: {text3}; }}
textview.ln-text.placeholder-shown text {{ }}
.ln-placeholder {{ color: {text3}; font-family: {content_font}; font-size: {content}px; }}
.ln-handle {{ min-width: 18px; min-height: 24px; padding: 0; color: {text3}; background: transparent; border: none; box-shadow: none; border-radius: 4px; }}
.ln-handle:hover {{ background: {bg_hover}; color: {text2}; }}
.ln-codeblock {{ background: {bg_sunken}; border-radius: 6px; padding: 14px 16px; }}
.ln-codeblock-bar {{ color: {text3}; font-size: 12px; }}
.ln-quote {{ border-left: 3px solid {text}; padding-left: 14px; }}
.ln-callout {{ border-radius: 6px; padding: 14px 16px 14px 12px; background: {bg_sunken}; }}
.ln-hr {{ background: {border_strong}; min-height: 1px; margin: 14px 2px; }}
.ln-table-cell {{ border: 1px solid {border_strong}; padding: 6px 8px; }}
.ln-table-cell.header {{ background: {bg_soft}; }}
.ln-table-cell.header textview text {{ font-weight: 600; }}
.ln-atom {{ border-radius: 6px; }}
.ln-atom:hover {{ background: {bg_hover}; }}
.ln-card {{ border: 1px solid {border}; border-radius: 6px; background: {bg}; }}
.ln-card:hover {{ background: {bg_hover}; }}
.ln-card.selected {{ border-color: {accent}; box-shadow: 0 0 0 1px {accent}; }}
.ln-synced {{ border-radius: 6px; padding: 0 6px; }}
.ln-synced:hover {{ box-shadow: 0 0 0 2px {orange}; }}
.ln-pageref {{ padding: 3px 2px; border-radius: 4px; background: transparent; border: none; box-shadow: none; color: {text}; }}
.ln-pageref:hover {{ background: {bg_hover}; }}
.ln-pageref label {{ text-decoration: underline; }}
.ln-mention {{ color: {text}; border-radius: 3px; padding: 0 2px; }}
.ln-mention.unresolved {{ color: {text3}; }}
.ln-tag {{ border-radius: 999px; padding: 0 7px; background: {accent_soft}; color: {accent}; font-size: {small}px; }}
.ln-caret {{ min-width: 2px; }}
.ln-findbar {{ background: {bg_elev}; border: 1px solid {border}; border-radius: 8px; padding: 4px 6px; box-shadow: 0 3px 12px rgba(0,0,0,.12); }}
.ln-findbar entry {{ min-height: 26px; }}

/* 弹出层：bg-elev、圆角 6、菜单项高 28 */
popover.ln-pop > contents, popover.menu > contents {{ background: {bg_elev}; border-radius: 6px; padding: 4px; }}
.ln-menu-item {{ min-height: 28px; padding: 0 8px; border-radius: 4px; color: {text}; background: transparent; border: none; box-shadow: none; }}
.ln-menu-item:hover, .ln-menu-item.selected {{ background: {bg_hover}; }}
.ln-menu-item.danger {{ color: {danger}; }}
.ln-menu-item .ln-hint {{ color: {text3}; font-size: {small}px; }}
.ln-menu-sep {{ background: {border}; min-height: 1px; margin: 4px 0; }}
.ln-menu-head {{ color: {text3}; font-size: {small}px; padding: 4px 8px 2px 8px; }}
.ln-floating {{ background: {bg_elev}; border-radius: 6px; border: 1px solid {border}; box-shadow: 0 3px 6px rgba(15,15,15,.08), 0 9px 24px rgba(15,15,15,.14); }}
.ln-formatbar {{ background: {bg_elev}; border-radius: 6px; border: 1px solid {border}; padding: 2px; }}
.ln-formatbar button {{ min-height: 28px; min-width: 28px; padding: 0 6px; background: transparent; border: none; box-shadow: none; color: {text}; border-radius: 4px; }}
.ln-formatbar button:hover {{ background: {bg_hover}; }}
.ln-formatbar button.on {{ color: {accent}; }}
.ln-swatch {{ min-width: 22px; min-height: 22px; border-radius: 4px; border: 1px solid {border}; font-weight: 600; }}

/* 对话框、卡片、表单 */
.ln-dialog {{ background: {bg}; }}
.ln-palette {{ background: {bg_elev}; border-radius: 10px; }}
.ln-palette entry {{ min-height: 44px; font-size: 16px; border: none; box-shadow: none; background: transparent; }}
.ln-palette row {{ min-height: 34px; padding: 0 10px; border-radius: 6px; }}
.ln-palette row:selected {{ background: {bg_active}; color: {text}; }}
.ln-key {{ font-family: {mono}; padding: 0 4px; border: 1px solid {border}; border-radius: 4px; font-size: {tiny}px; color: {text2}; }}
.ln-errorbox {{ background: {danger_bg}; color: {danger}; border-radius: 6px; padding: 8px 10px; }}
.ln-okbox {{ background: {ssoft}; color: {success}; border-radius: 6px; padding: 8px 10px; }}
.ln-hintbox {{ background: {bg_sunken}; border-radius: 6px; padding: 8px 10px; }}
.ln-form-label {{ color: {text2}; }}
.ln-settings-nav {{ background: {bg_soft}; border-right: 1px solid {border}; }}
.ln-settings-nav row {{ min-height: 30px; padding: 0 10px; border-radius: 5px; margin: 0 6px; }}
.ln-settings-nav row:selected {{ background: {bg_active}; color: {text}; }}
.ln-settings-group {{ border-bottom: 1px solid {border}; padding: 12px 0; }}
.ln-segmented {{ border: 1px solid {border}; border-radius: 6px; }}
.ln-segmented button {{ border-radius: 0; padding: 2px 10px; min-height: 26px; background: transparent; border: none; box-shadow: none; }}
.ln-segmented button:checked {{ background: {accent_soft}; color: {accent}; }}
menubutton.ln-info-tip > button {{ min-width: 18px; min-height: 18px; padding: 0; margin: 0 2px; border-radius: 9px; color: {text3}; background: transparent; border: none; box-shadow: none; }}
menubutton.ln-info-tip > button:hover {{ color: {accent}; }}
button.suggested-action {{ background: {accent}; color: white; }}
.ln-toast {{ background: alpha({text}, 0.92); color: {bg}; border-radius: 8px; padding: 6px 12px; margin: 12px; }}
.ln-toast.error {{ background: {danger}; color: white; }}
.ln-drop-hint {{ background: {accent_soft}; color: {accent}; border: 2px dashed {accent}; border-radius: 12px; padding: 18px 28px; font-weight: 600; }}
.ln-qr {{ background: white; padding: 8px; border-radius: 6px; }}

/* 数据库 */
.ln-db-viewbar button.view {{ min-height: 28px; padding: 0 8px; border-radius: 4px; color: {text2}; background: transparent; border: none; box-shadow: none; }}
.ln-db-viewbar button.view.active {{ color: {text}; box-shadow: inset 0 -2px {text}; border-radius: 0; }}
.ln-db-head {{ color: {text2}; font-size: {small}px; border-bottom: 1px solid {border}; border-top: 1px solid {border}; }}
.ln-db-cell {{ border-right: 1px solid {border}; border-bottom: 1px solid {border}; padding: 0 8px; min-height: 33px; }}
.ln-db-cell:hover {{ background: {bg_hover}; }}
.ln-db-cell.title label {{ font-weight: 500; }}
.ln-db-card {{ border: 1px solid {border}; border-radius: 6px; background: {bg}; padding: 8px 10px; box-shadow: 0 1px 2px rgba(15,15,15,.06); }}
.ln-db-card:hover {{ background: {bg_soft}; }}
.ln-db-col {{ background: {bg_soft}; border-radius: 6px; padding: 6px; }}
.ln-option {{ border-radius: 3px; padding: 0 6px; font-size: {small}px; }}
.ln-cal-day {{ border-right: 1px solid {border}; border-bottom: 1px solid {border}; min-height: 96px; padding: 4px; }}
.ln-cal-day.other {{ background: {bg_soft}; }}
.ln-cal-day.today label.num {{ background: {danger}; color: white; border-radius: 999px; padding: 0 5px; }}

/* 智能体 */
.ln-agent {{ background: {bg}; border-right: 1px solid {border}; }}
.ln-user-bubble {{ background: {bg_active}; border-radius: 10px; padding: 6px 10px; }}
.ln-tool-card {{ border: 1px solid {border}; border-radius: 8px; padding: 6px 8px; }}
.ln-tool-card.error {{ border-color: {danger}; }}
.ln-composer {{ border: 1px solid {border}; border-radius: 10px; padding: 4px; background: {bg}; }}
.ln-thinking {{ color: {text3}; border-left: 2px solid {border}; padding-left: 8px; }}
.ln-md-quote {{ border-left: 3px solid {border_strong}; padding-left: 10px; }}
.ln-md-code {{ background: {bg_sunken}; border-radius: 6px; padding: 8px 10px; font-family: {mono}; }}
.ln-ref-chip {{ padding: 1px 6px; }}
.ln-ref-chip .ln-mini-btn {{ min-width: 16px; min-height: 16px; }}
.ln-diff-del {{ background: {danger_bg}; text-decoration: line-through; }}
.ln-diff-add {{ background: {ssoft}; }}
button.ln-opt {{ background: transparent; border: 1px solid {border}; box-shadow: none; border-radius: 6px; padding: 4px 8px; }}
button.ln-opt:checked {{ border-color: {accent}; background: {accent_soft}; color: {text}; }}
.ln-plan {{ padding: 2px 8px 6px 8px; }}
.ln-interaction {{ padding: 10px 12px; background: {bg_elev}; }}
textview.ln-agent-input, textview.ln-agent-input text {{ background: transparent; color: {text}; }}
.ln-agent-send {{ min-width: 30px; min-height: 30px; padding: 0; border-radius: 8px; }}
.ln-inline-code {{ font-family: {mono}; background: {code_bg}; color: {code_text}; }}

/* 右侧面板 */
.ln-right {{ background: {bg}; border-left: 1px solid {border}; }}
.ln-right-tabs button {{ min-height: 30px; min-width: 30px; padding: 0; border-radius: 5px; background: transparent; border: none; box-shadow: none; color: {text3}; }}
.ln-right-tabs button:checked {{ background: {bg_active}; color: {text}; }}
.ln-outline-item {{ min-height: 26px; padding: 0 8px; border-radius: 4px; color: {text2}; background: transparent; border: none; box-shadow: none; }}
.ln-outline-item:hover {{ background: {bg_hover}; color: {text}; }}
.ln-outline-item.current {{ color: {accent}; }}
.ln-snippet {{ color: {text2}; font-size: {small}px; }}
.ln-comment-quote {{ border-left: 3px solid {orange}; padding-left: 8px; color: {text2}; }}

/* 白板 / 图谱 / 预览 */
.ln-toolbar {{ background: {bg_elev}; border: 1px solid {border}; border-radius: 8px; padding: 3px; }}
.ln-toolbar button {{ min-width: 32px; min-height: 32px; padding: 0; border-radius: 6px; background: transparent; border: none; box-shadow: none; color: {text2}; }}
.ln-toolbar button:checked {{ background: {accent_soft}; color: {accent}; }}
.ln-canvas {{ background: {bg}; }}
.ln-preview {{ background: {bg_sunken}; }}
.ln-heavy {{ padding: 2px 0; }}
.ln-heavy-tools {{ background: {bg_elev}; border: 1px solid {border}; border-radius: 6px; padding: 1px; margin: 4px; }}
.ln-board {{ border: 1px solid {border}; border-radius: 6px; }}
.ln-board-bar {{ padding: 4px 8px; color: {text2}; border-bottom: 1px solid {border}; }}
* {{ transition: none; }}
.ln-anim {{ transition: {trans}; }}
"#,
        small = (ui - 1.5).round(),
        tiny = (ui - 3.0).round(),
        title = ui + 2.0,
        content_small = 14,
        fav = palette::css("c-yellow"),
        orange = palette::css("c-orange"),
    ));
    // 数据库：选项胶囊（cb-*）、状态圆点（dot-*）、复选框、表格 / 看板 / 日历 / 时间线的细节
    for c in palette::COLOR_NAMES {
        s.push_str(&format!(
            ".ln-option.cb-{c} {{ background: {bg}; color: {text}; }}\n.ln-sdot.dot-{c} {{ background: {fg}; }}\n",
            bg = palette::css(&format!("cb-{c}")),
            fg = palette::css(&format!("c-{c}")),
        ));
    }
    s.push_str(&format!(
        r#"
.ln-option {{ min-height: 20px; }}
.ln-sdot {{ min-width: 7px; min-height: 7px; border-radius: 4px; }}
.ln-cbx {{ min-width: 14px; min-height: 14px; border-radius: 3px; border: 1.5px solid {border_strong}; }}
.ln-cbx.on {{ background: {accent}; border-color: {accent}; color: white; }}
.ln-avatar.ln-avatar-sm {{ min-width: 18px; min-height: 18px; font-size: 10px; }}
.ln-cv {{ min-height: 20px; }}
.ln-db-viewbar button.on {{ color: {accent}; }}
.ln-db-hbtn {{ border-radius: 0; padding: 0 8px; min-height: 32px; color: {text2}; }}
.ln-db-resize:hover {{ background: {accent}; }}
.ln-db-row:hover {{ background: {bg_hover}; }}
.ln-db-cell {{ border-radius: 0; }}
.ln-db-open {{ opacity: 0; min-height: 22px; padding: 0 6px; font-size: {small}px; border: 1px solid {border}; border-radius: 4px; background: {bg}; box-shadow: none; }}
.ln-db-row:hover .ln-db-open {{ opacity: 1; }}
.ln-db-listrow {{ min-height: 34px; padding: 0 6px; border-bottom: 1px solid {border}; }}
.ln-db-listrow:hover {{ background: {bg_hover}; }}
.ln-db-cover {{ background: {bg_sunken}; border-radius: 6px 6px 0 0; }}
.ln-db-event {{ min-height: 20px; padding: 0 4px; border-radius: 3px; background: {bg_elev}; border: 1px solid {border}; box-shadow: none; font-size: {small}px; }}
.ln-db-bar {{ min-height: 26px; padding: 0 8px; border-radius: 5px; background: {accent_soft}; color: {text}; border: 1px solid {accent}; box-shadow: none; }}
.ln-db-now {{ background: {danger}; }}
.ln-db-tick-mon {{ color: {text2}; }}
"#,
        border_strong = css("border-strong"),
        accent = css("accent"),
        text2 = css("text-2"),
        bg_hover = css("bg-hover"),
        small = (sizes().0 - 1.5).round(),
        border = css("border"),
        bg = css("bg"),
        bg_sunken = css("bg-sunken"),
        bg_elev = css("bg-elev"),
        accent_soft = css("accent-soft"),
        text = css("text"),
        danger = css("danger"),
    ));
    s
}
