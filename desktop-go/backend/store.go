// 账号 / 房间列表持久化（data/accounts/{id}.json、data/rooms.json）
// 与 Node 版文件格式兼容，可共用同一份 data/ 目录。

package backend

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var loginKeys = []string{"sessionid", "sessionid_ss", "sid_tt", "sid_guard"}
var cookieAttrs = map[string]bool{
	"expires": true, "max-age": true, "path": true, "domain": true,
	"secure": true, "httponly": true, "samesite": true,
}

type CookiePair struct {
	Key   string
	Value string
}

// ParseCookieStr 解析 cookie 字符串，返回键值对（保持首次出现顺序）与最早过期时间（毫秒）。
func ParseCookieStr(raw string) ([]CookiePair, *int64) {
	values := map[string]string{}
	var order []string
	var earliest *int64
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		cookieLine := line
		if strings.HasPrefix(strings.ToLower(line), "set-cookie:") {
			cookieLine = strings.TrimSpace(line[11:])
		}
		for _, part := range strings.Split(cookieLine, ";") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			eq := strings.Index(trimmed, "=")
			if eq <= 0 {
				continue
			}
			key := strings.TrimSpace(trimmed[:eq])
			value := strings.TrimSpace(trimmed[eq+1:])
			if key == "" {
				continue
			}
			lower := strings.ToLower(key)
			if cookieAttrs[lower] {
				if lower == "max-age" {
					if secs, err := strconv.ParseInt(value, 10, 64); err == nil && secs >= 0 {
						ts := NowMs() + secs*1000
						if earliest == nil || ts < *earliest {
							v := ts
							earliest = &v
						}
					}
				}
				continue
			}
			if _, exists := values[key]; !exists {
				order = append(order, key)
			}
			values[key] = value
		}
	}
	pairs := make([]CookiePair, 0, len(order))
	for _, k := range order {
		pairs = append(pairs, CookiePair{Key: k, Value: values[k]})
	}
	return pairs, earliest
}

func CookieMap(raw string) map[string]string {
	pairs, _ := ParseCookieStr(raw)
	m := make(map[string]string, len(pairs))
	for _, p := range pairs {
		m[p.Key] = p.Value
	}
	return m
}

func CookieString(pairs []CookiePair) string {
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p.Key+"="+p.Value)
	}
	return strings.Join(parts, "; ")
}

type AccountStore struct {
	mu       sync.Mutex
	accounts map[string]Account
	order    []string
}

func LoadAccountStore() *AccountStore {
	store := &AccountStore{accounts: make(map[string]Account)}
	dir := AccountsDir()
	if entries, err := os.ReadDir(dir); err == nil {
		var files []string
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
				continue
			}
			files = append(files, filepath.Join(dir, e.Name()))
		}
		sort.Strings(files)
		for _, path := range files {
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var acc Account
			if err := json.Unmarshal(raw, &acc); err != nil {
				continue
			}
			if acc.ID != "" && acc.Name != "" {
				if _, exists := store.accounts[acc.ID]; !exists {
					store.order = append(store.order, acc.ID)
				}
				store.accounts[acc.ID] = acc
			}
		}
	}
	if len(store.accounts) == 0 {
		store.migrateLegacy()
	}
	if envCookie := strings.TrimSpace(os.Getenv("DYHUB_COOKIE")); envCookie != "" {
		id := store.DefaultAccountID()
		if id == "" {
			acc := store.Create("默认")
			id = acc.ID
		}
		store.SetCookie(id, envCookie, nil)
	}
	return store
}

