//! 抖音直播 protobuf 解码器（prost 手写 schema，与 Node 版字段号一致）
//!
//! 帧结构：PushFrame → gzip(payload) → Response → Message[] → 具体消息体

use std::collections::HashMap;
use std::io::Read;

use prost::Message as _;

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct PushFrame {
    #[prost(uint64, tag = "1")]
    pub seq_id: u64,
    #[prost(uint64, tag = "2")]
    pub log_id: u64,
    #[prost(uint64, tag = "3")]
    pub service: u64,
    #[prost(uint64, tag = "4")]
    pub method: u64,
    #[prost(message, repeated, tag = "5")]
    pub headers_list: Vec<HeadersList>,
    #[prost(string, tag = "6")]
    pub payload_encoding: String,
    #[prost(string, tag = "7")]
    pub payload_type: String,
    #[prost(bytes = "vec", tag = "8")]
    pub payload: Vec<u8>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct HeadersList {
    #[prost(string, tag = "1")]
    pub key: String,
    #[prost(string, tag = "2")]
    pub value: String,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct Response {
    #[prost(message, repeated, tag = "1")]
    pub messages_list: Vec<Message>,
    #[prost(string, tag = "2")]
    pub cursor: String,
    #[prost(uint64, tag = "3")]
    pub fetch_interval: u64,
    #[prost(uint64, tag = "4")]
    pub now: u64,
    #[prost(string, tag = "5")]
    pub internal_ext: String,
    #[prost(uint32, tag = "6")]
    pub fetch_type: u32,
    #[prost(uint64, tag = "8")]
    pub heartbeat_duration: u64,
    #[prost(bool, tag = "9")]
    pub need_ack: bool,
    #[prost(string, tag = "10")]
    pub push_server: String,
    #[prost(string, tag = "11")]
    pub live_cursor: String,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct Message {
    #[prost(string, tag = "1")]
    pub method: String,
    #[prost(bytes = "vec", tag = "2")]
    pub payload: Vec<u8>,
    #[prost(int64, tag = "3")]
    pub msg_id: i64,
    #[prost(int32, tag = "4")]
    pub msg_type: i32,
}

// ---- 具体消息体 ----

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct ChatMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(message, optional, tag = "2")]
    pub user: Option<User>,
    #[prost(string, tag = "3")]
    pub content: String,
    #[prost(message, optional, tag = "40")]
    pub rtf_content: Option<Text>,
    #[prost(message, optional, tag = "41")]
    pub rtf_content_v2: Option<Text>,
}

/// 飘屏弹幕（全屏滚动特效弹幕，WebcastScreenChatMessage）
#[derive(Clone, PartialEq, ::prost::Message)]
pub struct ScreenChatMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(message, optional, tag = "2")]
    pub user: Option<User>,
    #[prost(uint64, tag = "3")]
    pub screen_chat_type: u64,
    #[prost(string, tag = "4")]
    pub content: String,
    #[prost(uint64, tag = "5")]
    pub priority: u64,
    #[prost(message, optional, tag = "30")]
    pub rtf_content: Option<Text>,
    #[prost(message, optional, tag = "32")]
    pub rtf_content_v2: Option<Text>,
}

