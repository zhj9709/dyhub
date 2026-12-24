// 后端运行时门面：持有各子系统、UI 通信队列与后台任务

package backend

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

type ServerInfo struct {
	Host   string `json:"host"`
	Port   uint16 `json:"port"`
	Status string `json:"status"` // starting | running | error
	Error  string `json:"error,omitempty"`
}

type ServerSnapshot struct {
	Host             string `json:"host"`
	Port             uint16 `json:"port"`
	Status           string `json:"status"`
	Error            string `json:"error,omitempty"`
	URL              string `json:"url"`
	UptimeSec        int64  `json:"uptimeSec"`
	WsClients        int64  `json:"wsClients"`
	Subscribers      uint64 `json:"subscribers"`
	TotalPublished   uint64 `json:"totalPublished"`
	Webhooks         int    `json:"webhooks"`
	WebhookDelivered uint64 `json:"webhookDelivered"`
}

type AppSnapshot struct {
	Server   ServerSnapshot  `json:"server"`
	Accounts []AccountStatus `json:"accounts"`
	Rooms    []RoomInfo      `json:"rooms"`
	Login    LoginState      `json:"login"`
	Webhooks []WebhookTarget `json:"webhooks"`
	Kernel   string          `json:"kernel"`
}

type UiMessage struct {
	Kind      string // snapshot | event | toast | testStatus | testSystem | testEvent | testClear
	Snapshot  *AppSnapshot
	Event     *DanmakuEvent
	ToastKind string
	Text      string
	State     string
	Payload   map[string]any
}

// UiNotifier 无界 UI 消息队列（避免 UI 忙时阻塞后端）。
type UiNotifier struct {
	mu     sync.Mutex
	queue  []UiMessage
	notify chan struct{}
	out    chan UiMessage
	done   chan struct{}
	once   sync.Once
}

func NewUiNotifier() *UiNotifier {
	n := &UiNotifier{
		notify: make(chan struct{}, 1),
		out:    make(chan UiMessage),
		done:   make(chan struct{}),
	}
	go n.pump()
	return n
}

func (n *UiNotifier) pump() {
	defer close(n.out)
	for {
		n.mu.Lock()
		if len(n.queue) > 0 {
			msg := n.queue[0]
			n.queue = n.queue[1:]
			if len(n.queue) == 0 {
				n.queue = nil
			}
			n.mu.Unlock()
			select {
			case n.out <- msg:
			case <-n.done:
				return
			}
			continue
		}
		n.mu.Unlock()
		select {
		case <-n.notify:
		case <-n.done:
			return
		}
	}
}

func (n *UiNotifier) Send(msg UiMessage) {
	n.mu.Lock()
	n.queue = append(n.queue, msg)
	n.mu.Unlock()
	select {
	case n.notify <- struct{}{}:
	default:
	}
}

func (n *UiNotifier) TrySend(msg UiMessage) { n.Send(msg) }

func (n *UiNotifier) C() <-chan UiMessage { return n.out }

func (n *UiNotifier) Close() {
	n.once.Do(func() { close(n.done) })
}

type Runtime struct {
	Accounts  *AccountStore
	Bus       *EventBus
	Collector *Collector
	Login     *LoginManager
	Browser   *BrowserManager
	UI        *UiNotifier
	Kernel    string

	StartedAt int64

	webhooksMu       sync.Mutex
	webhooks         []WebhookTarget
	webhookDelivered atomic.Uint64
	wsClients        atomic.Int64

	serverMu sync.Mutex
	server   ServerInfo
	httpSrv  *http.Server

	httpClient    *http.Client
	webhookClient *http.Client

	testMu     sync.Mutex
	testCancel context.CancelFunc
}

