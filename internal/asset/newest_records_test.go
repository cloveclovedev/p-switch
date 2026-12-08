package asset

import (
	"testing"
	"time"
)

func TestNewestRecords_OneQueryForEveryAccount(t *testing.T) {
	p := newAccountPages(t)
	bank := p.register(t, "Example Bank", UpdateManual)
	exchange := p.register(t, "Sample Exchange", UpdateAutomatic)
	old := p.register(t, "Old Bank", UpdateManual)
	p.register(t, "Empty Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	p.insertHolding(t, bank, fund, "2020-01-07", "10")
	p.insertHolding(t, bank, coin, "2020-01-09", "0")
	p.insertHolding(t, bank, fund, "2020-01-03", "4")
	p.insertHolding(t, exchange, coin, "2020-01-05", "0.125")
	p.insertHolding(t, old, fund, "2019-06-01", "2")
	if _, err := p.db.ExecContext(t.Context(), `UPDATE accounts SET in_use = false WHERE id = $1`, old); err != nil {
		t.Fatal(err)
	}

	c := &countingQuerier{q: p.db}
	got, err := NewService(&Store{db: p.db, q: c}).NewestRecords(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if c.count != 1 {
		t.Errorf("NewestRecords sent %d statements, want 1", c.count)
	}
	// The account without a holding record is not in the list. A quantity of
	// 0 is a holding record.
	want := []struct {
		account Account
		heldOn  string
	}{
		{Account{ID: bank, Name: "Example Bank", UpdateMethod: UpdateManual, InUse: true}, "2020-01-09"},
		{Account{ID: exchange, Name: "Sample Exchange", UpdateMethod: UpdateAutomatic, InUse: true}, "2020-01-05"},
		{Account{ID: old, Name: "Old Bank", UpdateMethod: UpdateManual, InUse: false}, "2019-06-01"},
	}
	if len(got) != len(want) {
		t.Fatalf("NewestRecords = %+v, want %+v", got, want)
	}
	for i, w := range want {
		if got[i].Account != w.account || got[i].HeldOn.Format(time.DateOnly) != w.heldOn || got[i].HeldOn.Location() != time.UTC {
			t.Errorf("NewestRecords[%d] = %+v, want %+v", i, got[i], w)
		}
	}
}
