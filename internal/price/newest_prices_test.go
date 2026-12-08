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

	c := &countingQuerier{q: p.db}
	got, err := NewService(&Store{db: p.db, q: c}).NewestPrices(t.Context())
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
