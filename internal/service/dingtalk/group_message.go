package dingtalk

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/model"
	"gorm.io/gorm"
)

var (
	// ErrGroupMessageText 正文为空。
	ErrGroupMessageText = errors.New("消息正文不能为空")
	// ErrGroupMessageTarget 未指定 chat_id 或 conversation_id。
	ErrGroupMessageTarget = errors.New("请提供 chat_id 或 conversation_id")
	// ErrNotGroupChat 目标不是群聊。
	ErrNotGroupChat = errors.New("只能向群聊发送")
	// ErrSessionWebhookRequired 需要 @ 时必须提供 session_webhook。
	// 钉钉 OrgGroupSend 暂不支持 @，只有 sessionWebhook / 自定义 webhook 可以。
	ErrSessionWebhookRequired = errors.New("需要 @ 时必须提供 session_webhook（来自入站回调，有时效）")
	// ErrDingTalkAPI 未配置钉钉 OpenAPI（无 client_id/secret）。
	ErrDingTalkAPI = errors.New("钉钉 OpenAPI 未就绪")
)

// SendGroupMessageInput 主动往钉钉群发一条消息。
type SendGroupMessageInput struct {
	ChatID         *uuid.UUID
	ConversationID string
	Text           string
	Title          string
	AtUserIDs      []string
	AtAll          bool
	// SessionWebhook 入站回调里的 sessionWebhook。需要 @ 时必填，且有时效。
	SessionWebhook string
	// MsgType text|markdown。需要高亮 @ 时用 text；默认有 @ 用 text，否则 markdown。
	MsgType string
}

// SendGroupMessageResult 发送结果。
type SendGroupMessageResult struct {
	ConversationID string   `json:"conversation_id"`
	Channel        string   `json:"channel"` // session_webhook | org_group_send
	MsgType        string   `json:"msgtype"`
	AtUserIDs      []string `json:"at_user_ids,omitempty"`
	AtAll          bool     `json:"at_all,omitempty"`
}

// SendGroupMessage 向群聊发 markdown/text，可选 @成员或 @所有人。
func (b *Bot) SendGroupMessage(ctx context.Context, in SendGroupMessageInput) (*SendGroupMessageResult, error) {
	if b == nil {
		return nil, ErrDingTalkAPI
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return nil, ErrGroupMessageText
	}
	chat, err := b.resolveGroupChat(in.ChatID, in.ConversationID)
	if err != nil {
		return nil, err
	}
	atIDs := uniqueNonEmpty(in.AtUserIDs)
	wantAt := in.AtAll || len(atIDs) > 0
	webhook := strings.TrimSpace(in.SessionWebhook)
	if wantAt && webhook == "" {
		return nil, ErrSessionWebhookRequired
	}

	msgType := strings.ToLower(strings.TrimSpace(in.MsgType))
	switch msgType {
	case "", "markdown", "text":
	default:
		return nil, fmt.Errorf("msgtype must be text or markdown")
	}
	if msgType == "" {
		if wantAt {
			msgType = "text"
		} else {
			msgType = "markdown"
		}
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "群消息"
	}
	body := appendAtTokens(text, atIDs, in.AtAll)

	out := &SendGroupMessageResult{
		ConversationID: chat.ConversationID,
		MsgType:        msgType,
		AtUserIDs:      atIDs,
		AtAll:          in.AtAll,
	}
	if webhook != "" {
		err = replyWebhook(ctx, webhook, webhookReply{
			Title:     title,
			Text:      body,
			MsgType:   msgType,
			AtUserIDs: atIDs,
			AtAll:     in.AtAll,
		})
		if err != nil {
			return nil, err
		}
		out.Channel = "session_webhook"
		return out, nil
	}
	if b.api == nil {
		return nil, ErrDingTalkAPI
	}
	if err := b.api.sendGroupMarkdown(ctx, chat.ConversationID, title, body); err != nil {
		return nil, err
	}
	out.Channel = "org_group_send"
	return out, nil
}

func (b *Bot) resolveGroupChat(chatID *uuid.UUID, conversationID string) (*model.DingTalkChat, error) {
	if b.db == nil {
		return nil, gorm.ErrRecordNotFound
	}
	var row model.DingTalkChat
	switch {
	case chatID != nil && *chatID != uuid.Nil:
		if err := b.db.Where("id = ?", *chatID).First(&row).Error; err != nil {
			return nil, err
		}
	case strings.TrimSpace(conversationID) != "":
		if err := b.db.Where("conversation_id = ?", strings.TrimSpace(conversationID)).First(&row).Error; err != nil {
			return nil, err
		}
	default:
		return nil, ErrGroupMessageTarget
	}
	if !isGroup(row.ConversationType) {
		return nil, ErrNotGroupChat
	}
	return &row, nil
}

// appendAtTokens 按钉钉约定在正文中补上 @userid / @所有人。
func appendAtTokens(text string, atUserIDs []string, atAll bool) string {
	text = strings.TrimRight(text, "\n")
	var extras []string
	if atAll && !strings.Contains(text, "@所有人") {
		extras = append(extras, "@所有人")
	}
	for _, id := range uniqueNonEmpty(atUserIDs) {
		token := "@" + id
		if strings.Contains(text, token) {
			continue
		}
		extras = append(extras, token)
	}
	if len(extras) == 0 {
		return text
	}
	if text == "" {
		return strings.Join(extras, " ")
	}
	return text + "\n\n" + strings.Join(extras, " ")
}
