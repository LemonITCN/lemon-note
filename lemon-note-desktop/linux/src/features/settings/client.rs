//! 客户端设置（§14.7，存核心的 `core.settings`）：外观、窗口与启动、编辑器、快捷键、关于（版本、在线升级、诊断）。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use super::{row, section, spin, switch, tr_or};
use crate::app::commands;
use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{api, icons, palette, rescount, tr};
use crate::trf;
use crate::widgets::{dialogs, util};

fn set(patch: Value) {
    ctx().update_settings(patch);
}

// ---------- 外观 ----------

pub fn page_appearance() -> gtk::Widget {
    let page = util::vbox(0);
    let c = ctx();
    let (sec, body) = section(&tr("settings.appearance"), "");
    let theme = util::Segmented::new(&[("light", &tr("settings.themeLight")), ("dark", &tr("settings.themeDark")), ("system", &tr("settings.themeSystem"))], &c.setting_str("theme", "system"));
    theme.connect_changed(|v| set(json!({"theme": v})));
    body.append(&row(&tr("settings.theme"), "", &theme.widget));

    // 强调色：7 个色块，选中的画一圈外环；点击后保存并重画本页
    let sw = util::hbox(6);
    let cur = c.setting_str("appearance.accent", "blue");
    let swatch = |a: &str| match a {
        "green" => "#2f8a5b",
        "purple" => "#7b5bd6",
        "orange" => "#d9730d",
        "pink" => "#c94f8b",
        "lemon" => "#b59a12",
        "graphite" => "#4a4a48",
        _ => "#2f6fde",
    };
    for a in palette::ACCENTS {
        let b = gtk::Button::new();
        b.add_css_class("ln-flat");
        b.set_tooltip_text(Some(&tr_or(&format!("linux.settings.accents.{a}"), a)));
        let dot = gtk::DrawingArea::new();
        dot.set_content_width(22);
        dot.set_content_height(22);
        let color = palette::parse(swatch(a)).unwrap_or(gdk::RGBA::BLACK);
        let on = a == cur;
        dot.set_draw_func(move |_, cr, w, h| {
            let (cx, cy) = (w as f64 / 2.0, h as f64 / 2.0);
            cr.set_source_rgba(color.red() as f64, color.green() as f64, color.blue() as f64, 1.0);
            cr.arc(cx, cy, 8.0, 0.0, std::f64::consts::TAU);
            let _ = cr.fill();
            if on {
                let t = palette::color("text");
                cr.set_source_rgba(t.red() as f64, t.green() as f64, t.blue() as f64, 1.0);
                cr.set_line_width(2.0);
                cr.arc(cx, cy, 10.0, 0.0, std::f64::consts::TAU);
                let _ = cr.stroke();
            }
        });
        b.set_child(Some(&dot));
        let name = a.to_string();
        b.connect_clicked(move |_| {
            set(json!({"appearance": {"accent": name}}));
            glib::idle_add_local_once(super::refresh);
        });
        sw.append(&b);
    }
    body.append(&row(&tr("settings.accent"), "", &sw));

    let font = util::Segmented::new(&[("default", &tr("page.fontDefault")), ("serif", &tr("page.fontSerif")), ("mono", &tr("page.fontMono"))], &c.setting_str("appearance.font", "default"));
    font.connect_changed(|v| set(json!({"appearance": {"font": v}})));
    body.append(&row(&tr("settings.font"), "", &font.widget));

    let uif = util::entry(&c.setting_str("appearance.ui_font_family", ""), &tr("linux.settings.ui_font_default"));
    uif.set_width_chars(22);
    uif.connect_activate(|e| set(json!({"appearance": {"ui_font_family": e.text().trim()}})));
    let f = gtk::EventControllerFocus::new();
    let uw = uif.downgrade();
    f.connect_leave(move |_| {
        if let Some(e) = uw.upgrade() {
            let v = e.text().trim().to_string();
            if v != ctx().setting_str("appearance.ui_font_family", "") {
                set(json!({"appearance": {"ui_font_family": v}}));
            }
        }
    });
    uif.add_controller(f);
    body.append(&row(&tr("linux.settings.ui_font"), &tr("linux.settings.ui_font_tip"), &uif));

    let density = util::Segmented::new(
        &[("compact", &tr("settings.densityCompact")), ("comfortable", &tr("settings.densityDefault")), ("spacious", &tr("settings.densityComfortable"))],
        &c.setting_str("appearance.density", "comfortable"),
    );
    density.connect_changed(|v| set(json!({"appearance": {"density": v}})));
    body.append(&row(&tr("settings.density"), "", &density.widget));

    let levels = crate::app::theme::ZOOM_LEVELS;
    let opts: Vec<(String, String)> = levels.iter().map(|z| (format!("{z}"), format!("{}%", (z * 100.0).round() as i64))).collect();
    let curz = c.setting_f64("ui.linux_zoom", 1.0);
    let curk = levels.iter().min_by(|a, b| (*a - curz).abs().total_cmp(&(*b - curz).abs())).map(|z| format!("{z}")).unwrap_or_else(|| "1".into());
    let zoom = util::dropdown(&opts, &curk);
    {
        let opts = opts.clone();
        zoom.connect_selected_notify(move |d| {
            let v: f64 = util::dropdown_value(d, &opts).parse().unwrap_or(1.0);
            set(json!({"ui": {"linux_zoom": v}}));
        });
    }
    body.append(&row(&tr("linux.settings.zoom"), "", &zoom));

    let rm = switch(c.setting_bool("appearance.reduce_motion", false), |v| set(json!({"appearance": {"reduce_motion": v}})));
    body.append(&row(&tr("linux.settings.reduce_motion"), &tr("linux.settings.reduce_motion_tip"), &rm));

    let lang = util::Segmented::new(&[("", &tr("settings.themeSystem")), ("zh-CN", "中文"), ("en", "English")], &c.setting_str("lang", ""));
    lang.connect_changed(|v| {
        set(json!({"lang": v}));
        util::toast_info(&tr("linux.settings.restart_to_apply"));
    });
    body.append(&row(&tr("settings.language"), "", &lang.widget));
    page.append(&sec);

    // 窗口与启动
    let (sec, body) = section(&tr("linux.settings.window"), "");
    let tray_ok = crate::app::tray::available();
    let close = util::Segmented::new(&[("quit", &tr("linux.settings.close_quit")), ("tray", &tr("linux.settings.close_tray"))], &c.setting_str("close_action", "quit"));
    close.connect_changed(|v| set(json!({"close_action": v})));
    if !tray_ok {
        close.widget.set_sensitive(false);
    }
    let tip = if tray_ok { String::new() } else { tr("linux.settings.tray_unsupported") };
    body.append(&row(&tr("linux.settings.close_action"), &tip, &close.widget));
    let start = util::Segmented::new(&[("last_tabs", &tr("linux.settings.startup_last")), ("daily", &tr("linux.settings.startup_daily")), ("page", &tr("linux.settings.startup_page"))], &c.setting_str("startup_open", "last_tabs"));
    start.connect_changed(|v| set(json!({"startup_open": v})));
    body.append(&row(&tr("linux.settings.startup"), &tr("linux.settings.startup_tip"), &start.widget));
    let pick = gtk::Button::with_label(&{
        let ws = ctx().active();
        let sp = ctx().setting_str("startup_page", "");
        let pid = sp.strip_prefix(&format!("{ws}:")).unwrap_or("").to_string();
        ctx().page(&pid).map(|p| if p.title.is_empty() { tr("common.untitled") } else { p.title }).unwrap_or_else(|| tr("linux.settings.startup_pick"))
    });
    pick.connect_clicked(|b| {
        let b = b.clone();
        glib::spawn_future_local(async move {
            if let Some(id) = crate::features::obsidian::switcher::pick_page(&tr("linux.settings.startup_pick"), false).await {
                let ws = ctx().active();
                set(json!({"startup_page": format!("{ws}:{id}")}));
                b.set_label(&ctx().page(&id).map(|p| p.title).unwrap_or(id));
            }
        });
    });
    body.append(&row(&tr("linux.settings.startup_page_target"), "", &pick));
    page.append(&sec);
    page.upcast()
}

