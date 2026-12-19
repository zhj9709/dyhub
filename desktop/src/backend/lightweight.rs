//! 轻量采集会话（纯代码内核，无浏览器）
//!
//! 链路：cookie（ttwid / __ac_nonce / __ac_signature）→ room_id 解析
//!       → X-Bogus 签名（rquickjs 执行 third_party/douyin-sign/sign.js）→ wss 直连 → 心跳 + ack。

use std::collections::HashMap;
use std::sync::{Arc, Mutex as StdMutex, OnceLock};
use std::time::{Duration, Instant};

use anyhow::{anyhow, bail, Context as _, Result};
use futures_util::{SinkExt, StreamExt};
use md5::{Digest, Md5};
use percent_encoding::{utf8_percent_encode, AsciiSet, NON_ALPHANUMERIC};
use tokio::net::TcpStream;
use tokio::sync::Notify;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;
use tokio_tungstenite::tungstenite::http::HeaderValue;
use tokio_tungstenite::tungstenite::Message;
use tokio_tungstenite::{MaybeTlsStream, WebSocketStream};

use super::browser::{parse_room_id_from_html, LiveCallbacks};
use super::normalizer::{parse_room_meta, parse_room_status};
use super::proto::{decode_ack_info, decode_frame, encode_ack_frame, encode_hb_frame};
use super::room_meta::ROOM_UA;
use super::sign::{ac_signature, get_sign};
use super::store::cookie_map;
use super::types::{now_ms, RoomMeta, RoomStats};

const JAR_TTL: Duration = Duration::from_secs(15 * 60);
const JAR_FAIL_TTL: Duration = Duration::from_secs(60);

const URI_COMPONENT: &AsciiSet = &NON_ALPHANUMERIC
    .remove(b'-')
    .remove(b'_')
    .remove(b'.')
    .remove(b'!')
    .remove(b'*')
    .remove(b'\'')
    .remove(b'(')
    .remove(b')')
    .remove(b'~');

fn enc(s: &str) -> String {
    utf8_percent_encode(s, URI_COMPONENT).to_string()
}

struct SharedJar {
    cookies: HashMap<String, String>,
    at: Option<Instant>,
}

fn shared_jar() -> &'static tokio::sync::Mutex<SharedJar> {
    static JAR: OnceLock<tokio::sync::Mutex<SharedJar>> = OnceLock::new();
    JAR.get_or_init(|| {
        tokio::sync::Mutex::new(SharedJar {
            cookies: HashMap::new(),
            at: None,
        })
    })
}

fn http_client() -> &'static reqwest::Client {
    static CLIENT: OnceLock<reqwest::Client> = OnceLock::new();
    CLIENT.get_or_init(|| {
        reqwest::Client::builder()
            .timeout(Duration::from_secs(12))
            .redirect(reqwest::redirect::Policy::limited(5))
            .build()
            .unwrap_or_else(|_| reqwest::Client::new())
    })
}

fn store_set_cookies(headers: &reqwest::header::HeaderMap, cookies: &mut HashMap<String, String>) {
    for val in headers.get_all("set-cookie") {
        let Ok(text) = val.to_str() else { continue };
        let first = text.split(';').next().unwrap_or("");
        if let Some(eq) = first.find('=') {
            if eq > 0 {
                cookies.insert(
                    first[..eq].trim().to_string(),
                    first[eq + 1..].trim().to_string(),
                );
            }
        }
    }
}

fn jar_cookie_str(cookies: &HashMap<String, String>) -> String {
    cookies
        .iter()
        .map(|(k, v)| format!("{}={}", k, v))
        .collect::<Vec<_>>()
        .join("; ")
}

