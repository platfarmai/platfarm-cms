# PlatFarm CMS

[English](README.md) | [简体中文](README.zh-CN.md)

[PlatFarm](https://github.com/platfarmai/platfarm) 的内容管理插件。编辑角色（`admin` / `editor` / `author`）落在本服务内；平台只提供身份。

## 安装到 PlatFarm 实例

```bash
# 在运行中的 PlatFarm 根目录执行：
pctl install /path/to/platfarm-cms
# 发布为镜像后：
# pctl install market://svc-cms@0.1.0
```

要求：
- 已支持权限清单 v1 的 PlatFarm（`manifest: v1` / roles / exposes）
- 可通过 `DATABASE_URL` 访问的 Postgres（默认库名 `pf_svc_cms`）

## 角色矩阵

| 动作 | admin | editor | author |
|---|---|---|---|
| 成员管理 | ✅ | ❌ | ❌ |
| 编辑/发布任何内容 | ✅ | ✅ | ❌ |
| 创建/编辑自己的草稿、提交审核 | ✅ | ✅ | ✅ |

内容状态机：`draft → in_review → published → archived`。

## API

```
GET  /api/cms/me
GET/POST /api/cms/members                 (admin)
GET/POST /api/cms/contents                (admin/editor/author)
PATCH    /api/cms/contents/:id
POST     /api/cms/contents/:id/{submit|publish|archive}
GET      /api/cms/public/contents[/:id]   (published only, no auth)
```

## 开发

```bash
go mod tidy && go build -o /dev/null .
# 契约测试在容器内由 `pctl check --e2e` 执行
```

规格说明见 PlatFarm 主仓 `specs/changes/004-svc-cms/`。