func NewRuntime() *Runtime {
	accounts := LoadAccountStore()
	bus := NewEventBus()
	executable := FindChrome()
	headless := true
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("DYHUB_HEADED"))); v == "1" || v == "true" {
		headless = false
	}
	browser := NewBrowserManager(executable, headless)
	// 默认 auto：游客账号用轻量内核（纯 Go wss 直连，不启动 Chrome、内存低），
	// 带登录态 Cookie 的账号用浏览器内核（真实浏览器 + CDP，避免轻量内核登录态风控）。
	// 找不到签名脚本时回退 browser；显式 DYHUB_COLLECTOR 可强制指定。
	kernelEnv := strings.ToLower(strings.TrimSpace(os.Getenv("DYHUB_COLLECTOR")))
	_, signErr := findSignDir()
	signAvailable := signErr == nil
	if kernelEnv == "" {
		if signAvailable {
			kernelEnv = "auto"
		} else {
			kernelEnv = "browser"
		}
	} else if kernelEnv == "auto" {
		if !signAvailable {
			kernelEnv = "browser"
		}
	} else if kernelEnv != "lightweight" {
		kernelEnv = "browser"
	}
	collector := NewCollector(accounts, browser, bus, kernelEnv)
	login := NewLoginManager(accounts)

	port := uint16(8758)
	if v, err := strconv.ParseUint(strings.TrimSpace(os.Getenv("DYHUB_PORT")), 10, 16); err == nil {
		port = uint16(v)
	}
	host := os.Getenv("DYHUB_HOST")
	if host == "" {
		host = "0.0.0.0"
	}
	kernel := kernelEnv
	return &Runtime{
		Accounts:  accounts,
		Bus:       bus,
		Collector: collector,
		Login:     login,
		Browser:   browser,
		UI:        NewUiNotifier(),
		Kernel:    kernel,
		StartedAt: NowMs(),
		server: ServerInfo{
			Host:   host,
			Port:   port,
			Status: "starting",
		},
		httpClient:    &http.Client{Timeout: 5 * time.Second},
		webhookClient: &http.Client{Timeout: 5 * time.Second},
	}
}

// Start 启动后台任务（状态轮询、UI 桥接、Webhook 投递、HTTP/WS/SSE 服务）。
func (rt *Runtime) Start() {
	// 状态轮询（2s）：把会话内部状态变化发布成 roomStatus 事件
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			rt.Collector.PollStatuses()
		}
	}()
	// UI 桥接：定时快照 + 实时事件
	go func() {
		sub := rt.Bus.Subscribe()
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				snap := rt.Snapshot()
				rt.UI.Send(UiMessage{Kind: "snapshot", Snapshot: &snap})
			case ev, ok := <-sub.C():
				if !ok {
					return
				}
				rt.UI.Send(UiMessage{Kind: "event", Event: ev})
			}
		}
	}()
	// Webhook 投递
	go func() {
		sub := rt.Bus.Subscribe()
		for ev := range sub.C() {
			rt.deliverWebhooks(ev)
		}
	}()
	// HTTP/WS/SSE 服务
	go rt.Serve()
}

func (rt *Runtime) Snapshot() AppSnapshot {
	rt.serverMu.Lock()
	server := rt.server
	rt.serverMu.Unlock()
	urlHost := server.Host
	if urlHost == "0.0.0.0" {
		urlHost = "localhost"
	}
	serversnap := ServerSnapshot{
		Host:           server.Host,
		Port:           server.Port,
		Status:         server.Status,
		Error:          server.Error,
		URL:            fmt.Sprintf("http://%s:%d", urlHost, server.Port),
		UptimeSec:      (NowMs() - rt.StartedAt) / 1000,
		WsClients:      rt.wsClients.Load(),
		Subscribers:    uint64(rt.Bus.SubscriberCount()),
		TotalPublished: rt.Bus.TotalPublished(),
	}
	rt.webhooksMu.Lock()
	webhooks := make([]WebhookTarget, len(rt.webhooks))
	copy(webhooks, rt.webhooks)
	rt.webhooksMu.Unlock()
	serversnap.Webhooks = len(webhooks)
	serversnap.WebhookDelivered = rt.webhookDelivered.Load()
	accounts := rt.Accounts.ListStatuses()
	if accounts == nil {
		accounts = []AccountStatus{}
	}
	rooms := rt.Collector.GetRooms()
	if rooms == nil {
		rooms = []RoomInfo{}
	}
	return AppSnapshot{
		Server:   serversnap,
		Accounts: accounts,
		Rooms:    rooms,
		Login:    rt.Login.GetState(),
		Webhooks: webhooks,
		Kernel:   rt.Kernel,
	}
}

