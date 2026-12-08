package dashboard

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/japantime"
	"github.com/mkuri/p-switch/internal/price"
)

// coefficientWarning is the text of the warning on an estimated asset whose
// coefficient was last changed on changedOn.
func coefficientWarning(name, code, changedOn string) string {
	return name + "（" + code + "、係数を最後に更新した日 " + changedOn + "）"
}

// setChangedOn sets the date of the last change of the coefficient of the
// estimated asset.
func (p *dashboardPage) setChangedOn(t *testing.T, id int64, changedOn string) {
	t.Helper()
	p.exec(t, `UPDATE asset_definitions SET estimate_coefficient_changed_on = $2 WHERE id = $1`, id, changedOn)
}

// heldEstimate saves an estimated asset without a saved price, held today by
// a new account with a fresh holding record, whose coefficient was last
// changed the days before 2000-01-01. It returns the id of the asset.
func (p *dashboardPage) heldEstimate(t *testing.T, base int64, name, code string, changedDaysBefore int) int64 {
	t.Helper()
	account := p.insertAccount(t, "Account of "+name)
	id := p.insertEstimatedAsset(t, name, code, base)
	p.setChangedOn(t, id, daysBefore(changedDaysBefore))
	p.insertHolding(t, account, id, daysBefore(0), "1")
	return id
}

func TestOldCoefficients_DaysOfSettings(t *testing.T) {
	p := newDashboardPage(t)
	// The base asset has no saved price, so no price warning comes.
	base := p.insertAsset(t, "Base Fund", "BASE")
	estimated := p.heldEstimate(t, base, "Estimated Fund", "EST", 365)

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC, 365 days
		// after the change.
		checkWarnings(t, p.show(t))

		// 15:00 UTC is 00:00 of 2000-01-02 in Japan, 366 days after the
		// change.
		time.Sleep(15 * time.Hour)
		checkWarnings(t, p.show(t), coefficientWarning("Estimated Fund", "EST", "1999-01-01"))
	})

	p.setChangedOn(t, estimated, daysBefore(366))
	checkWarnings(t, p.showAt(t, 0), coefficientWarning("Estimated Fund", "EST", "1998-12-31"))
}

func TestOldCoefficients_OtherDays(t *testing.T) {
	p := newDashboardPageWith(t, Days{Automatic: 2, Manual: 35, Price: 7, Coefficient: 30})
	base := p.insertAsset(t, "Base Fund", "BASE")
	p.heldEstimate(t, base, "Fund 30", "F30", 30)
	p.heldEstimate(t, base, "Fund 31", "F31", 31)
	p.heldEstimate(t, base, "Fund 100", "F100", 100)
	checkWarnings(t, p.showAt(t, 0),
		coefficientWarning("Fund 31", "F31", "1999-12-01"),
		coefficientWarning("Fund 100", "F100", "1999-09-23"))
}

func TestOldCoefficients_GoneAfterApply(t *testing.T) {
	p := newDashboardPage(t)
	base := p.insertAsset(t, "Base Fund", "BASE")
	estimated := p.heldEstimate(t, base, "Estimated Fund", "EST", 400)
	// The manual price is fresh, so no price warning comes.
	p.insertPrice(t, estimated, daysBefore(0), "100")
	checkWarnings(t, p.showAt(t, 0), coefficientWarning("Estimated Fund", "EST", "1998-11-27"))

	priceID := p.insertID(t, `SELECT id FROM prices WHERE asset_definition_id = $1`, estimated)
	prices := price.NewService(price.NewStore(p.db))
	synctest.Test(t, func(t *testing.T) {
		_, errs, err := prices.ApplyCoefficient(t.Context(), priceID, "0.6", japantime.Today())
		if err != nil || errs != nil {
			t.Fatalf("ApplyCoefficient = %v, %v", errs, err)
		}
		checkWarnings(t, p.show(t))
	})
}

