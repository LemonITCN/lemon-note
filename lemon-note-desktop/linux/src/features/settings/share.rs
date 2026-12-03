//! 分享（同网页版 ShareDialog.vue）：「邀请」——按页面授予本系统用户角色（子页面继承），列出空间权限、直接分享与
//! 继承的分享，可改角色、移除、自己退出；「发布到网页」——匿名只读公开链接：发布、复制、包含子页面、访问口令、
//! 有效期、允许搜索引擎收录、重置链接、取消发布，以及上级页面已发布时的提示。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;
use serde_json::{json, Value};

use crate::core::ctx::ctx;
use crate::core::{api, icons, tr};
use crate::trf;
use crate::widgets::{dialogs, util};

const ROLES: [&str; 4] = ["admin", "editor", "commenter", "viewer"];

struct State {
    ws: String,
    page: String,
    title: String,
    data: RefCell<Value>,
    users: RefCell<Vec<Value>>,
    tab: RefCell<String>,
    body: gtk::Box,
    dialog: Rc<dialogs::Dialog>,
}

fn initial(name: &str) -> gtk::Label {
    let l = gtk::Label::new(Some(&name.chars().next().map(|c| c.to_uppercase().to_string()).unwrap_or_else(|| "?".into())));
    l.add_css_class("ln-avatar");
    l.set_valign(gtk::Align::Center);
    l
}

fn role_opts() -> Vec<(String, String)> {
    ROLES.iter().map(|r| (r.to_string(), tr(&format!("share.roles.{r}")))).collect()
}

impl State {
    fn base(&self) -> String {
        format!("/api/pages/{}/sharing", api::enc(&self.page))
    }

