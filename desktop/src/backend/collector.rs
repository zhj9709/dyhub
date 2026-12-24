//! 采集会话管理（房间生命周期 / 账号绑定 / 房间列表持久化）

use std::collections::HashMap;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex as StdMutex};
use std::time::Duration;

use super::browser::{BrowserManager, LiveCallbacks, LiveSession};
use super::bus::{Deduplicator, EventBus};
use super::lightweight::LightweightSession;
use super::normalizer::{make_room_status_event, normalize};
use super::room_meta::fetch_room_meta;
use super::store::{load_rooms, save_rooms, AccountStore};
use super::types::{
    now_ms, ConnectProgress, EventFilter, RoomInfo, RoomMeta, RoomRecord, RoomStats,
};

pub struct RoomActionError {
    pub message: String,
    pub status_code: u16,
}

impl RoomActionError {
    pub fn new(message: impl Into<String>, status_code: u16) -> Self {
        Self {
            message: message.into(),
            status_code,
        }
    }
}

impl std::fmt::Display for RoomActionError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.message)
    }
}
impl std::fmt::Debug for RoomActionError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "RoomActionError({}, {})", self.status_code, self.message)
    }
}
impl std::error::Error for RoomActionError {}

enum SessionHandle {
    Browser(Arc<LiveSession>),
    Light(Arc<LightweightSession>),
}

impl SessionHandle {
    fn is_lightweight(&self) -> bool {
        matches!(self, Self::Light(_))
    }

    fn status(&self) -> String {
        match self {
            Self::Browser(s) => s.status(),
            Self::Light(s) => s.status(),
        }
    }

    fn started_at(&self) -> i64 {
        match self {
            Self::Browser(s) => s.started_at,
            Self::Light(s) => s.started_at,
        }
    }

    fn stats(&self) -> RoomStats {
        match self {
            Self::Browser(s) => s.stats(),
            Self::Light(s) => s.stats(),
        }
    }

    fn meta(&self) -> Option<RoomMeta> {
        match self {
            Self::Browser(s) => s.meta(),
            Self::Light(s) => s.meta(),
        }
    }

    fn stream_url(&self) -> Option<String> {
        match self {
            Self::Browser(s) => s.stream_url(),
            Self::Light(_) => None,
        }
    }

    fn start(&self) {
        if let Self::Light(s) = self {
            s.start();
        }
    }

    async fn wait_for_live(&self, timeout_ms: u64) -> bool {
        match self {
            Self::Browser(s) => s.wait_for_live(timeout_ms).await,
            Self::Light(s) => s.wait_for_live(timeout_ms).await,
        }
    }

    async fn stop(&self) {
        match self {
            Self::Browser(s) => s.stop().await,
            Self::Light(s) => s.stop().await,
        }
    }

    async fn send_chat(&self, text: &str) -> Result<(), String> {
        match self {
            Self::Browser(s) => s.send_chat(text).await.map_err(|e| format!("{:#}", e)),
            Self::Light(_) => Err("当前采集内核不支持发送弹幕（需浏览器内核）".to_string()),
        }
    }

    async fn screenshot(&self) -> Result<Vec<u8>, String> {
        match self {
            Self::Browser(s) => s.screenshot().await.map_err(|e| format!("{:#}", e)),
            Self::Light(_) => Err("当前采集内核不支持截图（需浏览器内核）".to_string()),
        }
    }
}

struct SavedRoom {
    meta: Option<RoomMeta>,
    msg_count: u64,
    stopped_at: i64,
    account_id: Option<String>,
}

struct State {
    sessions: HashMap<String, Arc<SessionHandle>>,
    errors: HashMap<String, String>,
    metas: HashMap<String, Option<RoomMeta>>,
    saved: HashMap<String, SavedRoom>,
    progress: HashMap<String, ConnectProgress>,
    room_accounts: HashMap<String, String>,
    last_status: HashMap<String, String>,
    /// 进行中的连接令牌：disconnect / remove_room 会移除它，do_connect 完成异步打开后据此取消
    connect_tokens: HashMap<String, u64>,
}

