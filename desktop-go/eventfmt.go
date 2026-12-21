package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"desktop-go/backend"

	s "github.com/egoist/mygo/style"
)

// Web 版配色（dashboard.html :root）
var (
	colBG          = s.Hex("#F4F3EE")
	colCard        = s.Hex("#FFFFFF")
	colBorder      = s.Hex("#E4E3DD")
	colText        = s.Hex("#1A1B1C")
	colMuted       = s.Hex("#6B7280")
	colAccent      = s.Hex("#A3D5E8")
	colAccentHover = s.Hex("#93CADF")
	colAccentDark  = s.Hex("#4A90B8")
	colBtnText     = s.Hex("#123344")
	colGhostBG     = s.Hex("#EEEEEE")
	colGhostHover  = s.Hex("#E2E2E2")
	colDangerBG    = s.Hex("#F5D0CC")
	colDangerHover = s.Hex("#EFC0BB")
	colDangerText  = s.Hex("#AA3333")
	colPillBG      = s.Hex("#ECECF2")
	colPillFG      = s.Hex("#6B6B78")
	colFilterBG    = s.Hex("#F4F4F2")
	colActiveBG    = s.Hex("#EEF6FB")
	colSuccessText = s.Hex("#2D7A4C")
	colWarnText    = s.Hex("#A8781A")
)

func kindColor(kind backend.DanmakuEventType) s.Color {
	switch kind {
	case backend.EventChat:
		return s.Hex("#4A90B8")
	case backend.EventGift:
		return s.Hex("#D9A520")
	case backend.EventMember:
		return s.Hex("#3C9A5F")
	case backend.EventFollow:
		return s.Hex("#E07A3F")
	case backend.EventLike:
		return s.Hex("#D65F8F")
	case backend.EventRoom:
		return s.Hex("#7A7A85")
	case backend.EventRoomStatus:
		return s.Hex("#7C6BAD")
	default:
		return s.Hex("#999999")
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
		if parts, ok := data["parts"].([]any); ok {
			var out strings.Builder
			for _, p := range parts {
				obj, ok := p.(map[string]any)
				if !ok {
					continue
				}
				if obj["type"] == "emote" {
					name, _ := obj["name"].(string)
					if name == "" {
						name = "[表情]"
					}
					out.WriteString("[" + name + "]")
				} else if text, _ := obj["text"].(string); text != "" {
					out.WriteString(text)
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

func formatMillisClock(ms int64) string {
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
	if parts, ok := ev.Data["parts"].([]any); ok {
		for _, p := range parts {
			obj, ok := p.(map[string]any)
			if !ok {
				continue
			}
			for _, key := range []string{"text", "name"} {
				if s, ok := obj[key].(string); ok && hit(s) {
					return true
				}
			}
		}
	}
	return hit(backend.SummarizeEvent(ev))
}
