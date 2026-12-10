package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/metrics"
	"github.com/webapp/go-app/ai-agent/internal/model"
	"github.com/webapp/go-app/ai-agent/internal/service/agent"
	"github.com/webapp/go-app/ai-agent/internal/service/agent/tools"
	"github.com/webapp/go-app/ai-agent/internal/service/letui"
	"github.com/webapp/go-app/ai-agent/internal/service/llm"
	"github.com/webapp/go-app/ai-agent/internal/service/llmog"
	"github.com/webapp/go-app/ai-agent/internal/service/rag"
	"go.uber.org/zap"
)

// callContext 一次对话内多轮 LLM 调用共享的上下文。
type callContext struct {
	conv     *model.Conversation
	client   *llm.Client
	provider string
	model    string
}

// toolSpecs 普通对话要发给模型的工具。only 为 false 时始终包含 agent.default_tools，
// 并在 chat.tools_enabled 时并入 chat.tools，再追加 extra。only 为 true 时只用 extra。
func (s *Service) toolSpecs(extra []string, only bool) []llm.ToolSpec {
	if s == nil || s.registry == nil {
		return nil
	}
	if only {
		return s.registry.Specs(extra)
	}
	if s.cfg == nil {
		return nil
	}
	var configured []string
	if s.cfg.Chat.IsToolsEnabled() {
		configured = s.cfg.Chat.Tools
	}
	names := tools.MergeNames(s.cfg.Agent.DefaultTools, configured, extra)
	return s.registry.Specs(names)
}

func (s *Service) maxToolSteps() int {
	if s != nil && s.cfg != nil && s.cfg.Chat.MaxToolSteps > 0 {
		return s.cfg.Chat.MaxToolSteps
	}
	return 4
}

func (s *Service) toolEnv(in CompleteInput, conv *model.Conversation) *tools.Env {
	corpusID := in.CorpusID
	if !in.SkipRAG && corpusID == nil && conv != nil {
		corpusID = conv.CorpusID
	}
	var corpusIDs []uuid.UUID
	if !in.SkipRAG {
		corpusIDs = in.CorpusIDs
	}
	env := &tools.Env{
		CorpusID: corpusID, CorpusIDs: corpusIDs, TopK: in.TopK,
		RAGQuery: in.Message, RAGDisabled: in.SkipRAG, RAG: s.rag,
		Dictionary: in.Dictionary, RequestID: in.RequestID,
	}
	if s.cfg != nil {
		env.DefaultTopK = s.cfg.RAG.TopK
	}
	if conv != nil && conv.ID != uuid.Nil {
		conversationID := conv.ID
		env.SaveSQL = func(sqlText string) {
			if err := agent.SaveExecutedSQL(s.db, conversationID, sqlText); err != nil && s.llmLog != nil {
				s.llmLog.Error("save executed sql", zap.Error(err), zap.String("request_id", in.RequestID))
			}
		}
	}
	env.Letui = s.letuiRequest(in, conv)
	return env
}

func (s *Service) letuiRequest(in CompleteInput, conv *model.Conversation) *letui.Request {
	req := in.Letui
	if req == nil {
		if conv == nil || conv.ID == uuid.Nil {
			return nil
		}
		conversationID := conv.ID
		req = letui.ConsoleUnbound(in.Provider, in.Model, func(ctx context.Context, d letui.Delivery) error {
			return s.AppendAssistant(conversationID, d.Text)
		})
	}
	return letui.BindTurn(req)
}

func releaseLetui(env *tools.Env) {
	if env == nil || env.Letui == nil {
		return
	}
	env.Letui.ReleaseOwned()
}

