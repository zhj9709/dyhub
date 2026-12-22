//! 事件标准化器 —— 抖音私有协议 → 统一 DanmakuEvent

use serde_json::{json, Value};

use super::proto::{
    decode_message_body, Common, DecodedBody, EmojiChatMessage, GiftMessage, Image, RawProtoMessage,
    Text, User,
};
use super::types::{
    gen_suffix, now_ms, DanmakuEvent, DanmakuEventType, DanmakuFansClub, DanmakuUser, RoomMeta,
};

const SUBSCRIBE_BADGE: i32 = 59;

fn first_url(urls: &[String]) -> Option<String> {
    urls.iter()
        .find(|u| u.starts_with("http"))
        .cloned()
}

fn extract_avatar(u: &User) -> Option<String> {
    for img in [&u.avatar_thumb, &u.avatar_medium, &u.avatar_large] {
        if let Some(img) = img {
            if let Some(url) = img.url_list.first() {
                if url.starts_with("http") {
                    return Some(url.clone());
                }
            }
        }
    }
    None
}

fn to_fans_club(u: &User) -> Option<DanmakuFansClub> {
    let d = u.fans_club.as_ref()?.data.as_ref()?;
    if d.club_name.is_empty() && d.level == 0 {
        return None;
    }
    Some(DanmakuFansClub {
        name: d.club_name.clone(),
        level: d.level,
        status: if d.user_fans_club_status != 0 {
            Some(d.user_fans_club_status)
        } else {
            None
        },
        anchor_id: if d.anchor_id != 0 {
            Some(d.anchor_id.to_string())
        } else {
            None
        },
    })
}

fn to_badges(images: &[Image]) -> Option<Vec<String>> {
    let mut badges: Vec<String> = Vec::new();
    for image in images {
        let url = first_url(&image.url_list).unwrap_or_else(|| image.uri.clone());
        if image.image_type == SUBSCRIBE_BADGE || url.contains("/subscribe_") {
            badges.push(if url.contains("yearly") {
                "V年".to_string()
            } else {
                "V".to_string()
            });
            continue;
        }
        let text = image
            .content
            .as_ref()
            .map(|c| c.alternative_text.trim().to_string())
            .unwrap_or_default();
        if !text.is_empty() && text != "勋章" {
            badges.push(text);
        }
    }
    let mut unique: Vec<String> = Vec::new();
    for b in badges {
        if !unique.contains(&b) {
            unique.push(b);
        }
    }
    if unique.is_empty() { None } else { Some(unique) }
}

fn to_user(user: Option<&User>) -> Option<DanmakuUser> {
    let u = user?;
    let id = if !u.id_str.is_empty() {
        u.id_str.clone()
    } else if u.id != 0 {
        u.id.to_string()
    } else {
        return None;
    };
    let badge_list = if !u.new_badge_image_list.is_empty() {
        &u.new_badge_image_list
    } else {
        &u.badge_image_list
    };
    Some(DanmakuUser {
        id,
        nickname: u.nick_name.clone(),
        avatar: extract_avatar(u),
        sec_uid: if u.sec_uid.is_empty() {
            None
        } else {
            Some(u.sec_uid.clone())
        },
        pay_level: u.pay_grade.as_ref().map(|p| p.level),
        fans_club: to_fans_club(u),
        badges: to_badges(badge_list),
    })
}

