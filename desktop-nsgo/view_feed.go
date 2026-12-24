package main

import (
	"fmt"
	"strings"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo/core"
)

const feedFollowThreshold core.Points = 32

func isScreenChat(ev *backend.DanmakuEvent) bool {
	if ev == nil || ev.Type != backend.EventChat {
		return false
	}
	screen, _ := ev.Data["screenChat"].(bool)
	return screen
}

func (app *App) feedView() core.Node {
	list := core.List{
		Ref: &app.feedListRef,
		Count: func() int {
			app.feedRev.Get()
			return len(app.feedItems)
		},
		Key: func(i int) any {
			app.feedRev.Get()
			if i < 0 || i >= len(app.feedItems) || app.feedItems[i].Ev == nil {
				return ""
			}
			return app.feedItems[i].Ev.ID
		},
		RowType: func(i int) any {
			app.feedRev.Get()
			if i < 0 || i >= len(app.feedItems) || app.feedItems[i].Ev == nil {
				return backend.DanmakuEventType("")
			}
			return app.feedItems[i].Ev.Type
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			kind, _ := row.Type().(backend.DanmakuEventType)
			return feedRowView{app: app, row: row, kind: kind}
		},
		MaintainVisibleContentPosition: &core.VisibleContentPosition{
			AutoscrollToBottomThreshold: feedFollowThreshold,
		},
		EstimatedSize: 46,
		Gap:           6,
		Style: core.Style{
			Width: core.Pct(100), Height: core.Pct(100), MinWidth: core.Pt(0), MinHeight: core.Pt(0),
			Padding: core.Edges{Top: 16, Right: 32, Bottom: 16, Left: 16},
		},
		OnScroll: func(ev core.ScrollEvent) { app.onFeedScroll(ev) },
	}

	empty := core.Show{
		When: func() bool {
			app.feedRev.Get()
			return len(app.feedItems) == 0
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0),
					AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
					Padding:       core.Edges{Top: 40, Right: 28, Bottom: 44, Left: 28},
					PointerEvents: core.PointerEventsNone,
				},
				Children: []core.Node{core.Text{
					ContentFunc: func() string {
						if app.findOpen.Get() && strings.TrimSpace(app.findQuery.Get()) != "" {
							return "当前事件流中没有匹配的事件。"
						}
						return "暂无事件。连接直播间后，实时弹幕将显示在这里。"
					},
					Style: core.Style{FontSize: 13, Color: colMuted},
				}},
			}
		},
	}

	findBar := core.Show{
		When: app.findOpen.Get,
		Then: func(*core.Scope) core.Node {
			in := fieldInput(app.findQuery, "搜索事件…", nil, func(string) { app.stepFind(1) })
			in.OnChange = func(text string) { app.setFindQuery(text) }
			in.Style = in.Style.Merge(core.Style{Width: core.Pt(190), Height: core.Pt(28), Padding: core.Symmetric(0, 8)})
			in.AutoFocus = true
			in.TestID = "find-input"
			return h(core.Style{
				Position: core.Absolute, Top: core.Pt(12), Right: core.Pt(40), ZIndex: 20,
				AlignItems: core.AlignCenter, Gap: 6, Background: colCard, BorderWidth: 1,
				BorderColor: colBorder, CornerRadius: 10, Padding: core.Symmetric(6, 8),
				Shadows: []core.BoxShadow{{Offset: core.Point{X: 0, Y: 4}, Blur: 14, Color: core.RGBA(0x000000, 0.10)}},
			},
				in,
				core.Text{
					ContentFunc: func() string {
						n := app.findCount.Get()
						if n <= 0 {
							return "0 / 0"
						}
						cur := app.findCurrent.Get() + 1
						return fmt.Sprintf("%d / %d", cur, n)
					},
					Style: core.Style{FontSize: 11, Color: colMuted, FlexShrink: core.NoShrink},
				},
				iconBtn(chevronUpIcon(), "上一个匹配", func() { app.stepFind(-1) }),
				iconBtn(chevronDownIcon(), "下一个匹配", func() { app.stepFind(1) }),
				iconBtn(closeIcon(), "关闭查找", func() { app.setFindOpen(false) }),
			)
		},
	}

	jump := core.Show{
		When: func() bool { return !app.atEndSig.Get() },
		Then: func(*core.Scope) core.Node {
			jumpBtn := core.View{
				Role:    core.RoleButton,
				Label:   "回到底部",
				OnPress: func(core.PressEvent) { app.jumpToEnd() },
				Style: core.Style{
					Width: core.Pt(38), Height: core.Pt(38), CornerRadius: 19, BorderWidth: 1, BorderColor: colBorder,
					Background: colCard, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
					Shadows: []core.BoxShadow{{Offset: core.Point{X: 0, Y: 6}, Blur: 18, Color: core.RGBA(0x000000, 0.14)}},
					Hover:   &core.Style{Background: core.RGB(0xF7F7F5)},
					Active:  &core.Style{Background: core.RGB(0xEEEEEE)},
				},
				Children: []core.Node{core.Icon{SVG: arrowDownIcon(), Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), Color: colAccentDark}}},
			}
			badge := core.Show{
				When: func() bool { return app.unread.Get() > 0 },
				Then: func(*core.Scope) core.Node {
					countText := func() string {
						n := app.unread.Get()
						if n > 99 {
							return "99+"
						}
						return fmt.Sprintf("%d", n)
					}
					return core.View{
						Role:    core.RoleButton,
						Label:   "未读事件",
						OnPress: func(core.PressEvent) { app.jumpToEnd() },
						Style: core.Style{
							Position: core.Absolute, Top: core.Pt(-6), Right: core.Pt(-6), MinWidth: core.Pt(19), Height: core.Pt(19),
							Padding: core.Symmetric(0, 4), CornerRadius: 10, Background: core.RGB(0xD9534F),
							AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{core.Text{ContentFunc: countText, Style: core.Style{FontSize: 10, FontWeight: core.FontWeightBold, Color: colWhite}}},
					}
				},
			}
			return v(core.Style{
				Position: core.Absolute, Right: core.Pt(20), Bottom: core.Pt(20), Width: core.Pt(38), Height: core.Pt(38), ZIndex: 15,
			}, jumpBtn, badge)
		},
	}

	return core.View{
		Style: core.Style{
			FlexGrow: 1, Height: core.Pct(100), MinWidth: core.Pt(0), MinHeight: core.Pt(0),
			Position: core.Relative, Background: colBG, Overflow: core.Hidden,
		},
		Children: []core.Node{list, empty, findBar, jump},
	}
}

