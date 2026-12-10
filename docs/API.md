# AI Agent API 草案

> Base URL：`http://localhost:18090`  
> API 前缀：`/api/v1`  
> 关联：[PROJECT_PLAN.md](./PROJECT_PLAN.md)、[DB_SCHEMA.md](./DB_SCHEMA.md)  
> **Apifox 导入**：[openapi.yaml](./openapi.yaml)（OpenAPI 3.0）→ Apifox「导入」→ 「OpenAPI」选择该文件

---

## 1. 通用约定

### 1.1 Headers

| Header | 必填 | 说明 |
|--------|------|------|
| `X-API-Key` | 是（业务 API） | 配置中校验；`/health`、`/metrics` 默认不要求 |
| `X-User-Id` | 会话相关必填 | 用户 UID，用于会话隔离；见 §1.4 |
| `X-Request-ID` | 否 | 客户端可传入；缺省由服务端生成 UUID |
| `Content-Type` | POST/PUT | `application/json`（上传文档可用 `multipart/form-data`） |

### 1.2 通用响应字段

所有 JSON 对象响应（含错误）均包含：

| 字段 | 类型 | 说明 |
|------|------|------|
| `elapsed_ms` | number | 响应耗时（毫秒），自请求进入服务到写出响应 |

响应头同步带有 `X-Elapsed-Ms`。SSE 流式接口在 `done` / `error` 事件的 data 中带 `elapsed_ms`。

### 1.3 错误响应

```json
{
  "error": {
    "code": "unauthorized",
    "message": "invalid api key"
  },
  "request_id": "uuid",
  "elapsed_ms": 12
}
```

常见 HTTP 状态：`400` 参数错误（含缺 `X-User-Id` → `uid_required`）、`401` 鉴权失败、`404` 不存在或不属于当前 uid、`429` 限流（预留）、`500` 内部错误、`503` 数据库未启用。

### 1.4 最小化部署（无数据库）

配置 `database.enabled: false`（或环境变量 `DATABASE_ENABLED=false`）时不连接 PostgreSQL，服务仍可启动。

| 仍可用 | 不可用（HTTP 503） |
|--------|-------------------|
| `GET /health`（`db: disabled`） | 会话 / 补全 / Agent / 语料 / RAG / 请求日志查询 |
| `GET /api/v1/models` | |
| `POST /api/v1/chat/analyze`、`/chat/analyze/stream` | |
| `POST /api/v1/chat/intent` | |

无库时 analyze：**不写** `file_extractions` / `llm_call_logs` / 会话消息；附件与抽取 txt 仍可落盘；完整 prompt/回复仍写 `logs/llm-*.log`；无抽取缓存（每次重新识别/上传）。勿传 `conversation_id`。样例配置见 `configs/config.minimal.example.yaml`。

### 1.5 会话 uid 隔离

通过请求头 **`X-User-Id`** 标识终端用户；会话按 `uid` 隔离（同一普通 API Key 下多用户互不可见）。

当请求使用 **`auth.admin_api_keys` 中的 `X-API-Key`** 时，可查看/删除全部用户的会话与消息，并查询全部请求日志；可用 Query `uid` 按用户过滤。管理员权限只看密钥，**与 `X-User-Id` 取值无关**。创建会话仍须带 `X-User-Id`，该值会写入新会话的 uid。

| 接口 | `X-User-Id` |
|------|-------------|
| 创建会话 | **必填**（写入 uid） |
| 列出会话、详情、删除、消息列表 | 普通密钥 **必填**；管理员密钥可省略，并可跨用户 |
| `/chat/completions`、`/chat/completions/stream` | 普通密钥 **必填** 且会话须属于该 uid；管理员密钥可在任意会话上补全 |
| `/chat/analyze*` 且带 `conversation_id` | 同上 |
| `/agent/runs`（POST / stream） | 普通密钥 **必填**（写入运行 uid）；管理员密钥可省略 |
| `/agent/runs`（GET 列表）、`/agent/runs/:id` | 普通密钥 **必填**，仅本人 uid；管理员密钥可查全部并用 Query `uid` 过滤 |
| `/logs/requests*`、`/stats/tokens` | 普通密钥 **必填**，仅本人 uid；管理员密钥可查全部并用 Query `uid` 过滤 |
| 无 `conversation_id` 的 analyze、intent、models、语料/RAG 等 | 不要求 |

