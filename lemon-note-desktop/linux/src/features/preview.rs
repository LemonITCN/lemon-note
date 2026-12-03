//! 文件预览（docs/desktop.md §6.6）：仓库里的散落文件与附件在标签页里原生预览。
//!
//! - 先 `api.download {ws, file_id}` 取本机路径（副本里已有就直接用）。
//! - 图片：GdkPixbuf 按显示尺寸解码（最长边 2048），可在「适应窗口 / 原始大小」之间切换。
//! - PDF：运行时 dlopen `libpoppler-glib.so.8`（可选依赖，没有时只给「用默认程序打开」），
//!   每页一个绘图区，只在绘制时渲染可见页，不缓存整份位图；关闭标签时释放文档。
//! - 纯文本与代码：只读文本框 + 核心代码着色，超过 2 MB 只读前 2 MB。
//! - 音视频：GtkVideo + GtkMediaFile（走 GTK 的 GStreamer 媒体后端，可选）；后端不可用时提示并给「用默认程序打开」。
//! - 其他：文件图标、名称、大小，「用默认程序打开」「在文件管理器中显示」。

use std::cell::{Cell, RefCell};
use std::ffi::{c_char, c_double, c_int, c_void, CString};
use std::rc::Rc;

use gtk::prelude::*;
use gtk::{gdk, glib};
use serde_json::{json, Value};

use crate::core::ctx::ctx;
use crate::core::rescount::Tracker;
use crate::core::rpc::call;
use crate::core::{api, icons, tr};
use crate::features::workbench::TabView;
use crate::trf;
use crate::widgets::util;

const TEXT_LIMIT: u64 = 2 * 1024 * 1024;

pub struct FilePreview {
    root: gtk::Box,
    body: gtk::Box,
    tools: gtk::Box,
    file: Value,
    name: String,
    closed: Cell<bool>,
    media: RefCell<Option<gtk::MediaStream>>,
    _t: Tracker,
}

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
enum Kind {
    Image,
    Pdf,
    Text,
    Video,
    Audio,
    Other,
}

fn kind_of(name: &str) -> Kind {
    let ext = name.rsplit('.').next().unwrap_or("").to_ascii_lowercase();
    match ext.as_str() {
        "png" | "jpg" | "jpeg" | "gif" | "webp" | "bmp" | "svg" | "tif" | "tiff" | "ico" | "heic" | "avif" => Kind::Image,
        "pdf" => Kind::Pdf,
        "mp4" | "mov" | "mkv" | "webm" | "avi" | "m4v" | "ogv" => Kind::Video,
        "mp3" | "wav" | "flac" | "ogg" | "oga" | "m4a" | "aac" | "opus" => Kind::Audio,
        "txt" | "md" | "markdown" | "log" | "csv" | "tsv" | "json" | "yaml" | "yml" | "toml" | "ini" | "conf" | "xml" | "html" | "htm" | "css" | "js" | "mjs" | "ts" | "tsx" | "jsx" | "vue" | "py" | "go" | "rs" | "java" | "kt" | "c" | "h"
        | "cpp" | "hpp" | "cc" | "cs" | "swift" | "rb" | "php" | "sh" | "bash" | "zsh" | "ps1" | "bat" | "sql" | "lua" | "r" | "dart" | "scala" | "pl" | "diff" | "patch" | "env" | "gitignore" | "dockerfile" | "makefile" | "tex" | "bib" | "srt" | "vtt" => Kind::Text,
        _ => Kind::Other,
    }
}

/// 扩展名 → 着色语言名（与网页版 lowlight 的别名一致，核心再做别名归一）。
fn lang_of(name: &str) -> String {
    let ext = name.rsplit('.').next().unwrap_or("").to_ascii_lowercase();
    match ext.as_str() {
        "md" | "markdown" => "markdown",
        "yml" => "yaml",
        "htm" => "html",
        "mjs" => "javascript",
        "js" => "javascript",
        "ts" => "typescript",
        "py" => "python",
        "rs" => "rust",
        "kt" => "kotlin",
        "h" | "c" => "c",
        "hpp" | "cc" | "cpp" => "cpp",
        "cs" => "csharp",
        "rb" => "ruby",
        "sh" | "bash" | "zsh" => "bash",
        "ps1" => "powershell",
        "txt" | "log" | "csv" | "tsv" => "",
        e => e,
    }
    .to_string()
}

