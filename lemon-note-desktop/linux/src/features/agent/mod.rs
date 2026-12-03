//! 智能体面板（docs/desktop.md §14.4 智能体、§7.6；spec §9；同网页版 components/agent/*.vue + stores/agent.ts）：
//!
//! - 顶栏：历史对话（会话列表：切换、改名、删除）、标题、新对话、收起；
//! - 消息：用户气泡（引用胶囊、图片）、助手正文（Markdown 原生渲染）、思考（可折叠）、工具调用卡片（一句话描述、
//!   参数 / 差异 / 结果可展开）、出错提示；运行中的流式正文、工具、压缩上下文、子智能体、重试提示；
//! - 审批卡片（允许 / 拒绝 / 本对话总是允许）、提问卡片（单选 / 多选 / 其他回答）、计划卡片（todo_write）、撤销本轮修改；
//! - 输入框：引用胶囊（页面树拖入、选中文字「添加到聊天」）、图片（拖入、粘贴）、权限模式、上下文用量环、模型与思考档位、
//!   发送 / 停止。
//!
//! 运行事件：核心把运行事件以 `ws.event {type: "run_event", data: {run_id, seq, type, data}}` 推来（`agent.watch` 登记后从
//! after 补发，断线自动续传，同 Lemi §4.6）。核心没有 `agent.watch` 时退回每秒取一次会话（只有整条消息，没有逐字流式）。
//!
//! 内存（§14.8）：面板只保留当前会话最近 60 条消息的控件（更早的按「加载更早」再建）；切换会话、切换工作区时整份丢掉。

mod tools;

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::{Rc, Weak};

use gtk::prelude::*;
use gtk::{gdk, glib, pango};
use serde_json::{json, Value};

use crate::core::ctx::{ctx, Topic};
use crate::core::rescount::Tracker;
use crate::core::rpc::call;
use crate::core::{api, icons, palette, tr};
use crate::trf;
use crate::widgets::markdown::MarkdownView;
use crate::widgets::menu::{self, Item};
use crate::widgets::{dialogs, pageicon, util};

const PAGE: usize = 60;

thread_local! {
    static PANEL: RefCell<Weak<AgentPanel>> = const { RefCell::new(Weak::new()) };
}

fn panel() -> Option<Rc<AgentPanel>> {
    PANEL.with(|p| p.borrow().upgrade())
}

#[derive(Default)]
struct Live {
    text: String,
    reasoning: String,
    active: bool,
    tools: Vec<Value>,
    notice: String,
    retry: String,
    compacting: bool,
    sub: String,
}

#[derive(Default)]
struct State {
    ws: String,
    loaded: bool,
    conversations: Vec<Value>,
    current: String,
    messages: Vec<Value>,
    title: String,
    model: String,
    effort: String,
    mode: String,
    models: Vec<Value>,
    ready: bool,
    provider_error: String,
    default_model: String,
    refs: Vec<Value>,
    images: Vec<(String, String)>,
    run_id: String,
    running: bool,
    live: Live,
    tool_status: HashMap<String, Value>,
    interactions: Vec<Value>,
    todos: Vec<Value>,
    context: i64,
    budget: i64,
    checkpoint: Option<(String, i64)>,
    error: String,
    last_seq: i64,
    skip_echo: bool,
    limit: usize,
    plan_open: bool,
    list_open: bool,
    open_reasoning: std::collections::HashSet<String>,
    busy: bool,
}

/// 一条已渲染的消息。
struct Rendered {
    id: String,
    sig: String,
    widget: gtk::Widget,
    _t: Tracker,
}

pub struct AgentPanel {
    pub root: gtk::Box,
    title: gtk::Label,
    list_btn: gtk::ToggleButton,
    stack: gtk::Stack,
    conv_list: gtk::Box,
    empty_box: gtk::Box,
    scroller: gtk::ScrolledWindow,
    msgs: gtk::Box,
    earlier: gtk::Button,
    live_box: gtk::Box,
    live_md: Rc<MarkdownView>,
    live_extra: gtk::Box,
    tail: gtk::Box,
    inter_box: gtk::Box,
    plan_box: gtk::Box,
    chips: gtk::Box,
    input: gtk::TextView,
    placeholder: gtk::Label,
    mode_btn: gtk::Button,
    model_btn: gtk::Button,
    ring: gtk::DrawingArea,
    send_btn: gtk::Button,
    st: RefCell<State>,
    rendered: RefCell<Vec<Rendered>>,
    stick: Cell<bool>,
    poll: RefCell<Option<glib::SourceId>>,
    preedit: Cell<bool>,
    me: RefCell<Weak<AgentPanel>>,
}

impl AgentPanel {
    pub fn new() -> Rc<Self> {
        let root = util::vbox(0);
        root.add_css_class("ln-agent");
        root.set_size_request(320, -1);

        // 顶栏
        let head = util::hbox(4);
        head.add_css_class("ln-topbar");
        let list_btn = gtk::ToggleButton::new();
        list_btn.add_css_class("ln-flat");
        list_btn.set_child(Some(&icons::image("menu", 16)));
        list_btn.set_tooltip_text(Some(&tr("agent.history")));
        head.append(&list_btn);
        let title = gtk::Label::new(Some(&tr("agent.newChat")));
        title.set_xalign(0.0);
        title.set_hexpand(true);
        title.add_css_class("ln-bold");
        util::ellipsize(&title);
        head.append(&title);
        let new_btn = util::icon_button("plus", &tr("agent.newChat"));
        new_btn.add_css_class("ln-flat");
        head.append(&new_btn);
        let close_btn = util::icon_button("chevrons-left", &tr("common.close"));
        close_btn.add_css_class("ln-flat");
        head.append(&close_btn);
        root.append(&head);

        let stack = gtk::Stack::new();
        stack.set_vexpand(true);
        root.append(&stack);

        // 会话列表
        let conv_list = util::vbox(1);
        let csw = gtk::ScrolledWindow::new();
        csw.set_hscrollbar_policy(gtk::PolicyType::Never);
        csw.set_child(Some(&conv_list));
        stack.add_named(&csw, Some("list"));

        // 未配置模型
        let empty_box = util::vbox(10);
        empty_box.set_valign(gtk::Align::Center);
        empty_box.set_halign(gtk::Align::Center);
        stack.add_named(&empty_box, Some("empty"));

        // 对话
        let chat = util::vbox(0);
        let msgs_col = util::vbox(10);
        util::margin(&msgs_col, 12);
        let earlier = gtk::Button::with_label(&tr("linux.agent.loadEarlier"));
        earlier.add_css_class("ln-flat");
        earlier.set_halign(gtk::Align::Center);
        earlier.set_visible(false);
        msgs_col.append(&earlier);
        let msgs = util::vbox(12);
        msgs_col.append(&msgs);
        let live_box = util::vbox(6);
        let live_md = MarkdownView::new();
        let live_extra = util::vbox(4);
        live_box.append(&live_md.root);
        live_box.append(&live_extra);
        live_box.set_visible(false);
        msgs_col.append(&live_box);
        let tail = util::vbox(8);
        msgs_col.append(&tail);
        let scroller = gtk::ScrolledWindow::new();
        scroller.set_hscrollbar_policy(gtk::PolicyType::Never);
        scroller.set_vexpand(true);
        scroller.set_child(Some(&msgs_col));
        chat.append(&scroller);
        let inter_box = util::vbox(8);
        inter_box.set_margin_start(10);
        inter_box.set_margin_end(10);
        chat.append(&inter_box);
        let plan_box = util::vbox(2);
        plan_box.set_margin_start(10);
        plan_box.set_margin_end(10);
        chat.append(&plan_box);

        // 输入框
        let composer = util::vbox(4);
        composer.add_css_class("ln-composer");
        util::margin(&composer, 10);
        let chips = gtk::FlowBox::new();
        chips.set_selection_mode(gtk::SelectionMode::None);
        chips.set_max_children_per_line(20);
        chips.set_column_spacing(4);
        chips.set_row_spacing(4);
        let chips_box = util::hbox(0);
        chips_box.append(&chips);
        chips_box.set_visible(false);
        composer.append(&chips_box);
        let input = gtk::TextView::new();
        input.set_wrap_mode(gtk::WrapMode::WordChar);
        input.set_accepts_tab(false);
        input.set_top_margin(6);
        input.set_bottom_margin(6);
        input.set_left_margin(6);
        input.set_right_margin(6);
        input.add_css_class("ln-agent-input");
        let isw = gtk::ScrolledWindow::new();
        isw.set_child(Some(&input));
        isw.set_hscrollbar_policy(gtk::PolicyType::Never);
        isw.set_propagate_natural_height(true);
        isw.set_min_content_height(44);
        isw.set_max_content_height(220);
        let iov = gtk::Overlay::new();
        iov.set_child(Some(&isw));
        let placeholder = gtk::Label::new(Some(&tr("agent.placeholder")));
        placeholder.add_css_class("ln-faint");
        placeholder.set_xalign(0.0);
        placeholder.set_valign(gtk::Align::Start);
        placeholder.set_wrap(true);
        placeholder.set_margin_start(8);
        placeholder.set_margin_end(8);
        placeholder.set_margin_top(6);
        placeholder.set_can_target(false);
        iov.add_overlay(&placeholder);
        composer.append(&iov);
        let bar = util::hbox(4);
        let mode_btn = gtk::Button::new();
        mode_btn.add_css_class("ln-flat");
        mode_btn.add_css_class("ln-small");
        bar.append(&mode_btn);
        bar.append(&util::spacer());
        let ring = gtk::DrawingArea::new();
        ring.set_content_width(46);
        ring.set_content_height(18);
        ring.set_valign(gtk::Align::Center);
        bar.append(&ring);
        let model_btn = gtk::Button::new();
        model_btn.add_css_class("ln-flat");
        model_btn.add_css_class("ln-small");
        bar.append(&model_btn);
        let send_btn = gtk::Button::new();
        send_btn.add_css_class("suggested-action");
        send_btn.add_css_class("ln-agent-send");
        send_btn.set_valign(gtk::Align::Center);
        bar.append(&send_btn);
        composer.append(&bar);
        chat.append(&composer);
        stack.add_named(&chat, Some("chat"));
        stack.set_visible_child_name("chat");

        let p = Rc::new(AgentPanel {
            root,
            title,
            list_btn,
            stack,
            conv_list,
            empty_box,
            scroller,
            msgs,
            earlier,
            live_box,
            live_md,
            live_extra,
            tail,
            inter_box,
            plan_box,
            chips: chips_box,
            input,
            placeholder,
            mode_btn,
            model_btn,
            ring,
            send_btn,
            st: RefCell::new(State { effort: "high".into(), mode: "ask_destructive".into(), ready: true, budget: 160000, limit: PAGE, plan_open: true, ..Default::default() }),
            rendered: RefCell::new(Vec::new()),
            stick: Cell::new(true),
            poll: RefCell::new(None),
            preedit: Cell::new(false),
            me: RefCell::new(Weak::new()),
        });
        p.me.replace(Rc::downgrade(&p));
        PANEL.with(|x| x.replace(Rc::downgrade(&p)));
        p.wire(&new_btn, &close_btn, &chips);
        p.render_sender();
        p
    }