func (rt *Runtime) Toast(kind, text string) {
	rt.UI.Send(UiMessage{Kind: "toast", ToastKind: kind, Text: text})
}

// ---- 账号操作 ----

func (rt *Runtime) CreateAccount(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		rt.Toast("error", "账号名称不能为空")
		return
	}
	acc := rt.Accounts.Create(name)
	rt.Toast("success", fmt.Sprintf("已创建账号「%s」", acc.Name))
}

func (rt *Runtime) DeleteAccount(id string) {
	name := ""
	if acc, ok := rt.Accounts.Get(id); ok {
		name = acc.Name
	}
	rt.Accounts.Delete(id)
	rt.Toast("info", fmt.Sprintf("已删除账号「%s」", name))
}

func (rt *Runtime) ImportCookie(id, cookie string) {
	cookie = strings.TrimSpace(cookie)
	if cookie == "" {
		rt.Toast("error", "Cookie 不能为空")
		return
	}
	if _, ok := rt.Accounts.Get(id); !ok {
		rt.Toast("error", "账号不存在")
		return
	}
	rt.Accounts.SetCookie(id, cookie, nil)
	rt.Toast("success", "Cookie 已导入")
}

func (rt *Runtime) ClearCookie(id string) {
	rt.Accounts.ClearCookie(id)
	rt.Toast("info", "已清除 Cookie")
}

func (rt *Runtime) StartLogin(id string) {
	go func() {
		if _, ok := rt.Accounts.Get(id); !ok {
			rt.Toast("error", "账号不存在")
			return
		}
		state := rt.Login.Start(id)
		if state.Status == "error" {
			msg := state.Message
			if msg == "" {
				msg = "打开登录窗口失败"
			}
			rt.Toast("error", msg)
		}
	}()
}

func (rt *Runtime) CancelLogin() {
	go func() {
		if rt.Login.GetState().IsActive() {
			rt.Login.Cancel()
		} else {
			rt.Login.Dismiss()
		}
	}()
}

// ---- 房间操作 ----

func (rt *Runtime) ConnectRoom(rawRoomID string, accountID *string) {
	go func() {
		roomID := NormalizeRoomIDInput(rawRoomID)
		if roomID == "" {
			rt.Toast("error", "房间号必须为数字（也可直接粘贴直播间链接）")
			return
		}
		var acc *string
		if accountID != nil && strings.TrimSpace(*accountID) != "" {
			acc = accountID
		}
		if _, err := rt.Collector.Connect(roomID, acc); err != nil {
			rt.Toast("error", err.Message)
		} else {
			rt.Toast("info", fmt.Sprintf("已开始连接房间 %s", roomID))
		}
	}()
}

func (rt *Runtime) DisconnectRoom(roomID string) {
	go rt.Collector.Disconnect(roomID)
}

func (rt *Runtime) RemoveRoom(roomID string) {
	go rt.Collector.RemoveRoom(roomID)
}

// ---- Webhook ----

