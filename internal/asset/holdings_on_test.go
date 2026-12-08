package asset

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// countingQuerier counts the statements that it sends to q.
type countingQuerier struct {
	q     querier
	count int
}

func (c *countingQuerier) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	c.count++
	return c.q.ExecContext(ctx, query, args...)
}

func (c *countingQuerier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c.count++
	return c.q.QueryContext(ctx, query, args...)
}

func (c *countingQuerier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	c.count++
	return c.q.QueryRowContext(ctx, query, args...)
}

// holdingsOn returns the holdings of every account on the day on, and the
// number of statements that the service sent to read them.
func (p *accountPages) holdingsOn(t *testing.T, on string) ([]DayHolding, int) {
	t.Helper()
	day, err := time.Parse(time.DateOnly, on)
	if err != nil {
		t.Fatal(err)
	}
	c := &countingQuerier{q: p.db}
	holdings, err := NewService(&Store{db: p.db, q: c}).HoldingsOn(t.Context(), day)
	if err != nil {
		t.Fatalf("HoldingsOn(%s) error = %v", on, err)
	}
	return holdings, c.count
}

// dayHolding is the part of a DayHolding that a test compares, with the
// quantity and the date as strings.
type dayHolding struct {
	account, asset int64
	quantity       string
	heldOn         string
}

func checkHoldingsOn(t *testing.T, on string, got []DayHolding, want []dayHolding) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("HoldingsOn(%s) = %+v, want %+v", on, got, want)
	}
	for i, w := range want {
		g := got[i]
		if g.AccountID != w.account || g.AssetID != w.asset ||
			!g.Quantity.Equal(decimal.RequireFromString(w.quantity)) || g.HeldOn.Format(time.DateOnly) != w.heldOn {
			t.Errorf("HoldingsOn(%s)[%d] = %+v, want %+v", on, i, g, w)
		}
	}
}

func TestHoldingsOn_NewestRecordOnOrBeforeDay(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1.5")
	p.insertHolding(t, account, fund, "2020-02-10", "2.25")
	p.insertHolding(t, account, fund, "2020-03-10", "3")

	for _, tc := range []struct {
		on   string
		want []dayHolding
	}{
		{"2020-01-09", nil},
		{"2020-01-10", []dayHolding{{account, fund, "1.5", "2020-01-10"}}},
		{"2020-02-09", []dayHolding{{account, fund, "1.5", "2020-01-10"}}},
		{"2020-02-10", []dayHolding{{account, fund, "2.25", "2020-02-10"}}},
		{"2020-03-09", []dayHolding{{account, fund, "2.25", "2020-02-10"}}},
		{"2020-03-10", []dayHolding{{account, fund, "3", "2020-03-10"}}},
		{"2020-12-31", []dayHolding{{account, fund, "3", "2020-03-10"}}},
	} {
		got, _ := p.holdingsOn(t, tc.on)
		checkHoldingsOn(t, tc.on, got, tc.want)
	}
}

func TestHoldingsOn_EveryAccountAndAsset(t *testing.T) {
	p := newAccountPages(t)
	bank := p.register(t, "Example Bank", UpdateManual)
	exchange := p.register(t, "Sample Exchange", UpdateAutomatic)
	old := p.register(t, "Old Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01", FieldKind, string(KindStock)))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01", FieldKind, string(KindCrypto)))
	unheld := p.registerAsset(t, assetForm(FieldName, "Fund C", FieldCode, "FC01"))
	p.insertHolding(t, exchange, coin, "2020-01-05", "0.125")
	p.insertHolding(t, exchange, fund, "2020-01-06", "7")
	p.insertHolding(t, bank, fund, "2020-01-07", "10")
	p.insertHolding(t, bank, coin, "2020-01-01", "4")
	p.insertHolding(t, bank, coin, "2020-01-08", "0")
	p.insertHolding(t, old, fund, "2020-01-02", "2")
	// A record after the day stays out.
	p.insertHolding(t, old, unheld, "2020-02-01", "9")
	checkSaved(t, p.act(t, editPath(old)+"/not-in-use"))

	got, count := p.holdingsOn(t, "2020-01-31")
	checkHoldingsOn(t, "2020-01-31", got, []dayHolding{
		{bank, fund, "10", "2020-01-07"},
		{bank, coin, "0", "2020-01-08"},
		{exchange, fund, "7", "2020-01-06"},
		{exchange, coin, "0.125", "2020-01-05"},
		{old, fund, "2", "2020-01-02"},
	})
	if count != 1 {
		t.Errorf("HoldingsOn sent %d statements, want 1", count)
	}
	want := DayHolding{AccountID: exchange, AccountName: "Sample Exchange", AssetID: coin, AssetName: "Coin B",
		AssetCode: "CB01", Kind: KindCrypto, Quantity: decimal.RequireFromString("0.125"),
		HeldOn: time.Date(2020, 1, 5, 0, 0, 0, 0, time.UTC)}
	if g := got[3]; g.AccountID != want.AccountID || g.AccountName != want.AccountName || g.AssetID != want.AssetID ||
		g.AssetName != want.AssetName || g.AssetCode != want.AssetCode || g.Kind != want.Kind ||
		!g.Quantity.Equal(want.Quantity) || !g.HeldOn.Equal(want.HeldOn) {
		t.Errorf("HoldingsOn(2020-01-31)[3] = %+v, want %+v", g, want)
	}
}

func TestHoldingsOn_DayInJapanTime(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1.5")
	p.insertHolding(t, account, fund, "2020-01-11", "2")

	service := NewService(NewStore(p.db))
	for _, tc := range []struct {
		on   time.Time
		want string
	}{
		// 14:59 UTC is 23:59 of the same day in Japan.
		{time.Date(2020, 1, 10, 14, 59, 0, 0, time.UTC), "1.5"},
		// 15:00 UTC is 00:00 of the next day in Japan.
		{time.Date(2020, 1, 10, 15, 0, 0, 0, time.UTC), "2"},
		{time.Date(2020, 1, 11, 0, 30, 0, 0, japantime.Zone()), "2"},
		{time.Date(2020, 1, 10, 0, 0, 0, 0, time.UTC), "1.5"},
	} {
		got, err := service.HoldingsOn(t.Context(), tc.on)
		if err != nil {
			t.Fatalf("HoldingsOn(%v) error = %v", tc.on, err)
		}
		if len(got) != 1 || !got[0].Quantity.Equal(decimal.RequireFromString(tc.want)) {
			t.Errorf("HoldingsOn(%v) = %+v, want the quantity %s", tc.on, got, tc.want)
		}
	}
}

func TestHoldingsOn_Empty(t *testing.T) {
	p := newAccountPages(t)
	got, count := p.holdingsOn(t, "2020-01-31")
	if len(got) != 0 {
		t.Errorf("HoldingsOn on an empty database = %+v, want no row", got)
	}
	if count != 1 {
		t.Errorf("HoldingsOn sent %d statements, want 1", count)
	}
}
