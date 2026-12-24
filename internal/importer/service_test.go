package importer

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/price"
	"github.com/mkuri/p-switch/internal/valuation"
)

// newService returns a service on db, with the valuation built as
// cmd/p-switch builds it.
func newService(db *sql.DB) *Service {
	valuations := valuation.NewService(asset.NewService(asset.NewStore(db)), price.NewService(price.NewStore(db)))
	return NewService(db, valuations)
}

// importDB is a migrated PostgreSQL with made-up accounts and asset
// definitions, opened as the database user of web and worker.
type importDB struct {
	db *sql.DB
	// accounts and assets map display names and codes to ids.
	accounts map[string]int64
	assets   map[string]int64
}

func newImportDB(t *testing.T) *importDB {
	t.Helper()
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	d := &importDB{db: db, accounts: map[string]int64{}, assets: map[string]int64{}}
	for _, name := range []string{"Example Bank", "Sample Broker"} {
		d.accounts[name] = d.id(t, `INSERT INTO accounts (name, update_method) VALUES ($1, 'manual') RETURNING id`, name)
	}
	// AAA has the price currency USD, so that a test shows its imported
	// price in yen.
	d.assets["AAA"] = d.id(t, `INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, price_source, is_estimate)
		VALUES ('Example Stock', 'AAA', 'stock', 'source', 'USD', 'yahoo_finance', false) RETURNING id`)
	d.assets["BBB"] = d.id(t, `INSERT INTO asset_definitions (name, code, kind, price_method, is_estimate)
		VALUES ('Example Coin', 'BBB', 'crypto', 'exchange', false) RETURNING id`)
	d.assets["CCC"] = d.id(t, `INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, is_estimate)
		VALUES ('Example Fund', 'CCC', 'mixed', 'manual', 'JPY', false) RETURNING id`)
	d.assets["DDD"] = d.id(t, `INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, is_estimate, price_unit_size)
		VALUES ('Example Index Fund', 'DDD', 'stock', 'manual', 'JPY', false, 10000) RETURNING id`)
	return d
}

