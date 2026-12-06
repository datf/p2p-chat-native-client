package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"github.com/datf/p2p-chat-native-client/internal/control"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/ui"
)

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func main() {
	name := flag.String("name", getEnv("CLIENT_NAME", "fyne-headless"), "Client name reported by control API")
	port := flag.String("port", getEnv("PORT", "8080"), "HTTP control API listen port")
	signalingURL := flag.String("signaling", getEnv("SIGNALING_URL", session.DefaultSignalingURL), "Signaling server 1:1 /ws URL")
	stunURLs := flag.String("stun", os.Getenv("STUN_URLS"), "Optional comma-separated STUN URLs")
	inviteLink := flag.String("invite", os.Getenv("INVITE_LINK"), "Optional invite URL/hash to auto-join on startup")
	roomID := flag.String("room", os.Getenv("ROOM_ID"), "Optional room ID to auto-join on startup")
	roomKey := flag.String("key", os.Getenv("ROOM_KEY"), "Optional room key to auto-join on startup")
	realCodecs := flag.Bool("real-codecs", envBool("REAL_CODECS"), "Use real libopus/libvpx codecs with synthetic capture")
	flag.Parse()

	a := test.NewApp()
	defer a.Quit()

	win := test.NewWindow(nil)
	win.Resize(fyne.NewSize(1120, 720))

	state := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManagerWithCodecs(true, *realCodecs)
	mgr := session.NewManager(state, dbg, med)
	mgr.SetSignalingURL(*signalingURL)
	if strings.TrimSpace(*stunURLs) != "" {
		var urls []string
		for _, u := range strings.Split(*stunURLs, ",") {
			if t := strings.TrimSpace(u); t != "" {
				urls = append(urls, t)
			}
		}
		mgr.SetSTUNURLs(urls)
	}

	shell := ui.NewAppShell(a, win, state, mgr, med)
	shell.SetSuppressModalDialogs(true)

	if *inviteLink != "" {
		if err := mgr.JoinRoomFromLink(*inviteLink); err != nil {
			log.Fatalf("[%s] auto-join invite failed: %v", *name, err)
		}
	} else if *roomID != "" && *roomKey != "" {
		hash := session.BuildInviteHash(*roomID, *roomKey, nil)
		if err := mgr.JoinRoomFromLink(hash); err != nil {
			log.Fatalf("[%s] auto-join room failed: %v", *name, err)
		}
	}

	ctrl := control.NewServer(*name, "headless", state, mgr, dbg, shell)
	srv := &http.Server{
		Addr:    ":" + *port,
		Handler: ctrl.Handler(),
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Printf("[%s] shutting down headless Fyne client...", *name)
		mgr.Close()
		_ = srv.Close()
	}()

	addr := ""
	if id := mgr.Identity(); id != nil {
		addr = id.Address()
		if len(addr) > 8 {
			addr = addr[:8]
		}
	}
	log.Printf("[%s] headless Fyne client listening on :%s (address %s)", *name, *port, addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[%s] control server error: %v", *name, err)
	}
}
