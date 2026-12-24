package main

import (
	"runtime"
	"strconv"
	"strings"

	"desktop-go/backend"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func applyTheme(c *ui.Context) {
	t := ui.LightTheme()
	t.Background = colBG
	t.Surface = colCard
	t.SurfaceHover = s.Hex("#F7F7F5")
	t.SurfacePressed = s.Hex("#EEEEEE")
	t.Border = colBorder
	t.BorderStrong = s.Hex("#C8C7C0")
	t.Text = colText
	t.TextMuted = colMuted
	t.Accent = colAccent
	t.AccentHover = colAccentHover
	t.AccentPressed = s.Hex("#85BCD2")
	t.AccentText = colBtnText
	// MyGo 默认在窗口失焦时把 Accent 换成灰色 InactiveAccent (#71717a)，
	// 与这里自定义的浅蓝主题不协调；保持与 Accent 一致，避免勾选框/选中态突然变灰。
	t.InactiveAccent = colAccent
	t.Danger = colDangerText
	t.Warning = colWarnText
	t.Success = colSuccessText
	t.Selection = s.RGBA(163, 213, 232, 0.55)
	t.Focus = colAccentDark
	t.Scrollbar = s.Hex("#C9C8C2")
	t.Inverse = colText
	t.InverseText = s.Hex("#FFFFFF")
	t.Radius = 8
	t.FontSize = 13
	t.Spacing = 4
	if runtime.GOOS == "windows" {
		t.Font = "Microsoft YaHei"
	}
	c.SetTheme(t)
}

func (app *App) view() {
	c := ui.Current()
	initAssets()
	if app.ctx == nil {
		app.ctx = c
		applyTheme(c)
		app.startLoops()
	}

	// 全局查找与滚动联动
	ui.Watch(app.findOpen.Get, func(open, prev bool) {
		if open == prev {
			return
		}
		app.onFindOpenChanged(open)
	})
	ui.Watch(app.findQuery.Get, func(q, prev string) {
		if q == prev {
			return
		}
		app.onFindQueryChanged()
	})
	ui.Watch(func() [2]int {
		return [2]int{app.findCurrent.Get(), app.findCount.Get()}
	}, func(v, prev [2]int) {
		if v == prev {
			return
		}
		app.onFindCurrentChanged()
	})
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		app.activeTab.Set(0)
		app.findOpen.Set(true)
	})

	rootStyle := s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Background(colBG), s.TextColor(colText), s.FontSize(13),
	)
	ui.Column().Style(rootStyle).Children(func() {
		app.headerView()
		ui.Show(func() bool { return app.activeTab.Get() == 0 }, func() {
			ui.Row().Style(s.Of(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip))).Children(func() {
				app.sidebarView()
				app.feedView()
			})
		}, func() {
			app.docsView()
		})
		app.footerView()
		app.overlayView()
	})
}

func statItem(label string, val func() string) {
	ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(4))).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(colMuted))
		ui.Text(val).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(colText))
	})
}

func (app *App) headerView() {
	ui.Row().Style(s.Of(
		s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(16), s.Wrap(true),
		s.Padding(12, 20), s.Background(colCard),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(colBorder),
		s.NoShrink(true), s.Width(s.Fill),
	)).Children(func() {
		// 左侧：logo + 标题 + 统计
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(16), s.MinWidth(0), s.Wrap(true))).Children(func() {
			if logoBitmap != nil {
				ui.Image(logoBitmap).Style(s.Width(120), s.Height(30), s.NoShrink(true))
			}
			ui.RichText(func() {
				ui.Text("抖音 ").Style(s.TextColor(colText))
				ui.Text("弹幕中台").Style(s.TextColor(colAccentDark))
			}).Style(s.FontSize(18), s.FontWeight(s.Semibold), s.NoShrink(true))
			ui.Show(func() bool { return app.snap.Get() != nil }, func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(12), s.Wrap(true))).Children(func() {
					statItem("WS 客户端", func() string {
						if sn := app.snap.Get(); sn != nil {
							return strconv.FormatInt(sn.Server.WsClients, 10)
						}
						return ""
					})
					statItem("累计事件", func() string {
						if sn := app.snap.Get(); sn != nil {
							return thousandSep(int64(sn.Server.TotalPublished))
						}
						return ""
					})
					statItem("事件/分", func() string {
						app.snap.Get()
						return app.eventRate.Get()
					})
					statItem("房间", func() string {
						if sn := app.snap.Get(); sn != nil {
							return strconv.Itoa(len(sn.Rooms))
						}
						return ""
					})
				})
			})
		})

		// 右侧：Tab 切换 + GitHub
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(16), s.NoShrink(true))).Children(func() {
			ui.Row().Style(s.Of(
				s.Align(s.Center), s.Gap(4), s.Background(s.Hex("#EEEEEE")), s.Radius(10), s.Padding(3),
			)).Children(func() {
				tabBtn := func(label string, idx int) {
					el := ui.Row().Style(s.Of(
						s.Padding(6, 16), s.Radius(8), s.Cursor(s.CursorPointer),
						s.Dynamic(func() s.Attr {
							if app.activeTab.Get() == idx {
								return s.Of(s.Background(colCard), s.TextColor(colText), s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.1)}))
							}
							return s.Of(s.TextColor(colMuted))
						}),
					)).Children(func() {
						ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Medium))
					})
					el.OnClick(func() { app.activeTab.Set(idx) })
				}
				tabBtn("实时监控", 0)
				tabBtn("对接演示", 1)
			})
			gh := ui.Row().Style(s.Of(s.Cursor(s.CursorPointer), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))).Children(func() {
				if githubSVG != nil {
					ui.Icon(githubSVG).Style(s.Width(22), s.Height(22), s.TextColor(colMuted))
				} else {
					ui.Text("GitHub").Style(s.FontSize(12), s.TextColor(colMuted))
				}
			})
			gh.OnClick(func() { ui.Current().OpenURL("https://github.com/ymstar/dyhub") })
		})
	})
}

