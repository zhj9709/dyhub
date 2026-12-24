//! 后端运行时门面：持有 tokio Runtime、各子系统与 UI 通信通道

use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex as StdMutex};
use std::time::Duration;

use async_channel::{Receiver, Sender};
use futures_util::StreamExt;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};

use super::browser::BrowserManager;
use super::bus::EventBus;
use super::cdp::find_chrome;
use super::collector::{Collector, RoomActionError};
use super::login::{LoginManager, LoginState};
use super::store::AccountStore;
use super::types::{
    gen_suffix, normalize_room_id_input, now_ms, parse_flag_value, parse_threshold_value,
    AccountStatus, DanmakuEvent, EventFilter, RoomInfo, WebhookTarget,
};

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ServerInfo {
    pub host: String,
    pub port: u16,
    pub status: String, // starting | running | error
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
}

#[derive(Clone, Debug)]
pub struct ServerSnapshot {
    pub host: String,
    pub port: u16,
    pub status: String,
    pub error: Option<String>,
    pub url: String,
    pub uptime_sec: i64,
    pub ws_clients: u64,
    pub subscribers: u64,
    pub total_published: u64,
    pub webhooks: usize,
    pub webhook_delivered: u64,
}

#[derive(Clone, Debug)]
pub struct AppSnapshot {
    pub server: ServerSnapshot,
    pub accounts: Vec<AccountStatus>,
    pub rooms: Vec<RoomInfo>,
    pub login: LoginState,
    pub webhooks: Vec<WebhookTarget>,
    pub kernel: String,
}

#[derive(Clone, Debug)]
pub enum UiMessage {
    Snapshot(AppSnapshot),
    Event(DanmakuEvent),
    /// 操作结果提示：success | error | info
    Toast { kind: String, text: String },
    /// 对接演示：连接状态（state: on | off | pending）
    TestStatus { text: String, state: String },
    /// 对接演示：系统提示行（kind: connecting | connected | error）
    TestSystem { kind: String, text: String },
    /// 对接演示：收到的一条事件
    TestEvent(Value),
    /// 对接演示：清空日志
    TestClear,
}

#[derive(Clone)]
pub struct BackendHandle {
    pub rt: Arc<tokio::runtime::Runtime>,
    pub accounts: Arc<StdMutex<AccountStore>>,
    pub bus: EventBus,
    pub collector: Arc<Collector>,
    pub login: Arc<LoginManager>,
    pub browser: Arc<BrowserManager>,
    pub webhooks: Arc<StdMutex<Vec<WebhookTarget>>>,
    pub webhook_delivered: Arc<AtomicU64>,
    pub ws_clients: Arc<AtomicU64>,
    pub server: Arc<StdMutex<ServerInfo>>,
    pub started_at: i64,
    pub ui_tx: Sender<UiMessage>,
    pub kernel: String,
    http: reqwest::Client,
    test_abort: Arc<StdMutex<Option<tokio::task::AbortHandle>>>,
}

