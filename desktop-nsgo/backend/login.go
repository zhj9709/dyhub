// 账号网页登录 —— 弹出真实 Chrome 窗口打开抖音，轮询 cookie 出现登录态即保存并关闭

package backend

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type LoginState struct {
	Status    string `json:"status"`
	Message   string `json:"message,omitempty"`
	UpdatedAt int64  `json:"updatedAt"`
}

func (l LoginState) IsActive() bool {
	return l.Status == "opening" || l.Status == "waiting"
}

type LoginManager struct {
	accounts   *AccountStore
	mu         sync.Mutex
	state      LoginState
	generation atomic.Uint64
	activePid  int
	cancelCh   chan struct{}
}

func NewLoginManager(accounts *AccountStore) *LoginManager {
	return &LoginManager{
		accounts: accounts,
		state:    LoginState{Status: "idle", UpdatedAt: NowMs()},
	}
}

func (m *LoginManager) setState(status, message string) {
	m.mu.Lock()
	m.state = LoginState{Status: status, Message: message, UpdatedAt: NowMs()}
	m.mu.Unlock()
}

func (m *LoginManager) GetState() LoginState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *LoginManager) Dismiss() {
	if !m.GetState().IsActive() {
		m.setState("idle", "")
	}
}

func (m *LoginManager) Cancel() {
	if m.GetState().IsActive() {
		m.setState("idle", "")
	}
	m.generation.Add(1)
	m.mu.Lock()
	ch := m.cancelCh
	m.cancelCh = nil
	pid := m.activePid
	m.activePid = 0
	m.mu.Unlock()
	if ch != nil {
		close(ch)
	}
	if pid != 0 {
		killPIDTree(pid)
	}
}

// Start 打开登录窗口，窗口出现后返回；之后后台轮询登录状态。
func (m *LoginManager) Start(accountID string) LoginState {
	m.Cancel()
	gid := m.generation.Add(1)
	m.setState("opening", "正在打开抖音登录窗口…")
	exe := FindChrome()
	if exe == "" {
		m.setState("error", "未找到 Chrome，可通过 DYHUB_CHROME 指定路径")
		return m.GetState()
	}
	chrome, err := LaunchChrome(LaunchOptions{
		Executable: exe,
		Headless:   false,
		UserAgent:  DefaultChromeUA,
		ProfileDir: LoginProfileDir(),
		ExtraArgs:  []string{"--window-size=1200,860"},
	})
	if err != nil {
		m.setState("error", "打开登录窗口失败："+err.Error())
		return m.GetState()
	}
	if gid != m.generation.Load() {
		chrome.Kill()
		return m.GetState()
	}
	cdp := chrome.Cdp
	pid := chrome.PID
	ch := make(chan struct{})
	m.mu.Lock()
	m.activePid = pid
	m.cancelCh = ch
	m.mu.Unlock()

	// 清空资料目录里上次的登录态，确保总是重新登录（可切换账号）
	if _, err := cdp.Send("Storage.clearCookies", map[string]any{}, ""); err != nil {
		chrome.Kill()
		m.mu.Lock()
		if m.activePid == pid {
			m.activePid = 0
		}
		m.mu.Unlock()
		m.setState("error", "清空登录态失败："+err.Error())
		return m.GetState()
	}
	// 记录初始空白页并关闭，只留抖音登录页
	var oldTargets []string
	if v, err := cdp.Send("Target.getTargets", map[string]any{}, ""); err == nil {
		if arr, ok := v["targetInfos"].([]any); ok {
			for _, t := range arr {
				if tm, ok := t.(map[string]any); ok {
					if typ, _ := tm["type"].(string); typ == "page" {
						if id, _ := tm["targetId"].(string); id != "" {
							oldTargets = append(oldTargets, id)
						}
					}
				}
			}
		}
	}
	targetRes, err := cdp.Send("Target.createTarget", map[string]any{"url": "https://www.douyin.com/"}, "")
	if err != nil {
		chrome.Kill()
		m.mu.Lock()
		if m.activePid == pid {
			m.activePid = 0
		}
		m.mu.Unlock()
		m.setState("error", "打开登录窗口失败："+err.Error())
		return m.GetState()
	}
	targetID, _ := targetRes["targetId"].(string)
	if targetID != "" {
		_, _ = cdp.Send("Target.activateTarget", map[string]any{"targetId": targetID}, "")
	}
	for _, old := range oldTargets {
		if old != targetID {
			_, _ = cdp.Send("Target.closeTarget", map[string]any{"targetId": old}, "")
		}
	}
	if gid != m.generation.Load() {
		chrome.Kill()
		m.mu.Lock()
		if m.activePid == pid {
			m.activePid = 0
		}
		m.mu.Unlock()
		return m.GetState()
	}
	m.setState("waiting", "请在弹出的窗口中登录抖音（扫码 / 验证码均可），完成后窗口会自动关闭")
	go m.pollLogin(chrome, pid, cdp, ch, gid, accountID)
	return m.GetState()
}

