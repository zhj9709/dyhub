package main

import (
	"strconv"
	"strings"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo/core"
)

func applyTheme(cx *core.Scope) {
	t := core.DefaultTheme()
	t.Light.Background = colBG
	t.Light.Surface = colCard
	t.Light.SurfaceHover = core.RGB(0xF7F7F5)
	t.Light.SurfacePressed = core.RGB(0xEEEEEE)
	t.Light.Border = colBorder
	t.Light.Text = colText
	t.Light.TextMuted = colMuted
	t.Light.Accent = colAccent
	t.Light.AccentHover = colAccentHover
	t.Light.AccentPressed = colAccentPressed
	t.Light.AccentText = colBtnText
	t.Light.Danger = colDangerText
	t.Light.Warning = colWarnText
	t.Light.Success = colSuccessText
	t.Light.Selection = core.RGBA(0xA3D5E8, 0.55)
	t.Light.Focus = colAccentDark
	t.Light.Scrollbar = core.RGB(0xC9C8C2)
	for name, c := range map[string]core.Color{
		"inset": colFilterBG, "raised": colCard, "field": colCard, "fieldBorder": colBorder,
		"line": colBorder, "faint": core.RGB(0x9A9A9F), "accentFill": colAccent,
		"light": colText, "onLight": colWhite, "track": colBorder, "knob": colWhite,
		"code": colMonoInk, "info": colAccentDark, "down": colDangerText,
	} {
		t.Light.SetColor(name, c)
	}
	t.Radius = 8
	cx.SetTheme(t)
}

func (app *App) root(cx *core.Scope) core.Node {
	applyTheme(cx)
	initAssets()
	app.cx = cx
	cx.OnKey("mod+f", func() {
		app.activeTab.Set(0)
		app.setFindOpen(true)
	})
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() {
		if app.findOpen.GetUntracked() {
			app.setFindOpen(false)
		}
	})

	return core.View{
		Style: core.Style{
			Width: core.Pct(100), Height: core.Pct(100), FlexGrow: 1,
			Direction: core.Column, Background: colBG, Color: colText, FontSize: 13,
			Position: core.Relative,
		},
		Children: []core.Node{
			app.headerView(),
			core.Show{
				When: func() bool { return app.activeTab.Get() == 0 },
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Direction: core.Row, FlexGrow: 1, Width: core.Pct(100), MinHeight: core.Pt(0),
							Overflow: core.Hidden,
						},
						Children: []core.Node{app.sidebarView(), app.feedView()},
					}
				},
				Else: func(*core.Scope) core.Node { return app.docsView() },
			},
			app.footerView(),
			app.overlayView(),
		},
	}
}

func statItem(label string, val func() string) core.Node {
	return h(core.Style{AlignItems: core.AlignCenter, Gap: 4},
		core.Text{Content: label, Style: core.Style{FontSize: 12, Color: colMuted}},
		core.Text{ContentFunc: val, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightBold, Color: colText}},
	)
}

