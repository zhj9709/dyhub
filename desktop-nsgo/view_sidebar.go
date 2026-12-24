package main

import (
	"fmt"
	"strings"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo/core"
)

func eachDynamic[T any, K comparable](items func() []T, key func(T) K, row func(T) core.Node) core.Node {
	return core.Each(items, key, func(cx *core.Scope, item func() T, index func() int) core.Node {
		return core.Dynamic(func(*core.Scope) core.Node { return row(item()) })
	})
}

func (app *App) submitCreateAccount() {
	name := app.accountNameInput.GetUntracked()
	if strings.TrimSpace(name) == "" {
		app.setToast("error", "账号名称不能为空")
		return
	}
	if app.rt != nil {
		app.rt.CreateAccount(name)
	}
	app.creatingAccount.Set(false)
	app.accountNameInput.Set("")
}

func (app *App) submitCookie() {
	target := app.cookieTarget.GetUntracked()
	if target == "" {
		return
	}
	cookie := app.cookieInput.GetUntracked()
	if strings.TrimSpace(cookie) == "" {
		app.setToast("error", "Cookie 不能为空")
		return
	}
	if app.rt != nil {
		app.rt.ImportCookie(target, cookie)
	}
	app.cookieTarget.Set("")
	app.cookieInput.Set("")
}

func (app *App) sidebarView() core.Node {
	content := core.View{
		Style: core.Style{
			Width: core.Pct(100), Padding: core.Edges{Top: 16, Right: 16, Bottom: 16, Left: 16}, Gap: 16,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					sn := app.snap.Get()
					return sn != nil && sn.Server.Status == "error"
				},
				Then: func(*core.Scope) core.Node {
					return v(core.Style{
						Padding: core.All(8), CornerRadius: 8, BorderWidth: 1,
						BorderColor: core.RGB(0xF3DADA), Background: core.RGB(0xFDF0F0), Width: core.Pct(100),
					}, core.Text{
						ContentFunc: func() string {
							sn := app.snap.Get()
							if sn == nil {
								return ""
							}
							return fmt.Sprintf("管理 API 端口 %d 启动失败：%s（界面仍可使用）", sn.Server.Port, sn.Server.Error)
						},
						Style: core.Style{FontSize: 12, Color: colDangerText},
					})
				},
			},
			app.accountsSection(),
			v(core.Style{Width: core.Pct(100), Height: core.Pt(1), Background: colBorder}),
			app.connectSection(),
			app.roomsSection(),
			app.filtersSection(),
			app.viewRoomsSection(),
		},
	}
	return core.View{
		Style: core.Style{
			Width: core.Pt(320), Height: core.Pct(100), FlexShrink: core.NoShrink, Background: colCard,
			Borders: core.Edges{Right: 1}, BorderColor: colBorder,
		},
		Children: []core.Node{
			core.Scroll{
				Style:    core.Style{FlexGrow: 1, Width: core.Pct(100), MinHeight: core.Pt(0)},
				Children: []core.Node{content},
			},
		},
	}
}

