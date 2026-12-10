<template>
  <div class="page">
    <PageHero :items="hero" />

    <div class="toolbar">
      <el-form inline @submit.prevent="search">
        <el-form-item label="名称">
          <el-input
            v-model="nameInput"
            clearable
            placeholder="按名称模糊查询"
            style="width: 200px"
            @keyup.enter="search"
          />
        </el-form-item>
        <el-form-item label="类型">
          <el-select v-model="kind" style="width: 140px">
            <el-option label="全部" value="all" />
            <el-option label="群聊" value="group" />
            <el-option label="单聊" value="direct" />
          </el-select>
        </el-form-item>
        <el-form-item label="是否支持充值">
          <el-select v-model="rechargeFilter" style="width: 140px">
            <el-option label="全部" value="all" />
            <el-option label="支持" value="yes" />
            <el-option label="不支持" value="no" />
          </el-select>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" @click="search">查询</el-button>
          <el-button :loading="loading" @click="load">刷新</el-button>
        </el-form-item>
      </el-form>
      <div class="toolbar-summary">
        共 {{ filtered.length }} 个会话。点「编辑」修改绑定与规则；回复模式和模型留空时跟随全局默认，保存后下一条消息生效。
      </div>
    </div>

    <div class="table-card">
      <el-table :data="filtered" v-loading="loading" stripe :empty-text="emptyText">
        <el-table-column label="类型" width="90">
          <template #default="{ row }">
            <el-tag v-if="row.is_group" size="small" type="warning" effect="light">群聊</el-tag>
            <el-tag v-else size="small" effect="light">单聊</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="title" label="名称" min-width="160" show-overflow-tooltip />
        <el-table-column prop="conversation_id" label="群 ID" min-width="220" show-overflow-tooltip />
        <el-table-column label="是否支持充值" width="120">
          <template #default="{ row }">
            <el-tag v-if="row.recharge_enabled" size="small" type="success" effect="light">支持</el-tag>
            <el-tag v-else size="small" type="info" effect="light">不支持</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="绑定语料库" min-width="220">
          <template #default="{ row }">
            <div v-if="corpusNames(row).length" class="cell-tags">
              <el-tag v-for="name in corpusNames(row)" :key="name" size="small" effect="plain">{{ name }}</el-tag>
            </div>
            <span v-else class="muted">全部库</span>
          </template>
        </el-table-column>
        <el-table-column label="工具" min-width="180">
          <template #default="{ row }">
            <div v-if="shownTools(row).length" class="cell-tags">
              <el-tag v-for="name in shownTools(row)" :key="name" size="small" type="info" effect="plain">{{ name }}</el-tag>
            </div>
            <span v-else class="muted">未挂工具</span>
          </template>
        </el-table-column>
        <el-table-column label="模型" min-width="180" show-overflow-tooltip>
          <template #default="{ row }">
            <span v-if="llmValue(row)">{{ row.llm_provider }} / {{ row.llm_model }}</span>
            <span v-else class="muted">默认模型</span>
          </template>
        </el-table-column>
        <el-table-column label="最近消息" width="180">
          <template #default="{ row }">{{ formatTime(row.last_seen_at) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="90" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="openEdit(row)">编辑</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-drawer v-model="editOpen" :title="editTitle" size="520px" destroy-on-close>
      <el-form v-if="editRow" label-position="top" class="edit-form">
        <el-form-item label="绑定语料库">
          <el-select
            v-model="editDraft.corpus_ids"
            multiple
            filterable
            clearable
            collapse-tags
            collapse-tags-tooltip
            placeholder="未绑定则检索全部库"
            style="width: 100%"
          >
            <el-option v-for="c in corpora" :key="c.id" :label="c.name" :value="c.id" />
          </el-select>
        </el-form-item>

        <el-form-item label="工具">
          <el-select
            v-model="editDraft.tools"
            multiple
            filterable
            collapse-tags
            collapse-tags-tooltip
            placeholder="选择工具"
            style="width: 100%"
          >
            <el-option
              v-for="t in toolCatalog"
              :key="t.name"
              :label="t.name"
              :value="t.name"
              :title="t.description"
            />
          </el-select>
        </el-form-item>

        <el-form-item label="模型">
          <el-select
            v-model="editDraft.llm"
            filterable
            clearable
            placeholder="默认模型"
            style="width: 100%"
          >
            <el-option-group v-for="g in editModelGroups" :key="g.provider" :label="groupLabel(g)">
              <el-option
                v-for="m in g.models"
                :key="g.provider + '::' + m"
                :label="m"
                :value="g.provider + '::' + m"
              />
            </el-option-group>
          </el-select>
        </el-form-item>

        <el-form-item label="是否支持充值">
          <el-switch v-model="editDraft.recharge_enabled" active-text="支持" inactive-text="不支持" />
        </el-form-item>
        <template v-if="editDraft.recharge_enabled">
          <el-form-item label="充值 API" required>
            <el-input v-model="editDraft.recharge_api" clearable placeholder="https://example.com/recharge" />
          </el-form-item>
          <el-form-item label="Token" required>
            <el-input
              v-model="editDraft.recharge_token"
              clearable
              show-password
              placeholder="充值接口鉴权 Token"
            />
          </el-form-item>
        </template>

        <el-form-item label="数据字典">
          <el-tree-select
            v-model="editDraft.dictionary_document_id"
            :data="dictionaryTree"
            filterable
            clearable
            check-strictly
            :render-after-expand="false"
            placeholder="选择一篇语料"
            no-data-text="暂无语料文档"
            no-match-text="没有匹配的语料"
            popper-class="dict-tree-popper"
            style="width: 100%"
          >
            <template #default="{ node, data }">
              <span
                class="dict-tree-label"
                :class="{ 'is-group': !data.title }"
                @click="onDictionaryLabelClick($event, node, data)"
              >{{ data.title || data.label }}</span>
            </template>
          </el-tree-select>
        </el-form-item>

        <el-form-item label="上下文条数">
          <el-input
            v-model="editDraft.history_limit_text"
            maxlength="3"
            placeholder="0 表示不带历史"
          />
        </el-form-item>

        <el-form-item label="前置提示词">
          <el-input
            v-model="editDraft.prefix_prompt"
            type="textarea"
            :rows="8"
            maxlength="4000"
            show-word-limit
            placeholder="留空表示不附加群规则"
          />
        </el-form-item>

        <el-form-item label="回复模式">
          <el-select v-model="editDraft.reply_mode" style="width: 100%">
            <el-option :label="defaultReplyLabel" value="" />
            <el-option v-for="opt in replyModeOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editOpen = false">取消</el-button>
        <el-button type="primary" :loading="editSaving" @click="saveEdit">保存</el-button>
      </template>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { ElMessage } from "element-plus";
