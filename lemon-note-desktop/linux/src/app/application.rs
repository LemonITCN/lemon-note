//! GApplication（单实例，经 D-Bus 把第二次启动的参数交给已运行的实例）与启动流程：
//! 拉起核心 → `core.hello` 握手（带字体度量）→ 取文案、图标、颜色表 → 建主窗口 → 打开当前工作区。
//! 核心意外退出时显示提示并可重启（docs/desktop.md §3.1，照 Lemi）。

use std::path::PathBuf;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gio, glib};
use serde_json::{json, Value};

use super::{theme, MainWindow, APP_ID, VERSION};
use crate::core::api;
use crate::core::ctx::{ctx, Topic};
use crate::core::rpc::{call, rpc, StartOptions};
use crate::core::{icons, metrics, palette, strings, tr};
use crate::widgets::util;

#[derive(Clone, Debug, Default)]
pub struct Options {
    /// `--selftest-ui <输出目录>`
    pub selftest: Option<PathBuf>,
    /// 自测用的测试仓库（`--vault <目录>`）
    pub vault: Option<PathBuf>,
    pub files: Vec<String>,
}

/// 客户端数据目录（§3.3）：`$XDG_DATA_HOME/lemon-note-desktop`。
pub fn data_dir() -> PathBuf {
    if let Some(d) = std::env::var_os("LEMON_NOTE_DESKTOP_DATA") {
        return PathBuf::from(d);
    }
    glib::user_data_dir().join("lemon-note-desktop")
}

fn os_version() -> String {
    let pretty = std::fs::read_to_string("/etc/os-release")
        .ok()
        .and_then(|s| s.lines().find(|l| l.starts_with("PRETTY_NAME=")).map(|l| l.trim_start_matches("PRETTY_NAME=").trim_matches('"').to_string()))
        .unwrap_or_else(|| "Linux".into());
    let mut uts: libc::utsname = unsafe { std::mem::zeroed() };
    let kernel = if unsafe { libc::uname(&mut uts) } == 0 {
        let c = unsafe { std::ffi::CStr::from_ptr(uts.release.as_ptr()) };
        c.to_string_lossy().to_string()
    } else {
        String::new()
    };
    format!("{pretty}; {kernel}; GTK {}.{}.{}", gtk::major_version(), gtk::minor_version(), gtk::micro_version())
}

/// 安装方式（在线升级据此选包，§16）：打包脚本在程序旁边放一个 `install-kind` 文件（deb / rpm / tarball），
/// 在 AppImage 里运行（运行时设了 `APPIMAGE` 与 `APPDIR`，程序在 `APPDIR` 下）时报告 appimage。
/// 开发运行时没有这个文件，不报告（不能在线升级）。
pub fn install_kind() -> Option<String> {
    let exe = std::env::current_exe().ok()?;
    if let (Some(img), Some(dir)) = (std::env::var_os("APPIMAGE"), std::env::var_os("APPDIR")) {
        let dir = std::fs::canonicalize(&dir).unwrap_or_else(|_| dir.into());
        if !img.is_empty() && exe.starts_with(&dir) {
            return Some("appimage".into());
        }
    }
    let k = std::fs::read_to_string(exe.parent()?.join("install-kind")).ok()?;
    let k = k.trim().to_string();
    matches!(k.as_str(), "deb" | "rpm" | "tarball").then_some(k)
}

pub fn run(opts: Options) -> glib::ExitCode {
    glib::set_prgname(Some(APP_ID));
    glib::set_application_name("Lemon Note");
    let mut flags = gio::ApplicationFlags::HANDLES_OPEN;
    if opts.selftest.is_some() {
        flags |= gio::ApplicationFlags::NON_UNIQUE;
    }
    let app = gtk::Application::builder().application_id(APP_ID).flags(flags).build();
    app.connect_startup(|_| {
        theme::init();
        theme::reload_css();
        if let (Some(display), Ok(exe)) = (gtk::gdk::Display::default(), std::env::current_exe()) {
            if let Some(dir) = exe.parent() {
                let icons = dir.join("share/icons");
                if icons.is_dir() {
                    gtk::IconTheme::for_display(&display).add_search_path(icons);
                }
            }
        }
        gtk::Window::set_default_icon_name(APP_ID);
    });
    {
        let opts = opts.clone();
        app.connect_activate(move |app| activate(app, &opts));
    }
    {
        let opts = opts.clone();
        app.connect_open(move |app, files, _| {
            activate(app, &opts);
            let paths: Vec<PathBuf> = files.iter().filter_map(|f| f.path()).collect();
            for p in paths {
                open_path(p);
            }
        });
    }
    app.connect_shutdown(|_| {
        rpc().shutdown_blocking();
        // 在线程局部变量销毁之前释放主窗口（各视图的 Drop 还要用到全局状态）
        if let Some(m) = super::main() {
            m.workbench.clear();
        }
        super::set_main(None);
    });
    let mut args = vec![std::env::args().next().unwrap_or_else(|| "LemonNote".into())];
    args.extend(opts.files.iter().cloned());
    app.run_with_args(&args)
}

