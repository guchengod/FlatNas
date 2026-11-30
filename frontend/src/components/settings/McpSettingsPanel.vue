<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useMainStore } from "../../stores/main";
import { useAuthStore } from "../../stores/auth";
import type { MCPConfig, MCPTokenMeta } from "@/types";
import OverlayMotion from "@/components/base/OverlayMotion.vue";
import { toApiUrl } from "@/utils/runtimeUrls";

const props = defineProps<{ hasAdminAccess: boolean }>();
const store = useMainStore();
const auth = useAuthStore();

const defaults: MCPConfig = {
  enabled: false,
  authMode: "token",
  readOnly: true,
  allowDestructive: false,
  allowedOrigins: [],
  rateLimitPerMinute: 60,
  iconLookupsPerMinute: 20,
  defaultTokenTtlDays: 90,
  maxResults: 100,
};

const draft = reactive<MCPConfig>({ ...defaults, ...(store.systemConfig.mcp ?? {}) });
const originsText = ref((store.systemConfig.mcp?.allowedOrigins ?? []).join("\n"));
const saving = ref(false);
const saveMessage = ref("");
const saveError = ref("");
const configPassword = ref("");
const runtime = ref({ forcedDisabled: false });

const loadRuntime = async () => {
  if (!auth.isLogged) return;
  try {
    const res = await fetch(toApiUrl("/api/mcp/runtime"), { headers: auth.getHeaders() });
    if (res.ok) {
      const data = await res.json();
      runtime.value.forcedDisabled = Boolean(data.forcedDisabled);
    }
  } catch {
    runtime.value.forcedDisabled = false;
  }
};

watch(
  () => store.systemConfig.mcp,
  (value) => {
    Object.assign(draft, defaults, value ?? {});
    originsText.value = (value?.allowedOrigins ?? []).join("\n");
  },
  { deep: true },
);

const mcpConfig = computed<MCPConfig>(() => ({ ...defaults, ...(store.systemConfig.mcp ?? {}) }));
const endpoint = computed(() => {
  const path = toApiUrl("/api/mcp");
  return typeof window === "undefined" ? path : new URL(path, window.location.origin).toString();
});
const tokenMode = computed(() => mcpConfig.value.authMode === "token");
const configExample = computed(() => {
  const credential = tokenMode.value ? "${FLATNAS_MCP_TOKEN}" : "${FLATNAS_JWT}";
  return JSON.stringify({
    mcpServers: {
      flatnas: {
        url: endpoint.value,
        headers: { Authorization: `Bearer ${credential}` },
      },
    },
  }, null, 2);
});

const tokens = ref<MCPTokenMeta[]>([]);
const tokensLoading = ref(false);
const tokensError = ref("");

const loadTokens = async () => {
  if (!auth.isLogged || !tokenMode.value) return;
  tokensLoading.value = true;
  tokensError.value = "";
  try {
    const res = await fetch(toApiUrl("/api/mcp/tokens"), { headers: auth.getHeaders() });
    if (!res.ok) {
      tokensError.value = res.status === 401 ? "登录状态已失效" : "读取令牌失败";
      return;
    }
    const data = await res.json();
    tokens.value = Array.isArray(data.tokens) ? data.tokens : [];
  } catch {
    tokensError.value = "读取令牌失败";
  } finally {
    tokensLoading.value = false;
  }
};

onMounted(() => {
  void loadRuntime();
  void loadTokens();
});
watch(tokenMode, (value) => {
  if (value) void loadTokens();
});

const saveConfig = async () => {
  if (!props.hasAdminAccess || saving.value || runtime.value.forcedDisabled) return;
  saveMessage.value = "";
  saveError.value = "";
  if (!configPassword.value) {
    saveError.value = "请输入当前账户密码";
    return;
  }
  saving.value = true;
  draft.allowedOrigins = originsText.value
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean);
  const ok = await store.updateSystemConfig({ mcp: { ...draft }, password: configPassword.value });
  configPassword.value = "";
  if (ok) {
    saveMessage.value = "已保存";
    await loadRuntime();
    await loadTokens();
  } else {
    saveError.value = "保存失败，请检查密码、配置或登录状态";
  }
  saving.value = false;
};

