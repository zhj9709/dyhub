package main

import (
	"fmt"
	"strings"

	"desktop-go/backend"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	btnPrimary = iota
	btnGhost
	btnDanger
)

func cardBtn(label string, kind int, onClick func()) ui.Element {
	var bg, hover, fg s.Color
	switch kind {
	case btnPrimary:
		bg, hover, fg = colAccent, colAccentHover, colBtnText
	case btnDanger:
		bg, hover, fg = colDangerBG, colDangerHover, colDangerText
	default:
		bg, hover, fg = colGhostBG, colGhostHover, colText
	}
	return ui.Button(label).Style(s.Of(
		s.Padding(3, 8), s.Radius(6), s.Background(bg), s.Hover(s.Background(hover)),
		s.BorderWidth(0), s.TextColor(fg), s.FontSize(11), s.FontWeight(s.Medium),
		s.NoShrink(true),
	)).OnClick(onClick)
}

func mainBtn(label string, onClick func()) ui.Element {
	return ui.Button(label).Style(s.Of(
		s.Padding(8, 14), s.Radius(8), s.Background(colAccent), s.Hover(s.Background(colAccentHover)),
		s.BorderWidth(0), s.TextColor(colBtnText), s.FontSize(13), s.FontWeight(s.Medium),
		s.NoShrink(true),
	)).OnClick(onClick)
}

func ghostBoxBtn(label string, onClick func()) ui.Element {
	return ui.Button(label).Style(s.Of(
		s.Padding(4, 10), s.Radius(8), s.Background(colGhostBG), s.Hover(s.Background(colGhostHover)),
		s.BorderWidth(0), s.TextColor(colText), s.FontSize(12), s.FontWeight(s.Medium),
		s.NoShrink(true),
	)).OnClick(onClick)
}

func sectionTitle(text string) ui.Element {
	return ui.Text(text).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colMuted))
}

func roomPill(text string) ui.Element {
	return ui.Row().Style(s.Of(
		s.NoShrink(true), s.Padding(1, 6), s.Radius(10), s.Background(colPillBG),
		s.Align(s.Center),
	)).Children(func() {
		ui.Text(text).Style(s.FontSize(10), s.Font("Consolas"), s.TextColor(colPillFG))
	})
}

func smallChip(text string, bg, fg, border s.Color) ui.Element {
	return ui.Row().Style(s.Of(
		s.NoShrink(true), s.Padding(2, 5), s.Radius(4), s.Background(bg),
		s.BorderWidth(1), s.BorderColor(border), s.Align(s.Center),
	)).Children(func() {
		ui.Text(text).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(fg))
	})
}

func statusPill(text string, bg, fg s.Color) ui.Element {
	return ui.Row().Style(s.Of(
		s.NoShrink(true), s.Padding(2, 8), s.Radius(20), s.Background(bg), s.Align(s.Center),
	)).Children(func() {
		ui.Text(text).Style(s.FontSize(11), s.TextColor(fg))
	})
}

func avatarCircle(initial string, size float32) ui.Element {
	return ui.Row().Style(s.Of(
		s.Width(size), s.Height(size), s.Radius(size/2), s.Background(colAccent),
		s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
	)).Children(func() {
		ui.Text(initial).Style(s.FontSize(size*0.375), s.FontWeight(s.Semibold), s.TextColor(s.Hex("#FFFFFF")))
	})
}

func avatarImage(url string, initial string, size float32) ui.Element {
	url = strings.TrimSpace(url)
	if url != "" {
		return netImageAvatar(url, size)
	}
	return avatarCircle(initial, size)
}

func firstChar(s string) string {
	for _, r := range strings.TrimSpace(s) {
		return string(r)
	}
	return "?"
}

