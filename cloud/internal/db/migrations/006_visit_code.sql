-- code: the step a failed visit failed at: dns, private, connect, tls,
-- answer or status. '' for a silent server.
ALTER TABLE domains ADD COLUMN code TEXT NOT NULL DEFAULT '';
ALTER TABLE outages ADD COLUMN code TEXT NOT NULL DEFAULT '';
