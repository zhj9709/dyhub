//! DyHub 桌面客户端界面（GPUI Kit）
//!
//! 对齐 Web 控制台 `src/ui/dashboard.html` 的视觉：暖白背景、白色卡片、浅蓝主按钮、
//! 左侧 320px 管理栏 + 右侧事件卡片流。功能：账号 / 房间管理、实时事件流与筛选。

use std::borrow::Cow;
use std::collections::{HashMap, VecDeque};
use std::sync::{Arc, Mutex as StdMutex};
use std::sync::OnceLock;
use std::time::{Duration, Instant};

use gpui_kit::component::{
    Sizable as _, Theme,
    checkbox::Checkbox,
    input::{Input, InputEvent, InputState},
    scroll::{Scrollbar, ScrollbarMode},
};
use gpui_kit::prelude::FluentBuilder as _;
use gpui_kit::*;

use crate::backend::runtime::{AppSnapshot, BackendHandle, UiMessage};
use crate::backend::store::{
    load_ui_settings, load_window_settings, save_ui_settings, save_window_settings, UiSettings,
    WindowSettings,
};
use crate::backend::types::{
    now_ms, parse_threshold, AccountStatus, DanmakuEvent, DanmakuEventType, EventFilter, RoomInfo,
};

// ---- Web 版配色（dashboard.html :root）----
const BG: u32 = 0xF4F3EE;
const CARD: u32 = 0xFFFFFF;
const BORDER: u32 = 0xE4E3DD;
const TEXT: u32 = 0x1A1B1C;
const MUTED: u32 = 0x6B7280;
const ACCENT: u32 = 0xA3D5E8;
const ACCENT_HOVER: u32 = 0x93CADF;
const ACCENT_DARK: u32 = 0x4A90B8;
const BTN_TEXT: u32 = 0x123344;
const GHOST_BG: u32 = 0xEEEEEE;
const GHOST_HOVER: u32 = 0xE2E2E2;
const DANGER_BG: u32 = 0xF5D0CC;
const DANGER_HOVER: u32 = 0xEFC0BB;
const DANGER_TEXT: u32 = 0xAA3333;
const PILL_BG: u32 = 0xECECF2;
const PILL_FG: u32 = 0x6B6B78;
const FILTER_BG: u32 = 0xF4F4F2;
const ACTIVE_BG: u32 = 0xEEF6FB;
const SUCCESS_TEXT: u32 = 0x2D7A4C;
const WARN_TEXT: u32 = 0xA8781A;

struct AppAssets;

impl AssetSource for AppAssets {
    fn load(&self, path: &str) -> anyhow::Result<Option<Cow<'static, [u8]>>> {
        if path == "logo.png" {
            return Ok(Some(Cow::Borrowed(include_bytes!("../../../src/ui/logo.png"))));
        }
        if path == "github.svg" {
            return Ok(Some(Cow::Borrowed(include_bytes!("../../assets/github.svg"))));
        }
        if path == "arrow-down.svg" {
            return Ok(Some(Cow::Borrowed(include_bytes!("../../assets/arrow-down.svg"))));
        }
        if path == "spinner-up.svg" {
            return Ok(Some(Cow::Borrowed(include_bytes!("../../assets/spinner-up.svg"))));
        }
        if path == "spinner-down.svg" {
            return Ok(Some(Cow::Borrowed(include_bytes!("../../assets/spinner-down.svg"))));
        }
        gpui_kit::assets::Assets.load(path)
    }

    fn list(&self, path: &str) -> anyhow::Result<Vec<SharedString>> {
        let mut list = gpui_kit::assets::Assets.list(path)?;
        if "logo.png".starts_with(path) {
            list.push("logo.png".into());
        }
        if "github.svg".starts_with(path) {
            list.push("github.svg".into());
        }
        if "arrow-down.svg".starts_with(path) {
            list.push("arrow-down.svg".into());
        }
        if "spinner-up.svg".starts_with(path) {
            list.push("spinner-up.svg".into());
        }
        if "spinner-down.svg".starts_with(path) {
            list.push("spinner-down.svg".into());
        }
        Ok(list)
    }
}

#[derive(Clone, Copy)]
enum BtnKind {
    Primary,
    Ghost,
    Danger,
}

fn kind_color(kind: DanmakuEventType) -> u32 {
    match kind {
        DanmakuEventType::Chat => 0x4A90B8,
        DanmakuEventType::Gift => 0xD9A520,
        DanmakuEventType::Member => 0x3C9A5F,
        DanmakuEventType::Follow => 0xE07A3F,
        DanmakuEventType::Like => 0xD65F8F,
        DanmakuEventType::Room => 0x7A7A85,
        DanmakuEventType::RoomStatus => 0x7C6BAD,
        DanmakuEventType::Unknown => 0x999999,
    }
}

fn thousand_sep(n: i64) -> String {
    let neg = n < 0;
    let digits = n.abs().to_string();
    let mut out = String::new();
    for (i, ch) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(ch);
    }
    if neg {
        format!("-{}", out)
    } else {
        out
    }
}

fn emoji_map() -> &'static HashMap<String, String> {
    static MAP: OnceLock<HashMap<String, String>> = OnceLock::new();
    MAP.get_or_init(|| {
        let text = include_str!("../../../src/ui/emoji.js");
        let lines: Vec<&str> = text.lines().collect();
        let mut map = HashMap::new();
        let mut i = 0;
        while i < lines.len() {
            let l = lines[i].trim();
            if l.starts_with('\'') {
                if let Some(end) = l[1..].find("':") {
                    let key = l[1..1 + end].to_string();
                    if i + 1 < lines.len() {
                        let n = lines[i + 1].trim();
                        if n.starts_with('\'') && n.contains("http") {
                            let url = n
                                .trim_start_matches('\'')
                                .trim_end_matches(',')
                                .trim_end_matches('\'')
                                .trim_end_matches("';")
                                .to_string();
                            if url.starts_with("http") {
                                map.insert(key, url);
                                i += 2;
                                continue;
                            }
                        }
                    }
                }
            }
            i += 1;
        }
        map
    })
}

// 历史事件只服务于界面展示与过滤：裁掉 UI 不用的长字段，并去掉纯文本的重复 parts
// （content 已包含文字与 [表情] 占位符，渲染逻辑会自动回退到 content）。
fn compact_ui_event(ev: &mut crate::backend::types::DanmakuEvent) {
    if let Some(user) = ev.user.as_mut() {
        user.sec_uid = None;
    }
    if ev.kind != crate::backend::types::DanmakuEventType::Chat {
        return;
    }
    let Some(obj) = ev.data.as_object_mut() else {
        return;
    };
    let drop_parts = obj
        .get("parts")
        .and_then(|v| v.as_array())
        .map(|parts| {
            !parts.iter().any(|p| {
                matches!(
                    p.get("type").and_then(|v| v.as_str()),
                    Some("emote") | Some("mention")
                )
            })
        })
        .unwrap_or(false);
    if drop_parts {
        obj.remove("parts");
    }
}

fn emoji_img(url: &str, sticker: bool) -> AnyElement {
    let size = if sticker { 48. } else { 20. };
    img(SharedString::from(url.to_string()))
        .w(px(size))
        .h(px(size))
        .rounded(px(if sticker { 6. } else { 3. }))
        .object_fit(if sticker {
            ObjectFit::Contain
        } else {
            ObjectFit::Cover
        })
        .into_any_element()
}

fn chat_content_what(data: &serde_json::Value) -> AnyElement {
    let sticker = data
        .get("sticker")
        .and_then(|v| v.as_bool())
        .unwrap_or(false);
    if let Some(parts) = data.get("parts").and_then(|v| v.as_array()) {
        let has_emote = parts.iter().any(|p| {
            p.get("type").and_then(|v| v.as_str()) == Some("emote")
                && p.get("url").and_then(|v| v.as_str()).is_some()
        });
        if has_emote {
            let mut segments: Vec<AnyElement> = Vec::new();
            for part in parts {
                match part.get("type").and_then(|v| v.as_str()) {
                    Some("emote") => {
                        if let Some(url) = part.get("url").and_then(|v| v.as_str()) {
                            if !url.is_empty() {
                                segments.push(emoji_img(url, sticker));
                            }
                        }
                    }
                    _ => {
                        if let Some(t) = part.get("text").and_then(|v| v.as_str()) {
                            if !t.is_empty() {
                                segments.push(div().child(t.to_string()).into_any_element());
                            }
                        }
                    }
                }
            }
            return div()
                .flex()
                .flex_wrap()
                .items_center()
                .gap(px(2.))
                .min_w(px(0.))
                .line_height(px(20.))
                .children(segments)
                .into_any_element();
        }
    }
    let content = data.get("content").and_then(|v| v.as_str()).unwrap_or("");
    if content.is_empty() {
        return div().into_any_element();
    }
    // 把 [表情名] 占位符替换为抖音 CDN 表情图（与 Web 版 renderEmojiText 一致）
    let map = emoji_map();
    let mut segments: Vec<AnyElement> = Vec::new();
    let mut rest = content;
    let mut found = false;
    while let Some(start) = rest.find('[') {
        let Some(rel_end) = rest[start + 1..].find(']') else {
            break;
        };
        let end = start + 1 + rel_end;
        let key = &rest[start..=end];
        if let Some(url) = map.get(key) {
            if start > 0 {
                segments.push(div().child(rest[..start].to_string()).into_any_element());
            }
            segments.push(emoji_img(url, sticker));
            found = true;
            rest = &rest[end + 1..];
        } else {
            // 不是已知表情：把 '[' 当普通文本继续找下一个
            let next = start + 1;
            segments.push(div().child(rest[..next].to_string()).into_any_element());
            rest = &rest[next..];
        }
    }
    if !found {
        return div().child(content.to_string()).into_any_element();
    }
    if !rest.is_empty() {
        segments.push(div().child(rest.to_string()).into_any_element());
    }
    div()
        .flex()
        .flex_wrap()
        .items_center()
        .gap(px(2.))
        .min_w(px(0.))
        .line_height(px(20.))
        .children(segments)
        .into_any_element()
}

fn gift_what(ev: &DanmakuEvent) -> AnyElement {
    let data = &ev.data;
    let name = data
        .get("giftName")
        .and_then(|v| v.as_str())
        .unwrap_or("礼物");
    let repeat = data.get("repeatCount").and_then(|v| v.as_i64()).unwrap_or(0);
    let combo = data.get("comboCount").and_then(|v| v.as_i64()).unwrap_or(0);
    let cnt = repeat.max(combo).max(1);
    let diamond = ev.diamond_count();
    let mut row = div()
        .flex()
        .items_center()
        .flex_wrap()
        .gap(px(2.))
        .line_height(px(20.));
    if let Some(icon) = data
        .get("giftIcon")
        .and_then(|v| v.as_str())
        .filter(|u| !u.is_empty())
    {
        row = row.child(
            img(SharedString::from(icon.to_string()))
                .w(px(24.))
                .h(px(24.))
                .rounded(px(4.))
                .object_fit(ObjectFit::Cover),
        );
    } else {
        row = row.child("🎁");
    }
    row = row
        .child("送出 ")
        .child(
            div()
                .font_weight(FontWeight::BOLD)
                .child(name.to_string()),
        )
        .child(format!(" ×{}", cnt));
    if diamond > 0 {
        row = row.child(format!("（{}钻）", diamond));
    }
    row.into_any_element()
}

fn render_event_what(ev: &DanmakuEvent) -> AnyElement {
    match ev.kind {
        DanmakuEventType::Chat => chat_content_what(&ev.data),
        DanmakuEventType::Gift => gift_what(ev),
        _ => div().child(event_what(ev)).into_any_element(),
    }
}

fn event_what(ev: &DanmakuEvent) -> String {
    let data = &ev.data;
    match ev.kind {
        DanmakuEventType::Chat => {
            let content = data.get("content").and_then(|v| v.as_str()).unwrap_or("");
            if !content.is_empty() {
                return content.to_string();
            }
            if let Some(parts) = data.get("parts").and_then(|v| v.as_array()) {
                let mut out = String::new();
                for part in parts {
                    match part.get("type").and_then(|v| v.as_str()) {
                        Some("emote") => {
                            let name = part
                                .get("name")
                                .and_then(|v| v.as_str())
                                .unwrap_or("[表情]");
                            out.push_str(&format!("[{}]", name));
                        }
                        _ => {
                            if let Some(t) = part.get("text").and_then(|v| v.as_str()) {
                                out.push_str(t);
                            }
                        }
                    }
                }
                out
            } else {
                String::new()
            }
        }
        DanmakuEventType::Gift => {
            let name = data.get("giftName").and_then(|v| v.as_str()).unwrap_or("礼物");
            let repeat = data.get("repeatCount").and_then(|v| v.as_i64()).unwrap_or(0);
            let combo = data.get("comboCount").and_then(|v| v.as_i64()).unwrap_or(0);
            let cnt = repeat.max(combo).max(1);
            let diamond = ev.diamond_count();
            let mut text = format!("🎁 送出 {} ×{}", name, cnt);
            if diamond > 0 {
                text.push_str(&format!("（{}钻）", diamond));
            }
            text
        }
        DanmakuEventType::Member => "进入直播间".to_string(),
        DanmakuEventType::Follow => "关注了主播".to_string(),
        DanmakuEventType::Like => {
            let count = data.get("count").and_then(|v| v.as_i64()).unwrap_or(0);
            format!("点赞 {}", if count > 0 { count } else { 1 })
        }
        DanmakuEventType::Room => {
            let total = data.get("total").and_then(|v| v.as_i64()).unwrap_or(0);
            format!("在线 {} 人", thousand_sep(total))
        }
        DanmakuEventType::RoomStatus => {
            let status = data.get("status").and_then(|v| v.as_str()).unwrap_or("");
            let label = match status {
                "live" => "直播中",
                "connecting" => "连接中",
                "closed" => "已关闭",
                "error" => "连接失败",
                "stopped" => "已停止",
                other => other,
            };
            let msg = data
                .get("message")
                .and_then(|v| v.as_str())
                .filter(|m| !m.is_empty());
            match msg {
                Some(msg) => format!("房间状态: {}（{}）", label, msg),
                None => format!("房间状态: {}", label),
            }
        }
        DanmakuEventType::Unknown => data
            .get("method")
            .and_then(|v| v.as_str())
            .unwrap_or("未知消息")
            .to_string(),
    }
}

fn format_expiry(ms: i64) -> (String, bool) {
    let txt = chrono::DateTime::from_timestamp_millis(ms)
        .map(|dt| {
            dt.with_timezone(&chrono::Local)
                .format("%Y/%m/%d %H:%M:%S")
                .to_string()
        })
        .unwrap_or_else(|| "--".to_string());
    let now = now_ms();
    if ms < now {
        (format!("⏰ {} 已过期", txt), true)
    } else {
        let diff = ms - now;
        let days = diff / 86_400_000;
        let hrs = (diff % 86_400_000) / 3_600_000;
        let remain = if days > 0 {
            format!("{} 天 {} 小时", days, hrs)
        } else {
            format!("{} 小时", hrs)
        };
        (format!("⏰ {}（还剩 {}）", txt, remain), false)
    }
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum ViewTab {
    Monitor,
    Docs,
}

enum TestLine {
    System {
        time: String,
        text: String,
        kind: String,
    },
    Event(DanmakuEvent),
}

struct ConnectingUi {
    room_id: String,
    started: Instant,
    started_ms: i64,
    /// None = 连接中；Some((true, _)) = 成功；Some((false, msg)) = 失败
    done: Option<(bool, String)>,
    dismiss_at: Option<Instant>,
}

const DEFAULT_RAW_LIMIT: usize = 10_000;
const DEFAULT_VISIBLE_LIMIT: usize = 800;
const MAX_RAW_LIMIT: usize = 200_000;
const MAX_VISIBLE_LIMIT: usize = 20_000;

fn parse_limit(raw: &str, default: usize, max: usize) -> usize {
    raw.trim()
        .parse::<usize>()
        .ok()
        .filter(|n| *n > 0)
        .map(|n| n.min(max))
        .unwrap_or(default)
}

/// 与 Web 版一致：类型复选框全不选时视为不显示任何事件，其余条件交给 EventFilter
fn event_visible(filter: &EventFilter, ev: &DanmakuEvent) -> bool {
    let any_type = filter
        .types
        .as_ref()
        .map(|t| !t.is_empty())
        .unwrap_or(true);
    any_type && filter.matches(ev)
}

/// 计算可见事件窗口头部被挤出的行数（用于滚动偏移补偿）。
///
/// 可见事件按时间正序追加（新事件在尾部），`visible_limit` / `raw_limit` 超限时
/// 只从头部淘汰。`prev_last` / `prev_len` 是上一帧可见窗口的末条 id 与长度：
/// 若末条仍在当前窗口第 `j` 位，说明旧窗口尾部保留、前面被挤出了
/// `prev_len - 1 - j` 行。返回 `None` 表示不是"仅头部被挤出"的场景。
fn top_evicted_rows<'a>(
    prev_last: &str,
    prev_len: usize,
    visible_ids: impl IntoIterator<Item = &'a str>,
) -> Option<usize> {
    let j = visible_ids
        .into_iter()
        .position(|id| id == prev_last)?;
    let evicted = prev_len.checked_sub(1 + j)?;
    (evicted > 0).then_some(evicted)
}

