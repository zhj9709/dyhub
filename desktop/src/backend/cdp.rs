//! 轻量 Chrome 启动器 + CDP (Chrome DevTools Protocol) WebSocket 客户端
//!
//! 替代 Node 版的 playwright-core：直接启动系统 Chrome，通过 CDP 管理页面、
//! 旁观 WebSocket 帧、注入 cookie、截图、发弹幕、弹出登录窗口。

use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::process::Stdio;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::Arc;
use std::time::Duration;

use anyhow::{anyhow, bail, Context, Result};
use futures_util::{SinkExt, StreamExt};
use serde_json::{json, Value};
use tokio::process::{Child, Command};
use tokio::sync::{broadcast, mpsc, oneshot, Mutex};
use tokio_tungstenite::tungstenite::Message;

pub const DEFAULT_USER_AGENT: &str =
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";

#[derive(Clone, Debug)]
pub struct CdpEvent {
    pub method: String,
    pub params: Value,
    pub session_id: Option<String>,
}

#[derive(Clone)]
pub struct CdpClient {
    inner: Arc<CdpInner>,
}

struct CdpInner {
    next_id: AtomicU64,
    pending: Arc<Mutex<HashMap<u64, oneshot::Sender<Result<Value, String>>>>>,
    outgoing: mpsc::UnboundedSender<Message>,
    events: broadcast::Sender<CdpEvent>,
    closed: AtomicBool,
}

impl CdpClient {
    pub async fn connect(ws_url: &str) -> Result<Self> {
        let (ws_stream, _resp) = tokio_tungstenite::connect_async(ws_url)
            .await
            .with_context(|| format!("连接 CDP WebSocket 失败: {}", ws_url))?;
        let (mut sink, mut stream) = ws_stream.split();
        let (outgoing_tx, mut outgoing_rx) = mpsc::unbounded_channel::<Message>();
        let (events_tx, _) = broadcast::channel::<CdpEvent>(16_384);

        let pending: Arc<Mutex<HashMap<u64, oneshot::Sender<Result<Value, String>>>>> =
            Arc::new(Mutex::new(HashMap::new()));
        let inner = Arc::new(CdpInner {
            next_id: AtomicU64::new(1),
            pending: pending.clone(),
            outgoing: outgoing_tx.clone(),
            events: events_tx.clone(),
            closed: AtomicBool::new(false),
        });

        // writer
        let writer_inner = inner.clone();
        tokio::spawn(async move {
            while let Some(msg) = outgoing_rx.recv().await {
                if let Err(_e) = sink.send(msg).await {
                    break;
                }
            }
            writer_inner.closed.store(true, Ordering::SeqCst);
        });

        // reader
        let reader_inner = inner.clone();
        tokio::spawn(async move {
            while let Some(item) = stream.next().await {
                let msg = match item {
                    Ok(m) => m,
                    Err(_) => break,
                };
                match msg {
                    Message::Text(text) => {
                        let Ok(value) = serde_json::from_str::<Value>(text.as_str()) else {
                            continue;
                        };
                        if let Some(id) = value.get("id").and_then(|v| v.as_u64()) {
                            let sender = { reader_inner.pending.lock().await.remove(&id) };
                            if let Some(sender) = sender {
                                if let Some(err) = value.get("error") {
                                    let msg = err
                                        .get("message")
                                        .and_then(|m| m.as_str())
                                        .unwrap_or("CDP error")
                                        .to_string();
                                    let _ = sender.send(Err(msg));
                                } else {
                                    let result = value.get("result").cloned().unwrap_or(Value::Null);
                                    let _ = sender.send(Ok(result));
                                }
                            }
                        } else if let Some(method) = value.get("method").and_then(|m| m.as_str()) {
                            let event = CdpEvent {
                                method: method.to_string(),
                                params: value.get("params").cloned().unwrap_or(Value::Null),
                                session_id: value
                                    .get("sessionId")
                                    .and_then(|s| s.as_str())
                                    .map(String::from),
                            };
                            let _ = reader_inner.events.send(event);
                        }
                    }
                    Message::Ping(payload) => {
                        let _ = reader_inner.outgoing.send(Message::Pong(payload));
                    }
                    Message::Close(_) => break,
                    _ => {}
                }
            }
            reader_inner.closed.store(true, Ordering::SeqCst);
            let _ = reader_inner.events.send(CdpEvent {
                method: "__closed".to_string(),
                params: Value::Null,
                session_id: None,
            });
            let mut map = reader_inner.pending.lock().await;
            for (_, sender) in map.drain() {
                let _ = sender.send(Err("CDP 连接已关闭".to_string()));
            }
        });

        Ok(Self { inner })
    }

