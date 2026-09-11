# PlatFarm CMS

[English](README.md) | [简体中文](README.zh-CN.md)

Content management plugin for [PlatFarm](https://github.com/platfarmai/platfarm). Editorial roles (`admin` / `editor` / `author`) live in this service; the platform only supplies identity.

## Install into a PlatFarm instance

```bash
# from a checkout of this repo, inside a running PlatFarm root:
pctl install /path/to/platfarm-cms
# or, once published as an image:
# pctl install market://svc-cms@0.1.0
```

Requires:
- PlatFarm with permission-manifest v1 (`manifest: v1` / roles / exposes)
- A Postgres database reachable via `DATABASE_URL` (default: `pf_svc_cms`)

## Role matrix

| Action | admin | editor | author |
|---|---|---|---|
| Manage members | ✅ | ❌ | ❌ |
| Edit/publish any content | ✅ | ✅ | ❌ |
| Create / edit own draft / submit for review | ✅ | ✅ | ✅ |

Content state machine: `draft → in_review → published → archived`.

## API

```
GET  /api/cms/me
GET/POST /api/cms/members                 (admin)
GET/POST /api/cms/contents                (admin/editor/author)
PATCH    /api/cms/contents/:id
POST     /api/cms/contents/:id/{submit|publish|archive}
GET      /api/cms/public/contents[/:id]   (published only, no auth)
```

## Develop

```bash
go mod tidy && go build -o /dev/null .
# contract tests run inside the container via `pctl check --e2e`
```

Spec: see PlatFarm `specs/changes/004-svc-cms/`.
