package main

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

//go:embed assets/logo.png
var logoPNG []byte

//go:embed assets/emoji.js
var emojiJS string

//go:embed assets/github.svg
var githubSVGBytes []byte

//go:embed assets/arrow-down.svg
var arrowDownSVGBytes []byte

//go:embed assets/spinner-up.svg
var spinnerUpSVGBytes []byte

//go:embed assets/spinner-down.svg
var spinnerDownSVGBytes []byte

//go:embed assets/chevron-up.svg
var chevronUpSVGBytes []byte

//go:embed assets/chevron-down.svg
var chevronDownSVGBytes []byte

//go:embed assets/x.svg
var xSVGBytes []byte

var (
	assetsOnce     sync.Once
	logoBitmap     *ui.Bitmap
	githubSVG      *ui.SVG
	arrowDownSVG   *ui.SVG
	spinnerUpSVG   *ui.SVG
	spinnerDownSVG *ui.SVG
	chevronUpSVG   *ui.SVG
	chevronDownSVG *ui.SVG
	closeSVG       *ui.SVG
	emojiImages    map[string]string
)

func initAssets() {
	assetsOnce.Do(func() {
		logoBitmap, _ = ui.DecodeBitmapScaled(logoPNG, 480)
		githubSVG, _ = ui.ParseSVG(githubSVGBytes)
		arrowDownSVG, _ = ui.ParseSVG(arrowDownSVGBytes)
		spinnerUpSVG, _ = ui.ParseSVG(spinnerUpSVGBytes)
		spinnerDownSVG, _ = ui.ParseSVG(spinnerDownSVGBytes)
		chevronUpSVG, _ = ui.ParseSVG(chevronUpSVGBytes)
		chevronDownSVG, _ = ui.ParseSVG(chevronDownSVGBytes)
		closeSVG, _ = ui.ParseSVG(xSVGBytes)
		emojiImages = parseEmojiMap(emojiJS)
	})
}

// parseEmojiMap 解析 src/ui/emoji.js 的 `'[表情]': 'url'` 映射。
func parseEmojiMap(text string) map[string]string {
	m := map[string]string{}
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "'") {
			continue
		}
		end := strings.Index(l[1:], "':")
		if end < 0 {
			continue
		}
		key := l[1 : 1+end]
		if i+1 < len(lines) {
			n := strings.TrimSpace(lines[i+1])
			if strings.HasPrefix(n, "'") && strings.Contains(n, "http") {
				url := strings.TrimPrefix(n, "'")
				url = strings.TrimRight(url, ",")
				url = strings.TrimRight(url, "'")
				url = strings.TrimRight(url, ";")
				url = strings.TrimRight(url, "'")
				if strings.HasPrefix(url, "http") {
					m[key] = url
					i++
					continue
				}
			}
		}
	}
	return m
}
