-- The declarative schema of p-switch, and the source of truth for the
-- migrations. Generate a migration from a change of this file with
-- `atlas migrate diff`.

CREATE TABLE accounts (
  id bigint GENERATED ALWAYS AS IDENTITY,
  name text NOT NULL,
  update_method text NOT NULL,
  in_use boolean NOT NULL DEFAULT true,
  PRIMARY KEY (id),
  CONSTRAINT accounts_name_key UNIQUE (name),
  CONSTRAINT accounts_name_not_empty CHECK (name <> ''),
  CONSTRAINT accounts_name_trimmed CHECK (name = btrim(name)),
  CONSTRAINT accounts_update_method_check CHECK (update_method IN ('automatic', 'manual'))
);
