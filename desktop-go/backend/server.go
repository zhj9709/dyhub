// HTTP 管理 API + WebSocket / SSE / Webhook 分发
//
// 路由与 Node 版 Fastify 服务保持同一套契约，便于现有消费端无缝切换。

package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOK(w http.ResponseWriter, v any) { writeJSON(w, http.StatusOK, v) }

func writeFail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeBody(r *http.Request) (map[string]any, error) {
	var body map[string]any
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, nil
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	if body == nil {
		body = map[string]any{}
	}
	return body, nil
}

func statusFromCode(code int) int {
	if code >= 100 && code <= 599 {
		return code
	}
	return http.StatusInternalServerError
}

func listenServer(host string, port uint16) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
}

// Serve 监听并启动 HTTP/WS/SSE 服务。
// 首选端口被占用或不可用时，自动回退到系统分配的随机可用端口。
func (rt *Runtime) Serve() {
	rt.serverMu.Lock()
	host, preferred := rt.server.Host, rt.server.Port
	rt.serverMu.Unlock()

	port := preferred
	ln, err := listenServer(host, port)
	if err != nil {
		fallback, fallbackErr := listenServer(host, 0)
		if fallbackErr != nil {
			rt.serverMu.Lock()
			rt.server.Status = "error"
			rt.server.Error = fmt.Sprintf("端口 %d 监听失败（随机端口回退也失败）: %v", preferred, fallbackErr)
			rt.serverMu.Unlock()
			Log("[dyhub] 管理 API 端口 %d 监听失败，随机端口回退也失败: %v", preferred, fallbackErr)
			return
		}
		ln = fallback
		port = 0
		Log("[dyhub] 端口 %d 不可用（%v），已改用随机端口", preferred, err)
	}

	actual := port
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr.Port > 0 && tcpAddr.Port <= 65535 {
		actual = uint16(tcpAddr.Port)
	}

	rt.serverMu.Lock()
	rt.server.Port = actual
	rt.server.Status = "running"
	rt.server.Error = ""
	rt.serverMu.Unlock()
	Log("[dyhub] 管理台就绪: http://%s:%d", host, actual)
	mux := rt.routes()
	srv := &http.Server{Handler: mux}
	rt.serverMu.Lock()
	rt.httpSrv = srv
	rt.serverMu.Unlock()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		rt.serverMu.Lock()
		rt.server.Status = "error"
		rt.server.Error = fmt.Sprintf("服务异常退出: %v", err)
		rt.serverMu.Unlock()
	}
}

func (rt *Runtime) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/accounts", rt.handleListAccounts)
	mux.HandleFunc("POST /api/accounts", rt.handleCreateAccount)
	mux.HandleFunc("DELETE /api/accounts/{id}", rt.handleDeleteAccount)
	mux.HandleFunc("POST /api/accounts/{id}/login", rt.handleStartLogin)
	mux.HandleFunc("GET /api/accounts/{id}/login", rt.handleGetLogin)
	mux.HandleFunc("DELETE /api/accounts/{id}/login", rt.handleCancelLogin)
	mux.HandleFunc("GET /api/accounts/{id}/cookie", rt.handleGetCookie)
	mux.HandleFunc("POST /api/accounts/{id}/cookie", rt.handleSetCookie)
	mux.HandleFunc("DELETE /api/accounts/{id}/cookie", rt.handleClearCookie)
	mux.HandleFunc("GET /api/rooms", rt.handleListRooms)
	mux.HandleFunc("POST /api/rooms/connect", rt.handleConnectRoom)
	mux.HandleFunc("POST /api/rooms/{room_id}/disconnect", rt.handleDisconnectRoom)
	mux.HandleFunc("GET /api/rooms/{room_id}", rt.handleGetRoom)
	mux.HandleFunc("DELETE /api/rooms/{room_id}", rt.handleRemoveRoom)
	mux.HandleFunc("POST /api/rooms/{room_id}/chat", rt.handleSendChat)
	mux.HandleFunc("GET /api/rooms/{room_id}/stream", rt.handleGetStream)
	mux.HandleFunc("GET /api/rooms/{room_id}/screenshot", rt.handleGetScreenshot)
	mux.HandleFunc("GET /api/webhooks", rt.handleListWebhooks)
	mux.HandleFunc("POST /api/webhooks", rt.handleAddWebhook)
	mux.HandleFunc("DELETE /api/webhooks/{id}", rt.handleRemoveWebhook)
	mux.HandleFunc("GET /api/stats", rt.handleStats)
	mux.HandleFunc("GET /api/events", rt.handleSSE)
	mux.HandleFunc("GET /ws", rt.handleWS)
	return mux
}

