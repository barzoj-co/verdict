-- Defense in depth: migrator must not TRUNCATE append-only or domain tables.
-- RLS does not restrict TRUNCATE.

REVOKE TRUNCATE ON TABLE tenants FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE audit_log FROM verdict_migrator;
REVOKE TRUNCATE ON TABLE schema_migrations FROM verdict_migrator;

GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE tenants TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE audit_log TO verdict_migrator;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE schema_migrations TO verdict_migrator;
