CREATE TABLE users (
    id TEXT PRIMARY KEY,
    mail TEXT NOT NULL UNIQUE,
    created INTEGER NOT NULL
);
INSERT INTO users (id, mail, created)
SELECT id, mail, created FROM workspaces;

CREATE TABLE subscriptions (
    workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'trial' CHECK (status IN ('trial', 'paid', 'ended')),
    trial_days INTEGER NOT NULL DEFAULT 30,
    trial_ends INTEGER,
    trial_mails INTEGER NOT NULL DEFAULT 0,
    stripe_customer TEXT,
    stripe_subscription TEXT,
    paid_until INTEGER,
    coupon TEXT,
    ended INTEGER
);
INSERT INTO subscriptions (workspace_id, status, trial_days, trial_ends, trial_mails, stripe_customer, stripe_subscription, paid_until, coupon, ended)
SELECT id, status, trial_days, trial_ends, trial_mails, stripe_customer, stripe_subscription, paid_until, coupon, ended FROM workspaces;
CREATE INDEX subscriptions_stripe_customer ON subscriptions(stripe_customer);

CREATE TABLE workspaces_new (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL UNIQUE REFERENCES users(id),
    storage_mail INTEGER NOT NULL DEFAULT 0,
    watcher_state BLOB,
    created INTEGER NOT NULL
);
INSERT INTO workspaces_new (id, owner_id, storage_mail, watcher_state, created)
SELECT id, id, storage_mail, watcher_state, created FROM workspaces;
DROP TABLE workspaces;
ALTER TABLE workspaces_new RENAME TO workspaces;

CREATE TABLE sessions_new (
    token_hash TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('browser', 'cli')),
    expires INTEGER NOT NULL,
    created INTEGER NOT NULL DEFAULT 0,
    last_used INTEGER NOT NULL DEFAULT 0
);
INSERT INTO sessions_new (token_hash, user_id, kind, expires, created, last_used)
SELECT token_hash, workspace_id, kind, expires, created, last_used FROM sessions;
DROP TABLE sessions;
ALTER TABLE sessions_new RENAME TO sessions;
CREATE INDEX sessions_user ON sessions(user_id);
