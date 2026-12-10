package dingtalk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReplyWebhook(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s", r.Method)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if body["msgtype"] != "markdown" {
			t.Fatalf("msgtype=%v", body["msgtype"])
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if err := replyWebhook(context.Background(), srv.URL, webhookReply{Title: "AI 回复", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := replyWebhook(context.Background(), "", webhookReply{Title: "t", Text: "x"}); err == nil {
		t.Fatal("empty webhook should fail")
	}
}

func TestReplyWebhookAt(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		at, ok := body["at"].(map[string]any)
		if !ok {
			t.Fatalf("missing at: %s", raw)
		}
		ids, _ := at["atUserIds"].([]any)
		if len(ids) != 1 || ids[0] != "staff-1" {
			t.Fatalf("atUserIds=%v", ids)
		}
		md, _ := body["markdown"].(map[string]any)
		if text, _ := md["text"].(string); text != "hi\n\n@staff-1" {
			t.Fatalf("text=%q", text)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	text := appendMarkdownAt("hi", "staff-1")
	if err := replyWebhook(context.Background(), srv.URL, webhookReply{
		Title: "t", Text: text, AtUserIDs: []string{"staff-1", "", "staff-1"},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReplyWebhookTextAtAll(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if body["msgtype"] != "text" {
			t.Fatalf("msgtype=%v", body["msgtype"])
		}
		at, _ := body["at"].(map[string]any)
		if at["isAtAll"] != true {
			t.Fatalf("at=%v", at)
		}
		text, _ := body["text"].(map[string]any)
		if content, _ := text["content"].(string); !strings.Contains(content, "@所有人") {
			t.Fatalf("content=%v", text["content"])
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	body := appendAtTokens("通知", nil, true)
	if err := replyWebhook(context.Background(), srv.URL, webhookReply{
		Text: body, MsgType: "text", AtAll: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAppendMarkdownAt(t *testing.T) {
	t.Parallel()
	if got := appendMarkdownAt("hello", "u1"); got != "hello\n\n@u1" {
		t.Fatalf("got %q", got)
	}
	if got := appendMarkdownAt("hello\n\n@u1", "u1"); got != "hello\n\n@u1" {
		t.Fatalf("idempotent: %q", got)
	}
	if got := appendMarkdownAt("x", "  "); got != "x" {
		t.Fatalf("empty id: %q", got)
	}
}
