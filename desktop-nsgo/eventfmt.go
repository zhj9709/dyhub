package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo/core"
)

// Web 版配色（dashboard.html :root）
var (
	colBG            = core.RGB(0xF4F3EE)
	colCard          = core.RGB(0xFFFFFF)
	colBorder        = core.RGB(0xE4E3DD)
	colText          = core.RGB(0x1A1B1C)
	colMuted         = core.RGB(0x6B7280)
	colAccent        = core.RGB(0xA3D5E8)
	colAccentHover   = core.RGB(0x93CADF)
	colAccentPressed = core.RGB(0x85BCD2)
	colAccentDark    = core.RGB(0x4A90B8)
	colBtnText       = core.RGB(0x123344)
	colGhostBG       = core.RGB(0xEEEEEE)
	colGhostHover    = core.RGB(0xE2E2E2)
	colDangerBG      = core.RGB(0xF5D0CC)
	colDangerHover   = core.RGB(0xEFC0BB)
	colDangerText    = core.RGB(0xAA3333)
	colPillBG        = core.RGB(0xECECF2)
	colPillFG        = core.RGB(0x6B6B78)
	colFilterBG      = core.RGB(0xF4F4F2)
	colActiveBG      = core.RGB(0xEEF6FB)
	colSuccessText   = core.RGB(0x2D7A4C)
	colWarnText      = core.RGB(0xA8781A)
	colWhite         = core.RGB(0xFFFFFF)
	colMonoInk       = core.RGB(0x333333)
)

func kindColor(kind backend.DanmakuEventType) core.Color {
	switch kind {
	case backend.EventChat:
		return core.RGB(0x4A90B8)
	case backend.EventGift:
		return core.RGB(0xD9A520)
	case backend.EventMember:
		return core.RGB(0x3C9A5F)
	case backend.EventFollow:
		return core.RGB(0xE07A3F)
	case backend.EventLike:
		return core.RGB(0xD65F8F)
	case backend.EventRoom:
		return core.RGB(0x7A7A85)
	case backend.EventRoomStatus:
		return core.RGB(0x7C6BAD)
	default:
		return core.RGB(0x999999)
	}
}

func thousandSep(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, ch := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func strData(data map[string]any, key string) string {
	if s, ok := data[key].(string); ok {
		return s
	}
	return ""
}

func i64Data(data map[string]any, key string) int64 {
	if v, ok := data[key]; ok {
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
		}
	}
	return 0
}

func eventWhat(ev *backend.DanmakuEvent) string {
	data := ev.Data
	switch ev.Type {
	case backend.EventChat:
		content := strData(data, "content")
		if content != "" {
			return content
		}
		if parts := backend.PartsOf(data); len(parts) > 0 {
			var out strings.Builder
			for _, p := range parts {
				if p.Type == "emote" {
					name := p.Name
					if name == "" {
						name = "表情"
					}
					out.WriteString("[" + name + "]")
				} else if p.Text != "" {
					out.WriteString(p.Text)
				}
			}
			return out.String()
		}
		return ""
	case backend.EventGift:
		name := strData(data, "giftName")
		if name == "" {
			name = "礼物"
		}
		repeat := i64Data(data, "repeatCount")
		combo := i64Data(data, "comboCount")
		cnt := repeat
		if combo > cnt {
			cnt = combo
		}
		if cnt < 1 {
			cnt = 1
		}
		diamond := ev.DiamondCount()
		text := fmt.Sprintf("🎁 送出 %s ×%d", name, cnt)
		if diamond > 0 {
			text += fmt.Sprintf("（%d钻）", diamond)
		}
		return text
	case backend.EventMember:
		return "进入直播间"
	case backend.EventFollow:
		return "关注了主播"
	case backend.EventLike:
		count := i64Data(data, "count")
		if count <= 0 {
			count = 1
		}
		return fmt.Sprintf("点赞 %d", count)
	case backend.EventRoom:
		total := i64Data(data, "total")
		return fmt.Sprintf("在线 %s 人", thousandSep(total))
	case backend.EventRoomStatus:
		status := strData(data, "status")
		label := status
		switch status {
		case "live":
			label = "直播中"
		case "connecting":
			label = "连接中"
		case "closed":
			label = "已关闭"
		case "error":
			label = "连接失败"
		case "stopped":
			label = "已停止"
		}
		if msg := strData(data, "message"); msg != "" {
			return fmt.Sprintf("房间状态: %s（%s）", label, msg)
		}
		return fmt.Sprintf("房间状态: %s", label)
	default:
		method := strData(data, "method")
		if method == "" {
			method = "未知消息"
		}
		return method
	}
}

func formatExpiry(ms int64) (string, bool) {
	txt := time.UnixMilli(ms).Local().Format("2006/01/02 15:04:05")
	now := backend.NowMs()
	if ms < now {
		return "⏰ " + txt + " 已过期", true
	}
	diff := ms - now
	days := diff / 86_400_000
	hrs := (diff % 86_400_000) / 3_600_000
	remain := fmt.Sprintf("%d 小时", hrs)
	if days > 0 {
		remain = fmt.Sprintf("%d 天 %d 小时", days, hrs)
	}
	return fmt.Sprintf("⏰ %s（还剩 %s）", txt, remain), false
}

func formatEventTime(ev *backend.DanmakuEvent) string {
	ms := ev.ReceivedAt
	if ms <= 0 {
		ms = ev.TS
	}
	if ms <= 0 {
		return "--:--:--"
	}
	return time.UnixMilli(ms).Local().Format("15:04:05")
}

func parseLimit(raw string, def, max int) int {
	raw = strings.TrimSpace(raw)
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func eventMatchesQuery(ev *backend.DanmakuEvent, needle string) bool {
	hit := func(s string) bool {
		return s != "" && strings.Contains(strings.ToLower(s), needle)
	}
	if hit(ev.RoomID) || hit(string(ev.Type)) || hit(ev.Type.Label()) {
		return true
	}
	if u := ev.User; u != nil {
		if hit(u.Nickname) || hit(u.ID) {
			return true
		}
		if u.FansClub != nil && hit(u.FansClub.Name) {
			return true
		}
		for _, b := range u.Badges {
			if hit(b) {
				return true
			}
		}
	}
	for _, key := range []string{"content", "giftName", "method"} {
		if hit(strData(ev.Data, key)) {
			return true
		}
	}
	for _, p := range backend.PartsOf(ev.Data) {
		if hit(p.Text) || hit(p.Name) {
			return true
		}
	}
	return hit(backend.SummarizeEvent(ev))
}
