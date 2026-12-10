package chat

import (
	"context"
	"testing"

	"github.com/webapp/go-app/ai-agent/internal/service/letui"
)

func TestConsoleLetuiWritesSecondMessage(t *testing.T) {
	s := &Service{db: testChatDB(t)}
	conv, err := s.CreateConversation(CreateConversationInput{UID: "u", Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	env := s.toolEnv(CompleteInput{Provider: "p", Model: "m"}, conv)
	if env.Letui == nil || env.Letui.Endpoint.Ready() {
		t.Fatal("console session should not call a recharge API")
	}
	if env.Letui.Endpoint.UnconfiguredText != letui.ConsoleUnboundText {
		t.Fatalf("text %q", env.Letui.Endpoint.UnconfiguredText)
	}
	env.Letui.ReleaseOwned()
	if err := env.Letui.Deliver(context.Background(), letui.Delivery{Text: letui.ConsoleUnboundText}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendAssistant(conv.ID, "已收到诉求：正在调用充值服务，请稍后并留意后续信息~"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListMessagesByID(conv.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ConversationID != conv.ID || rows[1].ConversationID != conv.ID {
		t.Fatalf("rows %+v", rows)
	}
	if rows[0].Content != letui.ConsoleUnboundText {
		t.Fatalf("second phase stored as %q", rows[0].Content)
	}

	custom := &letui.Request{Wait: func(context.Context) {}}
	kept := s.toolEnv(CompleteInput{Letui: custom}, conv)
	if kept.Letui != custom {
		t.Fatal("injected letui request was replaced")
	}
}