- 缺头：`400`，`code=uid_required`（管理员密钥在查询类接口上除外）
- 会话不属于该 uid（或不存在）：`404`，`code=not_found`（不区分）；管理员密钥除外
- 历史无 `uid` 的旧会话：普通密钥列表不可见、按 id 访问亦 404；管理员密钥可见

`GET /api/v1/models` 响应含 `is_admin`，表示当前 `X-API-Key` 是否为管理员密钥。

### 1.6 SSE 约定

流式接口：`Content-Type: text/event-stream; charset=utf-8`

```
event: delta
data: {"content":"..."}

event: done
data: {"status":"ok"}

event: error
data: {"message":"..."}
```

Agent 额外事件：`tool_call`、`tool_result`（可选 `thought`）。

---

## 2. 系统接口

### GET `/health`

健康检查。无需 API Key。`db` 为 `up` / `down` / `disabled`（最小化部署）。库未启用时仍返回 `200`，并带 `"mode":"minimal"`。

**响应** `200`

```json
{
  "status": "ok",
  "db": "up"
}
```

### GET `/metrics`

Prometheus 文本格式指标。默认无需 API Key。  
若配置 `metrics.protect: true`，则需 admin 级 API Key。

---

## 3. 会话 Conversations

均需 Header：`X-API-Key`。普通密钥另需 **`X-User-Id`**，仅返回该 uid 的会话。管理员密钥（`admin_api_keys`）可列出全库，并用 Query `uid` 过滤。创建会话仍须 `X-User-Id`。

### POST `/api/v1/conversations`

创建会话（写入请求头中的 uid）。

```json
{
  "title": "optional title",
  "system_prompt": "optional",
  "corpus_id": "optional-uuid-for-default-rag"
}
```

**响应** `201`：会话对象（含 `id`、`uid`）。

### GET `/api/v1/conversations`

当前 uid 的会话列表（管理员密钥为全库）。Query：`limit`（默认 20，最大 200）、`offset`、`uid`（仅管理员密钥时生效，按用户过滤）、`include_deleted`（`1`/`true`/`yes` 时含软删会话，供会话历史页）。

会话对象含可选 `deleted_at`（RFC3339；未删则省略）。响应另含 `items`、`total`、`limit`、`offset`、`scope_admin`。

### GET `/api/v1/conversations/:id`

详情（含已软删）；不属于当前 uid → `404`。管理员密钥时按 id 直查。

### DELETE `/api/v1/conversations/:id`

软删会话（写 `deleted_at`，**保留 messages**）；不属于当前 uid → `404`。管理员密钥时可删任意会话。已删会话不可再写入（续聊/钉钉会新建会话）。

### GET `/api/v1/conversations/:id/messages`

消息列表；先校验会话归属（含已软删）。管理员密钥时按 id 读取。

---

## 4. 聊天 Chat

多厂商说明见 [MULTI_LLM.md](./MULTI_LLM.md)。可选 `provider`（`deepseek` / `qwen` / `kimi` / `doubao`），未传则用配置默认厂商。

### GET `/api/v1/models`

列出 YAML 中配置的厂商（含是否已配 key，**不含密钥**）。响应另含 `is_admin`（当前密钥是否在 `admin_api_keys`）。

### POST `/api/v1/chat/completions`

同步补全（非流式）。普通密钥 **必填** `X-User-Id`，且 `conversation_id` 须属于该 uid，否则 `404`。管理员密钥可对任意会话补全。

普通对话默认开启 RAG（`chat.rag_enabled`，可用 `CHAT_RAG_ENABLED=false` 关闭）：请求未传 `rag` 时**只用本轮用户输入检索语料库**并注入 system，历史消息仅作为大模型上下文；未指定 `corpus_id` 时搜索全部语料库。工具集为显式配置的 `agent.default_tools` 与 `chat.tools` 的并集；两者都为空时不挂工具，直接请求模型。其中 `knowledge_search` 固定使用本轮用户输入，不采用模型根据历史改写的查询词。`usage` 为各轮累计。轮数上限 `chat.max_tool_steps`；设 `chat.tools_enabled: false` 时不并入 `chat.tools`。