const formatDate = (timestamp?: number) => {
  if (!timestamp) return "—";
  return new Date(timestamp * 1000).toLocaleDateString();
};

const copyText = async (value: string) => {
  if (!value) return false;
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(value);
      return true;
    }
  } catch {
    // HTTP deployments do not expose the async clipboard API.
  }
  try {
    const textarea = document.createElement("textarea");
    textarea.value = value;
    textarea.setAttribute("readonly", "");
    textarea.style.position = "fixed";
    textarea.style.opacity = "0";
    document.body.appendChild(textarea);
    textarea.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(textarea);
    return ok;
  } catch {
    return false;
  }
};

const endpointCopied = ref(false);
const copyEndpoint = async () => {
  endpointCopied.value = await copyText(endpoint.value);
  window.setTimeout(() => (endpointCopied.value = false), 2000);
};
const configCopied = ref(false);
const copyConfig = async () => {
  configCopied.value = await copyText(configExample.value);
  window.setTimeout(() => (configCopied.value = false), 2000);
};

const createOpen = ref(false);
const creating = ref(false);
const createError = ref("");
const createForm = reactive({
  name: "",
  scopes: ["read"] as string[],
  expiresAtDays: defaults.defaultTokenTtlDays,
  password: "",
});
const oneTimeToken = ref("");
const oneTimePrefix = ref("");
const revealSaved = ref(false);
const revealCopied = ref(false);
const revealCopyFailed = ref(false);

const resetCreate = () => {
  createForm.name = "";
  createForm.scopes = ["read"];
  createForm.expiresAtDays = mcpConfig.value.defaultTokenTtlDays;
  createForm.password = "";
  createError.value = "";
};

const openCreate = () => {
  if (runtime.value.forcedDisabled) return;
  resetCreate();
  createOpen.value = true;
};

const toggleScope = (scope: string) => {
  const index = createForm.scopes.indexOf(scope);
  if (index >= 0) {
    if (createForm.scopes.length === 1) return;
    createForm.scopes.splice(index, 1);
  } else {
    createForm.scopes.push(scope);
  }
};