// ---------- 编辑器 ----------

pub fn page_editor() -> gtk::Widget {
    let page = util::vbox(0);
    let c = ctx();
    let (sec, body) = section(&tr("linux.settings.editor"), "");
    for (k, def) in [("spellcheck", true), ("auto_pair", true), ("smart_lists", true), ("tab_indent", true), ("show_handles", true), ("default_full_width", false)] {
        let key = k.to_string();
        let s = switch(c.setting_bool(&format!("editor.{k}"), def), move |v| set(json!({"editor": {key.clone(): v}})));
        body.append(&row(&tr(&format!("linux.settings.editor_{k}")), &tr(&format!("linux.settings.editor_{k}_tip")), &s));
    }
    page.append(&sec);
    page.upcast()
}

// ---------- 快捷键（§13.5） ----------

/// 组合键 → 契约写法（`Mod+Shift+P`）；只有修饰键时返回 None。
fn accel_text(key: gdk::Key, state: gdk::ModifierType) -> Option<String> {
    let name = key.name()?.to_string();
    if matches!(
        name.as_str(),
        "Control_L" | "Control_R" | "Shift_L" | "Shift_R" | "Alt_L" | "Alt_R" | "Super_L" | "Super_R" | "Meta_L" | "Meta_R" | "ISO_Level3_Shift" | "Caps_Lock"
    ) {
        return None;
    }
    let mut parts = Vec::new();
    if state.contains(gdk::ModifierType::CONTROL_MASK) {
        parts.push("Mod".to_string());
    }
    if state.contains(gdk::ModifierType::SHIFT_MASK) {
        parts.push("Shift".to_string());
    }
    if state.contains(gdk::ModifierType::ALT_MASK) {
        parts.push("Alt".to_string());
    }
    if state.contains(gdk::ModifierType::SUPER_MASK) {
        parts.push("Super".to_string());
    }
    // 字母统一按小写键名（Shift 已单独记下）
    let k = key.to_lower().name().map(|n| n.to_string()).unwrap_or(name);
    let k = match k.as_str() {
        "backslash" => "\\".to_string(),
        "comma" => ",".to_string(),
        "period" => ".".to_string(),
        "slash" => "/".to_string(),
        "equal" => "=".to_string(),
        "minus" => "minus".to_string(),
        "Return" => "Enter".to_string(),
        s if s.chars().count() == 1 => s.to_uppercase(),
        s => s.to_string(),
    };
    parts.push(k);
    Some(parts.join("+"))
}