func TestOldCoefficients_GoneAfterEditOfDefinition(t *testing.T) {
	p := newDashboardPage(t)
	base := p.insertAsset(t, "Base Fund", "BASE")
	estimated := p.heldEstimate(t, base, "Estimated Fund", "EST", 400)
	checkWarnings(t, p.showAt(t, 0), coefficientWarning("Estimated Fund", "EST", "1998-11-27"))

	accounts := asset.NewService(asset.NewStore(p.db))
	synctest.Test(t, func(t *testing.T) {
		errs, err := accounts.EditAsset(t.Context(), estimated, asset.AssetInput{
			Name: "Estimated Fund", Code: "EST", Kind: string(asset.KindStock), PriceMethod: string(asset.PriceEstimate),
			Base: strconv.FormatInt(base, 10), Coefficient: "0.6", UnitSize: "1",
		})
		if err != nil || errs != nil {
			t.Fatalf("EditAsset = %v, %v", errs, err)
		}
		checkWarnings(t, p.show(t))
	})
}

func TestOldCoefficients_OtherPriceMethods(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	p.insertHolding(t, account, p.insertFixedAsset(t), daysBefore(0), "1000")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertPrice(t, fund, daysBefore(0), "100")
	p.insertHolding(t, account, fund, daysBefore(0), "1")
	checkWarnings(t, p.showAt(t, 0))
}

func TestOldCoefficients_OnlyHeldAssets(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	base := p.insertAsset(t, "Base Fund", "BASE")
	sold := p.insertEstimatedAsset(t, "Sold Fund", "SOLD", base)
	p.setChangedOn(t, sold, daysBefore(400))
	p.insertHolding(t, account, sold, daysBefore(10), "1")
	p.insertHolding(t, account, sold, daysBefore(0), "0")
	never := p.insertEstimatedAsset(t, "Never Fund", "NEVER", base)
	p.setChangedOn(t, never, daysBefore(400))
	held := p.insertEstimatedAsset(t, "Held Fund", "HELD", base)
	p.setChangedOn(t, held, daysBefore(400))
	p.insertHolding(t, account, held, daysBefore(0), "2")
	checkWarnings(t, p.showAt(t, 0), coefficientWarning("Held Fund", "HELD", "1998-11-27"))

	// The held asset is no longer held.
	p.insertHolding(t, account, held, daysBefore(-1), "0")
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(24 * time.Hour)
		checkWarnings(t, p.show(t))
	})
}

func TestOldCoefficients_AfterPrices(t *testing.T) {
	p := newDashboardPage(t)
	base := p.insertAsset(t, "Base Fund", "BASE")
	estimated := p.heldEstimate(t, base, "Estimated Fund", "EST", 400)
	p.insertEstimatedPrice(t, estimated, base, daysBefore(10), "100")
	old := p.insertAccount(t, "Old Bank")
	p.insertHolding(t, old, estimated, daysBefore(100), "1")
	body := p.showAt(t, 0)
	checkWarnings(t, body,
		warning("Old Bank", "1999-09-23"),
		priceWarning("Estimated Fund", "EST", "1999-12-22"),
		coefficientWarning("Estimated Fund", "EST", "1998-11-27"))
	if !strings.Contains(body, "<code>EST</code>、係数を最後に更新した日") {
		t.Errorf("body = %q, want the code of the asset in a code element", body)
	}
}

func TestOldCoefficients_OneQueryForAnyNumber(t *testing.T) {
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
	base := p.insertAsset(t, "Base Fund", "BASE")
	for i := range 4 {
		p.heldEstimate(t, base, fmt.Sprintf("Fund %d", i), fmt.Sprintf("F%d", i), 3650)
	}
	// The real clock also makes the holding records old, so count only the
	// warnings on the coefficients.
	var n int
	for _, w := range warnings(t, p.show(t)) {
		if strings.Contains(w, "係数を最後に更新した日") {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("warnings on the coefficients = %d, want 4", n)
	}
	// One statement reads the holding records, one the prices, and one the
	// coefficients.
	if n := added(); n != 3 {
		t.Errorf("the warnings added %d statements for 4 assets, want 3", n)
	}
}
