//! 弹出菜单（§14.3：bg-elev、阴影、圆角 6、菜单项高 28）：图标 + 文字 + 快捷键提示，可勾选、危险色、分组标题、
//! 二级菜单。GTK 自带的 GMenu 不能放核心图标，这里用 GtkPopover + 按钮列表自己排。
//!
//! 用法：`menu::popup_at(&widget, x, y, items)`、`menu::attach_context(&widget, || items)`（右键）、
//! `menu::button(child, || items)`（点击弹出的按钮）。

use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};

use crate::core::{icons, tr};

type Run = Rc<dyn Fn()>;

pub enum Item {
    Action { label: String, icon: String, hint: String, checked: Option<bool>, danger: bool, disabled: bool, run: Run },
    Sub { label: String, icon: String, items: Rc<dyn Fn() -> Vec<Item>> },
    Separator,
    Heading(String),
    /// 任意控件（颜色网格等）
    Custom(gtk::Widget),
}

impl Item {
    /// 文案键或直接文字（键找不到时 tr 返回键本身，所以带空格或中文的直接文字也能用）。
    pub fn new(label: &str, icon: &str, run: impl Fn() + 'static) -> Item {
        Item::Action { label: text_of(label), icon: icon.into(), hint: String::new(), checked: None, danger: false, disabled: false, run: Rc::new(run) }
    }

    pub fn text(label: &str, icon: &str, run: impl Fn() + 'static) -> Item {
        Item::Action { label: label.into(), icon: icon.into(), hint: String::new(), checked: None, danger: false, disabled: false, run: Rc::new(run) }
    }

    pub fn danger(label: &str, icon: &str, run: impl Fn() + 'static) -> Item {
        Item::Action { label: text_of(label), icon: icon.into(), hint: String::new(), checked: None, danger: true, disabled: false, run: Rc::new(run) }
    }

    pub fn check(label: &str, icon: &str, on: bool, run: impl Fn() + 'static) -> Item {
        Item::Action { label: text_of(label), icon: icon.into(), hint: String::new(), checked: Some(on), danger: false, disabled: false, run: Rc::new(run) }
    }

    pub fn sub(label: &str, icon: &str, items: impl Fn() -> Vec<Item> + 'static) -> Item {
        Item::Sub { label: text_of(label), icon: icon.into(), items: Rc::new(items) }
    }

    pub fn separator() -> Item {
        Item::Separator
    }

    pub fn heading(label: &str) -> Item {
        Item::Heading(text_of(label))
    }

    pub fn with_hint(mut self, h: &str) -> Item {
        if let Item::Action { hint, .. } = &mut self {
            *hint = h.to_string();
        }
        self
    }

    pub fn disabled(mut self, d: bool) -> Item {
        if let Item::Action { disabled, .. } = &mut self {
            *disabled = d;
        }
        self
    }
}

fn text_of(label: &str) -> String {
    if label.contains('.') && !label.contains(' ') && label.is_ascii() {
        tr(label)
    } else {
        label.to_string()
    }
}

/// 建一个菜单弹层（挂在 `parent` 上）。
pub fn build(parent: &impl IsA<gtk::Widget>, items: Vec<Item>) -> gtk::Popover {
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_has_arrow(false);
    pop.set_parent(parent);
    let bx = gtk::Box::new(gtk::Orientation::Vertical, 0);
    bx.set_size_request(200, -1);
    fill(&pop, &bx, items);
    let sw = gtk::ScrolledWindow::new();
    sw.set_hscrollbar_policy(gtk::PolicyType::Never);
    sw.set_propagate_natural_height(true);
    sw.set_max_content_height(520);
    sw.set_child(Some(&bx));
    pop.set_child(Some(&sw));
    // 关掉后从父控件上摘下，不留引用
    pop.connect_closed(|p| {
        let p = p.clone();
        glib::idle_add_local_once(move || {
            if p.parent().is_some() {
                p.unparent();
            }
        });
    });
    pop
}

