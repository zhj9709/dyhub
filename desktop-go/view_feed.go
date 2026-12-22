package main

import (
	"fmt"
	"strings"

	"desktop-go/backend"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
)

func netImageRounded(url string, size, radius float32) ui.Element {
	return netimage.Image(url, netimage.Options{MaxSide: int(size * 3)}).Style(s.Of(
		s.Width(size), s.Height(size), s.Radius(radius), s.NoShrink(true),
	))
}

func netImageAvatar(url string, size float32) ui.Element {
	return netimage.Image(url, netimage.Options{MaxSide: int(size * 3), Placeholder: colAccent}).Style(s.Of(
		s.Width(size), s.Height(size), s.Radius(size/2), s.NoShrink(true),
	))
}

func (app *App) feedView() {
	ui.Box().Style(s.Of(
		s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
		s.Position(s.Relative), s.Background(colBG),
	)).Children(func() {
		list := ui.List(
			func() []FeedItem {
				app.feedRev.Get()
				return app.feedItems
			},
			func(it FeedItem) string { return it.Ev.ID },
			func(it FeedItem, _ ui.ListRow) {
				app.eventRow(it)
			},
		).FollowEnd().
			RowStyle(s.Of(s.PaddingBottom(6))).
			Style(s.Of(
				s.Grow(1), s.Height(s.Fill), s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0),
				s.Padding(16, 32, 16, 16),
			))
		list.KeepScrollbars(true)
		app.feedList = list

		ui.Watch(func() bool { return app.feedList.AtEnd() }, func(atEnd, prev bool) {
			app.atEnd = atEnd
			if app.atEndSig.Peek() != atEnd {
				app.atEndSig.Set(atEnd)
			}
			if atEnd && app.unread.Peek() != 0 {
				app.unread.Set(0)
			}
		})

		// 空状态
		ui.Show(func() bool {
			app.feedRev.Get()
			return len(app.feedItems) == 0
		}, func() {
			ui.Column().Style(s.Of(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
				s.Align(s.Center), s.Padding(40, 28, 0, 44),
			)).IgnoreInput(true).Children(func() {
				ui.Text(func() string {
					if app.findOpen.Get() && strings.TrimSpace(app.findQuery.Get()) != "" {
						return "当前事件流中没有匹配的事件。"
					}
					return "暂无事件。连接直播间后，实时弹幕将显示在这里。"
				}).Style(s.FontSize(13), s.TextColor(colMuted))
			})
		})

		// 查找栏（右上角浮层）
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(12), s.Right(40), s.ZIndex(20),
		)).Children(func() {
			ui.FindBar(app.findOpen, app.findQuery, func() int {
				return app.findCount.Get()
			}, app.findCurrent)
		})

		// 回到底部按钮 + 未读角标
		ui.Show(func() bool { return !app.atEndSig.Get() }, func() {
			ui.Box().Style(s.Of(
				s.Position(s.Absolute), s.Right(20), s.Bottom(20), s.Width(38), s.Height(38),
			)).Children(func() {
				jump := func() {
					app.atEnd = true
					app.atEndSig.Set(true)
					app.unread.Set(0)
					if app.feedList != nil {
						app.feedList.ScrollToEnd()
					}
				}
				btn := ui.Row().Style(s.Of(
					s.Width(38), s.Height(38), s.Radius(19), s.BorderWidth(1), s.BorderColor(colBorder),
					s.Background(colCard), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Hex("#F7F7F5"))),
					s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.14)}),
				)).Children(func() {
					if arrowDownSVG != nil {
						ui.Icon(arrowDownSVG).Style(s.Width(18), s.Height(18), s.TextColor(colAccentDark))
					} else {
						ui.Text("↓").Style(s.FontSize(16), s.TextColor(colAccentDark))
					}
				})
				btn.OnClick(jump)

				ui.Show(func() bool { return app.unread.Get() > 0 }, func() {
					countText := func() string {
						n := app.unread.Get()
						if n > 99 {
							return "99+"
						}
						return fmt.Sprintf("%d", n)
					}
					badge := ui.Row().Style(s.Of(
						s.Position(s.Absolute), s.Top(-6), s.Right(-6), s.MinWidth(19), s.Height(19),
						s.Padding(0, 4), s.Radius(10), s.Background(s.Hex("#D9534F")),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					)).Children(func() {
						ui.Text(countText).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(s.Hex("#FFFFFF")))
					})
					badge.OnClick(jump)
				})
			})
		})
	})
}

