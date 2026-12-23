package backend

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "dyhub-backend-test-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("DYHUB_DATA_DIR", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// ---- 简易 protobuf 编码辅助（测试用） ----

type pb struct{ b []byte }

func (p *pb) varint(num protowire.Number, v uint64) *pb {
	p.b = protowire.AppendTag(p.b, num, protowire.VarintType)
	p.b = protowire.AppendVarint(p.b, v)
	return p
}
func (p *pb) bytes(num protowire.Number, v []byte) *pb {
	p.b = protowire.AppendTag(p.b, num, protowire.BytesType)
	p.b = protowire.AppendBytes(p.b, v)
	return p
}
func (p *pb) str(num protowire.Number, v string) *pb { return p.bytes(num, []byte(v)) }

func gz(data []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(data)
	_ = w.Close()
	return buf.Bytes()
}

func encodeCommon(t int64) []byte {
	var p pb
	p.str(1, "WebcastChatMessage").varint(4, uint64(t))
	return p.b
}

func encodeUser() []byte {
	var avatar pb
	avatar.str(1, "https://img.example/avatar.jpg")
	var pay pb
	pay.varint(6, 20)
	var fansData pb
	fansData.str(1, "铁粉团").varint(2, 7).varint(3, 1).varint(6, 456)
	var fans pb
	fans.bytes(1, fansData.b)
	var badge pb
	badge.str(1, "https://img.example/badge.png")
	var badgeText pb
	badgeText.str(4, "铁粉")
	badge.bytes(8, badgeText.b)
	var u pb
	u.varint(1, 123).str(3, "张三").bytes(9, avatar.b).bytes(23, pay.b).bytes(24, fans.b).str(46, "sec-1").bytes(61, badge.b)
	return u.b
}

func encodeChatMessage() []byte {
	// rtfContentV2
	var piece1 pb
	piece1.varint(1, 1).str(11, "hello ")
	var img pb
	img.str(1, "https://img.example/emote.png").varint(3, 48).varint(4, 48)
	var imgContent pb
	imgContent.str(1, "微笑")
	img.bytes(8, imgContent.b)
	var piece2 pb
	piece2.varint(1, 2)
	var tpi pb
	tpi.bytes(1, img.b)
	piece2.bytes(25, tpi.b)
	var mentionUser pb
	mentionUser.varint(1, 456).str(3, "李四")
	var tpu pb
	tpu.bytes(1, mentionUser.b)
	var piece3 pb
	piece3.varint(1, 3).bytes(21, tpu.b)
	var piece4 pb
	piece4.varint(1, 1).str(11, "!")
	var text pb
	text.bytes(4, piece1.b).bytes(4, piece2.b).bytes(4, piece3.b).bytes(4, piece4.b)

	var m pb
	m.bytes(1, encodeCommon(1700000000000)).bytes(2, encodeUser()).str(3, "hello [微笑]!").bytes(41, text.b)
	return m.b
}

func encodeScreenChatMessage() []byte {
	var piece pb
	piece.varint(1, 1).str(11, "飘屏内容")
	var text pb
	text.bytes(4, piece.b)
	var m pb
	m.bytes(1, encodeCommon(1700000000000)).bytes(2, encodeUser())
	m.varint(3, 2).str(4, "飘屏内容").varint(5, 9)
	m.bytes(30, text.b).bytes(32, text.b)
	return m.b
}

func encodePrivilegeScreenChatMessage() []byte {
	var piece pb
	piece.varint(1, 1).str(11, "特权飘屏")
	var text pb
	text.bytes(4, piece.b)
	var m pb
	m.bytes(1, encodeCommon(1700000000000)).bytes(2, encodeUser())
	m.str(3, "特权飘屏").varint(5, 3).varint(6, 1).bytes(7, text.b).bytes(8, text.b)
	return m.b
}

func encodeGiftMessage() []byte {
	var iconImg pb
	iconImg.str(1, "https://img.example/gift-icon.png")
	var gift pb
	gift.str(2, "小心心")
	gift.varint(5, 42).varint(10, 1).varint(12, 1).str(16, "小心心").bytes(21, iconImg.b)
	var m pb
	m.bytes(1, encodeCommon(1700000000000)).varint(2, 42).varint(4, 3).varint(5, 5).varint(6, 10)
	m.bytes(7, encodeUser()).varint(9, 1).varint(11, 88).bytes(15, gift.b).str(35, "trace-1")
	m.varint(17, 1)
	return m.b
}

