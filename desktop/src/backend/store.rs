//! 账号 / 房间列表持久化（data/accounts/{id}.json、data/rooms.json）
//! 与 Node 版文件格式兼容，可共用同一份 data/ 目录。

use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};

use once_cell::sync::OnceCell;

use super::types::{gen_suffix, now_ms, Account, AccountStatus, RoomMeta, RoomRecord};

const LOGIN_KEYS: [&str; 4] = ["sessionid", "sessionid_ss", "sid_tt", "sid_guard"];
const COOKIE_ATTRS: [&str; 7] = [
    "expires",
    "max-age",
    "path",
    "domain",
    "secure",
    "httponly",
    "samesite",
];

static DATA_DIR: OnceCell<PathBuf> = OnceCell::new();

/// 解析 data 目录：优先 DYHUB_DATA_DIR；否则当前目录 ./data；
/// 若当前目录是 desktop/（存在 Cargo.toml 且上级有 package.json），使用上级项目的 data/。
pub fn data_dir() -> &'static PathBuf {
    DATA_DIR.get_or_init(|| {
        if let Ok(dir) = std::env::var("DYHUB_DATA_DIR") {
            if !dir.trim().is_empty() {
                return PathBuf::from(dir);
            }
        }
        let cwd = std::env::current_dir().unwrap_or_else(|_| PathBuf::from("."));
        // 当前目录或其祖先里有 package.json（仓库根）→ 用仓库根/data
        for dir in cwd.ancestors() {
            if dir.join("package.json").exists() {
                return dir.join("data");
            }
        }
        // 否则看 exe 所在目录及祖先（cargo run / 直接运行 target/debug/*.exe）
        if let Ok(exe) = std::env::current_exe() {
            if let Some(exe_dir) = exe.parent() {
                for dir in exe_dir.ancestors() {
                    if dir.join("package.json").exists() {
                        return dir.join("data");
                    }
                }
                // 打包后 exe 旁边使用 data/
                return exe_dir.join("data");
            }
        }
        cwd.join("data")
    })
}

pub fn accounts_dir() -> PathBuf {
    data_dir().join("accounts")
}

pub fn rooms_file() -> PathBuf {
    data_dir().join("rooms.json")
}

pub fn login_profile_dir() -> PathBuf {
    data_dir().join("login-profile")
}

/// 桌面端界面偏好（事件筛选等），持久化到 `data/desktop-ui.json`
#[derive(Clone, Debug, Default, serde::Serialize, serde::Deserialize)]
pub struct UiSettings {
    #[serde(default)]
    pub type_checked: Vec<bool>,
    #[serde(default)]
    pub include_hidden: bool,
    #[serde(default)]
    pub min_pay: String,
    #[serde(default)]
    pub min_fans: String,
    #[serde(default)]
    pub min_diamond: String,
    /// 过滤前保留的原始事件条数（默认 10000）
    #[serde(default)]
    pub raw_limit: String,
    /// 过滤后事件流显示的条数（默认 800）
    #[serde(default)]
    pub visible_limit: String,
}

pub fn ui_settings_file() -> PathBuf {
    data_dir().join("desktop-ui.json")
}

pub fn load_ui_settings() -> Option<UiSettings> {
    let text = fs::read_to_string(ui_settings_file()).ok()?;
    serde_json::from_str(&text).ok()
}

pub fn save_ui_settings(settings: &UiSettings) {
    let path = ui_settings_file();
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(text) = serde_json::to_string_pretty(settings) {
        let tmp = path.with_extension("json.tmp");
        if fs::write(&tmp, text).is_ok() {
            let _ = fs::rename(&tmp, &path);
        }
    }
}

/// 窗口位置 / 大小 / 最大化状态，持久化到 `data/desktop-window.json`
#[derive(Clone, Debug, PartialEq, serde::Serialize, serde::Deserialize)]
pub struct WindowSettings {
    pub x: f32,
    pub y: f32,
    pub width: f32,
    pub height: f32,
    #[serde(default)]
    pub maximized: bool,
}

pub fn window_settings_file() -> PathBuf {
    data_dir().join("desktop-window.json")
}