fn activate(app: &gtk::Application, opts: &Options) {
    if let Some(m) = super::main() {
        m.window.set_visible(true);
        m.window.present();
        return;
    }
    if app.windows().iter().any(|w| w.widget_name() == "ln-boot") {
        return;
    }
    let splash = gtk::ApplicationWindow::new(app);
    splash.set_widget_name("ln-boot");
    splash.set_title(Some("Lemon Note"));
    splash.set_default_size(420, 260);
    splash.add_css_class("ln-window");
    let bx = util::vbox(12);
    bx.set_valign(gtk::Align::Center);
    bx.set_halign(gtk::Align::Center);
    let sp = util::spinner();
    sp.set_size_request(32, 32);
    bx.append(&sp);
    splash.set_child(Some(&bx));
    if opts.selftest.is_none() {
        splash.present();
    }
    let app = app.clone();
    let opts = opts.clone();
    glib::spawn_future_local(async move {
        let data = match &opts.selftest {
            Some(_) => {
                let d = std::env::temp_dir().join(format!("lemon-note-selftest-{}", std::process::id()));
                let _ = std::fs::remove_dir_all(&d);
                let _ = std::fs::create_dir_all(&d);
                d
            }
            None => data_dir(),
        };
        match boot(Some(data.clone())).await {
            Ok(()) => {
                let main = MainWindow::new(&app);
                super::set_main(Some(main.clone()));
                wire_events(&main);
                splash.destroy();
                if let Some(out) = opts.selftest.clone() {
                    super::selftest::run(main, out, data, opts.vault.clone()).await;
                } else {
                    main.window.present();
                    main.after_present().await;
                }
            }
            Err(e) => {
                if let Some(out) = opts.selftest.clone() {
                    super::selftest::fail(&out, &e);
                    app.quit();
                    return;
                }
                show_boot_error(&splash, &bx, &e, &app, &opts);
            }
        }
    });
}

/// 启动失败：显示原因、核心的最后几行输出，可重试。
fn show_boot_error(win: &gtk::ApplicationWindow, bx: &gtk::Box, err: &str, app: &gtk::Application, opts: &Options) {
    util::clear_box(bx);
    let title = util::heading(&tr("linux.core.start_failed"));
    title.set_halign(gtk::Align::Center);
    bx.append(&title);
    let msg = if err == "lemon-note-core" { tr("linux.core.not_found") } else { err.to_string() };
    let l = gtk::Label::new(Some(&msg));
    l.set_wrap(true);
    l.set_max_width_chars(60);
    l.set_selectable(true);
    bx.append(&l);
    let tail = rpc().stderr_tail();
    if !tail.is_empty() {
        let exp = gtk::Expander::new(Some(&tr("linux.core.details")));
        let (sw, tv) = util::text_area(&tail, true, 8);
        tv.set_editable(false);
        exp.set_child(Some(&sw));
        bx.append(&exp);
    }
    let row = util::hbox(8);
    row.set_halign(gtk::Align::Center);
    let quit = gtk::Button::with_label(&tr("linux.menu.quit"));
    let retry = util::primary(&tr("desktop.core.restart"));
    row.append(&quit);
    row.append(&retry);
    bx.append(&row);
    {
        let app = app.clone();
        quit.connect_clicked(move |_| app.quit());
    }
    {
        let win = win.clone();
        let app = app.clone();
        let opts = opts.clone();
        retry.connect_clicked(move |_| {
            win.destroy();
            activate(&app, &opts);
        });
    }
    win.present();
}

thread_local! {
    static BOOT_DATA: std::cell::RefCell<Option<PathBuf>> = const { std::cell::RefCell::new(None) };
}