/// 富文本分段 → JSON 数组（emote / mention / text）
fn to_parts(text: Option<&Text>) -> Option<Vec<Value>> {
    let text = text?;
    let mut parts = Vec::new();
    for piece in &text.pieces {
        if let Some(image) = piece.image_value.as_ref().and_then(|v| v.image.as_ref()) {
            if let Some(url) = first_url(&image.url_list) {
                let name = image
                    .content
                    .as_ref()
                    .map(|c| {
                        if !c.name.is_empty() {
                            c.name.clone()
                        } else {
                            c.alternative_text.clone()
                        }
                    })
                    .filter(|s| !s.is_empty());
                let mut obj = serde_json::Map::new();
                obj.insert("type".into(), Value::String("emote".into()));
                obj.insert("url".into(), Value::String(url));
                if let Some(name) = name {
                    obj.insert("name".into(), Value::String(name));
                }
                if image.width > 0 {
                    obj.insert("width".into(), json!(image.width));
                }
                if image.height > 0 {
                    obj.insert("height".into(), json!(image.height));
                }
                parts.push(Value::Object(obj));
                continue;
            }
        }
        if let Some(user) = piece.user_value.as_ref().and_then(|v| v.user.as_ref()) {
            let uid = if !user.id_str.is_empty() {
                Some(user.id_str.clone())
            } else if user.id != 0 {
                Some(user.id.to_string())
            } else {
                None
            };
            let mut obj = serde_json::Map::new();
            obj.insert("type".into(), Value::String("mention".into()));
            obj.insert("text".into(), Value::String(format!("@{}", user.nick_name)));
            if let Some(uid) = uid {
                obj.insert("userId".into(), Value::String(uid));
            }
            parts.push(Value::Object(obj));
            continue;
        }
        if !piece.string_value.is_empty() {
            parts.push(json!({ "type": "text", "text": piece.string_value }));
        }
    }
    if parts.is_empty() { None } else { Some(parts) }
}

fn create_time(common: Option<&Common>) -> i64 {
    let t = common.map(|c| c.create_time).unwrap_or(0) as i64;
    if t <= 0 {
        now_ms()
    } else if t < 1_000_000_000_000 {
        t * 1000
    } else {
        t
    }
}

fn variant_common(body: &DecodedBody) -> Option<&Common> {
    match body {
        DecodedBody::Chat(m) => m.common.as_ref(),
        DecodedBody::ScreenChat(m) => m.common.as_ref(),
        DecodedBody::PrivilegeScreenChat(m) => m.common.as_ref(),
        DecodedBody::EmojiChat(m) => m.common.as_ref(),
        DecodedBody::Gift(m) => m.common.as_ref(),
        DecodedBody::Member(m) => m.common.as_ref(),
        DecodedBody::Like(m) => m.common.as_ref(),
        DecodedBody::Social(m) => m.common.as_ref(),
        DecodedBody::RoomUserSeq(m) => m.common.as_ref(),
    }
}

fn variant_user(body: &DecodedBody) -> Option<&User> {
    match body {
        DecodedBody::Chat(m) => m.user.as_ref(),
        DecodedBody::ScreenChat(m) => m.user.as_ref(),
        DecodedBody::PrivilegeScreenChat(m) => m.user.as_ref(),
        DecodedBody::EmojiChat(m) => m.user.as_ref(),
        DecodedBody::Gift(m) => m.user.as_ref(),
        DecodedBody::Member(m) => m.user.as_ref(),
        DecodedBody::Like(m) => m.user.as_ref(),
        DecodedBody::Social(m) => m.user.as_ref(),
        DecodedBody::RoomUserSeq(_) => None,
    }
}

fn chat_data(m: &EmojiChatMessage) -> (String, Option<Vec<Value>>) {
    let parts = to_parts(m.emoji_content.as_ref());
    let name = parts
        .as_ref()
        .and_then(|p| {
            p.iter().find_map(|part| {
                if part.get("type").and_then(|v| v.as_str()) == Some("emote") {
                    part.get("name").and_then(|v| v.as_str()).map(String::from)
                } else {
                    None
                }
            })
        })
        .unwrap_or_default();
    let content = if !m.default_content.is_empty() {
        m.default_content.clone()
    } else {
        name
    };
    (content, parts)
}

fn gift_parts(m: &GiftMessage) -> (String, String, Option<String>, i64, bool) {
    let gift = m.gift.as_ref();
    let gift_id = if m.gift_id != 0 {
        m.gift_id.to_string()
    } else {
        gift.map(|g| g.id).unwrap_or(0).to_string()
    };
    let gift_name = gift.map(|g| g.name.clone()).unwrap_or_default();
    let icon_urls = gift.and_then(|g| {
        g.icon
            .as_ref()
            .and_then(|i| {
                if i.url_list.is_empty() {
                    None
                } else {
                    Some(&i.url_list)
                }
            })
            .or_else(|| g.image.as_ref().map(|i| &i.url_list))
    });
    let gift_icon = icon_urls
        .and_then(|urls| urls.first())
        .filter(|u| u.starts_with("http"))
        .cloned();
    let diamond = gift.map(|g| g.diamond_count).unwrap_or(0);
    let combo = gift.map(|g| g.combo).unwrap_or(false);
    (gift_id, gift_name, gift_icon, diamond as i64, combo)
}