fn norm(k: &str) -> String {
    commands::to_accel(k).unwrap_or_default().to_lowercase()
}

pub fn page_shortcuts() -> gtk::Widget {
    let page = util::vbox(8);
    let search = gtk::SearchEntry::new();
    search.set_placeholder_text(Some(&tr("common.search")));
    page.append(&search);
    let list = util::vbox(0);
    page.append(&list);
    let render: Rc<dyn Fn()> = {
        let list = list.clone();
        let search = search.clone();
        Rc::new(move || {
            util::clear_box(&list);
            let q = search.text().to_lowercase();
            let mut cmds = commands::list();
            cmds.sort_by(|a, b| a.category.cmp(&b.category));
            let mut cat = String::new();
            for c in cmds {
                if !q.is_empty() && !c.name.to_lowercase().contains(&q) && !c.id.contains(&q) {
                    continue;
                }
                if c.category != cat {
                    cat = c.category.clone();
                    let h = gtk::Label::new(Some(&tr_or(&format!("linux.settings.cmd_cat.{cat}"), &cat)));
                    h.add_css_class("ln-section-title");
                    h.set_xalign(0.0);
                    h.set_margin_top(12);
                    list.append(&h);
                }
                let r = util::hbox(8);
                r.set_margin_top(2);
                r.set_margin_bottom(2);
                let l = gtk::Label::new(Some(&c.name));
                l.set_xalign(0.0);
                l.set_hexpand(true);
                util::ellipsize(&l);
                r.append(&l);
                let keys = commands::keys_of(&c.id);
                let custom = !ctx().setting(&format!("shortcuts.{}", c.id)).is_null();
                if keys.is_empty() {
                    let n = util::muted(&tr("linux.settings.no_shortcut"));
                    n.add_css_class("ln-small");
                    r.append(&n);
                }
                for k in &keys {
                    let kl = gtk::Label::new(Some(&commands::display_keys(k)));
                    kl.add_css_class("ln-key");
                    r.append(&kl);
                }
                let edit = util::icon_button("edit", &tr("linux.settings.record_shortcut"));
                {
                    let id = c.id.clone();
                    let name = c.name.clone();
                    edit.connect_clicked(move |_| record(&id, &name));
                }
                r.append(&edit);
                let clear = util::icon_button("close", &tr("linux.settings.clear_shortcut"));
                {
                    let id = c.id.clone();
                    clear.connect_clicked(move |_| {
                        set(json!({"shortcuts": {id.clone(): []}}));
                        commands::reapply();
                        super::refresh();
                    });
                }
                clear.set_sensitive(!keys.is_empty());
                r.append(&clear);
                let reset = util::icon_button("undo", &tr("linux.settings.reset_shortcut"));
                {
                    let id = c.id.clone();
                    reset.connect_clicked(move |_| {
                        set(json!({"shortcuts": {id.clone(): Value::Null}}));
                        commands::reapply();
                        super::refresh();
                    });
                }
                reset.set_sensitive(custom);
                r.append(&reset);
                list.append(&r);
            }
        })
    };
    {
        let render = render.clone();
        search.connect_search_changed(move |_| render());
    }
    render();
    page.upcast()
}

