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

CREATE TABLE asset_definitions (
  id bigint GENERATED ALWAYS AS IDENTITY,
  name text NOT NULL,
  code text NOT NULL,
  kind text NOT NULL,
  price_method text NOT NULL,
  price_currency text,
  price_source text,
  estimate_base_id bigint,
  estimate_coefficient numeric,
  estimate_coefficient_changed_on date,
  -- The two columns below exist only for the foreign key of the base. The
  -- key refers to (id, is_estimate) with is_estimate false, so the base is
  -- never an estimated asset, and a base cannot become one.
  is_estimate boolean NOT NULL,
  estimate_base_is_estimate boolean NOT NULL DEFAULT false,
  -- The number of units that one price covers. A Japanese fund publishes
  -- its NAV for 10,000 units.
  price_unit_size integer NOT NULL DEFAULT 1,
  PRIMARY KEY (id),
  CONSTRAINT asset_definitions_code_key UNIQUE (code),
  CONSTRAINT asset_definitions_id_is_estimate_key UNIQUE (id, is_estimate),
  CONSTRAINT asset_definitions_estimate_base_fkey FOREIGN KEY (estimate_base_id, estimate_base_is_estimate) REFERENCES asset_definitions (id, is_estimate),
  CONSTRAINT asset_definitions_name_not_empty CHECK (name <> ''),
  -- The same list as accounts_name_trimmed.
  CONSTRAINT asset_definitions_name_trimmed CHECK (name = btrim(name, E'\u0009\u000A\u000B\u000C\u000D\u0020\u0085\u00A0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200A\u2028\u2029\u202F\u205F\u3000')),
  CONSTRAINT asset_definitions_code_not_empty CHECK (code <> ''),
  CONSTRAINT asset_definitions_code_normalized CHECK (code = upper(btrim(code, E'\u0009\u000A\u000B\u000C\u000D\u0020\u0085\u00A0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200A\u2028\u2029\u202F\u205F\u3000'))),
  CONSTRAINT asset_definitions_kind_check CHECK (kind IN ('stock', 'bond', 'mixed', 'crypto', 'cash', 'other')),
  CONSTRAINT asset_definitions_price_method_check CHECK (price_method IN ('exchange', 'source', 'estimate', 'fixed', 'manual')),
  CONSTRAINT asset_definitions_price_currency_check CHECK (price_currency IN ('JPY', 'USD')),
  CONSTRAINT asset_definitions_price_source_check CHECK (price_source IN ('yahoo_finance', 'mufg_fund_api')),
  -- Each price method has exactly its items, and no item of another method.
  CONSTRAINT asset_definitions_price_currency_items CHECK ((price_currency IS NOT NULL) = (price_method IN ('source', 'fixed', 'manual'))),
  CONSTRAINT asset_definitions_price_source_items CHECK ((price_source IS NOT NULL) = (price_method = 'source')),
  CONSTRAINT asset_definitions_estimate_items CHECK (CASE WHEN price_method = 'estimate' THEN num_nulls(estimate_base_id, estimate_coefficient, estimate_coefficient_changed_on) = 0 ELSE num_nonnulls(estimate_base_id, estimate_coefficient, estimate_coefficient_changed_on) = 0 END),
  CONSTRAINT asset_definitions_cash_fixed CHECK ((kind = 'cash') = (price_method = 'fixed')),
  CONSTRAINT asset_definitions_cash_code CHECK (kind <> 'cash' OR code = price_currency),
  CONSTRAINT asset_definitions_estimate_coefficient_positive CHECK (estimate_coefficient > 0),
  CONSTRAINT asset_definitions_estimate_base_other CHECK (estimate_base_id <> id),
  CONSTRAINT asset_definitions_is_estimate_check CHECK (is_estimate = (price_method = 'estimate')),
  CONSTRAINT asset_definitions_estimate_base_is_estimate_check CHECK (NOT estimate_base_is_estimate),
  CONSTRAINT asset_definitions_price_unit_size_positive CHECK (price_unit_size >= 1),
  -- A fixed price is one unit of a currency, so it covers one unit.
  CONSTRAINT asset_definitions_price_unit_size_fixed CHECK (price_method <> 'fixed' OR price_unit_size = 1)
);

CREATE TABLE holding_records (
  id bigint GENERATED ALWAYS AS IDENTITY,
  account_id bigint NOT NULL,
  asset_definition_id bigint NOT NULL,
  held_on date NOT NULL,
  quantity numeric NOT NULL,
  record_method text NOT NULL,
  recorded_at timestamptz NOT NULL,
  PRIMARY KEY (id),
  CONSTRAINT holding_records_account_id_asset_definition_id_held_on_key UNIQUE (account_id, asset_definition_id, held_on),
  -- Both keys refuse the delete of a row that has holding records.
  CONSTRAINT holding_records_account_id_fkey FOREIGN KEY (account_id) REFERENCES accounts (id),
  CONSTRAINT holding_records_asset_definition_id_fkey FOREIGN KEY (asset_definition_id) REFERENCES asset_definitions (id),
  CONSTRAINT holding_records_quantity_not_negative CHECK (quantity >= 0),
  -- PostgreSQL orders NaN above Infinity, so the check refuses both.
  CONSTRAINT holding_records_quantity_finite CHECK (quantity < 'Infinity'),
  CONSTRAINT holding_records_record_method_check CHECK (record_method IN ('automatic', 'manual', 'import'))
);

