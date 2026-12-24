package main

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

//go:embed assets/logo.png
var logoPNG []byte

//go:embed assets/emoji.js
var emojiJS string

//go:embed assets/github.svg
var githubSVGBytes []byte

var (
	assetsOnce  sync.Once
	githubSVG   *core.SVG
	emojiImages map[string]string
)

func initAssets() {
	assetsOnce.Do(func() {
		if svg, err := core.ParseSVG(githubSVGBytes); err == nil {
			githubSVG = svg
		}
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
