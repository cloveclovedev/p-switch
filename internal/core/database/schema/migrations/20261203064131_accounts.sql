-- Create "accounts" table
CREATE TABLE "public"."accounts" ("id" bigint NOT NULL GENERATED ALWAYS AS IDENTITY, "name" text NOT NULL, "update_method" text NOT NULL, "in_use" boolean NOT NULL DEFAULT true, PRIMARY KEY ("id"), CONSTRAINT "accounts_name_key" UNIQUE ("name"), CONSTRAINT "accounts_name_not_empty" CHECK (name <> ''::text), CONSTRAINT "accounts_name_trimmed" CHECK (name = btrim(name, '	
                  　'::text)), CONSTRAINT "accounts_update_method_check" CHECK (update_method = ANY (ARRAY['automatic'::text, 'manual'::text])));
