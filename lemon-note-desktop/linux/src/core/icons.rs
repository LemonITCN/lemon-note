//! 图标（docs/desktop.md §8.2）：与网页版同一套 24×24 描边图标，核心转成绝对坐标的路径命令下发，
//! 这里用 cairo 照着画。不用图标主题。
//!
//! - `draw`：在任意 cairo 上下文里画（表格表头、绘制指令、托盘位图）。
//! - `IconPaintable`：同时实现 `GdkPaintable` 与 `GtkSymbolicPaintable`（GTK 4.6 起），放进 `GtkImage`
//!   时自动取当前 CSS 文字色（悬停、禁用、选中都跟着变），尺寸由 CSS 类 `li<尺寸>` 的 `-gtk-icon-size` 决定，
//!   程序内缩放改一份 CSS 就能整体生效。

use std::cell::RefCell;
use std::collections::HashMap;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::subclass::prelude::*;
use gtk::{cairo, gdk, glib, graphene};
use serde_json::Value;

#[derive(Clone, Debug)]
pub enum Cmd {
    M(f64, f64),
    L(f64, f64),
    C(f64, f64, f64, f64, f64, f64),
    Q(f64, f64, f64, f64),
    Z,
}

#[derive(Clone, Debug, Default)]
pub struct Part {
    pub cmds: Vec<Cmd>,
    pub stroke: bool,
    pub fill: bool,
    pub color: Option<gdk::RGBA>,
    pub width: Option<f64>,
    /// 0~1，乘到颜色上
    pub opacity: f64,
    /// 虚线（24 视窗单位）
    pub dash: Vec<f64>,
}

#[derive(Clone, Debug, Default)]
pub struct IconDef {
    pub w: f64,
    pub h: f64,
    pub parts: Vec<Part>,
    pub color: Option<gdk::RGBA>,
}

thread_local! {
    static ICONS: RefCell<HashMap<String, Rc<IconDef>>> = RefCell::new(HashMap::new());
}

/// 解析路径命令数组：`[["M",x,y],["L",x,y],["C",x1,y1,x2,y2,x,y],["Q",x1,y1,x,y],["Z"]]`。
pub fn parse_cmds(v: &Value) -> Vec<Cmd> {
    let mut out = Vec::new();
    let Some(arr) = v.as_array() else { return out };
    for c in arr {
        let Some(a) = c.as_array() else { continue };
        let op = a.first().and_then(Value::as_str).unwrap_or("");
        let n = |i: usize| a.get(i).and_then(Value::as_f64).unwrap_or(0.0);
        match op {
            "M" => out.push(Cmd::M(n(1), n(2))),
            "L" => out.push(Cmd::L(n(1), n(2))),
            "C" => out.push(Cmd::C(n(1), n(2), n(3), n(4), n(5), n(6))),
            "Q" => out.push(Cmd::Q(n(1), n(2), n(3), n(4))),
            "Z" => out.push(Cmd::Z),
            _ => {}
        }
    }
    out
}

/// 在 cairo 上按命令建立路径（Q 换算成三次贝塞尔）。
pub fn build_path(cr: &cairo::Context, cmds: &[Cmd]) {
    let mut cur = (0.0, 0.0);
    for c in cmds {
        match *c {
            Cmd::M(x, y) => {
                cr.move_to(x, y);
                cur = (x, y);
            }
            Cmd::L(x, y) => {
                cr.line_to(x, y);
                cur = (x, y);
            }
            Cmd::C(a, b, c2, d, x, y) => {
                cr.curve_to(a, b, c2, d, x, y);
                cur = (x, y);
            }
            Cmd::Q(qx, qy, x, y) => {
                let c1 = (cur.0 + 2.0 / 3.0 * (qx - cur.0), cur.1 + 2.0 / 3.0 * (qy - cur.1));
                let c2 = (x + 2.0 / 3.0 * (qx - x), y + 2.0 / 3.0 * (qy - y));
                cr.curve_to(c1.0, c1.1, c2.0, c2.1, x, y);
                cur = (x, y);
            }
            Cmd::Z => cr.close_path(),
        }
    }
}