impl FilePreview {
    pub fn new(file: &Value) -> Rc<dyn TabView> {
        let name = {
            let n = api::s(file, "name").to_string();
            if n.is_empty() {
                api::s(file, "path").rsplit('/').next().unwrap_or("").to_string()
            } else {
                n
            }
        };
        let root = util::vbox(0);
        root.add_css_class("ln-page");
        let top = util::hbox(6);
        top.add_css_class("ln-topbar");
        top.append(&icons::image(&crate::features::sidebar::file_icon(&name), 16));
        let t = gtk::Label::new(Some(&name));
        t.set_xalign(0.0);
        util::ellipsize(&t);
        top.append(&t);
        let size = api::f(file, "size");
        if size > 0.0 {
            let s = gtk::Label::new(Some(&util::format_bytes(size)));
            s.add_css_class("ln-edited");
            top.append(&s);
        }
        top.append(&util::spacer());
        let tools = util::hbox(2);
        top.append(&tools);
        let open = util::icon_button("external-link", &tr("linux.cmd.open_external"));
        open.add_css_class("ln-flat");
        let reveal_btn = util::icon_button("folder", &tr("linux.cmd.reveal"));
        reveal_btn.add_css_class("ln-flat");
        top.append(&open);
        top.append(&reveal_btn);
        root.append(&top);
        let body = util::vbox(0);
        body.set_vexpand(true);
        body.add_css_class("ln-preview");
        let sp = util::spinner();
        sp.set_halign(gtk::Align::Center);
        sp.set_valign(gtk::Align::Center);
        sp.set_vexpand(true);
        body.append(&sp);
        root.append(&body);
        let fp = Rc::new(FilePreview { root, body, tools, file: file.clone(), name, closed: Cell::new(false), media: RefCell::new(None), _t: Tracker::new("file_preview") });
        {
            let f = file.clone();
            open.connect_clicked(move |_| open_external(&f));
            let f = file.clone();
            reveal_btn.connect_clicked(move |_| reveal(&f));
        }
        let w = Rc::downgrade(&fp);
        glib::spawn_future_local(async move {
            let Some(fp) = w.upgrade() else { return };
            let path = resolve_local(&fp.file).await;
            if fp.closed.get() {
                return;
            }
            util::clear_box(&fp.body);
            match path {
                Some(p) => fp.show(&p),
                None => fp.show_other(Some(&tr("linux.preview.unavailable"))),
            }
        });
        fp as Rc<dyn TabView>
    }

    fn show(self: &Rc<Self>, path: &str) {
        let mut kind = kind_of(&self.name);
        if kind == Kind::Other && looks_textual(path) {
            kind = Kind::Text;
        }
        match kind {
            Kind::Image => self.show_image(path),
            Kind::Pdf => self.show_pdf(path),
            Kind::Text => self.show_text(path),
            Kind::Video | Kind::Audio => self.show_media(path, kind == Kind::Video),
            Kind::Other => self.show_other(None),
        }
    }

    // ---------- 图片 ----------

    fn show_image(self: &Rc<Self>, path: &str) {
        let scale = self.root.scale_factor().max(1);
        let Some(pb) = crate::widgets::image::load_scaled(path, 2048 * scale) else {
            self.show_other(Some(&tr("linux.preview.decode_failed")));
            return;
        };
        let tex = gdk::Texture::for_pixbuf(&pb);
        drop(pb);
        crate::core::rescount::inc("bitmap");
        let pic = gtk::Picture::for_paintable(&tex);
        pic.set_can_shrink(true);
        pic.set_hexpand(true);
        pic.set_vexpand(true);
        let sw = gtk::ScrolledWindow::new();
        sw.set_vexpand(true);
        sw.set_child(Some(&pic));
        self.body.append(&sw);
        // 释放位图计数：图片控件跟着标签一起销毁
        let tracker = Rc::new(BitmapGuard);
        let fit = gtk::ToggleButton::new();
        fit.set_child(Some(&icons::image("expand", 16)));
        fit.set_tooltip_text(Some(&tr("linux.preview.actual_size")));
        fit.add_css_class("ln-flat");
        let pw = pic.downgrade();
        fit.connect_toggled(move |b| {
            let _keep = &tracker;
            if let Some(p) = pw.upgrade() {
                p.set_can_shrink(!b.is_active());
            }
        });
        self.tools.append(&fit);
    }

