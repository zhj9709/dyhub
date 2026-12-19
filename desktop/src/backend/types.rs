//! 统一事件协议与共享数据类型（Rust 版，JSON 形状与 Node 版保持一致）

use serde::{Deserialize, Serialize};
use serde_json::Value;

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub enum DanmakuEventType {
    #[serde(rename = "chat")]
    Chat,
    #[serde(rename = "gift")]
    Gift,
    #[serde(rename = "member")]
    Member,
    #[serde(rename = "like")]
    Like,
    #[serde(rename = "follow")]
    Follow,
    #[serde(rename = "room")]
    Room,
    #[serde(rename = "roomStatus")]
    RoomStatus,
    #[serde(rename = "unknown")]
    Unknown,
}

impl DanmakuEventType {
    pub const ALL: [DanmakuEventType; 8] = [
        Self::Chat,
        Self::Gift,
        Self::Member,
        Self::Follow,
        Self::Like,
        Self::Room,
        Self::RoomStatus,
        Self::Unknown,
    ];

    pub fn as_str(self) -> &'static str {
        match self {
            Self::Chat => "chat",
            Self::Gift => "gift",
            Self::Member => "member",
            Self::Like => "like",
            Self::Follow => "follow",
            Self::Room => "room",
            Self::RoomStatus => "roomStatus",
            Self::Unknown => "unknown",
        }
    }

    pub fn label(self) -> &'static str {
        match self {
            Self::Chat => "弹幕",
            Self::Gift => "礼物",
            Self::Member => "进场",
            Self::Like => "点赞",
            Self::Follow => "关注",
            Self::Room => "统计",
            Self::RoomStatus => "状态",
            Self::Unknown => "其他",
        }
    }

    pub fn parse(raw: &str) -> Option<Self> {
        Some(match raw {
            "chat" => Self::Chat,
            "gift" => Self::Gift,
            "member" => Self::Member,
            "like" => Self::Like,
            "follow" => Self::Follow,
            "room" => Self::Room,
            "roomStatus" => Self::RoomStatus,
            "unknown" => Self::Unknown,
            _ => return None,
        })
    }
}

impl std::fmt::Display for DanmakuEventType {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.as_str())
    }
}

#[derive(Clone, Debug, Serialize, Deserialize, Default)]
pub struct DanmakuFansClub {
    pub name: String,
    pub level: i32,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub status: Option<i32>,
    #[serde(rename = "anchorId", skip_serializing_if = "Option::is_none")]
    pub anchor_id: Option<String>,
}

