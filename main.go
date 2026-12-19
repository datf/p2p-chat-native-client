package main

import (
	"flag"
	"io"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"github.com/datf/p2p-chat-native-client/internal/control"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/ui"
)

func main() {
	signalingURL := flag.String("signaling", session.DefaultSignalingURL, "Signaling server 1:1 /ws URL")
	debugMode := flag.Bool("debug", false, "Open the live Cotilla protocol inspector window")
	syntheticMedia := flag.Bool("synthetic", false, "Use synthetic media generators instead of OS audio/video hardware")
	mobileMode := flag.Bool("mobile", false, "Simulate mobile responsive layout on desktop")
	enableTray := flag.Bool("tray", false, "Enable desktop system tray icon")
	pprofAddr := flag.String("pprof", "", "Optional pprof listen address (e.g. 127.0.0.1:6060)")
	controlAddr := flag.String("control", "", "Optional HTTP control API listen address (e.g. 127.0.0.1:18090)")
	clientName := flag.String("name", "fyne-desktop", "Client name reported by the control API")
	inviteLink := flag.String("invite", "", "Optional invite URL (#room=... or cotilla://...) to join immediately")
	flag.Parse()

	initialInvite := strings.TrimSpace(*inviteLink)
	if initialInvite == "" {
		for _, arg := range flag.Args() {
			trimmed := strings.TrimSpace(arg)
			if strings.Contains(trimmed, "#room=") || strings.HasPrefix(trimmed, "cotilla://") {
				initialInvite = trimmed
				break
			}
		}
	}

	if *pprofAddr != "" {
		go func() {
			log.Printf("pprof listening on http://%s/debug/pprof/", *pprofAddr)
			if err := http.ListenAndServe(*pprofAddr, nil); err != nil {
				log.Printf("pprof server error: %v", err)
			}
		}()
	}

	a := app.NewWithID("net.datf.cotilla")
	title := a.Metadata().Name
	if title == "" {
		title = "Cotilla"
	}
	win := a.NewWindow(title)
	win.SetMaster()
	if *mobileMode {
		win.Resize(fyne.NewSize(420, 780))
	} else {
		win.Resize(fyne.NewSize(1120, 720))
	}

	state := store.NewAppState()
	dbg := debuglog.New()
	if *debugMode {
		log.SetOutput(io.MultiWriter(os.Stderr, dbg.Writer()))
	}
	med := media.NewManager(*syntheticMedia)
	mgr := session.NewManager(state, dbg, med)
	if ver := a.Metadata().Version; ver != "" && ver != "0.0.1" {
		mgr.SetUserAgent(session.FormatUserAgent(ver))
	}
	if *signalingURL != "" {
		mgr.SetSignalingURL(*signalingURL)
	}

	shell := ui.NewAppShellWithOptions(a, win, state, mgr, med, ui.AppShellOptions{
		ForceMobile:       *mobileMode,
		EnableTray:        *enableTray,
		InitialInviteLink: initialInvite,
	})

	if *controlAddr != "" {
		ctrl := control.NewServer(*clientName, "desktop", state, mgr, dbg, shell)
		go func() {
			log.Printf("control API listening on http://%s", *controlAddr)
			if err := http.ListenAndServe(*controlAddr, ctrl.Handler()); err != nil {
				log.Printf("control API server error: %v", err)
			}
		}()
	}

	if *debugMode {
		dbgWin := ui.NewDebugWindow(a, dbg)
		dbgWin.Show()
	}

	win.ShowAndRun()
}