    // ---------- PDF ----------

    fn show_pdf(self: &Rc<Self>, path: &str) {
        let Some(lib) = Poppler::get() else {
            self.show_other(Some(&tr("linux.preview.no_poppler")));
            return;
        };
        let doc = match PdfDoc::open(lib, path) {
            Ok(d) => Rc::new(d),
            Err(e) => {
                self.show_other(Some(&trf!("linux.preview.pdf_failed", reason = e)));
                return;
            }
        };
        let sizes = doc.page_sizes();
        let zoom = Rc::new(Cell::new(1.25f64));
        let pages = util::vbox(12);
        pages.set_halign(gtk::Align::Center);
        util::margin(&pages, 16);
        let mut areas = Vec::new();
        for (i, (w, h)) in sizes.iter().enumerate() {
            let area = gtk::DrawingArea::new();
            area.set_content_width((w * zoom.get()) as i32);
            area.set_content_height((h * zoom.get()) as i32);
            let doc = doc.clone();
            let zoom2 = zoom.clone();
            area.set_draw_func(move |_, cr, _, _| {
                cr.set_source_rgb(1.0, 1.0, 1.0);
                let _ = cr.paint();
                let z = zoom2.get();
                cr.scale(z, z);
                doc.render(i as c_int, cr);
            });
            pages.append(&area);
            areas.push((area, *w, *h));
        }
        let sw = gtk::ScrolledWindow::new();
        sw.set_vexpand(true);
        sw.set_child(Some(&pages));
        self.body.append(&sw);
        let info = gtk::Label::new(Some(&trf!("linux.preview.pages", n = sizes.len())));
        info.add_css_class("ln-edited");
        self.tools.append(&info);
        let areas = Rc::new(areas);
        for (icon, key, f) in [("minus", "linux.preview.zoom_out", 1.0 / 1.2), ("plus", "linux.preview.zoom_in", 1.2)] {
            let b = util::icon_button(icon, &tr(key));
            b.add_css_class("ln-flat");
            let zoom = zoom.clone();
            let areas = areas.clone();
            b.connect_clicked(move |_| {
                let z = (zoom.get() * f).clamp(0.4, 5.0);
                zoom.set(z);
                for (a, w, h) in areas.iter() {
                    a.set_content_width((w * z) as i32);
                    a.set_content_height((h * z) as i32);
                    a.queue_draw();
                }
            });
            self.tools.append(&b);
        }
    }

    // ---------- 文本与代码 ----------

    fn show_text(self: &Rc<Self>, path: &str) {
        use std::io::Read;
        let mut buf = Vec::new();
        let truncated = match std::fs::File::open(path) {
            Ok(f) => {
                let len = f.metadata().map(|m| m.len()).unwrap_or(0);
                let _ = f.take(TEXT_LIMIT).read_to_end(&mut buf);
                len > TEXT_LIMIT
            }
            Err(e) => {
                self.show_other(Some(&e.to_string()));
                return;
            }
        };
        let text = String::from_utf8_lossy(&buf).to_string();
        drop(buf);
        if truncated {
            self.body.append(&util::message_box("hint", &tr("linux.preview.truncated")));
        }
        let tv = gtk::TextView::new();
        tv.set_editable(false);
        tv.set_monospace(true);
        tv.set_wrap_mode(gtk::WrapMode::WordChar);
        util::margin(&tv, 16);
        tv.buffer().set_text(&text);
        tv.add_css_class("ln-mono");
        let lang = lang_of(&self.name);
        if !lang.is_empty() {
            crate::features::heavy::highlight(&tv.buffer(), &lang);
        }
        let sw = gtk::ScrolledWindow::new();
        sw.set_vexpand(true);
        sw.set_child(Some(&tv));
        self.body.append(&sw);
    }

