package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// findBarView 是从 NSGo 版移植样式的查找栏：浮层卡片（圆角 + 描边 + 阴影）、
// 紧凑输入框、匹配计数与三个 24px 图标按钮。MyGo 内置 ui.FindBar 的外观在框架
// 内部固定，无法调成卡片样式，因此这里用相同的数据源自己画。
func (app *App) findBarView() {
	ui.Show(app.findOpen.Get, func() {
		card := ui.Row().Style(s.Of(
			s.Align(s.Center), s.Gap(6), s.Background(colCard),
			s.BorderWidth(1), s.BorderColor(colBorder), s.Radius(10),
			s.Padding(6, 8),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, 0.10)}),
		))
		card.Children(func() {
			iconBtn := func(svg *ui.SVG, fallback, label string, onClick func()) {
				btn := ui.ButtonBase().Label(label).OnClick(onClick).Style(s.Of(
					s.Width(24), s.Height(24), s.Radius(6),
					s.Background(s.Transparent),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(colFilterBG)),
					s.Pressed(s.Background(colGhostHover)),
				))
				btn.Children(func() {
					if svg != nil {
						ui.Icon(svg).Style(s.Width(14), s.Height(14), s.TextColor(colMuted))
					} else {
						ui.Text(fallback).Style(s.FontSize(12), s.TextColor(colMuted))
					}
				})
			}

			in := ui.TextInput(app.findQuery).Placeholder("搜索事件…").Search()
			in.Style(s.Of(
				s.Width(190), s.Height(28), s.Padding(0, 8), s.FontSize(13),
				s.Background(colCard), s.Radius(8),
				s.BorderColor(colBorder),
				s.Hover(s.BorderColor(s.Hex("#C8C7C0"))),
				s.Focused(s.BorderColor(colAccentDark)),
				s.SelectionColor(s.RGBA(0xA3, 0xD5, 0xE8, 0.55)),
				s.CaretColor(colAccentDark), s.PlaceholderColor(colMuted),
			))
			in.OnTextKey(func(k ui.TextKey) bool {
				switch {
				case k.Key == ui.KeyEscape && k.Mods == 0:
					app.findOpen.Set(false)
					return true
				case k.Key == ui.KeyEnter:
					if k.Mods&ui.Shift != 0 {
						app.stepFind(-1)
					} else {
						app.stepFind(1)
					}
					return true
				}
				return false
			})
			in.Focus()

			// 保持内置 FindBar 的键盘行为：F3 / Shift+F3 跳转，Esc 关闭。
			ui.Shortcut(ui.Modifiers(0), ui.KeyF3, func() { app.stepFind(1) })
			ui.Shortcut(ui.Shift, ui.KeyF3, func() { app.stepFind(-1) })
			ui.Shortcut(ui.Modifiers(0), ui.KeyEscape, func() { app.findOpen.Set(false) })

			ui.Text(func() string {
				n := app.findCount.Get()
				if n <= 0 {
					return "0 / 0"
				}
				cur := app.findCurrent.Get()
				if cur < 0 || cur >= n {
					cur = 0
				}
				return fmt.Sprintf("%d / %d", cur+1, n)
			}).Style(s.Of(s.FontSize(11), s.TextColor(colMuted), s.NoShrink(true)))

			iconBtn(chevronUpSVG, "↑", "上一个匹配", func() { app.stepFind(-1) })
			iconBtn(chevronDownSVG, "↓", "下一个匹配", func() { app.stepFind(1) })
			iconBtn(closeSVG, "×", "关闭查找", func() { app.findOpen.Set(false) })
		})
	})
}

// stepFind 在匹配之间循环移动当前项；滚动由 view.go 对 findCurrent 的 Watch 完成。
func (app *App) stepFind(delta int) {
	n := app.findCount.Get()
	if n <= 0 {
		return
	}
	cur := app.findCurrent.Get()
	app.findCurrent.Set((cur + delta + n) % n)
}
