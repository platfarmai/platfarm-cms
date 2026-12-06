# PlatFarm CMS (`svc-cms` v0.2.0)

[English](README.md) | [简体中文](README.zh-CN.md)

Multi-tenant editorial content management & governed AI publishing plugin for [PlatFarm](https://github.com/platfarmai/platfarm). Editorial roles (`admin` / `editor` / `author`) live in this service (L3), while the platform provides RS256 SSO identity, `tenantId` context, `svc-audit` compliance trails, `svc-realtime` push notifications, and `svc-mesh` Human-in-the-Loop (HITL) MCP governance.

## What's New in v0.2.0

- **Zero-CGO ORM & Single-DB Multi-Schema (`pform`)**: Shares PlatFarm's root `DATABASE_URL` with automatic schema isolation (`?search_path=svc_cms`) or accepts a dedicated `CMS_DATABASE_URL` override; append-only SQL migrations (`migrations/001_init.sql`) run safely under `pg_advisory_lock` and execute in milliseconds on pure-Go `:memory:` SQLite for unit tests.
- **Fail-Closed Multi-Tenant Isolation (`pform.TenantRepo`)**: Every `contents` and `cms_members` query, mutation, and delete is strictly scoped to `claims.TenantId`.
- **Inertia.js + Vue 3 + `pf-ui` Console (`pfinertia`)**: Embedded 3-tab admin workbench at `/api/cms/console` with same-origin `pf_access` Cookie SSO (zero second login, ~70 KB bundle).
- **Governed Agent Mesh MCP Tools (`mcp_tools`)**: Auto-exported to `PF_MCP_CATALOG` via `pctl sync` — AI agents can query and create drafts freely, while `cms.publish_content` enforces `approval_required: true` (HITL gate).
- **East-West Event Integration (`pfclient`)**: Emits `svc-audit` events and `svc-realtime` push notifications (`cms.content.published`, `cms.content.archived`) on state transitions.

## Install into a PlatFarm Instance

```bash
# Local plugin directory install (auto-provisions schema, runs contract test, hot-reloads Kong):
pctl install /path/to/platfarm-cms

# Or mount via PF_SERVICES_DIR in .env and zero-downtime reload:
pctl sync && pctl reload
```

## L3 Editorial Role Matrix

| Action | `admin` | `editor` | `author` |
| :--- | :---: | :---: | :---: |
| Manage tenant team members (`/api/cms/members`) | ✅ | ❌ | ❌ |
| View / edit / submit any draft in tenant | ✅ | ✅ | ❌ (own only) |
| Publish (`in_review → published`) & Archive (`published → archived`) | ✅ | ✅ | ❌ |
| Create / edit / delete own draft & submit for review | ✅ | ✅ | ✅ |

Content state machine: `draft → in_review → published → archived`.

## HTTP API & MCP Tools

```text
GET    /healthz, /readyz
GET    /api/cms/me
GET    /api/cms/public/contents[?tenantId=0&category=...]   (published only, no auth)
GET    /api/cms/public/contents/:id                         (published only, no auth)
GET    /api/cms/contents[?status=...&category=...&q=...]    (admin/editor/author)
POST   /api/cms/contents                                    (admin/editor/author -> 201 draft)
GET    /api/cms/contents/:id                                (admin/editor/author)
PATCH  /api/cms/contents/:id                                (admin/editor/author, draft/in_review)
DELETE /api/cms/contents/:id                                (owner or admin/editor, draft/archived)
POST   /api/cms/contents/:id/{submit|publish|archive}
POST   /api/cms/publish                                     (admin/editor, {"id"} MCP shortcut)
GET    /api/cms/members                                     (admin)
POST   /api/cms/members                                     (admin)
DELETE /api/cms/members/:userId                             (admin)
```

| MCP Tool | Route | Scope | HITL Gate |
| :--- | :--- | :---: | :---: |
| `cms.list_contents` | `GET /api/cms/contents` | `read` | No |
| `cms.create_draft` | `POST /api/cms/contents` | `write` | No |
| `cms.publish_content` | `POST /api/cms/publish` | `write` | **`approval_required: true`** |

## Local Development & Zero-Docker Unit Tests

```bash
# Build Vue 3 + Inertia + pf-ui console (outputs web/dist)
cd web && npm install && npm run build && cd ..

# Run zero-CGO unit tests on in-memory SQLite (auth, L3 role matrix, multi-tenant isolation, Inertia SSR)
CGO_ENABLED=0 go test -v ./...

# Build self-contained OCI plugin image
docker build -t platfarm-svc-cms:0.2.0 .
```