pub fn load(resp: &Value) {
    let mut map = HashMap::new();
    if let Some(obj) = resp.get("icons").and_then(Value::as_object) {
        for (name, v) in obj {
            let mut def = IconDef {
                w: v.get("w").and_then(Value::as_f64).unwrap_or(24.0),
                h: v.get("h").and_then(Value::as_f64).unwrap_or(24.0),
                parts: Vec::new(),
                color: v.get("color").and_then(Value::as_str).and_then(crate::core::palette::parse),
            };
            // 线宽：部件自己的 sw 优先，否则用图标级的 sw（Lucide 与文件类型图标是 2）
            let icon_sw = v.get("sw").and_then(Value::as_f64);
            for p in v.get("parts").and_then(Value::as_array).into_iter().flatten() {
                def.parts.push(Part {
                    cmds: parse_cmds(p.get("d").unwrap_or(&Value::Null)),
                    stroke: p.get("stroke").and_then(Value::as_bool).unwrap_or(false),
                    fill: p.get("fill").and_then(Value::as_bool).unwrap_or(false),
                    color: p.get("color").and_then(Value::as_str).and_then(crate::core::palette::parse),
                    width: p.get("sw").or_else(|| p.get("width")).and_then(Value::as_f64).or(icon_sw),
                    opacity: p.get("opacity").and_then(Value::as_f64).filter(|o| *o > 0.0).unwrap_or(1.0).min(1.0),
                    dash: p.get("dash").and_then(Value::as_array).map(|a| a.iter().filter_map(Value::as_f64).collect()).unwrap_or_default(),
                });
            }
            map.insert(name.clone(), Rc::new(def));
        }
    }
    ICONS.with(|i| *i.borrow_mut() = map);
}

pub fn get(name: &str) -> Option<Rc<IconDef>> {
    ICONS.with(|i| {
        let i = i.borrow();
        i.get(name).or_else(|| i.get("page-empty")).cloned()
    })
}

pub fn has(name: &str) -> bool {
    ICONS.with(|i| i.borrow().contains_key(name))
}

/// 在 (x, y) 处画一个 size×size 的图标；描边与填充用 `fg`（彩色图标用它自己的颜色）。
pub fn draw(cr: &cairo::Context, name: &str, x: f64, y: f64, size: f64, fg: &gdk::RGBA) {
    let Some(def) = get(name) else { return };
    draw_def(cr, &def, x, y, size, fg);
}

pub fn draw_def(cr: &cairo::Context, def: &IconDef, x: f64, y: f64, size: f64, fg: &gdk::RGBA) {
    let _ = cr.save();
    let s = size / def.w.max(def.h).max(1.0);
    cr.translate(x + (size - def.w * s) / 2.0, y + (size - def.h * s) / 2.0);
    cr.scale(s, s);
    cr.set_line_cap(cairo::LineCap::Round);
    cr.set_line_join(cairo::LineJoin::Round);
    for p in &def.parts {
        let c = p.color.or(def.color).unwrap_or(*fg);
        cr.set_source_rgba(c.red() as f64, c.green() as f64, c.blue() as f64, c.alpha() as f64 * p.opacity);
        cr.set_dash(&p.dash, 0.0);
        cr.new_path();
        build_path(cr, &p.cmds);
        if p.fill {
            if p.stroke {
                let _ = cr.fill_preserve();
            } else {
                let _ = cr.fill();
            }
        }
        if p.stroke || (!p.fill && !p.stroke) {
            cr.set_line_width(p.width.unwrap_or(1.6));
            let _ = cr.stroke();
        }
    }
    let _ = cr.restore();
}

/// 已知的图标尺寸（CSS 类 `li<尺寸>`）。
pub const SIZES: [i32; 11] = [11, 12, 13, 14, 15, 16, 18, 20, 24, 28, 32];

/// 一个图标控件：GtkImage + IconPaintable，尺寸由 CSS 类决定（跟随程序内缩放）。
pub fn image(name: &str, size: i32) -> gtk::Image {
    let img = gtk::Image::from_paintable(Some(&IconPaintable::new(name)));
    let size = SIZES.iter().copied().min_by_key(|s| (s - size).abs()).unwrap_or(16);
    img.add_css_class(&format!("li{size}"));
    img.set_can_target(false);
    img
}

/// 更换图像里的图标。
pub fn set_image(img: &gtk::Image, name: &str) {
    img.set_paintable(Some(&IconPaintable::new(name)));
}

mod imp {
    use super::*;
    use std::cell::RefCell;