pub struct Collector {
    accounts: Arc<StdMutex<AccountStore>>,
    browser: Arc<BrowserManager>,
    bus: EventBus,
    kernel: String,
    dedupe: Arc<StdMutex<Deduplicator>>,
    state: StdMutex<State>,
    room_locks: StdMutex<HashMap<String, Arc<tokio::sync::Mutex<()>>>>,
    next_connect_token: AtomicU64,
}

impl Collector {
    pub fn new(
        accounts: Arc<StdMutex<AccountStore>>,
        browser: Arc<BrowserManager>,
        bus: EventBus,
        kernel: String,
    ) -> Arc<Self> {
        let collector = Arc::new(Self {
            accounts,
            browser,
            bus,
            kernel,
            dedupe: Arc::new(StdMutex::new(Deduplicator::new(200_000))),
            state: StdMutex::new(State {
                sessions: HashMap::new(),
                errors: HashMap::new(),
                metas: HashMap::new(),
                saved: HashMap::new(),
                progress: HashMap::new(),
                room_accounts: HashMap::new(),
                last_status: HashMap::new(),
                connect_tokens: HashMap::new(),
            }),
            room_locks: StdMutex::new(HashMap::new()),
            next_connect_token: AtomicU64::new(1),
        });
        collector.restore_rooms();
        collector
    }

    fn restore_rooms(&self) {
        let saved_records = load_rooms();
        let mut state = self.state.lock().unwrap();
        for rec in saved_records {
            let room_id = rec.room_id;
            if state.sessions.contains_key(&room_id) || state.saved.contains_key(&room_id) {
                continue;
            }
            let account_id = rec.account_id.filter(|id| {
                self.accounts
                    .lock()
                    .map(|a| a.get(id).is_some())
                    .unwrap_or(false)
            });
            state.saved.insert(
                room_id.clone(),
                SavedRoom {
                    meta: rec.meta.clone(),
                    msg_count: 0,
                    stopped_at: if rec.updated_at > 0 {
                        rec.updated_at
                    } else {
                        now_ms()
                    },
                    account_id: account_id.clone(),
                },
            );
            if let Some(meta) = rec.meta {
                state.metas.insert(room_id.clone(), Some(meta));
            }
            if let Some(acc) = account_id {
                state.room_accounts.insert(room_id, acc);
            }
        }
    }

    fn persist_rooms(&self) {
        let records: Vec<RoomRecord> = {
            let state = self.state.lock().unwrap();
            let now = now_ms();
            let mut records = Vec::new();
            for room_id in state.sessions.keys() {
                records.push(RoomRecord {
                    room_id: room_id.clone(),
                    account_id: state.room_accounts.get(room_id).cloned(),
                    meta: state.metas.get(room_id).cloned().flatten(),
                    updated_at: now,
                });
            }
            for (room_id, saved) in state.saved.iter() {
                records.push(RoomRecord {
                    room_id: room_id.clone(),
                    account_id: state
                        .room_accounts
                        .get(room_id)
                        .cloned()
                        .or_else(|| saved.account_id.clone()),
                    meta: saved.meta.clone(),
                    updated_at: saved.stopped_at,
                });
            }
            records
        };
        save_rooms(&records);
    }

    fn fire_status_change(&self, room_id: &str, status: &str, error: Option<&str>) {
        let changed = {
            let mut state = self.state.lock().unwrap();
            let prev = state.last_status.get(room_id).cloned();
            if prev.as_deref() == Some(status) {
                false
            } else {
                state
                    .last_status
                    .insert(room_id.to_string(), status.to_string());
                true
            }
        };
        if changed {
            self.bus
                .publish(make_room_status_event(room_id, status, error));
        }
    }

    pub fn poll_statuses(&self) {
        let list: Vec<(String, String, Option<String>)> = {
            let state = self.state.lock().unwrap();
            state
                .sessions
                .iter()
                .map(|(room_id, s)| {
                    (
                        room_id.clone(),
                        s.status(),
                        state.errors.get(room_id).cloned(),
                    )
                })
                .collect()
        };
        for (room_id, status, error) in list {
            self.fire_status_change(&room_id, &status, error.as_deref());
        }
    }

