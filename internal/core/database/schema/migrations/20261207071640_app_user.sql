-- The database user of web and worker. It reads and writes the rows of the
-- tables in the schema public and uses their sequences. It cannot create,
-- change, or drop a table. The migration sets no password; the deployment sets
-- the password from a secret.
--
-- Atlas Community drops roles and grants, so this file is written by hand.
-- A role belongs to the whole server, so the migration creates the role only
-- when the role does not exist yet, then sets the attributes of the role,
-- also of a role that existed before.
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'p_switch_app') THEN
    CREATE ROLE p_switch_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
  END IF;
END
$$;
ALTER ROLE p_switch_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
GRANT USAGE ON SCHEMA public TO p_switch_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO p_switch_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO p_switch_app;
-- The tables and sequences that the migrating user creates later get the same
-- rights.
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO p_switch_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO p_switch_app;
