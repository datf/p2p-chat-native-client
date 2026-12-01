package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cot "github.com/datf/cotilla-protocol/pkg/cotilla"
)

func TestUserAgentFormattingAndSignalingHeader(t *testing.T) {
	if got := FormatUserAgent("0.1.0"); got != "cotilla-client-go/0.1.0" {
		t.Fatalf("FormatUserAgent(0.1.0) = %q, want cotilla-client-go/0.1.0", got)
	}
	if got := FormatUserAgent("v1.2.3"); got != "cotilla-client-go/1.2.3" {
		t.Fatalf("FormatUserAgent(v1.2.3) = %q, want cotilla-client-go/1.2.3", got)
	}

	var gotUA atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA.Store(r.Header.Get("User-Agent"))
		http.Error(w, "test rejection", http.StatusTeapot)
	}))
	defer srv.Close()

	id, err := cot.NewIdentity()
	if err != nil {
		t.Fatalf("NewIdentity: %v", err)
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, _ = dialSignalingWS(ctx, wsURL, FormatUserAgent("0.1.0"), id, nil, nil)
	ua, _ := gotUA.Load().(string)
	if ua != "cotilla-client-go/0.1.0" {
		t.Fatalf("received User-Agent = %q, want cotilla-client-go/0.1.0", ua)
	}
}
