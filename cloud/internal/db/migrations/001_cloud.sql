CREATE TABLE workspaces (
    id TEXT PRIMARY KEY,
    mail TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL DEFAULT 'trial' CHECK (status IN ('trial', 'paid', 'ended')),
    trial_days INTEGER NOT NULL DEFAULT 30,
    trial_ends INTEGER,
    trial_mails INTEGER NOT NULL DEFAULT 0,
    stripe_customer TEXT,
    stripe_subscription TEXT,
    paid_until INTEGER,
    coupon TEXT,
    ended INTEGER,
    storage_mail INTEGER NOT NULL DEFAULT 0,
    watcher_state BLOB,
    created INTEGER NOT NULL
);

CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('browser', 'cli')),
    expires INTEGER NOT NULL
);
CREATE INDEX sessions_workspace ON sessions(workspace_id);

CREATE TABLE logins (
    token_hash TEXT PRIMARY KEY,
    mail TEXT NOT NULL DEFAULT '',
    code TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL CHECK (kind IN ('browser', 'cli')),
    expires INTEGER NOT NULL,
    used INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX logins_code ON logins(code) WHERE code != '';

CREATE TABLE servers (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    created INTEGER NOT NULL,
    last_report INTEGER,
    apps INTEGER NOT NULL DEFAULT 0,
    releases TEXT NOT NULL DEFAULT '{}',
    knocks INTEGER,
    UNIQUE (workspace_id, name)
);

CREATE TABLE copies (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    server TEXT NOT NULL,
    app TEXT NOT NULL,
    database TEXT NOT NULL,
    made_at INTEGER NOT NULL,
    size INTEGER NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('uploading', 'done')),
    created INTEGER NOT NULL
);
CREATE INDEX copies_database ON copies(workspace_id, server, app, database, made_at);

CREATE TABLE counts (
    day TEXT NOT NULL,
    name TEXT NOT NULL,
    n INTEGER NOT NULL,
    PRIMARY KEY (day, name)
);
