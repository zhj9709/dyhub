//! 浏览器采集内核 —— 启动系统 Chrome，通过 CDP 旁观直播间 WebSocket 帧
//!
//! 对应 Node 版 browser.ts + liveSession.ts：真实浏览器有完整指纹和 cookie，
//! 签名/风控由页面自行处理，我们只读取 `Network.webSocketFrameReceived` 帧并解码。

use std::collections::HashSet;
use std::sync::atomic::{AtomicI64, Ordering};
use std::sync::{Arc, Mutex as StdMutex};
use std::time::Duration;

use anyhow::{anyhow, bail, Context, Result};
use base64::{engine::general_purpose::STANDARD as B64, Engine as _};
use once_cell::sync::Lazy;
use regex::Regex;
use serde_json::{json, Value};
use tokio::sync::{broadcast, mpsc, Mutex};
use tokio::task::JoinHandle;

use super::cdp::{
    cookie_params, kill_pid_tree, launch_chrome, CdpClient, CdpEvent, ChromeInstance, LaunchOptions,
    DEFAULT_USER_AGENT,
};
use super::normalizer::{parse_room_status, parse_room_meta};
use super::proto::{decode_ack_info, decode_frame, encode_ack_frame, encode_hb_frame, RawProtoMessage};
use super::types::{now_ms, RoomMeta, RoomStats};

static STREAM_URL: Lazy<Regex> =
    Lazy::new(|| Regex::new(r"^https?://[^/]+/.+\.(flv|m3u8)(\?|$)").unwrap());