func isScreenChat(ev *backend.DanmakuEvent) bool {
	if ev == nil || ev.Type != backend.EventChat {
		return false
	}
	screen, _ := ev.Data["screenChat"].(bool)
	return screen
}

func (app *App) eventRow(item FeedItem) {
	ev := item.Ev
	rowBg := colCard
	rowBorder := colBorder
	switch item.Mark {
	case 2:
		rowBg = s.Hex("#FFE066")
		rowBorder = s.Hex("#E0A800")
	case 1:
		rowBg = s.Hex("#FFF7CC")
		rowBorder = s.Hex("#F0D889")
	}
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Background(rowBg),
		s.BorderWidth(1), s.BorderColor(rowBorder), s.Radius(10), s.Padding(8, 12),
		s.FontSize(13), s.TextColor(colText),
	))
	row.Children(func() {
		// 类型标签
		ui.Row().Style(s.Of(
			s.NoShrink(true), s.Padding(2, 8), s.Radius(20), s.Background(kindColor(ev.Type)),
			s.Align(s.Center),
		)).Children(func() {
			ui.Text(ev.Type.Label()).Style(s.FontSize(11), s.TextColor(s.Hex("#FFFFFF")), s.FontWeight(s.Medium))
		})
		if isScreenChat(ev) {
			label := "飘屏"
			if privilege, _ := ev.Data["privilege"].(bool); privilege {
				label = "特权飘屏"
			}
			smallChip(label, s.Hex("#FFF0E0"), s.Hex("#A85500"), s.Hex("#F2C28F"))
		}
		roomPill(ev.RoomID)

		if u := ev.User; u != nil {
			nick := u.Nickname
			if nick == "" {
				nick = u.ID
			}
			ui.Row().Style(s.Of(s.Width(26), s.Height(26), s.Radius(13), s.NoShrink(true))).Children(func() {
				avatarImage(u.Avatar, firstChar(nick), 26)
			})
			ui.Text(nick).Style(s.Of(
				s.NoShrink(true), s.MaxWidth(160), s.SingleLine(true),
				s.TextColor(colAccentDark), s.FontWeight(s.Semibold), s.FontSize(13),
			))
			pay := int64(0)
			if u.PayLevel != nil {
				pay = *u.PayLevel
			}
			if pay > 0 {
				smallChip(fmt.Sprintf("Lv%d", pay), s.Hex("#FFF3CC"), s.Hex("#8A5A00"), s.Hex("#F0D089"))
			} else {
				smallChip("Lv?", s.Hex("#F2F2F0"), s.Hex("#8A8A90"), s.Hex("#E0E0DC"))
			}
			if u.FansClub != nil && u.FansClub.Level > 0 {
				smallChip(fmt.Sprintf("团%d", u.FansClub.Level), s.Hex("#FFE9DB"), s.Hex("#9C4F16"), s.Hex("#F2CBAF"))
			}
		}

		ui.Box().Style(s.Of(s.Grow(1), s.MinWidth(0), s.TextColor(colText))).Children(func() {
			app.renderEventWhat(ev)
		})
		ui.Text(formatEventTime(ev)).Style(s.NoShrink(true), s.TextColor(colMuted), s.FontSize(11))
	})
}

func (app *App) renderEventWhat(ev *backend.DanmakuEvent) {
	switch ev.Type {
	case backend.EventChat:
		app.chatContent(ev)
	case backend.EventGift:
		app.giftContent(ev)
	default:
		ui.Text(eventWhat(ev)).Style(s.FontSize(13), s.TextColor(colText), s.LineHeight(1.45))
	}
}

