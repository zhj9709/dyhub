//! 账号网页登录 —— 弹出真实 Chrome 窗口打开抖音，轮询 cookie 出现登录态即保存并关闭

use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex as StdMutex};
use std::time::Duration;

use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use tokio::sync::watch;

use super::cdp::{find_chrome, kill_pid_tree, launch_chrome, LaunchOptions, DEFAULT_USER_AGENT};
use super::store::{login_profile_dir, AccountStore};
use super::types::now_ms;

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct LoginState {
    pub status: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
    #[serde(rename = "updatedAt")]
    pub updated_at: i64,
}

impl LoginState {
    fn new(status: &str, message: Option<&str>) -> Self {
        Self {
            status: status.to_string(),
            message: message.map(String::from),
            updated_at: now_ms(),
        }
    }
    pub fn is_active(&self) -> bool {
        self.status == "opening" || self.status == "waiting"
    }
}

pub struct LoginManager {
    accounts: Arc<StdMutex<AccountStore>>,
    state: StdMutex<LoginState>,
    generation: AtomicU64,
    active_pid: StdMutex<Option<u32>>,
    cancel_tx: StdMutex<Option<watch::Sender<u64>>>,
}

impl LoginManager {
    pub fn new(accounts: Arc<StdMutex<AccountStore>>) -> Arc<Self> {
        Arc::new(Self {
            accounts,
            state: StdMutex::new(LoginState::new("idle", None)),
            generation: AtomicU64::new(0),
            active_pid: StdMutex::new(None),
            cancel_tx: StdMutex::new(None),
        })
    }

    fn set_state(&self, status: &str, message: Option<&str>) {
        let mut state = self.state.lock().unwrap();
        *state = LoginState::new(status, message);
    }

    pub fn get_state(&self) -> LoginState {
        self.state.lock().unwrap().clone()
    }

    pub fn dismiss(&self) {
        if !self.get_state().is_active() {
            self.set_state("idle", None);
        }
    }

    pub async fn cancel(self: &Arc<Self>) {
        if self.get_state().is_active() {
            self.set_state("idle", None);
        }
        self.generation.fetch_add(1, Ordering::SeqCst);
        if let Some(tx) = self.cancel_tx.lock().unwrap().take() {
            let _ = tx.send(u64::MAX);
        }
        let pid = self.active_pid.lock().unwrap().take();
        if let Some(pid) = pid {
            kill_pid_tree(pid).await;
        }
    }

    /// 打开登录窗口，窗口出现后返回；之后后台轮询登录状态
    pub async fn start(self: &Arc<Self>, account_id: &str) -> LoginState {
        self.cancel().await;
        let gid = self.generation.fetch_add(1, Ordering::SeqCst) + 1;
        self.set_state("opening", Some("正在打开抖音登录窗口…"));

        let Some(executable) = find_chrome() else {
            self.set_state("error", Some("未找到 Chrome，可通过 DYHUB_CHROME 指定路径"));
            return self.get_state();
        };
        let chrome = match launch_chrome(LaunchOptions {
            executable,
            headless: false,
            user_agent: Some(DEFAULT_USER_AGENT.to_string()),
            profile_dir: Some(login_profile_dir()),
            profile_tag: Some("login".to_string()),
            extra_args: vec!["--window-size=1200,860".to_string()],
        })
        .await
        {
            Ok(c) => c,
            Err(e) => {
                self.set_state("error", Some(&format!("打开登录窗口失败：{:#}", e)));
                return self.get_state();
            }
        };
        if gid != self.generation.load(Ordering::SeqCst) {
            chrome.kill().await;
            return self.get_state();
        }
        let cdp = chrome.cdp.clone();
        let pid = chrome.pid;
        *self.active_pid.lock().unwrap() = Some(pid);
        let (cancel_tx, cancel_rx) = watch::channel(gid);
        *self.cancel_tx.lock().unwrap() = Some(cancel_tx);

        // 清空资料目录里上次的登录态，确保总是重新登录（可切换账号）
        if let Err(e) = cdp.send("Storage.clearCookies", json!({}), None).await {
            chrome.kill().await;
            *self.active_pid.lock().unwrap() = None;
            self.set_state("error", Some(&format!("清空登录态失败：{}", e)));
            return self.get_state();
        }
        // 记录初始空白页并关闭，只留抖音登录页
        let mut old_targets: Vec<String> = Vec::new();
        if let Ok(v) = cdp.send("Target.getTargets", json!({}), None).await {
            if let Some(arr) = v.get("targetInfos").and_then(|a| a.as_array()) {
                for t in arr {
                    if t.get("type").and_then(|x| x.as_str()) == Some("page") {
                        if let Some(id) = t.get("targetId").and_then(|x| x.as_str()) {
                            old_targets.push(id.to_string());
                        }
                    }
                }
            }
        }
        let target = match cdp
            .send(
                "Target.createTarget",
                json!({ "url": "https://www.douyin.com/" }),
                None,
            )
            .await
        {
            Ok(v) => v,
            Err(e) => {
                chrome.kill().await;
                *self.active_pid.lock().unwrap() = None;
                self.set_state("error", Some(&format!("打开登录窗口失败：{}", e)));
                return self.get_state();
            }
        };
        let target_id = target
            .get("targetId")
            .and_then(|v| v.as_str())
            .map(String::from);
        if let Some(tid) = &target_id {
            let _ = cdp
                .send("Target.activateTarget", json!({ "targetId": tid }), None)
                .await;
        }
        for old in old_targets {
            if Some(&old) != target_id.as_ref() {
                let _ = cdp
                    .send("Target.closeTarget", json!({ "targetId": old }), None)
                    .await;
            }
        }
        if gid != self.generation.load(Ordering::SeqCst) {
            chrome.kill().await;
            *self.active_pid.lock().unwrap() = None;
            return self.get_state();
        }
        self.set_state(
            "waiting",
            Some("请在弹出的窗口中登录抖音（扫码 / 验证码均可），完成后窗口会自动关闭"),
        );

        let manager = self.clone();
        let account_id = account_id.to_string();
        let chrome_pid = chrome.pid;
        tokio::spawn(async move {
            poll_login(manager, chrome, chrome_pid, cdp, cancel_rx, gid, account_id).await;
        });
        self.get_state()
    }
}