func (s *AccountStore) migrateLegacy() {
	dir := DataDir()
	legacyCookie := filepath.Join(dir, "cookie.json")
	if _, err := os.Stat(legacyCookie); err == nil {
		if raw, err := os.ReadFile(legacyCookie); err == nil {
			var data map[string]any
			if json.Unmarshal(raw, &data) == nil {
				if cookie, _ := data["cookie"].(string); strings.TrimSpace(cookie) != "" {
					var expires *int64
					if v, ok := data["expiresAt"]; ok && v != nil {
						n := flexAnyToInt64(v)
						expires = &n
					}
					acc := s.Create("默认")
					s.SetCookie(acc.ID, cookie, expires)
				}
			}
		}
		_ = os.Rename(legacyCookie, legacyCookie+".bak")
	}
	legacyRoomDir := filepath.Join(dir, "room-cookies")
	if info, err := os.Stat(legacyRoomDir); err == nil && info.IsDir() {
		if entries, err := os.ReadDir(legacyRoomDir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
					continue
				}
				path := filepath.Join(legacyRoomDir, entry.Name())
				roomID := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
				if raw, err := os.ReadFile(path); err == nil {
					var data map[string]any
					if json.Unmarshal(raw, &data) == nil {
						if cookie, _ := data["cookie"].(string); strings.TrimSpace(cookie) != "" {
							var expires *int64
							if v, ok := data["expiresAt"]; ok && v != nil {
								n := flexAnyToInt64(v)
								expires = &n
							}
							acc := s.Create("房间 " + roomID)
							s.SetCookie(acc.ID, cookie, expires)
						}
					}
				}
			}
		}
		_ = os.Rename(legacyRoomDir, legacyRoomDir+".bak")
	}
}

func flexAnyToInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case string:
		s := strings.TrimSpace(x)
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(f)
		}
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		if f, err := x.Float64(); err == nil {
			return int64(f)
		}
	}
	return 0
}

func (s *AccountStore) saveOne(acc Account) {
	dir := AccountsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		Log("[dyhub] 创建账号目录失败: %v", err)
		return
	}
	raw, err := json.MarshalIndent(acc, "", "  ")
	if err != nil {
		Log("[dyhub] 序列化账号失败: %v", err)
		return
	}
	path := filepath.Join(dir, acc.ID+".json")
	tmp := filepath.Join(dir, acc.ID+".json.tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		Log("[dyhub] 保存账号 %s 失败: %v", acc.ID, err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		Log("[dyhub] 保存账号 %s 失败: %v", acc.ID, err)
	}
}

func (s *AccountStore) Create(name string) Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createLocked(name)
}

func (s *AccountStore) createLocked(name string) Account {
	id := "acc_" + strconv.FormatInt(NowMs(), 10) + "_" + GenSuffix()
	n := strings.TrimSpace(name)
	if n == "" {
		n = "未命名"
	}
	acc := Account{ID: id, Name: n, CreatedAt: NowMs()}
	s.saveOne(acc)
	s.order = append(s.order, id)
	s.accounts[id] = acc
	return acc
}

func (s *AccountStore) Get(id string) (Account, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[id]
	return acc, ok
}

func (s *AccountStore) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.accounts, id)
	out := s.order[:0]
	for _, x := range s.order {
		if x != id {
			out = append(out, x)
		}
	}
	s.order = out
	_ = os.Remove(filepath.Join(AccountsDir(), id+".json"))
}

func (s *AccountStore) List() []Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLocked()
}

func (s *AccountStore) listLocked() []Account {
	out := make([]Account, 0, len(s.order))
	for _, id := range s.order {
		if acc, ok := s.accounts[id]; ok {
			out = append(out, acc)
		}
	}
	return out
}

func (s *AccountStore) DefaultAccountID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.defaultAccountIDLocked()
}

func (s *AccountStore) defaultAccountIDLocked() string {
	list := s.listLocked()
	for _, acc := range list {
		if acc.Name == "默认" {
			return acc.ID
		}
	}
	if len(list) > 0 {
		return list[0].ID
	}
	return ""
}