func (app *App) submitCreateAccount() {
	name := app.accountNameInput.Peek()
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
	target := app.cookieTarget.Peek()
	if target == "" {
		return
	}
	cookie := app.cookieInput.Peek()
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

func (app *App) sidebarView() {
	ui.Column().Style(s.Of(
		s.Width(320), s.Height(s.Fill), s.NoShrink(true), s.Background(colCard),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(colBorder),
	)).Children(func() {
		ui.ScrollView().Style(s.Of(
			s.Grow(1), s.Width(s.Fill), s.MinHeight(0),
			s.Padding(16, 32, 16, 16), s.Gap(16),
		)).KeepScrollbars(true).Children(func() {
			// 管理 API 启动失败提示
			ui.Show(func() bool {
				sn := app.snap.Get()
				return sn != nil && sn.Server.Status == "error"
			}, func() {
				ui.Dynamic(func() {
					sn := app.snap.Get()
					if sn == nil {
						return
					}
					ui.Column().Style(s.Of(
						s.Padding(8), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Hex("#F3DADA")),
						s.Background(s.Hex("#FDF0F0")), s.Width(s.Fill),
					)).Children(func() {
						ui.Text(fmt.Sprintf("管理 API 端口 %d 启动失败：%s（界面仍可使用）", sn.Server.Port, sn.Server.Error)).
							Style(s.FontSize(12), s.TextColor(colDangerText))
					})
				})
			})

			app.accountsSection()
			ui.Box().Style(s.Of(s.Width(s.Fill), s.Height(1), s.Background(colBorder)))
			app.connectSection()
			app.roomsSection()
			app.filtersSection()
			app.viewRoomsSection()
		})
	})
}

func (app *App) accountsSection() {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
		ui.Row().Style(s.Of(s.Align(s.Center), s.Justify(s.SpaceBetween))).Children(func() {
			sectionTitle("账号管理")
			cardBtn("+ 新建", btnPrimary, func() {
				app.creatingAccount.Set(!app.creatingAccount.Peek())
			})
		})

		ui.Show(app.creatingAccount.Get, func() {
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.TextInput(app.accountNameInput).Placeholder("账号名称（如：小号A、备用号）").
					OnSubmit(app.submitCreateAccount).Style(s.Grow(1), s.MinWidth(0))
				cardBtn("创建", btnPrimary, app.submitCreateAccount)
				cardBtn("取消", btnGhost, func() {
					app.creatingAccount.Set(false)
					app.accountNameInput.Set("")
				})
			})
		})

		ui.Show(func() bool {
			sn := app.snap.Get()
			return sn == nil || len(sn.Accounts) == 0
		}, func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Justify(s.Center), s.Padding(12, 0))).Children(func() {
				ui.Text("暂无账号，点击「新建」创建").Style(s.FontSize(12), s.TextColor(colMuted))
			})
		})

		ui.For(func() []backend.AccountStatus {
			sn := app.snap.Get()
			if sn == nil {
				return nil
			}
			return sn.Accounts
		}, func(a backend.AccountStatus) string { return a.ID }, func(acc backend.AccountStatus) {
			app.accountRow(acc)
		})

		// 导入 Cookie 内联输入
		ui.Show(func() bool { return app.cookieTarget.Get() != "" }, func() {
			ui.Column().Style(s.Of(
				s.Gap(8), s.Padding(8), s.BorderWidth(1), s.BorderColor(colBorder),
				s.Radius(8), s.Background(s.Hex("#FAFAF8")), s.Width(s.Fill),
			)).Children(func() {
				ui.Text(func() string {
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
					return "导入 Cookie 到「" + name + "」"
				}).Style(s.FontSize(11), s.TextColor(colMuted))
				ui.TextInput(app.cookieInput).Placeholder("粘贴 Cookie（含 sessionid_ss 的整行）").
					OnSubmit(app.submitCookie).Style(s.Width(s.Fill), s.MinWidth(0))
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
					cardBtn("确认", btnPrimary, app.submitCookie)
					cardBtn("取消", btnGhost, func() {
						app.cookieTarget.Set("")
						app.cookieInput.Set("")
					})
				})
			})
		})

		// 网页登录状态框
		ui.Show(func() bool {
			sn := app.snap.Get()
			return sn != nil && sn.Login.Status != "idle" && sn.Login.Message != ""
		}, func() {
			ui.Dynamic(func() {
				sn := app.snap.Get()
				if sn == nil || sn.Login.Message == "" {
					return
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
				ui.Row().Style(s.Of(
					s.Align(s.Center), s.Gap(8), s.Padding(8, 10), s.BorderWidth(1),
					s.BorderColor(colBorder), s.Radius(8), s.Width(s.Fill), s.MarginTop(2),
				)).Children(func() {
					ui.Text(login.Message).Style(s.Grow(1), s.MinWidth(0), s.FontSize(12), s.TextColor(color), s.LineHeight(1.5))
					ghostBoxBtn(label, func() {
						if app.rt != nil {
							app.rt.CancelLogin()
						}
						app.loginAccountID.Set("")
					})
				})
			})
		})
	})
}

