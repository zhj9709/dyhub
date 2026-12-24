package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultRawLimit     = 10_000
	defaultVisibleLimit = 800
	maxRawLimit         = 200_000
	maxVisibleLimit     = 20_000
)

type FeedItem struct {
	Ev   *backend.DanmakuEvent
	Mark int // 0 无，1 匹配，2 当前匹配
}

type TestLine struct {
	ID     string
	System bool
	Time   string
	Text   string
	Kind   string
	Ev     *backend.DanmakuEvent
}

type App struct {
	rt    *backend.Runtime
	scope *core.Scope
	cx    *core.Scope // root view scope，用于剪贴板等

	// 后端快照
	snap      *core.Signal[*backend.AppSnapshot]
	eventRate *core.Signal[string]
	toastKind *core.Signal[string]
	toastText *core.Signal[string]
	activeTab *core.Signal[int]

	// 筛选状态
	typeChecked      [8]*core.Signal[bool]
	includeHidden    *core.Signal[bool]
	minPay           *core.Signal[string]
	minFans          *core.Signal[string]
	minDiamond       *core.Signal[string]
	rawLimitText     *core.Signal[string]
	visibleLimitText *core.Signal[string]
	rawLimit         int
	visibleLimit     int
	hoveredThresh    *core.Signal[int]
	roomFilter       *core.Signal[string]

	// 侧栏输入
	roomInput         *core.Signal[string]
	accountNameInput  *core.Signal[string]
	creatingAccount   *core.Signal[bool]
	cookieInput       *core.Signal[string]
	cookieTarget      *core.Signal[string]
	connectAccount    *core.Signal[string]
	accountPickerOpen *core.Signal[bool]
	roomPickerOpen    *core.Signal[bool]
	loginAccountID    *core.Signal[string]

	// 事件流缓冲
	events      []*backend.DanmakuEvent
	evHead      int
	visible     []*backend.DanmakuEvent
	feedItems   []FeedItem
	feedRev     *core.Signal[int]
	unread      *core.Signal[int]
	atEndSig    *core.Signal[bool]
	atEnd       bool
	feedListRef core.Ref

	// 查找
	findOpen    *core.Signal[bool]
	findQuery   *core.Signal[string]
	findCurrent *core.Signal[int]
	findCount   *core.Signal[int]
	findMatches []int

	// 连接进度浮层
	connRoom      *core.Signal[string]
	connDone      *core.Signal[int] // 0 连接中，1 成功，2 失败
	connMsg       *core.Signal[string]
	connStarted   time.Time
	connStartedMs int64
	connDismissAt time.Time
	tick          *core.Signal[int]

	// 事件速率
	lastPublished uint64
	lastRateAt    time.Time
	eventRateVal  float64

	// 对接演示
	testChannelWS *core.Signal[bool]
	testTypes     *core.Signal[string]
	testRoom      *core.Signal[string]
	testRunning   *core.Signal[bool]
	testStatus    *core.Signal[string]
	testDot       *core.Signal[string]
	testLines     []TestLine
	testLinesRev  *core.Signal[int]
	testLineSeq   int

	startedOnce bool
}