```json
{
  "conversation_id": "uuid",
  "message": "用户问题",
  "provider": "deepseek",
  "model": "deepseek-v4-flash",
  "rag": {
    "enabled": true,
    "corpus_id": "uuid",
    "top_k": 5
  },
  "temperature": 0.7,
  "max_tokens": 2048
}
```

省略 `rag` 等同于默认开启；显式 `"rag": {"enabled": false}` 可关闭本轮检索。`corpus_id` 可省略以检索全部语料。
**响应** `200`

```json
{
  "conversation_id": "uuid",
  "message_id": "uuid",
  "content": "助手回复",
  "usage": {
    "prompt_tokens": 100,
    "completion_tokens": 50,
    "total_tokens": 150
  }
}
```

### POST `/api/v1/chat/completions/stream`

流式补全。请求体同同步接口（含 `X-User-Id` / 管理员密钥规则）。SSE 事件：`delta`、`done`、`error`。

### POST `/api/v1/chat/analyze`

**上传文件直接交给大模型分析，不写入语料库。**  
适合：合同 PDF 抽字段，一次性返回 JSON。  
带 `conversation_id` 时：普通密钥须 `X-User-Id` 且会话属该 uid；管理员密钥可关联任意会话。无会话时可省略。

#### 合同抽字段示例（推荐）

```bash
curl -X POST http://localhost:18090/api/v1/chat/analyze \
  -H "X-API-Key: change-me-api-key" \
  -F "file=@/path/to/contract.pdf" \
  -F "provider=deepseek" \
  -F 'fields=["合同名称","合同编号","合同联系人","合同有效期"]'
```

也可用逗号分隔：`-F "fields=合同名称,合同编号,合同联系人,合同有效期"`

**成功响应（关注 `data`）**：

```json
{
  "data": {
    "合同名称": "XX技术服务合同",
    "合同编号": "HT-2026-001",
    "合同联系人": "张三",
    "合同有效期": "2026-01-01 至 2026-12-31"
  },
  "file_name": "contract.pdf",
  "file_chars": 12345,
  "truncated": false,
  "content": "{...}",
  "usage": { "prompt_tokens": 1000, "completion_tokens": 80, "total_tokens": 1080 }
}
```

找不到的字段值为 `null`。业务侧直接用 `data` 即可。

#### 自定义问题 + 强制 JSON

```bash
curl -X POST http://localhost:18090/api/v1/chat/analyze \
  -H "X-API-Key: change-me-api-key" \
  -F "file=@/path/to/contract.pdf" \
  -F "response_format=json" \
  -F "message=根据文件，请帮我分析出：合同名称、合同编号、合同联系人、合同有效期，并以 JSON 对象返回"
```

#### 表单字段

| 字段 | 必填 | 说明 |
|------|------|------|
| `file` | 是 | pdf/docx/txt/图片等 |
| `fields` | 与 message 二选一 | 抽取字段列表（JSON 数组或逗号分隔）；有则自动要求 JSON |
| `message` | 与 fields 二选一 | 自定义问题 |
| `force_reread` | 否 | `true`：强制重新识别；**成功后**才软删旧缓存 |
| `provider` / `model` | 否 | 对话厂商与模型。`qwen`/`kimi` 走云端传文件；`deepseek` 等走本机读文件 |
| `conversation_id` | 否 | 有则写入会话；无则一次性 |

成功响应额外字段：`cache_hit`、`content_hash`、`extraction_id`、`extract_backend`（multipart 上传时）。

**识别方式（由 `provider` 决定，不再使用 extract_backend）：**

| provider | 行为 |
|----------|------|
| `qwen` | 上传到通义 → 用 `file_id` 直接对话（默认 `qwen-long`）→ **异步**拉正文写库 |
| `kimi` | 上传到 Kimi → 拉正文 → 对话 + 落库 |
| `deepseek` 等 | 本机 OCR/解析 → 正文塞进 prompt 对话 |