impl BackendHandle {
    pub fn start(rx_ui: Sender<UiMessage>) -> anyhow::Result<Self> {
        let rt = tokio::runtime::Builder::new_multi_thread()
            .worker_threads(4)
            .enable_all()
            .thread_name("dyhub-backend")
            .build()?;
        let rt = Arc::new(rt);

        let accounts = Arc::new(StdMutex::new(AccountStore::load()));
        let bus = EventBus::new();
        let executable = find_chrome().unwrap_or_default();
        let headless = !std::env::var("DYHUB_HEADED")
            .map(|v| matches!(v.trim().to_ascii_lowercase().as_str(), "1" | "true"))
            .unwrap_or(false);
        let browser = Arc::new(BrowserManager::new(executable, headless));
        // 默认 auto：游客账号用轻量内核（纯代码 wss 直连，不启动 Chrome、内存低），
        // 带登录态 Cookie 的账号用浏览器内核（真实浏览器 + CDP，避免登录态轻量直连风控）。
        // 找不到签名脚本时回退 browser；显式 DYHUB_COLLECTOR 可强制指定。
        let raw_kernel = std::env::var("DYHUB_COLLECTOR")
            .unwrap_or_default()
            .trim()
            .to_ascii_lowercase();
        let sign_available = super::sign::find_sign_dir().is_ok();
        let kernel_env = if raw_kernel.is_empty() {
            if sign_available {
                "auto".to_string()
            } else {
                "browser".to_string()
            }
        } else if raw_kernel == "lightweight" {
            "lightweight".to_string()
        } else if raw_kernel == "auto" && sign_available {
            "auto".to_string()
        } else {
            "browser".to_string()
        };
        let collector = Collector::new(
            accounts.clone(),
            browser.clone(),
            bus.clone(),
            kernel_env.clone(),
        );
        let login = LoginManager::new(accounts.clone());

        // 桌面端默认 8758（Node 版默认 8757），避免与仍在运行的 Node 服务冲突
        let port: u16 = std::env::var("DYHUB_PORT")
            .ok()
            .and_then(|v| v.parse().ok())
            .unwrap_or(8758);
        let host = std::env::var("DYHUB_HOST").unwrap_or_else(|_| "0.0.0.0".to_string());
        let kernel = kernel_env.clone();
        let http = reqwest::Client::builder()
            .timeout(Duration::from_secs(5))
            .build()
            .unwrap_or_else(|_| reqwest::Client::new());

        let handle = Self {
            rt,
            accounts,
            bus,
            collector,
            login,
            browser,
            webhooks: Arc::new(StdMutex::new(Vec::new())),
            webhook_delivered: Arc::new(AtomicU64::new(0)),
            ws_clients: Arc::new(AtomicU64::new(0)),
            server: Arc::new(StdMutex::new(ServerInfo {
                host,
                port,
                status: "starting".to_string(),
                error: None,
            })),
            started_at: now_ms(),
            ui_tx: rx_ui,
            kernel,
            http,
            test_abort: Arc::new(StdMutex::new(None)),
        };

        // 后台任务在 tokio runtime 上启动
        handle.clone().spawn_background_tasks();
        Ok(handle)
    }

    fn spawn_background_tasks(self) {
        // 状态轮询（2s）：把会话内部状态变化发布成 roomStatus 事件
        {
            let collector = self.collector.clone();
            self.rt.spawn(async move {
                loop {
                    tokio::time::sleep(Duration::from_secs(2)).await;
                    collector.poll_statuses();
                }
            });
        }
        // UI 桥接：定时快照 + 实时事件
        {
            let this = self.clone();
            self.rt.spawn(async move {
                let ev_rx = this.bus.subscribe();
                let mut interval = tokio::time::interval(Duration::from_millis(300));
                loop {
                    tokio::select! {
                        _ = interval.tick() => {
                            let snap = this.snapshot();
                            if this.ui_tx.send(UiMessage::Snapshot(snap)).await.is_err() {
                                break;
                            }
                        }
                        ev = ev_rx.recv() => {
                            match ev {
                                Ok(ev) => {
                                    if this.ui_tx.send(UiMessage::Event(ev)).await.is_err() {
                                        break;
                                    }
                                }
                                Err(_) => break,
                            }
                        }
                    }
                }
            });
        }
        // Webhook 投递
        {
            let this = self.clone();
            self.rt.spawn(async move {
                let ev_rx = this.bus.subscribe();
                loop {
                    match ev_rx.recv().await {
                        Ok(ev) => this.deliver_webhooks(&ev),
                        Err(_) => break,
                    }
                }
            });
        }
        // HTTP/WS/SSE 服务
        {
            let this = self.clone();
            self.rt.spawn(async move {
                super::server::serve(this).await;
            });
        }
    }

