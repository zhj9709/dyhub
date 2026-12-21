// 直播间主播信息抓取（HTTP + 共享 cookie 链，失败返回 nil 不影响采集）

package backend

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const RoomUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0"

var (
	httpClientOnce sync.Once
	httpClientVal  *http.Client
)

func httpClient() *http.Client {
	httpClientOnce.Do(func() {
		httpClientVal = &http.Client{
			Timeout: 12 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		}
	})
	return httpClientVal
}

type metaJar struct {
	cookies map[string]string
	at      time.Time
	okAt    time.Time
}

var (
	metaJarMu sync.Mutex
	metaJarV  = &metaJar{cookies: map[string]string{}}
)

func jarCookieStr(cookies map[string]string) string {
	parts := make([]string, 0, len(cookies))
	for k, v := range cookies {
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

func storeSetCookies(resp *http.Response, cookies map[string]string) {
	for _, text := range resp.Header.Values("Set-Cookie") {
		first := text
		if i := strings.IndexByte(first, ';'); i >= 0 {
			first = first[:i]
		}
		if eq := strings.IndexByte(first, '='); eq > 0 {
			cookies[strings.TrimSpace(first[:eq])] = strings.TrimSpace(first[eq+1:])
		}
	}
}

func ensureMetaCookies() {
	metaJarMu.Lock()
	if !metaJarV.at.IsZero() {
		elapsed := time.Since(metaJarV.at)
		_, hasTtwid := metaJarV.cookies["ttwid"]
		if elapsed < 15*time.Minute && (hasTtwid || elapsed < 30*time.Second) {
			metaJarMu.Unlock()
			return
		}
	}
	metaJarV.cookies = map[string]string{}
	metaJarV.at = time.Now()
	metaJarMu.Unlock()

	client := httpClient()
	for attempt := 0; attempt < 3; attempt++ {
		doGet := func(url, cookie string) (*http.Response, error) {
			req, err := http.NewRequest("GET", url, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("User-Agent", RoomUA)
			req.Header.Set("Accept", "text/html,*/*;q=0.8")
			req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			return client.Do(req)
		}
		if resp, err := doGet("https://www.douyin.com/", ""); err == nil {
			metaJarMu.Lock()
			storeSetCookies(resp, metaJarV.cookies)
			metaJarMu.Unlock()
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		metaJarMu.Lock()
		cookie := jarCookieStr(metaJarV.cookies)
		metaJarMu.Unlock()
		if resp, err := doGet("https://live.douyin.com/", cookie); err == nil {
			metaJarMu.Lock()
			storeSetCookies(resp, metaJarV.cookies)
			metaJarMu.Unlock()
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		metaJarMu.Lock()
		if _, ok := metaJarV.cookies["ttwid"]; ok {
			metaJarV.okAt = time.Now()
			metaJarMu.Unlock()
			return
		}
		metaJarMu.Unlock()
		if attempt < 2 {
			time.Sleep(time.Duration(1500*(attempt+1)) * time.Millisecond)
		}
	}
	metaJarMu.Lock()
	metaJarV.at = time.Now().Add(-(15*time.Minute - 30*time.Second))
	metaJarMu.Unlock()
}

func httpGetText(url, cookie string) (string, bool) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", RoomUA)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	req.Header.Set("Referer", url)
	resp, err := httpClient().Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", false
	}
	return string(raw), true
}

// FetchRoomMeta 抓取直播间页并解析主播信息（失败返回 nil）。
func FetchRoomMeta(roomID string) *RoomMeta {
	ensureMetaCookies()
	metaJarMu.Lock()
	cookie := jarCookieStr(metaJarV.cookies)
	metaJarMu.Unlock()
	text, ok := httpGetText("https://live.douyin.com/"+roomID, cookie)
	if !ok {
		return nil
	}
	return ParseRoomMeta(text)
}

// FetchRoomHTMLWithCookie 供 HTTP 兜底 / 轻量内核使用：用 cookie 字符串抓直播间 HTML。
func FetchRoomHTMLWithCookie(roomID, cookie string) (string, bool) {
	return httpGetText("https://live.douyin.com/"+roomID, cookie)
}
