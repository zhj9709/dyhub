package main

import (
	"fmt"
	"strings"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo/core"
)

func (app *App) baseURL() string {
	if sn := app.snap.GetUntracked(); sn != nil && sn.Server.URL != "" {
		return sn.Server.URL
	}
	return "http://localhost:8758"
}

func (app *App) demoRoomID() string {
	if sn := app.snap.GetUntracked(); sn != nil {
		for _, r := range sn.Rooms {
			if r.RoomID != "" {
				return r.RoomID
			}
		}
	}
	return "708764876300"
}

func (app *App) copyText(text string) {
	if app.cx != nil {
		app.cx.SetClipboard(text)
	}
	app.setToast("success", "已复制："+text)
}

func (app *App) docsView() core.Node {
	baseURL := app.baseURL()
	host := strings.TrimPrefix(strings.TrimPrefix(baseURL, "http://"), "https://")
	wsProto := "ws"
	if strings.HasPrefix(baseURL, "https://") {
		wsProto = "wss"
	}
	rid := app.demoRoomID()
	wsAddr := wsProto + "://" + host + "/ws?roomId=" + rid + "&types=chat,gift"
	sseAddr := "http://" + host + "/api/events?roomId=" + rid + "&types=chat,gift"

	wsCode := strings.NewReplacer("{{ADDR}}", wsAddr).Replace(`// 弹幕墙 / 弹幕游戏
const ws = new WebSocket('{{ADDR}}');
ws.onmessage = (m) => {
  const ev = JSON.parse(m.data);
  if (ev.type === '__hello') return;
  // 房间未连接时后端自动触发采集，推送进度帧：
  if (ev.type === '__connecting') return console.log('房间连接中…');
  if (ev.type === '__connected') return console.log('房间已就绪');
  if (ev.type === '__error') return console.error(ev.error);
  // ev: { id, roomId, type, ts, user, data }
  console.log(ev.user?.nickname, ev.data?.content ?? ev.type);
};`)
	sseCode := strings.NewReplacer("{{ADDR}}", sseAddr).Replace(`// 浏览器一行接入
const es = new EventSource('{{ADDR}}');
es.onmessage = (e) => {
  const ev = JSON.parse(e.data);
  console.log(ev);
};`)
	whCode := strings.NewReplacer("{{HOST}}", host, "{{RID}}", rid).Replace(`# 注册 Webhook
curl -X POST http://{{HOST}}/api/webhooks \
  -H 'Content-Type: application/json' \
  -d '{"roomId":"{{RID}}","url":"https://your-server/hook","secret":"your-secret"}'

# 事件将 POST 到 url，带签名头：
# X-DyHub-Signature: sha256=<HMAC-SHA256(secret, body)>`)

	fieldStyle := core.Style{AlignItems: core.AlignCenter, Gap: 6, FontSize: 13, Color: colText}

	cardRow := h(core.Style{Gap: 12, Wrap: core.Wrap, Width: core.Pct(100), AlignItems: core.AlignStretch},
		v(core.Style{FlexGrow: 1, FlexBasis: core.Pt(320), MinWidth: core.Pt(320)},
			app.docCard("WebSocket", core.RGB(0xDCEBF5), core.RGB(0x2D6A9E), "实时推送 · 低延迟", wsAddr, true,
				"参数：roomId（选填，即连接时输入的直播间号 / live.douyin.com 链接尾号，如 708764876300；留空 = 订阅全部房间混流）· types（逗号分隔，chat,gift,member,follow,like,room,unknown）· minPayLevel（选填，财富/荣誉等级下限，如 20）· minFansLevel（选填，粉丝团等级下限）· minDiamond（选填，礼物钻石下限，仅作用于礼物）· excludeHiddenLevel（选填，=1 时把等级隐藏的用户按 0 级过滤）\n场景：网页弹幕墙 / 弹幕游戏 / 实时看板",
				wsCode),
		),
		v(core.Style{FlexGrow: 1, FlexBasis: core.Pt(320), MinWidth: core.Pt(320)},
			app.docCard("SSE", core.RGB(0xD9F0E3), colSuccessText, "EventSource · 一行接入", sseAddr, true,
				"参数：同 WebSocket（roomId / types / minPayLevel / minFansLevel / minDiamond / excludeHiddenLevel），GET 请求\n场景：浏览器原生订阅，无需额外依赖",
				sseCode),
		),
		v(core.Style{FlexGrow: 1, FlexBasis: core.Pt(320), MinWidth: core.Pt(320)},
			app.docCard("Webhook", core.RGB(0xFDF0D5), colWarnText, "服务端回调 · 签名鉴权", "POST /api/webhooks", false,
				"请求体：roomId（必填）· url（必填，接收地址）· secret（选填，HMAC-SHA256 签名）· types（选填，事件类型）· minPayLevel / minFansLevel / minDiamond / excludeHiddenLevel（选填，等级与礼物钻石下限）\n事件 POST 到 url，签名头：X-DyHub-Signature: sha256=<hmac>",
				whCode),
		),
	)

	channelBtn := core.View{
		Role:    core.RoleButton,
		Label:   "选择测试通道",
		OnPress: func(core.PressEvent) { app.testChannelWS.Set(!app.testChannelWS.Get()) },
		Style: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(6, 10),
			BorderWidth: 1, BorderColor: colBorder, CornerRadius: 8, Background: colCard, Color: colText,
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if app.testChannelWS.Get() {
						return "WebSocket"
					}
					return "SSE"
				},
				Style: core.Style{FontSize: 13, Color: colText},
			},
			core.Text{Content: "▾", Style: core.Style{FontSize: 10, Color: colMuted}},
		},
	}

	typesIn := fieldInput(app.testTypes, "chat,gift,member", nil, nil)
	typesIn.Style = typesIn.Style.Merge(core.Style{Width: core.Pt(150)})
	roomIn := fieldInput(app.testRoom, "空=全部房间", nil, nil)
	roomIn.Style = roomIn.Style.Merge(core.Style{Width: core.Pt(190)})

	statusDot := core.View{
		Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4},
		StyleFunc: func() core.Style {
			switch app.testDot.Get() {
			case "on":
				return core.Style{Background: core.RGB(0x52C41A)}
			case "pending":
				return core.Style{Background: core.RGB(0xF0A020)}
			default:
				return core.Style{Background: core.RGB(0xBBBBBB)}
			}
		},
	}

	fieldsRow := h(core.Style{AlignItems: core.AlignCenter, Gap: 12, Wrap: core.Wrap},
		h(fieldStyle,
			core.Text{Content: "通道", Style: core.Style{FontSize: 13, Color: colText}},
			channelBtn,
		),
		h(fieldStyle,
			core.Text{Content: "类型", Style: core.Style{FontSize: 13, Color: colText}},
			typesIn,
		),
		h(fieldStyle,
			core.Text{Content: "房间", Style: core.Style{FontSize: 13, Color: colText}},
			roomIn,
		),
		mainBtn("开始", app.startTest),
		dangerBtn("停止", app.stopTest),
		h(core.Style{AlignItems: core.AlignCenter, Gap: 6},
			statusDot,
			core.Text{ContentFunc: func() string { return app.testStatus.Get() }, Style: core.Style{FontSize: 12, Color: colMuted}},
		),
	)

	logList := core.List{
		Count: func() int {
			app.testLinesRev.Get()
			return len(app.testLines)
		},
		Key: func(i int) any {
			app.testLinesRev.Get()
			if i < 0 || i >= len(app.testLines) {
				return ""
			}
			return app.testLines[i].ID
		},
		RowType: func(i int) any {
			app.testLinesRev.Get()
			if i < 0 || i >= len(app.testLines) {
				return "sys"
			}
			if app.testLines[i].System {
				return "sys"
			}
			if app.testLines[i].Ev != nil {
				return app.testLines[i].Ev.Type
			}
			return "sys"
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			return testRowView{app: app, row: row}
		},
		Alignment:     core.ListAlignEnd,
		EstimatedSize: 28,
		Gap:           0,
		Style:         core.Style{Width: core.Pct(100), Height: core.Pct(100), Padding: core.All(10)},
	}

	logBox := core.View{
		Style: core.Style{
			Width: core.Pct(100), Height: core.Pt(300), Position: core.Relative,
			BorderWidth: 1, BorderColor: colBorder, CornerRadius: 10, Background: core.RGB(0xFAFAF8), Overflow: core.Hidden,
		},
		Children: []core.Node{
			logList,
			core.Show{
				When: func() bool {
					app.testLinesRev.Get()
					return len(app.testLines) == 0
				},
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
							AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, PointerEvents: core.PointerEventsNone,
						},
						Children: []core.Node{core.Text{Content: "点击\"开始\"订阅事件流，验证分发通道。", Style: core.Style{FontSize: 13, Color: colMuted}}},
					}
				},
			},
		},
	}

	testCard := v(core.Style{
		Width: core.Pct(100), Background: colCard, BorderWidth: 1, BorderColor: colBorder, CornerRadius: 14, Padding: core.All(16), Gap: 10,
	},
		core.Text{Content: "实时对接测试", Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: colText}},
		fieldsRow,
		logBox,
	)

	content := core.View{
		Style:    core.Style{Width: core.Pct(100), Padding: core.Edges{Top: 20, Right: 36, Bottom: 20, Left: 20}, Gap: 16},
		Children: []core.Node{cardRow, testCard},
	}
	return core.Scroll{
		Style:    core.Style{FlexGrow: 1, Width: core.Pct(100), MinHeight: core.Pt(0), Background: colBG},
		Children: []core.Node{content},
	}
}