pub fn load_window_settings() -> Option<WindowSettings> {
    let text = fs::read_to_string(window_settings_file()).ok()?;
    let settings: WindowSettings = serde_json::from_str(&text).ok()?;
    if settings.x.is_finite()
        && settings.y.is_finite()
        && settings.width.is_finite()
        && settings.height.is_finite()
        && settings.width > 1.0
        && settings.height > 1.0
    {
        Some(settings)
    } else {
        None
    }
}

pub fn save_window_settings(settings: &WindowSettings) {
    if !(settings.x.is_finite()
        && settings.y.is_finite()
        && settings.width.is_finite()
        && settings.height.is_finite())
    {
        return;
    }
    let path = window_settings_file();
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(text) = serde_json::to_string_pretty(settings) {
        let tmp = path.with_extension("json.tmp");
        if fs::write(&tmp, text).is_ok() {
            let _ = fs::rename(&tmp, &path);
        }
    }
}

/// 解析 cookie 字符串，返回键值对与最早过期时间（毫秒）
pub fn parse_cookie_str(raw: &str) -> (Vec<(String, String)>, Option<i64>) {
    let mut map: HashMap<String, String> = HashMap::new();
    let mut order: Vec<String> = Vec::new();
    let mut earliest: Option<i64> = None;
    for line in raw.lines() {
        let line = line.trim();
        if line.is_empty() {
            continue;
        }
        let cookie_line = if line.to_ascii_lowercase().starts_with("set-cookie:") {
            line[11..].trim()
        } else {
            line
        };
        for part in cookie_line.split(';') {
            let trimmed = part.trim();
            if trimmed.is_empty() {
                continue;
            }
            let Some(eq) = trimmed.find('=') else {
                continue;
            };
            if eq == 0 {
                continue;
            }
            let key = trimmed[..eq].trim();
            let value = trimmed[eq + 1..].trim();
            let lower = key.to_ascii_lowercase();
            if COOKIE_ATTRS.contains(&lower.as_str()) {
                if lower == "max-age" {
                    if let Ok(secs) = value.parse::<i64>() {
                        if secs >= 0 {
                            let ts = now_ms() + secs * 1000;
                            earliest = Some(earliest.map_or(ts, |e| e.min(ts)));
                        }
                    }
                }
                continue;
            }
            if !key.is_empty() {
                if !map.contains_key(key) {
                    order.push(key.to_string());
                }
                map.insert(key.to_string(), value.to_string());
            }
        }
    }
    let pairs = order
        .into_iter()
        .filter_map(|k| map.get(&k).map(|v| (k.clone(), v.clone())))
        .collect();
    (pairs, earliest)
}

pub fn cookie_map(raw: &str) -> HashMap<String, String> {
    parse_cookie_str(raw).0.into_iter().collect()
}

pub fn cookie_string(parsed: &[(String, String)]) -> String {
    parsed
        .iter()
        .map(|(k, v)| format!("{}={}", k, v))
        .collect::<Vec<_>>()
        .join("; ")
}

pub struct AccountStore {
    accounts: HashMap<String, Account>,
    order: Vec<String>,
}

impl AccountStore {
    pub fn load() -> Self {
        let mut store = Self {
            accounts: HashMap::new(),
            order: Vec::new(),
        };
        let dir = accounts_dir();
        if let Ok(entries) = fs::read_dir(&dir) {
            let mut files: Vec<_> = entries
                .filter_map(|e| e.ok())
                .map(|e| e.path())
                .filter(|p| p.extension().map(|x| x == "json").unwrap_or(false))
                .collect();
            files.sort();
            for path in files {
                if let Ok(raw) = fs::read_to_string(&path) {
                    if let Ok(acc) = serde_json::from_str::<Account>(&raw) {
                        if !acc.id.is_empty() && !acc.name.is_empty() {
                            if !store.accounts.contains_key(&acc.id) {
                                store.order.push(acc.id.clone());
                            }
                            store.accounts.insert(acc.id.clone(), acc);
                        }
                    }
                }
            }
        }
        // 迁移旧 cookieStore 数据（仅在没有账号时）
        if store.accounts.is_empty() {
            store.migrate_legacy();
        }
        // DYHUB_COOKIE 环境变量应用到默认账号
        if let Ok(env_cookie) = std::env::var("DYHUB_COOKIE") {
            if !env_cookie.trim().is_empty() {
                let id = store
                    .default_account_id()
                    .unwrap_or_else(|| store.create("默认").id);
                store.set_cookie(&id, env_cookie.trim(), None);
            }
        }
        store
    }

