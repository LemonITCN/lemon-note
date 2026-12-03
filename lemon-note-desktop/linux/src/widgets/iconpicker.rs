//! 页面 / 标注框图标选择（同网页版 IconPicker.vue）：核心图标 + 颜色，或输入任意字符（可以是表情）；可移除。
//! 选中后回调 `icon:<名字>[/<颜色>]`、字符或空串（移除）。

use std::cell::RefCell;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::glib;

use crate::core::{icons, palette, tr};
use crate::widgets::util;

const NAMES: &[&str] = &[
    "page", "database", "star", "bookmark", "info", "warning", "question", "success", "error", "calendar", "clock", "home", "user", "users", "folder", "file", "image", "video", "audio", "code", "terminal", "server", "cloud", "globe", "link", "key",
    "lock", "shield", "chart", "flowchart", "mindmap", "whiteboard", "table", "list-check", "tags", "pin", "mail", "phone", "comment", "sparkle", "logo", "palette", "formula", "math", "history", "inbox", "board", "gallery", "timeline", "graph",
];

pub fn popup(anchor: &impl IsA<gtk::Widget>, removable: bool, on_pick: impl Fn(String) + 'static) {
    let on_pick: Rc<dyn Fn(String)> = Rc::new(on_pick);
    let pop = gtk::Popover::new();
    pop.add_css_class("ln-pop");
    pop.set_parent(anchor);
    pop.set_position(gtk::PositionType::Bottom);
    let bx = util::vbox(8);
    util::margin(&bx, 6);
    bx.set_size_request(320, -1);
    let top = util::hbox(6);
    let search = gtk::SearchEntry::new();
    search.set_hexpand(true);
    top.append(&search);
    if removable {
        let rm = gtk::Button::with_label(&tr("common.remove"));
        rm.add_css_class("ln-flat");
        let p = pop.downgrade();
        let f = on_pick.clone();
        rm.connect_clicked(move |_| {
            f(String::new());
            if let Some(p) = p.upgrade() {
                p.popdown();
            }
        });
        top.append(&rm);
    }
    bx.append(&top);
    let color: Rc<RefCell<String>> = Rc::new(RefCell::new(String::new()));
    let colors = util::hbox(4);
    let grid = gtk::FlowBox::new();
    grid.set_max_children_per_line(10);
    grid.set_selection_mode(gtk::SelectionMode::None);
    grid.set_homogeneous(true);
    let render: Rc<dyn Fn()> = {
        let grid = grid.clone();
        let search = search.clone();
        let color = color.clone();
        let pop = pop.downgrade();
        let on_pick = on_pick.clone();
        Rc::new(move || {
            while let Some(c) = grid.first_child() {
                grid.remove(&c);
            }
            let q = search.text().to_lowercase();
            for n in NAMES.iter().filter(|n| q.is_empty() || n.contains(&q)) {
                let b = gtk::Button::new();
                b.add_css_class("ln-flat");
                let img = icons::image(n, 20);
                let c = color.borrow().clone();
                if let Some(rgba) = palette::named(&c) {
                    let css = gtk::CssProvider::new();
                    css.load_from_data(&format!("image {{ color: {}; }}", palette::to_css(&rgba)));
                    #[allow(deprecated)]
                    img.style_context().add_provider(&css, gtk::STYLE_PROVIDER_PRIORITY_APPLICATION);
                }
                b.set_child(Some(&img));
                b.set_tooltip_text(Some(n));
                let name = n.to_string();
                let color = color.clone();
                let pop = pop.clone();
                let on_pick = on_pick.clone();
                b.connect_clicked(move |_| {
                    let c = color.borrow().clone();
                    on_pick(if c.is_empty() { format!("icon:{name}") } else { format!("icon:{name}/{c}") });
                    if let Some(p) = pop.upgrade() {
                        p.popdown();
                    }
                });
                grid.insert(&b, -1);
            }
        })
    };
    for c in std::iter::once("").chain(palette::COLOR_NAMES.iter().copied()) {
        let b = gtk::Button::new();
        b.add_css_class("ln-swatch");
        let dot = gtk::DrawingArea::new();
        dot.set_content_width(14);
        dot.set_content_height(14);
        let cc = c.to_string();
        dot.set_draw_func(move |_, cr, w, h| {
            let rgba = palette::named(&cc).unwrap_or_else(|| palette::color("text-2"));
            cr.set_source_rgba(rgba.red() as f64, rgba.green() as f64, rgba.blue() as f64, 1.0);
            cr.arc(w as f64 / 2.0, h as f64 / 2.0, 6.0, 0.0, std::f64::consts::TAU);
            let _ = cr.fill();
        });
        b.set_child(Some(&dot));
        let color = color.clone();
        let render = render.clone();
        let c = c.to_string();
        b.connect_clicked(move |_| {
            color.replace(c.clone());
            render();
        });
        colors.append(&b);
    }
    bx.append(&colors);
    let sw = gtk::ScrolledWindow::new();
    sw.set_min_content_height(200);
    sw.set_hscrollbar_policy(gtk::PolicyType::Never);
    sw.set_child(Some(&grid));
    bx.append(&sw);
    let custom = util::hbox(6);
    let e = util::entry("", "Aa");
    e.set_max_length(8);
    e.set_hexpand(true);
    custom.append(&e);
    let apply = gtk::Button::with_label(&tr("common.apply"));
    custom.append(&apply);
    let pick_custom = {
        let e = e.clone();
        let pop = pop.downgrade();
        let on_pick = on_pick.clone();
        move || {
            let t: String = e.text().trim().chars().take(2).collect();
            if !t.is_empty() {
                on_pick(t);
                if let Some(p) = pop.upgrade() {
                    p.popdown();
                }
            }
        }
    };
    {
        let f = pick_custom.clone();
        apply.connect_clicked(move |_| f());
    }
    e.connect_activate(move |_| pick_custom());
    bx.append(&custom);
    {
        let render = render.clone();
        search.connect_search_changed(move |_| render());
    }
    render();
    pop.set_child(Some(&bx));
    pop.connect_closed(|p| {
        let p = p.clone();
        glib::idle_add_local_once(move || {
            if p.parent().is_some() {
                p.unparent();
            }
        });
    });
    pop.popup();
}