// ---- 账号管理 ----

func (rt *Runtime) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	writeOK(w, map[string]any{"accounts": rt.Accounts.ListStatuses()})
}

func (rt *Runtime) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	body, err := decodeBody(r)
	if err != nil {
		writeFail(w, http.StatusBadRequest, "无效 JSON")
		return
	}
	name := strings.TrimSpace(strVal(body["name"]))
	if name == "" {
		writeFail(w, http.StatusBadRequest, "name 必填")
		return
	}
	acc := rt.Accounts.Create(name)
	status := rt.Accounts.Status(acc.ID)
	writeOK(w, map[string]any{"ok": true, "account": status})
}

func (rt *Runtime) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := rt.Accounts.Get(id); !ok {
		writeFail(w, http.StatusNotFound, "账号不存在")
		return
	}
	rt.Accounts.Delete(id)
	writeOK(w, map[string]any{"ok": true})
}

func (rt *Runtime) handleStartLogin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := rt.Accounts.Get(id); !ok {
		writeFail(w, http.StatusNotFound, "账号不存在")
		return
	}
	state := rt.Login.Start(id)
	writeOK(w, state)
}

func (rt *Runtime) handleGetLogin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := rt.Accounts.Get(id); !ok {
		writeFail(w, http.StatusNotFound, "账号不存在")
		return
	}
	writeOK(w, rt.Login.GetState())
}

func (rt *Runtime) handleCancelLogin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := rt.Accounts.Get(id); !ok {
		writeFail(w, http.StatusNotFound, "账号不存在")
		return
	}
	rt.Login.Cancel()
	writeOK(w, rt.Login.GetState())
}

func (rt *Runtime) handleGetCookie(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := rt.Accounts.Get(id); !ok {
		writeFail(w, http.StatusNotFound, "账号不存在")
		return
	}
	writeOK(w, rt.Accounts.Status(id))
}

func statusToMap(s AccountStatus, withOK bool) map[string]any {
	m := map[string]any{
		"id":              s.ID,
		"name":            s.Name,
		"hasCookie":       s.HasCookie,
		"hasLogin":        s.HasLogin,
		"keys":            s.Keys,
		"cookieExpiresAt": s.CookieExpiresAt,
		"createdAt":       s.CreatedAt,
	}
	if withOK {
		m["ok"] = true
	}
	return m
}

func (rt *Runtime) handleSetCookie(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := rt.Accounts.Get(id); !ok {
		writeFail(w, http.StatusNotFound, "账号不存在")
		return
	}
	body, err := decodeBody(r)
	if err != nil {
		writeFail(w, http.StatusBadRequest, "无效 JSON")
		return
	}
	cookie := strings.TrimSpace(strVal(body["cookie"]))
	if cookie == "" {
		writeFail(w, http.StatusBadRequest, "cookie 必填")
		return
	}
	rt.Accounts.SetCookie(id, cookie, nil)
	writeOK(w, statusToMap(rt.Accounts.Status(id), true))
}

func (rt *Runtime) handleClearCookie(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := rt.Accounts.Get(id); !ok {
		writeFail(w, http.StatusNotFound, "账号不存在")
		return
	}
	rt.Accounts.ClearCookie(id)
	writeOK(w, statusToMap(rt.Accounts.Status(id), true))
}

// ---- 房间管理 ----

