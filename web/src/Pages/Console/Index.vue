<script setup>
import { computed, reactive, ref } from "vue";
import { router } from "@inertiajs/vue3";

const props = defineProps({
  auth: { type: Object, default: () => ({}) },
  contents: { type: Array, default: () => [] },
  members: { type: Array, default: () => [] },
  mcpTools: { type: Array, default: () => [] },
});

const tab = ref("contents");
const statusFilter = ref("all");
const searchQuery = ref("");
const busy = ref(false);
const notice = ref("");
const errorMsg = ref("");

const cmsRole = computed(() => props.auth?.cmsRole || "");
const isAdmin = computed(() => cmsRole.value === "admin");
const canReviewPublish = computed(() => ["admin", "editor"].includes(cmsRole.value));
const canWriteDraft = computed(() => ["admin", "editor", "author"].includes(cmsRole.value));
const currentTenantId = computed(() => Number(props.auth?.tenantId ?? 0));

const statusOptions = [
  { key: "all", label: "全部" },
  { key: "draft", label: "草稿" },
  { key: "in_review", label: "待审" },
  { key: "published", label: "已发布" },
  { key: "archived", label: "已归档" },
];

const statusCountMap = computed(() => {
  const counts = { all: props.contents.length, draft: 0, in_review: 0, published: 0, archived: 0 };
  for (const item of props.contents) {
    if (counts[item.status] !== undefined) counts[item.status] += 1;
  }
  return counts;
});

const filteredContents = computed(() => {
  const kw = searchQuery.value.trim().toLowerCase();
  return props.contents.filter((item) => {
    if (statusFilter.value !== "all" && item.status !== statusFilter.value) return false;
    if (!kw) return true;
    return (
      (item.title || "").toLowerCase().includes(kw) ||
      (item.slug || "").toLowerCase().includes(kw) ||
      (item.category || "").toLowerCase().includes(kw) ||
      (item.summary || "").toLowerCase().includes(kw) ||
      (item.ownerName || "").toLowerCase().includes(kw)
    );
  });
});

function flashOk(msg) {
  notice.value = msg;
  errorMsg.value = "";
  setTimeout(() => {
    if (notice.value === msg) notice.value = "";
  }, 4000);
}

function formatTime(val) {
  if (!val) return "-";
  const d = new Date(val);
  if (Number.isNaN(d.getTime())) return String(val);
  return d.toLocaleString("zh-CN", { hour12: false });
}

function statusBadgeTone(status) {
  switch (status) {
    case "published":
      return "ok";
    case "in_review":
      return "warn";
    case "draft":
      return "info";
    default:
      return "default";
  }
}

function statusLabel(status) {
  switch (status) {
    case "draft":
      return "草稿 (draft)";
    case "in_review":
      return "待审 (in_review)";
    case "published":
      return "已发布 (published)";
    case "archived":
      return "已归档 (archived)";
    default:
      return status;
  }
}

function roleBadgeTone(role) {
  if (role === "admin") return "danger";
  if (role === "editor") return "ok";
  if (role === "author") return "info";
  return "warn";
}

