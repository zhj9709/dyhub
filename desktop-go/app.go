package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"desktop-go/backend"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	rt  *backend.Runtime
	ctx *ui.Context

	// 后端快照
	snap      *ui.Signal[*backend.AppSnapshot]
	eventRate *ui.Signal[string]
	toastKind *ui.Signal[string]
	toastText *ui.Signal[string]
	activeTab *ui.Signal[int]

	// 筛选状态
	typeChecked      [8]*ui.Signal[bool]
	includeHidden    *ui.Signal[bool]
	minPay           *ui.Signal[string]
	minFans          *ui.Signal[string]
	minDiamond       *ui.Signal[string]
	rawLimitText     *ui.Signal[string]
	visibleLimitText *ui.Signal[string]
	rawLimit         int
	visibleLimit     int
	hoveredThresh    *ui.Signal[int]
	roomFilter       *ui.Signal[string]

	// 侧栏输入
	roomInput         *ui.Signal[string]
	accountNameInput  *ui.Signal[string]
	creatingAccount   *ui.Signal[bool]
	cookieInput       *ui.Signal[string]
	cookieTarget      *ui.Signal[string]
	connectAccount    *ui.Signal[string]
	accountPickerOpen *ui.Signal[bool]
	roomPickerOpen    *ui.Signal[bool]
	loginAccountID    *ui.Signal[string]

	// 事件流缓冲
	events    []*backend.DanmakuEvent
	evHead    int
	visible   []*backend.DanmakuEvent
	feedItems []FeedItem
	feedRev   *ui.Signal[int]
	unread    *ui.Signal[int]
	atEndSig  *ui.Signal[bool]
	atEnd     bool
	feedList  *ui.ListElement[FeedItem, string]

	// 查找
	findOpen    *ui.Signal[bool]
	findQuery   *ui.Signal[string]
	findCurrent *ui.Signal[int]
	findCount   *ui.Signal[int]
	findMatches []int

	// 连接进度浮层
	connRoom      *ui.Signal[string]
	connDone      *ui.Signal[int] // 0 连接中，1 成功，2 失败
	connMsg       *ui.Signal[string]
	connStarted   time.Time
	connStartedMs int64
	connDismissAt time.Time
	tick          *ui.Signal[int]

	// 事件速率
	lastPublished uint64
	lastRateAt    time.Time
	eventRateVal  float64

	// 对接演示
	testChannelWS *ui.Signal[bool]
	testTypes     *ui.Signal[string]
	testRoom      *ui.Signal[string]
	testRunning   *ui.Signal[bool]
	testStatus    *ui.Signal[string]
	testDot       *ui.Signal[string]
	testLines     []TestLine
	testLinesRev  *ui.Signal[int]
	testLineSeq   int

	startedOnce bool
	winClosed   bool
}

