package asset

import (
	"crypto/rand"
	"net/http"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/japantime"
)

// newTracedAccountPages is newAccountPages on a database that counts the
// queries that it receives.
func newTracedAccountPages(t *testing.T) (*accountPages, *databasetest.QueryCounter) {
	t.Helper()
	tracer := &databasetest.QueryCounter{}
	db, err := database.OpenTraced(databasetest.StartMigrated(t, rand.Text()), 10*time.Second, tracer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mux := http.NewServeMux()
	NewHandler(db).Routes(mux)
	return &accountPages{db: db, mux: mux}, tracer
}

func parseDay(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// holdingsBetween returns the holdings of each day from from to to, and the
// number of queries that the database received to read them.
func holdingsBetween(t *testing.T, s *Service, tracer *databasetest.QueryCounter, from, to time.Time) ([]HoldingsOnDay, int64) {
	t.Helper()
	before := tracer.Count()
	days, err := s.HoldingsBetween(t.Context(), from, to)
	if err != nil {
		t.Fatalf("HoldingsBetween(%v, %v) error = %v", from, to, err)
	}
	return days, tracer.Count() - before
}

func sameDayHolding(a, b DayHolding) bool {
	return a.AccountID == b.AccountID && a.AccountName == b.AccountName && a.AssetID == b.AssetID &&
		a.AssetName == b.AssetName && a.AssetCode == b.AssetCode && a.Kind == b.Kind &&
		a.Quantity.Equal(b.Quantity) && a.HeldOn.Equal(b.HeldOn)
}

// checkSameAsHoldingsOn checks that days has one entry for each day from from
// to to, and that each entry holds the list that HoldingsOn gives that day.
func checkSameAsHoldingsOn(t *testing.T, s *Service, from, to time.Time, days []HoldingsOnDay) {
	t.Helper()
	i := 0
	for on := from; !on.After(to); on = on.AddDate(0, 0, 1) {
		if i >= len(days) {
			t.Fatalf("HoldingsBetween gave %d days, want a day %s", len(days), on.Format(time.DateOnly))
		}
		got := days[i]
		i++
		if !got.On.Equal(on) {
			t.Fatalf("HoldingsBetween day %d is %v, want %v", i-1, got.On, on)
		}
		want, err := s.HoldingsOn(t.Context(), on)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Holdings) != len(want) {
			t.Errorf("HoldingsBetween on %s = %+v, want %+v", on.Format(time.DateOnly), got.Holdings, want)
			continue
		}
		for j := range want {
			if !sameDayHolding(got.Holdings[j], want[j]) {
				t.Errorf("HoldingsBetween on %s [%d] = %+v, want %+v", on.Format(time.DateOnly), j, got.Holdings[j], want[j])
			}
		}
	}
	if i != len(days) {
		t.Errorf("HoldingsBetween gave %d days, want %d", len(days), i)
	}
}

func TestHoldingsBetween_SameAsHoldingsOnEachDay(t *testing.T) {
	p, tracer := newTracedAccountPages(t)
	bank := p.register(t, "Example Bank", UpdateManual)
	exchange := p.register(t, "Sample Exchange", UpdateAutomatic)
	old := p.register(t, "Old Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01", FieldKind, string(KindStock)))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01", FieldKind, string(KindCrypto)))
	// Before from, on from, between, on to, and after to.
	p.insertHolding(t, bank, fund, "2020-01-05", "1.5")
	p.insertHolding(t, bank, fund, "2020-01-10", "2")
	p.insertHolding(t, bank, fund, "2020-01-15", "2.5")
	p.insertHolding(t, bank, fund, "2020-01-20", "3")
	p.insertHolding(t, bank, fund, "2020-01-25", "9")
	// A second account with the same asset, first held between from and to.
	p.insertHolding(t, exchange, fund, "2020-01-12", "7")
	// A quantity of 0.
	p.insertHolding(t, exchange, coin, "2020-01-01", "0.125")
	p.insertHolding(t, exchange, coin, "2020-01-14", "0")
	// An account that is not in use, with two records before from.
	p.insertHolding(t, old, coin, "2020-01-08", "5")
	p.insertHolding(t, old, coin, "2020-01-09", "6")
	p.insertHolding(t, old, fund, "2020-01-03", "4")
	checkSaved(t, p.act(t, editPath(old)+"/not-in-use"))

	s := NewService(NewStore(p.db))
	from, to := parseDay(t, "2020-01-10"), parseDay(t, "2020-01-20")
	days, count := holdingsBetween(t, s, tracer, from, to)
	if count != 1 {
		t.Errorf("HoldingsBetween sent %d queries, want 1", count)
	}
	checkSameAsHoldingsOn(t, s, from, to, days)
	if len(days) != 11 {
		t.Fatalf("HoldingsBetween gave %d days, want 11", len(days))
	}
	checkHoldingsOn(t, "2020-01-10", days[0].Holdings, []dayHolding{
		{bank, fund, "2", "2020-01-10"},
		{exchange, coin, "0.125", "2020-01-01"},
		{old, fund, "4", "2020-01-03"},
		{old, coin, "6", "2020-01-09"},
	})
	checkHoldingsOn(t, "2020-01-20", days[10].Holdings, []dayHolding{
		{bank, fund, "3", "2020-01-20"},
		{exchange, fund, "7", "2020-01-12"},
		{exchange, coin, "0", "2020-01-14"},
		{old, fund, "4", "2020-01-03"},
		{old, coin, "6", "2020-01-09"},
	})
}