同一文件强刷/抽取时若写锁被占用，返回 HTTP 409：`文档正在识别中`（进程内读写锁）。

同一文件（内容 SHA256 相同）再次上传且未传 `force_reread` 时，直接使用上次抽取文本，跳过 OCR。原始文件与抽取 txt 保存在 `attachments/YYYY/MM/DD/`（见 [DB_SCHEMA.md](./DB_SCHEMA.md) `file_extractions`）。

JSON 请求体也可用：`content`（正文）+ `fields` / `message`（不走文件缓存）。

过长正文默认截断约 8 万字（`truncated: true`）。扫描版 PDF 需本机 OCR。

### POST `/api/v1/chat/intent`

用户自然语言意图分析（**不写库**）。默认厂商 **`qwen`**，也可传 `provider` / `model`。

适合「乐推小助手」口语模版：授权、充值、退币、转账、永久封停、查余额、复制账户等。同一次输入只允许一种操作大类；转账禁止批量。提示词见代码 `internal/service/intent/prompt.go`。

```json
{
  "text": "12345充100",
  "provider": "qwen",
  "model": "qwen-plus"
}
```

**响应** `200`（业务结果看 `code`）

```json
{
  "code": 0,
  "msg": "",
  "data": [
    {
      "media_account_id": "12345",
      "media_account_id_in": "",
      "Mobile": "",
      "icon_amount": 100,
      "TransferTryBest": false,
      "media_account_ids": [],
      "KeyWordType": 10,
      "KeyWordTypeStr": "充值",
      "ForbiddenReason": "",
      "AuthCode": "",
      "CopyNumber": 0,
      "CopyTaskNo": ""
    }
  ],
  "provider": "qwen",
  "model": "qwen-plus",
  "prompt_tokens": 100,
  "completion_tokens": 50,
  "request_id": "uuid"
}
```

`KeyWordType` 对齐 `EnumWeChat_KeyWordType`。`Mobile` 仅短信授权使用，勿与 `media_account_id` 混用。封停原因用 `ForbiddenReason`，授权码用 `AuthCode`，复制数量用 `CopyNumber`，复制任务编号用 `CopyTaskNo`。每次请求独立解析、无上下文。若无法识别为充/退/转等操作意图：`code=1`，`data=[]`，`msg` 为模型对用户问题的正常自然语言回答（HTTP 仍为 200）。

---

### POST `/api/v1/chat/analyze/stream`

同上，SSE：`delta` / `done` / `error`。结构化结果在 `done` 的 `data` 里；抽字段场景更推荐同步接口。

---

## 5. Agent

工具名、中文描述约定、**如何新增 Tool** 见 [AGENT_TOOLS.md](./AGENT_TOOLS.md)。

### GET `/api/v1/agent/tools`

列出后端**实际注册**的工具（含中文 `description`）。`default=true` 表示出现在 `agent.default_tools` 中。未注册的配置项不会出现。

响应：`{ "items": [{ "name", "description", "default" }] }`。

### GET `/api/v1/agent/runs`

当前 uid 的 Agent 运行列表（管理员密钥为全库）。Query：`limit`（默认 20，最大 200）、`offset`、`uid`（仅管理员密钥时生效）、`status`（`running` / `succeeded` / `failed`）、`conversation_id`。

响应含 `items`、`total`、`limit`、`offset`、`scope_admin`。无 uid 的历史运行：管理员可见；普通密钥仅当该运行绑定了自己的会话时可见。

### POST `/api/v1/agent/runs`

同步 Agent 运行（适合短任务）。普通密钥须 `X-User-Id`（写入运行 uid）；带 `conversation_id` 时会话须属于该 uid。管理员密钥可省略 `X-User-Id`，并可关联任意会话。

```json
{
  "conversation_id": "uuid",
  "input": "帮我查知识库里关于 SLA 的说明",
  "provider": "deepseek",
  "model": "deepseek-v4-flash",
  "max_steps": 8,
  "tools": ["knowledge_search", "dbconn", "generate_file", "letui_assistant"],
  "rag": {
    "corpus_id": "uuid",
    "top_k": 5
  }
}
```

