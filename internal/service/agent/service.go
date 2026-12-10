package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/config"
	"github.com/webapp/go-app/ai-agent/internal/metrics"
	"github.com/webapp/go-app/ai-agent/internal/model"
	"github.com/webapp/go-app/ai-agent/internal/service/agent/tools"
	"github.com/webapp/go-app/ai-agent/internal/service/dbconn"
	"github.com/webapp/go-app/ai-agent/internal/service/filegen"
	"github.com/webapp/go-app/ai-agent/internal/service/letui"
	"github.com/webapp/go-app/ai-agent/internal/service/llm"
	"github.com/webapp/go-app/ai-agent/internal/service/llmog"
	"github.com/webapp/go-app/ai-agent/internal/service/rag"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Event struct {
	Type    string         `json:"type"` // tool_call|tool_result|delta|done|error
	Payload map[string]any `json:"payload"`
}

type Service struct {
	db       *gorm.DB
	cfg      *config.Config
	pool     *llm.Pool
	rag      *rag.Service
	registry *tools.Registry
	llmLog   *zap.Logger // 完整 prompt/回复 → logs/llm-*.log
}

func New(db *gorm.DB, cfg *config.Config, pool *llm.Pool, ragSvc *rag.Service, llmLog *zap.Logger, bizDB *dbconn.Client, files *filegen.Store) *Service {
	if llmLog == nil {
		llmLog = zap.NewNop()
	}
	reg := tools.Default()
	if bizDB != nil {
		reg = tools.WithDBConn(bizDB)
	}
	reg.SetFileStore(files)
	return &Service{
		db:       db,
		cfg:      cfg,
		pool:     pool,
		rag:      ragSvc,
		registry: reg,
		llmLog:   llmLog,
	}
}

// SetLetuiAnalyze 挂上乐推充值小助手（意图分析）。
func (s *Service) SetLetuiAnalyze(analyze tools.LetuiAnalyzeFunc) {
	if s == nil || s.registry == nil {
		return
	}
	s.registry.SetLetuiAnalyze(analyze)
}

// SetLetuiSubmit 挂上乐推二段式任务投递。
func (s *Service) SetLetuiSubmit(submit func(letui.Job) string) {
	if s == nil || s.registry == nil {
		return
	}
	s.registry.SetLetuiSubmit(submit)
}

func (s *Service) letuiRequest(in RunInput) *letui.Request {
	if in.Letui != nil {
		return letui.BindTurn(in.Letui)
	}
	if s == nil || in.ConversationID == nil || *in.ConversationID == uuid.Nil {
		return nil
	}
	conversationID := *in.ConversationID
	req := letui.ConsoleUnbound(in.Provider, in.Model, func(ctx context.Context, d letui.Delivery) error {
		return appendAssistantMessage(s.db, conversationID, d.Text)
	})
	return letui.BindTurn(req)
}

func appendAssistantMessage(db *gorm.DB, conversationID uuid.UUID, content string) error {
	if db == nil || conversationID == uuid.Nil {
		return fmt.Errorf("会话无效")
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return fmt.Errorf("消息正文不能为空")
	}
	return db.Create(&model.Message{
		ConversationID: conversationID,
		Role:           "assistant",
		Content:        content,
	}).Error
}

type RunInput struct {
	ConversationID *uuid.UUID
	UID            string
	Admin          bool
	Input          string
	Provider       string
	Model          string
	MaxSteps       int
	Tools          []string
	CorpusID       *uuid.UUID
	CorpusIDs      []uuid.UUID
	TopK           int
	RAGHits        []rag.Hit
	EnableSearch   bool
	PrefixPrompt   string
	// PrefixSkipsQuery 群前置提示词原文含「不要查库」时为 true，首轮不强制 function call。
	PrefixSkipsQuery bool
	// Dictionary 当前钉钉会话配置的数据字典语料原文。空则 dbconn schema 实时读库。
	Dictionary string
	// SkipRAG 为 true 时不预检索，knowledge_search 也不查库。
	SkipRAG bool
	// HistoryLimit 非 nil 时作为本轮历史条数；0 表示不带历史。nil 时用 llm.max_history。
	HistoryLimit *int
	// ToolsOnly 为 true 时只用 Tools，不并入 agent.default_tools。空列表表示本轮不挂工具。
	ToolsOnly bool
	// RequireTool 为 true 时，只要挂了工具就强制首轮 function call。
	// 钉钉 web 模式不把摘录写入提示，需要模型自己检索。
	RequireTool bool
	RequestID   string
	Stream      bool
	// Letui 钉钉群充值上下文。为空且带了会话时，按未绑定群充值配置走二段式。
	Letui *letui.Request
	// ForceLetui 为 true 时首轮强制调用 letui_assistant（群开启充值）。
	ForceLetui bool
}

