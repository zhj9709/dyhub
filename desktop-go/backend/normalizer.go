// 事件标准化器 —— 抖音私有协议 → 统一 DanmakuEvent

package backend

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const subscribeBadge int32 = 59

func firstURL(urls []string) string {
	for _, u := range urls {
		if strings.HasPrefix(u, "http") {
			return u
		}
	}
	return ""
}

func extractAvatar(u *User) string {
	for _, img := range []*Image{u.AvatarThumb, u.AvatarMedium, u.AvatarLarge} {
		if img != nil && len(img.URLList) > 0 {
			if strings.HasPrefix(img.URLList[0], "http") {
				return img.URLList[0]
			}
		}
	}
	return ""
}

func toFansClub(u *User) *DanmakuFansClub {
	if u.FansClub == nil || u.FansClub.Data == nil {
		return nil
	}
	d := u.FansClub.Data
	if d.ClubName == "" && d.Level == 0 {
		return nil
	}
	fc := &DanmakuFansClub{Name: d.ClubName, Level: d.Level}
	if d.UserFansClubStatus != 0 {
		v := d.UserFansClubStatus
		fc.Status = &v
	}
	if d.AnchorID != 0 {
		v := strconv.FormatInt(d.AnchorID, 10)
		fc.AnchorID = &v
	}
	return fc
}

func toBadges(images []Image) []string {
	var badges []string
	for _, image := range images {
		url := firstURL(image.URLList)
		if url == "" {
			url = image.URI
		}
		if image.ImageType == subscribeBadge || strings.Contains(url, "/subscribe_") {
			if strings.Contains(url, "yearly") {
				badges = append(badges, "V年")
			} else {
				badges = append(badges, "V")
			}
			continue
		}
		text := ""
		if image.Content != nil {
			text = strings.TrimSpace(image.Content.AlternativeText)
		}
		if text != "" && text != "勋章" {
			badges = append(badges, text)
		}
	}
	var unique []string
	for _, b := range badges {
		dup := false
		for _, u := range unique {
			if u == b {
				dup = true
				break
			}
		}
		if !dup {
			unique = append(unique, b)
		}
	}
	if len(unique) == 0 {
		return nil
	}
	return unique
}

func toDanmakuUser(user *User) *DanmakuUser {
	if user == nil {
		return nil
	}
	id := user.IDStr
	if id == "" {
		if user.ID != 0 {
			id = strconv.FormatUint(user.ID, 10)
		} else {
			return nil
		}
	}
	badgeList := user.BadgeImageList
	if len(user.NewBadgeImageList) > 0 {
		badgeList = user.NewBadgeImageList
	}
	du := &DanmakuUser{
		ID:       id,
		Nickname: user.NickName,
		Avatar:   extractAvatar(user),
		SecUID:   user.SecUID,
		FansClub: toFansClub(user),
		Badges:   toBadges(badgeList),
	}
	if user.PayGrade != nil {
		v := user.PayGrade.Level
		du.PayLevel = &v
	}
	return du
}

// toParts 富文本分段 → JSON 对象数组（emote / mention / text）。
func toParts(text *Text) []any {
	if text == nil {
		return nil
	}
	var parts []any
	for _, piece := range text.Pieces {
		if piece.ImageValue != nil && piece.ImageValue.Image != nil {
			image := piece.ImageValue.Image
			if url := firstURL(image.URLList); url != "" {
				obj := map[string]any{"type": "emote", "url": url}
				if image.Content != nil {
					name := image.Content.Name
					if name == "" {
						name = image.Content.AlternativeText
					}
					if name != "" {
						obj["name"] = name
					}
				}
				if image.Width > 0 {
					obj["width"] = image.Width
				}
				if image.Height > 0 {
					obj["height"] = image.Height
				}
				parts = append(parts, obj)
				continue
			}
		}
		if piece.UserValue != nil && piece.UserValue.User != nil {
			u := piece.UserValue.User
			obj := map[string]any{"type": "mention", "text": "@" + u.NickName}
			if u.IDStr != "" {
				obj["userId"] = u.IDStr
			} else if u.ID != 0 {
				obj["userId"] = strconv.FormatUint(u.ID, 10)
			}
			parts = append(parts, obj)
			continue
		}
		if piece.StringVal != "" {
			parts = append(parts, map[string]any{"type": "text", "text": piece.StringVal})
		}
	}
	return parts
}

