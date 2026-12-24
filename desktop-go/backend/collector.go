// 采集会话管理（房间生命周期 / 账号绑定 / 房间列表持久化）

package backend

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type RoomActionError struct {
	Message    string
	StatusCode int
}

func (e *RoomActionError) Error() string { return e.Message }

func newRoomError(msg string, code int) *RoomActionError {
	return &RoomActionError{Message: msg, StatusCode: code}
}

type sessionKind int

const (
	kindBrowser sessionKind = iota
	kindLight
)

type SessionHandle struct {
	kind      sessionKind
	browser   *LiveSession
	light     *LightweightSession
	roomID    string
	startedAt int64
}

func (s *SessionHandle) isLightweight() bool { return s.kind == kindLight }

func (s *SessionHandle) status() string {
	if s.kind == kindLight {
		return s.light.Status()
	}
	return s.browser.Status()
}

func (s *SessionHandle) stats() RoomStats {
	if s.kind == kindLight {
		return s.light.Stats()
	}
	return s.browser.Stats()
}

func (s *SessionHandle) meta() *RoomMeta {
	if s.kind == kindLight {
		return s.light.Meta()
	}
	return s.browser.Meta()
}

func (s *SessionHandle) streamURL() (string, bool) {
	if s.kind == kindLight {
		return "", false
	}
	u := s.browser.StreamURL()
	return u, u != ""
}

func (s *SessionHandle) start() {
	if s.kind == kindLight {
		s.light.Start()
	}
}

func (s *SessionHandle) waitForLive(timeoutMs int64) bool {
	if s.kind == kindLight {
		return s.light.WaitForLive(timeoutMs)
	}
	return s.browser.WaitForLive(timeoutMs)
}

func (s *SessionHandle) stop() {
	if s.kind == kindLight {
		s.light.Stop()
	} else {
		s.browser.Stop()
	}
}

func (s *SessionHandle) sendChat(text string) error {
	if s.kind == kindLight {
		return errors.New("当前采集内核不支持发送弹幕（需浏览器内核）")
	}
	return s.browser.SendChat(text)
}

func (s *SessionHandle) screenshot() ([]byte, error) {
	if s.kind == kindLight {
		return nil, errors.New("当前采集内核不支持截图（需浏览器内核）")
	}
	return s.browser.Screenshot()
}

type SavedRoom struct {
	Meta       *RoomMeta
	MsgCount   uint64
	StoppedAt  int64
	AccountID  string
	HasAccount bool
}

type collectorState struct {
	sessions      map[string]*SessionHandle
	errors        map[string]string
	metas         map[string]*RoomMeta
	saved         map[string]*SavedRoom
	progress      map[string]ConnectProgress
	roomAccounts  map[string]string
	lastStatus    map[string]string
	connectTokens map[string]uint64
}

type Collector struct {
	accounts *AccountStore
	browser  *BrowserManager
	bus      *EventBus
	kernel   string

	dedupeMu sync.Mutex
	dedupe   *Deduplicator

	mu               sync.Mutex
	state            collectorState
	roomLocksMu      sync.Mutex
	roomLocks        map[string]*sync.Mutex
	nextConnectToken atomic.Uint64
}

func NewCollector(accounts *AccountStore, browser *BrowserManager, bus *EventBus, kernel string) *Collector {
	c := &Collector{
		accounts: accounts,
		browser:  browser,
		bus:      bus,
		kernel:   kernel,
		dedupe:   NewDeduplicator(200_000),
		state: collectorState{
			sessions:      map[string]*SessionHandle{},
			errors:        map[string]string{},
			metas:         map[string]*RoomMeta{},
			saved:         map[string]*SavedRoom{},
			progress:      map[string]ConnectProgress{},
			roomAccounts:  map[string]string{},
			lastStatus:    map[string]string{},
			connectTokens: map[string]uint64{},
		},
		roomLocks:        map[string]*sync.Mutex{},
		nextConnectToken: atomic.Uint64{},
	}
	c.restoreRooms()
	return c
}

