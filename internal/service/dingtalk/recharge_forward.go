package dingtalk

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/webapp/go-app/ai-agent/internal/model"
	"github.com/webapp/go-app/ai-agent/internal/service/letui"
	"go.uber.org/zap"
)

const rechargeForwardFailText = "调用失败，请稍后重试。"

// rechargeCall 可替换 HTTP 调用，测试用。
var rechargeCall = letui.Call

// rechargeForwardResult 三方转发接口返回。
type rechargeForwardResult struct {
	StatusCode int    `json:"StatusCode"`
	DoResult   string `json:"DoResult"`
	UseTime    int    `json:"UseTime"`
}

// parseRechargeForward 解析三方正文。StatusCode=0 时 ok=true，ack 文案用 DoResult。
func parseRechargeForward(raw string) (ok bool, doResult string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false, ""
	}
	var r rechargeForwardResult
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return false, ""
	}
	if r.StatusCode != 0 {
		return false, strings.TrimSpace(r.DoResult)
	}
	return true, strings.TrimSpace(r.DoResult)
}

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
// 先调三方，再按 StatusCode 回一条；调用完成前不回复。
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
		_ = b.failReply(ctx, data, rechargeForwardFailText, tr)
		return true
	}

	if conv != nil && b.db != nil && strings.TrimSpace(query) != "" {
		userMsg := model.Message{ConversationID: conv.ID, Role: "user", Content: query}
		if err := b.db.Create(&userMsg).Error; err != nil && b.log != nil {
			b.log.Warn("persist recharge user message", zap.Error(err), zap.String("request_id", requestID))
		}
	}

	call := rechargeCall
	if call == nil {
		call = letui.Call
	}
	raw, callErr := call(ctx, ep, payload)
	ok, doResult := false, ""
	if callErr == nil {
		ok, doResult = parseRechargeForward(raw)
	}
	detail := map[string]any{
		"ok":        ok,
		"body":      previewText(raw, b.previewMax),
		"do_result": doResult,
	}
	if callErr != nil {
		detail["error"] = callErr.Error()
		if b.log != nil {
			b.log.Warn("recharge forward call", zap.Error(callErr), zap.String("request_id", requestID))
		}
	}
	if ok {
		// StatusCode=0：静默受理，不向钉钉发回执。
		detail["silent"] = true
		if tr != nil {
			tr.reply = doResult
			if tr.reply == "" {
				tr.reply = "silent_ack"
			}
		}
		b.recordStep(tr, stepLLMRequest, eventRechargeForward, detail,
			zap.Bool("ok", true),
			zap.Bool("silent", true),
			zap.String("do_result", doResult),
		)
		return true
	}
	detail["reply"] = rechargeForwardFailText
	b.recordStep(tr, stepLLMRequest, eventRechargeForward, detail,
		zap.Bool("ok", false),
		zap.String("reply", rechargeForwardFailText),
	)
	_ = b.failReply(ctx, data, rechargeForwardFailText, tr)
	return true
}