    fn deliver_webhooks(&self, ev: &DanmakuEvent) {
        let targets: Vec<WebhookTarget> = self.webhooks.lock().unwrap().clone();
        if targets.is_empty() {
            return;
        }
        let body = match serde_json::to_string(ev) {
            Ok(b) => b,
            Err(_) => return,
        };
        for target in targets {
            let filter: EventFilter = target.filter();
            if !filter.matches(ev) {
                continue;
            }
            let client = self.http.clone();
            let delivered = self.webhook_delivered.clone();
            let url = target.url.clone();
            let secret = target.secret.clone();
            let body = body.clone();
            self.rt.spawn(async move {
                use hmac::{Hmac, Mac};
                use sha2::Sha256;
                let mut req = client
                    .post(&url)
                    .header("Content-Type", "application/json");
                if let Some(secret) = secret {
                    if !secret.is_empty() {
                        let mut mac = <Hmac<Sha256> as Mac>::new_from_slice(secret.as_bytes())
                            .expect("HMAC key");
                        mac.update(body.as_bytes());
                        let sig = hex::encode(mac.finalize().into_bytes());
                        req = req.header("X-DyHub-Signature", format!("sha256={}", sig));
                    }
                }
                if let Ok(resp) = req.body(body).send().await {
                    if resp.status().is_success() {
                        delivered.fetch_add(1, Ordering::SeqCst);
                    }
                }
            });
        }
    }

    pub fn snapshot(&self) -> AppSnapshot {
        let server = self.server.lock().unwrap().clone();
        let url = format!(
            "http://{}:{}",
            if server.host == "0.0.0.0" {
                "localhost"
            } else {
                &server.host
            },
            server.port
        );
        let ws_clients = self.ws_clients.load(Ordering::SeqCst);
        let webhook_delivered = self.webhook_delivered.load(Ordering::SeqCst);
        let accounts = self.accounts.lock().unwrap().list_statuses();
        let rooms = self.collector.get_rooms();
        let login = self.login.get_state();
        let webhooks = self.webhooks.lock().unwrap().clone();
        AppSnapshot {
            server: ServerSnapshot {
                host: server.host,
                port: server.port,
                status: server.status,
                error: server.error,
                url,
                uptime_sec: (now_ms() - self.started_at) / 1000,
                ws_clients,
                subscribers: self.bus.subscriber_count() as u64,
                total_published: self.bus.total_published(),
                webhooks: webhooks.len(),
                webhook_delivered,
            },
            accounts,
            rooms,
            login,
            webhooks,
            kernel: self.kernel.clone(),
        }
    }

    pub fn toast(&self, kind: &str, text: impl Into<String>) {
        let _ = self
            .ui_tx
            .try_send(UiMessage::Toast {
                kind: kind.to_string(),
                text: text.into(),
            });
    }

    // ---- 账号操作 ----

    pub fn create_account(&self, name: String) {
        let this = self.clone();
        self.rt.spawn(async move {
            let name = name.trim().to_string();
            if name.is_empty() {
                this.toast("error", "账号名称不能为空");
                return;
            }
            let acc = this.accounts.lock().unwrap().create(&name);
            this.toast("success", format!("已创建账号「{}」", acc.name));
        });
    }

    pub fn delete_account(&self, id: String) {
        let this = self.clone();
        self.rt.spawn(async move {
            let name = this
                .accounts
                .lock()
                .unwrap()
                .get(&id)
                .map(|a| a.name.clone())
                .unwrap_or_default();
            this.accounts.lock().unwrap().delete(&id);
            this.toast("info", format!("已删除账号「{}」", name));
        });
    }

    pub fn import_cookie(&self, id: String, cookie: String) {
        let this = self.clone();
        self.rt.spawn(async move {
            let cookie = cookie.trim().to_string();
            if cookie.is_empty() {
                this.toast("error", "Cookie 不能为空");
                return;
            }
            let exists = this.accounts.lock().unwrap().get(&id).is_some();
            if !exists {
                this.toast("error", "账号不存在");
                return;
            }
            this.accounts.lock().unwrap().set_cookie(&id, &cookie, None);
            this.toast("success", "Cookie 已导入");
        });
    }