/// 拉起核心并完成握手；成功后文案、图标、颜色表、设置、工作区列表都已就绪。
pub async fn boot(data: Option<PathBuf>) -> Result<(), String> {
    BOOT_DATA.with(|d| *d.borrow_mut() = data.clone());
    let lang = strings::system_lang();
    let fatal: Rc<std::cell::RefCell<Option<String>>> = Rc::new(std::cell::RefCell::new(None));
    let fatal_sub = {
        let f = fatal.clone();
        rpc().on("core.fatal", move |p| {
            let code = p.get("code").and_then(Value::as_str).unwrap_or("");
            let msg = p.get("message").and_then(Value::as_str).unwrap_or("");
            f.replace(Some(if code == "locked" { format!("{}\n{msg}", tr("linux.core.locked")) } else { format!("{msg} ({code})") }));
        })
    };
    rpc().start(&StartOptions { data_dir: data, lang: lang.clone() })?;
    let m = metrics::measure();
    let mut hello_p = json!({"ui": "linux", "ui_version": VERSION, "os_version": os_version(), "lang": lang, "theme": theme::theme_name(), "metrics": m});
    if let Some(k) = install_kind() {
        hello_p["install_kind"] = json!(k);
    }
    let hello = call("core.hello", hello_p).await;
    rpc().off(fatal_sub);
    let hello = hello.map_err(|e| {
        if let Some(f) = fatal.borrow().clone() {
            return f;
        }
        if e.message.is_empty() {
            e.code.clone()
        } else {
            format!("{} ({})", e.message, e.code)
        }
    })?;
    let c = ctx();
    c.hello.replace(hello.clone());
    let settings = hello.get("settings").cloned().unwrap_or_else(|| json!({}));
    c.set_settings_local(settings.clone());
    apply_appearance(&settings, false);
    // 握手时报的是系统的深浅色，客户端设置可能另选了主题或强调色：让核心记下实际生效的（不带 theme 的请求按它出）
    let _ = call("core.set_theme", json!({"theme": theme::theme_name(), "accent": palette::accent_name(), "metrics": metrics::measure()})).await;
    c.set_workspaces(hello.get("workspaces").unwrap_or(&Value::Null));
    let lang = strings::lang_override().or_else(|| hello.get("lang").and_then(Value::as_str).filter(|s| !s.is_empty()).map(String::from)).unwrap_or(lang);
    let (_, fs) = rpc().call_with_id("core.strings", json!({"lang": lang}));
    let (_, fi) = rpc().call_with_id("core.icons", json!({}));
    let (_, fp) = rpc().call_with_id("core.palette", json!({"theme": theme::theme_name(), "accent": palette::accent_name()}));
    let (s, i, p) = (fs.await, fi.await, fp.await);
    strings::load(&s.map_err(|e| e.text())?);
    match i {
        Ok(v) => icons::load(&v),
        Err(e) => eprintln!("lemon-note: core.icons 不可用：{} ({})", e.text(), e.code),
    }
    match p {
        Ok(v) => palette::load(&v),
        Err(e) => eprintln!("lemon-note: core.palette 不可用：{} ({})", e.text(), e.code),
    }
    theme::reload_css();
    // 之后的深浅色变化（手动切换或跟随系统）一律先通知核心、取新调色板，再重绘
    theme::set_theme_hook(notify_core_theme);
    let _ = c.reload_workspaces().await;
    let active = api::s(&hello, "active_ws").to_string();
    let active = if !active.is_empty() && c.workspace(&active).is_some() { active } else { c.workspaces().first().map(|w| w.id.clone()).unwrap_or_default() };
    c.set_active_local(&active);
    Ok(())
}

/// 客户端设置里的外观（§14.7）：主题、强调色、界面密度、正文字体、缩放、减少动态效果。
/// 变化后告诉核心新的主题与字体度量，并重新取颜色表。
pub fn apply_appearance(settings: &Value, notify_core: bool) {
    let ap = settings.get("appearance").cloned().unwrap_or(Value::Null);
    let get = |k: &str| ap.get(k).or_else(|| settings.get(k)).cloned().unwrap_or(Value::Null);
    let mode = settings.get("theme").and_then(Value::as_str).unwrap_or("system").to_string();
    let accent = get("accent").as_str().unwrap_or("blue").to_string();
    let density = get("density").as_str().unwrap_or("comfortable").to_string();
    let font = get("font").as_str().unwrap_or("default").to_string();
    let ui_font = get("ui_font_family").as_str().unwrap_or("").to_string();
    let zoom = settings.get("ui").and_then(|u| u.get("linux_zoom")).and_then(Value::as_f64).filter(|z| *z > 0.0).unwrap_or(1.0);
    let reduce = get("reduce_motion").as_bool().unwrap_or(false);
    let before = (theme::theme_name(), theme::zoom(), palette::accent_name());
    palette::set_accent(&accent);
    theme::set_reduce_motion(reduce);
    theme::apply_mode(&mode);
    theme::set_zoom(zoom);
    theme::set_density(&density);
    theme::set_fonts(&font, &ui_font);
    // 深浅色变化已由 apply_mode 经钩子通知核心；这里只补强调色与缩放的变化
    if notify_core && before.0 == theme::theme_name() && (before.1, before.2) != (theme::zoom(), palette::accent_name()) {
        notify_core_theme();
    }
}

