package dashboard

import (
	"slices"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/price"
)

// Days holds the days after which a date of the warnings is old: the days of
// the newest holding record of an account for each update method, the days of
// the newest saved price of an asset, and the days of the last change of the
// coefficient of an estimated asset.
type Days struct {
	Automatic   int
	Manual      int
	Price       int
	Coefficient int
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

// OldPrice is a warning on an asset whose newest saved price is old.
type OldPrice struct {
	AssetName string
	AssetCode string
	// PricedOn is the date of the newest saved price of the asset, at
	// midnight in UTC.
	PricedOn time.Time
}

// oldPrices returns a warning for each asset of prices whose newest saved
// price is old on today, in the same order. today and the dates are days in
// Japan time, at midnight in UTC. A date is old when today minus the date is
// more than days. Only an asset that held reports as held today gets a
// warning, or an asset that is the base asset of an estimated asset held
// today.
func oldPrices(today time.Time, days int, prices []price.NewestPrice, held func(id int64) bool) []OldPrice {
	var warnings []OldPrice
	for _, p := range prices {
		if !p.PricedOn.AddDate(0, 0, days).Before(today) {
			continue
		}
		if !held(p.AssetID) && !slices.ContainsFunc(p.EstimatedBy, held) {
			continue
		}
		warnings = append(warnings, OldPrice{AssetName: p.Name, AssetCode: p.Code, PricedOn: p.PricedOn})
	}
	return warnings
}

// OldCoefficient is a warning on an estimated asset whose coefficient is old.
type OldCoefficient struct {
	AssetName string
	AssetCode string
	// ChangedOn is the date of the last change of the coefficient, at
	// midnight in UTC.
	ChangedOn time.Time
}

// oldCoefficients returns a warning for each asset of coefficients whose date
// of the last change of the coefficient is old on today, in the same order.
// today and the dates are days in Japan time, at midnight in UTC. A date is
// old when today minus the date is more than days. Only an asset that held
// reports as held today gets a warning.
func oldCoefficients(today time.Time, days int, coefficients []price.Coefficient, held func(id int64) bool) []OldCoefficient {
	var warnings []OldCoefficient
	for _, c := range coefficients {
		if !c.ChangedOn.AddDate(0, 0, days).Before(today) || !held(c.AssetID) {
			continue
		}
		warnings = append(warnings, OldCoefficient{AssetName: c.Name, AssetCode: c.Code, ChangedOn: c.ChangedOn})
	}
	return warnings
}