func (app *App) accountsSection() core.Node {
	createRow := core.Show{
		When: app.creatingAccount.Get,
		Then: func(*core.Scope) core.Node {
			in := fieldInput(app.accountNameInput, "账号名称（如：小号A、备用号）", nil, func(string) { app.submitCreateAccount() })
			in.Style = in.Style.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0)})
			in.AutoFocus = true
			return h(core.Style{AlignItems: core.AlignCenter, Gap: 8},
				in,
				cardBtn("创建", btnPrimary, app.submitCreateAccount),
				cardBtn("取消", btnGhost, func() {
					app.creatingAccount.Set(false)
					app.accountNameInput.Set("")
				}),
			)
		},
	}

	cookieBox := core.Show{
		When: func() bool { return app.cookieTarget.Get() != "" },
		Then: func(*core.Scope) core.Node {
			target := app.cookieTarget.Get()
			name := target
			if sn := app.snap.Get(); sn != nil {
				for _, a := range sn.Accounts {
					if a.ID == target {
						name = a.Name
						break
					}
				}
			}
			in := fieldInput(app.cookieInput, "粘贴 Cookie（含 sessionid_ss 的整行）", nil, func(string) { app.submitCookie() })
			in.Style = in.Style.Merge(core.Style{Width: core.Pct(100), MinWidth: core.Pt(0)})
			return v(core.Style{
				Gap: 8, Padding: core.All(8), BorderWidth: 1, BorderColor: colBorder, CornerRadius: 8,
				Background: core.RGB(0xFAFAF8), Width: core.Pct(100),
			},
				core.Text{Content: "导入 Cookie 到「" + name + "」", Style: core.Style{FontSize: 11, Color: colMuted}},
				in,
				h(core.Style{AlignItems: core.AlignCenter, Gap: 8},
					cardBtn("确认", btnPrimary, app.submitCookie),
					cardBtn("取消", btnGhost, func() {
						app.cookieTarget.Set("")
						app.cookieInput.Set("")
					}),
				),
			)
		},
	}

	loginBox := core.Show{
		When: func() bool {
			sn := app.snap.Get()
			return sn != nil && sn.Login.Status != "idle" && sn.Login.Message != ""
		},
		Then: func(*core.Scope) core.Node {
			return core.Dynamic(func(*core.Scope) core.Node {
				sn := app.snap.Get()
				if sn == nil || sn.Login.Message == "" {
					return core.Group{}
				}
				login := sn.Login
				color := colText
				switch login.Status {
				case "error", "expired":
					color = colDangerText
				case "success":
					color = colSuccessText
				}
				active := login.Status == "opening" || login.Status == "waiting"
				label := "关闭"
				if active {
					label = "取消"
				}
				return h(core.Style{
					AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 10), BorderWidth: 1,
					BorderColor: colBorder, CornerRadius: 8, Width: core.Pct(100), Margin: core.Edges{Top: 2},
				},
					core.Text{Content: login.Message, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 12, Color: color, LineHeightMultiple: 1.5}},
					ghostBoxBtn(label, func() {
						if app.rt != nil {
							app.rt.CancelLogin()
						}
						app.loginAccountID.Set("")
					}),
				)
			})
		},
	}

	return col(
		h(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
			sectionTitle("账号管理"),
			cardBtn("+ 新建", btnPrimary, func() { app.creatingAccount.Set(!app.creatingAccount.Get()) }),
		),
		createRow,
		core.Show{
			When: func() bool {
				sn := app.snap.Get()
				return sn == nil || len(sn.Accounts) == 0
			},
			Then: func(*core.Scope) core.Node {
				return h(core.Style{Width: core.Pct(100), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(12, 0)},
					core.Text{Content: "暂无账号，点击「新建」创建", Style: core.Style{FontSize: 12, Color: colMuted}},
				)
			},
		},
		eachDynamic(
			func() []backend.AccountStatus {
				sn := app.snap.Get()
				if sn == nil {
					return nil
				}
				return sn.Accounts
			},
			func(a backend.AccountStatus) string { return a.ID },
			func(acc backend.AccountStatus) core.Node { return app.accountRow(acc) },
		),
		cookieBox,
		loginBox,
	)
}

