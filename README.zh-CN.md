# PlatFarm CMS 内容管理插件 (`svc-cms` v0.2.0)

[English](README.md) | [简体中文](README.zh-CN.md)

面向 [PlatFarm](https://github.com/platfarmai/platfarm) 的多租户内容编审、分级角色工作流与 Agent Mesh 受控发布插件。业务编审角色（`admin` / `editor` / `author`）落在本服务内（L3），底座统一提供 RS256 SSO 身份、`tenantId` 多租户上下文、`svc-audit` 合规审计、`svc-realtime` 实时推送以及 `svc-mesh` 人工审批闸门（HITL）。

## v0.2.0 架构特性

- **单库多 Schema 自动隔离与零 CGO 双驱动 ORM（`pform`）**：默认共享底座唯一 `DATABASE_URL` 并按独立 Schema（`?search_path=svc_cms`）100% 隔离表与迁移记录，同时支持显式 `CMS_DATABASE_URL` 覆盖独立物理库；内置 `migrations/001_init.sql`（PostgreSQL `pg_advisory_lock` 并发安全 + 纯 Go `:memory:` SQLite 毫秒级单测）。
- **Fail-Closed 多租户强隔离（`pform.TenantRepo`）**：`contents` 与 `cms_members` 全链路强制绑定 `claims.TenantId`，杜绝跨租户查看、篡改或发布越权。
- **Inertia.js + Vue 3 + `pf-ui` 内嵌工作台（`pfinertia`）**：挂载于 `/api/cms/console`，内嵌在平台统一控制台 `/platform/console` 中复用同源 `pf_access` Cookie 免二次登录，提供「内容编审工作台 / 团队角色管理 / 公开 API 与 MCP 接入说明」三栏视图。
- **Agent Mesh 受控 MCP 工具集（`mcp_tools`）**：经 `pctl sync` 自动汇聚至 `PF_MCP_CATALOG`；AI 智能体可自由检索与创建草稿，而正式对外发布（`cms.publish_content`）强制触发 `approval_required: true` 人工审批闸门。
- **东西向事件联动（`pfclient`）**：内容提审、发布、归档与成员变更自动写入 `svc-audit` 审计日志，并在发布/归档时向 `svc-realtime` 广播 `cms.content.published` / `cms.content.archived` 事件。

## 安装到 PlatFarm 实例

```bash
# 在运行中的 PlatFarm 根目录一键安装本地目录或 OCI 镜像（自动建 Schema、跑契约测试并热推 Kong）：
pctl install /path/to/platfarm-cms

# 或通过 .env 中 PF_SERVICES_DIR 挂载后执行零停机热重载：
pctl sync && pctl reload
```

## L3 编审角色权限矩阵

| 动作 | `admin` | `editor` | `author` |
| :--- | :---: | :---: | :---: |
| 团队成员邀请、改角色与移除（`/api/cms/members`） | ✅ | ❌ | ❌ |
| 查看 / 编辑 / 提审当前租户任意草稿 | ✅ | ✅ | ❌（仅限本人） |
| 审核发布（`in_review → published`）与下线归档（`published → archived`） | ✅ | ✅ | ❌ |
| 创建 / 编辑 / 删除个人草稿并提交审核 | ✅ | ✅ | ✅ |

内容状态机：`draft → in_review → published → archived`。

## HTTP 接口与 MCP 工具清单

```text
GET    /healthz, /readyz
GET    /api/cms/me
GET    /api/cms/public/contents[?tenantId=0&category=...]   (免认证，仅返回 published)
GET    /api/cms/public/contents/:id                         (免认证，仅返回 published)
GET    /api/cms/contents[?status=...&category=...&q=...]    (admin/editor/author)
POST   /api/cms/contents                                    (admin/editor/author -> 201 draft)
GET    /api/cms/contents/:id                                (admin/editor/author)
PATCH  /api/cms/contents/:id                                (admin/editor/author，仅限未发布/未归档)
DELETE /api/cms/contents/:id                                (作者本人或 admin/editor，仅限 draft/archived)
POST   /api/cms/contents/:id/{submit|publish|archive}
POST   /api/cms/publish                                     (admin/editor，{"id"} MCP 发布快捷路由)
GET    /api/cms/members                                     (admin)
POST   /api/cms/members                                     (admin)
DELETE /api/cms/members/:userId                             (admin)
```

| MCP 工具名 | 映射路由 | Scope | 安全护栏 |
| :--- | :--- | :---: | :---: |
| `cms.list_contents` | `GET /api/cms/contents` | `read` | 自动放行 |
| `cms.create_draft` | `POST /api/cms/contents` | `write` | 自动放行（仅创建 `draft`） |
| `cms.publish_content` | `POST /api/cms/publish` | `write` | **强制人工审批（`approval_required: true`）** |

## 本地开发与免 Docker 单元测试

```bash
# 1. 构建 Inertia + Vue 3 + pf-ui 前端产物（输出至 web/dist 供 Go embed）
cd web && npm install && npm run build && cd ..

# 2. 基于纯 Go 内存 SQLite 执行全量单测（覆盖认证自举、L3 角色矩阵、多租户隔离、Inertia 渲染）
CGO_ENABLED=0 go test -v ./...

# 3. 构建自包含 OCI 插件镜像
docker build -t platfarm-svc-cms:0.2.0 .
```