    // ---------- 音视频 ----------

    fn show_media(self: &Rc<Self>, path: &str, video: bool) {
        let mf = gtk::MediaFile::for_filename(path);
        let stream: gtk::MediaStream = mf.upcast();
        let holder = util::vbox(8);
        holder.set_vexpand(true);
        if video {
            let v = gtk::Video::new();
            v.set_media_stream(Some(&stream));
            v.set_autoplay(false);
            v.set_vexpand(true);
            v.set_hexpand(true);
            holder.append(&v);
        } else {
            let icon = icons::image("audio", 32);
            icon.set_valign(gtk::Align::End);
            icon.set_vexpand(true);
            holder.append(&icon);
            let c = gtk::MediaControls::new(Some(&stream));
            c.set_size_request(420, -1);
            c.set_halign(gtk::Align::Center);
            c.set_valign(gtk::Align::Start);
            c.set_vexpand(true);
            holder.append(&c);
        }
        self.body.append(&holder);
        // GTK 没有媒体后端（没装 GStreamer 媒体模块）或文件不能解码：提示并给「用默认程序打开」
        let w = Rc::downgrade(self);
        let hw = holder.downgrade();
        stream.connect_notify_local(Some("error"), move |s, _| {
            if let Some(err) = s.error() {
                if let (Some(fp), Some(h)) = (w.upgrade(), hw.upgrade()) {
                    fp.body.remove(&h);
                    fp.show_other(Some(&trf!("linux.preview.media_failed", reason = err.message())));
                }
            }
        });
        self.media.replace(Some(stream));
    }

    // ---------- 其他 ----------

    fn show_other(self: &Rc<Self>, note: Option<&str>) {
        let bx = util::vbox(10);
        bx.set_valign(gtk::Align::Center);
        bx.set_halign(gtk::Align::Center);
        bx.set_vexpand(true);
        let icon = icons::image(&crate::features::sidebar::file_icon(&self.name), 32);
        icon.add_css_class("ln-muted");
        bx.append(&icon);
        let n = gtk::Label::new(Some(&self.name));
        n.add_css_class("ln-heading");
        bx.append(&n);
        let size = api::f(&self.file, "size");
        if size > 0.0 {
            bx.append(&util::muted(&util::format_bytes(size)));
        }
        if let Some(t) = note {
            let l = util::muted(t);
            l.set_max_width_chars(60);
            l.set_justify(gtk::Justification::Center);
            bx.append(&l);
        }
        let row = util::hbox(8);
        row.set_halign(gtk::Align::Center);
        let open = util::primary(&tr("linux.cmd.open_external"));
        let rv = gtk::Button::with_label(&tr("linux.cmd.reveal"));
        let f1 = self.file.clone();
        open.connect_clicked(move |_| open_external(&f1));
        let f2 = self.file.clone();
        rv.connect_clicked(move |_| reveal(&f2));
        row.append(&open);
        row.append(&rv);
        bx.append(&row);
        self.body.append(&bx);
    }
}

impl TabView for FilePreview {
    fn widget(&self) -> gtk::Widget {
        self.root.clone().upcast()
    }
    fn title(&self) -> String {
        self.name.clone()
    }
    fn icon(&self) -> String {
        crate::features::sidebar::file_icon(&self.name)
    }
    fn state(&self) -> Value {
        Value::Null
    }
    fn close(&self) {
        if self.closed.replace(true) {
            return;
        }
        if let Some(s) = self.media.borrow_mut().take() {
            s.pause();
            if let Some(mf) = s.downcast_ref::<gtk::MediaFile>() {
                mf.clear();
            }
        }
        util::clear_box(&self.body);
        util::clear_box(&self.tools);
    }
}

/// 图片预览存活期间计一份位图（§14.8 资源计数）。
struct BitmapGuard;

impl Drop for BitmapGuard {
    fn drop(&mut self) {
        crate::core::rescount::dec("bitmap");
    }
}