func (s *AccountStore) SetCookie(id, cookie string, expiresAt *int64) {
	_, parsedExp := ParseCookieStr(cookie)
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[id]
	if !ok {
		return
	}
	acc.Cookie = cookie
	if expiresAt != nil {
		acc.CookieExpiresAt = flexFromPtr(expiresAt)
	} else if parsedExp != nil {
		acc.CookieExpiresAt = flexFromPtr(parsedExp)
	} else {
		acc.CookieExpiresAt = FlexInt64{}
	}
	s.accounts[id] = acc
	s.saveOne(acc)
}

func (s *AccountStore) ClearCookie(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.accounts[id]
	if !ok {
		return
	}
	acc.Cookie = ""
	acc.CookieExpiresAt = FlexInt64{}
	s.accounts[id] = acc
	s.saveOne(acc)
}

func (s *AccountStore) CookieStr(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if acc, ok := s.accounts[id]; ok {
		return acc.Cookie
	}
	return ""
}

func (s *AccountStore) Status(id string) AccountStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked(id)
}

func (s *AccountStore) statusLocked(id string) AccountStatus {
	acc, ok := s.accounts[id]
	if !ok {
		return AccountStatus{ID: id, Keys: []string{}}
	}
	parsed := CookieMap(acc.Cookie)
	hasLogin := false
	for _, k := range loginKeys {
		if _, ok := parsed[k]; ok {
			hasLogin = true
			break
		}
	}
	keys := make([]string, 0, len(parsed))
	for k := range parsed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return AccountStatus{
		ID:              acc.ID,
		Name:            acc.Name,
		HasCookie:       len(parsed) > 0,
		HasLogin:        hasLogin,
		Keys:            keys,
		CookieExpiresAt: acc.CookieExpiresAt.Ptr(),
		CreatedAt:       acc.CreatedAt,
	}
}

func (s *AccountStore) ListStatuses() []AccountStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.listLocked()
	out := make([]AccountStatus, 0, len(list))
	for _, a := range list {
		out = append(out, s.statusLocked(a.ID))
	}
	return out
}

func LoadRooms() []RoomRecord {
	raw, err := os.ReadFile(RoomsFile())
	if err != nil {
		return nil
	}
	var data struct {
		Rooms []RoomRecord `json:"rooms"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil
	}
	out := make([]RoomRecord, 0, len(data.Rooms))
	for _, r := range data.Rooms {
		if r.RoomID != "" {
			out = append(out, r)
		}
	}
	return out
}

func SaveRooms(rooms []RoomRecord) {
	path := RoomsFile()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	payload := map[string]any{"version": 1, "rooms": rooms}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		Log("[dyhub] 房间列表序列化失败: %v", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		_ = os.Rename(tmp, path)
	}
}

func LoadUiSettings() (UiSettings, bool) {
	var s UiSettings
	raw, err := os.ReadFile(UiSettingsFile())
	if err != nil {
		return s, false
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return UiSettings{}, false
	}
	return s, true
}

func SaveUiSettings(settings UiSettings) {
	path := UiSettingsFile()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	raw, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return
	}
	tmp := strings.TrimSuffix(path, ".json") + ".json.tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		_ = os.Rename(tmp, path)
	}
}

func LoadWindowSettings() (WindowSettings, bool) {
	var s WindowSettings
	raw, err := os.ReadFile(WindowSettingsFile())
	if err != nil {
		return s, false
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return WindowSettings{}, false
	}
	// 有限数值校验
	if !finite32(s.X) || !finite32(s.Y) || !finite32(s.Width) || !finite32(s.Height) || s.Width <= 1 || s.Height <= 1 {
		return WindowSettings{}, false
	}
	return s, true
}

func SaveWindowSettings(settings WindowSettings) {
	if !finite32(settings.X) || !finite32(settings.Y) || !finite32(settings.Width) || !finite32(settings.Height) {
		return
	}
	path := WindowSettingsFile()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	raw, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return
	}
	tmp := strings.TrimSuffix(path, ".json") + ".json.tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err == nil {
		_ = os.Rename(tmp, path)
	}
}

func finite32(f float32) bool {
	return !(f != f || f > 1e38 || f < -1e38)
}