func encodeFrame(method string, msgID int64, payload []byte, compress bool) []byte {
	var msg pb
	msg.str(1, method).bytes(2, payload).varint(3, uint64(msgID))
	var resp pb
	resp.bytes(1, msg.b).str(5, "internal-ext-1").varint(9, 1)
	data := resp.b
	var frame pb
	frame.varint(1, 1).varint(2, 777)
	if compress {
		var h pb
		h.str(1, "compress_type").str(2, "gzip")
		frame.bytes(5, h.b)
		frame.str(7, "msg").bytes(8, gz(data))
	} else {
		frame.str(7, "msg").bytes(8, data)
	}
	return frame.b
}

func TestDecodeNormalizeChatAndGift(t *testing.T) {
	frame, messages := DecodeFrame(encodeFrame("WebcastChatMessage", 999, encodeChatMessage(), true))
	if frame.PayloadType != "msg" || frame.LogID != "777" || len(messages) != 1 {
		t.Fatalf("frame=%+v messages=%d", frame, len(messages))
	}
	if messages[0].Method != "WebcastChatMessage" || messages[0].MsgID != "999" {
		t.Fatalf("raw message = %+v", messages[0])
	}
	ev := Normalize(&messages[0], "708764876300")
	if ev == nil {
		t.Fatal("normalize returned nil")
	}
	if ev.ID != "999" || ev.Type != EventChat || ev.TS != 1700000000000 {
		t.Errorf("event header = %+v", ev)
	}
	if ev.User == nil || ev.User.ID != "123" || ev.User.Nickname != "张三" || ev.User.Avatar != "https://img.example/avatar.jpg" {
		t.Errorf("user = %+v", ev.User)
	}
	if ev.User.PayLevel == nil || *ev.User.PayLevel != 20 {
		t.Errorf("pay level = %v", ev.User.PayLevel)
	}
	if ev.User.FansClub == nil || ev.User.FansClub.Name != "铁粉团" || ev.User.FansClub.Level != 7 || ev.User.FansClub.AnchorID == nil || *ev.User.FansClub.AnchorID != "456" {
		t.Errorf("fans club = %+v", ev.User.FansClub)
	}
	if len(ev.User.Badges) != 1 || ev.User.Badges[0] != "铁粉" {
		t.Errorf("badges = %v", ev.User.Badges)
	}
	if ev.Data["content"] != "hello [微笑]!" {
		t.Errorf("content = %v", ev.Data["content"])
	}
	parts, _ := ev.Data["parts"].([]ChatPart)
	if len(parts) != 4 {
		t.Fatalf("parts = %#v", ev.Data["parts"])
	}
	p1 := parts[1]
	if p1.Type != "emote" || p1.URL != "https://img.example/emote.png" || p1.Name != "微笑" {
		t.Errorf("emote part = %#v", p1)
	}
	p2 := parts[2]
	if p2.Type != "mention" || p2.Text != "@李四" || p2.UserID != "456" {
		t.Errorf("mention part = %#v", p2)
	}
	// JSON 序列化形状检查（整条事件 + parts 分段对象）
	raw, _ := json.Marshal(ev)
	if !strings.Contains(string(raw), `"type":"chat"`) || !strings.Contains(string(raw), `"roomId":"708764876300"`) {
		t.Errorf("json = %s", raw)
	}
	if !strings.Contains(string(raw), `"parts":[{"type":"text"`) {
		t.Errorf("json parts missing: %s", raw)
	}

	_, giftMsgs := DecodeFrame(encodeFrame("WebcastGiftMessage", 1001, encodeGiftMessage(), false))
	if len(giftMsgs) != 1 {
		t.Fatalf("gift messages = %d", len(giftMsgs))
	}
	gev := Normalize(&giftMsgs[0], "708764876300")
	if gev == nil || gev.Type != EventGift {
		t.Fatalf("gift event = %+v", gev)
	}
	if gev.Data["giftName"] != "小心心" || gev.Data["giftIcon"] != "https://img.example/gift-icon.png" {
		t.Errorf("gift data = %#v", gev.Data)
	}
	if gev.Data["repeatCount"] != int64(5) || gev.Data["comboCount"] != int64(10) || gev.Data["diamondCount"] != int64(1) {
		t.Errorf("gift counts = %#v", gev.Data)
	}
	if gev.Data["combo"] != true || gev.Data["repeatEnd"] != true || gev.Data["groupId"] != "88" || gev.Data["traceId"] != "trace-1" {
		t.Errorf("gift flags = %#v", gev.Data)
	}

	// 飘屏弹幕
	for _, tc := range []struct {
		method    string
		payload   []byte
		privilege bool
	}{
		{"WebcastScreenChatMessage", encodeScreenChatMessage(), false},
		{"WebcastPrivilegeScreenChatMessage", encodePrivilegeScreenChatMessage(), true},
	} {
		_, screenMsgs := DecodeFrame(encodeFrame(tc.method, 2002, tc.payload, false))
		if len(screenMsgs) != 1 {
			t.Fatalf("%s messages = %d", tc.method, len(screenMsgs))
		}
		sev := Normalize(&screenMsgs[0], "708764876300")
		if sev == nil || sev.Type != EventChat || sev.RawMethod != tc.method {
			t.Fatalf("%s event = %+v", tc.method, sev)
		}
		if sev.Data["screenChat"] != true {
			t.Errorf("%s screenChat = %v", tc.method, sev.Data["screenChat"])
		}
		if tc.privilege && sev.Data["privilege"] != true {
			t.Errorf("%s privilege = %v", tc.method, sev.Data["privilege"])
		}
		if sev.User == nil || sev.User.Nickname != "张三" {
			t.Errorf("%s user = %+v", tc.method, sev.User)
		}
		if _, ok := sev.Data["parts"].([]ChatPart); !ok {
			t.Errorf("%s parts missing: %#v", tc.method, sev.Data)
		}
		if sev.Data["content"] == "" {
			t.Errorf("%s content empty", tc.method)
		}
	}

	// Ack 信息
	logID, needAck, ext := DecodeAckInfo(encodeFrame("WebcastChatMessage", 1, encodeChatMessage(), true))
	if logID != "777" || !needAck || ext != "internal-ext-1" {
		t.Errorf("ack info = %q %v %q", logID, needAck, ext)
	}
	// 心跳 / ack 编码
	hb, err := decodePushFrame(EncodeHBFrame())
	if err != nil || hb.PayloadType != "hb" {
		t.Errorf("hb frame = %+v err=%v", hb, err)
	}
	ack, err := decodePushFrame(EncodeAckFrame("777", "ext"))
	if err != nil || ack.LogID != 777 || ack.PayloadType != "ack" || string(ack.Payload) != "ext" {
		t.Errorf("ack frame = %+v err=%v", ack, err)
	}
	// 未知方法 → unknown
	uev := Normalize(&RawProtoMessage{Method: "WebcastNewThing", MsgID: "u1", Payload: []byte{1, 2}}, "r1")
	if uev == nil || uev.Type != EventUnknown || uev.Data["method"] != "WebcastNewThing" || uev.RawMethod != "WebcastNewThing" {
		t.Errorf("unknown event = %+v", uev)
	}
}

