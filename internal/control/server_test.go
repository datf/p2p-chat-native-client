package control

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"github.com/datf/p2p-chat-native-client/internal/debuglog"
	"github.com/datf/p2p-chat-native-client/internal/media"
	"github.com/datf/p2p-chat-native-client/internal/session"
	"github.com/datf/p2p-chat-native-client/internal/store"
	"github.com/datf/p2p-chat-native-client/internal/ui"
)

var testApp fyne.App

func TestMain(m *testing.M) {
	testApp = test.NewApp()
	code := m.Run()
	testApp.Quit()
	os.Exit(code)
}

func newTestControlServer(t *testing.T) (*httptest.Server, *session.Manager) {
	t.Helper()
	win := test.NewWindow(nil)
	t.Cleanup(func() { win.Close() })

	st := store.NewAppState()
	dbg := debuglog.New()
	med := media.NewManager(true)
	mgr := session.NewManager(st, dbg, med)
	mgr.SetSignalingURL("")
	t.Cleanup(func() { mgr.Close() })

	shell := ui.NewAppShell(testApp, win, st, mgr, med)
	shell.SetSuppressModalDialogs(true)

	ctrl := NewServer("fyne-test", "headless", st, mgr, dbg, shell)
	ts := httptest.NewServer(ctrl.Handler())
	t.Cleanup(func() { ts.Close() })
	return ts, mgr
}

func postJSONTest(t *testing.T, url string, body any, dst any) int {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode json: %v", err)
		}
	}
	resp, err := http.Post(url, "application/json", &buf)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	if dst != nil && resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
			t.Fatalf("decode %s response: %v", url, err)
		}
	}
	return resp.StatusCode
}

func getJSONTest(t *testing.T, url string, dst any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if dst != nil && resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
			t.Fatalf("decode %s response: %v", url, err)
		}
	}
	return resp.StatusCode
}

func TestControlServerLifecycleRoomChatAttachmentAndReset(t *testing.T) {
	ts, _ := newTestControlServer(t)

	// 1. Health check reports identity & headless mode.
	var health map[string]string
	if code := getJSONTest(t, ts.URL+"/health", &health); code != http.StatusOK {
		t.Fatalf("/health status = %d", code)
	}
	if health["status"] != "ok" || health["mode"] != "headless" || health["address"] == "" {
		t.Fatalf("unexpected /health: %+v", health)
	}
	origAddr := health["address"]

	// 2. Initial /status shows Welcome screen visible and not in room.
	var st struct {
		InRoom bool          `json:"in_room"`
		UI     ui.UISnapshot `json:"ui"`
	}
	if code := getJSONTest(t, ts.URL+"/status", &st); code != http.StatusOK {
		t.Fatalf("/status code = %d", code)
	}
	if st.InRoom || !st.UI.WelcomeVisible || st.UI.WorkspaceVisible {
		t.Fatalf("unexpected initial state: %+v", st)
	}

	// 3. Create room -> transitions Fyne UI into Workspace at Epoch 1.
	var created map[string]any
	if code := postJSONTest(t, ts.URL+"/room/create", nil, &created); code != http.StatusOK {
		t.Fatalf("/room/create code = %d", code)
	}
	if created["room_id"] == "" || created["invite_link"] == "" {
		t.Fatalf("unexpected /room/create response: %+v", created)
	}

	if code := getJSONTest(t, ts.URL+"/status", &st); code != http.StatusOK {
		t.Fatalf("/status code = %d", code)
	}
	if !st.InRoom || st.UI.WelcomeVisible || !st.UI.WorkspaceVisible {
		t.Fatalf("expected UI in workspace after /room/create, got: %+v", st)
	}

	// 4. Send message and read it back via /messages.
	if code := postJSONTest(t, ts.URL+"/send", map[string]string{"text": "hello control api"}, nil); code != http.StatusOK {
		t.Fatalf("/send code = %d", code)
	}
	var msgs []messageDTO
	if code := getJSONTest(t, ts.URL+"/messages", &msgs); code != http.StatusOK {
		t.Fatalf("/messages code = %d", code)
	}
	if len(msgs) != 1 || msgs[0].Text != "hello control api" {
		t.Fatalf("unexpected /messages: %+v", msgs)
	}

	// 5. Share deterministic attachment and verify /attachments.
	seed := 42
	var meta map[string]any
	if code := postJSONTest(t, ts.URL+"/share-file", map[string]any{
		"name":       "ctrl-test.bin",
		"size_bytes": 4096,
		"seed_byte":  seed,
	}, &meta); code != http.StatusOK {
		t.Fatalf("/share-file code = %d", code)
	}
	var atts []attachmentDTO
	if code := getJSONTest(t, ts.URL+"/attachments", &atts); code != http.StatusOK {
		t.Fatalf("/attachments code = %d", code)
	}
	if len(atts) != 1 || atts[0].Name != "ctrl-test.bin" || !atts[0].Verified || atts[0].Hash == "" {
		t.Fatalf("unexpected /attachments: %+v", atts)
	}

	// 6. Reset with new_identity=true returns to Welcome screen with fresh Ed25519 address.
	var resetRes map[string]any
	if code := postJSONTest(t, ts.URL+"/reset", map[string]bool{"new_identity": true}, &resetRes); code != http.StatusOK {
		t.Fatalf("/reset code = %d", code)
	}
	if resetRes["address"] == "" || resetRes["address"] == origAddr {
		t.Fatalf("expected new identity address on /reset, got %v (orig %s)", resetRes["address"], origAddr)
	}
	if code := getJSONTest(t, ts.URL+"/status", &st); code != http.StatusOK {
		t.Fatalf("/status code = %d", code)
	}
	if st.InRoom || !st.UI.WelcomeVisible {
		t.Fatalf("expected return to welcome screen after /reset, got %+v", st)
	}
}
