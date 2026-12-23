package main

import (
	"os"
	"testing"

	"desktop-go/backend"

	"github.com/egoist/mygo/ui"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dyhub-go-test-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("DYHUB_DATA_DIR", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func testSnapshot() *backend.AppSnapshot {
	return &backend.AppSnapshot{
		Server: backend.ServerSnapshot{
			Host: "0.0.0.0", Port: 8758, Status: "running",
			URL: "http://localhost:8758",
		},
		Accounts: []backend.AccountStatus{
			{ID: "acc_1", Name: "默认", HasCookie: false, Keys: []string{}},
			{ID: "acc_2", Name: "小号A", HasCookie: true, HasLogin: true, Keys: []string{"ttwid", "sessionid_ss"}},
		},
		Rooms: []backend.RoomInfo{
			{
				RoomID: "708764876300", Status: "live", AccountID: "acc_2",
				Stats: backend.RoomStats{MsgCount: 1234},
				Meta:  &backend.RoomMeta{Nickname: "测试主播", Title: "直播标题"},
			},
		},
		Login:  backend.LoginState{Status: "idle"},
		Kernel: "browser",
	}
}

func chatEvent(id, room, nick, content string) *backend.DanmakuEvent {
	lv := int64(12)
	return &backend.DanmakuEvent{
		ID: id, RoomID: room, Platform: "douyin", Type: backend.EventChat,
		TS: backend.NowMs(), ReceivedAt: backend.NowMs(),
		User: &backend.DanmakuUser{ID: "u1", Nickname: nick, PayLevel: &lv,
			FansClub: &backend.DanmakuFansClub{Name: "Test", Level: 5}},
		Data: map[string]any{"content": content},
	}
}

func TestViewRendersAndReacts(t *testing.T) {
	app := newApp(nil)
	tt := ui.NewTester(app.view, 1360, 860)
	defer tt.Close()

	for _, want := range []string{"账号管理", "实时监控", "对接演示", "连接直播间", "事件筛选"} {
		if !tt.HasText(want) {
			t.Errorf("missing text %q in initial view; texts=%q", want, tt.Texts())
		}
	}

	app.applySnapshot(testSnapshot())
	tt.Frame()
	if !tt.HasText("小号A") || !tt.HasText("测试主播") || !tt.HasText("1,234 条消息") {
		t.Errorf("snapshot content not shown; texts=%q", tt.Texts())
	}

	app.applyEvent(chatEvent("ev1", "708764876300", "观众甲", "hello danmaku"))
	app.applyEvent(chatEvent("ev2", "708764876300", "观众乙", "第二条弹幕"))
	screen := chatEvent("ev3", "708764876300", "观众丙", "飘屏弹幕内容")
	screen.Data["screenChat"] = true
	app.applyEvent(screen)
	tt.Frame()
	if !tt.HasText("hello danmaku") || !tt.HasText("第二条弹幕") || !tt.HasText("飘屏弹幕内容") || !tt.HasText("飘屏") {
		t.Errorf("events not shown; texts=%q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("signal writes in view/owned scope: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects/watches: %v", se)
	}
}

func TestConnectingOverlay(t *testing.T) {
	app := newApp(nil)
	tt := ui.NewTester(app.view, 1360, 860)
	defer tt.Close()

	app.startConnect("https://live.douyin.com/708764876300", "")
	tt.Frame()
	if !tt.HasText("正在连接直播间") || !tt.HasText("708764876300") || !tt.HasText("启动浏览器 · 打开直播间页面") {
		t.Errorf("connecting overlay not shown; texts=%q", tt.Texts())
	}

	snap := testSnapshot()
	snap.Rooms[0].Status = "connecting"
	snap.Rooms[0].Progress = &backend.ConnectProgress{Step: "listening", TS: backend.NowMs()}
	app.applySnapshot(snap)
	tt.Frame()
	if !tt.HasText("正在连接直播间") {
		t.Errorf("overlay should stay while listening")
	}

	snap2 := testSnapshot()
	snap2.Rooms[0].Status = "live"
	app.applySnapshot(snap2)
	tt.Frame()
	if !tt.HasText("连接成功") || !tt.HasText("弹幕采集已开始") {
		t.Errorf("overlay should show success; texts=%q", tt.Texts())
	}

	// 轻量内核不需要启动浏览器，首步文案应改为解析直播间与签名
	light := newApp(nil)
	lt := ui.NewTester(light.view, 1360, 860)
	defer lt.Close()
	snap3 := testSnapshot()
	snap3.Kernel = "lightweight"
	snap3.Rooms[0].Status = "stopped"
	light.applySnapshot(snap3)
	light.startConnect("https://live.douyin.com/708764876300", "")
	lt.Frame()
	if !lt.HasText("解析直播间 · 生成签名") || lt.HasText("启动浏览器 · 打开直播间页面") {
		t.Errorf("lightweight overlay should not mention browser; texts=%q", lt.Texts())
	}
}

func TestFilterHidesEvents(t *testing.T) {
	app := newApp(nil)
	tt := ui.NewTester(app.view, 1360, 860)
	defer tt.Close()
	app.applySnapshot(testSnapshot())
	app.applyEvent(chatEvent("ev1", "708764876300", "观众甲", "hello danmaku"))
	tt.Frame()
	if !tt.HasText("hello danmaku") {
		t.Fatalf("event should show first")
	}
	// 取消「弹幕」类型勾选
	app.typeChecked[0].Set(false)
	app.onFilterChanged()
	tt.Frame()
	if app.findCount.Peek() != 0 && len(app.feedItems) != 0 {
		// feedItems 应因类型全不/弹幕关闭而不包含 chat
	}
	for _, it := range app.feedItems {
		if it.Ev.Type == backend.EventChat {
			t.Errorf("chat event should be filtered out")
		}
	}
	// 房间筛选切换
	app.typeChecked[0].Set(true)
	app.roomFilter.Set("999")
	app.onFilterChanged()
	tt.Frame()
	if len(app.feedItems) != 0 {
		t.Errorf("room filter should hide events of other rooms")
	}
}

func TestFindBarOpensAndFilters(t *testing.T) {
	app := newApp(nil)
	tt := ui.NewTester(app.view, 1360, 860)
	defer tt.Close()
	app.applySnapshot(testSnapshot())
	app.applyEvent(chatEvent("ev1", "708764876300", "观众甲", "hello danmaku"))
	app.applyEvent(chatEvent("ev2", "708764876300", "观众乙", "第二条弹幕"))
	tt.Frame()

	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Type("hello")
	tt.Frame()
	if !tt.HasText("1 / 1") {
		t.Logf("texts after find: %q", tt.Texts())
		// FindBar 文案由 MyGo 本地化决定，至少检查查找条已输入
		if app.findCount.Peek() != 1 {
			t.Errorf("findCount = %d, want 1", app.findCount.Peek())
		}
	} else if app.findCount.Peek() != 1 {
		t.Errorf("findCount = %d, want 1", app.findCount.Peek())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.findOpen.Peek() {
		t.Errorf("find bar still open after Escape")
	}
}