func (rt *Runtime) handleListRooms(w http.ResponseWriter, r *http.Request) {
	rooms := rt.Collector.GetRooms()
	if rooms == nil {
		rooms = []RoomInfo{}
	}
	writeOK(w, map[string]any{"rooms": rooms})
}

func (rt *Runtime) handleConnectRoom(w http.ResponseWriter, r *http.Request) {
	body, err := decodeBody(r)
	if err != nil {
		writeFail(w, http.StatusBadRequest, "无效 JSON")
		return
	}
	roomID := NormalizeRoomIDInput(strVal(body["roomId"]))
	if roomID == "" {
		writeFail(w, http.StatusBadRequest, "roomId 必须为纯数字（也可直接粘贴 live.douyin.com 直播间链接）")
		return
	}
	var accountID *string
	if s, ok := body["accountId"].(string); ok && strings.TrimSpace(s) != "" {
		v := s
		accountID = &v
	}
	info, rerr := rt.Collector.Connect(roomID, accountID)
	if rerr != nil {
		writeFail(w, statusFromCode(rerr.StatusCode), rerr.Message)
		return
	}
	writeOK(w, map[string]any{"ok": true, "room": info})
}

func (rt *Runtime) handleDisconnectRoom(w http.ResponseWriter, r *http.Request) {
	roomID := NormalizeRoomIDInput(r.PathValue("room_id"))
	rt.Collector.Disconnect(roomID)
	writeOK(w, map[string]any{"ok": true})
}

func (rt *Runtime) handleRemoveRoom(w http.ResponseWriter, r *http.Request) {
	roomID := NormalizeRoomIDInput(r.PathValue("room_id"))
	rt.Collector.RemoveRoom(roomID)
	writeOK(w, map[string]any{"ok": true})
}

func (rt *Runtime) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	roomID := NormalizeRoomIDInput(r.PathValue("room_id"))
	if info, ok := rt.Collector.GetRoomInfo(roomID); ok {
		writeOK(w, map[string]any{"room": info})
		return
	}
	writeFail(w, http.StatusNotFound, "房间未连接")
}

func (rt *Runtime) handleSendChat(w http.ResponseWriter, r *http.Request) {
	roomID := NormalizeRoomIDInput(r.PathValue("room_id"))
	body, err := decodeBody(r)
	if err != nil {
		writeFail(w, http.StatusBadRequest, "无效 JSON")
		return
	}
	text := strings.TrimSpace(strVal(body["text"]))
	if text == "" {
		writeFail(w, http.StatusBadRequest, "text 必填")
		return
	}
	sub := rt.Bus.Subscribe()
	defer sub.Close()
	if rerr := rt.Collector.SendChat(roomID, text); rerr != nil {
		writeFail(w, statusFromCode(rerr.StatusCode), "发送失败: "+rerr.Message)
		return
	}
	echoed := false
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
wait:
	for {
		select {
		case ev, ok := <-sub.C():
			if !ok {
				break wait
			}
			if ev.RoomID == roomID && ev.Type == EventChat {
				if content, _ := ev.Data["content"].(string); content == text {
					echoed = true
					break wait
				}
			}
		case <-timer.C:
			break wait
		case <-r.Context().Done():
			break wait
		}
	}
	writeOK(w, map[string]any{"ok": true, "echoed": echoed})
}

func (rt *Runtime) handleGetStream(w http.ResponseWriter, r *http.Request) {
	roomID := NormalizeRoomIDInput(r.PathValue("room_id"))
	u, ok, rerr := rt.Collector.GetStreamURL(roomID)
	if rerr != nil {
		writeFail(w, statusFromCode(rerr.StatusCode), "获取直播流失败: "+rerr.Message)
		return
	}
	if !ok {
		writeFail(w, http.StatusConflict, "播放器尚未请求直播流（可能未开播）")
		return
	}
	writeOK(w, map[string]any{"url": u})
}