func createTime(common *Common) int64 {
	var t int64
	if common != nil {
		t = int64(common.CreateTime)
	}
	if t <= 0 {
		return NowMs()
	}
	if t < 1_000_000_000_000 {
		return t * 1000
	}
	return t
}

func variantCommon(body DecodedBody) *Common {
	switch m := body.(type) {
	case *ChatMessage:
		return m.Common
	case *ScreenChatMessage:
		return m.Common
	case *PrivilegeScreenChatMessage:
		return m.Common
	case *EmojiChatMessage:
		return m.Common
	case *GiftMessage:
		return m.Common
	case *MemberMessage:
		return m.Common
	case *LikeMessage:
		return m.Common
	case *SocialMessage:
		return m.Common
	case *RoomUserSeqMessage:
		return m.Common
	}
	return nil
}

func variantUser(body DecodedBody) *User {
	switch m := body.(type) {
	case *ChatMessage:
		return m.User
	case *ScreenChatMessage:
		return m.User
	case *PrivilegeScreenChatMessage:
		return m.User
	case *EmojiChatMessage:
		return m.User
	case *GiftMessage:
		return m.User
	case *MemberMessage:
		return m.User
	case *LikeMessage:
		return m.User
	case *SocialMessage:
		return m.User
	}
	return nil
}

func chatData(m *EmojiChatMessage) (string, []any) {
	parts := toParts(m.EmojiContent)
	name := ""
	for _, p := range parts {
		if obj, ok := p.(map[string]any); ok {
			if obj["type"] == "emote" {
				if n, ok := obj["name"].(string); ok {
					name = n
				}
				break
			}
		}
	}
	content := m.DefaultContent
	if content == "" {
		content = name
	}
	return content, parts
}

func giftParts(m *GiftMessage) (string, string, string, int64, bool) {
	gift := m.Gift
	giftID := "0"
	if m.GiftID != 0 {
		giftID = strconv.FormatInt(m.GiftID, 10)
	} else if gift != nil {
		giftID = strconv.FormatInt(gift.ID, 10)
	}
	giftName := ""
	if gift != nil {
		giftName = gift.Name
	}
	var iconURLs []string
	if gift != nil {
		if gift.Icon != nil && len(gift.Icon.URLList) > 0 {
			iconURLs = gift.Icon.URLList
		} else if gift.Image != nil {
			iconURLs = gift.Image.URLList
		}
	}
	giftIcon := ""
	if len(iconURLs) > 0 && strings.HasPrefix(iconURLs[0], "http") {
		giftIcon = iconURLs[0]
	}
	var diamond int64
	var combo bool
	if gift != nil {
		diamond = int64(gift.DiamondCount)
		combo = gift.Combo
	}
	return giftID, giftName, giftIcon, diamond, combo
}

