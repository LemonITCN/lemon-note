//! 我的账号、智能体、安全、访问令牌、空间（同网页版 AccountSection / AgentSection / SecuritySection /
//! TokensSection / SpacesSection）。接口照搬网页版，工作区 id 取当前工作区。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Value};

use super::{code_row, row, section, ws};
use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{api, tr};
use crate::trf;
use crate::widgets::{dialogs, util};

fn me() -> Value {
    ctx().me()
}

// ---------- 我的账号 ----------

pub fn page_account() -> gtk::Widget {
    let page = util::vbox(0);
    let u = me();
    let (sec, body) = section(&tr("settings.profile"), "");
    let g = util::FormGrid::new();
    let uname = util::entry(api::s(&u, "username"), "");
    uname.set_sensitive(false);
    g.add(&tr("setup.username"), "", &uname);
    let name = util::entry(api::s(&u, "display_name"), "");
    g.add(&tr("setup.displayName"), "", &name);
    let email = util::entry(api::s(&u, "email"), "");
    g.add("Email", "", &email);
    let locale = api::s(&u, "locale").to_string();
    let lang = util::Segmented::new(&[("zh-CN", "中文"), ("en", "English")], if locale.is_empty() { "zh-CN" } else { &locale });
    g.add(&tr("settings.language"), &tr("linux.settings.account_lang_tip"), &lang.widget);
    body.append(&g.grid);
    let save = util::primary(&tr("common.save"));
    save.set_halign(gtk::Align::Start);
    {
        let (name, email, lang) = (name.clone(), email.clone(), lang.clone());
        save.connect_clicked(move |b| {
            b.set_sensitive(false);
            let b = b.clone();
            let body = json!({"display_name": name.text().trim(), "email": email.text().trim(), "locale": lang.value()});
            glib::spawn_future_local(async move {
                match api::patch(&ws(), "/api/me", body).await {
                    Ok(_) => {
                        let _ = ctx().load_me().await;
                        util::toast_ok(&tr("common.saved"));
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
                b.set_sensitive(true);
            });
        });
    }
    body.append(&save);
    page.append(&sec);

    if !super::is_vault() {
        let (sec, body) = section(&tr("settings.changePassword"), "");
        let g = util::FormGrid::new();
        let old = util::password_entry("");
        let n1 = util::password_entry("");
        let n2 = util::password_entry("");
        g.add(&tr("settings.oldPassword"), "", &old);
        g.add(&tr("settings.newPassword"), "", &n1);
        g.add(&tr("setup.password2"), "", &n2);
        body.append(&g.grid);
        let b = gtk::Button::with_label(&tr("settings.changePassword"));
        b.set_halign(gtk::Align::Start);
        b.connect_clicked(move |_| {
            if n1.text() != n2.text() {
                util::toast_error(&tr("setup.mismatch"));
                return;
            }
            if old.text().is_empty() || n1.text().is_empty() {
                return;
            }
            let body = json!({"old_password": old.text().to_string(), "new_password": n1.text().to_string()});
            let (old, n1, n2) = (old.clone(), n1.clone(), n2.clone());
            glib::spawn_future_local(async move {
                match api::post(&ws(), "/api/me/password", body).await {
                    Ok(_) => {
                        old.set_text("");
                        n1.set_text("");
                        n2.set_text("");
                        util::toast_ok(&tr("common.saved"));
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
        body.append(&b);
        page.append(&sec);
    }
    page.upcast()
}

// ---------- 智能体 ----------

pub fn page_agent() -> gtk::Widget {
    let page = util::vbox(0);
    let (sec, body) = section(&tr("settings.agentInstructions"), &tr("settings.agentInstructionsTip"));
    let (sw, tv) = util::text_area("", false, 8);
    tv.buffer().set_text("");
    let ph = util::muted(&tr("settings.agentInstructionsPh"));
    ph.add_css_class("ln-small");
    body.append(&sw);
    body.append(&ph);
    let save = util::primary(&tr("common.save"));
    save.set_halign(gtk::Align::Start);
    {
        let tv = tv.clone();
        save.connect_clicked(move |_| {
            let text = util::text_of(&tv);
            glib::spawn_future_local(async move {
                match api::put(&ws(), "/api/agent/instructions", json!({"instructions": text})).await {
                    Ok(_) => util::toast_ok(&tr("common.saved")),
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
    }
    body.append(&save);
    page.append(&sec);
    let gen = super::generation();
    glib::spawn_future_local(async move {
        if let Ok(r) = api::get(&ws(), "/api/agent/instructions").await {
            if super::alive(gen) {
                tv.buffer().set_text(api::s(&r, "instructions"));
            }
        }
    });
    // 本地仓库：模型供应商在这里配置（本机所有者就是管理员，§7.6）
    if super::is_vault() {
        page.append(&super::admin::ai_section(true));
    }
    page.upcast()
}

// ---------- 安全 ----------

fn ua_label(x: &Value) -> String {
    if let Some(c) = x.get("client").filter(|c| c.is_object()) {
        return trf!("linux.settings.client_session", name = api::s(c, "name"));
    }
    let ua = api::s(x, "ua");
    let b = if ua.contains("Edg/") {
        "Edge"
    } else if ua.contains("Chrome/") {
        "Chrome"
    } else if ua.contains("Firefox/") {
        "Firefox"
    } else if ua.contains("Safari/") {
        "Safari"
    } else {
        "Browser"
    };
    let o = if ua.contains("Windows") {
        "Windows"
    } else if ua.contains("Mac OS X") {
        if ua.contains("iPhone") || ua.contains("iPad") {
            "iOS"
        } else {
            "macOS"
        }
    } else if ua.contains("Android") {
        "Android"
    } else if ua.contains("Linux") {
        "Linux"
    } else {
        ""
    };
    if o.is_empty() {
        b.to_string()
    } else {
        format!("{b} · {o}")
    }
}

pub fn page_security() -> gtk::Widget {
    let page = util::vbox(0);
    let on = api::b(&me(), "totp_enabled");
    let (sec, body) = section(&tr("settings.twoFactor"), &tr("settings.twoFactorTip"));
    let h = util::hbox(8);
    h.append(&util::label(&tr(if on { "settings.twoFactorOn" } else { "settings.twoFactorOff" })));
    h.append(&util::spacer());
    if on {
        let codes = gtk::Button::with_label(&tr("settings.recoveryCodes"));
        codes.connect_clicked(|_| totp_flow("regen"));
        h.append(&codes);
        let dis = gtk::Button::with_label(&tr("settings.disable"));
        dis.connect_clicked(|_| totp_flow("disable"));
        h.append(&dis);
    } else {
        let en = util::primary(&tr("settings.enable"));
        en.connect_clicked(|_| totp_flow("enable"));
        h.append(&en);
    }
    body.append(&h);
    page.append(&sec);

    let (sec, body) = section(&tr("settings.sessions"), "");
    let list = util::vbox(6);
    body.append(&list);
    let others = gtk::Button::with_label(&tr("settings.revokeOthers"));
    others.set_halign(gtk::Align::Start);
    body.append(&others);
    page.append(&sec);
    let load: Rc<dyn Fn()> = {
        let list = list.clone();
        let gen = super::generation();
        Rc::new(move || {
            let list = list.clone();
            glib::spawn_future_local(async move {
                let Ok(r) = api::get(&ws(), "/api/me/sessions").await else { return };
                if !super::alive(gen) {
                    return;
                }
                util::clear_box(&list);
                for x in api::arr(&r, "sessions") {
                    let row = util::hbox(8);
                    let col = util::vbox(2);
                    let n = util::hbox(6);
                    n.append(&util::label(&ua_label(x)));
                    if api::b(x, "current") {
                        n.append(&util::badge(&tr("settings.current"), "accent"));
                    }
                    col.append(&n);
                    let m = util::muted(&format!("{} · {}", api::s(x, "ip"), util::format_relative(api::i(x, "last_seen_at"))));
                    m.add_css_class("ln-small");
                    col.append(&m);
                    col.set_hexpand(true);
                    row.append(&col);
                    if !api::b(x, "current") {
                        let b = gtk::Button::with_label(&tr("settings.revoke"));
                        b.add_css_class("ln-flat");
                        let id = api::s(x, "id").to_string();
                        let rw = row.downgrade();
                        b.connect_clicked(move |_| {
                            let id = id.clone();
                            let rw = rw.clone();
                            glib::spawn_future_local(async move {
                                match api::del(&ws(), &format!("/api/me/sessions/{}", api::enc(&id))).await {
                                    Ok(_) => {
                                        if let Some(r) = rw.upgrade() {
                                            r.set_visible(false);
                                        }
                                    }
                                    Err(e) => util::toast_error(&e.text()),
                                }
                            });
                        });
                        row.append(&b);
                    }
                    list.append(&row);
                }
            });
        })
    };
    load();
    others.connect_clicked(move |_| {
        let load = load.clone();
        glib::spawn_future_local(async move {
            match api::post(&ws(), "/api/me/sessions/revoke-others", json!({})).await {
                Ok(_) => load(),
                Err(e) => util::toast_error(&e.text()),
            }
        });
    });
    page.upcast()
}

/// 两步验证：enable（口令 → 扫码 → 验证码 → 恢复码）/ disable（口令 + 验证码）/ regen（口令 → 恢复码）。
fn totp_flow(kind: &'static str) {
    glib::spawn_future_local(async move {
        let d = dialogs::Dialog::new(super::window().as_ref(), &tr("settings.twoFactor"), 420);
        let stack = gtk::Stack::new();
        d.content.append(&stack);
        let pw = util::password_entry(&tr("settings.oldPassword"));
        let pbox = util::vbox(8);
        pbox.append(&util::label(&tr("settings.oldPassword")));
        pbox.append(&pw);
        let code_dis = util::entry("", &tr("settings.enterCode"));
        if kind == "disable" {
            pbox.append(&util::label(&tr("settings.enterCode")));
            pbox.append(&code_dis);
        }
        stack.add_named(&pbox, Some("password"));
        let scan = util::vbox(8);
        scan.append(&util::muted(&tr("settings.scanQr")));
        let qr = gtk::DrawingArea::new();
        qr.set_content_width(200);
        qr.set_content_height(200);
        qr.set_halign(gtk::Align::Center);
        qr.add_css_class("ln-qr");
        scan.append(&qr);
        let secret = gtk::Label::new(None);
        secret.add_css_class("ln-mono");
        secret.set_selectable(true);
        scan.append(&secret);
        let code = util::entry("", &tr("settings.enterCode"));
        scan.append(&code);
        stack.add_named(&scan, Some("scan"));
        let cbox = util::vbox(8);
        cbox.append(&util::muted(&tr("settings.recoveryTip")));
        let codes = gtk::Label::new(None);
        codes.add_css_class("ln-mono");
        codes.add_css_class("ln-hintbox");
        codes.set_selectable(true);
        cbox.append(&codes);
        let copy = gtk::Button::with_label(&tr("common.copy"));
        copy.set_halign(gtk::Align::Start);
        {
            let codes = codes.clone();
            copy.connect_clicked(move |_| {
                util::copy_text(&codes.text());
                util::toast_info(&tr("common.copied"));
            });
        }
        cbox.append(&copy);
        stack.add_named(&cbox, Some("codes"));
        d.add_button(&tr("common.cancel"), "cancel", "");
        let ok = d.add_button(&tr(if kind == "disable" { "settings.disable" } else { "common.next" }), "ok", if kind == "disable" { "danger" } else { "primary" });
        d.set_default(&ok);
        let mut step = "password";
        loop {
            stack.set_visible_child_name(step);
            if d.run().await.as_deref() != Some("ok") {
                break;
            }
            if step == "codes" {
                break;
            }
            let w = ws();
            let r = match (kind, step) {
                ("enable", "password") => api::post(&w, "/api/me/totp/setup", json!({"password": pw.text().to_string()})).await,
                ("enable", "scan") => api::post(&w, "/api/me/totp/enable", json!({"code": code.text().trim()})).await,
                ("disable", _) => api::post(&w, "/api/me/totp/disable", json!({"password": pw.text().to_string(), "code": code_dis.text().trim()})).await,
                _ => api::post(&w, "/api/me/recovery-codes", json!({"password": pw.text().to_string()})).await,
            };
            match r {
                Ok(v) => match (kind, step) {
                    ("enable", "password") => {
                        secret.set_text(api::s(&v, "secret"));
                        let url = api::s(&v, "url").to_string();
                        if let Ok(q) = call("qr.encode", json!({"text": url})).await {
                            util::draw_qr(&qr, &q);
                        }
                        step = "scan";
                        ok.set_label(&tr("settings.enable"));
                    }
                    ("disable", _) => {
                        let _ = ctx().load_me().await;
                        break;
                    }
                    _ => {
                        codes.set_text(&api::arr(&v, "recovery_codes").iter().filter_map(Value::as_str).collect::<Vec<_>>().join("\n"));
                        let _ = ctx().load_me().await;
                        step = "codes";
                        ok.set_label(&tr("common.done"));
                    }
                },
                Err(e) => util::toast_error(&e.text()),
            }
        }
        d.close();
        super::refresh();
    });
}

// ---------- 访问令牌 ----------

fn space_name(id: &str) -> String {
    ctx().spaces().into_iter().find(|s| s.space.id == id).map(|s| s.space.name).unwrap_or_else(|| id.to_string())
}

fn mcp_url() -> String {
    let u = ctx().active_ws().map(|w| w.url).unwrap_or_default();
    format!("{}/mcp", u.trim_end_matches('/'))
}

pub fn page_tokens() -> gtk::Widget {
    let page = util::vbox(0);
    let (sec, body) = section(&tr("settings.tokens"), &tr("settings.mcpTip"));
    let url = mcp_url();
    body.append(&row("MCP", "", &code_row(&url)));
    body.append(&row("Claude Code", "", &code_row(&format!("claude mcp add --transport http lemon-note {url}"))));
    let list = util::vbox(6);
    body.append(&list);
    let newb = util::button(Some("plus"), &tr("settings.newToken"));
    newb.add_css_class("suggested-action");
    newb.set_halign(gtk::Align::Start);
    body.append(&newb);
    page.append(&sec);
    let (sec2, body2) = section(&tr("oauth.grants"), &tr("oauth.grantsTip"));
    let glist = util::vbox(6);
    body2.append(&glist);
    page.append(&sec2);

    let gen = super::generation();
    let load: Rc<dyn Fn()> = {
        let list = list.clone();
        let glist = glist.clone();
        Rc::new(move || {
            let list = list.clone();
            let glist = glist.clone();
            glib::spawn_future_local(async move {
                let w = ws();
                let t = api::get(&w, "/api/me/tokens").await;
                let g = api::get(&w, "/api/me/oauth-grants").await;
                if !super::alive(gen) {
                    return;
                }
                util::clear_box(&list);
                for x in t.as_ref().map(|r| api::arr(r, "tokens").to_vec()).unwrap_or_default() {
                    let spaces: Vec<String> = api::arr(&x, "spaces").iter().filter_map(Value::as_str).map(space_name).collect();
                    let sub = format!(
                        "{}… · {} · {}",
                        api::s(&x, "prefix"),
                        if spaces.is_empty() { tr("settings.allSpaces") } else { spaces.join("、") },
                        if api::i(&x, "last_used_at") > 0 { util::format_relative(api::i(&x, "last_used_at")) } else { tr("settings.neverUsed") }
                    );
                    let id = api::s(&x, "id").to_string();
                    let name = api::s(&x, "name").to_string();
                    let shown = name.clone();
                    list.append(&item_row(&shown, if api::b(&x, "write") { "settings.readWrite" } else { "settings.readOnly" }, &sub, &tr("settings.revoke"), move || {
                        let (id, name) = (id.clone(), name.clone());
                        glib::spawn_future_local(async move {
                            if !dialogs::confirm(super::window().as_ref(), &tr("settings.revoke"), &name, &tr("settings.revoke"), true).await {
                                return;
                            }
                            match api::del(&ws(), &format!("/api/me/tokens/{}", api::enc(&id))).await {
                                Ok(_) => super::refresh(),
                                Err(e) => util::toast_error(&e.text()),
                            }
                        });
                    }));
                }
                util::clear_box(&glist);
                let grants = g.as_ref().map(|r| api::arr(r, "grants").to_vec()).unwrap_or_default();
                if grants.is_empty() {
                    glist.append(&util::muted(&tr("oauth.noGrants")));
                }
                for x in grants {
                    let n = api::i(&x, "spaces");
                    let sub = format!("{} · {}", if n > 0 { crate::trf!("oauth.someSpaces", n = n) } else { tr("settings.allSpaces") }, util::format_relative(api::i(&x, "last_used")));
                    let cid = api::s(&x, "client_id").to_string();
                    let name = api::s(&x, "name").to_string();
                    let shown = name.clone();
                    glist.append(&item_row(&shown, if api::b(&x, "write") { "settings.readWrite" } else { "settings.readOnly" }, &sub, &tr("oauth.revoke"), move || {
                        let (cid, name) = (cid.clone(), name.clone());
                        glib::spawn_future_local(async move {
                            if !dialogs::confirm(super::window().as_ref(), &tr("oauth.revoke"), &name, &tr("oauth.revoke"), true).await {
                                return;
                            }
                            match api::del(&ws(), &format!("/api/me/oauth-grants/{}", api::enc(&cid))).await {
                                Ok(_) => super::refresh(),
                                Err(e) => util::toast_error(&e.text()),
                            }
                        });
                    }));
                }
            });
        })
    };
    load();
    newb.connect_clicked(move |_| {
        let load = load.clone();
        glib::spawn_future_local(async move {
            new_token().await;
            load();
        });
    });
    page.upcast()
}

/// 列表里的一项：名字 + 徽标 + 次要说明 + 右侧操作按钮。
fn item_row(name: &str, badge_key: &str, sub: &str, action: &str, f: impl Fn() + 'static) -> gtk::Box {
    let row = util::hbox(8);
    let col = util::vbox(2);
    let n = util::hbox(6);
    n.append(&util::label(name));
    n.append(&util::badge(&tr(badge_key), ""));
    col.append(&n);
    let m = util::muted(sub);
    m.add_css_class("ln-small");
    col.append(&m);
    col.set_hexpand(true);
    row.append(&col);
    let b = gtk::Button::with_label(action);
    b.add_css_class("ln-flat");
    b.set_valign(gtk::Align::Center);
    b.connect_clicked(move |_| f());
    row.append(&b);
    row
}

async fn new_token() {
    let d = dialogs::Dialog::new(super::window().as_ref(), &tr("settings.newToken"), 520);
    let name = util::entry("", "Claude Code");
    d.content.append(&util::label(&tr("settings.tokenName")));
    d.content.append(&name);
    let write = gtk::CheckButton::with_label(&tr("settings.tokenWrite"));
    d.content.append(&write);
    d.content.append(&util::label(&tr("settings.tokenSpaces")));
    let checks: Vec<(String, gtk::CheckButton)> = ctx()
        .spaces()
        .into_iter()
        .map(|s| {
            let c = gtk::CheckButton::with_label(&s.space.name);
            d.content.append(&c);
            (s.space.id, c)
        })
        .collect();
    d.add_button(&tr("common.cancel"), "cancel", "");
    let ok = d.add_button(&tr("common.create"), "ok", "primary");
    d.set_default(&ok);
    loop {
        if d.run().await.as_deref() != Some("ok") {
            d.close();
            return;
        }
        if name.text().trim().is_empty() {
            continue;
        }
        let spaces: Vec<String> = checks.iter().filter(|(_, c)| c.is_active()).map(|(id, _)| id.clone()).collect();
        match api::post(&ws(), "/api/me/tokens", json!({"name": name.text().trim(), "write": write.is_active(), "spaces": spaces})).await {
            Ok(r) => {
                let token = api::s(&r, "token").to_string();
                util::clear_box(&d.content);
                util::clear_box(&d.footer);
                d.content.append(&util::message_box("info", &tr("settings.tokenCreated")));
                d.content.append(&code_row(&token));
                d.content.append(&util::label("Claude Code"));
                d.content.append(&code_row(&format!("claude mcp add --transport http lemon-note {} --header \"Authorization: Bearer {token}\"", mcp_url())));
                d.add_button(&tr("common.done"), "done", "primary");
                let _ = d.run().await;
                d.close();
                return;
            }
            Err(e) => util::toast_error(&e.text()),
        }
    }
}

// ---------- 空间 ----------

pub fn page_spaces() -> gtk::Widget {
    let page = util::vbox(0);
    let spaces = ctx().spaces();
    if spaces.is_empty() {
        page.append(&util::empty_state("users", &tr("settings.spaces"), ""));
        return page.upcast();
    }
    let sel: Rc<RefCell<String>> = Rc::new(RefCell::new(ctx().current_space().map(|s| s.space.id).unwrap_or_default()));
    let opts: Vec<(String, String)> = spaces.iter().map(|s| (s.space.id.clone(), s.space.name.clone())).collect();
    let dd = util::dropdown(&opts, &sel.borrow());
    page.append(&dd);
    let holder = util::vbox(0);
    page.append(&holder);
    let render: Rc<dyn Fn()> = {
        let holder = holder.clone();
        let sel = sel.clone();
        Rc::new(move || {
            util::clear_box(&holder);
            holder.append(&space_detail(&sel.borrow()));
        })
    };
    {
        let opts = opts.clone();
        let render = render.clone();
        dd.connect_selected_notify(move |d| {
            sel.replace(util::dropdown_value(d, &opts));
            render();
        });
    }
    render();
    page.upcast()
}

fn space_detail(sid: &str) -> gtk::Widget {
    let bx = util::vbox(0);
    let Some(entry) = ctx().spaces().into_iter().find(|s| s.space.id == sid) else { return bx.upcast() };
    let manage = matches!(entry.role.as_str(), "owner" | "admin");
    let (sec, body) = section(&tr("settings.spaces"), "");
    let name = util::entry(&entry.space.name, "");
    name.set_sensitive(manage);
    body.append(&row(&tr("common.name"), "", &name));
    body.append(&util::label(&tr("settings.spaceInstructions")));
    let (sw, tv) = util::text_area("", false, 4);
    tv.set_editable(manage);
    body.append(&sw);
    let ph = util::muted(&tr("settings.spaceInstructionsPh"));
    ph.add_css_class("ln-small");
    body.append(&ph);
    let settings: Rc<RefCell<Value>> = Rc::new(RefCell::new(Value::Null));
    if manage {
        let save = util::primary(&tr("common.save"));
        save.set_halign(gtk::Align::Start);
        let sid2 = sid.to_string();
        let settings2 = settings.clone();
        let tv2 = tv.clone();
        save.connect_clicked(move |_| {
            let mut st = settings2.borrow().clone();
            if !st.is_object() {
                st = json!({});
            }
            st["agent_instructions"] = json!(util::text_of(&tv2));
            let body = json!({"name": name.text().trim(), "settings": st});
            let sid = sid2.clone();
            glib::spawn_future_local(async move {
                match api::patch(&ws(), &format!("/api/spaces/{}", api::enc(&sid)), body).await {
                    Ok(_) => {
                        let _ = ctx().load_spaces().await;
                        util::toast_ok(&tr("common.saved"));
                    }
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
        body.append(&save);
    }
    bx.append(&sec);
    // 空间设置（指令等）来自空间列表接口
    {
        let sid = sid.to_string();
        let gen = super::generation();
        glib::spawn_future_local(async move {
            if let Ok(r) = api::get(&ws(), "/api/spaces").await {
                if !super::alive(gen) {
                    return;
                }
                if let Some(s) = api::arr(&r, "spaces").iter().find(|s| s.get("space").map(|x| api::s(x, "id") == sid).unwrap_or(false)) {
                    let st = s.get("settings").cloned().unwrap_or(Value::Null);
                    tv.buffer().set_text(api::s(&st, "agent_instructions"));
                    settings.replace(st);
                }
            }
        });
    }
    if entry.space.kind != "shared" {
        return bx.upcast();
    }
    let (sec, body) = section(&tr("settings.members"), "");
    let list = util::vbox(6);
    body.append(&list);
    bx.append(&sec);
    let roles = ["viewer", "commenter", "editor", "admin"];
    let my_id = api::s(&me(), "id").to_string();
    let sid = sid.to_string();
    let gen = super::generation();
    let owner = entry.role == "owner";
    glib::spawn_future_local(async move {
        let w = ws();
        let m = api::get(&w, &format!("/api/spaces/{}/members", api::enc(&sid))).await;
        let users = api::get(&w, "/api/users").await;
        if !super::alive(gen) {
            return;
        }
        let members = m.map(|r| api::arr(&r, "members").to_vec()).unwrap_or_default();
        let ropts: Vec<(String, String)> = roles.iter().map(|r| (r.to_string(), tr(&format!("roles.{r}")))).collect();
        for x in &members {
            let u = x.get("user").cloned().unwrap_or(Value::Null);
            let uid = api::s(&u, "id").to_string();
            let r = util::hbox(8);
            let l = util::label(&format!("{}  @{}", api::s(&u, "display_name"), api::s(&u, "username")));
            l.set_hexpand(true);
            r.append(&l);
            let role = api::s(x, "role").to_string();
            if role == "owner" {
                r.append(&util::badge(&tr("roles.owner"), ""));
            } else {
                let dd = util::dropdown(&ropts, &role);
                dd.set_sensitive(manage);
                {
                    let (sid, uid, ropts) = (sid.clone(), uid.clone(), ropts.clone());
                    dd.connect_selected_notify(move |d| {
                        let v = util::dropdown_value(d, &ropts);
                        let (sid, uid) = (sid.clone(), uid.clone());
                        glib::spawn_future_local(async move {
                            if let Err(e) = api::put(&ws(), &format!("/api/spaces/{}/members/{}", api::enc(&sid), api::enc(&uid)), json!({"role": v})).await {
                                util::toast_error(&e.text());
                            }
                        });
                    });
                }
                r.append(&dd);
                if manage || uid == my_id {
                    let b = gtk::Button::with_label(&tr(if uid == my_id { "settings.leave" } else { "common.remove" }));
                    b.add_css_class("ln-flat");
                    let (sid, uid) = (sid.clone(), uid.clone());
                    let name = api::s(&u, "display_name").to_string();
                    b.connect_clicked(move |_| {
                        let (sid, uid, name) = (sid.clone(), uid.clone(), name.clone());
                        glib::spawn_future_local(async move {
                            if !dialogs::confirm(super::window().as_ref(), &tr("common.remove"), &name, &tr("common.remove"), true).await {
                                return;
                            }
                            match api::del(&ws(), &format!("/api/spaces/{}/members/{}", api::enc(&sid), api::enc(&uid))).await {
                                Ok(_) => {
                                    let _ = ctx().load_spaces().await;
                                    super::refresh();
                                }
                                Err(e) => util::toast_error(&e.text()),
                            }
                        });
                    });
                    r.append(&b);
                }
            }
            list.append(&r);
        }
        if manage {
            let all = users.map(|r| api::arr(&r, "users").to_vec()).unwrap_or_default();
            let cand: Vec<(String, String)> = all
                .iter()
                .filter(|u| !members.iter().any(|m| m.get("user").map(|x| api::s(x, "id") == api::s(u, "id")).unwrap_or(false)))
                .map(|u| (api::s(u, "id").to_string(), format!("{} @{}", api::s(u, "display_name"), api::s(u, "username"))))
                .collect();
            if !cand.is_empty() {
                let add = util::hbox(8);
                let mut opts = vec![(String::new(), tr("settings.pickUser"))];
                opts.extend(cand);
                let ud = util::dropdown(&opts, "");
                ud.set_hexpand(true);
                add.append(&ud);
                let rd = util::dropdown(&ropts, "editor");
                add.append(&rd);
                let b = gtk::Button::with_label(&tr("common.create"));
                {
                    let (sid, opts, ropts) = (sid.clone(), opts.clone(), ropts.clone());
                    let (ud, rd) = (ud.clone(), rd.clone());
                    b.connect_clicked(move |_| {
                        let uid = util::dropdown_value(&ud, &opts);
                        if uid.is_empty() {
                            return;
                        }
                        let role = util::dropdown_value(&rd, &ropts);
                        let sid = sid.clone();
                        glib::spawn_future_local(async move {
                            match api::put(&ws(), &format!("/api/spaces/{}/members/{}", api::enc(&sid), api::enc(&uid)), json!({"role": role})).await {
                                Ok(_) => super::refresh(),
                                Err(e) => util::toast_error(&e.text()),
                            }
                        });
                    });
                }
                add.append(&b);
                list.append(&add);
            }
        }
        if owner {
            let del = util::danger_button(&tr("settings.deleteSpace"));
            del.set_halign(gtk::Align::Start);
            del.set_margin_top(8);
            let sid = sid.clone();
            del.connect_clicked(move |_| {
                let sid = sid.clone();
                glib::spawn_future_local(async move {
                    let name = ctx().spaces().into_iter().find(|s| s.space.id == sid).map(|s| s.space.name).unwrap_or_default();
                    if !dialogs::confirm(super::window().as_ref(), &tr("settings.deleteSpace"), &name, &tr("common.delete"), true).await {
                        return;
                    }
                    match api::del(&ws(), &format!("/api/spaces/{}", api::enc(&sid))).await {
                        Ok(_) => {
                            let _ = ctx().load_spaces().await;
                            super::refresh();
                        }
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            });
            list.append(&del);
        }
    });
    bx.upcast()
}