// toolLoop 执行「LLM → 工具 → LLM」循环，直到模型不再请求工具或用完工具轮数。
// onDelta 非 nil 时走流式。返回最后一轮响应，token 为各轮累计值。
func (s *Service) toolLoop(ctx context.Context, in CompleteInput, call callContext, msgs []llm.Message, hits []rag.Hit, onDelta func(string) error) (*llm.ChatResponse, *tools.Env, error) {
	specs := s.toolSpecs(tools.EnsureLetui(in.Tools, in.ForceLetui), in.ToolsOnly)
	rounds := 1
	if len(specs) > 0 {
		rounds = s.maxToolSteps() + 1 // 最后一轮不带工具，强制模型给出回答
	}
	env := s.toolEnv(in, call.conv)
	promptTokens, completionTokens := 0, 0
	var last *llm.ChatResponse
	usedTool := false
	allowClarify := in.PrefixSkipsQuery || in.SkipRAG

	for round := 0; round < rounds; round++ {
		req := chatRequest(in, call.provider, call.model, msgs)
		forceTool := false
		if round < rounds-1 {
			req.Tools = specs
			forceTool = !usedTool && agent.ForceFirstToolCall(specs, hits, in.Message, allowClarify, false, in.ForceLetui)
			if forceTool {
				req.ToolChoice = agent.FirstToolChoice(specs, in.ForceLetui)
			}
		}
		start := time.Now()
		var resp *llm.ChatResponse
		var err error
		suppressDelta := forceTool
		streamCB := func(ev llm.StreamEvent) error {
			if suppressDelta || ev.Content == "" || onDelta == nil {
				return nil
			}
			return onDelta(ev.Content)
		}
		if onDelta != nil {
			resp, err = call.client.ChatStream(ctx, req, streamCB)
		} else {
			resp, err = call.client.Chat(ctx, req)
		}
		if err != nil && llm.HasToolChoice(req.ToolChoice) {
			s.llmLog.Warn("retry chat tool round without tool_choice", zap.Error(err))
			req.ToolChoice = nil
			if onDelta != nil {
				resp, err = call.client.ChatStream(ctx, req, streamCB)
			} else {
				resp, err = call.client.Chat(ctx, req)
			}
		}
		if resp != nil {
			promptTokens += resp.PromptTokens
			completionTokens += resp.CompletionTokens
		}
		s.logRound(in, call, msgs, resp, err, onDelta != nil, round, len(req.Tools), start)
		if err != nil {
			return nil, env, err
		}
		last = resp
		if len(resp.ToolCalls) == 0 {
			break
		}
		usedTool = true
		msgs = append(msgs, llm.Message{Role: "assistant", Content: resp.Content, ToolCalls: resp.ToolCalls})
		for _, tc := range resp.ToolCalls {
			result, toolErr := s.registry.Exec(ctx, tc.Function.Name, tc.Function.Arguments, env)
			status := "ok"
			if toolErr != nil {
				status = "error"
				result = toolErr.Error()
			}
			metrics.ToolCalls.WithLabelValues(tc.Function.Name, status).Inc()
			msgs = append(msgs, llm.Message{
				Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: result,
			})
		}
	}

	if last == nil {
		return nil, env, fmt.Errorf("模型未返回内容")
	}
	out := *last
	out.PromptTokens = promptTokens
	out.CompletionTokens = completionTokens
	if len(specs) > 0 && agent.IsToolEvasionReply(out.Content) {
		s.llmLog.Warn("chat evasion reply replaced",
			zap.String("request_id", in.RequestID),
			zap.String("preview", out.Content),
		)
		out.Content = agent.ToolEvasionFallback
	}
	return &out, env, nil
}

func (s *Service) logRound(in CompleteInput, call callContext, msgs []llm.Message, resp *llm.ChatResponse, callErr error, stream bool, round, toolCount int, start time.Time) {
	status := "ok"
	errMsg := ""
	if callErr != nil {
		status = "error"
		errMsg = callErr.Error()
	}
	content, finishReason := "", ""
	pt, ct := 0, 0
	var toolCalls any
	if resp != nil {
		content, finishReason = resp.Content, resp.FinishReason
		pt, ct = resp.PromptTokens, resp.CompletionTokens
		if len(resp.ToolCalls) > 0 {
			toolCalls = resp.ToolCalls
		}
	}
	var convID *uuid.UUID
	if call.conv != nil {
		convID = &call.conv.ID
	}
	llmog.Save(s.db, s.llmLog, &model.LLMCallLog{
		RequestID:        in.RequestID,
		ConversationID:   convID,
		Provider:         call.provider,
		Model:            call.model,
		Stream:           stream,
		Status:           status,
		PromptTokens:     pt,
		CompletionTokens: ct,
		LatencyMs:        time.Since(start).Milliseconds(),
		RequestSummary:   fmt.Sprintf("messages=%d stream=%v tools=%d round=%d", len(msgs), stream, toolCount, round),
		ErrorMessage:     errMsg,
	}, &llmog.Payload{
		Messages: msgs, Response: content, ToolCalls: toolCalls, FinishReason: finishReason,
	})
}

// toolSystemPrompt 工具可用时追加的调用约定，与 Agent 使用同一套段落。
func toolSystemPrompt(specs []llm.ToolSpec) string {
	if len(specs) == 0 {
		return ""
	}
	names := make([]string, 0, len(specs))
	hasDB := false
	hasFile := false
	hasLetui := false
	for _, spec := range specs {
		names = append(names, spec.Function.Name)
		switch spec.Function.Name {
		case "dbconn":
			hasDB = true
		case "generate_file":
			hasFile = true
		case "letui_assistant":
			hasLetui = true
		}
	}
	prompt := baseToolPrompt + "\n当前可用工具：" + strings.Join(names, "、") + "。"
	if hasLetui {
		prompt += "\n\n" + letuiToolPrompt
	}
	if hasDB {
		prompt += "\n\n" + dbconnToolPrompt
	}
	if hasFile {
		prompt += "\n\n" + fileToolPrompt
	}
	return prompt
}

const (
	baseToolPrompt   = agent.ToolsReady
	dbconnToolPrompt = agent.DBConnRules
	fileToolPrompt   = agent.FileRules
	letuiToolPrompt  = agent.LetuiRules
)