func (c *Collector) restoreRooms() {
	records := LoadRooms()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rec := range records {
		roomID := rec.RoomID
		if _, ok := c.state.sessions[roomID]; ok {
			continue
		}
		if _, ok := c.state.saved[roomID]; ok {
			continue
		}
		accountID := ""
		if rec.AccountID != "" {
			if _, ok := c.accounts.Get(rec.AccountID); ok {
				accountID = rec.AccountID
			}
		}
		stoppedAt := rec.UpdatedAt
		if stoppedAt <= 0 {
			stoppedAt = NowMs()
		}
		c.state.saved[roomID] = &SavedRoom{
			Meta:       rec.Meta,
			MsgCount:   0,
			StoppedAt:  stoppedAt,
			AccountID:  accountID,
			HasAccount: accountID != "",
		}
		if rec.Meta != nil {
			c.state.metas[roomID] = rec.Meta
		}
		if accountID != "" {
			c.state.roomAccounts[roomID] = accountID
		}
	}
}

func (c *Collector) persistRooms() {
	c.mu.Lock()
	now := NowMs()
	var records []RoomRecord
	for roomID := range c.state.sessions {
		meta := c.state.metas[roomID]
		records = append(records, RoomRecord{
			RoomID:    roomID,
			AccountID: c.state.roomAccounts[roomID],
			Meta:      meta,
			UpdatedAt: now,
		})
	}
	for roomID, saved := range c.state.saved {
		accountID := c.state.roomAccounts[roomID]
		if accountID == "" {
			accountID = saved.AccountID
		}
		records = append(records, RoomRecord{
			RoomID:    roomID,
			AccountID: accountID,
			Meta:      saved.Meta,
			UpdatedAt: saved.StoppedAt,
		})
	}
	c.mu.Unlock()
	SaveRooms(records)
}

func (c *Collector) fireStatusChange(roomID, status, errMsg string) {
	c.mu.Lock()
	prev := c.state.lastStatus[roomID]
	changed := prev != status
	if changed {
		c.state.lastStatus[roomID] = status
	}
	c.mu.Unlock()
	if changed {
		c.bus.Publish(MakeRoomStatusEvent(roomID, status, errMsg))
	}
}

func (c *Collector) PollStatuses() {
	c.mu.Lock()
	type item struct {
		roomID string
		status string
		errMsg string
	}
	var list []item
	for roomID, s := range c.state.sessions {
		list = append(list, item{roomID, s.status(), c.state.errors[roomID]})
	}
	c.mu.Unlock()
	for _, it := range list {
		c.fireStatusChange(it.roomID, it.status, it.errMsg)
	}
}

func (c *Collector) roomLock(roomID string) *sync.Mutex {
	c.roomLocksMu.Lock()
	defer c.roomLocksMu.Unlock()
	l, ok := c.roomLocks[roomID]
	if !ok {
		l = &sync.Mutex{}
		c.roomLocks[roomID] = l
	}
	return l
}

