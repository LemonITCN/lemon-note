//! 绘制指令渲染（docs/desktop.md §8.4）：图表、Mermaid、ER 图等由核心排好版输出 Scene，这里用 cairo 照着画。
//!
//! - 元素：rect / line / path（M L C Q Z）/ circle / text / group（裁剪、透明度、平移），填充可以是线性渐变。
//! - 文字用与 `metrics` 相同的界面字体族、按像素字号画，保证与核心的排版一致；HiDPI 下 cairo 自动按缩放因子画。
//! - 悬停：按 items 倒序找第一个带 tip/act 的元素，提示框自绘在画布上（不额外开窗口）。点击执行 act。
//! - 3D 图：拖动改相机角度，最多每秒 30 次回调重新请求。ER 图：滚轮缩放、拖空白处平移、拖表格（带 id 的元素）。
//! - 导出 PNG：同一份指令画到 cairo 位图（默认 2 倍）。
//! - Lemon Note 扩展（docs/desktop.md §12.4）：元素类型键 `t`（Lemi 写法）与 `k`（契约写法）都认；`path.d` 可以是命令数组
//!   或 SVG 路径字符串（绝对 / 相对命令、H V S T A，弧转三次贝塞尔）；`rule: evenodd`；`rough`（手绘风标记，核心已抖动好，照画）；
//!   `image`（`file:<附件 id>` 经 api.download 取本机文件按显示尺寸解码、`data:` 内联；加载前画占位）；
//!   `glyph`（引用场景的 `glyphs` 字形表，千分之一 em、基线左端为原点，缩放 size/1000 后填充；也接受自带 `d` 的字形）；
//!   文字的 `italic`、`deco`（underline / line-through）、`lh`（行高）。

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{cairo, gdk, glib, pango};
use serde_json::{json, Value};

use crate::core::icons::{build_path, parse_cmds, rounded_rect, Cmd};
use crate::core::palette;

#[derive(Clone, Debug)]
pub enum Paint {
    Solid(gdk::RGBA),
    Linear { x1: f64, y1: f64, x2: f64, y2: f64, stops: Vec<(f64, gdk::RGBA)> },
}

#[derive(Clone, Debug, Default)]
pub struct Common {
    pub tip: Option<usize>,
    pub act: Option<usize>,
    pub id: String,
}

#[derive(Clone, Debug)]
pub enum Item {
    Rect { x: f64, y: f64, w: f64, h: f64, r: f64, fill: Option<Paint>, stroke: Option<gdk::RGBA>, sw: f64, dash: Vec<f64>, c: Common },
    Line { x1: f64, y1: f64, x2: f64, y2: f64, stroke: Option<gdk::RGBA>, sw: f64, dash: Vec<f64>, cap: String, c: Common },
    Path { d: Vec<Cmd>, fill: Option<Paint>, stroke: Option<gdk::RGBA>, sw: f64, dash: Vec<f64>, cap: String, join: String, evenodd: bool, c: Common },
    Image { src: String, x: f64, y: f64, w: f64, h: f64, crop: Option<[f64; 4]>, clip: Option<[f64; 4]>, r: f64, opacity: f64, c: Common },
    Glyph { g: String, d: Vec<Cmd>, x: f64, y: f64, size: f64, fill: gdk::RGBA, c: Common },
    Circle { cx: f64, cy: f64, r: f64, fill: Option<Paint>, stroke: Option<gdk::RGBA>, sw: f64, c: Common },
    Text { x: f64, y: f64, s: String, size: f64, color: gdk::RGBA, weight: i32, mono: bool, anchor: String, base: String, rot: f64, max_w: f64, italic: bool, deco: String, lh: f64, c: Common },
    Group { items: Vec<Item>, clip: Option<[f64; 4]>, opacity: f64, tx: f64, ty: f64, c: Common },
}

impl Item {
    pub fn common(&self) -> &Common {
        match self {
            Item::Rect { c, .. } | Item::Line { c, .. } | Item::Path { c, .. } | Item::Circle { c, .. } | Item::Text { c, .. } | Item::Group { c, .. } | Item::Image { c, .. } | Item::Glyph { c, .. } => c,
        }
    }
}

#[derive(Clone, Debug, Default)]
pub struct Scene {
    pub w: f64,
    pub h: f64,
    pub bg: Option<gdk::RGBA>,
    pub items: Vec<Item>,
    pub tips: Vec<Value>,
    pub acts: Vec<Value>,
    pub camera: Option<Value>,
    /// 字形表（公式）：名字 → 路径命令（千分之一 em，基线左端为原点，y 向下）
    pub glyphs: Rc<HashMap<String, Vec<Cmd>>>,
}

fn f(v: &Value, k: &str) -> f64 {
    v.get(k).and_then(Value::as_f64).unwrap_or(0.0)
}

fn color(v: &Value, k: &str) -> Option<gdk::RGBA> {
    v.get(k).and_then(Value::as_str).filter(|s| !s.is_empty() && *s != "none").and_then(palette::parse)
}

fn paint(v: &Value, k: &str) -> Option<Paint> {
    match v.get(k)? {
        Value::String(s) if !s.is_empty() && s != "none" => palette::parse(s).map(Paint::Solid),
        Value::Object(o) => {
            let lin = o.get("lin")?.as_array()?;
            let n = |i: usize| lin.get(i).and_then(Value::as_f64).unwrap_or(0.0);
            let stops = o
                .get("stops")?
                .as_array()?
                .iter()
                .filter_map(|s| {
                    let a = s.as_array()?;
                    Some((a.first()?.as_f64()?, palette::parse(a.get(1)?.as_str()?)?))
                })
                .collect();
            Some(Paint::Linear { x1: n(0), y1: n(1), x2: n(2), y2: n(3), stops })
        }
        _ => None,
    }
}

fn common(v: &Value) -> Common {
    Common {
        tip: v.get("tip").and_then(Value::as_u64).map(|x| x as usize),
        act: v.get("act").and_then(Value::as_u64).map(|x| x as usize),
        id: v.get("id").and_then(|x| x.as_str().map(String::from).or_else(|| if x.is_number() { Some(x.to_string()) } else { None })).unwrap_or_default(),
    }
}

fn dash(v: &Value) -> Vec<f64> {
    v.get("dash").and_then(Value::as_array).map(|a| a.iter().filter_map(Value::as_f64).collect()).unwrap_or_default()
}

/// 路径：命令数组 `[["M",x,y],…]` 或 SVG 路径字符串。
fn path_d(v: Option<&Value>) -> Vec<Cmd> {
    match v {
        Some(Value::String(s)) => parse_svg_path(s),
        Some(a) => parse_cmds(a),
        None => Vec::new(),
    }
}

fn rect4(v: &Value, k: &str) -> Option<[f64; 4]> {
    let a = v.get(k)?.as_array()?;
    if a.len() != 4 {
        return None;
    }
    Some([a[0].as_f64()?, a[1].as_f64()?, a[2].as_f64()?, a[3].as_f64()?])
}

