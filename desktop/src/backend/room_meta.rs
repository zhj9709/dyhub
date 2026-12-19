//! 直播间主播信息抓取（HTTP + 共享 cookie 链，失败返回 None 不影响采集）

use std::collections::HashMap;
use std::sync::OnceLock;
use std::time::{Duration, Instant};

use once_cell::sync::Lazy;
use tokio::sync::Mutex;

use super::normalizer::parse_room_meta;
use super::types::RoomMeta;

pub const ROOM_UA: &str =
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0";

struct Jar {
    cookies: HashMap<String, String>,
    at: Option<Instant>,
    ok_at: Option<Instant>,
}

impl Jar {
    fn cookie_str(&self) -> String {
        self.cookies
            .iter()
            .map(|(k, v)| format!("{}={}", k, v))
            .collect::<Vec<_>>()
            .join("; ")
    }
}

fn jar() -> &'static Mutex<Jar> {
    static JAR: OnceLock<Mutex<Jar>> = OnceLock::new();
    JAR.get_or_init(|| {
        Mutex::new(Jar {
            cookies: HashMap::new(),
            at: None,
            ok_at: None,
        })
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

fn http_client() -> &'static reqwest::Client {
    static CLIENT: Lazy<reqwest::Client> = Lazy::new(|| {
        reqwest::Client::builder()
            .timeout(Duration::from_secs(12))
            .redirect(reqwest::redirect::Policy::limited(5))
            .build()
            .unwrap_or_else(|_| reqwest::Client::new())
    });
    &CLIENT
}

async fn ensure_cookies() {
    {
        let guard = jar().lock().await;
        if let Some(at) = guard.at {
            if at.elapsed() < Duration::from_secs(15 * 60)
                && (guard.cookies.contains_key("ttwid") || at.elapsed() < Duration::from_secs(30))
            {
                return;
            }
        }
    }
    {
        let mut guard = jar().lock().await;
        guard.cookies.clear();
        guard.at = Some(Instant::now());
    }
    let client = http_client();
    for attempt in 0..3 {
        let mut ok = false;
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
            store_set_cookies(&headers, &mut jar().lock().await.cookies);
            ok = true;
        }
        if ok {
            let cookie = jar().lock().await.cookie_str();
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
                store_set_cookies(&headers, &mut jar().lock().await.cookies);
            }
            let mut guard = jar().lock().await;
            if guard.cookies.contains_key("ttwid") {
                guard.ok_at = Some(Instant::now());
                return;
            }
        }
        if attempt < 2 {
            tokio::time::sleep(Duration::from_millis(1500 * (attempt as u64 + 1))).await;
        }
    }
    // 失败：设置短时效（30 秒后允许重试）
    let mut guard = jar().lock().await;
    guard.at = Some(Instant::now() - Duration::from_secs(15 * 60 - 30));
}

/// 抓取直播间页并解析主播信息（失败返回 None）
pub async fn fetch_room_meta(room_id: &str) -> Option<RoomMeta> {
    ensure_cookies().await;
    let cookie = jar().lock().await.cookie_str();
    let url = format!("https://live.douyin.com/{}", room_id);
    let resp = http_client()
        .get(&url)
        .header("User-Agent", ROOM_UA)
        .header("Cookie", cookie)
        .header("Referer", &url)
        .send()
        .await
        .ok()?;
    if !resp.status().is_success() {
        return None;
    }
    let text = resp.text().await.ok()?;
    parse_room_meta(&text)
}

/// 供 HTTP 兜底 / 轻量内核使用：用 cookie 字符串抓直播间 HTML
pub async fn fetch_room_html_with_cookie(room_id: &str, cookie: &str) -> Option<String> {
    let url = format!("https://live.douyin.com/{}", room_id);
    let resp = http_client()
        .get(&url)
        .header("User-Agent", ROOM_UA)
        .header("Cookie", cookie)
        .header("Referer", &url)
        .send()
        .await
        .ok()?;
    if !resp.status().is_success() {
        return None;
    }
    resp.text().await.ok()
}

#[allow(dead_code)]
pub fn room_meta_junk() -> String {
    ROOM_UA.to_string()
}