func (app *App) accountRow(acc backend.AccountStatus) core.Node {
	dotColor := core.RGB(0xCCCCCC)
	statusText := "无 cookie"
	switch {
	case acc.HasLogin:
		dotColor = colSuccessText
		statusText = "已登录"
	case acc.HasCookie:
		dotColor = colWarnText
		statusText = "游客 cookie"
	}
	loginActiveHere := func() bool {
		sn := app.snap.Get()
		if sn == nil {
			return false
		}
		active := sn.Login.Status == "opening" || sn.Login.Status == "waiting"
		return active && app.loginAccountID.Get() == acc.ID
	}

	nameRowChildren := []core.Node{
		v(core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: dotColor, FlexShrink: core.NoShrink}),
		txt1(acc.Name, core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: colText, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}),
	}
	if acc.Name == "默认" {
		nameRowChildren = append(nameRowChildren, roomPill("默认"))
	}

	actions := []core.Node{}
	actions = append(actions, core.Show{
		When: func() bool { return !acc.HasLogin && !loginActiveHere() },
		Then: func(*core.Scope) core.Node {
			return cardBtn("登录", btnPrimary, func() {
				app.loginAccountID.Set(acc.ID)
				if app.rt != nil {
					app.rt.StartLogin(acc.ID)
				}
			})
		},
	})
	actions = append(actions,
		cardBtn("导入 Cookie", btnGhost, func() {
			app.cookieTarget.Set(acc.ID)
			app.cookieInput.Set("")
		}),
	)
	if acc.HasCookie {
		actions = append(actions, cardBtn("清除", btnGhost, func() {
			if app.rt != nil {
				app.rt.ClearCookie(acc.ID)
			}
		}))
	}
	actions = append(actions, cardBtn("×", btnDanger, func() {
		if app.rt != nil {
			app.rt.DeleteAccount(acc.ID)
		}
		if app.connectAccount.GetUntracked() == acc.ID {
			app.connectAccount.Set("")
		}
		if app.cookieTarget.GetUntracked() == acc.ID {
			app.cookieTarget.Set("")
		}
		if app.loginAccountID.GetUntracked() == acc.ID {
			app.loginAccountID.Set("")
		}
	}))

	children := []core.Node{
		h(core.Style{Width: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
			v(core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
				h(core.Style{AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0)}, nameRowChildren...),
				core.Text{Content: statusText, Style: core.Style{FontSize: 11, Color: colMuted}},
			),
			h(core.Style{AlignItems: core.AlignCenter, Gap: 3, Wrap: core.Wrap, JustifyContent: core.JustifyEnd, FlexShrink: core.NoShrink}, actions...),
		),
	}
	if acc.HasCookie {
		if acc.CookieExpiresAt != nil {
			text, expired := formatExpiry(*acc.CookieExpiresAt)
			color := colMuted
			if expired {
				color = colDangerText
			}
			children = append(children, txt1(text, core.Style{Width: core.Pct(100), FontSize: 11, Color: color}))
		} else {
			children = append(children, txt1("过期时间未知", core.Style{Width: core.Pct(100), FontSize: 11, Color: colMuted}))
		}
	}
	return core.View{
		Style: core.Style{
			Width: core.Pct(100), Gap: 3, BorderWidth: 1, BorderColor: colBorder, CornerRadius: 10,
			Padding: core.Symmetric(8, 10),
		},
		Children: children,
	}
}

func (app *App) connectSection() core.Node {
	trigger := core.View{
		Role:  core.RoleButton,
		Label: "选择账号",
		OnPress: func(core.PressEvent) {
			app.accountPickerOpen.Set(!app.accountPickerOpen.Get())
			app.roomPickerOpen.Set(false)
		},
		Style: core.Style{
			Direction: core.Row, FlexGrow: 1, MinWidth: core.Pt(0), AlignItems: core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Symmetric(6, 8),
			BorderWidth: 1, CornerRadius: 8, Background: colCard, Color: colText,
		},
		StyleFunc: func() core.Style {
			if app.accountPickerOpen.Get() {
				return core.Style{BorderColor: colAccentDark}
			}
			return core.Style{BorderColor: colBorder}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					id := app.connectAccount.Get()
					if id == "" {
						return "默认账号"
					}
					if sn := app.snap.Get(); sn != nil {
						for _, a := range sn.Accounts {
							if a.ID == id {
								return a.Name
							}
						}
					}
					return "默认账号"
				},
				MaxLines: 1,
				Style:    core.Style{MinWidth: core.Pt(0), FontSize: 12, Color: colText},
			},
			core.Text{Content: "▾", Style: core.Style{FontSize: 10, Color: colMuted, FlexShrink: core.NoShrink}},
		},
	}

	roomIn := fieldInput(app.roomInput, "房间号，如 708764876300", nil, func(string) { app.submitConnect() })
	roomIn.Style = roomIn.Style.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0)})

	picker := core.Show{
		When: app.accountPickerOpen.Get,
		Then: func(*core.Scope) core.Node {
			return v(core.Style{
				Width: core.Pct(100), BorderWidth: 1, BorderColor: colBorder, CornerRadius: 8,
				Background: colCard, Overflow: core.Hidden,
			},
				app.accountOption("默认账号", "", true),
				eachDynamic(
					func() []backend.AccountStatus {
						sn := app.snap.Get()
						if sn == nil {
							return nil
						}
						var out []backend.AccountStatus
						for _, a := range sn.Accounts {
							if a.Name != "默认" {
								out = append(out, a)
							}
						}
						return out
					},
					func(a backend.AccountStatus) string { return a.ID },
					func(acc backend.AccountStatus) core.Node {
						label := acc.Name
						if !acc.HasLogin {
							label += "（未登录）"
						}
						return app.accountOption(label, acc.ID, false)
					},
				),
			)
		},
	}

	return col(
		sectionTitle("连接直播间"),
		h(core.Style{AlignItems: core.AlignCenter, Gap: 8},
			roomIn,
			mainBtn("连接", app.submitConnect),
		),
		h(core.Style{AlignItems: core.AlignCenter, Gap: 8},
			core.Text{Content: "账号", Style: core.Style{FontSize: 12, Color: colMuted}},
			trigger,
		),
		picker,
		core.Text{Content: "多账号不能同时订阅同一直播间", Style: core.Style{FontSize: 10, Color: colMuted}},
	)
}