func (rt *Runtime) AddWebhook(body map[string]any) {
	go func() {
		roomID := strings.TrimSpace(strVal(body["roomId"]))
		urlStr := strings.TrimSpace(strVal(body["url"]))
		if roomID == "" || urlStr == "" {
			rt.Toast("error", "roomId 与 url 必填")
			return
		}
		var types []string
		if arr, ok := body["types"].([]any); ok {
			for _, t := range arr {
				if s, ok := t.(string); ok {
					types = append(types, s)
				}
			}
		}
		var secret *string
		if s, ok := body["secret"].(string); ok {
			v := s
			secret = &v
		}
		target := WebhookTarget{
			ID:                 fmt.Sprintf("wh_%d_%s", NowMs(), GenSuffix()),
			RoomID:             roomID,
			URL:                urlStr,
			Secret:             secret,
			Types:              types,
			MinPayLevel:        ParseThresholdValue(body["minPayLevel"]),
			MinFansLevel:       ParseThresholdValue(body["minFansLevel"]),
			MinGiftDiamond:     ParseThresholdValue(body["minDiamond"]),
			ExcludeHiddenLevel: ParseFlagValue(body["excludeHiddenLevel"]),
		}
		rt.webhooksMu.Lock()
		rt.webhooks = append(rt.webhooks, target)
		rt.webhooksMu.Unlock()
		if roomID != "*" {
			info, ok := rt.Collector.GetRoomInfo(roomID)
			if !ok || info.Status == "stopped" {
				go func() { _, _ = rt.Collector.Connect(roomID, nil) }()
			}
		}
		rt.Toast("success", "Webhook 已添加")
	}()
}

func (rt *Runtime) RemoveWebhook(id string) {
	go func() {
		rt.webhooksMu.Lock()
		filtered := rt.webhooks[:0]
		for _, t := range rt.webhooks {
			if t.ID != id {
				filtered = append(filtered, t)
			}
		}
		rt.webhooks = filtered
		rt.webhooksMu.Unlock()
		rt.Toast("info", "Webhook 已删除")
	}()
}

func (rt *Runtime) deliverWebhooks(ev *DanmakuEvent) {
	rt.webhooksMu.Lock()
	targets := append([]WebhookTarget(nil), rt.webhooks...)
	rt.webhooksMu.Unlock()
	if len(targets) == 0 {
		return
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	for _, target := range targets {
		filter := target.Filter()
		if !filter.Matches(ev) {
			continue
		}
		go func(target WebhookTarget) {
			req, err := http.NewRequest("POST", target.URL, strings.NewReader(string(body)))
			if err != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			if target.Secret != nil && *target.Secret != "" {
				mac := hmac.New(sha256.New, []byte(*target.Secret))
				mac.Write(body)
				sig := hex.EncodeToString(mac.Sum(nil))
				req.Header.Set("X-DyHub-Signature", "sha256="+sig)
			}
			resp, err := rt.webhookClient.Do(req)
			if err == nil {
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					rt.webhookDelivered.Add(1)
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}(target)
	}
}

// ---- 对接演示：实时通道测试 ----

func (rt *Runtime) StartTest(channel, types, room string) {
	rt.stopTestInner(false)
	rt.serverMu.Lock()
	host, port := rt.server.Host, rt.server.Port
	rt.serverMu.Unlock()
	if host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	types = strings.TrimSpace(types)
	if types == "" {
		types = "chat,gift,member,follow,like,room"
	}
	room = strings.TrimSpace(room)

	ctx, cancel := context.WithCancel(context.Background())
	rt.testMu.Lock()
	rt.testCancel = cancel
	rt.testMu.Unlock()

	go func() {
		rt.UI.Send(UiMessage{Kind: "testClear"})
		rt.UI.Send(UiMessage{Kind: "testStatus", Text: "连接中…", State: "pending"})
		var err error
		if channel == "sse" {
			u := fmt.Sprintf("http://%s:%d/api/events", host, port)
			vals := url.Values{}
			if room != "" {
				vals.Set("roomId", room)
			}
			vals.Set("types", types)
			u += "?" + vals.Encode()
			err = rt.runTestSSE(ctx, u)
		} else {
			u := fmt.Sprintf("ws://%s:%d/ws", host, port)
			vals := url.Values{}
			if room != "" {
				vals.Set("roomId", room)
			}
			vals.Set("types", types)
			u += "?" + vals.Encode()
			err = rt.runTestWS(ctx, u)
		}
		if err != nil && ctx.Err() == nil {
			rt.UI.Send(UiMessage{Kind: "testStatus", Text: "连接错误", State: "off"})
			rt.UI.Send(UiMessage{Kind: "testSystem", ToastKind: "error", Text: "✕ " + err.Error()})
		}
	}()
}

func (rt *Runtime) stopTestInner(notify bool) {
	rt.testMu.Lock()
	cancel := rt.testCancel
	rt.testCancel = nil
	rt.testMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if notify {
		rt.UI.TrySend(UiMessage{Kind: "testStatus", Text: "未连接", State: "off"})
	}
}

func (rt *Runtime) StopTest() {
	rt.stopTestInner(true)
}

func (rt *Runtime) runTestWS(ctx context.Context, wsURL string) error {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	rt.UI.Send(UiMessage{Kind: "testStatus", Text: "已连接 (WebSocket)", State: "on"})
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		rt.handleTestPayload(string(data))
	}
}

func (rt *Runtime) runTestSSE(ctx context.Context, sseURL string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", sseURL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("SSE HTTP %d", resp.StatusCode)
	}
	rt.UI.Send(UiMessage{Kind: "testStatus", Text: "已连接 (SSE)", State: "on"})
	reader := bufio.NewReader(resp.Body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if err == io.EOF {
				rt.UI.Send(UiMessage{Kind: "testStatus", Text: "连接已断开", State: "off"})
				return nil
			}
			return err
		}
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data != "" {
				rt.handleTestPayload(data)
			}
		}
	}
}

