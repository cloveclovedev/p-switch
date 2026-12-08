-- Not for merge. A version for the demo of the migration gate on the home
-- server: this migration passes on a PostgreSQL that started less than 30
-- minutes ago (the check of the deploy workflow) and fails on the home server,
-- whose PostgreSQL has run longer. The deploy must stop before the switch.
DO $$
BEGIN
  IF pg_postmaster_start_time() < now() - interval '30 minutes' THEN
    RAISE EXCEPTION 'demo: this migration fails on purpose';
  END IF;
END
$$;