    pub fn is_closed(&self) -> bool {
        self.inner.closed.load(Ordering::SeqCst)
    }

    pub fn subscribe(&self) -> broadcast::Receiver<CdpEvent> {
        self.inner.events.subscribe()
    }

    pub async fn send(
        &self,
        method: &str,
        params: Value,
        session_id: Option<&str>,
    ) -> Result<Value> {
        if self.is_closed() {
            bail!("CDP 连接已关闭");
        }
        let id = self.inner.next_id.fetch_add(1, Ordering::SeqCst);
        let mut obj = serde_json::Map::new();
        obj.insert("id".into(), json!(id));
        obj.insert("method".into(), json!(method));
        obj.insert("params".into(), params);
        if let Some(sid) = session_id {
            obj.insert("sessionId".into(), json!(sid));
        }
        let (tx, rx) = oneshot::channel();
        self.inner.pending.lock().await.insert(id, tx);
        let text = Value::Object(obj).to_string();
        if self
            .inner
            .outgoing
            .send(Message::Text(text.into()))
            .is_err()
        {
            self.inner.pending.lock().await.remove(&id);
            bail!("CDP 写通道已关闭");
        }
        match rx.await {
            Ok(Ok(v)) => Ok(v),
            Ok(Err(e)) => Err(anyhow!(e)),
            Err(_) => Err(anyhow!("CDP 响应通道已关闭")),
        }
    }
}

/// 一个已启动的 Chrome 进程及其浏览器级 CDP 连接
pub struct ChromeInstance {
    pub pid: u32,
    pub cdp: CdpClient,
    pub profile_dir: PathBuf,
    child: Child,
}

impl ChromeInstance {
    pub async fn kill(mut self) {
        let pid = self.pid;
        // 先杀进程树，再回收子进程句柄（Chrome 主进程不会自己先退出）
        kill_pid_tree(pid).await;
        let _ = tokio::time::timeout(Duration::from_secs(1), self.child.wait()).await;
        if let Some(parent) = self.profile_dir.parent() {
            if parent.file_name().and_then(|n| n.to_str()) == Some("opencode-chrome") {
                let _ = tokio::fs::remove_dir_all(&self.profile_dir).await;
            }
        }
    }

    /// 同步强杀（应用退出兜底，避免留下孤儿 Chrome）
    pub fn kill_sync(mut self) {
        let pid = self.pid;
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            let _ = std::process::Command::new("taskkill")
                .args(["/PID", &pid.to_string(), "/T", "/F"])
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .creation_flags(0x0800_0000) // CREATE_NO_WINDOW：避免退出时闪出 cmd 黑框
                .status();
        }
        #[cfg(not(windows))]
        {
            let _ = std::process::Command::new("kill")
                .args(["-9", &pid.to_string()])
                .status();
        }
        let _ = self.child.start_kill();
    }
}

pub async fn kill_pid_tree(pid: u32) {
    #[cfg(windows)]
    {
        let _ = Command::new("taskkill")
            .args(["/PID", &pid.to_string(), "/T", "/F"])
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .creation_flags(0x0800_0000) // CREATE_NO_WINDOW：避免退出时闪出 cmd 黑框
            .status()
            .await;
    }
    #[cfg(not(windows))]
    {
        let _ = Command::new("kill").args(["-9", &pid.to_string()]).status().await;
    }
}

