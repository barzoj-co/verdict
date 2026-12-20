-- Later starts may apply migrations as verdict_migrator.
-- That role needs CREATE on public and ownership of bootstrap tables.

GRANT CREATE, USAGE ON SCHEMA public TO verdict_migrator;
ALTER TABLE schema_migrations OWNER TO verdict_migrator;
ALTER TABLE tenants OWNER TO verdict_migrator;
ALTER TABLE audit_log OWNER TO verdict_migrator;
