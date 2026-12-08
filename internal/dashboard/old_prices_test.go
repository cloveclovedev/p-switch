package dashboard

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// insertFixedAsset saves cash in yen, with the price method fixed, and
// returns its id.
func (p *dashboardPage) insertFixedAsset(t *testing.T) int64 {
	t.Helper()
	return p.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, is_estimate)
		VALUES ('Japanese Yen', 'JPY', 'cash', 'fixed', 'JPY', false) RETURNING id`)
}

// insertEstimatedAsset saves a stock with the price method estimate from the
// base asset and returns its id.
func (p *dashboardPage) insertEstimatedAsset(t *testing.T, name, code string, base int64) int64 {
	t.Helper()
	return p.insertID(t, `INSERT INTO asset_definitions
		(name, code, kind, price_method, estimate_base_id, estimate_coefficient,
		estimate_coefficient_changed_on, is_estimate)
		VALUES ($1, $2, 'stock', 'estimate', $3, '0.5', '1999-01-01', true) RETURNING id`, name, code, base)
}

// insertEstimatedPrice saves an automatic estimated price in yen of the asset
// from the base asset.
func (p *dashboardPage) insertEstimatedPrice(t *testing.T, assetID, base int64, pricedOn, value string) {
	t.Helper()
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
		estimate_base_id, estimate_coefficient, recorded_at)
		VALUES ($1, $2, $3, 'JPY', 'automatic', $4, '0.5', now())`, assetID, pricedOn, value, base)
}

// priceWarning is the text of the warning on an asset whose newest saved
// price is on pricedOn.
func priceWarning(name, code, pricedOn string) string {
	return name + "（" + code + "、最も新しい価格 " + pricedOn + "）"
}

// heldAsset saves an asset held today by a new account with a fresh holding
// record, and a price on each of the days before 2000-01-01. It returns the
// id of the asset.
func (p *dashboardPage) heldAsset(t *testing.T, name, code string, pricedDaysBefore ...int) int64 {
	t.Helper()
	account := p.insertAccount(t, "Account of "+name)
	id := p.insertAsset(t, name, code)
	p.insertHolding(t, account, id, daysBefore(0), "1")
	for _, d := range pricedDaysBefore {
		p.insertPrice(t, id, daysBefore(d), "100")
	}
	return id
}

func TestOldPrices_DaysOfSettings(t *testing.T) {
	p := newDashboardPage(t)
	// Only the newest price counts.
	p.heldAsset(t, "Fund 7", "F7", 20, 7)
	p.heldAsset(t, "Fund 8", "F8", 20, 8)
	// Today is 2000-01-01.
	checkWarnings(t, p.showAt(t, 0), priceWarning("Fund 8", "F8", "1999-12-24"))
}

func TestOldPrices_OtherDays(t *testing.T) {
	p := newDashboardPageWith(t, Days{Automatic: 2, Manual: 35, Price: 2, Coefficient: 365})
	p.heldAsset(t, "Fund 2", "F2", 2)
	p.heldAsset(t, "Fund 3", "F3", 3)
	p.heldAsset(t, "Fund 7", "F7", 7)
	checkWarnings(t, p.showAt(t, 0),
		priceWarning("Fund 3", "F3", "1999-12-29"),
		priceWarning("Fund 7", "F7", "1999-12-25"))
}

func TestOldPrices_TodayInJapanTime(t *testing.T) {
	p := newDashboardPage(t)
	p.heldAsset(t, "Example Fund", "EXF", 7)

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC.
		time.Sleep(14*time.Hour + 59*time.Minute)
		checkWarnings(t, p.show(t))

		// 15:00 UTC is 00:00 of 2000-01-02 in Japan, 8 days after the price.
		time.Sleep(time.Minute)
		checkWarnings(t, p.show(t), priceWarning("Example Fund", "EXF", "1999-12-25"))
	})
}

func TestOldPrices_FixedAndWithoutPrice(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	p.insertHolding(t, account, p.insertFixedAsset(t), daysBefore(0), "1000")
	p.heldAsset(t, "Example Fund", "EXF")
	checkWarnings(t, p.showAt(t, 0))
}

func TestOldPrices_OnlyHeldAssets(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	sold := p.insertAsset(t, "Sold Fund", "SOLD")
	p.insertPrice(t, sold, daysBefore(30), "100")
	p.insertHolding(t, account, sold, daysBefore(40), "1")
	p.insertHolding(t, account, sold, daysBefore(0), "0")
	never := p.insertAsset(t, "Never Fund", "NEVER")
	p.insertPrice(t, never, daysBefore(30), "100")
	base := p.insertAsset(t, "Base Fund", "BASE")
	p.insertPrice(t, base, daysBefore(30), "200")
	estimated := p.insertEstimatedAsset(t, "Estimated Fund", "EST", base)
	// The estimated price is fresh, and its base price is old.
	p.insertEstimatedPrice(t, estimated, base, daysBefore(0), "100")
	p.insertHolding(t, account, estimated, daysBefore(0), "3")

	checkWarnings(t, p.showAt(t, 0), priceWarning("Base Fund", "BASE", "1999-12-02"))

	// The estimated asset is no longer held.
	p.insertHolding(t, account, estimated, daysBefore(-1), "0")
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(24 * time.Hour)
		checkWarnings(t, p.show(t))
	})
}

func TestOldPrices_EstimatedPrice(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	base := p.insertAsset(t, "Base Fund", "BASE")
	estimated := p.insertEstimatedAsset(t, "Estimated Fund", "EST", base)
	p.insertEstimatedPrice(t, estimated, base, daysBefore(9), "100")
	p.insertHolding(t, account, estimated, daysBefore(0), "3")
	checkWarnings(t, p.showAt(t, 0), priceWarning("Estimated Fund", "EST", "1999-12-23"))
}

func TestOldPrices_AfterAccounts(t *testing.T) {
	p := newDashboardPage(t)
	old := p.insertAccount(t, "Old Bank")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, old, fund, daysBefore(100), "1")
	p.insertPrice(t, fund, daysBefore(10), "100")
	body := p.showAt(t, 0)
	checkWarnings(t, body,
		warning("Old Bank", "1999-09-23"),
		priceWarning("Example Fund", "EXF", "1999-12-22"))
	if !strings.Contains(body, "<code>EXF</code>") {
		t.Errorf("body = %q, want the code of the asset in a code element", body)
	}
}

func TestOldPrices_OneQueryForAnyNumber(t *testing.T) {
	p := newDashboardPage(t)
	// added returns the statements of a page view minus those of the
	// valuation of today alone.
	added := func() int64 {
		t.Helper()
		before := p.statements.Count()
		if _, err := p.valuations.Today(t.Context()); err != nil {
			t.Fatal(err)
		}
		valuation := p.statements.Count() - before
		before = p.statements.Count()
		p.show(t)
		return p.statements.Count() - before - valuation
	}
	// One statement reads the holding records, one the prices, and one the
	// coefficients.
	if n := added(); n != 3 {
		t.Errorf("the warnings added %d statements for no asset, want 3", n)
	}
	for i := range 4 {
		p.heldAsset(t, fmt.Sprintf("Fund %d", i), fmt.Sprintf("F%d", i), 3650)
	}
	// The real clock also makes the holding records old, so count only the
	// warnings on the prices.
	var n int
	for _, w := range warnings(t, p.show(t)) {
		if strings.Contains(w, "最も新しい価格") {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("warnings on the prices = %d, want 4", n)
	}
	if n := added(); n != 3 {
		t.Errorf("the warnings added %d statements for 4 assets, want 3", n)
	}
}
