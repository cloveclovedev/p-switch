-- Modify "job_runs" table
ALTER TABLE "public"."job_runs" ADD CONSTRAINT "job_runs_failure_reason_external_failure_only" CHECK ((failure_reason_external IS NULL) OR (result = 'failure'::text)), ADD CONSTRAINT "job_runs_failure_reason_external_not_empty" CHECK (btrim(failure_reason_external, '	
                  　'::text) <> ''::text), ADD COLUMN "failure_reason_external" text NULL;
-- Set comment to column: "failure_reason_external" on table: "job_runs"
COMMENT ON COLUMN "public"."job_runs"."failure_reason_external" IS 'The reason of a failure that may leave the home server. It holds no amount, quantity, or account number.';
