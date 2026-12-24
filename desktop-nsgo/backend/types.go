package backend

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DanmakuEventType 统一事件类型。
type DanmakuEventType string

const (
	EventChat       DanmakuEventType = "chat"
	EventGift       DanmakuEventType = "gift"
	EventMember     DanmakuEventType = "member"
	EventLike       DanmakuEventType = "like"
	EventFollow     DanmakuEventType = "follow"
	EventRoom       DanmakuEventType = "room"
	EventRoomStatus DanmakuEventType = "roomStatus"
	EventUnknown    DanmakuEventType = "unknown"
)

var AllEventTypes = []DanmakuEventType{
	EventChat, EventGift, EventMember, EventFollow, EventLike, EventRoom, EventRoomStatus, EventUnknown,
}

func (t DanmakuEventType) Label() string {
	switch t {
	case EventChat:
		return "弹幕"
	case EventGift:
		return "礼物"
	case EventMember:
		return "进场"
	case EventLike:
		return "点赞"
	case EventFollow:
		return "关注"
	case EventRoom:
		return "统计"
	case EventRoomStatus:
		return "状态"
	default:
		return "其他"
	}
}

func ParseEventType(raw string) (DanmakuEventType, bool) {
	switch DanmakuEventType(raw) {
	case EventChat, EventGift, EventMember, EventLike, EventFollow, EventRoom, EventRoomStatus, EventUnknown:
		return DanmakuEventType(raw), true
	}
	return "", false
}

type DanmakuFansClub struct {
	Name     string  `json:"name"`
	Level    int32   `json:"level"`
	Status   *int32  `json:"status,omitempty"`
	AnchorID *string `json:"anchorId,omitempty"`
}

type DanmakuUser struct {
	ID       string           `json:"id"`
	Nickname string           `json:"nickname"`
	Avatar   string           `json:"avatar,omitempty"`
	SecUID   string           `json:"secUid,omitempty"`
	PayLevel *int64           `json:"payLevel,omitempty"`
	FansClub *DanmakuFansClub `json:"fansClub,omitempty"`
	Badges   []string         `json:"badges,omitempty"`
}

// ChatPart 弹幕富文本的一段：文字 / 表情图片 / @用户。
// 用固定结构体而不是 map[string]any，避免每条历史弹幕占用大量 map 桶内存。
type ChatPart struct {
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	URL    string `json:"url,omitempty"`
	Name   string `json:"name,omitempty"`
	Width  int64  `json:"width,omitempty"`
	Height int64  `json:"height,omitempty"`
	UserID string `json:"userId,omitempty"`
}

// PartsOf 读取 data.parts，兼容内存中的 []ChatPart 与 JSON 解码后的 []any。
func PartsOf(data map[string]any) []ChatPart {
	if data == nil {
		return nil
	}
	switch parts := data["parts"].(type) {
	case []ChatPart:
		return parts
	case []any:
		out := make([]ChatPart, 0, len(parts))
		for _, p := range parts {
			obj, ok := p.(map[string]any)
			if !ok {
				continue
			}
			part := ChatPart{}
			part.Type, _ = obj["type"].(string)
			part.Text, _ = obj["text"].(string)
			part.URL, _ = obj["url"].(string)
			part.Name, _ = obj["name"].(string)
			part.UserID, _ = obj["userId"].(string)
			part.Width = toI64(obj["width"])
			part.Height = toI64(obj["height"])
			out = append(out, part)
		}
		return out
	}
	return nil
}

type DanmakuEvent struct {
	ID         string           `json:"id"`
	RoomID     string           `json:"roomId"`
	Platform   string           `json:"platform"`
	Type       DanmakuEventType `json:"type"`
	TS         int64            `json:"ts"`
	ReceivedAt int64            `json:"receivedAt"`
	User       *DanmakuUser     `json:"user,omitempty"`
	RawMethod  string           `json:"rawMethod,omitempty"`
	Data       map[string]any   `json:"data"`
}

func (e *DanmakuEvent) DiamondCount() uint64 {
	return toU64(e.Data["diamondCount"])
}

// EventFilter 事件过滤条件（零值字段表示不过滤）。
type EventFilter struct {
	RoomID             string             `json:"roomId,omitempty"`
	Types              []DanmakuEventType `json:"type,omitempty"`
	MinPayLevel        uint64             `json:"minPayLevel,omitempty"`
	MinFansLevel       uint64             `json:"minFansLevel,omitempty"`
	MinGiftDiamond     uint64             `json:"minGiftDiamond,omitempty"`
	ExcludeHiddenLevel bool               `json:"excludeHiddenLevel"`
}