func newApp(cx *core.Scope, rt *backend.Runtime) *App {
	app := &App{
		rt:                rt,
		scope:             cx,
		snap:              core.NewSignal[*backend.AppSnapshot](cx, nil),
		eventRate:         core.NewSignal(cx, "0"),
		toastKind:         core.NewSignal(cx, "info"),
		toastText:         core.NewSignal(cx, ""),
		activeTab:         core.NewSignal(cx, 0),
		includeHidden:     core.NewSignal(cx, true),
		minPay:            core.NewSignal(cx, ""),
		minFans:           core.NewSignal(cx, ""),
		minDiamond:        core.NewSignal(cx, ""),
		rawLimitText:      core.NewSignal(cx, strconv.Itoa(defaultRawLimit)),
		visibleLimitText:  core.NewSignal(cx, strconv.Itoa(defaultVisibleLimit)),
		rawLimit:          defaultRawLimit,
		visibleLimit:      defaultVisibleLimit,
		hoveredThresh:     core.NewSignal(cx, -1),
		roomFilter:        core.NewSignal(cx, ""),
		roomInput:         core.NewSignal(cx, ""),
		accountNameInput:  core.NewSignal(cx, ""),
		creatingAccount:   core.NewSignal(cx, false),
		cookieInput:       core.NewSignal(cx, ""),
		cookieTarget:      core.NewSignal(cx, ""),
		connectAccount:    core.NewSignal(cx, ""),
		accountPickerOpen: core.NewSignal(cx, false),
		roomPickerOpen:    core.NewSignal(cx, false),
		loginAccountID:    core.NewSignal(cx, ""),
		feedRev:           core.NewSignal(cx, 0),
		unread:            core.NewSignal(cx, 0),
		atEndSig:          core.NewSignal(cx, true),
		atEnd:             true,
		findOpen:          core.NewSignal(cx, false),
		findQuery:         core.NewSignal(cx, ""),
		findCurrent:       core.NewSignal(cx, 0),
		findCount:         core.NewSignal(cx, 0),
		connRoom:          core.NewSignal(cx, ""),
		connDone:          core.NewSignal(cx, 0),
		connMsg:           core.NewSignal(cx, ""),
		tick:              core.NewSignal(cx, 0),
		testChannelWS:     core.NewSignal(cx, true),
		testTypes:         core.NewSignal(cx, "chat,gift,member,follow"),
		testRoom:          core.NewSignal(cx, ""),
		testRunning:       core.NewSignal(cx, false),
		testStatus:        core.NewSignal(cx, "未连接"),
		testDot:           core.NewSignal(cx, "off"),
		testLinesRev:      core.NewSignal(cx, 0),
	}
	for i := range app.typeChecked {
		app.typeChecked[i] = core.NewSignal(cx, i < 4)
	}
	if saved, ok := backend.LoadUiSettings(); ok {
		if len(saved.TypeChecked) == 8 {
			for i := range saved.TypeChecked {
				app.typeChecked[i].Set(saved.TypeChecked[i])
			}
		}
		app.includeHidden.Set(saved.IncludeHidden)
		app.minPay.Set(saved.MinPay)
		app.minFans.Set(saved.MinFans)
		app.minDiamond.Set(saved.MinDiamond)
		app.rawLimit = parseLimit(saved.RawLimit, defaultRawLimit, maxRawLimit)
		app.visibleLimit = parseLimit(saved.VisibleLimit, defaultVisibleLimit, maxVisibleLimit)
	}
	app.rawLimitText.Set(strconv.Itoa(app.rawLimit))
	app.visibleLimitText.Set(strconv.Itoa(app.visibleLimit))
	return app
}

// startLoops 启动 UI 消息泵与连接进度定时器；所有信号写入经 Scope.Post 回到引擎线程。
func (app *App) startLoops() {
	if app.startedOnce || app.rt == nil || app.scope == nil {
		return
	}
	app.startedOnce = true
	ctx := app.scope.Context()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-app.rt.UI.C():
				if !ok {
					return
				}
				m := msg
				app.scope.Post(func() { app.applyMessage(m) })
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				app.scope.Post(app.onTick)
			}
		}
	}()
}

func (app *App) setToast(kind, text string) {
	app.toastKind.Set(kind)
	app.toastText.Set(text)
}

func (app *App) applyMessage(msg backend.UiMessage) {
	switch msg.Kind {
	case "snapshot":
		if msg.Snapshot != nil {
			app.applySnapshot(msg.Snapshot)
		}
	case "event":
		if msg.Event != nil {
			app.applyEvent(msg.Event)
		}
	case "toast":
		if msg.ToastKind == "error" && app.connRoom.GetUntracked() != "" && app.connDone.GetUntracked() == 0 {
			if strings.Contains(msg.Text, "房间") || strings.Contains(msg.Text, "连接") || strings.Contains(msg.Text, "账号") {
				app.setConnFail(msg.Text, 3500*time.Millisecond)
			}
		}
		app.setToast(msg.ToastKind, msg.Text)
	case "testStatus":
		app.testStatus.Set(msg.Text)
		app.testDot.Set(msg.State)
	case "testSystem":
		app.appendTestSystem(msg.ToastKind, msg.Text)
	case "testEvent":
		b, err := json.Marshal(msg.Payload)
		if err != nil {
			return
		}
		var ev backend.DanmakuEvent
		if err := json.Unmarshal(b, &ev); err != nil || ev.Type == "" {
			return
		}
		app.appendTestEvent(&ev)
	case "testClear":
		app.testLines = nil
		app.testLinesRev.Update(func(v int) int { return v + 1 })
	}
}