import { ChatDotRound, Collection, Link } from "@element-plus/icons-vue";
import { requestJSON, formatAPIError } from "@/api/client";
import PageHero, { type HeroItem } from "@/components/PageHero.vue";
import type { AgentTool, Corpus, DingTalkChat, Document, LLMModelGroup, ReplyModeOption, ReplyModeSetting } from "@/api/types";

interface DictionaryGroup {
  id: string;
  name: string;
  documents: { id: string; title: string }[];
}

interface DictionaryTreeNode {
  value: string;
  label: string;
  title?: string;
  disabled?: boolean;
  children?: DictionaryTreeNode[];
}

interface DictionaryTreeState {
  isLeaf: boolean;
  expanded: boolean;
  expand: () => void;
  collapse: () => void;
}

interface EditDraft {
  corpus_ids: string[];
  tools: string[];
  llm: string;
  recharge_enabled: boolean;
  recharge_api: string;
  recharge_token: string;
  dictionary_document_id: string;
  history_limit_text: string;
  prefix_prompt: string;
  reply_mode: string;
}

const hero: HeroItem[] = [
  { icon: ChatDotRound, title: "钉钉会话", desc: "按群 ID 记录名称，与发言人会话分开", tone: "blue" },
  { icon: Collection, title: "多库绑定", desc: "一个群可绑多个语料库，只在这些库里检索", tone: "green" },
  { icon: Link, title: "未绑定", desc: "未绑定任何库时仍检索全部语料库", tone: "orange" },
];

const loading = ref(false);
const kind = ref<"all" | "group" | "direct">("all");
const rechargeFilter = ref<"all" | "yes" | "no">("all");
const nameInput = ref("");
const nameQuery = ref("");
const rows = ref<DingTalkChat[]>([]);
const corpora = ref<Corpus[]>([]);
const dictionaryGroups = ref<DictionaryGroup[]>([]);
const toolCatalog = ref<AgentTool[]>([]);
const modelGroups = ref<LLMModelGroup[]>([]);
const replyModeOptions = ref<ReplyModeOption[]>([
  { value: "chat", label: "对话（CompleteStream）", hint: "钉钉消息走对话 Completions，预检索结果注入 system。" },
  { value: "agent", label: "钉钉预检索 Agent", hint: "先检索语料，再走 Agent.Run。" },
  { value: "web", label: "同控制台 Agent 薄包装", hint: "与控制台 Agent 页同一套 Run，不预注入检索结果。" },
]);
const globalReplyMode = ref("chat");