const submitCreate = async () => {
  if (creating.value) return;
  createError.value = "";
  if (!createForm.name.trim()) {
    createError.value = "请填写令牌名称";
    return;
  }
  if (!createForm.password) {
    createError.value = "请输入当前账户密码";
    return;
  }
  creating.value = true;
  try {
    const res = await fetch(toApiUrl("/api/mcp/tokens"), {
      method: "POST",
      headers: auth.getHeaders(),
      body: JSON.stringify({
        name: createForm.name.trim(),
        scopes: createForm.scopes,
        expiresAtDays: createForm.expiresAtDays,
        password: createForm.password,
      }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      createError.value = String(data.error || "创建失败");
      return;
    }
    oneTimeToken.value = String(data.token || "");
    oneTimePrefix.value = String(data.tokenInfo?.prefix || "");
    revealSaved.value = false;
    revealCopied.value = false;
    createForm.password = "";
    createOpen.value = false;
    await loadTokens();
  } catch {
    createError.value = "创建失败";
  } finally {
    creating.value = false;
  }
};

const closeReveal = () => {
  oneTimeToken.value = "";
  oneTimePrefix.value = "";
  revealSaved.value = false;
  revealCopied.value = false;
  revealCopyFailed.value = false;
};

const copyOneTimeToken = async () => {
  revealCopyFailed.value = false;
  revealCopied.value = await copyText(oneTimeToken.value);
  revealCopyFailed.value = !revealCopied.value;
};

const revokeTarget = ref<MCPTokenMeta | null>(null);
const revokePassword = ref("");
const revoking = ref(false);
const revokeError = ref("");

const openRevoke = (token: MCPTokenMeta) => {
  revokeTarget.value = token;
  revokePassword.value = "";
  revokeError.value = "";
};

const submitRevoke = async () => {
  if (!revokeTarget.value || revoking.value) return;
  if (!revokePassword.value) {
    revokeError.value = "请输入当前账户密码";
    return;
  }
  revoking.value = true;
  revokeError.value = "";
  try {
    const res = await fetch(toApiUrl(`/api/mcp/tokens/${encodeURIComponent(revokeTarget.value.id)}`), {
      method: "DELETE",
      headers: auth.getHeaders(),
      body: JSON.stringify({ password: revokePassword.value }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      revokeError.value = String(data.error || "撤销失败");
      return;
    }
    revokeTarget.value = null;
    revokePassword.value = "";
    await loadTokens();
  } catch {
    revokeError.value = "撤销失败";
  } finally {
    revoking.value = false;
  }
};

const deleteTarget = ref<MCPTokenMeta | null>(null);
const deletePassword = ref("");
const deleting = ref(false);
const deleteError = ref("");

const openDelete = (token: MCPTokenMeta) => {
  deleteTarget.value = token;
  deletePassword.value = "";
  deleteError.value = "";
};

const submitDelete = async () => {
  if (!deleteTarget.value || deleting.value) return;
  if (!deletePassword.value) {
    deleteError.value = "请输入当前账户密码";
    return;
  }
  deleting.value = true;
  deleteError.value = "";
  try {
    const res = await fetch(toApiUrl(`/api/mcp/tokens/${encodeURIComponent(deleteTarget.value.id)}/permanent`), {
      method: "DELETE",
      headers: auth.getHeaders(),
      body: JSON.stringify({ password: deletePassword.value }),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      deleteError.value = String(data.error || "删除失败");
      return;
    }
    deleteTarget.value = null;
    deletePassword.value = "";
    await loadTokens();
  } catch {
    deleteError.value = "删除失败";
  } finally {
    deleting.value = false;
  }
};
</script>

<template>
  <div class="p-4 space-y-4">
    <div class="flex items-start justify-between gap-3">
      <div>
        <h4 class="text-base font-bold text-gray-900 border-l-4 border-gray-900 pl-3">MCP 服务</h4>
        <p class="text-xs text-gray-500 mt-1">让模型客户端查询和修改项目、卡片与图标。</p>
      </div>
      <span
        class="text-[11px] font-bold px-2 py-1 rounded-full border"
        :class="runtime.forcedDisabled ? 'bg-red-50 text-red-700 border-red-200' : mcpConfig.enabled ? 'bg-green-50 text-green-700 border-green-200' : 'bg-gray-100 text-gray-500 border-gray-200'"
      >
        {{ runtime.forcedDisabled ? "已禁用" : mcpConfig.enabled ? "已开启" : "已关闭" }}
      </span>
    </div>

    <div class="flex items-center justify-between gap-2 bg-white border border-gray-200 rounded-lg px-3 py-2">
      <code class="text-[11px] text-gray-600 truncate">{{ endpoint }}</code>
      <button class="text-xs font-bold text-blue-600 shrink-0" type="button" @click="copyEndpoint">
        {{ endpointCopied ? "已复制" : "复制" }}
      </button>
    </div>

    <div v-if="runtime.forcedDisabled" class="text-xs text-red-700 bg-red-50 border border-red-200 rounded-xl p-3 leading-relaxed">
      <b>已被部署配置禁用。</b> 环境变量 <code>FLATNAS_MCP_DISABLED=1</code> 的优先级高于设置页；请联系部署管理员。
    </div>

    <div v-if="!store.isLogged" class="text-xs text-gray-500 bg-gray-50 border border-gray-100 rounded-xl p-4">
      请先登录后再配置 MCP 服务。
    </div>

    <template v-else>
      <div v-if="mcpConfig.enabled && !runtime.forcedDisabled" class="bg-gray-50 border border-gray-100 rounded-xl p-4 space-y-2">
        <div class="flex items-center justify-between gap-2">
          <div>
            <div class="text-sm font-bold text-gray-800">MCP 客户端配置示例</div>
            <div class="text-[11px] text-gray-500 mt-0.5">凭据只写占位符，不要把真实令牌写入配置文件。</div>
          </div>
          <button type="button" class="text-[11px] font-bold text-blue-600 shrink-0" @click="copyConfig">
            {{ configCopied ? "已复制" : "复制 JSON" }}
          </button>
        </div>
        <pre class="bg-gray-900 text-gray-100 rounded-lg p-3 text-[10.5px] leading-relaxed overflow-x-auto"><code>{{ configExample }}</code></pre>
      </div>
      <div v-if="hasAdminAccess" class="space-y-3">
        <div class="bg-gray-50 border border-gray-100 rounded-xl p-4">
          <div class="flex items-center justify-between gap-3">
            <div>
              <div class="text-sm font-bold text-gray-800">启用 MCP 服务</div>
              <div class="text-[11px] text-gray-500 mt-0.5">关闭后 /api/mcp 返回 404，客户端立即断开。</div>
            </div>
            <button
              type="button"
              role="switch"
              class="w-11 h-6 rounded-full transition-colors relative shrink-0 disabled:opacity-50 disabled:cursor-not-allowed"
              :class="draft.enabled ? 'bg-blue-600' : 'bg-gray-300'"
              :aria-checked="draft.enabled"
              :disabled="runtime.forcedDisabled"
              aria-label="启用 MCP 服务"
              @click="draft.enabled = !draft.enabled"
            >
              <span
                class="absolute top-0.5 left-0.5 w-5 h-5 rounded-full bg-white shadow transition-transform"
                :class="draft.enabled ? 'translate-x-5' : ''"
              />
            </button>
          </div>
        </div>

        <div class="bg-gray-50 border border-gray-100 rounded-xl p-4">
          <div class="text-sm font-bold text-gray-800 mb-2">鉴权方式</div>
          <div class="inline-flex bg-gray-200/70 rounded-lg p-0.5 gap-0.5">
            <button
              type="button"
              class="px-3 py-1.5 rounded-md text-xs font-bold transition-colors disabled:opacity-50"
              :class="draft.authMode === 'token' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500'"
              :disabled="runtime.forcedDisabled"
              @click="draft.authMode = 'token'"
            >
              专用 MCP Token
            </button>
            <button
              type="button"
              class="px-3 py-1.5 rounded-md text-xs font-bold transition-colors disabled:opacity-50"
              :class="draft.authMode === 'jwt' ? 'bg-white text-gray-900 shadow-sm' : 'text-gray-500'"
              :disabled="runtime.forcedDisabled"
              @click="draft.authMode = 'jwt'"
            >
              登录 JWT
            </button>
          </div>
          <p class="text-[11px] text-gray-500 mt-2 leading-relaxed">
            Token 模式支持单条撤销、scope 和过期时间；JWT 模式复用登录令牌，无法单条撤销。
          </p>
        </div>

        <div class="bg-gray-50 border border-gray-100 rounded-xl p-4 space-y-2">
          <div class="text-sm font-bold text-gray-800">权限边界</div>
          <div class="flex items-center justify-between gap-3 py-1.5 border-t border-gray-100">
            <span>
              <span class="block text-xs font-bold text-gray-700">全局只读</span>
              <span class="block text-[11px] text-gray-500">开启后所有写工具返回 mcp_readonly</span>
            </span>
            <button
              type="button"
              role="switch"
              class="w-11 h-6 rounded-full transition-colors relative shrink-0 disabled:opacity-50 disabled:cursor-not-allowed"
              :class="draft.readOnly ? 'bg-blue-600' : 'bg-gray-300'"
              :aria-checked="draft.readOnly"
              :disabled="runtime.forcedDisabled"
              aria-label="全局只读"
              @click="draft.readOnly = !draft.readOnly"
            >
              <span class="absolute top-0.5 left-0.5 w-5 h-5 rounded-full bg-white shadow transition-transform" :class="draft.readOnly ? 'translate-x-5' : ''" />
            </button>
          </div>
          <div class="flex items-center justify-between gap-3 py-1.5 border-t border-gray-100">
            <span>
              <span class="block text-xs font-bold text-gray-700">允许删除工具</span>
              <span class="block text-[11px] text-gray-500">关闭时 delete_* 不出现在 tools/list</span>
            </span>
            <button
              type="button"
              role="switch"
              class="w-11 h-6 rounded-full transition-colors relative shrink-0 disabled:opacity-50 disabled:cursor-not-allowed"
              :class="draft.allowDestructive ? 'bg-blue-600' : 'bg-gray-300'"
              :aria-checked="draft.allowDestructive"
              :disabled="runtime.forcedDisabled"
              aria-label="允许删除工具"
              @click="draft.allowDestructive = !draft.allowDestructive"
            >
              <span class="absolute top-0.5 left-0.5 w-5 h-5 rounded-full bg-white shadow transition-transform" :class="draft.allowDestructive ? 'translate-x-5' : ''" />
            </button>
          </div>
        </div>

        <div class="bg-gray-50 border border-gray-100 rounded-xl p-4 space-y-3">
          <div class="text-sm font-bold text-gray-800">访问限制</div>
          <label class="block">
            <span class="block text-[11px] font-bold text-gray-600 mb-1">允许来源（每行一个，留空不限制）</span>
            <textarea
              v-model="originsText"
              rows="3"
              spellcheck="false"
              placeholder="https://nas.example.com"
              class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs font-mono outline-none focus:border-gray-900"
            />
          </label>
          <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
            <label class="block">
              <span class="block text-[11px] font-bold text-gray-600 mb-1">请求 / 分钟</span>
              <input v-model.number="draft.rateLimitPerMinute" type="number" min="1" max="600" class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900" />
            </label>
            <label class="block">
              <span class="block text-[11px] font-bold text-gray-600 mb-1">图标探测 / 分钟</span>
              <input v-model.number="draft.iconLookupsPerMinute" type="number" min="1" max="300" class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900" />
            </label>
            <label class="block">
              <span class="block text-[11px] font-bold text-gray-600 mb-1">结果上限</span>
              <input v-model.number="draft.maxResults" type="number" min="1" max="500" class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900" />
            </label>
          </div>
        </div>

      </div>

      <div class="bg-gray-50 border border-gray-100 rounded-xl p-4">
        <div class="flex items-center justify-between gap-3">
          <div>
            <div class="text-sm font-bold text-gray-800">我的 MCP 令牌</div>
            <div class="text-[11px] text-gray-500 mt-0.5">只显示前缀和元数据，不显示明文或摘要。</div>
          </div>
          <button
            v-if="tokenMode && mcpConfig.enabled && !runtime.forcedDisabled"
            type="button"
            class="px-3 py-2 rounded-lg text-xs font-bold bg-blue-600 text-white hover:bg-blue-500 shrink-0"
            @click="openCreate"
          >
            ＋ 创建令牌
          </button>
        </div>

        <p v-if="!mcpConfig.enabled" class="text-xs text-gray-500 bg-white border border-gray-200 rounded-lg p-3 mt-3">
          请先由管理员开启 MCP 服务，再创建令牌。
        </p>
        <p v-else-if="!tokenMode" class="text-xs text-gray-500 bg-white border border-gray-200 rounded-lg p-3 mt-3">
          当前使用登录 JWT 模式，不需要 MCP 令牌。切换到专用 Token 模式后即可创建。
        </p>
        <template v-else>
          <p v-if="tokensError" class="text-xs text-red-500 mt-3">{{ tokensError }}</p>
          <p v-else-if="tokensLoading" class="text-xs text-gray-500 mt-3">加载中...</p>
          <div v-else-if="tokens.length === 0" class="text-center py-6 mt-2">
            <div class="w-9 h-9 rounded-full bg-blue-50 text-blue-600 flex items-center justify-center mx-auto mb-2">◇</div>
            <div class="text-xs font-bold text-gray-700">还没有 MCP 令牌</div>
            <p class="text-[11px] text-gray-500 mt-1">创建后保存到 Vaultwarden，再在客户端通过环境变量注入。</p>
          </div>
          <div v-else class="mt-2 divide-y divide-gray-100">
            <div v-for="token in tokens" :key="token.id" class="flex items-start gap-3 py-3">
              <div class="w-8 h-8 rounded-lg bg-blue-50 text-blue-700 flex items-center justify-center text-xs font-black shrink-0">
                {{ token.name.slice(0, 1).toUpperCase() }}
              </div>
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-1.5 flex-wrap">
                  <span class="text-xs font-bold text-gray-800">{{ token.name }}</span>
                  <span v-for="scope in token.scopes" :key="scope" class="text-[10px] bg-blue-50 text-blue-700 rounded-full px-1.5 py-0.5">{{ scope }}</span>
                  <span v-if="token.revokedAt" class="text-[10px] bg-red-50 text-red-600 rounded-full px-1.5 py-0.5">已撤销</span>
                </div>
                <div class="text-[11px] text-gray-500 mt-0.5 font-mono">
                  {{ token.prefix }}… · {{ formatDate(token.expiresAt) }} 到期 · {{ token.lastUsedAt ? formatDate(token.lastUsedAt) + " 使用" : "未使用" }}
                </div>
              </div>
              <button
                v-if="!token.revokedAt"
                type="button"
                class="text-[11px] font-bold text-red-600 bg-red-50 border border-red-100 rounded-lg px-2 py-1 hover:bg-red-100 shrink-0"
                @click="openRevoke(token)"
              >
                撤销
              </button>
              <button
                v-else
                type="button"
                class="text-[11px] font-bold text-gray-600 bg-gray-100 border border-gray-200 rounded-lg px-2 py-1 hover:bg-gray-200 shrink-0"
                @click="openDelete(token)"
              >
                删除
              </button>
            </div>
          </div>
        </template>
      </div>

      <div v-if="hasAdminAccess" class="mt-2 border-t border-gray-200 pt-3 flex flex-wrap items-end justify-end gap-2">
        <label class="block min-w-[180px] flex-1">
          <span class="block text-[11px] font-bold text-gray-600 mb-1">确认当前账户密码</span>
          <input
            v-model="configPassword"
            type="password"
            autocomplete="current-password"
            class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900"
          />
        </label>
        <span v-if="saveMessage" class="text-[11px] text-green-600">{{ saveMessage }}</span>
        <span v-if="saveError" class="text-[11px] text-red-500">{{ saveError }}</span>
        <button
          type="button"
          class="px-4 py-2 rounded-lg text-xs font-bold bg-gray-900 text-white hover:bg-gray-700 disabled:opacity-50 disabled:cursor-not-allowed"
          :disabled="saving || runtime.forcedDisabled"
          @click="saveConfig"
        >
          {{ saving ? "保存中..." : "保存 MCP 设置" }}
        </button>
      </div>
    </template>

    <OverlayMotion
      :show="createOpen"
      :z-index="80"
      overlay-class="bg-black/40 backdrop-blur-sm p-4"
      panel-class="w-full max-w-md"
    >
      <div class="bg-white rounded-xl shadow-xl border border-gray-100 overflow-hidden">
        <div class="px-5 py-4 border-b border-gray-100 flex items-center justify-between">
          <div>
            <div class="text-base font-bold text-gray-900">创建 MCP 令牌</div>
            <div class="text-[11px] text-gray-500 mt-0.5">明文只显示一次</div>
          </div>
          <button type="button" class="text-gray-400 hover:text-gray-600 text-xl" aria-label="关闭" @click="createOpen = false">×</button>
        </div>
        <div class="p-5 space-y-3">
          <label class="block">
            <span class="block text-[11px] font-bold text-gray-600 mb-1">令牌名称</span>
            <input v-model="createForm.name" maxlength="64" placeholder="例如 MacBook · Claude" class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900" />
          </label>
          <div>
            <span class="block text-[11px] font-bold text-gray-600 mb-1">权限 scope</span>
            <div class="flex flex-wrap gap-1.5">
              <button
                v-for="scope in ['read', 'write', 'icons', 'destructive']"
                :key="scope"
                type="button"
                class="px-2 py-1 rounded-full text-[11px] border"
                :class="createForm.scopes.includes(scope) ? 'bg-blue-50 text-blue-700 border-blue-200' : 'bg-white text-gray-500 border-gray-200'"
                @click="toggleScope(scope)"
              >
                {{ scope }}
              </button>
            </div>
          </div>
          <label class="block">
            <span class="block text-[11px] font-bold text-gray-600 mb-1">有效期</span>
            <select v-model.number="createForm.expiresAtDays" class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900">
              <option :value="30">30 天</option>
              <option :value="90">90 天</option>
              <option :value="180">180 天</option>
              <option :value="365">365 天</option>
            </select>
          </label>
          <label class="block">
            <span class="block text-[11px] font-bold text-gray-600 mb-1">确认当前账户密码</span>
            <input v-model="createForm.password" type="password" autocomplete="current-password" class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900" />
          </label>
          <p class="text-[11px] text-amber-700 bg-amber-50 border border-amber-200 rounded-lg p-2.5 leading-relaxed">
            创建后明文只显示一次。服务端只保存令牌元数据，不保存明文或摘要。
          </p>
          <p v-if="createError" class="text-[11px] text-red-500">{{ createError }}</p>
        </div>
        <div class="px-5 py-3 border-t border-gray-100 flex justify-end gap-2">
          <button type="button" class="px-3 py-2 rounded-lg text-xs font-bold bg-gray-100 text-gray-600 hover:bg-gray-200" @click="createOpen = false">取消</button>
          <button type="button" class="px-3 py-2 rounded-lg text-xs font-bold bg-blue-600 text-white hover:bg-blue-500 disabled:opacity-50" :disabled="creating" @click="submitCreate">
            {{ creating ? "创建中..." : "验证并创建" }}
          </button>
        </div>
      </div>
    </OverlayMotion>

    <OverlayMotion
      :show="Boolean(oneTimeToken)"
      :z-index="90"
      overlay-class="bg-black/50 backdrop-blur-sm p-4"
      panel-class="w-full max-w-md"
    >
      <div class="bg-white rounded-xl shadow-xl border border-gray-100 overflow-hidden">
        <div class="px-5 py-4 border-b border-gray-100">
          <div class="text-base font-bold text-gray-900">令牌已创建</div>
          <div class="text-[11px] text-gray-500 mt-0.5">请立即复制并保存到 Vaultwarden</div>
        </div>
        <div class="p-5 space-y-3">
          <p class="text-[11px] text-blue-700 bg-blue-50 border border-blue-200 rounded-lg p-2.5">关闭后不再显示，服务端无法恢复。</p>
          <div class="flex items-start gap-2 bg-gray-900 text-gray-100 rounded-lg px-3 py-2.5">
            <code class="text-[11px] break-all whitespace-pre-wrap flex-1 select-all">{{ oneTimeToken }}</code>
            <button type="button" class="text-[11px] font-bold text-blue-300 shrink-0" @click="copyOneTimeToken">{{ revealCopied ? "已复制" : "复制" }}</button>
          </div>
          <p v-if="revealCopyFailed" class="text-[11px] text-red-500">复制失败，请长按或手动选择上方完整令牌。</p>
          <label class="flex items-center gap-2 text-[11px] text-gray-600">
            <input v-model="revealSaved" type="checkbox" class="w-4 h-4 accent-blue-600" />
            我已保存到 Vaultwarden / 环境变量
          </label>
        </div>
        <div class="px-5 py-3 border-t border-gray-100 flex justify-end">
          <button type="button" class="px-3 py-2 rounded-lg text-xs font-bold bg-blue-600 text-white hover:bg-blue-500 disabled:opacity-50" :disabled="!revealSaved" @click="closeReveal">完成</button>
        </div>
      </div>
    </OverlayMotion>

    <OverlayMotion
      :show="Boolean(revokeTarget)"
      :z-index="80"
      overlay-class="bg-black/40 backdrop-blur-sm p-4"
      panel-class="w-full max-w-sm"
    >
      <div class="bg-white rounded-xl shadow-xl border border-gray-100 overflow-hidden">
        <div class="px-5 py-4 border-b border-gray-100">
          <div class="text-base font-bold text-gray-900">撤销 MCP 令牌</div>
          <div class="text-[11px] text-gray-500 mt-0.5">{{ revokeTarget?.name }} 撤销后立即失效。</div>
        </div>
        <div class="p-5 space-y-3">
          <label class="block">
            <span class="block text-[11px] font-bold text-gray-600 mb-1">确认当前账户密码</span>
            <input v-model="revokePassword" type="password" autocomplete="current-password" class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900" />
          </label>
          <p v-if="revokeError" class="text-[11px] text-red-500">{{ revokeError }}</p>
        </div>
        <div class="px-5 py-3 border-t border-gray-100 flex justify-end gap-2">
          <button type="button" class="px-3 py-2 rounded-lg text-xs font-bold bg-gray-100 text-gray-600 hover:bg-gray-200" @click="revokeTarget = null">取消</button>
          <button type="button" class="px-3 py-2 rounded-lg text-xs font-bold bg-red-600 text-white hover:bg-red-500 disabled:opacity-50" :disabled="revoking" @click="submitRevoke">
            {{ revoking ? "撤销中..." : "确认撤销" }}
          </button>
        </div>
      </div>
    </OverlayMotion>

    <OverlayMotion
      :show="Boolean(deleteTarget)"
      :z-index="80"
      overlay-class="bg-black/40 backdrop-blur-sm p-4"
      panel-class="w-full max-w-sm"
    >
      <div class="bg-white rounded-xl shadow-xl border border-gray-100 overflow-hidden">
        <div class="px-5 py-4 border-b border-gray-100">
          <div class="text-base font-bold text-gray-900">删除 MCP 令牌</div>
          <div class="text-[11px] text-gray-500 mt-0.5">{{ deleteTarget?.name }} 删除后不可恢复。</div>
        </div>
        <div class="p-5 space-y-3">
          <label class="block">
            <span class="block text-[11px] font-bold text-gray-600 mb-1">确认当前账户密码</span>
            <input v-model="deletePassword" type="password" autocomplete="current-password" class="w-full px-3 py-2 border border-gray-200 rounded-lg text-xs outline-none focus:border-gray-900" />
          </label>
          <p v-if="deleteError" class="text-[11px] text-red-500">{{ deleteError }}</p>
        </div>
        <div class="px-5 py-3 border-t border-gray-100 flex justify-end gap-2">
          <button type="button" class="px-3 py-2 rounded-lg text-xs font-bold bg-gray-100 text-gray-600 hover:bg-gray-200" @click="deleteTarget = null">取消</button>
          <button type="button" class="px-3 py-2 rounded-lg text-xs font-bold bg-red-600 text-white hover:bg-red-500 disabled:opacity-50" :disabled="deleting" @click="submitDelete">
            {{ deleting ? "删除中..." : "确认删除" }}
          </button>
        </div>
      </div>
    </OverlayMotion>
  </div>
</template>
