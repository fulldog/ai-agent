package tools

import (
	"context"
	"strings"
	"testing"
)

func TestLooksLikeLetuiMessage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"今天天气怎么样", false},
		{"12345678充100", true},
		{"ab12CDef退币50", true},
		{"尽可能退100", true},
		{"永久封停 素材问题 12345678", true},
		{"授权13800138000", true},
		{"WXSQ1234", true},
		{"12345678查余额", true},
		{"12345678复制10个账户", true},
		{"复制任务编号56789", true},
		{"abcdefgh转账100到XYZ99abc", true},
		{"abcdefgh转100到XYZ99abc", true},
	}
	for _, tc := range cases {
		if got := LooksLikeLetuiMessage(tc.in); got != tc.want {
			t.Fatalf("LooksLikeLetuiMessage(%q)=%v want %v", tc.in, got, tc.want)
		}
	}
}

func TestLetuiAssistantExec(t *testing.T) {
	t.Parallel()
	if _, err := (LetuiAssistant{}).Exec(context.Background(), []byte(`{"text":"x"}`), nil); err == nil {
		t.Fatal("nil analyze should fail")
	}
	var saw string
	tool := LetuiAssistant{Analyze: func(ctx context.Context, text, requestID string) (string, error) {
		saw = text + "|" + requestID
		return `{"code":0,"msg":"ok","data":[]}`, nil
	}}
	got, err := tool.Exec(context.Background(), []byte(`{"text":"12345678充100"}`), &Env{RequestID: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"code":0`) || saw != "12345678充100|r1" {
		t.Fatalf("got %q saw %q", got, saw)
	}
	got, err = tool.Exec(context.Background(), []byte(`{}`), &Env{RAGQuery: "授权13800138000"})
	if err != nil || !strings.Contains(got, "code") || saw != "授权13800138000|" {
		t.Fatalf("fallback query: %q saw %q err=%v", got, saw, err)
	}
}