func emojiElement(url string, sticker bool) ui.Element {
	if sticker {
		return netImageRounded(url, 48, 6)
	}
	return netImageRounded(url, 20, 3)
}

func (app *App) chatContent(ev *backend.DanmakuEvent) {
	sticker := false
	if b, ok := ev.Data["sticker"].(bool); ok {
		sticker = b
	}
	parts, hasParts := ev.Data["parts"].([]any)
	if hasParts {
		hasEmote := false
		for _, p := range parts {
			if obj, ok := p.(map[string]any); ok {
				if obj["type"] == "emote" {
					if url, _ := obj["url"].(string); url != "" {
						hasEmote = true
						break
					}
				}
			}
		}
		if hasEmote {
			ui.RichText(func() {
				for _, p := range parts {
					obj, ok := p.(map[string]any)
					if !ok {
						continue
					}
					if obj["type"] == "emote" {
						if url, _ := obj["url"].(string); url != "" {
							emojiElement(url, sticker)
						}
					} else if text, _ := obj["text"].(string); text != "" {
						ui.Text(text)
					}
				}
			}).Style(s.Of(s.FontSize(13), s.TextColor(colText), s.LineHeight(1.45)))
			return
		}
	}
	content := strData(ev.Data, "content")
	if content == "" {
		return
	}
	// 把 [表情名] 占位符替换为抖音 CDN 表情图（与 Web 版 renderEmojiText 一致）
	if len(emojiImages) > 0 && strings.Contains(content, "[") {
		type seg struct {
			text string
			url  string
		}
		var segs []seg
		found := false
		rest := content
		for {
			start := strings.Index(rest, "[")
			if start < 0 {
				break
			}
			rel := strings.Index(rest[start+1:], "]")
			if rel < 0 {
				break
			}
			end := start + 1 + rel
			key := rest[start : end+1]
			url, ok := emojiImages[key]
			if !ok {
				// 不是已知表情：把 '[' 当普通文本继续找下一个
				segs = append(segs, seg{text: rest[:start+1]})
				rest = rest[start+1:]
				continue
			}
			if start > 0 {
				segs = append(segs, seg{text: rest[:start]})
			}
			segs = append(segs, seg{url: url})
			found = true
			rest = rest[end+1:]
		}
		if found {
			if rest != "" {
				segs = append(segs, seg{text: rest})
			}
			ui.RichText(func() {
				for _, sg := range segs {
					if sg.url != "" {
						emojiElement(sg.url, sticker)
					} else if sg.text != "" {
						ui.Text(sg.text)
					}
				}
			}).Style(s.Of(s.FontSize(13), s.TextColor(colText), s.LineHeight(1.45)))
			return
		}
	}
	ui.Text(content).Style(s.FontSize(13), s.TextColor(colText), s.LineHeight(1.45))
}

func (app *App) giftContent(ev *backend.DanmakuEvent) {
	data := ev.Data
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
	ui.Row().Style(s.Of(
		s.Align(s.Center), s.Wrap(true), s.Gap(2), s.FontSize(13), s.TextColor(colText), s.LineHeight(1.45),
	)).Children(func() {
		if icon := strData(data, "giftIcon"); icon != "" && strings.HasPrefix(icon, "http") {
			netImageRounded(icon, 24, 4)
		} else {
			ui.Text("🎁").Style(s.FontSize(14))
		}
		ui.Text("送出 ").Style(s.FontSize(13), s.TextColor(colText))
		ui.Text(name).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colText))
		ui.Text(fmt.Sprintf(" ×%d", cnt)).Style(s.FontSize(13), s.TextColor(colText))
		if diamond > 0 {
			ui.Text(fmt.Sprintf("（%d钻）", diamond)).Style(s.FontSize(13), s.TextColor(colText))
		}
	})
}