/// 把一条抖音原始消息标准化为统一事件；无法识别返回 unknown，解码失败返回 None
pub fn normalize(msg: &RawProtoMessage, room_id: &str) -> Option<DanmakuEvent> {
    let now = now_ms();
    let Some(decoded) = decode_message_body(msg) else {
        let id = if !msg.msg_id.is_empty() {
            msg.msg_id.clone()
        } else {
            format!("{}:{}:{}", room_id, now, gen_suffix())
        };
        return Some(DanmakuEvent {
            id,
            room_id: room_id.to_string(),
            platform: "douyin".to_string(),
            kind: DanmakuEventType::Unknown,
            ts: now,
            received_at: now,
            user: None,
            raw_method: Some(msg.method.clone()),
            data: json!({ "method": msg.method }),
        });
    };

    let base_id = if !msg.msg_id.is_empty() {
        msg.msg_id.clone()
    } else if !decoded.msg_id.is_empty() {
        decoded.msg_id.clone()
    } else {
        format!("{}:{}:{}", room_id, now, gen_suffix())
    };
    let ts = create_time(variant_common(&decoded.body));
    let user = to_user(variant_user(&decoded.body));

    let (kind, data) = match &decoded.body {
        DecodedBody::Chat(m) => {
            let parts = to_parts(m.rtf_content_v2.as_ref()).or_else(|| to_parts(m.rtf_content.as_ref()));
            let mut obj = serde_json::Map::new();
            obj.insert("content".into(), Value::String(m.content.clone()));
            if let Some(parts) = parts {
                obj.insert("parts".into(), Value::Array(parts));
            }
            (DanmakuEventType::Chat, Value::Object(obj))
        }
        DecodedBody::ScreenChat(m) => {
            let parts = to_parts(m.rtf_content_v2.as_ref()).or_else(|| to_parts(m.rtf_content.as_ref()));
            let mut obj = serde_json::Map::new();
            obj.insert("content".into(), Value::String(m.content.clone()));
            if let Some(parts) = parts {
                obj.insert("parts".into(), Value::Array(parts));
            }
            obj.insert("screenChat".into(), Value::Bool(true));
            if m.screen_chat_type != 0 {
                obj.insert("screenChatType".into(), json!(m.screen_chat_type));
            }
            if m.priority != 0 {
                obj.insert("priority".into(), json!(m.priority));
            }
            (DanmakuEventType::Chat, Value::Object(obj))
        }
        DecodedBody::PrivilegeScreenChat(m) => {
            let parts = to_parts(m.rtf_content_v2.as_ref()).or_else(|| to_parts(m.rtf_content.as_ref()));
            let mut obj = serde_json::Map::new();
            obj.insert("content".into(), Value::String(m.content.clone()));
            if let Some(parts) = parts {
                obj.insert("parts".into(), Value::Array(parts));
            }
            obj.insert("screenChat".into(), Value::Bool(true));
            obj.insert("privilege".into(), Value::Bool(true));
            if m.style != 0 {
                obj.insert("style".into(), json!(m.style));
            }
            (DanmakuEventType::Chat, Value::Object(obj))
        }
        DecodedBody::EmojiChat(m) => {
            let (content, parts) = chat_data(m);
            let mut obj = serde_json::Map::new();
            obj.insert("content".into(), Value::String(content));
            if let Some(parts) = parts {
                obj.insert("parts".into(), Value::Array(parts));
            }
            obj.insert("sticker".into(), Value::Bool(true));
            if m.emoji_id != 0 {
                obj.insert("emojiId".into(), Value::String(m.emoji_id.to_string()));
            }
            (DanmakuEventType::Chat, Value::Object(obj))
        }
        DecodedBody::Gift(m) => {
            let (gift_id, gift_name, gift_icon, diamond_count, combo) = gift_parts(m);
            let mut obj = serde_json::Map::new();
            obj.insert("giftId".into(), Value::String(gift_id));
            obj.insert("giftName".into(), Value::String(gift_name));
            if let Some(icon) = gift_icon {
                obj.insert("giftIcon".into(), Value::String(icon));
            }
            obj.insert("diamondCount".into(), json!(diamond_count));
            obj.insert("repeatCount".into(), json!(m.repeat_count));
            obj.insert("comboCount".into(), json!(m.combo_count));
            obj.insert("groupCount".into(), json!(m.group_count));
            obj.insert("repeatEnd".into(), Value::Bool(m.repeat_end != 0));
            if m.group_id != 0 {
                obj.insert("groupId".into(), Value::String(m.group_id.to_string()));
            }
            obj.insert("combo".into(), Value::Bool(combo));
            obj.insert("sendType".into(), json!(m.send_type));
            if !m.trace_id.is_empty() {
                obj.insert("traceId".into(), Value::String(m.trace_id.clone()));
            }
            (DanmakuEventType::Gift, Value::Object(obj))
        }
        DecodedBody::Member(m) => (
            DanmakuEventType::Member,
            json!({ "memberCount": m.member_count }),
        ),
        DecodedBody::Like(m) => (
            DanmakuEventType::Like,
            json!({ "count": m.count, "total": m.total }),
        ),
        DecodedBody::Social(m) => (
            DanmakuEventType::Follow,
            json!({ "action": m.action }),
        ),
        DecodedBody::RoomUserSeq(m) => (
            DanmakuEventType::Room,
            json!({
                "total": m.total,
                "popularity": m.popularity,
                "totalUser": m.total_user,
            }),
        ),
    };

    Some(DanmakuEvent {
        id: base_id,
        room_id: room_id.to_string(),
        platform: "douyin".to_string(),
        kind,
        ts,
        received_at: now,
        user,
        raw_method: Some(decoded.method),
        data,
    })
}