fn parse_item(v: &Value) -> Option<Item> {
    let t = v.get("t").or_else(|| v.get("k"))?.as_str()?;
    let sw = v.get("sw").and_then(Value::as_f64).unwrap_or(1.0);
    let cap = v.get("cap").and_then(Value::as_str).unwrap_or("butt").to_string();
    Some(match t {
        "rect" => Item::Rect { x: f(v, "x"), y: f(v, "y"), w: f(v, "w"), h: f(v, "h"), r: f(v, "r"), fill: paint(v, "fill"), stroke: color(v, "stroke"), sw, dash: dash(v), c: common(v) },
        "line" => Item::Line { x1: f(v, "x1"), y1: f(v, "y1"), x2: f(v, "x2"), y2: f(v, "y2"), stroke: color(v, "stroke"), sw, dash: dash(v), cap, c: common(v) },
        "path" => Item::Path {
            d: path_d(v.get("d")),
            fill: paint(v, "fill"),
            stroke: color(v, "stroke"),
            sw,
            dash: dash(v),
            cap,
            join: v.get("join").and_then(Value::as_str).unwrap_or("miter").to_string(),
            evenodd: v.get("rule").and_then(Value::as_str) == Some("evenodd"),
            c: common(v),
        },
        "image" => Item::Image {
            src: v.get("src").and_then(Value::as_str).unwrap_or("").to_string(),
            x: f(v, "x"),
            y: f(v, "y"),
            w: f(v, "w"),
            h: f(v, "h"),
            crop: rect4(v, "crop"),
            clip: rect4(v, "clip"),
            r: f(v, "r"),
            opacity: v.get("opacity").and_then(Value::as_f64).filter(|o| *o > 0.0).unwrap_or(1.0),
            c: common(v),
        },
        "glyph" => Item::Glyph {
            g: v.get("g").and_then(|x| x.as_str().map(String::from).or_else(|| x.as_i64().map(|n| n.to_string()))).unwrap_or_default(),
            d: path_d(v.get("d")),
            x: f(v, "x"),
            y: f(v, "y"),
            size: v.get("size").and_then(Value::as_f64).unwrap_or(16.0),
            fill: color(v, "fill").or_else(|| color(v, "color")).unwrap_or_else(|| palette::color("text")),
            c: common(v),
        },
        "circle" => Item::Circle { cx: f(v, "cx"), cy: f(v, "cy"), r: f(v, "r"), fill: paint(v, "fill"), stroke: color(v, "stroke"), sw, c: common(v) },
        "text" => Item::Text {
            x: f(v, "x"),
            y: f(v, "y"),
            s: v.get("s").and_then(Value::as_str).unwrap_or("").to_string(),
            size: v.get("size").and_then(Value::as_f64).unwrap_or(12.0),
            color: color(v, "color").unwrap_or_else(|| palette::color("text")),
            weight: v.get("weight").and_then(Value::as_i64).unwrap_or(400) as i32,
            mono: v.get("font").and_then(Value::as_str) == Some("mono"),
            anchor: v.get("anchor").and_then(Value::as_str).unwrap_or("start").to_string(),
            base: v.get("base").and_then(Value::as_str).unwrap_or("alphabetic").to_string(),
            rot: f(v, "rot"),
            max_w: f(v, "max_w"),
            italic: v.get("italic").and_then(Value::as_bool).unwrap_or(false),
            deco: v.get("deco").and_then(Value::as_str).unwrap_or("").to_string(),
            lh: f(v, "lh"),
            c: common(v),
        },
        "group" => Item::Group {
            items: v.get("items").and_then(Value::as_array).map(|a| a.iter().filter_map(parse_item).collect()).unwrap_or_default(),
            clip: v.get("clip").and_then(Value::as_array).and_then(|a| if a.len() == 4 { Some([a[0].as_f64()?, a[1].as_f64()?, a[2].as_f64()?, a[3].as_f64()?]) } else { None }),
            opacity: v.get("opacity").and_then(Value::as_f64).unwrap_or(1.0),
            tx: f(v, "tx"),
            ty: f(v, "ty"),
            c: common(v),
        },
        _ => return None,
    })
}

/// 解析一组元素（render.erd_edges 返回的 scene.items 等）。
pub fn parse_items(v: &Value) -> Vec<Item> {
    v.as_array().map(|a| a.iter().filter_map(parse_item).collect()).unwrap_or_default()
}

impl Scene {
    pub fn parse(v: &Value) -> Scene {
        Scene {
            w: v.get("w").and_then(Value::as_f64).unwrap_or(0.0),
            h: v.get("h").and_then(Value::as_f64).unwrap_or(0.0),
            bg: color(v, "bg"),
            items: v.get("items").and_then(Value::as_array).map(|a| a.iter().filter_map(parse_item).collect()).unwrap_or_default(),
            tips: v.get("tips").and_then(Value::as_array).cloned().unwrap_or_default(),
            acts: v.get("acts").and_then(Value::as_array).cloned().unwrap_or_default(),
            camera: v.get("camera").cloned().filter(|c| !c.is_null()),
            glyphs: Rc::new(v.get("glyphs").and_then(Value::as_object).map(|o| o.iter().map(|(k, d)| (k.clone(), path_d(Some(d)))).collect()).unwrap_or_default()),
        }
    }

}

// ---------- 绘制 ----------

fn set_rgba(cr: &cairo::Context, c: &gdk::RGBA) {
    cr.set_source_rgba(c.red() as f64, c.green() as f64, c.blue() as f64, c.alpha() as f64);
}

fn set_paint(cr: &cairo::Context, p: &Paint) {
    match p {
        Paint::Solid(c) => set_rgba(cr, c),
        Paint::Linear { x1, y1, x2, y2, stops } => {
            let g = cairo::LinearGradient::new(*x1, *y1, *x2, *y2);
            for (o, c) in stops {
                g.add_color_stop_rgba(*o, c.red() as f64, c.green() as f64, c.blue() as f64, c.alpha() as f64);
            }
            let _ = cr.set_source(&g);
        }
    }
}

fn stroke_with(cr: &cairo::Context, c: &gdk::RGBA, sw: f64, dash: &[f64]) {
    set_rgba(cr, c);
    cr.set_line_width(if sw > 0.0 { sw } else { 1.0 });
    cr.set_dash(dash, 0.0);
    let _ = cr.stroke();
    cr.set_dash(&[], 0.0);
}

fn font_desc(size: f64, weight: i32, mono: bool) -> pango::FontDescription {
    font_desc_ex(size, weight, mono, false)
}

fn font_desc_ex(size: f64, weight: i32, mono: bool, italic: bool) -> pango::FontDescription {
    let mut d = font_desc_base(size, weight, mono);
    if italic {
        d.set_style(pango::Style::Italic);
    }
    d
}

fn font_desc_base(size: f64, weight: i32, mono: bool) -> pango::FontDescription {
    let fonts = crate::core::metrics::fonts();
    let mut d = pango::FontDescription::new();
    d.set_family(if mono { &fonts.mono_family } else { &fonts.family });
    d.set_absolute_size(size.max(1.0) * pango::SCALE as f64);
    if weight >= 600 {
        d.set_weight(pango::Weight::Bold);
    } else if weight >= 500 {
        d.set_weight(pango::Weight::Medium);
    }
    d
}

/// 文字的布局与相对 (x, y) 的偏移。
fn text_layout(cr: &cairo::Context, s: &str, size: f64, weight: i32, mono: bool, anchor: &str, base: &str, max_w: f64) -> (pango::Layout, f64, f64, f64, f64) {
    text_layout_ex(cr, s, size, weight, mono, anchor, base, max_w, false, "", 0.0)
}

fn text_layout_ex(cr: &cairo::Context, s: &str, size: f64, weight: i32, mono: bool, anchor: &str, base: &str, max_w: f64, italic: bool, deco: &str, lh: f64) -> (pango::Layout, f64, f64, f64, f64) {
    let layout = pangocairo::functions::create_layout(cr);
    layout.set_font_description(Some(&font_desc_ex(size, weight, mono, italic)));
    layout.set_text(s);
    if !deco.is_empty() {
        let attrs = pango::AttrList::new();
        match deco {
            "underline" => attrs.insert(pango::AttrInt::new_underline(pango::Underline::Single)),
            "line-through" => attrs.insert(pango::AttrInt::new_strikethrough(true)),
            _ => {}
        }
        layout.set_attributes(Some(&attrs));
    }
    if lh > 0.0 && s.contains('\n') {
        // 行高：在自然行高之外补行距
        let (_, one) = {
            let l2 = pangocairo::functions::create_layout(cr);
            l2.set_font_description(Some(&font_desc_ex(size, weight, mono, italic)));
            l2.set_text("Ag");
            l2.extents()
        };
        let natural = one.height() as f64 / pango::SCALE as f64;
        layout.set_spacing(((lh - natural).max(0.0) * pango::SCALE as f64) as i32);
    }
    if max_w > 0.0 {
        layout.set_width((max_w * pango::SCALE as f64) as i32);
        layout.set_ellipsize(pango::EllipsizeMode::End);
    }
    if anchor == "middle" {
        layout.set_alignment(pango::Alignment::Center);
    } else if anchor == "end" {
        layout.set_alignment(pango::Alignment::Right);
    }
    let (_, logical) = layout.extents();
    let w = logical.width() as f64 / pango::SCALE as f64;
    let h = logical.height() as f64 / pango::SCALE as f64;
    let lx = logical.x() as f64 / pango::SCALE as f64;
    let dx = match anchor {
        "middle" => -w / 2.0 - lx,
        "end" => -w - lx,
        _ => -lx,
    };
    let dy = match base {
        "top" => 0.0,
        "middle" => -h / 2.0,
        "bottom" => -h,
        _ => -(layout.baseline() as f64 / pango::SCALE as f64),
    };
    (layout, dx, dy, w, h)
}

