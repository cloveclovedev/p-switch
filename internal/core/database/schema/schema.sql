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
  -- The list holds the characters of unicode.White_Space of Go, which
  -- strings.TrimSpace removes. A fixed list keeps the check free of the locale.
  CONSTRAINT accounts_name_trimmed CHECK (name = btrim(name, E'\u0009\u000A\u000B\u000C\u000D\u0020\u0085\u00A0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200A\u2028\u2029\u202F\u205F\u3000')),
  CONSTRAINT accounts_update_method_check CHECK (update_method IN ('automatic', 'manual'))
);