/// 录入新组合键：按下组合键 → 冲突检测 → 保存。
fn record(id: &str, name: &str) {
    let id = id.to_string();
    let name = name.to_string();
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(super::window().as_ref(), &tr("linux.settings.record_shortcut"), 420);
        d.content.append(&util::label(&name));
        let shown = gtk::Label::new(Some(&tr("linux.settings.press_keys")));
        shown.add_css_class("ln-key");
        shown.set_margin_top(10);
        shown.set_margin_bottom(10);
        d.content.append(&shown);
        let warn = util::message_box("error", "");
        warn.set_visible(false);
        d.content.append(&warn);
        let captured: Rc<RefCell<Option<String>>> = Rc::new(RefCell::new(None));
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr("common.save"), "ok", "primary");
        ok.set_sensitive(false);
        let key = gtk::EventControllerKey::new();
        key.set_propagation_phase(gtk::PropagationPhase::Capture);
        {
            let captured = captured.clone();
            let shown = shown.clone();
            let warn = warn.clone();
            let ok = ok.clone();
            let id = id.clone();
            key.connect_key_pressed(move |_, k, _, state| {
                if k == gdk::Key::Escape {
                    return glib::Propagation::Proceed;
                }
                let Some(t) = accel_text(k, state) else { return glib::Propagation::Stop };
                shown.set_text(&commands::display_keys(&t));
                // 冲突检测：别的命令已经用了同一个组合键
                let n = norm(&t);
                let other = commands::list().into_iter().find(|c| c.id != id && commands::keys_of(&c.id).iter().any(|x| norm(x) == n));
                match other {
                    Some(o) => {
                        warn.set_text(&trf!("linux.settings.shortcut_conflict", name = o.name));
                        warn.set_visible(true);
                    }
                    None => warn.set_visible(false),
                }
                captured.replace(Some(t));
                ok.set_sensitive(true);
                glib::Propagation::Stop
            });
        }
        d.window.add_controller(key);
        let r = d.run().await;
        d.close();
        if r.as_deref() != Some("ok") {
            return;
        }
        let Some(t) = captured.borrow().clone() else { return };
        // 有冲突时把对方的这个组合键去掉（与 Obsidian 一致：后设的覆盖）
        let n = norm(&t);
        for c in commands::list() {
            if c.id == id {
                continue;
            }
            let keys = commands::keys_of(&c.id);
            if keys.iter().any(|x| norm(x) == n) {
                let rest: Vec<String> = keys.into_iter().filter(|x| norm(x) != n).collect();
                set(json!({"shortcuts": {c.id.clone(): rest}}));
            }
        }
        set(json!({"shortcuts": {id.clone(): [t]}}));
        commands::reapply();
        super::refresh();
    });
}

// ---------- 关于（版本、在线升级、诊断） ----------