func (app *App) accountOption(label, id string, isDefault bool) core.Node {
	return core.View{
		Role:  core.RoleButton,
		Label: label,
		OnPress: func(core.PressEvent) {
			app.connectAccount.Set(id)
			app.accountPickerOpen.Set(false)
		},
		Style: core.Style{Padding: core.Symmetric(6, 8), FlexShrink: core.NoShrink, Hover: &core.Style{Background: colFilterBG}},
		StyleFunc: func() core.Style {
			selected := app.connectAccount.Get() == id
			if isDefault {
				selected = app.connectAccount.Get() == ""
			}
			if selected {
				return core.Style{Color: colAccentDark}
			}
			return core.Style{Color: colText}
		},
		Children: []core.Node{core.Text{Content: label, Style: core.Style{FontSize: 12}}},
	}
}

func roomStatusDisplay(status string) (string, core.Color, core.Color) {
	switch status {
	case "live":
		return "直播中", core.RGB(0xD9F0E3), colSuccessText
	case "connecting":
		return "连接中", core.RGB(0xFDF0D5), colWarnText
	case "stopped":
		return "已停止", core.RGB(0xE8E8EE), core.RGB(0x6B6B78)
	case "closed":
		return "已关闭", core.RGB(0xF3DADA), colDangerText
	case "error":
		return "连接失败", core.RGB(0xF3DADA), colDangerText
	default:
		return status, core.RGB(0xE8E8EE), core.RGB(0x6B6B78)
	}
}

func (app *App) roomsSection() core.Node {
	return col(
		sectionTitle("已连接房间"),
		core.Each(
			func() []backend.RoomInfo {
				sn := app.snap.Get()
				if sn == nil {
					return nil
				}
				return sn.Rooms
			},
			func(r backend.RoomInfo) string { return r.RoomID },
			func(cx *core.Scope, item func() backend.RoomInfo, index func() int) core.Node {
				rid := core.Untracked(cx, func() string { return item().RoomID })
				return app.roomRow(rid, item)
			},
		),
	)
}

