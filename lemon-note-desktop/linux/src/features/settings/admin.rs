//! 管理员页面（同网页版 AdminUsers / AdminSystem / AdminAI / AdminAudit / AdminStatus）；模型配置也给本地仓库
//! 的「设置 → 智能体」用（本机所有者就是管理员，§7.6），密钥默认只存本机。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Value};

use super::{row, section, spin, switch, ws};
use crate::core::ctx::ctx;
use crate::core::rpc::call;
use crate::core::{api, tr};
use crate::widgets::menu::{self, Item};
use crate::widgets::{dialogs, util};

// ---------- 成员与用户 ----------

pub fn page_users() -> gtk::Widget {
    let page = util::vbox(0);
    let (sec, body) = section(&tr("settings.users"), &tr("settings.usersTip"));
    let list = util::vbox(6);
    body.append(&list);
    let newb = util::button(Some("plus"), &tr("settings.newUser"));
    newb.add_css_class("suggested-action");
    newb.set_halign(gtk::Align::Start);
    newb.connect_clicked(|_| {
        glib::spawn_future_local(async move {
            new_user().await;
        });
    });
    body.append(&newb);
    page.append(&sec);
    let gen = super::generation();
    glib::spawn_future_local(async move {
        let r = api::get(&ws(), "/api/admin/users").await;
        if !super::alive(gen) {
            return;
        }
        let users = match r {
            Ok(r) => api::arr(&r, "users").to_vec(),
            Err(e) => {
                list.append(&util::message_box("error", &e.text()));
                return;
            }
        };
        let my = api::s(&ctx().me(), "id").to_string();
        for u in users {
            let r = util::hbox(8);
            let col = util::vbox(2);
            let n = util::hbox(6);
            n.append(&util::label(&format!("{}  @{}", api::s(&u, "display_name"), api::s(&u, "username"))));
            if api::s(&u, "role") == "admin" {
                n.append(&util::badge(&tr("roles.admin"), "accent"));
            }
            if api::b(&u, "totp_enabled") {
                n.append(&util::badge("2FA", ""));
            }
            if api::s(&u, "status") != "active" {
                n.append(&util::badge(&tr("common.disabled"), "danger"));
                r.set_opacity(0.6);
            }
            col.append(&n);
            let last = api::i(&u, "last_login_at");
            let m = util::muted(&if last > 0 { util::format_relative(last) } else { tr("settings.neverUsed") });
            m.add_css_class("ln-small");
            col.append(&m);
            col.set_hexpand(true);
            r.append(&col);
            let me = api::s(&u, "id") == my;
            let u2 = u.clone();
            let more = menu::icon_button("more", &tr("common.more"), move || user_menu(&u2, me));
            r.append(&more);
            list.append(&r);
        }
    });
    page.upcast()
}

fn patch_user(id: &str, body: Value) {
    let id = id.to_string();
    glib::spawn_future_local(async move {
        match api::patch(&ws(), &format!("/api/admin/users/{}", api::enc(&id)), body).await {
            Ok(_) => super::refresh(),
            Err(e) => util::toast_error(&e.text()),
        }
    });
}

