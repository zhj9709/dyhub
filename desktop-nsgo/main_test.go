package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) {
	nsgotest.MainFunc(func() int {
		dir, err := os.MkdirTemp("", "dyhub-nsgo-test-")
		if err != nil {
			panic(err)
		}
		_ = os.Setenv("DYHUB_DATA_DIR", dir)
		code := m.Run()
		_ = os.RemoveAll(dir)
		return code
	})
}

func startTestApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	_ = os.Remove(backend.UiSettingsFile())
	var appRef *App
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		appRef = newApp(cx, nil)
		return appRef.root(cx)
	},
		nsgotest.Size(1360, 860),
		nsgotest.Environment(core.Environment{
			OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-CN", ReduceMotion: true,
		}),
	)
	return appRef, ui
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

func allText(ui *nsgotest.App) string {
	return strings.Join(ui.Texts(), "\n")
}

func TestViewRendersAndReacts(t *testing.T) {
	app, ui := startTestApp(t)

	texts := allText(ui)
	for _, want := range []string{"账号管理", "实时监控", "对接演示", "连接直播间", "事件筛选"} {
		if !strings.Contains(texts, want) {
			t.Errorf("missing text %q in initial view; texts=%q", want, texts)
		}
	}

	ui.Post(func() { app.applySnapshot(testSnapshot()) })
	ui.Settle()
	texts = allText(ui)
	for _, want := range []string{"小号A", "测试主播", "1,234 条消息"} {
		if !strings.Contains(texts, want) {
			t.Errorf("snapshot content %q not shown; texts=%q", want, texts)
		}
	}

	ui.Post(func() {
		app.applyEvent(chatEvent("ev1", "708764876300", "观众甲", "hello danmaku"))
		app.applyEvent(chatEvent("ev2", "708764876300", "观众乙", "第二条弹幕"))
		screen := chatEvent("ev3", "708764876300", "观众丙", "飘屏弹幕内容")
		screen.Data["screenChat"] = true
		app.applyEvent(screen)
	})
	ui.Settle()
	texts = allText(ui)
	for _, want := range []string{"hello danmaku", "第二条弹幕", "飘屏弹幕内容", "飘屏"} {
		if !strings.Contains(texts, want) {
			t.Errorf("events not shown: %q; texts=%q", want, texts)
		}
	}
}

func TestConnectingOverlay(t *testing.T) {
	app, ui := startTestApp(t)

	ui.Post(func() { app.startConnect("https://live.douyin.com/708764876300", "") })
	ui.Settle()
	texts := allText(ui)
	if !strings.Contains(texts, "正在连接直播间") || !strings.Contains(texts, "708764876300") ||
		!strings.Contains(texts, "启动浏览器 · 打开直播间页面") {
		t.Errorf("connecting overlay not shown; texts=%q", texts)
	}

	ui.Post(func() {
		snap := testSnapshot()
		snap.Rooms[0].Status = "connecting"
		snap.Rooms[0].Progress = &backend.ConnectProgress{Step: "listening", TS: backend.NowMs()}
		app.applySnapshot(snap)
	})
	ui.Settle()
	if !strings.Contains(allText(ui), "正在连接直播间") {
		t.Errorf("overlay should stay while listening")
	}

	ui.Post(func() {
		snap2 := testSnapshot()
		snap2.Rooms[0].Status = "live"
		app.applySnapshot(snap2)
	})
	ui.Settle()
	texts = allText(ui)
	if !strings.Contains(texts, "连接成功") || !strings.Contains(texts, "弹幕采集已开始") {
		t.Errorf("overlay should show success; texts=%q", texts)
	}

	light, lt := startTestApp(t)
	lt.Post(func() {
		snap3 := testSnapshot()
		snap3.Kernel = "lightweight"
		snap3.Rooms[0].Status = "stopped"
		light.applySnapshot(snap3)
		light.startConnect("https://live.douyin.com/708764876300", "")
	})
	lt.Settle()
	texts = allText(lt)
	if !strings.Contains(texts, "解析直播间 · 生成签名") || strings.Contains(texts, "启动浏览器 · 打开直播间页面") {
		t.Errorf("lightweight overlay should not mention browser; texts=%q", texts)
	}
}

func TestGiftAndSystemEvents(t *testing.T) {
	app, ui := startTestApp(t)
	ui.Post(func() {
		app.applySnapshot(testSnapshot())
		for i, kind := range backend.AllEventTypes {
			if kind == backend.EventRoom {
				app.typeChecked[i].Set(true)
			}
		}
		app.onFilterChanged()
		app.applyEvent(&backend.DanmakuEvent{
			ID: "g1", RoomID: "708764876300", Platform: "douyin", Type: backend.EventGift,
			TS: backend.NowMs(), ReceivedAt: backend.NowMs(),
			User: &backend.DanmakuUser{ID: "u4", Nickname: "土豪大哥"},
			Data: map[string]any{"giftName": "小心心", "repeatCount": 1, "comboCount": 10, "diamondCount": 1},
		})
		app.applyEvent(&backend.DanmakuEvent{
			ID: "r1", RoomID: "708764876300", Platform: "douyin", Type: backend.EventRoom,
			TS: backend.NowMs(), ReceivedAt: backend.NowMs(),
			Data: map[string]any{"total": 12345},
		})
	})
	ui.Settle()
	texts := allText(ui)
	for _, want := range []string{"小心心", "×10", "在线 12,345 人"} {
		if !strings.Contains(texts, want) {
			t.Errorf("event content %q not shown; texts=%q", want, texts)
		}
	}
}

func TestFilterHidesEvents(t *testing.T) {
	app, ui := startTestApp(t)
	ui.Post(func() {
		app.applySnapshot(testSnapshot())
		app.applyEvent(chatEvent("ev1", "708764876300", "观众甲", "hello danmaku"))
	})
	ui.Settle()
	if !strings.Contains(allText(ui), "hello danmaku") {
		t.Fatalf("event should show first")
	}

	ui.Post(func() {
		app.typeChecked[0].Set(false)
		app.onFilterChanged()
	})
	ui.Settle()
	ui.Post(func() {
		for _, it := range app.feedItems {
			if it.Ev.Type == backend.EventChat {
				t.Errorf("chat event should be filtered out")
			}
		}
		app.typeChecked[0].Set(true)
		app.roomFilter.Set("999")
		app.onFilterChanged()
	})
	ui.Settle()
	ui.Post(func() {
		if len(app.feedItems) != 0 {
			t.Errorf("room filter should hide events of other rooms")
		}
	})
}

func TestFindBarOpensAndFilters(t *testing.T) {
	app, ui := startTestApp(t)
	ui.Post(func() {
		app.applySnapshot(testSnapshot())
		app.applyEvent(chatEvent("ev1", "708764876300", "观众甲", "hello danmaku"))
		app.applyEvent(chatEvent("ev2", "708764876300", "观众乙", "第二条弹幕"))
	})
	ui.Settle()

	ui.Key("mod+f")
	ui.WaitFor("id:find-input", time.Second)
	ui.Type("id:find-input", "hello")
	ui.Settle()
	texts := allText(ui)
	if !strings.Contains(texts, "1 / 1") {
		t.Errorf("find count not shown; texts=%q", texts)
	}
	ui.Key("escape")
	ui.Settle()
	if ui.Exists("id:find-input") {
		t.Errorf("find bar still open after Escape")
	}
}
