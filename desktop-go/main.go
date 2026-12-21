package main

import (
	"log"
	"sync"

	"desktop-go/backend"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	rt := backend.NewRuntime()
	rt.Start()
	app := newApp(rt)

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			rt.ShutdownBlocking()
		})
	}
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		cleanup()
	})
	mygo.App.OnQuit(func() {
		cleanup()
	})

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "抖音弹幕中台控制台",
			Width:     1360,
			Height:    860,
			MinWidth:  760,
			MinHeight: 520,
			StateKey:  "main",
			Content:   ui.View(app.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		backend.Log("[dyhub] DyHub 桌面客户端启动失败: %v", err)
		log.Fatal(err)
	}
}
