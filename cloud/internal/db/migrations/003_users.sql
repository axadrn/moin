-- Split workspaces into users, workspaces and subscriptions. A user
-- signs in; a workspace is what they own and pay for.

-- A user is the person who signs in, by GitHub or a mail link. A
-- migrated user keeps its workspace's id, so existing sessions keep
-- working.
CREATE TABLE users (
    id TEXT PRIMARY KEY,
    mail TEXT NOT NULL UNIQUE,
    created INTEGER NOT NULL
);
INSERT INTO users (id, mail, created)
SELECT id, mail, created FROM workspaces;

-- A subscription is the trial and billing of a workspace, one row per
-- workspace.
CREATE TABLE subscriptions (
    workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
    -- trial, paid or ended.
    status TEXT NOT NULL DEFAULT 'trial' CHECK (status IN ('trial', 'paid', 'ended')),
    -- How many days the trial lasts. An early backer's offer keeps its
    -- free year.
    trial_days INTEGER NOT NULL DEFAULT 30,
    -- Empty until the first report: the trial starts then.
    trial_ends INTEGER,
    -- The last trial mail sent: 0 none, 25 five days before the end, 30
    -- at the end.
    trial_mails INTEGER NOT NULL DEFAULT 0,
    stripe_customer TEXT,
    stripe_subscription TEXT,
    paid_until INTEGER,
    coupon TEXT,
    -- When the subscription ended: 30 days later the copies go.
    ended INTEGER
);
INSERT INTO subscriptions (workspace_id, status, trial_days, trial_ends, trial_mails, stripe_customer, stripe_subscription, paid_until, coupon, ended)
SELECT id, status, trial_days, trial_ends, trial_mails, stripe_customer, stripe_subscription, paid_until, coupon, ended FROM workspaces;
-- A Stripe webhook looks a workspace up by its customer id.
CREATE INDEX subscriptions_stripe_customer ON subscriptions(stripe_customer);

-- A workspace belongs to one user and holds its servers, copies and
-- watcher state.
CREATE TABLE workspaces_new (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL UNIQUE REFERENCES users(id),
    -- When the last mail about a full storage went out: one a day at most.
    storage_mail INTEGER NOT NULL DEFAULT 0,
    -- What the workspace's watcher knows, as it saves it.
    watcher_state BLOB,
    created INTEGER NOT NULL
);
INSERT INTO workspaces_new (id, owner_id, storage_mail, watcher_state, created)
SELECT id, id, storage_mail, watcher_state, created FROM workspaces;
DROP TABLE workspaces;
ALTER TABLE workspaces_new RENAME TO workspaces;

-- A session is a browser or a CLI signed in as a user.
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