func TestHoldingsBetween_Days(t *testing.T) {
	p, tracer := newTracedAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, account, fund, "2020-01-10", "1.5")
	p.insertHolding(t, account, fund, "2020-06-01", "2")
	p.insertHolding(t, account, fund, "2021-02-01", "3")
	s := NewService(NewStore(p.db))

	t.Run("days with no holding record are empty", func(t *testing.T) {
		from, to := parseDay(t, "2020-01-08"), parseDay(t, "2020-01-11")
		days, _ := holdingsBetween(t, s, tracer, from, to)
		checkSameAsHoldingsOn(t, s, from, to, days)
		if len(days) != 4 || len(days[0].Holdings) != 0 || len(days[1].Holdings) != 0 || len(days[2].Holdings) != 1 {
			t.Errorf("HoldingsBetween(2020-01-08, 2020-01-11) = %+v, want 2 empty days, then 2 days with 1 holding", days)
		}
	})
	t.Run("from equal to to gives one day", func(t *testing.T) {
		on := parseDay(t, "2020-06-01")
		days, count := holdingsBetween(t, s, tracer, on, on)
		if len(days) != 1 || !days[0].On.Equal(on) {
			t.Fatalf("HoldingsBetween(2020-06-01, 2020-06-01) = %+v, want one day", days)
		}
		checkHoldingsOn(t, "2020-06-01", days[0].Holdings, []dayHolding{{account, fund, "2", "2020-06-01"}})
		if count != 1 {
			t.Errorf("HoldingsBetween sent %d queries, want 1", count)
		}
	})
	t.Run("from after to gives no day", func(t *testing.T) {
		days, count := holdingsBetween(t, s, tracer, parseDay(t, "2020-06-02"), parseDay(t, "2020-06-01"))
		if len(days) != 0 {
			t.Errorf("HoldingsBetween(2020-06-02, 2020-06-01) = %+v, want no day", days)
		}
		if count != 0 {
			t.Errorf("HoldingsBetween sent %d queries, want 0", count)
		}
	})
	t.Run("one query for 2 days and for 400 days", func(t *testing.T) {
		for _, tc := range []struct {
			from, to string
			days     int
		}{
			{"2020-05-31", "2020-06-01", 2},
			{"2020-01-01", "2021-02-03", 400},
		} {
			from, to := parseDay(t, tc.from), parseDay(t, tc.to)
			days, count := holdingsBetween(t, s, tracer, from, to)
			if count != 1 {
				t.Errorf("HoldingsBetween(%s, %s) sent %d queries, want 1", tc.from, tc.to, count)
			}
			if len(days) != tc.days {
				t.Errorf("HoldingsBetween(%s, %s) gave %d days, want %d", tc.from, tc.to, len(days), tc.days)
			}
			checkSameAsHoldingsOn(t, s, from, to, days)
		}
	})
	t.Run("days in Japan time", func(t *testing.T) {
		// 15:00 UTC is 00:00 of the next day in Japan.
		from := time.Date(2020, 1, 9, 15, 0, 0, 0, time.UTC)
		to := time.Date(2020, 1, 11, 0, 30, 0, 0, japantime.Zone())
		days, _ := holdingsBetween(t, s, tracer, from, to)
		if len(days) != 2 || !days[0].On.Equal(parseDay(t, "2020-01-10")) || !days[1].On.Equal(parseDay(t, "2020-01-11")) {
			t.Errorf("HoldingsBetween(%v, %v) = %+v, want 2020-01-10 and 2020-01-11", from, to, days)
		}
	})
}

func TestOldestHeldOn(t *testing.T) {
	p, tracer := newTracedAccountPages(t)
	s := NewService(NewStore(p.db))
	oldest := func() (time.Time, bool) {
		t.Helper()
		before := tracer.Count()
		on, ok, err := s.OldestHeldOn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n := tracer.Count() - before; n != 1 {
			t.Errorf("OldestHeldOn sent %d queries, want 1", n)
		}
		return on, ok
	}
	if _, ok := oldest(); ok {
		t.Error("OldestHeldOn on no holding record reports true, want false")
	}

	bank := p.register(t, "Example Bank", UpdateManual)
	old := p.register(t, "Old Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	p.insertHolding(t, bank, fund, "2020-01-10", "1.5")
	p.insertHolding(t, bank, fund, "2020-01-05", "2")
	if on, ok := oldest(); !ok || !on.Equal(parseDay(t, "2020-01-05")) {
		t.Errorf("OldestHeldOn = %v, %v, want 2020-01-05", on, ok)
	}
	// A quantity of 0 in an account that is not in use counts too.
	p.insertHolding(t, old, fund, "2019-12-31", "0")
	checkSaved(t, p.act(t, editPath(old)+"/not-in-use"))
	if on, ok := oldest(); !ok || !on.Equal(parseDay(t, "2019-12-31")) {
		t.Errorf("OldestHeldOn = %v, %v, want 2019-12-31", on, ok)
	}
}