func (rt *Runtime) handleGetScreenshot(w http.ResponseWriter, r *http.Request) {
	roomID := NormalizeRoomIDInput(r.PathValue("room_id"))
	data, rerr := rt.Collector.Screenshot(roomID)
	if rerr != nil {
		writeFail(w, statusFromCode(rerr.StatusCode), rerr.Message)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ---- Webhook ----

func (rt *Runtime) handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	rt.webhooksMu.Lock()
	list := make([]WebhookTarget, len(rt.webhooks))
	copy(list, rt.webhooks)
	rt.webhooksMu.Unlock()
	writeOK(w, map[string]any{"webhooks": list})
}

func (rt *Runtime) handleAddWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := decodeBody(r)
	if err != nil {
		writeFail(w, http.StatusBadRequest, "无效 JSON")
		return
	}
	roomID := strings.TrimSpace(strVal(body["roomId"]))
	urlStr := strings.TrimSpace(strVal(body["url"]))
	if roomID == "" || urlStr == "" {
		writeFail(w, http.StatusBadRequest, "roomId 与 url 必填")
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
	if len(types) == 0 {
		types = nil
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
	connecting := false
	if roomID != "*" {
		info, ok := rt.Collector.GetRoomInfo(roomID)
		if !ok || info.Status == "stopped" {
			connecting = true
			go func() { _, _ = rt.Collector.Connect(roomID, nil) }()
		}
	}
	writeOK(w, map[string]any{"ok": true, "webhook": target, "connecting": connecting})
}

func (rt *Runtime) handleRemoveWebhook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rt.webhooksMu.Lock()
	filtered := rt.webhooks[:0]
	for _, t := range rt.webhooks {
		if t.ID != id {
			filtered = append(filtered, t)
		}
	}
	rt.webhooks = filtered
	rt.webhooksMu.Unlock()
	writeOK(w, map[string]any{"ok": true})
}

// ---- 统计 ----

func (rt *Runtime) handleStats(w http.ResponseWriter, r *http.Request) {
	snap := rt.Snapshot()
	writeOK(w, map[string]any{
		"uptimeSec": snap.Server.UptimeSec,
		"bus": map[string]any{
			"subscribers":    snap.Server.Subscribers,
			"totalPublished": snap.Server.TotalPublished,
		},
		"wsClients": snap.Server.WsClients,
		"webhooks": map[string]any{
			"targets":   snap.Server.Webhooks,
			"delivered": snap.Server.WebhookDelivered,
		},
		"rooms": rt.Collector.StatsRooms(),
	})
}

// ---- SSE ----

func buildFilterFromQuery(q map[string][]string) EventFilter {
	get := func(k string) string {
		if v, ok := q[k]; ok && len(v) > 0 {
			return v[0]
		}
		return ""
	}
	var types []DanmakuEventType
	if raw := get("types"); raw != "" {
		for _, p := range strings.Split(raw, ",") {
			if p == "" {
				continue
			}
			if t, ok := ParseEventType(p); ok {
				types = append(types, t)
			}
		}
	}
	return EventFilter{
		RoomID:             get("roomId"),
		Types:              types,
		MinPayLevel:        ParseThreshold(get("minPayLevel")),
		MinFansLevel:       ParseThreshold(get("minFansLevel")),
		MinGiftDiamond:     ParseThreshold(get("minDiamond")),
		ExcludeHiddenLevel: ParseFlag(get("excludeHiddenLevel")),
	}
}

func (rt *Runtime) handleSSE(w http.ResponseWriter, r *http.Request) {
	filter := buildFilterFromQuery(r.URL.Query())
	sub := rt.Bus.Subscribe()
	defer sub.Close()

	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	writeRaw := func(s string) bool {
		if _, err := io.WriteString(w, s); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	sseJSON := func(v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return true
		}
		return writeRaw("data: " + string(b) + "\n\n")
	}
	if !writeRaw("retry: 3000\n\n") {
		return
	}
	autoCh := make(chan any, 2)
	if filter.RoomID != "" {
		rid := filter.RoomID
		info, hasInfo := rt.Collector.GetRoomInfo(rid)
		active := hasInfo && info.Status != "stopped"
		if active {
			var room any = info
			sseJSON(map[string]any{"type": "__connected", "roomId": rid, "room": room, "ts": NowMs()})
		} else {
			sseJSON(map[string]any{"type": "__connecting", "roomId": rid, "ts": NowMs()})
			go func() {
				room, err := rt.Collector.Connect(rid, nil)
				if err == nil {
					autoCh <- map[string]any{"type": "__connected", "roomId": rid, "room": room, "ts": NowMs()}
				} else {
					autoCh <- map[string]any{"type": "__error", "roomId": rid, "error": "房间自动连接失败: " + err.Message, "ts": NowMs()}
				}
			}()
		}
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub.C():
			if !ok {
				return
			}
			if filter.Matches(ev) {
				if !sseJSON(ev) {
					return
				}
			}
		case msg := <-autoCh:
			if !sseJSON(msg) {
				return
			}
		case <-ticker.C:
			if !writeRaw(":hb\n\n") {
				return
			}
		}
	}
}