    fn weak(&self) -> Weak<AgentPanel> {
        self.me.borrow().clone()
    }

    fn chips_flow(&self) -> Option<gtk::FlowBox> {
        self.chips.first_child().and_downcast::<gtk::FlowBox>()
    }

    fn wire(self: &Rc<Self>, new_btn: &gtk::Button, close_btn: &gtk::Button, _chips: &gtk::FlowBox) {
        let w = self.weak();
        self.list_btn.connect_toggled(move |b| {
            if let Some(p) = w.upgrade() {
                p.st.borrow_mut().list_open = b.is_active();
                if b.is_active() {
                    p.load_list();
                }
                p.render_stack();
            }
        });
        let w = self.weak();
        new_btn.connect_clicked(move |_| {
            if let Some(p) = w.upgrade() {
                p.list_btn.set_active(false);
                p.new_conversation();
            }
        });
        close_btn.connect_clicked(|_| {
            if let Some(m) = crate::app::main() {
                m.toggle_agent();
            }
        });
        let w = self.weak();
        self.earlier.connect_clicked(move |_| {
            if let Some(p) = w.upgrade() {
                p.st.borrow_mut().limit += PAGE;
                p.stick.set(false);
                p.render_messages(true);
            }
        });
        // 贴底：用户往上翻了就不自动滚到底
        let w = self.weak();
        self.scroller.vadjustment().connect_value_changed(move |a| {
            if let Some(p) = w.upgrade() {
                p.stick.set(a.upper() - a.value() - a.page_size() < 80.0);
            }
        });
        // 输入框：Enter 发送、Shift+Enter 换行（输入法组字时不拦）
        let w = self.weak();
        self.input.connect_preedit_changed(move |_, s| {
            if let Some(p) = w.upgrade() {
                p.preedit.set(!s.is_empty());
            }
        });
        let key = gtk::EventControllerKey::new();
        key.set_propagation_phase(gtk::PropagationPhase::Capture);
        let w = self.weak();
        key.connect_key_pressed(move |_, k, _, m| {
            let Some(p) = w.upgrade() else { return glib::Propagation::Proceed };
            if matches!(k, gdk::Key::Return | gdk::Key::KP_Enter) && !m.contains(gdk::ModifierType::SHIFT_MASK) && !p.preedit.get() {
                p.submit();
                return glib::Propagation::Stop;
            }
            if k == gdk::Key::v && m.contains(gdk::ModifierType::CONTROL_MASK) {
                p.paste_image();
            }
            glib::Propagation::Proceed
        });
        self.input.add_controller(key);
        let w = self.weak();
        self.input.buffer().connect_changed(move |b| {
            if let Some(p) = w.upgrade() {
                p.placeholder.set_visible(b.char_count() == 0);
                p.update_send();
            }
        });
        let w = self.weak();
        self.send_btn.connect_clicked(move |_| {
            if let Some(p) = w.upgrade() {
                if p.st.borrow().running {
                    p.stop();
                } else {
                    p.submit();
                }
            }
        });
        let w = self.weak();
        self.mode_btn.connect_clicked(move |b| {
            if let Some(p) = w.upgrade() {
                menu::popup_below(b, p.mode_menu());
            }
        });
        let w = self.weak();
        self.model_btn.connect_clicked(move |b| {
            if let Some(p) = w.upgrade() {
                menu::popup_below(b, p.model_menu());
            }
        });
        let w = self.weak();
        self.ring.set_draw_func(move |_, cr, _, h| {
            if let Some(p) = w.upgrade() {
                p.draw_ring(cr, h as f64);
            }
        });
        // 拖入：页面树的页面（ln-page:<id>）当引用，系统文件里的图片当附图
        let dt = gtk::DropTarget::new(glib::types::Type::STRING, gdk::DragAction::COPY | gdk::DragAction::MOVE);
        let w = self.weak();
        dt.connect_drop(move |_, v, _, _| {
            let Some(p) = w.upgrade() else { return false };
            let Ok(s) = v.get::<String>() else { return false };
            let Some(id) = s.strip_prefix("ln-page:") else { return false };
            let meta = ctx().page(id);
            let kind = match &meta {
                Some(m) if m.is_db() => "database",
                Some(m) if m.database_id.is_some() => "row",
                _ => "page",
            };
            p.add_ref_local(json!({"kind": kind, "id": id, "title": meta.as_ref().map(|m| m.title.clone()).unwrap_or_default(), "icon": meta.as_ref().map(|m| m.icon().to_string()).unwrap_or_default()}));
            true
        });
        self.root.add_controller(dt);
        let ft = gtk::DropTarget::new(gdk::FileList::static_type(), gdk::DragAction::COPY);
        let w = self.weak();
        ft.connect_drop(move |_, v, _, _| {
            let Some(p) = w.upgrade() else { return false };
            let Ok(list) = v.get::<gdk::FileList>() else { return false };
            let paths: Vec<std::path::PathBuf> = list.files().iter().filter_map(|f| f.path()).filter(|p| is_image(p)).take(4).collect();
            if paths.is_empty() {
                return false;
            }
            for path in paths {
                p.upload_image(path);
            }
            true
        });
        self.root.add_controller(ft);
        // 切换工作区：会话属于工作区，整份丢掉，面板显示时重新加载
        let w = self.weak();
        ctx().on(Topic::Active, move || {
            if let Some(p) = w.upgrade() {
                p.reset_all();
                if p.root.is_visible() {
                    p.on_shown();
                }
            }
        });
    }

    // ---------- 公开接口 ----------

    /// 面板显示：第一次显示时加载模型、会话列表并打开上次的会话。
    pub fn on_shown(&self) {
        let Some(p) = self.me.borrow().upgrade() else { return };
        let ws = ctx().active();
        if ws.is_empty() {
            return;
        }
        if p.st.borrow().loaded && p.st.borrow().ws == ws {
            p.input.grab_focus();
            return;
        }
        {
            let mut st = p.st.borrow_mut();
            st.loaded = true;
            st.ws = ws.clone();
        }
        glib::spawn_future_local(async move {
            p.load_models().await;
            p.load_list();
            let saved = ctx().setting_str(&format!("ui.linux_agent_conv_{ws}"), "");
            if !saved.is_empty() {
                if p.open(&saved).await.is_err() {
                    p.new_conversation();
                }
            }
            p.render_all();
            p.input.grab_focus();
        });
    }

    pub fn is_running(&self) -> bool {
        self.st.borrow().running
    }

    fn reset_all(&self) {
        self.stop_poll();
        {
            let mut st = self.st.borrow_mut();
            let refs = std::mem::take(&mut st.refs);
            *st = State { effort: "high".into(), mode: "ask_destructive".into(), ready: true, budget: 160000, limit: PAGE, plan_open: true, refs, ..Default::default() };
        }
        self.clear_messages();
        self.render_all();
    }

    fn clear_messages(&self) {
        self.rendered.borrow_mut().clear();
        util::clear_box(&self.msgs);
        self.live_md.clear();
        util::clear_box(&self.live_extra);
    }

    // ---------- 数据（同网页版 stores/agent.ts） ----------

    async fn load_models(&self) {
        let ws = ctx().active();
        match api::get(&ws, "/api/agent/models").await {
            Ok(r) => {
                let mut st = self.st.borrow_mut();
                st.ready = r.get("ready").and_then(Value::as_bool).unwrap_or(true);
                st.provider_error = api::s(&r, "error").to_string();
                st.models = api::arr(&r, "models").to_vec();
                st.default_model = api::s(&r, "default").to_string();
            }
            Err(e) => {
                let mut st = self.st.borrow_mut();
                st.ready = false;
                st.provider_error = e.text();
            }
        }
        self.render_stack();
        self.render_sender();
    }

    fn load_list(&self) {
        let w = self.weak();
        let ws = ctx().active();
        glib::spawn_future_local(async move {
            if let Ok(r) = api::get(&ws, "/api/agent/conversations").await {
                if let Some(p) = w.upgrade() {
                    p.st.borrow_mut().conversations = api::arr(&r, "conversations").to_vec();
                    p.render_list();
                }
            }
        });
    }

    fn reset_live(&self) {
        self.st.borrow_mut().live = Live::default();
    }

