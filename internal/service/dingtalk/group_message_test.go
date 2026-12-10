package dingtalk

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
	glogger "gorm.io/gorm/logger"
)

func TestAppendAtTokens(t *testing.T) {
	t.Parallel()
	if got := appendAtTokens("hi", []string{"u1", "u1", ""}, false); got != "hi\n\n@u1" {
		t.Fatalf("got %q", got)
	}
	if got := appendAtTokens("hi @u1", []string{"u1"}, false); got != "hi @u1" {
		t.Fatalf("idempotent: %q", got)
	}
	if got := appendAtTokens("hi", nil, true); got != "hi\n\n@所有人" {
		t.Fatalf("at all: %q", got)
	}
}

func TestSendGroupMessageRequiresWebhookForAt(t *testing.T) {
	t.Parallel()
	db, err := gorm.Open(sqlite.Open("file:group_msg_at?mode=memory&cache=shared"), &gorm.Config{
		Logger: glogger.Default.LogMode(glogger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.DingTalkChat{}); err != nil {
		t.Fatal(err)
	}
	row := model.DingTalkChat{
		ConversationID:   "cid-group",
		Title:            "测试群",
		ConversationType: "2",
		LastSeenAt:       time.Now(),
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	b := &Bot{db: db, log: zap.NewNop()}
	_, err = b.SendGroupMessage(context.Background(), SendGroupMessageInput{
		ChatID:    &row.ID,
		Text:      "充值已受理",
		AtUserIDs: []string{"staff-1"},
	})
	if err != ErrSessionWebhookRequired {
		t.Fatalf("err=%v", err)
	}
}

func TestSendGroupMessageViaWebhook(t *testing.T) {
	t.Parallel()
	db, err := gorm.Open(sqlite.Open("file:group_msg_ok?mode=memory&cache=shared"), &gorm.Config{
		Logger: glogger.Default.LogMode(glogger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.DingTalkChat{}); err != nil {
		t.Fatal(err)
	}
	row := model.DingTalkChat{
		ID:               uuid.New(),
		ConversationID:   "cid-group-2",
		ConversationType: "2",
		LastSeenAt:       time.Now(),
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}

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
		ids, _ := at["atUserIds"].([]any)
		if len(ids) != 1 || ids[0] != "staff-9" {
			t.Fatalf("at=%v", at)
		}
		text, _ := body["text"].(map[string]any)
		if content, _ := text["content"].(string); !strings.Contains(content, "@staff-9") {
			t.Fatalf("content=%v", text["content"])
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	b := &Bot{db: db, log: zap.NewNop()}
	got, err := b.SendGroupMessage(context.Background(), SendGroupMessageInput{
		ConversationID: "cid-group-2",
		Text:           "正在处理充值",
		AtUserIDs:      []string{"staff-9"},
		SessionWebhook: srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Channel != "session_webhook" || got.MsgType != "text" {
		t.Fatalf("%+v", got)
	}
}

func TestSendGroupMessageRejectsSingleChat(t *testing.T) {
	t.Parallel()
	db, err := gorm.Open(sqlite.Open("file:group_msg_single?mode=memory&cache=shared"), &gorm.Config{
		Logger: glogger.Default.LogMode(glogger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.DingTalkChat{}); err != nil {
		t.Fatal(err)
	}
	row := model.DingTalkChat{ConversationID: "cid-single", ConversationType: "1", LastSeenAt: time.Now()}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	b := &Bot{db: db, log: zap.NewNop()}
	_, err = b.SendGroupMessage(context.Background(), SendGroupMessageInput{
		ChatID: &row.ID, Text: "hi",
	})
	if err != ErrNotGroupChat {
		t.Fatalf("err=%v", err)
	}
}
