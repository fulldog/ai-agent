# Agent Tools 规范

代码位置：`internal/service/agent/tools`  
运行循环：`internal/service/agent/service.go`（经 `Registry` 选工具并执行）

本文约定如何**新增 / 修改** Agent 可调用工具，保证与 DeepSeek Tool Calling、配置与文档一致。

---

## 1. 架构

```text
请求 tools[] / agent.default_tools
        │
        ▼
 agent.Service.Run
        │
        ├─ Registry.Specs(names)  → 发给 LLM 的 llm.ToolSpec
        └─ Registry.Exec(name, args, Env) → Tool.Exec → 字符串结果回填 role=tool
```

| 类型 | 职责 |
|------|------|
| `Tool` | 单个工具：名称、Schema、执行逻辑 |
| `Registry` | 按 `Name()` 注册；按请求名列表过滤 Specs；按名 Exec |
| `Env` | 执行期注入（语料 ID、TopK、RAG 等），避免工具绑死 `*agent.Service` |

---

## 2. 命名与描述约定（必须遵守）

| 项 | 规范 |
|----|------|
| 工具名 `Name()` | 英文 **snake_case**，与 Spec 中 `function.name`、配置项、请求 `tools[]` **完全一致** |
| `Description` | **中文**，说明何时调用、做什么 |
| 参数 `properties.*.description` | **中文** |
| JSON Schema | 写清 `type` / `required`；枚举用 `enum` |
| `Exec` 成功返回值 | **字符串**（模型可读；复杂结构可 JSON 序列化成 string） |
| `Exec` 失败 | 返回 `error`；上层会把 `err.Error()` 当 tool 内容回传（**错误文案可用中文**） |
| 副作用 | 写库、外呼等须在 Description 中写明；默认内置工具以只读为主 |
| 超时 / 取消 | 外调服务必须尊重 `ctx`；长耗时可 `context.WithTimeout` |
| 安全 | 勿默认暴露任意 URL 抓取、任意命令执行；若必须，需白名单与鉴权设计 |

错误示例：把工具名写成中文、Description 只写英文、参数无 `required` 导致模型漏传。

---

## 3. 接口定义

```go
type Tool interface {
	Name() string
	Spec() llm.ToolSpec
	Exec(ctx context.Context, args json.RawMessage, env *Env) (string, error)
}

type Env struct {
	CorpusID    *uuid.UUID
	TopK        int
	DefaultTopK int
	RAG         *rag.Service
	// 新依赖优先挂到 Env，或由具体 Tool 结构体持有只读配置
}
```

- `Spec()` 必须返回 OpenAI 兼容的 `type: "function"` 结构（本项目 `llm.ToolSpec`）。
- `args` 为模型给出的 JSON；解析失败应返回明确中文错误。

---

## 4. 新增工具清单（Checklist）

1. **实现**  
   在 `internal/service/agent/tools/` 新增文件（如 `weather.go`），实现 `Tool`：
   - `Name()` / `Spec()`（中文描述）/ `Exec(...)`
2. **注册**  
   在 `registry.go` 的 `Default()` 中加入该工具实例；需要额外依赖时用 `WithDBConn` 这类构造函数按条件注册。
3. **默认启用（可选）**  
   - `configs/config.example.yaml` → `agent.default_tools`  
   - 本地 `configs/config.yaml`（勿提交密钥）
4. **文档与契约**  
   - 更新本文「内置工具」表  
   - `docs/API.md` Agent 示例中的 `tools`  
   - `docs/openapi.yaml` 中 `tools` 枚举 / example  
   - `README.md` 技术栈里工具列表（如有）
5. **测试**  
   为纯逻辑工具补充 `*_test.go`（解析参数、边界、除零等）。
6. **联调**  
   `POST /api/v1/agent/runs`，请求体 `"tools": ["your_tool"]`，确认出现 `tool_call` / `tool_result`。

未在 `Default()` 注册的工具，即使写了代码也不会出现在 Specs 中，也**不会**出现在 `GET /api/v1/agent/tools`。  
已注册但未列入 `default_tools` / 请求 `tools` 的工具，**不会**暴露给当次运行的模型；控制台勾选框列出全部已注册项，初始不勾选。`default=true` 仅表示服务端配置显式列入了 `default_tools`。

---

## 5. 最小代码模板

