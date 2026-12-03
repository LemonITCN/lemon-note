//! 调用工作区的 REST 接口（docs/desktop.md §4.2 `api`、§4.3 路由）：界面里每个功能都照网页版
//! lemon-note-console 对同一个接口的用法调用，只是多一个工作区 id。本地仓库与云端工作区在界面代码里没有区别。

use serde_json::{json, Map, Value};

use super::rpc::{call, rpc, RpcResult};

/// 发请求并返回响应体（HTTP ≥ 400 时以错误返回，code / message / status / extra 取服务端错误体）。
pub async fn api(ws: &str, method: &str, path: &str, query: Option<Value>, body: Option<Value>) -> RpcResult {
    let mut p = Map::new();
    p.insert("ws".into(), json!(ws));
    p.insert("method".into(), json!(method));
    p.insert("path".into(), json!(path));
    if let Some(q) = query {
        p.insert("query".into(), q);
    }
    if let Some(b) = body {
        p.insert("body".into(), b);
    }
    let r = call("api", Value::Object(p)).await?;
    Ok(r.get("body").cloned().unwrap_or(Value::Null))
}

/// 同 `api`，同时返回请求 id（用于取消，例如搜索输入变化时取消上一次）。
pub fn api_cancellable(ws: &str, method: &str, path: &str, query: Option<Value>, body: Option<Value>) -> (u64, impl std::future::Future<Output = RpcResult>) {
    let mut p = Map::new();
    p.insert("ws".into(), json!(ws));
    p.insert("method".into(), json!(method));
    p.insert("path".into(), json!(path));
    if let Some(q) = query {
        p.insert("query".into(), q);
    }
    if let Some(b) = body {
        p.insert("body".into(), b);
    }
    let (id, f) = rpc().call_with_id("api", Value::Object(p));
    (id, async move { f.await.map(|r| r.get("body").cloned().unwrap_or(Value::Null)) })
}

pub async fn get(ws: &str, path: &str) -> RpcResult {
    api(ws, "GET", path, None, None).await
}

pub async fn get_q(ws: &str, path: &str, query: Value) -> RpcResult {
    api(ws, "GET", path, Some(query), None).await
}

pub async fn post(ws: &str, path: &str, body: Value) -> RpcResult {
    api(ws, "POST", path, None, Some(body)).await
}

pub async fn put(ws: &str, path: &str, body: Value) -> RpcResult {
    api(ws, "PUT", path, None, Some(body)).await
}

pub async fn patch(ws: &str, path: &str, body: Value) -> RpcResult {
    api(ws, "PATCH", path, None, Some(body)).await
}

pub async fn del(ws: &str, path: &str) -> RpcResult {
    api(ws, "DELETE", path, None, None).await
}

/// URL 路径片段 / 查询值转义。
pub fn enc(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for b in s.bytes() {
        match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => out.push(b as char),
            _ => out.push_str(&format!("%{b:02X}")),
        }
    }
    out
}

/// 便捷：取字符串字段。
pub fn s<'a>(v: &'a Value, key: &str) -> &'a str {
    v.get(key).and_then(Value::as_str).unwrap_or("")
}

pub fn b(v: &Value, key: &str) -> bool {
    v.get(key).and_then(Value::as_bool).unwrap_or(false)
}

pub fn i(v: &Value, key: &str) -> i64 {
    v.get(key).and_then(|x| x.as_i64().or_else(|| x.as_f64().map(|f| f as i64)).or_else(|| x.as_str().and_then(|s| s.parse().ok()))).unwrap_or(0)
}

pub fn f(v: &Value, key: &str) -> f64 {
    v.get(key).and_then(|x| x.as_f64().or_else(|| x.as_str().and_then(|s| s.parse().ok()))).unwrap_or(0.0)
}

pub fn arr<'a>(v: &'a Value, key: &str) -> &'a [Value] {
    v.get(key).and_then(Value::as_array).map(|a| a.as_slice()).unwrap_or(&[])
}

/// 角色等级（同网页版 roleAtLeast）。
pub fn role_at_least(role: &str, need: &str) -> bool {
    let rank = |r: &str| match r {
        "viewer" => 1,
        "commenter" => 2,
        "editor" => 3,
        "admin" => 4,
        "owner" => 5,
        _ => 0,
    };
    rank(role) >= rank(need)
}