func TestRoomMetaAndStatus(t *testing.T) {
	html := `{"nickname":"主播A","avatar":"https:\/\/x\/a.jpg","title":"标题","anchor":{"id_str":"12345","sec_uid":"sec-x"}}`
	meta := ParseRoomMeta(html)
	if meta == nil || meta.Nickname != "主播A" || meta.Title != "标题" || meta.UID != "12345" || meta.SecUID != "sec-x" {
		t.Errorf("meta = %+v", meta)
	}
	if ParseRoomMeta("nothing") != nil {
		t.Errorf("expected nil meta")
	}
	if st, ok := ParseRoomStatus(`\"roomStore\":{\"roomInfo\":{\"room\":{\"id_str\":\"1\",\"status\":2}`); !ok || st != 2 {
		t.Errorf("status = %d %v", st, ok)
	}
	roomID := ParseRoomIDFromHTML(`{"roomId":"708764876300"}`)
	if roomID != "708764876300" {
		t.Errorf("roomID = %q", roomID)
	}
}

func TestCookieParsingAndStore(t *testing.T) {
	pairs, exp := ParseCookieStr("Set-Cookie: ttwid=abc; Path=/; HttpOnly\nsessionid_ss=xyz; Max-Age=100; SameSite=Lax")
	if len(pairs) != 2 || pairs[0].Key != "ttwid" || pairs[1].Value != "xyz" {
		t.Fatalf("pairs = %+v", pairs)
	}
	if exp == nil || *exp < NowMs()+90_000 || *exp > NowMs()+110_000 {
		t.Errorf("expiry = %v", exp)
	}
	if got := CookieString(pairs); got != "ttwid=abc; sessionid_ss=xyz" {
		t.Errorf("cookie string = %q", got)
	}

	store := &AccountStore{accounts: map[string]Account{}}
	acc := store.Create("测试号")
	if acc.ID == "" || acc.Name != "测试号" {
		t.Fatalf("created = %+v", acc)
	}
	store.SetCookie(acc.ID, "ttwid=abc; sessionid_ss=login-token", nil)
	st := store.Status(acc.ID)
	if !st.HasCookie || !st.HasLogin || len(st.Keys) != 2 || st.Keys[0] != "sessionid_ss" {
		t.Errorf("status = %+v", st)
	}
	// 重新载入验证持久化
	loaded := LoadAccountStore()
	if got, ok := loaded.Get(acc.ID); !ok || !strings.Contains(got.Cookie, "sessionid_ss=login-token") {
		t.Errorf("reloaded account = %+v ok=%v", got, ok)
	}
	loaded.ClearCookie(acc.ID)
	if s := loaded.Status(acc.ID); s.HasCookie || s.HasLogin || s.CookieExpiresAt != nil {
		t.Errorf("after clear = %+v", s)
	}
}