async function apiRequest(method, path, body) {
  const opts = {
    method,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
  };
  if (body !== undefined) {
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(`/api/cms${path}`, opts);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return data;
}

function reloadConsole(keys = ["contents", "members", "auth"]) {
  router.reload({ only: keys });
}

async function copyText(text, label = "命令") {
  try {
    await navigator.clipboard.writeText(text);
    flashOk(`已复制${label}`);
  } catch {
    flashOk(text);
  }
}

// ── Tab 1: Editorial Content Workbench ──────────────────────────────

const editorOpen = ref(false);
const contentForm = reactive({
  id: 0,
  title: "",
  slug: "",
  category: "general",
  summary: "",
  body: "",
});

function openNewDraft() {
  contentForm.id = 0;
  contentForm.title = "";
  contentForm.slug = "";
  contentForm.category = "general";
  contentForm.summary = "";
  contentForm.body = "";
  editorOpen.value = true;
}

function openEditContent(item) {
  contentForm.id = item.id;
  contentForm.title = item.title || "";
  contentForm.slug = item.slug || "";
  contentForm.category = item.category || "general";
  contentForm.summary = item.summary || "";
  contentForm.body = item.body || "";
  editorOpen.value = true;
}

function closeEditor() {
  editorOpen.value = false;
}

function canEditItem(item) {
  if (item.status === "published" || item.status === "archived") return false;
  if (canReviewPublish.value) return true;
  return cmsRole.value === "author" && item.ownerId === props.auth?.userId;
}

function canSubmitItem(item) {
  if (item.status !== "draft") return false;
  if (canReviewPublish.value) return true;
  return cmsRole.value === "author" && item.ownerId === props.auth?.userId;
}

function canDeleteItem(item) {
  if (item.status !== "draft" && item.status !== "archived") return false;
  if (canReviewPublish.value) return true;
  return cmsRole.value === "author" && item.ownerId === props.auth?.userId;
}

async function saveContent() {
  if (!contentForm.title.trim()) {
    errorMsg.value = "文章标题不能为空";
    return;
  }
  busy.value = true;
  errorMsg.value = "";
  try {
    const payload = {
      title: contentForm.title.trim(),
      slug: contentForm.slug.trim(),
      category: contentForm.category.trim() || "general",
      summary: contentForm.summary.trim(),
      body: contentForm.body,
    };
    if (contentForm.id > 0) {
      await apiRequest("PATCH", `/contents/${contentForm.id}`, payload);
      flashOk(`已保存内容 #${contentForm.id}`);
    } else {
      const res = await apiRequest("POST", "/contents", payload);
      flashOk(`已新建草稿 #${res.id}`);
    }
    editorOpen.value = false;
    reloadConsole(["contents"]);
  } catch (e) {
    errorMsg.value = e.message || String(e);
  } finally {
    busy.value = false;
  }
}

async function transitionContent(item, action) {
  const actionLabels = { submit: "提交审核", publish: "审核发布", archive: "下线归档" };
  busy.value = true;
  errorMsg.value = "";
  try {
    const res = await apiRequest("POST", `/contents/${item.id}/${action}`);
    flashOk(`内容 #${item.id} 已完成「${actionLabels[action] || action}」→ ${res.status}`);
    reloadConsole(["contents"]);
  } catch (e) {
    errorMsg.value = e.message || String(e);
  } finally {
    busy.value = false;
  }
}

async function removeContent(item) {
  busy.value = true;
  errorMsg.value = "";
  try {
    await apiRequest("DELETE", `/contents/${item.id}`);
    flashOk(`已删除内容 #${item.id}`);
    if (contentForm.id === item.id) editorOpen.value = false;
    reloadConsole(["contents"]);
  } catch (e) {
    errorMsg.value = e.message || String(e);
  } finally {
    busy.value = false;
  }
}

// ── Tab 2: Team Role Management (admin only) ────────────────────────

const memberForm = reactive({
  userId: "",
  username: "",
  role: "author",
});

function prefillMember(m) {
  memberForm.userId = String(m.userId);
  memberForm.username = m.username;
  memberForm.role = m.role;
}

async function upsertMember() {
  const uid = Number(memberForm.userId);
  if (!uid || uid <= 0 || !memberForm.username.trim()) {
    errorMsg.value = "请填写有效的平台 userId 与用户名";
    return;
  }
  busy.value = true;
  errorMsg.value = "";
  try {
    await apiRequest("POST", "/members", {
      userId: uid,
      username: memberForm.username.trim(),
      role: memberForm.role,
    });
    flashOk(`已保存成员 ${memberForm.username.trim()} (${memberForm.role})`);
    memberForm.userId = "";
    memberForm.username = "";
    memberForm.role = "author";
    reloadConsole(["members"]);
  } catch (e) {
    errorMsg.value = e.message || String(e);
  } finally {
    busy.value = false;
  }
}

async function removeMember(m) {
  busy.value = true;
  errorMsg.value = "";
  try {
    await apiRequest("DELETE", `/members/${m.userId}`);
    flashOk(`已移除成员 ${m.username} (userId=${m.userId})`);
    reloadConsole(["members"]);
  } catch (e) {
    errorMsg.value = e.message || String(e);
  } finally {
    busy.value = false;
  }
}

// ── Tab 3: Public API & Agent Mesh MCP Preview ──────────────────────

const publicPreview = ref(null);

async function testPublicFeed() {
  busy.value = true;
  errorMsg.value = "";
  try {
    const res = await fetch(`/api/cms/public/contents?tenantId=${currentTenantId.value}`, {
      credentials: "same-origin",
    });
    publicPreview.value = await res.json();
    flashOk(`已拉取当前租户 (tenantId=${currentTenantId.value}) 公开已发布内容`);
  } catch (e) {
    errorMsg.value = e.message || String(e);
  } finally {
    busy.value = false;
  }
}

const mcpCurlExample = computed(
  () => `curl -X POST http://localhost:18000/api/mesh/mcp \\
  -H "Authorization: Bearer <ACCESS_OR_SERVICE_TOKEN>" \\
  -H "Content-Type: application/json" \\
  -d '{
    "jsonrpc": "2.0",
    "id": 1,
    "method": "tools/call",
    "params": {
      "name": "cms.create_draft",
      "arguments": {
        "title": "PlatFarm 0.2 发布公告",
        "category": "release",
        "summary": "单库多 Schema 与 Agent Mesh 全量就绪",
        "body": "## 核心亮点\\n- pform 多租户强隔离\\n- HITL 人工审批发布闸门"
      }
    }
  }'`
);
</script>

<template>
  <div>
    <pf-topbar title="内容编审工作台与受控发布中心 (svc-cms)">
      <span v-if="auth?.authenticated" class="pf-muted text-[12.5px] mr-2">
        租户 <code>#{{ currentTenantId }}</code> · {{ auth.username }}
        <pf-badge :tone="roleBadgeTone(cmsRole)" class="ml-1">
          {{ cmsRole || "未授权成员" }}
        </pf-badge>
      </span>
      <pf-theme-toggle></pf-theme-toggle>
      <pf-button variant="default" size="sm" @click="reloadConsole()">刷新数据</pf-button>
    </pf-topbar>

    <div class="pf-container">
      <pf-alert v-if="errorMsg" tone="danger" class="mb-4">{{ errorMsg }}</pf-alert>
      <pf-alert v-if="notice" tone="ok" class="mb-4">{{ notice }}</pf-alert>

      <pf-alert v-if="!auth?.authenticated" tone="warn" class="mb-4">
        当前未检测到登录凭证，请从平台统一管理壳（<code>/platform/console</code>）进入以自动携带同源
        <code>pf_access</code> Cookie SSO。
      </pf-alert>
      <pf-alert v-else-if="!cmsRole" tone="warn" class="mb-4">
        当前账号（<code>{{ auth.username }}</code>，userId=<code>{{ auth.userId }}</code>）尚未分配当前租户的
        CMS 角色，请联系租户管理员添加 <code>author / editor / admin</code> 权限。
      </pf-alert>

      <!-- 3-Tab Navigation -->
      <div class="pf-toolbar mb-4 flex-wrap">
        <pf-button
          :variant="tab === 'contents' ? 'primary' : 'default'"
          size="sm"
          @click="tab = 'contents'"
        >
          1. 内容编审工作台 ({{ contents.length }})
        </pf-button>
        <pf-button
          v-if="isAdmin"
          :variant="tab === 'members' ? 'primary' : 'default'"
          size="sm"
          @click="tab = 'members'"
        >
          2. 团队角色管理 ({{ members.length }})
        </pf-button>
        <pf-button
          :variant="tab === 'docs' ? 'primary' : 'default'"
          size="sm"
          @click="tab = 'docs'"
        >
          {{ isAdmin ? "3." : "2." }} 公开 API 与 Agent Mesh MCP 接入说明
        </pf-button>
      </div>

      <!-- ══════════════════════════════════════════════════════════════ -->
      <!-- Tab 1: 内容编审工作台                                           -->
      <!-- ══════════════════════════════════════════════════════════════ -->
      <div v-if="tab === 'contents'" class="flex flex-col gap-4">
        <div class="pf-card flex items-center justify-between flex-wrap gap-3">
          <div class="flex items-center gap-2 flex-wrap">
            <pf-button
              v-for="opt in statusOptions"
              :key="opt.key"
              size="sm"
              :variant="statusFilter === opt.key ? 'primary' : 'default'"
              @click="statusFilter = opt.key"
            >
              {{ opt.label }} ({{ statusCountMap[opt.key] || 0 }})
            </pf-button>
          </div>
          <div class="flex items-center gap-2 flex-wrap">
            <input
              v-model="searchQuery"
              type="text"
              class="pf-input"
              style="min-width: 220px"
              placeholder="搜索标题 / Slug / 栏目 / 作者..."
            />
            <pf-button v-if="canWriteDraft" variant="primary" size="sm" @click="openNewDraft">
              ＋ 新建 Markdown 草稿
            </pf-button>
          </div>
        </div>

        <!-- Markdown Editor Card -->
        <div v-if="editorOpen" class="pf-card">
          <div class="flex items-center justify-between mb-3">
            <h3 class="font-semibold text-[15px] m-0">
              {{ contentForm.id ? `编辑内容 #${contentForm.id}` : "新建 Markdown 文章草稿" }}
            </h3>
            <pf-badge tone="info">保存后可提交编审流转</pf-badge>
          </div>

          <form class="pf-form flex flex-col gap-3" @submit.prevent="saveContent">
            <div class="grid grid-cols-1 md:grid-cols-3 gap-3">
              <div>
                <label class="pf-label">文章标题 *</label>
                <input
                  v-model="contentForm.title"
                  type="text"
                  class="pf-input w-full"
                  placeholder="输入文章标题"
                  required
                />
              </div>
              <div>
                <label class="pf-label">URL Slug（可选）</label>
                <input
                  v-model="contentForm.slug"
                  type="text"
                  class="pf-input w-full"
                  placeholder="例如 release-v0-2"
                />
              </div>
              <div>
                <label class="pf-label">所属栏目 (Category)</label>
                <input
                  v-model="contentForm.category"
                  type="text"
                  class="pf-input w-full"
                  placeholder="general / news / docs"
                />
              </div>
            </div>

            <div>
              <label class="pf-label">内容摘要 (Summary)</label>
              <input
                v-model="contentForm.summary"
                type="text"
                class="pf-input w-full"
                placeholder="用于列表卡片与 SEO 摘要的一句话简介"
              />
            </div>

            <div>
              <label class="pf-label">
                Markdown 正文（当前 {{ contentForm.body.length }} 字符）
              </label>
              <textarea
                v-model="contentForm.body"
                rows="10"
                class="pf-input w-full font-mono text-[13px]"
                placeholder="支持标准 Markdown 语法编写正文..."
              ></textarea>
            </div>

            <div class="flex items-center gap-2">
              <pf-button type="submit" variant="primary" size="sm" :loading="busy || undefined">
                保存内容
              </pf-button>
              <pf-button type="button" size="sm" @click="closeEditor">取消</pf-button>
            </div>
          </form>
        </div>

        <!-- Content Table -->
        <div class="pf-card overflow-x-auto">
          <table class="pf-table w-full">
            <thead>
              <tr>
                <th>ID</th>
                <th>标题 / 摘要</th>
                <th>栏目 / Slug</th>
                <th>状态</th>
                <th>作者</th>
                <th>更新时间</th>
                <th>流转与操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in filteredContents" :key="item.id">
                <td><code>#{{ item.id }}</code></td>
                <td>
                  <div class="font-medium">{{ item.title }}</div>
                  <div v-if="item.summary" class="pf-muted text-[12px]">{{ item.summary }}</div>
                </td>
                <td>
                  <pf-badge>{{ item.category || "general" }}</pf-badge>
                  <div v-if="item.slug" class="pf-muted text-[12px] mt-1">
                    <code>/{{ item.slug }}</code>
                  </div>
                </td>
                <td>
                  <pf-badge :tone="statusBadgeTone(item.status)">
                    {{ statusLabel(item.status) }}
                  </pf-badge>
                </td>
                <td>{{ item.ownerName }}</td>
                <td class="pf-muted text-[12.5px]">{{ formatTime(item.updatedAt) }}</td>
                <td>
                  <div class="flex items-center gap-2 flex-wrap">
                    <pf-button
                      v-if="canEditItem(item)"
                      size="sm"
                      @click="openEditContent(item)"
                    >
                      编辑
                    </pf-button>
                    <pf-button
                      v-if="canSubmitItem(item)"
                      size="sm"
                      variant="primary"
                      @click="transitionContent(item, 'submit')"
                    >
                      提审
                    </pf-button>
                    <pf-button
                      v-if="item.status === 'in_review' && canReviewPublish"
                      size="sm"
                      variant="primary"
                      @click="transitionContent(item, 'publish')"
                    >
                      审核发布
                    </pf-button>
                    <pf-button
                      v-if="item.status === 'published' && canReviewPublish"
                      size="sm"
                      @click="transitionContent(item, 'archive')"
                    >
                      归档
                    </pf-button>
                    <pf-button
                      v-if="canDeleteItem(item)"
                      size="sm"
                      variant="danger"
                      @click="removeContent(item)"
                    >
                      删除
                    </pf-button>
                  </div>
                </td>
              </tr>
              <tr v-if="!filteredContents.length">
                <td colspan="7" class="pf-muted text-center py-6">
                  当前筛选条件下暂无内容记录
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- ══════════════════════════════════════════════════════════════ -->
      <!-- Tab 2: 团队角色管理（仅 admin 可见）                            -->
      <!-- ══════════════════════════════════════════════════════════════ -->
      <div v-if="tab === 'members' && isAdmin" class="flex flex-col gap-4">
        <div class="pf-card">
          <h3 class="font-semibold text-[15px] mt-0 mb-3">
            邀请或变更当前租户成员角色（Tenant #{{ currentTenantId }}）
          </h3>
          <form
            class="pf-form grid grid-cols-1 md:grid-cols-4 gap-3 items-end"
            @submit.prevent="upsertMember"
          >
            <div>
              <label class="pf-label">平台用户 ID (userId) *</label>
              <input
                v-model="memberForm.userId"
                type="number"
                min="1"
                class="pf-input w-full"
                placeholder="例如 2"
                required
              />
            </div>
            <div>
              <label class="pf-label">用户名 (username) *</label>
              <input
                v-model="memberForm.username"
                type="text"
                class="pf-input w-full"
                placeholder="例如 alice"
                required
              />
            </div>
            <div>
              <label class="pf-label">CMS 编审角色 *</label>
              <select v-model="memberForm.role" class="pf-input w-full">
                <option value="author">author（仅管理个人草稿与提审）</option>
                <option value="editor">editor（可编辑、审核发布与归档全站内容）</option>
                <option value="admin">admin（管理成员角色与全部内容）</option>
              </select>
            </div>
            <div>
              <pf-button type="submit" variant="primary" size="sm" :loading="busy || undefined">
                保存成员角色
              </pf-button>
            </div>
          </form>
        </div>

        <div class="pf-card overflow-x-auto">
          <table class="pf-table w-full">
            <thead>
              <tr>
                <th>平台 userId</th>
                <th>用户名</th>
                <th>当前角色</th>
                <th>加入时间</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="m in members" :key="m.userId">
                <td><code>{{ m.userId }}</code></td>
                <td class="font-medium">{{ m.username }}</td>
                <td>
                  <pf-badge :tone="roleBadgeTone(m.role)">{{ m.role }}</pf-badge>
                </td>
                <td class="pf-muted text-[12.5px]">{{ formatTime(m.createdAt) }}</td>
                <td>
                  <div class="flex items-center gap-2">
                    <pf-button size="sm" @click="prefillMember(m)">修改角色</pf-button>
                    <pf-button
                      v-if="m.userId !== auth?.userId"
                      size="sm"
                      variant="danger"
                      @click="removeMember(m)"
                    >
                      移除
                    </pf-button>
                  </div>
                </td>
              </tr>
              <tr v-if="!members.length">
                <td colspan="5" class="pf-muted text-center py-6">暂无团队成员记录</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- ══════════════════════════════════════════════════════════════ -->
      <!-- Tab 3: 公开 API 与 Agent Mesh MCP 接入说明                      -->
      <!-- ══════════════════════════════════════════════════════════════ -->
      <div v-if="tab === 'docs'" class="flex flex-col gap-4">
        <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
          <div class="pf-card flex flex-col gap-2">
            <div class="flex items-center justify-between">
              <h3 class="font-semibold text-[15px] m-0">1. 免认证公开已发布内容检索 API</h3>
              <pf-badge tone="ok">Public Read-Only</pf-badge>
            </div>
            <p class="pf-muted text-[13px] m-0">
              仅返回状态为 <code>published</code> 的文章，草稿（<code>draft</code>）、待审（<code>in_review</code>）与已归档（<code>archived</code>）内容绝对不会暴露。
            </p>
            <div class="text-[12.5px] flex flex-col gap-1 mt-1">
              <div>
                <code>GET /api/cms/public/contents?tenantId={{ currentTenantId }}</code>
              </div>
              <div><code>GET /api/cms/public/contents/:id</code></div>
            </div>
            <div class="flex gap-2 mt-2">
              <pf-button size="sm" variant="primary" @click="testPublicFeed">
                在线测试当前租户公开列表
              </pf-button>
              <pf-button
                size="sm"
                @click="
                  copyText(
                    `curl -s http://localhost:18000/api/cms/public/contents?tenantId=${currentTenantId}`,
                    '公开列表请求命令'
                  )
                "
              >
                复制 curl
              </pf-button>
            </div>
            <pre
              v-if="publicPreview !== null"
              class="p-2 rounded bg-black/20 text-[12px] overflow-x-auto mt-2"
            >{{ JSON.stringify(publicPreview, null, 2) }}</pre>
          </div>

          <div class="pf-card flex flex-col gap-2">
            <div class="flex items-center justify-between">
              <h3 class="font-semibold text-[15px] m-0">2. 开放平台 (OpenAPI) 与服务间调用</h3>
              <pf-badge tone="info">OBO &amp; Service JWT</pf-badge>
            </div>
            <p class="pf-muted text-[13px] m-0">
              支持通过 <code>svc-openapi</code> 合作伙伴 AppKey 或集群内部 <code>pfclient</code> 服务凭证安全调用，自动执行
              <code>TenantRepo</code> 租户级行隔离与 <code>svc-audit</code> / <code>svc-realtime</code> 事件联动。
            </p>
            <div class="text-[12.5px] flex flex-col gap-1 mt-1">
              <div><code>GET /api/cms/contents</code> — 所需 Scope: <code>read</code></div>
              <div><code>POST /api/cms/contents</code> — 所需 Scope: <code>write</code></div>
              <div>
                实时事件主题：<code>topic="cms"</code>（<code>cms.content.published</code> /
                <code>cms.content.archived</code>）
              </div>
            </div>
          </div>
        </div>

        <div class="pf-card flex flex-col gap-3">
          <div class="flex items-center justify-between flex-wrap gap-2">
            <div>
              <h3 class="font-semibold text-[15px] m-0">
                3. Agent Mesh (svc-mesh) 受控 MCP 工具清单
              </h3>
              <div class="pf-muted text-[12.5px]">
                由 <code>pctl sync</code> 自动汇聚至 <code>PF_MCP_CATALOG</code>，AI 智能体可自由起草内容，但正式对外发布强制触发人工审批闸门（HITL）。
              </div>
            </div>
            <pf-button size="sm" @click="copyText(mcpCurlExample, 'MCP 调用示例')">
              复制 MCP JSON-RPC 示例
            </pf-button>
          </div>

          <div class="overflow-x-auto">
            <table class="pf-table w-full">
              <thead>
                <tr>
                  <th>MCP 工具名</th>
                  <th>映射路由</th>
                  <th>所需 Scope</th>
                  <th>安全护栏</th>
                  <th>能力说明</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="t in mcpTools" :key="t.name">
                  <td><code>{{ t.name }}</code></td>
                  <td><code>{{ t.route }}</code></td>
                  <td><pf-badge tone="info">{{ t.scope }}</pf-badge></td>
                  <td>
                    <pf-badge :tone="t.approvalRequired ? 'warn' : 'ok'">
                      {{ t.approvalRequired ? "需人工审批 (HITL)" : "自动放行" }}
                    </pf-badge>
                  </td>
                  <td class="text-[13px]">{{ t.desc }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <pre class="p-3 rounded bg-black/20 text-[12px] overflow-x-auto m-0">{{ mcpCurlExample }}</pre>
        </div>
      </div>
    </div>
  </div>
</template>