-- One row is the price of one target on one date. The target is an asset
-- definition, or a currency for the rate of that currency.
CREATE TABLE prices (
  id bigint GENERATED ALWAYS AS IDENTITY,
  asset_definition_id bigint,
  target_currency text,
  priced_on date NOT NULL,
  value numeric NOT NULL,
  currency text NOT NULL,
  record_method text NOT NULL,
  source text,
  estimate_base_id bigint,
  estimate_coefficient numeric,
  recorded_at timestamptz NOT NULL,
  PRIMARY KEY (id),
  CONSTRAINT prices_asset_definition_id_priced_on_key UNIQUE (asset_definition_id, priced_on),
  CONSTRAINT prices_target_currency_priced_on_key UNIQUE (target_currency, priced_on),
  -- Both keys refuse the delete of an asset definition that has prices.
  CONSTRAINT prices_asset_definition_id_fkey FOREIGN KEY (asset_definition_id) REFERENCES asset_definitions (id),
  CONSTRAINT prices_estimate_base_id_fkey FOREIGN KEY (estimate_base_id) REFERENCES asset_definitions (id),
  CONSTRAINT prices_target_items CHECK (num_nonnulls(asset_definition_id, target_currency) = 1),
  CONSTRAINT prices_target_currency_check CHECK (target_currency IN ('JPY', 'USD')),
  CONSTRAINT prices_currency_check CHECK (currency IN ('JPY', 'USD')),
  CONSTRAINT prices_target_currency_other CHECK (target_currency <> currency),
  -- A rate of a currency is always in yen, so one date has one rate.
  CONSTRAINT prices_rate_in_yen CHECK (target_currency IS NULL OR currency = 'JPY'),
  CONSTRAINT prices_value_positive CHECK (value > 0),
  -- PostgreSQL orders NaN above Infinity, so the check refuses both.
  CONSTRAINT prices_value_finite CHECK (value < 'Infinity'),
  CONSTRAINT prices_record_method_check CHECK (record_method IN ('automatic', 'manual', 'import')),
  CONSTRAINT prices_source_not_empty CHECK (source <> ''),
  -- The same list as accounts_name_trimmed.
  CONSTRAINT prices_source_trimmed CHECK (source = btrim(source, E'\u0009\u000A\u000B\u000C\u000D\u0020\u0085\u00A0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200A\u2028\u2029\u202F\u205F\u3000')),
  CONSTRAINT prices_source_items CHECK (source IS NULL OR record_method = 'automatic'),
  -- An estimated price has both its base asset and its coefficient. Only an
  -- imported price may have its base asset alone: the past data has no
  -- coefficient.
  CONSTRAINT prices_estimate_items CHECK (((estimate_base_id IS NULL) = (estimate_coefficient IS NULL)) OR (record_method = 'import' AND estimate_coefficient IS NULL)),
  -- Only an automatic or imported price of an asset is an estimated price,
  -- and its base is another asset.
  CONSTRAINT prices_estimate_target CHECK (estimate_base_id IS NULL OR (record_method IN ('automatic', 'import') AND asset_definition_id IS NOT NULL AND estimate_base_id <> asset_definition_id)),
  CONSTRAINT prices_estimate_coefficient_positive CHECK (estimate_coefficient > 0),
  -- The same check as prices_value_finite.
  CONSTRAINT prices_estimate_coefficient_finite CHECK (estimate_coefficient < 'Infinity')
);

-- One row is one finished run of a job. A run in progress has no row.
CREATE TABLE job_runs (
  id bigint GENERATED ALWAYS AS IDENTITY,
  job_name text NOT NULL,
  started_at timestamptz NOT NULL,
  ended_at timestamptz NOT NULL,
  result text NOT NULL,
  failure_reason text,
  failure_reason_external text,
  PRIMARY KEY (id),
  CONSTRAINT job_runs_job_name_not_empty CHECK (job_name <> ''),
  CONSTRAINT job_runs_result_check CHECK (result IN ('success', 'failure')),
  CONSTRAINT job_runs_ended_at_not_before_started_at CHECK (ended_at >= started_at),
  CONSTRAINT job_runs_times_finite CHECK (isfinite(started_at) AND isfinite(ended_at)),
  -- Only a failure has a reason, and the reason is not only white space.
  -- The same list as accounts_name_trimmed.
  CONSTRAINT job_runs_failure_reason_items CHECK ((failure_reason IS NOT NULL) = (result = 'failure')),
  CONSTRAINT job_runs_failure_reason_not_empty CHECK (btrim(failure_reason, E'\u0009\u000A\u000B\u000C\u000D\u0020\u0085\u00A0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200A\u2028\u2029\u202F\u205F\u3000') <> ''),
  -- The reason that may leave the home server. Only a failure has one, but a
  -- failure can have none. The same list as job_runs_failure_reason_not_empty.
  CONSTRAINT job_runs_failure_reason_external_failure_only CHECK (failure_reason_external IS NULL OR result = 'failure'),
  CONSTRAINT job_runs_failure_reason_external_not_empty CHECK (btrim(failure_reason_external, E'\u0009\u000A\u000B\u000C\u000D\u0020\u0085\u00A0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200A\u2028\u2029\u202F\u205F\u3000') <> '')
);

COMMENT ON COLUMN job_runs.failure_reason_external IS 'The reason of a failure that may leave the home server. It holds no amount, quantity, or account number.';

-- For the last run of each job.
CREATE INDEX job_runs_job_name_started_at_idx ON job_runs (job_name, started_at);

-- The database user of web and worker, with the rights on the rows only. Atlas
-- Community drops roles and grants, so `atlas migrate diff` ignores this part,
-- and a hand-written migration holds the same statements. The test of the same
-- schema compares the grants.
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
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO p_switch_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO p_switch_app;
