-- Modify "prices" table
ALTER TABLE "public"."prices" DROP CONSTRAINT "prices_estimate_items", ADD CONSTRAINT "prices_estimate_items" CHECK (((estimate_base_id IS NULL) = (estimate_coefficient IS NULL)) OR ((record_method = 'import'::text) AND (estimate_coefficient IS NULL)));