// ---- WebSocket ----

type wsAutoMsg struct {
	data  map[string]any
	close bool
}

func (rt *Runtime) handleWS(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	rt.wsClients.Add(1)
	defer rt.wsClients.Add(-1)
	defer conn.Close()

	filter := buildFilterFromQuery(r.URL.Query())
	writeMu := sync.Mutex{}
	writeJSONMsg := func(v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return true
		}
		writeMu.Lock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		err = conn.WriteMessage(websocket.TextMessage, b)
		writeMu.Unlock()
		return err == nil
	}
	typeStrs := make([]string, 0, len(filter.Types))
	for _, t := range filter.Types {
		typeStrs = append(typeStrs, string(t))
	}
	var roomIDVal any
	if filter.RoomID != "" {
		roomIDVal = filter.RoomID
	}
	var minPay, minFans, minDiamond any
	if filter.MinPayLevel > 0 {
		minPay = filter.MinPayLevel
	}
	if filter.MinFansLevel > 0 {
		minFans = filter.MinFansLevel
	}
	if filter.MinGiftDiamond > 0 {
		minDiamond = filter.MinGiftDiamond
	}
	hello := map[string]any{
		"type":               "__hello",
		"roomId":             roomIDVal,
		"types":              typeStrs,
		"minPayLevel":        minPay,
		"minFansLevel":       minFans,
		"minGiftDiamond":     minDiamond,
		"excludeHiddenLevel": filter.ExcludeHiddenLevel,
		"ts":                 NowMs(),
	}
	if !writeJSONMsg(hello) {
		return
	}
	autoCh := make(chan wsAutoMsg, 2)
	if filter.RoomID != "" {
		rid := filter.RoomID
		info, hasInfo := rt.Collector.GetRoomInfo(rid)
		active := hasInfo && info.Status != "stopped"
		if active {
			writeJSONMsg(map[string]any{"type": "__connected", "roomId": rid, "room": info, "ts": NowMs()})
		} else {
			writeJSONMsg(map[string]any{"type": "__connecting", "roomId": rid, "ts": NowMs()})
			go func() {
				room, err := rt.Collector.Connect(rid, nil)
				if err == nil {
					autoCh <- wsAutoMsg{map[string]any{"type": "__connected", "roomId": rid, "room": room, "ts": NowMs()}, false}
				} else {
					autoCh <- wsAutoMsg{map[string]any{"type": "__error", "roomId": rid, "error": "房间自动连接失败: " + err.Message, "ts": NowMs()}, true}
				}
			}()
		}
	}
	sub := rt.Bus.Subscribe()
	defer sub.Close()

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-readDone:
			return
		case ev, ok := <-sub.C():
			if !ok {
				return
			}
			if filter.Matches(ev) {
				if !writeJSONMsg(ev) {
					return
				}
			}
		case am := <-autoCh:
			if !writeJSONMsg(am.data) {
				return
			}
			if am.close {
				writeMu.Lock()
				_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
				writeMu.Unlock()
				return
			}
		case <-ticker.C:
			writeMu.Lock()
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err := conn.WriteMessage(websocket.PingMessage, nil)
			writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}