func (app *App) footerView() {
	toastView := func() {
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(func() string { return app.toastText.Get() }).Style(
				s.FontSize(12),
				s.Dynamic(func() s.Attr {
					switch app.toastKind.Get() {
					case "error":
						return s.TextColor(colDangerText)
					case "success":
						return s.TextColor(colSuccessText)
					default:
						return s.TextColor(colText)
					}
				}),
			)
			closeBtn := ui.Row().Style(s.Of(s.Cursor(s.CursorPointer), s.Padding(0, 4))).Children(func() {
				ui.Text("×").Style(s.FontSize(14), s.TextColor(colMuted))
			})
			closeBtn.OnClick(func() { app.toastText.Set("") })
		})
	}
	ui.Row().Style(s.Of(
		s.Align(s.Center), s.Gap(16), s.Wrap(true), s.Padding(8, 20),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(colBorder), s.Background(colCard),
		s.NoShrink(true), s.Width(s.Fill),
	)).Children(func() {
		ui.Show(func() bool { return app.toastText.Get() != "" }, toastView, func() {
			ui.Text(func() string {
				kernel := "真实浏览器 + CDP 帧截获"
				if sn := app.snap.Get(); sn != nil {
					switch sn.Kernel {
					case "lightweight":
						kernel = "纯代码直连 wss + X-Bogus 签名"
					case "auto":
						kernel = "自动（游客轻量 / 登录浏览器）"
					}
				}
				return "DyHub v0.1 · 采集内核：" + kernel
			}).Style(s.FontSize(12), s.TextColor(colMuted))
		})
		ui.Text("消费端接入：WS /ws · SSE /api/events · Webhook /api/webhooks").Style(s.FontSize(12), s.TextColor(colMuted))
	})
}

func (app *App) overlayView() {
	ui.Show(func() bool { return app.connRoom.Get() != "" }, func() {
		ui.Dynamic(func() { app.renderConnectingOverlay() })
	})
}