    #[derive(Default)]
    pub struct IconPaintable {
        pub name: RefCell<String>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for IconPaintable {
        const NAME: &'static str = "LnIconPaintable";
        type Type = super::IconPaintable;
        type Interfaces = (gdk::Paintable, gtk::SymbolicPaintable);
    }

    impl ObjectImpl for IconPaintable {}

    impl IconPaintable {
        fn paint(&self, snapshot: &gdk::Snapshot, width: f64, height: f64, fg: &gdk::RGBA) {
            let Some(snap) = snapshot.downcast_ref::<gtk::Snapshot>() else { return };
            let Some(def) = super::get(&self.name.borrow()) else { return };
            let cr = snap.append_cairo(&graphene::Rect::new(0.0, 0.0, width as f32, height as f32));
            let size = width.min(height);
            super::draw_def(&cr, &def, (width - size) / 2.0, (height - size) / 2.0, size, fg);
        }
    }

    impl PaintableImpl for IconPaintable {
        fn snapshot(&self, snapshot: &gdk::Snapshot, width: f64, height: f64) {
            self.paint(snapshot, width, height, &crate::core::palette::color("text"));
        }

        fn flags(&self) -> gdk::PaintableFlags {
            gdk::PaintableFlags::SIZE | gdk::PaintableFlags::CONTENTS
        }
    }

