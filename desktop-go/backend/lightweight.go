// 轻量采集会话（纯代码内核，无浏览器）
//
// 链路：cookie（ttwid / __ac_nonce / __ac_signature）→ room_id 解析
//       → X-Bogus 签名（goja 执行 third_party/douyin-sign/sign.js）→ wss 直连 → 心跳 + ack。

package backend

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	jarTTL     = 15 * time.Minute
	jarFailTTL = 60 * time.Second
)

type sharedJarState struct {
	cookies map[string]string
	at      time.Time
}

var (
	sharedJarMu sync.Mutex
	sharedJarV  = &sharedJarState{cookies: map[string]string{}}
)

// encodeURIComponent 对齐 Rust percent-encoding 的 URI_COMPONENT 集合。
func encodeURIComponent(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			strings.IndexByte("-_.!*'()~", c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0F])
		}
	}
	return b.String()
}

func ensureSharedCookies() error {
	sharedJarMu.Lock()
	if !sharedJarV.at.IsZero() && time.Since(sharedJarV.at) < jarTTL {
		sharedJarMu.Unlock()
		return nil
	}
	sharedJarV.cookies = map[string]string{}
	sharedJarV.at = time.Now()
	sharedJarMu.Unlock()

	client := httpClient()
	nowSecs := uint64(NowMs() / 1000)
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
			sharedJarMu.Lock()
			storeSetCookies(resp, sharedJarV.cookies)
			sharedJarMu.Unlock()
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		sharedJarMu.Lock()
		cookie := jarCookieStr(sharedJarV.cookies)
		sharedJarMu.Unlock()
		if resp, err := doGet("https://live.douyin.com/", cookie); err == nil {
			sharedJarMu.Lock()
			storeSetCookies(resp, sharedJarV.cookies)
			sharedJarMu.Unlock()
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		sharedJarMu.Lock()
		nonce := sharedJarV.cookies["__ac_nonce"]
		_, hasTtwid := sharedJarV.cookies["ttwid"]
		if nonce != "" && hasTtwid {
			sig := ACSignature("www.douyin.com", nonce, RoomUA, nowSecs)
			sharedJarV.cookies["__ac_signature"] = sig
			sharedJarMu.Unlock()
			return nil
		}
		sharedJarMu.Unlock()
		if attempt < 2 {
			time.Sleep(time.Duration(4000*(attempt+1)) * time.Millisecond)
		}
	}
	sharedJarMu.Lock()
	sharedJarV.at = time.Now().Add(-(jarTTL - jarFailTTL))
	sharedJarMu.Unlock()
	return errors.New("获取 cookie（ttwid/__ac_nonce）失败")
}

type LightState struct {
	status     string
	wsOpen     bool
	frameCount uint64
	msgCount   uint64
	stopped    bool
	roomClosed bool
	errMsg     string
	meta       *RoomMeta
}

type LightweightSession struct {
	RoomID    string
	StartedAt int64

	mu        sync.Mutex
	state     LightState
	callbacks LiveCallbacks
	ownJar    map[string]string // nil 表示用共享 jar
	stopCh    chan struct{}
	stopOnce  sync.Once

	connMu  sync.Mutex
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func NewLightweightSession(roomID, cookie string, callbacks LiveCallbacks) *LightweightSession {
	var ownJar map[string]string
	if c := strings.TrimSpace(cookie); c != "" {
		ownJar = CookieMap(c)
		nonce := ownJar["__ac_nonce"]
		if _, hasTtwid := ownJar["ttwid"]; hasTtwid && nonce != "" {
			sig := ACSignature("www.douyin.com", nonce, RoomUA, uint64(NowMs()/1000))
			ownJar["__ac_signature"] = sig
		}
	}
	return &LightweightSession{
		RoomID:    roomID,
		StartedAt: NowMs(),
		state:     LightState{status: "connecting"},
		callbacks: callbacks,
		ownJar:    ownJar,
		stopCh:    make(chan struct{}),
	}
}

func (s *LightweightSession) Start() {
	go func() {
		if err := s.startInternal(); err != nil {
			s.fail(err.Error())
		}
	}()
}

func (s *LightweightSession) sharedCookieStr() string {
	s.mu.Lock()
	own := s.ownJar
	s.mu.Unlock()
	if own != nil {
		return jarCookieStr(own)
	}
	sharedJarMu.Lock()
	defer sharedJarMu.Unlock()
	return jarCookieStr(sharedJarV.cookies)
}

func (s *LightweightSession) Status() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.status
}