func (m *LoginManager) pollLogin(chrome *ChromeInstance, chromePid int, cdp *CdpClient, cancelCh <-chan struct{}, gid uint64, accountID string) {
	deadline := time.Now().Add(10 * time.Minute)
	loginCookies := []string{"sessionid_ss", "sessionid"}
	finalStatus, finalMsg := "", ""
	hasFinal := false
	for {
		if gid != m.generation.Load() {
			break
		}
		select {
		case <-cancelCh:
			goto done
		case <-time.After(1500 * time.Millisecond):
		}
		if gid != m.generation.Load() {
			break
		}
		if cdp.IsClosed() {
			if gid == m.generation.Load() && m.GetState().IsActive() {
				finalStatus, finalMsg, hasFinal = "idle", "登录窗口已关闭", true
			}
			break
		}
		res, err := cdp.Send("Storage.getCookies", map[string]any{}, "")
		if err != nil {
			continue
		}
		rawCookies, _ := res["cookies"].([]any)
		type ck struct {
			name    string
			value   string
			expires float64
		}
		var parsed []ck
		for _, rc := range rawCookies {
			c, ok := rc.(map[string]any)
			if !ok {
				continue
			}
			domain, _ := c["domain"].(string)
			if !strings.Contains(domain, "douyin") {
				continue
			}
			name, _ := c["name"].(string)
			value, _ := c["value"].(string)
			exp, _ := c["expires"].(float64)
			parsed = append(parsed, ck{name, value, exp})
		}
		hasLogin := false
		for _, c := range parsed {
			if c.name == "" || c.value == "" {
				continue
			}
			for _, lk := range loginCookies {
				if c.name == lk {
					hasLogin = true
					break
				}
			}
			if hasLogin {
				break
			}
		}
		if hasLogin {
			var parts []string
			for _, c := range parsed {
				if c.name != "" {
					parts = append(parts, c.name+"="+c.value)
				}
			}
			var minExp *int64
			for _, c := range parsed {
				isLogin := false
				for _, lk := range loginCookies {
					if c.name == lk {
						isLogin = true
						break
					}
				}
				if isLogin && c.expires > 0 {
					v := int64(c.expires * 1000.0)
					if minExp == nil || v < *minExp {
						minExp = &v
					}
				}
			}
			m.accounts.SetCookie(accountID, strings.Join(parts, "; "), minExp)
			finalStatus, finalMsg, hasFinal = "success", "登录成功，cookie 已保存", true
			break
		}
		if !time.Now().Before(deadline) {
			finalStatus, finalMsg, hasFinal = "expired", "等待登录超时，请重新打开登录窗口", true
			break
		}
	}
done:
	shouldUpdate := gid == m.generation.Load()
	if hasFinal && shouldUpdate {
		m.setState(finalStatus, finalMsg)
	}
	chrome.Kill()
	m.mu.Lock()
	if m.activePid == chromePid {
		m.activePid = 0
	}
	m.mu.Unlock()
	_ = fmt.Sprintf
}