    pub async fn connect(
        self: &Arc<Self>,
        room_id: &str,
        explicit_account: Option<String>,
    ) -> Result<RoomInfo, RoomActionError> {
        // 账号优先级：显式指定 > 该房间既有绑定（含恢复记录）> 默认账号
        let bound = {
            let state = self.state.lock().unwrap();
            state
                .room_accounts
                .get(room_id)
                .cloned()
                .or_else(|| state.saved.get(room_id).and_then(|s| s.account_id.clone()))
        };
        let bound_account = bound.filter(|id| {
            self.accounts
                .lock()
                .map(|a| a.get(id).is_some())
                .unwrap_or(false)
        });
        let account_id = explicit_account
            .or(bound_account)
            .or_else(|| self.accounts.lock().unwrap().default_account_id())
            .ok_or_else(|| RoomActionError::new("没有可用的账号，请先在控制台创建", 400))?;

        // 同房间连接串行化，避免并发重复开页面
        let room_lock = {
            let mut locks = self.room_locks.lock().unwrap();
            locks
                .entry(room_id.to_string())
                .or_insert_with(|| Arc::new(tokio::sync::Mutex::new(())))
                .clone()
        };
        let _guard = room_lock.lock().await;

        let existing_account = self
            .state
            .lock()
            .unwrap()
            .room_accounts
            .get(room_id)
            .cloned();
        if let Some(existing) = &existing_account {
            if existing != &account_id {
                let active = {
                    let state = self.state.lock().unwrap();
                    state
                        .sessions
                        .get(room_id)
                        .map(|s| {
                            let st = s.status();
                            st != "closed" && st != "error"
                        })
                        .unwrap_or(false)
                };
                if active {
                    return Err(RoomActionError::new(
                        format!("房间 {} 已被账号 {} 占用", room_id, existing),
                        409,
                    ));
                }
                self.state.lock().unwrap().room_accounts.remove(room_id);
            }
        }

        let active_same_account = {
            let state = self.state.lock().unwrap();
            state
                .sessions
                .get(room_id)
                .map(|s| {
                    let st = s.status();
                    st != "closed"
                        && st != "error"
                        && state.room_accounts.get(room_id).map(|a| a.as_str())
                            == Some(account_id.as_str())
                })
                .unwrap_or(false)
        };
        if active_same_account {
            return self
                .get_room_info(room_id)
                .ok_or_else(|| RoomActionError::new("房间未连接", 404));
        }

        let token = self.next_connect_token.fetch_add(1, Ordering::SeqCst);
        {
            let mut state = self.state.lock().unwrap();
            state
                .connect_tokens
                .insert(room_id.to_string(), token);
            state
                .room_accounts
                .insert(room_id.to_string(), account_id.clone());
        }

        let result = self.do_connect(room_id, &account_id, token).await;
        {
            let mut state = self.state.lock().unwrap();
            if state.connect_tokens.get(room_id).copied() == Some(token) {
                state.connect_tokens.remove(room_id);
            }
        }
        result
    }

    fn connect_is_current(&self, room_id: &str, token: u64) -> bool {
        self.state
            .lock()
            .unwrap()
            .connect_tokens
            .get(room_id)
            .copied()
            == Some(token)
    }