async fn ensure_shared_cookies() -> Result<()> {
    {
        let jar = shared_jar().lock().await;
        if let Some(at) = jar.at {
            if at.elapsed() < JAR_TTL {
                return Ok(());
            }
        }
    }
    {
        let mut jar = shared_jar().lock().await;
        jar.cookies.clear();
        jar.at = Some(Instant::now());
    }
    let client = http_client();
    let now_secs = (now_ms() / 1000) as u64;
    for attempt in 0..3 {
        let r1 = client
            .get("https://www.douyin.com/")
            .header("User-Agent", ROOM_UA)
            .header("Accept", "text/html,*/*;q=0.8")
            .header("Accept-Language", "zh-CN,zh;q=0.9")
            .send()
            .await;
        if let Ok(resp) = r1 {
            let headers = resp.headers().clone();
            let _ = resp.bytes().await;
            store_set_cookies(&headers, &mut shared_jar().lock().await.cookies);
        }
        let cookie = jar_cookie_str(&shared_jar().lock().await.cookies);
        let r2 = client
            .get("https://live.douyin.com/")
            .header("User-Agent", ROOM_UA)
            .header("Accept", "text/html,*/*;q=0.8")
            .header("Accept-Language", "zh-CN,zh;q=0.9")
            .header("Cookie", cookie)
            .send()
            .await;
        if let Ok(resp) = r2 {
            let headers = resp.headers().clone();
            let _ = resp.bytes().await;
            store_set_cookies(&headers, &mut shared_jar().lock().await.cookies);
        }
        {
            let mut jar = shared_jar().lock().await;
            let nonce = jar.cookies.get("__ac_nonce").cloned().unwrap_or_default();
            if !nonce.is_empty() && jar.cookies.contains_key("ttwid") {
                let sig = ac_signature("www.douyin.com", &nonce, ROOM_UA, now_secs);
                jar.cookies.insert("__ac_signature".to_string(), sig);
                return Ok(());
            }
        }
        if attempt < 2 {
            tokio::time::sleep(Duration::from_millis(4000 * (attempt as u64 + 1))).await;
        }
    }
    // 全部失败：短缓存，允许后续快速重试
    let mut jar = shared_jar().lock().await;
    jar.at = Some(Instant::now() - (JAR_TTL - JAR_FAIL_TTL));
    Err(anyhow!("获取 cookie（ttwid/__ac_nonce）失败"))
}

struct LightState {
    status: String,
    ws_open: bool,
    frame_count: u64,
    msg_count: u64,
    stopped: bool,
    room_closed: bool,
    error: Option<String>,
    meta: Option<RoomMeta>,
}

type WsStream = WebSocketStream<MaybeTlsStream<TcpStream>>;
type WsWrite = futures_util::stream::SplitSink<WsStream, Message>;

pub struct LightweightSession {
    pub room_id: String,
    pub started_at: i64,
    shared: Arc<StdMutex<LightState>>,
    callbacks: Arc<LiveCallbacks>,
    own_jar: Option<StdMutex<HashMap<String, String>>>,
    stop_notify: Arc<Notify>,
}

impl LightweightSession {
    pub fn new(room_id: String, cookie: Option<String>, callbacks: LiveCallbacks) -> Arc<Self> {
        let own_jar = cookie
            .as_ref()
            .map(|c| c.trim())
            .filter(|c| !c.is_empty())
            .map(|c| {
                let mut map = cookie_map(c);
                let nonce = map.get("__ac_nonce").cloned().unwrap_or_default();
                if map.contains_key("ttwid") && !nonce.is_empty() {
                    let sig = ac_signature(
                        "www.douyin.com",
                        &nonce,
                        ROOM_UA,
                        (now_ms() / 1000) as u64,
                    );
                    map.insert("__ac_signature".to_string(), sig);
                }
                map
            });
        Arc::new(Self {
            room_id,
            started_at: now_ms(),
            shared: Arc::new(StdMutex::new(LightState {
                status: "connecting".to_string(),
                ws_open: false,
                frame_count: 0,
                msg_count: 0,
                stopped: false,
                room_closed: false,
                error: None,
                meta: None,
            })),
            callbacks: Arc::new(callbacks),
            own_jar: own_jar.map(StdMutex::new),
            stop_notify: Arc::new(Notify::new()),
        })
    }

    pub fn start(self: &Arc<Self>) {
        let this = self.clone();
        tokio::spawn(async move {
            if let Err(e) = this.start_internal().await {
                this.fail(&format!("{:#}", e));
            }
        });
    }

    fn cookie_str(&self) -> String {
        if let Some(own) = &self.own_jar {
            return jar_cookie_str(&own.lock().unwrap());
        }
        // 共享 jar：同步读取需要锁；这里用 try_lock 不太合适，由 start_internal 传入/缓存
        // 见 shared_cookie_str（异步）。own_jar 为空时从共享 jar 读取由异步路径完成。
        String::new()
    }

    async fn shared_cookie_str(&self) -> String {
        if let Some(own) = &self.own_jar {
            return jar_cookie_str(&own.lock().unwrap());
        }
        jar_cookie_str(&shared_jar().lock().await.cookies)
    }

    pub fn status(&self) -> String {
        self.shared.lock().unwrap().status.clone()
    }

    pub fn stats(&self) -> RoomStats {
        let s = self.shared.lock().unwrap();
        RoomStats {
            ws_count: if s.ws_open { 1 } else { 0 },
            frame_count: s.frame_count,
            msg_count: s.msg_count,
        }
    }

    pub fn meta(&self) -> Option<RoomMeta> {
        self.shared.lock().unwrap().meta.clone()
    }

