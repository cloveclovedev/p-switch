package valuation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/price"
)

// countingTracer counts the queries that the database receives.
type countingTracer struct {
	n atomic.Int64
}

func (c *countingTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}

func (c *countingTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// valuationDB is a migrated database, and the number of queries that the
// database received.
type valuationDB struct {
	db         *sql.DB
	statements *countingTracer
}

// newValuationDB starts a migrated database that counts its queries.
func newValuationDB(t *testing.T) *valuationDB {
	t.Helper()
	tracer := &countingTracer{}
	db, err := database.OpenTraced(databasetest.StartMigrated(t, rand.Text()), 10*time.Second, tracer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &valuationDB{db: db, statements: tracer}
}

// exec runs a statement that saves test data.
func (v *valuationDB) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := v.db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// insertID runs a statement that saves test data and returns the id.
func (v *valuationDB) insertID(t *testing.T, query string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := v.db.QueryRowContext(t.Context(), query, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// insertAccount saves an account of manual entry and returns its id.
func (v *valuationDB) insertAccount(t *testing.T, name string, inUse bool) int64 {
	t.Helper()
	return v.insertID(t, `INSERT INTO accounts (name, update_method, in_use)
		VALUES ($1, 'manual', $2) RETURNING id`, name, inUse)
}

// insertAsset saves a stock and returns its id. A stock with the currency
// JPY has the price method manual. A stock with USD has a price source.
func (v *valuationDB) insertAsset(t *testing.T, name, code, currency string) int64 {
	t.Helper()
	method, source := "manual", any(nil)
	if currency != "JPY" {
		method, source = "source", "yahoo_finance"
	}
	return v.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, price_source, is_estimate)
		VALUES ($1, $2, 'stock', $3, $4, $5, false) RETURNING id`, name, code, method, currency, source)
}

// insertHolding saves a holding record of manual entry.
func (v *valuationDB) insertHolding(t *testing.T, account, assetID int64, heldOn, quantity string) {
	t.Helper()
	v.exec(t, `INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, $3, $4, 'manual', now())`, account, assetID, heldOn, quantity)
}

// insertPrice saves a manual price of the asset.
func (v *valuationDB) insertPrice(t *testing.T, assetID int64, pricedOn, value, currency string) {
	t.Helper()
	v.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, $2, $3, $4, 'manual', now())`, assetID, pricedOn, value, currency)
}

// insertRate saves a manual price in yen of one unit of currency.
func (v *valuationDB) insertRate(t *testing.T, currency, pricedOn, value string) {
	t.Helper()
	v.exec(t, `INSERT INTO prices (target_currency, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, $2, $3, 'JPY', 'manual', now())`, currency, pricedOn, value)
}

// on returns the valuation of the date in s, and the number of statements
// that the service sent to read it.
func (v *valuationDB) on(t *testing.T, s string) (Valuation, int64) {
	t.Helper()
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		t.Fatal(err)
	}
	return v.onTime(t, d)
}

// onTime returns the valuation of the day of d, and the number of statements
// that the service sent to read it.
func (v *valuationDB) onTime(t *testing.T, d time.Time) (Valuation, int64) {
	t.Helper()
	svc := NewService(asset.NewService(asset.NewStore(v.db)), price.NewService(price.NewStore(v.db)))
	before := v.statements.n.Load()
	got, err := svc.On(t.Context(), d)
	if err != nil {
		t.Fatalf("On(%v) error = %v", d, err)
	}
	return got, v.statements.n.Load() - before
}

// checkTotal checks the total of the valuation of each date.
func (v *valuationDB) checkTotal(t *testing.T, want map[string]string) {
	t.Helper()
	for on, w := range want {
		got, _ := v.on(t, on)
		if got.Total.String() != w {
			t.Errorf("On(%s).Total = %s, want %s", on, got.Total, w)
		}
	}
}