    async fn do_connect(
        self: &Arc<Self>,
        room_id: &str,
        account_id: &str,
        token: u64,
    ) -> Result<RoomInfo, RoomActionError> {
        // 旧会话（closed / error）清理
        let stale = self.state.lock().unwrap().sessions.get(room_id).cloned();
        if let Some(stale) = stale {
            let st = stale.status();
            if st != "closed" && st != "error" {
                return self
                    .get_room_info(room_id)
                    .ok_or_else(|| RoomActionError::new("房间未连接", 404));
            }
            self.state.lock().unwrap().sessions.remove(room_id);
            stale.stop().await;
            let mut state = self.state.lock().unwrap();
            state.errors.remove(room_id);
            state.progress.remove(room_id);
        }

        if !self.connect_is_current(room_id, token) {
            return Err(RoomActionError::new("连接已取消", 409));
        }

        // 保留 saved 记录直到会话真正创建，避免连接过程中房间从列表里消失；
        // 进度置为 launching，界面据此显示「连接中」与连接进度浮层。
        {
            let mut state = self.state.lock().unwrap();
            let saved_meta = state.saved.get(room_id).and_then(|s| s.meta.clone());
            let has_meta = state.metas.get(room_id).map(|m| m.is_some()).unwrap_or(false);
            if !has_meta {
                if let Some(meta) = saved_meta {
                    state.metas.insert(room_id.to_string(), Some(meta));
                }
            }
            state.errors.remove(room_id);
            state.progress.insert(
                room_id.to_string(),
                ConnectProgress {
                    step: "launching".to_string(),
                    detail: None,
                    ts: now_ms(),
                },
            );
        }
        self.fire_status_change(room_id, "connecting", None);

        let cookie = self.accounts.lock().unwrap().cookie_str(account_id);
        let cookie_opt = if cookie.trim().is_empty() {
            None
        } else {
            Some(cookie)
        };

        let weak = Arc::downgrade(self);
        let rid_msg = room_id.to_string();
        let on_message = {
            let weak = weak.clone();
            let rid = rid_msg.clone();
            Arc::new(move |msg: super::proto::RawProtoMessage| {
                let Some(this) = weak.upgrade() else { return };
                let Some(ev) = normalize(&msg, &rid) else {
                    return;
                };
                let dup = {
                    let mut d = this.dedupe.lock().unwrap();
                    d.is_duplicate(&ev.id)
                };
                if !dup {
                    this.bus.publish(ev);
                }
            })
        };
        let on_open = {
            let weak = weak.clone();
            let rid = rid_msg.clone();
            Arc::new(move || {
                if let Some(this) = weak.upgrade() {
                    this.state.lock().unwrap().errors.remove(&rid);
                }
            })
        };
        let on_error = {
            let weak = weak.clone();
            let rid = rid_msg.clone();
            Arc::new(move |msg: String| {
                if let Some(this) = weak.upgrade() {
                    this.state.lock().unwrap().errors.insert(rid.clone(), msg);
                }
            })
        };
        let callbacks = LiveCallbacks {
            on_message,
            on_open,
            on_error,
        };

        // auto：游客账号走轻量直连，登录账号走浏览器内核
        let use_lightweight = match self.kernel.as_str() {
            "lightweight" => true,
            "auto" => !self.accounts.lock().unwrap().status(account_id).has_login,
            _ => false,
        };
        let session: Arc<SessionHandle> = if use_lightweight {
            let light = LightweightSession::new(room_id.to_string(), cookie_opt.clone(), callbacks);
            Arc::new(SessionHandle::Light(light))
        } else {
            let url = format!("https://live.douyin.com/{}", room_id);
            let page = match self
                .browser
                .open_room(&url, cookie_opt.as_deref(), true)
                .await
            {
                Ok(page) => page,
                Err(e) => {
                    // 打开期间已被 disconnect / remove_room：不要写回错误态或复活房间
                    if !self.connect_is_current(room_id, token) {
                        return Err(RoomActionError::new("连接已取消", 409));
                    }
                    let msg = format!("{:?}", e);
                    let mut state = self.state.lock().unwrap();
                    state.errors.insert(room_id.to_string(), msg.clone());
                    state.progress.insert(
                        room_id.to_string(),
                        ConnectProgress {
                            step: "error".to_string(),
                            detail: Some(msg.clone()),
                            ts: now_ms(),
                        },
                    );
                    state.room_accounts.remove(room_id);
                    drop(state);
                    self.fire_status_change(room_id, "error", Some(&msg));
                    return Err(RoomActionError::new(format!("连接失败: {}", msg), 500));
                }
            };
            // 页面打开期间用户点了断开/删除：直接关掉刚打开的页面，不插入会话
            if !self.connect_is_current(room_id, token) {
                page.close().await;
                return Err(RoomActionError::new("连接已取消", 409));
            }
            {
                let mut state = self.state.lock().unwrap();
                if let Some(progress) = state.progress.get_mut(room_id) {
                    progress.detail = Some("页面已打开，等待弹幕通道".to_string());
                    progress.ts = now_ms();
                }
            }
            let sess = LiveSession::new(room_id.to_string(), page, callbacks);
            Arc::new(SessionHandle::Browser(sess))
        };

        let installed = {
            let mut state = self.state.lock().unwrap();
            if state.connect_tokens.get(room_id).copied() != Some(token) {
                false
            } else {
                let saved_meta = state.saved.remove(room_id).and_then(|saved| saved.meta);
                let has_meta = state.metas.get(room_id).map(|m| m.is_some()).unwrap_or(false);
                if !has_meta {
                    if let Some(meta) = saved_meta {
                        state.metas.insert(room_id.to_string(), Some(meta));
                    }
                }
                state.sessions.insert(room_id.to_string(), session.clone());
                state.progress.insert(
                    room_id.to_string(),
                    ConnectProgress {
                        step: "listening".to_string(),
                        detail: None,
                        ts: now_ms(),
                    },
                );
                true
            }
        };
        if !installed {
            session.stop().await;
            return Err(RoomActionError::new("连接已取消", 409));
        }
        session.start();
        self.persist_rooms();
        self.fire_status_change(room_id, "connecting", None);

        // 异步等待弹幕通道建立
        {
            let this = self.clone();
            let rid = room_id.to_string();
            let sess = session.clone();
            tokio::spawn(async move {
                let ok = sess.wait_for_live(30_000).await;
                let alive = {
                    let state = this.state.lock().unwrap();
                    state
                        .sessions
                        .get(&rid)
                        .map(|s| Arc::ptr_eq(s, &sess))
                        .unwrap_or(false)
                };
                if !alive {
                    return;
                }
                if !ok && sess.status() != "live" {
                    let status = sess.status();
                    let msg = {
                        let state = this.state.lock().unwrap();
                        if let Some(e) = state.errors.get(&rid) {
                            e.clone()
                        } else if status == "closed" {
                            "直播间已结束或未开播".to_string()
                        } else if status == "error" {
                            "连接失败".to_string()
                        } else {
                            "wss 连接未在超时内建立（直播间可能未开播或已被风控）".to_string()
                        }
                    };
                    {
                        let mut state = this.state.lock().unwrap();
                        state.errors.insert(rid.clone(), msg.clone());
                        state.progress.insert(
                            rid.clone(),
                            ConnectProgress {
                                step: "error".to_string(),
                                detail: Some(msg.clone()),
                                ts: now_ms(),
                            },
                        );
                    }
                    this.fire_status_change(&rid, &status, Some(&msg));
                    tokio::spawn(this.clone().ensure_meta_loop(rid, sess));
                    return;
                }
                {
                    let mut state = this.state.lock().unwrap();
                    state.progress.insert(
                        rid.clone(),
                        ConnectProgress {
                            step: "live".to_string(),
                            detail: None,
                            ts: now_ms(),
                        },
                    );
                }
                this.fire_status_change(&rid, "live", None);
                tokio::spawn(this.clone().ensure_meta_loop(rid, sess));
            });
        }

        self.get_room_info(room_id)
            .ok_or_else(|| RoomActionError::new("房间未连接", 404))
    }

