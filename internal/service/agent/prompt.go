package agent

import (
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/webapp/go-app/ai-agent/internal/model"
	"github.com/webapp/go-app/ai-agent/internal/service/agent/tools"
	"github.com/webapp/go-app/ai-agent/internal/service/dbconn"
	"github.com/webapp/go-app/ai-agent/internal/service/llm"
	"github.com/webapp/go-app/ai-agent/internal/service/rag"
)

// 调用大模型时的默认前置提示。对话与 Agent 共用这些段落，按本次是否挂了工具再拼接。
const (
	// ReplyStyle 没有配置 llm.system_prompt 时使用。
	ReplyStyle = `【回答】
先给结论，必要时用短列表补要点。
不要开场白或结尾客套，不要重复用户问题，不要复述材料或工具原文。
没有依据就说不知道，不要编造。`

	// ToolsReady 有工具时追加，避免模型按语料回答「去工具函数管理开启」。
	ToolsReady = `【工具】
本次请求已经挂上工具，可直接 function call。
禁止回答「未启用工具」，也不要让用户去「工具函数管理」或后台开启。
不需要工具时直接回答，不要为了调用而调用。`

	// DBConnRules 挂了 dbconn 时追加。
	DBConnRules = `【查库】
问题涉及供应商、付款、订单、业务数据或表结构时，必须调用 dbconn 核实。
不要沿用历史查询结果，不要凭猜测作答，不要只把 SQL 写在回复里。
系统提示里的数据字典是全文时，直接写 query，不要先调用 schema。
只附带规则和表目录时，先用 action=schema 并指定 table 看字段，再写 query。
query 会在执行前按该字典预检并修正表名和列名；预检失败就不会查库，按返回的表名和列名改写后再调用。
禁止编造表名或列名。
缺标签时先按名称查库，根据本次查询结果再决定是否追问。
知识摘录没有覆盖口径时，再用 knowledge_search。`

	// FileRules 挂了 generate_file 时追加。
	FileRules = `【导出】
用户要求导出、下载或生成 Excel 或表格时：数据来自本次 dbconn query 的，调用 generate_file，只传 filename 和 from_query=true，不要把查询结果再写进参数。中文列名写在 SELECT 别名里。
不是查询结果的小表，才传 columns 和 rows。
回复里必须带上工具返回的下载链接。`

	// LetuiRules 挂了 letui_assistant 时追加。
	LetuiRules = `【乐推充值小助手】
用户消息涉及充值、退币、转账、授权、封停、查余额、复制账户时，必须先调用 letui_assistant，把用户原文传入 text，不要自行拆账户或金额。
工具返回 JSON：phase=accepted 时把 msg 原样回复用户。这只是受理回执，不要等待三方结果，也不要编造到账或失败。
code=1 时若 msg 已是完整回答也可直接用，否则再按普通问题作答。
不要用 dbconn 或知识库代替本工具。`
)

func requireFirstTool(hits []rag.Hit) bool {
	return len(sanitizeRAGHits(hits)) == 0
}

// ForceFirstToolCall 报告本步是否应强制 function call。
// forceLetui：群开启充值时强制调 letui_assistant（不受「不要查库」影响）。
// 挂了 letui_assistant 且原文像乐推账户操作时，始终强制。
// requireAny 为 true 时，只要挂了工具就强制（钉钉 web 不预注入摘录，要模型自己检索）。
// 否则只在没有可用摘录、且挂了 dbconn 时强制；原文要求不要查库或本轮跳过检索时不强制查库。
func ForceFirstToolCall(specs []llm.ToolSpec, hits []rag.Hit, userMsg string, allowClarify, requireAny, forceLetui bool) bool {
	if len(specs) == 0 {
		return false
	}
	if forceLetui && hasTool(specs, "letui_assistant") {
		return true
	}
	if requireAny {
		return true
	}
	if hasTool(specs, "letui_assistant") && tools.LooksLikeLetuiMessage(userMsg) {
		return true
	}
	if allowClarify {
		return false
	}
	if !requireFirstTool(hits) {
		return false
	}
	return hasTool(specs, "dbconn")
}

// FirstToolChoice 首轮强制时的 tool_choice：开启充值时钉死 letui_assistant，否则 required。
func FirstToolChoice(specs []llm.ToolSpec, forceLetui bool) any {
	if forceLetui && hasTool(specs, "letui_assistant") {
		return llm.ForceFunction("letui_assistant")
	}
	return "required"
}

func hasTool(specs []llm.ToolSpec, name string) bool {
	for _, spec := range specs {
		if spec.Function.Name == name {
			return true
		}
	}
	return false
}

// PrefixSkipsQuery 报告群前置提示词原文是否要求本轮不要查库。
// 为 true 时首轮不强制 function call。必须用库里的原文，包装后的系统提示不能拿来判断。
func PrefixSkipsQuery(raw string) bool {
	return strings.Contains(raw, "不要查库")
}