/// 生成 roomStatus 变更事件（不经去重）
pub fn make_room_status_event(room_id: &str, status: &str, error: Option<&str>) -> DanmakuEvent {
    let now = now_ms();
    let mut data = serde_json::Map::new();
    data.insert("status".into(), Value::String(status.to_string()));
    if let Some(err) = error {
        data.insert("message".into(), Value::String(err.to_string()));
    }
    DanmakuEvent {
        id: format!("rs_{}_{}_{}", room_id, now, gen_suffix()),
        room_id: room_id.to_string(),
        platform: "douyin".to_string(),
        kind: DanmakuEventType::RoomStatus,
        ts: now,
        received_at: now,
        user: None,
        raw_method: None,
        data: Value::Object(data),
    }
}

/// 房间事件文本摘要（给 UI 渲染用，不参与协议序列化）
pub fn summarize_event(ev: &DanmakuEvent) -> String {
    let user = ev
        .user
        .as_ref()
        .map(|u| u.nickname.clone())
        .unwrap_or_default();
    match ev.kind {
        DanmakuEventType::Chat => {
            let content = ev
                .data
                .get("content")
                .and_then(|v| v.as_str())
                .unwrap_or("");
            let text = if content.is_empty() {
                ev.data
                    .get("parts")
                    .and_then(|v| v.as_array())
                    .map(|parts| {
                        parts
                            .iter()
                            .filter_map(|p| {
                                if p.get("type").and_then(|t| t.as_str()) == Some("text") {
                                    p.get("text").and_then(|t| t.as_str())
                                } else {
                                    Some("[表情]")
                                }
                            })
                            .collect::<Vec<_>>()
                            .join("")
                    })
                    .unwrap_or_default()
            } else {
                content.to_string()
            };
            format!("{}: {}", user, text)
        }
        DanmakuEventType::Gift => {
            let name = ev
                .data
                .get("giftName")
                .and_then(|v| v.as_str())
                .unwrap_or("礼物");
            let count = ev
                .data
                .get("repeatCount")
                .or_else(|| ev.data.get("groupCount"))
                .and_then(|v| v.as_i64())
                .unwrap_or(1);
            let diamond = ev.diamond_count();
            if count > 1 {
                format!("{} 送出 {} x{}（{} 钻）", user, name, count, diamond)
            } else {
                format!("{} 送出 {}（{} 钻）", user, name, diamond)
            }
        }
        DanmakuEventType::Member => format!("{} 进入直播间", user),
        DanmakuEventType::Follow => format!("{} 关注了主播", user),
        DanmakuEventType::Like => {
            let count = ev.data.get("count").and_then(|v| v.as_i64()).unwrap_or(0);
            format!("{} 点赞 x{}", user, count)
        }
        DanmakuEventType::Room => {
            let total = ev
                .data
                .get("total")
                .and_then(|v| v.as_i64())
                .unwrap_or(0);
            format!("在线人数 {}", total)
        }
        DanmakuEventType::RoomStatus => {
            let status = ev
                .data
                .get("status")
                .and_then(|v| v.as_str())
                .unwrap_or("");
            let msg = ev
                .data
                .get("message")
                .and_then(|v| v.as_str())
                .unwrap_or("");
            if msg.is_empty() {
                format!("房间状态: {}", status)
            } else {
                format!("房间状态: {} - {}", status, msg)
            }
        }
        DanmakuEventType::Unknown => {
            let method = ev
                .data
                .get("method")
                .and_then(|v| v.as_str())
                .unwrap_or("unknown");
            format!("未识别消息: {}", method)
        }
    }
}