#[derive(Clone, Debug, Serialize, Deserialize, Default)]
pub struct DanmakuUser {
    pub id: String,
    pub nickname: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub avatar: Option<String>,
    #[serde(rename = "secUid", skip_serializing_if = "Option::is_none")]
    pub sec_uid: Option<String>,
    #[serde(rename = "payLevel", skip_serializing_if = "Option::is_none")]
    pub pay_level: Option<i64>,
    #[serde(rename = "fansClub", skip_serializing_if = "Option::is_none")]
    pub fans_club: Option<DanmakuFansClub>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub badges: Option<Vec<String>>,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct DanmakuEvent {
    pub id: String,
    #[serde(rename = "roomId")]
    pub room_id: String,
    pub platform: String,
    #[serde(rename = "type")]
    pub kind: DanmakuEventType,
    pub ts: i64,
    #[serde(rename = "receivedAt")]
    pub received_at: i64,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub user: Option<DanmakuUser>,
    #[serde(rename = "rawMethod", skip_serializing_if = "Option::is_none")]
    pub raw_method: Option<String>,
    pub data: Value,
}

impl DanmakuEvent {
    pub fn diamond_count(&self) -> u64 {
        self.data
            .get("diamondCount")
            .and_then(|v| v.as_u64())
            .unwrap_or(0)
    }
}

#[derive(Clone, Debug, Default, Serialize, Deserialize)]
pub struct EventFilter {
    #[serde(rename = "roomId", skip_serializing_if = "Option::is_none")]
    pub room_id: Option<String>,
    #[serde(rename = "type", skip_serializing_if = "Option::is_none")]
    pub types: Option<Vec<DanmakuEventType>>,
    #[serde(rename = "minPayLevel", skip_serializing_if = "Option::is_none")]
    pub min_pay_level: Option<u64>,
    #[serde(rename = "minFansLevel", skip_serializing_if = "Option::is_none")]
    pub min_fans_level: Option<u64>,
    #[serde(rename = "minGiftDiamond", skip_serializing_if = "Option::is_none")]
    pub min_gift_diamond: Option<u64>,
    #[serde(rename = "excludeHiddenLevel", default)]
    pub exclude_hidden_level: bool,
}

impl EventFilter {
    pub fn matches(&self, ev: &DanmakuEvent) -> bool {
        if let Some(room_id) = &self.room_id {
            if !room_id.is_empty() && room_id != &ev.room_id {
                return false;
            }
        }
        if let Some(types) = &self.types {
            if !types.is_empty() && !types.contains(&ev.kind) {
                return false;
            }
        }
        if let Some(user) = &ev.user {
            let pay_level = user.pay_level.unwrap_or(0).max(0) as u64;
            if let Some(min) = self.min_pay_level.filter(|v| *v > 0) {
                if pay_level == 0 {
                    if self.exclude_hidden_level {
                        return false;
                    }
                } else if pay_level < min {
                    return false;
                }
            }
            let fans_level = user
                .fans_club
                .as_ref()
                .map(|f| f.level.max(0) as u64)
                .unwrap_or(0);
            if let Some(min) = self.min_fans_level.filter(|v| *v > 0) {
                if fans_level > 0 && fans_level < min {
                    return false;
                }
            }
        }
        if ev.kind == DanmakuEventType::Gift {
            if let Some(min) = self.min_gift_diamond.filter(|v| *v > 0) {
                if ev.diamond_count() < min {
                    return false;
                }
            }
        }
        true
    }
}

/// 解析门槛数值：非数字 / ≤0 / 空值一律视为未设置
pub fn parse_threshold(raw: Option<&str>) -> Option<u64> {
    let s = raw?.trim();
    if s.is_empty() {
        return None;
    }
    let n: f64 = s.parse().ok()?;
    if !n.is_finite() || n <= 0.0 {
        return None;
    }
    Some(n.floor() as u64)
}

pub fn parse_threshold_value(raw: Option<&Value>) -> Option<u64> {
    match raw {
        None | Some(Value::Null) => None,
        Some(Value::Number(n)) => {
            let v = n.as_f64()?;
            if v.is_finite() && v > 0.0 {
                Some(v.floor() as u64)
            } else {
                None
            }
        }
        Some(Value::String(s)) => parse_threshold(Some(s)),
        _ => None,
    }
}

pub fn parse_flag(raw: Option<&str>) -> bool {
    matches!(
        raw.unwrap_or("").trim().to_ascii_lowercase().as_str(),
        "1" | "true" | "yes"
    )
}

pub fn parse_flag_value(raw: Option<&Value>) -> bool {
    match raw {
        Some(Value::Bool(b)) => *b,
        Some(Value::String(s)) => parse_flag(Some(s)),
        Some(Value::Number(n)) => n.as_i64().unwrap_or(0) != 0,
        _ => false,
    }
}

/// 房间号归一化：全角数字转半角、从直播间 URL 提取尾号、其余只保留数字
pub fn normalize_room_id_input(raw: &str) -> String {
    let mut s = String::with_capacity(raw.len());
    for c in raw.chars() {
        let code = c as u32;
        if (0xFF10..=0xFF19).contains(&code) {
            s.push(char::from_u32(code - 0xFEE0).unwrap_or(c));
        } else {
            s.push(c);
        }
    }
    if let Some(caps) = regex::Regex::new(r"live\.douyin\.com/(\d+)")
        .ok()
        .and_then(|re| re.captures(&s))
    {
        if let Some(m) = caps.get(1) {
            return m.as_str().to_string();
        }
    }
    s.chars().filter(|c| c.is_ascii_digit()).collect()
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct RoomMeta {
    pub nickname: String,
    pub uid: String,
    #[serde(rename = "secUid")]
    pub sec_uid: String,
    pub avatar: String,
    pub title: String,
}

#[derive(Clone, Debug, Serialize, Deserialize, Default)]
pub struct RoomStats {
    #[serde(rename = "wsCount")]
    pub ws_count: u64,
    #[serde(rename = "frameCount")]
    pub frame_count: u64,
    #[serde(rename = "msgCount")]
    pub msg_count: u64,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct ConnectProgress {
    pub step: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub detail: Option<String>,
    pub ts: i64,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct RoomInfo {
    #[serde(rename = "roomId")]
    pub room_id: String,
    pub status: String,
    #[serde(rename = "startedAt")]
    pub started_at: i64,
    pub stats: RoomStats,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub meta: Option<RoomMeta>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub progress: Option<ConnectProgress>,
    #[serde(rename = "accountId", skip_serializing_if = "Option::is_none")]
    pub account_id: Option<String>,
}

fn de_opt_i64_flexible<'de, D>(deserializer: D) -> Result<Option<i64>, D::Error>
where
    D: serde::Deserializer<'de>,
{
    let value = Option::<Value>::deserialize(deserializer)?;
    Ok(match value {
        Some(Value::Number(n)) => n
            .as_i64()
            .or_else(|| n.as_f64().map(|f| f as i64)),
        Some(Value::String(s)) => s.trim().parse::<i64>().ok().or_else(|| {
            s.trim()
                .parse::<f64>()
                .ok()
                .filter(|f| f.is_finite())
                .map(|f| f as i64)
        }),
        _ => None,
    })
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct Account {
    pub id: String,
    pub name: String,
    pub cookie: String,
    #[serde(rename = "cookieExpiresAt", deserialize_with = "de_opt_i64_flexible", default)]
    pub cookie_expires_at: Option<i64>,
    #[serde(rename = "createdAt", default)]
    pub created_at: i64,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct AccountStatus {
    pub id: String,
    pub name: String,
    #[serde(rename = "hasCookie")]
    pub has_cookie: bool,
    #[serde(rename = "hasLogin")]
    pub has_login: bool,
    pub keys: Vec<String>,
    #[serde(rename = "cookieExpiresAt")]
    pub cookie_expires_at: Option<i64>,
    #[serde(rename = "createdAt")]
    pub created_at: i64,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct RoomRecord {
    #[serde(rename = "roomId")]
    pub room_id: String,
    #[serde(rename = "accountId", skip_serializing_if = "Option::is_none")]
    pub account_id: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub meta: Option<RoomMeta>,
    #[serde(rename = "updatedAt")]
    pub updated_at: i64,
}

#[derive(Clone, Debug, Serialize, Deserialize, Default)]
pub struct WebhookTarget {
    pub id: String,
    #[serde(rename = "roomId")]
    pub room_id: String,
    pub url: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub secret: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub types: Option<Vec<String>>,
    #[serde(rename = "minPayLevel", skip_serializing_if = "Option::is_none")]
    pub min_pay_level: Option<u64>,
    #[serde(rename = "minFansLevel", skip_serializing_if = "Option::is_none")]
    pub min_fans_level: Option<u64>,
    #[serde(rename = "minGiftDiamond", skip_serializing_if = "Option::is_none")]
    pub min_gift_diamond: Option<u64>,
    #[serde(rename = "excludeHiddenLevel", default)]
    pub exclude_hidden_level: bool,
}

impl WebhookTarget {
    pub fn filter(&self) -> EventFilter {
        EventFilter {
            room_id: if self.room_id == "*" || self.room_id.is_empty() {
                None
            } else {
                Some(self.room_id.clone())
            },
            types: self.types.as_ref().map(|ts| {
                ts.iter()
                    .filter_map(|t| DanmakuEventType::parse(t))
                    .collect()
            }),
            min_pay_level: self.min_pay_level,
            min_fans_level: self.min_fans_level,
            min_gift_diamond: self.min_gift_diamond,
            exclude_hidden_level: self.exclude_hidden_level,
        }
    }
}

pub fn now_ms() -> i64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0)
}

pub fn gen_suffix() -> String {
    use rand::Rng;
    let mut rng = rand::rng();
    (0..6)
        .map(|_| {
            const CHARS: &[u8] = b"abcdefghijklmnopqrstuvwxyz0123456789";
            CHARS[rng.random_range(0..CHARS.len())] as char
        })
        .collect()
}
