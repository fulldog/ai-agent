package dingtalk

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/model"
	"github.com/webapp/go-app/ai-agent/internal/service/letui"
	"go.uber.org/zap"
)

// rechargeForwardAsync 为 false 时同步执行转发（仅测试）。
var rechargeForwardAsync = true

// rechargeCall 可替换 HTTP 调用，测试用。
var rechargeCall = letui.Call

// RechargeForwardInput 包装器入参：清洗后的正文 + 本轮钉钉回调。
type RechargeForwardInput struct {
	RequestID string
	Query     string
	Data      *botCallback
}
type WxCallbackReqData struct {
	AtUserList []string `json:"at_user_list"`
	FromWxid   string   `json:"from_wxid"`
	IsPc       int      `json:"is_pc"`
	Msg        string   `json:"msg"`
	Msgid      string   `json:"msgid"`
	RoomWxid   string   `json:"room_wxid"`
	Timestamp  int64    `json:"timestamp"`
	ToWxid     string   `json:"to_wxid"`
	WxType     int      `json:"wx_type"`
	RawMsg     string   `json:"raw_msg"`
	Wxid       string   `json:"wxid"`
}
type WxCallbackReq struct {
	Data           WxCallbackReqData `json:"data"`
	Type           string            `json:"type"`
	ClientId       int               `json:"client_id"`
	Wxid           string            `json:"wxid"`
	RequestHost    string            `json:"request_host"`
	WxName         string            `json:"wx_name"`
	SessionWebhook string            `json:"SessionWebhook"`
}

// WrapRechargePayload 把入站消息包装成三方 POST body。
//
// 正式字段约定待定；下面是目标包装伪代码，当前只发最小可转发占位 JSON：
func WrapRechargePayload(in RechargeForwardInput) ([]byte, error) {
	if in.Data == nil {
		return nil, fmt.Errorf("data is nil")
	}
	// 占位实现：打通转发链路；字段全集按上方伪代码补齐。
	return json.Marshal(WxCallbackReq{
		Data: WxCallbackReqData{
			AtUserList: []string{in.Data.RobotCode},
			FromWxid:   in.Data.SenderUnionID,
			IsPc:       1,
			Msg:        in.Data.Text.Content,
			Msgid:      in.Data.MsgID,
			RoomWxid:   in.Data.ConversationID,
			Timestamp:  time.Now().Unix(),
			ToWxid:     in.Data.SenderUnionID,
			WxType:     10,
			RawMsg:     in.Data.RawJSON,
			Wxid:       in.Data.RobotCode,
		},
		Type:           "MT_RECV_TEXT_MSG",
		Wxid:           in.Data.RobotCode,
		SessionWebhook: in.Data.SessionWebhook,
	})
}

// chatRechargeEndpoint 读群档案充值开关与凭证。
func (b *Bot) chatRechargeEndpoint(conversationID string) letui.Endpoint {
	ep := letui.Endpoint{UnconfiguredText: letui.GroupUnconfiguredText}
	if b == nil || b.db == nil {
		return ep
	}
	cid := strings.TrimSpace(conversationID)
	if cid == "" {
		return ep
	}
	var row model.DingTalkChat
	if err := b.db.Where("conversation_id = ?", cid).First(&row).Error; err != nil {
		return ep
	}
	ep.Enabled = row.RechargeEnabled
	ep.API = row.RechargeAPI
	ep.Token = row.RechargeToken
	return ep
}

// tryRechargeForward 充值群早退：包装后转发三方，跳过 RAG/LLM。
// 返回 true 表示本轮已处理完毕，调用方应直接 return。
func (b *Bot) tryRechargeForward(ctx context.Context, data *botCallback, tr *msgTrace, conv *model.Conversation, query string) bool {
	if b == nil || data == nil {
		return false
	}
	ep := b.chatRechargeEndpoint(data.ConversationID)
	if !ep.Enabled {
		return false
	}

	requestID := ""
	if tr != nil {
		requestID = tr.requestID
	}
	if requestID == "" {
		requestID = strings.TrimSpace(data.MsgID)
	}

	b.recordStep(tr, stepRAG, eventRechargeForward, map[string]any{
		"recharge_enabled": true,
		"recharge_ready":   ep.Ready(),
		"query":            query,
	},
		zap.Bool("recharge_ready", ep.Ready()),
		zap.String("query", query),
	)

	if tr != nil {
		tr.outcome = "recharge_forward"
		tr.status = 200
	}

	if !ep.Ready() {
		msg := strings.TrimSpace(ep.UnconfiguredText)
		if msg == "" {
			msg = letui.GroupUnconfiguredText
		}
		_ = b.failReply(ctx, data, msg, tr)
		return true
	}

	payload, err := WrapRechargePayload(RechargeForwardInput{
		RequestID: requestID,
		Query:     query,
		Data:      data,
	})
	if err != nil {
		if b.log != nil {
			b.log.Error("wrap recharge payload", zap.Error(err), zap.String("request_id", requestID))
		}
		_ = b.failReply(ctx, data, "组装充值请求失败，请稍后重试。", tr)
		return true
	}

	if conv != nil && b.db != nil && strings.TrimSpace(query) != "" {
		userMsg := model.Message{ConversationID: conv.ID, Role: "user", Content: query}
		if err := b.db.Create(&userMsg).Error; err != nil && b.log != nil {
			b.log.Warn("persist recharge user message", zap.Error(err), zap.String("request_id", requestID))
		}
	}

	ack := letui.AckText("内部")
	b.persistOutbound(tr, ack)
	if err := b.sendOutbound(ctx, data, ack); err != nil && b.log != nil {
		b.log.Warn("recharge ack outbound", zap.Error(err), zap.String("request_id", requestID))
	}

	openConv := strings.TrimSpace(data.ConversationID)
	staff := strings.TrimSpace(data.SenderStaffID)
	webhook := strings.TrimSpace(data.SessionWebhook)
	var convID uuid.UUID
	if conv != nil {
		convID = conv.ID
	}
	run := func() {
		b.forwardRecharge(ep, payload, requestID, openConv, staff, webhook, convID)
	}
	if rechargeForwardAsync {
		go run()
	} else {
		run()
	}
	return true
}

func (b *Bot) forwardRecharge(ep letui.Endpoint, payload []byte, requestID, openConv, staff, webhook string, convID uuid.UUID) {
	defer func() {
		if rec := recover(); rec != nil && b != nil && b.log != nil {
			b.log.Error("recharge forward panic", zap.Any("panic", rec), zap.String("request_id", requestID))
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), letui.Timeout)
	defer cancel()

	call := rechargeCall
	if call == nil {
		call = letui.Call
	}
	raw, err := call(ctx, ep, payload)
	text := strings.TrimSpace(raw)
	mobile := ""
	if err != nil {
		text = "调用充值服务失败：" + err.Error()
		if b != nil && b.log != nil {
			b.log.Warn("recharge forward call", zap.Error(err), zap.String("request_id", requestID))
		}
	} else {
		mobile = letui.ExtractMobile(raw)
		if text == "" {
			text = "充值服务没有返回可展示的结果。"
		}
	}
	if b == nil {
		return
	}
	if err := b.deliverLetui(ctx, openConv, staff, webhook, letui.Delivery{Text: text, Mobile: mobile}); err != nil && b.log != nil {
		b.log.Error("recharge forward deliver", zap.Error(err), zap.String("request_id", requestID))
	}
}
