package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/webapp/go-app/ai-agent/internal/service/letui"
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

func TestLetuiAssistantAcceptsOnlyCodeZero(t *testing.T) {
	t.Parallel()
	var jobs []letui.Job
	tool := LetuiAssistant{
		Analyze: func(ctx context.Context, text, requestID string) (string, error) {
			if strings.Contains(text, "缺账户") {
				return `{"code":1,"msg":"请补充账户","data":[]}`, nil
			}
			return `{"code":0,"msg":"解析成功","data":[{"KeyWordTypeStr":"退币"}]}`, nil
		},
		Submit: func(job letui.Job) string {
			jobs = append(jobs, job)
			return "job-1"
		},
	}
	env := &Env{
		RequestID: "r9",
		Letui:     &letui.Request{Endpoint: letui.Endpoint{UnconfiguredText: letui.ConsoleUnboundText}},
	}
	got, err := tool.Exec(context.Background(), []byte(`{"text":"账户退币"}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"phase":"accepted"`) || !strings.Contains(got, "退币服务") || len(jobs) != 1 {
		t.Fatalf("got %s jobs %d", got, len(jobs))
	}
	if jobs[0].Keyword != "退币" || jobs[0].RequestID != "r9" {
		t.Fatalf("job %+v", jobs[0])
	}
	got, err = tool.Exec(context.Background(), []byte(`{"text":"缺账户"}`), env)
	if err != nil || strings.Contains(got, "accepted") || len(jobs) != 1 {
		t.Fatalf("code=1 should not submit: %s jobs %d err %v", got, len(jobs), err)
	}
}