func (app *App) applySnapshot(snap *backend.AppSnapshot) {
	now := time.Now()
	total := snap.Server.TotalPublished
	dt := now.Sub(app.lastRateAt).Seconds()
	if dt >= 0.2 {
		delta := float64(0)
		if total > app.lastPublished {
			delta = float64(total - app.lastPublished)
		}
		inst := delta / dt * 60.0
		if app.eventRateVal == 0 && inst == 0 {
			app.eventRateVal = 0
		} else {
			app.eventRateVal = app.eventRateVal*0.7 + inst*0.3
		}
		if app.eventRateVal < 0.05 {
			app.eventRateVal = 0
		}
		app.lastPublished = total
		app.lastRateAt = now
		app.eventRate.Set(fmt.Sprintf("%.0f", app.eventRateVal))
	}

	if snap.Login.Status == "idle" {
		if app.loginAccountID.GetUntracked() != "" {
			app.loginAccountID.Set("")
		}
	}

	hasAccount := func(id string) bool {
		for _, a := range snap.Accounts {
			if a.ID == id {
				return true
			}
		}
		return false
	}
	hasRoom := func(id string) bool {
		for _, r := range snap.Rooms {
			if r.RoomID == id {
				return true
			}
		}
		return false
	}
	if id := app.connectAccount.GetUntracked(); id != "" && !hasAccount(id) {
		app.connectAccount.Set("")
	}
	if id := app.cookieTarget.GetUntracked(); id != "" && !hasAccount(id) {
		app.cookieTarget.Set("")
	}
	if rid := app.roomFilter.GetUntracked(); rid != "" && !hasRoom(rid) {
		app.roomFilter.Set("")
		app.rebuildVisible()
		app.rebuildFeed()
	}

	cp := *snap
	app.snap.Set(&cp)
	app.updateConnecting(snap)
}

func (app *App) applyEvent(ev *backend.DanmakuEvent) {
	oldHead := app.evHead
	app.events = append(app.events, ev)
	if live := len(app.events) - app.evHead; live > app.rawLimit {
		app.evHead = len(app.events) - app.rawLimit
	}
	app.compactEvents(oldHead)

	filter := app.uiFilter()
	if !app.eventVisible(&filter, ev) {
		return
	}
	app.visible = append(app.visible, ev)
	if len(app.visible) > app.visibleLimit {
		drop := len(app.visible) - app.visibleLimit
		for i := 0; i < drop; i++ {
			app.visible[i] = nil
		}
		app.visible = app.visible[drop:]
	}
	if !app.atEnd {
		app.unread.Update(func(v int) int { return v + 1 })
	}
	app.rebuildFeed()
}

// compactEvents 释放已淘汰事件引用，并在头部空洞过多时复制到紧凑的新切片。
func (app *App) compactEvents(oldHead int) {
	if app.evHead > len(app.events) {
		app.evHead = len(app.events)
	}
	if app.evHead > 4096 && app.evHead*2 > len(app.events) {
		live := len(app.events) - app.evHead
		next := make([]*backend.DanmakuEvent, live)
		copy(next, app.events[app.evHead:])
		app.events = next
		app.evHead = 0
		return
	}
	if oldHead < 0 {
		oldHead = 0
	}
	if app.evHead > oldHead {
		for i := oldHead; i < app.evHead; i++ {
			app.events[i] = nil
		}
	}
}

func (app *App) liveEvents() []*backend.DanmakuEvent {
	if app.evHead > len(app.events) {
		app.evHead = len(app.events)
	}
	return app.events[app.evHead:]
}

func (app *App) eventVisible(filter *backend.EventFilter, ev *backend.DanmakuEvent) bool {
	anyType := len(filter.Types) > 0
	return anyType && filter.Matches(ev)
}

