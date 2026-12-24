package main

import (
	"fmt"
	"strings"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

const (
	btnPrimary = iota
	btnGhost
	btnDanger
)

var colTransparent = core.RGBA(0xFFFFFF, 0)

func v(style core.Style, children ...core.Node) core.View {
	return core.View{Style: style, Children: children}
}

func h(style core.Style, children ...core.Node) core.View {
	style.Direction = core.Row
	return core.View{Style: style, Children: children}
}

func col(children ...core.Node) core.View {
	return core.View{Style: core.Style{Width: core.Pct(100), Gap: 8}, Children: children}
}

func txt(s string, style core.Style) core.Text {
	return core.Text{Content: s, Style: style}
}

func txt1(s string, style core.Style) core.Text {
	return core.Text{Content: s, MaxLines: 1, Style: style}
}

func txtf(fn func() string, style core.Style) core.Text {
	return core.Text{ContentFunc: fn, Style: style}
}

func txtf1(fn func() string, style core.Style) core.Text {
	return core.Text{ContentFunc: fn, MaxLines: 1, Style: style}
}

func bodyStyle() core.Style {
	return core.Style{FontSize: 13, Color: colText, LineHeightMultiple: 1.45}
}

// ---------- 按钮 ----------

func pressButton(label string, bg, hover, active, fg core.Color, padV, padH, fontSize core.Points, weight core.FontWeight, onClick func()) core.Node {
	if onClick == nil {
		onClick = func() {}
	}
	return core.View{
		Role:  core.RoleButton,
		Label: label,
		OnPress: func(core.PressEvent) {
			onClick()
		},
		Style: core.Style{
			Padding:      core.Symmetric(padV, padH),
			CornerRadius: 8,
			Background:   bg,
			FlexShrink:   core.NoShrink,
			Hover:        &core.Style{Background: hover},
			Active:       &core.Style{Background: active},
		},
		Children: []core.Node{core.Text{
			Content: label,
			Style:   core.Style{Color: fg, FontSize: fontSize, FontWeight: weight},
		}},
	}
}

func cardBtn(label string, kind int, onClick func()) core.Node {
	var bg, hover, active, fg core.Color
	switch kind {
	case btnPrimary:
		bg, hover, active, fg = colAccent, colAccentHover, colAccentPressed, colBtnText
	case btnDanger:
		bg, hover, active, fg = colDangerBG, colDangerHover, colDangerHover, colDangerText
	default:
		bg, hover, active, fg = colGhostBG, colGhostHover, colGhostHover, colText
	}
	btn := pressButton(label, bg, hover, active, fg, 3, 8, 11, core.FontWeightMedium, onClick).(core.View)
	btn.Style.CornerRadius = 6
	return btn
}

func mainBtn(label string, onClick func()) core.Node {
	return pressButton(label, colAccent, colAccentHover, colAccentPressed, colBtnText, 8, 14, 13, core.FontWeightMedium, onClick)
}

func ghostBoxBtn(label string, onClick func()) core.Node {
	return pressButton(label, colGhostBG, colGhostHover, colGhostHover, colText, 4, 10, 12, core.FontWeightMedium, onClick)
}

func dangerBtn(label string, onClick func()) core.Node {
	return pressButton(label, colDangerBG, colDangerHover, colDangerHover, colDangerText, 8, 14, 13, core.FontWeightMedium, onClick)
}

func iconBtn(icon *core.SVG, label string, onClick func()) core.Node {
	return core.View{
		Role:  core.RoleButton,
		Label: label,
		OnPress: func(core.PressEvent) {
			if onClick != nil {
				onClick()
			}
		},
		Style: core.Style{
			Width: core.Pt(24), Height: core.Pt(24), CornerRadius: 6,
			AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink,
			Hover:  &core.Style{Background: colFilterBG},
			Active: &core.Style{Background: colGhostHover},
		},
		Children: []core.Node{core.Icon{SVG: icon, Label: label, Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: colMuted}}},
	}
}

// ---------- 标签 / 徽章 ----------

func sectionTitle(text string) core.Node {
	return core.Text{Content: text, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: colMuted}}
}

func roomPill(text string) core.Node {
	return core.View{
		Style: core.Style{
			FlexShrink: core.NoShrink, Padding: core.Symmetric(1, 6), CornerRadius: 10,
			Background: colPillBG, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{core.Text{Content: text, Style: core.Style{FontSize: 10, FontFamily: core.FontMonospace, Color: colPillFG}}},
	}
}

func roomPillFunc(text func() string) core.Node {
	return core.View{
		Style: core.Style{
			FlexShrink: core.NoShrink, Padding: core.Symmetric(1, 6), CornerRadius: 10,
			Background: colPillBG, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 10, FontFamily: core.FontMonospace, Color: colPillFG}}},
	}
}

