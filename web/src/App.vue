<script setup>
import { ref, onMounted, computed } from "vue";
import { api } from "./api.js";

const me = ref(null);
const err = ref("");
const tab = ref("contents");

const contents = ref([]);
const members = ref([]);
const editing = ref(null); // {id?, title, body}

const isAdmin = computed(() => me.value?.cmsRole === "admin");
const canPublish = computed(() => ["admin", "editor"].includes(me.value?.cmsRole));

function fail(e) { err.value = e.message || String(e); setTimeout(() => (err.value = ""), 4000); }

async function loadMe() { try { me.value = await api.me(); } catch (e) { fail(e); } }
async function loadContents() { try { contents.value = await api.listContents(); } catch (e) { fail(e); } }
async function loadMembers() { try { members.value = await api.listMembers(); } catch (e) { fail(e); } }

function newDraft() { editing.value = { title: "", body: "" }; }
function editRow(c) { editing.value = { id: c.id, title: c.title, body: c.body }; }
function cancelEdit() { editing.value = null; }

async function saveDraft() {
  try {
    if (editing.value.id) await api.updateContent(editing.value.id, { title: editing.value.title, body: editing.value.body });
    else await api.createContent({ title: editing.value.title, body: editing.value.body });
    editing.value = null;
    await loadContents();
  } catch (e) { fail(e); }
}

async function act(c, action) {
  try { await api.transition(c.id, action); await loadContents(); } catch (e) { fail(e); }
}

const inv = ref({ userId: "", username: "", role: "author" });
async function invite() {
  try {
    await api.inviteMember({ userId: Number(inv.value.userId), username: inv.value.username, role: inv.value.role });
    inv.value = { userId: "", username: "", role: "author" };
    await loadMembers();
  } catch (e) { fail(e); }
}

onMounted(async () => {
  await loadMe();
  await loadContents();
  if (isAdmin.value) await loadMembers();
});
</script>

<template>
  <div class="wrap">
    <header>
      <b>PlatFarm CMS</b>
      <nav>
        <button :class="{ on: tab === 'contents' }" @click="tab = 'contents'">内容</button>
        <button v-if="isAdmin" :class="{ on: tab === 'members' }" @click="tab = 'members'; loadMembers()">成员</button>
      </nav>
      <span class="me" v-if="me">{{ me.username }} · {{ me.cmsRole || "无角色" }}</span>
    </header>

    <p v-if="err" class="err">{{ err }}</p>

    <!-- Contents -->
    <section v-show="tab === 'contents'">
      <div class="bar">
        <button class="primary" @click="newDraft">＋ 新建草稿</button>
        <button @click="loadContents">刷新</button>
      </div>

      <div v-if="editing" class="editor">
        <input v-model="editing.title" placeholder="标题" />
        <textarea v-model="editing.body" rows="8" placeholder="正文"></textarea>
        <div>
          <button class="primary" @click="saveDraft">保存</button>
          <button @click="cancelEdit">取消</button>
        </div>
      </div>

      <table>
        <thead><tr><th>ID</th><th>标题</th><th>状态</th><th>作者</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-for="c in contents" :key="c.id">
            <td>{{ c.id }}</td>
            <td>{{ c.title }}</td>
            <td><span class="badge" :data-s="c.status">{{ c.status }}</span></td>
            <td>{{ c.ownerName }}</td>
            <td class="ops">
              <button v-if="c.status !== 'published' && c.status !== 'archived'" @click="editRow(c)">编辑</button>
              <button v-if="c.status === 'draft'" @click="act(c, 'submit')">提交审核</button>
              <button v-if="c.status === 'in_review' && canPublish" @click="act(c, 'publish')">发布</button>
              <button v-if="c.status === 'published' && canPublish" @click="act(c, 'archive')">归档</button>
            </td>
          </tr>
          <tr v-if="!contents.length"><td colspan="5" class="muted">（暂无内容）</td></tr>
        </tbody>
      </table>
    </section>

    <!-- Members (admin) -->
    <section v-show="tab === 'members'">
      <div class="editor">
        <input v-model="inv.userId" placeholder="平台 userId" />
        <input v-model="inv.username" placeholder="用户名" />
        <select v-model="inv.role"><option>admin</option><option>editor</option><option>author</option></select>
        <button class="primary" @click="invite">邀请 / 改角色</button>
      </div>
      <table>
        <thead><tr><th>userId</th><th>用户名</th><th>角色</th><th>加入时间</th></tr></thead>
        <tbody>
          <tr v-for="m in members" :key="m.userId">
            <td>{{ m.userId }}</td><td>{{ m.username }}</td><td>{{ m.role }}</td><td class="muted">{{ m.createdAt }}</td>
          </tr>
          <tr v-if="!members.length"><td colspan="4" class="muted">（暂无成员）</td></tr>
        </tbody>
      </table>
    </section>
  </div>
</template>

<style>
* { box-sizing: border-box; }
body { margin: 0; font: 14px/1.6 system-ui, sans-serif; background: #0d1117; color: #c9d1d9; }
.wrap { max-width: 900px; margin: 0 auto; padding: 16px 20px; }
header { display: flex; align-items: center; gap: 16px; border-bottom: 1px solid #21262d; padding-bottom: 12px; }
header b { color: #58a6ff; }
nav { display: flex; gap: 6px; flex: 1; }
nav button.on { border-color: #58a6ff; color: #58a6ff; }
.me { color: #8b949e; font-size: 12px; }
.err { background: #3d1418; border: 1px solid #f85149; color: #ffb4ab; padding: 8px 12px; border-radius: 6px; }
.bar { display: flex; gap: 8px; margin: 14px 0; }
button { background: #21262d; color: #c9d1d9; border: 1px solid #30363d; border-radius: 6px; padding: 5px 12px; cursor: pointer; font: inherit; }
button:hover { border-color: #58a6ff; }
button.primary { background: #238636; border-color: #2ea043; color: #fff; }
input, textarea, select { width: 100%; background: #0d1117; border: 1px solid #30363d; border-radius: 6px; color: #c9d1d9; padding: 8px 10px; font: inherit; margin-bottom: 8px; }
.editor { border: 1px solid #21262d; border-radius: 8px; padding: 14px; margin-bottom: 16px; background: #161b22; }
.editor > div { display: flex; gap: 8px; }
table { width: 100%; border-collapse: collapse; }
th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid #21262d; }
th { color: #8b949e; font-weight: normal; }
.ops { display: flex; gap: 6px; flex-wrap: wrap; }
.muted { color: #8b949e; }
.badge { padding: 1px 8px; border-radius: 10px; font-size: 12px; border: 1px solid #30363d; }
.badge[data-s="published"] { color: #3fb950; border-color: #238636; }
.badge[data-s="in_review"] { color: #d29922; border-color: #9e6a03; }
.badge[data-s="archived"] { color: #8b949e; }
</style>