func (app *App) uiFilter() backend.EventFilter {
	var types []backend.DanmakuEventType
	for i, t := range backend.AllEventTypes {
		if app.typeChecked[i].GetUntracked() {
			types = append(types, t)
		}
	}
	return backend.EventFilter{
		RoomID:             app.roomFilter.GetUntracked(),
		Types:              types,
		MinPayLevel:        backend.ParseThreshold(app.minPay.GetUntracked()),
		MinFansLevel:       backend.ParseThreshold(app.minFans.GetUntracked()),
		MinGiftDiamond:     backend.ParseThreshold(app.minDiamond.GetUntracked()),
		ExcludeHiddenLevel: !app.includeHidden.GetUntracked(),
	}
}

func (app *App) rebuildVisible() {
	filter := app.uiFilter()
	live := app.liveEvents()
	capHint := len(live)
	if capHint > app.visibleLimit {
		capHint = app.visibleLimit
	}
	if capHint < 0 {
		capHint = 0
	}
	rev := make([]*backend.DanmakuEvent, 0, capHint)
	for i := len(live) - 1; i >= 0 && len(rev) < app.visibleLimit; i-- {
		if app.eventVisible(&filter, live[i]) {
			rev = append(rev, live[i])
		}
	}
	vis := make([]*backend.DanmakuEvent, len(rev))
	for i := range rev {
		vis[i] = rev[len(rev)-1-i]
	}
	app.visible = vis
}

func (app *App) rebuildFeed() {
	q := strings.ToLower(strings.TrimSpace(app.findQuery.GetUntracked()))
	app.findMatches = app.findMatches[:0]
	if app.findOpen.GetUntracked() && q != "" {
		for i, ev := range app.visible {
			if eventMatchesQuery(ev, q) {
				app.findMatches = append(app.findMatches, i)
			}
		}
	}
	count := len(app.findMatches)
	if app.findCount.GetUntracked() != count {
		app.findCount.Set(count)
	}
	cur := app.findCurrent.GetUntracked()
	if count == 0 {
		cur = 0
	} else {
		if cur >= count {
			cur = count - 1
		}
		if cur < 0 {
			cur = 0
		}
	}
	if app.findCurrent.GetUntracked() != cur {
		app.findCurrent.Set(cur)
	}
	marks := make([]int, len(app.visible))
	for k, row := range app.findMatches {
		if row >= 0 && row < len(marks) {
			if k == cur {
				marks[row] = 2
			} else {
				marks[row] = 1
			}
		}
	}
	items := make([]FeedItem, len(app.visible))
	for i, ev := range app.visible {
		items[i] = FeedItem{Ev: ev, Mark: marks[i]}
	}
	app.feedItems = items
	app.feedRev.Update(func(v int) int { return v + 1 })
}

func (app *App) onFilterChanged() {
	app.rebuildVisible()
	app.rebuildFeed()
	app.saveUiSettings()
}

func (app *App) setRoomFilter(rid string) {
	app.roomFilter.Set(rid)
	app.roomPickerOpen.Set(false)
	app.accountPickerOpen.Set(false)
	app.rebuildVisible()
	app.rebuildFeed()
}

func (app *App) saveUiSettings() {
	checked := make([]bool, 8)
	for i := range app.typeChecked {
		checked[i] = app.typeChecked[i].GetUntracked()
	}
	backend.SaveUiSettings(backend.UiSettings{
		TypeChecked:   checked,
		IncludeHidden: app.includeHidden.GetUntracked(),
		MinPay:        app.minPay.GetUntracked(),
		MinFans:       app.minFans.GetUntracked(),
		MinDiamond:    app.minDiamond.GetUntracked(),
		RawLimit:      strconv.Itoa(app.rawLimit),
		VisibleLimit:  strconv.Itoa(app.visibleLimit),
	})
}

func (app *App) onRawLimitChanged() {
	oldHead := app.evHead
	app.rawLimit = parseLimit(app.rawLimitText.GetUntracked(), defaultRawLimit, maxRawLimit)
	if live := len(app.liveEvents()); live > app.rawLimit {
		app.evHead = len(app.events) - app.rawLimit
	}
	app.compactEvents(oldHead)
	app.rebuildVisible()
	app.rebuildFeed()
	app.saveUiSettings()
}

func (app *App) onVisibleLimitChanged() {
	app.visibleLimit = parseLimit(app.visibleLimitText.GetUntracked(), defaultVisibleLimit, maxVisibleLimit)
	app.rebuildVisible()
	app.rebuildFeed()
	app.saveUiSettings()
}