func (s *LightweightSession) Stats() RoomStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ws uint64
	if s.state.wsOpen {
		ws = 1
	}
	return RoomStats{WsCount: ws, FrameCount: s.state.frameCount, MsgCount: s.state.msgCount}
}

func (s *LightweightSession) Meta() *RoomMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.meta
}

func (s *LightweightSession) Stopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.stopped
}

func (s *LightweightSession) fail(msg string) {
	s.mu.Lock()
	if s.state.stopped {
		s.mu.Unlock()
		return
	}
	if s.state.roomClosed {
		s.state.status = "closed"
	} else {
		s.state.status = "error"
	}
	s.state.errMsg = msg
	s.state.wsOpen = false
	s.mu.Unlock()
	if s.callbacks.OnError != nil {
		s.callbacks.OnError(msg)
	}
}

func (s *LightweightSession) WaitForLive(timeoutMs int64) bool {
	deadline := time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	for {
		status := s.Status()
		if status != "connecting" {
			return status == "live"
		}
		if !time.Now().Before(deadline) {
			return s.Status() == "live"
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (s *LightweightSession) Stop() {
	s.mu.Lock()
	s.state.stopped = true
	s.state.status = "closed"
	s.state.wsOpen = false
	s.mu.Unlock()
	s.stopOnce.Do(func() { close(s.stopCh) })
	s.connMu.Lock()
	c := s.conn
	s.connMu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

func (s *LightweightSession) resolveRoomID(cookie string) (string, error) {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		html, err := s.fetchRoomPage(cookie)
		if err == nil {
			html = strings.ReplaceAll(html, "&quot;", `"`)
			html = strings.ReplaceAll(html, "&amp;", "&")
			if roomID := ParseRoomIDFromHTML(html); roomID != "" {
				meta := ParseRoomMeta(html)
				s.mu.Lock()
				s.state.meta = meta
				s.mu.Unlock()
				if st, ok := ParseRoomStatus(html); ok && st != 2 {
					s.mu.Lock()
					s.state.roomClosed = true
					s.mu.Unlock()
					return "", errors.New("直播间已结束或未开播")
				}
				return roomID, nil
			}
			lastErr = errors.New("room_id 解析失败（直播间不存在或未开播）")
		} else {
			lastErr = err
		}
		s.mu.Lock()
		closed := s.state.roomClosed
		s.mu.Unlock()
		if closed {
			break
		}
		if attempt < 2 {
			time.Sleep(time.Duration(2500*(attempt+1)) * time.Millisecond)
		}
	}
	if lastErr == nil {
		lastErr = errors.New("room_id 解析失败")
	}
	return "", lastErr
}

func (s *LightweightSession) fetchRoomPage(cookie string) (string, error) {
	url := "https://live.douyin.com/" + s.RoomID
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("请求直播间页面失败: %w", err)
	}
	req.Header.Set("User-Agent", RoomUA)
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Referer", url)
	resp, err := httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("请求直播间页面失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("读取直播间页面失败: %w", err)
	}
	return string(raw), nil
}

func (s *LightweightSession) buildWssURL(roomID, signature string) string {
	now := NowMs()
	cursor := fmt.Sprintf("r-%s_d-1_u-1_fh-%s_t-%d", roomID, roomID, now)
	internalExt := fmt.Sprintf("internal_src:dim|wss_push_room_id:%s|wss_push_did:%s|first_req_ms:%d|fetch_time:%d|seq:1|wss_info:0-%d-0-0|wrds_v:%s", roomID, roomID, now, now, now, roomID)
	params := []string{
		"app_name=douyin_web",
		"version_code=180800",
		"webcast_sdk_version=1.0.14-beta.0",
		"update_version_code=1.0.14-beta.0",
		"compress=gzip",
		"device_platform=web",
		"cookie_enabled=true",
		"screen_width=1536",
		"screen_height=864",
		"browser_language=zh-CN",
		"browser_platform=Win32",
		"browser_name=Mozilla",
		"browser_version=" + encodeURIComponent("5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"),
		"browser_online=true",
		"tz_name=Asia/Shanghai",
		"cursor=" + encodeURIComponent(cursor),
		"internal_ext=" + encodeURIComponent(internalExt),
		"host=https://live.douyin.com",
		"aid=6383",
		"live_id=1",
		"did_rule=3",
		"endpoint=live_pc",
		"support_wrds=1",
		"user_unique_id=" + roomID,
		"im_path=/webcast/im/fetch/",
		"identity=audience",
		"need_persist_msg_count=15",
		"insert_task_id=",
		"live_reason=",
		"room_id=" + roomID,
		"heartbeatDuration=0",
	}
	return fmt.Sprintf("wss://webcast100-ws-web-lq.douyin.com/webcast/im/push/v2/?%s&signature=%s", strings.Join(params, "&"), signature)
}

func (s *LightweightSession) startInternal() error {
	if s.ownJar == nil {
		if err := ensureSharedCookies(); err != nil {
			return err
		}
	}
	cookie := s.sharedCookieStr()
	internalRoomID, err := s.resolveRoomID(cookie)
	if err != nil {
		return err
	}
	sigParams := fmt.Sprintf("live_id=1,aid=6383,version_code=180800,webcast_sdk_version=1.0.14-beta.0,room_id=%s,sub_room_id=,sub_channel_id=,did_rule=3,user_unique_id=%s,device_platform=web,device_type=,ac=,identity=audience", internalRoomID, internalRoomID)
	sum := md5.Sum([]byte(sigParams))
	signature, err := GetSign(hex.EncodeToString(sum[:]))
	if err != nil {
		return err
	}
	url := s.buildWssURL(internalRoomID, signature)
	header := http.Header{}
	header.Set("User-Agent", RoomUA)
	header.Set("Cookie", cookie)
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	conn, resp, err := dialer.Dial(url, header)
	if err != nil {
		if resp != nil {
			return fmt.Errorf("wss 握手被拒 HTTP %d", resp.StatusCode)
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return errors.New("wss 握手超时")
		}
		return fmt.Errorf("wss 连接失败: %w", err)
	}
	if s.Stopped() {
		_ = conn.Close()
		return nil
	}
	s.connMu.Lock()
	s.conn = conn
	s.connMu.Unlock()
	s.mu.Lock()
	s.state.wsOpen = true
	s.mu.Unlock()

	// 心跳
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-ticker.C:
				s.writeMu.Lock()
				err := conn.WriteMessage(websocket.BinaryMessage, EncodeHBFrame())
				s.writeMu.Unlock()
				if err != nil {
					return
				}
			}
		}
	}()

	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			if s.Stopped() {
				break
			}
			var ce *websocket.CloseError
			if errors.As(err, &ce) {
				s.fail("wss 连接断开")
			} else {
				s.fail(fmt.Sprintf("wss 连接错误: %v", err))
			}
			break
		}
		if msgType == websocket.BinaryMessage {
			s.onFrame(data)
		}
		if s.Stopped() {
			break
		}
	}
	s.mu.Lock()
	s.state.wsOpen = false
	stopped := s.state.stopped
	status := s.state.status
	s.mu.Unlock()
	if !stopped && status == "live" {
		s.fail("wss 连接断开")
	}
	return nil
}

func (s *LightweightSession) onFrame(buf []byte) {
	if s.Stopped() {
		return
	}
	s.mu.Lock()
	s.state.frameCount++
	s.mu.Unlock()
	frame, messages := DecodeFrame(buf)
	if frame.PayloadType != "hb" {
		logID, needAck, internalExt := DecodeAckInfo(buf)
		if needAck {
			s.connMu.Lock()
			conn := s.conn
			s.connMu.Unlock()
			if conn != nil {
				s.writeMu.Lock()
				_ = conn.WriteMessage(websocket.BinaryMessage, EncodeAckFrame(logID, internalExt))
				s.writeMu.Unlock()
			}
		}
	}
	for _, m := range messages {
		s.mu.Lock()
		s.state.msgCount++
		s.mu.Unlock()
		if s.callbacks.OnMessage != nil {
			s.callbacks.OnMessage(m)
		}
		s.mu.Lock()
		shouldLive := false
		if s.state.status != "live" && !s.state.stopped {
			s.state.status = "live"
			s.state.errMsg = ""
			shouldLive = true
		}
		s.mu.Unlock()
		if shouldLive && s.callbacks.OnOpen != nil {
			s.callbacks.OnOpen()
		}
	}
}
