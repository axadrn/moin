ALTER TABLE copies RENAME TO backups;
DROP INDEX copies_database;
CREATE INDEX backups_database ON backups(workspace_id, server, app, database, made_at);