    pub fn stopped(&self) -> bool {
        self.shared.lock().unwrap().stopped
    }

    fn fail(&self, msg: &str) {
        let (stopped, closed) = {
            let s = self.shared.lock().unwrap();
            (s.stopped, s.room_closed)
        };
        if stopped {
            return;
        }
        {
            let mut s = self.shared.lock().unwrap();
            s.status = if closed { "closed".to_string() } else { "error".to_string() };
            s.error = Some(msg.to_string());
            s.ws_open = false;
        }
        (self.callbacks.on_error)(msg.to_string());
    }

    pub async fn wait_for_live(&self, timeout_ms: u64) -> bool {
        let deadline = tokio::time::Instant::now() + Duration::from_millis(timeout_ms);
        loop {
            let status = self.status();
            if status != "connecting" {
                return status == "live";
            }
            if tokio::time::Instant::now() >= deadline {
                return self.status() == "live";
            }
            tokio::time::sleep(Duration::from_millis(500)).await;
        }
    }

    pub async fn stop(&self) {
        {
            let mut s = self.shared.lock().unwrap();
            s.stopped = true;
            s.status = "closed".to_string();
            s.ws_open = false;
        }
        self.stop_notify.notify_one();
    }

    async fn resolve_room_id(&self, cookie: &str) -> Result<String> {
        let mut last_err: Option<anyhow::Error> = None;
        for attempt in 0..3 {
            match self.fetch_room_page(cookie).await {
                Ok(raw_html) => {
                    let html = raw_html.replace("&quot;", "\"").replace("&amp;", "&");
                    if let Some(room_id) = parse_room_id_from_html(&html) {
                        let meta = parse_room_meta(&html);
                        {
                            let mut s = self.shared.lock().unwrap();
                            s.meta = meta;
                        }
                        let st = parse_room_status(&html);
                        if let Some(st) = st {
                            if st != 2 {
                                self.shared.lock().unwrap().room_closed = true;
                                bail!("直播间已结束或未开播");
                            }
                        }
                        return Ok(room_id);
                    }
                    last_err = Some(anyhow!("room_id 解析失败（直播间不存在或未开播）"));
                }
                Err(e) => last_err = Some(e),
            }
            if self.shared.lock().unwrap().room_closed {
                break;
            }
            if attempt < 2 {
                tokio::time::sleep(Duration::from_millis(2500 * (attempt as u64 + 1))).await;
            }
        }
        Err(last_err.unwrap_or_else(|| anyhow!("room_id 解析失败")))
    }

    async fn fetch_room_page(&self, cookie: &str) -> Result<String> {
        let url = format!("https://live.douyin.com/{}", self.room_id);
        let resp = http_client()
            .get(&url)
            .header("User-Agent", ROOM_UA)
            .header("Cookie", cookie)
            .header("Referer", &url)
            .send()
            .await
            .context("请求直播间页面失败")?;
        Ok(resp.text().await.context("读取直播间页面失败")?)
    }

    fn build_wss_url(&self, room_id: &str, signature: &str) -> String {
        let now = now_ms();
        let cursor = format!("r-{}_d-1_u-1_fh-{}_t-{}", room_id, room_id, now);
        let internal_ext = format!(
            "internal_src:dim|wss_push_room_id:{room_id}|wss_push_did:{room_id}|first_req_ms:{now}|fetch_time:{now}|seq:1|wss_info:0-{now}-0-0|wrds_v:{room_id}"
        );
        let params = [
            "app_name=douyin_web".to_string(),
            "version_code=180800".to_string(),
            "webcast_sdk_version=1.0.14-beta.0".to_string(),
            "update_version_code=1.0.14-beta.0".to_string(),
            "compress=gzip".to_string(),
            "device_platform=web".to_string(),
            "cookie_enabled=true".to_string(),
            "screen_width=1536".to_string(),
            "screen_height=864".to_string(),
            "browser_language=zh-CN".to_string(),
            "browser_platform=Win32".to_string(),
            "browser_name=Mozilla".to_string(),
            format!(
                "browser_version={}",
                enc("5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36")
            ),
            "browser_online=true".to_string(),
            "tz_name=Asia/Shanghai".to_string(),
            format!("cursor={}", enc(&cursor)),
            format!("internal_ext={}", enc(&internal_ext)),
            "host=https://live.douyin.com".to_string(),
            "aid=6383".to_string(),
            "live_id=1".to_string(),
            "did_rule=3".to_string(),
            "endpoint=live_pc".to_string(),
            "support_wrds=1".to_string(),
            format!("user_unique_id={}", room_id),
            "im_path=/webcast/im/fetch/".to_string(),
            "identity=audience".to_string(),
            "need_persist_msg_count=15".to_string(),
            "insert_task_id=".to_string(),
            "live_reason=".to_string(),
            format!("room_id={}", room_id),
            "heartbeatDuration=0".to_string(),
        ]
        .join("&");
        format!(
            "wss://webcast100-ws-web-lq.douyin.com/webcast/im/push/v2/?{}&signature={}",
            params, signature
        )
    }