func (app *App) accountRow(acc backend.AccountStatus) {
	dotColor := s.Hex("#CCCCCC")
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
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Gap(3),
		s.BorderWidth(1), s.BorderColor(colBorder), s.Radius(10), s.Padding(8, 10),
	)).Children(func() {
		// 第一行：名称/登录态 + 操作按钮
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8))).Children(func() {
			ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(4), s.MinWidth(0))).Children(func() {
					ui.Box().Style(s.Of(s.Width(7), s.Height(7), s.Radius(4), s.Background(dotColor), s.NoShrink(true)))
					ui.Text(acc.Name).Style(s.Of(
						s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colText),
						s.SingleLine(true), s.MinWidth(0),
					))
					if acc.Name == "默认" {
						roomPill("默认")
					}
				})
				ui.Text(statusText).Style(s.FontSize(11), s.TextColor(colMuted))
			})

			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(3), s.Wrap(true), s.Justify(s.End))).Children(func() {
				ui.Show(func() bool {
					return !acc.HasLogin && !loginActiveHere()
				}, func() {
					cardBtn("登录", btnPrimary, func() {
						app.loginAccountID.Set(acc.ID)
						if app.rt != nil {
							app.rt.StartLogin(acc.ID)
						}
					})
				})
				cardBtn("导入 Cookie", btnGhost, func() {
					app.cookieTarget.Set(acc.ID)
					app.cookieInput.Set("")
				})
				if acc.HasCookie {
					cardBtn("清除", btnGhost, func() {
						if app.rt != nil {
							app.rt.ClearCookie(acc.ID)
						}
					})
				}
				cardBtn("×", btnDanger, func() {
					if app.rt != nil {
						app.rt.DeleteAccount(acc.ID)
					}
					if app.connectAccount.Peek() == acc.ID {
						app.connectAccount.Set("")
					}
					if app.cookieTarget.Peek() == acc.ID {
						app.cookieTarget.Set("")
					}
					if app.loginAccountID.Peek() == acc.ID {
						app.loginAccountID.Set("")
					}
				})
			})
		})

		// 第二行：过期时间（占满整行，避免被操作按钮挤压换行）
		if acc.HasCookie {
			if acc.CookieExpiresAt != nil {
				txt, expired := formatExpiry(*acc.CookieExpiresAt)
				color := colMuted
				if expired {
					color = colDangerText
				}
				ui.Text(txt).Style(s.Of(
					s.Width(s.Fill), s.FontSize(11), s.TextColor(color), s.SingleLine(true),
				))
			} else {
				ui.Text("过期时间未知").Style(s.Width(s.Fill), s.FontSize(11), s.TextColor(colMuted))
			}
		}
	})
}

func (app *App) connectSection() {
	selectedLabel := func() string {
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
	}

	triggerView := func() {
		trigger := ui.Row().Style(s.Of(
			s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
			s.Cursor(s.CursorPointer), s.Padding(6, 8), s.BorderWidth(1), s.Radius(8),
			s.Background(colCard), s.FontSize(12), s.TextColor(colText),
			s.Dynamic(func() s.Attr {
				if app.accountPickerOpen.Get() {
					return s.BorderColor(colAccentDark)
				}
				return s.BorderColor(colBorder)
			}),
		)).Children(func() {
			ui.Text(selectedLabel).Style(s.MinWidth(0), s.SingleLine(true), s.FontSize(12), s.TextColor(colText))
			ui.Text("▾").Style(s.FontSize(10), s.TextColor(colMuted), s.NoShrink(true))
		})
		trigger.OnClick(func() {
			app.accountPickerOpen.Set(!app.accountPickerOpen.Peek())
			app.roomPickerOpen.Set(false)
		})
	}

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
		sectionTitle("连接直播间")
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.TextInput(app.roomInput).Placeholder("房间号，如 708764876300").
				OnSubmit(app.submitConnect).Style(s.Grow(1), s.MinWidth(0))
			mainBtn("连接", app.submitConnect)
		})
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text("账号").Style(s.FontSize(12), s.TextColor(colMuted))
			triggerView()
		})

		ui.Show(app.accountPickerOpen.Get, func() {
			ui.Column().Style(s.Of(
				s.Width(s.Fill), s.BorderWidth(1), s.BorderColor(colBorder), s.Radius(8),
				s.Background(colCard), s.Overflow(s.Clip),
			)).Children(func() {
				app.accountOption("默认账号", "", true)
				ui.For(func() []backend.AccountStatus {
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
				}, func(a backend.AccountStatus) string { return a.ID }, func(acc backend.AccountStatus) {
					label := acc.Name
					if !acc.HasLogin {
						label += "（未登录）"
					}
					app.accountOption(label, acc.ID, false)
				})
			})
		})

		ui.Text("多账号不能同时订阅同一直播间").Style(s.FontSize(10), s.TextColor(colMuted))
	})
}