func TestOn_ValueIncludesRate(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertAsset(t, "Example Fund", "EXF", "JPY")
	stock := v.insertAsset(t, "Example US Stock", "EXUS", "USD")
	v.insertHolding(t, account, fund, "2026-01-05", "12.5")
	v.insertHolding(t, account, stock, "2026-01-06", "3.25")
	v.insertPrice(t, fund, "2026-01-07", "10234.56", "JPY")
	v.insertPrice(t, stock, "2026-01-06", "123.45", "USD")
	v.insertRate(t, "USD", "2026-01-05", "152.3")

	got, _ := v.on(t, "2026-01-08")
	if len(got.Positions) != 2 || len(got.LeftOut) != 0 {
		t.Fatalf("On(2026-01-08) = %+v, want 2 positions", got)
	}
	for i, want := range []struct {
		asset                  int64
		code, quantity, heldOn string
		price, pricedOn, value string
	}{
		// 12.5 × 10234.56
		{fund, "EXF", "12.5", "2026-01-05", "10234.56", "2026-01-07", "127932"},
		// 3.25 × 123.45 × 152.3, computed by hand.
		{stock, "EXUS", "3.25", "2026-01-06", "18801.435", "2026-01-06", "61104.66375"},
	} {
		p := got.Positions[i]
		if p.AccountID != account || p.AccountName != "Example Bank" || p.AssetID != want.asset ||
			p.AssetCode != want.code || p.Kind != asset.KindStock || p.Quantity.String() != want.quantity ||
			p.HeldOn.Format(time.DateOnly) != want.heldOn || p.Price.Value.String() != want.price ||
			p.Price.On.Format(time.DateOnly) != want.pricedOn || p.Price.Estimated || p.Value.String() != want.value {
			t.Errorf("Positions[%d] = %+v, want %+v", i, p, want)
		}
	}
	if got, want := got.Total.String(), "189036.66375"; got != want {
		t.Errorf("Total = %s, want %s", got, want)
	}
	if !got.HasRecord || got.On.Format(time.DateOnly) != "2026-01-08" {
		t.Errorf("HasRecord = %v, On = %v, want true and 2026-01-08", got.HasRecord, got.On)
	}
}

func TestOn_NoPriceOrNoRateIsLeftOut(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertAsset(t, "Example Fund", "EXF", "JPY")
	later := v.insertAsset(t, "Example Later Fund", "EXL", "JPY")
	stock := v.insertAsset(t, "Example US Stock", "EXUS", "USD")
	v.insertHolding(t, account, fund, "2026-01-05", "2")
	v.insertHolding(t, account, later, "2026-01-05", "3")
	v.insertHolding(t, account, stock, "2026-01-05", "4")
	v.insertPrice(t, fund, "2026-01-05", "1000", "JPY")
	// The price of later comes after the day, and USD has no rate.
	v.insertPrice(t, later, "2026-01-07", "500", "JPY")
	v.insertPrice(t, stock, "2026-01-05", "100", "USD")

	got, _ := v.on(t, "2026-01-06")
	if got.Total.String() != "2000" {
		t.Errorf("Total = %s, want 2000", got.Total)
	}
	if len(got.Positions) != 1 || got.Positions[0].AssetID != fund {
		t.Errorf("Positions = %+v, want only the fund", got.Positions)
	}
	if len(got.LeftOut) != 2 || got.LeftOut[0].AssetID != later || got.LeftOut[1].AssetID != stock {
		t.Fatalf("LeftOut = %+v, want the later fund and the stock", got.LeftOut)
	}
	if got.LeftOut[1].Quantity.String() != "4" || !got.LeftOut[1].Value.IsZero() {
		t.Errorf("LeftOut[1] = %+v, want the quantity 4 and no value", got.LeftOut[1])
	}
}

func TestOn_LaterRecordAndPriceChangePastDays(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertAsset(t, "Example Fund", "EXF", "JPY")
	v.insertHolding(t, account, fund, "2026-01-05", "10")
	v.insertPrice(t, fund, "2026-01-05", "100.5", "JPY")
	v.checkTotal(t, map[string]string{"2026-01-06": "1005", "2026-01-07": "1005", "2026-01-08": "1005"})

	// A holding record on a past date changes that date and the later dates.
	v.insertHolding(t, account, fund, "2026-01-07", "15")
	v.checkTotal(t, map[string]string{"2026-01-06": "1005", "2026-01-07": "1507.5", "2026-01-08": "1507.5"})

	// A price added later changes them too.
	v.insertPrice(t, fund, "2026-01-07", "120.25", "JPY")
	v.checkTotal(t, map[string]string{"2026-01-06": "1005", "2026-01-07": "1803.75", "2026-01-08": "1803.75"})
}

func TestOn_ZeroQuantityAndAccountNotInUse(t *testing.T) {
	v := newValuationDB(t)
	used := v.insertAccount(t, "Example Bank", true)
	closed := v.insertAccount(t, "Example Closed Bank", false)
	fund := v.insertAsset(t, "Example Fund", "EXF", "JPY")
	unpriced := v.insertAsset(t, "Example Unpriced Fund", "EXU", "JPY")
	v.insertPrice(t, fund, "2026-01-05", "100", "JPY")
	v.insertHolding(t, used, fund, "2026-01-05", "5")
	v.insertHolding(t, used, fund, "2026-01-07", "0")
	v.insertHolding(t, used, unpriced, "2026-01-05", "0")
	v.insertHolding(t, closed, fund, "2026-01-05", "2")

	got, _ := v.on(t, "2026-01-07")
	if len(got.Positions) != 1 || got.Positions[0].AccountID != closed || len(got.LeftOut) != 0 {
		t.Errorf("On(2026-01-07) = %+v, want only the position of the account not in use", got)
	}
	if got.Total.String() != "200" || !got.HasRecord {
		t.Errorf("Total = %s, HasRecord = %v, want 200 and true", got.Total, got.HasRecord)
	}
	v.checkTotal(t, map[string]string{"2026-01-06": "700"})
}