    async fn ensure_meta_loop(self: Arc<Self>, room_id: String, session: Arc<SessionHandle>) {
        for attempt in 0..6 {
            let still_present = {
                let state = self.state.lock().unwrap();
                state
                    .sessions
                    .get(&room_id)
                    .map(|s| Arc::ptr_eq(s, &session))
                    .unwrap_or(false)
            };
            if !still_present {
                return;
            }
            if let Some(meta) = session.meta() {
                self.state
                    .lock()
                    .unwrap()
                    .metas
                    .insert(room_id.clone(), Some(meta));
                self.persist_rooms();
                return;
            }
            if let Some(meta) = fetch_room_meta(&room_id).await {
                let still_present = {
                    let state = self.state.lock().unwrap();
                    state
                        .sessions
                        .get(&room_id)
                        .map(|s| Arc::ptr_eq(s, &session))
                        .unwrap_or(false)
                };
                if still_present {
                    self.state
                        .lock()
                        .unwrap()
                        .metas
                        .insert(room_id.clone(), Some(meta));
                    self.persist_rooms();
                }
                return;
            }
            if attempt < 5 {
                tokio::time::sleep(Duration::from_secs(30)).await;
            }
        }
    }

    fn live_session(&self, room_id: &str) -> Result<Arc<SessionHandle>, RoomActionError> {
        let s = self
            .state
            .lock()
            .unwrap()
            .sessions
            .get(room_id)
            .cloned()
            .ok_or_else(|| RoomActionError::new("房间未连接", 404))?;
        if s.status() != "live" {
            return Err(RoomActionError::new("房间弹幕通道未建立", 409));
        }
        Ok(s)
    }

