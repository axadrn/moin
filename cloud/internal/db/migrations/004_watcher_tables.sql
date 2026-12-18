ALTER TABLE workspaces DROP COLUMN watcher_state;
ALTER TABLE servers DROP COLUMN last_report;
ALTER TABLE servers DROP COLUMN apps;
ALTER TABLE servers DROP COLUMN releases;
ALTER TABLE servers DROP COLUMN knocks;