func (app *App) accountOption(label, id string, isDefault bool) {
	el := ui.Row().Style(s.Of(
		s.Padding(6, 8), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colFilterBG)),
		s.Dynamic(func() s.Attr {
			selected := app.connectAccount.Get() == id
			if isDefault {
				selected = app.connectAccount.Get() == ""
			}
			if selected {
				return s.TextColor(colAccentDark)
			}
			return s.TextColor(colText)
		}),
	)).Children(func() {
		ui.Text(label).Style(s.FontSize(12))
	})
	el.OnClick(func() {
		app.connectAccount.Set(id)
		app.accountPickerOpen.Set(false)
	})
}

func (app *App) roomsSection() {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
		sectionTitle("已连接房间")
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
			ui.For(func() []backend.RoomInfo {
				sn := app.snap.Get()
				if sn == nil {
					return nil
				}
				return sn.Rooms
			}, func(r backend.RoomInfo) string { return r.RoomID }, func(room backend.RoomInfo) {
				app.roomRow(room)
			})
		})
	})
}

func (app *App) accountNameByID(id string) string {
	if sn := app.snap.Peek(); sn != nil {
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

func (app *App) roomRow(room backend.RoomInfo) {
	stText := "已停止"
	stBg := s.Hex("#E8E8EE")
	stFg := s.Hex("#6B6B78")
	switch room.Status {
	case "live":
		stText, stBg, stFg = "直播中", s.Hex("#D9F0E3"), colSuccessText
	case "connecting":
		stText, stBg, stFg = "连接中", s.Hex("#FDF0D5"), colWarnText
	case "stopped":
		stText, stBg, stFg = "已停止", s.Hex("#E8E8EE"), s.Hex("#6B6B78")
	case "closed":
		stText, stBg, stFg = "已关闭", s.Hex("#F3DADA"), colDangerText
	case "error":
		stText, stBg, stFg = "连接失败", s.Hex("#F3DADA"), colDangerText
	default:
		stText, stBg, stFg = room.Status, s.Hex("#E8E8EE"), s.Hex("#6B6B78")
	}
	nick := "未知主播"
	avatar := ""
	metaTitle := ""
	if room.Meta != nil {
		if n := strings.TrimSpace(room.Meta.Nickname); n != "" {
			nick = n
		}
		avatar = strings.TrimSpace(room.Meta.Avatar)
		metaTitle = strings.TrimSpace(room.Meta.Title)
	}
	accountBadge := ""
	if room.AccountID != "" {
		accountBadge = app.accountNameByID(room.AccountID)
	}

	card := ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Gap(8), s.Padding(10, 12), s.BorderWidth(1), s.Radius(10),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			if app.roomFilter.Get() == room.RoomID {
				return s.Of(s.BorderColor(colAccentDark), s.Background(colActiveBG))
			}
			return s.Of(s.BorderColor(colBorder), s.Background(colCard))
		}),
		s.Hover(s.BorderColor(colAccentDark), s.Background(s.Hex("#F8FBFD"))),
	))
	card.Children(func() {
		// 第一行：头像 + 昵称/标题 + 状态
		ui.Row().Style(s.Of(s.Align(s.Start), s.Gap(8), s.Width(s.Fill), s.MinWidth(0))).Children(func() {
			avatarImage(avatar, firstChar(nick), 32)
			ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
				ui.Row().Style(s.Of(s.Align(s.Start), s.Gap(4), s.Width(s.Fill), s.MinWidth(0))).Children(func() {
					ui.Text(nick).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(colText), s.LineHeight(1.3))
					statusPill(stText, stBg, stFg)
				})
				if metaTitle != "" || accountBadge != "" {
					ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6), s.Width(s.Fill), s.MinWidth(0))).Children(func() {
						if metaTitle != "" {
							ui.Text(metaTitle).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(11), s.TextColor(colMuted))
						}
						if accountBadge != "" {
							roomPill(accountBadge)
						}
					})
				}
			})
		})

		// 第二行：房间号 / 消息数 + 操作按钮
		ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8), s.Width(s.Fill), s.MinWidth(0))).Children(func() {
			ui.Row().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6))).Children(func() {
				ui.Text(room.RoomID).Style(s.NoShrink(true), s.FontSize(11), s.Font("Consolas"), s.TextColor(colPillFG))
				ui.Text("·").Style(s.FontSize(11), s.TextColor(colMuted))
				ui.Text(fmt.Sprintf("%s 条消息", thousandSep(int64(room.Stats.MsgCount)))).
					Style(s.MinWidth(0), s.SingleLine(true), s.FontSize(11), s.TextColor(colMuted))
			})
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(4))).Children(func() {
				rid := room.RoomID
				acc := room.AccountID
				if acc == "" {
					acc = app.connectAccount.Peek()
				}
				switch room.Status {
				case "connecting", "live":
					cardBtn("停止", btnDanger, func() {
						if app.rt != nil {
							app.rt.DisconnectRoom(rid)
						}
					})
				case "stopped", "closed":
					cardBtn("连接", btnPrimary, func() { app.startConnect(rid, acc) })
				case "error":
					cardBtn("重连", btnPrimary, func() { app.startConnect(rid, acc) })
				}
				cardBtn("删除", btnDanger, func() {
					if app.rt != nil {
						app.rt.RemoveRoom(rid)
					}
					if app.roomFilter.Peek() == rid {
						app.roomFilter.Set("")
						app.rebuildVisible()
						app.rebuildFeed()
					}
				})
			})
		})
	})
	card.OnClick(func() { app.setRoomFilter(room.RoomID) })
}

