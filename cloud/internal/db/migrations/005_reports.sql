-- reports: the last report of each server, and when it came. The report is
-- kept as it came, as JSON, without its alert channels.
CREATE TABLE IF NOT EXISTS reports (
    workspace_id TEXT NOT NULL,
    server TEXT NOT NULL,
    report TEXT NOT NULL,
    received INTEGER NOT NULL,
    -- 1 from the silence alert until the server reports again.
    silent INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, server)
);
-- domains: each domain the watcher visits from outside, up or down.
CREATE TABLE IF NOT EXISTS domains (
    workspace_id TEXT NOT NULL,
    domain TEXT NOT NULL,
    server TEXT NOT NULL,
    app TEXT NOT NULL,
    -- 1 once three visits in a row failed.
    down INTEGER NOT NULL,
    -- Visits in a row that say the opposite of down, since turning.
    against INTEGER NOT NULL,
    turning INTEGER NOT NULL,
    -- When down last changed.
    since INTEGER NOT NULL,
    -- Why the last failed visit failed.
    reason TEXT NOT NULL,
    -- 1 from the down alert to the up alert.
    alerted INTEGER NOT NULL,
    -- When the last visit ran; 0 before the first.
    visited INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, domain)
);
-- outages: a server that stopped reporting (domain '') or a domain that was
-- down. ended is 0 while it lasts.
CREATE TABLE IF NOT EXISTS outages (
    id INTEGER PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    server TEXT NOT NULL,
    app TEXT NOT NULL,
    domain TEXT NOT NULL,
    started INTEGER NOT NULL,
    ended INTEGER NOT NULL,
    reason TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS outages_workspace ON outages(workspace_id, id);