**响应** `200`：最终文本、`run_id`、`steps` 摘要、`usage`。

`tools` 是本次请求选择的工具；若配置了 `agent.default_tools`，运行时与其取并集。两者都为空时 Agent 退化为普通模型调用，不会报“无工具”错误。`generate_file` 生成 Excel，并在回复里给出 `GET /api/v1/exports/{id}` 下载链接（无需 API Key；`server.public_base_url` 决定链接前缀）。`from_query=true` 时直接写入本次 `dbconn` query 的全部行。可选 `dbconn`（独立 MySQL 业务库：先 `schema` 对照表/列注释，再只读 `query`）。`letui_assistant` 是乐推充值小助手：把充值/退币/转账等原文交给意图分析。`code=0` 时立刻返回 `phase=accepted` 的受理回执，并按钉钉群档案上的充值开关、地址和 Token 在后台调用充值接口（最长约 5 分钟），润色后再写第二条助手消息；没有群配置时第二段说明未绑定。`code=1` 仍是单次回复。挂上后遇到这类消息会首轮强制调用。没有全局 `letui` 配置。进程重启会丢掉尚未完成的内存任务。运行开始时会按问题检索语料并注入 system；有摘录时按其中流程追问或调工具。未配置 `dbconn.dsn` 或环境变量 `BIZ_DATABASE_URL` 时该工具不会注册。`dbconn.ssh.enabled` / `BIZ_SSH_ENABLED` 为 SSH 开关。打开后用用户名密码（`ssh.user` / `ssh.password` 或 `BIZ_SSH_USER` / `BIZ_SSH_PASSWORD`）经隧道连接，并自动保活、断线重连。未传 `rag.corpus_id` 时检索全部语料。

### POST `/api/v1/agent/runs/stream`

流式 Agent。请求体同上。SSE：`tool_call`、`tool_result`、`delta`、`done`、`error`。

示例：

```
event: tool_call
data: {"name":"knowledge_search","arguments":{"query":"SLA"}}

event: tool_result
data: {"name":"knowledge_search","content":"..."}

event: delta
data: {"content":"根据知识库..."}

event: done
data: {"status":"ok","run_id":"uuid"}
```

### GET `/api/v1/agent/runs/:id`

查询某次 Agent 运行及步骤（调试/审计）。不属于当前 uid → `404`。管理员密钥时按 id 直查。

---

## 6. 语料 Corpus

### POST `/api/v1/corpora`

```json
{
  "name": "product-docs",
  "description": "产品文档"
}
```

### GET `/api/v1/corpora`

列表。

### GET `/api/v1/corpora/:id`

详情（含文档数、chunk 数等统计，可选）。

### PATCH `/api/v1/corpora/:id`

修改语料库名称（必填）与描述（可选）。名称须唯一。

```json
{
  "name": "供应商付款",
  "description": "付款规则（可选）"
}
```

仅改名称时可省略 `description`；传入 `description`（含空字符串）会更新描述字段。

### DELETE `/api/v1/corpora/:id`

删除语料及下属文档/chunk。

### POST `/api/v1/corpora/:id/documents`

上传文档。`multipart/form-data`：

- 单文件：字段名 `file`（兼容旧客户端）
- **批量**：字段名 `files`（可重复多个），或同一请求多个 `file`
- 可选 `force_reread`（强制重新抽取并软删旧缓存）

支持：

- 文本：txt/md/…
- Word：docx
- PDF：文字层提取；扫描件 OCR
- 图片：png/jpg/…（OCR）

每个文件单独写入一篇文档并单独建索引，正文不会拼成一篇。单文件成功响应含 `document`、`cache_hit`、`content_hash`、`extraction_id`。  
多文件响应：

```json
{
  "items": [
    { "filename": "a.md", "document": {}, "cache_hit": false },
    { "filename": "b.pdf", "error": "unsupported file type ..." }
  ],
  "ok": 1,
  "failed": 1
}
```

全部失败 → `400`；部分成功 → `207`；全部成功 → `201`。