func (app *App) filtersSection() {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
		sectionTitle("事件筛选")
		ui.Row().Style(s.Of(s.Wrap(true), s.Gap(6))).Children(func() {
			for i, kind := range backend.AllEventTypes {
				idx := i
				ui.Checkbox(app.typeChecked[idx], kind.Label()).Style(s.Of(
					s.Background(colFilterBG), s.Radius(20), s.Padding(4, 10),
					s.FontSize(12), s.TextColor(colText),
				)).OnChange(app.onFilterChanged)
			}
		})
		ui.Row().Style(s.Of(s.Align(s.Center), s.Wrap(true), s.Gap(6))).Children(func() {
			app.thresholdPill("财富 ≥", "", app.minPay, 0, 40)
			app.thresholdPill("粉丝团 ≥", "", app.minFans, 1, 40)
			app.thresholdPill("礼物 ≥", "钻", app.minDiamond, 2, 58)
			ui.Checkbox(app.includeHidden, "含等级隐藏").Style(s.Of(
				s.Background(colFilterBG), s.Radius(20), s.Padding(4, 10),
				s.FontSize(12), s.TextColor(colText),
			)).OnChange(app.onFilterChanged)
			ui.Text("0 = 不过滤").Style(s.FontSize(10), s.TextColor(colMuted))
		})
		ui.Row().Style(s.Of(s.Align(s.Center), s.Wrap(true), s.Gap(6))).Children(func() {
			app.limitPill("过滤前保留", app.rawLimitText, 58, app.onRawLimitChanged)
			app.limitPill("过滤后显示", app.visibleLimitText, 46, app.onVisibleLimitChanged)
		})
	})
}