fn user_menu(u: &Value, me: bool) -> Vec<Item> {
    let id = api::s(u, "id").to_string();
    let uname = api::s(u, "username").to_string();
    let admin = api::s(u, "role") == "admin";
    let active = api::s(u, "status") == "active";
    let mut items = Vec::new();
    {
        let (id, uname) = (id.clone(), uname.clone());
        items.push(Item::new("settings.resetPassword", "key", move || {
            let (id, uname) = (id.clone(), uname.clone());
            glib::spawn_future_local(async move {
                let Some(pw) = dialogs::prompt(super::window().as_ref(), &tr("settings.resetPassword"), &format!("{} · {}", tr("settings.newPassword"), uname), "").await else { return };
                if pw.is_empty() {
                    return;
                }
                match api::post(&ws(), &format!("/api/admin/users/{}/password", api::enc(&id)), json!({"password": pw})).await {
                    Ok(_) => util::toast_ok(&tr("common.saved")),
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        }));
    }
    {
        let (id, uname) = (id.clone(), uname.clone());
        items.push(
            Item::new("settings.reset2fa", "shield", move || {
                let (id, uname) = (id.clone(), uname.clone());
                glib::spawn_future_local(async move {
                    if !dialogs::confirm(super::window().as_ref(), &tr("settings.reset2fa"), &uname, &tr("common.confirm"), true).await {
                        return;
                    }
                    match api::post(&ws(), &format!("/api/admin/users/{}/reset-2fa", api::enc(&id)), json!({})).await {
                        Ok(_) => super::refresh(),
                        Err(e) => util::toast_error(&e.text()),
                    }
                });
            })
            .disabled(!api::b(u, "totp_enabled")),
        );
    }
    {
        let id = id.clone();
        items.push(Item::new(if admin { "settings.makeMember" } else { "settings.makeAdmin" }, "user", move || patch_user(&id, json!({"role": if admin { "member" } else { "admin" }}))).disabled(me));
    }
    items.push(Item::separator());
    let it = if active {
        Item::danger("settings.disableUser", "lock", move || patch_user(&id, json!({"status": "disabled"})))
    } else {
        Item::new("settings.enableUser", "unlock", move || patch_user(&id, json!({"status": "active"})))
    };
    items.push(it.disabled(me));
    items
}

async fn new_user() {
    let d = dialogs::Dialog::new(super::window().as_ref(), &tr("settings.newUser"), 420);
    let g = util::FormGrid::new();
    let un = util::entry("", "");
    let dn = util::entry("", "");
    let pw = util::password_entry("");
    let admin = gtk::CheckButton::with_label(&tr("settings.admin"));
    g.add(&tr("setup.username"), "", &un);
    g.add(&tr("setup.displayName"), "", &dn);
    g.add(&tr("setup.password"), "", &pw);
    d.content.append(&g.grid);
    d.content.append(&admin);
    d.add_button(&tr("common.cancel"), "cancel", "");
    let ok = d.add_button(&tr("common.create"), "ok", "primary");
    d.set_default(&ok);
    loop {
        if d.run().await.as_deref() != Some("ok") {
            break;
        }
        let body = json!({"username": un.text().trim(), "display_name": dn.text().trim(), "password": pw.text().to_string(), "role": if admin.is_active() { "admin" } else { "member" }});
        match api::post(&ws(), "/api/admin/users", body).await {
            Ok(_) => {
                super::refresh();
                break;
            }
            Err(e) => util::toast_error(&e.text()),
        }
    }
    d.close();
}

// ---------- 系统设置 ----------

pub fn page_system() -> gtk::Widget {
    let page = util::vbox(0);
    let gen = super::generation();
    let holder = page.clone();
    glib::spawn_future_local(async move {
        let r = api::get(&ws(), "/api/admin/settings").await;
        if !super::alive(gen) {
            return;
        }
        let s = match r {
            Ok(r) => r.get("settings").cloned().unwrap_or(Value::Null),
            Err(e) => {
                holder.append(&util::message_box("error", &e.text()));
                return;
            }
        };
        let st: Rc<RefCell<Value>> = Rc::new(RefCell::new(s.clone()));
        let (sec, body) = section(&tr("settings.system"), "");
        let site = util::entry(api::s(&s, "site_name"), "");
        {
            let st = st.clone();
            site.connect_changed(move |e| st.borrow_mut()["site_name"] = json!(e.text().to_string()));
        }
        body.append(&row(&tr("setup.siteName"), "", &site));
        for (k, label, tip) in [
            ("allow_registration", "settings.allowRegistration", "settings.allowRegistrationTip"),
            ("require_mfa", "settings.requireMfa", "settings.requireMfaTip"),
            ("public_sharing", "settings.publicSharing", "settings.publicSharingTip"),
        ] {
            let st = st.clone();
            let w = switch(api::b(&s, k), move |v| st.borrow_mut()[k] = json!(v));
            body.append(&row(&tr(label), &tr(tip), &w));
        }
        for (k, label) in [
            ("session_idle_days", "settings.sessionIdle"),
            ("session_max_days", "settings.sessionMax"),
            ("max_upload_mb", "settings.maxUpload"),
            ("trash_retain_days", "settings.trashRetain"),
            ("history_retain_days", "settings.historyRetain"),
        ] {
            let sp = spin(api::f(&s, k), 1.0, 100000.0, 1.0);
            let st = st.clone();
            sp.connect_value_changed(move |b| st.borrow_mut()[k] = json!(b.value() as i64));
            body.append(&row(&tr(label), "", &sp));
        }
        holder.append(&sec);
        let (sec, body) = section(&tr("settings.webSearch"), &tr("settings.webSearchTip"));
        let web = s.get("web_search").cloned().unwrap_or(json!({}));
        if !st.borrow()["web_search"].is_object() {
            st.borrow_mut()["web_search"] = json!({});
        }
        let opts = vec![(String::new(), tr("common.none")), ("searxng".into(), "SearXNG".into()), ("tavily".into(), "Tavily".into()), ("bocha".into(), tr("settings.bocha"))];
        let dd = util::dropdown(&opts, api::s(&web, "provider"));
        body.append(&row(&tr("settings.searchProvider"), "", &dd));
        let url = util::entry(api::s(&web, "url"), "http://192.168.1.10:8080");
        let url_row = row("SearXNG URL", "", &url);
        body.append(&url_row);
        let key = util::password_entry("");
        key.set_text(api::s(&web, "api_key"));
        let key_row = row("API Key", "", &key);
        body.append(&key_row);
        let vis = {
            let (url_row, key_row) = (url_row.clone(), key_row.clone());
            move |p: &str| {
                url_row.set_visible(p == "searxng");
                key_row.set_visible(p == "tavily" || p == "bocha");
            }
        };
        vis(api::s(&web, "provider"));
        {
            let st = st.clone();
            let opts = opts.clone();
            dd.connect_selected_notify(move |d| {
                let v = util::dropdown_value(d, &opts);
                st.borrow_mut()["web_search"]["provider"] = json!(v);
                vis(&v);
            });
        }
        {
            let st = st.clone();
            url.connect_changed(move |e| st.borrow_mut()["web_search"]["url"] = json!(e.text().to_string()));
        }
        {
            let st = st.clone();
            key.connect_changed(move |e| st.borrow_mut()["web_search"]["api_key"] = json!(e.text().to_string()));
        }
        holder.append(&sec);
        let save = util::primary(&tr("common.save"));
        save.set_halign(gtk::Align::Start);
        save.set_margin_top(12);
        save.connect_clicked(move |_| {
            let body = st.borrow().clone();
            glib::spawn_future_local(async move {
                match api::put(&ws(), "/api/admin/settings", body).await {
                    Ok(_) => util::toast_ok(&tr("common.saved")),
                    Err(e) => util::toast_error(&e.text()),
                }
            });
        });
        holder.append(&save);
    });
    page.upcast()
}

// ---------- 模型 ----------

pub fn page_ai() -> gtk::Widget {
    ai_section(false).upcast()
}

/// 模型供应商设置（OpenCode Go）。`local_vault` 为真时是本地仓库：密钥可选「只存本机」（默认），
/// 存进仓库时提示仓库可能在同步盘上。
pub fn ai_section(local_vault: bool) -> gtk::Box {
    let (sec, body) = section("OpenCode Go", &tr("settings.opencodeTip"));
    let key = util::password_entry("oc_…");
    key.set_hexpand(true);
    body.append(&row("API Key", "", &key));
    let local_only = gtk::CheckButton::with_label(&tr("linux.settings.key_local_only"));
    if local_vault {
        local_only.set_active(true);
        let h = util::hbox(2);
        h.append(&local_only);
        h.append(&util::info_tip(&tr("linux.settings.key_local_only_tip")));
        body.append(&h);
    }
    let enabled = gtk::Switch::new();
    enabled.set_active(true);
    body.append(&row(&tr("common.enabled"), "", &enabled));
    let models: Rc<RefCell<Vec<(String, String)>>> = Rc::new(RefCell::new(vec![(String::new(), tr("settings.autoPick"))]));
    let dd = util::dropdown(&models.borrow(), "");
    body.append(&row(&tr("settings.defaultModel"), "", &dd));
    let status = util::muted("");
    body.append(&status);
    let save = util::primary(&tr("common.save"));
    save.set_halign(gtk::Align::Start);
    body.append(&save);
    let fill = {
        let (key, enabled, dd, status, models) = (key.clone(), enabled.clone(), dd.clone(), status.clone(), models.clone());
        move |r: &Value| {
            let p = r.get("provider").cloned().unwrap_or(Value::Null);
            enabled.set_active(p.get("enabled").and_then(Value::as_bool).unwrap_or(true));
            if api::b(&p, "has_key") {
                key.set_property("placeholder-text", tr("settings.keySet"));
            }
            let mut list = vec![(String::new(), tr("settings.autoPick"))];
            for m in api::arr(r, "models").iter().filter(|m| api::s(m, "type") == "chat") {
                list.push((api::s(m, "id").to_string(), api::s(m, "name").to_string()));
            }
            let n = list.len() - 1;
            let labels: Vec<&str> = list.iter().map(|(_, l)| l.as_str()).collect();
            dd.set_model(Some(&gtk::StringList::new(&labels)));
            let def = api::s(r, "default_model").to_string();
            if let Some(i) = list.iter().position(|(v, _)| *v == def) {
                dd.set_selected(i as u32);
            }
            models.replace(list);
            let err = api::s(r, "error");
            if !err.is_empty() {
                status.set_text(err);
                status.add_css_class("ln-danger");
            } else if n > 0 {
                status.set_text(&crate::trf!("settings.modelsAvailable", n = n));
                status.remove_css_class("ln-danger");
            }
        }
    };
    let fill = Rc::new(fill);
    {
        let fill = fill.clone();
        let gen = super::generation();
        glib::spawn_future_local(async move {
            match api::get(&ws(), "/api/admin/ai").await {
                Ok(r) if super::alive(gen) => fill(&r),
                Err(e) if super::alive(gen) => util::toast_error(&e.text()),
                _ => {}
            }
        });
    }
    save.connect_clicked(move |b| {
        b.set_sensitive(false);
        let b = b.clone();
        let k = key.text().to_string();
        let local = local_vault && local_only.is_active();
        let def = util::dropdown_value(&dd, &models.borrow());
        let en = enabled.is_active();
        let key = key.clone();
        let fill = fill.clone();
        glib::spawn_future_local(async move {
            let w = ws();
            let mut body = json!({"enabled": en, "default_model": def});
            if !k.is_empty() {
                if local {
                    // 密钥只存本机：交给核心存进客户端 secrets/，不进仓库（§7.6）
                    if let Err(e) = call("vault.secret.set", json!({"ws": w, "name": "ai.opencode.api_key", "value": k})).await {
                        util::toast_error(&e.text());
                        b.set_sensitive(true);
                        return;
                    }
                    body["key_local"] = json!(true);
                } else {
                    body["api_key"] = json!(k);
                }
            }
            match api::put(&w, "/api/admin/ai", body).await {
                Ok(r) => {
                    key.set_text("");
                    fill(&r);
                    util::toast_ok(&tr("common.saved"));
                }
                Err(e) => util::toast_error(&e.text()),
            }
            b.set_sensitive(true);
        });
    });
    sec
}

// ---------- 审计 ----------

pub fn page_audit() -> gtk::Widget {
    let page = util::vbox(0);
    let grid = gtk::Grid::new();
    grid.set_column_spacing(16);
    grid.set_row_spacing(4);
    page.append(&grid);
    let gen = super::generation();
    glib::spawn_future_local(async move {
        let w = ws();
        let r = api::get_q(&w, "/api/admin/audit", json!({"limit": 300})).await;
        let users = api::get(&w, "/api/admin/users").await.ok().map(|u| api::arr(&u, "users").to_vec()).unwrap_or_default();
        if !super::alive(gen) {
            return;
        }
        let logs = match r {
            Ok(r) => api::arr(&r, "logs").to_vec(),
            Err(e) => {
                grid.attach(&util::message_box("error", &e.text()), 0, 0, 4, 1);
                return;
            }
        };
        for (i, l) in logs.iter().enumerate() {
            let i = i as i32;
            let t = util::muted(&util::format_time(api::i(l, "ts")));
            t.add_css_class("ln-small");
            grid.attach(&t, 0, i, 1, 1);
            let uid = api::s(l, "user_id");
            let name = if uid.is_empty() { "—".to_string() } else { users.iter().find(|u| api::s(u, "id") == uid).map(|u| api::s(u, "display_name").to_string()).unwrap_or_else(|| uid.to_string()) };
            grid.attach(&util::label(&name), 1, i, 1, 1);
            let action = api::s(l, "action");
            let key = format!("audit.{}", action.replace('.', "_"));
            let al = util::label(&super::tr_or(&key, action));
            if action.contains("failed") {
                al.add_css_class("ln-danger");
            }
            grid.attach(&al, 2, i, 1, 1);
            let ip = util::muted(api::s(l, "ip"));
            ip.add_css_class("ln-mono");
            grid.attach(&ip, 3, i, 1, 1);
        }
    });
    page.upcast()
}

// ---------- 运行状态 ----------

pub fn page_status() -> gtk::Widget {
    let page = util::vbox(0);
    let gen = super::generation();
    let holder = page.clone();
    glib::spawn_future_local(async move {
        let r = api::get(&ws(), "/api/admin/status").await;
        if !super::alive(gen) {
            return;
        }
        let st = match r {
            Ok(r) => r,
            Err(e) => {
                holder.append(&util::message_box("error", &e.text()));
                return;
            }
        };
        let mono = |s: &str| {
            let l = util::label(s);
            l.add_css_class("ln-mono");
            l.set_selectable(true);
            l
        };
        let (sec, body) = section(&tr("settings.status"), "");
        body.append(&row(&tr("settings.version"), "", &mono(api::s(&st, "version"))));
        let up = api::i(&st, "uptime_seconds");
        body.append(&row(&tr("settings.uptime"), "", &util::label(&format!("{}h {}m", up / 3600, (up % 3600) / 60))));
        body.append(&row(&tr("settings.memory"), "", &util::label(&util::format_bytes(api::f(&st, "memory_bytes")))));
        body.append(&row(&tr("settings.connections"), "", &util::label(&api::i(&st, "connections").to_string())));
        body.append(&row(&tr("settings.platform"), "", &util::label(&format!("{}/{} · {}", api::s(&st, "os"), api::s(&st, "arch"), api::s(&st, "go")))));
        holder.append(&sec);
        let p = st.get("persist").cloned().unwrap_or(Value::Null);
        let (sec, body) = section(&tr("settings.storage"), &tr("setup.dataDirTip"));
        body.append(&row(&tr("setup.dataDir"), "", &mono(api::s(&p, "data_dir"))));
        body.append(&row(&tr("settings.cacheDir"), "", &mono(api::s(&p, "cache_dir"))));
        body.append(&row(&tr("setup.engine"), "", &util::label(api::s(&p, "engine"))));
        body.append(&row(&tr("settings.lastSnapshot"), "", &util::label(&util::format_time(api::i(&p, "snapshot_at")))));
        body.append(&row(&tr("settings.journal"), "", &util::label(&format!("{} · {}", api::i(&p, "journal_files"), util::format_bytes(api::f(&p, "journal_bytes"))))));
        for w in api::arr(&p, "warnings") {
            body.append(&util::message_box("error", w.as_str().unwrap_or("")));
        }
        let snap = gtk::Button::with_label(&tr("settings.snapshotNow"));
        snap.set_halign(gtk::Align::Start);
        snap.connect_clicked(|b| {
            b.set_sensitive(false);
            let b = b.clone();
            glib::spawn_future_local(async move {
                match api::post(&ws(), "/api/admin/snapshot", json!({})).await {
                    Ok(_) => {
                        util::toast_ok(&tr("common.done"));
                        super::refresh();
                    }
                    Err(e) => {
                        util::toast_error(&e.text());
                        b.set_sensitive(true);
                    }
                }
            });
        });
        body.append(&snap);
        holder.append(&sec);
    });
    page.upcast()
}