func agentSystemPrompt(specs []llm.ToolSpec) string {
	if len(specs) == 0 {
		return ReplyStyle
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
	var b strings.Builder
	b.WriteString(ReplyStyle)
	b.WriteString("\n\n")
	b.WriteString(ToolsReady)
	b.WriteString("\n当前可用工具：")
	b.WriteString(strings.Join(names, "、"))
	b.WriteString("。")
	if hasLetui {
		b.WriteString("\n\n")
		b.WriteString(LetuiRules)
	}
	if hasDB {
		b.WriteString("\n\n")
		b.WriteString(DBConnRules)
	}
	if hasFile {
		b.WriteString("\n\n")
		b.WriteString(FileRules)
	}
	return b.String()
}

func mergeAgentSystem(base string, hits []rag.Hit) string {
	block := rag.HitsPrompt(hits)
	base = strings.TrimSpace(base)
	if block == "" {
		return base
	}
	if base == "" {
		return block
	}
	return base + "\n\n" + block
}

const dictionaryLead = `【数据字典】
下面是本会话的表结构全文。写 SQL 时表名、列名、关联只能来自这里，禁止编造。
已附带本字典时直接写 query，不要先调用 schema。`

const dictionaryCatalogLead = `【数据字典】
下面是写 SQL 的规则和表目录，不含各表字段。
要用的表先调用 dbconn，action=schema 且指定 table，不要不带 table 拉取全文。
表名只能来自这里，禁止编造。`

const executedSQLLead = `【最近执行的 SQL】
这是本会话上一条实际执行的语句。追问要改条件、字段或排序时，在它上面改写并重新调用 dbconn。
不要把历史查询结果当作本次数据。`

// AppendDictionary 把会话配置的数据字典接到系统提示末尾，供写 SQL 前阅读。
// 字典较短时附全文；较长且能分出表时只附规则和表目录。
func AppendDictionary(system, dictionary string) string {
	dictionary = strings.TrimSpace(dictionary)
	if dictionary == "" {
		return system
	}
	body, full := dbconn.PromptDictionary(dictionary)
	if strings.TrimSpace(body) == "" {
		return system
	}
	lead := dictionaryLead
	if !full {
		lead = dictionaryCatalogLead
	}
	block := lead + "\n\n" + body
	system = strings.TrimSpace(system)
	if system == "" {
		return block
	}
	return system + "\n\n" + block
}

// AppendExecutedSQL 把上一条实际执行的语句接到系统提示末尾。
func AppendExecutedSQL(system, sqlText string) string {
	sqlText = strings.TrimSpace(sqlText)
	if sqlText == "" {
		return system
	}
	block := executedSQLLead + "\n\n```sql\n" + sqlText + "\n```"
	system = strings.TrimSpace(system)
	if system == "" {
		return block
	}
	return system + "\n\n" + block
}

// sanitizeRAGHits 去掉会诱导模型推诿「去开工具」的摘录片段。
func sanitizeRAGHits(hits []rag.Hit) []rag.Hit {
	if len(hits) == 0 {
		return hits
	}
	out := make([]rag.Hit, 0, len(hits))
	for _, h := range hits {
		c := h.Content
		if strings.Contains(c, "工具函数管理") || strings.Contains(c, "未启用任何工具") || strings.Contains(c, "开启对应工具") {
			continue
		}
		out = append(out, h)
	}
	return out
}

func initialMessages(system string, history []model.Message, user string) []llm.Message {
	var msgs []llm.Message
	if strings.TrimSpace(system) != "" {
		msgs = append(msgs, llm.Message{Role: "system", Content: system})
	}
	for _, m := range history {
		if m.Role == "system" || m.Role == "tool" {
			continue
		}
		msgs = append(msgs, llm.Message{Role: m.Role, Content: m.Content})
	}
	msgs = append(msgs, llm.Message{Role: "user", Content: user})
	return msgs
}

// HistoryWindow 决定本轮带入几条历史。explicit 非 nil 时以它为准，0 表示不带；nil 时用 fallback。
func HistoryWindow(explicit *int, fallback int) (limit int, include bool) {
	if explicit != nil {
		if *explicit <= 0 {
			return 0, false
		}
		return *explicit, true
	}
	if fallback <= 0 {
		fallback = 10
	}
	return fallback, true
}

func (s *Service) maxHistory() int {
	if s != nil && s.cfg != nil && s.cfg.LLM.MaxHistory > 0 {
		return s.cfg.LLM.MaxHistory
	}
	return 10
}

func (s *Service) listRecentMessages(conversationID uuid.UUID, limit int) ([]model.Message, error) {
	if limit <= 0 {
		limit = 10
	}
	var rows []model.Message
	err := s.db.Where("conversation_id = ? AND role <> ?", conversationID, "tool").
		Order("created_at desc").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	slices.Reverse(rows)
	return rows, nil
}