thread_local! {
    /// 正在画的场景的字形表（画 glyph 元素时查）。
    static GLYPHS: RefCell<Option<Rc<HashMap<String, Vec<Cmd>>>>> = const { RefCell::new(None) };
    /// 已解码的图片（按来源），由 SceneView 加载与释放。
    static IMAGES: RefCell<HashMap<String, (cairo::ImageSurface, usize, f64)>> = RefCell::new(HashMap::new());
}

/// 把整份指令画到 cairo 上下文（坐标为逻辑像素）。`offsets`：按 id 平移顶层元素（拖动 ER 图的表时用）。
pub fn render(cr: &cairo::Context, scene: &Scene, offsets: &HashMap<String, (f64, f64)>, hide: &dyn Fn(&Item) -> bool) {
    GLYPHS.with(|g| *g.borrow_mut() = Some(scene.glyphs.clone()));
    render_inner(cr, scene, offsets, hide);
    GLYPHS.with(|g| *g.borrow_mut() = None);
}

fn render_inner(cr: &cairo::Context, scene: &Scene, offsets: &HashMap<String, (f64, f64)>, hide: &dyn Fn(&Item) -> bool) {
    if let Some(bg) = &scene.bg {
        set_rgba(cr, bg);
        cr.rectangle(0.0, 0.0, scene.w, scene.h);
        let _ = cr.fill();
    }
    for it in &scene.items {
        if hide(it) {
            continue;
        }
        let id = &it.common().id;
        if let Some((dx, dy)) = offsets.get(id) {
            let _ = cr.save();
            cr.translate(*dx, *dy);
            draw_item(cr, it);
            let _ = cr.restore();
        } else {
            draw_item(cr, it);
        }
    }
}

pub fn draw_item(cr: &cairo::Context, it: &Item) {
    match it {
        Item::Rect { x, y, w, h, r, fill, stroke, sw, dash, .. } => {
            let path = |cr: &cairo::Context| {
                if *r > 0.0 {
                    rounded_rect(cr, *x, *y, *w, *h, *r);
                } else {
                    cr.rectangle(*x, *y, *w, *h);
                }
            };
            if let Some(p) = fill {
                cr.new_path();
                path(cr);
                set_paint(cr, p);
                let _ = cr.fill();
            }
            if let Some(s) = stroke {
                cr.new_path();
                path(cr);
                stroke_with(cr, s, *sw, dash);
            }
        }
        Item::Line { x1, y1, x2, y2, stroke, sw, dash, cap, .. } => {
            let Some(s) = stroke else { return };
            cr.set_line_cap(match cap.as_str() {
                "round" => cairo::LineCap::Round,
                "square" => cairo::LineCap::Square,
                _ => cairo::LineCap::Butt,
            });
            cr.new_path();
            cr.move_to(*x1, *y1);
            cr.line_to(*x2, *y2);
            stroke_with(cr, s, *sw, dash);
            cr.set_line_cap(cairo::LineCap::Butt);
        }
        Item::Path { d, fill, stroke, sw, dash, cap, join, evenodd, .. } => {
            cr.set_fill_rule(if *evenodd { cairo::FillRule::EvenOdd } else { cairo::FillRule::Winding });
            cr.set_line_cap(match cap.as_str() {
                "round" => cairo::LineCap::Round,
                "square" => cairo::LineCap::Square,
                _ => cairo::LineCap::Butt,
            });
            cr.set_line_join(match join.as_str() {
                "round" => cairo::LineJoin::Round,
                "bevel" => cairo::LineJoin::Bevel,
                _ => cairo::LineJoin::Miter,
            });
            if let Some(p) = fill {
                cr.new_path();
                build_path(cr, d);
                set_paint(cr, p);
                let _ = cr.fill();
            }
            if let Some(s) = stroke {
                cr.new_path();
                build_path(cr, d);
                stroke_with(cr, s, *sw, dash);
            }
            cr.set_line_cap(cairo::LineCap::Butt);
            cr.set_line_join(cairo::LineJoin::Miter);
            cr.set_fill_rule(cairo::FillRule::Winding);
        }
        Item::Image { src, x, y, w, h, crop, clip, r, opacity, .. } => draw_image(cr, src, *x, *y, *w, *h, *crop, *clip, *r, *opacity),
        Item::Glyph { g, d, x, y, size, fill, .. } => {
            let table = GLYPHS.with(|t| t.borrow().clone());
            let cmds: Option<Vec<Cmd>> = if !d.is_empty() { Some(d.clone()) } else { table.as_ref().and_then(|t| t.get(g).cloned()) };
            let Some(cmds) = cmds else { return };
            let _ = cr.save();
            cr.translate(*x, *y);
            let k = size / 1000.0;
            cr.scale(k, k);
            cr.new_path();
            build_path(cr, &cmds);
            set_rgba(cr, fill);
            let _ = cr.fill();
            let _ = cr.restore();
        }
        Item::Circle { cx, cy, r, fill, stroke, sw, .. } => {
            if let Some(p) = fill {
                cr.new_path();
                cr.arc(*cx, *cy, *r, 0.0, std::f64::consts::TAU);
                set_paint(cr, p);
                let _ = cr.fill();
            }
            if let Some(s) = stroke {
                cr.new_path();
                cr.arc(*cx, *cy, *r, 0.0, std::f64::consts::TAU);
                stroke_with(cr, s, *sw, &[]);
            }
        }
        Item::Text { x, y, s, size, color, weight, mono, anchor, base, rot, max_w, italic, deco, lh, .. } => {
            if s.is_empty() {
                return;
            }
            let _ = cr.save();
            cr.translate(*x, *y);
            if *rot != 0.0 {
                cr.rotate(rot.to_radians());
            }
            let (layout, dx, dy, _, _) = text_layout_ex(cr, s, *size, *weight, *mono, anchor, base, *max_w, *italic, deco, *lh);
            cr.move_to(dx, dy);
            set_rgba(cr, color);
            pangocairo::functions::show_layout(cr, &layout);
            let _ = cr.restore();
        }
        Item::Group { items, clip, opacity, tx, ty, .. } => {
            let _ = cr.save();
            cr.translate(*tx, *ty);
            if let Some([x, y, w, h]) = clip {
                cr.rectangle(*x, *y, *w, *h);
                cr.clip();
            }
            if *opacity < 0.999 {
                cr.push_group();
                for i in items {
                    draw_item(cr, i);
                }
                let _ = cr.pop_group_to_source();
                let _ = cr.paint_with_alpha(*opacity);
            } else {
                for i in items {
                    draw_item(cr, i);
                }
            }
            let _ = cr.restore();
        }
    }
}

/// 画图片：已解码的就按取景框缩放画进 (x, y, w, h)，否则画占位底色。
fn draw_image(cr: &cairo::Context, src: &str, x: f64, y: f64, w: f64, h: f64, crop: Option<[f64; 4]>, clip: Option<[f64; 4]>, r: f64, opacity: f64) {
    let _ = cr.save();
    if let Some([cx, cy, cw, ch]) = clip {
        cr.rectangle(cx, cy, cw, ch);
        cr.clip();
    }
    if r > 0.0 {
        rounded_rect(cr, x, y, w, h, r);
    } else {
        cr.rectangle(x, y, w, h);
    }
    cr.clip();
    let surf = IMAGES.with(|m| m.borrow().get(src).map(|(s, _, ow)| (s.clone(), *ow)));
    match surf {
        Some((surf, orig_w)) => {
            let (iw, ih) = (surf.width() as f64, surf.height() as f64);
            // 取景框以原图像素计；解码后的位图可能被缩小过，按比例换算
            let k = if orig_w > 0.0 { iw / orig_w } else { 1.0 };
            let [sx, sy, sw, sh] = crop.unwrap_or([0.0, 0.0, iw / k, ih / k]);
            if sw > 0.0 && sh > 0.0 {
                cr.translate(x, y);
                cr.scale(w / (sw * k), h / (sh * k));
                let _ = cr.set_source_surface(&surf, -sx * k, -sy * k);
                let _ = cr.paint_with_alpha(opacity.clamp(0.0, 1.0));
            }
        }
        None => {
            let c = palette::color("bg-sunken");
            set_rgba(cr, &c);
            let _ = cr.paint();
        }
    }
    let _ = cr.restore();
}

