-- Made-up sample data for the development environment only. Every name,
-- code, and value is invented.
--
-- The file replaces every row of the tables of p-switch. It holds no BEGIN
-- and no COMMIT: the runner gives one transaction, so that a failure leaves
-- the rows as they were. It runs as the user that owns the tables.
--
-- Today is the date in Asia/Tokyo, or the session setting sample.today when
-- that setting has a value. Every date is today minus an offset, and every
-- recorded_at is the start of the date of its row in Asia/Tokyo. The values
-- come from the offset only, so two loads on different days give the same
-- rows with the dates moved.
--
-- No asset has the price method source or exchange, so the job
-- retrieve-prices calls no source for a sample asset. The prices and the
-- rates are manual, so that a retrieved rate of the same day leaves them.

SELECT set_config('sample.today',
  coalesce(nullif(current_setting('sample.today', true), ''),
           (now() AT TIME ZONE 'Asia/Tokyo')::date::text)::date::text,
  true);

TRUNCATE holding_records, prices, job_runs, asset_definitions, accounts RESTART IDENTITY;

INSERT INTO accounts (name, update_method) VALUES
  ('見本証券A', 'manual'),
  ('見本証券B', 'manual'),
  ('見本銀行', 'manual'),
  ('見本取引所', 'automatic');

INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, is_estimate, price_unit_size) VALUES
  ('見本・全世界株式ファンド', 'SAMPLE-FUND', 'stock', 'manual', 'JPY', false, 10000),
  ('見本・米国株式ETF', 'SAMPLE-STOCK', 'stock', 'manual', 'USD', false, 1),
  ('見本・米国債券ETF', 'SAMPLE-BOND', 'bond', 'manual', 'USD', false, 1),
  ('見本・バランスファンド', 'SAMPLE-MIXED', 'mixed', 'manual', 'JPY', false, 1),
  ('見本・暗号資産', 'SAMPLE-COIN', 'crypto', 'manual', 'JPY', false, 1),
  ('見本・日本円', 'JPY', 'cash', 'fixed', 'JPY', false, 1),
  ('見本・米ドル', 'USD', 'cash', 'fixed', 'USD', false, 1),
  ('見本・価格のない資産', 'SAMPLE-NOPRICE', 'other', 'manual', 'JPY', false, 1);

-- An estimated fund on the bond ETF. Its coefficient changed 380 days ago,
-- more than the 365 days of the warning of an old coefficient.
INSERT INTO asset_definitions (name, code, kind, price_method, estimate_base_id, estimate_coefficient,
  estimate_coefficient_changed_on, is_estimate, price_unit_size)
SELECT '見本・債券ファンド（推定）', 'SAMPLE-BOND-EST', 'bond', 'estimate', id, 0.85,
  current_setting('sample.today')::date - 380, true, 1
FROM asset_definitions WHERE code = 'SAMPLE-BOND';

-- Daily prices and rates for 400 days up to today. k is 0 on the oldest day
-- and 399 today. Each value is a trend plus a triangle wave, in exact
-- numbers. The stock ETF has no price in the last 10 days, more than the 7
-- days of the warning of an old price.
WITH days AS (
  SELECT current_setting('sample.today')::date - (399 - k) AS day, k, abs(k % 60 - 30) AS wave
  FROM generate_series(0, 399) AS k
), p(code, day, value) AS (
  SELECT 'SAMPLE-FUND', day, 18000 + 12 * k + 20 * wave FROM days
  UNION ALL SELECT 'SAMPLE-STOCK', day, 220 + 0.08 * k + 0.30 * wave FROM days
  UNION ALL SELECT 'SAMPLE-BOND', day, 72 + 0.05 * wave FROM days
  UNION ALL SELECT 'SAMPLE-MIXED', day, 15000 + 5 * k + 10 * wave FROM days
  UNION ALL SELECT 'SAMPLE-COIN', day, 9000000 + 9000 * k + 40000 * wave FROM days
)
INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
SELECT a.id, p.day, p.value, a.price_currency, 'manual', p.day::timestamp AT TIME ZONE 'Asia/Tokyo'
FROM p JOIN asset_definitions a ON a.code = p.code
WHERE p.code <> 'SAMPLE-STOCK' OR p.day <= current_setting('sample.today')::date - 10;