type RunResult struct {
	RunID            uuid.UUID
	MessageID        uuid.UUID
	Output           string
	StepCount        int
	PromptTokens     int
	CompletionTokens int
	Status           string
}

func (s *Service) Run(ctx context.Context, in RunInput, emit func(Event) error) (*RunResult, error) {
	maxSteps := in.MaxSteps
	if maxSteps <= 0 {
		maxSteps = s.cfg.Agent.MaxSteps
	}
	if in.ConversationID != nil {
		var conv model.Conversation
		q := s.db.Where("id = ?", *in.ConversationID)
		if !in.Admin {
			uid := strings.TrimSpace(in.UID)
			if uid == "" {
				return nil, fmt.Errorf("conversation not found")
			}
			q = q.Where("uid = ?", uid)
		}
		if err := q.First(&conv).Error; err != nil {
			return nil, fmt.Errorf("conversation not found")
		}
		if in.CorpusID == nil {
			in.CorpusID = conv.CorpusID
		}
	}
	s.retrieveHits(ctx, &in)
	client, providerName, modelName, err := s.pool.Resolve(in.Provider, in.Model)
	if err != nil {
		return nil, err
	}
	// 控制台等入口强制带上 agent.default_tools。钉钉群 ToolsOnly 时只使用该群勾选的工具。
	var defaults []string
	if s.cfg != nil {
		defaults = s.cfg.Agent.DefaultTools
	}
	var toolNames []string
	if in.ToolsOnly {
		toolNames = append([]string(nil), in.Tools...)
	} else {
		toolNames = tools.MergeNames(defaults, in.Tools)
	}
	toolNames = tools.EnsureLetui(toolNames, in.ForceLetui)

	var history []model.Message
	if in.ConversationID != nil {
		limit, include := HistoryWindow(in.HistoryLimit, s.maxHistory())
		if include {
			rows, herr := s.listRecentMessages(*in.ConversationID, limit)
			if herr != nil {
				return nil, herr
			}
			history = rows
		}
	}

	run := &model.AgentRun{
		UID:            strings.TrimSpace(in.UID),
		ConversationID: in.ConversationID,
		Input:          in.Input,
		Model:          modelName,
		Status:         "running",
		MaxSteps:       maxSteps,
	}
	if err := s.db.Create(run).Error; err != nil {
		return nil, err
	}

	toolSpecs := s.registry.Specs(toolNames)
	if in.ConversationID != nil {
		userMsg := model.Message{ConversationID: *in.ConversationID, Role: "user", Content: in.Input}
		if err := s.db.Create(&userMsg).Error; err != nil {
			return nil, err
		}
	}
	system := mergeAgentSystem(agentSystemPrompt(toolSpecs), sanitizeRAGHits(in.RAGHits))
	if prefix := strings.TrimSpace(in.PrefixPrompt); prefix != "" {
		if system == "" {
			system = prefix
		} else {
			system = prefix + "\n\n" + system
		}
	}
	system = AppendDictionary(system, in.Dictionary)
	if in.ConversationID != nil {
		sqlText, serr := LatestExecutedSQL(s.db, *in.ConversationID)
		if serr != nil && s.llmLog != nil {
			s.llmLog.Warn("load executed sql", zap.Error(serr), zap.String("request_id", in.RequestID))
		} else {
			system = AppendExecutedSQL(system, sqlText)
		}
	}
	msgs := initialMessages(system, history, in.Input)
	enableSearch := in.EnableSearch && strings.EqualFold(providerName, "qwen")
	toolEnv := &tools.Env{
		CorpusID:    in.CorpusID,
		CorpusIDs:   in.CorpusIDs,
		TopK:        in.TopK,
		DefaultTopK: s.cfg.RAG.TopK,
		RAGQuery:    in.Input,
		RAGDisabled: in.SkipRAG,
		RAG:         s.rag,
		Dictionary:  in.Dictionary,
		RequestID:   in.RequestID,
		Letui:       s.letuiRequest(in),
	}
	defer func() {
		if toolEnv.Letui != nil {
			toolEnv.Letui.ReleaseOwned()
		}
	}()
	if in.ConversationID != nil {
		conversationID := *in.ConversationID
		toolEnv.SaveSQL = func(sqlText string) {
			if err := SaveExecutedSQL(s.db, conversationID, sqlText); err != nil {
				s.llmLog.Error("save executed sql", zap.Error(err), zap.String("request_id", in.RequestID))
			}
		}
	}
	promptTokens, completionTokens := 0, 0
	stepIndex := 0
	final := ""
	usedTool := false

	fail := func(err error) (*RunResult, error) {
		metrics.AgentRuns.WithLabelValues("failed").Inc()
		msg := err.Error()
		now := time.Now()
		_ = s.db.Model(run).Updates(map[string]any{
			"status": "failed", "error_message": msg, "finished_at": &now,
			"step_count": stepIndex, "prompt_tokens": promptTokens, "completion_tokens": completionTokens,
		}).Error
		if emit != nil {
			_ = emit(Event{Type: "error", Payload: map[string]any{"message": msg}})
		}
		return &RunResult{RunID: run.ID, Status: "failed", StepCount: stepIndex}, err
	}

	for step := 0; step < maxSteps; step++ {
		start := time.Now()
		var resp *llm.ChatResponse
		var err error
		chatReq := llm.ChatRequest{
			Model: modelName, Messages: msgs, Tools: toolSpecs, EnableSearch: enableSearch,
		}
		// 有可用摘录时不强制调用。摘录为空且挂了 dbconn 时才强制，避免业务问题不查库。
		// web 模式 RequireTool：摘录故意不注入，只要挂了工具就强制首轮调用。
		allowClarify := in.PrefixSkipsQuery || in.SkipRAG
		forceTool := !usedTool && ForceFirstToolCall(toolSpecs, in.RAGHits, in.Input, allowClarify, in.RequireTool, in.ForceLetui)
		if forceTool {
			chatReq.ToolChoice = FirstToolChoice(toolSpecs, in.ForceLetui)
		}
		// 强制调用时不把正文 delta 推到钉钉：否则「未启用工具」会先刷到卡片。
		suppressDelta := forceTool
		streamEmit := func(ev llm.StreamEvent) error {
			if suppressDelta || ev.Content == "" || emit == nil {
				return nil
			}
			return emit(Event{Type: "delta", Payload: map[string]any{"content": ev.Content}})
		}
		if in.Stream {
			resp, err = client.ChatStream(ctx, chatReq, streamEmit)
		} else {
			resp, err = client.Chat(ctx, chatReq)
		}
		// 部分网关不支持强制 tool_choice，回退为 auto。
		if err != nil && llm.HasToolChoice(chatReq.ToolChoice) {
			s.llmLog.Warn("retry agent step without tool_choice", zap.Error(err))
			chatReq.ToolChoice = nil
			if in.Stream {
				resp, err = client.ChatStream(ctx, chatReq, streamEmit)
			} else {
				resp, err = client.Chat(ctx, chatReq)
			}
		}
		status := "ok"
		errMsg := ""
		if err != nil {
			status = "error"
			errMsg = err.Error()
		}
		pt, ct := 0, 0
		if resp != nil {
			pt, ct = resp.PromptTokens, resp.CompletionTokens
			promptTokens += pt
			completionTokens += ct
		}
		respContent := ""
		finishReason := ""
		var toolCalls any
		reqMsgs := append([]llm.Message(nil), msgs...)
		if resp != nil {
			respContent = resp.Content
			finishReason = resp.FinishReason
			if len(resp.ToolCalls) > 0 {
				toolCalls = resp.ToolCalls
			}
		}
		llmog.Save(s.db, s.llmLog, &model.LLMCallLog{
			RequestID: in.RequestID, ConversationID: in.ConversationID, AgentRunID: &run.ID,
			Provider: providerName, Model: modelName, Stream: in.Stream, Status: status,
			PromptTokens: pt, CompletionTokens: ct, LatencyMs: time.Since(start).Milliseconds(),
			RequestSummary: fmt.Sprintf("agent_step=%d tools=%d", step, len(toolSpecs)), ErrorMessage: errMsg,
		}, &llmog.Payload{
			Messages: reqMsgs, Response: respContent, ToolCalls: toolCalls, FinishReason: finishReason,
		})
		if err != nil {
			return fail(err)
		}
		metrics.AgentSteps.Inc()
		stepIndex++
		_ = s.db.Create(&model.AgentStep{
			RunID: run.ID, StepIndex: stepIndex, Kind: "llm",
			OutputText: resp.Content, InputJSON: "{}",
		}).Error

		if len(resp.ToolCalls) == 0 {
			final = resp.Content
			break
		}
		usedTool = true

		msgs = append(msgs, llm.Message{Role: "assistant", Content: resp.Content, ToolCalls: resp.ToolCalls})
		for _, tc := range resp.ToolCalls {
			if emit != nil {
				_ = emit(Event{Type: "tool_call", Payload: map[string]any{
					"id": tc.ID, "name": tc.Function.Name, "arguments": tc.Function.Arguments,
				}})
			}
			result, toolErr := s.registry.Exec(ctx, tc.Function.Name, tc.Function.Arguments, toolEnv)
			toolStatus := "ok"
			if toolErr != nil {
				toolStatus = "error"
				result = toolErr.Error()
			}
			metrics.ToolCalls.WithLabelValues(tc.Function.Name, toolStatus).Inc()
			stepIndex++
			inJSON, _ := json.Marshal(map[string]string{"arguments": tc.Function.Arguments})
			_ = s.db.Create(&model.AgentStep{
				RunID: run.ID, StepIndex: stepIndex, Kind: "tool_result",
				ToolName: tc.Function.Name, InputJSON: string(inJSON), OutputText: result,
			}).Error
			if emit != nil {
				_ = emit(Event{Type: "tool_result", Payload: map[string]any{
					"name": tc.Function.Name, "content": result,
				}})
			}
			msgs = append(msgs, llm.Message{
				Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: result,
			})
		}
	}

	if final == "" && len(msgs) > 0 {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "assistant" && msgs[i].Content != "" {
				final = msgs[i].Content
				break
			}
		}
	}
	if isToolEvasionReply(final) && len(toolSpecs) > 0 {
		s.llmLog.Warn("agent evasion reply, retry with tools",
			zap.String("request_id", in.RequestID),
			zap.String("preview", final),
		)
		retryFinal, retryOK := s.retryAfterEvasion(ctx, client, providerName, modelName, enableSearch, toolSpecs, msgs, in, run, &stepIndex, &promptTokens, &completionTokens, toolEnv, emit)
		if retryOK {
			final = retryFinal
		} else {
			final = toolEvasionFallback
		}
	}
	now := time.Now()
	_ = s.db.Model(run).Updates(map[string]any{
		"status": "succeeded", "output": final, "finished_at": &now,
		"step_count": stepIndex, "prompt_tokens": promptTokens, "completion_tokens": completionTokens,
	}).Error
	var messageID uuid.UUID
	if in.ConversationID != nil {
		pt, ct := promptTokens, completionTokens
		asst := model.Message{
			ConversationID:  *in.ConversationID,
			Role:            "assistant",
			Content:         final,
			TokenPrompt:     &pt,
			TokenCompletion: &ct,
		}
		if err := s.db.Create(&asst).Error; err != nil {
			s.llmLog.Error("persist assistant message", zap.Error(err), zap.String("request_id", in.RequestID))
		} else {
			messageID = asst.ID
		}
	}
	if toolEnv.Letui != nil {
		toolEnv.Letui.ReleaseOwned()
	}
	metrics.AgentRuns.WithLabelValues("succeeded").Inc()
	if emit != nil {
		_ = emit(Event{Type: "done", Payload: map[string]any{
			"status": "ok", "run_id": run.ID.String(), "output": final,
		}})
	}
	return &RunResult{
		RunID: run.ID, MessageID: messageID, Output: final, StepCount: stepIndex,
		PromptTokens: promptTokens, CompletionTokens: completionTokens, Status: "succeeded",
	}, nil
}