或 JSON：

```json
{
  "title": "sla.md",
  "content": "全文..."
}
```

multipart 附件缓存见 [EXTRACT.md](./EXTRACT.md)、[DB_SCHEMA.md](./DB_SCHEMA.md) `file_extractions`。

服务端：解析/OCR（或命中缓存）→ 分块 → Embedding → 写入 `chunks`。

### GET `/api/v1/corpora/:id/documents`

文档列表。每条带 `kind`：`file`（上传文件）或 `text`（粘贴文本）。旧数据未写 `kind` 时，按 `source` 扩展名推断。

### GET `/api/v1/corpora/:id/documents/:doc_id`

文档详情，含 `kind` 与 `content`（原文；旧文档由分块拼回）。

### GET `/api/v1/corpora/:id/documents/:doc_id/file`

打开或下载这一篇上传时保存的原始文件。PDF、图片为 inline，其余为附件下载。粘贴文本和 txt/md 等文本不走此接口，用文档详情直接打开正文。仅 `kind=file`。找不到原件 → `404`。

### POST `/api/v1/corpora/:id/documents/:doc_id/reupload`

替换该文档并只重建这一篇的索引，不影响同库其他文档。文件用 `multipart/form-data`，字段名 `file`。粘贴文本用 `application/json`：`{"title","content"}`，`content` 不能为空。文档不存在 → `404`。

### DELETE `/api/v1/corpora/:id/documents/:doc_id`

删除文档及其 chunks。

### POST `/api/v1/corpora/:id/reindex`

重建索引（重新 Embedding；可选重建 pgvector 索引）。

---

## 6.1 钉钉群语料绑定

钉钉 Stream 入站会按 `conversationId` 写入 `dingtalk_chats`（群 ID + 群名）。控制台「知识库 → 钉钉群」可给每个会话绑定多个语料库。未绑定则仍检索全部语料库。

### GET `/api/v1/dingtalk/chats`

列表（按最近消息时间倒序）。

**响应** `200`

```json
{
  "items": [
    {
      "id": "uuid",
      "conversation_id": "cidXXXX",
      "title": "采购群",
      "conversation_type": "2",
      "is_group": true,
      "last_seen_at": "2026-09-24T06:00:00Z",
      "prefix_prompt": "",
      "history_limit": 0,
      "tools": [],
      "corpus_ids": ["uuid"],
      "corpora": [{ "id": "uuid", "name": "供应商付款" }]
    }
  ]
}
```

### POST `/api/v1/dingtalk/messages`

主动往钉钉**群**发一条消息，支持 `@` 成员或 `@所有人`。

也可用 `POST /api/v1/dingtalk/chats/:id/messages`（路径里的 `id` 为档案 UUID，可省略 body 里的 `chat_id`）。

```json
{
  "chat_id": "档案 uuid，与 conversation_id 二选一",
  "conversation_id": "钉钉 openConversationId",
  "text": "充值已受理，请留意到账通知",
  "title": "可选，markdown 首屏标题，默认「群消息」",
  "at_user_ids": ["senderStaffId"],
  "at_all": false,
  "session_webhook": "入站回调里的 sessionWebhook；需要 @ 时必填",
  "msgtype": "text"
}
```

说明：

- 目标必须是群聊（`conversation_type=2`）。
- **需要 `@` 时必须传 `session_webhook`**。钉钉 `OrgGroupSend` 暂不支持 `@`；只有 sessionWebhook（或自定义机器人 webhook）能真正 @ 到人。`sessionWebhook` 有时效，应使用本轮入站回调里的值。
- 有 `@` 时默认 `msgtype=text`（高亮）；无 `@` 时默认 `markdown`。也可显式传 `text` / `markdown`。
- 无 `@` 且不传 `session_webhook` 时，走 `OrgGroupSend` 主动群发。
- 档案不存在 → `404`；参数不合法 → `400`。

**响应** `200`

```json
{
  "conversation_id": "cidXXXX",
  "channel": "session_webhook",
  "msgtype": "text",
  "at_user_ids": ["senderStaffId"],
  "at_all": false
}
```

### PUT `/api/v1/dingtalk/chats/:id/corpora`