const editOpen = ref(false);
const editSaving = ref(false);
const editRow = ref<DingTalkChat | null>(null);
const editDraft = reactive<EditDraft>({
  corpus_ids: [],
  tools: [],
  llm: "",
  recharge_enabled: false,
  recharge_api: "",
  recharge_token: "",
  dictionary_document_id: "",
  history_limit_text: "",
  prefix_prompt: "",
  reply_mode: "",
});

const editTitle = computed(() => {
  const name = editRow.value?.title || "会话";
  return `编辑会话 · ${name}`;
});

const filtered = computed(() => {
  let list = rows.value;
  if (kind.value === "group") list = list.filter((r) => r.is_group);
  else if (kind.value === "direct") list = list.filter((r) => !r.is_group);
  if (rechargeFilter.value === "yes") list = list.filter((r) => r.recharge_enabled);
  else if (rechargeFilter.value === "no") list = list.filter((r) => !r.recharge_enabled);
  const kw = nameQuery.value.trim().toLowerCase();
  if (!kw) return list;
  return list.filter((r) => (r.title || "").toLowerCase().includes(kw));
});

const emptyText = computed(() =>
  nameQuery.value.trim() || rechargeFilter.value !== "all" ? "没有匹配的会话" : "暂无钉钉会话，请先在群里 @ 机器人",
);

const defaultReplyLabel = computed(() => {
  const label = replyModeOptions.value.find((opt) => opt.value === globalReplyMode.value)?.label || globalReplyMode.value;
  return `默认（当前全局：${label}）`;
});

function search() {
  nameQuery.value = nameInput.value.trim();
}

const dictionaryTree = computed<DictionaryTreeNode[]>(() =>
  dictionaryGroups.value.map((g) => ({
    value: `group:${g.id}`,
    label: g.name,
    disabled: true,
    children: g.documents.map((d) => ({
      value: d.id,
      label: `${g.name} / ${d.title}`,
      title: d.title,
    })),
  })),
);

function onDictionaryLabelClick(event: MouseEvent, node: DictionaryTreeState, data: DictionaryTreeNode) {
  if (data.title) return;
  event.stopPropagation();
  const open = (event.currentTarget as HTMLElement).closest(".el-tree-node")?.getAttribute("aria-expanded") === "true";
  if (open) {
    if (!node.expanded) node.expand();
    node.collapse();
    return;
  }
  if (node.expanded) node.collapse();
  node.expand();
}

function formatTime(v: string): string {
  if (!v) return "-";
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? v : d.toLocaleString("zh-CN", { hour12: false });
}

function shownTools(row: DingTalkChat): string[] {
  return row.tools || [];
}

function corpusNames(row: DingTalkChat): string[] {
  const ids = row.corpus_ids || [];
  if (!ids.length) return [];
  const byID = new Map(corpora.value.map((c) => [c.id, c.name]));
  return ids.map((id) => byID.get(id) || id);
}

function selectedTools(selected: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const n of selected) {
    if (!n || seen.has(n)) continue;
    seen.add(n);
    out.push(n);
  }
  return out;
}

function sameStringSet(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  const set = new Set(b);
  return a.every((v) => set.has(v));
}

function parseLLM(value: string): { provider: string; model: string } {
  const raw = value || "";
  const sep = raw.indexOf("::");
  if (sep < 0) return { provider: "", model: "" };
  return { provider: raw.slice(0, sep), model: raw.slice(sep + 2) };
}

function normalizeChat(row: DingTalkChat): DingTalkChat {
  return {
    ...row,
    corpus_ids: row.corpus_ids || [],
    tools: row.tools || [],
    dictionary_document_id: row.dictionary_document_id || "",
    reply_mode: row.reply_mode || "",
    llm_provider: row.llm_provider || "",
    llm_model: row.llm_model || "",
    recharge_enabled: !!row.recharge_enabled,
    recharge_api: row.recharge_api || "",
    recharge_token: row.recharge_token || "",
    prefix_prompt: row.prefix_prompt || "",
    history_limit: row.history_limit || 0,
  };
}