func (d *importDB) id(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := d.db.QueryRowContext(t.Context(), query, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (d *importDB) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := d.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (d *importDB) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	if err := d.db.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// rows returns every row of query, each as its columns in text joined by
// "|". NULL is "NULL".
func (d *importDB) rows(t *testing.T, query string) []string {
	t.Helper()
	rows, err := d.db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for rows.Next() {
		values := make([]sql.NullString, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		parts := make([]string, len(values))
		for i, v := range values {
			parts[i] = "NULL"
			if v.Valid {
				parts[i] = v.String
			}
		}
		lines = append(lines, strings.Join(parts, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

const (
	holdingsQuery = `SELECT a.name, d.code, h.held_on::text, h.quantity::text, h.record_method
		FROM holding_records h JOIN accounts a ON a.id = h.account_id JOIN asset_definitions d ON d.id = h.asset_definition_id
		ORDER BY h.held_on, a.name, d.code`
	pricesQuery = `SELECT coalesce(d.code, p.target_currency), p.priced_on::text, p.value::text, p.currency,
		p.record_method, p.source, b.code, p.estimate_coefficient::text
		FROM prices p LEFT JOIN asset_definitions d ON d.id = p.asset_definition_id
		LEFT JOIN asset_definitions b ON b.id = p.estimate_base_id
		ORDER BY p.priced_on, 1`
	// manualQuery reads the automatic and manual rows with their ids and
	// times, which an import never changes.
	manualQuery = `SELECT 'holding', id, quantity::text, record_method, recorded_at::text FROM holding_records WHERE record_method <> 'import'
		UNION ALL SELECT 'price', id, value::text, record_method, recorded_at::text FROM prices WHERE record_method <> 'import'
		ORDER BY 1, 2`
)

// pastRecords are made-up records of the past product: quantities, prices
// in yen with an estimated price and an unmatched code, and rates of the US
// dollar.
func pastRecords(t *testing.T) Records {
	return Records{
		Quantities: []QuantityRecord{
			{Time: utc(2021, 3, 4, 10, 0, 0), Account: "Example Bank", Code: "AAA", Quantity: dec(t, "1.5")},
			{Time: utc(2021, 3, 4, 15, 0, 0), Account: "Example Bank", Code: "BBB", Quantity: dec(t, "0.30000000000000004")},
			{Time: utc(2021, 3, 11, 1, 0, 0), Account: "Sample Broker", Code: "CCC", Quantity: dec(t, "10")},
		},
		Prices: []PriceRecord{
			{Time: utc(2021, 3, 4, 10, 0, 0), Code: "AAA", Price: dec(t, "12345.6789")},
			{Time: utc(2021, 3, 4, 15, 0, 0), Code: "BBB", Price: dec(t, "5000000")},
			{Time: utc(2021, 3, 11, 1, 0, 0), Code: "CCC", Price: dec(t, "1500.25"), BaseAsset: "BBB"},
			{Time: utc(2021, 3, 11, 1, 0, 0), Code: "ZZZ", Price: dec(t, "42")},
		},
		Rates: []Rate{
			{Time: utc(2021, 3, 4, 10, 0, 0), Rate: dec(t, "110.5")},
			{Time: utc(2021, 3, 11, 1, 0, 0), Rate: dec(t, "108.25")},
		},
	}
}

// fundRecords are made-up records of the past product for DDD, the fund with
// the price unit size 10000: a price and an estimated price in yen of one
// unit, with rates of the US dollar.
func fundRecords(t *testing.T) Records {
	return Records{
		Quantities: []QuantityRecord{
			{Time: utc(2021, 3, 4, 10, 0, 0), Account: "Example Bank", Code: "DDD", Quantity: dec(t, "25000")},
		},
		Prices: []PriceRecord{
			{Time: utc(2021, 3, 4, 10, 0, 0), Code: "DDD", Price: dec(t, "1.2345")},
			{Time: utc(2021, 3, 11, 1, 0, 0), Code: "DDD", Price: dec(t, "1.30000000000000004"), BaseAsset: "AAA"},
		},
		Rates: []Rate{
			{Time: utc(2021, 3, 4, 10, 0, 0), Rate: dec(t, "110.5")},
			{Time: utc(2021, 3, 11, 1, 0, 0), Rate: dec(t, "108.25")},
		},
	}
}

func TestImportSavesRecords(t *testing.T) {
	d := newImportDB(t)
	res, err := newService(d.db).Import(t.Context(), pastRecords(t), nil)
	if err != nil {
		t.Fatal(err)
	}

	wantHoldings := []string{
		"Example Bank|AAA|2021-03-04|1.5|import",
		"Example Bank|BBB|2021-03-05|0.30000000000000004|import",
		"Sample Broker|CCC|2021-03-11|10|import",
	}
	if got := d.rows(t, holdingsQuery); !reflect.DeepEqual(got, wantHoldings) {
		t.Errorf("holding records = %q, want %q", got, wantHoldings)
	}
	// The price of AAA stays in yen, though AAA has the price currency USD.
	wantPrices := []string{
		"AAA|2021-03-04|12345.6789|JPY|import|NULL|NULL|NULL",
		"USD|2021-03-04|110.5|JPY|import|NULL|NULL|NULL",
		"BBB|2021-03-05|5000000|JPY|import|NULL|NULL|NULL",
		"CCC|2021-03-11|1500.25|JPY|import|NULL|BBB|NULL",
		"USD|2021-03-11|108.25|JPY|import|NULL|NULL|NULL",
	}
	if got := d.rows(t, pricesQuery); !reflect.DeepEqual(got, wantPrices) {
		t.Errorf("prices = %q, want %q", got, wantPrices)
	}

	if want := d.count(t, `SELECT count(*) FROM holding_records`); res.Holdings != want {
		t.Errorf("Holdings = %d, want %d rows", res.Holdings, want)
	}
	if want := d.count(t, `SELECT count(*) FROM prices WHERE asset_definition_id IS NOT NULL`); res.Prices != want {
		t.Errorf("Prices = %d, want %d rows", res.Prices, want)
	}
	if want := d.count(t, `SELECT count(*) FROM prices WHERE target_currency = 'USD'`); res.Rates != want {
		t.Errorf("Rates = %d, want %d rows", res.Rates, want)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Record.Code != "ZZZ" || res.Skipped[0].Reason != SkipUnmatchedCode {
		t.Errorf("Skipped = %+v, want the price of ZZZ as an unmatched code", res.Skipped)
	}
	if !res.Oldest.Equal(day(2021, 3, 4)) || !res.Newest.Equal(day(2021, 3, 11)) {
		t.Errorf("Oldest, Newest = %s, %s, want 2021-03-04, 2021-03-11", res.Oldest, res.Newest)
	}
}

func TestImportMultipliesPriceByUnitSize(t *testing.T) {
	d := newImportDB(t)
	if _, err := newService(d.db).Import(t.Context(), fundRecords(t), nil); err != nil {
		t.Fatal(err)
	}

	wantPrices := []string{
		"DDD|2021-03-04|12345|JPY|import|NULL|NULL|NULL",
		"USD|2021-03-04|110.5|JPY|import|NULL|NULL|NULL",
		"DDD|2021-03-11|13000.0000000000004|JPY|import|NULL|AAA|NULL",
		"USD|2021-03-11|108.25|JPY|import|NULL|NULL|NULL",
	}
	if got := d.rows(t, pricesQuery); !reflect.DeepEqual(got, wantPrices) {
		t.Errorf("prices = %q, want %q", got, wantPrices)
	}
	wantHoldings := []string{"Example Bank|DDD|2021-03-04|25000|import"}
	if got := d.rows(t, holdingsQuery); !reflect.DeepEqual(got, wantHoldings) {
		t.Errorf("holding records = %q, want %q", got, wantHoldings)
	}

	prices := price.NewService(price.NewStore(d.db))
	for _, past := range fundRecords(t).Prices {
		got, ok, err := prices.PriceInYen(t.Context(), d.assets["DDD"], past.Time)
		if err != nil {
			t.Fatal(err)
		}
		if !ok || !got.Equal(past.Price) {
			t.Errorf("PriceInYen at %s = %s, %t, want the past price %s", past.Time, got, ok, past.Price)
		}
	}
}

func TestImportFailureChangesNothing(t *testing.T) {
	d := newImportDB(t)
	s := newService(d.db)
	if _, err := s.Import(t.Context(), pastRecords(t), nil); err != nil {
		t.Fatal(err)
	}
	holdings, prices := d.rows(t, holdingsQuery), d.rows(t, pricesQuery)

	failing := pastRecords(t)
	// The negative quantity comes after the other rows of the plan.
	failing.Quantities = append(failing.Quantities,
		QuantityRecord{Time: utc(2021, 3, 18, 1, 0, 0), Account: "Sample Broker", Code: "CCC", Quantity: dec(t, "-1")})
	failing.Prices = append(failing.Prices, PriceRecord{Time: utc(2021, 3, 18, 1, 0, 0), Code: "CCC", Price: dec(t, "1600")})
	if _, err := s.Import(t.Context(), failing, nil); err == nil || !strings.Contains(err.Error(), "holding_records_quantity_not_negative") {
		t.Fatalf("Import with a negative quantity: error %v, want the violation of holding_records_quantity_not_negative", err)
	}

	if got := d.rows(t, holdingsQuery); !reflect.DeepEqual(got, holdings) {
		t.Errorf("holding records = %q, want %q", got, holdings)
	}
	if got := d.rows(t, pricesQuery); !reflect.DeepEqual(got, prices) {
		t.Errorf("prices = %q, want %q", got, prices)
	}
}

func TestImportUnmatchedChangesNothing(t *testing.T) {
	d := newImportDB(t)
	s := newService(d.db)
	if _, err := s.Import(t.Context(), pastRecords(t), nil); err != nil {
		t.Fatal(err)
	}
	holdings, prices := d.rows(t, holdingsQuery), d.rows(t, pricesQuery)

	unmatched := pastRecords(t)
	unmatched.Quantities = append(unmatched.Quantities,
		QuantityRecord{Time: utc(2021, 3, 18, 1, 0, 0), Account: "Unknown Bank", Code: "AAA", Quantity: dec(t, "1")})
	_, err := s.Import(t.Context(), unmatched, nil)
	var u *UnmatchedError
	if !errors.As(err, &u) || !reflect.DeepEqual(u.Unmatched.Accounts, []string{"Unknown Bank"}) {
		t.Fatalf("Import with an unknown account: error %v, want an UnmatchedError of Unknown Bank", err)
	}

	if got := d.rows(t, holdingsQuery); !reflect.DeepEqual(got, holdings) {
		t.Errorf("holding records = %q, want %q", got, holdings)
	}
	if got := d.rows(t, pricesQuery); !reflect.DeepEqual(got, prices) {
		t.Errorf("prices = %q, want %q", got, prices)
	}
}

func TestImportTwice(t *testing.T) {
	d := newImportDB(t)
	// A manual holding record, an automatic price, and a manual rate on
	// other keys than the past records.
	d.exec(t, `INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, '2026-01-05', 3, 'manual', now())`, d.accounts["Sample Broker"], d.assets["AAA"])
	d.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, source, recorded_at)
		VALUES ($1, '2026-01-05', 12.5, 'USD', 'automatic', 'yahoo_finance', now())`, d.assets["AAA"])
	d.exec(t, `INSERT INTO prices (target_currency, priced_on, value, currency, record_method, recorded_at)
		VALUES ('USD', '2026-01-05', 150, 'JPY', 'manual', now())`)
	manual := d.rows(t, manualQuery)

	s := newService(d.db)
	first, err := s.Import(t.Context(), pastRecords(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	holdings, prices := d.rows(t, holdingsQuery), d.rows(t, pricesQuery)
	second, err := s.Import(t.Context(), pastRecords(t), nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := d.rows(t, holdingsQuery); !reflect.DeepEqual(got, holdings) {
		t.Errorf("holding records after the second run = %q, want %q", got, holdings)
	}
	if got := d.rows(t, pricesQuery); !reflect.DeepEqual(got, prices) {
		t.Errorf("prices after the second run = %q, want %q", got, prices)
	}
	if !reflect.DeepEqual(second, first) {
		t.Errorf("second result = %+v, want %+v", second, first)
	}
	if got := d.rows(t, manualQuery); !reflect.DeepEqual(got, manual) {
		t.Errorf("automatic and manual rows = %q, want %q", got, manual)
	}
}

func TestImportFundTwice(t *testing.T) {
	d := newImportDB(t)
	// A manual price on the key of a past price, and an automatic price on
	// another key.
	d.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, '2021-03-11', 12900, 'JPY', 'manual', now())`, d.assets["DDD"])
	d.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, source, recorded_at)
		VALUES ($1, '2026-01-05', 15000, 'JPY', 'automatic', 'mufg_fund_api', now())`, d.assets["DDD"])
	manual := d.rows(t, manualQuery)

	s := newService(d.db)
	want := []string{
		"DDD|2021-03-04|12345|JPY|import|NULL|NULL|NULL",
		"USD|2021-03-04|110.5|JPY|import|NULL|NULL|NULL",
		"DDD|2021-03-11|12900|JPY|manual|NULL|NULL|NULL",
		"USD|2021-03-11|108.25|JPY|import|NULL|NULL|NULL",
		"DDD|2026-01-05|15000|JPY|automatic|mufg_fund_api|NULL|NULL",
	}
	for run := 1; run <= 2; run++ {
		if _, err := s.Import(t.Context(), fundRecords(t), nil); err != nil {
			t.Fatal(err)
		}
		if got := d.rows(t, pricesQuery); !reflect.DeepEqual(got, want) {
			t.Errorf("prices after run %d = %q, want %q", run, got, want)
		}
		if got := d.rows(t, manualQuery); !reflect.DeepEqual(got, manual) {
			t.Errorf("automatic and manual rows after run %d = %q, want %q", run, got, manual)
		}
	}
}

func TestImportKeepsExistingRows(t *testing.T) {
	d := newImportDB(t)
	// A manual holding record, a manual price, and an automatic rate on the
	// keys of past records.
	d.exec(t, `INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, '2021-03-04', 7, 'manual', now())`, d.accounts["Example Bank"], d.assets["AAA"])
	d.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, '2021-03-05', 4900000, 'JPY', 'manual', now())`, d.assets["BBB"])
	d.exec(t, `INSERT INTO prices (target_currency, priced_on, value, currency, record_method, source, recorded_at)
		VALUES ('USD', '2021-03-11', 109, 'JPY', 'automatic', 'yahoo_finance', now())`)
	manual := d.rows(t, manualQuery)

	res, err := newService(d.db).Import(t.Context(), pastRecords(t), nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := d.rows(t, manualQuery); !reflect.DeepEqual(got, manual) {
		t.Errorf("automatic and manual rows = %q, want %q", got, manual)
	}
	wantHoldings := []ExistingHolding{{
		Row:    HoldingRow{AccountID: d.accounts["Example Bank"], AssetID: d.assets["AAA"], On: day(2021, 3, 4), Quantity: dec(t, "1.5")},
		Reason: SkipManualRecord,
	}}
	if !reflect.DeepEqual(res.ExistingHoldings, wantHoldings) {
		t.Errorf("ExistingHoldings = %+v, want %+v", res.ExistingHoldings, wantHoldings)
	}
	wantPrices := []ExistingPrice{{
		Row:    PriceRow{AssetID: d.assets["BBB"], On: day(2021, 3, 5), Price: dec(t, "5000000")},
		Reason: SkipManualRecord,
	}}
	if !reflect.DeepEqual(res.ExistingPrices, wantPrices) {
		t.Errorf("ExistingPrices = %+v, want %+v", res.ExistingPrices, wantPrices)
	}
	wantRates := []ExistingRate{{Row: RateRow{On: day(2021, 3, 11), Rate: dec(t, "108.25")}, Reason: SkipAutomaticRecord}}
	if !reflect.DeepEqual(res.ExistingRates, wantRates) {
		t.Errorf("ExistingRates = %+v, want %+v", res.ExistingRates, wantRates)
	}

	if want := d.count(t, `SELECT count(*) FROM holding_records WHERE record_method = 'import'`); res.Holdings != want || want != 2 {
		t.Errorf("Holdings = %d, want %d imported rows, and 2", res.Holdings, want)
	}
	if want := d.count(t, `SELECT count(*) FROM prices WHERE asset_definition_id IS NOT NULL AND record_method = 'import'`); res.Prices != want || want != 2 {
		t.Errorf("Prices = %d, want %d imported rows, and 2", res.Prices, want)
	}
	if want := d.count(t, `SELECT count(*) FROM prices WHERE target_currency = 'USD' AND record_method = 'import'`); res.Rates != want || want != 1 {
		t.Errorf("Rates = %d, want %d imported rows, and 1", res.Rates, want)
	}
}

func TestImportAtTheSameTime(t *testing.T) {
	d := newImportDB(t)
	s := newService(d.db)
	first, err := s.Import(t.Context(), pastRecords(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	holdings, prices := d.rows(t, holdingsQuery), d.rows(t, pricesQuery)

	const runs = 4
	results := make([]Result, runs)
	errs := make([]error, runs)
	var wg sync.WaitGroup
	for i := range runs {
		wg.Go(func() { results[i], errs[i] = s.Import(t.Context(), pastRecords(t), nil) })
	}
	wg.Wait()

	for i := range runs {
		if errs[i] != nil {
			t.Fatalf("run %d: %v", i, errs[i])
		}
		if !reflect.DeepEqual(results[i], first) {
			t.Errorf("run %d: result = %+v, want %+v", i, results[i], first)
		}
	}
	if got := d.rows(t, holdingsQuery); !reflect.DeepEqual(got, holdings) {
		t.Errorf("holding records = %q, want %q", got, holdings)
	}
	if got := d.rows(t, pricesQuery); !reflect.DeepEqual(got, prices) {
		t.Errorf("prices = %q, want %q", got, prices)
	}
}

// tableRows returns every row of each table that the database user can
// read, each row as its text, by the name of the table.
func (d *importDB) tableRows(t *testing.T) map[string][]string {
	t.Helper()
	tables := d.rows(t, `SELECT quote_ident(table_schema) || '.' || quote_ident(table_name)
		FROM information_schema.tables
		WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema')
			AND has_table_privilege(quote_ident(table_schema) || '.' || quote_ident(table_name), 'SELECT')
		ORDER BY 1`)
	if len(tables) == 0 {
		t.Fatal("no table to read")
	}
	rows := make(map[string][]string, len(tables))
	for _, table := range tables {
		rows[table] = d.rows(t, `SELECT r::text FROM `+table+` r ORDER BY 1`)
	}
	return rows
}

func TestCompareTotals(t *testing.T) {
	d := newImportDB(t)
	s := newService(d.db)
	if _, err := s.Import(t.Context(), pastRecords(t), nil); err != nil {
		t.Fatal(err)
	}
	before := d.tableRows(t)

	// On 2021-03-04, Example Bank holds 1.5 AAA at 12345.6789 yen. On
	// 2021-03-05, it also holds 0.30000000000000004 BBB at 5000000 yen.
	// 2021-02-25 is before the oldest holding record.
	totals := []WeeklyTotal{
		{Date: day(2021, 3, 5), Total: dec(t, "1519000")},
		{Date: day(2021, 2, 25), Total: dec(t, "1000")},
		{Date: day(2021, 3, 4), Total: dec(t, "18518.51835")},
	}
	got, err := s.CompareTotals(t.Context(), totals)
	if err != nil {
		t.Fatal(err)
	}

	want := []TotalComparison{
		{Date: day(2021, 2, 25), Past: dec(t, "1000"), Total: dec(t, "0"), Difference: dec(t, "-1000")},
		{Date: day(2021, 3, 4), Past: dec(t, "18518.51835"), Total: dec(t, "18518.51835"), Difference: dec(t, "0")},
		{Date: day(2021, 3, 5), Past: dec(t, "1519000"), Total: dec(t, "1518518.5183500002"), Difference: dec(t, "-481.4816499998")},
	}
	if len(got) != len(want) {
		t.Fatalf("CompareTotals = %+v, want %+v", got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if !g.Date.Equal(w.Date) || !g.Past.Equal(w.Past) || !g.Total.Equal(w.Total) || !g.Difference.Equal(w.Difference) {
			t.Errorf("comparison %d = %+v, want %+v", i, g, w)
		}
	}

	if after := d.tableRows(t); !reflect.DeepEqual(after, before) {
		t.Errorf("rows of each table after the comparison = %q, want %q", after, before)
	}
}

func TestCompareTotalsOfFund(t *testing.T) {
	d := newImportDB(t)
	s := newService(d.db)
	r := fundRecords(t)
	if _, err := s.Import(t.Context(), r, nil); err != nil {
		t.Fatal(err)
	}

	past := r.Quantities[0].Quantity.Mul(r.Prices[0].Price)
	got, err := s.CompareTotals(t.Context(), []WeeklyTotal{{Date: day(2021, 3, 4), Total: past}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Total.Equal(past) || !got[0].Difference.IsZero() {
		t.Errorf("CompareTotals = %+v, want one comparison with the total %s and the difference 0", got, past)
	}
}