func (app *App) docCard(badge string, badgeBg, badgeFg core.Color, title, addr string, copyable bool, params, code string) core.Node {
	addrChildren := []core.Node{
		core.Text{
			Content: addr,
			Style: core.Style{
				FontFamily: core.FontMonospace, FontSize: 12, LineHeightMultiple: 1.5, Color: colMonoInk,
				Padding: core.Edges{Right: func() core.Points {
					if copyable {
						return 52
					}
					return 0
				}()},
			},
		},
	}
	if copyable {
		addrChildren = append(addrChildren, core.View{
			Role:    core.RoleButton,
			Label:   "复制地址",
			OnPress: func(core.PressEvent) { app.copyText(addr) },
			Style: core.Style{
				Position: core.Absolute, Right: core.Pt(6), Top: core.Pt(6), Padding: core.Symmetric(3, 8),
				Background: colCard, BorderWidth: 1, BorderColor: colBorder, CornerRadius: 6,
				Hover: &core.Style{Background: colFilterBG}, Active: &core.Style{Background: colGhostBG},
			},
			Children: []core.Node{core.Text{Content: "复制", Style: core.Style{FontSize: 11, Color: colText}}},
		})
	}
	addrBox := core.View{
		Style: core.Style{
			Width: core.Pct(100), MinWidth: core.Pt(0), Padding: core.Symmetric(8, 10),
			Background: colFilterBG, CornerRadius: 8, Position: core.Relative,
		},
		Children: addrChildren,
	}

	codeText := core.Text{
		Content: code,
		Style: core.Style{
			FontFamily: core.FontMonospace, FontSize: 12, Color: colMonoInk,
			LineHeightMultiple: 1.55, WhiteSpace: core.WhiteSpaceNoWrap,
		},
	}
	codeBox := core.Scroll{
		Horizontal: true,
		Style: core.Style{
			Width: core.Pct(100), Background: core.RGB(0xF8F8F6),
			BorderWidth: 1, BorderColor: colBorder, CornerRadius: 8,
		},
		Children: []core.Node{v(core.Style{Padding: core.All(10)}, codeText)},
	}

	return v(core.Style{
		Width: core.Pct(100), FlexGrow: 1, Background: colCard, BorderWidth: 1, BorderColor: colBorder,
		CornerRadius: 14, Padding: core.All(16), Gap: 8,
	},
		h(core.Style{AlignItems: core.AlignCenter, Gap: 8},
			v(core.Style{Padding: core.Symmetric(2, 8), CornerRadius: 20, Background: badgeBg, AlignItems: core.AlignCenter},
				core.Text{Content: badge, Style: core.Style{FontSize: 11, FontWeight: core.FontWeightMedium, Color: badgeFg}},
			),
			core.Text{Content: title, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: colText}},
		),
		addrBox,
		core.Text{Content: params, Style: core.Style{FontSize: 12, Color: colMuted, LineHeightMultiple: 1.65}},
		codeBox,
	)
}