整表替换绑定。`id` 为档案 UUID（不是钉钉 conversationId）。空数组表示解除全部绑定。

```json
{
  "corpus_ids": ["uuid-1", "uuid-2"]
}
```

语料库不存在 → `400`；档案不存在 → `404`。

### PUT `/api/v1/dingtalk/chats/:id/prefix`

保存该群/单聊的前置提示词。空字符串清除。超过 4000 字 → `400`；档案不存在 → `404`。保存后下一条消息生效，并放在系统提示最前面。有工具时默认首轮强制 function call。原文包含「不要查库」时，首轮允许直接追问，不强制先调用工具。

```json
{
  "prefix_prompt": "查询供应商系统时，必须同时具备供应商名称和标签才能确定唯一一条数据。如果用户只提供了名称、没有标签，先提示用户补充标签，不要查库。"
}
```

### PUT `/api/v1/dingtalk/chats/:id/history-limit`

保存该群/单聊带入大模型的历史消息条数。`0` 或不传按 `0` 处理，表示不带历史。钉钉回复不使用配置文件里的 `llm.max_history`。超过 200 或负数 → `400`；档案不存在 → `404`。保存后下一条消息生效。

```json
{
  "history_limit": 8
}
```

### PUT `/api/v1/dingtalk/chats/:id/recharge`

保存该群是否开启充值，以及充值接口地址和 Token。乐推充值小助手的第二段回复只读这里，不读全局配置。开启时地址和 Token 都不能空。关闭时可以保留或清空已填内容。档案不存在 → `404`。

```json
{
  "recharge_enabled": true,
  "recharge_api": "https://example.com/recharge",
  "recharge_token": "secret"
}
```

### PUT `/api/v1/dingtalk/chats/:id/tools`

保存该群要使用的工具，空数组表示不挂任何工具。未注册的工具名 → `400`；档案不存在 → `404`。回复时只使用这里保存的名单，不并入 `agent.default_tools` 或 `chat.tools`。

```json
{
  "tools": ["dbconn"]
}
```

### GET `/api/v1/dingtalk/reply-mode`

当前钉钉回复模式。`from_store=false` 时使用配置文件 / `DINGTALK_REPLY_MODE` 的启动默认值。

```json
{
  "reply_mode": "agent",
  "from_store": true,
  "options": [
    { "value": "chat", "label": "对话（CompleteStream）", "hint": "钉钉消息走对话 Completions，预检索结果注入 system。" },
    { "value": "agent", "label": "钉钉预检索 Agent", "hint": "先检索语料，再走 Agent.Run。" },
    { "value": "web", "label": "同控制台 Agent 薄包装", "hint": "与控制台 Agent 页同一套 Run，不预注入检索结果。" }
  ]
}
```

### PUT `/api/v1/dingtalk/reply-mode`

写入 `app_settings` 并立即切换后续钉钉消息的回复模式，无需重启。

```json
{ "reply_mode": "web" }
```

`reply_mode` 只能是 `chat`、`agent`、`web`，否则 `400`。响应与 GET 相同，`from_store` 为 `true`。

---

## 7. RAG 调试

### POST `/api/v1/rag/search`

```json
{
  "corpus_id": "uuid",
  "query": "SLA 响应时间",
  "top_k": 5
}
```

**响应** `200`

```json
{
  "results": [
    {
      "chunk_id": "uuid",
      "document_id": "uuid",
      "content": "...",
      "score": 0.12,
      "metadata": {}
    }
  ],
  "max_distance": 0.55
}
```

`score` 为 pgvector 余弦距离（越小越相似）。`max_distance` 来自配置 `rag.max_distance`：大于该值的命中不会出现在 `results` 中；`<=0` 表示不过滤。对话补全、Agent `knowledge_search`、钉钉检索使用同一阈值。

---

## 8. 请求日志

### GET `/api/v1/logs/requests`

查询请求日志（需 `X-API-Key`）。普通密钥另需 `X-User-Id`，仅返回该 uid 的记录；管理员密钥可查全部，并用 Query `uid` 过滤。

