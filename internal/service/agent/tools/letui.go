package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/webapp/go-app/ai-agent/internal/service/letui"
	"github.com/webapp/go-app/ai-agent/internal/service/llm"
)

// NameLetuiAssistant 乐推充值小助手工具名。
const NameLetuiAssistant = "letui_assistant"

// LetuiAnalyzeFunc 把自然语言交给意图分析，返回固定 JSON 字符串。
type LetuiAnalyzeFunc func(ctx context.Context, text, requestID string) (string, error)

// LetuiAssistant 包装意图分析：充值、退币、转账、授权、封停、查余额、复制账户。
type LetuiAssistant struct {
	Analyze LetuiAnalyzeFunc
	// Submit 受理成功后投递后台任务。为空时不进入二段式。
	Submit func(letui.Job) string
}

func (LetuiAssistant) Name() string { return NameLetuiAssistant }

func (LetuiAssistant) Spec() llm.ToolSpec {
	return llm.ToolSpec{
		Type: "function",
		Function: llm.ToolSpecFunc{
			Name: NameLetuiAssistant,
			Description: "乐推充值小助手。用户消息涉及充值、退币、转账、授权、封停、查余额、复制账户时必须调用；" +
				"把原文交给工具解析操作意图，不要自行拆账户或金额。解析成功时立刻返回受理回执，不要等待外部充值结果。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"text": map[string]any{
						"type":        "string",
						"description": "用户原文；可去掉 @提及，保留账户、金额与操作关键字",
					},
				},
				"required": []string{"text"},
			},
		},
	}
}

func (t LetuiAssistant) Exec(ctx context.Context, args json.RawMessage, env *Env) (string, error) {
	if t.Analyze == nil {
		return "", fmt.Errorf("乐推充值小助手未就绪")
	}
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("参数无效: %w", err)
	}
	text := strings.TrimSpace(p.Text)
	if text == "" && env != nil {
		text = strings.TrimSpace(env.RAGQuery)
	}
	if text == "" {
		return "", fmt.Errorf("text 不能为空")
	}
	requestID := ""
	if env != nil {
		requestID = env.RequestID
	}
	out, err := t.Analyze(ctx, text, requestID)
	if err != nil {
		return "", err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return "", fmt.Errorf("意图分析无结果")
	}
	return t.accept(out, env), nil
}

// accept 仅在 code=0 且本轮已注入二段式时改写成受理回执，并投递后台任务。
func (t LetuiAssistant) accept(raw string, env *Env) string {
	if t.Submit == nil || env == nil || env.Letui == nil {
		return raw
	}
	var parsed struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || parsed.Code != 0 {
		return raw
	}
	keyword := letuiKeywordOf(parsed.Data)
	req := env.Letui
	jobID := t.Submit(letui.Job{
		RequestID: env.RequestID,
		Keyword:   keyword,
		Data:      parsed.Data,
		Endpoint:  req.Endpoint,
		Provider:  req.Provider,
		Model:     req.Model,
		Deliver:   req.Deliver,
		Wait:      req.Wait,
	})
	data := parsed.Data
	if !json.Valid(data) {
		data = []byte("[]")
	}
	body, err := json.Marshal(map[string]any{
		"code":   0,
		"phase":  "accepted",
		"msg":    letui.AckText(keyword),
		"job_id": jobID,
		"data":   json.RawMessage(data),
	})
	if err != nil {
		return raw
	}
	return string(body)
}

func letuiKeywordOf(raw json.RawMessage) string {
	var items []struct {
		KeyWordTypeStr string `json:"KeyWordTypeStr"`
	}
	if json.Unmarshal(raw, &items) == nil {
		for _, item := range items {
			if keyword := strings.TrimSpace(item.KeyWordTypeStr); keyword != "" {
				return keyword
			}
		}
	}
	return "充值"
}

var (
	letuiKeyword = []string{
		"充值", "退币", "退款", "转账", "尽可能退", "全部退款", "全额退",
		"全部转账", "全额转账", "各充", "各退", "查余额", "永久封停",
		"确认封停", "取消封停", "复制任务", "复制账户", "授权",
	}
	letuiAuthCode = regexp.MustCompile(`(?i)\bWXSQ\d{4}\b`)
	// 账户（≥8 位字母数字）紧跟充/退，覆盖「12345678充100」。
	letuiAccountOp = regexp.MustCompile(`(?i)[a-z0-9]{8,}\s*(充|退)\s*\d`)
	// 「账户转金额到账户」定额转账口语。
	letuiTransferOp = regexp.MustCompile(`(?i)[a-z0-9]{8,}\s*转\s*\d`)
)

// LooksLikeLetuiMessage 粗判本轮是否像乐推账户操作，用于首轮强制调用本工具。
func LooksLikeLetuiMessage(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" {
		return false
	}
	for _, k := range letuiKeyword {
		if strings.Contains(s, k) {
			return true
		}
	}
	if strings.Contains(s, "复制") && (strings.Contains(s, "账户") || strings.Contains(s, "任务")) {
		return true
	}
	if letuiAuthCode.MatchString(s) {
		return true
	}
	return letuiAccountOp.MatchString(s) || letuiTransferOp.MatchString(s)
}