    pub fn clear_cookie(&self, id: String) {
        let this = self.clone();
        self.rt.spawn(async move {
            this.accounts.lock().unwrap().clear_cookie(&id);
            this.toast("info", "已清除 Cookie");
        });
    }

    pub fn start_login(&self, id: String) {
        let this = self.clone();
        self.rt.spawn(async move {
            let exists = this.accounts.lock().unwrap().get(&id).is_some();
            if !exists {
                this.toast("error", "账号不存在");
                return;
            }
            let state = this.login.start(&id).await;
            if state.status == "error" {
                this.toast(
                    "error",
                    state.message.unwrap_or_else(|| "打开登录窗口失败".to_string()),
                );
            }
        });
    }

    pub fn cancel_login(&self) {
        let this = self.clone();
        self.rt.spawn(async move {
            if this.login.get_state().is_active() {
                this.login.cancel().await;
            } else {
                this.login.dismiss();
            }
        });
    }

    // ---- 房间操作 ----

    pub fn connect_room(&self, raw_room_id: String, account_id: Option<String>) {
        let this = self.clone();
        self.rt.spawn(async move {
            let room_id = normalize_room_id_input(&raw_room_id);
            if room_id.is_empty() {
                this.toast("error", "房间号必须为数字（也可直接粘贴直播间链接）");
                return;
            }
            let account_id = account_id.filter(|a| !a.trim().is_empty());
            match this.collector.connect(&room_id, account_id).await {
                Ok(_) => {
                    this.toast("info", format!("已开始连接房间 {}", room_id));
                }
                Err(e) => this.toast("error", e.message),
            }
        });
    }

    pub fn disconnect_room(&self, room_id: String) {
        let this = self.clone();
        self.rt.spawn(async move {
            this.collector.disconnect(&room_id).await;
        });
    }

    pub fn remove_room(&self, room_id: String) {
        let this = self.clone();
        self.rt.spawn(async move {
            this.collector.remove_room(&room_id).await;
        });
    }

    // ---- Webhook ----

