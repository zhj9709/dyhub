// 轻量 Chrome 启动器 + CDP (Chrome DevTools Protocol) WebSocket 客户端

package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const DefaultChromeUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type CdpEvent struct {
	Method    string
	Params    map[string]any
	SessionID string
}

type CdpClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
	nextID  atomic.Uint64

	mu      sync.Mutex
	pending map[uint64]chan cdpReply
	subs    map[uint64]*CdpSub
	nextSub atomic.Uint64
	closed  atomic.Bool
	closedC chan struct{}
}

type cdpReply struct {
	result map[string]any
	err    error
}

func CdpConnect(wsURL string) (*CdpClient, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.Dial(wsURL, http.Header{})
	if err != nil {
		return nil, fmt.Errorf("连接 CDP WebSocket 失败: %s: %w", wsURL, err)
	}
	c := &CdpClient{
		conn:    conn,
		pending: make(map[uint64]chan cdpReply),
		subs:    make(map[uint64]*CdpSub),
		closedC: make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

func (c *CdpClient) IsClosed() bool { return c.closed.Load() }

func (c *CdpClient) readLoop() {
	defer c.close()
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil {
			continue
		}
		if idRaw, ok := raw["id"]; ok {
			var id uint64
			if err := json.Unmarshal(idRaw, &id); err != nil {
				continue
			}
			c.mu.Lock()
			ch, ok := c.pending[id]
			if ok {
				delete(c.pending, id)
			}
			c.mu.Unlock()
			if !ok {
				continue
			}
			if errRaw, hasErr := raw["error"]; hasErr && string(errRaw) != "null" {
				var e struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(errRaw, &e)
				msg := e.Message
				if msg == "" {
					msg = "CDP error"
				}
				ch <- cdpReply{err: errors.New(msg)}
				continue
			}
			var result map[string]any
			if r, ok := raw["result"]; ok {
				_ = json.Unmarshal(r, &result)
			}
			if result == nil {
				result = map[string]any{}
			}
			ch <- cdpReply{result: result}
			continue
		}
		methodRaw, hasMethod := raw["method"]
		if !hasMethod {
			continue
		}
		var method string
		if err := json.Unmarshal(methodRaw, &method); err != nil || method == "" {
			continue
		}
		ev := CdpEvent{Method: method}
		if p, ok := raw["params"]; ok {
			_ = json.Unmarshal(p, &ev.Params)
		}
		if s, ok := raw["sessionId"]; ok {
			_ = json.Unmarshal(s, &ev.SessionID)
		}
		c.mu.Lock()
		var stale []uint64
		for id, sub := range c.subs {
			if !sub.push(ev) {
				stale = append(stale, id)
			}
		}
		for _, id := range stale {
			delete(c.subs, id)
		}
		c.mu.Unlock()
	}
}

func (c *CdpClient) close() {
	if !c.closed.CompareAndSwap(false, true) {
		return
	}
	close(c.closedC)
	_ = c.conn.Close()
	c.mu.Lock()
	subs := make([]*CdpSub, 0, len(c.subs))
	for id, s := range c.subs {
		subs = append(subs, s)
		delete(c.subs, id)
	}
	pend := make(map[uint64]chan cdpReply, len(c.pending))
	for id, ch := range c.pending {
		pend[id] = ch
		delete(c.pending, id)
	}
	c.mu.Unlock()
	for _, s := range subs {
		s.Close()
	}
	for _, ch := range pend {
		ch <- cdpReply{err: errors.New("CDP 连接已关闭")}
	}
}

func (c *CdpClient) Subscribe() *CdpSub {
	id := c.nextSub.Add(1)
	sub := newCdpSub()
	c.mu.Lock()
	if c.closed.Load() {
		c.mu.Unlock()
		sub.Close()
		return sub
	}
	c.subs[id] = sub
	c.mu.Unlock()
	return sub
}

func (c *CdpClient) unsubscribe(id uint64) {
	c.mu.Lock()
	delete(c.subs, id)
	c.mu.Unlock()
}

func (c *CdpClient) Send(method string, params any, sessionID string) (map[string]any, error) {
	if c.closed.Load() {
		return nil, errors.New("CDP 连接已关闭")
	}
	if params == nil {
		params = map[string]any{}
	}
	id := c.nextID.Add(1)
	payload := map[string]any{"id": id, "method": method, "params": params}
	if sessionID != "" {
		payload["sessionId"] = sessionID
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	replyCh := make(chan cdpReply, 1)
	c.mu.Lock()
	if c.closed.Load() {
		c.mu.Unlock()
		return nil, errors.New("CDP 连接已关闭")
	}
	c.pending[id] = replyCh
	c.mu.Unlock()
	c.writeMu.Lock()
	err = c.conn.WriteMessage(websocket.TextMessage, raw)
	c.writeMu.Unlock()
	if err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("CDP 写通道已关闭: %w", err)
	}
	select {
	case reply := <-replyCh:
		if reply.err != nil {
			return nil, reply.err
		}
		return reply.result, nil
	case <-c.closedC:
		select {
		case reply := <-replyCh:
			if reply.err != nil {
				return nil, reply.err
			}
			return reply.result, nil
		default:
		}
		return nil, errors.New("CDP 连接已关闭")
	}
}

// CdpSub 事件订阅（无界队列，按序投递）。
type CdpSub struct {
	id     uint64
	client *CdpClient
	mu     sync.Mutex
	queue  []CdpEvent
	notify chan struct{}
	out    chan CdpEvent
	done   chan struct{}
	once   sync.Once
}

func newCdpSub() *CdpSub {
	s := &CdpSub{
		notify: make(chan struct{}, 1),
		out:    make(chan CdpEvent),
		done:   make(chan struct{}),
	}
	go s.pump()
	return s
}

func (s *CdpSub) pump() {
	defer close(s.out)
	for {
		s.mu.Lock()
		if len(s.queue) > 0 {
			ev := s.queue[0]
			s.queue = s.queue[1:]
			if len(s.queue) == 0 {
				s.queue = nil
			}
			s.mu.Unlock()
			select {
			case s.out <- ev:
			case <-s.done:
				return
			}
			continue
		}
		s.mu.Unlock()
		select {
		case <-s.notify:
		case <-s.done:
			return
		}
	}
}

func (s *CdpSub) push(ev CdpEvent) bool {
	select {
	case <-s.done:
		return false
	default:
	}
	s.mu.Lock()
	s.queue = append(s.queue, ev)
	s.mu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
	return true
}

func (s *CdpSub) C() <-chan CdpEvent { return s.out }

func (s *CdpSub) Close() {
	s.once.Do(func() { close(s.done) })
}

// ChromeInstance 一个已启动的 Chrome 进程及其浏览器级 CDP 连接。
type ChromeInstance struct {
	PID        int
	Cdp        *CdpClient
	ProfileDir string
	cmd        *exec.Cmd
	exitCh     chan error
}

func (c *ChromeInstance) Kill() {
	killPIDTree(c.PID)
	select {
	case <-c.exitCh:
	case <-time.After(time.Second):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
	}
	cleanupProfileDir(c.ProfileDir)
}

func (c *ChromeInstance) KillSync() {
	killPIDTreeSync(c.PID)
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
}

func cleanupProfileDir(dir string) {
	if filepath.Base(filepath.Dir(dir)) == "opencode-chrome" {
		_ = os.RemoveAll(dir)
	}
}

func FindChrome() string {
	if envPath := os.Getenv("DYHUB_CHROME"); envPath != "" {
		if _, err := os.Stat(envPath); err == nil {
			return envPath
		}
	}
	var candidates []string
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		)
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			candidates = append(candidates, filepath.Join(local, `Google\Chrome\Application\chrome.exe`))
		}
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			candidates = append(candidates, filepath.Join(pf, `Microsoft\Edge\Application\msedge.exe`))
		}
		if pf := os.Getenv("ProgramFiles(x86)"); pf != "" {
			candidates = append(candidates, filepath.Join(pf, `Microsoft\Edge\Application\msedge.exe`))
		}
	} else {
		candidates = append(candidates,
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/usr/bin/google-chrome",
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
		)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

type LaunchOptions struct {
	Executable string
	Headless   bool
	UserAgent  string
	ProfileDir string
	ExtraArgs  []string
}

// LaunchChrome 启动 Chrome 并通过 DevToolsActivePort 建立浏览器级 CDP 连接。
func LaunchChrome(opts LaunchOptions) (*ChromeInstance, error) {
	if _, err := os.Stat(opts.Executable); err != nil {
		return nil, fmt.Errorf("未找到 Chrome 可执行文件: %s", opts.Executable)
	}
	profileDir := opts.ProfileDir
	if profileDir == "" {
		name := fmt.Sprintf("dyhub-chrome-%d-%s", os.Getpid(), GenSuffix())
		profileDir = filepath.Join(os.TempDir(), "opencode-chrome", name)
	}
	_ = os.MkdirAll(profileDir, 0o755)
	portFile := filepath.Join(profileDir, "DevToolsActivePort")
	_ = os.Remove(portFile)

	args := []string{
		"--remote-debugging-port=0",
		"--remote-allow-origins=*",
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-blink-features=AutomationControlled",
		"--autoplay-policy=no-user-gesture-required",
		"--disable-dev-shm-usage",
		"--mute-audio",
		"--window-size=1440,900",
	}
	if opts.Headless {
		args = append(args, "--headless=new")
	} else {
		args = append(args, "--no-sandbox")
	}
	if opts.UserAgent != "" {
		args = append(args, "--user-agent="+opts.UserAgent)
	}
	args = append(args, opts.ExtraArgs...)
	args = append(args, "about:blank")

	cmd := exec.Command(opts.Executable, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if opts.Headless {
		configureHidden(cmd, true)
	} else {
		configureHidden(cmd, false)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 Chrome 失败: %w", err)
	}
	pid := cmd.Process.Pid
	exitCh := make(chan error, 1)
	go func() { exitCh <- cmd.Wait() }()

	deadline := time.Now().Add(25 * time.Second)
	var wsURL string
	for time.Now().Before(deadline) {
		select {
		case err := <-exitCh:
			return nil, fmt.Errorf("Chrome 提前退出（%v）", err)
		default:
		}
		if raw, err := os.ReadFile(portFile); err == nil {
			lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
			var cleaned []string
			for _, l := range lines {
				if l = strings.TrimSpace(l); l != "" {
					cleaned = append(cleaned, l)
				}
			}
			if len(cleaned) >= 2 {
				wsURL = fmt.Sprintf("ws://127.0.0.1:%s%s", cleaned[0], cleaned[1])
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if wsURL == "" {
		killPIDTree(pid)
		_ = cmd.Process.Kill()
		return nil, errors.New("Chrome 启动超时（未生成 DevToolsActivePort）")
	}
	var lastErr error
	for i := 0; i < 20; i++ {
		cdp, err := CdpConnect(wsURL)
		if err == nil {
			return &ChromeInstance{PID: pid, Cdp: cdp, ProfileDir: profileDir, cmd: cmd, exitCh: exitCh}, nil
		}
		lastErr = err
		time.Sleep(200 * time.Millisecond)
	}
	killPIDTree(pid)
	_ = cmd.Process.Kill()
	if lastErr == nil {
		lastErr = errors.New("CDP 连接失败")
	}
	return nil, lastErr
}

// CookieParams 生成给 Chrome 的 cookie 参数（来自 "k=v; k=v" 字符串）。
func CookieParams(douyinCookie string) []map[string]any {
	var params []map[string]any
	for name, value := range CookieMap(douyinCookie) {
		if name == "" || value == "" {
			continue
		}
		params = append(params, map[string]any{
			"name": name, "value": value, "domain": ".douyin.com", "path": "/",
		})
	}
	return params
}

var _ = context.Background
