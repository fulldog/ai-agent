package dingtalk

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/model"
	"github.com/webapp/go-app/ai-agent/internal/service/letui"
	"go.uber.org/zap"
)

// letuiRequest 用本轮钉钉群档案上的充值开关、地址和 Token 组装二段式请求。
// release 要在第一段回复已经发出后再调用。
func (b *Bot) letuiRequest(data *botCallback, convID uuid.UUID, provider, modelName string) (*letui.Request, func()) {
	ep := letui.Endpoint{UnconfiguredText: letui.GroupUnconfiguredText}
	openConv, staff, webhook := "", "", ""
	if data != nil {
		openConv = strings.TrimSpace(data.ConversationID)
		staff = strings.TrimSpace(data.SenderStaffID)
		webhook = strings.TrimSpace(data.SessionWebhook)
		if b != nil && b.db != nil && openConv != "" {
			var row model.DingTalkChat
			if err := b.db.Where("conversation_id = ?", openConv).First(&row).Error; err == nil {
				ep.Enabled = row.RechargeEnabled
				ep.API = row.RechargeAPI
				ep.Token = row.RechargeToken
			}
		}
	}
	wait, release := letui.HoldTurn()
	req := &letui.Request{
		Endpoint: ep,
		Provider: provider,
		Model:    modelName,
		Wait:     wait,
		Deliver: func(ctx context.Context, d letui.Delivery) error {
			sendErr := b.deliverLetui(ctx, openConv, staff, webhook, d)
			if b != nil && b.chat != nil && convID != uuid.Nil {
				if err := b.chat.AppendAssistant(convID, d.Text); err != nil && b.log != nil {
					b.log.Error("letui persist", zap.Error(err), zap.String("conversation_id", convID.String()))
				}
			}
			return sendErr
		},
	}
	return req, release
}

type letuiOutbound struct {
	Webhook     string
	OpenConv    string
	StaffID     string
	Mobile      string
	Text        string
	PostWebhook func(ctx context.Context, webhook string, reply webhookReply) error
	PostOrg     func(ctx context.Context, openConv, title, text string) error
}

// deliverLetuiPhase2 先走 sessionWebhook（可高亮 @），失败再走 OrgGroupSend。
// 优先用三方返回的手机号 atMobiles；没有手机号再用 staffId。
// 主动群发正文仍带 @标记（官方主动群发不能蓝字 @，但能把结果发出去）。
func deliverLetuiPhase2(ctx context.Context, in letuiOutbound) (string, error) {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return "", ErrGroupMessageText
	}
	mobile := strings.TrimSpace(in.Mobile)
	atIDs := uniqueNonEmpty([]string{in.StaffID})
	atMobiles := uniqueNonEmpty([]string{mobile})
	body := text
	if len(atMobiles) > 0 {
		body = appendAtTokens(body, atMobiles, false)
		atIDs = nil // 有手机号时优先手机号蓝字 @，避免混用
	} else {
		body = appendAtTokens(body, atIDs, false)
	}
	const title = "充值结果"
	webhook := strings.TrimSpace(in.Webhook)
	var webhookErr error
	if webhook != "" && in.PostWebhook != nil {
		webhookErr = in.PostWebhook(ctx, webhook, webhookReply{
			Title:     title,
			Text:      body,
			MsgType:   "text",
			AtUserIDs: atIDs,
			AtMobiles: atMobiles,
		})
		if webhookErr == nil {
			return "session_webhook", nil
		}
	}
	if in.PostOrg == nil {
		if webhookErr != nil {
			return "", webhookErr
		}
		return "", ErrDingTalkAPI
	}
	if err := in.PostOrg(ctx, strings.TrimSpace(in.OpenConv), title, body); err != nil {
		if webhookErr != nil {
			return "", fmt.Errorf("%v；主动群发也失败：%w", webhookErr, err)
		}
		return "", err
	}
	return "org_group_send", nil
}

func (b *Bot) deliverLetui(ctx context.Context, openConv, staff, webhook string, d letui.Delivery) error {
	_, err := deliverLetuiPhase2(ctx, letuiOutbound{
		Webhook:  webhook,
		OpenConv: openConv,
		StaffID:  staff,
		Mobile:   d.Mobile,
		Text:     d.Text,
		PostWebhook: func(ctx context.Context, webhook string, reply webhookReply) error {
			err := replyWebhook(ctx, webhook, reply)
			if err != nil && b != nil && b.log != nil {
				b.log.Warn("letui webhook failed, fallback org send", zap.Error(err))
			}
			return err
		},
		PostOrg: func(ctx context.Context, openConv, title, text string) error {
			if b == nil || b.api == nil {
				return ErrDingTalkAPI
			}
			return b.api.sendGroupMarkdown(ctx, openConv, title, text)
		},
	})
	return err
}