func (app *App) accountNameByID(id string) string {
	if sn := app.snap.Get(); sn != nil {
		for _, a := range sn.Accounts {
			if a.ID == id {
				return a.Name
			}
		}
	}
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (app *App) roomAccountID(rid string) string {
	if sn := app.snap.GetUntracked(); sn != nil {
		for _, r := range sn.Rooms {
			if r.RoomID == rid {
				return r.AccountID
			}
		}
	}
	return ""
}

func (app *App) startRoomConnect(rid string) {
	acc := app.roomAccountID(rid)
	if acc == "" {
		acc = app.connectAccount.GetUntracked()
	}
	app.startConnect(rid, acc)
}

func (app *App) roomRow(rid string, get func() backend.RoomInfo) core.Node {
	nickOf := func() string {
		room := get()
		if room.Meta != nil {
			if n := strings.TrimSpace(room.Meta.Nickname); n != "" {
				return n
			}
		}
		return "未知主播"
	}
	avatarOf := func() string {
		room := get()
		if room.Meta != nil {
			return strings.TrimSpace(room.Meta.Avatar)
		}
		return ""
	}
	titleOf := func() string {
		room := get()
		if room.Meta != nil {
			return strings.TrimSpace(room.Meta.Title)
		}
		return ""
	}
	badgeOf := func() string {
		room := get()
		if room.AccountID == "" {
			return ""
		}
		return app.accountNameByID(room.AccountID)
	}
	statusOf := func() (string, core.Color, core.Color) {
		return roomStatusDisplay(get().Status)
	}

	statusText := core.Text{
		ContentFunc: func() string {
			text, _, _ := statusOf()
			return text
		},
		StyleFunc: func() core.Style {
			_, _, fg := statusOf()
			return core.Style{FontSize: 11, Color: fg}
		},
	}
	statusBadge := core.View{
		Style: core.Style{FlexShrink: core.NoShrink, Padding: core.Symmetric(2, 8), CornerRadius: 20, AlignItems: core.AlignCenter},
		StyleFunc: func() core.Style {
			_, bg, _ := statusOf()
			return core.Style{Background: bg}
		},
		Children: []core.Node{statusText},
	}

	titleRow := h(core.Style{AlignItems: core.AlignStart, Gap: 4, Width: core.Pct(100), MinWidth: core.Pt(0)},
		core.Text{
			ContentFunc: nickOf,
			MaxLines:    1,
			Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 13, FontWeight: core.FontWeightSemibold, Color: colText, LineHeightMultiple: 1.3},
		},
		statusBadge,
	)

	metaRow := core.Show{
		When: func() bool { return titleOf() != "" || badgeOf() != "" },
		Then: func(*core.Scope) core.Node {
			return h(core.Style{AlignItems: core.AlignCenter, Gap: 6, Width: core.Pct(100), MinWidth: core.Pt(0)},
				core.Show{
					When: func() bool { return titleOf() != "" },
					Then: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc: titleOf,
							MaxLines:    1,
							Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 11, Color: colMuted},
						}
					},
				},
				core.Show{
					When: func() bool { return badgeOf() != "" },
					Then: func(*core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								FlexShrink: core.NoShrink, Padding: core.Symmetric(1, 6), CornerRadius: 10,
								Background: colPillBG, AlignItems: core.AlignCenter,
							},
							Children: []core.Node{core.Text{
								ContentFunc: badgeOf,
								MaxLines:    1,
								Style:       core.Style{FontSize: 10, FontFamily: core.FontMonospace, Color: colPillFG},
							}},
						}
					},
				},
			)
		},
	}

	stopBtn := core.Show{
		When: func() bool {
			st := get().Status
			return st == "connecting" || st == "live"
		},
		Then: func(*core.Scope) core.Node {
			return cardBtn("停止", btnDanger, func() {
				if app.rt != nil {
					app.rt.DisconnectRoom(rid)
				}
			})
		},
	}
	connectBtn := core.Show{
		When: func() bool {
			st := get().Status
			return st == "stopped" || st == "closed"
		},
		Then: func(*core.Scope) core.Node {
			return cardBtn("连接", btnPrimary, func() { app.startRoomConnect(rid) })
		},
	}
	reconnectBtn := core.Show{
		When: func() bool { return get().Status == "error" },
		Then: func(*core.Scope) core.Node {
			return cardBtn("重连", btnPrimary, func() { app.startRoomConnect(rid) })
		},
	}

	actionRow := h(core.Style{AlignItems: core.AlignCenter, Gap: 8, Width: core.Pct(100), MinWidth: core.Pt(0)},
		h(core.Style{FlexGrow: 1, MinWidth: core.Pt(0), AlignItems: core.AlignCenter, Gap: 6},
			core.Text{Content: rid, Style: core.Style{FlexShrink: core.NoShrink, FontSize: 11, FontFamily: core.FontMonospace, Color: colPillFG}},
			core.Text{Content: "·", Style: core.Style{FontSize: 11, Color: colMuted}},
			core.Text{
				ContentFunc: func() string {
					return fmt.Sprintf("%s 条消息", thousandSep(int64(get().Stats.MsgCount)))
				},
				MaxLines: 1,
				Style:    core.Style{MinWidth: core.Pt(0), FontSize: 11, Color: colMuted},
			},
		),
		h(core.Style{AlignItems: core.AlignCenter, Gap: 4},
			stopBtn,
			connectBtn,
			reconnectBtn,
			cardBtn("删除", btnDanger, func() {
				if app.rt != nil {
					app.rt.RemoveRoom(rid)
				}
				if app.roomFilter.GetUntracked() == rid {
					app.roomFilter.Set("")
					app.rebuildVisible()
					app.rebuildFeed()
				}
			}),
		),
	)

	return core.View{
		Role: core.RoleButton,
		OnPress: func(core.PressEvent) {
			app.setRoomFilter(rid)
		},
		Style: core.Style{
			Width: core.Pct(100), Gap: 8, Padding: core.Symmetric(10, 12), BorderWidth: 1, CornerRadius: 10,
			Hover: &core.Style{Background: core.RGB(0xF8FBFD), BorderColor: colAccentDark},
		},
		StyleFunc: func() core.Style {
			if app.roomFilter.Get() == rid {
				return core.Style{BorderColor: colAccentDark, Background: colActiveBG}
			}
			return core.Style{BorderColor: colBorder, Background: colCard}
		},
		Children: []core.Node{
			h(core.Style{AlignItems: core.AlignStart, Gap: 8, Width: core.Pct(100), MinWidth: core.Pt(0)},
				reactiveAvatar(func() (string, string) {
					nick := nickOf()
					return avatarOf(), firstChar(nick)
				}, 32),
				v(core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2}, titleRow, metaRow),
			),
			actionRow,
		},
	}
}