func (app *App) bumpThreshold(which int, delta int64) {
	var sig *core.Signal[string]
	switch which {
	case 0:
		sig = app.minPay
	case 1:
		sig = app.minFans
	default:
		sig = app.minDiamond
	}
	cur, _ := strconv.ParseInt(strings.TrimSpace(sig.GetUntracked()), 10, 64)
	next := cur + delta
	if next < 0 {
		next = 0
	}
	if next == 0 {
		sig.Set("")
	} else {
		sig.Set(strconv.FormatInt(next, 10))
	}
	app.onFilterChanged()
}

func (app *App) submitConnect() {
	raw := strings.TrimSpace(app.roomInput.GetUntracked())
	if raw == "" {
		app.setToast("error", "请输入房间号或直播间链接")
		return
	}
	app.startConnect(raw, app.connectAccount.GetUntracked())
	app.roomInput.Set("")
}

func (app *App) startConnect(raw, accountID string) {
	normalized := backend.NormalizeRoomIDInput(raw)
	if normalized == "" {
		app.setToast("error", "房间号必须为数字（也可直接粘贴直播间链接）")
		return
	}
	app.connRoom.Set(normalized)
	app.connDone.Set(0)
	app.connMsg.Set("")
	app.connStarted = time.Now()
	app.connStartedMs = backend.NowMs()
	app.connDismissAt = time.Time{}
	var acc *string
	if strings.TrimSpace(accountID) != "" {
		v := accountID
		acc = &v
	}
	if app.rt != nil {
		app.rt.ConnectRoom(raw, acc)
	}
}

func (app *App) setConnFail(msg string, dismiss time.Duration) {
	app.connDone.Set(2)
	app.connMsg.Set(msg)
	app.connDismissAt = time.Now().Add(dismiss)
}

func (app *App) updateConnecting(snap *backend.AppSnapshot) {
	if app.connRoom.GetUntracked() == "" {
		return
	}
	now := time.Now()
	if !app.connDismissAt.IsZero() {
		if !now.Before(app.connDismissAt) {
			app.connRoom.Set("")
			app.connDone.Set(0)
			app.connMsg.Set("")
			app.connDismissAt = time.Time{}
		}
		return
	}
	rid := app.connRoom.GetUntracked()
	var room *backend.RoomInfo
	for i := range snap.Rooms {
		if snap.Rooms[i].RoomID == rid {
			r := snap.Rooms[i]
			room = &r
			break
		}
	}
	if room == nil {
		if now.Sub(app.connStarted) > 45*time.Second {
			app.setConnFail("连接超时（45s）：直播间可能未开播或网络异常", 3*time.Second)
		}
		return
	}
	var prog *backend.ConnectProgress
	if room.Progress != nil {
		prog = room.Progress
	}
	fresh := prog != nil && prog.TS >= app.connStartedMs-1000
	live := room.Status == "live" || (prog != nil && prog.Step == "live")
	if live {
		app.connDone.Set(1)
		app.connMsg.Set("")
		app.connDismissAt = now.Add(1200 * time.Millisecond)
		return
	}
	failed := fresh && (room.Status == "error" || (prog != nil && prog.Step == "error"))
	if failed {
		msg := ""
		if room.Error != nil && *room.Error != "" {
			msg = *room.Error
		} else if prog != nil && prog.Detail != nil && *prog.Detail != "" {
			msg = *prog.Detail
		}
		if msg == "" {
			msg = "连接失败，请稍后重试"
		}
		app.setConnFail(msg, 3500*time.Millisecond)
		return
	}
	if now.Sub(app.connStarted) > 45*time.Second {
		app.setConnFail("连接超时（45s）：直播间可能未开播或网络异常", 3*time.Second)
	}
}

func (app *App) onTick() {
	if app.connRoom.GetUntracked() == "" {
		return
	}
	app.tick.Update(func(v int) int { return v + 1 })
	now := time.Now()
	if app.connDismissAt.IsZero() && app.connDone.GetUntracked() == 0 && now.Sub(app.connStarted) > 45*time.Second {
		app.setConnFail("连接超时（45s）：直播间可能未开播或网络异常", 3*time.Second)
	}
	if !app.connDismissAt.IsZero() && !now.Before(app.connDismissAt) {
		app.connRoom.Set("")
		app.connDone.Set(0)
		app.connMsg.Set("")
		app.connDismissAt = time.Time{}
	}
}