Query：`limit`、`offset`、`request_id`、`conversation_id`、`agent_run_id`、`from`、`to`、`path`。

**响应**：`request_logs` 列表（含摘要字段，大字段可截断）。

### GET `/api/v1/logs/requests/:id`

单条详情（含更完整 body 预览）。钉钉 Stream 入站也会写入 `request_logs`（`method=STREAM`，`path=/dingtalk/bot/messages`，`request_id` 为钉钉 `msgId`）。详情额外返回 `llm_calls`：同一 `request_id` 下的 `llm_call_logs` 摘要（完整 prompt/回复仍在 `logs/llm-*.log`）。

### GET `/api/v1/stats/tokens`

按模型汇总 `llm_call_logs` 的 prompt / completion token。时区 `Asia/Shanghai`：今日为当天 0 点起，本周为周一 0 点起，本月为当月 1 日 0 点起。

普通密钥仅统计本人 `request_logs.uid` 关联到的调用；管理员密钥默认全库，可用 Query `uid` 过滤。

响应含 `items`（每行一个 provider+model）、`totals`（累计 / 日 / 周 / 月）、`timezone`、`day_from` / `week_from` / `month_from`。

---

## 9. 接口一览

| 模块 | 方法 | 路径 | 鉴权 |
|------|------|------|------|
| Health | GET | `/health` | 否 |
| Metrics | GET | `/metrics` | 默认否 |
| Conversations | CRUD | `/api/v1/conversations` | 是 |
| Messages | GET | `/api/v1/conversations/:id/messages` | 是 |
| Models | GET | `/api/v1/models` | 是 |
| Chat | POST | `/api/v1/chat/completions` | 是 |
| Chat Stream | POST | `/api/v1/chat/completions/stream` | 是 |
| Chat Analyze | POST | `/api/v1/chat/analyze` | 是 |
| Chat Analyze Stream | POST | `/api/v1/chat/analyze/stream` | 是 |
| Chat Intent | POST | `/api/v1/chat/intent` | 是 |
| Agent Tools | GET | `/api/v1/agent/tools` | 是 |
| Agent | POST | `/api/v1/agent/runs` | 是 |
| Agent Stream | POST | `/api/v1/agent/runs/stream` | 是 |
| Agent Runs | GET | `/api/v1/agent/runs` | 是 |
| Agent Run | GET | `/api/v1/agent/runs/:id` | 是 |
| Corpus | CRUD + upload | `/api/v1/corpora`、`.../documents` | 是 |
| DingTalk chats | GET / PUT bind | `/api/v1/dingtalk/chats`、`.../corpora` | 是 |
| DingTalk reply mode | GET / PUT | `/api/v1/dingtalk/reply-mode` | 是 |
| Reindex | POST | `/api/v1/corpora/:id/reindex` | 是 |
| RAG | POST | `/api/v1/rag/search` | 是 |
| Logs | GET | `/api/v1/logs/requests` | 是 |
| Token Stats | GET | `/api/v1/stats/tokens` | 是 |

钉钉群机器人收消息仍走进程内 Stream，详见 [DINGTALK.md](./DINGTALK.md)。会话 `uid` 优先钉钉 `senderStaffId`，为空时用 `senderUnionId`，`channel=dingtalk`。群档案与语料绑定见上节 `/api/v1/dingtalk/chats`。`dingtalk.reply_mode` 是启动默认值：`chat`（`CompleteStream`）、`agent`（钉钉预检索后的 `Agent.Run`）、`web`（与 `/agent/runs` 同一套薄包装，不预注入 hits）。控制台概览通过 `/api/v1/dingtalk/reply-mode` 覆盖后写入 `app_settings`，优先于配置文件。`agent` / `web` 均写入 `agent_runs`。

---

## 10. 里程碑对应

| 里程碑 | 优先实现的接口 |
|--------|----------------|
| M1 | `/health`、`/metrics`、鉴权中间件骨架 |
| M2 | Conversations、Chat（含 stream） |
| M3 | Corpus、RAG search、Chat 可选 RAG |
| M4 | Agent runs（含 stream） |
| M5 | Logs 查询、用量相关扩展 |