func TestOn_Empty(t *testing.T) {
	v := newValuationDB(t)
	got, _ := v.on(t, "2026-01-06")
	if got.Total.String() != "0" || len(got.Positions) != 0 || len(got.LeftOut) != 0 || got.HasRecord {
		t.Errorf("On on an empty database = %+v, want the total 0, no position, and no holding record", got)
	}
}

func TestOn_DayInJapanTime(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertAsset(t, "Example Fund", "EXF", "JPY")
	v.insertHolding(t, account, fund, "2026-01-07", "1")
	v.insertPrice(t, fund, "2026-01-07", "100", "JPY")
	v.insertPrice(t, fund, "2026-01-08", "200", "JPY")

	// 2026-01-07 at 20:00 in UTC is 2026-01-08 at 05:00 in Japan time.
	got, _ := v.onTime(t, time.Date(2026, 1, 7, 20, 0, 0, 0, time.UTC))
	if got.Total.String() != "200" || got.On.Format(time.DateOnly) != "2026-01-08" {
		t.Errorf("On(2026-01-07T20:00Z) = %s on %v, want 200 on 2026-01-08", got.Total, got.On)
	}
}

func TestOn_SameQueriesForAnyNumber(t *testing.T) {
	v := newValuationDB(t)
	_, empty := v.on(t, "2026-01-06")
	v.insertRate(t, "USD", "2026-01-05", "150")
	for i := range 4 {
		account := v.insertAccount(t, fmt.Sprintf("Example Bank %d", i), i%2 == 0)
		fund := v.insertAsset(t, fmt.Sprintf("Example Fund %d", i), fmt.Sprintf("EXF%d", i), "JPY")
		stock := v.insertAsset(t, fmt.Sprintf("Example US Stock %d", i), fmt.Sprintf("EXUS%d", i), "USD")
		v.insertPrice(t, fund, "2026-01-05", "1000", "JPY")
		v.insertPrice(t, stock, "2026-01-05", "10", "USD")
		v.insertHolding(t, account, fund, "2026-01-05", "1")
		v.insertHolding(t, account, stock, "2026-01-05", "2")
	}
	got, many := v.on(t, "2026-01-06")
	if len(got.Positions) != 8 {
		t.Errorf("Positions = %d, want 8", len(got.Positions))
	}
	if many != empty {
		t.Errorf("On sent %d statements for 4 accounts and 8 assets, and %d for none, want the same", many, empty)
	}
	// One query of HoldingsOn, and two of PricesInYen.
	if many != 3 {
		t.Errorf("On sent %d statements, want 3", many)
	}
}

func TestToday_ChangesFromEarlierDays(t *testing.T) {
	v := newValuationDB(t)
	account := v.insertAccount(t, "Example Bank", true)
	fund := v.insertAsset(t, "Example Fund", "EXF", "JPY")
	v.insertHolding(t, account, fund, "1999-12-01", "4")
	v.insertHolding(t, account, fund, "1999-12-31", "5")
	v.insertPrice(t, fund, "1999-12-01", "100.25", "JPY")
	v.insertPrice(t, fund, "2000-01-01", "110.5", "JPY")
	svc := NewService(asset.NewService(asset.NewStore(v.db)), price.NewService(price.NewStore(v.db)))

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC, which is
		// 2000-01-01 09:00 in Japan time.
		before := v.statements.n.Load()
		got, err := svc.Today(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		// Today: 5 × 110.5. The day before: 5 × 100.25. A month before: 4 × 100.25.
		if got.On.Format(time.DateOnly) != "2000-01-01" || got.Total.String() != "552.5" {
			t.Errorf("Today = %s on %v, want 552.5 on 2000-01-01", got.Total, got.On)
		}
		for _, c := range []struct {
			name         string
			got          Change
			from, amount string
		}{
			{"FromDayBefore", got.FromDayBefore, "1999-12-31", "51.25"},
			{"FromMonthBefore", got.FromMonthBefore, "1999-12-01", "151.5"},
		} {
			if c.got.From.Format(time.DateOnly) != c.from || c.got.Amount.String() != c.amount || !c.got.Available {
				t.Errorf("%s = %+v, want %s from %s", c.name, c.got, c.amount, c.from)
			}
		}
		// Three days of three queries each.
		if n := v.statements.n.Load() - before; n != 9 {
			t.Errorf("Today sent %d statements, want 9", n)
		}
	})
}