    pub async fn send_chat(&self, room_id: &str, text: &str) -> Result<(), RoomActionError> {
        let s = self.live_session(room_id)?;
        if s.is_lightweight() {
            return Err(RoomActionError::new(
                "当前采集内核不支持发送弹幕（需浏览器内核）",
                501,
            ));
        }
        s.send_chat(text)
            .await
            .map_err(|e| RoomActionError::new(e, 500))
    }

    pub fn get_stream_url(&self, room_id: &str) -> Result<Option<String>, RoomActionError> {
        let s = self.live_session(room_id)?;
        if s.is_lightweight() {
            return Err(RoomActionError::new(
                "当前采集内核不支持获取直播流（需浏览器内核）",
                501,
            ));
        }
        Ok(s.stream_url())
    }

    pub async fn screenshot(&self, room_id: &str) -> Result<Vec<u8>, RoomActionError> {
        let s = self.live_session(room_id)?;
        if s.is_lightweight() {
            return Err(RoomActionError::new(
                "当前采集内核不支持截图（需浏览器内核）",
                501,
            ));
        }
        s.screenshot()
            .await
            .map_err(|e| RoomActionError::new(format!("截图失败: {}", e), 500))
    }

    /// 停止采集但保留房间记录与主播信息
    pub async fn disconnect(&self, room_id: &str) {
        // 先作废进行中的连接令牌：若 do_connect 正卡在打开页面，完成后会自动放弃
        self.state.lock().unwrap().connect_tokens.remove(room_id);
        let session = self.state.lock().unwrap().sessions.get(room_id).cloned();
        let mut had_session = false;
        if let Some(s) = session {
            had_session = true;
            let msg_count = s.stats().msg_count;
            s.stop().await;
            let mut state = self.state.lock().unwrap();
            state.sessions.remove(room_id);
            let account_id = state.room_accounts.get(room_id).cloned();
            let meta = state.metas.get(room_id).cloned().flatten();
            state.saved.insert(
                room_id.to_string(),
                SavedRoom {
                    meta,
                    msg_count,
                    stopped_at: now_ms(),
                    account_id,
                },
            );
            drop(state);
            self.fire_status_change(room_id, "stopped", None);
        }
        {
            let mut state = self.state.lock().unwrap();
            state.errors.remove(room_id);
            state.progress.remove(room_id);
            state.room_accounts.remove(room_id);
        }
        self.persist_rooms();
        let _ = had_session;
    }

    /// 彻底删除房间（含已停止保留记录）
    pub async fn remove_room(&self, room_id: &str) {
        // 先作废进行中的连接令牌：避免删除后 do_connect 仍把会话/进度写回来
        self.state.lock().unwrap().connect_tokens.remove(room_id);
        let session = self.state.lock().unwrap().sessions.get(room_id).cloned();
        let had_session = session.is_some();
        if let Some(s) = session {
            s.stop().await;
            self.state.lock().unwrap().sessions.remove(room_id);
            self.fire_status_change(room_id, "stopped", None);
        }
        {
            let mut state = self.state.lock().unwrap();
            state.saved.remove(room_id);
            state.errors.remove(room_id);
            state.metas.remove(room_id);
            state.progress.remove(room_id);
            state.room_accounts.remove(room_id);
            state.last_status.remove(room_id);
        }
        self.persist_rooms();
        let _ = had_session;
    }