static ROOM_ID_RE: Lazy<Regex> = Lazy::new(|| Regex::new(r#"roomId\\?"\s*[:=]\s*\\?"(\d+)\\?""#).unwrap());
static ROOM_ID_RE2: Lazy<Regex> = Lazy::new(|| Regex::new(r#""roomId"\s*:\s*"?(\d+)"?"#).unwrap());

fn flv_url_from_enter(body: &Value) -> Option<String> {
    let urls = body
        .pointer("/data/data/0/stream_url/flv_pull_url")
        .and_then(|v| v.as_object())?;
    for q in ["SD2", "SD1", "HD1", "FULL_HD1"] {
        if let Some(s) = urls.get(q).and_then(|v| v.as_str()) {
            if !s.is_empty() {
                return Some(s.to_string());
            }
        }
    }
    urls.values()
        .filter_map(|v| v.as_str())
        .find(|s| !s.is_empty())
        .map(String::from)
}

pub struct BrowserManager {
    executable: std::path::PathBuf,
    headless: bool,
    user_agent: String,
    instance: Mutex<Option<BrowserInstance>>,
}

struct BrowserInstance {
    chrome: ChromeInstance,
    cdp: CdpClient,
}

impl BrowserManager {
    pub fn new(executable: std::path::PathBuf, headless: bool) -> Self {
        Self {
            executable,
            headless,
            user_agent: DEFAULT_USER_AGENT.to_string(),
            instance: Mutex::new(None),
        }
    }

    pub async fn ensure_cdp(&self) -> Result<CdpClient> {
        let mut guard = self.instance.lock().await;
        if let Some(inst) = guard.as_ref() {
            if !inst.cdp.is_closed() {
                return Ok(inst.cdp.clone());
            }
        }
        if let Some(old) = guard.take() {
            old.chrome.kill().await;
        }
        let chrome = launch_chrome(LaunchOptions {
            executable: self.executable.clone(),
            headless: self.headless,
            user_agent: Some(self.user_agent.clone()),
            profile_dir: None,
            profile_tag: None,
            extra_args: vec!["--no-sandbox".to_string()],
        })
        .await
        .context("启动采集 Chrome 失败")?;
        let cdp = chrome.cdp.clone();
        *guard = Some(BrowserInstance { chrome, cdp: cdp.clone() });
        Ok(cdp)
    }

    /// 打开一个直播间页面，建立 CDP 会话并完成初始化点击手势
    pub async fn open_room(
        &self,
        url: &str,
        cookie: Option<&str>,
        click_trigger: bool,
    ) -> Result<OpenedPage> {
        let cdp = self.ensure_cdp().await?;

        let mut context_id: Option<String> = None;
        if let Some(cookie) = cookie.map(str::trim).filter(|c| !c.is_empty()) {
            let ctx = cdp
                .send(
                    "Target.createBrowserContext",
                    json!({ "disposeOnDetach": false }),
                    None,
                )
                .await
                .context("创建独立 BrowserContext 失败")?;
            let id = ctx
                .get("browserContextId")
                .and_then(|v| v.as_str())
                .map(String::from)
                .context("BrowserContext 响应缺少 browserContextId")?;
            let cookies = cookie_params(cookie);
            if !cookies.is_empty() {
                let _ = cdp
                    .send(
                        "Storage.setCookies",
                        json!({ "cookies": cookies, "browserContextId": id }),
                        None,
                    )
                    .await;
            }
            context_id = Some(id);
        }

        let mut create_params = json!({ "url": "about:blank" });
        if let Some(id) = &context_id {
            create_params["browserContextId"] = json!(id);
        }
        let target = cdp
            .send("Target.createTarget", create_params, None)
            .await
            .context("创建直播页 Target 失败")?;
        let target_id = target
            .get("targetId")
            .and_then(|v| v.as_str())
            .map(String::from)
            .context("createTarget 响应缺少 targetId")?;

        let attached = cdp
            .send(
                "Target.attachToTarget",
                json!({ "targetId": target_id, "flatten": true }),
                None,
            )
            .await
            .context("attachToTarget 失败")?;
        let session_id = attached
            .get("sessionId")
            .and_then(|v| v.as_str())
            .map(String::from)
            .context("attachToTarget 响应缺少 sessionId")?;

        // 从此刻开始把该 session 的事件转发到独立队列（含浏览器级 targetDestroyed）
        let mut rx = cdp.subscribe();
        let (tx, events_rx) = mpsc::unbounded_channel::<CdpEvent>();
        let sid = session_id.clone();
        let tid = target_id.clone();
        let forwarder = tokio::spawn(async move {
            loop {
                match rx.recv().await {
                    Ok(ev) => {
                        if ev.method == "__closed" {
                            let _ = tx.send(ev);
                            break;
                        }
                        if ev.session_id.as_deref() == Some(sid.as_str()) {
                            if tx.send(ev).is_err() {
                                break;
                            }
                        } else if ev.method == "Target.targetDestroyed"
                            && ev.params.get("targetId").and_then(|v| v.as_str()) == Some(tid.as_str())
                        {
                            if tx.send(ev).is_err() {
                                break;
                            }
                        }
                    }
                    Err(broadcast::error::RecvError::Lagged(_)) => continue,
                    Err(_) => break,
                }
            }
        });

        let sid_ref = Some(session_id.as_str());
        for (method, params) in [
            ("Page.enable", json!({})),
            ("Network.enable", json!({})),
            ("Runtime.enable", json!({})),
            (
                "Emulation.setDeviceMetricsOverride",
                json!({ "width": 1440, "height": 900, "deviceScaleFactor": 1, "mobile": false }),
            ),
            (
                "Page.addScriptToEvaluateOnNewDocument",
                json!({ "source": "Object.defineProperty(navigator, 'webdriver', { get: () => undefined });" }),
            ),
        ] {
            if let Err(e) = cdp.send(method, params, sid_ref).await {
                let _ = cdp
                    .send("Target.closeTarget", json!({ "targetId": target_id }), None)
                    .await;
                if let Some(id) = &context_id {
                    let _ = cdp
                        .send("Target.disposeBrowserContext", json!({ "browserContextId": id }), None)
                        .await;
                }
                forwarder.abort();
                return Err(anyhow!("CDP 初始化 {} 失败: {}", method, e));
            }
        }

        let nav = cdp
            .send("Page.navigate", json!({ "url": url }), sid_ref)
            .await;
        if let Err(e) = nav {
            let _ = cdp
                .send("Target.closeTarget", json!({ "targetId": target_id }), None)
                .await;
            if let Some(id) = &context_id {
                let _ = cdp
                    .send("Target.disposeBrowserContext", json!({ "browserContextId": id }), None)
                    .await;
            }
            forwarder.abort();
            return Err(anyhow!("打开直播间页面失败: {}", e));
        }

        // 等待标题就绪（最多 15 秒；取不到不阻塞）
        let title_deadline = tokio::time::Instant::now() + Duration::from_secs(15);
        while tokio::time::Instant::now() < title_deadline {
            if let Ok(v) = cdp
                .send(
                    "Runtime.evaluate",
                    json!({ "expression": "document.title", "returnByValue": true }),
                    sid_ref,
                )
                .await
            {
                if let Some(title) = v
                    .get("result")
                    .and_then(|r| r.get("value"))
                    .and_then(|t| t.as_str())
                {
                    if !title.is_empty() {
                        break;
                    }
                }
            }
            tokio::time::sleep(Duration::from_millis(300)).await;
        }
        tokio::time::sleep(Duration::from_millis(2500)).await;
        if click_trigger {
            let _ = dispatch_click(&cdp, &session_id, 720.0, 450.0).await;
        }

        Ok(OpenedPage {
            cdp,
            target_id,
            session_id,
            context_id,
            events_rx,
            forwarder,
        })
    }

    pub async fn close(&self) {
        let mut guard = self.instance.lock().await;
        if let Some(old) = guard.take() {
            old.chrome.kill().await;
        }
    }
}

pub struct OpenedPage {
    pub cdp: CdpClient,
    pub target_id: String,
    pub session_id: String,
    pub context_id: Option<String>,
    pub events_rx: mpsc::UnboundedReceiver<CdpEvent>,
    pub forwarder: JoinHandle<()>,
}

impl OpenedPage {
    /// 关闭刚打开的页面并释放独立 BrowserContext（连接在插入会话前被取消时使用）
    pub async fn close(self) {
        self.forwarder.abort();
        let _ = self
            .cdp
            .send(
                "Target.closeTarget",
                json!({ "targetId": self.target_id }),
                None,
            )
            .await;
        if let Some(id) = &self.context_id {
            let _ = self
                .cdp
                .send(
                    "Target.disposeBrowserContext",
                    json!({ "browserContextId": id }),
                    None,
                )
                .await;
        }
    }
}

async fn dispatch_mouse(cdp: &CdpClient, sid: &str, kind: &str, x: f64, y: f64) -> Result<Value> {
    cdp.send(
        "Input.dispatchMouseEvent",
        json!({
            "type": kind,
            "x": x,
            "y": y,
            "button": "left",
            "buttons": if kind == "mousePressed" { 1 } else { 0 },
            "clickCount": 1,
        }),
        Some(sid),
    )
    .await
}

async fn dispatch_click(cdp: &CdpClient, sid: &str, x: f64, y: f64) -> Result<()> {
    dispatch_mouse(cdp, sid, "mousePressed", x, y).await?;
    dispatch_mouse(cdp, sid, "mouseReleased", x, y).await?;
    Ok(())
}

async fn dispatch_key(
    cdp: &CdpClient,
    sid: &str,
    key: &str,
    code: &str,
    vk: i64,
    modifiers: i64,
    text: Option<&str>,
) -> Result<()> {
    let mut down = json!({
        "type": "keyDown",
        "key": key,
        "code": code,
        "windowsVirtualKeyCode": vk,
        "nativeVirtualKeyCode": vk,
        "modifiers": modifiers,
    });
    if let Some(t) = text {
        down["text"] = json!(t);
        down["unmodifiedText"] = json!(t);
    }
    cdp.send("Input.dispatchKeyEvent", down, Some(sid)).await?;
    cdp.send(
        "Input.dispatchKeyEvent",
        json!({
            "type": "keyUp",
            "key": key,
            "code": code,
            "windowsVirtualKeyCode": vk,
            "nativeVirtualKeyCode": vk,
            "modifiers": modifiers,
        }),
        Some(sid),
    )
    .await?;
    Ok(())
}

struct SessionShared {
    status: String,
    ws_count: u64,
    frame_count: u64,
    msg_count: u64,
    push_sockets: HashSet<String>,
    stopped: bool,
    error: Option<String>,
    requested_stream: Option<String>,
    entered_stream: Option<String>,
    meta: Option<RoomMeta>,
}

pub struct LiveSession {
    pub room_id: String,
    pub started_at: i64,
    shared: Arc<StdMutex<SessionShared>>,
    cdp: CdpClient,
    target_id: String,
    session_id: String,
    context_id: Option<String>,
    forwarder: StdMutex<Option<JoinHandle<()>>>,
    event_task: StdMutex<Option<JoinHandle<()>>>,
    send_queue: Mutex<()>,
    last_sent_at: AtomicI64,
}

pub struct LiveCallbacks {
    pub on_message: Arc<dyn Fn(RawProtoMessage) + Send + Sync>,
    pub on_open: Arc<dyn Fn() + Send + Sync>,
    pub on_error: Arc<dyn Fn(String) + Send + Sync>,
}

impl LiveSession {
    pub fn new(room_id: String, page: OpenedPage, callbacks: LiveCallbacks) -> Arc<Self> {
        let OpenedPage {
            cdp,
            target_id,
            session_id,
            context_id,
            events_rx,
            forwarder,
        } = page;
        let shared = Arc::new(StdMutex::new(SessionShared {
            status: "connecting".to_string(),
            ws_count: 0,
            frame_count: 0,
            msg_count: 0,
            push_sockets: HashSet::new(),
            stopped: false,
            error: None,
            requested_stream: None,
            entered_stream: None,
            meta: None,
        }));
        let session = Arc::new(Self {
            room_id: room_id.clone(),
            started_at: now_ms(),
            shared: shared.clone(),
            cdp: cdp.clone(),
            target_id,
            session_id,
            context_id,
            forwarder: StdMutex::new(Some(forwarder)),
            event_task: StdMutex::new(None),
            send_queue: Mutex::new(()),
            last_sent_at: AtomicI64::new(0),
        });
        let task = spawn_event_loop(session.clone(), events_rx, callbacks);
        *session.event_task.lock().unwrap() = Some(task);
        session
    }

    pub fn status(&self) -> String {
        self.shared.lock().unwrap().status.clone()
    }

    pub fn stats(&self) -> RoomStats {
        let s = self.shared.lock().unwrap();
        RoomStats {
            ws_count: s.ws_count,
            frame_count: s.frame_count,
            msg_count: s.msg_count,
        }
    }

    pub fn stream_url(&self) -> Option<String> {
        let s = self.shared.lock().unwrap();
        s.requested_stream.clone().or_else(|| s.entered_stream.clone())
    }

    pub fn meta(&self) -> Option<RoomMeta> {
        self.shared.lock().unwrap().meta.clone()
    }

    async fn evaluate(&self, expression: &str) -> Result<Value> {
        let v = self
            .cdp
            .send(
                "Runtime.evaluate",
                json!({
                    "expression": expression,
                    "returnByValue": true,
                    "awaitPromise": true,
                }),
                Some(&self.session_id),
            )
            .await?;
        Ok(v.get("result").and_then(|r| r.get("value")).cloned().unwrap_or(Value::Null))
    }

    async fn get_room_html(&self) -> Option<String> {
        self.evaluate("document.documentElement.outerHTML")
            .await
            .ok()
            .and_then(|v| v.as_str().map(String::from))
    }

    async fn get_room_status_code(&self) -> Option<i64> {
        let html = self.get_room_html().await?;
        parse_room_status(&html)
    }

    pub async fn wait_for_live(&self, timeout_ms: u64) -> bool {
        let room_status = self.get_room_status_code().await;
        if let Some(st) = room_status {
            if st != 2 {
                self.stop().await;
                return false;
            }
        }
        let deadline = tokio::time::Instant::now() + Duration::from_millis(timeout_ms);
        loop {
            {
                let status = self.shared.lock().unwrap().status.clone();
                if status != "connecting" {
                    return status == "live";
                }
            }
            if tokio::time::Instant::now() >= deadline {
                return self.status() == "live";
            }
            tokio::time::sleep(Duration::from_millis(500)).await;
        }
    }

    async fn locate_chat_input(&self) -> Option<(f64, f64)> {
        let val = self
            .evaluate(
                r#"(() => {
                    const el = document.querySelector('[data-e2e="live-chatting"] [data-slate-editor="true"][contenteditable="true"]');
                    if (!el) return null;
                    const r = el.getBoundingClientRect();
                    if (r.width <= 0 || r.height <= 0) return null;
                    return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
                })()"#,
            )
            .await
            .ok()?;
        if val.is_null() {
            return None;
        }
        Some((
            val.get("x")?.as_f64()?,
            val.get("y")?.as_f64()?,
        ))
    }

    async fn chat_input_text(&self) -> String {
        let val = self
            .evaluate(
                r#"(() => {
                    const el = document.querySelector('[data-e2e="live-chatting"] [data-slate-editor="true"][contenteditable="true"]');
                    return el ? el.innerText : '';
                })()"#,
            )
            .await
            .unwrap_or(Value::Null);
        val.as_str()
            .unwrap_or("")
            .chars()
            .filter(|c| !c.is_whitespace() && *c != '\u{200b}')
            .collect()
    }

    async fn clear_chat_input(&self) -> Result<()> {
        for attempt in 0..3 {
            let left = self.chat_input_text().await;
            if left.is_empty() {
                return Ok(());
            }
            if attempt == 0 {
                dispatch_key(&self.cdp, &self.session_id, "a", "KeyA", 65, 2, None).await?;
                dispatch_key(&self.cdp, &self.session_id, "Backspace", "Backspace", 8, 0, None).await?;
            } else {
                dispatch_key(&self.cdp, &self.session_id, "End", "End", 35, 0, None).await?;
                let count = left.chars().count() + 5;
                for _ in 0..count {
                    dispatch_key(&self.cdp, &self.session_id, "Backspace", "Backspace", 8, 0, None).await?;
                }
            }
            tokio::time::sleep(Duration::from_millis(80)).await;
        }
        if !self.chat_input_text().await.is_empty() {
            bail!("输入框里有删不掉的文字，没有发送");
        }
        Ok(())
    }

    /// 以登录账号在直播间发一条弹幕（同一房间串行，间隔 DYHUB_CHAT_INTERVAL_MS）
    pub async fn send_chat(&self, text: &str) -> Result<()> {
        let _guard = self.send_queue.lock().await;
        if self.shared.lock().unwrap().stopped {
            bail!("会话已停止");
        }
        let min_interval = std::env::var("DYHUB_CHAT_INTERVAL_MS")
            .ok()
            .and_then(|v| v.parse::<i64>().ok())
            .unwrap_or(3000);
        let now = now_ms();
        let last = self.last_sent_at.load(Ordering::SeqCst);
        let wait = last + min_interval - now;
        if wait > 0 {
            tokio::time::sleep(Duration::from_millis(wait as u64)).await;
        }

        let deadline = tokio::time::Instant::now() + Duration::from_secs(5);
        let coords = loop {
            if let Some(c) = self.locate_chat_input().await {
                break Some(c);
            }
            if tokio::time::Instant::now() >= deadline {
                break None;
            }
            tokio::time::sleep(Duration::from_millis(100)).await;
        };
        let Some((x, y)) = coords else {
            bail!("找不到弹幕输入框（未登录，或抖音改版）");
        };
        dispatch_click(&self.cdp, &self.session_id, x, y).await?;
        tokio::time::sleep(Duration::from_millis(60)).await;
        self.clear_chat_input().await?;
        self.cdp
            .send(
                "Input.insertText",
                json!({ "text": text }),
                Some(&self.session_id),
            )
            .await?;
        dispatch_key(&self.cdp, &self.session_id, "Enter", "Enter", 13, 0, Some("\r")).await?;
        self.last_sent_at.store(now_ms(), Ordering::SeqCst);
        tokio::time::sleep(Duration::from_millis(500)).await;
        if !self.chat_input_text().await.is_empty() {
            let _ = self.clear_chat_input().await;
            bail!("回车后输入框未清空，弹幕可能未发出（风控 / 需验证 / 超出字数）");
        }
        Ok(())
    }

    /// 只截播放器画面：页面最大的 video，其次 canvas；找不到时截整页
    pub async fn screenshot(&self) -> Result<Vec<u8>> {
        if self.shared.lock().unwrap().stopped {
            bail!("会话已停止");
        }
        let clip = self
            .evaluate(
                r#"(() => {
                    for (const selector of ['video', 'canvas']) {
                        let best = null;
                        for (const el of document.querySelectorAll(selector)) {
                            const r = el.getBoundingClientRect();
                            const x = Math.max(r.left, 0);
                            const y = Math.max(r.top, 0);
                            const width = Math.min(r.right, innerWidth) - x;
                            const height = Math.min(r.bottom, innerHeight) - y;
                            if (width > 0 && height > 0 && (!best || width * height > best.width * best.height)) {
                                best = { x, y, width, height };
                            }
                        }
                        if (best && best.width * best.height > innerWidth * innerHeight * 0.1) return best;
                    }
                    return null;
                })()"#,
            )
            .await?;
        let mut params = json!({
            "format": "jpeg",
            "quality": 80,
            "fromSurface": true,
        });
        if !clip.is_null() {
            params["clip"] = json!({
                "x": clip.get("x").and_then(|v| v.as_f64()).unwrap_or(0.0),
                "y": clip.get("y").and_then(|v| v.as_f64()).unwrap_or(0.0),
                "width": clip.get("width").and_then(|v| v.as_f64()).unwrap_or(1440.0),
                "height": clip.get("height").and_then(|v| v.as_f64()).unwrap_or(900.0),
                "scale": 1,
            });
        }
        let res = self
            .cdp
            .send("Page.captureScreenshot", params, Some(&self.session_id))
            .await?;
        let data = res
            .get("data")
            .and_then(|v| v.as_str())
            .context("截图响应缺少 data")?;
        B64.decode(data).context("截图 base64 解码失败")
    }

    pub async fn stop(&self) {
        {
            let mut s = self.shared.lock().unwrap();
            s.stopped = true;
            s.status = "closed".to_string();
        }
        if let Some(h) = self.event_task.lock().unwrap().take() {
            h.abort();
        }
        if let Some(h) = self.forwarder.lock().unwrap().take() {
            h.abort();
        }
        let _ = self
            .cdp
            .send(
                "Target.closeTarget",
                json!({ "targetId": self.target_id }),
                None,
            )
            .await;
        if let Some(id) = &self.context_id {
            let _ = self
                .cdp
                .send(
                    "Target.disposeBrowserContext",
                    json!({ "browserContextId": id }),
                    None,
                )
                .await;
        }
    }
}