/// 解码一张图（`file:<附件 id>` / `lemon://file/<id>` 按显示宽度解码；`data:` 内联；外部网址不加载）。
async fn load_image_surface(ws: &str, src: &str, px: i32) -> Option<(cairo::ImageSurface, f64)> {
    if let Some(rest) = src.strip_prefix("data:") {
        let (_, b64) = rest.split_once(',')?;
        let bytes = glib::base64_decode(b64);
        let tex = gdk::Texture::from_bytes(&glib::Bytes::from_owned(bytes)).ok()?;
        let w = tex.width() as f64;
        return texture_to_surface(&tex).map(|s| (s, w));
    }
    let id = crate::widgets::image::file_id(src)?;
    let path = crate::widgets::image::local_path(ws, &id).await?;
    let orig = gtk::gdk_pixbuf::Pixbuf::file_info(&path).map(|(_, w, _)| w as f64).unwrap_or(0.0);
    let pb = crate::widgets::image::load_scaled(&path, px.clamp(16, 4096))?;
    let tex = gdk::Texture::for_pixbuf(&pb);
    texture_to_surface(&tex).map(|s| (s, orig))
}

/// 已加载的图片引用计数加一；返回是否已经有了。
fn image_acquire(src: &str) -> bool {
    IMAGES.with(|m| {
        let mut m = m.borrow_mut();
        if let Some(e) = m.get_mut(src) {
            e.1 += 1;
            true
        } else {
            false
        }
    })
}

fn image_store(src: &str, surf: cairo::ImageSurface, orig_w: f64) {
    IMAGES.with(|m| {
        let mut m = m.borrow_mut();
        match m.get_mut(src) {
            Some(e) => {
                e.0 = surf;
                e.1 += 1;
                e.2 = orig_w;
            }
            None => {
                m.insert(src.to_string(), (surf, 1, orig_w));
                crate::core::rescount::inc("scene_image");
            }
        }
    });
}

fn image_release(src: &str) {
    IMAGES.with(|m| {
        let mut m = m.borrow_mut();
        let drop = match m.get_mut(src) {
            Some(e) => {
                e.1 = e.1.saturating_sub(1);
                e.1 == 0
            }
            None => false,
        };
        if drop {
            m.remove(src);
            crate::core::rescount::dec("scene_image");
        }
    });
}

/// 纹理 → cairo 位图。
fn texture_to_surface(t: &gdk::Texture) -> Option<cairo::ImageSurface> {
    let (w, h) = (t.width(), t.height());
    let mut surf = cairo::ImageSurface::create(cairo::Format::ARgb32, w, h).ok()?;
    let stride = surf.stride() as usize;
    {
        let mut data = surf.data().ok()?;
        t.download(&mut data, stride);
    }
    surf.mark_dirty();
    Some(surf)
}

/// 场景里用到的图片来源（含嵌套组），附显示宽度。
fn image_sources(items: &[Item], out: &mut Vec<(String, f64)>) {
    for it in items {
        match it {
            Item::Image { src, w, .. } if !src.is_empty() => {
                if !out.iter().any(|(s, _)| s == src) {
                    out.push((src.clone(), *w));
                }
            }
            Item::Group { items, .. } => image_sources(items, out),
            _ => {}
        }
    }
}

/// 解析 SVG 路径字符串（M L H V C S Q T A Z，大小写即绝对 / 相对），弧转三次贝塞尔，输出绝对坐标的命令。
pub fn parse_svg_path(d: &str) -> Vec<Cmd> {
    let mut toks: Vec<Tok> = Vec::new();
    let b = d.as_bytes();
    let mut i = 0;
    while i < b.len() {
        let c = b[i] as char;
        if c.is_ascii_alphabetic() && c != 'e' && c != 'E' {
            toks.push(Tok::Op(c));
            i += 1;
        } else if c == '-' || c == '+' || c == '.' || c.is_ascii_digit() {
            let start = i;
            let mut seen_dot = c == '.';
            i += 1;
            while i < b.len() {
                let ch = b[i] as char;
                if ch.is_ascii_digit() {
                    i += 1;
                } else if ch == '.' && !seen_dot {
                    seen_dot = true;
                    i += 1;
                } else if (ch == 'e' || ch == 'E') && i + 1 < b.len() {
                    i += 1;
                    if b[i] == b'-' || b[i] == b'+' {
                        i += 1;
                    }
                } else {
                    break;
                }
            }
            if let Ok(n) = d[start..i].parse::<f64>() {
                toks.push(Tok::Num(n));
            }
        } else {
            i += 1;
        }
    }
    let mut out = Vec::new();
    let (mut cx, mut cy) = (0.0f64, 0.0f64);
    let (mut sx, mut sy) = (0.0f64, 0.0f64);
    let mut last_c2: Option<(f64, f64)> = None;
    let mut last_q: Option<(f64, f64)> = None;
    // 按段落取数（同一个命令后面可以连写多组参数）
    let mut nums: Vec<f64> = Vec::new();
    let flush = |op: char, nums: &[f64], out: &mut Vec<Cmd>, cx: &mut f64, cy: &mut f64, sx: &mut f64, sy: &mut f64, last_c2: &mut Option<(f64, f64)>, last_q: &mut Option<(f64, f64)>| {
        let rel = op.is_ascii_lowercase();
        let up = op.to_ascii_uppercase();
        let n = match up {
            'M' | 'L' | 'T' => 2,
            'H' | 'V' => 1,
            'C' => 6,
            'S' | 'Q' => 4,
            'A' => 7,
            _ => 0,
        };
        if up == 'Z' {
            out.push(Cmd::Z);
            *cx = *sx;
            *cy = *sy;
            *last_c2 = None;
            *last_q = None;
            return;
        }
        if n == 0 {
            return;
        }
        let mut j = 0;
        let mut first = true;
        while j + n <= nums.len() {
            let a = &nums[j..j + n];
            let (ox, oy) = if rel { (*cx, *cy) } else { (0.0, 0.0) };
            let mut c2 = None;
            let mut q = None;
            match up {
                'M' => {
                    let (x, y) = (a[0] + ox, a[1] + oy);
                    if first {
                        out.push(Cmd::M(x, y));
                        *sx = x;
                        *sy = y;
                    } else {
                        out.push(Cmd::L(x, y));
                    }
                    *cx = x;
                    *cy = y;
                }
                'L' => {
                    let (x, y) = (a[0] + ox, a[1] + oy);
                    out.push(Cmd::L(x, y));
                    *cx = x;
                    *cy = y;
                }
                'H' => {
                    let x = a[0] + if rel { *cx } else { 0.0 };
                    out.push(Cmd::L(x, *cy));
                    *cx = x;
                }
                'V' => {
                    let y = a[0] + if rel { *cy } else { 0.0 };
                    out.push(Cmd::L(*cx, y));
                    *cy = y;
                }
                'C' => {
                    let (x1, y1, x2, y2, x, y) = (a[0] + ox, a[1] + oy, a[2] + ox, a[3] + oy, a[4] + ox, a[5] + oy);
                    out.push(Cmd::C(x1, y1, x2, y2, x, y));
                    c2 = Some((x2, y2));
                    *cx = x;
                    *cy = y;
                }
                'S' => {
                    let (x1, y1) = match *last_c2 {
                        Some((px, py)) => (2.0 * *cx - px, 2.0 * *cy - py),
                        None => (*cx, *cy),
                    };
                    let (x2, y2, x, y) = (a[0] + ox, a[1] + oy, a[2] + ox, a[3] + oy);
                    out.push(Cmd::C(x1, y1, x2, y2, x, y));
                    c2 = Some((x2, y2));
                    *cx = x;
                    *cy = y;
                }
                'Q' => {
                    let (x1, y1, x, y) = (a[0] + ox, a[1] + oy, a[2] + ox, a[3] + oy);
                    out.push(Cmd::Q(x1, y1, x, y));
                    q = Some((x1, y1));
                    *cx = x;
                    *cy = y;
                }
                'T' => {
                    let (x1, y1) = match *last_q {
                        Some((px, py)) => (2.0 * *cx - px, 2.0 * *cy - py),
                        None => (*cx, *cy),
                    };
                    let (x, y) = (a[0] + ox, a[1] + oy);
                    out.push(Cmd::Q(x1, y1, x, y));
                    q = Some((x1, y1));
                    *cx = x;
                    *cy = y;
                }
                'A' => {
                    let (x, y) = (a[5] + ox, a[6] + oy);
                    arc_to_cubic(out, *cx, *cy, a[0], a[1], a[2], a[3] != 0.0, a[4] != 0.0, x, y);
                    *cx = x;
                    *cy = y;
                }
                _ => {}
            }
            *last_c2 = c2;
            *last_q = q;
            first = false;
            j += n;
        }
    };
    let mut cur: Option<char> = None;
    for t in toks {
        match t {
            Tok::Op(c) => {
                if let Some(o) = cur {
                    flush(o, &nums, &mut out, &mut cx, &mut cy, &mut sx, &mut sy, &mut last_c2, &mut last_q);
                }
                nums.clear();
                if c == 'Z' || c == 'z' {
                    flush(c, &nums, &mut out, &mut cx, &mut cy, &mut sx, &mut sy, &mut last_c2, &mut last_q);
                    cur = None;
                } else {
                    cur = Some(c);
                }
            }
            Tok::Num(n) => nums.push(n),
        }
    }
    if let Some(o) = cur {
        flush(o, &nums, &mut out, &mut cx, &mut cy, &mut sx, &mut sy, &mut last_c2, &mut last_q);
    }
    out
}