/// 从直播间 HTML 解析主播信息
pub fn parse_room_meta(html: &str) -> Option<RoomMeta> {
    let clean = html
        .replace("&quot;", "\"")
        .replace("&amp;", "&")
        .replace("&lt;", "<")
        .replace("&gt;", ">");
    let capture = |pattern: &str| -> String {
        regex::Regex::new(pattern)
            .ok()
            .and_then(|re| re.captures(&clean))
            .and_then(|c| c.get(1))
            .map(|m| m.as_str().to_string())
            .unwrap_or_default()
    };
    let nickname = capture(r#""nickname":"([^"]{1,80})""#);
    let avatar = capture(r#""avatar":"(https:[^"]+?)""#);
    let title = capture(r#""title":"([^"]{1,200})""#);
    let unescaped = clean.replace("\\\"", "\"");
    let anchor = regex::Regex::new(r#""anchor":\{[^{}]{0,600}"#)
        .ok()
        .and_then(|re| re.find(&unescaped))
        .map(|m| m.as_str().to_string())
        .unwrap_or_default();
    let uid = regex::Regex::new(r#""id_str":"(\d+)""#)
        .ok()
        .and_then(|re| re.captures(&anchor))
        .and_then(|c| c.get(1))
        .map(|m| m.as_str().to_string())
        .unwrap_or_default();
    let sec_uid = regex::Regex::new(r#""sec_uid":"([^"]+)""#)
        .ok()
        .and_then(|re| re.captures(&anchor))
        .and_then(|c| c.get(1))
        .map(|m| m.as_str().to_string())
        .unwrap_or_default();
    if nickname.is_empty() && title.is_empty() && uid.is_empty() {
        return None;
    }
    Some(RoomMeta {
        nickname,
        uid,
        sec_uid,
        avatar,
        title,
    })
}

/// 从直播间 HTML 解析开播状态（2 = 直播中，4 = 已结束）
pub fn parse_room_status(html: &str) -> Option<i64> {
    let clean = html.replace("\\\"", "\"").replace("&quot;", "\"");
    let re1 = regex::Regex::new(
        r#""roomStore":\{"roomInfo":\{"room":\{"id_str":"[^"]*","status":(\d+)"#,
    )
    .ok()?;
    if let Some(c) = re1.captures(&clean) {
        return c.get(1).and_then(|m| m.as_str().parse().ok());
    }
    let re2 = regex::Regex::new(r#""room":\{"id_str":"[^"]*","status":(\d+)"#).ok()?;
    re2.captures(&clean)
        .and_then(|c| c.get(1))
        .and_then(|m| m.as_str().parse().ok())
}