func (f *EventFilter) Matches(ev *DanmakuEvent) bool {
	if f.RoomID != "" && f.RoomID != ev.RoomID {
		return false
	}
	if len(f.Types) > 0 {
		found := false
		for _, t := range f.Types {
			if t == ev.Type {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if u := ev.User; u != nil {
		var payLevel uint64
		if u.PayLevel != nil && *u.PayLevel > 0 {
			payLevel = uint64(*u.PayLevel)
		}
		if f.MinPayLevel > 0 {
			if payLevel == 0 {
				if f.ExcludeHiddenLevel {
					return false
				}
			} else if payLevel < f.MinPayLevel {
				return false
			}
		}
		var fansLevel uint64
		if u.FansClub != nil && u.FansClub.Level > 0 {
			fansLevel = uint64(u.FansClub.Level)
		}
		if f.MinFansLevel > 0 {
			if fansLevel > 0 && fansLevel < f.MinFansLevel {
				return false
			}
		}
	}
	if ev.Type == EventGift && f.MinGiftDiamond > 0 {
		if ev.DiamondCount() < f.MinGiftDiamond {
			return false
		}
	}
	return true
}

// 通用值转换辅助（兼容 json 解码后的 float64 与构造时的 int64）。
func toU64(v any) uint64 {
	switch n := v.(type) {
	case int:
		if n > 0 {
			return uint64(n)
		}
	case int32:
		if n > 0 {
			return uint64(n)
		}
	case int64:
		if n > 0 {
			return uint64(n)
		}
	case uint64:
		return n
	case float64:
		if n > 0 {
			return uint64(n)
		}
	case json.Number:
		if i, err := n.Int64(); err == nil && i > 0 {
			return uint64(i)
		}
		if f, err := n.Float64(); err == nil && f > 0 {
			return uint64(f)
		}
	}
	return 0
}

func toI64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	case uint64:
		return int64(n)
	case float64:
		return int64(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
		if f, err := n.Float64(); err == nil {
			return int64(f)
		}
	case string:
		s := strings.TrimSpace(n)
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int64(f)
		}
	}
	return 0
}

// ParseThreshold 解析门槛数值：非数字 / ≤0 / 空值一律视为未设置。
func ParseThreshold(raw string) uint64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
		return 0
	}
	return uint64(math.Floor(n))
}

func ParseThresholdValue(raw any) uint64 {
	switch v := raw.(type) {
	case nil:
		return 0
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return 0
		}
		return uint64(math.Floor(v))
	case int:
		if v > 0 {
			return uint64(v)
		}
	case int64:
		if v > 0 {
			return uint64(v)
		}
	case string:
		return ParseThreshold(v)
	case json.Number:
		return ParseThreshold(string(v))
	}
	return 0
}

func ParseFlag(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func ParseFlagValue(raw any) bool {
	switch v := raw.(type) {
	case bool:
		return v
	case string:
		return ParseFlag(v)
	case float64:
		return v != 0
	case int:
		return v != 0
	case int64:
		return v != 0
	}
	return false
}

var roomURLRe = regexp.MustCompile(`live\.douyin\.com/(\d+)`)

// NormalizeRoomIDInput 房间号归一化：全角数字转半角、从直播间 URL 提取尾号、其余只保留数字。
func NormalizeRoomIDInput(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, c := range raw {
		if c >= 0xFF10 && c <= 0xFF19 {
			b.WriteRune(c - 0xFEE0)
		} else {
			b.WriteRune(c)
		}
	}
	s := b.String()
	if m := roomURLRe.FindStringSubmatch(s); len(m) > 1 {
		return m[1]
	}
	var out strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' {
			out.WriteRune(c)
		}
	}
	return out.String()
}

type RoomMeta struct {
	Nickname string `json:"nickname"`
	UID      string `json:"uid"`
	SecUID   string `json:"secUid"`
	Avatar   string `json:"avatar"`
	Title    string `json:"title"`
}

type RoomStats struct {
	WsCount    uint64 `json:"wsCount"`
	FrameCount uint64 `json:"frameCount"`
	MsgCount   uint64 `json:"msgCount"`
}

type ConnectProgress struct {
	Step   string  `json:"step"`
	Detail *string `json:"detail,omitempty"`
	TS     int64   `json:"ts"`
}

type RoomInfo struct {
	RoomID    string           `json:"roomId"`
	Status    string           `json:"status"`
	StartedAt int64            `json:"startedAt"`
	Stats     RoomStats        `json:"stats"`
	Error     *string          `json:"error,omitempty"`
	Meta      *RoomMeta        `json:"meta,omitempty"`
	Progress  *ConnectProgress `json:"progress,omitempty"`
	AccountID string           `json:"accountId,omitempty"`
}