func smallChip(text string, bg, fg, border core.Color) core.Node {
	return core.View{
		Style: core.Style{
			FlexShrink: core.NoShrink, Padding: core.Symmetric(2, 5), CornerRadius: 4, Background: bg,
			BorderWidth: 1, BorderColor: border, AlignItems: core.AlignCenter,
		},
		Children: []core.Node{core.Text{Content: text, Style: core.Style{FontSize: 10, FontWeight: core.FontWeightBold, Color: fg}}},
	}
}

func statusPill(text string, bg, fg core.Color) core.Node {
	return core.View{
		Style:    core.Style{FlexShrink: core.NoShrink, Padding: core.Symmetric(2, 8), CornerRadius: 20, Background: bg, AlignItems: core.AlignCenter},
		Children: []core.Node{core.Text{Content: text, Style: core.Style{FontSize: 11, Color: fg}}},
	}
}

func firstChar(s string) string {
	for _, r := range strings.TrimSpace(s) {
		return string(r)
	}
	return "?"
}

func avatarCircle(initial string, size core.Points) core.Node {
	return core.View{
		Style: core.Style{
			Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, Background: colAccent,
			FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{core.Text{Content: initial, Style: core.Style{FontSize: size * 0.375, FontWeight: core.FontWeightSemibold, Color: colWhite}}},
	}
}

func avatarImage(url string, initial string, size core.Points) core.Node {
	url = strings.TrimSpace(url)
	if url == "" {
		return avatarCircle(initial, size)
	}
	return core.View{
		Style: core.Style{
			Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, Background: colAccent,
			FlexShrink: core.NoShrink, Overflow: core.Hidden,
		},
		Children: []core.Node{core.Image{
			Source: core.Src(url), ResizeMode: core.Cover,
			Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
		}},
	}
}

func reactiveAvatar(get func() (url, initial string), size core.Points) core.Node {
	return core.View{
		Style: core.Style{
			Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, Background: colAccent,
			FlexShrink: core.NoShrink, Overflow: core.Hidden,
			AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{core.Show{
			When: func() bool {
				url, _ := get()
				return strings.TrimSpace(url) != ""
			},
			Then: func(*core.Scope) core.Node {
				return core.Image{
					SourceFunc: func() core.ImageSource {
						url, _ := get()
						return core.Src(strings.TrimSpace(url))
					},
					ResizeMode: core.Cover,
					Style:      core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				}
			},
			Else: func(*core.Scope) core.Node {
				return core.Text{
					ContentFunc: func() string {
						_, initial := get()
						return initial
					},
					Style: core.Style{FontSize: size * 0.375, FontWeight: core.FontWeightSemibold, Color: colWhite},
				}
			},
		}},
	}
}

func netImageRounded(url string, size, radius core.Points) core.Image {
	return core.Image{
		Source: core.Src(url), ResizeMode: core.Contain,
		Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: radius, FlexShrink: core.NoShrink},
	}
}

func emojiAttachment(url string, sticker bool) core.Node {
	size, radius := core.Points(20), core.Points(3)
	if sticker {
		size, radius = 48, 6
	}
	return netImageRounded(url, size, radius)
}

func emojiSpan(url string, sticker bool) core.Span {
	return core.Span{
		Attachment: emojiAttachment(url, sticker),
		Style:      core.Style{VerticalAlign: core.VerticalAlignMiddle},
	}
}

// ---------- 输入框 ----------

func fieldStyle() core.Style {
	return core.Style{
		Height: core.Pt(32), Padding: core.Symmetric(0, 10), FontSize: 13,
		CornerRadius: 8, BorderWidth: 1, BorderColor: colBorder, Background: colCard,
		Color: colText, PlaceholderColor: colMuted, SelectionColor: core.RGBA(0xA3D5E8, 0.55),
		CaretColor: colAccentDark,
		Hover:      &core.Style{BorderColor: core.RGB(0xC8C7C0)},
		Focus:      &core.Style{BorderColor: colAccentDark},
	}
}

func fieldInput(sig *core.Signal[string], placeholder string, onChange func(), onSubmit func(string)) core.Input {
	in := core.Input{
		Value:       sig.Get,
		Placeholder: placeholder,
		OnChange: func(text string) {
			sig.Set(text)
			if onChange != nil {
				onChange()
			}
		},
		OnSubmit: onSubmit,
		Style:    fieldStyle(),
	}
	return in
}

func compactInput(sig *core.Signal[string], placeholder string, onChange func(), onSubmit func(string)) core.Input {
	return core.Input{
		Value:       sig.Get,
		Placeholder: placeholder,
		OnChange: func(text string) {
			sig.Set(text)
			if onChange != nil {
				onChange()
			}
		},
		OnSubmit: onSubmit,
		Style: core.Style{
			Height: core.Pt(20), Padding: core.Symmetric(0, 0), FontSize: 12, TextAlign: core.TextAlignCenter,
			Color: colText, PlaceholderColor: colMuted, Background: colTransparent,
			SelectionColor: core.RGBA(0xA3D5E8, 0.55), CaretColor: colAccentDark,
		},
	}
}

// ---------- 筛选胶囊 ----------

func chipCheck(sig *core.Signal[bool], label string, onChange func()) core.Node {
	return core.View{
		Role:    core.RoleCheckbox,
		Label:   label,
		Checked: sig.Get,
		OnPress: func(core.PressEvent) {
			sig.Set(!sig.Get())
			if onChange != nil {
				onChange()
			}
		},
		Style: core.Style{
			FlexShrink: core.NoShrink, Padding: core.Symmetric(4, 10), CornerRadius: 20,
			BorderWidth: 1, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5,
		},
		StyleFunc: func() core.Style {
			if sig.Get() {
				return core.Style{Background: colActiveBG, BorderColor: colAccent}
			}
			return core.Style{Background: colFilterBG, BorderColor: colFilterBG}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width: core.Pt(13), Height: core.Pt(13), CornerRadius: 3, BorderWidth: 1,
					AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
				},
				StyleFunc: func() core.Style {
					if sig.Get() {
						return core.Style{Background: colAccent, BorderColor: colAccentDark}
					}
					return core.Style{Background: colCard, BorderColor: core.RGB(0xC8C7C0)}
				},
				Children: []core.Node{core.Show{
					When: sig.Get,
					Then: func(*core.Scope) core.Node {
						return core.Text{Content: "✓", Style: core.Style{FontSize: 9, FontWeight: core.FontWeightBold, Color: colBtnText}}
					},
				}},
			},
			core.Text{Content: label, Style: core.Style{FontSize: 12, Color: colText}},
		},
	}
}