// ---------- 对接演示日志行 ----------

type testRowView struct {
	app *App
	row core.ListRow
}

func (tv testRowView) lineAt() TestLine {
	tv.app.testLinesRev.Get()
	idx := tv.row.Index()
	if idx < 0 || idx >= len(tv.app.testLines) {
		return TestLine{}
	}
	return tv.app.testLines[idx]
}

func (tv testRowView) Render(*core.Scope) core.Node {
	kind, _ := tv.row.Type().(string)
	if kind == "sys" {
		return tv.renderSystem()
	}
	evKind := backend.DanmakuEventType(kind)
	return tv.renderEvent(evKind)
}

func (tv testRowView) renderSystem() core.Node {
	row := core.View{
		Style: core.Style{
			Width: core.Pct(100), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6,
			Padding: core.Symmetric(2, 0), Borders: core.Edges{Bottom: 1}, BorderColor: core.RGB(0xECECE8),
		},
		StyleFunc: func() core.Style {
			line := tv.lineAt()
			color := colWarnText
			switch line.Kind {
			case "connected":
				color = colSuccessText
			case "error":
				color = colDangerText
			}
			return core.Style{Color: color}
		},
		Children: []core.Node{
			core.Text{ContentFunc: func() string { return tv.lineAt().Time }, Style: core.Style{FlexShrink: core.NoShrink, FontSize: 12, Color: core.RGB(0x999999)}},
			core.Text{
				ContentFunc: func() string { return tv.lineAt().Text },
				Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 12, FontWeight: core.FontWeightSemibold},
			},
		},
	}
	return row
}