enum Tok {
    Op(char),
    Num(f64),
}

/// SVG 椭圆弧（端点参数化）→ 三次贝塞尔（每段不超过 90°）。
fn arc_to_cubic(out: &mut Vec<Cmd>, x1: f64, y1: f64, rx: f64, ry: f64, phi_deg: f64, large: bool, sweep: bool, x2: f64, y2: f64) {
    let (mut rx, mut ry) = (rx.abs(), ry.abs());
    if rx == 0.0 || ry == 0.0 || (x1 == x2 && y1 == y2) {
        out.push(Cmd::L(x2, y2));
        return;
    }
    let phi = phi_deg.to_radians();
    let (sp, cp) = phi.sin_cos();
    let dx = (x1 - x2) / 2.0;
    let dy = (y1 - y2) / 2.0;
    let x1p = cp * dx + sp * dy;
    let y1p = -sp * dx + cp * dy;
    let lam = (x1p * x1p) / (rx * rx) + (y1p * y1p) / (ry * ry);
    if lam > 1.0 {
        let s = lam.sqrt();
        rx *= s;
        ry *= s;
    }
    let num = rx * rx * ry * ry - rx * rx * y1p * y1p - ry * ry * x1p * x1p;
    let den = rx * rx * y1p * y1p + ry * ry * x1p * x1p;
    let mut coef = if den > 0.0 { (num / den).max(0.0).sqrt() } else { 0.0 };
    if large == sweep {
        coef = -coef;
    }
    let cxp = coef * rx * y1p / ry;
    let cyp = -coef * ry * x1p / rx;
    let cx = cp * cxp - sp * cyp + (x1 + x2) / 2.0;
    let cy = sp * cxp + cp * cyp + (y1 + y2) / 2.0;
    let ang = |ux: f64, uy: f64, vx: f64, vy: f64| -> f64 {
        let a = (ux * vy - uy * vx).atan2(ux * vx + uy * vy);
        a
    };
    let t1 = ang(1.0, 0.0, (x1p - cxp) / rx, (y1p - cyp) / ry);
    let mut dt = ang((x1p - cxp) / rx, (y1p - cyp) / ry, (-x1p - cxp) / rx, (-y1p - cyp) / ry);
    if !sweep && dt > 0.0 {
        dt -= std::f64::consts::TAU;
    } else if sweep && dt < 0.0 {
        dt += std::f64::consts::TAU;
    }
    let segs = (dt.abs() / std::f64::consts::FRAC_PI_2).ceil().max(1.0) as usize;
    let delta = dt / segs as f64;
    let kappa = 4.0 / 3.0 * (delta / 4.0).tan();
    let pt = |t: f64| -> (f64, f64) {
        let (st, ct) = t.sin_cos();
        (cx + rx * ct * cp - ry * st * sp, cy + rx * ct * sp + ry * st * cp)
    };
    let dpt = |t: f64| -> (f64, f64) {
        let (st, ct) = t.sin_cos();
        (-rx * st * cp - ry * ct * sp, -rx * st * sp + ry * ct * cp)
    };
    let mut t = t1;
    for _ in 0..segs {
        let (p0x, p0y) = pt(t);
        let (d0x, d0y) = dpt(t);
        let t2 = t + delta;
        let (p3x, p3y) = pt(t2);
        let (d3x, d3y) = dpt(t2);
        out.push(Cmd::C(p0x + kappa * d0x, p0y + kappa * d0y, p3x - kappa * d3x, p3y - kappa * d3y, p3x, p3y));
        t = t2;
    }
}

// ---------- 命中测试 ----------

fn measure_cr() -> cairo::Context {
    thread_local! {
        static SURF: cairo::ImageSurface = cairo::ImageSurface::create(cairo::Format::ARgb32, 4, 4).expect("cairo");
    }
    SURF.with(|s| cairo::Context::new(s).expect("cairo"))
}

fn item_hit(it: &Item, x: f64, y: f64) -> Option<Common> {
    let c = it.common();
    let interesting = c.tip.is_some() || c.act.is_some();
    match it {
        Item::Group { items, tx, ty, clip, .. } => {
            let (lx, ly) = (x - tx, y - ty);
            if let Some([cx, cy, cw, ch]) = clip {
                if lx < *cx || ly < *cy || lx > cx + cw || ly > cy + ch {
                    return None;
                }
            }
            for i in items.iter().rev() {
                if let Some(h) = item_hit(i, lx, ly) {
                    return Some(h);
                }
            }
            if interesting {
                // 组本身带 tip/act：按子元素的包围盒判断
                let (a, b, cw, ch) = bbox(items);
                if lx >= a && ly >= b && lx <= a + cw && ly <= b + ch {
                    return Some(c.clone());
                }
            }
            None
        }
        _ if !interesting => None,
        Item::Rect { x: rx, y: ry, w, h, .. } | Item::Image { x: rx, y: ry, w, h, .. } => (x >= *rx && y >= *ry && x <= rx + w && y <= ry + h).then(|| c.clone()),
        Item::Glyph { .. } => None,
        Item::Circle { cx, cy, r, .. } => (((x - cx).powi(2) + (y - cy).powi(2)).sqrt() <= r.max(4.0)).then(|| c.clone()),
        Item::Line { x1, y1, x2, y2, sw, .. } => {
            let (dx, dy) = (x2 - x1, y2 - y1);
            let len2 = dx * dx + dy * dy;
            let t = if len2 > 0.0 { (((x - x1) * dx + (y - y1) * dy) / len2).clamp(0.0, 1.0) } else { 0.0 };
            let (px, py) = (x1 + t * dx, y1 + t * dy);
            (((x - px).powi(2) + (y - py).powi(2)).sqrt() <= sw.max(1.0) / 2.0 + 3.0).then(|| c.clone())
        }
        Item::Path { d, fill, .. } => {
            let cr = measure_cr();
            build_path(&cr, d);
            let inside = if fill.is_some() { cr.in_fill(x, y).unwrap_or(false) } else { false };
            if inside {
                return Some(c.clone());
            }
            cr.set_line_width(6.0);
            cr.in_stroke(x, y).unwrap_or(false).then(|| c.clone())
        }
        Item::Text { x: tx, y: ty, s, size, weight, mono, anchor, base, max_w, .. } => {
            let cr = measure_cr();
            let (_, dx, dy, w, h) = text_layout(&cr, s, *size, *weight, *mono, anchor, base, *max_w);
            let (l, t) = (tx + dx, ty + dy);
            (x >= l && y >= t && x <= l + w && y <= t + h).then(|| c.clone())
        }
    }
}

fn bbox(items: &[Item]) -> (f64, f64, f64, f64) {
    let (mut x0, mut y0, mut x1, mut y1) = (f64::MAX, f64::MAX, f64::MIN, f64::MIN);
    let mut add = |a: f64, b: f64, c: f64, d: f64| {
        x0 = x0.min(a);
        y0 = y0.min(b);
        x1 = x1.max(c);
        y1 = y1.max(d);
    };
    for it in items {
        match it {
            Item::Rect { x, y, w, h, .. } | Item::Image { x, y, w, h, .. } => add(*x, *y, x + w, y + h),
            Item::Glyph { x, y, size, .. } => add(*x, y - size, x + size * 0.6, y + size * 0.3),
            Item::Circle { cx, cy, r, .. } => add(cx - r, cy - r, cx + r, cy + r),
            Item::Line { x1, y1, x2, y2, .. } => add(x1.min(*x2), y1.min(*y2), x1.max(*x2), y1.max(*y2)),
            Item::Text { x, y, size, .. } => add(*x, y - size, x + size * 4.0, y + size * 0.4),
            Item::Path { d, .. } => {
                for c in d {
                    match c {
                        Cmd::M(a, b) | Cmd::L(a, b) | Cmd::C(_, _, _, _, a, b) | Cmd::Q(_, _, a, b) => add(*a, *b, *a, *b),
                        Cmd::Z => {}
                    }
                }
            }
            Item::Group { items, tx, ty, .. } => {
                let (a, b, w, h) = bbox(items);
                if w >= 0.0 {
                    add(a + tx, b + ty, a + tx + w, b + ty + h);
                }
            }
        }
    }
    if x0 > x1 {
        return (0.0, 0.0, -1.0, -1.0);
    }
    (x0, y0, x1 - x0, y1 - y0)
}

