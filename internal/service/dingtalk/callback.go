package dingtalk

import (
	"encoding/json"
	"strings"
)

// botCallback is the JSON payload of Stream topic /v1.0/im/bot/messages/get.
// See https://open.dingtalk.com/document/orgapp/receive-message
type botCallback struct {
	ConversationID string `json:"conversationId"`
	MsgID          string `json:"msgId"`
	SenderNick     string `json:"senderNick"`
	SenderStaffID  string `json:"senderStaffId"`
	// SenderUnionID 外部群外部成员常无 senderStaffId，用 unionId 做会话隔离。
	SenderUnionID     string       `json:"senderUnionId"`
	ConversationType  string       `json:"conversationType"`
	ConversationTitle string       `json:"conversationTitle"`
	IsInAtList        flexibleBool `json:"isInAtList"`
	AtUsers           []botAtUser  `json:"atUsers"`
	SessionWebhook    string       `json:"sessionWebhook"`
	Text              botText      `json:"text"`
	MsgType           string       `json:"msgtype"`
	// RobotCode 机器人编码，企业内部应用通常等于 Client ID。
	RobotCode string `json:"robotCode"`
	// ChatbotUserID 机器人在本条回调里的加密用户 ID（常与 atUsers 中机器人项一致）。
	ChatbotUserID string `json:"chatbotUserId"`
	// ChatbotCorpID 机器人所属企业 corpId。
	ChatbotCorpID string `json:"chatbotCorpId"`
	// RawJSON 入站原始报文（解析后的对象 JSON，不含外层字符串转义）。不参与反序列化。
	RawJSON string `json:"-"`
}

type botAtUser struct {
	DingTalkID string `json:"dingtalkId"`
	StaffID    string `json:"staffId"`
}

type botText struct {
	Content string `json:"content"`
}

// flexibleBool accepts JSON bool, 0/1, or "true"/"false" from DingTalk payloads.
type flexibleBool bool

func (b *flexibleBool) UnmarshalJSON(raw []byte) error {
	if b == nil {
		return nil
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		*b = false
		return nil
	}
	var v bool
	if err := json.Unmarshal(raw, &v); err == nil {
		*b = flexibleBool(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		*b = n.String() != "0"
		return nil
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		switch strings.ToLower(strings.TrimSpace(str)) {
		case "true", "1", "yes":
			*b = true
		default:
			*b = false
		}
		return nil
	}
	*b = false
	return nil
}

func (d *botCallback) inAtList() bool {
	return d != nil && bool(d.IsInAtList)
}

// senderUID 会话主键：优先本企业 userId（senderStaffId），否则用 senderUnionId。
// unionId 不能用于钉钉蓝字 @ / 多数 OpenAPI userIds，出站 @ 仍只看 SenderStaffID。
func senderUID(data *botCallback) string {
	if data == nil {
		return ""
	}
	if uid := strings.TrimSpace(data.SenderStaffID); uid != "" {
		return uid
	}
	return strings.TrimSpace(data.SenderUnionID)
}

func isBotMention(data *botCallback) bool {
	if data == nil {
		return false
	}
	if !isGroup(data.ConversationType) {
		return true
	}
	if data.inAtList() {
		return true
	}
	return len(data.AtUsers) > 0
}