// Connect 连接房间（账号优先级：显式指定 > 该房间既有绑定 > 默认账号）。
func (c *Collector) Connect(roomID string, explicitAccount *string) (RoomInfo, *RoomActionError) {
	c.mu.Lock()
	bound, hasBound := c.state.roomAccounts[roomID]
	if !hasBound {
		if saved, ok := c.state.saved[roomID]; ok && saved.AccountID != "" {
			bound, hasBound = saved.AccountID, true
		}
	}
	c.mu.Unlock()
	if hasBound {
		if _, ok := c.accounts.Get(bound); !ok {
			hasBound = false
		}
	}
	accountID := ""
	if explicitAccount != nil {
		accountID = *explicitAccount
	} else if hasBound {
		accountID = bound
	} else {
		accountID = c.accounts.DefaultAccountID()
	}
	if accountID == "" {
		return RoomInfo{}, newRoomError("没有可用的账号，请先在控制台创建", 400)
	}

	lock := c.roomLock(roomID)
	lock.Lock()
	defer lock.Unlock()

	c.mu.Lock()
	existingAccount, hasExisting := c.state.roomAccounts[roomID]
	c.mu.Unlock()
	if hasExisting && existingAccount != accountID {
		c.mu.Lock()
		active := false
		if s, ok := c.state.sessions[roomID]; ok {
			st := s.status()
			active = st != "closed" && st != "error"
		}
		if active {
			c.mu.Unlock()
			return RoomInfo{}, newRoomError(fmt.Sprintf("房间 %s 已被账号 %s 占用", roomID, existingAccount), 409)
		}
		delete(c.state.roomAccounts, roomID)
		c.mu.Unlock()
	}

	c.mu.Lock()
	activeSame := false
	if s, ok := c.state.sessions[roomID]; ok {
		st := s.status()
		acc, hasAcc := c.state.roomAccounts[roomID]
		activeSame = st != "closed" && st != "error" && hasAcc && acc == accountID
	}
	c.mu.Unlock()
	if activeSame {
		if info, ok := c.GetRoomInfo(roomID); ok {
			return info, nil
		}
		return RoomInfo{}, newRoomError("房间未连接", 404)
	}

	token := c.nextConnectToken.Add(1)
	c.mu.Lock()
	c.state.connectTokens[roomID] = token
	c.state.roomAccounts[roomID] = accountID
	c.mu.Unlock()

	result, rerr := c.doConnect(roomID, accountID, token)
	c.mu.Lock()
	if c.state.connectTokens[roomID] == token {
		delete(c.state.connectTokens, roomID)
	}
	c.mu.Unlock()
	return result, rerr
}

func (c *Collector) connectIsCurrent(roomID string, token uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.state.connectTokens[roomID]
	return ok && t == token
}