type feedRowView struct {
	app  *App
	row  core.ListRow
	kind backend.DanmakuEventType
}

func (f feedRowView) evAt() *backend.DanmakuEvent {
	return f.app.feedItemAt(f.row.Index()).Ev
}

func (f feedRowView) userAt() *backend.DanmakuUser {
	ev := f.evAt()
	if ev == nil {
		return nil
	}
	return ev.User
}

func (f feedRowView) Render(cx *core.Scope) core.Node {
	children := []core.Node{
		// 类型标签
		v(core.Style{
			FlexShrink: core.NoShrink, Padding: core.Symmetric(2, 8), CornerRadius: 20,
			Background: kindColor(f.kind), AlignItems: core.AlignCenter,
		}, core.Text{
			Content: f.kind.Label(),
			Style:   core.Style{FontSize: 11, Color: colWhite, FontWeight: core.FontWeightMedium},
		}),
	}

	// 飘屏 / 特权飘屏
	if f.kind == backend.EventChat {
		children = append(children, core.Show{
			When: func() bool { return isScreenChat(f.evAt()) },
			Then: func(*core.Scope) core.Node {
				return v(core.Style{
					FlexShrink: core.NoShrink, Padding: core.Symmetric(2, 5), CornerRadius: 4,
					Background: core.RGB(0xFFF0E0), BorderWidth: 1, BorderColor: core.RGB(0xF2C28F),
					AlignItems: core.AlignCenter,
				}, core.Text{
					ContentFunc: func() string {
						ev := f.evAt()
						if ev == nil {
							return ""
						}
						if privilege, _ := ev.Data["privilege"].(bool); privilege {
							return "特权飘屏"
						}
						return "飘屏"
					},
					Style: core.Style{FontSize: 10, FontWeight: core.FontWeightBold, Color: core.RGB(0xA85500)},
				})
			},
		})
	}

	children = append(children, roomPillFunc(func() string {
		if ev := f.evAt(); ev != nil {
			return ev.RoomID
		}
		return ""
	}))

	// 用户信息
	children = append(children, core.Show{
		When: func() bool { return f.userAt() != nil },
		Then: func(*core.Scope) core.Node { return f.userCells() },
	})

	// 正文
	body := bodyStyle()
	var content core.Node
	switch f.kind {
	case backend.EventChat:
		content = core.Text{
			Style: body,
			SpansFunc: func() []core.Span {
				ev := f.evAt()
				if ev == nil {
					return nil
				}
				sticker, _ := ev.Data["sticker"].(bool)
				return chatSpans(ev, sticker)
			},
		}
	case backend.EventGift:
		content = core.Text{
			Style: body,
			SpansFunc: func() []core.Span {
				ev := f.evAt()
				if ev == nil {
					return nil
				}
				return giftSpans(ev)
			},
		}
	default:
		content = core.Text{
			ContentFunc: func() string {
				if ev := f.evAt(); ev != nil {
					return eventWhat(ev)
				}
				return ""
			},
			Style: body,
		}
	}
	children = append(children, v(core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Color: colText}, content))

	children = append(children, core.Text{
		ContentFunc: func() string {
			if ev := f.evAt(); ev != nil {
				return formatEventTime(ev)
			}
			return "--:--:--"
		},
		Style: core.Style{FlexShrink: core.NoShrink, Color: colMuted, FontSize: 11},
	})

	return core.View{
		Style: core.Style{
			Width: core.Pct(100), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
			Padding: core.Symmetric(8, 12), CornerRadius: 10, BorderWidth: 1,
			FontSize: 13, Color: colText,
		},
		StyleFunc: func() core.Style {
			f.app.feedRev.Get()
			item := f.app.feedItemAt(f.row.Index())
			rowBg, rowBorder := colCard, colBorder
			switch item.Mark {
			case 2:
				rowBg, rowBorder = core.RGB(0xFFE066), core.RGB(0xE0A800)
			case 1:
				rowBg, rowBorder = core.RGB(0xFFF7CC), core.RGB(0xF0D889)
			}
			return core.Style{Background: rowBg, BorderColor: rowBorder}
		},
		Children: children,
	}
}

