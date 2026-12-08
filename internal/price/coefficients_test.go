package price

import (
	"testing"
	"time"
)

func TestCoefficients_OneQueryForEveryEstimatedAsset(t *testing.T) {
	p := newPricePages(t)
	fund := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	estimated := p.insertAsset(t, "Example Estimated Fund", "EXE", PriceEstimate, fund)
	p.insertAsset(t, "Example Source Fund", "EXS", PriceSource, 0)
	other := p.insertAsset(t, "Example Other Fund", "EXO", PriceEstimate, fund)
	p.exec(t, `UPDATE asset_definitions SET estimate_coefficient_changed_on = '2025-03-04' WHERE id = $1`, other)

	c := &countingQuerier{q: p.db}
	got, err := NewService(&Store{db: p.db, q: c}).Coefficients(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if c.n != 1 {
		t.Errorf("Coefficients ran %d statements, want 1", c.n)
	}
	// Only the assets with the price method estimate are in the list.
	want := []struct {
		id         int64
		name, code string
		changedOn  string
	}{
		{estimated, "Example Estimated Fund", "EXE", "2026-01-05"},
		{other, "Example Other Fund", "EXO", "2025-03-04"},
	}
	if len(got) != len(want) {
		t.Fatalf("Coefficients = %+v, want %+v", got, want)
	}
	for i, w := range want {
		g := got[i]
		if g.AssetID != w.id || g.Name != w.name || g.Code != w.code ||
			g.ChangedOn.Format(time.DateOnly) != w.changedOn || g.ChangedOn.Location() != time.UTC {
			t.Errorf("Coefficients[%d] = %+v, want %+v", i, g, w)
		}
	}
}
