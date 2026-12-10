package agent

import (
	"strings"
	"testing"

	"github.com/webapp/go-app/ai-agent/internal/model"
	"github.com/webapp/go-app/ai-agent/internal/service/llm"
	"github.com/webapp/go-app/ai-agent/internal/service/rag"
	"go.uber.org/zap"
)

func TestAgentSystemPrompt(t *testing.T) {
	t.Parallel()
	got := agentSystemPrompt(nil)
	if got != ReplyStyle {
		t.Fatalf("no tools: %q", got)
	}
	got = agentSystemPrompt([]llm.ToolSpec{{Function: llm.ToolSpecFunc{Name: "example_tool"}}})
	if !strings.Contains(got, ToolsReady) || !strings.Contains(got, "example_tool") || strings.Contains(got, DBConnRules) {
		t.Fatalf("non-dbconn tool: %q", got)
	}
	got = agentSystemPrompt([]llm.ToolSpec{
		{Function: llm.ToolSpecFunc{Name: "knowledge_search"}},
		{Function: llm.ToolSpecFunc{Name: "dbconn"}},
	})
	if !strings.Contains(got, "dbconn") || !strings.Contains(got, "knowledge_search") || !strings.Contains(got, ToolsReady) {
		t.Fatalf("dbconn prompt: %q", got)
	}
	if !strings.Contains(got, "必须调用 dbconn") || strings.Contains(got, "不要直接查库") {
		t.Fatalf("dbconn prompt should require a lookup: %q", got)
	}
	got = agentSystemPrompt([]llm.ToolSpec{
		{Function: llm.ToolSpecFunc{Name: "dbconn"}},
		{Function: llm.ToolSpecFunc{Name: "generate_file"}},
	})
	if !strings.Contains(got, "from_query") {
		t.Fatalf("file prompt: %q", got)
	}
	if !strings.Contains(got, "工具函数管理") {
		t.Fatal("should explicitly forbid 工具函数管理 phrasing")
	}
	got = agentSystemPrompt([]llm.ToolSpec{{Function: llm.ToolSpecFunc{Name: "letui_assistant"}}})
	if !strings.Contains(got, LetuiRules) || !strings.Contains(got, "letui_assistant") {
		t.Fatalf("letui prompt: %q", got)
	}
}

func TestAppendDictionary(t *testing.T) {
	t.Parallel()
	if got := AppendDictionary("规则", "  "); got != "规则" {
		t.Fatalf("blank dict: %q", got)
	}
	got := AppendDictionary("规则", "Srm_VendorInfo.VendorName")
	if !strings.Contains(got, "【数据字典】") || !strings.HasPrefix(got, "规则") || !strings.Contains(got, "Srm_VendorInfo.VendorName") {
		t.Fatalf("got %q", got)
	}
	if !strings.HasPrefix(AppendDictionary("", "Srm_PayInfo"), "【数据字典】") {
		t.Fatal("empty system")
	}
}

func TestAppendDictionaryUsesCatalogWhenLong(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("# 规则\n\n查当前数据加 IsDelete = 0。\n\n## 表目录\n\n- Srm_VendorInfo 供应商\n\n")
	b.WriteString("### Srm_VendorInfo\n\n供应商基本信息表。\n\n")
	for i := 0; i < 400; i++ {
		b.WriteString("- VendorNameShort varchar(128) NN | 供应商名称简称\n")
	}
	got := AppendDictionary("规则", b.String())
	if !strings.Contains(got, dictionaryCatalogLead) || !strings.Contains(got, "IsDelete = 0") || !strings.Contains(got, "Srm_VendorInfo") {
		t.Fatalf("catalog missing, len=%d", len(got))
	}
	if strings.Contains(got, "VendorNameShort") {
		t.Fatal("long dictionary should omit column details")
	}
}

func TestAppendExecutedSQL(t *testing.T) {
	t.Parallel()
	if got := AppendExecutedSQL("规则", "  "); got != "规则" {
		t.Fatalf("blank: %q", got)
	}
	got := AppendExecutedSQL("规则", "SELECT 1")
	if !strings.Contains(got, "最近执行的 SQL") || !strings.Contains(got, "SELECT 1") || !strings.HasPrefix(got, "规则") {
		t.Fatalf("%q", got)
	}
}

func TestForceFirstToolCall(t *testing.T) {
	t.Parallel()
	db := []llm.ToolSpec{{Function: llm.ToolSpecFunc{Name: "dbconn"}}}
	search := []llm.ToolSpec{{Function: llm.ToolSpecFunc{Name: "knowledge_search"}}}
	letui := []llm.ToolSpec{{Function: llm.ToolSpecFunc{Name: "letui_assistant"}}}
	hits := []rag.Hit{{Content: "供应商付款须先问标签"}}
	if ForceFirstToolCall(db, hits, "随便问问", false, false, false) {
		t.Fatal("usable hits should not force dbconn")
	}
	if !ForceFirstToolCall(db, nil, "随便问问", false, false, false) {
		t.Fatal("empty hits with dbconn should force")
	}
	if ForceFirstToolCall(search, nil, "随便问问", false, false, false) {
		t.Fatal("knowledge search alone should not force")
	}
	if ForceFirstToolCall(db, nil, "随便问问", true, false, false) {
		t.Fatal("allowClarify skips the force")
	}
	if !ForceFirstToolCall(search, hits, "随便问问", false, true, false) {
		t.Fatal("requireAny forces any mounted tool")
	}
	if !ForceFirstToolCall(letui, hits, "12345678充100", true, false, false) {
		t.Fatal("letui op should force even with allowClarify")
	}
	if ForceFirstToolCall(letui, hits, "今天天气怎么样", false, false, false) {
		t.Fatal("non-letui text should not force letui")
	}
	if !ForceFirstToolCall(letui, hits, "今天天气怎么样", true, false, true) {
		t.Fatal("forceLetui should force even for ordinary text")
	}
	choice := FirstToolChoice(letui, true)
	m, ok := choice.(map[string]any)
	if !ok {
		t.Fatalf("choice type %T", choice)
	}
	fn, _ := m["function"].(map[string]string)
	if fn["name"] != "letui_assistant" {
		t.Fatalf("choice %#v", choice)
	}
	if s, ok := FirstToolChoice(search, true).(string); !ok || s != "required" {
		t.Fatal("without letui tool, fall back to required")
	}
}