func (app *App) filtersSection() core.Node {
	chips := []core.Node{}
	for i, kind := range backend.AllEventTypes {
		idx := i
		chips = append(chips, chipCheck(app.typeChecked[idx], kind.Label(), app.onFilterChanged))
	}
	thresholds := []core.Node{
		app.thresholdPill("财富 ≥", "", app.minPay, 0, 30),
		app.thresholdPill("粉丝团 ≥", "", app.minFans, 1, 30),
		app.thresholdPill("礼物 ≥", "钻", app.minDiamond, 2, 42),
		chipCheck(app.includeHidden, "含等级隐藏", app.onFilterChanged),
		core.Text{Content: "0 = 不过滤", Style: core.Style{FontSize: 10, Color: colMuted}},
	}
	return col(
		sectionTitle("事件筛选"),
		h(core.Style{Wrap: core.Wrap, Gap: 6}, chips...),
		h(core.Style{AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}, thresholds...),
		h(core.Style{AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6},
			app.limitPill("过滤前保留", app.rawLimitText, 64, app.onRawLimitChanged),
			app.limitPill("过滤后显示", app.visibleLimitText, 52, app.onVisibleLimitChanged),
		),
	)
}

func (app *App) thresholdPill(label, suffix string, sig *core.Signal[string], which int, inputWidth core.Points) core.Node {
	const pillGap core.Points = 8
	const spinWidth core.Points = 14
	in := compactInput(sig, "0", app.onFilterChanged, nil)
	in.Style.Width = core.Pt(inputWidth)
	in.Style.Height = core.Pt(20)

	spinBtn := func(up bool, delta int64) core.Node {
		icon := chevronDownIcon()
		if up {
			icon = chevronUpIcon()
		}
		return core.View{
			Role:  core.RoleButton,
			Label: map[bool]string{true: "增加", false: "减少"}[up],
			OnPress: func(core.PressEvent) {
				app.bumpThreshold(which, delta)
			},
			Style: core.Style{
				FlexGrow: 1, Width: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
				Hover:  &core.Style{Background: core.RGB(0xD9D9D9)},
				Active: &core.Style{Background: core.RGB(0xC9C9C9)},
			},
			Children: []core.Node{core.Icon{SVG: icon, Style: core.Style{Width: core.Pt(8), Height: core.Pt(9), Color: core.RGB(0x808080)}}},
		}
	}
	spinColumn := v(core.Style{
		Width: core.Pt(spinWidth), Height: core.Pt(20), Direction: core.Column,
		Background: colTransparent,
	}, spinBtn(true, 1), spinBtn(false, -1))
	spinColumn.StyleFunc = func() core.Style {
		opacity := float32(0.55)
		if app.hoveredThresh.Get() == which {
			opacity = 1
		}
		return core.Style{Opacity: core.Alpha(opacity)}
	}

	fieldBox := h(core.Style{
		AlignItems: core.AlignCenter, Gap: pillGap, Width: core.Pt(inputWidth + pillGap + spinWidth),
	}, in, spinColumn)
	fieldBox.OnMouseEnter = func(core.MouseEvent) { app.hoveredThresh.Set(which) }
	fieldBox.OnMouseLeave = func(core.MouseEvent) {
		if app.hoveredThresh.Get() == which {
			app.hoveredThresh.Set(-1)
		}
	}

	children := []core.Node{
		core.Text{Content: label, Style: core.Style{FontSize: 12, Color: colText}},
		fieldBox,
	}
	if suffix != "" {
		children = append(children, core.Text{Content: suffix, Style: core.Style{FontSize: 12, Color: colText}})
	}
	return h(core.Style{
		AlignItems: core.AlignCenter, Gap: pillGap, Background: colFilterBG, CornerRadius: 20,
		Padding: core.Symmetric(4, 10), Color: colText,
	}, children...)
}

