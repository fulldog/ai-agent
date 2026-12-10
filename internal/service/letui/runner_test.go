package letui

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAckText(t *testing.T) {
	t.Parallel()
	if got := AckText("退币"); got != "已收到诉求：正在调用退币服务，请稍后并留意后续信息~" {
		t.Fatalf("got %q", got)
	}
	if got := AckText("  "); !strings.Contains(got, "充值服务") {
		t.Fatalf("default keyword: %q", got)
	}
}

func TestExtractMobile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{`{"Mobile":"138-0013-8000"}`, "13800138000"},
		{`{"mobile":"13900139000"}`, "13900139000"},
		{`{"data":{"Mobile":"13700137000"}}`, "13700137000"},
		{`{"ok":true}`, ""},
		{`not-json`, ""},
		{``, ""},
	}
	for _, tc := range cases {
		if got := ExtractMobile(tc.in); got != tc.want {
			t.Fatalf("ExtractMobile(%s)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestCall(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Fatalf("auth %q", r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), `"request_id":"r1"`) {
			t.Fatalf("body %s", raw)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	got, err := Call(context.Background(), Endpoint{Enabled: true, API: srv.URL, Token: "secret"}, []byte(`{"request_id":"r1","data":[]}`))
	if err != nil || got != `{"ok":true}` {
		t.Fatalf("got %q err %v", got, err)
	}
	if _, err := Call(context.Background(), Endpoint{}, nil); err == nil {
		t.Fatal("unconfigured should fail")
	}
	if _, err := Call(context.Background(), Endpoint{Enabled: true, API: srv.URL}, []byte(`{}`)); err == nil {
		t.Fatal("missing token should fail")
	}

	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer hang.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := Call(ctx, Endpoint{Enabled: true, API: hang.URL, Token: "secret"}, []byte(`{}`)); err == nil {
		t.Fatal("expected timeout")
	}
}

func TestRunnerUnconfiguredAndSuccess(t *testing.T) {
	var mu sync.Mutex
	var got []Delivery
	r := NewRunner(nil, nil)
	r.Call = func(ctx context.Context, ep Endpoint, payload []byte) (string, error) {
		return `{"status":"ok","Mobile":"13800138000"}`, nil
	}
	deliver := func(ctx context.Context, d Delivery) error {
		mu.Lock()
		got = append(got, d)
		mu.Unlock()
		return nil
	}
	r.Submit(Job{Endpoint: Endpoint{UnconfiguredText: GroupUnconfiguredText}, Deliver: deliver})
	r.Submit(Job{
		Keyword:  "充值",
		Data:     []byte(`[]`),
		Endpoint: Endpoint{Enabled: true, API: "http://example", Token: "t"},
		Deliver:  deliver,
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("got %#v", got)
	}
	var texts []string
	var sawMobile bool
	for _, d := range got {
		texts = append(texts, d.Text)
		if d.Mobile == "13800138000" {
			sawMobile = true
		}
	}
	if texts[0] != GroupUnconfiguredText && texts[1] != GroupUnconfiguredText {
		t.Fatalf("missing unconfigured: %#v", got)
	}
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, `"status":"ok"`) {
		t.Fatalf("missing api body: %#v", got)
	}
	if !sawMobile {
		t.Fatalf("expected Mobile from api: %#v", got)
	}
}

func TestRunnerWaitsUntilTurnReleased(t *testing.T) {
	wait, release := HoldTurn()
	r := NewRunner(nil, nil)
	r.Call = func(ctx context.Context, ep Endpoint, payload []byte) (string, error) {
		return "ok", nil
	}
	done := make(chan struct{})
	r.Submit(Job{
		Endpoint: Endpoint{Enabled: true, API: "http://example", Token: "t"},
		Wait:     wait,
		Deliver: func(ctx context.Context, d Delivery) error {
			close(done)
			return nil
		},
	})
	select {
	case <-done:
		t.Fatal("delivered before the first reply finished")
	case <-time.After(80 * time.Millisecond):
	}
	release()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("not delivered after release")
	}
}

func TestRunnerCallErrorStillDelivers(t *testing.T) {
	r := NewRunner(nil, nil)
	r.Call = func(ctx context.Context, ep Endpoint, payload []byte) (string, error) {
		return "", errors.New("timeout")
	}
	done := make(chan string, 1)
	r.Submit(Job{
		Endpoint: Endpoint{Enabled: true, API: "http://example", Token: "t"},
		Deliver: func(ctx context.Context, d Delivery) error {
			done <- d.Text
			return nil
		},
	})
	select {
	case text := <-done:
		if !strings.Contains(text, "timeout") {
			t.Fatalf("got %q", text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting deliver")
	}
}
