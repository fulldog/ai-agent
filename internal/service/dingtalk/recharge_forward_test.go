package dingtalk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/model"
	"go.uber.org/zap"
)

func TestWrapRechargePayload(t *testing.T) {
	raw, err := WrapRechargePayload(RechargeForwardInput{
		RequestID: "req-1",
		Query:     "12345678充100",
		Data: &botCallback{
			MsgID:             "msg-9",
			ConversationID:    "cid-1",
			ConversationTitle: "充值群",
			ConversationType:  "2",
			SenderStaffID:     "staff-1",
			SenderUnionID:     "union-1",
			SenderNick:        "张三",
			MsgType:           "text",
			Text:              botText{Content: "@机器人 12345678充100"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got WxCallbackReq
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Data.Msgid != "msg-9" {
		t.Fatalf("msgid: %+v", got.Data)
	}
}

func TestTryRechargeForwardDisabled(t *testing.T) {
	db := openChatDB(t)
	b := &Bot{db: db, log: zap.NewNop()}
	row := model.DingTalkChat{ConversationID: "cid-off", Title: "普通群", ConversationType: "2"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	handled := b.tryRechargeForward(context.Background(), &botCallback{ConversationID: "cid-off"}, &msgTrace{}, &model.Conversation{ID: uuid.New()}, "hi")
	if handled {
		t.Fatal("expected not handled")
	}
}

func TestTryRechargeForwardPosts(t *testing.T) {
	prevAsync := rechargeForwardAsync
	rechargeForwardAsync = false
	t.Cleanup(func() { rechargeForwardAsync = prevAsync })

	var gotBody atomic.Value
	third := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotBody.Store(string(raw))
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"msg":"ok","Mobile":"13800138000"}`))
	}))
	t.Cleanup(third.Close)

	var webhookHits atomic.Int32
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(webhook.Close)

	db := openChatDB(t)
	if err := db.AutoMigrate(&model.Message{}, &model.RequestLog{}); err != nil {
		t.Fatal(err)
	}
	b := &Bot{db: db, log: zap.NewNop()}
	row := model.DingTalkChat{ConversationID: "cid-on", Title: "充值群", ConversationType: "2"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetChatRecharge(row.ID, true, third.URL, "tok"); err != nil {
		t.Fatal(err)
	}

	convID := uuid.New()
	tr := &msgTrace{requestID: "req-fwd", conversationID: &convID}
	data := &botCallback{
		MsgID:          "msg-fwd",
		ConversationID: "cid-on",
		SenderStaffID:  "staff-9",
		SessionWebhook: webhook.URL,
		MsgType:        "text",
		Text:           botText{Content: "@助手 各充100"},
	}
	handled := b.tryRechargeForward(context.Background(), data, tr, &model.Conversation{ID: convID}, "各充100")
	if !handled {
		t.Fatal("expected handled")
	}
	if tr.outcome != "recharge_forward" {
		t.Fatalf("outcome %q", tr.outcome)
	}
	body, _ := gotBody.Load().(string)
	if body == "" || !json.Valid([]byte(body)) {
		t.Fatalf("third body %q", body)
	}
	var payload WxCallbackReq
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Msgid != "msg-fwd" {
		t.Fatalf("payload %+v", payload)
	}
	if webhookHits.Load() < 1 {
		t.Fatal("expected webhook ack or phase2")
	}
}

func TestTryRechargeForwardUnconfigured(t *testing.T) {
	prevAsync := rechargeForwardAsync
	rechargeForwardAsync = false
	t.Cleanup(func() { rechargeForwardAsync = prevAsync })

	db := openChatDB(t)
	if err := db.AutoMigrate(&model.Message{}, &model.RequestLog{}); err != nil {
		t.Fatal(err)
	}
	b := &Bot{db: db, log: zap.NewNop()}
	row := model.DingTalkChat{
		ConversationID:   "cid-bad",
		Title:            "缺配置",
		ConversationType: "2",
		RechargeEnabled:  true,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(webhook.Close)

	tr := &msgTrace{requestID: "req-bad"}
	handled := b.tryRechargeForward(context.Background(), &botCallback{
		ConversationID: "cid-bad",
		SessionWebhook: webhook.URL,
		SenderStaffID:  "s1",
	}, tr, &model.Conversation{ID: uuid.New()}, "充100")
	if !handled {
		t.Fatal("expected handled")
	}
	if tr.outcome != "recharge_forward" {
		t.Fatalf("outcome %q", tr.outcome)
	}
}
