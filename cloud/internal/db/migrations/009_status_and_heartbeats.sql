CREATE TABLE IF NOT EXISTS status_pages (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    domains TEXT NOT NULL DEFAULT '[]',
    enabled INTEGER NOT NULL DEFAULT 1,
    created INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS status_pages_workspace ON status_pages(workspace_id);

CREATE TABLE IF NOT EXISTS heartbeats (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    every_seconds INTEGER NOT NULL,
    grace_seconds INTEGER NOT NULL DEFAULT 300,
    last_ping INTEGER NOT NULL DEFAULT 0,
    down INTEGER NOT NULL DEFAULT 0,
    down_since INTEGER NOT NULL DEFAULT 0,
    created INTEGER NOT NULL,
    UNIQUE (workspace_id, name)
);
