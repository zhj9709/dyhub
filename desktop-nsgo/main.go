package main

import (
	"log"

	"desktop-nsgo/backend"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

func main() {
	rt := backend.NewRuntime()
	rt.Start()

	nsgo.Run(func(appScope *core.Scope) {
		s := newApp(appScope, rt)

		frame := core.NewPersisted(appScope, "window.frame", core.WindowFrame{}, core.PersistOptions{})
		maximized := core.NewPersisted(appScope, "window.maximized", false, core.PersistOptions{})
		desktop.SetMainWindowFrame(appScope, core.Untracked(appScope, frame.Get))
		desktop.SetMainWindowMaximized(appScope, core.Untracked(appScope, maximized.Get))

		nsgo.SetMainView(appScope, func(cx *core.Scope) core.Node {
			desktop.SetTitle(cx, "抖音弹幕中台控制台")
			cx.Effect(func() {
				if f := desktop.Frame(cx); f.Width > 0 && f.Height > 0 {
					_ = frame.Set(f)
					_ = maximized.Set(desktop.Maximized(cx))
				}
			})
			return s.root(cx)
		})
		s.startLoops()
	},
		nsgo.WindowSize(1360, 860),
		nsgo.WindowConstraints(core.WindowConstraints{MinWidth: 760, MinHeight: 520}),
		nsgo.Appearance(core.AppearanceLight),
	)

	rt.ShutdownBlocking()
	backend.Log("[dyhub-nsgo] 客户端已退出")
	log.Println("DyHub desktop client exited")
}