/// 倒序找第一个包含该点、带 tip/act 的元素。
pub fn hit_test(scene: &Scene, offsets: &HashMap<String, (f64, f64)>, x: f64, y: f64) -> Option<Common> {
    for it in scene.items.iter().rev() {
        let (dx, dy) = offsets.get(&it.common().id).copied().unwrap_or((0.0, 0.0));
        if let Some(h) = item_hit(it, x - dx, y - dy) {
            return Some(h);
        }
    }
    None
}

/// 顶层带 id 的元素里，哪个包含该点（ER 图拖表格用）。
pub fn hit_id(scene: &Scene, offsets: &HashMap<String, (f64, f64)>, x: f64, y: f64) -> Option<String> {
    for it in scene.items.iter().rev() {
        let id = &it.common().id;
        // __ 开头的是核心内部的组（ER 图的连线 __edges），不能拖
        if id.is_empty() || id.starts_with("__") {
            continue;
        }
        let (dx, dy) = offsets.get(id).copied().unwrap_or((0.0, 0.0));
        let (a, b, w, h) = bbox(std::slice::from_ref(it));
        if w >= 0.0 && x - dx >= a && y - dy >= b && x - dx <= a + w && y - dy <= b + h {
            return Some(id.clone());
        }
    }
    None
}

/// 画一张 PNG（默认 2 倍分辨率）。
pub fn export_png(scene: &Scene, path: &std::path::Path, scale: f64) -> Result<(), String> {
    let w = (scene.w * scale).ceil().max(1.0) as i32;
    let h = (scene.h * scale).ceil().max(1.0) as i32;
    let surf = cairo::ImageSurface::create(cairo::Format::ARgb32, w, h).map_err(|e| e.to_string())?;
    {
        let cr = cairo::Context::new(&surf).map_err(|e| e.to_string())?;
        cr.scale(scale, scale);
        if scene.bg.is_none() {
            set_rgba(&cr, &palette::color("bg"));
            let _ = cr.paint();
        }
        render(&cr, scene, &HashMap::new(), &|_| false);
    }
    let mut file = std::fs::File::create(path).map_err(|e| e.to_string())?;
    surf.write_to_png(&mut file).map_err(|e| e.to_string())
}

// ---------- 控件 ----------

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Fit {
    /// 按宽度缩小以放下（聊天、报告里的图表与 Mermaid）
    Width,
    /// 自由缩放与平移（ER 图）
    Free,
}

type ActFn = Rc<dyn Fn(Value)>;
type CamFn = Rc<dyn Fn(Value)>;
type NodeFn = Rc<dyn Fn(&str, f64, f64, bool)>;

thread_local! {
    /// 存活的 SceneView（弱引用），只给自测抽查颜色用
    static LIVE: RefCell<Vec<std::rc::Weak<SceneView>>> = const { RefCell::new(Vec::new()) };
}