func (tv testRowView) evAt() *backend.DanmakuEvent {
	return tv.lineAt().Ev
}

func (tv testRowView) userAt() *backend.DanmakuUser {
	if ev := tv.evAt(); ev != nil {
		return ev.User
	}
	return nil
}

func (tv testRowView) renderEvent(kind backend.DanmakuEventType) core.Node {
	body := core.Style{FontSize: 13, Color: colMonoInk, LineHeightMultiple: 1.45}
	var content core.Node
	switch kind {
	case backend.EventChat:
		content = core.Text{
			Style: body,
			SpansFunc: func() []core.Span {
				ev := tv.evAt()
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
				ev := tv.evAt()
				if ev == nil {
					return nil
				}
				return giftSpans(ev)
			},
		}
	default:
		content = core.Text{
			ContentFunc: func() string {
				if ev := tv.evAt(); ev != nil {
					return eventWhat(ev)
				}
				return ""
			},
			Style: body,
		}
	}

	avatar := core.View{
		Style: core.Style{
			Width: core.Pt(20), Height: core.Pt(20), CornerRadius: 10, Background: colAccent,
			FlexShrink: core.NoShrink, Overflow: core.Hidden,
		},
		Children: []core.Node{core.Show{
			When: func() bool {
				u := tv.userAt()
				return u != nil && strings.TrimSpace(u.Avatar) != ""
			},
			Then: func(*core.Scope) core.Node {
				return core.Image{
					SourceFunc: func() core.ImageSource {
						u := tv.userAt()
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
							u := tv.userAt()
							if u == nil {
								return "?"
							}
							nick := u.Nickname
							if nick == "" {
								nick = u.ID
							}
							return firstChar(nick)
						},
						Style: core.Style{FontSize: 9, FontWeight: core.FontWeightSemibold, Color: colWhite},
					}},
				}
			},
		}},
	}

	payOf := func() int64 {
		u := tv.userAt()
		if u == nil || u.PayLevel == nil {
			return 0
		}
		return *u.PayLevel
	}
	userCells := []core.Node{
		avatar,
		core.Text{
			ContentFunc: func() string {
				u := tv.userAt()
				if u == nil {
					return ""
				}
				if u.Nickname == "" {
					return u.ID
				}
				return u.Nickname
			},
			MaxLines: 1,
			Style:    core.Style{FlexShrink: core.NoShrink, FontSize: 12, Color: colAccentDark},
		},
		core.View{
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
		},
		core.Show{
			When: func() bool {
				u := tv.userAt()
				return u != nil && u.FansClub != nil && u.FansClub.Level > 0
			},
			Then: func(*core.Scope) core.Node {
				return v(core.Style{
					FlexShrink: core.NoShrink, Padding: core.Symmetric(2, 5), CornerRadius: 4,
					Background: core.RGB(0xFFE9DB), BorderWidth: 1, BorderColor: core.RGB(0xF2CBAF), AlignItems: core.AlignCenter,
				}, core.Text{
					ContentFunc: func() string {
						u := tv.userAt()
						if u == nil || u.FansClub == nil {
							return ""
						}
						return fmt.Sprintf("团%d", u.FansClub.Level)
					},
					Style: core.Style{FontSize: 10, FontWeight: core.FontWeightBold, Color: core.RGB(0x9C4F16)},
				})
			},
		},
	}

	rowChildren := []core.Node{
		core.Text{ContentFunc: func() string { return tv.lineAt().Time }, Style: core.Style{FlexShrink: core.NoShrink, FontSize: 12, Color: core.RGB(0x999999)}},
		core.Text{
			ContentFunc: func() string { return "[" + kind.Label() + "]" },
			Style:       core.Style{FlexShrink: core.NoShrink, FontSize: 12, FontWeight: core.FontWeightSemibold, Color: colAccentDark},
		},
	}
	rowChildren = append(rowChildren, core.Show{
		When: func() bool { return tv.userAt() != nil },
		Then: func(*core.Scope) core.Node { return core.Group(userCells) },
	})
	rowChildren = append(rowChildren, v(core.Style{MinWidth: core.Pt(0), Color: colMonoInk}, content))

	return core.View{
		Style: core.Style{
			Width: core.Pct(100), Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6,
			Padding: core.Symmetric(2, 0), Borders: core.Edges{Bottom: 1}, BorderColor: core.RGB(0xECECE8),
			FontSize: 12, Color: colMonoInk,
		},
		Children: rowChildren,
	}
}