func (rt *Runtime) handleTestPayload(text string) {
	var v map[string]any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return
	}
	ty, _ := v["type"].(string)
	switch ty {
	case "__connecting":
		rid := strVal(v["roomId"])
		rt.UI.Send(UiMessage{Kind: "testStatus", Text: fmt.Sprintf("房间 %s 自动连接中…", rid), State: "pending"})
		rt.UI.Send(UiMessage{Kind: "testSystem", ToastKind: "connecting", Text: fmt.Sprintf("⟳ 房间 %s 未连接，已自动触发采集", rid)})
	case "__connected":
		rid := strVal(v["roomId"])
		step := ""
		if room, ok := v["room"].(map[string]any); ok {
			if progress, ok := room["progress"].(map[string]any); ok {
				step, _ = progress["step"].(string)
			}
		}
		text := fmt.Sprintf("✓ 房间 %s 已连接", rid)
		if step != "" {
			text = fmt.Sprintf("✓ 房间 %s 已连接（%s）", rid, step)
		}
		rt.UI.Send(UiMessage{Kind: "testStatus", Text: fmt.Sprintf("房间 %s 已就绪", rid), State: "on"})
		rt.UI.Send(UiMessage{Kind: "testSystem", ToastKind: "connected", Text: text})
	case "__error":
		rid := strVal(v["roomId"])
		errText := strVal(v["error"])
		if errText == "" {
			errText = "房间连接失败"
		}
		rt.UI.Send(UiMessage{Kind: "testStatus", Text: fmt.Sprintf("房间 %s 连接失败", rid), State: "off"})
		rt.UI.Send(UiMessage{Kind: "testSystem", ToastKind: "error", Text: "✕ " + errText})
	default:
		rt.UI.Send(UiMessage{Kind: "testEvent", Payload: v})
	}
}

func strVal(v any) string {
	s, _ := v.(string)
	return s
}

// ShutdownBlocking 退出前清理：断开所有房间、关闭登录窗口与内置 Chrome 进程。
func (rt *Runtime) ShutdownBlocking() {
	rt.stopTestInner(false)
	done := make(chan struct{})
	go func() {
		finished := make(chan struct{})
		go func() {
			rt.Collector.DisconnectAll()
			rt.Login.Cancel()
			rt.Browser.Close()
			rt.serverMu.Lock()
			srv := rt.httpSrv
			rt.serverMu.Unlock()
			if srv != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = srv.Shutdown(ctx)
				cancel()
			}
			close(finished)
		}()
		select {
		case <-finished:
		case <-time.After(4 * time.Second):
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}

func (rt *Runtime) RemoveAccountExists(id string) bool {
	_, ok := rt.Accounts.Get(id)
	return ok
}
