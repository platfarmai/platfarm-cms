-- 001_init.sql: Multi-tenant CMS members and editorial content schema (specs/004 + specs/015).

CREATE TABLE IF NOT EXISTS cms_members (
    id         BIGSERIAL PRIMARY KEY,
    tenant_id  INT NOT NULL DEFAULT 0,
    user_id    INT NOT NULL,
    username   TEXT NOT NULL,
    role       TEXT NOT NULL CHECK (role IN ('admin', 'editor', 'author')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_cms_members_tenant_role ON cms_members (tenant_id, role);

CREATE TABLE IF NOT EXISTS contents (
    id         BIGSERIAL PRIMARY KEY,
    tenant_id  INT NOT NULL DEFAULT 0,
    slug       TEXT NOT NULL DEFAULT '',
    category   TEXT NOT NULL DEFAULT 'general',
    summary    TEXT NOT NULL DEFAULT '',
    title      TEXT NOT NULL,
    body       TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'in_review', 'published', 'archived')),
    owner_id   INT NOT NULL,
    owner_name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_contents_tenant_status_id ON contents (tenant_id, status, id DESC);
