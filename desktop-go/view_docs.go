package main

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (app *App) baseURL() string {
	if sn := app.snap.Peek(); sn != nil && sn.Server.URL != "" {
		return sn.Server.URL
	}
	return "http://localhost:8758"
}

func (app *App) demoRoomID() string {
	if sn := app.snap.Peek(); sn != nil {
		for _, r := range sn.Rooms {
			if r.RoomID != "" {
				return r.RoomID
			}
		}
	}
	return "708764876300"
}

func (app *App) docsView() {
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

	fieldStyle := s.Of(s.Align(s.Center), s.Gap(6), s.FontSize(13), s.TextColor(colText))

	ui.ScrollView().Style(s.Of(
		s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Background(colBG),
		s.Padding(20, 36, 20, 20), s.Gap(16),
	)).KeepScrollbars(true).Children(func() {
		// 三个接入说明卡片
		ui.Row().Style(s.Of(s.Gap(12), s.Wrap(true), s.Width(s.Fill), s.Align(s.Stretch))).Children(func() {
			ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(320))).Children(func() {
				app.docCard("WebSocket", s.Hex("#DCEBF5"), s.Hex("#2D6A9E"), "实时推送 · 低延迟", wsAddr, true,
					"参数：roomId（选填，即连接时输入的直播间号 / live.douyin.com 链接尾号，如 708764876300；留空 = 订阅全部房间混流）· types（逗号分隔，chat,gift,member,follow,like,room,unknown）· minPayLevel（选填，财富/荣誉等级下限，如 20）· minFansLevel（选填，粉丝团等级下限）· minDiamond（选填，礼物钻石下限，仅作用于礼物）· excludeHiddenLevel（选填，=1 时把等级隐藏的用户按 0 级过滤）\n场景：网页弹幕墙 / 弹幕游戏 / 实时看板",
					wsCode)
			})
			ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(320))).Children(func() {
				app.docCard("SSE", s.Hex("#D9F0E3"), colSuccessText, "EventSource · 一行接入", sseAddr, true,
					"参数：同 WebSocket（roomId / types / minPayLevel / minFansLevel / minDiamond / excludeHiddenLevel），GET 请求\n场景：浏览器原生订阅，无需额外依赖",
					sseCode)
			})
			ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(320))).Children(func() {
				app.docCard("Webhook", s.Hex("#FDF0D5"), colWarnText, "服务端回调 · 签名鉴权", "POST /api/webhooks", false,
					"请求体：roomId（必填）· url（必填，接收地址）· secret（选填，HMAC-SHA256 签名）· types（选填，事件类型）· minPayLevel / minFansLevel / minDiamond / excludeHiddenLevel（选填，等级与礼物钻石下限）\n事件 POST 到 url，签名头：X-DyHub-Signature: sha256=<hmac>",
					whCode)
			})
		})

		// 实时对接测试
		ui.Column().Style(s.Of(
			s.Width(s.Fill), s.Background(colCard), s.BorderWidth(1), s.BorderColor(colBorder),
			s.Radius(14), s.Padding(16),
		)).Children(func() {
			ui.Text("实时对接测试").Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(colText), s.MarginBottom(10))
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(12), s.Wrap(true), s.MarginBottom(12))).Children(func() {
				// 通道
				ui.Row().Style(fieldStyle).Children(func() {
					ui.Text("通道").Style(s.FontSize(13), s.TextColor(colText))
					channelBtn := ui.Row().Style(s.Of(
						s.Align(s.Center), s.Gap(6), s.Padding(6, 10), s.BorderWidth(1), s.BorderColor(colBorder),
						s.Radius(8), s.Background(colCard), s.Cursor(s.CursorPointer), s.FontSize(13), s.TextColor(colText),
					)).Children(func() {
						ui.Text(func() string {
							if app.testChannelWS.Get() {
								return "WebSocket"
							}
							return "SSE"
						}).Style(s.FontSize(13), s.TextColor(colText))
						ui.Text("▾").Style(s.FontSize(10), s.TextColor(colMuted))
					})
					channelBtn.OnClick(func() {
						app.testChannelWS.Set(!app.testChannelWS.Peek())
					})
				})
				// 类型
				ui.Row().Style(fieldStyle).Children(func() {
					ui.Text("类型").Style(s.FontSize(13), s.TextColor(colText))
					ui.TextInput(app.testTypes).Placeholder("chat,gift,member").Style(s.Width(150))
				})
				// 房间
				ui.Row().Style(fieldStyle).Children(func() {
					ui.Text("房间").Style(s.FontSize(13), s.TextColor(colText))
					ui.TextInput(app.testRoom).Placeholder("空=全部房间").Style(s.Width(190))
				})
				// 开始
				startBtn := mainBtn("开始", app.startTest).Style(s.Dynamic(func() s.Attr {
					if app.testRunning.Get() {
						return s.Opacity(0.5)
					}
					return s.Opacity(1)
				}))
				_ = startBtn
				// 停止
				stopBtn := ui.Button("停止").Style(s.Of(
					s.Padding(8, 14), s.Radius(8), s.Background(colDangerBG), s.BorderWidth(0),
					s.TextColor(colDangerText), s.FontSize(13), s.FontWeight(s.Medium), s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						if app.testRunning.Get() {
							return s.Opacity(1)
						}
						return s.Opacity(0.6)
					}),
				)).OnClick(app.stopTest)
				_ = stopBtn
				// 状态
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6))).Children(func() {
					ui.Box().Style(s.Of(
						s.Width(8), s.Height(8), s.Radius(4),
						s.Dynamic(func() s.Attr {
							switch app.testDot.Get() {
							case "on":
								return s.Background(s.Hex("#52C41A"))
							case "pending":
								return s.Background(s.Hex("#F0A020"))
							default:
								return s.Background(s.Hex("#BBBBBB"))
							}
						}),
					))
					ui.Text(func() string { return app.testStatus.Get() }).Style(s.FontSize(12), s.TextColor(colMuted))
				})
			})

			// 测试日志框
			ui.Box().Style(s.Of(
				s.Width(s.Fill), s.Height(300), s.Position(s.Relative),
				s.BorderWidth(1), s.BorderColor(colBorder), s.Radius(10), s.Background(s.Hex("#FAFAF8")),
			)).Children(func() {
				ui.List(func() []TestLine {
					app.testLinesRev.Get()
					return app.testLines
				}, func(l TestLine) string { return l.ID }, func(l TestLine, _ ui.ListRow) {
					app.testLineRow(l)
				}).FollowEnd().Style(s.Of(
					s.Width(s.Fill), s.Height(s.Fill), s.Padding(10),
				)).KeepScrollbars(true)
				ui.Show(func() bool {
					app.testLinesRev.Get()
					return len(app.testLines) == 0
				}, func() {
					ui.Column().Style(s.Of(
						s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
						s.Align(s.Center), s.Justify(s.Center),
					)).IgnoreInput(true).Children(func() {
						ui.Text("点击\"开始\"订阅事件流，验证分发通道。").Style(s.FontSize(13), s.TextColor(colMuted))
					})
				})
			})
		})
	})
}