func newApp(rt *backend.Runtime) *App {
	app := &App{
		rt:                rt,
		snap:              ui.NewSignal[*backend.AppSnapshot](nil),
		eventRate:         ui.NewSignal("0"),
		toastKind:         ui.NewSignal("info"),
		toastText:         ui.NewSignal(""),
		activeTab:         ui.NewSignal(0),
		includeHidden:     ui.NewSignal(true),
		minPay:            ui.NewSignal(""),
		minFans:           ui.NewSignal(""),
		minDiamond:        ui.NewSignal(""),
		rawLimitText:      ui.NewSignal(strconv.Itoa(defaultRawLimit)),
		visibleLimitText:  ui.NewSignal(strconv.Itoa(defaultVisibleLimit)),
		rawLimit:          defaultRawLimit,
		visibleLimit:      defaultVisibleLimit,
		hoveredThresh:     ui.NewSignal(-1),
		roomFilter:        ui.NewSignal(""),
		roomInput:         ui.NewSignal(""),
		accountNameInput:  ui.NewSignal(""),
		creatingAccount:   ui.NewSignal(false),
		cookieInput:       ui.NewSignal(""),
		cookieTarget:      ui.NewSignal(""),
		connectAccount:    ui.NewSignal(""),
		accountPickerOpen: ui.NewSignal(false),
		roomPickerOpen:    ui.NewSignal(false),
		loginAccountID:    ui.NewSignal(""),
		feedRev:           ui.NewSignal(0),
		unread:            ui.NewSignal(0),
		atEndSig:          ui.NewSignal(true),
		atEnd:             true,
		findOpen:          ui.NewSignal(false),
		findQuery:         ui.NewSignal(""),
		findCurrent:       ui.NewSignal(0),
		findCount:         ui.NewSignal(0),
		connRoom:          ui.NewSignal(""),
		connDone:          ui.NewSignal(0),
		connMsg:           ui.NewSignal(""),
		tick:              ui.NewSignal(0),
		testChannelWS:     ui.NewSignal(true),
		testTypes:         ui.NewSignal("chat,gift,member,follow"),
		testRoom:          ui.NewSignal(""),
		testRunning:       ui.NewSignal(false),
		testStatus:        ui.NewSignal("未连接"),
		testDot:           ui.NewSignal("off"),
		testLinesRev:      ui.NewSignal(0),
	}
	for i := range app.typeChecked {
		app.typeChecked[i] = ui.NewSignal(i < 4)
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
		app.rawLimitText.Set(strconv.Itoa(app.rawLimit))
		app.visibleLimitText.Set(strconv.Itoa(app.visibleLimit))
	}
	app.rawLimitText.Set(strconv.Itoa(app.rawLimit))
	app.visibleLimitText.Set(strconv.Itoa(app.visibleLimit))
	return app
}