// ---------- 查找 ----------

func (app *App) setFindOpen(open bool) {
	if app.findOpen.GetUntracked() == open {
		return
	}
	app.findOpen.Set(open)
	app.rebuildFeed()
	if open {
		app.scrollToCurrentMatch()
	}
}

func (app *App) setFindQuery(q string) {
	app.findQuery.Set(q)
	if app.findCurrent.GetUntracked() != 0 {
		app.findCurrent.Set(0)
	}
	app.rebuildFeed()
	if app.findOpen.GetUntracked() {
		app.scrollToCurrentMatch()
	}
}

func (app *App) stepFind(delta int) {
	count := app.findCount.GetUntracked()
	if count <= 0 {
		return
	}
	cur := app.findCurrent.GetUntracked()
	cur = ((cur+delta)%count + count) % count
	app.findCurrent.Set(cur)
	app.rebuildFeed()
	app.scrollToCurrentMatch()
}

func (app *App) scrollToCurrentMatch() {
	if len(app.findMatches) == 0 {
		return
	}
	cur := app.findCurrent.GetUntracked()
	if cur < 0 || cur >= len(app.findMatches) {
		return
	}
	app.feedListRef.ScrollToIndexAt(app.findMatches[cur], 0.5, 0, true)
}

// ---------- 事件流滚动状态 ----------

func (app *App) onFeedScroll(ev core.ScrollEvent) {
	if ev.Stale {
		return
	}
	remaining := float32(ev.ContentSize.Height) - (float32(ev.Offset.Y) + float32(ev.Size.Height))
	atEnd := remaining <= float32(feedFollowThreshold)
	if atEnd != app.atEnd || app.atEndSig.GetUntracked() != atEnd {
		app.atEnd = atEnd
		if app.atEndSig.GetUntracked() != atEnd {
			app.atEndSig.Set(atEnd)
		}
		if atEnd && app.unread.GetUntracked() != 0 {
			app.unread.Set(0)
		}
	}
}

func (app *App) jumpToEnd() {
	app.atEnd = true
	if app.atEndSig.GetUntracked() != true {
		app.atEndSig.Set(true)
	}
	if app.unread.GetUntracked() != 0 {
		app.unread.Set(0)
	}
	app.feedListRef.ScrollToEnd(true)
}

// ---------- 对接演示 ----------

func (app *App) appendTestSystem(kind, text string) {
	app.testLineSeq++
	app.testLines = append(app.testLines, TestLine{
		ID:     fmt.Sprintf("sys_%d", app.testLineSeq),
		System: true,
		Time:   time.Now().Format("15:04:05"),
		Text:   text,
		Kind:   kind,
	})
	if len(app.testLines) > 300 {
		app.testLines = app.testLines[len(app.testLines)-300:]
	}
	app.testLinesRev.Update(func(v int) int { return v + 1 })
}

func (app *App) appendTestEvent(ev *backend.DanmakuEvent) {
	app.testLineSeq++
	app.testLines = append(app.testLines, TestLine{
		ID:     fmt.Sprintf("%s_%d", ev.ID, app.testLineSeq),
		System: false,
		Time:   formatEventTime(ev),
		Ev:     ev,
	})
	if len(app.testLines) > 300 {
		app.testLines = app.testLines[len(app.testLines)-300:]
	}
	app.testLinesRev.Update(func(v int) int { return v + 1 })
}

func (app *App) startTest() {
	if app.testRunning.GetUntracked() || app.rt == nil {
		return
	}
	channel := "ws"
	if !app.testChannelWS.GetUntracked() {
		channel = "sse"
	}
	app.testRunning.Set(true)
	app.rt.StartTest(channel, app.testTypes.GetUntracked(), app.testRoom.GetUntracked())
}

func (app *App) stopTest() {
	if !app.testRunning.GetUntracked() {
		return
	}
	app.testRunning.Set(false)
	if app.rt != nil {
		app.rt.StopTest()
	}
}

func (app *App) feedItemAt(idx int) FeedItem {
	if idx < 0 || idx >= len(app.feedItems) {
		return FeedItem{}
	}
	return app.feedItems[idx]
}