func (app *App) limitPill(label string, sig *core.Signal[string], width core.Points, onChange func()) core.Node {
	in := compactInput(sig, "", onChange, nil)
	in.Style.Width = core.Pt(width)
	in.Style.Height = core.Pt(20)
	return h(core.Style{
		AlignItems: core.AlignCenter, Gap: 10, Background: colFilterBG, CornerRadius: 20,
		Padding: core.Symmetric(4, 10), Color: colText,
	},
		core.Text{Content: label, Style: core.Style{FontSize: 12, Color: colText}},
		in,
		core.Text{Content: "条", Style: core.Style{FontSize: 12, Color: colText}},
	)
}

func (app *App) viewRoomsSection() core.Node {
	trigger := core.View{
		Role:  core.RoleButton,
		Label: "选择查看房间",
		OnPress: func(core.PressEvent) {
			app.roomPickerOpen.Set(!app.roomPickerOpen.Get())
			app.accountPickerOpen.Set(false)
		},
		Style: core.Style{
			Direction: core.Row, Width: core.Pct(100), AlignItems: core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween, Gap: 8,
			Padding: core.Symmetric(8, 10), BorderWidth: 1, CornerRadius: 8, Background: colCard, Color: colText,
		},
		StyleFunc: func() core.Style {
			if app.roomPickerOpen.Get() {
				return core.Style{BorderColor: colAccentDark}
			}
			return core.Style{BorderColor: colBorder}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					if rid := app.roomFilter.Get(); rid != "" {
						return rid
					}
					return "全部房间（混流）"
				},
				Style: core.Style{FontSize: 13, Color: colText},
			},
			core.Text{Content: "▾", Style: core.Style{FontSize: 10, Color: colMuted}},
		},
	}

	picker := core.Show{
		When: app.roomPickerOpen.Get,
		Then: func(*core.Scope) core.Node {
			return v(core.Style{
				Width: core.Pct(100), BorderWidth: 1, BorderColor: colBorder, CornerRadius: 8,
				Background: colCard, Overflow: core.Hidden,
			},
				app.roomOption("全部房间（混流）", ""),
				eachDynamic(
					func() []backend.RoomInfo {
						sn := app.snap.Get()
						if sn == nil {
							return nil
						}
						return sn.Rooms
					},
					func(r backend.RoomInfo) string { return r.RoomID },
					func(r backend.RoomInfo) core.Node { return app.roomOption(r.RoomID, r.RoomID) },
				),
			)
		},
	}

	return col(
		sectionTitle("查看房间"),
		trigger,
		picker,
		core.Text{Content: "点击下方房间也可切换查看", Style: core.Style{FontSize: 11, Color: colMuted}},
	)
}

func (app *App) roomOption(text, id string) core.Node {
	return core.View{
		Role:  core.RoleButton,
		Label: text,
		OnPress: func(core.PressEvent) {
			app.setRoomFilter(id)
		},
		Style: core.Style{Padding: core.Symmetric(6, 8), FlexShrink: core.NoShrink, Hover: &core.Style{Background: colFilterBG}},
		StyleFunc: func() core.Style {
			if app.roomFilter.Get() == id {
				return core.Style{Color: colAccentDark}
			}
			return core.Style{Color: colText}
		},
		Children: []core.Node{core.Text{Content: text, Style: core.Style{FontSize: 12}}},
	}
}