func (c *Collector) doConnect(roomID, accountID string, token uint64) (RoomInfo, *RoomActionError) {
	c.mu.Lock()
	stale := c.state.sessions[roomID]
	if stale != nil {
		st := stale.status()
		if st != "closed" && st != "error" {
			c.mu.Unlock()
			if info, ok := c.GetRoomInfo(roomID); ok {
				return info, nil
			}
			return RoomInfo{}, newRoomError("房间未连接", 404)
		}
		delete(c.state.sessions, roomID)
	}
	c.mu.Unlock()
	if stale != nil {
		stale.stop()
		c.mu.Lock()
		delete(c.state.errors, roomID)
		delete(c.state.progress, roomID)
		c.mu.Unlock()
	}

	if !c.connectIsCurrent(roomID, token) {
		return RoomInfo{}, newRoomError("连接已取消", 409)
	}

	c.mu.Lock()
	if saved, ok := c.state.saved[roomID]; ok && saved.Meta != nil {
		if _, has := c.state.metas[roomID]; !has || c.state.metas[roomID] == nil {
			c.state.metas[roomID] = saved.Meta
		}
	}
	delete(c.state.errors, roomID)
	c.state.progress[roomID] = ConnectProgress{Step: "launching", TS: NowMs()}
	c.mu.Unlock()
	c.fireStatusChange(roomID, "connecting", "")

	cookie := c.accounts.CookieStr(accountID)
	cookieOpt := ""
	if strings.TrimSpace(cookie) != "" {
		cookieOpt = cookie
	}

	onMessage := func(msg RawProtoMessage) {
		ev := Normalize(&msg, roomID)
		if ev == nil {
			return
		}
		c.dedupeMu.Lock()
		dup := c.dedupe.IsDuplicate(ev.ID)
		c.dedupeMu.Unlock()
		if !dup {
			c.bus.Publish(ev)
		}
	}
	onOpen := func() {
		c.mu.Lock()
		delete(c.state.errors, roomID)
		c.mu.Unlock()
	}
	onError := func(msg string) {
		c.mu.Lock()
		c.state.errors[roomID] = msg
		c.mu.Unlock()
	}
	callbacks := LiveCallbacks{OnMessage: onMessage, OnOpen: onOpen, OnError: onError}

	useLightweight := c.kernel == "lightweight"
	if c.kernel == "auto" {
		// auto：游客账号走轻量直连，登录账号走浏览器内核
		useLightweight = !c.accounts.Status(accountID).HasLogin
	}
	var session *SessionHandle
	if useLightweight {
		light := NewLightweightSession(roomID, cookieOpt, callbacks)
		session = &SessionHandle{kind: kindLight, light: light, roomID: roomID, startedAt: light.StartedAt}
	} else {
		url := "https://live.douyin.com/" + roomID
		page, err := c.browser.OpenRoom(url, cookieOpt, true)
		if err != nil {
			if !c.connectIsCurrent(roomID, token) {
				return RoomInfo{}, newRoomError("连接已取消", 409)
			}
			msg := err.Error()
			c.mu.Lock()
			c.state.errors[roomID] = msg
			detail := msg
			c.state.progress[roomID] = ConnectProgress{Step: "error", Detail: &detail, TS: NowMs()}
			delete(c.state.roomAccounts, roomID)
			c.mu.Unlock()
			c.fireStatusChange(roomID, "error", msg)
			return RoomInfo{}, newRoomError(fmt.Sprintf("连接失败: %s", msg), 500)
		}
		if !c.connectIsCurrent(roomID, token) {
			page.Close()
			return RoomInfo{}, newRoomError("连接已取消", 409)
		}
		c.mu.Lock()
		if p, ok := c.state.progress[roomID]; ok {
			detail := "页面已打开，等待弹幕通道"
			p.Detail = &detail
			p.TS = NowMs()
			c.state.progress[roomID] = p
		}
		c.mu.Unlock()
		live := NewLiveSession(roomID, page, callbacks)
		session = &SessionHandle{kind: kindBrowser, browser: live, roomID: roomID, startedAt: live.StartedAt}
	}

	installed := false
	c.mu.Lock()
	if c.state.connectTokens[roomID] == token {
		if saved, ok := c.state.saved[roomID]; ok {
			delete(c.state.saved, roomID)
			if _, has := c.state.metas[roomID]; (!has || c.state.metas[roomID] == nil) && saved.Meta != nil {
				c.state.metas[roomID] = saved.Meta
			}
		}
		c.state.sessions[roomID] = session
		c.state.progress[roomID] = ConnectProgress{Step: "listening", TS: NowMs()}
		installed = true
	}
	c.mu.Unlock()
	if !installed {
		session.stop()
		return RoomInfo{}, newRoomError("连接已取消", 409)
	}
	session.start()
	c.persistRooms()
	c.fireStatusChange(roomID, "connecting", "")

	go func() {
		ok := session.waitForLive(30_000)
		c.mu.Lock()
		alive := c.state.sessions[roomID] == session
		c.mu.Unlock()
		if !alive {
			return
		}
		if !ok && session.status() != "live" {
			status := session.status()
			c.mu.Lock()
			msg, hasErr := c.state.errors[roomID]
			if !hasErr || msg == "" {
				if status == "closed" {
					msg = "直播间已结束或未开播"
				} else if status == "error" {
					msg = "连接失败"
				} else {
					msg = "wss 连接未在超时内建立（直播间可能未开播或已被风控）"
				}
			}
			c.state.errors[roomID] = msg
			detail := msg
			c.state.progress[roomID] = ConnectProgress{Step: "error", Detail: &detail, TS: NowMs()}
			c.mu.Unlock()
			c.fireStatusChange(roomID, status, msg)
			go c.ensureMetaLoop(roomID, session)
			return
		}
		c.mu.Lock()
		c.state.progress[roomID] = ConnectProgress{Step: "live", TS: NowMs()}
		c.mu.Unlock()
		c.fireStatusChange(roomID, "live", "")
		go c.ensureMetaLoop(roomID, session)
	}()

	if info, ok := c.GetRoomInfo(roomID); ok {
		return info, nil
	}
	return RoomInfo{}, newRoomError("房间未连接", 404)
}

func (c *Collector) ensureMetaLoop(roomID string, session *SessionHandle) {
	for attempt := 0; attempt < 6; attempt++ {
		c.mu.Lock()
		present := c.state.sessions[roomID] == session
		c.mu.Unlock()
		if !present {
			return
		}
		if meta := session.meta(); meta != nil {
			c.mu.Lock()
			c.state.metas[roomID] = meta
			c.mu.Unlock()
			c.persistRooms()
			return
		}
		if meta := FetchRoomMeta(roomID); meta != nil {
			c.mu.Lock()
			present := c.state.sessions[roomID] == session
			if present {
				c.state.metas[roomID] = meta
			}
			c.mu.Unlock()
			if present {
				c.persistRooms()
			}
			return
		}
		if attempt < 5 {
			time.Sleep(30 * time.Second)
		}
	}
}