function applyChat(updated: DingTalkChat) {
  const i = rows.value.findIndex((r) => r.id === updated.id);
  if (i < 0) return;
  rows.value[i] = normalizeChat(updated);
}

async function load() {
  loading.value = true;
  try {
    const [chatRes, corpusRes, toolRes] = await Promise.all([
      requestJSON<{ items: DingTalkChat[] }>("/api/v1/dingtalk/chats"),
      requestJSON<{ items: Corpus[] }>("/api/v1/corpora"),
      requestJSON<{ items: AgentTool[] }>("/api/v1/agent/tools"),
    ]);
    rows.value = (chatRes.items || []).map(normalizeChat);
    corpora.value = corpusRes.items || [];
    toolCatalog.value = toolRes.items || [];
    dictionaryGroups.value = await loadDictionaryGroups(corpora.value);
    const [modeRes, modelRes] = await Promise.all([
      requestJSON<ReplyModeSetting>("/api/v1/dingtalk/reply-mode").catch(() => null),
      requestJSON<{ groups: LLMModelGroup[] }>("/api/v1/models/available").catch(() => null),
    ]);
    if (modeRes) {
      globalReplyMode.value = modeRes.reply_mode || "chat";
      if (modeRes.options?.length) replyModeOptions.value = modeRes.options;
    }
    modelGroups.value = modelRes?.groups || [];
  } catch (e) {
    ElMessage.error(formatAPIError(e));
  } finally {
    loading.value = false;
  }
}

async function loadDictionaryGroups(items: Corpus[]): Promise<DictionaryGroup[]> {
  const groups = await Promise.all(
    items.map(async (c) => {
      const res = await requestJSON<{ items: Document[] }>(`/api/v1/corpora/${c.id}/documents`);
      const documents = (res.items || [])
        .map((d) => ({
          id: d.id,
          title: d.title?.trim() || d.source?.trim() || "未命名文档",
        }))
        .filter((d) => d.id);
      return { id: c.id, name: c.name, documents };
    }),
  );
  return groups.filter((g) => g.documents.length > 0);
}

const editModelGroups = computed(() => {
  const row = editRow.value;
  if (!row) return modelGroups.value;
  return modelGroupsFor(row);
});

function openEdit(row: DingTalkChat) {
  editRow.value = row;
  editDraft.corpus_ids = [...(row.corpus_ids || [])];
  editDraft.tools = [...(row.tools || [])];
  editDraft.llm = llmValue(row);
  editDraft.recharge_enabled = !!row.recharge_enabled;
  editDraft.recharge_api = row.recharge_api || "";
  editDraft.recharge_token = row.recharge_token || "";
  editDraft.dictionary_document_id = row.dictionary_document_id || "";
  editDraft.history_limit_text = row.history_limit > 0 ? String(row.history_limit) : "";
  editDraft.prefix_prompt = row.prefix_prompt || "";
  editDraft.reply_mode = row.reply_mode || "";
  editOpen.value = true;
}

function parseHistoryLimit(raw: string): number | null {
  const text = String(raw ?? "").trim();
  if (text === "") return 0;
  if (!/^\d+$/.test(text)) return null;
  return Number(text);
}