async fn poll_login(
    manager: Arc<LoginManager>,
    chrome: super::cdp::ChromeInstance,
    chrome_pid: u32,
    cdp: super::cdp::CdpClient,
    mut cancel_rx: watch::Receiver<u64>,
    gid: u64,
    account_id: String,
) {
    let deadline = tokio::time::Instant::now() + Duration::from_secs(10 * 60);
    let login_cookies = ["sessionid_ss", "sessionid"];
    let mut final_state: Option<(&'static str, Option<String>)> = None;
    loop {
        if gid != manager.generation.load(Ordering::SeqCst) {
            break;
        }
        tokio::select! {
            _ = cancel_rx.changed() => break,
            _ = tokio::time::sleep(Duration::from_millis(1500)) => {}
        }
        if gid != manager.generation.load(Ordering::SeqCst) {
            break;
        }
        if cdp.is_closed() {
            if gid == manager.generation.load(Ordering::SeqCst)
                && manager.get_state().is_active()
            {
                final_state = Some(("idle", Some("登录窗口已关闭".to_string())));
            }
            break;
        }
        let Ok(res) = cdp.send("Storage.getCookies", json!({}), None).await else {
            continue;
        };
        let cookies = res
            .get("cookies")
            .and_then(|v| v.as_array())
            .cloned()
            .unwrap_or_default();
        let parsed: Vec<&Value> = cookies
            .iter()
            .filter(|c| {
                let domain = c.get("domain").and_then(|d| d.as_str()).unwrap_or("");
                domain.contains("douyin")
            })
            .collect();
        let has_login = parsed.iter().any(|c| {
            let name = c.get("name").and_then(|n| n.as_str()).unwrap_or("");
            let value = c.get("value").and_then(|n| n.as_str()).unwrap_or("");
            login_cookies.contains(&name) && !value.is_empty()
        });
        if has_login {
            let cookie_str = parsed
                .iter()
                .filter_map(|c| {
                    let name = c.get("name").and_then(|n| n.as_str())?;
                    let value = c.get("value").and_then(|n| n.as_str()).unwrap_or("");
                    if name.is_empty() {
                        None
                    } else {
                        Some(format!("{}={}", name, value))
                    }
                })
                .collect::<Vec<_>>()
                .join("; ");
            let expiries: Vec<i64> = parsed
                .iter()
                .filter(|c| {
                    let name = c.get("name").and_then(|n| n.as_str()).unwrap_or("");
                    login_cookies.contains(&name)
                })
                .filter_map(|c| c.get("expires").and_then(|e| e.as_f64()))
                .filter(|e| *e > 0.0)
                .map(|e| (e * 1000.0) as i64)
                .collect();
            let expires = expiries.into_iter().min();
            if let Ok(mut accounts) = manager.accounts.lock() {
                accounts.set_cookie(&account_id, &cookie_str, expires);
            }
            final_state = Some(("success", Some("登录成功，cookie 已保存".to_string())));
            break;
        }
        if tokio::time::Instant::now() >= deadline {
            final_state = Some(("expired", Some("等待登录超时，请重新打开登录窗口".to_string())));
            break;
        }
    }

    // 清理窗口与状态
    let should_update = gid == manager.generation.load(Ordering::SeqCst);
    if let Some((status, msg)) = final_state {
        if should_update {
            manager.set_state(status, msg.as_deref());
        }
    }
    chrome.kill().await;
    let mut pid_guard = manager.active_pid.lock().unwrap();
    if *pid_guard == Some(chrome_pid) {
        *pid_guard = None;
    }
}