-- The rate of USD in yen for the same days.
INSERT INTO prices (target_currency, priced_on, value, currency, record_method, recorded_at)
SELECT 'USD', d.day, 148 + 0.10 * abs(k % 90 - 45), 'JPY', 'manual', d.day::timestamp AT TIME ZONE 'Asia/Tokyo'
FROM (SELECT current_setting('sample.today')::date - (399 - k) AS day, k FROM generate_series(0, 399) AS k) d;

-- Estimated prices, as the job of the estimated prices computes them: the
-- price in yen of one unit of the base asset times the coefficient. The base
-- asset is in USD with the price unit size 1, so the price in yen is its
-- price times the rate. Before the change of the coefficient the coefficient
-- was 0.80.
INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, estimate_base_id,
  estimate_coefficient, recorded_at)
SELECT e.id, b.priced_on, b.value * r.value / base.price_unit_size * c.coefficient, 'JPY', 'automatic',
  base.id, c.coefficient, b.priced_on::timestamp AT TIME ZONE 'Asia/Tokyo'
FROM asset_definitions e
JOIN asset_definitions base ON base.id = e.estimate_base_id
JOIN prices b ON b.asset_definition_id = base.id
JOIN prices r ON r.target_currency = base.price_currency AND r.priced_on = b.priced_on
CROSS JOIN LATERAL (
  SELECT CASE WHEN b.priced_on >= e.estimate_coefficient_changed_on THEN e.estimate_coefficient ELSE 0.80 END
) AS c(coefficient)
WHERE e.code = 'SAMPLE-BOND-EST';

-- Holding records once a month over 13 months: 14 records, 30 days apart,
-- the newest today. Each quantity grows a little each month. k is 0 on the
-- oldest record. The records of an account end at k = last. The bank has no
-- record in the last 2 months, so its newest record is 60 days old, more
-- than the 35 days of the warning of an old holding record.
WITH m AS (
  SELECT current_setting('sample.today')::date - (13 - k) * 30 AS day, k FROM generate_series(0, 13) AS k
), h(account, code, base, step, method, last) AS (VALUES
  ('見本証券A', 'SAMPLE-FUND', 1200000, 30000, 'manual', 13),
  ('見本証券A', 'SAMPLE-STOCK', 40, 2, 'manual', 13),
  ('見本証券A', 'JPY', 300000, 5000, 'manual', 13),
  ('見本証券A', 'SAMPLE-NOPRICE', 10, 0, 'manual', 13),
  ('見本証券B', 'SAMPLE-FUND', 600000, 20000, 'manual', 13),
  ('見本証券B', 'SAMPLE-BOND', 30, 1, 'manual', 13),
  ('見本証券B', 'SAMPLE-BOND-EST', 100, 2, 'manual', 13),
  ('見本証券B', 'SAMPLE-MIXED', 50, 1, 'manual', 13),
  ('見本銀行', 'JPY', 2000000, 40000, 'manual', 11),
  ('見本銀行', 'USD', 3000, 50, 'manual', 11),
  ('見本取引所', 'SAMPLE-COIN', 0.05, 0.002, 'automatic', 13)
)
INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
SELECT ac.id, ad.id, m.day, h.base + h.step * m.k, h.method, m.day::timestamp AT TIME ZONE 'Asia/Tokyo'
FROM h CROSS JOIN m
JOIN accounts ac ON ac.name = h.account
JOIN asset_definitions ad ON ad.code = h.code
WHERE m.k <= h.last;