fn spawn_event_loop(
    session: Arc<LiveSession>,
    mut events_rx: mpsc::UnboundedReceiver<CdpEvent>,
    callbacks: LiveCallbacks,
) -> JoinHandle<()> {
    tokio::spawn(async move {
        let room_id = session.room_id.clone();
        while let Some(ev) = events_rx.recv().await {
            match ev.method.as_str() {
                "Network.webSocketFrameReceived" => {
                    {
                        let mut s = session.shared.lock().unwrap();
                        s.ws_count += 1;
                    }
                    let payload_data = ev
                        .params
                        .pointer("/response/payloadData")
                        .and_then(|v| v.as_str())
                        .unwrap_or("");
                    if payload_data.is_empty() {
                        continue;
                    }
                    let Ok(buf) = B64.decode(payload_data) else {
                        continue;
                    };
                    let (frame, messages) = decode_frame(&buf);
                    {
                        let mut s = session.shared.lock().unwrap();
                        s.frame_count += 1;
                    }
                    let is_push =
                        frame.payload_type == "msg" || frame.payload_type == "push";
                    if is_push {
                        if let Some(req_id) = ev.params.get("requestId").and_then(|v| v.as_str()) {
                            session
                                .shared
                                .lock()
                                .unwrap()
                                .push_sockets
                                .insert(req_id.to_string());
                        }
                        let should_open = {
                            let mut s = session.shared.lock().unwrap();
                            if s.status != "live" && !s.stopped {
                                s.status = "live".to_string();
                                s.error = None;
                                true
                            } else {
                                false
                            }
                        };
                        if should_open {
                            (callbacks.on_open)();
                        }
                    }
                    for msg in messages {
                        session.shared.lock().unwrap().msg_count += 1;
                        (callbacks.on_message)(msg);
                    }
                }
                "Network.webSocketClosed" => {
                    let req_id = ev
                        .params
                        .get("requestId")
                        .and_then(|v| v.as_str())
                        .unwrap_or("");
                    let closed_push = {
                        let mut s = session.shared.lock().unwrap();
                        if s.push_sockets.remove(req_id) && !s.stopped && s.push_sockets.is_empty()
                        {
                            s.status = "closed".to_string();
                            true
                        } else {
                            false
                        }
                    };
                    if closed_push {
                        let msg = format!("房间 {} wss 连接已关闭", room_id);
                        session.shared.lock().unwrap().error = Some(msg.clone());
                        (callbacks.on_error)(msg);
                    }
                }
                "Network.requestWillBeSent" => {
                    if let Some(url) = ev
                        .params
                        .pointer("/request/url")
                        .and_then(|v| v.as_str())
                    {
                        if STREAM_URL.is_match(url) {
                            session.shared.lock().unwrap().requested_stream =
                                Some(url.to_string());
                        }
                    }
                }
                "Network.responseReceived" => {
                    if let Some(url) = ev
                        .params
                        .pointer("/response/url")
                        .and_then(|v| v.as_str())
                    {
                        if url.contains("/webcast/room/web/enter/") {
                            if let Some(req_id) =
                                ev.params.get("requestId").and_then(|v| v.as_str()).map(String::from)
                            {
                                let cdp = session.cdp.clone();
                                let sid = session.session_id.clone();
                                let shared = session.shared.clone();
                                tokio::spawn(async move {
                                    if let Ok(res) = cdp
                                        .send(
                                            "Network.getResponseBody",
                                            json!({ "requestId": req_id }),
                                            Some(&sid),
                                        )
                                        .await
                                    {
                                        let mut body_text = res
                                            .get("body")
                                            .and_then(|v| v.as_str())
                                            .unwrap_or("")
                                            .to_string();
                                        if res
                                            .get("base64Encoded")
                                            .and_then(|v| v.as_bool())
                                            .unwrap_or(false)
                                        {
                                            if let Ok(bytes) = B64.decode(&body_text) {
                                                body_text = String::from_utf8_lossy(&bytes).to_string();
                                            }
                                        }
                                        if let Ok(body) =
                                            serde_json::from_str::<Value>(&body_text)
                                        {
                                            if let Some(flv) = flv_url_from_enter(&body) {
                                                let mut s = shared.lock().unwrap();
                                                if s.entered_stream.is_none() {
                                                    s.entered_stream = Some(flv);
                                                }
                                            }
                                        }
                                    }
                                });
                            }
                        }
                    }
                }
                "Target.targetDestroyed" => {
                    let stopped = session.shared.lock().unwrap().stopped;
                    if !stopped {
                        {
                            let mut s = session.shared.lock().unwrap();
                            s.stopped = true;
                            s.status = "closed".to_string();
                            let msg = format!("房间 {} 页面已关闭", room_id);
                            s.error = Some(msg.clone());
                        }
                        let msg = format!("房间 {} 页面已关闭", room_id);
                        (callbacks.on_error)(msg);
                        break;
                    }
                }
                "Inspector.targetCrashed" => {
                    {
                        let mut s = session.shared.lock().unwrap();
                        s.status = "closed".to_string();
                        let msg = format!("房间 {} 页面崩溃", room_id);
                        s.error = Some(msg.clone());
                    }
                    let msg = format!("房间 {} 页面崩溃", room_id);
                    (callbacks.on_error)(msg);
                    break;
                }
                "__closed" => {
                    let stopped = session.shared.lock().unwrap().stopped;
                    if !stopped {
                        {
                            let mut s = session.shared.lock().unwrap();
                            s.status = "closed".to_string();
                            let msg = "Chrome CDP 连接已关闭".to_string();
                            s.error = Some(msg.clone());
                        }
                        (callbacks.on_error)("Chrome CDP 连接已关闭".to_string());
                    }
                    break;
                }
                _ => {}
            }
        }
    })
}