pub fn find_chrome() -> Option<PathBuf> {
    if let Ok(env_path) = std::env::var("DYHUB_CHROME") {
        let p = PathBuf::from(env_path);
        if p.exists() {
            return Some(p);
        }
    }
    let mut candidates: Vec<PathBuf> = vec![
        PathBuf::from(r"C:\Program Files\Google\Chrome\Application\chrome.exe"),
        PathBuf::from(r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe"),
        PathBuf::from("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"),
        PathBuf::from("/Applications/Chromium.app/Contents/MacOS/Chromium"),
        PathBuf::from("/usr/bin/google-chrome"),
        PathBuf::from("/usr/bin/chromium"),
        PathBuf::from("/usr/bin/chromium-browser"),
    ];
    if let Ok(local) = std::env::var("LOCALAPPDATA") {
        candidates.push(PathBuf::from(local).join(r"Google\Chrome\Application\chrome.exe"));
    }
    if let Ok(pf) = std::env::var("ProgramFiles") {
        candidates.push(PathBuf::from(pf).join(r"Microsoft\Edge\Application\msedge.exe"));
    }
    candidates.into_iter().find(|p| p.exists())
}

pub struct LaunchOptions {
    pub executable: PathBuf,
    pub headless: bool,
    pub user_agent: Option<String>,
    pub profile_dir: Option<PathBuf>,
    pub profile_tag: Option<String>,
    pub extra_args: Vec<String>,
}

/// 启动 Chrome 并通过 DevToolsActivePort 建立浏览器级 CDP 连接
pub async fn launch_chrome(opts: LaunchOptions) -> Result<ChromeInstance> {
    if !opts.executable.exists() {
        bail!("未找到 Chrome 可执行文件: {}", opts.executable.display());
    }
    let profile_dir = opts.profile_dir.unwrap_or_else(|| {
        let name = format!(
            "dyhub-chrome-{}-{}",
            std::process::id(),
            super::types::gen_suffix()
        );
        std::env::temp_dir().join("opencode-chrome").join(name)
    });
    let _ = std::fs::create_dir_all(&profile_dir);
    // 清理可能残留的 DevToolsActivePort
    let port_file = profile_dir.join("DevToolsActivePort");
    let _ = std::fs::remove_file(&port_file);

    let mut cmd = Command::new(&opts.executable);
    cmd.arg("--remote-debugging-port=0")
        .arg("--remote-allow-origins=*")
        .arg(format!("--user-data-dir={}", profile_dir.display()))
        .arg("--no-first-run")
        .arg("--no-default-browser-check")
        .arg("--disable-blink-features=AutomationControlled")
        .arg("--autoplay-policy=no-user-gesture-required")
        .arg("--disable-dev-shm-usage")
        .arg("--mute-audio")
        .arg("--window-size=1440,900");
    if opts.headless {
        cmd.arg("--headless=new");
    } else {
        cmd.arg("--no-sandbox");
    }
    if let Some(ua) = &opts.user_agent {
        cmd.arg(format!("--user-agent={}", ua));
    }
    for a in &opts.extra_args {
        cmd.arg(a);
    }
    // 无头浏览器不需要用户数据目录里的弹窗
    cmd.arg("about:blank")
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(windows)]
    {
        if opts.headless {
            cmd.creation_flags(0x0800_0000); // CREATE_NO_WINDOW
        }
    }

    let mut child = cmd.spawn().context("启动 Chrome 失败")?;
    let pid = child.id().unwrap_or(0);

    // 轮询 DevToolsActivePort
    let deadline = tokio::time::Instant::now() + Duration::from_secs(25);
    let mut ws_url: Option<String> = None;
    while tokio::time::Instant::now() < deadline {
        if let Ok(Some(status)) = child.try_wait() {
            bail!("Chrome 提前退出（{}）", status);
        }
        if let Ok(text) = std::fs::read_to_string(&port_file) {
            let mut lines = text.lines().map(|l| l.trim()).filter(|l| !l.is_empty());
            if let (Some(port), Some(path)) = (lines.next(), lines.next()) {
                ws_url = Some(format!("ws://127.0.0.1:{}{}", port, path));
                break;
            }
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    let Some(ws_url) = ws_url else {
        kill_pid_tree(pid).await;
        let _ = child.kill().await;
        bail!("Chrome 启动超时（未生成 DevToolsActivePort）");
    };

    let mut last_err: Option<anyhow::Error> = None;
    for _ in 0..20 {
        match CdpClient::connect(&ws_url).await {
            Ok(cdp) => {
                return Ok(ChromeInstance {
                    pid,
                    cdp,
                    profile_dir,
                    child,
                });
            }
            Err(e) => {
                last_err = Some(e);
                tokio::time::sleep(Duration::from_millis(200)).await;
            }
        }
    }
    kill_pid_tree(pid).await;
    let _ = child.kill().await;
    Err(last_err.unwrap_or_else(|| anyhow!("CDP 连接失败")))
}

/// 生成给 Chrome 的 cookie 参数（来自 "k=v; k=v" 字符串）
pub fn cookie_params(douyin_cookie: &str) -> Vec<Value> {
    super::store::cookie_map(douyin_cookie)
        .into_iter()
        .filter(|(k, v)| !k.is_empty() && !v.is_empty())
        .map(|(name, value)| {
            json!({
                "name": name,
                "value": value,
                "domain": ".douyin.com",
                "path": "/",
            })
        })
        .collect()
}

/// 用于清理临时目录
pub async fn cleanup_profile_dir(dir: &Path) {
    let _ = tokio::fs::remove_dir_all(dir).await;
}