func (app *App) docCard(badge string, badgeBg, badgeFg s.Color, title, addr string, copyable bool, params, code string) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.Background(colCard), s.BorderWidth(1), s.BorderColor(colBorder),
		s.Radius(14), s.Padding(16),
	)).Children(func() {
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8), s.MarginBottom(4))).Children(func() {
			ui.Row().Style(s.Of(s.Padding(2, 8), s.Radius(20), s.Background(badgeBg), s.Align(s.Center))).Children(func() {
				ui.Text(badge).Style(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(badgeFg))
			})
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(colText))
		})

		// 地址块
		ui.Box().Style(s.Of(
			s.Width(s.Fill), s.MinWidth(0), s.MarginTop(8), s.MarginBottom(8),
			s.Padding(8, 10), s.Background(colFilterBG), s.Radius(8),
		)).Children(func() {
			rightPad := float32(0)
			if copyable {
				rightPad = 52
			}
			ui.Text(addr).Style(s.Of(
				s.Font("Consolas"), s.FontSize(12), s.LineHeight(1.5), s.TextColor(s.Hex("#333333")),
				s.PaddingRight(rightPad),
			))
			if copyable {
				copyBtn := ui.Row().Style(s.Of(
					s.Position(s.Absolute), s.Right(6), s.Top(6), s.Padding(3, 8),
					s.Background(colCard), s.BorderWidth(1), s.BorderColor(colBorder), s.Radius(6),
					s.Cursor(s.CursorPointer),
				)).Children(func() {
					ui.Text("复制").Style(s.FontSize(11), s.TextColor(colText))
				})
				copyBtn.OnClick(func() {
					ui.Current().WriteClipboard(addr)
					app.setToast("success", "已复制："+addr)
				})
			}
		})

		ui.Text(params).Style(s.FontSize(12), s.TextColor(colMuted), s.LineHeight(1.65))
		ui.Box().Style(s.Of(
			s.Width(s.Fill), s.MarginTop(8), s.Background(s.Hex("#F8F8F6")),
			s.BorderWidth(1), s.BorderColor(colBorder), s.Radius(8), s.Padding(10),
			s.Overflow(s.ScrollX),
		)).Children(func() {
			ui.Text(code).Style(s.Of(
				s.Font("Consolas"), s.FontSize(12), s.TextColor(s.Hex("#333333")),
				s.LineHeight(1.55), s.NoWrap(true),
			))
		})
	})
}