    async fn start_internal(self: &Arc<Self>) -> Result<()> {
        if self.own_jar.is_none() {
            ensure_shared_cookies().await?;
        }
        let cookie = self.shared_cookie_str().await;
        let internal_room_id = self.resolve_room_id(&cookie).await?;

        let sig_params = format!(
            "live_id=1,aid=6383,version_code=180800,webcast_sdk_version=1.0.14-beta.0,room_id={},sub_room_id=,sub_channel_id=,did_rule=3,user_unique_id={},device_platform=web,device_type=,ac=,identity=audience",
            internal_room_id, internal_room_id
        );
        let mut hasher = Md5::new();
        hasher.update(sig_params.as_bytes());
        let md5_hex = hex::encode(hasher.finalize());
        let signature = get_sign(md5_hex).await?;
        let url = self.build_wss_url(&internal_room_id, &signature);

        let mut req = url
            .as_str()
            .into_client_request()
            .context("构造 wss 请求失败")?;
        req.headers_mut().insert(
            "user-agent",
            HeaderValue::from_str(ROOM_UA).context("UA header")?,
        );
        req.headers_mut().insert(
            "cookie",
            HeaderValue::from_str(&cookie).context("cookie header")?,
        );

        let connect = tokio::time::timeout(
            Duration::from_secs(15),
            tokio_tungstenite::connect_async(req),
        )
        .await;
        let ws = match connect {
            Ok(Ok((ws, _resp))) => ws,
            Ok(Err(e)) => {
                let msg = match &e {
                    tokio_tungstenite::tungstenite::Error::Http(resp) => {
                        format!("wss 握手被拒 HTTP {}", resp.status())
                    }
                    _ => format!("wss 连接失败: {}", e),
                };
                bail!("{}", msg);
            }
            Err(_) => bail!("wss 握手超时"),
        };
        if self.stopped() {
            return Ok(());
        }
        self.shared.lock().unwrap().ws_open = true;
        let (mut write, mut read) = ws.split();
        let mut hb = tokio::time::interval(Duration::from_secs(5));
        hb.tick().await;

        loop {
            if self.stopped() {
                break;
            }
            tokio::select! {
                _ = self.stop_notify.notified() => {
                    break;
                }
                _ = hb.tick() => {
                    if write.send(Message::Binary(encode_hb_frame().into())).await.is_err() {
                        break;
                    }
                }
                msg = read.next() => {
                    match msg {
                        Some(Ok(Message::Binary(data))) => {
                            self.on_frame(&data[..], &mut write).await;
                        }
                        Some(Ok(Message::Close(_))) | None => {
                            if !self.stopped() {
                                self.fail("wss 连接断开");
                            }
                            break;
                        }
                        Some(Err(e)) => {
                            if !self.stopped() {
                                self.fail(&format!("wss 连接错误: {}", e));
                            }
                            break;
                        }
                        _ => {}
                    }
                }
            }
        }
        {
            let mut s = self.shared.lock().unwrap();
            s.ws_open = false;
            let stopped = s.stopped;
            if !stopped && s.status == "live" {
                // 连接断开但未触发 close 帧
            }
        }
        if !self.stopped() && self.status() == "live" {
            self.fail("wss 连接断开");
        }
        Ok(())
    }

    async fn on_frame(&self, buf: &[u8], write: &mut WsWrite) {
        if self.stopped() {
            return;
        }
        self.shared.lock().unwrap().frame_count += 1;
        let (frame, messages) = decode_frame(buf);
        if frame.payload_type != "hb" {
            let (log_id, need_ack, internal_ext) = decode_ack_info(buf);
            if need_ack {
                let _ = write
                    .send(Message::Binary(
                        encode_ack_frame(&log_id, &internal_ext).into(),
                    ))
                    .await;
            }
        }
        for m in messages {
            self.shared.lock().unwrap().msg_count += 1;
            (self.callbacks.on_message)(m);
            let should_live = {
                let mut s = self.shared.lock().unwrap();
                if s.status != "live" && !s.stopped {
                    s.status = "live".to_string();
                    s.error = None;
                    true
                } else {
                    false
                }
            };
            if should_live {
                (self.callbacks.on_open)();
            }
        }
    }
}