    async fn open(&self, id: &str) -> Result<(), crate::core::rpc::RpcError> {
        self.stop_poll();
        self.reset_live();
        {
            let mut st = self.st.borrow_mut();
            st.interactions.clear();
            st.error.clear();
            st.checkpoint = None;
            st.limit = PAGE;
            st.tool_status.clear();
        }
        self.clear_messages();
        let ws = ctx().active();
        let r = api::get(&ws, &format!("/api/agent/conversations/{}", api::enc(id))).await?;
        let active = r.get("active_run").cloned().unwrap_or(Value::Null);
        {
            let mut st = self.st.borrow_mut();
            st.current = id.to_string();
            st.messages = api::arr(&r, "messages").to_vec();
            let conv = r.get("conversation").cloned().unwrap_or(Value::Null);
            st.title = api::s(&conv, "title").to_string();
            let s = conv.get("settings").cloned().unwrap_or(Value::Null);
            st.model = api::s(&s, "model").to_string();
            st.effort = if api::s(&s, "effort").is_empty() { "high".into() } else { api::s(&s, "effort").to_string() };
            st.mode = if api::s(&s, "mode").is_empty() { "ask_destructive".into() } else { api::s(&s, "mode").to_string() };
            st.todos = api::arr(&r, "todos").to_vec();
            st.context = api::i(&r, "context");
            if active.is_null() {
                st.checkpoint = last_checkpoint(&r);
                st.running = false;
                st.run_id.clear();
            } else {
                st.run_id = api::s(&active, "id").to_string();
                st.running = true;
                st.interactions = api::arr(&active, "pending").to_vec();
            }
        }
        ctx().update_settings(json!({"ui": {format!("linux_agent_conv_{ws}"): id}}));
        self.stick.set(true);
        if !active.is_null() {
            let rid = api::s(&active, "id").to_string();
            self.connect(&rid, api::i(&active, "resume_from"), false).await;
        }
        self.render_all();
        Ok(())
    }

    async fn refresh_messages(&self) {
        let id = self.st.borrow().current.clone();
        if id.is_empty() {
            return;
        }
        let ws = ctx().active();
        if let Ok(r) = api::get(&ws, &format!("/api/agent/conversations/{}", api::enc(&id))).await {
            let mut st = self.st.borrow_mut();
            if st.current != id {
                return;
            }
            st.messages = api::arr(&r, "messages").to_vec();
            st.title = api::s(r.get("conversation").unwrap_or(&Value::Null), "title").to_string();
        }
    }

    fn new_conversation(&self) {
        self.stop_poll();
        {
            let mut st = self.st.borrow_mut();
            st.current.clear();
            st.messages.clear();
            st.title.clear();
            st.todos.clear();
            st.context = 0;
            st.checkpoint = None;
            st.run_id.clear();
            st.running = false;
            st.interactions.clear();
            st.error.clear();
            st.tool_status.clear();
        }
        self.reset_live();
        self.clear_messages();
        let ws = ctx().active();
        ctx().update_settings(json!({"ui": {format!("linux_agent_conv_{ws}"): ""}}));
        self.render_all();
        self.input.grab_focus();
    }

    fn input_text(&self) -> String {
        let b = self.input.buffer();
        b.text(&b.start_iter(), &b.end_iter(), false).trim().to_string()
    }