/// Ctrl+F 查找：needle 需已转小写，匹配事件行里可见/可搜索的文本
fn event_matches_query(ev: &DanmakuEvent, needle: &str) -> bool {
    let hit = |s: &str| !s.is_empty() && s.to_lowercase().contains(needle);
    if hit(&ev.room_id) || hit(ev.kind.as_str()) || hit(ev.kind.label()) {
        return true;
    }
    if let Some(u) = &ev.user {
        if hit(&u.nickname) || hit(&u.id) {
            return true;
        }
        if let Some(fans) = &u.fans_club {
            if hit(&fans.name) {
                return true;
            }
        }
        if let Some(badges) = &u.badges {
            if badges.iter().any(|b| hit(b)) {
                return true;
            }
        }
    }
    for key in ["content", "giftName", "method"] {
        if let Some(s) = ev.data.get(key).and_then(|v| v.as_str()) {
            if hit(s) {
                return true;
            }
        }
    }
    if let Some(parts) = ev.data.get("parts").and_then(|v| v.as_array()) {
        for p in parts {
            for key in ["text", "name"] {
                if let Some(s) = p.get(key).and_then(|v| v.as_str()) {
                    if hit(s) {
                        return true;
                    }
                }
            }
        }
    }
    hit(&crate::backend::normalizer::summarize_event(ev))
}

fn window_settings_from_window(window: &Window) -> Option<WindowSettings> {
    let wb = window.window_bounds();
    let maximized = matches!(
        wb,
        WindowBounds::Maximized(_) | WindowBounds::Fullscreen(_)
    );
    let b = wb.get_bounds();
    let x = b.origin.x.as_f32();
    let y = b.origin.y.as_f32();
    let width = b.size.width.as_f32();
    let height = b.size.height.as_f32();
    if x.is_finite()
        && y.is_finite()
        && width.is_finite()
        && height.is_finite()
        && width > 1.0
        && height > 1.0
    {
        Some(WindowSettings {
            x,
            y,
            width,
            height,
            maximized,
        })
    } else {
        None
    }
}

fn initial_window_bounds(cx: &App) -> WindowBounds {
    const DEFAULT_W: f32 = 1360.;
    const DEFAULT_H: f32 = 860.;
    const MIN_W: f32 = 760.;
    const MIN_H: f32 = 520.;
    let default_size = size(px(DEFAULT_W), px(DEFAULT_H));
    let Some(saved) = load_window_settings() else {
        return WindowBounds::centered(None, default_size, cx);
    };
    let displays = cx.displays();
    if displays.is_empty() {
        let w = saved.width.max(MIN_W);
        let h = saved.height.max(MIN_H);
        let b = Bounds {
            origin: point(px(saved.x), px(saved.y)),
            size: size(px(w), px(h)),
        };
        return if saved.maximized {
            WindowBounds::Maximized(b)
        } else {
            WindowBounds::Windowed(b)
        };
    }
    // 找到与保存位置重叠面积最大的显示器
    let mut best: Option<(f32, Bounds<Pixels>)> = None;
    for display in &displays {
        let db = display.bounds();
        let dl = db.origin.x.as_f32();
        let dt = db.origin.y.as_f32();
        let dr = dl + db.size.width.as_f32();
        let dbot = dt + db.size.height.as_f32();
        let ix = (saved.x + saved.width).min(dr) - saved.x.max(dl);
        let iy = (saved.y + saved.height).min(dbot) - saved.y.max(dt);
        if ix > 0.0 && iy > 0.0 {
            let area = ix * iy;
            if best.map(|(a, _)| area > a).unwrap_or(true) {
                best = Some((area, db));
            }
        }
    }
    if let Some((_, db)) = best {
        let dl = db.origin.x.as_f32();
        let dt = db.origin.y.as_f32();
        let dw = db.size.width.as_f32().max(MIN_W);
        let dh = db.size.height.as_f32().max(MIN_H);
        let width = saved.width.clamp(MIN_W, dw);
        let height = saved.height.clamp(MIN_H, dh);
        // 保证标题栏至少露出 120x40，避免窗口被拖到屏幕边缘后找不回来
        let x = saved.x.clamp(dl - width + 120.0, dl + dw - 120.0);
        let y = saved.y.clamp(dt, dt + dh - 40.0);
        let b = Bounds {
            origin: point(px(x), px(y)),
            size: size(px(width), px(height)),
        };
        return if saved.maximized {
            WindowBounds::Maximized(b)
        } else {
            WindowBounds::Windowed(b)
        };
    }
    // 保存的显示器已不存在：在主显示器居中，尺寸收缩到主显示器内
    let (pw, ph) = cx
        .primary_display()
        .map(|d| {
            let db = d.bounds();
            (
                db.size.width.as_f32().max(MIN_W),
                db.size.height.as_f32().max(MIN_H),
            )
        })
        .unwrap_or((DEFAULT_W, DEFAULT_H));
    let width = saved.width.clamp(MIN_W, pw);
    let height = saved.height.clamp(MIN_H, ph);
    let centered = WindowBounds::centered(None, size(px(width), px(height)), cx);
    if saved.maximized {
        WindowBounds::Maximized(centered.get_bounds())
    } else {
        centered
    }
}

pub struct DyHubApp {
    backend: BackendHandle,
    snapshot: Option<AppSnapshot>,
    events: VecDeque<DanmakuEvent>,
    room_filter: Option<String>,
    type_checked: [bool; 8],
    include_hidden: bool,
    hovered_thresh: Option<usize>,
    raw_limit: usize,
    visible_limit: usize,
    window_state: Option<WindowSettings>,
    latest_window_state: Arc<StdMutex<Option<WindowSettings>>>,
    _window_save_task: Option<Task<()>>,

    room_input: Entity<InputState>,
    account_name_input: Entity<InputState>,
    cookie_input: Entity<InputState>,
    min_pay_input: Entity<InputState>,
    min_fans_input: Entity<InputState>,
    min_diamond_input: Entity<InputState>,
    raw_limit_input: Entity<InputState>,
    visible_limit_input: Entity<InputState>,
    find_input: Entity<InputState>,
    find_open: bool,
    find_query: String,
    find_current: usize,

    creating_account: bool,
    cookie_target: Option<String>,
    connect_account_id: Option<String>,
    account_picker_open: bool,
    room_picker_open: bool,
    login_account_id: Option<String>,
    login_seen_non_idle: bool,
    toast: Option<(String, String)>,
    connecting: Option<ConnectingUi>,

    feed_scroll: ScrollHandle,
    feed_at_bottom: bool,
    /// 上一帧渲染的可见事件锚点：(首条 id, 末条 id, 行数)，用于识别顶部行被挤出。
    feed_anchor: Option<(String, String, usize)>,
    unread_events: u64,
    sidebar_scroll: ScrollHandle,

    active_tab: ViewTab,
    docs_scroll: ScrollHandle,
    test_scroll: ScrollHandle,
    test_types_input: Entity<InputState>,
    test_room_input: Entity<InputState>,
    test_channel_ws: bool,
    test_running: bool,
    test_status: String,
    test_dot: String,
    test_lines: VecDeque<TestLine>,

    last_published: u64,
    last_rate_at: Instant,
    event_rate: f64,
    _subscriptions: Vec<Subscription>,
    _ui_task: Task<()>,
}

impl DyHubApp {
    pub fn new(
        window: &mut Window,
        cx: &mut Context<Self>,
        backend: BackendHandle,
        rx_ui: async_channel::Receiver<UiMessage>,
        latest_window_state: Arc<StdMutex<Option<WindowSettings>>>,
    ) -> Self {
        let room_input = cx.new(|cx| {
            InputState::new(window, cx).placeholder("房间号，如 708764876300")
        });
        let account_name_input =
            cx.new(|cx| InputState::new(window, cx).placeholder("账号名称（如：小号A、备用号）"));
        let cookie_input = cx.new(|cx| {
            InputState::new(window, cx).placeholder("粘贴 Cookie（含 sessionid_ss 的整行）")
        });
        // 恢复上次的事件筛选设置
        let saved_ui = load_ui_settings();
        let mut type_checked = [true, true, true, true, false, false, false, false];
        let mut include_hidden = true;
        let mut saved_pay = String::new();
        let mut saved_fans = String::new();
        let mut saved_diamond = String::new();
        let mut saved_raw_limit = String::new();
        let mut saved_visible_limit = String::new();
        if let Some(s) = saved_ui {
            if s.type_checked.len() == 8 {
                type_checked.copy_from_slice(&s.type_checked);
            }
            include_hidden = s.include_hidden;
            saved_pay = s.min_pay;
            saved_fans = s.min_fans;
            saved_diamond = s.min_diamond;
            saved_raw_limit = s.raw_limit;
            saved_visible_limit = s.visible_limit;
        }
        let raw_limit = parse_limit(&saved_raw_limit, DEFAULT_RAW_LIMIT, MAX_RAW_LIMIT);
        let visible_limit = parse_limit(&saved_visible_limit, DEFAULT_VISIBLE_LIMIT, MAX_VISIBLE_LIMIT);
        let min_pay_input = cx.new(|cx| {
            InputState::new(window, cx)
                .placeholder("0")
                .default_value(saved_pay)
        });
        let min_fans_input = cx.new(|cx| {
            InputState::new(window, cx)
                .placeholder("0")
                .default_value(saved_fans)
        });
        let min_diamond_input = cx.new(|cx| {
            InputState::new(window, cx)
                .placeholder("0")
                .default_value(saved_diamond)
        });
        let raw_limit_input = cx.new(|cx| {
            InputState::new(window, cx)
                .placeholder("10000")
                .default_value(raw_limit.to_string())
        });
        let visible_limit_input = cx.new(|cx| {
            InputState::new(window, cx)
                .placeholder("800")
                .default_value(visible_limit.to_string())
        });
        let find_input = cx.new(|cx| {
            InputState::new(window, cx).placeholder("在事件流中查找…")
        });

        let test_types_input = cx.new(|cx| {
            InputState::new(window, cx)
                .placeholder("chat,gift,member")
                .default_value("chat,gift,member,follow")
        });
        let test_room_input =
            cx.new(|cx| InputState::new(window, cx).placeholder("空=全部房间"));

        let mut subscriptions = Vec::new();
        subscriptions.push(cx.subscribe_in(
            &room_input,
            window,
            |this, state, event, window, cx| {
                if matches!(event, InputEvent::PressEnter { .. }) {
                    let raw = state.read(cx).value().to_string();
                    this.submit_connect(raw, window, cx);
                }
            },
        ));
        subscriptions.push(cx.subscribe_in(
            &account_name_input,
            window,
            |this, state, event, window, cx| {
                if matches!(event, InputEvent::PressEnter { .. }) {
                    let name = state.read(cx).value().to_string();
                    if !name.trim().is_empty() {
                        this.backend.create_account(name);
                        this.creating_account = false;
                        this.account_name_input
                            .update(cx, |input, cx| input.set_value("", window, cx));
                        cx.notify();
                    }
                }
            },
        ));
        subscriptions.push(cx.subscribe_in(
            &cookie_input,
            window,
            |this, state, event, window, cx| {
                if matches!(event, InputEvent::PressEnter { .. }) {
                    let cookie = state.read(cx).value().to_string();
                    this.submit_cookie(cookie, window, cx);
                }
            },
        ));
        for input in [&min_pay_input, &min_fans_input, &min_diamond_input] {
            subscriptions.push(cx.subscribe_in(
                input,
                window,
                |this, _state, event, _window, cx| {
                    if matches!(event, InputEvent::Change) {
                        this.save_filters(cx);
                    }
                },
            ));
        }
        subscriptions.push(cx.subscribe_in(
            &raw_limit_input,
            window,
            |this, state, event, _window, cx| {
                if matches!(event, InputEvent::Change) {
                    let value = state.read(cx).value().to_string();
                    this.raw_limit = parse_limit(&value, DEFAULT_RAW_LIMIT, MAX_RAW_LIMIT);
                    while this.events.len() > this.raw_limit {
                        this.events.pop_front();
                    }
                    this.save_filters(cx);
                    cx.notify();
                }
            },
        ));
        subscriptions.push(cx.subscribe_in(
            &visible_limit_input,
            window,
            |this, state, event, _window, cx| {
                if matches!(event, InputEvent::Change) {
                    let value = state.read(cx).value().to_string();
                    this.visible_limit =
                        parse_limit(&value, DEFAULT_VISIBLE_LIMIT, MAX_VISIBLE_LIMIT);
                    this.save_filters(cx);
                    cx.notify();
                }
            },
        ));
        subscriptions.push(cx.subscribe_in(
            &find_input,
            window,
            |this, state, event, window, cx| match event {
                InputEvent::Change => {
                    this.find_query = state.read(cx).value().to_string();
                    this.on_find_query_changed(cx);
                }
                InputEvent::PressEnter { shift, .. } => {
                    this.find_step(if *shift { -1 } else { 1 }, window, cx);
                }
                _ => {}
            },
        ));

        // 全局拦截 Ctrl+F / Esc：即使焦点在输入框里（Input 自身也绑定了 ctrl-f）也优先打开/关闭查找栏
        let find_weak = cx.weak_entity();
        subscriptions.push(cx.intercept_keystrokes(move |event, window, cx| {
            let key = &event.keystroke;
            let mods = key.modifiers;
            let is_ctrl_f = mods.control
                && !mods.alt
                && !mods.platform
                && key.key.eq_ignore_ascii_case("f");
            if is_ctrl_f {
                cx.stop_propagation();
                let _ = find_weak.update(cx, |this, cx| this.open_find(window, cx));
                return;
            }
            let is_escape = !mods.control
                && !mods.alt
                && !mods.platform
                && key.key.eq_ignore_ascii_case("escape");
            if is_escape {
                let open = find_weak
                    .upgrade()
                    .map(|e| e.read(cx).find_open)
                    .unwrap_or(false);
                if open {
                    cx.stop_propagation();
                    let _ = find_weak.update(cx, |this, cx| this.close_find(window, cx));
                }
            }
        }));

        let initial_window_state = window_settings_from_window(window);
        if let Some(state) = &initial_window_state {
            if let Ok(mut guard) = latest_window_state.lock() {
                *guard = Some(state.clone());
            }
        }
        subscriptions.push(cx.observe_window_bounds(window, move |this, window, cx| {
            let Some(state) = window_settings_from_window(window) else {
                return;
            };
            if this.window_state.as_ref() == Some(&state) {
                return;
            }
            this.window_state = Some(state.clone());
            if let Ok(mut guard) = this.latest_window_state.lock() {
                *guard = Some(state);
            }
            this.queue_save_window_state(cx);
        }));

        let ui_task = cx.spawn(async move |this, cx| {
            while let Ok(msg) = rx_ui.recv().await {
                let _ = this.update(cx, |app, cx| app.apply_message(msg, cx));
                while let Ok(more) = rx_ui.try_recv() {
                    let _ = this.update(cx, |app, cx| app.apply_message(more, cx));
                }
                let _ = this.update(cx, |_app, cx| cx.notify());
            }
        });

        Self {
            backend,
            snapshot: None,
            events: VecDeque::new(),
            room_filter: None,
            type_checked,
            include_hidden,
            hovered_thresh: None,
            raw_limit,
            visible_limit,
            window_state: initial_window_state,
            latest_window_state,
            _window_save_task: None,
            room_input,
            account_name_input,
            cookie_input,
            min_pay_input,
            min_fans_input,
            min_diamond_input,
            raw_limit_input,
            visible_limit_input,
            find_input,
            find_open: false,
            find_query: String::new(),
            find_current: 0,
            creating_account: false,
            cookie_target: None,
            connect_account_id: None,
            account_picker_open: false,
            room_picker_open: false,
            login_account_id: None,
            login_seen_non_idle: false,
            toast: None,
            connecting: None,
            feed_scroll: ScrollHandle::new(),
            feed_at_bottom: true,
            feed_anchor: None,
            unread_events: 0,
            sidebar_scroll: ScrollHandle::new(),
            active_tab: ViewTab::Monitor,
            docs_scroll: ScrollHandle::new(),
            test_scroll: ScrollHandle::new(),
            test_types_input,
            test_room_input,
            test_channel_ws: true,
            test_running: false,
            test_status: "未连接".to_string(),
            test_dot: "off".to_string(),
            test_lines: VecDeque::new(),
            last_published: 0,
            last_rate_at: Instant::now(),
            event_rate: 0.0,
            _subscriptions: subscriptions,
            _ui_task: ui_task,
        }
    }