func (app *App) renderConnectingOverlay() {
	rid := app.connRoom.Get()
	done := app.connDone.Get() // 0 连接中，1 成功，2 失败
	msg := app.connMsg.Get()
	tick := app.tick.Get()
	var snap *backend.AppSnapshot
	if sn := app.snap.Get(); sn != nil {
		snap = sn
	}
	progressStep := "launching"
	var roomMeta *backend.RoomInfo
	if snap != nil {
		for i := range snap.Rooms {
			if snap.Rooms[i].RoomID == rid {
				roomMeta = &snap.Rooms[i]
				break
			}
		}
	}
	if roomMeta != nil && roomMeta.Progress != nil && roomMeta.Progress.Step != "" {
		progressStep = roomMeta.Progress.Step
	}

	var states [3]int
	switch done {
	case 1:
		states = [3]int{2, 2, 2}
	case 2:
		states = [3]int{2, 3, 0}
	default:
		if progressStep == "listening" {
			states = [3]int{2, 1, 0}
		} else if progressStep == "live" {
			states = [3]int{2, 2, 2}
		} else {
			states = [3]int{1, 0, 0}
		}
	}
	spinners := [4]string{"◐", "◓", "◑", "◒"}
	spinner := spinners[((tick%4)+4)%4]
	timeout := strings.Contains(msg, "超时")
	lightweight := snap != nil && snap.Kernel == "lightweight"
	autoKernel := snap != nil && snap.Kernel == "auto"
	var title, note, icon string
	var iconColor s.Color
	barFrac := 0.4
	switch done {
	case 1:
		title, note, icon, iconColor, barFrac = "连接成功", "弹幕采集已开始", "✓", s.Hex("#52C41A"), 1.0
	case 2:
		if timeout {
			title = "连接超时"
		} else {
			title = "连接失败"
		}
		icon, iconColor, barFrac = "✕", s.Hex("#EA6668"), 1.0
	default:
		title = "正在连接直播间"
		icon, iconColor = spinner, colAccentDark
		if lightweight {
			note = "正在建立直连通道，通常需要几秒"
		} else if autoKernel {
			note = "游客账号自动轻量直连，登录账号使用浏览器采集"
		} else {
			note = "浏览器内核冷启动约需 3~15 秒"
		}
		if progressStep == "listening" {
			barFrac = 0.7
		}
	}

	stepLabels := [3]string{"启动浏览器 · 打开直播间页面", "订阅监听弹幕通道", "连接成功，开始采集"}
	if lightweight {
		stepLabels[0] = "解析直播间 · 生成签名"
	} else if autoKernel {
		stepLabels[0] = "建立采集通道"
	}

	ui.Column().Style(s.Of(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.ZIndex(100), s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.RGBA(244, 243, 238, 0.72)),
	)).OnClick(func() {}).Children(func() {
		card := ui.Column().Style(s.Of(
			s.Width(340), s.Align(s.Center), s.Overflow(s.Clip),
			s.Background(colCard), s.BorderWidth(1), s.BorderColor(colBorder), s.Radius(18),
			s.Shadow(s.BoxShadow{Y: 12, Blur: 40, Color: s.RGBA(0, 0, 0, 0.10)}),
			s.Padding(26, 24, 22, 24),
		))
		card.Children(func() {
			ui.Box().Style(s.Of(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(3),
				s.Background(s.RGBA(74, 144, 184, 0.15)),
			)).Children(func() {
				ui.Box().Style(s.Of(s.Height(s.Fill), s.Width(s.Percent(float32(barFrac*100))), s.Background(colAccentDark)))
			})
			ui.Row().Style(s.Of(
				s.Width(52), s.Height(52), s.Radius(26), s.Background(s.Hex("#EEF6FB")),
				s.Align(s.Center), s.Justify(s.Center), s.MarginBottom(12),
			)).Children(func() {
				ui.Text(icon).Style(s.FontSize(26), s.FontWeight(s.Bold), s.TextColor(iconColor))
			})
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(colText))
			ui.Text(rid).Style(s.Font("Consolas"), s.FontSize(12), s.TextColor(colMuted), s.MarginTop(4), s.MarginBottom(16))

			ui.Column().Style(s.Of(s.Width(s.Fill), s.MarginTop(4))).Children(func() {
				for i, label := range stepLabels {
					st := states[i]
					dotBg := s.Hex("#F0F0EE")
					dotBorder := colBorder
					dotFg := s.Hex("#F0F0EE")
					textColor := colMuted
					weight := s.Regular
					dotText := ""
					switch st {
					case 2:
						dotBg, dotBorder, dotFg = s.Hex("#D9F0E3"), s.Hex("#2D7A4C"), colSuccessText
						dotText = "✓"
					case 3:
						dotBg, dotBorder, dotFg = s.Hex("#F3DADA"), colDangerText, colDangerText
						textColor = colDangerText
						dotText = "✕"
					case 1:
						dotBg, dotBorder, dotFg = s.Hex("#EEF6FB"), colAccentDark, colAccentDark
						textColor = colText
						weight = s.Medium
						dotText = spinner
					}
					ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(10), s.Padding(9, 0))).Children(func() {
						ui.Row().Style(s.Of(
							s.Width(20), s.Height(20), s.Radius(10), s.BorderWidth(1), s.BorderColor(dotBorder),
							s.Background(dotBg), s.Align(s.Center), s.Justify(s.Center),
							s.FontSize(11), s.TextColor(dotFg), s.NoShrink(true),
						)).Children(func() {
							ui.Text(dotText).Style(s.FontSize(11), s.TextColor(dotFg))
						})
						ui.Text(label).Style(s.FontSize(13), s.TextColor(textColor), s.FontWeight(weight))
					})
				}
			})
			if done == 2 && msg != "" {
				ui.Column().Style(s.Of(
					s.MarginTop(14), s.Width(s.Fill), s.Padding(8, 10), s.Radius(8),
					s.BorderWidth(1), s.BorderColor(s.Hex("#F3DADA")), s.Background(s.Hex("#FDF0F0")),
				)).Children(func() {
					ui.Text(msg).Style(s.TextColor(colDangerText), s.FontSize(12), s.LineHeight(1.5))
				})
			}
			if note != "" {
				ui.Text(note).Style(s.MarginTop(10), s.FontSize(11), s.TextColor(colMuted))
			}
		})
	})
}