pub fn page_about() -> gtk::Widget {
    let page = util::vbox(0);
    let hello = ctx().hello.borrow().clone();
    let head = util::hbox(14);
    let logo = gtk::DrawingArea::new();
    logo.set_content_width(56);
    logo.set_content_height(56);
    logo.set_draw_func(|_, cr, w, _| icons::draw_brand(cr, w as f64));
    head.append(&logo);
    let col = util::vbox(2);
    let t = gtk::Label::new(Some(&tr_or("desktop.app_name", "Lemon Note")));
    t.add_css_class("ln-title");
    t.set_xalign(0.0);
    col.append(&t);
    let v = util::muted(&format!("{} {} · core {}", tr("settings.version"), crate::app::VERSION, api::s(&hello, "version")));
    v.set_selectable(true);
    col.append(&v);
    head.append(&col);
    head.set_margin_bottom(12);
    page.append(&head);

    let (sec, body) = section(&tr("linux.settings.update"), "");
    let auto = switch(ctx().setting_bool("check_update", true), |v| set(json!({"check_update": v})));
    body.append(&row(&tr("linux.settings.check_update"), &tr("linux.settings.check_update_tip"), &auto));
    body.append(&crate::app::update::section());
    page.append(&sec);

    let (sec, body) = section(&tr("linux.settings.diagnostics"), &tr("linux.settings.diagnostics_tip"));
    let grid = gtk::Grid::new();
    grid.set_column_spacing(24);
    grid.set_row_spacing(4);
    body.append(&grid);
    let fill: Rc<dyn Fn()> = {
        let grid = grid.clone();
        Rc::new(move || {
            while let Some(c) = grid.first_child() {
                grid.remove(&c);
            }
            let mut rows: Vec<(String, String)> = vec![
                (tr("linux.settings.mem_rss"), util::format_bytes(rescount::rss_bytes() as f64)),
                (tr("linux.settings.mem_private"), util::format_bytes(rescount::private_bytes() as f64)),
                (tr("linux.settings.bitmap_cache"), util::format_bytes(crate::widgets::image::cached_bytes() as f64)),
            ];
            for (k, n) in rescount::snapshot() {
                rows.push((tr_or(&format!("linux.settings.res.{k}"), &k), n.to_string()));
            }
            for (i, (k, v)) in rows.iter().enumerate() {
                let l = util::label(k);
                l.add_css_class("ln-form-label");
                grid.attach(&l, 0, i as i32, 1, 1);
                let vl = util::label(v);
                vl.add_css_class("ln-mono");
                vl.set_selectable(true);
                grid.attach(&vl, 1, i as i32, 1, 1);
            }
        })
    };
    fill();
    let btns = util::hbox(8);
    let refresh = gtk::Button::with_label(&tr("linux.settings.refresh"));
    {
        let fill = fill.clone();
        refresh.connect_clicked(move |_| fill());
    }
    btns.append(&refresh);
    let trim = gtk::Button::with_label(&tr("linux.settings.trim_memory"));
    {
        let fill = fill.clone();
        trim.connect_clicked(move |_| {
            rescount::trim_heap();
            let fill = fill.clone();
            glib::spawn_future_local(async move {
                let _ = call("core.trim_memory", json!({})).await;
                fill();
            });
        });
    }
    btns.append(&trim);
    body.append(&btns);
    let dd = api::s(&hello, "data_dir").to_string();
    if !dd.is_empty() {
        body.append(&row(&tr("linux.settings.data_dir"), "", &{
            let l = util::label(&dd);
            l.add_css_class("ln-mono");
            l.set_selectable(true);
            util::ellipsize(&l);
            l
        }));
    }
    page.append(&sec);

    let (sec, body) = section(&tr("linux.settings.logs"), "");
    let (sw, tv) = util::text_area("", true, 14);
    tv.set_editable(false);
    tv.set_wrap_mode(gtk::WrapMode::Char);
    body.append(&sw);
    let load: Rc<dyn Fn()> = {
        let tv = tv.clone();
        let gen = super::generation();
        Rc::new(move || {
            let tv = tv.clone();
            glib::spawn_future_local(async move {
                let r = call("core.logs", json!({"tail": 300})).await;
                if !super::alive(gen) {
                    return;
                }
                let text = match r {
                    Ok(v) => api::arr(&v, "lines")
                        .iter()
                        .map(|l| format!("{}  {:5}  {}", util::format_time(api::i(l, "at")), api::s(l, "level"), api::s(l, "text")))
                        .collect::<Vec<_>>()
                        .join("\n"),
                    Err(e) => e.text(),
                };
                tv.buffer().set_text(&text);
            });
        })
    };
    load();
    let lb = util::hbox(8);
    let reload = gtk::Button::with_label(&tr("linux.settings.refresh"));
    {
        let load = load.clone();
        reload.connect_clicked(move |_| load());
    }
    lb.append(&reload);
    let copy = gtk::Button::with_label(&tr("common.copy"));
    {
        let tv = tv.clone();
        copy.connect_clicked(move |_| {
            util::copy_text(&util::text_of(&tv));
            util::toast_info(&tr("common.copied"));
        });
    }
    lb.append(&copy);
    body.append(&lb);
    page.append(&sec);
    let _ = spin;
    page.upcast()
}