    fn submit(self: &Rc<Self>) {
        let text = self.input_text();
        {
            let st = self.st.borrow();
            if (text.is_empty() && st.refs.is_empty() && st.images.is_empty()) || st.busy || st.running {
                return;
            }
        }
        self.st.borrow_mut().busy = true;
        let p = self.clone();
        glib::spawn_future_local(async move {
            let r = p.send(&text).await;
            p.st.borrow_mut().busy = false;
            match r {
                Ok(()) => {
                    p.input.buffer().set_text("");
                    p.st.borrow_mut().images.clear();
                    p.render_sender();
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    async fn send(&self, text: &str) -> Result<(), crate::core::rpc::RpcError> {
        let ws = ctx().active();
        self.st.borrow_mut().error.clear();
        let settings = {
            let st = self.st.borrow();
            json!({"model": st.model, "effort": st.effort, "mode": st.mode})
        };
        if self.st.borrow().current.is_empty() {
            let r = api::post(&ws, "/api/agent/conversations", json!({"settings": settings})).await?;
            let id = r.get("conversation").map(|c| api::s(c, "id").to_string()).unwrap_or_default();
            self.st.borrow_mut().current = id.clone();
            ctx().update_settings(json!({"ui": {format!("linux_agent_conv_{ws}"): id}}));
        }
        let (cur, refs, images) = {
            let mut st = self.st.borrow_mut();
            let refs = std::mem::take(&mut st.refs);
            let images: Vec<Value> = st.images.iter().map(|(id, _)| json!({"file_id": id})).collect();
            (st.current.clone(), refs, images)
        };
        self.render_sender();
        let page = crate::app::main().and_then(|m| m.workbench.active_page()).map(|p| p.page_id()).unwrap_or_default();
        let r = api::post(
            &ws,
            &format!("/api/agent/conversations/{}/messages", api::enc(&cur)),
            json!({"text": text, "refs": refs, "images": images, "model": settings["model"], "effort": settings["effort"], "mode": settings["mode"], "current_page": page}),
        )
        .await?;
        let run = api::s(&r, "run_id").to_string();
        let start = {
            let st = self.st.borrow();
            !st.running || run != st.run_id
        };
        if start {
            {
                let mut st = self.st.borrow_mut();
                if let Some(m) = r.get("message") {
                    st.messages.push(m.clone());
                }
                st.run_id = run.clone();
                st.running = true;
                st.checkpoint = None;
            }
            self.reset_live();
            self.stick.set(true);
            self.render_all();
            self.connect(&run, 0, true).await;
        }
        self.load_list();
        Ok(())
    }

    /// 关注一个运行：`agent.watch` 从 after 补发并在之后推送；核心没有这个方法时改为轮询会话。
    async fn connect(&self, run: &str, after: i64, skip_echo: bool) {
        {
            let mut st = self.st.borrow_mut();
            st.last_seq = after;
            st.skip_echo = skip_echo;
        }
        let ws = ctx().active();
        let conv = self.st.borrow().current.clone();
        match call("agent.watch", json!({"ws": ws, "run_id": run, "after": after, "conversation_id": conv})).await {
            Ok(_) => {}
            Err(_) => self.start_poll(),
        }
    }

    fn start_poll(&self) {
        self.stop_poll();
        let w = self.weak();
        let id = glib::timeout_add_local(std::time::Duration::from_millis(1000), move || {
            let Some(p) = w.upgrade() else { return glib::ControlFlow::Break };
            glib::spawn_future_local(async move { p.poll_once().await });
            glib::ControlFlow::Continue
        });
        self.poll.replace(Some(id));
    }

    fn stop_poll(&self) {
        if let Some(id) = self.poll.borrow_mut().take() {
            id.remove();
        }
    }

    /// 轮询（兜底）：整条消息、待处理的审批 / 提问、计划与用量；运行结束时收尾。
    async fn poll_once(&self) {
        let id = self.st.borrow().current.clone();
        if id.is_empty() || !self.st.borrow().running {
            self.stop_poll();
            return;
        }
        let ws = ctx().active();
        let Ok(r) = api::get(&ws, &format!("/api/agent/conversations/{}", api::enc(&id))).await else { return };
        let active = r.get("active_run").cloned().unwrap_or(Value::Null);
        let done = {
            let mut st = self.st.borrow_mut();
            if st.current != id {
                return;
            }
            st.messages = api::arr(&r, "messages").to_vec();
            st.todos = api::arr(&r, "todos").to_vec();
            st.context = api::i(&r, "context");
            if active.is_null() {
                st.running = false;
                st.interactions.clear();
                st.checkpoint = last_checkpoint(&r);
                true
            } else {
                st.interactions = api::arr(&active, "pending").to_vec();
                false
            }
        };
        if done {
            self.stop_poll();
            self.load_list();
        }
        self.render_all();
    }

    /// 运行事件（同网页版 stores/agent.ts handle）。
    fn handle(self: &Rc<Self>, typ: &str, d: &Value) {
        let mut refresh = false;
        let mut finished = false;
        {
            let mut st = self.st.borrow_mut();
            let skip_echo = st.skip_echo;
            match typ {
                "user_message" => {
                    let id = api::s(d, "id");
                    let echo = skip_echo && st.messages.last().map(|m| api::s(m, "id") == id).unwrap_or(false);
                    if !st.messages.iter().any(|m| api::s(m, "id") == id) && !echo {
                        st.messages.push(d.clone());
                    }
                }
                "assistant_start" => {
                    st.live.active = true;
                    st.live.text.clear();
                    st.live.reasoning.clear();
                    st.live.tools.clear();
                    st.live.retry.clear();
                }
                "text" => st.live.text.push_str(api::s(d, "text")),
                "reasoning" => st.live.reasoning.push_str(api::s(d, "text")),
                "step_reset" => {
                    st.live.text.clear();
                    st.live.reasoning.clear();
                    st.live.tools.clear();
                }
                "retry" => {
                    st.live.retry = trf!("linux.agent.retry", error = api::s(d, "error"), wait = api::f(d, "wait").round() as i64, attempt = api::i(d, "attempt"));
                }
                "tool_start" => st.live.tools.push(json!({"call_id": d.get("call_id"), "name": d.get("name"), "title": d.get("title"), "status": "preparing"})),
                "tool_call" => {
                    let cid = api::s(d, "call_id").to_string();
                    if let Some(t) = st.live.tools.iter_mut().find(|t| api::s(t, "call_id") == cid) {
                        t["args"] = d.get("args").cloned().unwrap_or(Value::Null);
                        t["status"] = json!("running");
                    } else {
                        st.live.tools.push(json!({"call_id": cid, "name": d.get("name"), "title": d.get("title"), "args": d.get("args"), "status": "running"}));
                    }
                    st.tool_status.insert(cid.clone(), json!({"call_id": cid, "name": d.get("name"), "title": d.get("title"), "args": d.get("args"), "status": "running"}));
                }
                "tool_result" => {
                    let cid = api::s(d, "call_id").to_string();
                    let mut cur = st.tool_status.get(&cid).cloned().unwrap_or_else(|| json!({"call_id": cid, "name": d.get("name")}));
                    for k in ["status", "text", "data", "duration"] {
                        if let Some(v) = d.get(k) {
                            cur[k] = v.clone();
                        }
                    }
                    st.tool_status.insert(cid, cur);
                }
                "message_saved" => refresh = true,
                "approval" | "question" => {
                    let id = api::s(d, "id");
                    if !st.interactions.iter().any(|x| api::s(x, "id") == id) {
                        let mut it = d.clone();
                        it["kind"] = json!(typ);
                        st.interactions.push(it);
                    }
                }
                "interaction_done" => {
                    let id = api::s(d, "id").to_string();
                    st.interactions.retain(|x| api::s(x, "id") != id);
                }
                "todos" => st.todos = d.as_array().cloned().unwrap_or_default(),
                "usage" => {
                    st.context = api::i(d, "context");
                    let b = api::i(d, "budget");
                    if b > 0 {
                        st.budget = b;
                    }
                }
                "notice" => st.live.notice = api::s(d, "text").to_string(),
                "compaction_start" => st.live.compacting = true,
                "compaction_done" => st.live.compacting = false,
                "sub_start" => st.live.sub = api::s(d, "task").to_string(),
                "sub_progress" => {
                    let t = if api::s(d, "title").is_empty() { api::s(d, "tool") } else { api::s(d, "title") };
                    st.live.sub = format!("{} · {}", api::s(d, "task"), t);
                }
                "sub_done" => st.live.sub.clear(),
                "run_done" => {
                    st.running = false;
                    st.interactions.clear();
                    st.live.active = false;
                    if api::s(d, "status") == "error" {
                        st.error = if api::s(d, "error").is_empty() { tr("linux.agent.failed") } else { api::s(d, "error").to_string() };
                    }
                    let cp = api::s(d, "checkpoint_id").to_string();
                    if !cp.is_empty() {
                        st.checkpoint = Some((cp, api::i(d, "changed_pages")));
                    }
                    finished = true;
                }
                _ => {}
            }
        }
        if refresh || finished {
            let p = self.clone();
            let assistant = api::s(d, "role") == "assistant";
            glib::spawn_future_local(async move {
                p.refresh_messages().await;
                if finished || assistant {
                    p.reset_live();
                    if finished {
                        p.st.borrow_mut().tool_status.clear();
                    }
                }
                p.render_all();
            });
            if finished {
                self.load_list();
            }
        }
        match typ {
            "text" | "reasoning" | "tool_start" | "tool_call" | "tool_result" | "retry" | "notice" | "compaction_start" | "compaction_done" | "sub_start" | "sub_progress" | "sub_done" | "assistant_start" | "step_reset" => self.render_live(),
            "approval" | "question" | "interaction_done" => self.render_inter(),
            "todos" => self.render_plan(),
            "usage" => self.ring.queue_draw(),
            "user_message" => self.render_messages(false),
            _ => {}
        }
    }

    fn stop(&self) {
        let (ws, run) = (ctx().active(), self.st.borrow().run_id.clone());
        if run.is_empty() {
            return;
        }
        glib::spawn_future_local(async move {
            if let Err(e) = api::post(&ws, &format!("/api/agent/runs/{}/stop", api::enc(&run)), json!({})).await {
                util::toast_error(&e.text());
            }
        });
    }

    fn respond(&self, id: &str, body: Value) {
        let (ws, run) = (ctx().active(), self.st.borrow().run_id.clone());
        let w = self.weak();
        let id = id.to_string();
        glib::spawn_future_local(async move {
            let mut b = body;
            b["id"] = json!(id);
            match api::post(&ws, &format!("/api/agent/runs/{}/respond", api::enc(&run)), b).await {
                Ok(_) => {
                    if let Some(p) = w.upgrade() {
                        p.st.borrow_mut().interactions.retain(|x| api::s(x, "id") != id);
                        p.render_inter();
                    }
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    fn revert(&self) {
        let Some((cp, _)) = self.st.borrow().checkpoint.clone() else { return };
        let ws = ctx().active();
        let w = self.weak();
        glib::spawn_future_local(async move {
            match api::post(&ws, &format!("/api/agent/checkpoints/{}/revert", api::enc(&cp)), json!({})).await {
                Ok(r) => {
                    util::toast_ok(&trf!("agent.reverted", n = api::i(&r, "pages")));
                    if let Some(p) = w.upgrade() {
                        p.st.borrow_mut().checkpoint = None;
                        p.render_tail();
                    }
                    if let Some(m) = crate::app::main() {
                        m.workbench.reload_all();
                    }
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    fn save_settings(&self) {
        let (ws, cur, s) = {
            let st = self.st.borrow();
            (ctx().active(), st.current.clone(), json!({"model": st.model, "effort": st.effort, "mode": st.mode}))
        };
        self.render_sender();
        if cur.is_empty() {
            return;
        }
        glib::spawn_future_local(async move {
            if let Err(e) = api::patch(&ws, &format!("/api/agent/conversations/{}", api::enc(&cur)), json!({"settings": s})).await {
                util::toast_error(&e.text());
            }
        });
    }

    fn rename(&self, id: &str, old: &str) {
        let (id, old) = (id.to_string(), old.to_string());
        let w = self.weak();
        glib::spawn_future_local(async move {
            let Some(t) = dialogs::prompt(None, &tr("common.rename"), "", &old).await else { return };
            let t = t.trim().to_string();
            if t.is_empty() {
                return;
            }
            let ws = ctx().active();
            match api::patch(&ws, &format!("/api/agent/conversations/{}", api::enc(&id)), json!({"title": t})).await {
                Ok(_) => {
                    if let Some(p) = w.upgrade() {
                        if p.st.borrow().current == id {
                            p.st.borrow_mut().title = t;
                            p.render_head();
                        }
                        p.load_list();
                    }
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    fn remove(&self, id: &str, title: &str) {
        let (id, title) = (id.to_string(), title.to_string());
        let w = self.weak();
        glib::spawn_future_local(async move {
            if !dialogs::confirm(None, &tr("common.delete"), &title, &tr("common.delete"), true).await {
                return;
            }
            let ws = ctx().active();
            match api::del(&ws, &format!("/api/agent/conversations/{}", api::enc(&id))).await {
                Ok(_) => {
                    if let Some(p) = w.upgrade() {
                        if p.st.borrow().current == id {
                            p.new_conversation();
                        }
                        p.load_list();
                    }
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    // ---------- 引用与附图 ----------

    fn add_ref_local(&self, r: Value) {
        let key = |x: &Value| format!("{}:{}:{}", api::s(x, "kind"), api::s(x, "id"), api::s(x, "text").chars().take(40).collect::<String>());
        {
            let mut st = self.st.borrow_mut();
            if !st.refs.iter().any(|x| key(x) == key(&r)) {
                st.refs.push(r);
            }
        }
        self.render_sender();
    }

    fn upload_image(&self, path: std::path::PathBuf) {
        let ws = ctx().active();
        let w = self.weak();
        glib::spawn_future_local(async move {
            match call("api.upload", json!({"ws": ws, "local_path": path.to_string_lossy()})).await {
                Ok(r) => {
                    let f = r.get("file").cloned().unwrap_or(r);
                    let id = api::s(&f, "id").to_string();
                    let name = api::s(&f, "name").to_string();
                    if let Some(p) = w.upgrade() {
                        if !id.is_empty() {
                            p.st.borrow_mut().images.push((id, name));
                            p.render_sender();
                        }
                    }
                }
                Err(e) => util::toast_error(&e.text()),
            }
        });
    }

    /// 粘贴图片：剪贴板里有位图时存成临时 PNG 再上传。
    fn paste_image(&self) {
        let Some(d) = gdk::Display::default() else { return };
        let cb = d.clipboard();
        if !cb.formats().contains_type(gdk::Texture::static_type()) {
            return;
        }
        let w = self.weak();
        cb.read_texture_async(None::<&gtk::gio::Cancellable>, move |r| {
            let Ok(Some(tex)) = r else { return };
            let path = std::env::temp_dir().join(format!("lemon-note-paste-{}-{}.png", std::process::id(), crate::core::ctx::now_ms()));
            if tex.save_to_png(&path).is_err() {
                return;
            }
            if let Some(p) = w.upgrade() {
                p.upload_image(path);
            }
        });
    }

    // ---------- 渲染 ----------

    fn render_all(&self) {
        self.render_stack();
        self.render_head();
        self.render_messages(false);
        self.render_live();
        self.render_tail();
        self.render_inter();
        self.render_plan();
        self.render_sender();
    }

    fn render_stack(&self) {
        let (list_open, ready, err) = {
            let st = self.st.borrow();
            (st.list_open, st.ready, st.provider_error.clone())
        };
        if list_open {
            self.stack.set_visible_child_name("list");
        } else if !ready {
            util::clear_box(&self.empty_box);
            let img = icons::image("assistant", 28);
            img.add_css_class("ln-muted");
            self.empty_box.append(&img);
            let l = util::muted(&if err.is_empty() { tr("agent.noProvider") } else { err });
            l.set_justify(gtk::Justification::Center);
            l.set_max_width_chars(36);
            self.empty_box.append(&l);
            if ctx().is_admin() || ctx().active_ws().map(|w| w.is_vault()).unwrap_or(false) {
                let b = gtk::Button::with_label(&tr("settings.ai"));
                b.set_halign(gtk::Align::Center);
                b.connect_clicked(|_| crate::features::settings::open(Some("ai")));
                self.empty_box.append(&b);
            }
            self.stack.set_visible_child_name("empty");
        } else {
            self.stack.set_visible_child_name("chat");
        }
    }

    fn render_head(&self) {
        let t = self.st.borrow().title.clone();
        self.title.set_text(&if t.is_empty() { tr("agent.newChat") } else { t });
    }

    fn render_list(self: &Rc<Self>) {
        util::clear_box(&self.conv_list);
        let (list, cur) = {
            let st = self.st.borrow();
            (st.conversations.clone(), st.current.clone())
        };
        if list.is_empty() {
            let l = util::muted(&tr("common.none"));
            l.set_margin_top(20);
            l.set_halign(gtk::Align::Center);
            self.conv_list.append(&l);
            return;
        }
        for c in list {
            let id = api::s(&c, "id").to_string();
            let title = api::s(&c, "title").to_string();
            let row = util::hbox(6);
            row.add_css_class("ln-side-item");
            if id == cur {
                row.add_css_class("active");
            }
            if api::b(&c, "running") {
                let dot = util::hbox(0);
                dot.add_css_class("ln-dot");
                dot.add_css_class("syncing");
                dot.set_valign(gtk::Align::Center);
                row.append(&dot);
            }
            let l = gtk::Label::new(Some(&if title.is_empty() { tr("agent.newChat") } else { title.clone() }));
            l.set_xalign(0.0);
            l.set_hexpand(true);
            util::ellipsize(&l);
            row.append(&l);
            let tm = gtk::Label::new(Some(&util::format_relative(api::i(&c, "updated_at"))));
            tm.add_css_class("ln-faint");
            tm.add_css_class("ln-small");
            row.append(&tm);
            let acts = util::hbox(0);
            acts.add_css_class("ln-row-actions");
            let rn = util::icon_button("text", &tr("common.rename"));
            rn.add_css_class("ln-mini-btn");
            {
                let w = self.weak();
                let (id, title) = (id.clone(), title.clone());
                rn.connect_clicked(move |_| {
                    if let Some(p) = w.upgrade() {
                        p.rename(&id, &title);
                    }
                });
            }
            acts.append(&rn);
            let del = util::icon_button("trash", &tr("common.delete"));
            del.add_css_class("ln-mini-btn");
            {
                let w = self.weak();
                let (id, title) = (id.clone(), title.clone());
                del.connect_clicked(move |_| {
                    if let Some(p) = w.upgrade() {
                        p.remove(&id, &title);
                    }
                });
            }
            acts.append(&del);
            row.append(&acts);
            let g = gtk::GestureClick::new();
            let w = self.weak();
            g.connect_released(move |_, _, _, _| {
                let Some(p) = w.upgrade() else { return };
                p.list_btn.set_active(false);
                let id = id.clone();
                glib::spawn_future_local(async move {
                    if let Err(e) = p.open(&id).await {
                        util::toast_error(&e.text());
                    }
                });
            });
            row.add_controller(g);
            self.conv_list.append(&row);
        }
    }

    /// 工具结果按 call_id 挂到工具调用上（同网页版 MessageList.resultOf）。
    fn result_of(&self, call_id: &str, results: &HashMap<String, Value>) -> Value {
        let st = self.st.borrow();
        if let Some(r) = results.get(call_id) {
            let status = if api::s(r, "status").is_empty() {
                if api::b(r, "is_error") {
                    "error"
                } else {
                    "done"
                }
            } else {
                api::s(r, "status")
            };
            return json!({"status": status, "text": r.get("text"), "duration": r.get("duration"), "data": r.get("data")});
        }
        if let Some(l) = st.tool_status.get(call_id) {
            return l.clone();
        }
        json!({"status": if st.running { "running" } else { "interrupted" }})
    }

    /// 增量渲染消息：只重建签名变了的消息，只保留最近 `limit` 条的控件。
    fn render_messages(&self, force: bool) {
        let (msgs, limit) = {
            let st = self.st.borrow();
            (st.messages.clone(), st.limit)
        };
        let mut results: HashMap<String, Value> = HashMap::new();
        for m in &msgs {
            if api::s(m, "role") == "tool" {
                for p in api::arr(m, "parts") {
                    let cid = api::s(p, "call_id");
                    if !cid.is_empty() {
                        results.insert(cid.to_string(), p.clone());
                    }
                }
            }
        }
        let shown: Vec<&Value> = msgs.iter().filter(|m| api::s(m, "role") != "tool").collect();
        let start = shown.len().saturating_sub(limit);
        self.earlier.set_visible(start > 0);
        let shown = &shown[start..];
        let mut want: Vec<(String, String, &Value)> = Vec::new();
        for m in shown {
            let mut sig = m.to_string();
            for p in api::arr(m, "parts") {
                if api::s(p, "type") == "tool_call" {
                    sig.push_str(&self.result_of(api::s(p, "call_id"), &results).to_string());
                }
            }
            if api::s(m, "role") != "user" {
                let open: Vec<String> = self.st.borrow().open_reasoning.iter().filter(|k| k.starts_with(api::s(m, "id"))).cloned().collect();
                sig.push_str(&open.join(","));
            }
            want.push((api::s(m, "id").to_string(), sig, *m));
        }
        let unchanged = !force && {
            let r = self.rendered.borrow();
            r.len() == want.len() && r.iter().zip(want.iter()).all(|(a, b)| a.id == b.0 && a.sig == b.1)
        };
        if unchanged {
            return;
        }
        let old: Vec<Rendered> = std::mem::take(&mut *self.rendered.borrow_mut());
        let mut keep: HashMap<String, Rendered> = HashMap::new();
        for r in old {
            keep.insert(format!("{}\u{1}{}", r.id, r.sig), r);
        }
        util::clear_box(&self.msgs);
        let mut out = Vec::new();
        for (id, sig, m) in want {
            let r = match keep.remove(&format!("{id}\u{1}{sig}")) {
                Some(r) if !force => r,
                _ => Rendered { id: id.clone(), sig: sig.clone(), widget: self.build_message(m, &results), _t: Tracker::new("agent_message") },
            };
            self.msgs.append(&r.widget);
            out.push(r);
        }
        self.rendered.replace(out);
        self.scroll_bottom();
    }

    fn build_message(&self, m: &Value, results: &HashMap<String, Value>) -> gtk::Widget {
        let parts = api::arr(m, "parts");
        if api::s(m, "role") == "user" {
            let wrap = util::hbox(0);
            wrap.set_halign(gtk::Align::End);
            let bubble = util::vbox(6);
            bubble.add_css_class("ln-user-bubble");
            if let Some(first) = parts.first() {
                let refs = api::arr(first, "refs");
                if !refs.is_empty() {
                    let fb = gtk::FlowBox::new();
                    fb.set_selection_mode(gtk::SelectionMode::None);
                    fb.set_max_children_per_line(10);
                    for r in refs {
                        fb.insert(&ref_chip(r, None), -1);
                    }
                    bubble.append(&fb);
                }
                let text = api::s(first, "text");
                if !text.is_empty() {
                    let l = gtk::Label::new(Some(text));
                    l.set_wrap(true);
                    l.set_wrap_mode(pango::WrapMode::WordChar);
                    l.set_xalign(0.0);
                    l.set_selectable(true);
                    l.set_max_width_chars(48);
                    bubble.append(&l);
                }
            }
            for p in parts.iter().filter(|p| api::s(p, "type") == "image") {
                let fid = p.get("data").map(|d| api::s(d, "file_id").to_string()).unwrap_or_default();
                if !fid.is_empty() {
                    bubble.append(&thumb(&fid, 160));
                }
            }
            wrap.append(&bubble);
            return wrap.upcast();
        }
        let col = util::vbox(6);
        let mid = api::s(m, "id").to_string();
        for (i, p) in parts.iter().enumerate() {
            match api::s(p, "type") {
                "reasoning" if !api::s(p, "text").is_empty() => {
                    let key = format!("{mid}{i}");
                    let open = self.st.borrow().open_reasoning.contains(&key);
                    let b = gtk::Button::new();
                    b.add_css_class("ln-flat");
                    b.set_halign(gtk::Align::Start);
                    let h = util::hbox(4);
                    h.append(&icons::image("sparkle", 13));
                    h.append(&gtk::Label::new(Some(&tr("agent.thinking"))));
                    h.append(&icons::image(if open { "chevron-up" } else { "chevron-down" }, 12));
                    b.set_child(Some(&h));
                    let w = self.weak();
                    b.connect_clicked(move |_| {
                        if let Some(pp) = w.upgrade() {
                            {
                                let mut st = pp.st.borrow_mut();
                                if !st.open_reasoning.remove(&key) {
                                    st.open_reasoning.insert(key.clone());
                                }
                            }
                            pp.stick.set(false);
                            pp.render_messages(false);
                        }
                    });
                    col.append(&b);
                    if open {
                        let l = gtk::Label::new(Some(api::s(p, "text")));
                        l.add_css_class("ln-thinking");
                        l.set_wrap(true);
                        l.set_wrap_mode(pango::WrapMode::WordChar);
                        l.set_xalign(0.0);
                        l.set_selectable(true);
                        col.append(&l);
                    }
                }
                "text" if !api::s(p, "text").is_empty() => {
                    col.append(&crate::widgets::markdown::render(api::s(p, "text")));
                }
                "tool_call" => {
                    let r = self.result_of(api::s(p, "call_id"), results);
                    let title = if api::s(p, "title").is_empty() { api::s(p, "name") } else { api::s(p, "title") };
                    col.append(&tool_row(api::s(p, "name"), title, p.get("args").unwrap_or(&Value::Null), &r));
                }
                _ => {}
            }
        }
        if let Some(e) = parts.iter().find(|p| api::s(p, "status") == "error" && p.get("data").map(|d| !api::s(d, "error").is_empty()).unwrap_or(false)) {
            col.append(&error_line(api::s(e.get("data").unwrap_or(&Value::Null), "error")));
        }
        col.upcast()
    }

    /// 运行中的区域：流式正文、思考中、工具、压缩、子智能体、重试、处理中。
    fn render_live(&self) {
        let st = self.st.borrow();
        let show = st.live.active || st.live.compacting || !st.live.sub.is_empty() || st.running;
        self.live_box.set_visible(show);
        util::clear_box(&self.live_extra);
        if !show {
            drop(st);
            self.live_md.clear();
            return;
        }
        let text = st.live.text.clone();
        if !st.live.reasoning.is_empty() && text.is_empty() {
            self.live_extra.append(&hint_row(&tr("agent.thinking"), true, false));
        }
        for t in &st.live.tools {
            let cid = api::s(t, "call_id");
            let cur = st.tool_status.get(cid).cloned().unwrap_or_else(|| t.clone());
            let status = if api::s(&cur, "status").is_empty() { api::s(t, "status") } else { api::s(&cur, "status") };
            let r = json!({"status": status, "text": cur.get("text"), "duration": cur.get("duration")});
            let title = if api::s(t, "title").is_empty() { api::s(t, "name") } else { api::s(t, "title") };
            self.live_extra.append(&tool_row(api::s(t, "name"), title, t.get("args").unwrap_or(&Value::Null), &r));
        }
        if st.live.compacting {
            self.live_extra.append(&hint_row(&tr("agent.compacting"), true, false));
        }
        if !st.live.sub.is_empty() {
            self.live_extra.append(&hint_row(&st.live.sub, true, false));
        }
        if !st.live.retry.is_empty() {
            self.live_extra.append(&hint_row(&st.live.retry, false, true));
        }
        if st.running && text.is_empty() && st.live.reasoning.is_empty() && st.live.tools.is_empty() && st.interactions.is_empty() {
            self.live_extra.append(&hint_row(&tr("agent.working"), true, false));
        }
        if !st.live.notice.is_empty() {
            let l = util::muted(&st.live.notice);
            l.add_css_class("ln-small");
            self.live_extra.append(&l);
        }
        drop(st);
        if text.is_empty() {
            self.live_md.clear();
        } else {
            self.live_md.set_text(&text, true);
        }
        self.scroll_bottom();
    }

    /// 消息列表末尾：欢迎语、出错、撤销本轮。
    fn render_tail(&self) {
        util::clear_box(&self.tail);
        let st = self.st.borrow();
        if !st.error.is_empty() {
            self.tail.append(&error_line(&st.error));
        }
        if st.messages.is_empty() && !st.running {
            let bx = util::vbox(8);
            bx.set_margin_top(40);
            bx.set_halign(gtk::Align::Center);
            let img = icons::image("assistant", 26);
            img.add_css_class("ln-faint");
            bx.append(&img);
            let l = util::muted(&tr("agent.welcome"));
            l.set_justify(gtk::Justification::Center);
            l.set_max_width_chars(34);
            bx.append(&l);
            self.tail.append(&bx);
        }
        if let (Some((_, n)), false) = (&st.checkpoint, st.running) {
            let row = util::hbox(8);
            row.add_css_class("ln-hintbox");
            let l = gtk::Label::new(Some(&trf!("agent.changedPages", n = n)));
            l.set_hexpand(true);
            l.set_xalign(0.0);
            row.append(&l);
            let b = util::button(Some("undo"), &tr("agent.revert"));
            b.add_css_class("ln-flat");
            let w = self.weak();
            b.connect_clicked(move |_| {
                if let Some(p) = w.upgrade() {
                    p.revert();
                }
            });
            row.append(&b);
            self.tail.append(&row);
        }
    }

    fn render_inter(&self) {
        util::clear_box(&self.inter_box);
        let list = self.st.borrow().interactions.clone();
        self.inter_box.set_visible(!list.is_empty());
        for it in list {
            self.inter_box.append(&self.interaction_card(&it));
        }
        self.render_live();
    }

    /// 审批卡片与提问卡片（同网页版 InteractionCard.vue）。
    fn interaction_card(&self, it: &Value) -> gtk::Widget {
        let card = util::vbox(8);
        card.add_css_class("ln-tool-card");
        card.add_css_class("ln-interaction");
        let id = api::s(it, "id").to_string();
        if api::s(it, "kind") == "approval" {
            let destructive = api::b(it, "destructive");
            let h = util::hbox(6);
            h.append(&icons::image(if destructive { "warning" } else { "shield" }, 15));
            let t = gtk::Label::new(Some(&tr("agent.approveTitle")));
            t.add_css_class("ln-bold");
            h.append(&t);
            card.append(&h);
            let title = if api::s(it, "title").is_empty() { api::s(it, "name") } else { api::s(it, "title") };
            let d = gtk::Label::new(Some(&tools::label(api::s(it, "name"), it.get("args").unwrap_or(&Value::Null), title)));
            d.set_wrap(true);
            d.set_xalign(0.0);
            card.append(&d);
            let reason = util::entry("", &tr("agent.denyReason"));
            card.append(&reason);
            let row = util::hbox(6);
            let deny = gtk::Button::with_label(&tr("agent.deny"));
            row.append(&deny);
            row.append(&util::spacer());
            let always = gtk::Button::with_label(&tr("agent.alwaysAllow"));
            always.add_css_class("ln-flat");
            row.append(&always);
            let allow = gtk::Button::with_label(&tr("agent.allow"));
            allow.add_css_class(if destructive { "destructive-action" } else { "suggested-action" });
            row.append(&allow);
            card.append(&row);
            for (b, approve, alw) in [(deny, false, false), (always, true, true), (allow, true, false)] {
                let w = self.weak();
                let id = id.clone();
                let reason = reason.clone();
                b.connect_clicked(move |b| {
                    b.set_sensitive(false);
                    if let Some(p) = w.upgrade() {
                        p.respond(&id, json!({"approve": approve, "always": alw, "answer": reason.text().to_string()}));
                    }
                });
            }
            return card.upcast();
        }
        // 提问
        let qs = api::arr(it, "questions").to_vec();
        let picks: Rc<RefCell<HashMap<usize, Vec<String>>>> = Rc::new(RefCell::new(HashMap::new()));
        let others: Rc<RefCell<Vec<gtk::Entry>>> = Rc::new(RefCell::new(Vec::new()));
        let submit = util::primary(&tr("agent.submit"));
        let check: Rc<dyn Fn()> = {
            let picks = picks.clone();
            let others = others.clone();
            let submit = submit.downgrade();
            let n = qs.len();
            Rc::new(move || {
                let ok = (0..n).all(|i| picks.borrow().get(&i).map(|v| !v.is_empty()).unwrap_or(false) || others.borrow().get(i).map(|e| !e.text().trim().is_empty()).unwrap_or(false));
                if let Some(s) = submit.upgrade() {
                    s.set_sensitive(ok);
                }
            })
        };
        for (qi, q) in qs.iter().enumerate() {
            let qt = gtk::Label::new(Some(api::s(q, "question")));
            qt.set_wrap(true);
            qt.set_xalign(0.0);
            qt.add_css_class("ln-bold");
            card.append(&qt);
            let multi = api::b(q, "multi");
            let opts = util::vbox(4);
            let mut buttons: Vec<gtk::ToggleButton> = Vec::new();
            for o in api::arr(q, "options") {
                let label = api::s(o, "label").to_string();
                let b = gtk::ToggleButton::new();
                b.add_css_class("ln-opt");
                let v = util::vbox(1);
                let l = gtk::Label::new(Some(&label));
                l.set_xalign(0.0);
                l.set_wrap(true);
                v.append(&l);
                if !api::s(o, "description").is_empty() {
                    let d = util::muted(api::s(o, "description"));
                    d.add_css_class("ln-small");
                    v.append(&d);
                }
                b.set_child(Some(&v));
                opts.append(&b);
                buttons.push(b);
            }
            let buttons = Rc::new(buttons);
            for (bi, b) in buttons.iter().enumerate() {
                let picks = picks.clone();
                let check = check.clone();
                let label = api::s(&api::arr(q, "options")[bi], "label").to_string();
                let all = Rc::downgrade(&buttons);
                b.connect_toggled(move |b| {
                    {
                        let mut pk = picks.borrow_mut();
                        let cur = pk.entry(qi).or_default();
                        if b.is_active() {
                            if !multi {
                                cur.clear();
                                if let Some(all) = all.upgrade() {
                                    for (j, o) in all.iter().enumerate() {
                                        if j != bi && o.is_active() {
                                            o.set_active(false);
                                        }
                                    }
                                }
                            }
                            if !cur.contains(&label) {
                                cur.push(label.clone());
                            }
                        } else {
                            cur.retain(|x| x != &label);
                        }
                    }
                    check();
                });
            }
            // 按钮列表要活得和卡片一样久
            let keep = buttons.clone();
            opts.connect_destroy(move |_| {
                let _ = &keep;
            });
            card.append(&opts);
            let other = util::entry("", &tr("agent.otherAnswer"));
            {
                let check = check.clone();
                other.connect_changed(move |_| check());
            }
            card.append(&other);
            others.borrow_mut().push(other);
        }
        let row = util::hbox(6);
        row.append(&util::spacer());
        row.append(&submit);
        card.append(&row);
        submit.set_sensitive(false);
        let w = self.weak();
        submit.connect_clicked(move |b| {
            let lines: Vec<String> = qs
                .iter()
                .enumerate()
                .map(|(i, q)| {
                    let mut a = picks.borrow().get(&i).cloned().unwrap_or_default();
                    if let Some(e) = others.borrow().get(i) {
                        let t = e.text().trim().to_string();
                        if !t.is_empty() {
                            a.push(t);
                        }
                    }
                    let head = if api::s(q, "header").is_empty() { api::s(q, "question") } else { api::s(q, "header") };
                    format!("{head}：{}", a.join("、"))
                })
                .collect();
            b.set_sensitive(false);
            if let Some(p) = w.upgrade() {
                p.respond(&id, json!({"answer": lines.join("\n")}));
            }
        });
        card.upcast()
    }

    /// 计划卡片（todo_write）。
    fn render_plan(&self) {
        util::clear_box(&self.plan_box);
        let (todos, open) = {
            let st = self.st.borrow();
            (st.todos.clone(), st.plan_open)
        };
        self.plan_box.set_visible(!todos.is_empty());
        if todos.is_empty() {
            return;
        }
        let done = todos.iter().filter(|t| api::s(t, "status") == "completed").count();
        let head = gtk::Button::new();
        head.add_css_class("ln-flat");
        let h = util::hbox(6);
        h.append(&icons::image("list-check", 14));
        let l = gtk::Label::new(Some(&format!("{} {done}/{}", tr("agent.plan"), todos.len())));
        l.set_hexpand(true);
        l.set_xalign(0.0);
        h.append(&l);
        h.append(&icons::image(if open { "chevron-down" } else { "chevron-up" }, 12));
        head.set_child(Some(&h));
        let w = self.weak();
        head.connect_clicked(move |_| {
            if let Some(p) = w.upgrade() {
                let v = !p.st.borrow().plan_open;
                p.st.borrow_mut().plan_open = v;
                p.render_plan();
            }
        });
        self.plan_box.append(&head);
        if open {
            let body = util::vbox(2);
            body.add_css_class("ln-plan");
            for t in &todos {
                let row = util::hbox(8);
                let st = api::s(t, "status");
                let mark: gtk::Widget = match st {
                    "completed" => icons::image("check", 12).upcast(),
                    "in_progress" => {
                        let d = util::hbox(0);
                        d.add_css_class("ln-dot");
                        d.add_css_class("syncing");
                        d.set_valign(gtk::Align::Center);
                        d.upcast()
                    }
                    _ => icons::image("checkbox", 12).upcast(),
                };
                mark.set_size_request(14, 14);
                row.append(&mark);
                let l = gtk::Label::new(Some(api::s(t, "content")));
                l.set_wrap(true);
                l.set_xalign(0.0);
                if st == "completed" {
                    l.add_css_class("ln-faint");
                    l.set_markup(&format!("<s>{}</s>", glib::markup_escape_text(api::s(t, "content"))));
                } else if st == "in_progress" {
                    l.add_css_class("ln-bold");
                }
                row.append(&l);
                body.append(&row);
            }
            self.plan_box.append(&body);
        }
    }

    /// 输入框下方：引用胶囊、附图、权限模式、模型、发送 / 停止。
    fn render_sender(&self) {
        if let Some(fb) = self.chips_flow() {
            while let Some(c) = fb.first_child() {
                fb.remove(&c);
            }
            let st = self.st.borrow();
            for (i, r) in st.refs.iter().enumerate() {
                let w = self.weak();
                fb.insert(
                    &ref_chip(
                        r,
                        Some(Box::new(move || {
                            if let Some(p) = w.upgrade() {
                                let mut s = p.st.borrow_mut();
                                if i < s.refs.len() {
                                    s.refs.remove(i);
                                }
                                drop(s);
                                p.render_sender();
                            }
                        })),
                    ),
                    -1,
                );
            }
            for (i, (id, _)) in st.images.iter().enumerate() {
                let h = util::hbox(2);
                h.append(&thumb(id, 40));
                let x = util::icon_button("close", &tr("common.remove"));
                x.add_css_class("ln-mini-btn");
                let w = self.weak();
                x.connect_clicked(move |_| {
                    if let Some(p) = w.upgrade() {
                        let mut s = p.st.borrow_mut();
                        if i < s.images.len() {
                            s.images.remove(i);
                        }
                        drop(s);
                        p.render_sender();
                    }
                });
                h.append(&x);
                fb.insert(&h, -1);
            }
            self.chips.set_visible(!st.refs.is_empty() || !st.images.is_empty());
        }
        let st = self.st.borrow();
        let mode_label = mode_items().iter().find(|(v, _, _)| *v == st.mode).map(|(_, k, _)| tr(k)).unwrap_or_default();
        let mh = util::hbox(4);
        mh.append(&icons::image("shield", 13));
        mh.append(&gtk::Label::new(Some(&mode_label)));
        mh.append(&icons::image("chevron-down", 11));
        self.mode_btn.set_child(Some(&mh));
        let mid = if st.model.is_empty() { st.default_model.clone() } else { st.model.clone() };
        let model = st.models.iter().find(|m| api::s(m, "id") == mid).cloned();
        let efforts: Vec<String> = model.as_ref().map(|m| api::arr(m, "efforts").iter().filter_map(Value::as_str).filter(|e| *e != "default").map(String::from).collect()).unwrap_or_default();
        let name = model.as_ref().map(|m| api::s(m, "name").to_string()).filter(|s| !s.is_empty()).unwrap_or_else(|| if mid.is_empty() { "…".into() } else { mid.clone() });
        let short = if efforts.is_empty() { name } else { format!("{name} · {}", effort_name(if st.effort.is_empty() { "high" } else { &st.effort })) };
        let bh = util::hbox(4);
        let l = gtk::Label::new(Some(&short));
        util::ellipsize(&l);
        l.set_max_width_chars(18);
        bh.append(&l);
        bh.append(&icons::image("chevron-down", 11));
        self.model_btn.set_child(Some(&bh));
        self.ring.set_tooltip_text(Some(&trf!("agent.contextTip", used = st.context, budget = st.budget)));
        self.ring.queue_draw();
        let running = st.running;
        drop(st);
        self.send_btn.set_child(Some(&icons::image(if running { "stop" } else { "send" }, 15)));
        self.send_btn.set_tooltip_text(Some(&tr(if running { "agent.stop" } else { "agent.send" })));
        if running {
            self.send_btn.remove_css_class("suggested-action");
            self.send_btn.add_css_class("destructive-action");
        } else {
            self.send_btn.remove_css_class("destructive-action");
            self.send_btn.add_css_class("suggested-action");
        }
        self.update_send();
    }

    fn update_send(&self) {
        let st = self.st.borrow();
        let ok = st.running || !self.input_text().is_empty() || !st.refs.is_empty() || !st.images.is_empty();
        self.send_btn.set_sensitive(ok);
    }

    fn mode_menu(&self) -> Vec<Item> {
        let cur = self.st.borrow().mode.clone();
        mode_items()
            .iter()
            .map(|(v, k, icon)| {
                let w = self.weak();
                let v = v.to_string();
                Item::check(k, icon, cur == v, move || {
                    if let Some(p) = w.upgrade() {
                        p.st.borrow_mut().mode = v.clone();
                        p.save_settings();
                    }
                })
            })
            .collect()
    }

    fn model_menu(&self) -> Vec<Item> {
        let st = self.st.borrow();
        let mid = if st.model.is_empty() { st.default_model.clone() } else { st.model.clone() };
        let mut items = Vec::new();
        let model = st.models.iter().find(|m| api::s(m, "id") == mid).cloned();
        let efforts: Vec<String> = model.as_ref().map(|m| api::arr(m, "efforts").iter().filter_map(Value::as_str).filter(|e| *e != "default").map(String::from).collect()).unwrap_or_default();
        if !efforts.is_empty() {
            items.push(Item::heading("agent.effort"));
            for e in efforts {
                let w = self.weak();
                let on = st.effort == e;
                items.push(Item::check(&effort_name(&e), "", on, move || {
                    if let Some(p) = w.upgrade() {
                        p.st.borrow_mut().effort = e.clone();
                        p.save_settings();
                    }
                }));
            }
            items.push(Item::separator());
            items.push(Item::heading("agent.model"));
        }
        for m in &st.models {
            let id = api::s(m, "id").to_string();
            let name = if api::s(m, "name").is_empty() { id.clone() } else { api::s(m, "name").to_string() };
            let w = self.weak();
            let on = id == mid;
            let it = Item::check(&name, "", on, move || {
                if let Some(p) = w.upgrade() {
                    p.st.borrow_mut().model = id.clone();
                    p.save_settings();
                }
            });
            items.push(if api::b(m, "vision") { it.with_hint(&tr("linux.agent.vision")) } else { it });
        }
        if items.is_empty() {
            items.push(Item::heading("common.none"));
        }
        items
    }

    /// 上下文用量环（同网页版 ContextRing.vue）：18×18 的圆环 + 百分比。
    fn draw_ring(&self, cr: &gtk::cairo::Context, h: f64) {
        let (ctx_used, budget) = {
            let st = self.st.borrow();
            (st.context, st.budget.max(1))
        };
        let pct = ((ctx_used as f64 / budget as f64) * 100.0).round().min(100.0);
        let (cx, cy, r) = (9.0, h / 2.0, 7.0);
        let bg = palette::color("border-strong");
        cr.set_line_width(2.0);
        cr.set_source_rgba(bg.red() as f64, bg.green() as f64, bg.blue() as f64, bg.alpha() as f64);
        cr.arc(cx, cy, r, 0.0, std::f64::consts::TAU);
        let _ = cr.stroke();
        let fg = if pct > 80.0 { palette::color("warning") } else { palette::color("accent") };
        cr.set_source_rgba(fg.red() as f64, fg.green() as f64, fg.blue() as f64, 1.0);
        let start = -std::f64::consts::FRAC_PI_2;
        cr.arc(cx, cy, r, start, start + std::f64::consts::TAU * pct / 100.0);
        let _ = cr.stroke();
        let tc = palette::color("text-3");
        cr.set_source_rgba(tc.red() as f64, tc.green() as f64, tc.blue() as f64, 1.0);
        let layout = pangocairo::functions::create_layout(cr);
        let mut fd = pango::FontDescription::new();
        fd.set_absolute_size(10.5 * pango::SCALE as f64);
        layout.set_font_description(Some(&fd));
        layout.set_text(&format!("{pct}%"));
        let (_, lh) = layout.pixel_size();
        cr.move_to(20.0, (h - lh as f64) / 2.0);
        pangocairo::functions::show_layout(cr, &layout);
    }

    fn scroll_bottom(&self) {
        if !self.stick.get() {
            return;
        }
        let sw = self.scroller.downgrade();
        glib::idle_add_local_once(move || {
            if let Some(sw) = sw.upgrade() {
                let a = sw.vadjustment();
                a.set_value(a.upper() - a.page_size());
            }
        });
    }
}

impl Drop for AgentPanel {
    fn drop(&mut self) {
        if let Some(id) = self.poll.borrow_mut().take() {
            id.remove();
        }
    }
}

fn mode_items() -> [(&'static str, &'static str, &'static str); 4] {
    [("plan", "agent.modePlan", "eye"), ("ask_all", "agent.modeAskAll", "shield"), ("ask_destructive", "agent.modeAskDestructive", "warning"), ("auto", "agent.modeAuto", "sparkle")]
}

fn effort_name(e: &str) -> String {
    let k = match e {
        "none" => "agent.effortNone",
        "minimal" => "agent.effortMin",
        "low" => "agent.effortLow",
        "medium" => "agent.effortMid",
        "high" => "agent.effortHigh",
        "xhigh" => "agent.effortXHigh",
        "max" => "agent.effortMax",
        _ => return e.to_string(),
    };
    tr(k)
}

/// 会话里最近一个没撤销的检查点（同网页版 open 里的 lastCheckpoint）。
fn last_checkpoint(r: &Value) -> Option<(String, i64)> {
    let cp = api::arr(r, "checkpoints").iter().filter(|c| c.get("reverted_at").map(|v| v.is_null() || v.as_i64() == Some(0)).unwrap_or(true)).last()?.clone();
    let changes: Value = match cp.get("changes") {
        Some(Value::String(s)) => serde_json::from_str(s).unwrap_or(Value::Null),
        Some(v) => v.clone(),
        None => Value::Null,
    };
    let n = changes.get("pages").and_then(Value::as_object).map(|o| o.len()).unwrap_or(0) as i64;
    Some((api::s(&cp, "id").to_string(), n))
}

fn is_image(p: &std::path::Path) -> bool {
    matches!(p.extension().and_then(|e| e.to_str()).map(|e| e.to_ascii_lowercase()).as_deref(), Some("png" | "jpg" | "jpeg" | "gif" | "webp" | "bmp"))
}

fn hint_row(text: &str, spin: bool, warn: bool) -> gtk::Widget {
    let h = util::hbox(6);
    if spin {
        let s = util::spinner();
        s.set_size_request(12, 12);
        h.append(&s);
    }
    let l = gtk::Label::new(Some(text));
    l.set_xalign(0.0);
    l.set_wrap(true);
    l.add_css_class(if warn { "ln-warning" } else { "ln-muted" });
    l.add_css_class("ln-small");
    h.append(&l);
    h.upcast()
}

fn error_line(text: &str) -> gtk::Widget {
    let h = util::hbox(6);
    h.add_css_class("ln-errorbox");
    h.append(&icons::image("warning", 14));
    let l = gtk::Label::new(Some(text));
    l.set_wrap(true);
    l.set_xalign(0.0);
    l.set_selectable(true);
    h.append(&l);
    h.upcast()
}

/// 附件缩略图。
fn thumb(file_id: &str, size: i32) -> gtk::Widget {
    let pic = gtk::Picture::new();
    pic.set_size_request(size, size);
    pic.set_can_shrink(true);
    let ws = ctx().active();
    let id = file_id.to_string();
    let pw = pic.downgrade();
    glib::spawn_future_local(async move {
        let scale = pw.upgrade().map(|p| p.scale_factor()).unwrap_or(1);
        if let Some(t) = crate::widgets::image::load(&ws, &id, size, scale, "agent").await {
            if let Some(p) = pw.upgrade() {
                p.set_paintable(Some(&t));
            }
        }
    });
    pic.upcast()
}

/// 引用胶囊（同网页版 RefChip.vue）：类别 + 图标 + 标题（选中段落显示前 24 个字）；点击打开页面；可删除。
fn ref_chip(r: &Value, on_remove: Option<Box<dyn Fn()>>) -> gtk::Widget {
    let kind = api::s(r, "kind").to_string();
    let chip = util::hbox(4);
    chip.add_css_class("ln-pill");
    chip.add_css_class("ln-ref-chip");
    let tag = gtk::Label::new(Some(&tr(&format!("linux.agent.ref.{kind}"))));
    tag.add_css_class("ln-faint");
    tag.add_css_class("ln-small");
    chip.append(&tag);
    if matches!(kind.as_str(), "page" | "database" | "row") {
        chip.append(&pageicon::icon_widget_kind(api::s(r, "icon"), if kind == "database" { "database" } else { "page" }, 13));
    }
    let label = if kind == "selection" {
        let t: String = api::s(r, "text").split_whitespace().collect::<Vec<_>>().join(" ");
        let short: String = t.chars().take(24).collect();
        if t.chars().count() > 24 {
            format!("{short}…")
        } else {
            short
        }
    } else if api::s(r, "title").is_empty() {
        tr("common.untitled")
    } else {
        api::s(r, "title").to_string()
    };
    let l = gtk::Label::new(Some(&label));
    util::ellipsize(&l);
    l.set_max_width_chars(22);
    chip.append(&l);
    chip.set_tooltip_text(Some(if kind == "selection" { api::s(r, "text") } else { api::s(r, "title") }));
    if let Some(f) = on_remove {
        let x = util::icon_button("close", &tr("common.remove"));
        x.add_css_class("ln-mini-btn");
        x.connect_clicked(move |_| f());
        chip.append(&x);
    }
    let page = if kind == "selection" { api::s(r, "pageId").to_string() } else { api::s(r, "id").to_string() };
    if !page.is_empty() {
        let g = gtk::GestureClick::new();
        g.connect_released(move |_, _, _, _| {
            if let Some(m) = crate::app::main() {
                m.workbench.open_page(&page, false);
            }
        });
        chip.add_controller(g);
    }
    chip.upcast()
}

/// 工具调用卡片（同网页版 ToolRow.vue）：状态、一句话描述、耗时；展开看参数 / 修改差异 / 结果。
fn tool_row(name: &str, title: &str, args: &Value, r: &Value) -> gtk::Widget {
    let status = api::s(r, "status").to_string();
    let card = util::vbox(0);
    card.add_css_class("ln-tool-card");
    if matches!(status.as_str(), "error" | "denied") {
        card.add_css_class("error");
    }
    let head = gtk::Button::new();
    head.add_css_class("ln-flat");
    let h = util::hbox(6);
    if matches!(status.as_str(), "running" | "preparing") {
        let s = util::spinner();
        s.set_size_request(13, 13);
        h.append(&s);
    } else {
        let icon = match status.as_str() {
            "done" => "success",
            "error" => "warning",
            _ => "error",
        };
        let img = icons::image(icon, 14);
        if status != "done" {
            img.add_css_class("ln-danger");
        }
        h.append(&img);
    }
    let l = gtk::Label::new(Some(&tools::label(name, args, title)));
    l.set_xalign(0.0);
    l.set_hexpand(true);
    util::ellipsize(&l);
    h.append(&l);
    let dur = api::f(r, "duration");
    if dur > 1500.0 {
        let d = gtk::Label::new(Some(&format!("{:.1}s", dur / 1000.0)));
        d.add_css_class("ln-faint");
        d.add_css_class("ln-small");
        h.append(&d);
    }
    let chev = icons::image("chevron-down", 13);
    h.append(&chev);
    head.set_child(Some(&h));
    card.append(&head);
    let body = util::vbox(4);
    body.set_visible(false);
    body.set_margin_start(6);
    body.set_margin_end(6);
    body.set_margin_bottom(6);
    let edits = if name == "edit_page" { api::arr(args, "edits").to_vec() } else { vec![] };
    let pre = |text: &str, class: &str| {
        let l = gtk::Label::new(Some(text));
        l.add_css_class("ln-md-code");
        if !class.is_empty() {
            l.add_css_class(class);
        }
        l.set_xalign(0.0);
        l.set_wrap(true);
        l.set_wrap_mode(pango::WrapMode::WordChar);
        l.set_selectable(true);
        l.set_max_width_chars(60);
        l
    };
    if !edits.is_empty() {
        for e in &edits {
            body.append(&pre(api::s(e, "old_string"), "ln-diff-del"));
            body.append(&pre(api::s(e, "new_string"), "ln-diff-add"));
        }
    } else if !args.is_null() {
        let text = if name == "write_page" || name == "create_pages" {
            let c = api::s(args, "content").to_string();
            if !c.is_empty() {
                c
            } else {
                api::arr(args, "pages").iter().map(|p| format!("# {}\n{}", api::s(p, "title"), api::s(p, "content"))).collect::<Vec<_>>().join("\n\n")
            }
        } else {
            serde_json::to_string_pretty(args).unwrap_or_default()
        };
        // 太长的参数只显示前一段，避免一次建巨大的文字控件
        let text: String = text.chars().take(8000).collect();
        body.append(&pre(&text, ""));
    }
    let res = api::s(r, "text");
    if !res.is_empty() {
        let res: String = res.chars().take(8000).collect();
        body.append(&pre(&res, if matches!(status.as_str(), "error" | "denied") { "ln-danger" } else { "" }));
    }
    card.append(&body);
    let bw = body.downgrade();
    let cw = chev.downgrade();
    head.connect_clicked(move |_| {
        if let Some(b) = bw.upgrade() {
            let v = !b.is_visible();
            b.set_visible(v);
            if let Some(c) = cw.upgrade() {
                icons::set_image(&c, if v { "chevron-up" } else { "chevron-down" });
            }
        }
    });
    card.upcast()
}

// ---------- 全局入口 ----------

/// 核心转来的引擎实时消息：运行事件交给面板，界面工具在这里执行。
pub fn on_ws_event(ws: &str, msg: &Value) {
    if ws != ctx().active() {
        return;
    }
    let kind = msg.get("type").and_then(Value::as_str).unwrap_or("");
    let data = msg.get("data").cloned().unwrap_or(Value::Null);
    match kind {
        "client_tool" | "agent.client_tool" | "client_call" => tools::handle_client_tool(ws, &data),
        "run_event" => {
            let Some(p) = panel() else { return };
            let run = api::s(&data, "run_id").to_string();
            let seq = api::i(&data, "seq");
            {
                let mut st = p.st.borrow_mut();
                if run.is_empty() || run != st.run_id {
                    return;
                }
                if seq > 0 {
                    if seq <= st.last_seq {
                        return;
                    }
                    st.last_seq = seq;
                }
            }
            let typ = api::s(&data, "type").to_string();
            let d = data.get("data").cloned().unwrap_or(Value::Null);
            p.handle(&typ, &d);
        }
        _ => {}
    }
}

/// 把引用加到聊天（页面树「添加到聊天」、选中文字「添加到聊天」、块菜单），并打开面板。
/// 引用的结构同网页版 ChatRef：`{kind: page|database|row|selection|file|view, id, title, icon?, pageId?, blockIds?, text?, viewId?}`。
pub fn add_ref(r: Value) {
    if let Some(p) = panel() {
        p.add_ref_local(r);
    }
    if let Some(m) = crate::app::main() {
        m.show_agent();
    }
}
