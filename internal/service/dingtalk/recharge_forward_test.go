package dingtalk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestParseRechargeForward(t *testing.T) {
	ok, msg := parseRechargeForward(`{"StatusCode":0,"DoResult":"ok","UseTime":0}`)
	if !ok || msg != "ok" {
		t.Fatalf("ok case: ok=%v msg=%q", ok, msg)
	}
	ok, msg = parseRechargeForward(`{"StatusCode":1,"DoResult":"fail","UseTime":0}`)
	if ok || msg != "fail" {
		t.Fatalf("fail status: ok=%v msg=%q", ok, msg)
	}
	ok, msg = parseRechargeForward(`not-json`)
	if ok || msg != "" {
		t.Fatalf("bad json: ok=%v msg=%q", ok, msg)
	}
	ok, msg = parseRechargeForward("")
	if ok || msg != "" {
		t.Fatalf("empty: ok=%v msg=%q", ok, msg)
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
	var gotBody atomic.Value
	third := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		gotBody.Store(string(raw))
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"StatusCode":0,"DoResult":"已收到指令：正在调用内部服务，请稍后并留意后续信息~","UseTime":0}`))
	}))
	t.Cleanup(third.Close)

	var webhookBodies []string
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		webhookBodies = append(webhookBodies, string(raw))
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
	wantReply := "已收到指令：正在调用内部服务，请稍后并留意后续信息~"
	if tr.reply != wantReply {
		t.Fatalf("reply %q", tr.reply)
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
	if len(webhookBodies) != 1 {
		t.Fatalf("webhook hits=%d bodies=%v", len(webhookBodies), webhookBodies)
	}
	if !strings.Contains(webhookBodies[0], wantReply) {
		t.Fatalf("webhook body %q", webhookBodies[0])
	}
}

func TestTryRechargeForwardStatusFail(t *testing.T) {
	third := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"StatusCode":1,"DoResult":"fail","UseTime":0}`))
	}))
	t.Cleanup(third.Close)

	var webhookBodies []string
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		webhookBodies = append(webhookBodies, string(raw))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(webhook.Close)

	db := openChatDB(t)
	if err := db.AutoMigrate(&model.Message{}, &model.RequestLog{}); err != nil {
		t.Fatal(err)
	}
	b := &Bot{db: db, log: zap.NewNop()}
	row := model.DingTalkChat{ConversationID: "cid-fail", Title: "充值群", ConversationType: "2"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetChatRecharge(row.ID, true, third.URL, "tok"); err != nil {
		t.Fatal(err)
	}

	tr := &msgTrace{requestID: "req-fail"}
	handled := b.tryRechargeForward(context.Background(), &botCallback{
		MsgID:          "msg-fail",
		ConversationID: "cid-fail",
		SenderStaffID:  "staff-1",
		SessionWebhook: webhook.URL,
		MsgType:        "text",
		Text:           botText{Content: "充100"},
	}, tr, &model.Conversation{ID: uuid.New()}, "充100")
	if !handled {
		t.Fatal("expected handled")
	}
	if tr.reply != rechargeForwardFailText {
		t.Fatalf("reply %q", tr.reply)
	}
	if len(webhookBodies) != 1 || !strings.Contains(webhookBodies[0], "调用失败") {
		t.Fatalf("webhook %v", webhookBodies)
	}
}

func TestTryRechargeForwardUnconfigured(t *testing.T) {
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