/// 前 8 KB 没有 NUL 且大多是可见字符：当作文本。
fn looks_textual(path: &str) -> bool {
    use std::io::Read;
    let Ok(mut f) = std::fs::File::open(path) else { return false };
    let mut b = [0u8; 8192];
    let n = f.read(&mut b).unwrap_or(0);
    if n == 0 {
        return false;
    }
    let s = &b[..n];
    !s.contains(&0) && std::str::from_utf8(s).is_ok()
}

/// 文件在本机的绝对路径：JSON 里带绝对路径且存在就直接用，否则经核心取（附件先下载到副本）。
async fn resolve_local(f: &Value) -> Option<String> {
    let p = api::s(f, "path");
    if p.starts_with('/') && std::path::Path::new(p).exists() {
        return Some(p.to_string());
    }
    if !p.is_empty() {
        if let Some(root) = ws_root() {
            let full = std::path::Path::new(&root).join(p);
            if full.exists() {
                return Some(full.to_string_lossy().to_string());
            }
        }
    }
    let id = api::s(f, "id");
    if id.is_empty() {
        return None;
    }
    crate::widgets::image::local_path(&ctx().active(), id).await
}

/// 当前工作区的本机文件夹（本地仓库的路径或完整副本文件夹）。
fn ws_root() -> Option<String> {
    let w = ctx().active_ws()?;
    let r = if w.is_vault() { w.path } else { w.folder };
    (!r.is_empty()).then_some(r)
}

/// `ws.reveal` / `ws.open_external` 要仓库内的相对路径。
async fn rel_path(f: &Value) -> Option<String> {
    let p = api::s(f, "path").to_string();
    let root = ws_root()?;
    if !p.is_empty() && !p.starts_with('/') {
        return Some(p);
    }
    let abs = if p.starts_with('/') { p } else { resolve_local(f).await? };
    let rel = std::path::Path::new(&abs).strip_prefix(&root).ok()?.to_string_lossy().to_string();
    (!rel.is_empty()).then_some(rel)
}

async fn file_action(f: Value, method: &str) {
    let ws = ctx().active();
    match rel_path(&f).await {
        Some(rel) => {
            if let Err(e) = call(method, json!({"ws": ws, "path": rel})).await {
                util::toast_error(&e.text());
            }
        }
        // 云端按需缓存的附件不在仓库文件夹里：用系统打开下载下来的那份（打开所在文件夹）
        None => match resolve_local(&f).await {
            Some(abs) => {
                let target = if method == "ws.reveal" { std::path::Path::new(&abs).parent().map(|p| p.to_string_lossy().to_string()).unwrap_or(abs) } else { abs };
                if let Ok(uri) = glib::filename_to_uri(&target, None) {
                    open_file_uri(&uri);
                }
            }
            None => util::toast_error(&tr("linux.preview.unavailable")),
        },
    }
}

/// 用系统默认程序打开本机文件（file:// 地址）。
fn open_file_uri(uri: &str) {
    #[allow(deprecated)]
    gtk::show_uri(crate::app::main_window().as_ref(), uri, gdk::CURRENT_TIME);
}

/// 用系统默认程序打开。
pub fn open_external(f: &Value) {
    let f = f.clone();
    glib::spawn_future_local(file_action(f, "ws.open_external"));
}

/// 在文件管理器里显示。
pub fn reveal(f: &Value) {
    let f = f.clone();
    glib::spawn_future_local(file_action(f, "ws.reveal"));
}

// ---------- Poppler-GLib（运行时加载，可选依赖） ----------

type FnNewFromFile = unsafe extern "C" fn(*const c_char, *const c_char, *mut *mut glib::ffi::GError) -> *mut c_void;
type FnNPages = unsafe extern "C" fn(*mut c_void) -> c_int;
type FnGetPage = unsafe extern "C" fn(*mut c_void, c_int) -> *mut c_void;
type FnPageSize = unsafe extern "C" fn(*mut c_void, *mut c_double, *mut c_double);
type FnRender = unsafe extern "C" fn(*mut c_void, *mut gtk::cairo::ffi::cairo_t);

#[derive(Clone, Copy)]
struct Poppler {
    new_from_file: FnNewFromFile,
    n_pages: FnNPages,
    get_page: FnGetPage,
    page_size: FnPageSize,
    render: FnRender,
}