func TestMergeAgentSystemAndInitialMessages(t *testing.T) {
	t.Parallel()
	if mergeAgentSystem("base", nil) != "base" {
		t.Fatal("no hits")
	}
	got := mergeAgentSystem(ReplyStyle, []rag.Hit{{Content: "供应商付款规则"}})
	if !strings.Contains(got, ReplyStyle) || !strings.Contains(got, "【知识摘录】") || !strings.Contains(got, "供应商付款规则") {
		t.Fatalf("rag: %q", got)
	}
	clean := sanitizeRAGHits([]rag.Hit{
		{Content: "请到工具函数管理开启"},
		{Content: "供应商付款须查三表"},
	})
	if len(clean) != 1 || clean[0].Content != "供应商付款须查三表" {
		t.Fatalf("sanitize: %+v", clean)
	}
	hist := []model.Message{
		{Role: "user", Content: "hi"},
		{Role: "tool", Content: "执行 SQL：\n\n```sql\nSELECT 1\n```"},
		{Role: "assistant", Content: "hello"},
		{Role: "system", Content: "skip"},
	}
	msgs := initialMessages("sys", hist, "now")
	if len(msgs) != 4 {
		t.Fatalf("len=%d", len(msgs))
	}
	if msgs[0].Role != "system" || msgs[1].Role != "user" || msgs[2].Role != "assistant" || msgs[3].Content != "now" {
		t.Fatalf("%+v", msgs)
	}
}

func TestHistoryWindow(t *testing.T) {
	t.Parallel()
	eight := 8
	zero := 0
	cases := []struct {
		name     string
		explicit *int
		fallback int
		limit    int
		include  bool
	}{
		{name: "config fallback", fallback: 6, limit: 6, include: true},
		{name: "explicit count", explicit: &eight, fallback: 6, limit: 8, include: true},
		{name: "zero skips history", explicit: &zero, fallback: 6, limit: 0, include: false},
		{name: "nil fallback default", fallback: 0, limit: 10, include: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			limit, include := HistoryWindow(tc.explicit, tc.fallback)
			if limit != tc.limit || include != tc.include {
				t.Fatalf("limit=%d include=%v", limit, include)
			}
		})
	}
}

func TestPrefixSkipsQuery(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "empty", raw: "", want: false},
		{name: "query first", raw: "供应商问题必须先调dbconn。没有标签时按名称查，多条再追问。", want: false},
		{name: "skip query", raw: "只给名称时先提示补充标签，不要查库。", want: true},
		{name: "wrapped boilerplate is not the raw signal", raw: "规则要求先查库时必须先调用工具。", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := PrefixSkipsQuery(tc.raw); got != tc.want {
				t.Fatalf("PrefixSkipsQuery(%q)=%v", tc.raw, got)
			}
		})
	}
}

func TestRequireFirstTool(t *testing.T) {
	t.Parallel()
	if !requireFirstTool(nil) {
		t.Fatal("empty hits should require a first-round tool")
	}
	if requireFirstTool([]rag.Hit{{Content: "供应商付款须先问标签"}}) {
		t.Fatal("usable corpus hits should not force tools")
	}
	if !requireFirstTool([]rag.Hit{{Content: "请到工具函数管理开启"}}) {
		t.Fatal("sanitized-away hits should still require a tool")
	}
}

func TestIsToolEvasionReply(t *testing.T) {
	t.Parallel()
	if isToolEvasionReply("") || isToolEvasionReply("测试供应商-02只有一个标签：10") {
		t.Fatal("normal reply")
	}
	if !isToolEvasionReply(`当前未启用任何工具，且历史对话中无相关依据，无法核实。请先在「工具函数管理」中开启对应工具后再问。`) {
		t.Fatal("want evasion detected")
	}
}

func TestRetrieveHitsSkipsWhenPresent(t *testing.T) {
	t.Parallel()
	s := &Service{llmLog: zap.NewNop()}
	in := RunInput{Input: "q", RAGHits: []rag.Hit{{Content: "keep"}}}
	s.retrieveHits(t.Context(), &in)
	if len(in.RAGHits) != 1 || in.RAGHits[0].Content != "keep" {
		t.Fatalf("%+v", in.RAGHits)
	}
	empty := RunInput{Input: "q", RAGHits: []rag.Hit{}}
	s.retrieveHits(t.Context(), &empty)
	if empty.RAGHits == nil {
		t.Fatal("empty caller hits must not be replaced")
	}
	(&Service{}).retrieveHits(t.Context(), nil)
}
