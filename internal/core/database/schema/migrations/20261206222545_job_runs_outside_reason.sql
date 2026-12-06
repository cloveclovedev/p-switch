-- Modify "job_runs" table
ALTER TABLE "public"."job_runs" ADD CONSTRAINT "job_runs_outside_reason_failure_only" CHECK ((outside_reason IS NULL) OR (result = 'failure'::text)), ADD CONSTRAINT "job_runs_outside_reason_not_empty" CHECK (btrim(outside_reason, '	
                  　'::text) <> ''::text), ADD COLUMN "outside_reason" text NULL;