func (c *Collector) liveSession(roomID string) (*SessionHandle, *RoomActionError) {
	c.mu.Lock()
	s := c.state.sessions[roomID]
	c.mu.Unlock()
	if s == nil {
		return nil, newRoomError("房间未连接", 404)
	}
	if s.status() != "live" {
		return nil, newRoomError("房间弹幕通道未建立", 409)
	}
	return s, nil
}

func (c *Collector) SendChat(roomID, text string) *RoomActionError {
	s, rerr := c.liveSession(roomID)
	if rerr != nil {
		return rerr
	}
	if s.isLightweight() {
		return newRoomError("当前采集内核不支持发送弹幕（需浏览器内核）", 501)
	}
	if err := s.sendChat(text); err != nil {
		return newRoomError(err.Error(), 500)
	}
	return nil
}

func (c *Collector) GetStreamURL(roomID string) (string, bool, *RoomActionError) {
	s, rerr := c.liveSession(roomID)
	if rerr != nil {
		return "", false, rerr
	}
	if s.isLightweight() {
		return "", false, newRoomError("当前采集内核不支持获取直播流（需浏览器内核）", 501)
	}
	url, ok := s.streamURL()
	return url, ok, nil
}

func (c *Collector) Screenshot(roomID string) ([]byte, *RoomActionError) {
	s, rerr := c.liveSession(roomID)
	if rerr != nil {
		return nil, rerr
	}
	if s.isLightweight() {
		return nil, newRoomError("当前采集内核不支持截图（需浏览器内核）", 501)
	}
	data, err := s.screenshot()
	if err != nil {
		return nil, newRoomError("截图失败: "+err.Error(), 500)
	}
	return data, nil
}

// Disconnect 停止采集但保留房间记录与主播信息。
func (c *Collector) Disconnect(roomID string) {
	c.mu.Lock()
	delete(c.state.connectTokens, roomID)
	session := c.state.sessions[roomID]
	c.mu.Unlock()
	if session != nil {
		msgCount := session.stats().MsgCount
		session.stop()
		c.mu.Lock()
		delete(c.state.sessions, roomID)
		accountID, hasAcc := c.state.roomAccounts[roomID]
		meta := c.state.metas[roomID]
		c.state.saved[roomID] = &SavedRoom{Meta: meta, MsgCount: msgCount, StoppedAt: NowMs(), AccountID: accountID, HasAccount: hasAcc}
		c.mu.Unlock()
		c.fireStatusChange(roomID, "stopped", "")
	}
	c.mu.Lock()
	delete(c.state.errors, roomID)
	delete(c.state.progress, roomID)
	delete(c.state.roomAccounts, roomID)
	c.mu.Unlock()
	c.persistRooms()
}

// RemoveRoom 彻底删除房间（含已停止保留记录）。
func (c *Collector) RemoveRoom(roomID string) {
	c.mu.Lock()
	delete(c.state.connectTokens, roomID)
	session := c.state.sessions[roomID]
	c.mu.Unlock()
	if session != nil {
		session.stop()
		c.mu.Lock()
		delete(c.state.sessions, roomID)
		c.mu.Unlock()
		c.fireStatusChange(roomID, "stopped", "")
	}
	c.mu.Lock()
	delete(c.state.saved, roomID)
	delete(c.state.errors, roomID)
	delete(c.state.metas, roomID)
	delete(c.state.progress, roomID)
	delete(c.state.roomAccounts, roomID)
	delete(c.state.lastStatus, roomID)
	c.mu.Unlock()
	c.persistRooms()
}

func (c *Collector) GetRooms() []RoomInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := map[string]struct{}{}
	for id := range c.state.sessions {
		ids[id] = struct{}{}
	}
	for id := range c.state.saved {
		ids[id] = struct{}{}
	}
	for id := range c.state.progress {
		ids[id] = struct{}{}
	}
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	out := make([]RoomInfo, 0, len(keys))
	for _, id := range keys {
		if info := c.roomInfoLocked(id); info != nil {
			out = append(out, *info)
		}
	}
	return out
}

