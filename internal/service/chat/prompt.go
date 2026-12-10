package chat

import (
	"strings"

	"github.com/webapp/go-app/ai-agent/internal/service/agent"
	"github.com/webapp/go-app/ai-agent/internal/service/rag"
)

const defaultReplyStyle = agent.ReplyStyle

func (s *Service) replyStyle() string {
	if s != nil && s.cfg != nil {
		if p := strings.TrimSpace(s.cfg.LLM.SystemPrompt); p != "" {
			return p
		}
	}
	return defaultReplyStyle
}

func mergeSystem(style, convPrompt, ragBlock string) string {
	parts := make([]string, 0, 3)
	for _, p := range []string{convPrompt, style, ragBlock} {
		p = strings.TrimSpace(p)
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "\n\n")
}

func ragContext(hits []rag.Hit) string {
	return rag.HitsPrompt(hits)
}