// ---- 直播链接解析（HTTP 兜底，不依赖浏览器页面） ----

pub fn parse_room_id_from_html(html: &str) -> Option<String> {
    let clean = html.replace("&quot;", "\"").replace("&amp;", "&");
    if let Some(c) = ROOM_ID_RE.captures(&clean) {
        if let Some(m) = c.get(1) {
            return Some(m.as_str().to_string());
        }
    }
    ROOM_ID_RE2
        .captures(&clean)
        .and_then(|c| c.get(1).map(|m| m.as_str().to_string()))
}

#[allow(dead_code)]
pub async fn read_link_preview(html: &str) -> Option<RoomMeta> {
    parse_room_meta(html)
}

/// 心跳帧 / ack 帧编码（预留给未来直连内核复用）
#[allow(dead_code)]
pub fn heartbeat_frame_bytes() -> Vec<u8> {
    encode_hb_frame()
}

#[allow(dead_code)]
pub fn ack_frame_bytes(buf: &[u8]) -> Option<Vec<u8>> {
    let (log_id, need_ack, internal_ext) = decode_ack_info(buf);
    if need_ack {
        Some(encode_ack_frame(&log_id, &internal_ext))
    } else {
        None
    }
}

#[allow(dead_code)]
pub async fn ensure_cleanup(pid: u32) {
    kill_pid_tree(pid).await;
}