    fn start_connect(&mut self, raw: String, account_id: Option<String>, cx: &mut Context<Self>) {
        let normalized = crate::backend::types::normalize_room_id_input(&raw);
        if normalized.is_empty() {
            self.toast = Some(("error".into(), "房间号必须为数字（也可直接粘贴直播间链接）".into()));
            cx.notify();
            return;
        }
        self.connecting = Some(ConnectingUi {
            room_id: normalized,
            started: Instant::now(),
            started_ms: now_ms(),
            done: None,
            dismiss_at: None,
        });
        self.backend.connect_room(raw, account_id);
        cx.notify();
    }

    fn submit_connect(&mut self, raw: String, window: &mut Window, cx: &mut Context<Self>) {
        let raw = raw.trim().to_string();
        if raw.is_empty() {
            self.toast = Some(("error".into(), "请输入房间号或直播间链接".into()));
            cx.notify();
            return;
        }
        self.start_connect(raw, self.connect_account_id.clone(), cx);
        self.room_input
            .update(cx, |input, cx| input.set_value("", window, cx));
        cx.notify();
    }

    fn submit_cookie(&mut self, cookie: String, window: &mut Window, cx: &mut Context<Self>) {
        let Some(target) = self.cookie_target.clone() else {
            return;
        };
        if cookie.trim().is_empty() {
            self.toast = Some(("error".into(), "Cookie 不能为空".into()));
            cx.notify();
            return;
        }
        self.backend.import_cookie(target, cookie);
        self.cookie_target = None;
        self.cookie_input
            .update(cx, |input, cx| input.set_value("", window, cx));
        cx.notify();
    }

    fn apply_message(&mut self, msg: UiMessage, cx: &mut Context<Self>) {
        match msg {
            UiMessage::Snapshot(snap) => {
                let now = Instant::now();
                let total = snap.server.total_published;
                let dt = now.duration_since(self.last_rate_at).as_secs_f64();
                if dt >= 0.2 {
                    let delta = total.saturating_sub(self.last_published) as f64;
                    let inst = delta / dt * 60.0;
                    self.event_rate = if self.event_rate == 0.0 && inst == 0.0 {
                        0.0
                    } else {
                        self.event_rate * 0.7 + inst * 0.3
                    };
                    if self.event_rate < 0.05 {
                        self.event_rate = 0.0;
                    }
                    self.last_published = total;
                    self.last_rate_at = now;
                }
                if snap.login.status == "idle" {
                    if self.login_seen_non_idle {
                        self.login_account_id = None;
                        self.login_seen_non_idle = false;
                    }
                } else {
                    self.login_seen_non_idle = true;
                }
                if let Some(id) = &self.connect_account_id {
                    if !snap.accounts.iter().any(|a| &a.id == id) {
                        self.connect_account_id = None;
                    }
                }
                if let Some(rid) = &self.room_filter {
                    if !snap.rooms.iter().any(|r| &r.room_id == rid) {
                        self.room_filter = None;
                    }
                }
                if let Some(id) = &self.cookie_target {
                    if !snap.accounts.iter().any(|a| &a.id == id) {
                        self.cookie_target = None;
                    }
                }
                let snap_for_conn = snap.clone();
                self.snapshot = Some(snap);
                self.update_connecting(&snap_for_conn);
            }
            UiMessage::Event(mut ev) => {
                compact_ui_event(&mut ev);
                let filter = self.ui_filter(cx);
                let visible = event_visible(&filter, &ev);
                // 过滤前保留原始事件（默认 10000 条）；过滤后的显示条数在 render_feed 截断
                self.events.push_back(ev);
                while self.events.len() > self.raw_limit {
                    self.events.pop_front();
                }
                // 只有用户确实离开了底部才停止跟随；真正贴底时由 render_feed 在渲染阶段
                // 调 scroll_to_bottom（在输入事件处理完之后），避免把 GPUI 的
                // scroll_to_bottom 标记提前置位、下一帧又覆盖用户的向上滚动。
                let at_bottom = {
                    let h = &self.feed_scroll;
                    h.max_offset().y + h.offset().y <= px(1.)
                };
                if !at_bottom {
                    self.feed_at_bottom = false;
                }
                if !self.feed_at_bottom && visible {
                    self.unread_events += 1;
                }
            }
            UiMessage::Toast { kind, text } => {
                if kind == "error" {
                    if let Some(c) = self.connecting.as_mut() {
                        if c.done.is_none()
                            && (text.contains("房间")
                                || text.contains("连接")
                                || text.contains("账号"))
                        {
                            c.done = Some((false, text.clone()));
                            c.dismiss_at = Some(Instant::now() + Duration::from_millis(3500));
                        }
                    }
                }
                self.toast = Some((kind, text));
            }
            UiMessage::TestStatus { text, state } => {
                self.test_status = text;
                self.test_dot = state;
            }
            UiMessage::TestSystem { kind, text } => {
                let time = chrono::Local::now().format("%H:%M:%S").to_string();
                self.test_lines.push_back(TestLine::System { time, text, kind });
                while self.test_lines.len() > 300 {
                    self.test_lines.pop_front();
                }
                self.test_scroll.scroll_to_bottom();
            }
            UiMessage::TestEvent(v) => {
                if let Ok(ev) = serde_json::from_value::<DanmakuEvent>(v) {
                    self.test_lines.push_back(TestLine::Event(ev));
                    while self.test_lines.len() > 300 {
                        self.test_lines.pop_front();
                    }
                    self.test_scroll.scroll_to_bottom();
                }
            }
            UiMessage::TestClear => {
                self.test_lines.clear();
            }
        }
    }

    fn update_connecting(&mut self, snap: &AppSnapshot) {
        let Some(c) = self.connecting.as_mut() else {
            return;
        };
        let now = Instant::now();
        if let Some(at) = c.dismiss_at {
            if now >= at {
                self.connecting = None;
            }
            return;
        }
        let Some(room) = snap.rooms.iter().find(|r| r.room_id == c.room_id) else {
            if now.duration_since(c.started) > Duration::from_secs(45) {
                c.done = Some((false, "连接超时（45s）：直播间可能未开播或网络异常".into()));
                c.dismiss_at = Some(now + Duration::from_millis(3000));
            }
            return;
        };
        let progress = room.progress.as_ref();
        let fresh = progress
            .map(|p| p.ts >= c.started_ms - 1000)
            .unwrap_or(false);
        let live = room.status == "live" || progress.map(|p| p.step == "live").unwrap_or(false);
        if live {
            c.done = Some((true, String::new()));
            c.dismiss_at = Some(now + Duration::from_millis(1200));
            return;
        }
        let failed = fresh && (room.status == "error" || progress.map(|p| p.step == "error").unwrap_or(false));
        if failed {
            let msg = room
                .error
                .clone()
                .or_else(|| progress.and_then(|p| p.detail.clone()))
                .unwrap_or_else(|| "连接失败，请稍后重试".to_string());
            c.done = Some((false, msg));
            c.dismiss_at = Some(now + Duration::from_millis(3500));
            return;
        }
        if now.duration_since(c.started) > Duration::from_secs(45) {
            c.done = Some((false, "连接超时（45s）：直播间可能未开播或网络异常".into()));
            c.dismiss_at = Some(now + Duration::from_millis(3000));
        }
    }

    fn save_filters(&self, cx: &App) {
        let settings = UiSettings {
            type_checked: self.type_checked.to_vec(),
            include_hidden: self.include_hidden,
            min_pay: self.min_pay_input.read(cx).value().to_string(),
            min_fans: self.min_fans_input.read(cx).value().to_string(),
            min_diamond: self.min_diamond_input.read(cx).value().to_string(),
            raw_limit: self.raw_limit.to_string(),
            visible_limit: self.visible_limit.to_string(),
        };
        save_ui_settings(&settings);
    }

    fn queue_save_window_state(&mut self, cx: &mut Context<Self>) {
        // 拖动 / 缩放时 bounds 变化很频繁，合并成 300ms 内的最后一次再落盘
        self._window_save_task = Some(cx.spawn(async move |this, cx| {
            cx.background_executor()
                .timer(Duration::from_millis(300))
                .await;
            let _ = this.update(cx, |this, _| {
                if let Some(state) = &this.window_state {
                    save_window_settings(state);
                }
            });
        }));
    }

    fn bump_threshold(
        &mut self,
        which: usize,
        delta: i64,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) {
        let input = match which {
            0 => self.min_pay_input.clone(),
            1 => self.min_fans_input.clone(),
            _ => self.min_diamond_input.clone(),
        };
        let current = input
            .read(cx)
            .value()
            .trim()
            .parse::<i64>()
            .unwrap_or(0);
        let next = (current + delta).max(0);
        let text = if next == 0 {
            String::new()
        } else {
            next.to_string()
        };
        input.update(cx, |state, cx| state.set_value(text, window, cx));
        self.save_filters(cx);
        cx.notify();
    }

    fn ui_filter(&self, cx: &App) -> EventFilter {
        let parse_input = |input: &Entity<InputState>| -> Option<u64> {
            let value = input.read(cx).value();
            parse_threshold(Some(value.as_ref()))
        };
        let selected_types: Vec<DanmakuEventType> = DanmakuEventType::ALL
            .iter()
            .enumerate()
            .filter(|(i, _)| self.type_checked[*i])
            .map(|(_, t)| *t)
            .collect();
        EventFilter {
            room_id: self.room_filter.clone(),
            types: Some(selected_types),
            min_pay_level: parse_input(&self.min_pay_input),
            min_fans_level: parse_input(&self.min_fans_input),
            min_gift_diamond: parse_input(&self.min_diamond_input),
            exclude_hidden_level: !self.include_hidden,
        }
    }