func (app *App) headerView() core.Node {
	var logo core.Node
	if len(logoPNG) > 0 {
		logo = core.Image{
			Source:     core.ImageSource{Data: logoPNG},
			ResizeMode: core.Contain,
			Style:      core.Style{Width: core.Pt(120), Height: core.Pt(30), FlexShrink: core.NoShrink},
		}
	}
	title := core.Text{
		Spans: []core.Span{
			{Content: "抖音 ", Style: core.Style{Color: colText}},
			{Content: "弹幕中台", Style: core.Style{Color: colAccentDark}},
		},
		Style: core.Style{FontSize: 18, FontWeight: core.FontWeightSemibold, FlexShrink: core.NoShrink},
	}

	stats := core.Show{
		When: func() bool { return app.snap.Get() != nil },
		Then: func(*core.Scope) core.Node {
			return h(core.Style{AlignItems: core.AlignCenter, Gap: 12, Wrap: core.Wrap},
				statItem("WS 客户端", func() string {
					if sn := app.snap.Get(); sn != nil {
						return strconv.FormatInt(sn.Server.WsClients, 10)
					}
					return ""
				}),
				statItem("累计事件", func() string {
					if sn := app.snap.Get(); sn != nil {
						return thousandSep(int64(sn.Server.TotalPublished))
					}
					return ""
				}),
				statItem("事件/分", func() string {
					app.snap.Get()
					return app.eventRate.Get()
				}),
				statItem("房间", func() string {
					if sn := app.snap.Get(); sn != nil {
						return strconv.Itoa(len(sn.Rooms))
					}
					return ""
				}),
			)
		},
	}

	tabBtn := func(label string, idx int) core.Node {
		return core.View{
			Role:  core.RoleButton,
			Label: label,
			OnPress: func(core.PressEvent) {
				app.activeTab.Set(idx)
			},
			Style: core.Style{Padding: core.Symmetric(6, 16), CornerRadius: 8},
			StyleFunc: func() core.Style {
				if app.activeTab.Get() == idx {
					return core.Style{
						Background: colCard,
						Color:      colText,
						Shadows:    []core.BoxShadow{{Offset: core.Point{X: 0, Y: 1}, Blur: 3, Color: core.RGBA(0x000000, 0.10)}},
					}
				}
				return core.Style{Color: colMuted}
			},
			Children: []core.Node{core.Text{
				Content: label,
				Style:   core.Style{FontSize: 13, FontWeight: core.FontWeightMedium},
			}},
		}
	}

	var ghIcon core.Node
	if githubSVG != nil {
		ghIcon = core.Icon{SVG: githubSVG, Label: "GitHub", Style: core.Style{Width: core.Pt(22), Height: core.Pt(22), Color: colMuted}}
	} else {
		ghIcon = core.Text{Content: "GitHub", Style: core.Style{FontSize: 12, Color: colMuted}}
	}
	gh := core.View{
		Role:  core.RoleButton,
		Label: "GitHub",
		OnPress: func(core.PressEvent) {
			if app.cx != nil {
				app.cx.OpenURL("https://github.com/ymstar/dyhub", nil)
			}
		},
		Style:    core.Style{FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{ghIcon},
	}

	return h(core.Style{
		AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16,
		Wrap: core.Wrap, Padding: core.Symmetric(12, 20), Background: colCard,
		Borders: core.Edges{Bottom: 1}, BorderColor: colBorder, FlexShrink: core.NoShrink, Width: core.Pct(100),
	},
		h(core.Style{AlignItems: core.AlignCenter, Gap: 16, MinWidth: core.Pt(0), Wrap: core.Wrap},
			logo, title, stats,
		),
		h(core.Style{AlignItems: core.AlignCenter, Gap: 16, FlexShrink: core.NoShrink},
			h(core.Style{AlignItems: core.AlignCenter, Gap: 4, Background: core.RGB(0xEEEEEE), CornerRadius: 10, Padding: core.All(3)},
				tabBtn("实时监控", 0), tabBtn("对接演示", 1),
			),
			gh,
		),
	)
}

func (app *App) footerView() core.Node {
	toastView := func(cx *core.Scope) core.Node {
		return h(core.Style{AlignItems: core.AlignCenter, Gap: 8},
			core.Text{
				ContentFunc: func() string { return app.toastText.Get() },
				Style:       core.Style{FontSize: 12},
				StyleFunc: func() core.Style {
					switch app.toastKind.Get() {
					case "error":
						return core.Style{Color: colDangerText}
					case "success":
						return core.Style{Color: colSuccessText}
					default:
						return core.Style{Color: colText}
					}
				},
			},
			core.View{
				Role:  core.RoleButton,
				Label: "关闭提示",
				OnPress: func(core.PressEvent) {
					app.toastText.Set("")
				},
				Style:    core.Style{Padding: core.Symmetric(0, 4)},
				Children: []core.Node{core.Text{Content: "×", Style: core.Style{FontSize: 14, Color: colMuted}}},
			},
		)
	}
	kernelView := func(cx *core.Scope) core.Node {
		return core.Text{
			ContentFunc: func() string {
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
			},
			Style: core.Style{FontSize: 12, Color: colMuted},
		}
	}
	return h(core.Style{
		AlignItems: core.AlignCenter, Gap: 16, Wrap: core.Wrap, Padding: core.Symmetric(8, 20),
		Borders: core.Edges{Top: 1}, BorderColor: colBorder, Background: colCard, FlexShrink: core.NoShrink, Width: core.Pct(100),
	},
		core.Show{
			When: func() bool { return app.toastText.Get() != "" },
			Then: toastView,
			Else: kernelView,
		},
		core.Text{Content: "消费端接入：WS /ws · SSE /api/events · Webhook /api/webhooks", Style: core.Style{FontSize: 12, Color: colMuted}},
	)
}

func (app *App) overlayView() core.Node {
	return core.Show{
		When: func() bool { return app.connRoom.Get() != "" },
		Then: func(*core.Scope) core.Node {
			return core.Dynamic(func(*core.Scope) core.Node { return app.connectingOverlayNode() })
		},
	}
}

func slotRow(label string, st int, spinner string) core.Node {
	dotBg := core.RGB(0xF0F0EE)
	dotBorder := colBorder
	dotFg := core.RGB(0x7A7A7A)
	textColor := colMuted
	weight := core.FontWeightNormal
	dotText := ""
	switch st {
	case 2:
		dotBg, dotBorder, dotFg = core.RGB(0xD9F0E3), core.RGB(0x2D7A4C), colSuccessText
		dotText = "✓"
	case 3:
		dotBg, dotBorder, dotFg = core.RGB(0xF3DADA), colDangerText, colDangerText
		textColor = colDangerText
		dotText = "✕"
	case 1:
		dotBg, dotBorder, dotFg = core.RGB(0xEEF6FB), colAccentDark, colAccentDark
		textColor = colText
		weight = core.FontWeightMedium
		dotText = spinner
	}
	return h(core.Style{AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(9, 0)},
		h(core.Style{
			Width: core.Pt(20), Height: core.Pt(20), CornerRadius: 10, BorderWidth: 1,
			BorderColor: dotBorder, Background: dotBg, AlignItems: core.AlignCenter,
			JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink,
		}, core.Text{Content: dotText, Style: core.Style{FontSize: 11, Color: dotFg}}),
		core.Text{Content: label, Style: core.Style{FontSize: 13, Color: textColor, FontWeight: weight}},
	)
}

func (app *App) connectingOverlayNode() core.Node {
	rid := app.connRoom.Get()
	done := app.connDone.Get()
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
	iconColor := colAccentDark
	barFrac := float32(0.4)
	switch done {
	case 1:
		title, note, icon, iconColor, barFrac = "连接成功", "弹幕采集已开始", "✓", core.RGB(0x52C41A), 1.0
	case 2:
		if timeout {
			title = "连接超时"
		} else {
			title = "连接失败"
		}
		icon, iconColor, barFrac = "✕", core.RGB(0xEA6668), 1.0
	default:
		title = "正在连接直播间"
		icon = spinner
		iconColor = colAccentDark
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

	children := []core.Node{
		// 顶部进度条
		v(core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Height: core.Pt(3), Background: core.RGBA(0x4A90B8, 0.15)},
			v(core.Style{Height: core.Pct(100), Width: core.Pct(barFrac * 100), Background: colAccentDark}),
		),
		h(core.Style{
			Width: core.Pt(52), Height: core.Pt(52), CornerRadius: 26, Background: core.RGB(0xEEF6FB),
			AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Margin: core.Edges{Bottom: 12},
		}, core.Text{Content: icon, Style: core.Style{FontSize: 26, FontWeight: core.FontWeightBold, Color: iconColor}}),
		core.Text{Content: title, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: colText}},
		core.Text{Content: rid, Style: core.Style{FontFamily: core.FontMonospace, FontSize: 12, Color: colMuted, Margin: core.Edges{Top: 4, Bottom: 16}}},
	}
	steps := []core.Node{v(core.Style{Width: core.Pct(100), Margin: core.Edges{Top: 4}})}
	for i, label := range stepLabels {
		steps = append(steps, slotRow(label, states[i], spinner))
	}
	children = append(children, steps...)
	if done == 2 && msg != "" {
		children = append(children, v(core.Style{
			Margin: core.Edges{Top: 14}, Width: core.Pct(100), Padding: core.Symmetric(8, 10), CornerRadius: 8,
			BorderWidth: 1, BorderColor: core.RGB(0xF3DADA), Background: core.RGB(0xFDF0F0),
		}, core.Text{Content: msg, Style: core.Style{Color: colDangerText, FontSize: 12, LineHeightMultiple: 1.5}}))
	}
	if note != "" {
		children = append(children, core.Text{Content: note, Style: core.Style{Margin: core.Edges{Top: 10}, FontSize: 11, Color: colMuted}})
	}

	card := v(core.Style{
		Width: core.Pt(340), AlignItems: core.AlignCenter, Overflow: core.Hidden, Position: core.Relative,
		Background: colCard, BorderWidth: 1, BorderColor: colBorder, CornerRadius: 18,
		Shadows: []core.BoxShadow{{Offset: core.Point{X: 0, Y: 12}, Blur: 40, Color: core.RGBA(0x000000, 0.10)}},
		Padding: core.Edges{Top: 26, Right: 24, Bottom: 22, Left: 24},
	}, children...)

	return core.View{
		OnPress: func(core.PressEvent) {},
		Style: core.Style{
			Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
			ZIndex: 100, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
			Background: core.RGBA(0xF4F3EE, 0.72),
		},
		Children: []core.Node{card},
	}
}