    pub fn get_rooms(&self) -> Vec<RoomInfo> {
        let state = self.state.lock().unwrap();
        let mut ids: Vec<String> = state
            .sessions
            .keys()
            .chain(state.saved.keys())
            .chain(state.progress.keys())
            .cloned()
            .collect();
        ids.sort();
        ids.dedup();
        ids.iter()
            .filter_map(|id| Self::room_info_from(&state, id))
            .collect()
    }

    fn room_info_from(state: &State, room_id: &str) -> Option<RoomInfo> {
        if let Some(s) = state.sessions.get(room_id) {
            return Some(RoomInfo {
                room_id: room_id.to_string(),
                status: s.status(),
                started_at: s.started_at(),
                stats: s.stats(),
                error: state.errors.get(room_id).cloned(),
                meta: state.metas.get(room_id).cloned().flatten(),
                progress: state.progress.get(room_id).cloned(),
                account_id: state.room_accounts.get(room_id).cloned(),
            });
        }
        let saved = state.saved.get(room_id);
        // 会话尚未创建（如浏览器正在打开直播间页面）或打开失败时，用 progress 呈现「连接中 / 连接失败」
        if let Some(progress) = state.progress.get(room_id) {
            let failed = progress.step == "error";
            let status = if failed {
                "error"
            } else if progress.step == "live" {
                "live"
            } else {
                "connecting"
            };
            let meta = state
                .metas
                .get(room_id)
                .cloned()
                .flatten()
                .or_else(|| saved.and_then(|s| s.meta.clone()));
            let error = if failed {
                progress
                    .detail
                    .clone()
                    .or_else(|| state.errors.get(room_id).cloned())
            } else {
                state.errors.get(room_id).cloned()
            };
            return Some(RoomInfo {
                room_id: room_id.to_string(),
                status: status.to_string(),
                started_at: progress.ts,
                stats: RoomStats {
                    ws_count: 0,
                    frame_count: 0,
                    msg_count: saved.map(|s| s.msg_count).unwrap_or(0),
                },
                error,
                meta,
                progress: Some(progress.clone()),
                account_id: state
                    .room_accounts
                    .get(room_id)
                    .cloned()
                    .or_else(|| saved.and_then(|s| s.account_id.clone())),
            });
        }
        if let Some(saved) = saved {
            return Some(RoomInfo {
                room_id: room_id.to_string(),
                status: "stopped".to_string(),
                started_at: saved.stopped_at,
                stats: RoomStats {
                    ws_count: 0,
                    frame_count: 0,
                    msg_count: saved.msg_count,
                },
                error: None,
                meta: saved.meta.clone(),
                progress: None,
                account_id: saved.account_id.clone(),
            });
        }
        None
    }

    pub fn get_room_info(&self, room_id: &str) -> Option<RoomInfo> {
        let state = self.state.lock().unwrap();
        Self::room_info_from(&state, room_id)
    }

    pub fn auto_connect_for_subscriber(self: &Arc<Self>, room_id: &str) {
        let info = self.get_room_info(room_id);
        if info.is_some_and(|i| i.status != "stopped") {
            return;
        }
        let this = self.clone();
        let rid = room_id.to_string();
        tokio::spawn(async move {
            let _ = this.connect(&rid, None).await;
        });
    }

    pub async fn disconnect_all(&self) {
        let ids: Vec<String> = self
            .state
            .lock()
            .unwrap()
            .sessions
            .keys()
            .cloned()
            .collect();
        for id in ids {
            self.disconnect(&id).await;
        }
    }

    pub async fn close_browser(&self) {
        self.browser.close().await;
    }

    /// 供 /api/stats 使用：房间状态摘要
    pub fn stats_rooms(&self) -> Vec<serde_json::Value> {
        self.get_rooms()
            .into_iter()
            .map(|r| {
                serde_json::json!({
                    "roomId": r.room_id,
                    "status": r.status,
                    "msgCount": r.stats.msg_count,
                    "meta": r.meta,
                    "accountId": r.account_id,
                })
            })
            .collect()
    }

    pub fn has_active_alerts(&self, _filter: &EventFilter) -> bool {
        false
    }
}