/// 特权飘屏弹幕（WebcastPrivilegeScreenChatMessage / WebcastContentOpenPriScreenChatMessage）
#[derive(Clone, PartialEq, ::prost::Message)]
pub struct PrivilegeScreenChatMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(message, optional, tag = "2")]
    pub user: Option<User>,
    #[prost(string, tag = "3")]
    pub content: String,
    #[prost(uint64, tag = "5")]
    pub style: u64,
    #[prost(uint64, tag = "6")]
    pub activity_danmu_background: u64,
    #[prost(message, optional, tag = "7")]
    pub rtf_content: Option<Text>,
    #[prost(message, optional, tag = "8")]
    pub rtf_content_v2: Option<Text>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct EmojiChatMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(message, optional, tag = "2")]
    pub user: Option<User>,
    #[prost(int64, tag = "3")]
    pub emoji_id: i64,
    #[prost(message, optional, tag = "4")]
    pub emoji_content: Option<Text>,
    #[prost(string, tag = "5")]
    pub default_content: String,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct Text {
    #[prost(string, tag = "1")]
    pub key: String,
    #[prost(string, tag = "2")]
    pub default_pattern: String,
    #[prost(message, repeated, tag = "4")]
    pub pieces: Vec<TextPiece>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct TextPiece {
    #[prost(int32, tag = "1")]
    pub r#type: i32,
    #[prost(string, tag = "11")]
    pub string_value: String,
    #[prost(message, optional, tag = "21")]
    pub user_value: Option<TextPieceUser>,
    #[prost(message, optional, tag = "25")]
    pub image_value: Option<TextPieceImage>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct TextPieceUser {
    #[prost(message, optional, tag = "1")]
    pub user: Option<User>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct TextPieceImage {
    #[prost(message, optional, tag = "1")]
    pub image: Option<Image>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct GiftMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(int64, tag = "2")]
    pub gift_id: i64,
    #[prost(int64, tag = "4")]
    pub group_count: i64,
    #[prost(int64, tag = "5")]
    pub repeat_count: i64,
    #[prost(int64, tag = "6")]
    pub combo_count: i64,
    #[prost(message, optional, tag = "7")]
    pub user: Option<User>,
    #[prost(int32, tag = "9")]
    pub repeat_end: i32,
    #[prost(int64, tag = "11")]
    pub group_id: i64,
    #[prost(message, optional, tag = "15")]
    pub gift: Option<GiftStruct>,
    #[prost(string, tag = "16")]
    pub log_id: String,
    #[prost(int64, tag = "17")]
    pub send_type: i64,
    #[prost(int64, tag = "33")]
    pub send_time: i64,
    #[prost(string, tag = "35")]
    pub trace_id: String,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct GiftStruct {
    #[prost(message, optional, tag = "1")]
    pub image: Option<Image>,
    #[prost(string, tag = "2")]
    pub describe: String,
    #[prost(int64, tag = "5")]
    pub id: i64,
    #[prost(bool, tag = "10")]
    pub combo: bool,
    #[prost(int32, tag = "11")]
    pub r#type: i32,
    #[prost(int32, tag = "12")]
    pub diamond_count: i32,
    #[prost(string, tag = "16")]
    pub name: String,
    #[prost(message, optional, tag = "21")]
    pub icon: Option<Image>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct MemberMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(message, optional, tag = "2")]
    pub user: Option<User>,
    #[prost(int64, tag = "3")]
    pub member_count: i64,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct LikeMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(uint64, tag = "2")]
    pub count: u64,
    #[prost(uint64, tag = "3")]
    pub total: u64,
    #[prost(message, optional, tag = "5")]
    pub user: Option<User>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct SocialMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(message, optional, tag = "2")]
    pub user: Option<User>,
    #[prost(uint64, tag = "4")]
    pub action: u64,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct RoomUserSeqMessage {
    #[prost(message, optional, tag = "1")]
    pub common: Option<Common>,
    #[prost(int64, tag = "3")]
    pub total: i64,
    #[prost(int64, tag = "6")]
    pub popularity: i64,
    #[prost(int64, tag = "7")]
    pub total_user: i64,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct Common {
    #[prost(string, tag = "1")]
    pub method: String,
    #[prost(uint64, tag = "2")]
    pub msg_id: u64,
    #[prost(uint64, tag = "3")]
    pub room_id: u64,
    #[prost(uint64, tag = "4")]
    pub create_time: u64,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct User {
    #[prost(uint64, tag = "1")]
    pub id: u64,
    #[prost(uint64, tag = "2")]
    pub short_id: u64,
    #[prost(string, tag = "3")]
    pub nick_name: String,
    #[prost(uint32, tag = "4")]
    pub gender: u32,
    #[prost(string, tag = "5")]
    pub signature: String,
    #[prost(uint32, tag = "6")]
    pub level: u32,
    #[prost(uint64, tag = "7")]
    pub birthday: u64,
    #[prost(string, tag = "8")]
    pub telephone: String,
    #[prost(message, optional, tag = "9")]
    pub avatar_thumb: Option<Image>,
    #[prost(message, optional, tag = "10")]
    pub avatar_medium: Option<Image>,
    #[prost(message, optional, tag = "11")]
    pub avatar_large: Option<Image>,
    #[prost(message, repeated, tag = "21")]
    pub badge_image_list: Vec<Image>,
    #[prost(message, optional, tag = "23")]
    pub pay_grade: Option<PayGrade>,
    #[prost(message, optional, tag = "24")]
    pub fans_club: Option<FansClub>,
    #[prost(message, repeated, tag = "61")]
    pub new_badge_image_list: Vec<Image>,
    #[prost(string, tag = "46")]
    pub sec_uid: String,
    #[prost(string, tag = "1029")]
    pub id_str: String,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct Image {
    #[prost(string, repeated, tag = "1")]
    pub url_list: Vec<String>,
    #[prost(string, tag = "2")]
    pub uri: String,
    #[prost(int64, tag = "3")]
    pub height: i64,
    #[prost(int64, tag = "4")]
    pub width: i64,
    #[prost(int32, tag = "6")]
    pub image_type: i32,
    #[prost(message, optional, tag = "8")]
    pub content: Option<ImageContent>,
    #[prost(bool, tag = "9")]
    pub is_animated: bool,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct ImageContent {
    #[prost(string, tag = "1")]
    pub name: String,
    #[prost(string, tag = "4")]
    pub alternative_text: String,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct PayGrade {
    #[prost(int64, tag = "6")]
    pub level: i64,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct FansClub {
    #[prost(message, optional, tag = "1")]
    pub data: Option<FansClubData>,
}

#[derive(Clone, PartialEq, ::prost::Message)]
pub struct FansClubData {
    #[prost(string, tag = "1")]
    pub club_name: String,
    #[prost(int32, tag = "2")]
    pub level: i32,
    #[prost(int32, tag = "3")]
    pub user_fans_club_status: i32,
    #[prost(int64, tag = "6")]
    pub anchor_id: i64,
}

// ---- 解码辅助 ----

#[derive(Clone, Debug)]
pub struct RawProtoMessage {
    pub method: String,
    pub msg_id: String,
    pub payload: Vec<u8>,
}

#[derive(Clone, Debug, Default)]
pub struct DecodedFrame {
    pub seq_id: u64,
    pub log_id: String,
    pub payload_type: String,
    pub headers: HashMap<String, String>,
}

#[derive(Clone, Debug)]
pub enum DecodedBody {
    Chat(ChatMessage),
    ScreenChat(ScreenChatMessage),
    PrivilegeScreenChat(PrivilegeScreenChatMessage),
    EmojiChat(EmojiChatMessage),
    Gift(GiftMessage),
    Member(MemberMessage),
    Like(LikeMessage),
    Social(SocialMessage),
    RoomUserSeq(RoomUserSeqMessage),
}

#[derive(Clone, Debug)]
pub struct DecodedMessage {
    pub method: String,
    pub msg_id: String,
    pub body: DecodedBody,
}

fn gunzip(data: &[u8]) -> Option<Vec<u8>> {
    let mut decoder = flate2::read::GzDecoder::new(data);
    let mut out = Vec::new();
    decoder.read_to_end(&mut out).ok()?;
    Some(out)
}

fn parse_frame(buf: &[u8]) -> Option<(PushFrame, DecodedFrame, Vec<u8>)> {
    let frame = PushFrame::decode(buf).ok()?;
    let mut headers = HashMap::new();
    for h in &frame.headers_list {
        if !h.key.is_empty() {
            headers.insert(h.key.clone(), h.value.clone());
        }
    }
    let mut payload = frame.payload.clone();
    if headers.get("compress_type").map(|s| s.as_str()) == Some("gzip") {
        match gunzip(&payload) {
            Some(unzipped) => payload = unzipped,
            None => {
                let info = DecodedFrame {
                    seq_id: frame.seq_id,
                    log_id: frame.log_id.to_string(),
                    payload_type: frame.payload_type.clone(),
                    headers,
                };
                return Some((frame, info, Vec::new()));
            }
        }
    }
    let info = DecodedFrame {
        seq_id: frame.seq_id,
        log_id: frame.log_id.to_string(),
        payload_type: frame.payload_type.clone(),
        headers,
    };
    Some((frame, info, payload))
}

pub fn decode_frame(buf: &[u8]) -> (DecodedFrame, Vec<RawProtoMessage>) {
    let Some((frame, info, payload)) = parse_frame(buf) else {
        return (DecodedFrame::default(), Vec::new());
    };
    let mut messages = Vec::new();
    if info.payload_type == "msg" || info.payload_type == "push" {
        if let Ok(resp) = Response::decode(payload.as_slice()) {
            for m in resp.messages_list {
                if m.method.is_empty() {
                    continue;
                }
                messages.push(RawProtoMessage {
                    method: m.method,
                    msg_id: if m.msg_id != 0 {
                        m.msg_id.to_string()
                    } else {
                        String::new()
                    },
                    payload: m.payload,
                });
            }
        }
    }
    // frame 用于未来扩展（headers/seqId）
    let _ = frame;
    (info, messages)
}

pub fn decode_message_body(msg: &RawProtoMessage) -> Option<DecodedMessage> {
    let body = match msg.method.as_str() {
        "WebcastChatMessage" => DecodedBody::Chat(ChatMessage::decode(msg.payload.as_slice()).ok()?),
        "WebcastScreenChatMessage" => {
            DecodedBody::ScreenChat(ScreenChatMessage::decode(msg.payload.as_slice()).ok()?)
        }
        "WebcastPrivilegeScreenChatMessage" | "WebcastContentOpenPriScreenChatMessage" => {
            DecodedBody::PrivilegeScreenChat(
                PrivilegeScreenChatMessage::decode(msg.payload.as_slice()).ok()?,
            )
        }
        "WebcastEmojiChatMessage" => {
            DecodedBody::EmojiChat(EmojiChatMessage::decode(msg.payload.as_slice()).ok()?)
        }
        "WebcastGiftMessage" => DecodedBody::Gift(GiftMessage::decode(msg.payload.as_slice()).ok()?),
        "WebcastMemberMessage" => {
            DecodedBody::Member(MemberMessage::decode(msg.payload.as_slice()).ok()?)
        }
        "WebcastLikeMessage" => DecodedBody::Like(LikeMessage::decode(msg.payload.as_slice()).ok()?),
        "WebcastSocialMessage" => {
            DecodedBody::Social(SocialMessage::decode(msg.payload.as_slice()).ok()?)
        }
        "WebcastRoomUserSeqMessage" => {
            DecodedBody::RoomUserSeq(RoomUserSeqMessage::decode(msg.payload.as_slice()).ok()?)
        }
        _ => return None,
    };
    Some(DecodedMessage {
        method: msg.method.clone(),
        msg_id: msg.msg_id.clone(),
        body,
    })
}

pub fn decode_ack_info(buf: &[u8]) -> (String, bool, String) {
    let Some((frame, _info, payload)) = parse_frame(buf) else {
        return (String::new(), false, String::new());
    };
    let log_id = frame.log_id.to_string();
    match Response::decode(payload.as_slice()) {
        Ok(resp) if !payload.is_empty() => (log_id, resp.need_ack, resp.internal_ext),
        _ => (log_id, false, String::new()),
    }
}

/// 心跳帧：PushFrame(payload_type = "hb")
pub fn encode_hb_frame() -> Vec<u8> {
    let frame = PushFrame {
        payload_type: "hb".to_string(),
        ..Default::default()
    };
    frame.encode_to_vec()
}

/// ack 帧：PushFrame(logId, payload_type = "ack", payload = internalExt utf8)
pub fn encode_ack_frame(log_id: &str, internal_ext: &str) -> Vec<u8> {
    let frame = PushFrame {
        log_id: log_id.parse().unwrap_or(0),
        payload_type: "ack".to_string(),
        payload: internal_ext.as_bytes().to_vec(),
        ..Default::default()
    };
    frame.encode_to_vec()
}