fn fill(pop: &gtk::Popover, bx: &gtk::Box, items: Vec<Item>) {
    for it in items {
        match it {
            Item::Separator => {
                let s = gtk::Box::new(gtk::Orientation::Horizontal, 0);
                s.add_css_class("ln-menu-sep");
                bx.append(&s);
            }
            Item::Heading(t) => {
                let l = gtk::Label::new(Some(&t));
                l.set_xalign(0.0);
                l.add_css_class("ln-menu-head");
                bx.append(&l);
            }
            Item::Custom(w) => bx.append(&w),
            Item::Action { label, icon, hint, checked, danger, disabled, run } => {
                let b = row(&label, &icon, &hint, checked, false);
                if danger {
                    b.add_css_class("danger");
                }
                b.set_sensitive(!disabled);
                let p = pop.downgrade();
                b.connect_clicked(move |_| {
                    if let Some(p) = p.upgrade() {
                        p.popdown();
                    }
                    let run = run.clone();
                    // 等弹层关掉再执行（执行里可能再弹对话框）
                    glib::idle_add_local_once(move || run());
                });
                bx.append(&b);
            }
            Item::Sub { label, icon, items } => {
                let b = row(&label, &icon, "", None, true);
                let p = pop.downgrade();
                b.connect_clicked(move |b| {
                    let sub = build(b, items());
                    sub.set_position(gtk::PositionType::Right);
                    let p = p.clone();
                    sub.connect_closed(move |_| {
                        if let Some(p) = p.upgrade() {
                            p.popdown();
                        }
                    });
                    sub.popup();
                });
                bx.append(&b);
            }
        }
    }
}

fn row(label: &str, icon: &str, hint: &str, checked: Option<bool>, sub: bool) -> gtk::Button {
    let b = gtk::Button::new();
    b.add_css_class("ln-menu-item");
    let h = gtk::Box::new(gtk::Orientation::Horizontal, 8);
    if !icon.is_empty() {
        h.append(&icons::image(icon, 16));
    }
    let l = gtk::Label::new(Some(label));
    l.set_xalign(0.0);
    l.set_hexpand(true);
    l.set_ellipsize(gtk::pango::EllipsizeMode::End);
    l.set_max_width_chars(36);
    h.append(&l);
    if !hint.is_empty() {
        let k = gtk::Label::new(Some(hint));
        k.add_css_class("ln-hint");
        h.append(&k);
    }
    if checked == Some(true) {
        h.append(&icons::image("check", 14));
    }
    if sub {
        h.append(&icons::image("chevron-right", 14));
    }
    b.set_child(Some(&h));
    b
}

/// 在控件的 (x, y) 处弹出。
pub fn popup_at(parent: &impl IsA<gtk::Widget>, x: f64, y: f64, items: Vec<Item>) -> gtk::Popover {
    let pop = build(parent, items);
    pop.set_pointing_to(Some(&gdk::Rectangle::new(x as i32, y as i32, 1, 1)));
    pop.set_position(gtk::PositionType::Bottom);
    pop.set_halign(gtk::Align::Start);
    pop.popup();
    pop
}

/// 在控件下方弹出（按钮菜单）。
pub fn popup_below(parent: &impl IsA<gtk::Widget>, items: Vec<Item>) -> gtk::Popover {
    let pop = build(parent, items);
    pop.set_position(gtk::PositionType::Bottom);
    pop.popup();
    pop
}

/// 右键（以及长按）弹出菜单。
pub fn attach_context(w: &impl IsA<gtk::Widget>, items: impl Fn() -> Vec<Item> + 'static) {
    let g = gtk::GestureClick::new();
    g.set_button(gdk::BUTTON_SECONDARY);
    let items = Rc::new(items);
    let ww = w.as_ref().downgrade();
    g.connect_pressed(move |g, _, x, y| {
        g.set_state(gtk::EventSequenceState::Claimed);
        if let Some(w) = ww.upgrade() {
            popup_at(&w, x, y, items());
        }
    });
    w.add_controller(g);
}

/// 点击弹出菜单的按钮。
pub fn button(child: &impl IsA<gtk::Widget>, tooltip: &str, items: impl Fn() -> Vec<Item> + 'static) -> gtk::Button {
    let b = gtk::Button::new();
    b.set_child(Some(child));
    b.add_css_class("ln-flat");
    if !tooltip.is_empty() {
        b.set_tooltip_text(Some(tooltip));
    }
    b.connect_clicked(move |b| {
        popup_below(b, items());
    });
    b
}

/// 只有图标的菜单按钮。
pub fn icon_button(icon: &str, tooltip: &str, items: impl Fn() -> Vec<Item> + 'static) -> gtk::Button {
    button(&icons::image(icon, 16), tooltip, items)
}