func (app *App) thresholdPill(label, suffix string, sig *ui.Signal[string], which int, width float32) {
	ui.Row().Style(s.Of(
		s.Align(s.Center), s.Gap(4), s.Background(colFilterBG), s.Radius(20),
		s.Padding(4, 10), s.FontSize(12), s.TextColor(colText),
	)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(colText))
		ui.Row().Style(s.Of(
			s.Width(width), s.Align(s.Center), s.Position(s.Relative),
		)).OnHover(func(in bool) {
			if in {
				app.hoveredThresh.Set(which)
			} else if app.hoveredThresh.Peek() == which {
				app.hoveredThresh.Set(-1)
			}
		}).Children(func() {
			ui.TextInput(sig).Placeholder("0").Style(s.Of(
				s.Width(width-14), s.MinWidth(0), s.Padding(0), s.BorderWidth(0),
				s.Background(s.Transparent), s.FontSize(12), s.TextAlign(s.Center),
				s.Height(20),
			)).OnChange(app.onFilterChanged)
			ui.Column().Style(s.Of(
				s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0), s.Width(14),
				s.Background(s.Transparent),
				s.Dynamic(func() s.Attr {
					if app.hoveredThresh.Get() == which {
						return s.Opacity(1)
					}
					return s.Opacity(0)
				}),
			)).Children(func() {
				spinBtn := func(up bool, delta int64) ui.Element {
					icon := spinnerDownSVG
					if up {
						icon = spinnerUpSVG
					}
					el := ui.Row().Style(s.Of(
						s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center),
						s.Cursor(s.CursorPointer), s.TextColor(s.Hex("#808080")),
						s.Hover(s.Background(s.Hex("#D9D9D9")), s.TextColor(s.Hex("#333333"))),
					)).Children(func() {
						if icon != nil {
							ui.Icon(icon).Style(s.Width(8), s.Height(5), s.TextColor(s.Hex("#808080")))
						}
					})
					el.OnClick(func() { app.bumpThreshold(which, delta) })
					return el
				}
				spinBtn(true, 1)
				spinBtn(false, -1)
			})
		})
		if suffix != "" {
			ui.Text(suffix).Style(s.FontSize(12), s.TextColor(colText))
		}
	})
}

func (app *App) limitPill(label string, sig *ui.Signal[string], width float32, onChange func()) {
	ui.Row().Style(s.Of(
		s.Align(s.Center), s.Gap(4), s.Background(colFilterBG), s.Radius(20),
		s.Padding(4, 10), s.TextColor(colText),
	)).Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.TextColor(colText))
		ui.TextInput(sig).Style(s.Of(
			s.Width(width), s.MinWidth(0), s.Padding(0), s.BorderWidth(0),
			s.Background(s.Transparent), s.FontSize(12), s.TextAlign(s.Center), s.Height(20),
		)).OnChange(onChange)
		ui.Text("条").Style(s.FontSize(12), s.TextColor(colText))
	})
}

func (app *App) viewRoomsSection() {
	label := func() string {
		if rid := app.roomFilter.Get(); rid != "" {
			return rid
		}
		return "全部房间（混流）"
	}
	triggerView := func() {
		trigger := ui.Row().Style(s.Of(
			s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8),
			s.Cursor(s.CursorPointer), s.Padding(8, 10), s.BorderWidth(1), s.Radius(8),
			s.Background(colCard), s.FontSize(13), s.TextColor(colText),
			s.Dynamic(func() s.Attr {
				if app.roomPickerOpen.Get() {
					return s.BorderColor(colAccentDark)
				}
				return s.BorderColor(colBorder)
			}),
		)).Children(func() {
			ui.Text(label).Style(s.FontSize(13), s.TextColor(colText))
			ui.Text("▾").Style(s.FontSize(10), s.TextColor(colMuted))
		})
		trigger.OnClick(func() {
			app.roomPickerOpen.Set(!app.roomPickerOpen.Peek())
			app.accountPickerOpen.Set(false)
		})
	}
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
		sectionTitle("查看房间")
		triggerView()
		ui.Show(app.roomPickerOpen.Get, func() {
			ui.Column().Style(s.Of(
				s.Width(s.Fill), s.BorderWidth(1), s.BorderColor(colBorder), s.Radius(8),
				s.Background(colCard), s.Overflow(s.Clip),
			)).Children(func() {
				opt := func(text, id string) ui.Element {
					el := ui.Row().Style(s.Of(
						s.Padding(6, 8), s.Cursor(s.CursorPointer),
						s.Hover(s.Background(colFilterBG)),
						s.Dynamic(func() s.Attr {
							selected := app.roomFilter.Get() == id
							if selected {
								return s.TextColor(colAccentDark)
							}
							return s.TextColor(colText)
						}),
					)).Children(func() {
						ui.Text(text).Style(s.FontSize(12))
					})
					el.OnClick(func() { app.setRoomFilter(id) })
					return el
				}
				opt("全部房间（混流）", "")
				ui.For(func() []backend.RoomInfo {
					sn := app.snap.Get()
					if sn == nil {
						return nil
					}
					return sn.Rooms
				}, func(r backend.RoomInfo) string { return r.RoomID }, func(r backend.RoomInfo) {
					opt(r.RoomID, r.RoomID)
				})
			})
		})
		ui.Text("点击下方房间也可切换查看").Style(s.FontSize(11), s.TextColor(colMuted))
	})
}