    fn migrate_legacy(&mut self) {
        let dir = data_dir().to_path_buf();
        let legacy_cookie = dir.join("cookie.json");
        if legacy_cookie.exists() {
            if let Ok(raw) = fs::read_to_string(&legacy_cookie) {
                if let Ok(data) = serde_json::from_str::<serde_json::Value>(&raw) {
                    if let Some(cookie) = data.get("cookie").and_then(|v| v.as_str()) {
                        if !cookie.trim().is_empty() {
                            let expires = data
                                .get("expiresAt")
                                .and_then(|v| v.as_i64().or_else(|| v.as_f64().map(|f| f as i64)));
                            let acc = self.create("默认");
                            self.set_cookie(&acc.id, cookie, expires);
                        }
                    }
                }
            }
            let _ = fs::rename(&legacy_cookie, dir.join("cookie.json.bak"));
        }
        let legacy_room_dir = dir.join("room-cookies");
        if legacy_room_dir.is_dir() {
            if let Ok(entries) = fs::read_dir(&legacy_room_dir) {
                for entry in entries.filter_map(|e| e.ok()) {
                    let path = entry.path();
                    if path.extension().map(|x| x == "json").unwrap_or(false) {
                        let room_id = path
                            .file_stem()
                            .and_then(|s| s.to_str())
                            .unwrap_or("")
                            .to_string();
                        if let Ok(raw) = fs::read_to_string(&path) {
                            if let Ok(data) = serde_json::from_str::<serde_json::Value>(&raw) {
                                if let Some(cookie) = data.get("cookie").and_then(|v| v.as_str()) {
                                    if !cookie.trim().is_empty() {
                                        let expires = data.get("expiresAt").and_then(|v| {
                                            v.as_i64().or_else(|| v.as_f64().map(|f| f as i64))
                                        });
                                        let acc = self.create(&format!("房间 {}", room_id));
                                        self.set_cookie(&acc.id, cookie, expires);
                                    }
                                }
                            }
                        }
                    }
                }
            }
            let _ = fs::rename(&legacy_room_dir, dir.join("room-cookies.bak"));
        }
    }

    fn save_one(&self, acc: &Account) {
        let dir = accounts_dir();
        if let Err(e) = fs::create_dir_all(&dir) {
            crate::backend::log(format!("[dyhub] 创建账号目录失败: {}", e));
            return;
        }
        match serde_json::to_string_pretty(acc) {
            Ok(text) => {
                let path = dir.join(format!("{}.json", acc.id));
                let tmp = dir.join(format!("{}.json.tmp", acc.id));
                if let Err(e) = fs::write(&tmp, text) {
                    crate::backend::log(format!("[dyhub] 保存账号 {} 失败: {}", acc.id, e));
                    return;
                }
                if let Err(e) = fs::rename(&tmp, &path) {
                    let _ = fs::remove_file(&tmp);
                    crate::backend::log(format!("[dyhub] 保存账号 {} 失败: {}", acc.id, e));
                }
            }
            Err(e) => crate::backend::log(format!("[dyhub] 序列化账号失败: {}", e)),
        }
    }

    pub fn create(&mut self, name: &str) -> Account {
        let id = format!("acc_{}_{}", now_ms(), gen_suffix());
        let acc = Account {
            id: id.clone(),
            name: {
                let n = name.trim();
                if n.is_empty() { "未命名".to_string() } else { n.to_string() }
            },
            cookie: String::new(),
            cookie_expires_at: None,
            created_at: now_ms(),
        };
        self.save_one(&acc);
        self.order.push(id.clone());
        self.accounts.insert(id, acc.clone());
        acc
    }

    pub fn get(&self, id: &str) -> Option<&Account> {
        self.accounts.get(id)
    }

    pub fn delete(&mut self, id: &str) {
        self.accounts.remove(id);
        self.order.retain(|x| x != id);
        let _ = fs::remove_file(accounts_dir().join(format!("{}.json", id)));
    }