// Normalize 把一条抖音原始消息标准化为统一事件；无法识别返回 unknown，解码失败返回 nil。
func Normalize(msg *RawProtoMessage, roomID string) *DanmakuEvent {
	now := NowMs()
	decoded, ok := DecodeMessageBody(msg)
	if !ok {
		id := msg.MsgID
		if id == "" {
			id = fmt.Sprintf("%s:%d:%s", roomID, now, GenSuffix())
		}
		method := msg.Method
		return &DanmakuEvent{
			ID:         id,
			RoomID:     roomID,
			Platform:   "douyin",
			Type:       EventUnknown,
			TS:         now,
			ReceivedAt: now,
			RawMethod:  method,
			Data:       map[string]any{"method": method},
		}
	}
	baseID := msg.MsgID
	if baseID == "" {
		baseID = decoded.MsgID
	}
	if baseID == "" {
		baseID = fmt.Sprintf("%s:%d:%s", roomID, now, GenSuffix())
	}
	ts := createTime(variantCommon(decoded.Body))
	user := toDanmakuUser(variantUser(decoded.Body))

	kind := EventUnknown
	data := map[string]any{}
	switch m := decoded.Body.(type) {
	case *ChatMessage:
		kind = EventChat
		parts := toParts(m.RtfContentV2)
		if parts == nil {
			parts = toParts(m.RtfContent)
		}
		data["content"] = m.Content
		if parts != nil {
			data["parts"] = parts
		}
	case *ScreenChatMessage:
		// 飘屏弹幕：全屏滚动特效弹幕，按 chat 下发并标记 screenChat，任意 chat 消费端都能收到。
		kind = EventChat
		parts := toParts(m.RtfContentV2)
		if parts == nil {
			parts = toParts(m.RtfContent)
		}
		data["content"] = m.Content
		if parts != nil {
			data["parts"] = parts
		}
		data["screenChat"] = true
		if m.ScreenChatType != 0 {
			data["screenChatType"] = m.ScreenChatType
		}
		if m.Priority != 0 {
			data["priority"] = m.Priority
		}
	case *PrivilegeScreenChatMessage:
		kind = EventChat
		parts := toParts(m.RtfContentV2)
		if parts == nil {
			parts = toParts(m.RtfContent)
		}
		data["content"] = m.Content
		if parts != nil {
			data["parts"] = parts
		}
		data["screenChat"] = true
		data["privilege"] = true
		if m.Style != 0 {
			data["style"] = m.Style
		}
	case *EmojiChatMessage:
		kind = EventChat
		content, parts := chatData(m)
		data["content"] = content
		if parts != nil {
			data["parts"] = parts
		}
		data["sticker"] = true
		if m.EmojiID != 0 {
			data["emojiId"] = strconv.FormatInt(m.EmojiID, 10)
		}
	case *GiftMessage:
		kind = EventGift
		giftID, giftName, giftIcon, diamond, combo := giftParts(m)
		data["giftId"] = giftID
		data["giftName"] = giftName
		if giftIcon != "" {
			data["giftIcon"] = giftIcon
		}
		data["diamondCount"] = diamond
		data["repeatCount"] = m.RepeatCount
		data["comboCount"] = m.ComboCount
		data["groupCount"] = m.GroupCount
		data["repeatEnd"] = m.RepeatEnd != 0
		if m.GroupID != 0 {
			data["groupId"] = strconv.FormatInt(m.GroupID, 10)
		}
		data["combo"] = combo
		data["sendType"] = m.SendType
		if m.TraceID != "" {
			data["traceId"] = m.TraceID
		}
	case *MemberMessage:
		kind = EventMember
		data["memberCount"] = m.MemberCount
	case *LikeMessage:
		kind = EventLike
		data["count"] = m.Count
		data["total"] = m.Total
	case *SocialMessage:
		kind = EventFollow
		data["action"] = m.Action
	case *RoomUserSeqMessage:
		kind = EventRoom
		data["total"] = m.Total
		data["popularity"] = m.Popularity
		data["totalUser"] = m.TotalUser
	}
	return &DanmakuEvent{
		ID:         baseID,
		RoomID:     roomID,
		Platform:   "douyin",
		Type:       kind,
		TS:         ts,
		ReceivedAt: now,
		User:       user,
		RawMethod:  decoded.Method,
		Data:       data,
	}
}

// MakeRoomStatusEvent 生成 roomStatus 变更事件（不经去重）。
func MakeRoomStatusEvent(roomID, status string, errMsg string) *DanmakuEvent {
	now := NowMs()
	data := map[string]any{"status": status}
	if errMsg != "" {
		data["message"] = errMsg
	}
	return &DanmakuEvent{
		ID:         fmt.Sprintf("rs_%s_%d_%s", roomID, now, GenSuffix()),
		RoomID:     roomID,
		Platform:   "douyin",
		Type:       EventRoomStatus,
		TS:         now,
		ReceivedAt: now,
		Data:       data,
	}
}