func (f feedRowView) userCells() core.Node {
	avatar := core.View{
		Style: core.Style{
			Width: core.Pt(26), Height: core.Pt(26), CornerRadius: 13, Background: colAccent,
			FlexShrink: core.NoShrink, Overflow: core.Hidden,
		},
		Children: []core.Node{core.Show{
			When: func() bool {
				u := f.userAt()
				return u != nil && strings.TrimSpace(u.Avatar) != ""
			},
			Then: func(*core.Scope) core.Node {
				return core.Image{
					SourceFunc: func() core.ImageSource {
						u := f.userAt()
						if u == nil {
							return core.ImageSource{}
						}
						return core.Src(strings.TrimSpace(u.Avatar))
					},
					ResizeMode: core.Cover,
					Style:      core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				}
			},
			Else: func(*core.Scope) core.Node {
				return core.View{
					Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
					Children: []core.Node{core.Text{
						ContentFunc: func() string {
							u := f.userAt()
							if u == nil {
								return "?"
							}
							nick := u.Nickname
							if nick == "" {
								nick = u.ID
							}
							return firstChar(nick)
						},
						Style: core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold, Color: colWhite},
					}},
				}
			},
		}},
	}

	nick := core.Text{
		ContentFunc: func() string {
			u := f.userAt()
			if u == nil {
				return ""
			}
			if u.Nickname == "" {
				return u.ID
			}
			return u.Nickname
		},
		MaxLines: 1,
		Style:    core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pt(160), Color: colAccentDark, FontWeight: core.FontWeightSemibold, FontSize: 13},
	}

	payOf := func() int64 {
		u := f.userAt()
		if u == nil || u.PayLevel == nil {
			return 0
		}
		return *u.PayLevel
	}
	payChip := core.View{
		Style: core.Style{FlexShrink: core.NoShrink, Padding: core.Symmetric(2, 5), CornerRadius: 4, BorderWidth: 1, AlignItems: core.AlignCenter},
		StyleFunc: func() core.Style {
			if payOf() > 0 {
				return core.Style{Background: core.RGB(0xFFF3CC), BorderColor: core.RGB(0xF0D089), Color: core.RGB(0x8A5A00)}
			}
			return core.Style{Background: core.RGB(0xF2F2F0), BorderColor: core.RGB(0xE0E0DC), Color: core.RGB(0x8A8A90)}
		},
		Children: []core.Node{core.Text{
			ContentFunc: func() string {
				if pay := payOf(); pay > 0 {
					return fmt.Sprintf("Lv%d", pay)
				}
				return "Lv?"
			},
			Style: core.Style{FontSize: 10, FontWeight: core.FontWeightBold},
		}},
	}

	fansChip := core.Show{
		When: func() bool {
			u := f.userAt()
			return u != nil && u.FansClub != nil && u.FansClub.Level > 0
		},
		Then: func(*core.Scope) core.Node {
			return v(core.Style{
				FlexShrink: core.NoShrink, Padding: core.Symmetric(2, 5), CornerRadius: 4,
				Background: core.RGB(0xFFE9DB), BorderWidth: 1, BorderColor: core.RGB(0xF2CBAF), AlignItems: core.AlignCenter,
			}, core.Text{
				ContentFunc: func() string {
					u := f.userAt()
					if u == nil || u.FansClub == nil {
						return ""
					}
					return fmt.Sprintf("团%d", u.FansClub.Level)
				},
				Style: core.Style{FontSize: 10, FontWeight: core.FontWeightBold, Color: core.RGB(0x9C4F16)},
			})
		},
	}

	return core.Group{avatar, nick, payChip, fansChip}
}
