// 浏览器采集内核 —— 启动系统 Chrome，通过 CDP 旁观直播间 WebSocket 帧
//
// 对应 Node 版 browser.ts + liveSession.ts：真实浏览器有完整指纹和 cookie，
// 签名/风控由页面自行处理，我们只读取 `Network.webSocketFrameReceived` 帧并解码。

package backend

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	streamURLRe = regexp.MustCompile(`^https?://[^/]+/.+\.(flv|m3u8)(\?|$)`)
	roomIDRe    = regexp.MustCompile(`roomId\\?"\s*[:=]\s*\\?"(\d+)\\?"`)
	roomIDRe2   = regexp.MustCompile(`"roomId"\s*:\s*"?(\d+)"?`)
)

func flvURLFromEnter(body map[string]any) string {
	data, ok := body["data"].(map[string]any)
	if !ok {
		return ""
	}
	arr, ok := data["data"].([]any)
	if !ok || len(arr) == 0 {
		return ""
	}
	first, ok := arr[0].(map[string]any)
	if !ok {
		return ""
	}
	su, ok := first["stream_url"].(map[string]any)
	if !ok {
		return ""
	}
	urls, ok := su["flv_pull_url"].(map[string]any)
	if !ok {
		return ""
	}
	for _, q := range []string{"SD2", "SD1", "HD1", "FULL_HD1"} {
		if s, ok := urls[q].(string); ok && s != "" {
			return s
		}
	}
	for _, v := range urls {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

type BrowserManager struct {
	executable string
	headless   bool
	userAgent  string
	mu         sync.Mutex
	instance   *browserInstance
}

type browserInstance struct {
	chrome *ChromeInstance
	cdp    *CdpClient
}

func NewBrowserManager(executable string, headless bool) *BrowserManager {
	return &BrowserManager{executable: executable, headless: headless, userAgent: DefaultChromeUA}
}

func (m *BrowserManager) EnsureCdp() (*CdpClient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.instance != nil && !m.instance.cdp.IsClosed() {
		return m.instance.cdp, nil
	}
	if m.instance != nil {
		old := m.instance
		m.instance = nil
		old.chrome.Kill()
	}
	chrome, err := LaunchChrome(LaunchOptions{
		Executable: m.executable,
		Headless:   m.headless,
		UserAgent:  m.userAgent,
		ExtraArgs:  []string{"--no-sandbox"},
	})
	if err != nil {
		return nil, fmt.Errorf("启动采集 Chrome 失败: %w", err)
	}
	m.instance = &browserInstance{chrome: chrome, cdp: chrome.Cdp}
	return chrome.Cdp, nil
}

// OpenRoom 打开一个直播间页面，建立 CDP 会话并完成初始化点击手势。
func (m *BrowserManager) OpenRoom(url, cookie string, clickTrigger bool) (*OpenedPage, error) {
	cdp, err := m.EnsureCdp()
	if err != nil {
		return nil, err
	}
	contextID := ""
	if c := strings.TrimSpace(cookie); c != "" {
		ctxRes, err := cdp.Send("Target.createBrowserContext", map[string]any{"disposeOnDetach": false}, "")
		if err != nil {
			return nil, fmt.Errorf("创建独立 BrowserContext 失败: %w", err)
		}
		id, _ := ctxRes["browserContextId"].(string)
		if id == "" {
			return nil, errors.New("BrowserContext 响应缺少 browserContextId")
		}
		cookies := CookieParams(c)
		if len(cookies) > 0 {
			_, _ = cdp.Send("Storage.setCookies", map[string]any{"cookies": cookies, "browserContextId": id}, "")
		}
		contextID = id
	}
	createParams := map[string]any{"url": "about:blank"}
	if contextID != "" {
		createParams["browserContextId"] = contextID
	}
	targetRes, err := cdp.Send("Target.createTarget", createParams, "")
	if err != nil {
		return nil, fmt.Errorf("创建直播页 Target 失败: %w", err)
	}
	targetID, _ := targetRes["targetId"].(string)
	if targetID == "" {
		return nil, errors.New("createTarget 响应缺少 targetId")
	}
	attachRes, err := cdp.Send("Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, "")
	if err != nil {
		return nil, fmt.Errorf("attachToTarget 失败: %w", err)
	}
	sessionID, _ := attachRes["sessionId"].(string)
	if sessionID == "" {
		return nil, errors.New("attachToTarget 响应缺少 sessionId")
	}
	sub := cdp.Subscribe()
	cleanup := func() {
		if sub != nil {
			sub.Close()
		}
		_, _ = cdp.Send("Target.closeTarget", map[string]any{"targetId": targetID}, "")
		if contextID != "" {
			_, _ = cdp.Send("Target.disposeBrowserContext", map[string]any{"browserContextId": contextID}, "")
		}
	}
	initSteps := []struct {
		method string
		params any
	}{
		{"Page.enable", map[string]any{}},
		{"Network.enable", map[string]any{}},
		{"Runtime.enable", map[string]any{}},
		{"Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 900, "deviceScaleFactor": 1, "mobile": false}},
		{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": "Object.defineProperty(navigator, 'webdriver', { get: () => undefined });"}},
	}
	for _, step := range initSteps {
		if _, err := cdp.Send(step.method, step.params, sessionID); err != nil {
			cleanup()
			return nil, fmt.Errorf("CDP 初始化 %s 失败: %w", step.method, err)
		}
	}
	if _, err := cdp.Send("Page.navigate", map[string]any{"url": url}, sessionID); err != nil {
		cleanup()
		return nil, fmt.Errorf("打开直播间页面失败: %w", err)
	}
	// 等待标题就绪（最多 15 秒；取不到不阻塞）
	titleDeadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(titleDeadline) {
		if v, err := cdp.Send("Runtime.evaluate", map[string]any{"expression": "document.title", "returnByValue": true}, sessionID); err == nil {
			if result, ok := v["result"].(map[string]any); ok {
				if title, ok := result["value"].(string); ok && title != "" {
					break
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	time.Sleep(2500 * time.Millisecond)
	if clickTrigger {
		_ = dispatchClick(cdp, sessionID, 720.0, 450.0)
	}
	return &OpenedPage{
		CDP:       cdp,
		TargetID:  targetID,
		SessionID: sessionID,
		ContextID: contextID,
		sub:       sub,
	}, nil
}

func (m *BrowserManager) Close() {
	m.mu.Lock()
	old := m.instance
	m.instance = nil
	m.mu.Unlock()
	if old != nil {
		old.chrome.Kill()
	}
}

type OpenedPage struct {
	CDP       *CdpClient
	TargetID  string
	SessionID string
	ContextID string
	sub       *CdpSub
}

// Close 关闭刚打开的页面并释放独立 BrowserContext（连接在插入会话前被取消时使用）。
func (p *OpenedPage) Close() {
	if p.sub != nil {
		p.sub.Close()
	}
	_, _ = p.CDP.Send("Target.closeTarget", map[string]any{"targetId": p.TargetID}, "")
	if p.ContextID != "" {
		_, _ = p.CDP.Send("Target.disposeBrowserContext", map[string]any{"browserContextId": p.ContextID}, "")
	}
}

func dispatchMouse(cdp *CdpClient, sid, kind string, x, y float64) error {
	buttons := 0
	if kind == "mousePressed" {
		buttons = 1
	}
	_, err := cdp.Send("Input.dispatchMouseEvent", map[string]any{
		"type": kind, "x": x, "y": y, "button": "left", "buttons": buttons, "clickCount": 1,
	}, sid)
	return err
}

func dispatchClick(cdp *CdpClient, sid string, x, y float64) error {
	if err := dispatchMouse(cdp, sid, "mousePressed", x, y); err != nil {
		return err
	}
	return dispatchMouse(cdp, sid, "mouseReleased", x, y)
}

func dispatchKey(cdp *CdpClient, sid, key, code string, vk, modifiers int, text *string) error {
	down := map[string]any{
		"type": "keyDown", "key": key, "code": code,
		"windowsVirtualKeyCode": vk, "nativeVirtualKeyCode": vk, "modifiers": modifiers,
	}
	if text != nil {
		down["text"] = *text
		down["unmodifiedText"] = *text
	}
	if _, err := cdp.Send("Input.dispatchKeyEvent", down, sid); err != nil {
		return err
	}
	_, err := cdp.Send("Input.dispatchKeyEvent", map[string]any{
		"type": "keyUp", "key": key, "code": code,
		"windowsVirtualKeyCode": vk, "nativeVirtualKeyCode": vk, "modifiers": modifiers,
	}, sid)
	return err
}

type LiveCallbacks struct {
	OnMessage func(RawProtoMessage)
	OnOpen    func()
	OnError   func(string)
}

type LiveSession struct {
	RoomID    string
	StartedAt int64

	mu           sync.Mutex
	status       string
	wsCount      uint64
	frameCount   uint64
	msgCount     uint64
	pushSockets  map[string]struct{}
	stopped      bool
	errMsg       string
	requestedURL string
	enteredURL   string
	meta         *RoomMeta

	cdp       *CdpClient
	targetID  string
	sessionID string
	contextID string
	sub       *CdpSub
	callbacks LiveCallbacks

	sendMu     sync.Mutex
	lastSentAt atomic.Int64
	stopOnce   sync.Once
}

func NewLiveSession(roomID string, page *OpenedPage, callbacks LiveCallbacks) *LiveSession {
	s := &LiveSession{
		RoomID:      roomID,
		StartedAt:   NowMs(),
		status:      "connecting",
		pushSockets: make(map[string]struct{}),
		cdp:         page.CDP,
		targetID:    page.TargetID,
		sessionID:   page.SessionID,
		contextID:   page.ContextID,
		sub:         page.sub,
		callbacks:   callbacks,
	}
	go s.eventLoop()
	return s
}

func (s *LiveSession) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *LiveSession) Stats() RoomStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return RoomStats{WsCount: s.wsCount, FrameCount: s.frameCount, MsgCount: s.msgCount}
}

func (s *LiveSession) StreamURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.requestedURL != "" {
		return s.requestedURL
	}
	return s.enteredURL
}

func (s *LiveSession) Meta() *RoomMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta
}

func (s *LiveSession) evaluate(expression string) (any, error) {
	v, err := s.cdp.Send("Runtime.evaluate", map[string]any{
		"expression": expression, "returnByValue": true, "awaitPromise": true,
	}, s.sessionID)
	if err != nil {
		return nil, err
	}
	if result, ok := v["result"].(map[string]any); ok {
		if value, ok := result["value"]; ok {
			return value, nil
		}
	}
	return nil, nil
}

func (s *LiveSession) getRoomHTML() string {
	v, err := s.evaluate("document.documentElement.outerHTML")
	if err != nil {
		return ""
	}
	str, _ := v.(string)
	return str
}

func (s *LiveSession) getRoomStatusCode() (int64, bool) {
	html := s.getRoomHTML()
	if html == "" {
		return 0, false
	}
	return ParseRoomStatus(html)
}

func (s *LiveSession) WaitForLive(timeoutMs int64) bool {
	if st, ok := s.getRoomStatusCode(); ok && st != 2 {
		s.Stop()
		return false
	}
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	for {
		s.mu.Lock()
		status := s.status
		s.mu.Unlock()
		if status != "connecting" {
			return status == "live"
		}
		if !time.Now().Before(deadline) {
			return s.Status() == "live"
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (s *LiveSession) locateChatInput() (float64, float64, bool) {
	const expr = `(() => {
		const el = document.querySelector('[data-e2e="live-chatting"] [data-slate-editor="true"][contenteditable="true"]');
		if (!el) return null;
		const r = el.getBoundingClientRect();
		if (r.width <= 0 || r.height <= 0) return null;
		return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
	})()`
	v, err := s.evaluate(expr)
	if err != nil || v == nil {
		return 0, 0, false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return 0, 0, false
	}
	x, okX := obj["x"].(float64)
	y, okY := obj["y"].(float64)
	if !okX || !okY {
		return 0, 0, false
	}
	return x, y, true
}

func (s *LiveSession) chatInputText() string {
	const expr = `(() => {
		const el = document.querySelector('[data-e2e="live-chatting"] [data-slate-editor="true"][contenteditable="true"]');
		return el ? el.innerText : '';
	})()`
	v, err := s.evaluate(expr)
	if err != nil {
		return ""
	}
	raw, _ := v.(string)
	var b strings.Builder
	for _, r := range raw {
		if r == '\u200b' {
			continue
		}
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\u00a0' || r == '\u3000' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (s *LiveSession) clearChatInput() error {
	for attempt := 0; attempt < 3; attempt++ {
		left := s.chatInputText()
		if left == "" {
			return nil
		}
		if attempt == 0 {
			if err := dispatchKey(s.cdp, s.sessionID, "a", "KeyA", 65, 2, nil); err != nil {
				return err
			}
			if err := dispatchKey(s.cdp, s.sessionID, "Backspace", "Backspace", 8, 0, nil); err != nil {
				return err
			}
		} else {
			if err := dispatchKey(s.cdp, s.sessionID, "End", "End", 35, 0, nil); err != nil {
				return err
			}
			count := len([]rune(left)) + 5
			for i := 0; i < count; i++ {
				if err := dispatchKey(s.cdp, s.sessionID, "Backspace", "Backspace", 8, 0, nil); err != nil {
					return err
				}
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	if s.chatInputText() != "" {
		return errors.New("输入框里有删不掉的文字，没有发送")
	}
	return nil
}

// SendChat 以登录账号在直播间发一条弹幕（同一房间串行，间隔 DYHUB_CHAT_INTERVAL_MS）。
func (s *LiveSession) SendChat(text string) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		return errors.New("会话已停止")
	}
	minInterval := int64(3000)
	if v := strings.TrimSpace(os.Getenv("DYHUB_CHAT_INTERVAL_MS")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			minInterval = n
		}
	}
	now := NowMs()
	last := s.lastSentAt.Load()
	if wait := last + minInterval - now; wait > 0 {
		time.Sleep(time.Duration(wait) * time.Millisecond)
	}

	var x, y float64
	found := false
	deadline := time.Now().Add(5 * time.Second)
	for {
		if cx, cy, ok := s.locateChatInput(); ok {
			x, y, found = cx, cy, true
			break
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		return errors.New("找不到弹幕输入框（未登录，或抖音改版）")
	}
	if err := dispatchClick(s.cdp, s.sessionID, x, y); err != nil {
		return err
	}
	time.Sleep(60 * time.Millisecond)
	if err := s.clearChatInput(); err != nil {
		return err
	}
	if _, err := s.cdp.Send("Input.insertText", map[string]any{"text": text}, s.sessionID); err != nil {
		return err
	}
	enter := "\r"
	if err := dispatchKey(s.cdp, s.sessionID, "Enter", "Enter", 13, 0, &enter); err != nil {
		return err
	}
	s.lastSentAt.Store(NowMs())
	time.Sleep(500 * time.Millisecond)
	if s.chatInputText() != "" {
		_ = s.clearChatInput()
		return errors.New("回车后输入框未清空，弹幕可能未发出（风控 / 需验证 / 超出字数）")
	}
	return nil
}

// Screenshot 只截播放器画面：页面最大的 video，其次 canvas；找不到时截整页。
func (s *LiveSession) Screenshot() ([]byte, error) {
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		return nil, errors.New("会话已停止")
	}
	const clipExpr = `(() => {
		for (const selector of ['video', 'canvas']) {
			let best = null;
			for (const el of document.querySelectorAll(selector)) {
				const r = el.getBoundingClientRect();
				const x = Math.max(r.left, 0);
				const y = Math.max(r.top, 0);
				const width = Math.min(r.right, innerWidth) - x;
				const height = Math.min(r.bottom, innerHeight) - y;
				if (width > 0 && height > 0 && (!best || width * height > best.width * best.height)) {
					best = { x, y, width, height };
				}
			}
			if (best && best.width * best.height > innerWidth * innerHeight * 0.1) return best;
		}
		return null;
	})()`
	clip, err := s.evaluate(clipExpr)
	if err != nil {
		return nil, err
	}
	params := map[string]any{"format": "jpeg", "quality": 80, "fromSurface": true}
	if obj, ok := clip.(map[string]any); ok {
		getF := func(k string, def float64) float64 {
			if v, ok := obj[k].(float64); ok {
				return v
			}
			return def
		}
		params["clip"] = map[string]any{
			"x": getF("x", 0), "y": getF("y", 0),
			"width": getF("width", 1440), "height": getF("height", 900), "scale": 1,
		}
	}
	res, err := s.cdp.Send("Page.captureScreenshot", params, s.sessionID)
	if err != nil {
		return nil, err
	}
	data, _ := res["data"].(string)
	if data == "" {
		return nil, errors.New("截图响应缺少 data")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, fmt.Errorf("截图 base64 解码失败: %w", err)
	}
	return raw, nil
}

// Stop 停止会话并关闭页面。
func (s *LiveSession) Stop() {
	s.mu.Lock()
	s.stopped = true
	s.status = "closed"
	s.mu.Unlock()
	s.stopOnce.Do(func() {
		if s.sub != nil {
			s.sub.Close()
		}
		_, _ = s.cdp.Send("Target.closeTarget", map[string]any{"targetId": s.targetID}, "")
		if s.contextID != "" {
			_, _ = s.cdp.Send("Target.disposeBrowserContext", map[string]any{"browserContextId": s.contextID}, "")
		}
	})
}

func (s *LiveSession) failEvent(msg string) {
	s.mu.Lock()
	s.stopped = true
	s.status = "closed"
	s.errMsg = msg
	s.mu.Unlock()
	if s.callbacks.OnError != nil {
		s.callbacks.OnError(msg)
	}
}

func (s *LiveSession) eventLoop() {
	for ev := range s.sub.C() {
		if ev.SessionID != s.sessionID {
			if ev.Method == "Target.targetDestroyed" {
				if tid, _ := ev.Params["targetId"].(string); tid == s.targetID {
					s.mu.Lock()
					stopped := s.stopped
					if !stopped {
						s.stopped = true
						s.status = "closed"
						s.errMsg = fmt.Sprintf("房间 %s 页面已关闭", s.RoomID)
					}
					s.mu.Unlock()
					if !stopped {
						if s.callbacks.OnError != nil {
							s.callbacks.OnError(fmt.Sprintf("房间 %s 页面已关闭", s.RoomID))
						}
						return
					}
				}
			}
			continue
		}
		switch ev.Method {
		case "Network.webSocketFrameReceived":
			s.mu.Lock()
			s.wsCount++
			s.mu.Unlock()
			payloadData := ""
			if resp, ok := ev.Params["response"].(map[string]any); ok {
				payloadData, _ = resp["payloadData"].(string)
			}
			if payloadData == "" {
				continue
			}
			buf, err := base64.StdEncoding.DecodeString(payloadData)
			if err != nil {
				continue
			}
			frame, messages := DecodeFrame(buf)
			s.mu.Lock()
			s.frameCount++
			s.mu.Unlock()
			isPush := frame.PayloadType == "msg" || frame.PayloadType == "push"
			if isPush {
				if reqID, ok := ev.Params["requestId"].(string); ok && reqID != "" {
					s.mu.Lock()
					s.pushSockets[reqID] = struct{}{}
					s.mu.Unlock()
				}
				s.mu.Lock()
				shouldOpen := false
				if s.status != "live" && !s.stopped {
					s.status = "live"
					s.errMsg = ""
					shouldOpen = true
				}
				s.mu.Unlock()
				if shouldOpen && s.callbacks.OnOpen != nil {
					s.callbacks.OnOpen()
				}
			}
			for _, msg := range messages {
				s.mu.Lock()
				s.msgCount++
				s.mu.Unlock()
				if s.callbacks.OnMessage != nil {
					s.callbacks.OnMessage(msg)
				}
			}
		case "Network.webSocketClosed":
			reqID, _ := ev.Params["requestId"].(string)
			s.mu.Lock()
			_, wasPush := s.pushSockets[reqID]
			if wasPush {
				delete(s.pushSockets, reqID)
			}
			closedPush := wasPush && !s.stopped && len(s.pushSockets) == 0
			if closedPush {
				s.status = "closed"
			}
			s.mu.Unlock()
			if closedPush {
				msg := fmt.Sprintf("房间 %s wss 连接已关闭", s.RoomID)
				s.mu.Lock()
				s.errMsg = msg
				s.mu.Unlock()
				if s.callbacks.OnError != nil {
					s.callbacks.OnError(msg)
				}
			}
		case "Network.requestWillBeSent":
			if req, ok := ev.Params["request"].(map[string]any); ok {
				if url, ok := req["url"].(string); ok && streamURLRe.MatchString(url) {
					s.mu.Lock()
					s.requestedURL = url
					s.mu.Unlock()
				}
			}
		case "Network.responseReceived":
			if resp, ok := ev.Params["response"].(map[string]any); ok {
				if url, ok := resp["url"].(string); ok && strings.Contains(url, "/webcast/room/web/enter/") {
					if reqID, ok := ev.Params["requestId"].(string); ok && reqID != "" {
						go s.fetchEnterBody(reqID)
					}
				}
			}
		case "Inspector.targetCrashed":
			msg := fmt.Sprintf("房间 %s 页面崩溃", s.RoomID)
			s.mu.Lock()
			s.status = "closed"
			s.errMsg = msg
			s.mu.Unlock()
			if s.callbacks.OnError != nil {
				s.callbacks.OnError(msg)
			}
			return
		}
	}
	// CDP 连接关闭
	s.mu.Lock()
	stopped := s.stopped
	if !stopped {
		s.status = "closed"
		s.errMsg = "Chrome CDP 连接已关闭"
	}
	s.mu.Unlock()
	if !stopped && s.callbacks.OnError != nil {
		s.callbacks.OnError("Chrome CDP 连接已关闭")
	}
}

func (s *LiveSession) fetchEnterBody(reqID string) {
	res, err := s.cdp.Send("Network.getResponseBody", map[string]any{"requestId": reqID}, s.sessionID)
	if err != nil {
		return
	}
	bodyText, _ := res["body"].(string)
	if b64, _ := res["base64Encoded"].(bool); b64 {
		if raw, err := base64.StdEncoding.DecodeString(bodyText); err == nil {
			bodyText = string(raw)
		}
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(bodyText), &body); err != nil {
		return
	}
	if flv := flvURLFromEnter(body); flv != "" {
		s.mu.Lock()
		if s.enteredURL == "" {
			s.enteredURL = flv
		}
		s.mu.Unlock()
	}
}

// ParseRoomIDFromHTML 解析直播间 HTML 里的 roomId（HTTP 兜底，不依赖浏览器页面）。
func ParseRoomIDFromHTML(html string) string {
	clean := strings.ReplaceAll(html, "&quot;", `"`)
	clean = strings.ReplaceAll(clean, "&amp;", "&")
	if m := roomIDRe.FindStringSubmatch(clean); len(m) > 1 {
		return m[1]
	}
	if m := roomIDRe2.FindStringSubmatch(clean); len(m) > 1 {
		return m[1]
	}
	return ""
}