// ---------- 弹幕富文本 spans ----------

func chatSpans(ev *backend.DanmakuEvent, sticker bool) []core.Span {
	parts := backend.PartsOf(ev.Data)
	if len(parts) > 0 {
		hasEmote := false
		for _, p := range parts {
			if p.Type == "emote" && p.URL != "" {
				hasEmote = true
				break
			}
		}
		if hasEmote {
			spans := make([]core.Span, 0, len(parts))
			for _, p := range parts {
				if p.Type == "emote" {
					if p.URL != "" {
						spans = append(spans, emojiSpan(p.URL, sticker))
					}
				} else if p.Text != "" {
					spans = append(spans, core.Span{Content: p.Text})
				}
			}
			return spans
		}
	}
	content := strData(ev.Data, "content")
	if content == "" {
		return nil
	}
	if len(emojiImages) > 0 && strings.Contains(content, "[") {
		var spans []core.Span
		var buf strings.Builder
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
				buf.WriteString(rest[:start+1])
				rest = rest[start+1:]
				continue
			}
			if start > 0 {
				buf.WriteString(rest[:start])
			}
			if buf.Len() > 0 {
				spans = append(spans, core.Span{Content: buf.String()})
				buf.Reset()
			}
			spans = append(spans, emojiSpan(url, sticker))
			found = true
			rest = rest[end+1:]
		}
		if !found {
			return []core.Span{{Content: content}}
		}
		if rest != "" {
			buf.WriteString(rest)
		}
		if buf.Len() > 0 {
			spans = append(spans, core.Span{Content: buf.String()})
		}
		if len(spans) == 0 {
			return []core.Span{{Content: content}}
		}
		return spans
	}
	return []core.Span{{Content: content}}
}

func giftSpans(ev *backend.DanmakuEvent) []core.Span {
	data := ev.Data
	var spans []core.Span
	if icon := strData(data, "giftIcon"); icon != "" && strings.HasPrefix(icon, "http") {
		spans = append(spans, core.Span{
			Attachment: netImageRounded(icon, 24, 4),
			Style:      core.Style{VerticalAlign: core.VerticalAlignMiddle},
		})
	} else {
		spans = append(spans, core.Span{Content: "🎁"})
	}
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
	spans = append(spans,
		core.Span{Content: "送出 "},
		core.Span{Content: name, Style: core.Style{FontWeight: core.FontWeightBold}},
		core.Span{Content: fmt.Sprintf(" ×%d", cnt)},
	)
	if diamond > 0 {
		spans = append(spans, core.Span{Content: fmt.Sprintf("（%d钻）", diamond)})
	}
	return spans
}

func eventWhatNode(ev *backend.DanmakuEvent) core.Node {
	switch ev.Type {
	case backend.EventChat:
		sticker, _ := ev.Data["sticker"].(bool)
		return core.Text{Style: bodyStyle(), Spans: chatSpans(ev, sticker)}
	case backend.EventGift:
		return core.Text{Style: bodyStyle(), Spans: giftSpans(ev)}
	default:
		return core.Text{Content: eventWhat(ev), Style: bodyStyle()}
	}
}

// lucide 图标辅助（供 find 栏 / 底部箭头使用）
func chevronUpIcon() *core.SVG   { return lucide.ChevronUp() }
func chevronDownIcon() *core.SVG { return lucide.ChevronDown() }
func arrowDownIcon() *core.SVG   { return lucide.ArrowDown() }
func closeIcon() *core.SVG       { return lucide.X() }
