// Cookie-session API client (specs/006 SSO). Same-origin; the gateway turns the
// pf_access cookie into a Bearer header, so no token handling here.
const base = "/api/cms";

async function req(method, path, body) {
  const opts = {
    method,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
  };
  if (body !== undefined) opts.body = JSON.stringify(body);
  const r = await fetch(base + path, opts);
  if (r.status === 401) throw new Error("未登录（请从平台控制台打开）");
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || `HTTP ${r.status}`);
  return data;
}

export const api = {
  me: () => req("GET", "/me"),
  listContents: () => req("GET", "/contents"),
  getContent: (id) => req("GET", `/contents/${id}`),
  createContent: (b) => req("POST", "/contents", b),
  updateContent: (id, b) => req("PATCH", `/contents/${id}`, b),
  transition: (id, action) => req("POST", `/contents/${id}/${action}`),
  listMembers: () => req("GET", "/members"),
  inviteMember: (b) => req("POST", "/members", b),
};