    impl SymbolicPaintableImpl for IconPaintable {
        fn snapshot_symbolic(&self, snapshot: &gdk::Snapshot, width: f64, height: f64, colors: &[gdk::RGBA]) {
            let fg = colors.first().copied().unwrap_or_else(|| crate::core::palette::color("text"));
            self.paint(snapshot, width, height, &fg);
        }
    }
}

glib::wrapper! {
    pub struct IconPaintable(ObjectSubclass<imp::IconPaintable>) @implements gdk::Paintable, gtk::SymbolicPaintable;
}

impl IconPaintable {
    pub fn new(name: &str) -> Self {
        let o: Self = glib::Object::new();
        o.imp().name.replace(name.to_string());
        o
    }
}

/// cairo 的 ARGB32（本机字节序的 32 位整数，小端即 B G R A）转成网络字节序的 A R G B（StatusNotifierItem 用）。
fn surface_argb(mut surf: cairo::ImageSurface, size: i32) -> Option<Vec<u8>> {
    surf.flush();
    let stride = surf.stride() as usize;
    let data = surf.data().ok()?;
    let mut out = Vec::with_capacity((size * size * 4) as usize);
    for y in 0..size as usize {
        for x in 0..size as usize {
            let i = y * stride + x * 4;
            let px = u32::from_ne_bytes([data[i], data[i + 1], data[i + 2], data[i + 3]]);
            out.extend_from_slice(&px.to_be_bytes());
        }
    }
    Some(out)
}

/// 程序标志（主图标 scripts/brand/icon.svg：墨绿圆角底上一支柠檬黄羽毛），托盘图标用。
pub fn brand_argb(size: i32) -> Option<Vec<u8>> {
    let surf = cairo::ImageSurface::create(cairo::Format::ARgb32, size, size).ok()?;
    {
        let cr = cairo::Context::new(&surf).ok()?;
        draw_brand(&cr, size as f64);
    }
    surface_argb(surf, size)
}

/// 在 size×size 的区域里画程序标志。
pub fn draw_brand(cr: &cairo::Context, size: f64) {
    let _ = cr.save();
    cr.scale(size / 64.0, size / 64.0);
    // brand:begin（scripts/brand/gen-brand.py 按主图标生成，不要手改）
    cr.set_source_rgb(35 as f64 / 255.0, 48 as f64 / 255.0, 36 as f64 / 255.0);
    rounded_rect(cr, 0.0, 0.0, 64.0, 64.0, 14.38);
    let _ = cr.fill();
    cr.set_source_rgb(255 as f64 / 255.0, 231 as f64 / 255.0, 60 as f64 / 255.0);
    cr.move_to(49.44, 16.16);
    cr.line_to(49.55, 17.99);
    cr.line_to(49.46, 20.43);
    cr.line_to(49.25, 22.06);
    cr.line_to(48.80, 24.13);
    cr.line_to(42.66, 23.41);
    cr.close_path();
    let _ = cr.fill_preserve();
    cr.set_line_width(1.505);
    cr.set_line_join(cairo::LineJoin::Round);
    let _ = cr.stroke();
    cr.set_source_rgb(255 as f64 / 255.0, 231 as f64 / 255.0, 60 as f64 / 255.0);
    cr.move_to(47.59, 27.66);
    cr.line_to(46.81, 29.33);
    cr.line_to(45.94, 30.89);
    cr.line_to(44.95, 32.42);
    cr.line_to(44.12, 33.54);
    cr.line_to(34.19, 32.47);
    cr.line_to(39.56, 26.73);
    cr.close_path();
    let _ = cr.fill_preserve();
    cr.set_line_width(1.505);
    cr.set_line_join(cairo::LineJoin::Round);
    let _ = cr.stroke();
    cr.set_source_rgb(90 as f64 / 255.0, 217 as f64 / 255.0, 76 as f64 / 255.0);
    cr.move_to(41.11, 36.89);
    cr.line_to(39.02, 38.74);
    cr.line_to(37.37, 39.99);
    cr.line_to(34.68, 41.73);
    cr.line_to(32.74, 42.79);
    cr.line_to(30.22, 43.63);
    cr.line_to(27.80, 44.17);
    cr.line_to(25.25, 44.45);
    cr.line_to(23.00, 44.44);
    cr.line_to(31.07, 35.82);
    cr.close_path();
    let _ = cr.fill_preserve();
    cr.set_line_width(1.505);
    cr.set_line_join(cairo::LineJoin::Round);
    let _ = cr.stroke();
    cr.set_source_rgb(255 as f64 / 255.0, 231 as f64 / 255.0, 60 as f64 / 255.0);
    cr.move_to(34.14, 17.52);
    cr.line_to(35.69, 16.59);
    cr.line_to(37.33, 15.75);
    cr.line_to(38.95, 15.04);
    cr.line_to(40.57, 14.45);
    cr.line_to(42.17, 13.98);
    cr.line_to(43.76, 13.63);
    cr.line_to(45.34, 13.39);
    cr.line_to(47.16, 13.24);
    cr.line_to(35.72, 25.48);
    cr.close_path();
    let _ = cr.fill_preserve();
    cr.set_line_width(1.505);
    cr.set_line_join(cairo::LineJoin::Round);
    let _ = cr.stroke();
    cr.set_source_rgb(255 as f64 / 255.0, 231 as f64 / 255.0, 60 as f64 / 255.0);
    cr.move_to(20.29, 41.99);
    cr.line_to(20.15, 40.65);
    cr.line_to(20.13, 39.16);
    cr.line_to(20.25, 37.61);
    cr.line_to(20.50, 36.02);
    cr.line_to(20.88, 34.40);
    cr.line_to(21.39, 32.76);
    cr.line_to(22.02, 31.12);
    cr.line_to(22.52, 30.04);
    cr.line_to(23.36, 28.42);
    cr.line_to(24.33, 26.84);
    cr.line_to(25.42, 25.31);
    cr.line_to(26.22, 24.32);
    cr.line_to(28.05, 22.36);
    cr.line_to(29.68, 20.86);
    cr.line_to(30.88, 19.86);
    cr.line_to(32.65, 28.77);
    cr.close_path();
    let _ = cr.fill_preserve();
    cr.set_line_width(1.505);
    cr.set_line_join(cairo::LineJoin::Round);
    let _ = cr.stroke();
    cr.set_source_rgb(90 as f64 / 255.0, 217 as f64 / 255.0, 76 as f64 / 255.0);
    cr.move_to(18.52, 46.04);
    cr.line_to(15.01, 48.82);
    cr.set_line_width(3.333);
    cr.set_line_cap(cairo::LineCap::Round);
    cr.set_line_join(cairo::LineJoin::Miter);
    let _ = cr.stroke();
    // brand:end
    let _ = cr.restore();
}

pub fn rounded_rect(cr: &cairo::Context, x: f64, y: f64, w: f64, h: f64, r: f64) {
    let r = r.min(w / 2.0).min(h / 2.0).max(0.0);
    cr.new_sub_path();
    cr.arc(x + w - r, y + r, r, -std::f64::consts::FRAC_PI_2, 0.0);
    cr.arc(x + w - r, y + h - r, r, 0.0, std::f64::consts::FRAC_PI_2);
    cr.arc(x + r, y + h - r, r, std::f64::consts::FRAC_PI_2, std::f64::consts::PI);
    cr.arc(x + r, y + r, r, std::f64::consts::PI, 1.5 * std::f64::consts::PI);
    cr.close_path();
}