    pub fn list(&self) -> Vec<Account> {
        self.order
            .iter()
            .filter_map(|id| self.accounts.get(id).cloned())
            .collect()
    }

    pub fn default_account_id(&self) -> Option<String> {
        if let Some(acc) = self.list().iter().find(|a| a.name == "默认") {
            return Some(acc.id.clone());
        }
        self.list().first().map(|a| a.id.clone())
    }

    pub fn set_cookie(&mut self, id: &str, cookie: &str, expires_at: Option<i64>) {
        let (_, parsed_exp) = parse_cookie_str(cookie);
        let Some(acc) = self.accounts.get_mut(id) else {
            return;
        };
        acc.cookie = cookie.to_string();
        acc.cookie_expires_at = expires_at.or(parsed_exp);
        let cloned = acc.clone();
        self.save_one(&cloned);
    }

    pub fn clear_cookie(&mut self, id: &str) {
        let Some(acc) = self.accounts.get_mut(id) else {
            return;
        };
        acc.cookie.clear();
        acc.cookie_expires_at = None;
        let cloned = acc.clone();
        self.save_one(&cloned);
    }

    pub fn cookie_str(&self, id: &str) -> String {
        self.accounts
            .get(id)
            .map(|a| a.cookie.clone())
            .unwrap_or_default()
    }

    pub fn status(&self, id: &str) -> AccountStatus {
        let Some(acc) = self.accounts.get(id) else {
            return AccountStatus {
                id: id.to_string(),
                name: String::new(),
                has_cookie: false,
                has_login: false,
                keys: Vec::new(),
                cookie_expires_at: None,
                created_at: 0,
            };
        };
        let parsed = cookie_map(&acc.cookie);
        let has_login = LOGIN_KEYS.iter().any(|k| parsed.contains_key(*k));
        let mut keys: Vec<String> = parsed.keys().cloned().collect();
        keys.sort();
        AccountStatus {
            id: acc.id.clone(),
            name: acc.name.clone(),
            has_cookie: !parsed.is_empty(),
            has_login,
            keys,
            cookie_expires_at: acc.cookie_expires_at,
            created_at: acc.created_at,
        }
    }

    pub fn list_statuses(&self) -> Vec<AccountStatus> {
        self.list().iter().map(|a| self.status(&a.id)).collect()
    }
}

pub fn load_rooms() -> Vec<RoomRecord> {
    let path = rooms_file();
    let Ok(raw) = fs::read_to_string(path) else {
        return Vec::new();
    };
    let Ok(value) = serde_json::from_str::<serde_json::Value>(&raw) else {
        return Vec::new();
    };
    let Some(rooms) = value.get("rooms").and_then(|r| r.as_array()) else {
        return Vec::new();
    };
    rooms
        .iter()
        .filter_map(|r| serde_json::from_value::<RoomRecord>(r.clone()).ok())
        .filter(|r| !r.room_id.is_empty())
        .collect()
}

pub fn save_rooms(rooms: &[RoomRecord]) {
    let path = rooms_file();
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    let value = serde_json::json!({ "version": 1, "rooms": rooms });
    let tmp = path.with_extension("json.tmp");
    match serde_json::to_string_pretty(&value) {
        Ok(text) => {
            if fs::write(&tmp, text).is_ok() {
                let _ = fs::rename(&tmp, &path);
            }
        }
        Err(e) => crate::backend::log(format!("[dyhub] 房间列表序列化失败: {}", e)),
    }
}

#[allow(dead_code)]
pub fn meta_or_default(meta: Option<&RoomMeta>) -> RoomMeta {
    meta.cloned().unwrap_or_else(|| RoomMeta {
        nickname: String::new(),
        uid: String::new(),
        sec_uid: String::new(),
        avatar: String::new(),
        title: String::new(),
    })
}

#[allow(dead_code)]
pub fn ensure_data_dirs() -> std::io::Result<()> {
    fs::create_dir_all(accounts_dir())?;
    Ok(())
}

#[allow(dead_code)]
pub fn path_display(p: &Path) -> String {
    p.display().to_string()
}
