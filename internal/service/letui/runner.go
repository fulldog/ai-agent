package letui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/service/llm"
	"go.uber.org/zap"
)

const polishSystem = "你是乐推充值小助手。把三方接口返回整理成给用户的短回复：先给结论，不要开场白，不要编造接口里没有的信息。失败就说明原因。不要输出手机号字段。"

// Delivery 第二段回执。Mobile 来自三方 JSON 的 Mobile/mobile，钉钉用 atMobiles 蓝字 @。
type Delivery struct {
	Text   string
	Mobile string
}

// DeliverFunc 把第二段正文交给渠道。
type DeliverFunc func(ctx context.Context, d Delivery) error

// Request 本轮二段式上下文，由钉钉或控制台在调用工具前注入。
type Request struct {
	Endpoint Endpoint
	Provider string
	Model    string
	// Deliver 把第二段正文交给渠道。钉钉负责 @ 与发送，控制台负责落库。
	Deliver DeliverFunc
	// Wait 在第一段回复完成前按住第二段。为空则结果一到就投递。
	Wait    func(context.Context)
	release func()
	owned   bool
}

// Job 一次已受理的乐推操作。任务只活在内存里，进程重启后在途任务不会恢复。
type Job struct {
	ID        string
	RequestID string
	Keyword   string
	Data      json.RawMessage
	Endpoint  Endpoint
	Provider  string
	Model     string
	Deliver   DeliverFunc
	Wait      func(context.Context)
}

// Runner 后台调用充值接口、润色并投递第二段回复。
type Runner struct {
	pool *llm.Pool
	log  *zap.Logger
	// Call 可替换 HTTP，测试用。为空时用 Call。
	Call func(ctx context.Context, ep Endpoint, payload []byte) (string, error)
}

func NewRunner(pool *llm.Pool, log *zap.Logger) *Runner {
	if log == nil {
		log = zap.NewNop()
	}
	return &Runner{pool: pool, log: log}
}

// AckText 第一段固定回执。keyword 为空时用「充值」。
func AckText(keyword string) string {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		keyword = "充值"
	}
	return "已收到诉求：正在调用" + keyword + "服务，请稍后并留意后续信息~"
}

// Submit 立刻返回任务号，并在后台执行第二段。
func (r *Runner) Submit(job Job) string {
	if strings.TrimSpace(job.ID) == "" {
		job.ID = uuid.NewString()
	}
	if r == nil {
		return job.ID
	}
	go r.run(job)
	return job.ID
}

func (r *Runner) run(job Job) {
	defer func() {
		if rec := recover(); rec != nil {
			r.log.Error("letui job panic", zap.Any("panic", rec), zap.String("job_id", job.ID), zap.String("request_id", job.RequestID))
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), Timeout+30*time.Second)
	defer cancel()
	out := r.outcome(ctx, job)
	if job.Wait != nil {
		job.Wait(context.Background())
	}
	if job.Deliver == nil {
		r.log.Warn("letui result dropped: no deliver", zap.String("job_id", job.ID), zap.String("request_id", job.RequestID))
		return
	}
	if err := job.Deliver(ctx, out); err != nil {
		r.log.Error("letui deliver", zap.Error(err), zap.String("job_id", job.ID), zap.String("request_id", job.RequestID))
	}
}

func (r *Runner) outcome(ctx context.Context, job Job) Delivery {
	if !job.Endpoint.Ready() {
		msg := strings.TrimSpace(job.Endpoint.UnconfiguredText)
		if msg == "" {
			msg = GroupUnconfiguredText
		}
		return Delivery{Text: msg}
	}
	data := bytes.TrimSpace(job.Data)
	if !json.Valid(data) {
		data = []byte("[]")
	}
	payload, err := json.Marshal(map[string]any{
		"request_id": job.RequestID,
		"data":       json.RawMessage(data),
	})
	if err != nil {
		return Delivery{Text: "调用充值服务失败：无法组装请求"}
	}
	call := r.Call
	if call == nil {
		call = Call
	}
	raw, err := call(ctx, job.Endpoint, payload)
	if err != nil {
		return Delivery{Text: r.polish(ctx, job, "调用充值服务失败："+err.Error())}
	}
	mobile := ExtractMobile(raw)
	return Delivery{Text: r.polish(ctx, job, raw), Mobile: mobile}
}

// ExtractMobile 从三方 JSON 里取 Mobile/mobile。支持顶层或常见嵌套。
func ExtractMobile(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return ""
	}
	if m := mobileFromMap(obj); m != "" {
		return m
	}
	for _, key := range []string{"data", "result", "Result", "Data"} {
		nested, ok := obj[key].(map[string]any)
		if !ok {
			continue
		}
		if m := mobileFromMap(nested); m != "" {
			return m
		}
	}
	return ""
}

func mobileFromMap(obj map[string]any) string {
	for _, key := range []string{"Mobile", "mobile", "MOBILE"} {
		switch v := obj[key].(type) {
		case string:
			if m := normalizeMobile(v); m != "" {
				return m
			}
		case float64:
			s := fmt.Sprintf("%.0f", v)
			if m := normalizeMobile(s); m != "" {
				return m
			}
		case json.Number:
			if m := normalizeMobile(v.String()); m != "" {
				return m
			}
		}
	}
	return ""
}

func normalizeMobile(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) < 7 {
		return ""
	}
	return out
}

func (r *Runner) polish(ctx context.Context, job Job, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "充值服务没有返回可展示的结果。"
	}
	if r == nil || r.pool == nil {
		return raw
	}
	client, _, modelName, err := r.pool.Resolve(job.Provider, job.Model)
	if err != nil || client == nil {
		return raw
	}
	pctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	resp, err := client.Chat(pctx, llm.ChatRequest{
		Model: modelName,
		Messages: []llm.Message{
			{Role: "system", Content: polishSystem},
			{Role: "user", Content: fmt.Sprintf("操作：%s\n接口返回：\n%s", job.Keyword, raw)},
		},
		Temperature: 0.2,
		MaxTokens:   512,
	})
	if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
		return raw
	}
	return strings.TrimSpace(resp.Content)
}
