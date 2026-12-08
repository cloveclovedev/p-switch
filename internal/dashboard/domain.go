package dashboard

import (
	"time"

	"github.com/mkuri/p-switch/internal/asset"
)

// Days holds the days after which the newest holding record of an account is
// old, for each update method.
type Days struct {
	Automatic int
	Manual    int
}

// of returns the days of the update method m. An unknown update method has
// no days, and ok is false.
func (d Days) of(m asset.UpdateMethod) (days int, ok bool) {
	switch m {
	case asset.UpdateAutomatic:
		return d.Automatic, true
	case asset.UpdateManual:
		return d.Manual, true
	}
	return 0, false
}

// OldHoldingRecord is a warning on an account whose newest holding record is
// old.
type OldHoldingRecord struct {
	AccountName string
	// HeldOn is the date of the newest holding record of the account, at
	// midnight in UTC.
	HeldOn time.Time
}

// oldHoldingRecords returns a warning for each account of records that is in
// use and whose newest holding record is old on today, in the same order.
// today and the dates are days in Japan time, at midnight in UTC. A date is
// old when today minus the date is more than the days of the update method
// of the account.
func oldHoldingRecords(today time.Time, days Days, records []asset.NewestRecord) []OldHoldingRecord {
	var warnings []OldHoldingRecord
	for _, r := range records {
		if !r.Account.InUse {
			continue
		}
		d, ok := days.of(r.Account.UpdateMethod)
		if !ok || !r.HeldOn.AddDate(0, 0, d).Before(today) {
			continue
		}
		warnings = append(warnings, OldHoldingRecord{AccountName: r.Account.Name, HeldOn: r.HeldOn})
	}
	return warnings
}