// startLoops 在视图创建后启动 UI 消息泵与连接进度定时器（需要 ui.Context）。
func (app *App) startLoops() {
	if app.startedOnce || app.rt == nil {
		return
	}
	app.startedOnce = true
	c := app.ctx
	go func() {
		for msg := range app.rt.UI.C() {
			msg := msg
			c.Post(func() { app.applyMessage(msg) })
		}
	}()
	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for range ticker.C {
			c.Post(app.onTick)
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
		if msg.ToastKind == "error" && app.connRoom.Peek() != "" && app.connDone.Peek() == 0 {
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
		if app.loginAccountID.Peek() != "" {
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
	if id := app.connectAccount.Peek(); id != "" && !hasAccount(id) {
		app.connectAccount.Set("")
	}
	if id := app.cookieTarget.Peek(); id != "" && !hasAccount(id) {
		app.cookieTarget.Set("")
	}
	if rid := app.roomFilter.Peek(); rid != "" && !hasRoom(rid) {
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
// 旧实现只在容量过半时 copy 回去，尾部空槽仍持有事件指针，导致 GC 无法回收。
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
		if app.typeChecked[i].Peek() {
			types = append(types, t)
		}
	}
	return backend.EventFilter{
		RoomID:             app.roomFilter.Peek(),
		Types:              types,
		MinPayLevel:        backend.ParseThreshold(app.minPay.Peek()),
		MinFansLevel:       backend.ParseThreshold(app.minFans.Peek()),
		MinGiftDiamond:     backend.ParseThreshold(app.minDiamond.Peek()),
		ExcludeHiddenLevel: !app.includeHidden.Peek(),
	}
}

func (app *App) rebuildVisible() {
	filter := app.uiFilter()
	live := app.liveEvents()
	// 从尾部倒序扫描：只保留最后 visibleLimit 条，避免为 20 万条原始事件分配临时切片。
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
	q := strings.ToLower(strings.TrimSpace(app.findQuery.Peek()))
	app.findMatches = app.findMatches[:0]
	if app.findOpen.Peek() && q != "" {
		for i, ev := range app.visible {
			if eventMatchesQuery(ev, q) {
				app.findMatches = append(app.findMatches, i)
			}
		}
	}
	count := len(app.findMatches)
	app.findCount.Set(count)
	cur := app.findCurrent.Peek()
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
	if app.findCurrent.Peek() != cur {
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
		checked[i] = app.typeChecked[i].Peek()
	}
	backend.SaveUiSettings(backend.UiSettings{
		TypeChecked:   checked,
		IncludeHidden: app.includeHidden.Peek(),
		MinPay:        app.minPay.Peek(),
		MinFans:       app.minFans.Peek(),
		MinDiamond:    app.minDiamond.Peek(),
		RawLimit:      strconv.Itoa(app.rawLimit),
		VisibleLimit:  strconv.Itoa(app.visibleLimit),
	})
}

func (app *App) onRawLimitChanged() {
	oldHead := app.evHead
	app.rawLimit = parseLimit(app.rawLimitText.Peek(), defaultRawLimit, maxRawLimit)
	if live := len(app.liveEvents()); live > app.rawLimit {
		app.evHead = len(app.events) - app.rawLimit
	}
	app.compactEvents(oldHead)
	app.rebuildVisible()
	app.rebuildFeed()
	app.saveUiSettings()
}

func (app *App) onVisibleLimitChanged() {
	app.visibleLimit = parseLimit(app.visibleLimitText.Peek(), defaultVisibleLimit, maxVisibleLimit)
	app.rebuildVisible()
	app.rebuildFeed()
	app.saveUiSettings()
}

func (app *App) bumpThreshold(which int, delta int64) {
	var sig *ui.Signal[string]
	switch which {
	case 0:
		sig = app.minPay
	case 1:
		sig = app.minFans
	default:
		sig = app.minDiamond
	}
	cur, _ := strconv.ParseInt(strings.TrimSpace(sig.Peek()), 10, 64)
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
	raw := strings.TrimSpace(app.roomInput.Peek())
	if raw == "" {
		app.setToast("error", "请输入房间号或直播间链接")
		return
	}
	app.startConnect(raw, app.connectAccount.Peek())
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
	if app.connRoom.Peek() == "" {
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
	rid := app.connRoom.Peek()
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
	if app.connRoom.Peek() == "" {
		return
	}
	app.tick.Update(func(v int) int { return v + 1 })
	now := time.Now()
	if app.connDismissAt.IsZero() && app.connDone.Peek() == 0 && now.Sub(app.connStarted) > 45*time.Second {
		app.setConnFail("连接超时（45s）：直播间可能未开播或网络异常", 3*time.Second)
	}
	if !app.connDismissAt.IsZero() && !now.Before(app.connDismissAt) {
		app.connRoom.Set("")
		app.connDone.Set(0)
		app.connMsg.Set("")
		app.connDismissAt = time.Time{}
	}
}

func (app *App) onFindOpenChanged(open bool) {
	app.rebuildFeed()
	if open {
		app.scrollToCurrentMatch()
	}
}

func (app *App) onFindQueryChanged() {
	if app.findCurrent.Peek() != 0 {
		app.findCurrent.Set(0)
	}
	app.rebuildFeed()
	if app.findOpen.Peek() {
		app.scrollToCurrentMatch()
	}
}

func (app *App) onFindCurrentChanged() {
	if !app.findOpen.Peek() {
		return
	}
	app.scrollToCurrentMatch()
}

func (app *App) scrollToCurrentMatch() {
	if app.feedList == nil || len(app.findMatches) == 0 {
		return
	}
	cur := app.findCurrent.Peek()
	if cur < 0 || cur >= len(app.findMatches) {
		return
	}
	row := app.findMatches[cur]
	app.feedList.ScrollTo(row, s.Center)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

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
	if app.testRunning.Peek() || app.rt == nil {
		return
	}
	channel := "ws"
	if !app.testChannelWS.Peek() {
		channel = "sse"
	}
	app.testRunning.Set(true)
	app.rt.StartTest(channel, app.testTypes.Peek(), app.testRoom.Peek())
}

func (app *App) stopTest() {
	if !app.testRunning.Peek() {
		return
	}
	app.testRunning.Set(false)
	if app.rt != nil {
		app.rt.StopTest()
	}
}