async function saveEdit() {
  const row = editRow.value;
  if (!row) return;

  const historyLimit = parseHistoryLimit(editDraft.history_limit_text);
  if (historyLimit === null) {
    ElMessage.error("上下文条数请填非负整数");
    return;
  }
  if (editDraft.recharge_enabled) {
    if (!editDraft.recharge_api.trim() || !editDraft.recharge_token.trim()) {
      ElMessage.error("开启充值时必须填写充值 API 和 Token");
      return;
    }
  }

  const tools = selectedTools(editDraft.tools);
  const { provider, model } = parseLLM(editDraft.llm);
  const corpusIDs = [...editDraft.corpus_ids];

  editSaving.value = true;
  try {
    let latest = row;

    if (!sameStringSet(corpusIDs, row.corpus_ids || [])) {
      latest = await requestJSON<DingTalkChat>(`/api/v1/dingtalk/chats/${row.id}/corpora`, {
        method: "PUT",
        body: JSON.stringify({ corpus_ids: corpusIDs }),
      });
    }

    if (!sameStringSet(tools, row.tools || [])) {
      latest = await requestJSON<DingTalkChat>(`/api/v1/dingtalk/chats/${row.id}/tools`, {
        method: "PUT",
        body: JSON.stringify({ tools }),
      });
    }

    if (provider !== (row.llm_provider || "") || model !== (row.llm_model || "")) {
      latest = await requestJSON<DingTalkChat>(`/api/v1/dingtalk/chats/${row.id}/llm`, {
        method: "PUT",
        body: JSON.stringify({ provider, model }),
      });
    }

    const rechargeChanged =
      editDraft.recharge_enabled !== !!row.recharge_enabled ||
      editDraft.recharge_api.trim() !== (row.recharge_api || "") ||
      editDraft.recharge_token.trim() !== (row.recharge_token || "");
    if (rechargeChanged) {
      latest = await requestJSON<DingTalkChat>(`/api/v1/dingtalk/chats/${row.id}/recharge`, {
        method: "PUT",
        body: JSON.stringify({
          recharge_enabled: editDraft.recharge_enabled,
          recharge_api: editDraft.recharge_api.trim(),
          recharge_token: editDraft.recharge_token.trim(),
        }),
      });
    }

    const dictID = editDraft.dictionary_document_id || "";
    if (dictID !== (row.dictionary_document_id || "")) {
      latest = await requestJSON<DingTalkChat>(`/api/v1/dingtalk/chats/${row.id}/dictionary`, {
        method: "PUT",
        body: JSON.stringify({ document_id: dictID }),
      });
    }

    if (historyLimit !== (row.history_limit || 0)) {
      latest = await requestJSON<DingTalkChat>(`/api/v1/dingtalk/chats/${row.id}/history-limit`, {
        method: "PUT",
        body: JSON.stringify({ history_limit: historyLimit }),
      });
    }

    if ((editDraft.prefix_prompt || "") !== (row.prefix_prompt || "")) {
      latest = await requestJSON<DingTalkChat>(`/api/v1/dingtalk/chats/${row.id}/prefix`, {
        method: "PUT",
        body: JSON.stringify({ prefix_prompt: editDraft.prefix_prompt }),
      });
    }

    const replyMode = editDraft.reply_mode || "";
    if (replyMode !== (row.reply_mode || "")) {
      latest = await requestJSON<DingTalkChat>(`/api/v1/dingtalk/chats/${row.id}/reply-mode`, {
        method: "PUT",
        body: JSON.stringify({ reply_mode: replyMode }),
      });
    }

    applyChat(latest);
    editOpen.value = false;
    ElMessage.success("已保存，下一条消息生效");
  } catch (e) {
    ElMessage.error(formatAPIError(e));
    await load();
  } finally {
    editSaving.value = false;
  }
}

function groupLabel(g: LLMModelGroup): string {
  return g.error ? `${g.provider}（列表暂不可用）` : g.provider;
}

function modelGroupsFor(row: DingTalkChat): LLMModelGroup[] {
  const groups = modelGroups.value.map((g) => ({
    ...g,
    models: [...(g.models || [])],
  }));
  const provider = (editDraft.llm ? parseLLM(editDraft.llm).provider : "") || row.llm_provider || "";
  const model = (editDraft.llm ? parseLLM(editDraft.llm).model : "") || row.llm_model || "";
  if (!provider || !model) return groups;
  let group = groups.find((g) => g.provider === provider);
  if (!group) {
    group = { provider, models: [], default_model: "" };
    groups.push(group);
  }
  if (!group.models.includes(model)) group.models.push(model);
  return groups;
}

function llmValue(row: DingTalkChat): string {
  if (!row.llm_provider || !row.llm_model) return "";
  return `${row.llm_provider}::${row.llm_model}`;
}

onMounted(() => {
  void load();
});
</script>

<style scoped>
.edit-form {
  padding: 0 4px 12px;
}
.cell-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
.muted {
  color: var(--el-text-color-secondary);
}
</style>

<style>
.dict-tree-popper .el-tree-node__content {
  height: 34px;
}
.dict-tree-popper .el-select-dropdown__item {
  position: relative;
  flex: 1;
  height: 34px;
  line-height: 34px;
  padding: 0;
}
.dict-tree-popper .el-select-dropdown__item.is-disabled {
  color: var(--el-text-color-primary);
  cursor: pointer;
}
.dict-tree-popper .dict-tree-label {
  display: flex;
  align-items: center;
  width: 100%;
  height: 100%;
  padding: 0 8px;
  box-sizing: border-box;
}
.dict-tree-popper .dict-tree-label.is-group {
  font-weight: 600;
}
</style>
