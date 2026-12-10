package dingtalk

import (
	"errors"
	"testing"

	"github.com/webapp/go-app/ai-agent/internal/model"
	"go.uber.org/zap"
)

func TestSetChatRecharge(t *testing.T) {
	db := openChatDB(t)
	b := &Bot{db: db, log: zap.NewNop()}
	row := model.DingTalkChat{ConversationID: "cid-recharge", Title: "充值群", ConversationType: "2"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	if _, err := b.SetChatRecharge(row.ID, true, "", "tok"); !errors.Is(err, ErrRechargeConfig) {
		t.Fatalf("missing api: %v", err)
	}
	if _, err := b.SetChatRecharge(row.ID, true, "https://example.com/pay", ""); !errors.Is(err, ErrRechargeConfig) {
		t.Fatalf("missing token: %v", err)
	}

	item, err := b.SetChatRecharge(row.ID, true, " https://example.com/pay ", " secret ")
	if err != nil {
		t.Fatal(err)
	}
	if !item.RechargeEnabled || item.RechargeAPI != "https://example.com/pay" || item.RechargeToken != "secret" {
		t.Fatalf("enabled item: %+v", item)
	}

	disabled, err := b.SetChatRecharge(row.ID, false, "https://example.com/pay", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if disabled.RechargeEnabled {
		t.Fatal("expected disabled")
	}
	if disabled.RechargeAPI != "https://example.com/pay" || disabled.RechargeToken != "secret" {
		t.Fatalf("should keep credentials when disabled: %+v", disabled)
	}

	cleared, err := b.SetChatRecharge(row.ID, false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if cleared.RechargeEnabled || cleared.RechargeAPI != "" || cleared.RechargeToken != "" {
		t.Fatalf("cleared: %+v", cleared)
	}
}

func TestChatToolsForTurnForceLetui(t *testing.T) {
	db := openChatDB(t)
	b := &Bot{db: db, log: zap.NewNop()}
	row := model.DingTalkChat{
		ConversationID:   "cid-force-letui",
		Title:            "强制充值",
		ConversationType: "2",
		Tools:            `["knowledge_search"]`,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	names, force := b.chatToolsForTurn("cid-force-letui")
	if force || len(names) != 1 || names[0] != "knowledge_search" {
		t.Fatalf("disabled: names=%v force=%v", names, force)
	}
	if _, err := b.SetChatRecharge(row.ID, true, "https://example.com/pay", "tok"); err != nil {
		t.Fatal(err)
	}
	names, force = b.chatToolsForTurn("cid-force-letui")
	if !force || len(names) != 2 || names[0] != "knowledge_search" || names[1] != "letui_assistant" {
		t.Fatalf("enabled: names=%v force=%v", names, force)
	}
}
