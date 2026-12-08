package price

import (
	"slices"
	"testing"
	"time"
)

func TestNewestPrices_OneQueryForEveryAsset(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertPrice(t, fund, "2026-01-07", "10000", "JPY")
	p.insertPrice(t, fund, "2026-01-09", "10100", "JPY")
	p.insertPrice(t, fund, "2026-01-08", "10050", "JPY")
	p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	estimated := p.insertAsset(t, "Example Estimated Fund", "EXE", PriceEstimate, fund)
	p.insertEstimatedPrice(t, estimated, fund, "2026-01-10", "5050")
	// An estimated asset without a saved price still names its base asset.
	other := p.insertAsset(t, "Example Other Fund", "EXO", PriceEstimate, fund)
	p.insertAsset(t, "Example Empty Fund", "EXN", PriceManual, 0)
	p.insertRate(t, "USD", "2026-01-11", "150")
	// A price after the day does not count.
	p.insertPrice(t, fund, "2026-01-13", "10200", "JPY")

	c := &countingQuerier{q: p.db}
	got, err := NewService(&Store{db: p.db, q: c}).NewestPrices(t.Context(), day(t, "2026-01-12"))
	if err != nil {
		t.Fatal(err)
	}
	if c.n != 1 {
		t.Errorf("NewestPrices ran %d statements, want 1", c.n)
	}
	// The fixed asset, the asset without a saved price, and the rate are not
	// in the list.
	want := []struct {
		id          int64
		name, code  string
		pricedOn    string
		estimatedBy []int64
	}{
		{fund, "Example Fund", "EXF", "2026-01-09", []int64{estimated, other}},
		{estimated, "Example Estimated Fund", "EXE", "2026-01-10", nil},
	}
	if len(got) != len(want) {
		t.Fatalf("NewestPrices = %+v, want %+v", got, want)
	}
	for i, w := range want {
		g := got[i]
		if g.AssetID != w.id || g.Name != w.name || g.Code != w.code ||
			g.PricedOn.Format(time.DateOnly) != w.pricedOn || g.PricedOn.Location() != time.UTC ||
			!slices.Equal(g.EstimatedBy, w.estimatedBy) {
			t.Errorf("NewestPrices[%d] = %+v, want %+v", i, g, w)
		}
	}
}

func TestNewestPrices_DayInJapanTime(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertPrice(t, fund, "2026-01-09", "10100", "JPY")
	p.insertPrice(t, fund, "2026-01-10", "10200", "JPY")
	svc := NewService(NewStore(p.db))
	for _, tc := range []struct {
		on   time.Time
		want string
	}{
		// 14:00 UTC is 23:00 of the same day in Japan.
		{time.Date(2026, 1, 9, 14, 0, 0, 0, time.UTC), "2026-01-09"},
		// 15:00 UTC is 00:00 of the next day in Japan.
		{time.Date(2026, 1, 9, 15, 0, 0, 0, time.UTC), "2026-01-10"},
	} {
		got, err := svc.NewestPrices(t.Context(), tc.on)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].PricedOn.Format(time.DateOnly) != tc.want {
			t.Errorf("NewestPrices(%v) = %+v, want the date %s", tc.on, got, tc.want)
		}
	}
	// No price on or before the day gives no entry.
	got, err := svc.NewestPrices(t.Context(), day(t, "2026-01-08"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("NewestPrices(2026-01-08) = %+v, want no entry", got)
	}
}
