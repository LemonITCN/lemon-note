//! 图片（§14.8）：附件先经 `api.download` 取到本机路径，再按显示尺寸解码（GdkPixbuf 的按比例加载，
//! JPEG 解码时就缩小，不把原图解到内存）。位图缓存按「来源 + 宽度」做 LRU，总量 ≤ 64 MB；
//! 每条缓存记下属于哪个页面，离开页面时 `release_owner` 立即释放。

use std::cell::RefCell;
use std::collections::HashMap;

use gtk::gdk;
use gtk::gdk_pixbuf::Pixbuf;
use gtk::prelude::*;
use serde_json::json;

use crate::core::rescount;
use crate::core::rpc::call;

const LIMIT: usize = 64 * 1024 * 1024;

struct Entry {
    tex: gdk::Texture,
    bytes: usize,
    owner: String,
    tick: u64,
}

thread_local! {
    static CACHE: RefCell<HashMap<String, Entry>> = RefCell::new(HashMap::new());
    static TICK: std::cell::Cell<u64> = const { std::cell::Cell::new(0) };
    static PATHS: RefCell<HashMap<String, String>> = RefCell::new(HashMap::new());
}

/// 附件 id：`lemon://file/<id>`、`/api/files/<id>`、`file:<id>` 或直接是 id。外部网址返回 None。
pub fn file_id(src: &str) -> Option<String> {
    let s = src.trim();
    if s.is_empty() || s.starts_with("http://") || s.starts_with("https://") || s.starts_with("data:") {
        return None;
    }
    let s = s.strip_prefix("lemon://file/").or_else(|| s.strip_prefix("/api/files/")).or_else(|| s.strip_prefix("file:")).unwrap_or(s);
    let id: String = s.split(['?', '#', '/']).next().unwrap_or("").to_string();
    (!id.is_empty()).then_some(id)
}

/// 附件在本机的路径（副本里已有就直接给，否则核心先下载）。
pub async fn local_path(ws: &str, id: &str) -> Option<String> {
    let key = format!("{ws}/{id}");
    if let Some(p) = PATHS.with(|m| m.borrow().get(&key).cloned()) {
        if std::path::Path::new(&p).exists() {
            return Some(p);
        }
    }
    let r = call("api.download", json!({"ws": ws, "file_id": id})).await.ok()?;
    let p = r.get("path").and_then(|v| v.as_str())?.to_string();
    PATHS.with(|m| {
        let mut m = m.borrow_mut();
        if m.len() > 2000 {
            m.clear();
        }
        m.insert(key, p.clone());
    });
    Some(p)
}

fn tick() -> u64 {
    TICK.with(|t| {
        t.set(t.get() + 1);
        t.get()
    })
}

/// 按显示宽度（逻辑像素 × 缩放）加载一张图。`owner` 是所属页面（离开页面时释放）。
pub async fn load(ws: &str, src: &str, width: i32, scale: i32, owner: &str) -> Option<gdk::Texture> {
    let px = (width.max(16) * scale.max(1)).min(4096);
    // 宽度按 64 取整，窗口缩放时不至于每个像素一份缓存
    let px = ((px + 63) / 64) * 64;
    let key = format!("{ws}|{src}|{px}");
    if let Some(t) = CACHE.with(|c| {
        let mut c = c.borrow_mut();
        let e = c.get_mut(&key)?;
        e.tick = tick();
        Some(e.tex.clone())
    }) {
        return Some(t);
    }
    let path = if src.starts_with('/') && std::path::Path::new(src).exists() {
        src.to_string()
    } else {
        local_path(ws, &file_id(src)?).await?
    };
    let pb = load_scaled(&path, px)?;
    let tex = gdk::Texture::for_pixbuf(&pb);
    let bytes = (pb.width() * pb.height() * 4) as usize;
    CACHE.with(|c| {
        let mut c = c.borrow_mut();
        c.insert(key, Entry { tex: tex.clone(), bytes, owner: owner.to_string(), tick: tick() });
        rescount::inc("bitmap");
        evict(&mut c);
    });
    Some(tex)
}

/// 本机文件按宽度上限解码（宽度不超过原图）。
pub fn load_scaled(path: &str, max_w: i32) -> Option<Pixbuf> {
    let (_, w, h) = Pixbuf::file_info(path)?;
    if w <= 0 || h <= 0 {
        return Pixbuf::from_file(path).ok();
    }
    let tw = max_w.min(w);
    let th = ((h as f64) * tw as f64 / w as f64).round().max(1.0) as i32;
    Pixbuf::from_file_at_scale(path, tw, th, true).ok()
}

fn evict(c: &mut HashMap<String, Entry>) {
    let mut total: usize = c.values().map(|e| e.bytes).sum();
    while total > LIMIT && !c.is_empty() {
        let Some(k) = c.iter().min_by_key(|(_, e)| e.tick).map(|(k, _)| k.clone()) else { break };
        if let Some(e) = c.remove(&k) {
            total -= e.bytes;
            rescount::dec("bitmap");
        }
    }
}

/// 离开页面：释放这个页面加载的全部位图。
pub fn release_owner(owner: &str) {
    CACHE.with(|c| {
        let mut c = c.borrow_mut();
        let before = c.len();
        c.retain(|_, e| e.owner != owner);
        rescount::add("bitmap", -((before - c.len()) as i64));
    });
}

/// 缓存总字节（诊断）。
pub fn cached_bytes() -> usize {
    CACHE.with(|c| c.borrow().values().map(|e| e.bytes).sum())
}

pub fn clear() {
    CACHE.with(|c| {
        let n = c.borrow().len();
        c.borrow_mut().clear();
        rescount::add("bitmap", -(n as i64));
    });
    PATHS.with(|m| m.borrow_mut().clear());
}