func (c *Collector) roomInfoLocked(roomID string) *RoomInfo {
	st := &c.state
	if s, ok := st.sessions[roomID]; ok {
		var errPtr *string
		if e, ok := st.errors[roomID]; ok {
			v := e
			errPtr = &v
		}
		var progress *ConnectProgress
		if p, ok := st.progress[roomID]; ok {
			v := p
			progress = &v
		}
		return &RoomInfo{
			RoomID:    roomID,
			Status:    s.status(),
			StartedAt: s.startedAt,
			Stats:     s.stats(),
			Error:     errPtr,
			Meta:      st.metas[roomID],
			Progress:  progress,
			AccountID: st.roomAccounts[roomID],
		}
	}
	saved := st.saved[roomID]
	if progress, ok := st.progress[roomID]; ok {
		failed := progress.Step == "error"
		status := "connecting"
		if failed {
			status = "error"
		} else if progress.Step == "live" {
			status = "live"
		}
		var meta *RoomMeta
		if m := st.metas[roomID]; m != nil {
			meta = m
		} else if saved != nil {
			meta = saved.Meta
		}
		var errPtr *string
		if failed {
			if progress.Detail != nil {
				v := *progress.Detail
				errPtr = &v
			} else if e, ok := st.errors[roomID]; ok {
				v := e
				errPtr = &v
			}
		} else if e, ok := st.errors[roomID]; ok {
			v := e
			errPtr = &v
		}
		var msgCount uint64
		if saved != nil {
			msgCount = saved.MsgCount
		}
		accountID, hasAcc := st.roomAccounts[roomID]
		if !hasAcc && saved != nil {
			accountID = saved.AccountID
		}
		prog := progress
		return &RoomInfo{
			RoomID:    roomID,
			Status:    status,
			StartedAt: progress.TS,
			Stats:     RoomStats{MsgCount: msgCount},
			Error:     errPtr,
			Meta:      meta,
			Progress:  &prog,
			AccountID: accountID,
		}
	}
	if saved != nil {
		accountID := saved.AccountID
		if a, ok := st.roomAccounts[roomID]; ok {
			accountID = a
		}
		return &RoomInfo{
			RoomID:    roomID,
			Status:    "stopped",
			StartedAt: saved.StoppedAt,
			Stats:     RoomStats{MsgCount: saved.MsgCount},
			Meta:      saved.Meta,
			AccountID: accountID,
		}
	}
	return nil
}

func (c *Collector) GetRoomInfo(roomID string) (RoomInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	info := c.roomInfoLocked(roomID)
	if info == nil {
		return RoomInfo{}, false
	}
	return *info, true
}

func (c *Collector) AutoConnectForSubscriber(roomID string) {
	if info, ok := c.GetRoomInfo(roomID); ok && info.Status != "stopped" {
		return
	}
	go func() {
		_, _ = c.Connect(roomID, nil)
	}()
}

func (c *Collector) DisconnectAll() {
	c.mu.Lock()
	ids := make([]string, 0, len(c.state.sessions))
	for id := range c.state.sessions {
		ids = append(ids, id)
	}
	c.mu.Unlock()
	for _, id := range ids {
		c.Disconnect(id)
	}
}

func (c *Collector) CloseBrowser() {
	c.browser.Close()
}

// StatsRooms 供 /api/stats 使用：房间状态摘要。
func (c *Collector) StatsRooms() []map[string]any {
	rooms := c.GetRooms()
	out := make([]map[string]any, 0, len(rooms))
	for _, r := range rooms {
		item := map[string]any{
			"roomId":   r.RoomID,
			"status":   r.Status,
			"msgCount": r.Stats.MsgCount,
		}
		if r.Meta != nil {
			item["meta"] = r.Meta
		}
		if r.AccountID != "" {
			item["accountId"] = r.AccountID
		}
		out = append(out, item)
	}
	return out
}