thread_local! {
    static THEME_GEN: std::cell::Cell<u64> = const { std::cell::Cell::new(0) };
}

/// 主题、强调色或字体度量变了：`core.set_theme`，再刷新颜色表，最后才重载样式、通知各视图按新主题重画
/// （跟随系统切换深浅色也走这里，见 theme::set_theme_hook）。
pub fn notify_core_theme() {
    let m = metrics::measure();
    let theme = theme::theme_name();
    let accent = palette::accent_name();
    let gen = THEME_GEN.with(|g| {
        g.set(g.get() + 1);
        g.get()
    });
    glib::spawn_future_local(async move {
        let _ = call("core.set_theme", json!({"theme": theme, "accent": accent, "metrics": m})).await;
        let p = call("core.palette", json!({"theme": theme, "accent": accent})).await;
        // 连续切换（深 → 浅 → 深）时只认最后一次，晚到的旧结果不覆盖
        if THEME_GEN.with(|g| g.get()) != gen {
            return;
        }
        match p {
            Ok(p) => palette::load(&p),
            Err(e) => eprintln!("lemon-note: core.palette 失败：{} ({})", e.text(), e.code),
        }
        theme::reload_css();
        theme::palette_changed();
        ctx().notify(Topic::Settings);
    });
}

/// 核心事件 → 全局状态与各界面。
fn wire_events(main: &Rc<MainWindow>) {
    let r = rpc();
    r.on("ws.state", |p| {
        ctx().apply_ws_state(p);
        let ws = api::s(p, "ws").to_string();
        if api::s(p, "state") == "error" && ws == ctx().active() {
            let e = p.get("error").map(|e| if e.is_string() { e.as_str().unwrap_or("").to_string() } else { api::s(e, "message").to_string() }).unwrap_or_default();
            if !e.is_empty() {
                util::toast_error(&e);
            }
        }
    });
    // 服务器连接状态：当前工作区变成需要登录（设备令牌失效、被管理员注销）时弹一次登录
    r.on("server.state", |p| {
        let changed = ctx().apply_server_state(p);
        let ws = api::s(p, "ws").to_string();
        if changed && api::s(p, "state") == "auth_required" && ws == ctx().active() {
            crate::features::workspace::prompt_login(&ws);
        }
    });
    r.on("ws.event", |p| {
        let ws = api::s(p, "ws").to_string();
        let msg = p.get("msg").cloned().unwrap_or(Value::Null);
        crate::features::agent::on_ws_event(&ws, &msg);
        ctx().dispatch_msg(&ws, &msg);
    });
    r.on("ws.task", |p| {
        crate::features::workspace::on_task(p);
    });
    r.on("ws.external_change", |p| {
        let ws = api::s(p, "ws").to_string();
        if ws != ctx().active() {
            return;
        }
        let pages: Vec<String> = api::arr(p, "pages").iter().filter_map(|x| x.as_str().map(String::from)).collect();
        if let Some(m) = super::main() {
            m.workbench.external_change(&pages);
        }
    });
    r.on("sync.state", |p| {
        ctx().apply_sync_state(p);
        super::tray::refresh();
    });
    r.on("core.fatal", |p| {
        let code = p.get("code").and_then(Value::as_str).unwrap_or("");
        let msg = if code == "locked" { tr("linux.core.locked") } else { p.get("message").and_then(Value::as_str).unwrap_or(code).to_string() };
        util::toast_error(&msg);
    });
    let w = Rc::downgrade(main);
    r.on_exit(move |code, tail| {
        if let Some(m) = w.upgrade() {
            m.show_core_exited(code, tail);
        }
    });
    let w = Rc::downgrade(main);
    ctx().on(Topic::Settings, move || {
        if let Some(m) = w.upgrade() {
            m.on_settings_changed();
        }
    });
}

/// 重启核心（崩溃后）：重新握手，重新打开当前工作区。
pub async fn restart_core() -> Result<(), String> {
    let data = BOOT_DATA.with(|d| d.borrow().clone()).unwrap_or_else(data_dir);
    boot(Some(data)).await?;
    let c = ctx();
    let active = c.active();
    if !active.is_empty() {
        c.activate(&active).await.map_err(|e| e.text())?;
    }
    c.notify(Topic::Workspaces);
    Ok(())
}

/// 命令行、第二个实例或「打开方式」交来的路径：文件夹当作仓库打开；.md 文件打开它所在的仓库。
pub fn open_path(p: PathBuf) {
    let dir = if p.is_dir() { p } else { p.parent().map(|x| x.to_path_buf()).unwrap_or(p) };
    crate::features::workspace::open_vault_path(dir, false);
}