    fn visible_events<'a>(&'a self, cx: &App) -> Vec<&'a DanmakuEvent> {
        let filter = self.ui_filter(cx);
        let mut visible: Vec<&DanmakuEvent> = self
            .events
            .iter()
            .filter(|ev| event_visible(&filter, ev))
            .collect();
        // 过滤后只保留最新的 visible_limit 条（默认 800）
        if visible.len() > self.visible_limit {
            let skip = visible.len() - self.visible_limit;
            visible.drain(..skip);
        }
        visible
    }

    fn find_match_rows(&self, cx: &App) -> Vec<usize> {
        let needle = self.find_query.trim().to_lowercase();
        if needle.is_empty() {
            return Vec::new();
        }
        self.visible_events(cx)
            .iter()
            .enumerate()
            .filter_map(|(ix, ev)| event_matches_query(ev, &needle).then_some(ix))
            .collect()
    }

    fn open_find(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.active_tab = ViewTab::Monitor;
        self.find_open = true;
        self.find_input.update(cx, |state, cx| {
            state.focus(window, cx);
            state.select_all(window, cx);
        });
        cx.notify();
    }

    fn close_find(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        self.find_open = false;
        self.find_current = 0;
        window.blur(cx);
        cx.notify();
    }

    fn on_find_query_changed(&mut self, cx: &mut Context<Self>) {
        self.find_current = 0;
        if self.find_open {
            let matches = self.find_match_rows(cx);
            if let Some(&row) = matches.first() {
                self.feed_at_bottom = false;
                self.feed_scroll.scroll_to_item(row);
            }
        }
        cx.notify();
    }

    fn find_step(&mut self, delta: i64, window: &mut Window, cx: &mut Context<Self>) {
        let matches = self.find_match_rows(cx);
        if matches.is_empty() {
            self.find_current = 0;
        } else {
            let len = matches.len() as i64;
            let cur = self.find_current.min(matches.len() - 1) as i64;
            let next = (cur + delta).rem_euclid(len) as usize;
            self.find_current = next;
            self.feed_at_bottom = false;
            self.feed_scroll.scroll_to_item(matches[next]);
        }
        if self.find_open {
            self.find_input.update(cx, |state, cx| state.focus(window, cx));
        }
        cx.notify();
    }

    // ------------------------------------------------------------ 可复用样式组件

    fn section_title(&self, title: &str) -> AnyElement {
        div()
            .text_size(px(13.))
            .font_weight(FontWeight::SEMIBOLD)
            .text_color(rgb(MUTED))
            .child(title.to_string())
            .into_any_element()
    }

    fn card_btn(
        &self,
        id: impl Into<ElementId>,
        label: impl Into<SharedString>,
        kind: BtnKind,
    ) -> Stateful<Div> {
        let label: SharedString = label.into();
        let (bg, hover, fg) = match kind {
            BtnKind::Primary => (ACCENT, ACCENT_HOVER, BTN_TEXT),
            BtnKind::Ghost => (GHOST_BG, GHOST_HOVER, TEXT),
            BtnKind::Danger => (DANGER_BG, DANGER_HOVER, DANGER_TEXT),
        };
        div()
            .id(id)
            .flex()
            .items_center()
            .justify_center()
            .flex_shrink_0()
            .cursor_pointer()
            .px(px(10.))
            .py(px(3.))
            .rounded(px(6.))
            .bg(rgb(bg))
            .hover(move |style| style.bg(rgb(hover)))
            .text_color(rgb(fg))
            .text_size(px(11.))
            .line_height(px(12.))
            .font_weight(FontWeight::MEDIUM)
            .child(label)
    }

    fn main_btn(&self, id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
        let label: SharedString = label.into();
        div()
            .id(id)
            .flex()
            .items_center()
            .justify_center()
            .flex_shrink_0()
            .cursor_pointer()
            .px(px(14.))
            .py(px(8.))
            .rounded(px(8.))
            .bg(rgb(ACCENT))
            .hover(|style| style.bg(rgb(ACCENT_HOVER)))
            .text_color(rgb(BTN_TEXT))
            .text_size(px(13.))
            .line_height(px(15.))
            .font_weight(FontWeight::MEDIUM)
            .child(label)
    }

    fn ghost_box_btn(&self, id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
        let label: SharedString = label.into();
        div()
            .id(id)
            .flex()
            .items_center()
            .justify_center()
            .flex_shrink_0()
            .cursor_pointer()
            .px(px(10.))
            .py(px(4.))
            .rounded(px(8.))
            .bg(rgb(GHOST_BG))
            .hover(|style| style.bg(rgb(GHOST_HOVER)))
            .text_color(rgb(TEXT))
            .text_size(px(12.))
            .line_height(px(15.))
            .font_weight(FontWeight::MEDIUM)
            .child(label)
    }

    fn roompill(&self, text: impl Into<SharedString>) -> Div {
        let text: SharedString = text.into();
        div()
            .flex_shrink_0()
            .px(px(6.))
            .py(px(1.))
            .rounded(px(10.))
            .bg(rgb(PILL_BG))
            .text_color(rgb(PILL_FG))
            .text_size(px(10.))
            .line_height(px(11.))
            .font_family("Consolas")
            .child(text)
    }

    fn small_chip(
        &self,
        text: impl Into<SharedString>,
        bg: u32,
        fg: u32,
        border: Option<u32>,
    ) -> AnyElement {
        let text: SharedString = text.into();
        div()
            .flex_shrink_0()
            .px(px(5.))
            .py(px(2.))
            .rounded(px(4.))
            .bg(rgb(bg))
            .when_some(border, |el, color| el.border_1().border_color(rgb(color)))
            .text_color(rgb(fg))
            .text_size(px(10.))
            .line_height(px(10.))
            .font_weight(FontWeight::BOLD)
            .child(text)
            .into_any_element()
    }

    fn avatar_circle(&self, initial: char, size: f32) -> Div {
        div()
            .flex_shrink_0()
            .w(px(size))
            .h(px(size))
            .rounded(px(size / 2.))
            .bg(rgb(ACCENT))
            .flex()
            .items_center()
            .justify_center()
            .text_color(rgb(0xFFFFFF))
            .font_weight(FontWeight::SEMIBOLD)
            .text_size(px(size * 0.375))
            .child(initial.to_string())
    }

    fn avatar_image(&self, url: Option<&str>, initial: char, size: f32) -> AnyElement {
        let url = url.map(str::trim).filter(|u| !u.is_empty());
        match url {
            Some(u) => {
                let src: SharedString = u.to_string().into();
                div()
                    .relative()
                    .flex_shrink_0()
                    .w(px(size))
                    .h(px(size))
                    .child(
                        self.avatar_circle(initial, size)
                            .absolute()
                            .top_0()
                            .left_0(),
                    )
                    .child(
                        img(src)
                            .absolute()
                            .top_0()
                            .left_0()
                            .w(px(size))
                            .h(px(size))
                            .rounded(px(size / 2.))
                            .object_fit(ObjectFit::Cover),
                    )
                    .into_any_element()
            }
            None => self.avatar_circle(initial, size).into_any_element(),
        }
    }

    fn status_pill(&self, text: &str, bg: u32, fg: u32) -> AnyElement {
        div()
            .px(px(8.))
            .py(px(2.))
            .rounded(px(20.))
            .bg(rgb(bg))
            .text_color(rgb(fg))
            .text_size(px(11.))
            .line_height(px(11.))
            .child(text.to_string())
            .into_any_element()
    }

    fn trash_btn(&self, id: impl Into<ElementId>, label: impl Into<SharedString>) -> Stateful<Div> {
        let _ = self;
        let label: SharedString = label.into();
        div()
            .id(id)
            .flex()
            .items_center()
            .justify_center()
            .flex_shrink_0()
            .cursor_pointer()
            .px(px(10.))
            .py(px(3.))
            .rounded(px(6.))
            .bg(rgb(DANGER_BG))
            .hover(|style| style.bg(rgb(DANGER_HOVER)))
            .text_color(rgb(DANGER_TEXT))
            .text_size(px(11.))
            .font_weight(FontWeight::MEDIUM)
            .child(label)
    }

    // ------------------------------------------------------------ 顶栏

    fn render_header(&self, cx: &mut Context<Self>) -> AnyElement {
        let snap = self.snapshot.as_ref();
        let stats: Vec<(&str, String)> = match snap {
            Some(s) => vec![
                ("WS 客户端", s.server.ws_clients.to_string()),
                (
                    "累计事件",
                    thousand_sep(s.server.total_published as i64),
                ),
                ("事件/分", format!("{:.0}", self.event_rate)),
                ("房间", s.rooms.len().to_string()),
            ],
            None => vec![],
        };
        let stats_row = div()
            .flex()
            .items_center()
            .gap_3()
            .flex_wrap()
            .children(stats.into_iter().map(|(label, value)| {
                div()
                    .flex()
                    .items_center()
                    .gap(px(4.))
                    .child(div().text_size(px(12.)).text_color(rgb(MUTED)).child(label))
                    .child(
                        div()
                            .text_size(px(14.))
                            .font_weight(FontWeight::BOLD)
                            .text_color(rgb(TEXT))
                            .child(value),
                    )
            }));
        let title = div()
            .flex()
            .items_center()
            .text_size(px(18.))
            .font_weight(FontWeight::SEMIBOLD)
            .child(div().text_color(rgb(TEXT)).child("抖音 "))
            .child(div().text_color(rgb(ACCENT_DARK)).child("弹幕中台"));
        let left = div()
            .flex()
            .items_center()
            .gap_4()
            .child(img(SharedString::from("logo.png")).w(px(120.)).h(px(30.)))
            .child(title)
            .child(stats_row);

        let monitor_active = self.active_tab == ViewTab::Monitor;
        let tab_monitor = div()
            .id("tab-monitor")
            .px(px(16.))
            .py(px(6.))
            .rounded(px(8.))
            .cursor_pointer()
            .text_size(px(13.))
            .font_weight(FontWeight::MEDIUM)
            .when(monitor_active, |el| {
                el.bg(rgb(CARD)).text_color(rgb(TEXT)).shadow_xs()
            })
            .when(!monitor_active, |el| el.text_color(rgb(MUTED)))
            .child("实时监控")
            .on_click(cx.listener(|this, _, _, cx| {
                this.active_tab = ViewTab::Monitor;
                cx.notify();
            }));
        let tab_docs = div()
            .id("tab-docs")
            .px(px(16.))
            .py(px(6.))
            .rounded(px(8.))
            .cursor_pointer()
            .text_size(px(13.))
            .font_weight(FontWeight::MEDIUM)
            .when(!monitor_active, |el| {
                el.bg(rgb(CARD)).text_color(rgb(TEXT)).shadow_xs()
            })
            .when(monitor_active, |el| el.text_color(rgb(MUTED)))
            .child("对接演示")
            .on_click(cx.listener(|this, _, _, cx| {
                this.active_tab = ViewTab::Docs;
                cx.notify();
            }));
        let tabs = div()
            .flex()
            .items_center()
            .gap(px(4.))
            .bg(rgb(0xEEEEEE))
            .rounded(px(10.))
            .p(px(3.))
            .child(tab_monitor)
            .child(tab_docs);
        let github = div()
            .id("github-link")
            .flex()
            .items_center()
            .flex_shrink_0()
            .cursor_pointer()
            .child(
                svg()
                    .path("github.svg")
                    .w(px(22.))
                    .h(px(22.))
                    .text_color(rgb(MUTED)),
            )
            .on_click(cx.listener(|_, _, _, cx| {
                cx.open_url("https://github.com/ymstar/dyhub");
            }));
        let right = div()
            .flex()
            .items_center()
            .gap_4()
            .flex_shrink_0()
            .child(tabs)
            .child(github);
        div()
            .flex()
            .items_center()
            .justify_between()
            .gap_4()
            .flex_wrap()
            .px(px(20.))
            .py(px(12.))
            .bg(rgb(CARD))
            .border_b_1()
            .border_color(rgb(BORDER))
            .child(left)
            .child(right)
            .into_any_element()
    }

    // ------------------------------------------------------------ 左侧栏

    fn render_sidebar(&self, cx: &mut Context<Self>) -> AnyElement {
        let mut children: Vec<AnyElement> = Vec::new();
        if let Some(snap) = &self.snapshot {
            if snap.server.status == "error" {
                let msg = snap.server.error.clone().unwrap_or_default();
                children.push(
                    div()
                        .p_2()
                        .rounded(px(8.))
                        .border_1()
                        .border_color(rgb(0xF3DADA))
                        .bg(rgb(0xFDF0F0))
                        .text_color(rgb(DANGER_TEXT))
                        .text_size(px(12.))
                        .child(format!(
                            "管理 API 端口 {} 启动失败：{}（界面仍可使用）",
                            snap.server.port, msg
                        ))
                        .into_any_element(),
                );
            }
        }
        children.push(self.render_accounts(cx));
        children.push(
            div()
                .h(px(1.))
                .w_full()
                .flex_shrink_0()
                .bg(rgb(BORDER))
                .into_any_element(),
        );
        children.push(self.render_connect_section(cx));
        children.push(self.render_rooms(cx));
        children.push(self.render_filters(cx));
        children.push(self.render_view_rooms(cx));
        div()
            .w(px(320.))
            .flex_shrink_0()
            .h_full()
            .relative()
            .flex()
            .bg(rgb(CARD))
            .border_r_1()
            .border_color(rgb(BORDER))
            .child(
                div()
                    .id("sidebar")
                    .flex_1()
                    .min_w(px(0.))
                    .h_full()
                    .flex()
                    .flex_col()
                    .gap_4()
                    .pt(px(16.))
                    .pb(px(16.))
                    .pl(px(16.))
                    .pr(px(32.))
                    .overflow_y_scroll()
                    .overflow_x_hidden()
                    .track_scroll(&self.sidebar_scroll)
                    .children(children),
            )
            .child(
                Scrollbar::vertical(&self.sidebar_scroll)
                    .id("sidebar-scrollbar")
                    .mode(ScrollbarMode::Always)
                    .viewport_from_layout(),
            )
            .into_any_element()
    }

    fn render_accounts(&self, cx: &mut Context<Self>) -> AnyElement {
        let accounts: Vec<AccountStatus> = self
            .snapshot
            .as_ref()
            .map(|s| s.accounts.clone())
            .unwrap_or_default();
        let login = self.snapshot.as_ref().map(|s| s.login.clone());

        let mut section = div()
            .flex()
            .flex_col()
            .gap_2()
            .child(
                div()
                    .flex()
                    .items_center()
                    .justify_between()
                    .child(self.section_title("账号管理"))
                    .child(
                        self.card_btn("account-new", "+ 新建", BtnKind::Primary)
                            .px(px(8.))
                            .py(px(2.))
                            .on_click(cx.listener(|this, _, _, cx| {
                                this.creating_account = !this.creating_account;
                                cx.notify();
                            })),
                    ),
            );

        if self.creating_account {
            let ok_btn = self
                .card_btn("account-create-ok", "创建", BtnKind::Primary)
                .on_click(cx.listener(|this, _, window, cx| {
                    let name = this.account_name_input.read(cx).value().to_string();
                    if name.trim().is_empty() {
                        this.toast = Some(("error".into(), "账号名称不能为空".into()));
                    } else {
                        this.backend.create_account(name);
                        this.creating_account = false;
                        this.account_name_input
                            .update(cx, |input, cx| input.set_value("", window, cx));
                    }
                    cx.notify();
                }));
            let cancel_btn = self
                .card_btn("account-create-cancel", "取消", BtnKind::Ghost)
                .on_click(cx.listener(|this, _, window, cx| {
                    this.creating_account = false;
                    this.account_name_input
                        .update(cx, |input, cx| input.set_value("", window, cx));
                    cx.notify();
                }));
            section = section.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .flex_1()
                            .min_w(px(0.))
                            .child(Input::new(&self.account_name_input).w_full().min_w(px(0.))),
                    )
                    .child(ok_btn)
                    .child(cancel_btn),
            );
        }

        let mut list = div().flex().flex_col().gap_2().w_full();
        if accounts.is_empty() {
            list = list.child(
                div()
                    .w_full()
                    .flex()
                    .justify_center()
                    .py_3()
                    .text_size(px(12.))
                    .text_color(rgb(MUTED))
                    .child("暂无账号，点击「新建」创建"),
            );
        }
        for acc in &accounts {
            let login_active_here = login
                .as_ref()
                .map(|l| l.status == "opening" || l.status == "waiting")
                .unwrap_or(false)
                && self.login_account_id.as_deref() == Some(acc.id.as_str());

            let dot_color = if acc.has_login {
                SUCCESS_TEXT
            } else if acc.has_cookie {
                WARN_TEXT
            } else {
                0xCCCCCC
            };
            let mut name_row = div()
                .flex()
                .items_center()
                .gap(px(4.))
                .child(div().w(px(7.)).h(px(7.)).rounded(px(4.)).bg(rgb(dot_color)))
                .child(
                    div()
                        .text_size(px(13.))
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_color(rgb(TEXT))
                        .child(acc.name.clone()),
                );
            if acc.name == "默认" {
                name_row = name_row.child(self.roompill("默认"));
            }
            let mut foot = div()
                .flex()
                .items_center()
                .gap(px(4.))
                .flex_wrap()
                .text_size(px(11.))
                .text_color(rgb(MUTED))
                .child(if acc.has_login {
                    "已登录"
                } else if acc.has_cookie {
                    "游客 cookie"
                } else {
                    "无 cookie"
                });
            if acc.has_cookie {
                if let Some(ms) = acc.cookie_expires_at {
                    let (txt, expired) = format_expiry(ms);
                    foot = foot.child(
                        div()
                            .text_color(rgb(if expired { DANGER_TEXT } else { MUTED }))
                            .child(txt),
                    );
                } else {
                    foot = foot.child(div().text_color(rgb(MUTED)).child("过期时间未知"));
                }
            }
            let left = div()
                .flex_1()
                .min_w(px(0.))
                .flex()
                .flex_col()
                .gap(px(2.))
                .child(name_row)
                .child(foot);

            let mut actions = div()
                .flex()
                .items_center()
                .gap(px(4.))
                .flex_wrap()
                .justify_end();

            if !acc.has_login && !login_active_here {
                let acc_id = acc.id.clone();
                actions = actions.child(
                    self.card_btn(format!("acc-login-{}", acc.id), "登录", BtnKind::Primary)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.login_account_id = Some(acc_id.clone());
                            this.login_seen_non_idle = true;
                            this.backend.start_login(acc_id.clone());
                            cx.notify();
                        })),
                );
            }
            let acc_id_import = acc.id.clone();
            actions = actions.child(
                self.card_btn(format!("acc-import-{}", acc.id), "导入 Cookie", BtnKind::Ghost)
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.cookie_target = Some(acc_id_import.clone());
                        cx.notify();
                    })),
            );
            if acc.has_cookie {
                let acc_id_clear = acc.id.clone();
                actions = actions.child(
                    self.card_btn(format!("acc-clear-{}", acc.id), "清除", BtnKind::Ghost)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.backend.clear_cookie(acc_id_clear.clone());
                            cx.notify();
                        })),
                );
            }
            let acc_id_del = acc.id.clone();
            actions = actions.child(
                self.card_btn(format!("acc-del-{}", acc.id), "×", BtnKind::Danger)
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.backend.delete_account(acc_id_del.clone());
                        if this.connect_account_id.as_deref() == Some(acc_id_del.as_str()) {
                            this.connect_account_id = None;
                        }
                        if this.cookie_target.as_deref() == Some(acc_id_del.as_str()) {
                            this.cookie_target = None;
                        }
                        cx.notify();
                    })),
            );

            list = list.child(
                div()
                    .w_full()
                    .flex()
                    .items_center()
                    .justify_between()
                    .gap_2()
                    .border_1()
                    .border_color(rgb(BORDER))
                    .rounded(px(10.))
                    .px(px(12.))
                    .py(px(10.))
                    .child(left)
                    .child(actions),
            );
        }
        section = section.child(list);

        // 导入 Cookie 内联输入
        if let Some(target) = &self.cookie_target {
            let target_name = accounts
                .iter()
                .find(|a| &a.id == target)
                .map(|a| a.name.clone())
                .unwrap_or_default();
            let ok_btn = self
                .card_btn("cookie-import-ok", "确认", BtnKind::Primary)
                .on_click(cx.listener(|this, _, window, cx| {
                    let cookie = this.cookie_input.read(cx).value().to_string();
                    this.submit_cookie(cookie, window, cx);
                }));
            let cancel_btn = self
                .card_btn("cookie-import-cancel", "取消", BtnKind::Ghost)
                .on_click(cx.listener(|this, _, window, cx| {
                    this.cookie_target = None;
                    this.cookie_input
                        .update(cx, |input, cx| input.set_value("", window, cx));
                    cx.notify();
                }));
            section = section.child(
                div()
                    .flex()
                    .flex_col()
                    .gap_2()
                    .p_2()
                    .border_1()
                    .border_color(rgb(BORDER))
                    .rounded(px(8.))
                    .bg(rgb(0xFAFAF8))
                    .child(
                        div()
                            .text_size(px(11.))
                            .text_color(rgb(MUTED))
                            .child(format!("导入 Cookie 到「{}」", target_name)),
                    )
                    .child(Input::new(&self.cookie_input).w_full().min_w(px(0.)))
                    .child(
                        div()
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(ok_btn)
                            .child(cancel_btn),
                    ),
            );
        }

        // 网页登录状态框（样式对齐 Web #loginBox）
        if let Some(login) = &login {
            if login.status != "idle" {
                if let Some(message) = login.message.as_ref().filter(|m| !m.is_empty()) {
                    let active = login.status == "opening" || login.status == "waiting";
                    let color = match login.status.as_str() {
                        "error" | "expired" => DANGER_TEXT,
                        "success" => SUCCESS_TEXT,
                        _ => TEXT,
                    };
                    let cancel_btn = self.ghost_box_btn(
                        "login-cancel",
                        if active { "取消" } else { "关闭" },
                    )
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.backend.cancel_login();
                        this.login_account_id = None;
                        this.login_seen_non_idle = false;
                        cx.notify();
                    }));
                    section = section.child(
                        div()
                            .mt(px(2.))
                            .flex()
                            .items_center()
                            .gap_2()
                            .px(px(10.))
                            .py(px(8.))
                            .border_1()
                            .border_color(rgb(BORDER))
                            .rounded(px(8.))
                            .child(
                                div()
                                    .flex_1()
                                    .text_size(px(12.))
                                    .line_height(px(18.))
                                    .text_color(rgb(color))
                                    .child(message.clone()),
                            )
                            .child(cancel_btn),
                    );
                }
            }
        }

        section.into_any_element()
    }

    fn render_connect_section(&self, cx: &mut Context<Self>) -> AnyElement {
        let accounts: Vec<AccountStatus> = self
            .snapshot
            .as_ref()
            .map(|s| s.accounts.clone())
            .unwrap_or_default();
        let selected_label = match &self.connect_account_id {
            Some(id) => accounts
                .iter()
                .find(|a| &a.id == id)
                .map(|a| a.name.clone())
                .unwrap_or_else(|| "默认账号".to_string()),
            None => "默认账号".to_string(),
        };
        let trigger = div()
            .id("account-select")
            .flex_1()
            .min_w(px(0.))
            .flex()
            .items_center()
            .justify_between()
            .gap_2()
            .cursor_pointer()
            .px(px(8.))
            .py(px(6.))
            .border_1()
            .border_color(rgb(if self.account_picker_open {
                ACCENT_DARK
            } else {
                BORDER
            }))
            .rounded(px(8.))
            .bg(rgb(CARD))
            .text_size(px(12.))
            .text_color(rgb(TEXT))
            .child(div().min_w(px(0.)).overflow_hidden().text_ellipsis().child(selected_label))
            .child(div().flex_shrink_0().text_size(px(10.)).text_color(rgb(MUTED)).child("▾"))
            .on_click(cx.listener(|this, _, _, cx| {
                this.account_picker_open = !this.account_picker_open;
                this.room_picker_open = false;
                cx.notify();
            }));

        let mut section = div()
            .flex()
            .flex_col()
            .gap_2()
            .child(self.section_title("连接直播间"))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .flex_1()
                            .min_w(px(0.))
                            .child(Input::new(&self.room_input).w_full().min_w(px(0.))),
                    )
                    .child(self.main_btn("room-connect", "连接").on_click(
                        cx.listener(|this, _, window, cx| {
                            let raw = this.room_input.read(cx).value().to_string();
                            this.submit_connect(raw, window, cx);
                        }),
                    )),
            )
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().text_size(px(12.)).text_color(rgb(MUTED)).child("账号"))
                    .child(trigger),
            );

        if self.account_picker_open {
            let mut options: Vec<AnyElement> = Vec::new();
            let is_default = self.connect_account_id.is_none();
            options.push(
                div()
                    .id("account-opt-default")
                    .px(px(8.))
                    .py(px(6.))
                    .cursor_pointer()
                    .text_size(px(12.))
                    .text_color(rgb(if is_default { ACCENT_DARK } else { TEXT }))
                    .hover(|s| s.bg(rgb(FILTER_BG)))
                    .child("默认账号")
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.connect_account_id = None;
                        this.account_picker_open = false;
                        cx.notify();
                    }))
                    .into_any_element(),
            );
            for acc in accounts.iter().filter(|a| a.name != "默认") {
                let selected = self.connect_account_id.as_deref() == Some(acc.id.as_str());
                let label = if acc.has_login {
                    acc.name.clone()
                } else {
                    format!("{}（未登录）", acc.name)
                };
                let acc_id = acc.id.clone();
                options.push(
                    div()
                        .id(format!("account-opt-{}", acc.id))
                        .px(px(8.))
                        .py(px(6.))
                        .cursor_pointer()
                        .text_size(px(12.))
                        .text_color(rgb(if selected { ACCENT_DARK } else { TEXT }))
                        .hover(|s| s.bg(rgb(FILTER_BG)))
                        .child(label)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.connect_account_id = Some(acc_id.clone());
                            this.account_picker_open = false;
                            cx.notify();
                        }))
                        .into_any_element(),
                );
            }
            section = section.child(
                div()
                    .flex()
                    .flex_col()
                    .border_1()
                    .border_color(rgb(BORDER))
                    .rounded(px(8.))
                    .bg(rgb(CARD))
                    .overflow_hidden()
                    .children(options),
            );
        }

        section
            .child(
                div()
                    .text_size(px(10.))
                    .text_color(rgb(MUTED))
                    .child("多账号不能同时订阅同一直播间"),
            )
            .into_any_element()
    }

    fn render_rooms(&self, cx: &mut Context<Self>) -> AnyElement {
        let rooms: Vec<RoomInfo> = self
            .snapshot
            .as_ref()
            .map(|s| s.rooms.clone())
            .unwrap_or_default();
        let accounts: Vec<AccountStatus> = self
            .snapshot
            .as_ref()
            .map(|s| s.accounts.clone())
            .unwrap_or_default();

        let mut list = div().flex().flex_col().gap_2().w_full();
        for room in &rooms {
            let (st_text, st_bg, st_fg): (String, u32, u32) = match room.status.as_str() {
                "live" => ("直播中".to_string(), 0xD9F0E3, SUCCESS_TEXT),
                "connecting" => ("连接中".to_string(), 0xFDF0D5, WARN_TEXT),
                "stopped" => ("已停止".to_string(), 0xE8E8EE, 0x6B6B78),
                "closed" => ("已关闭".to_string(), 0xF3DADA, DANGER_TEXT),
                "error" => ("连接失败".to_string(), 0xF3DADA, DANGER_TEXT),
                other => (other.to_string(), 0xE8E8EE, 0x6B6B78),
            };
            let nick = room
                .meta
                .as_ref()
                .map(|m| m.nickname.trim())
                .filter(|n| !n.is_empty())
                .map(|n| n.to_string())
                .unwrap_or_else(|| "未知主播".to_string());
            let initial = nick.chars().next().unwrap_or('?');
            let avatar_url = room
                .meta
                .as_ref()
                .map(|m| m.avatar.trim().to_string())
                .filter(|a| !a.is_empty());
            let meta_title = room
                .meta
                .as_ref()
                .map(|m| m.title.trim())
                .filter(|t| !t.is_empty())
                .map(|t| t.to_string());
            let account_badge = room.account_id.as_ref().map(|id| {
                accounts
                    .iter()
                    .find(|a| &a.id == id)
                    .map(|a| a.name.clone())
                    .unwrap_or_else(|| id.chars().take(8).collect())
            });

            let pulse = if room.status == "connecting" {
                let t = (now_ms() % 1600) as f32 / 1600.0;
                0.45 + 0.55 * (1.0 - (2.0 * t - 1.0).abs())
            } else {
                1.0
            };
            let status_pill = div()
                .flex_shrink_0()
                .opacity(pulse)
                .child(self.status_pill(&st_text, st_bg, st_fg));
            // 第一行：头像 + 昵称（占满剩余宽度，过长自动换行，不再提前省略）+ 状态
            let name_line = div()
                .flex()
                .items_start()
                .gap(px(4.))
                .w_full()
                .min_w(px(0.))
                .child(
                    div()
                        .flex_1()
                        .min_w(px(0.))
                        .text_size(px(13.))
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_color(rgb(TEXT))
                        .child(nick),
                )
                .child(status_pill);
            // 第二行：直播间标题（单行省略）+ 所属账号标签
            let mut sub_row = div()
                .flex()
                .items_center()
                .gap(px(6.))
                .w_full()
                .min_w(px(0.));
            let mut has_sub = false;
            if let Some(title) = meta_title {
                has_sub = true;
                sub_row = sub_row.child(
                    div()
                        .flex_1()
                        .min_w(px(0.))
                        .overflow_hidden()
                        .whitespace_nowrap()
                        .text_ellipsis()
                        .text_size(px(11.))
                        .text_color(rgb(MUTED))
                        .child(title),
                );
            }
            if let Some(badge) = account_badge {
                has_sub = true;
                sub_row = sub_row.child(self.roompill(badge));
            }
            let mut info_col = div()
                .flex_1()
                .min_w(px(0.))
                .flex()
                .flex_col()
                .gap(px(2.))
                .child(name_line);
            if has_sub {
                info_col = info_col.child(sub_row);
            }
            let top_row = div()
                .flex()
                .items_start()
                .gap_2()
                .w_full()
                .min_w(px(0.))
                .child(self.avatar_image(avatar_url.as_deref(), initial, 32.))
                .child(info_col);
            let foot = div()
                .flex_1()
                .min_w(px(0.))
                .flex()
                .items_center()
                .gap(px(6.))
                .text_size(px(11.))
                .text_color(rgb(MUTED))
                .child(
                    div()
                        .flex_shrink_0()
                        .text_size(px(11.))
                        .text_color(rgb(PILL_FG))
                        .font_family("Consolas")
                        .child(room.room_id.clone()),
                )
                .child("·")
                .child(
                    div()
                        .min_w(px(0.))
                        .overflow_hidden()
                        .whitespace_nowrap()
                        .text_ellipsis()
                        .child(format!(
                            "{} 条消息",
                            thousand_sep(room.stats.msg_count as i64)
                        )),
                );

            let mut right_btns = div().flex().items_center().gap(px(4.));
            let is_running = room.status == "connecting" || room.status == "live";
            if is_running {
                let rid = room.room_id.clone();
                right_btns = right_btns.child(
                    self.card_btn(format!("room-stop-{}", room.room_id), "停止", BtnKind::Danger)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            cx.stop_propagation();
                            this.backend.disconnect_room(rid.clone());
                            cx.notify();
                        })),
                );
            } else if room.status == "stopped" || room.status == "closed" {
                let rid = room.room_id.clone();
                let acc = room
                    .account_id
                    .clone()
                    .or_else(|| self.connect_account_id.clone());
                right_btns = right_btns.child(
                    self.card_btn(format!("room-start-{}", room.room_id), "连接", BtnKind::Primary)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            cx.stop_propagation();
                            this.start_connect(rid.clone(), acc.clone(), cx);
                            cx.notify();
                        })),
                );
            } else if room.status == "error" {
                let rid = room.room_id.clone();
                let acc = room
                    .account_id
                    .clone()
                    .or_else(|| self.connect_account_id.clone());
                right_btns = right_btns.child(
                    self.card_btn(format!("room-retry-{}", room.room_id), "重连", BtnKind::Primary)
                        .on_click(cx.listener(move |this, _, _, cx| {
                            cx.stop_propagation();
                            this.start_connect(rid.clone(), acc.clone(), cx);
                            cx.notify();
                        })),
                );
            }
            let rid_del = room.room_id.clone();
            right_btns = right_btns.child(
                self.card_btn(format!("room-del-{}", room.room_id), "删除", BtnKind::Danger)
                    .on_click(cx.listener(move |this, _, _, cx| {
                        cx.stop_propagation();
                        this.backend.remove_room(rid_del.clone());
                        if this.room_filter.as_deref() == Some(rid_del.as_str()) {
                            this.room_filter = None;
                        }
                        cx.notify();
                    })),
            );

            // 底部一行：房间号 / 消息数 + 操作按钮，把右上角宽度让给主播昵称
            let bottom_row = div()
                .flex()
                .items_center()
                .gap_2()
                .w_full()
                .min_w(px(0.))
                .child(foot)
                .child(right_btns);
            let is_viewing = self.room_filter.as_deref() == Some(room.room_id.as_str());
            let rid_click = room.room_id.clone();
            list = list.child(
                div()
                    .id(format!("room-item-{}", room.room_id))
                    .w_full()
                    .flex()
                    .flex_col()
                    .gap(px(8.))
                    .px(px(12.))
                    .py(px(10.))
                    .border_1()
                    .border_color(rgb(if is_viewing { ACCENT_DARK } else { BORDER }))
                    .rounded(px(10.))
                    .bg(rgb(if is_viewing { ACTIVE_BG } else { CARD }))
                    .cursor_pointer()
                    .hover(|s| s.border_color(rgb(ACCENT_DARK)).bg(rgb(0xF8FBFD)))
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.room_filter = Some(rid_click.clone());
                        this.room_picker_open = false;
                        this.account_picker_open = false;
                        cx.notify();
                    }))
                    .child(top_row)
                    .child(bottom_row),
            );
        }

        div()
            .flex()
            .flex_col()
            .gap_2()
            .child(self.section_title("已连接房间"))
            .child(list)
            .into_any_element()
    }

    fn render_filters(&self, cx: &mut Context<Self>) -> AnyElement {
        let type_boxes = DanmakuEventType::ALL
            .iter()
            .enumerate()
            .map(|(idx, kind)| {
                Checkbox::new(kind.as_str())
                    .label(kind.label())
                    .checked(self.type_checked[idx])
                    .small()
                    .bg(rgb(FILTER_BG))
                    .rounded(px(20.))
                    .px(px(10.))
                    .py(px(4.))
                    .text_color(rgb(TEXT))
                    .on_change(cx.listener(move |this, checked: &bool, _, cx| {
                        this.type_checked[idx] = *checked;
                        this.save_filters(cx);
                        cx.notify();
                    }))
                    .into_any_element()
            })
            .collect::<Vec<_>>();

        let mut lv_row = div()
            .flex()
            .items_center()
            .flex_wrap()
            .gap(px(6.));
        let pills: [(&str, &Entity<InputState>, &str, usize, &str, f32); 3] = [
            ("财富 ≥", &self.min_pay_input, "", 0, "thresh-pay", 40.),
            ("粉丝团 ≥", &self.min_fans_input, "", 1, "thresh-fans", 40.),
            ("礼物 ≥", &self.min_diamond_input, "钻", 2, "thresh-diamond", 58.),
        ];
        for (label, input, suffix, which, group, width) in pills {
            let spin_btn = |id: &'static str, icon: &'static str, delta: i64, cx: &mut Context<Self>| {
                div()
                    .id(id)
                    .flex_1()
                    .w_full()
                    .flex()
                    .items_center()
                    .justify_center()
                    .cursor_pointer()
                    .text_color(rgb(0x808080))
                    .hover(|s| s.bg(rgb(0xD9D9D9)).text_color(rgb(0x333333)))
                    .child(
                        svg()
                            .path(icon)
                            .w(px(8.))
                            .h(px(5.))
                            .text_color(rgb(0x808080)),
                    )
                    .on_click(cx.listener(move |this, _, window, cx| {
                        this.bump_threshold(which, delta, window, cx);
                    }))
            };
            let (up_id, down_id, up_icon, down_icon) = match which {
                0 => (
                    "thresh-pay-up",
                    "thresh-pay-down",
                    "spinner-up.svg",
                    "spinner-down.svg",
                ),
                1 => (
                    "thresh-fans-up",
                    "thresh-fans-down",
                    "spinner-up.svg",
                    "spinner-down.svg",
                ),
                _ => (
                    "thresh-diamond-up",
                    "thresh-diamond-down",
                    "spinner-up.svg",
                    "spinner-down.svg",
                ),
            };
            let up = spin_btn(up_id, up_icon, 1, cx);
            let down = spin_btn(down_id, down_icon, -1, cx);
            let spinner = div()
                .id(format!("{}-spinner", group))
                .absolute()
                .right(px(0.))
                .top(px(0.))
                .bottom(px(0.))
                .w(px(14.))
                .flex()
                .flex_col()
                .opacity(if self.hovered_thresh == Some(which) {
                    1.0
                } else {
                    0.0
                })
                .child(up)
                .child(down);
            let number_box = div()
                .id(format!("{}-box", group))
                .relative()
                .flex()
                .items_center()
                .w(px(width))
                .on_hover(cx.listener(move |this, hovered: &bool, _, cx| {
                    if *hovered {
                        this.hovered_thresh = Some(which);
                    } else if this.hovered_thresh == Some(which) {
                        this.hovered_thresh = None;
                    }
                    cx.notify();
                }))
                .child(
                    Input::new(input)
                        .appearance(false)
                        .cleanable(false)
                        .small()
                        .text_align(TextAlign::Center)
                        .px(px(0.))
                        .w(px(width - 14.)),
                )
                .child(spinner);
            let mut pill = div()
                .flex()
                .items_center()
                .gap(px(4.))
                .bg(rgb(FILTER_BG))
                .rounded(px(20.))
                .px(px(10.))
                .py(px(4.))
                .text_size(px(12.))
                .text_color(rgb(TEXT))
                .child(label.to_string())
                .child(number_box);
            if !suffix.is_empty() {
                pill = pill.child(suffix.to_string());
            }
            lv_row = lv_row.child(pill);
        }
        lv_row = lv_row.child(
            Checkbox::new("include-hidden")
                .label("含等级隐藏")
                .checked(self.include_hidden)
                .xsmall()
                .bg(rgb(FILTER_BG))
                .rounded(px(20.))
                .px(px(10.))
                .py(px(4.))
                .text_color(rgb(TEXT))
                .on_change(cx.listener(|this, checked: &bool, _, cx| {
                    this.include_hidden = *checked;
                    this.save_filters(cx);
                    cx.notify();
                })),
        );
        lv_row = lv_row.child(
            div()
                .text_size(px(10.))
                .text_color(rgb(MUTED))
                .child("0 = 不过滤"),
        );

        let mut limit_row = div()
            .flex()
            .items_center()
            .flex_wrap()
            .gap(px(6.));
        for (label, input, width) in [
            ("过滤前保留", &self.raw_limit_input, 58.),
            ("过滤后显示", &self.visible_limit_input, 46.),
        ] {
            limit_row = limit_row.child(
                div()
                    .flex()
                    .items_center()
                    .gap(px(4.))
                    .bg(rgb(FILTER_BG))
                    .rounded(px(20.))
                    .px(px(10.))
                    .py(px(4.))
                    .text_size(px(12.))
                    .text_color(rgb(TEXT))
                    .child(label.to_string())
                    .child(
                        Input::new(input)
                            .appearance(false)
                            .cleanable(false)
                            .small()
                            .text_align(TextAlign::Center)
                            .px(px(0.))
                            .w(px(width)),
                    )
                    .child("条".to_string()),
            );
        }

        div()
            .flex()
            .flex_col()
            .gap_2()
            .child(self.section_title("事件筛选"))
            .child(
                div()
                    .flex()
                    .flex_wrap()
                    .gap(px(6.))
                    .children(type_boxes),
            )
            .child(lv_row)
            .child(limit_row)
            .into_any_element()
    }

    fn render_view_rooms(&self, cx: &mut Context<Self>) -> AnyElement {
        let rooms: Vec<RoomInfo> = self
            .snapshot
            .as_ref()
            .map(|s| s.rooms.clone())
            .unwrap_or_default();
        let label = self
            .room_filter
            .clone()
            .unwrap_or_else(|| "全部房间（混流）".to_string());
        let trigger = div()
            .id("room-view-select")
            .w_full()
            .flex()
            .items_center()
            .justify_between()
            .gap_2()
            .cursor_pointer()
            .px(px(10.))
            .py(px(8.))
            .border_1()
            .border_color(rgb(if self.room_picker_open {
                ACCENT_DARK
            } else {
                BORDER
            }))
            .rounded(px(8.))
            .bg(rgb(CARD))
            .text_size(px(13.))
            .text_color(rgb(TEXT))
            .child(label)
            .child(div().text_size(px(10.)).text_color(rgb(MUTED)).child("▾"))
            .on_click(cx.listener(|this, _, _, cx| {
                this.room_picker_open = !this.room_picker_open;
                this.account_picker_open = false;
                cx.notify();
            }));

        let mut section = div()
            .flex()
            .flex_col()
            .gap_2()
            .child(self.section_title("查看房间"))
            .child(trigger);
        if self.room_picker_open {
            let mut options: Vec<AnyElement> = Vec::new();
            let all_selected = self.room_filter.is_none();
            options.push(
                div()
                    .id("room-opt-all")
                    .px(px(8.))
                    .py(px(6.))
                    .cursor_pointer()
                    .text_size(px(12.))
                    .text_color(rgb(if all_selected { ACCENT_DARK } else { TEXT }))
                    .hover(|s| s.bg(rgb(FILTER_BG)))
                    .child("全部房间（混流）")
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.room_filter = None;
                        this.room_picker_open = false;
                        cx.notify();
                    }))
                    .into_any_element(),
            );
            for room in &rooms {
                let selected = self.room_filter.as_deref() == Some(room.room_id.as_str());
                let rid = room.room_id.clone();
                options.push(
                    div()
                        .id(format!("room-opt-{}", room.room_id))
                        .px(px(8.))
                        .py(px(6.))
                        .cursor_pointer()
                        .text_size(px(12.))
                        .text_color(rgb(if selected { ACCENT_DARK } else { TEXT }))
                        .hover(|s| s.bg(rgb(FILTER_BG)))
                        .child(room.room_id.clone())
                        .on_click(cx.listener(move |this, _, _, cx| {
                            this.room_filter = Some(rid.clone());
                            this.room_picker_open = false;
                            cx.notify();
                        }))
                        .into_any_element(),
                );
            }
            section = section.child(
                div()
                    .flex()
                    .flex_col()
                    .border_1()
                    .border_color(rgb(BORDER))
                    .rounded(px(8.))
                    .bg(rgb(CARD))
                    .overflow_hidden()
                    .children(options),
            );
        }
        section
            .child(
                div()
                    .text_size(px(11.))
                    .text_color(rgb(MUTED))
                    .child("点击下方房间也可切换查看"),
            )
            .into_any_element()
    }

    // ------------------------------------------------------------ 右侧事件流

    fn render_event_row(
        &self,
        ev: &DanmakuEvent,
        find_match: Option<bool>,
        _cx: &mut Context<Self>,
    ) -> AnyElement {
        let (row_bg, row_border) = match find_match {
            Some(true) => (0xFFE066, 0xE0A800),
            Some(false) => (0xFFF7CC, 0xF0D889),
            None => (CARD, BORDER),
        };
        let tag = div()
            .flex_shrink_0()
            .px(px(8.))
            .py(px(2.))
            .rounded(px(20.))
            .bg(rgb(kind_color(ev.kind)))
            .text_color(rgb(0xFFFFFF))
            .text_size(px(11.))
            .line_height(px(11.))
            .child(ev.kind.label());
        let mut row = div()
            .flex()
            .items_center()
            .gap(px(10.))
            .bg(rgb(row_bg))
            .border_1()
            .border_color(rgb(row_border))
            .rounded(px(10.))
            .px(px(12.))
            .py(px(8.))
            .text_size(px(13.))
            .child(tag)
            .child(self.roompill(ev.room_id.clone()));

        if let Some(user) = &ev.user {
            let nick = if !user.nickname.is_empty() {
                user.nickname.clone()
            } else {
                user.id.clone()
            };
            let initial = nick.chars().next().unwrap_or('?');
            row = row
                .child(self.avatar_image(user.avatar.as_deref(), initial, 26.))
                .child(
                    div()
                        .flex_shrink_0()
                        .max_w(px(160.))
                        .overflow_hidden()
                        .whitespace_nowrap()
                        .text_ellipsis()
                        .text_color(rgb(ACCENT_DARK))
                        .font_weight(FontWeight::SEMIBOLD)
                        .text_size(px(13.))
                        .child(nick),
                );
            let pay = user.pay_level.unwrap_or(0);
            if pay > 0 {
                row = row.child(self.small_chip(
                    format!("Lv{}", pay),
                    0xFFF3CC,
                    0x8A5A00,
                    Some(0xF0D089),
                ));
            } else {
                row = row.child(self.small_chip(
                    "Lv?",
                    0xF2F2F0,
                    0x8A8A90,
                    Some(0xE0E0DC),
                ));
            }
            if let Some(fans) = &user.fans_club {
                if fans.level > 0 {
                    row = row.child(self.small_chip(
                        format!("团{}", fans.level),
                        0xFFE9DB,
                        0x9C4F16,
                        Some(0xF2CBAF),
                    ));
                }
            }
        }

        let time = chrono::DateTime::from_timestamp_millis(if ev.received_at > 0 {
            ev.received_at
        } else {
            ev.ts
        })
        .map(|dt| {
            dt.with_timezone(&chrono::Local)
                .format("%H:%M:%S")
                .to_string()
        })
        .unwrap_or_else(|| "--:--:--".to_string());

        row.child(
            div()
                .flex_1()
                .min_w(px(0.))
                .text_color(rgb(TEXT))
                .child(render_event_what(ev)),
        )
        .child(
            div()
                .flex_shrink_0()
                .text_color(rgb(MUTED))
                .text_size(px(11.))
                .child(time),
        )
        .into_any_element()
    }

    fn render_feed(&mut self, cx: &mut Context<Self>) -> AnyElement {
        // 未跟随底部时，若可见窗口从顶部挤出旧行（visible_limit/raw_limit 淘汰），
        // 其余行整体上移会造成"列表自己往上滚"的跳动。用上一帧的末条锚点定位旧窗口
        // 在新窗口中的位置，反推头部被挤出的行数，再按这些行在上一帧布局里的高度
        // 补偿滚动偏移，让正在查看的历史内容停在原处。
        let was_at_bottom = {
            let h = &self.feed_scroll;
            h.max_offset().y + h.offset().y <= px(1.)
        };
        let (compensate, new_anchor) = {
            let visible = self.visible_events(cx);
            let new_anchor = visible
                .last()
                .map(|last| (visible[0].id.clone(), last.id.clone(), visible.len()));
            let mut compensate = px(0.);
            if !self.feed_at_bottom && !was_at_bottom {
                if let Some((prev_first, prev_last, prev_len)) = &self.feed_anchor {
                    let evicted = top_evicted_rows(
                        prev_last,
                        *prev_len,
                        visible.iter().map(|ev| ev.id.as_str()),
                    );
                    // 旧首必须确实已被淘汰（id 唯一）；否则说明窗口不是纯头部淘汰
                    // （如筛选条件变化导致中间行消失），放弃补偿以免偏移量算错。
                    let head_gone = evicted.is_some()
                        && !visible.iter().any(|ev| &ev.id == prev_first);
                    if let Some(k) = evicted.filter(|_| head_gone) {
                        // 被挤出的正是上一帧布局的第 0..k 行，top(k)-top(0) 包含行高与间距。
                        let h = &self.feed_scroll;
                        if let (Some(top0), Some(topk)) =
                            (h.bounds_for_item(0), h.bounds_for_item(k))
                        {
                            let delta = topk.top() - top0.top();
                            if delta > px(0.) {
                                compensate = delta;
                            }
                        }
                    }
                }
            }
            (compensate, new_anchor)
        };
        self.feed_anchor = new_anchor;
        if compensate > px(0.) {
            let h = &self.feed_scroll;
            let off = h.offset();
            h.set_offset(point(off.x, (off.y + compensate).min(px(0.))));
        }
        // 用真实偏移同步是否贴底（覆盖拖动滚动条等不会触发 on_scroll 的情况）。
        // 只在贴底且不处于查找定位时重新进入跟随；滚动滚轮向上时 on_scroll 已经即时退出跟随。
        let at_bottom_now = {
            let h = &self.feed_scroll;
            h.max_offset().y + h.offset().y <= px(1.)
        };
        if !at_bottom_now {
            self.feed_at_bottom = false;
        } else if !self.find_open && !self.feed_at_bottom {
            self.feed_at_bottom = true;
            self.unread_events = 0;
        }
        // 跟随最新时在渲染阶段（已处理完本帧输入）置位，GPUI 会在本帧 prepaint 消费它
        if self.feed_at_bottom {
            self.feed_scroll.scroll_to_bottom();
        }
        let visible = self.visible_events(cx);
        let find_matches = if self.find_open && !self.find_query.trim().is_empty() {
            self.find_match_rows(cx)
        } else {
            Vec::new()
        };
        let current_match = if find_matches.is_empty() {
            None
        } else {
            Some(self.find_current.min(find_matches.len() - 1))
        };
        let mut row_marks = vec![0u8; visible.len()];
        for &r in &find_matches {
            if r < row_marks.len() {
                row_marks[r] = 1;
            }
        }
        if let Some(pos) = current_match {
            if let Some(&r) = find_matches.get(pos) {
                if r < row_marks.len() {
                    row_marks[r] = 2;
                }
            }
        }
        let rows: Vec<AnyElement> = visible
            .iter()
            .enumerate()
            .map(|(ix, ev)| {
                let mark = match row_marks[ix] {
                    2 => Some(true),
                    1 => Some(false),
                    _ => None,
                };
                self.render_event_row(ev, mark, cx)
            })
            .collect();
        let content = if rows.is_empty() {
            let empty_text = if self.find_open && !self.find_query.trim().is_empty() {
                "当前事件流中没有匹配的事件。"
            } else {
                "暂无事件。连接直播间后，实时弹幕将显示在这里。"
            };
            vec![
                div()
                    .w_full()
                    .flex()
                    .justify_center()
                    .p(px(40.))
                    .text_size(px(13.))
                    .text_color(rgb(MUTED))
                    .child(empty_text)
                    .into_any_element(),
            ]
        } else {
            rows
        };
        let overlay_btn = if !self.feed_at_bottom {
            Some(self.render_to_bottom(cx))
        } else {
            None
        };
        let find_bar = if self.find_open {
            Some(self.render_find_bar(cx))
        } else {
            None
        };
        div()
            .flex_1()
            .h_full()
            .min_w(px(0.))
            .relative()
            .flex()
            .flex_col()
            .overflow_hidden()
            .bg(rgb(BG))
            .child(
                div()
                    .id("feed")
                    .flex_1()
                    .w_full()
                    .min_w(px(0.))
                    .overflow_y_scroll()
                    .overflow_x_hidden()
                    .track_scroll(&self.feed_scroll)
                    .on_scroll(cx.listener(|this, event: &ScrollEvent, window, cx| {
                        // on_scroll 监听器在容器实际修改 offset 之前触发：按 delta 预判滚动后是否
                        // 仍贴底。向上滚（delta.y > 0）立即退出跟随，否则本帧 render_feed
                        // 会把先前已经置位的 scroll_to_bottom 又消费掉，把列表弹回底部。
                        let at_bottom_predicted = {
                            let h = &this.feed_scroll;
                            let max_y = h.max_offset().y;
                            let delta_y = event.delta.pixel_delta(window.line_height()).y;
                            let predicted = (h.offset().y + delta_y).clamp(-max_y, px(0.));
                            max_y + predicted <= px(1.)
                        };
                        if at_bottom_predicted != this.feed_at_bottom {
                            this.feed_at_bottom = at_bottom_predicted;
                            if at_bottom_predicted {
                                this.unread_events = 0;
                            }
                            cx.notify();
                        } else if at_bottom_predicted {
                            this.unread_events = 0;
                        }
                        // 滚动偏移在事件处理后才落到布局，下一帧再用真实偏移校准
                        cx.on_next_frame(window, |this, _, cx| {
                            let at_bottom = {
                                let h = &this.feed_scroll;
                                h.max_offset().y + h.offset().y <= px(1.)
                            };
                            if at_bottom != this.feed_at_bottom {
                                this.feed_at_bottom = at_bottom;
                                if at_bottom {
                                    this.unread_events = 0;
                                }
                                cx.notify();
                            } else if at_bottom {
                                this.unread_events = 0;
                            }
                        });
                    }))
                    .pt(px(16.))
                    .pb(px(16.))
                    .pl(px(16.))
                    .pr(px(32.))
                    .flex()
                    .flex_col()
                    .gap(px(6.))
                    .children(content),
            )
            .child(
                Scrollbar::vertical(&self.feed_scroll)
                    .id("feed-scrollbar")
                    .mode(ScrollbarMode::Always)
                    .viewport_from_layout(),
            )
            .when_some(overlay_btn, |el, btn| el.child(btn))
            .when_some(find_bar, |el, bar| el.child(bar))
            .into_any_element()
    }

    fn render_find_bar(&self, cx: &mut Context<Self>) -> AnyElement {
        let matches = if self.find_query.trim().is_empty() {
            Vec::new()
        } else {
            self.find_match_rows(cx)
        };
        let total = matches.len();
        let current = if total == 0 {
            0
        } else {
            self.find_current.min(total - 1)
        };
        let query_empty = self.find_query.trim().is_empty();
        let count_text = if query_empty {
            String::new()
        } else if total == 0 {
            "无结果".to_string()
        } else {
            format!("{} / {}", current + 1, total)
        };
        let count_color = if !query_empty && total == 0 {
            DANGER_TEXT
        } else {
            MUTED
        };
        let has_matches = total > 0;
        let nav_btn = |id: &'static str, icon: &'static str, delta: i64, cx: &mut Context<Self>| {
            div()
                .id(id)
                .flex()
                .items_center()
                .justify_center()
                .w(px(24.))
                .h(px(24.))
                .rounded(px(6.))
                .cursor_pointer()
                .hover(|s| s.bg(rgb(GHOST_BG)))
                .opacity(if has_matches { 1.0 } else { 0.35 })
                .child(
                    svg()
                        .path(icon)
                        .w(px(9.))
                        .h(px(6.))
                        .text_color(rgb(MUTED)),
                )
                .when(has_matches, |el| {
                    el.on_click(cx.listener(move |this, _, window, cx| {
                        this.find_step(delta, window, cx);
                    }))
                })
        };
        div()
            .id("find-bar")
            .absolute()
            .top(px(12.))
            .right(px(40.))
            .flex()
            .items_center()
            .gap(px(6.))
            .px(px(8.))
            .py(px(6.))
            .rounded(px(10.))
            .border_1()
            .border_color(rgb(BORDER))
            .bg(rgb(CARD))
            .shadow(vec![BoxShadow::new(
                px(0.),
                px(4.),
                hsla(0., 0., 0., 0.16),
            )
            .blur_radius(px(14.))])
            .child(
                div()
                    .flex()
                    .items_center()
                    .w(px(230.))
                    .px(px(8.))
                    .py(px(3.))
                    .rounded(px(8.))
                    .bg(rgb(FILTER_BG))
                    .child(
                        Input::new(&self.find_input)
                            .appearance(false)
                            .cleanable(false)
                            .small()
                            .w(px(214.)),
                    ),
            )
            .when(!query_empty, |el| {
                el.child(
                    div()
                        .flex_shrink_0()
                        .min_w(px(46.))
                        .text_size(px(12.))
                        .text_color(rgb(count_color))
                        .child(count_text.clone()),
                )
            })
            .child(nav_btn("find-prev", "spinner-up.svg", -1, cx))
            .child(nav_btn("find-next", "spinner-down.svg", 1, cx))
            .child(
                div()
                    .id("find-close")
                    .flex()
                    .items_center()
                    .justify_center()
                    .w(px(24.))
                    .h(px(24.))
                    .rounded(px(6.))
                    .cursor_pointer()
                    .hover(|s| s.bg(rgb(GHOST_BG)))
                    .text_color(rgb(MUTED))
                    .text_size(px(16.))
                    .child("×")
                    .on_click(cx.listener(|this, _, window, cx| {
                        this.close_find(window, cx);
                    })),
            )
            .into_any_element()
    }

    fn render_to_bottom(&self, cx: &mut Context<Self>) -> AnyElement {
        // 角标作为按钮的兄弟节点放在外层容器里，避免被按钮自身的圆角背景/边框盖住
        let mut wrap = div()
            .id("to-bottom-wrap")
            .absolute()
            .right(px(20.))
            .bottom(px(20.))
            .w(px(38.))
            .h(px(38.));
        let btn = div()
            .id("to-bottom")
            .w(px(38.))
            .h(px(38.))
            .rounded(px(19.))
            .border_1()
            .border_color(rgb(BORDER))
            .bg(rgb(CARD))
            .flex()
            .items_center()
            .justify_center()
            .cursor_pointer()
            .text_color(rgb(ACCENT_DARK))
            .shadow(vec![BoxShadow::new(
                px(0.),
                px(6.),
                hsla(0., 0., 0., 0.14),
            )
            .blur_radius(px(18.))])
            .hover(|s| s.bg(rgb(0xF7F7F5)))
            .child(
                svg()
                    .path("arrow-down.svg")
                    .w(px(18.))
                    .h(px(18.))
                    .text_color(rgb(ACCENT_DARK)),
            )
            .on_click(cx.listener(|this, _, _, cx| {
                this.feed_at_bottom = true;
                this.unread_events = 0;
                this.feed_scroll.scroll_to_bottom();
                cx.notify();
            }));
        wrap = wrap.child(btn);
        if self.unread_events > 0 {
            let txt = if self.unread_events > 99 {
                "99+".to_string()
            } else {
                self.unread_events.to_string()
            };
            wrap = wrap.child(
                div()
                    .id("to-bottom-count")
                    .absolute()
                    .top(px(-6.))
                    .right(px(-6.))
                    .min_w(px(19.))
                    .h(px(19.))
                    .px(px(4.))
                    .rounded(px(10.))
                    .bg(rgb(0xD9534F))
                    .text_color(rgb(0xFFFFFF))
                    .text_size(px(10.))
                    .font_weight(FontWeight::BOLD)
                    .flex()
                    .items_center()
                    .justify_center()
                    .cursor_pointer()
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.feed_at_bottom = true;
                        this.unread_events = 0;
                        this.feed_scroll.scroll_to_bottom();
                        cx.notify();
                    }))
                    .child(txt),
            );
        }
        wrap.into_any_element()
    }

    fn render_connecting_overlay(&self) -> Option<AnyElement> {
        let c = self.connecting.as_ref()?;
        let progress_step = self
            .snapshot
            .as_ref()
            .and_then(|s| s.rooms.iter().find(|r| r.room_id == c.room_id))
            .and_then(|r| r.progress.as_ref())
            .map(|p| p.step.as_str())
            .unwrap_or("launching");
        let (done, err) = match &c.done {
            Some((true, _)) => (Some(true), None),
            Some((false, msg)) => (Some(false), Some(msg.clone())),
            None => (None, None),
        };
        let timeout = err.as_deref().map(|e| e.contains("超时")).unwrap_or(false);
        let kernel_mode = self.snapshot.as_ref().map(|s| s.kernel.as_str());
        let lightweight = kernel_mode == Some("lightweight");
        let auto_kernel = kernel_mode == Some("auto");
        let states: [u8; 3] = match done {
            Some(true) => [2, 2, 2],
            Some(false) => [2, 3, 0],
            None => {
                if progress_step == "listening" {
                    [2, 1, 0]
                } else if progress_step == "live" {
                    [2, 2, 2]
                } else {
                    [1, 0, 0]
                }
            }
        };
        let spinner = ["◐", "◓", "◑", "◒"][((c.started.elapsed().as_millis() / 150) % 4) as usize];
        let (title, note, icon, icon_color, bar_frac): (String, Option<String>, String, u32, f32) =
            match done {
                Some(true) => (
                    "连接成功".into(),
                    Some("弹幕采集已开始".into()),
                    "✓".into(),
                    0x52C41A,
                    1.0,
                ),
                Some(false) => (
                    if timeout { "连接超时" } else { "连接失败" }.into(),
                    None,
                    "✕".into(),
                    0xEA6668,
                    1.0,
                ),
                None => (
                    "正在连接直播间".into(),
                    Some(if lightweight {
                        "正在建立直连通道，通常需要几秒".into()
                    } else if auto_kernel {
                        "游客账号自动轻量直连，登录账号使用浏览器采集".into()
                    } else {
                        "浏览器内核冷启动约需 3~15 秒".into()
                    }),
                    spinner.into(),
                    0x4A90B8,
                    if progress_step == "listening" { 0.7 } else { 0.4 },
                ),
            };
        let step_labels = [
            if lightweight {
                "解析直播间 · 生成签名"
            } else if auto_kernel {
                "建立采集通道"
            } else {
                "启动浏览器 · 打开直播间页面"
            },
            "订阅监听弹幕通道",
            "连接成功，开始采集",
        ];
        let steps: Vec<AnyElement> = step_labels
            .iter()
            .enumerate()
            .map(|(i, label)| {
                let st = states[i];
                let (dot_bg, dot_border, dot_fg, text_color, weight, dot_text): (u32, u32, u32, u32, FontWeight, String) = match st {
                    2 => (0xD9F0E3, 0x2D7A4C, 0x2D7A4C, MUTED, FontWeight::NORMAL, "✓".into()),
                    3 => (0xF3DADA, 0xAA3333, 0xAA3333, DANGER_TEXT, FontWeight::NORMAL, "✕".into()),
                    1 => (
                        0xEEF6FB,
                        ACCENT_DARK,
                        ACCENT_DARK,
                        TEXT,
                        FontWeight::MEDIUM,
                        spinner.to_string(),
                    ),
                    _ => (0xF0F0EE, BORDER, 0xF0F0EE, MUTED, FontWeight::NORMAL, String::new()),
                };
                div()
                    .flex()
                    .items_center()
                    .gap(px(10.))
                    .py(px(9.))
                    .child(
                        div()
                            .flex_shrink_0()
                            .w(px(20.))
                            .h(px(20.))
                            .rounded(px(10.))
                            .border_1()
                            .border_color(rgb(dot_border))
                            .bg(rgb(dot_bg))
                            .flex()
                            .items_center()
                            .justify_center()
                            .text_size(px(11.))
                            .text_color(rgb(dot_fg))
                            .child(dot_text),
                    )
                    .child(
                        div()
                            .text_size(px(13.))
                            .text_color(rgb(text_color))
                            .font_weight(weight)
                            .child(*label),
                    )
                    .into_any_element()
            })
            .collect();
        let card = div()
            .relative()
            .w(px(340.))
            .flex()
            .flex_col()
            .items_center()
            .overflow_hidden()
            .bg(rgb(CARD))
            .border_1()
            .border_color(rgb(BORDER))
            .rounded(px(18.))
            .shadow(vec![BoxShadow::new(
                px(0.),
                px(12.),
                hsla(0., 0., 0., 0.10),
            )
            .blur_radius(px(40.))])
            .pt(px(26.))
            .pb(px(22.))
            .px(px(24.))
            .child(
                div()
                    .absolute()
                    .top_0()
                    .left_0()
                    .right_0()
                    .h(px(3.))
                    .bg(rgba(0x4A90B826))
                    .child(
                        div()
                            .h_full()
                            .w(relative(bar_frac))
                            .bg(rgb(ACCENT_DARK)),
                    ),
            )
            .child(
                div()
                    .w(px(52.))
                    .h(px(52.))
                    .rounded(px(26.))
                    .mb(px(12.))
                    .bg(rgb(0xEEF6FB))
                    .flex()
                    .items_center()
                    .justify_center()
                    .text_size(px(26.))
                    .font_weight(FontWeight::BOLD)
                    .text_color(rgb(icon_color))
                    .child(icon),
            )
            .child(
                div()
                    .text_size(px(15.))
                    .font_weight(FontWeight::SEMIBOLD)
                    .text_color(rgb(TEXT))
                    .child(title),
            )
            .child(
                div()
                    .mt(px(4.))
                    .mb(px(16.))
                    .font_family("Consolas")
                    .text_size(px(12.))
                    .text_color(rgb(MUTED))
                    .child(c.room_id.clone()),
            )
            .child(
                div()
                    .w_full()
                    .mt(px(4.))
                    .flex()
                    .flex_col()
                    .children(steps),
            )
            .when_some(err, |el, msg| {
                el.child(
                    div()
                        .mt(px(14.))
                        .w_full()
                        .px(px(10.))
                        .py(px(8.))
                        .rounded(px(8.))
                        .border_1()
                        .border_color(rgb(0xF3DADA))
                        .bg(rgb(0xFDF0F0))
                        .text_color(rgb(DANGER_TEXT))
                        .text_size(px(12.))
                        .line_height(px(18.))
                        .child(msg),
                )
            })
            .when_some(note, |el, note| {
                el.child(
                    div()
                        .mt(px(10.))
                        .text_size(px(11.))
                        .text_color(rgb(MUTED))
                        .child(note),
                )
            });
        Some(
            div()
                .absolute()
                .inset_0()
                .flex()
                .items_center()
                .justify_center()
                .bg(rgba(0xF4F3EEB8))
                .occlude()
                .child(card)
                .into_any_element(),
        )
    }

    // ------------------------------------------------------------ 对接演示视图

    fn doc_card(
        &self,
        badge: &str,
        badge_bg: u32,
        badge_fg: u32,
        title: &str,
        addr: &str,
        copyable: bool,
        params: &str,
        code: &str,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let addr_copy = addr.to_string();
        let mut addr_el = div()
            .relative()
            .w_full()
            .min_w(px(0.))
            .my(px(8.))
            .px(px(10.))
            .py(px(8.))
            .bg(rgb(0xF4F4F2))
            .rounded(px(8.))
            .font_family("Consolas")
            .text_size(px(12.))
            .line_height(px(18.))
            .text_color(rgb(0x333333))
            .child(div().pr(px(if copyable { 52. } else { 0. })).child(addr.to_string()));
        if copyable {
            addr_el = addr_el.child(
                div()
                    .id(format!("copy-{}", badge))
                    .absolute()
                    .right(px(6.))
                    .top(px(6.))
                    .px(px(8.))
                    .py(px(3.))
                    .bg(rgb(CARD))
                    .border_1()
                    .border_color(rgb(BORDER))
                    .rounded(px(6.))
                    .cursor_pointer()
                    .text_size(px(11.))
                    .line_height(px(12.))
                    .text_color(rgb(TEXT))
                    .child("复制")
                    .on_click(cx.listener(move |_, _, _, cx| {
                        cx.write_to_clipboard(ClipboardItem::new_string(addr_copy.clone()));
                    })),
            );
        }
        div()
            .flex_1()
            .min_w(px(320.))
            .bg(rgb(CARD))
            .border_1()
            .border_color(rgb(BORDER))
            .rounded(px(14.))
            .p_4()
            .flex()
            .flex_col()
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .mb(px(4.))
                    .text_size(px(15.))
                    .font_weight(FontWeight::SEMIBOLD)
                    .child(
                        div()
                            .px(px(8.))
                            .py(px(2.))
                            .rounded(px(20.))
                            .bg(rgb(badge_bg))
                            .text_color(rgb(badge_fg))
                            .text_size(px(11.))
                            .line_height(px(12.))
                            .font_weight(FontWeight::MEDIUM)
                            .child(badge.to_string()),
                    )
                    .child(title.to_string()),
            )
            .child(addr_el)
            .child(
                div()
                    .text_size(px(12.))
                    .text_color(rgb(MUTED))
                    .line_height(px(20.))
                    .child(params.to_string()),
            )
            .child(
                div()
                    .id(format!("code-{}", badge))
                    .mt(px(8.))
                    .bg(rgb(0xF8F8F6))
                    .border_1()
                    .border_color(rgb(BORDER))
                    .rounded(px(8.))
                    .p(px(10.))
                    .text_size(px(11.5))
                    .font_family("Consolas")
                    .text_color(rgb(0x333333))
                    .line_height(px(18.4))
                    .whitespace_nowrap()
                    .overflow_x_scroll()
                    .child(code.to_string()),
            )
            .into_any_element()
    }

    fn render_test_line(&self, line: &TestLine, cx: &mut Context<Self>) -> AnyElement {
        match line {
            TestLine::System { time, text, kind } => {
                let color = match kind.as_str() {
                    "connected" => 0x2D7A4C,
                    "error" => 0xAA3333,
                    _ => 0xA8781A,
                };
                div()
                    .flex()
                    .items_center()
                    .gap(px(6.))
                    .py(px(2.))
                    .border_b_1()
                    .border_color(rgb(0xECECE8))
                    .text_size(px(11.5))
                    .line_height(px(16.))
                    .text_color(rgb(0x333333))
                    .child(div().flex_shrink_0().text_color(rgb(0x999999)).child(time.clone()))
                    .child(
                        div()
                            .font_weight(FontWeight::SEMIBOLD)
                            .text_color(rgb(color))
                            .child(text.clone()),
                    )
                    .into_any_element()
            }
            TestLine::Event(ev) => {
                let time = chrono::DateTime::from_timestamp_millis(if ev.received_at > 0 {
                    ev.received_at
                } else {
                    ev.ts
                })
                .map(|dt| {
                    dt.with_timezone(&chrono::Local)
                        .format("%H:%M:%S")
                        .to_string()
                })
                .unwrap_or_else(|| "--:--:--".to_string());
                let mut row = div()
                    .flex()
                    .items_center()
                    .flex_wrap()
                    .gap(px(6.))
                    .py(px(2.))
                    .border_b_1()
                    .border_color(rgb(0xECECE8))
                    .text_size(px(11.5))
                    .line_height(px(16.))
                    .text_color(rgb(0x333333))
                    .child(div().flex_shrink_0().text_color(rgb(0x999999)).child(time))
                    .child(
                        div()
                            .flex_shrink_0()
                            .font_weight(FontWeight::SEMIBOLD)
                            .text_color(rgb(ACCENT_DARK))
                            .child(format!("[{}]", ev.kind.label())),
                    );
                if let Some(user) = &ev.user {
                    let nick = if !user.nickname.is_empty() {
                        user.nickname.clone()
                    } else {
                        user.id.clone()
                    };
                    let initial = nick.chars().next().unwrap_or('?');
                    row = row.child(self.avatar_image(user.avatar.as_deref(), initial, 20.));
                    row = row.child(
                        div()
                            .flex_shrink_0()
                            .text_color(rgb(ACCENT_DARK))
                            .child(nick),
                    );
                    let pay = user.pay_level.unwrap_or(0);
                    if pay > 0 {
                        row = row.child(self.small_chip(
                            format!("Lv{}", pay),
                            0xFFF3CC,
                            0x8A5A00,
                            Some(0xF0D089),
                        ));
                    } else {
                        row = row.child(self.small_chip(
                            "Lv?",
                            0xF2F2F0,
                            0x8A8A90,
                            Some(0xE0E0DC),
                        ));
                    }
                    if let Some(fans) = &user.fans_club {
                        if fans.level > 0 {
                            row = row.child(self.small_chip(
                                format!("团{}", fans.level),
                                0xFFE9DB,
                                0x9C4F16,
                                Some(0xF2CBAF),
                            ));
                        }
                    }
                }
                let _ = cx;
                row.child(
                    div()
                        .min_w(px(0.))
                        .text_color(rgb(0x333333))
                        .child(render_event_what(ev)),
                )
                .into_any_element()
            }
        }
    }

    fn render_docs(&self, cx: &mut Context<Self>) -> AnyElement {
        let snap = self.snapshot.as_ref();
        let base_url = snap
            .map(|s| s.server.url.clone())
            .unwrap_or_else(|| "http://localhost:8758".to_string());
        let host = base_url
            .trim_start_matches("http://")
            .trim_start_matches("https://")
            .to_string();
        let ws_proto = if base_url.starts_with("https://") {
            "wss"
        } else {
            "ws"
        };
        let demo_rid = snap
            .and_then(|s| s.rooms.first().map(|r| r.room_id.clone()))
            .unwrap_or_else(|| "708764876300".to_string());
        let ws_addr = format!(
            "{}://{}/ws?roomId={}&types=chat,gift",
            ws_proto, host, demo_rid
        );
        let sse_addr = format!(
            "http://{}/api/events?roomId={}&types=chat,gift",
            host, demo_rid
        );
        let ws_code = format!(
            "// 弹幕墙 / 弹幕游戏\nconst ws = new WebSocket('{}');\nws.onmessage = (m) => {{\n  const ev = JSON.parse(m.data);\n  if (ev.type === '__hello') return;\n  // 房间未连接时后端自动触发采集，推送进度帧：\n  if (ev.type === '__connecting') return console.log('房间连接中…');\n  if (ev.type === '__connected') return console.log('房间已就绪');\n  if (ev.type === '__error') return console.error(ev.error);\n  // ev: {{ id, roomId, type, ts, user, data }}\n  console.log(ev.user?.nickname, ev.data?.content ?? ev.type);\n}};",
            ws_addr
        );
        let sse_code = format!(
            "// 浏览器一行接入\nconst es = new EventSource('{}');\nes.onmessage = (e) => {{\n  const ev = JSON.parse(e.data);\n  console.log(ev);\n}};",
            sse_addr
        );
        let wh_code = format!(
            "# 注册 Webhook\ncurl -X POST http://{}/api/webhooks \\\n  -H 'Content-Type: application/json' \\\n  -d '{{\"roomId\":\"{}\",\"url\":\"https://your-server/hook\",\"secret\":\"your-secret\"}}'\n\n# 事件将 POST 到 url，带签名头：\n# X-DyHub-Signature: sha256=<HMAC-SHA256(secret, body)>",
            host, demo_rid
        );
        let cards = div()
            .flex()
            .gap_3()
            .flex_wrap()
            .w_full()
            .child(self.doc_card(
                "WebSocket",
                0xDCEBF5,
                0x2D6A9E,
                "实时推送 · 低延迟",
                &ws_addr,
                true,
                "参数：roomId（选填，即连接时输入的直播间号 / live.douyin.com 链接尾号，如 708764876300；留空 = 订阅全部房间混流）· types（逗号分隔，chat,gift,member,follow,like,room,unknown）· minPayLevel（选填，财富/荣誉等级下限，如 20）· minFansLevel（选填，粉丝团等级下限）· minDiamond（选填，礼物钻石下限，仅作用于礼物）· excludeHiddenLevel（选填，=1 时把等级隐藏的用户按 0 级过滤）\n场景：网页弹幕墙 / 弹幕游戏 / 实时看板",
                &ws_code,
                cx,
            ))
            .child(self.doc_card(
                "SSE",
                0xD9F0E3,
                0x2D7A4C,
                "EventSource · 一行接入",
                &sse_addr,
                true,
                "参数：同 WebSocket（roomId / types / minPayLevel / minFansLevel / minDiamond / excludeHiddenLevel），GET 请求\n场景：浏览器原生订阅，无需额外依赖",
                &sse_code,
                cx,
            ))
            .child(self.doc_card(
                "Webhook",
                0xFDF0D5,
                0xA8781A,
                "服务端回调 · 签名鉴权",
                "POST /api/webhooks",
                false,
                "请求体：roomId（必填）· url（必填，接收地址）· secret（选填，HMAC-SHA256 签名）· types（选填，事件类型）· minPayLevel / minFansLevel / minDiamond / excludeHiddenLevel（选填，等级与礼物钻石下限）\n事件 POST 到 url，签名头：X-DyHub-Signature: sha256=<hmac>",
                &wh_code,
                cx,
            ));

        // 实时对接测试
        let channel_label = if self.test_channel_ws { "WebSocket" } else { "SSE" };
        let channel_select = div()
            .id("test-channel")
            .flex()
            .items_center()
            .gap(px(6.))
            .px(px(10.))
            .py(px(6.))
            .border_1()
            .border_color(rgb(BORDER))
            .rounded(px(8.))
            .bg(rgb(CARD))
            .cursor_pointer()
            .text_size(px(13.))
            .text_color(rgb(TEXT))
            .child(channel_label)
            .child(div().text_size(px(10.)).text_color(rgb(MUTED)).child("▾"))
            .on_click(cx.listener(|this, _, _, cx| {
                this.test_channel_ws = !this.test_channel_ws;
                cx.notify();
            }));
        let field = |label: &str, control: AnyElement| {
            div()
                .flex()
                .items_center()
                .gap(px(6.))
                .text_size(px(13.))
                .text_color(rgb(TEXT))
                .child(label.to_string())
                .child(control)
        };
        let start_btn = self
            .main_btn("test-start", "开始")
            .when(self.test_running, |el| el.opacity(0.5))
            .on_click(cx.listener(|this, _, _, cx| {
                if this.test_running {
                    return;
                }
                let types = this.test_types_input.read(cx).value().to_string();
                let room = this.test_room_input.read(cx).value().to_string();
                this.test_running = true;
                this.backend.start_test(
                    if this.test_channel_ws {
                        "ws".to_string()
                    } else {
                        "sse".to_string()
                    },
                    types,
                    room,
                );
                cx.notify();
            }));
        let stop_btn = div()
            .id("test-stop")
            .flex()
            .items_center()
            .justify_center()
            .flex_shrink_0()
            .px(px(14.))
            .py(px(8.))
            .rounded(px(8.))
            .bg(rgb(DANGER_BG))
            .text_color(rgb(DANGER_TEXT))
            .text_size(px(13.))
            .line_height(px(15.))
            .font_weight(FontWeight::MEDIUM)
            .when(self.test_running, |el| el.cursor_pointer())
            .when(!self.test_running, |el| el.opacity(0.5))
            .child("停止")
            .on_click(cx.listener(|this, _, _, cx| {
                if !this.test_running {
                    return;
                }
                this.test_running = false;
                this.backend.stop_test();
                cx.notify();
            }));
        let dot_color = match self.test_dot.as_str() {
            "on" => 0x52C41A,
            "pending" => 0xF0A020,
            _ => 0xBBBBBB,
        };
        let status = div()
            .flex()
            .items_center()
            .gap(px(6.))
            .text_size(px(12.))
            .text_color(rgb(MUTED))
            .child(div().w(px(8.)).h(px(8.)).rounded(px(4.)).bg(rgb(dot_color)))
            .child(self.test_status.clone());
        let head = div()
            .flex()
            .items_center()
            .gap_3()
            .flex_wrap()
            .mb(px(12.))
            .child(field(
                "通道",
                channel_select.into_any_element(),
            ))
            .child(field(
                "类型",
                Input::new(&self.test_types_input)
                    .w(px(150.))
                    .into_any_element(),
            ))
            .child(field(
                "房间",
                Input::new(&self.test_room_input)
                    .w(px(190.))
                    .into_any_element(),
            ))
            .child(start_btn)
            .child(stop_btn)
            .child(status);

        let lines: Vec<AnyElement> = if self.test_lines.is_empty() {
            vec![
                div()
                    .w_full()
                    .flex()
                    .justify_center()
                    .p(px(12.))
                    .text_size(px(13.))
                    .text_color(rgb(MUTED))
                    .font_family("Microsoft YaHei")
                    .child("点击\"开始\"订阅事件流，验证分发通道。")
                    .into_any_element(),
            ]
        } else {
            self.test_lines
                .iter()
                .map(|l| self.render_test_line(l, cx))
                .collect()
        };
        let test_area = div()
            .w_full()
            .bg(rgb(CARD))
            .border_1()
            .border_color(rgb(BORDER))
            .rounded(px(14.))
            .p_4()
            .flex()
            .flex_col()
            .child(
                div()
                    .text_size(px(14.))
                    .font_weight(FontWeight::SEMIBOLD)
                    .mb(px(10.))
                    .child("实时对接测试"),
            )
            .child(head)
            .child(
                div()
                    .id("test-feed")
                    .w_full()
                    .h(px(300.))
                    .overflow_y_scroll()
                    .track_scroll(&self.test_scroll)
                    .border_1()
                    .border_color(rgb(BORDER))
                    .rounded(px(10.))
                    .bg(rgb(0xFAFAF8))
                    .p(px(10.))
                    .font_family("Consolas")
                    .text_size(px(11.5))
                    .flex()
                    .flex_col()
                    .children(lines),
            );

        div()
            .flex_1()
            .min_w(px(0.))
            .min_h(px(0.))
            .relative()
            .flex()
            .bg(rgb(BG))
            .child(
                div()
                    .id("docs")
                    .flex_1()
                    .h_full()
                    .min_w(px(0.))
                    .overflow_y_scroll()
                    .overflow_x_hidden()
                    .track_scroll(&self.docs_scroll)
                    .pt(px(20.))
                    .pb(px(20.))
                    .pl(px(20.))
                    .pr(px(36.))
                    .flex()
                    .flex_col()
                    .gap_4()
                    .child(cards)
                    .child(test_area),
            )
            .child(
                Scrollbar::vertical(&self.docs_scroll)
                    .id("docs-scrollbar")
                    .mode(ScrollbarMode::Always)
                    .viewport_from_layout(),
            )
            .into_any_element()
    }

    fn render_footer(&self, cx: &mut Context<Self>) -> AnyElement {
        let kernel_label = match self.snapshot.as_ref().map(|s| s.kernel.as_str()) {
            Some("lightweight") => "纯代码直连 wss + X-Bogus 签名",
            Some("auto") => "自动（游客轻量 / 登录浏览器）",
            _ => "真实浏览器 + CDP 帧截获",
        };
        let left = if let Some((kind, text)) = &self.toast {
            let color = match kind.as_str() {
                "error" => DANGER_TEXT,
                "success" => SUCCESS_TEXT,
                _ => TEXT,
            };
            div()
                .flex()
                .items_center()
                .gap_2()
                .text_size(px(12.))
                .text_color(rgb(color))
                .child(text.clone())
                .child(
                    div()
                        .id("toast-close")
                        .cursor_pointer()
                        .px(px(4.))
                        .text_color(rgb(MUTED))
                        .child("×")
                        .on_click(cx.listener(|this, _, _, cx| {
                            this.toast = None;
                            cx.notify();
                        })),
                )
                .into_any_element()
        } else {
            div()
                .text_size(px(12.))
                .text_color(rgb(MUTED))
                .child(format!("DyHub v0.1 · 采集内核：{}", kernel_label))
                .into_any_element()
        };
        div()
            .flex()
            .items_center()
            .gap_4()
            .flex_wrap()
            .px(px(20.))
            .py(px(8.))
            .border_t_1()
            .border_color(rgb(BORDER))
            .bg(rgb(CARD))
            .child(left)
            .child(
                div()
                    .text_size(px(12.))
                    .text_color(rgb(MUTED))
                    .child("消费端接入：WS /ws · SSE /api/events · Webhook /api/webhooks"),
            )
            .into_any_element()
    }
}