func TestNormalizeInputAndFilter(t *testing.T) {
	cases := map[string]string{
		"７０８７６４８７６３００":                         "708764876300",
		"https://live.douyin.com/708764876300": "708764876300",
		"abc-123-456":                          "123456",
		"直播 999":                               "999",
	}
	for in, want := range cases {
		if got := NormalizeRoomIDInput(in); got != want {
			t.Errorf("normalize(%q)=%q want %q", in, got, want)
		}
	}
	pay := int64(25)
	fans := int32(12)
	ev := &DanmakuEvent{Type: EventChat, User: &DanmakuUser{Nickname: "x", PayLevel: &pay, FansClub: &DanmakuFansClub{Level: fans}}}
	if !(&EventFilter{MinPayLevel: 20}).Matches(ev) {
		t.Errorf("pay filter should pass")
	}
	if (&EventFilter{MinPayLevel: 30}).Matches(ev) {
		t.Errorf("pay filter should fail")
	}
	hidden := &DanmakuEvent{Type: EventChat, User: &DanmakuUser{Nickname: "y"}}
	if (&EventFilter{MinPayLevel: 1, ExcludeHiddenLevel: true}).Matches(hidden) {
		t.Errorf("hidden level should be excluded")
	}
	if !(&EventFilter{MinPayLevel: 1, ExcludeHiddenLevel: false}).Matches(hidden) {
		t.Errorf("hidden level should pass when not excluded")
	}
	gift := &DanmakuEvent{Type: EventGift, Data: map[string]any{"diamondCount": 5}}
	if (&EventFilter{MinGiftDiamond: 10}).Matches(gift) {
		t.Errorf("gift diamond should fail")
	}
	if !(&EventFilter{MinGiftDiamond: 5}).Matches(gift) {
		t.Errorf("gift diamond should pass")
	}
	if ParseThreshold("abc") != 0 || ParseThreshold("-3") != 0 || ParseThreshold("12.9") != 12 || !ParseFlag(" YES ") {
		t.Errorf("parse helpers failed")
	}
	if got := SummarizeEvent(&DanmakuEvent{Type: EventChat, User: &DanmakuUser{Nickname: "n"}, Data: map[string]any{"content": "hi"}}); got != "n: hi" {
		t.Errorf("summary = %q", got)
	}
	if got := SummarizeEvent(&DanmakuEvent{Type: EventGift, User: &DanmakuUser{Nickname: "n"}, Data: map[string]any{"giftName": "火箭", "repeatCount": int64(2), "diamondCount": 100}}); got != "n 送出 火箭 x2（100 钻）" {
		t.Errorf("gift summary = %q", got)
	}
}

