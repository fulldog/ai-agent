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

func TestDeliverLetuiPhase2WebhookThenOrg(t *testing.T) {
	t.Parallel()
	var webhookBody string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		webhookBody = string(raw)
		w.WriteHeader(http.StatusOK)
	}))
	defer hook.Close()

	channel, err := deliverLetuiPhase2(context.Background(), letuiOutbound{
		Webhook:  hook.URL,
		OpenConv: "cid1",
		StaffID:  "staff-9",
		Text:     "充值成功",
		PostWebhook: func(ctx context.Context, webhook string, reply webhookReply) error {
			return replyWebhook(ctx, webhook, reply)
		},
	})
	if err != nil || channel != "session_webhook" {
		t.Fatalf("channel %s err %v", channel, err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(webhookBody), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["msgtype"] != "text" || !strings.Contains(webhookBody, "@staff-9") {
		t.Fatalf("webhook body %s", webhookBody)
	}
	at, _ := payload["at"].(map[string]any)
	ids, _ := at["atUserIds"].([]any)
	if len(ids) != 1 || ids[0] != "staff-9" {
		t.Fatalf("at %#v", at)
	}

	var orgText string
	channel, err = deliverLetuiPhase2(context.Background(), letuiOutbound{
		Webhook:  hook.URL,
		OpenConv: "cid1",
		StaffID:  "staff-9",
		Text:     "充值失败",
		PostWebhook: func(ctx context.Context, webhook string, reply webhookReply) error {
			return context.DeadlineExceeded
		},
		PostOrg: func(ctx context.Context, openConv, title, text string) error {
			if openConv != "cid1" || title != "充值结果" {
				t.Fatalf("org %s %s", openConv, title)
			}
			orgText = text
			return nil
		},
	})
	if err != nil || channel != "org_group_send" {
		t.Fatalf("fallback channel %s err %v", channel, err)
	}
	if !strings.Contains(orgText, "@staff-9") || !strings.Contains(orgText, "充值失败") {
		t.Fatalf("org text %q", orgText)
	}
}

func TestDeliverLetuiPhase2PrefersMobile(t *testing.T) {
	t.Parallel()
	var webhookBody string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		webhookBody = string(raw)
		w.WriteHeader(http.StatusOK)
	}))
	defer hook.Close()

	channel, err := deliverLetuiPhase2(context.Background(), letuiOutbound{
		Webhook: hook.URL,
		StaffID: "staff-9",
		Mobile:  "13800138000",
		Text:    "充值已到账",
		PostWebhook: func(ctx context.Context, webhook string, reply webhookReply) error {
			return replyWebhook(ctx, webhook, reply)
		},
	})
	if err != nil || channel != "session_webhook" {
		t.Fatalf("channel %s err %v", channel, err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(webhookBody), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["msgtype"] != "text" || !strings.Contains(webhookBody, "@13800138000") {
		t.Fatalf("body %s", webhookBody)
	}
	at, _ := payload["at"].(map[string]any)
	mobiles, _ := at["atMobiles"].([]any)
	ids, _ := at["atUserIds"].([]any)
	if len(mobiles) != 1 || mobiles[0] != "13800138000" {
		t.Fatalf("atMobiles %#v", at)
	}
	if len(ids) != 0 {
		t.Fatalf("should prefer mobile over staffId: %#v", at)
	}
}