// FlexInt64 兼容 JSON 数字 / 字符串 / null 的可空 int64（对齐 Rust de_opt_i64_flexible）。
type FlexInt64 struct {
	Set   bool
	Value int64
}

func (f FlexInt64) MarshalJSON() ([]byte, error) {
	if !f.Set {
		return []byte("null"), nil
	}
	return []byte(strconv.FormatInt(f.Value, 10)), nil
}

func (f *FlexInt64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		f.Set, f.Value = false, 0
		return nil
	}
	s = strings.Trim(s, `"`)
	s = strings.TrimSpace(s)
	if s == "" {
		f.Set, f.Value = false, 0
		return nil
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		f.Set, f.Value = true, i
		return nil
	}
	if v, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
		f.Set, f.Value = true, int64(v)
		return nil
	}
	f.Set, f.Value = false, 0
	return nil
}

func (f FlexInt64) Ptr() *int64 {
	if !f.Set {
		return nil
	}
	v := f.Value
	return &v
}

func flexFromPtr(p *int64) FlexInt64 {
	if p == nil {
		return FlexInt64{}
	}
	return FlexInt64{Set: true, Value: *p}
}

type Account struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Cookie          string    `json:"cookie"`
	CookieExpiresAt FlexInt64 `json:"cookieExpiresAt"`
	CreatedAt       int64     `json:"createdAt"`
}

type AccountStatus struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	HasCookie       bool     `json:"hasCookie"`
	HasLogin        bool     `json:"hasLogin"`
	Keys            []string `json:"keys"`
	CookieExpiresAt *int64   `json:"cookieExpiresAt"`
	CreatedAt       int64    `json:"createdAt"`
}

type RoomRecord struct {
	RoomID    string    `json:"roomId"`
	AccountID string    `json:"accountId,omitempty"`
	Meta      *RoomMeta `json:"meta,omitempty"`
	UpdatedAt int64     `json:"updatedAt"`
}

type WebhookTarget struct {
	ID                 string   `json:"id"`
	RoomID             string   `json:"roomId"`
	URL                string   `json:"url"`
	Secret             *string  `json:"secret,omitempty"`
	Types              []string `json:"types,omitempty"`
	MinPayLevel        uint64   `json:"minPayLevel,omitempty"`
	MinFansLevel       uint64   `json:"minFansLevel,omitempty"`
	MinGiftDiamond     uint64   `json:"minGiftDiamond,omitempty"`
	ExcludeHiddenLevel bool     `json:"excludeHiddenLevel"`
}

func (w *WebhookTarget) Filter() EventFilter {
	f := EventFilter{
		MinPayLevel:        w.MinPayLevel,
		MinFansLevel:       w.MinFansLevel,
		MinGiftDiamond:     w.MinGiftDiamond,
		ExcludeHiddenLevel: w.ExcludeHiddenLevel,
	}
	if w.RoomID != "" && w.RoomID != "*" {
		f.RoomID = w.RoomID
	}
	for _, t := range w.Types {
		if parsed, ok := ParseEventType(t); ok {
			f.Types = append(f.Types, parsed)
		}
	}
	return f
}

// UiSettings 桌面端界面偏好，持久化到 data/desktop-ui.json。
type UiSettings struct {
	TypeChecked   []bool `json:"type_checked,omitempty"`
	IncludeHidden bool   `json:"include_hidden,omitempty"`
	MinPay        string `json:"min_pay,omitempty"`
	MinFans       string `json:"min_fans,omitempty"`
	MinDiamond    string `json:"min_diamond,omitempty"`
	RawLimit      string `json:"raw_limit,omitempty"`
	VisibleLimit  string `json:"visible_limit,omitempty"`
}

// WindowSettings 窗口位置 / 大小 / 最大化状态，持久化到 data/desktop-window.json。
type WindowSettings struct {
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	Width     float32 `json:"width"`
	Height    float32 `json:"height"`
	Maximized bool    `json:"maximized,omitempty"`
}

func NowMs() int64 {
	return time.Now().UnixMilli()
}

func GenSuffix() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	for i := range buf {
		buf[i] = chars[int(buf[i])%len(chars)]
	}
	return string(buf[:])
}

func EnsureDataDirs() error {
	return os.MkdirAll(AccountsDir(), 0o755)
}

func prettyJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return string(b)
}

func MustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}