func TestEventBusAndDedupe(t *testing.T) {
	bus := NewEventBus()
	sub := bus.Subscribe()
	defer sub.Close()
	ev := &DanmakuEvent{ID: "1", Type: EventChat}
	bus.Publish(ev)
	select {
	case got, ok := <-sub.C():
		if !ok || got.ID != "1" {
			t.Fatalf("got %+v ok=%v", got, ok)
		}
	case <-time.After(time.Second):
		t.Fatal("timeout waiting event")
	}
	if bus.SubscriberCount() != 1 || bus.TotalPublished() != 1 {
		t.Errorf("bus stats = %d %d", bus.SubscriberCount(), bus.TotalPublished())
	}
	d := NewDeduplicator(2)
	if d.IsDuplicate("a") {
		t.Errorf("first a should be new")
	}
	if !d.IsDuplicate("a") {
		t.Errorf("second a should be duplicate")
	}
	if d.IsDuplicate("b") || d.IsDuplicate("c") {
		t.Errorf("b and c should be new")
	}
	if !d.IsDuplicate("b") {
		t.Errorf("b should still be seen")
	}
	if d.IsDuplicate("a") {
		t.Errorf("a should be evicted after capacity exceeded")
	}
}

func TestHTTPAPIAndWS(t *testing.T) {
	rt := NewRuntime()
	ts := httptest.NewServer(rt.routes())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/accounts")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"accounts":[`) {
		t.Errorf("accounts resp %d %s", resp.StatusCode, body)
	}

	resp, err = http.Post(ts.URL+"/api/accounts", "application/json", strings.NewReader(`{"name":"测试号"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var created struct {
		OK      bool          `json:"ok"`
		Account AccountStatus `json:"account"`
	}
	if err := json.Unmarshal(body, &created); err != nil || !created.OK || created.Account.ID == "" {
		t.Fatalf("create account: %d %s", resp.StatusCode, body)
	}
	id := created.Account.ID

	req, _ := http.NewRequest("POST", ts.URL+"/api/accounts/"+id+"/cookie", strings.NewReader(`{"cookie":"ttwid=a; sessionid_ss=b"}`))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), `"hasLogin":true`) || !strings.Contains(string(body), `"ok":true`) {
		t.Errorf("set cookie resp = %s", body)
	}

	resp, err = http.Get(ts.URL + "/api/rooms")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), `"rooms":[]`) {
		t.Errorf("rooms resp = %s", body)
	}

	// 统计接口
	resp, err = http.Get(ts.URL + "/api/stats")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), `"bus"`) || !strings.Contains(string(body), `"rooms":[]`) {
		t.Errorf("stats resp = %s", body)
	}

	// Webhook 增删
	resp, err = http.Post(ts.URL+"/api/webhooks", "application/json", strings.NewReader(`{"roomId":"*","url":"http://127.0.0.1:1/hook","secret":"s"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), `"webhook"`) || !strings.Contains(string(body), `"ok":true`) {
		t.Errorf("add webhook resp = %s", body)
	}

	// SSE 基础帧
	req, _ = http.NewRequest("GET", ts.URL+"/api/events?types=chat", nil)
	ctxResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, _ := ctxResp.Body.Read(buf)
	_ = ctxResp.Body.Close()
	if !strings.Contains(string(buf[:n]), "retry: 3000") {
		t.Errorf("sse first frame = %q", string(buf[:n]))
	}
}

func TestWebhookSignatureHelpers(t *testing.T) {
	// 仅校验事件过滤逻辑
	target := WebhookTarget{RoomID: "*", URL: "http://x", Types: []string{"chat", "gift"}, MinPayLevel: 10, ExcludeHiddenLevel: true}
	f := target.Filter()
	if f.RoomID != "" || len(f.Types) != 2 || f.MinPayLevel != 10 || !f.ExcludeHiddenLevel {
		t.Errorf("filter = %+v", f)
	}
	ev := &DanmakuEvent{RoomID: "r1", Type: EventChat, User: &DanmakuUser{PayLevel: func() *int64 { v := int64(15); return &v }()}}
	if !f.Matches(ev) {
		t.Errorf("expected match")
	}
}
