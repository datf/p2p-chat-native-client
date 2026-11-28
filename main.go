package main

import (
	"flag"
	"log"
	"net/http"
	_ "net/http/pprof"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/ui"
)

func main() {
	signalingURL := flag.String("signaling", session.DefaultSignalingURL, "Signaling server 1:1 /ws URL")
	debugMode := flag.Bool("debug", false, "Open the live Cotilla protocol inspector window")
	pprofAddr := flag.String("pprof", "", "Optional pprof listen address (e.g. 127.0.0.1:6060)")
	flag.Parse()

	if *pprofAddr != "" {
		go func() {
			log.Printf("pprof listening on http://%s/debug/pprof/", *pprofAddr)
			if err := http.ListenAndServe(*pprofAddr, nil); err != nil {
				log.Printf("pprof server error: %v", err)
			}
		}()
	}

	a := app.NewWithID("io.cotilla.app")
	win := a.NewWindow("Cotilla")
	win.Resize(fyne.NewSize(1120, 720))

	state := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(state, dbg, med)
	if *signalingURL != "" {
		mgr.SetSignalingURL(*signalingURL)
	}

	_ = ui.NewAppShell(a, win, state, mgr, med)

	if *debugMode {
		dbgWin := ui.NewDebugWindow(a, dbg)
		dbgWin.Show()
	}

	win.SetOnClosed(func() {
		mgr.Close()
	})
	win.ShowAndRun()
}