/// 自测用：当前显示中的场景里文字与公式字形的颜色（`(kind, 颜色)`，kind 为 text / glyph）。
pub fn live_text_colors() -> Vec<(&'static str, gdk::RGBA)> {
    fn walk(items: &[Item], out: &mut Vec<(&'static str, gdk::RGBA)>) {
        for it in items {
            match it {
                Item::Text { color, .. } => out.push(("text", *color)),
                Item::Glyph { fill, .. } => out.push(("glyph", *fill)),
                Item::Group { items, .. } => walk(items, out),
                _ => {}
            }
        }
    }
    let mut out = Vec::new();
    let views: Vec<Rc<SceneView>> = LIVE.with(|l| l.borrow().iter().filter_map(|w| w.upgrade()).collect());
    for v in views {
        if !v.area.is_mapped() {
            continue;
        }
        if let Some(s) = v.scene.borrow().as_ref() {
            walk(&s.items, &mut out);
        }
    }
    out
}

pub struct SceneView {
    pub area: gtk::DrawingArea,
    scene: RefCell<Option<Rc<Scene>>>,
    fit: Cell<Fit>,
    zoom: Cell<f64>,
    pan: Cell<(f64, f64)>,
    hover: RefCell<Option<(usize, f64, f64)>>,
    pub offsets: RefCell<HashMap<String, (f64, f64)>>,
    hidden_ids: RefCell<Option<Rc<dyn Fn(&Item) -> bool>>>,
    on_act: RefCell<Option<ActFn>>,
    on_camera: RefCell<Option<CamFn>>,
    on_node: RefCell<Option<NodeFn>>,
    drag: RefCell<Option<DragState>>,
    cam_pending: RefCell<Option<Value>>,
    cam_timer: RefCell<Option<glib::SourceId>>,
    max_h: Cell<f64>,
    /// 最近一次分到的宽度（按宽度缩小时据此算高度）
    last_w: Cell<f64>,
    me: RefCell<std::rc::Weak<SceneView>>,
    /// 这个视图持有的已解码图片（引用计数，视图释放时归还）
    images: RefCell<Vec<String>>,
    _t: crate::core::rescount::Tracker,
}

impl Drop for SceneView {
    fn drop(&mut self) {
        for src in self.images.borrow_mut().drain(..) {
            image_release(&src);
        }
        if let Some(t) = self.cam_timer.borrow_mut().take() {
            t.remove();
        }
    }
}

#[derive(Clone)]
enum DragState {
    Pan { p0: (f64, f64) },
    Node { id: String, o0: (f64, f64) },
    Camera { cam0: Value },
}

impl SceneView {
    pub fn new(fit: Fit) -> Rc<Self> {
        let area = gtk::DrawingArea::new();
        area.set_hexpand(true);
        let v = Rc::new(SceneView {
            area,
            scene: RefCell::new(None),
            fit: Cell::new(fit),
            zoom: Cell::new(1.0),
            pan: Cell::new((0.0, 0.0)),
            hover: RefCell::new(None),
            offsets: RefCell::new(HashMap::new()),
            hidden_ids: RefCell::new(None),
            on_act: RefCell::new(None),
            on_camera: RefCell::new(None),
            on_node: RefCell::new(None),
            drag: RefCell::new(None),
            cam_pending: RefCell::new(None),
            cam_timer: RefCell::new(None),
            max_h: Cell::new(0.0),
            last_w: Cell::new(0.0),
            me: RefCell::new(std::rc::Weak::new()),
            images: RefCell::new(Vec::new()),
            _t: crate::core::rescount::Tracker::new("scene"),
        });
        v.me.replace(Rc::downgrade(&v));
        LIVE.with(|l| {
            let mut l = l.borrow_mut();
            l.retain(|w| w.strong_count() > 0);
            l.push(Rc::downgrade(&v));
        });
        {
            let w = Rc::downgrade(&v);
            v.area.set_draw_func(move |_, cr, width, height| {
                if let Some(v) = w.upgrade() {
                    v.draw(cr, width as f64, height as f64);
                }
            });
            // 按宽度缩小的图：宽度变了重新算高度（自然大小的 Mermaid 放不下时整体缩小，高度跟着缩）
            let w = Rc::downgrade(&v);
            v.area.connect_resize(move |_, width, _| {
                if let Some(v) = w.upgrade() {
                    if (v.last_w.get() - width as f64).abs() >= 1.0 {
                        v.last_w.set(width as f64);
                        let me = v.me.borrow().clone();
                        // 不能在分配尺寸的过程中改尺寸请求：放到空闲时
                        glib::idle_add_local_once(move || {
                            if let Some(v) = me.upgrade() {
                                v.update_size();
                            }
                        });
                    }
                }
            });
        }
        let motion = gtk::EventControllerMotion::new();
        {
            let w = Rc::downgrade(&v);
            motion.connect_motion(move |_, x, y| {
                if let Some(v) = w.upgrade() {
                    v.on_motion(x, y);
                }
            });
            let w = Rc::downgrade(&v);
            motion.connect_leave(move |_| {
                if let Some(v) = w.upgrade() {
                    v.hover.replace(None);
                    v.area.queue_draw();
                }
            });
        }
        v.area.add_controller(motion);
        let click = gtk::GestureClick::new();
        {
            let w = Rc::downgrade(&v);
            click.connect_released(move |_, n, x, y| {
                if let Some(v) = w.upgrade() {
                    if n == 1 {
                        v.on_click(x, y);
                    }
                }
            });
        }
        v.area.add_controller(click);
        let drag = gtk::GestureDrag::new();
        {
            let w = Rc::downgrade(&v);
            drag.connect_drag_begin(move |_, x, y| {
                if let Some(v) = w.upgrade() {
                    v.on_drag_begin(x, y);
                }
            });
            let w = Rc::downgrade(&v);
            drag.connect_drag_update(move |_, dx, dy| {
                if let Some(v) = w.upgrade() {
                    v.on_drag_update(dx, dy);
                }
            });
            let w = Rc::downgrade(&v);
            drag.connect_drag_end(move |_, dx, dy| {
                if let Some(v) = w.upgrade() {
                    v.on_drag_end(dx, dy);
                }
            });
        }
        v.area.add_controller(drag);
        if fit == Fit::Free {
            let scroll = gtk::EventControllerScroll::new(gtk::EventControllerScrollFlags::VERTICAL);
            let w = Rc::downgrade(&v);
            scroll.connect_scroll(move |c, _, dy| {
                let Some(v) = w.upgrade() else { return glib::Propagation::Proceed };
                let ctrl = c.current_event_state().contains(gdk::ModifierType::CONTROL_MASK);
                if ctrl || v.fit.get() == Fit::Free {
                    let factor = if dy < 0.0 { 1.1 } else { 1.0 / 1.1 };
                    v.zoom_by(factor);
                    return glib::Propagation::Stop;
                }
                glib::Propagation::Proceed
            });
            v.area.add_controller(scroll);
        }
        v
    }

    pub fn set_scene(&self, s: Scene) {
        let s = Rc::new(s);
        self.load_images(&s);
        self.scene.replace(Some(s));
        self.hover.replace(None);
        self.update_size();
        self.area.queue_draw();
    }

    pub fn scene(&self) -> Option<Rc<Scene>> {
        self.scene.borrow().clone()
    }

    /// 清掉场景（控件不再显示内容时释放 Scene 与图片）。
    pub fn clear(&self) {
        self.scene.replace(None);
        for src in self.images.borrow_mut().drain(..) {
            image_release(&src);
        }
        self.area.queue_draw();
    }

    /// 最大高度（按宽度缩小时，超过就再缩小）。
    pub fn set_max_height(&self, h: f64) {
        self.max_h.set(h);
        self.update_size();
    }

    /// 按场景里的 image 元素加载图片：新场景用到的先加载，不再用到的归还。
    fn load_images(&self, s: &Scene) {
        let mut want = Vec::new();
        image_sources(&s.items, &mut want);
        let old: Vec<String> = self.images.borrow().clone();
        for src in old.iter().filter(|o| !want.iter().any(|(w, _)| w == *o)) {
            image_release(src);
        }
        self.images.borrow_mut().retain(|o| want.iter().any(|(w, _)| w == o));
        let scale = self.area.scale_factor().max(1);
        for (src, w) in want {
            if self.images.borrow().contains(&src) {
                continue;
            }
            if image_acquire(&src) {
                self.images.borrow_mut().push(src);
                continue;
            }
            let me = self.me.borrow().clone();
            let ws = crate::core::ctx::ctx().active();
            glib::spawn_future_local(async move {
                let surf = load_image_surface(&ws, &src, (w.max(16.0) as i32) * scale).await;
                let Some(v) = me.upgrade() else { return };
                let Some((surf, orig_w)) = surf else { return };
                // 期间场景可能换了：还要这张图才存
                let still = v.scene.borrow().as_ref().map(|s| {
                    let mut l = Vec::new();
                    image_sources(&s.items, &mut l);
                    l.iter().any(|(x, _)| *x == src)
                }).unwrap_or(false);
                if !still || v.images.borrow().contains(&src) {
                    return;
                }
                image_store(&src, surf, orig_w);
                v.images.borrow_mut().push(src);
                v.area.queue_draw();
            });
        }
    }

    /// 换掉顶层某个 group 的内容（ER 图拖动表格时用 render.erd_edges 的结果换 __edges），不动其他元素与提示。
    pub fn replace_group(&self, id: &str, items: Vec<Item>) {
        let Some(cur) = self.scene.borrow().clone() else { return };
        let mut s = (*cur).clone();
        for it in s.items.iter_mut() {
            if let Item::Group { items: kids, c, .. } = it {
                if c.id == id {
                    *kids = items;
                    break;
                }
            }
        }
        self.scene.replace(Some(Rc::new(s)));
        self.area.queue_draw();
    }

    fn update_size(&self) {
        if self.fit.get() != Fit::Width {
            return;
        }
        let Some(s) = self.scene.borrow().clone() else { return };
        let w = self.last_w.get();
        let k = if w > 0.0 && s.w > 0.0 { (w / s.w).min(1.0) } else { 1.0 };
        let mut h = s.h * k;
        if self.max_h.get() > 0.0 {
            h = h.min(self.max_h.get());
        }
        let h = h.ceil().max(20.0) as i32;
        if self.area.content_height() != h {
            self.area.set_content_height(h);
        }
        // 明确设成不横向撑开的（居中的块公式）按场景自然宽度占位；其余给 1，由父控件分配宽度后按宽度缩放
        let natural = self.area.is_hexpand_set() && !self.area.hexpands();
        let cw = if natural { s.w.ceil().max(1.0) as i32 } else { 1 };
        if self.area.content_width() != cw {
            self.area.set_content_width(cw);
        }
    }

    pub fn connect_act(&self, f: impl Fn(Value) + 'static) {
        self.on_act.replace(Some(Rc::new(f)));
    }

    pub fn connect_camera(&self, f: impl Fn(Value) + 'static) {
        self.on_camera.replace(Some(Rc::new(f)));
    }

    /// 拖动带 id 的顶层元素：回调 (id, 累计偏移 x, y, 是否结束)。
    pub fn connect_node_drag(&self, f: impl Fn(&str, f64, f64, bool) + 'static) {
        self.on_node.replace(Some(Rc::new(f)));
    }

    // ---------- 缩放与平移 ----------

    fn scale_and_origin(&self, w: f64, _h: f64) -> (f64, f64, f64) {
        let Some(s) = self.scene.borrow().clone() else { return (1.0, 0.0, 0.0) };
        match self.fit.get() {
            Fit::Width => {
                let mut k = if s.w > 0.0 { (w / s.w).min(1.0) } else { 1.0 };
                if self.max_h.get() > 0.0 && s.h * k > self.max_h.get() {
                    k = self.max_h.get() / s.h;
                }
                let ox = ((w - s.w * k) / 2.0).max(0.0);
                (k, ox, 0.0)
            }
            Fit::Free => {
                let (px, py) = self.pan.get();
                (self.zoom.get(), px, py)
            }
        }
    }

    pub fn zoom_by(&self, f: f64) {
        let (w, h) = (self.area.width() as f64, self.area.height() as f64);
        let old = self.zoom.get();
        let new = (old * f).clamp(0.1, 4.0);
        // 以画布中心为基准缩放
        let (px, py) = self.pan.get();
        let cx = (w / 2.0 - px) / old;
        let cy = (h / 2.0 - py) / old;
        self.pan.set((w / 2.0 - cx * new, h / 2.0 - cy * new));
        self.zoom.set(new);
        self.area.queue_draw();
    }

    /// 适应窗口。
    pub fn fit_view(&self) {
        let Some(s) = self.scene.borrow().clone() else { return };
        let (w, h) = (self.area.width() as f64, self.area.height() as f64);
        if s.w <= 0.0 || s.h <= 0.0 || w <= 0.0 || h <= 0.0 {
            return;
        }
        let z = ((w - 24.0) / s.w).min((h - 24.0) / s.h).clamp(0.1, 1.5);
        self.zoom.set(z);
        self.pan.set(((w - s.w * z) / 2.0, (h - s.h * z) / 2.0));
        self.area.queue_draw();
    }

    pub fn reset_zoom(&self) {
        self.zoom.set(1.0);
        self.pan.set((12.0, 12.0));
        self.area.queue_draw();
    }

    fn to_scene(&self, x: f64, y: f64) -> (f64, f64) {
        let (k, ox, oy) = self.scale_and_origin(self.area.width() as f64, self.area.height() as f64);
        ((x - ox) / k, (y - oy) / k)
    }

    // ---------- 事件 ----------

    fn on_motion(&self, x: f64, y: f64) {
        let Some(s) = self.scene.borrow().clone() else { return };
        let (sx, sy) = self.to_scene(x, y);
        let hit = hit_test(&s, &self.offsets.borrow(), sx, sy);
        let tip = hit.as_ref().and_then(|c| c.tip);
        let cursor = if hit.as_ref().map(|c| c.act.is_some()).unwrap_or(false) { "pointer" } else { "default" };
        self.area.set_cursor_from_name(Some(cursor));
        let new = tip.map(|t| (t, x, y));
        let changed = *self.hover.borrow() != new;
        if changed {
            self.hover.replace(new);
            self.area.queue_draw();
        }
    }

    fn on_click(&self, x: f64, y: f64) {
        let Some(s) = self.scene.borrow().clone() else { return };
        let (sx, sy) = self.to_scene(x, y);
        if let Some(c) = hit_test(&s, &self.offsets.borrow(), sx, sy) {
            if let Some(a) = c.act.and_then(|i| s.acts.get(i)).cloned() {
                let cb = self.on_act.borrow().clone();
                if let Some(f) = cb {
                    f(a);
                }
            }
        }
    }

    fn on_drag_begin(&self, x: f64, y: f64) {
        let Some(s) = self.scene.borrow().clone() else { return };
        if let Some(cam) = &s.camera {
            if self.on_camera.borrow().is_some() {
                self.drag.replace(Some(DragState::Camera { cam0: cam.clone() }));
                return;
            }
        }
        if self.fit.get() == Fit::Free {
            let (sx, sy) = self.to_scene(x, y);
            if self.on_node.borrow().is_some() {
                if let Some(id) = hit_id(&s, &self.offsets.borrow(), sx, sy) {
                    let o0 = self.offsets.borrow().get(&id).copied().unwrap_or((0.0, 0.0));
                    self.drag.replace(Some(DragState::Node { id, o0 }));
                    return;
                }
            }
            self.drag.replace(Some(DragState::Pan { p0: self.pan.get() }));
        }
    }

    fn on_drag_update(&self, dx: f64, dy: f64) {
        let st = self.drag.borrow().clone();
        match st {
            Some(DragState::Pan { p0, .. }) => {
                self.pan.set((p0.0 + dx, p0.1 + dy));
                self.area.queue_draw();
            }
            Some(DragState::Node { id, o0 }) => {
                let k = self.zoom.get();
                let off = (o0.0 + dx / k, o0.1 + dy / k);
                self.offsets.borrow_mut().insert(id.clone(), off);
                self.area.queue_draw();
                let cb = self.on_node.borrow().clone();
                if let Some(f) = cb {
                    f(&id, off.0, off.1, false);
                }
            }
            Some(DragState::Camera { cam0 }) => {
                let a = cam0.get("alpha").and_then(Value::as_f64).unwrap_or(30.0);
                let b = cam0.get("beta").and_then(Value::as_f64).unwrap_or(40.0);
                let mut cam = cam0.clone();
                cam["alpha"] = json!((a + dy * 0.4).clamp(-90.0, 90.0));
                cam["beta"] = json!(b + dx * 0.4);
                self.queue_camera(cam);
            }
            None => {}
        }
        let _ = dx;
    }

    fn on_drag_end(&self, _dx: f64, _dy: f64) {
        let st = self.drag.replace(None);
        if let Some(DragState::Node { id, .. }) = st {
            let off = self.offsets.borrow().get(&id).copied().unwrap_or((0.0, 0.0));
            let cb = self.on_node.borrow().clone();
            if let Some(f) = cb {
                f(&id, off.0, off.1, true);
            }
        }
    }

    /// 相机变化节流：立即发一次，之后 33 ms 内的变化合并成一次补发（每秒最多 30 次）。
    fn queue_camera(&self, cam: Value) {
        self.cam_pending.replace(Some(cam));
        if self.cam_timer.borrow().is_none() {
            self.pump_camera();
        }
    }

    fn pump_camera(&self) {
        let Some(c) = self.cam_pending.borrow_mut().take() else { return };
        let cb = self.on_camera.borrow().clone();
        if let Some(f) = cb {
            f(c);
        }
        let me = self.me.borrow().clone();
        let id = glib::timeout_add_local_once(std::time::Duration::from_millis(33), move || {
            if let Some(v) = me.upgrade() {
                v.cam_timer.replace(None);
                if v.cam_pending.borrow().is_some() {
                    v.pump_camera();
                }
            }
        });
        self.cam_timer.replace(Some(id));
    }

    // ---------- 绘制 ----------

    fn draw(&self, cr: &cairo::Context, w: f64, h: f64) {
        let Some(s) = self.scene.borrow().clone() else { return };
        let (k, ox, oy) = self.scale_and_origin(w, h);
        let _ = cr.save();
        cr.translate(ox, oy);
        cr.scale(k, k);
        let hide = self.hidden_ids.borrow().clone();
        let none = |_: &Item| false;
        match &hide {
            Some(f) => render(cr, &s, &self.offsets.borrow(), f.as_ref()),
            None => render(cr, &s, &self.offsets.borrow(), &none),
        }
        let _ = cr.restore();
        if let Some((tip, x, y)) = *self.hover.borrow() {
            if let Some(t) = s.tips.get(tip) {
                draw_tip(cr, t, x, y, w, h);
            }
        }
    }
}

/// 悬停提示：标题 + 每行（色块、名称、值）。
fn draw_tip(cr: &cairo::Context, tip: &Value, x: f64, y: f64, w: f64, h: f64) {
    let title = tip.get("title").and_then(Value::as_str).unwrap_or("");
    let rows = tip.get("rows").and_then(Value::as_array).cloned().unwrap_or_default();
    let size = crate::core::metrics::fonts().size_px.max(11.0) * 0.92;
    let pad = 8.0;
    let line_h = size * 1.45;
    let mut layouts = Vec::new();
    let mut width: f64 = 0.0;
    if !title.is_empty() {
        let (l, _, _, lw, _) = text_layout(cr, title, size, 700, false, "start", "top", 0.0);
        width = width.max(lw);
        layouts.push((l, None, None));
    }
    for r in &rows {
        let label = r.get("label").and_then(Value::as_str).unwrap_or("");
        let value = r.get("value").map(crate::core::model::value_text).unwrap_or_default();
        let (ll, _, _, lw, _) = text_layout(cr, label, size, 400, false, "start", "top", 0.0);
        let (vl, _, _, vw, _) = text_layout(cr, &value, size, 600, false, "start", "top", 0.0);
        width = width.max(14.0 + lw + 16.0 + vw);
        layouts.push((ll, Some(vl), r.get("color").and_then(Value::as_str).and_then(palette::parse)));
    }
    if layouts.is_empty() {
        return;
    }
    let bw = width + pad * 2.0;
    let bh = layouts.len() as f64 * line_h + pad * 2.0 - (line_h - size * 1.2);
    let mut bx = x + 14.0;
    let mut by = y + 14.0;
    if bx + bw > w {
        bx = (x - 14.0 - bw).max(2.0);
    }
    if by + bh > h {
        by = (y - 14.0 - bh).max(2.0);
    }
    let bg = palette::color("bg");
    let border = palette::color("border");
    let text = palette::color("text");
    let text2 = palette::color("text_secondary");
    cr.new_path();
    rounded_rect(cr, bx, by, bw, bh, 6.0);
    set_rgba(cr, &gdk::RGBA::new(bg.red(), bg.green(), bg.blue(), 0.97));
    let _ = cr.fill_preserve();
    set_rgba(cr, &border);
    cr.set_line_width(1.0);
    let _ = cr.stroke();
    let mut yy = by + pad;
    for (l, v, c) in &layouts {
        let mut xx = bx + pad;
        if let Some(c) = c {
            set_rgba(cr, c);
            rounded_rect(cr, xx, yy + size * 0.3, 8.0, 8.0, 2.0);
            let _ = cr.fill();
            xx += 14.0;
        }
        cr.move_to(xx, yy);
        set_rgba(cr, if v.is_some() { &text2 } else { &text });
        pangocairo::functions::show_layout(cr, l);
        if let Some(v) = v {
            let (_, logical) = v.extents();
            let vw = logical.width() as f64 / pango::SCALE as f64;
            cr.move_to(bx + bw - pad - vw, yy);
            set_rgba(cr, &text);
            pangocairo::functions::show_layout(cr, v);
        }
        yy += line_h;
    }
}