thread_local! {
    static POPPLER: RefCell<Option<Option<Poppler>>> = const { RefCell::new(None) };
}

impl Poppler {
    /// 第一次用时 dlopen；找不到库或符号时返回 None（只尝试一次）。
    fn get() -> Option<Poppler> {
        POPPLER.with(|p| {
            if let Some(v) = *p.borrow() {
                return v;
            }
            let v = unsafe { Self::load() };
            *p.borrow_mut() = Some(v);
            v
        })
    }

    unsafe fn load() -> Option<Poppler> {
        let mut h = std::ptr::null_mut();
        for name in ["libpoppler-glib.so.8", "libpoppler-glib.so"] {
            let c = CString::new(name).ok()?;
            h = libc::dlopen(c.as_ptr(), libc::RTLD_NOW | libc::RTLD_LOCAL);
            if !h.is_null() {
                break;
            }
        }
        if h.is_null() {
            return None;
        }
        let sym = |n: &str| -> Option<*mut c_void> {
            let c = CString::new(n).ok()?;
            let p = libc::dlsym(h, c.as_ptr());
            (!p.is_null()).then_some(p)
        };
        Some(Poppler {
            new_from_file: std::mem::transmute::<*mut c_void, FnNewFromFile>(sym("poppler_document_new_from_file")?),
            n_pages: std::mem::transmute::<*mut c_void, FnNPages>(sym("poppler_document_get_n_pages")?),
            get_page: std::mem::transmute::<*mut c_void, FnGetPage>(sym("poppler_document_get_page")?),
            page_size: std::mem::transmute::<*mut c_void, FnPageSize>(sym("poppler_page_get_size")?),
            render: std::mem::transmute::<*mut c_void, FnRender>(sym("poppler_page_render")?),
        })
    }
}

/// 一份打开的 PDF；Drop 时释放（g_object_unref）。
struct PdfDoc {
    lib: Poppler,
    doc: *mut c_void,
    _t: Tracker,
}

impl PdfDoc {
    fn open(lib: Poppler, path: &str) -> Result<PdfDoc, String> {
        let uri = glib::filename_to_uri(path, None).map_err(|e| e.to_string())?;
        let c = CString::new(uri.as_str()).map_err(|e| e.to_string())?;
        let mut err: *mut glib::ffi::GError = std::ptr::null_mut();
        let doc = unsafe { (lib.new_from_file)(c.as_ptr(), std::ptr::null(), &mut err) };
        if doc.is_null() {
            let msg = if err.is_null() {
                String::new()
            } else {
                unsafe {
                    let m = std::ffi::CStr::from_ptr((*err).message).to_string_lossy().to_string();
                    glib::ffi::g_error_free(err);
                    m
                }
            };
            return Err(msg);
        }
        Ok(PdfDoc { lib, doc, _t: Tracker::new("pdf_doc") })
    }

    /// 每页的尺寸（PDF 点）。
    fn page_sizes(&self) -> Vec<(f64, f64)> {
        let n = unsafe { (self.lib.n_pages)(self.doc) }.max(0);
        (0..n)
            .map(|i| unsafe {
                let p = (self.lib.get_page)(self.doc, i);
                if p.is_null() {
                    return (612.0, 792.0);
                }
                let (mut w, mut h) = (0.0, 0.0);
                (self.lib.page_size)(p, &mut w, &mut h);
                glib::gobject_ffi::g_object_unref(p as *mut glib::gobject_ffi::GObject);
                (w.max(1.0), h.max(1.0))
            })
            .collect()
    }

    /// 把第 i 页画到 cairo（调用方已按缩放设置好变换）。
    fn render(&self, i: c_int, cr: &gtk::cairo::Context) {
        unsafe {
            let p = (self.lib.get_page)(self.doc, i);
            if p.is_null() {
                return;
            }
            (self.lib.render)(p, cr.to_raw_none());
            glib::gobject_ffi::g_object_unref(p as *mut glib::gobject_ffi::GObject);
        }
    }
}

impl Drop for PdfDoc {
    fn drop(&mut self) {
        unsafe { glib::gobject_ffi::g_object_unref(self.doc as *mut glib::gobject_ffi::GObject) };
    }
}
