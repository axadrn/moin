-- Drop the watcher state blob on workspaces and the report columns on
-- servers: watchers now keep their state in the reports, domains and
-- outages tables, created when the database opens. servers stays the
-- list of servers that may report.
ALTER TABLE workspaces DROP COLUMN watcher_state;
ALTER TABLE servers DROP COLUMN last_report;
ALTER TABLE servers DROP COLUMN apps;
ALTER TABLE servers DROP COLUMN releases;
ALTER TABLE servers DROP COLUMN knocks;