    pub fn add_webhook(&self, body: Value) {
        let this = self.clone();
        self.rt.spawn(async move {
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
                this.toast("error", "roomId 与 url 必填");
                return;
            }
            let types = body.get("types").and_then(|v| v.as_array()).map(|arr| {
                arr.iter()
                    .filter_map(|t| t.as_str().map(String::from))
                    .collect::<Vec<_>>()
            });
            let target = WebhookTarget {
                id: format!("wh_{}_{}", now_ms(), gen_suffix()),
                room_id: room_id.clone(),
                url,
                secret: body
                    .get("secret")
                    .and_then(|v| v.as_str())
                    .map(String::from),
                types: types.filter(|t| !t.is_empty()),
                min_pay_level: parse_threshold_value(body.get("minPayLevel")),
                min_fans_level: parse_threshold_value(body.get("minFansLevel")),
                min_gift_diamond: parse_threshold_value(body.get("minDiamond")),
                exclude_hidden_level: parse_flag_value(body.get("excludeHiddenLevel")),
            };
            this.webhooks.lock().unwrap().push(target);
            if room_id != "*" {
                let info = this.collector.get_room_info(&room_id);
                if info.map(|i| i.status == "stopped").unwrap_or(true) {
                    let collector = this.collector.clone();
                    this.rt.spawn(async move {
                        let _ = collector.connect(&room_id, None).await;
                    });
                }
            }
            this.toast("success", "Webhook 已添加");
        });
    }

    pub fn remove_webhook(&self, id: String) {
        let this = self.clone();
        self.rt.spawn(async move {
            this.webhooks.lock().unwrap().retain(|t| t.id != id);
            this.toast("info", "Webhook 已删除");
        });
    }

    // ---- 对接演示：实时通道测试 ----

    pub fn start_test(&self, channel: String, types: String, room: String) {
        self.stop_test_inner(false);
        let this = self.clone();
        let (host, port) = {
            let s = self.server.lock().unwrap();
            (s.host.clone(), s.port)
        };
        let host = if host == "0.0.0.0" || host == "::" {
            "127.0.0.1".to_string()
        } else {
            host
        };
        let types = {
            let t = types.trim();
            if t.is_empty() {
                "chat,gift,member,follow,like,room".to_string()
            } else {
                t.to_string()
            }
        };
        let room = room.trim().to_string();
        let task = self.rt.spawn(async move {
            let _ = this.ui_tx.send(UiMessage::TestClear).await;
            let _ = this
                .ui_tx
                .send(UiMessage::TestStatus {
                    text: "连接中…".into(),
                    state: "pending".into(),
                })
                .await;
            let result = if channel == "sse" {
                let mut url = match url::Url::parse(&format!("http://{}:{}/api/events", host, port)) {
                    Ok(u) => u,
                    Err(e) => {
                        let _ = this
                            .ui_tx
                            .send(UiMessage::TestSystem {
                                kind: "error".into(),
                                text: format!("✕ {}", e),
                            })
                            .await;
                        return;
                    }
                };
                {
                    let mut qp = url.query_pairs_mut();
                    if !room.is_empty() {
                        qp.append_pair("roomId", &room);
                    }
                    qp.append_pair("types", &types);
                }
                this.run_test_sse(url.as_str()).await
            } else {
                let mut url = match url::Url::parse(&format!("ws://{}:{}/ws", host, port)) {
                    Ok(u) => u,
                    Err(e) => {
                        let _ = this
                            .ui_tx
                            .send(UiMessage::TestSystem {
                                kind: "error".into(),
                                text: format!("✕ {}", e),
                            })
                            .await;
                        return;
                    }
                };
                {
                    let mut qp = url.query_pairs_mut();
                    if !room.is_empty() {
                        qp.append_pair("roomId", &room);
                    }
                    qp.append_pair("types", &types);
                }
                this.run_test_ws(url.as_str()).await
            };
            if let Err(e) = result {
                let _ = this
                    .ui_tx
                    .send(UiMessage::TestStatus {
                        text: "连接错误".into(),
                        state: "off".into(),
                    })
                    .await;
                let _ = this
                    .ui_tx
                    .send(UiMessage::TestSystem {
                        kind: "error".into(),
                        text: format!("✕ {}", e),
                    })
                    .await;
            }
        });
        *self.test_abort.lock().unwrap() = Some(task.abort_handle());
    }

    fn stop_test_inner(&self, notify: bool) {
        if let Some(handle) = self.test_abort.lock().unwrap().take() {
            handle.abort();
        }
        if notify {
            let _ = self.ui_tx.try_send(UiMessage::TestStatus {
                text: "未连接".into(),
                state: "off".into(),
            });
        }
    }

    pub fn stop_test(&self) {
        self.stop_test_inner(true);
    }

    async fn run_test_ws(&self, url: &str) -> anyhow::Result<()> {
        use tokio_tungstenite::tungstenite::Message;
        let (mut ws, _) = tokio_tungstenite::connect_async(url).await?;
        let _ = self
            .ui_tx
            .send(UiMessage::TestStatus {
                text: "已连接 (WebSocket)".into(),
                state: "on".into(),
            })
            .await;
        while let Some(msg) = ws.next().await {
            match msg? {
                Message::Text(text) => self.handle_test_payload(text.as_str()).await,
                Message::Close(_) => break,
                _ => {}
            }
        }
        let _ = self
            .ui_tx
            .send(UiMessage::TestStatus {
                text: "连接已断开".into(),
                state: "off".into(),
            })
            .await;
        let _ = ws.close(None).await;
        Ok(())
    }

    async fn run_test_sse(&self, url: &str) -> anyhow::Result<()> {
        let client = reqwest::Client::builder().build()?;
        let resp = client.get(url).send().await?;
        if !resp.status().is_success() {
            anyhow::bail!("SSE HTTP {}", resp.status());
        }
        let _ = self
            .ui_tx
            .send(UiMessage::TestStatus {
                text: "已连接 (SSE)".into(),
                state: "on".into(),
            })
            .await;
        let mut stream = resp.bytes_stream();
        let mut buf = String::new();
        while let Some(chunk) = stream.next().await {
            let chunk = chunk?;
            buf.push_str(&String::from_utf8_lossy(&chunk));
            while let Some(pos) = buf.find('\n') {
                let line = buf[..pos].trim().to_string();
                buf.drain(..=pos);
                if let Some(data) = line.strip_prefix("data:") {
                    let data = data.trim();
                    if !data.is_empty() {
                        self.handle_test_payload(data).await;
                    }
                }
            }
        }
        Ok(())
    }

    async fn handle_test_payload(&self, text: &str) {
        let Ok(v) = serde_json::from_str::<Value>(text) else {
            return;
        };
        let ty = v.get("type").and_then(|t| t.as_str()).unwrap_or("");
        if ty == "__connecting" {
            let rid = v.get("roomId").and_then(|x| x.as_str()).unwrap_or("");
            let _ = self
                .ui_tx
                .send(UiMessage::TestStatus {
                    text: format!("房间 {} 自动连接中…", rid),
                    state: "pending".into(),
                })
                .await;
            let _ = self
                .ui_tx
                .send(UiMessage::TestSystem {
                    kind: "connecting".into(),
                    text: format!("⟳ 房间 {} 未连接，已自动触发采集", rid),
                })
                .await;
            return;
        }
        if ty == "__connected" {
            let rid = v.get("roomId").and_then(|x| x.as_str()).unwrap_or("");
            let step = v
                .get("room")
                .and_then(|r| r.get("progress"))
                .and_then(|p| p.get("step"))
                .and_then(|s| s.as_str());
            let text = match step {
                Some(s) => format!("✓ 房间 {} 已连接（{}）", rid, s),
                None => format!("✓ 房间 {} 已连接", rid),
            };
            let _ = self
                .ui_tx
                .send(UiMessage::TestStatus {
                    text: format!("房间 {} 已就绪", rid),
                    state: "on".into(),
                })
                .await;
            let _ = self
                .ui_tx
                .send(UiMessage::TestSystem {
                    kind: "connected".into(),
                    text,
                })
                .await;
            return;
        }
        if ty == "__error" {
            let rid = v.get("roomId").and_then(|x| x.as_str()).unwrap_or("");
            let err = v
                .get("error")
                .and_then(|x| x.as_str())
                .unwrap_or("房间连接失败");
            let _ = self
                .ui_tx
                .send(UiMessage::TestStatus {
                    text: format!("房间 {} 连接失败", rid),
                    state: "off".into(),
                })
                .await;
            let _ = self
                .ui_tx
                .send(UiMessage::TestSystem {
                    kind: "error".into(),
                    text: format!("✕ {}", err),
                })
                .await;
            return;
        }
        let _ = self.ui_tx.send(UiMessage::TestEvent(v)).await;
    }

    /// 退出前清理（同步阻塞，供 GPUI on_app_quit 回调内直接调用）：
    /// 断开所有房间、关闭登录窗口与内置 Chrome 进程。GPUI 只给异步 quit future 200ms，
    /// 因此在回调内同步等待清理完成，确保不留下孤儿 Chrome。
    pub fn shutdown_blocking(&self) {
        self.stop_test_inner(false);
        let this = self.clone();
        let (tx, rx) = std::sync::mpsc::channel::<()>();
        self.rt.spawn(async move {
            let _ = tokio::time::timeout(Duration::from_secs(4), async {
                this.collector.disconnect_all().await;
                this.login.cancel().await;
                this.browser.close().await;
            })
            .await;
            let _ = tx.send(());
        });
        let _ = rx.recv_timeout(Duration::from_secs(5));
    }

    pub fn connect_error_response(e: RoomActionError) -> Value {
        json!({ "error": e.message, "status": e.status_code })
    }

    pub fn remove_account_exists(&self, id: &str) -> bool {
        self.accounts.lock().unwrap().get(id).is_some()
    }
}

pub type UiReceiver = Receiver<UiMessage>;
