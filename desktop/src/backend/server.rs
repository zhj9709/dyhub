//! HTTP 管理 API + WebSocket / SSE / Webhook 分发（axum）
//!
//! 路由与 Node 版 Fastify 服务保持同一套契约，便于现有消费端无缝切换。

use std::collections::HashMap;
use std::convert::Infallible;
use std::sync::atomic::Ordering;
use std::sync::Arc;
use std::time::Duration;

use async_channel::Sender as AsyncSender;
use axum::body::Body;
use axum::extract::ws::{Message as WsMessage, WebSocket, WebSocketUpgrade};
use axum::extract::{Path, Query, State};
use axum::http::{header, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::routing::{delete, get, post};
use axum::{Json, Router};
use bytes::Bytes;
use futures_util::{SinkExt, StreamExt};
use serde_json::{json, Value};

use super::runtime::BackendHandle;
use super::types::{
    normalize_room_id_input, parse_flag, parse_threshold, parse_threshold_value, DanmakuEventType,
    EventFilter,
};

fn ok(v: Value) -> Response {
    Json(v).into_response()
}

fn fail(status: StatusCode, msg: impl Into<String>) -> Response {
    (status, Json(json!({ "error": msg.into() }))).into_response()
}

fn status_from_code(code: u16) -> StatusCode {
    StatusCode::from_u16(code).unwrap_or(StatusCode::INTERNAL_SERVER_ERROR)
}

/// 绑定管理 API：首选端口不可用时回退到系统分配的随机可用端口。
/// 返回监听器、实际端口，以及回退时的首选端口错误（用于日志）。
async fn bind_server_listener(
    host: &str,
    preferred: u16,
) -> Result<(tokio::net::TcpListener, u16, Option<std::io::Error>), std::io::Error> {
    match tokio::net::TcpListener::bind((host, preferred)).await {
        Ok(listener) => {
            let port = listener.local_addr().map(|a| a.port()).unwrap_or(preferred);
            Ok((listener, port, None))
        }
        Err(err) => {
            let listener = tokio::net::TcpListener::bind((host, 0)).await?;
            let port = listener.local_addr().map(|a| a.port()).unwrap_or(0);
            Ok((listener, port, Some(err)))
        }
    }
}

pub async fn serve(app: BackendHandle) {
    let (host, preferred) = {
        let s = app.server.lock().unwrap();
        (s.host.clone(), s.port)
    };
    let (listener, port, fallback_error) = match bind_server_listener(&host, preferred).await {
        Ok(bound) => bound,
        Err(e) => {
            {
                let mut s = app.server.lock().unwrap();
                s.status = "error".to_string();
                s.error = Some(format!(
                    "端口 {} 监听失败（随机端口回退也失败）: {}",
                    preferred, e
                ));
            }
            crate::backend::log(format!(
                "[dyhub] 管理 API 端口 {} 监听失败，随机端口回退也失败: {}",
                preferred, e
            ));
            return;
        }
    };
    if let Some(e) = fallback_error {
        crate::backend::log(format!(
            "[dyhub] 端口 {} 不可用（{}），已改用随机端口 {}",
            preferred, e, port
        ));
    }
    {
        let mut s = app.server.lock().unwrap();
        s.port = port;
        s.status = "running".to_string();
        s.error = None;
    }
    crate::backend::log(format!("[dyhub] 管理台就绪: http://{}:{}", host, port));
    let router = build_router(app.clone());
    if let Err(e) = axum::serve(listener, router).await {
        let mut s = app.server.lock().unwrap();
        s.status = "error".to_string();
        s.error = Some(format!("服务异常退出: {}", e));
    }
}

fn build_router(app: BackendHandle) -> Router {
    Router::new()
        .route("/api/accounts", get(list_accounts).post(create_account))
        .route("/api/accounts/{id}", delete(delete_account))
        .route(
            "/api/accounts/{id}/login",
            post(start_login).get(get_login).delete(cancel_login),
        )
        .route(
            "/api/accounts/{id}/cookie",
            get(get_cookie).post(set_cookie).delete(clear_cookie),
        )
        .route("/api/rooms", get(list_rooms))
        .route("/api/rooms/connect", post(connect_room))
        .route("/api/rooms/{room_id}/disconnect", post(disconnect_room))
        .route("/api/rooms/{room_id}", get(get_room).delete(remove_room))
        .route("/api/rooms/{room_id}/chat", post(send_chat))
        .route("/api/rooms/{room_id}/stream", get(get_stream))
        .route("/api/rooms/{room_id}/screenshot", get(get_screenshot))
        .route("/api/webhooks", get(list_webhooks).post(add_webhook))
        .route("/api/webhooks/{id}", delete(remove_webhook))
        .route("/api/stats", get(stats))
        .route("/api/events", get(sse_events))
        .route("/ws", get(ws_upgrade))
        .with_state(app)
}

// ---- 账号管理 ----

async fn list_accounts(State(app): State<BackendHandle>) -> Response {
    let accounts = app.accounts.lock().unwrap().list_statuses();
    ok(json!({ "accounts": accounts }))
}

async fn create_account(State(app): State<BackendHandle>, Json(body): Json<Value>) -> Response {
    let name = body.get("name").and_then(|v| v.as_str()).unwrap_or("").trim();
    if name.is_empty() {
        return fail(StatusCode::BAD_REQUEST, "name 必填");
    }
    let acc = app.accounts.lock().unwrap().create(name);
    let status = app.accounts.lock().unwrap().status(&acc.id);
    ok(json!({ "ok": true, "account": status }))
}

async fn delete_account(State(app): State<BackendHandle>, Path(id): Path<String>) -> Response {
    if app.accounts.lock().unwrap().get(&id).is_none() {
        return fail(StatusCode::NOT_FOUND, "账号不存在");
    }
    app.accounts.lock().unwrap().delete(&id);
    ok(json!({ "ok": true }))
}

async fn start_login(State(app): State<BackendHandle>, Path(id): Path<String>) -> Response {
    if app.accounts.lock().unwrap().get(&id).is_none() {
        return fail(StatusCode::NOT_FOUND, "账号不存在");
    }
    let state = app.login.start(&id).await;
    ok(json!(state))
}

async fn get_login(State(app): State<BackendHandle>, Path(id): Path<String>) -> Response {
    if app.accounts.lock().unwrap().get(&id).is_none() {
        return fail(StatusCode::NOT_FOUND, "账号不存在");
    }
    ok(json!(app.login.get_state()))
}

async fn cancel_login(State(app): State<BackendHandle>, Path(id): Path<String>) -> Response {
    if app.accounts.lock().unwrap().get(&id).is_none() {
        return fail(StatusCode::NOT_FOUND, "账号不存在");
    }
    app.login.cancel().await;
    ok(json!(app.login.get_state()))
}

async fn get_cookie(State(app): State<BackendHandle>, Path(id): Path<String>) -> Response {
    if app.accounts.lock().unwrap().get(&id).is_none() {
        return fail(StatusCode::NOT_FOUND, "账号不存在");
    }
    let status = app.accounts.lock().unwrap().status(&id);
    ok(serde_json::to_value(status).unwrap_or(Value::Null))
}

async fn set_cookie(
    State(app): State<BackendHandle>,
    Path(id): Path<String>,
    Json(body): Json<Value>,
) -> Response {
    if app.accounts.lock().unwrap().get(&id).is_none() {
        return fail(StatusCode::NOT_FOUND, "账号不存在");
    }
    let cookie = body
        .get("cookie")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .trim();
    if cookie.is_empty() {
        return fail(StatusCode::BAD_REQUEST, "cookie 必填");
    }
    {
        let mut accounts = app.accounts.lock().unwrap();
        accounts.set_cookie(&id, cookie, None);
    }
    let status = app.accounts.lock().unwrap().status(&id);
    let mut val = serde_json::to_value(status).unwrap_or_else(|_| json!({}));
    if let Some(obj) = val.as_object_mut() {
        obj.insert("ok".into(), json!(true));
    }
    ok(val)
}

async fn clear_cookie(State(app): State<BackendHandle>, Path(id): Path<String>) -> Response {
    if app.accounts.lock().unwrap().get(&id).is_none() {
        return fail(StatusCode::NOT_FOUND, "账号不存在");
    }
    app.accounts.lock().unwrap().clear_cookie(&id);
    let status = app.accounts.lock().unwrap().status(&id);
    let mut val = serde_json::to_value(status).unwrap_or_else(|_| json!({}));
    if let Some(obj) = val.as_object_mut() {
        obj.insert("ok".into(), json!(true));
    }
    ok(val)
}

// ---- 房间管理 ----

async fn list_rooms(State(app): State<BackendHandle>) -> Response {
    ok(json!({ "rooms": app.collector.get_rooms() }))
}

async fn connect_room(State(app): State<BackendHandle>, Json(body): Json<Value>) -> Response {
    let raw = body.get("roomId").and_then(|v| v.as_str()).unwrap_or("");
    let room_id = normalize_room_id_input(raw);
    if room_id.is_empty() {
        return fail(
            StatusCode::BAD_REQUEST,
            "roomId 必须为纯数字（也可直接粘贴 live.douyin.com 直播间链接）",
        );
    }
    let account_id = body
        .get("accountId")
        .and_then(|v| v.as_str())
        .map(String::from);
    match app.collector.connect(&room_id, account_id).await {
        Ok(info) => ok(json!({ "ok": true, "room": info })),
        Err(e) => fail(status_from_code(e.status_code), e.message),
    }
}

async fn disconnect_room(
    State(app): State<BackendHandle>,
    Path(room_id): Path<String>,
) -> Response {
    let room_id = normalize_room_id_input(&room_id);
    app.collector.disconnect(&room_id).await;
    ok(json!({ "ok": true }))
}

async fn remove_room(State(app): State<BackendHandle>, Path(room_id): Path<String>) -> Response {
    let room_id = normalize_room_id_input(&room_id);
    app.collector.remove_room(&room_id).await;
    ok(json!({ "ok": true }))
}

async fn get_room(State(app): State<BackendHandle>, Path(room_id): Path<String>) -> Response {
    let room_id = normalize_room_id_input(&room_id);
    match app.collector.get_room_info(&room_id) {
        Some(info) => ok(json!({ "room": info })),
        None => fail(StatusCode::NOT_FOUND, "房间未连接"),
    }
}

async fn send_chat(
    State(app): State<BackendHandle>,
    Path(room_id): Path<String>,
    Json(body): Json<Value>,
) -> Response {
    let room_id = normalize_room_id_input(&room_id);
    let text = body
        .get("text")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .trim()
        .to_string();
    if text.is_empty() {
        return fail(StatusCode::BAD_REQUEST, "text 必填");
    }
    let rx = app.bus.subscribe();
    if let Err(e) = app.collector.send_chat(&room_id, &text).await {
        return fail(status_from_code(e.status_code), format!("发送失败: {}", e.message));
    }
    let echoed = tokio::time::timeout(Duration::from_secs(8), async move {
        loop {
            match rx.recv().await {
                Ok(ev) => {
                    if ev.room_id == room_id
                        && ev.kind == DanmakuEventType::Chat
                        && ev.data.get("content").and_then(|v| v.as_str()) == Some(text.as_str())
                    {
                        return true;
                    }
                }
                Err(_) => return false,
            }
        }
    })
    .await
    .unwrap_or(false);
    ok(json!({ "ok": true, "echoed": echoed }))
}

async fn get_stream(State(app): State<BackendHandle>, Path(room_id): Path<String>) -> Response {
    let room_id = normalize_room_id_input(&room_id);
    match app.collector.get_stream_url(&room_id) {
        Ok(Some(url)) => ok(json!({ "url": url })),
        Ok(None) => fail(
            StatusCode::CONFLICT,
            "播放器尚未请求直播流（可能未开播）",
        ),
        Err(e) => fail(status_from_code(e.status_code), format!("获取直播流失败: {}", e.message)),
    }
}

async fn get_screenshot(State(app): State<BackendHandle>, Path(room_id): Path<String>) -> Response {
    let room_id = normalize_room_id_input(&room_id);
    match app.collector.screenshot(&room_id).await {
        Ok(bytes) => Response::builder()
            .status(StatusCode::OK)
            .header(header::CONTENT_TYPE, "image/jpeg")
            .header(header::CACHE_CONTROL, "no-store")
            .body(Body::from(bytes))
            .unwrap_or_else(|_| fail(StatusCode::INTERNAL_SERVER_ERROR, "截图响应构造失败")),
        Err(e) => fail(status_from_code(e.status_code), e.message),
    }
}

// ---- Webhook ----

async fn list_webhooks(State(app): State<BackendHandle>) -> Response {
    let list = app.webhooks.lock().unwrap().clone();
    ok(json!({ "webhooks": list }))
}

async fn add_webhook(State(app): State<BackendHandle>, Json(body): Json<Value>) -> Response {
    let room_id = body
        .get("roomId")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .trim()
        .to_string();
    let url = body
        .get("url")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .trim()
        .to_string();
    if room_id.is_empty() || url.is_empty() {
        return fail(StatusCode::BAD_REQUEST, "roomId 与 url 必填");
    }
    let types = body
        .get("types")
        .and_then(|v| v.as_array())
        .map(|arr| {
            arr.iter()
                .filter_map(|t| t.as_str().map(String::from))
                .collect::<Vec<_>>()
        })
        .filter(|v| !v.is_empty());
    let target = super::types::WebhookTarget {
        id: format!("wh_{}_{}", super::types::now_ms(), super::types::gen_suffix()),
        room_id: room_id.clone(),
        url,
        secret: body
            .get("secret")
            .and_then(|v| v.as_str())
            .map(String::from),
        types,
        min_pay_level: parse_threshold_value(body.get("minPayLevel")),
        min_fans_level: parse_threshold_value(body.get("minFansLevel")),
        min_gift_diamond: parse_threshold_value(body.get("minDiamond")),
        exclude_hidden_level: super::types::parse_flag_value(body.get("excludeHiddenLevel")),
    };
    app.webhooks.lock().unwrap().push(target.clone());
    let mut connecting = false;
    if room_id != "*" {
        let info = app.collector.get_room_info(&room_id);
        if info.map(|i| i.status == "stopped").unwrap_or(true) {
            connecting = true;
            let collector = app.collector.clone();
            tokio::spawn(async move {
                let _ = collector.connect(&room_id, None).await;
            });
        }
    }
    ok(json!({ "ok": true, "webhook": target, "connecting": connecting }))
}

async fn remove_webhook(State(app): State<BackendHandle>, Path(id): Path<String>) -> Response {
    app.webhooks.lock().unwrap().retain(|t| t.id != id);
    ok(json!({ "ok": true }))
}

// ---- 统计 ----

async fn stats(State(app): State<BackendHandle>) -> Response {
    let snap = app.snapshot();
    let bus_stats = json!({
        "subscribers": snap.server.subscribers,
        "totalPublished": snap.server.total_published,
    });
    ok(json!({
        "uptimeSec": snap.server.uptime_sec,
        "bus": bus_stats,
        "wsClients": snap.server.ws_clients,
        "webhooks": {
            "targets": snap.server.webhooks,
            "delivered": snap.server.webhook_delivered,
        },
        "rooms": app.collector.stats_rooms(),
    }))
}

// ---- SSE ----

fn build_filter_from_query(q: &HashMap<String, String>) -> EventFilter {
    let types: Vec<DanmakuEventType> = q
        .get("types")
        .map(|s| {
            s.split(',')
                .filter(|p| !p.is_empty())
                .filter_map(DanmakuEventType::parse)
                .collect()
        })
        .unwrap_or_default();
    EventFilter {
        room_id: q.get("roomId").cloned().filter(|s| !s.is_empty()),
        types: if types.is_empty() { None } else { Some(types) },
        min_pay_level: parse_threshold(q.get("minPayLevel").map(String::as_str)),
        min_fans_level: parse_threshold(q.get("minFansLevel").map(String::as_str)),
        min_gift_diamond: parse_threshold(q.get("minDiamond").map(String::as_str)),
        exclude_hidden_level: parse_flag(q.get("excludeHiddenLevel").map(String::as_str)),
    }
}

fn sse_frame(value: &Value) -> Bytes {
    Bytes::from(format!("data: {}\n\n", value))
}

async fn sse_events(
    State(app): State<BackendHandle>,
    Query(q): Query<HashMap<String, String>>,
) -> Response {
    let filter = build_filter_from_query(&q);
    let room_id = filter.room_id.clone();
    let (tx, rx): (
        AsyncSender<Result<Bytes, Infallible>>,
        async_channel::Receiver<Result<Bytes, Infallible>>,
    ) = async_channel::unbounded();
    let _ = tx.send(Ok(Bytes::from_static(b"retry: 3000\n\n"))).await;
    let ev_rx = app.bus.subscribe();

    if let Some(rid) = room_id.clone() {
        let info = app.collector.get_room_info(&rid);
        let active = info
            .as_ref()
            .map(|i| i.status != "stopped")
            .unwrap_or(false);
        if active {
            let _ = tx
                .send(Ok(sse_frame(&json!({
                    "type": "__connected", "roomId": rid, "room": info,
                    "ts": super::types::now_ms()
                }))))
                .await;
        } else {
            let _ = tx
                .send(Ok(sse_frame(&json!({
                    "type": "__connecting", "roomId": rid,
                    "ts": super::types::now_ms()
                }))))
                .await;
            let collector = app.collector.clone();
            let tx_auto = tx.clone();
            let rid_auto = rid.clone();
            tokio::spawn(async move {
                match collector.connect(&rid_auto, None).await {
                    Ok(room) => {
                        let _ = tx_auto
                            .send(Ok(sse_frame(&json!({
                                "type": "__connected", "roomId": rid_auto, "room": room,
                                "ts": super::types::now_ms()
                            }))))
                            .await;
                    }
                    Err(e) => {
                        let _ = tx_auto
                            .send(Ok(sse_frame(&json!({
                                "type": "__error", "roomId": rid_auto,
                                "error": format!("房间自动连接失败: {}", e.message),
                                "ts": super::types::now_ms()
                            }))))
                            .await;
                    }
                }
            });
        }
    }

    tokio::spawn(async move {
        let mut hb = tokio::time::interval(Duration::from_secs(15));
        hb.tick().await;
        loop {
            tokio::select! {
                ev = ev_rx.recv() => {
                    match ev {
                        Ok(ev) => {
                            if filter.matches(&ev) {
                                if let Ok(text) = serde_json::to_string(&ev) {
                                    if tx.send(Ok(Bytes::from(format!("data: {}\n\n", text)))).await.is_err() {
                                        break;
                                    }
                                }
                            }
                        }
                        Err(_) => break,
                    }
                }
                _ = hb.tick() => {
                    if tx.send(Ok(Bytes::from_static(b":hb\n\n"))).await.is_err() {
                        break;
                    }
                }
            }
        }
    });

    let stream = futures_util::stream::unfold(rx, |rx| async move {
        rx.recv().await.ok().map(|item| (item, rx))
    });
    Response::builder()
        .status(StatusCode::OK)
        .header(header::CONTENT_TYPE, "text/event-stream")
        .header(header::CACHE_CONTROL, "no-cache")
        .header("X-Accel-Buffering", "no")
        .body(Body::from_stream(stream))
        .unwrap_or_else(|_| fail(StatusCode::INTERNAL_SERVER_ERROR, "SSE 响应构造失败"))
}

// ---- WebSocket ----

struct WsClientGuard(Arc<std::sync::atomic::AtomicU64>);
impl Drop for WsClientGuard {
    fn drop(&mut self) {
        self.0.fetch_sub(1, Ordering::SeqCst);
    }
}

async fn ws_upgrade(
    State(app): State<BackendHandle>,
    Query(q): Query<HashMap<String, String>>,
    ws: WebSocketUpgrade,
) -> Response {
    ws.on_upgrade(move |socket| ws_connection(socket, app, q))
}

enum WsOut {
    Text(String),
    Ping,
    Close,
}

async fn ws_connection(socket: WebSocket, app: BackendHandle, q: HashMap<String, String>) {
    app.ws_clients.fetch_add(1, Ordering::SeqCst);
    let _guard = WsClientGuard(app.ws_clients.clone());
    let filter = build_filter_from_query(&q);
    let (mut sender, mut receiver) = socket.split();
    let (out_tx, mut out_rx) = tokio::sync::mpsc::unbounded_channel::<WsOut>();
    let writer = tokio::spawn(async move {
        while let Some(msg) = out_rx.recv().await {
            match msg {
                WsOut::Text(text) => {
                    if sender.send(WsMessage::Text(text.into())).await.is_err() {
                        break;
                    }
                }
                WsOut::Ping => {
                    if sender.send(WsMessage::Ping(Bytes::new())).await.is_err() {
                        break;
                    }
                }
                WsOut::Close => {
                    let _ = sender.send(WsMessage::Close(None)).await;
                    break;
                }
            }
        }
    });

    let hello = json!({
        "type": "__hello",
        "roomId": filter.room_id,
        "types": filter.types.clone().unwrap_or_default(),
        "minPayLevel": filter.min_pay_level,
        "minFansLevel": filter.min_fans_level,
        "minGiftDiamond": filter.min_gift_diamond,
        "excludeHiddenLevel": filter.exclude_hidden_level,
        "ts": super::types::now_ms(),
    });
    let _ = out_tx.send(WsOut::Text(hello.to_string()));

    if let Some(rid) = filter.room_id.clone() {
        let info = app.collector.get_room_info(&rid);
        let active = info
            .as_ref()
            .map(|i| i.status != "stopped")
            .unwrap_or(false);
        if active {
            let _ = out_tx.send(WsOut::Text(
                json!({
                    "type": "__connected", "roomId": rid, "room": info,
                    "ts": super::types::now_ms()
                })
                .to_string(),
            ));
        } else {
            let _ = out_tx.send(WsOut::Text(
                json!({
                    "type": "__connecting", "roomId": rid,
                    "ts": super::types::now_ms()
                })
                .to_string(),
            ));
            let collector = app.collector.clone();
            let tx_auto = out_tx.clone();
            let rid_auto = rid.clone();
            tokio::spawn(async move {
                match collector.connect(&rid_auto, None).await {
                    Ok(room) => {
                        let _ = tx_auto.send(WsOut::Text(
                            json!({
                                "type": "__connected", "roomId": rid_auto, "room": room,
                                "ts": super::types::now_ms()
                            })
                            .to_string(),
                        ));
                    }
                    Err(e) => {
                        let _ = tx_auto.send(WsOut::Text(
                            json!({
                                "type": "__error", "roomId": rid_auto,
                                "error": format!("房间自动连接失败: {}", e.message),
                                "ts": super::types::now_ms()
                            })
                            .to_string(),
                        ));
                        let _ = tx_auto.send(WsOut::Close);
                    }
                }
            });
        }
    }

    let ev_rx = app.bus.subscribe();
    let mut idle = tokio::time::interval(Duration::from_secs(5));
    idle.tick().await;
    let mut idle_ticks: u32 = 0;
    loop {
        if out_tx.is_closed() {
            break;
        }
        tokio::select! {
            ev = ev_rx.recv() => {
                match ev {
                    Ok(ev) => {
                        if filter.matches(&ev) {
                            if let Ok(text) = serde_json::to_string(&ev) {
                                if out_tx.send(WsOut::Text(text)).is_err() {
                                    break;
                                }
                            }
                        }
                    }
                    Err(_) => break,
                }
            }
            incoming = receiver.next() => {
                match incoming {
                    Some(Ok(WsMessage::Close(_))) | None => break,
                    Some(Err(_)) => break,
                    _ => {}
                }
            }
            _ = idle.tick() => {
                // 与 Node 版 wsServer 一致：每 20s 发一次 WebSocket Ping 保活/探测死连接
                idle_ticks += 1;
                if idle_ticks >= 4 {
                    idle_ticks = 0;
                    if out_tx.send(WsOut::Ping).is_err() {
                        break;
                    }
                }
            }
        }
    }
    drop(out_tx);
    let _ = writer.await;
}

#[cfg(test)]
mod port_fallback_tests {
    use super::bind_server_listener;

    #[tokio::test]
    async fn falls_back_when_preferred_port_busy() {
        let busy = tokio::net::TcpListener::bind(("127.0.0.1", 0))
            .await
            .unwrap();
        let busy_port = busy.local_addr().unwrap().port();

        let (listener, port, fallback) = bind_server_listener("127.0.0.1", busy_port)
            .await
            .unwrap();
        assert!(fallback.is_some());
        assert_ne!(port, busy_port);
        assert_eq!(listener.local_addr().unwrap().port(), port);
    }

    #[tokio::test]
    async fn uses_preferred_port_when_free() {
        let probe = tokio::net::TcpListener::bind(("127.0.0.1", 0))
            .await
            .unwrap();
        let free_port = probe.local_addr().unwrap().port();
        drop(probe);

        let (listener, port, fallback) = bind_server_listener("127.0.0.1", free_port)
            .await
            .unwrap();
        assert!(fallback.is_none());
        assert_eq!(port, free_port);
        assert_eq!(listener.local_addr().unwrap().port(), free_port);
    }

    #[tokio::test]
    async fn zero_preferred_port_binds_random() {
        let (listener, port, fallback) = bind_server_listener("127.0.0.1", 0).await.unwrap();
        assert!(fallback.is_none());
        assert!(port > 0);
        assert_eq!(listener.local_addr().unwrap().port(), port);
    }
}