impl Render for DyHubApp {
    fn render(&mut self, _window: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let overlay = self.render_connecting_overlay();
        let view = match self.active_tab {
            ViewTab::Monitor => div()
                .flex()
                .flex_1()
                .min_h(px(0.))
                .overflow_hidden()
                .child(self.render_sidebar(cx))
                .child(self.render_feed(cx))
                .into_any_element(),
            ViewTab::Docs => self.render_docs(cx),
        };
        div()
            .id("app-root")
            .size_full()
            .relative()
            .flex()
            .flex_col()
            .bg(rgb(BG))
            .text_color(rgb(TEXT))
            // 捕获阶段先让当前输入框失焦；若点到输入框，Input 自身的 mouse down 会重新聚焦
            .capture_any_mouse_down(cx.listener(|_, _, window, cx| {
                window.blur(cx);
            }))
            .child(self.render_header(cx))
            .child(view)
            .child(self.render_footer(cx))
            .when_some(overlay, |el, ov| el.child(ov))
    }
}

pub fn run() -> anyhow::Result<()> {
    let (tx, rx) = async_channel::unbounded::<UiMessage>();
    let backend = BackendHandle::start(tx)?;
    let rx_ui = rx.clone();
    gpui_kit::application()
        .with_assets(AppAssets)
        .with_http_client(crate::http_client::ReqwestHttpClient::new())
        .with_quit_mode(QuitMode::LastWindowClosed)
        .run(move |cx| {
            gpui_kit::init(cx);
            cx.set_app_identity("com.dyhub.desktop", "DyHub");
            let _ = Theme::update(cx, |theme| {
                theme.font_family = "Microsoft YaHei".into();
                theme.mono_font_family = "Consolas".into();
                theme.radius = px(8.);
                theme.colors.primary = rgb(0x4A90B8).into();
                theme.colors.primary_hover = rgb(0x3F7EA3).into();
                theme.colors.primary_active = rgb(0x356E90).into();
                theme.colors.primary_foreground = rgb(0xFFFFFF).into();
                theme.colors.ring = rgb(0x4A90B8).into();
                theme.colors.border = rgb(0xE4E3DD).into();
                theme.colors.input = rgb(0xE4E3DD).into();
                theme.colors.foreground = rgb(0x1A1B1C).into();
                theme.colors.muted_foreground = rgb(0x6B7280).into();
                theme.colors.selection = rgb(0xA3D5E8).into();
            });
            let bounds = initial_window_bounds(cx);
            let options = WindowOptions {
                window_bounds: Some(bounds),
                titlebar: Some(TitlebarOptions {
                    title: Some("抖音弹幕中台控制台".into()),
                    appears_transparent: false,
                    traffic_light_position: None,
                }),
                ..Default::default()
            };
            // 应用退出：在 App 级注册（窗口关闭后实体可能已释放，实体级 on_app_quit 会失效）
            let backend_for_quit = backend.clone();
            let latest_window_state = Arc::new(StdMutex::new(load_window_settings()));
            let latest_for_quit = latest_window_state.clone();
            let quit_sub = cx.on_app_quit(move |_cx| {
                if let Ok(guard) = latest_for_quit.lock() {
                    if let Some(state) = guard.as_ref() {
                        save_window_settings(state);
                    }
                }
                backend_for_quit.shutdown_blocking();
                async {}
            });
            std::mem::forget(quit_sub);

            let backend_for_window = backend.clone();
            let rx_for_window = rx_ui.clone();
            let window_state_for_window = latest_window_state.clone();
            gpui_kit::open_window(options, cx, move |window, cx| {
                cx.new(|cx| {
                    DyHubApp::new(
                        window,
                        cx,
                        backend_for_window.clone(),
                        rx_for_window.clone(),
                        window_state_for_window.clone(),
                    )
                })
            })
            .detach_and_log_err(cx);
            cx.activate(true);
        });
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::top_evicted_rows;

    #[test]
    fn detects_top_eviction() {
        // 满窗时追加 1 条 → 挤出头部 1 行
        assert_eq!(
            top_evicted_rows("D", 4, ["B", "C", "D", "E"]),
            Some(1)
        );
        // 一次涌入 3 条 → 挤出头部 3 行，只剩旧末条
        assert_eq!(
            top_evicted_rows("D", 4, ["D", "E", "F", "G"]),
            Some(3)
        );
    }

    #[test]
    fn ignores_non_eviction_cases() {
        // 未满窗追加：旧末条仍在原位置
        assert_eq!(
            top_evicted_rows("D", 4, ["A", "B", "C", "D"]),
            None
        );
        assert_eq!(
            top_evicted_rows("D", 4, ["A", "B", "C", "D", "E"]),
            None
        );
        // 旧末条被淘汰 / 窗口变大 / 尾部丢失：无法计算补偿
        assert_eq!(top_evicted_rows("D", 4, ["B", "C", "E"]), None);
        assert_eq!(top_evicted_rows("D", 4, ["X", "A", "B", "C", "D"]), None);
        assert_eq!(top_evicted_rows("D", 4, ["A", "B", "C"]), None);
    }
}