```go
package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/webapp/go-app/ai-agent/internal/service/llm"
)

type ExampleTool struct{}

func (ExampleTool) Name() string { return "example_tool" }

func (ExampleTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{
		Type: "function",
		Function: llm.ToolSpecFunc{
			Name:        "example_tool",
			Description: "用一句话说明此工具的用途与调用时机",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "查询内容",
					},
				},
				"required": []string{"query"},
			},
		},
	}
}

func (ExampleTool) Exec(ctx context.Context, args json.RawMessage, env *Env) (string, error) {
	var p struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("参数无效: %w", err)
	}
	if p.Query == "" {
		return "", fmt.Errorf("query 不能为空")
	}
	_ = ctx
	_ = env
	return "结果文本", nil
}
```

注册：

```go
func Default() *Registry {
	return NewRegistry(
		KnowledgeSearch{},
		ExampleTool{}, // 新增
	)
}

// 需要业务库时：tools.WithDBConn(client)

```

配置：

```yaml
agent:
  max_steps: 8
  default_tools: [] # 可选；空表示不自动挂工具
```

请求覆盖：

```json
{
  "input": "……",
  "tools": ["example_tool", "knowledge_search"]
}
```

---

## 6. 内置工具

| 名称 | 说明 | 依赖 Env / 请求 |
|------|------|-----------------|
| `knowledge_search` | 在知识库（RAG）中检索相关文本片段 | `rag.corpus_id` 可选；未传则检索全部语料；命中受 `rag.max_distance` 过滤 |
| `generate_file` | 生成 Excel 并返回下载链接。`from_query=true` 时直接写入本次 `dbconn` query 的全部行 | 文件落在 `storage.exports_dir`；链接前缀为 `server.public_base_url` |
| `letui_assistant` | 乐推充值小助手：解析充值、退币、转账、授权、封停、查余额、复制账户。`code=0` 时立刻返回受理回执并在后台调用群充值接口 | 包装 `intent.Service`；充值地址和 Token 来自钉钉群档案，没有全局配置 |
| `dbconn` | schema 读取当前会话配置的数据字典语料；未配置时从业务库实时读取 `information_schema`。query 执行只读 SELECT | 配置 `dbconn.dsn`；未配置则不注册 |

`letui_assistant` 在用户消息像乐推账户操作（充值/退币/转账等）时会首轮强制 function call。钉钉群开启「是否支持充值」时，无论原文是否像充值口语，都会自动挂上该工具并强制首轮调用。工具把原文交给意图分析。`code=1` 时按普通问题回复 `msg`。`code=0` 时进入二段式：工具立刻返回 `phase=accepted` 和固定回执 `msg`（「已收到诉求：正在调用某服务，请稍后并留意后续信息~」），模型必须原样回复，不要等待或编造结果。

后台再按本轮钉钉群档案的 `recharge_enabled` / `recharge_api` / `recharge_token` 调用充值接口，最长约 5 分钟，把结果交给模型润色后发第二段。群未开启或地址、Token 为空时，第二段说明本群未开启充值服务，不会假装调用成功。控制台会话没有群档案时同样先回执，第二段说明当前会话未绑定钉钉群充值配置。钉钉第二段用 `session_webhook` 发 text：三方返回的 `Mobile` 优先走 `atMobiles` 蓝字 @，否则用 `senderStaffId`；webhook 失效则改走主动群发。任务只在内存里，进程重启后在途任务不会恢复。没有单独的 `letui` 配置段。

`generate_file` 在用户要求导出、下载或生成表格时使用。导出 `dbconn` 的 query 时只传 `filename` 和 `from_query=true`：工具写入本次查询返回的全部行，模型不要把列和行再抄进参数。中文列名写在 SELECT 别名里。不是查询结果的小表才传 `columns` 和 `rows`。工具写好 `.xlsx` 后返回下载链接，回复里必须带上这个链接。下载地址是 `GET /api/v1/exports/{id}`，不要求 API Key，编号为不可猜测的 UUID。`server.public_base_url` 为空时只返回站内路径。文件默认保留 `storage.export_ttl_hours`（默认 168）小时，设为 0 则不过期。单次最多 40 列、5000 行。查询本身仍受 `dbconn.max_rows` 限制，文件与这次 query 返回的行一致。

`dbconn` 由模型按语料提示与题意决定是否调用。运行开始会先检索语料并注入 system。需要查库时：先遵循摘录中的前置条件（缺字段先追问），摘录未覆盖再用 `knowledge_search`，再 `action=schema` 查表结构，最后 `action=query` 跑 SELECT。会话配置了数据字典语料时，该全文会在写 SQL 前放进系统提示的【数据字典】，模型按其中的表名和列名写 SELECT；`schema` 仍返回同一篇全文。没有配置时从业务库实时读取 `information_schema`，此时可用 keyword 或 table 过滤，且仅包含表名前缀为 `Srm` 的表（区分大小写，例如 `Srm_VendorInfo`）。仅允许单条只读 SELECT；请使用只读账号。