func (app *App) testLineRow(line TestLine) {
	if line.System {
		color := colWarnText
		switch line.Kind {
		case "connected":
			color = colSuccessText
		case "error":
			color = colDangerText
		}
		ui.Row().Style(s.Of(
			s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(2, 0),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Hex("#ECECE8")),
			s.FontSize(12),
		)).Children(func() {
			ui.Text(line.Time).Style(s.NoShrink(true), s.TextColor(s.Hex("#999999")), s.FontSize(12))
			ui.Text(line.Text).Style(s.Grow(1), s.MinWidth(0), s.FontWeight(s.Semibold), s.TextColor(color), s.FontSize(12))
		})
		return
	}
	ev := line.Ev
	if ev == nil {
		return
	}
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(6), s.Padding(2, 0),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Hex("#ECECE8")),
		s.FontSize(12), s.TextColor(s.Hex("#333333")),
	))
	row.Children(func() {
		ui.Text(line.Time).Style(s.NoShrink(true), s.TextColor(s.Hex("#999999")), s.FontSize(12))
		ui.Text("["+ev.Type.Label()+"]").Style(s.NoShrink(true), s.FontWeight(s.Semibold), s.TextColor(colAccentDark), s.FontSize(12))
		if u := ev.User; u != nil {
			nick := u.Nickname
			if nick == "" {
				nick = u.ID
			}
			avatarImage(u.Avatar, firstChar(nick), 20)
			ui.Text(nick).Style(s.NoShrink(true), s.TextColor(colAccentDark), s.FontSize(12))
			pay := int64(0)
			if u.PayLevel != nil {
				pay = *u.PayLevel
			}
			if pay > 0 {
				smallChip("Lv"+strconv.FormatInt(pay, 10), s.Hex("#FFF3CC"), s.Hex("#8A5A00"), s.Hex("#F0D089"))
			} else {
				smallChip("Lv?", s.Hex("#F2F2F0"), s.Hex("#8A8A90"), s.Hex("#E0E0DC"))
			}
			if u.FansClub != nil && u.FansClub.Level > 0 {
				smallChip("团"+strconv.FormatInt(int64(u.FansClub.Level), 10), s.Hex("#FFE9DB"), s.Hex("#9C4F16"), s.Hex("#F2CBAF"))
			}
		}
		ui.Box().Style(s.Of(s.MinWidth(0), s.TextColor(s.Hex("#333333")))).Children(func() {
			app.renderEventWhat(ev)
		})
	})
}