// SummarizeEvent 房间事件文本摘要（给 UI 渲染用，不参与协议序列化）。
func SummarizeEvent(ev *DanmakuEvent) string {
	user := ""
	if ev.User != nil {
		user = ev.User.Nickname
	}
	switch ev.Type {
	case EventChat:
		content := ""
		if s, ok := ev.Data["content"].(string); ok {
			content = s
		}
		text := content
		if content == "" {
			var b strings.Builder
			if parts, ok := ev.Data["parts"].([]any); ok {
				for _, p := range parts {
					if obj, ok := p.(map[string]any); ok {
						if obj["type"] == "text" {
							if s, ok := obj["text"].(string); ok {
								b.WriteString(s)
							}
						} else {
							b.WriteString("[表情]")
						}
					}
				}
			}
			text = b.String()
		}
		return fmt.Sprintf("%s: %s", user, text)
	case EventGift:
		name := "礼物"
		if s, ok := ev.Data["giftName"].(string); ok && s != "" {
			name = s
		}
		count := int64(1)
		if v, ok := ev.Data["repeatCount"]; ok && v != nil {
			count = toI64(v)
		} else if v, ok := ev.Data["groupCount"]; ok && v != nil {
			count = toI64(v)
		}
		if count == 0 {
			count = 1
		}
		diamond := ev.DiamondCount()
		if count > 1 {
			return fmt.Sprintf("%s 送出 %s x%d（%d 钻）", user, name, count, diamond)
		}
		return fmt.Sprintf("%s 送出 %s（%d 钻）", user, name, diamond)
	case EventMember:
		return fmt.Sprintf("%s 进入直播间", user)
	case EventFollow:
		return fmt.Sprintf("%s 关注了主播", user)
	case EventLike:
		count := toI64(ev.Data["count"])
		return fmt.Sprintf("%s 点赞 x%d", user, count)
	case EventRoom:
		total := toI64(ev.Data["total"])
		return fmt.Sprintf("在线人数 %d", total)
	case EventRoomStatus:
		status, _ := ev.Data["status"].(string)
		msg, _ := ev.Data["message"].(string)
		if msg == "" {
			return fmt.Sprintf("房间状态: %s", status)
		}
		return fmt.Sprintf("房间状态: %s - %s", status, msg)
	default:
		method, _ := ev.Data["method"].(string)
		if method == "" {
			method = "unknown"
		}
		return "未识别消息: " + method
	}
}

var (
	metaNickRe    = regexp.MustCompile(`"nickname":"([^"]{1,80})"`)
	metaAvatarRe  = regexp.MustCompile(`"avatar":"(https:[^"]+?)"`)
	metaTitleRe   = regexp.MustCompile(`"title":"([^"]{1,200})"`)
	metaAnchorRe  = regexp.MustCompile(`"anchor":\{[^{}]{0,600}`)
	metaUIDRe     = regexp.MustCompile(`"id_str":"(\d+)"`)
	metaSecUIDRe  = regexp.MustCompile(`"sec_uid":"([^"]+)"`)
	roomStatusRe1 = regexp.MustCompile(`"roomStore":\{"roomInfo":\{"room":\{"id_str":"[^"]*","status":(\d+)`)
	roomStatusRe2 = regexp.MustCompile(`"room":\{"id_str":"[^"]*","status":(\d+)`)
)

// ParseRoomMeta 从直播间 HTML 解析主播信息。
func ParseRoomMeta(html string) *RoomMeta {
	clean := strings.ReplaceAll(html, "&quot;", `"`)
	clean = strings.ReplaceAll(clean, "&amp;", "&")
	clean = strings.ReplaceAll(clean, "&lt;", "<")
	clean = strings.ReplaceAll(clean, "&gt;", ">")
	capture := func(re *regexp.Regexp) string {
		if m := re.FindStringSubmatch(clean); len(m) > 1 {
			return m[1]
		}
		return ""
	}
	nickname := capture(metaNickRe)
	avatar := capture(metaAvatarRe)
	title := capture(metaTitleRe)
	unescaped := strings.ReplaceAll(clean, `\"`, `"`)
	anchor := metaAnchorRe.FindString(unescaped)
	uid := ""
	secUID := ""
	if anchor != "" {
		if m := metaUIDRe.FindStringSubmatch(anchor); len(m) > 1 {
			uid = m[1]
		}
		if m := metaSecUIDRe.FindStringSubmatch(anchor); len(m) > 1 {
			secUID = m[1]
		}
	}
	if nickname == "" && title == "" && uid == "" {
		return nil
	}
	return &RoomMeta{Nickname: nickname, UID: uid, SecUID: secUID, Avatar: avatar, Title: title}
}

// ParseRoomStatus 从直播间 HTML 解析开播状态（2 = 直播中，4 = 已结束）。
func ParseRoomStatus(html string) (int64, bool) {
	clean := strings.ReplaceAll(html, `\"`, `"`)
	clean = strings.ReplaceAll(clean, "&quot;", `"`)
	if m := roomStatusRe1.FindStringSubmatch(clean); len(m) > 1 {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			return n, true
		}
	}
	if m := roomStatusRe2.FindStringSubmatch(clean); len(m) > 1 {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}