    /// 发请求，成功后用返回的分享状态重画。
    fn run(self: &Rc<Self>, fut: impl std::future::Future<Output = Result<Value, crate::core::rpc::RpcError>> + 'static) {
        let me = self.clone();
        glib::spawn_future_local(async move {
            match fut.await {
                Ok(v) => {
                    if v.get("can_manage").is_some() || v.get("users").is_some() {
                        me.data.replace(v);
                    } else {
                        me.reload().await;
                    }
                    me.render();
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    async fn reload(&self) {
        match api::get(&self.ws, &self.base()).await {
            Ok(v) => {
                self.data.replace(v);
            }
            Err(e) => util::toast_error(&e.text()),
        }
    }

    fn render(self: &Rc<Self>) {
        util::clear_box(&self.body);
        let tabs = util::Segmented::new(&[("invite", &tr("share.invite")), ("publish", &tr("share.publish"))], &self.tab.borrow());
        {
            let me = self.clone();
            tabs.connect_changed(move |v| {
                me.tab.replace(v.to_string());
                let me = me.clone();
                glib::idle_add_local_once(move || me.render());
            });
        }
        self.body.append(&tabs.widget);
        let data = self.data.borrow().clone();
        if data.is_null() {
            self.body.append(&util::spinner());
            return;
        }
        if *self.tab.borrow() == "invite" {
            self.render_invite(&data);
        } else {
            self.render_publish(&data);
        }
    }

    fn render_invite(self: &Rc<Self>, data: &Value) {
        let manage = api::b(data, "can_manage");
        let me_id = api::s(&ctx().me(), "id").to_string();
        let all_users = api::arr(data, "users").to_vec();
        let direct: Vec<Value> = all_users.iter().filter(|u| !api::b(u, "inherited")).cloned().collect();
        let inherited: Vec<Value> = all_users.iter().filter(|u| api::b(u, "inherited")).cloned().collect();
        if manage {
            let inv = util::hbox(6);
            let mut opts = vec![(String::new(), tr("share.invitePh"))];
            for u in self.users.borrow().iter() {
                let id = api::s(u, "id");
                if id == me_id || direct.iter().any(|d| d.get("user").map(|x| api::s(x, "id") == id).unwrap_or(false)) {
                    continue;
                }
                opts.push((id.to_string(), format!("{}  @{}", api::s(u, "display_name"), api::s(u, "username"))));
            }
            let ud = util::dropdown(&opts, "");
            ud.set_hexpand(true);
            ud.set_enable_search(true);
            inv.append(&ud);
            let ro = role_opts();
            let rd = util::dropdown(&ro, "editor");
            inv.append(&rd);
            let b = util::primary(&tr("share.inviteBtn"));
            {
                let me = self.clone();
                b.connect_clicked(move |_| {
                    let uid = util::dropdown_value(&ud, &opts);
                    if uid.is_empty() {
                        return;
                    }
                    let role = util::dropdown_value(&rd, &ro);
                    let path = format!("{}/users/{}", me.base(), api::enc(&uid));
                    let ws = me.ws.clone();
                    me.run(async move { api::put(&ws, &path, json!({"role": role})).await });
                });
            }
            inv.append(&b);
            self.body.append(&inv);
        }
        let list = util::vbox(6);
        list.set_margin_top(6);
        // 空间权限
        let sp = data.get("space").cloned().unwrap_or(Value::Null);
        let personal = api::s(&sp, "kind") == "personal";
        let r = util::hbox(10);
        r.append(&icons::image("users", 18));
        let col = util::vbox(1);
        col.append(&util::label(&if personal { tr("share.personalSpace") } else { api::s(&sp, "name").to_string() }));
        let sub = util::muted(&if personal { tr("share.onlyYou") } else { trf!("share.spaceMembers", n = api::i(&sp, "members")) });
        sub.add_css_class("ln-small");
        col.append(&sub);
        col.set_hexpand(true);
        r.append(&col);
        r.append(&util::muted(&tr("share.spaceAccess")));
        list.append(&r);
        for u in &direct {
            let user = u.get("user").cloned().unwrap_or(Value::Null);
            let uid = api::s(&user, "id").to_string();
            let r = util::hbox(10);
            r.append(&initial(api::s(&user, "display_name")));
            let col = util::vbox(1);
            let mut name = api::s(&user, "display_name").to_string();
            if uid == me_id {
                name.push_str(&tr("share.you"));
            }
            col.append(&util::label(&name));
            let sub = util::muted(&format!("@{}", api::s(&user, "username")));
            sub.add_css_class("ln-small");
            col.append(&sub);
            col.set_hexpand(true);
            r.append(&col);
            if manage {
                let ro = role_opts();
                let rd = util::dropdown(&ro, api::s(u, "role"));
                let me = self.clone();
                let uid2 = uid.clone();
                rd.connect_selected_notify(move |d| {
                    let role = util::dropdown_value(d, &ro);
                    let path = format!("{}/users/{}", me.base(), api::enc(&uid2));
                    let ws = me.ws.clone();
                    me.run(async move { api::put(&ws, &path, json!({"role": role})).await });
                });
                r.append(&rd);
            } else {
                r.append(&util::muted(&tr(&format!("share.roles.{}", api::s(u, "role")))));
            }
            if manage || uid == me_id {
                let x = util::icon_button("close", &tr(if uid == me_id { "share.leave" } else { "share.removeAccess" }));
                let me = self.clone();
                let mine = uid == me_id;
                x.connect_clicked(move |_| {
                    let me = me.clone();
                    let uid = uid.clone();
                    glib::spawn_future_local(async move {
                        if mine {
                            let t = if me.title.is_empty() { tr("common.untitled") } else { me.title.clone() };
                            if !dialogs::confirm(Some(&me.dialog.window), &tr("share.leave"), &t, &tr("share.leave"), true).await {
                                return;
                            }
                        }
                        match api::del(&me.ws, &format!("{}/users/{}", me.base(), api::enc(&uid))).await {
                            Ok(r) if api::b(&r, "left") => {
                                me.dialog.respond("close");
                                let _ = ctx().load_side().await;
                                if let Some(m) = crate::app::main() {
                                    m.workbench.page_removed(&me.page);
                                }
                            }
                            Ok(r) => {
                                if r.get("users").is_some() {
                                    me.data.replace(r);
                                } else {
                                    me.reload().await;
                                }
                                me.render();
                            }
                            Err(e) => util::toast_error(&e.text()),
                        }
                    });
                });
                r.append(&x);
            }
            list.append(&r);
        }
        for u in &inherited {
            let user = u.get("user").cloned().unwrap_or(Value::Null);
            let r = util::hbox(10);
            r.set_opacity(0.75);
            r.append(&initial(api::s(&user, "display_name")));
            let col = util::vbox(1);
            col.append(&util::label(api::s(&user, "display_name")));
            let pt = api::s(u, "page_title");
            let sub = util::muted(&trf!("share.inheritedFrom", page = if pt.is_empty() { tr("common.untitled") } else { pt.to_string() }));
            sub.add_css_class("ln-small");
            col.append(&sub);
            col.set_hexpand(true);
            r.append(&col);
            r.append(&util::muted(&tr(&format!("share.roles.{}", api::s(u, "role")))));
            list.append(&r);
        }
        self.body.append(&list);
        if !manage {
            self.body.append(&note("lock", &tr("share.noManage")));
        }
    }

    fn link(&self, path: &str) -> String {
        if path.is_empty() {
            return String::new();
        }
        let url = ctx().active_ws().filter(|w| !w.is_vault()).map(|w| w.url).unwrap_or_default();
        format!("{}{}", url.trim_end_matches('/'), path)
    }

    fn publish(self: &Rc<Self>, patch: Value) {
        let path = format!("{}/public", self.base());
        let ws = self.ws.clone();
        self.run(async move { api::put(&ws, &path, patch).await });
    }

    fn render_publish(self: &Rc<Self>, data: &Value) {
        let manage = api::b(data, "can_manage");
        if !api::b(data, "public_enabled") {
            self.body.append(&note("lock", &tr("share.disabledByAdmin")));
            return;
        }
        let public = data.get("public").cloned().filter(|v| !v.is_null());
        match public {
            None => {
                let bx = util::vbox(10);
                bx.set_margin_top(20);
                bx.set_halign(gtk::Align::Center);
                let g = icons::image("globe", 28);
                g.add_css_class("ln-muted");
                bx.append(&g);
                let h = util::hbox(2);
                h.append(&util::label(&tr("share.publishTitle")));
                h.append(&util::info_tip(&tr("share.publishTip")));
                h.set_halign(gtk::Align::Center);
                bx.append(&h);
                if manage {
                    let b = util::primary(&tr("share.publishBtn"));
                    b.set_halign(gtk::Align::Center);
                    let me = self.clone();
                    b.connect_clicked(move |_| me.publish(json!({})));
                    bx.append(&b);
                }
                self.body.append(&bx);
            }
            Some(p) => {
                let link = self.link(api::s(&p, "path"));
                let lr = util::hbox(6);
                let expired = api::b(&p, "expired");
                lr.append(&util::badge(&tr(if expired { "share.expired" } else { "share.live" }), if expired { "danger" } else { "success" }));
                if manage {
                    let e = util::entry(&link, "");
                    e.set_editable(false);
                    e.set_hexpand(true);
                    lr.append(&e);
                    let copy = util::button(Some("copy"), &tr("share.copyLink"));
                    let l2 = link.clone();
                    copy.connect_clicked(move |_| {
                        util::copy_text(&l2);
                        util::toast_info(&tr("common.copied"));
                    });
                    lr.append(&copy);
                    let open = util::icon_button("external-link", &tr("common.open"));
                    let l3 = link.clone();
                    open.connect_clicked(move |b| util::open_uri(util::root_window(b).as_ref(), &l3));
                    lr.append(&open);
                }
                self.body.append(&lr);
                let opts = util::vbox(8);
                opts.set_margin_top(8);
                // 包含子页面
                let sw = gtk::Switch::new();
                sw.set_active(api::b(&p, "include_children"));
                sw.set_sensitive(manage);
                {
                    let me = self.clone();
                    sw.connect_state_set(move |_, v| {
                        me.publish(json!({"include_children": v}));
                        glib::Propagation::Proceed
                    });
                }
                opts.append(&super::row(&tr("share.includeChildren"), &tr("share.includeChildrenTip"), &sw));
                // 访问口令
                let pwr = util::hbox(6);
                pwr.append(&util::label(&tr(if api::b(&p, "has_password") { "share.passwordSet" } else { "share.passwordNone" })));
                if manage {
                    let set = gtk::Button::with_label(&tr(if api::b(&p, "has_password") { "share.changePassword" } else { "share.setPassword" }));
                    set.add_css_class("ln-flat");
                    let me = self.clone();
                    set.connect_clicked(move |_| {
                        let me = me.clone();
                        glib::spawn_future_local(async move {
                            let Some(pw) = dialogs::prompt(Some(&me.dialog.window), &tr("share.password"), &tr("share.passwordPh"), "").await else { return };
                            if pw.chars().count() < 4 {
                                util::toast_error(&tr("share.passwordShort"));
                                return;
                            }
                            me.publish(json!({"password": pw}));
                        });
                    });
                    pwr.append(&set);
                    if api::b(&p, "has_password") {
                        let rm = gtk::Button::with_label(&tr("common.remove"));
                        rm.add_css_class("ln-flat");
                        let me = self.clone();
                        rm.connect_clicked(move |_| me.publish(json!({"password": ""})));
                        pwr.append(&rm);
                    }
                }
                opts.append(&super::row(&tr("share.password"), &tr("share.passwordTip"), &pwr));
                // 有效期
                let exp = api::i(&p, "expires_at");
                let mut eo: Vec<(String, String)> = vec![("never".into(), tr("share.never"))];
                if exp > 0 {
                    eo.push(("custom".into(), util::format_time(exp)));
                }
                for n in [1, 7, 30] {
                    eo.push((n.to_string(), trf!("share.days", n = n)));
                }
                let ed = util::dropdown(&eo, if exp > 0 { "custom" } else { "never" });
                ed.set_sensitive(manage);
                {
                    let me = self.clone();
                    let eo = eo.clone();
                    ed.connect_selected_notify(move |d| {
                        let v = util::dropdown_value(d, &eo);
                        match v.as_str() {
                            "never" => me.publish(json!({"set_expiry": true, "expires_at": Value::Null})),
                            "custom" => {}
                            n => {
                                let days: i64 = n.parse().unwrap_or(1);
                                me.publish(json!({"set_expiry": true, "expires_at": crate::core::ctx::now_ms() + days * 86_400_000}));
                            }
                        }
                    });
                }
                opts.append(&super::row(&tr("share.expiry"), "", &ed));
                let ix = gtk::Switch::new();
                ix.set_active(api::b(&p, "allow_index"));
                ix.set_sensitive(manage);
                {
                    let me = self.clone();
                    ix.connect_state_set(move |_, v| {
                        me.publish(json!({"allow_index": v}));
                        glib::Propagation::Proceed
                    });
                }
                opts.append(&super::row(&tr("share.allowIndex"), &tr("share.allowIndexTip"), &ix));
                self.body.append(&opts);
                if manage {
                    let acts = util::hbox(8);
                    acts.set_margin_top(8);
                    let rot = util::button(Some("refresh"), &tr("share.rotate"));
                    rot.add_css_class("ln-flat");
                    {
                        let me = self.clone();
                        rot.connect_clicked(move |_| {
                            let me = me.clone();
                            glib::spawn_future_local(async move {
                                if !dialogs::confirm(Some(&me.dialog.window), &tr("share.rotate"), &tr("share.rotateTip"), &tr("share.rotate"), true).await {
                                    return;
                                }
                                let path = format!("{}/public/rotate", me.base());
                                let ws = me.ws.clone();
                                me.run(async move { api::post(&ws, &path, json!({})).await });
                            });
                        });
                    }
                    acts.append(&rot);
                    acts.append(&util::spacer());
                    let un = util::danger_button(&tr("share.unpublish"));
                    {
                        let me = self.clone();
                        un.connect_clicked(move |_| {
                            let me = me.clone();
                            glib::spawn_future_local(async move {
                                if !dialogs::confirm(Some(&me.dialog.window), &tr("share.unpublish"), &tr("share.unpublishMsg"), &tr("share.unpublish"), true).await {
                                    return;
                                }
                                let path = format!("{}/public", me.base());
                                let ws = me.ws.clone();
                                me.run(async move { api::del(&ws, &path).await });
                            });
                        });
                    }
                    acts.append(&un);
                    self.body.append(&acts);
                }
            }
        }
        for p in api::arr(data, "inherited_public") {
            let pt = api::s(p, "page_title");
            self.body.append(&note("globe", &trf!("share.inheritedPublic", page = if pt.is_empty() { tr("common.untitled") } else { pt.to_string() })));
        }
    }
}

fn note(icon: &str, text: &str) -> gtk::Box {
    let h = util::hbox(6);
    h.add_css_class("ln-hintbox");
    h.set_margin_top(8);
    h.append(&icons::image(icon, 14));
    let l = gtk::Label::new(Some(text));
    l.set_wrap(true);
    l.set_xalign(0.0);
    l.set_hexpand(true);
    h.append(&l);
    h
}

/// 分享对话框。
pub fn share_dialog(ws: &str, page: &str, title: &str, _role: &str) {
    let d = dialogs::Dialog::new(None, &tr("share.title"), 540);
    let body = util::vbox(10);
    d.content.append(&body);
    d.add_button(&tr("common.done"), "close", "primary");
    let st = Rc::new(State {
        ws: ws.to_string(),
        page: page.to_string(),
        title: title.to_string(),
        data: RefCell::new(Value::Null),
        users: RefCell::new(Vec::new()),
        tab: RefCell::new("invite".into()),
        body,
        dialog: d.clone(),
    });
    st.render();
    glib::spawn_future_local(async move {
        let users = api::get(&st.ws, "/api/users").await;
        st.users.replace(users.map(|r| api::arr(&r, "users").to_vec()).unwrap_or_default());
        st.reload().await;
        st.render();
        let _ = st.dialog.run().await;
        st.dialog.close();
        // 打破 State ↔ 控件回调之间的引用环
        util::clear_box(&st.body);
    });
}