`dbconn.ssh.enabled`（或 `BIZ_SSH_ENABLED`）为 SSH 开关：`true` 经隧道拨号，`false` 直连 MySQL。认证为**用户名 + 密码**（`ssh.user` / `ssh.password`，或 `BIZ_SSH_USER` / `BIZ_SSH_PASSWORD`）。TCP/SSH 保活，断线后指数退避重连；查询遇瞬时网络错误会先重连再重试一次。DSN 里的主机是跳板机对端的 MySQL 地址。

需要 RAG 时请求示例（`tools` 为本次选择；若显式配置了 `agent.default_tools` 则取并集）：

```json
{
  "input": "查一下 SLA 怎么写的",
  "tools": ["knowledge_search"],
  "rag": { "corpus_id": "<uuid>", "top_k": 5 }
}
```

---

## 7. 配置与 API

| 来源 | 字段 | 说明 |
|------|------|------|
| 配置文件 | `agent.default_tools` | 可选的全局默认工具集；省略或空数组表示无默认工具 |
| 配置文件 | `agent.max_steps` | 工具循环最大步数 |
| 配置文件 | `chat.tools_enabled` | 为 false 时不并入 `chat.tools`；显式配置的 `default_tools` 仍保留；缺省 true |
| 配置文件 | `chat.rag_enabled` | 普通对话是否默认 RAG，缺省 true；`CHAT_RAG_ENABLED` 可覆盖；无 corpus_id 时搜全部语料 |
| 配置文件 | `chat.tools` | 普通对话额外工具，与 `agent.default_tools` 合并 |
| 配置文件 | `chat.max_tool_steps` | 普通对话内最多工具轮数，缺省 4 |
| 配置文件 | `dingtalk.reply_mode` | 启动默认值。`chat` 钉钉走对话 Completions；`agent` 钉钉预检索后走 `Agent.Run`；`web` 与控制台 Agent 页同一套 `Agent.Run`（不预注入 hits） |
| 环境变量 | `DINGTALK_REPLY_MODE` | 同上，仍只作为启动默认值 |
| 控制台 | 概览「钉钉回复模式」 | `PUT /api/v1/dingtalk/reply-mode` 写入 `app_settings`，优先于配置文件，下一条消息生效 |
| 请求体 | `tools` | 本次选择的工具名；与显式配置的 `default_tools` 取并集 |
| 请求体 | `rag.corpus_id` / `rag.top_k` | 预检索与 `knowledge_search` 的默认范围 |

### 普通对话中的工具

`/api/v1/chat/completions`（及其 stream 版本）与 Agent 共用同一份 `Registry`：使用显式配置的 `agent.default_tools` 与 `chat.tools` 并集；都为空时不挂工具。模型返回 `tool_calls` 时执行并回灌结果，最多 `chat.max_tool_steps` 轮，最后一轮不带工具以强制作答。与 Agent 的差别是不落 `agent_runs` / `agent_steps`，工具调用只记在 llm 日志里；对话请求体也没有 `tools` 字段，工具集由配置决定。

钉钉三种 `reply_mode` 都只使用该群在控制台保存的工具名单，不并入 `agent.default_tools` / `chat.tools`；空名单直接请求模型。

HTTP 接口详见 [API.md](./API.md) § Agent；契约见 [openapi.yaml](./openapi.yaml)。

---

## 8. 依赖扩展说明

若新工具需要新下游（HTTP Client、第三方 SDK 等）：

1. 优先在 `Env` 增加字段，由 `agent.Service.Run` 组装时注入；或  
2. 工具结构体持有依赖（在 `Default()` / `NewRegistry` 时构造），适合无请求态的只读配置。

不要在 `Exec` 里全局 `init` 连库；保持可测试、可替换。

---

## 9. 相关文件索引

| 路径 | 内容 |
|------|------|
| `internal/service/agent/tools/tool.go` | `Tool` / `Env` |
| `internal/service/agent/tools/registry.go` | 注册、`Default()`、`WithDBConn` |
| `internal/service/agent/tools/*.go` | 各工具实现 |
| `cmd/mcp-demo` | MCP（stdio）四则运算示例，不注册为 Agent 工具 |
| `docs/MCP.md` | MCP 接入说明 |
| `internal/service/agent/service.go` | Agent 循环调用 Registry |
| `configs/config.example.yaml` | `agent.default_tools` |
| `docs/API.md` / `docs/openapi.yaml` | 对外契约 |
