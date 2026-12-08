package price

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// insertUSDAsset saves an asset definition priced in USD with SQL and returns
// its id.
func (p *pricePages) insertUSDAsset(t *testing.T, name, code string) int64 {
	t.Helper()
	id := p.insertAsset(t, name, code, PriceSource, 0)
	p.exec(t, `UPDATE asset_definitions SET price_currency = 'USD' WHERE id = $1`, id)
	return id
}

// definitionCoefficient reads the coefficient and the date of its change of
// the asset definition with id.
func (p *pricePages) definitionCoefficient(t *testing.T, id int64) (decimal.Decimal, string) {
	t.Helper()
	var (
		c         decimal.Decimal
		changedOn time.Time
	)
	if err := p.db.QueryRowContext(t.Context(), `SELECT estimate_coefficient, estimate_coefficient_changed_on
		FROM asset_definitions WHERE id = $1`, id).Scan(&c, &changedOn); err != nil {
		t.Fatal(err)
	}
	return c, changedOn.Format(time.DateOnly)
}

// checkDefinitionCoefficient checks the coefficient and the date of its
// change of the asset definition with id.
func (p *pricePages) checkDefinitionCoefficient(t *testing.T, id int64, coefficient, changedOn string) {
	t.Helper()
	c, on := p.definitionCoefficient(t, id)
	if !c.Equal(dec(coefficient)) || on != changedOn {
		t.Errorf("coefficient of %d = %s changed on %s, want %s changed on %s", id, c, on, coefficient, changedOn)
	}
}

// manualPriceID returns the id of the price of asset on the date pricedOn.
func (p *pricePages) manualPriceID(t *testing.T, asset int64, pricedOn string) int64 {
	t.Helper()
	var id int64
	if err := p.db.QueryRowContext(t.Context(), `SELECT id FROM prices WHERE asset_definition_id = $1 AND priced_on = $2`,
		asset, pricedOn).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// checkEnteredEstimate checks a 303 to the new coefficient from the price of
// asset on the date pricedOn.
func (p *pricePages) checkEnteredEstimate(t *testing.T, rec *httptest.ResponseRecorder, asset int64, pricedOn string) {
	t.Helper()
	if want := coefficientPath(p.manualPriceID(t, asset, pricedOn)); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("status = %d, Location = %q, want %d to %s:\n%s",
			rec.Code, rec.Header().Get("Location"), http.StatusSeeOther, want, rec.Body)
	}
}

// proposal returns the new coefficient from the price with id.
func (p *pricePages) proposal(t *testing.T, id int64) Proposal {
	t.Helper()
	got, err := NewService(NewStore(p.db)).Proposal(t.Context(), id)
	if err != nil {
		t.Fatalf("Proposal(%d) error = %v", id, err)
	}
	return got
}

// checkProposal checks the new coefficient of got and the dates of the price
// of the base asset and of the rate that it used. rateOn is empty for no rate.
func checkProposal(t *testing.T, got Proposal, coefficient, priceOn, rateOn string) {
	t.Helper()
	if !got.OK || !got.New.Equal(dec(coefficient)) {
		t.Errorf("new coefficient = %s (%v), want %s", got.New, got.OK, coefficient)
	}
	if got.BasePrice == nil || got.BasePrice.On.Format(time.DateOnly) != priceOn {
		t.Errorf("price of the base asset = %+v, want the price of %s", got.BasePrice, priceOn)
	}
	switch {
	case rateOn == "" && got.Rate != nil:
		t.Errorf("rate = %+v, want none", got.Rate)
	case rateOn != "" && (got.Rate == nil || got.Rate.On.Format(time.DateOnly) != rateOn):
		t.Errorf("rate = %+v, want the rate of %s", got.Rate, rateOn)
	}
}

// postCoefficient posts the coefficient value to the page of the price with id.
func (p *pricePages) postCoefficient(id int64, value string) *http.Response {
	return p.post(coefficientPath(id), url.Values{FieldCoefficient: {value}}).Result()
}

func TestCoefficient_EntryOfEstimateShowsNewCoefficient(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXIDX", PriceSource, 0)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.insertPrice(t, base, "2026-01-08", "2000", "JPY")
	p.insertPrice(t, base, "2026-01-09", "2500", "JPY")

	p.checkEnteredEstimate(t, p.enter(fund, "2026-01-09", "1000"), fund, "2026-01-09")
	id := p.manualPriceID(t, fund, "2026-01-09")
	body := p.show(t, coefficientPath(id))
	for _, want := range []string{
		"Example Estimated Fund", "Example Index（<code>EXIDX</code>）",
		"2026-01-09　1000 JPY", "2026-01-09　2500 JPY",
		"0.5（2026-01-05に更新）", `<dd class="wrap-anywhere tabular-nums">0.4</dd>`,
		`<input type="hidden" name="coefficient" value="0.4">`,
		`href="` + pricesPath(fund) + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
	p.checkDefinitionCoefficient(t, fund, "0.5", "2026-01-05")

	// The list of the prices links to the page from the manual price.
	if list := p.show(t, pricesPath(fund)); !strings.Contains(list, `href="`+coefficientPath(id)+`"`) {
		t.Errorf("prices = %q, want a link to %s", list, coefficientPath(id))
	}
	manual := p.insertAsset(t, "Example Manual Fund", "EXMAN", PriceManual, 0)
	checkEntered(t, p.enter(manual, "2026-01-09", "1000"), manual)
	if list := p.show(t, pricesPath(manual)); strings.Contains(list, "/coefficient") {
		t.Errorf("prices of a manual asset = %q, want no link to a coefficient", list)
	}
}

func TestCoefficient_USDBaseUsesPriceOfDayBeforeAndRateOfDate(t *testing.T) {
	p := newPricePages(t)
	base := p.insertUSDAsset(t, "Example US Index", "EXUS")
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.insertPrice(t, base, "2026-01-08", "100", "USD")
	p.insertPrice(t, base, "2026-01-09", "110", "USD")
	p.insertRate(t, "USD", "2026-01-08", "150")
	p.insertRate(t, "USD", "2026-01-09", "160")
	id := p.insertMethodPrice(t, fund, "2026-01-09", "4000", "manual")

	// 4000 / (100 × 160)
	checkProposal(t, p.proposal(t, id), "0.25", "2026-01-08", "2026-01-09")
	body := p.show(t, coefficientPath(id))
	for _, want := range []string{"2026-01-08　100 USD", "2026-01-09　160 JPY", "16000 JPY", `value="0.25"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
}

func TestCoefficient_USDBaseAfterHolidayAbroad(t *testing.T) {
	p := newPricePages(t)
	base := p.insertUSDAsset(t, "Example US Index", "EXUS")
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	// 2026-01-08 is a holiday abroad.
	p.insertPrice(t, base, "2026-01-07", "100", "USD")
	p.insertPrice(t, base, "2026-01-09", "110", "USD")
	p.insertRate(t, "USD", "2026-01-09", "160")
	id := p.insertMethodPrice(t, fund, "2026-01-09", "4000", "manual")

	checkProposal(t, p.proposal(t, id), "0.25", "2026-01-07", "2026-01-09")
}

func TestCoefficient_JPYBaseUsesPriceOfDate(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXIDX", PriceSource, 0)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.insertPrice(t, base, "2026-01-08", "2000", "JPY")
	p.insertPrice(t, base, "2026-01-09", "2500", "JPY")
	p.insertPrice(t, base, "2026-01-10", "3000", "JPY")
	id := p.insertMethodPrice(t, fund, "2026-01-09", "1000", "manual")

	checkProposal(t, p.proposal(t, id), "0.4", "2026-01-09", "")
}

func TestCoefficient_DivisionRoundsTo16DecimalPlaces(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXIDX", PriceSource, 0)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.insertPrice(t, base, "2026-01-09", "3", "JPY")
	id := p.insertMethodPrice(t, fund, "2026-01-09", "1", "manual")

	checkProposal(t, p.proposal(t, id), "0.3333333333333333", "2026-01-09", "")
}

func TestCoefficient_DividesBasePriceByUnitSize(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index Fund", "EXIF", PriceSource, 0)
	p.setUnitSize(t, base, 10000)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.insertPrice(t, base, "2026-01-09", "25000", "JPY")
	id := p.insertMethodPrice(t, fund, "2026-01-09", "1000", "manual")

	// 1000 / (25000 / 10000)
	checkProposal(t, p.proposal(t, id), "400", "2026-01-09", "")
	body := p.show(t, coefficientPath(id))
	for _, want := range []string{"2026-01-09　25000 JPY", "2.5 JPY", `value="400"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}

	// The estimate of a later day with the same price of the base asset
	// gives the manual price again.
	if res := p.postCoefficient(id, "400"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d", res.StatusCode, http.StatusSeeOther)
	}
	p.saveEstimates(t)
	p.checkPrices(t, fund, []savedPrice{
		{Asset: fund, PricedOn: "2026-01-09", Value: dec("1000"), Currency: "JPY", Method: "manual"},
		{Asset: fund, PricedOn: todayText(), Value: dec("1000"), Currency: "JPY", Method: "automatic", Base: base},
	})
}

func TestCoefficient_BasePriceThatRoundsToZero(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index Fund", "EXIF", PriceSource, 0)
	p.setUnitSize(t, base, 3)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.insertPrice(t, base, "2026-01-09", "0.00000000000000001", "JPY")
	id := p.insertMethodPrice(t, fund, "2026-01-09", "1000", "manual")

	if got := p.proposal(t, id); got.OK || got.OutOfRange {
		t.Errorf("proposal = %+v, want no new coefficient", got)
	}
	body := p.show(t, coefficientPath(id))
	if strings.Contains(body, "<form") {
		t.Errorf("body = %q, want no form", body)
	}
	for _, want := range []string{"新しい係数を計算できません。", "0に丸められます。"} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
	if strings.Contains(body, "為替がありません。") {
		t.Errorf("body = %q, want no message on the rate", body)
	}

	// The job skips the asset and saves nothing for it.
	p.saveEstimates(t)
	p.checkPrices(t, fund, []savedPrice{
		{Asset: fund, PricedOn: "2026-01-09", Value: dec("1000"), Currency: "JPY", Method: "manual"},
	})
}

func TestCoefficient_ApplyChangesOnlyDefinition(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXIDX", PriceSource, 0)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.insertPrice(t, base, "2026-01-09", "2500", "JPY")
	p.exec(t, `INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method,
		estimate_base_id, estimate_coefficient, recorded_at)
		VALUES ($1, '2026-01-08', '1200', 'JPY', 'automatic', $2, '0.5', now())`, fund, base)
	id := p.insertMethodPrice(t, fund, "2026-01-09", "1000", "manual")

	before := time.Now().In(japantime.Zone())
	res := p.postCoefficient(id, "0.4")
	after := time.Now().In(japantime.Zone())
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != pricesPath(fund) {
		t.Fatalf("status = %d, Location = %q, want %d to %s", res.StatusCode, res.Header.Get("Location"), http.StatusSeeOther, pricesPath(fund))
	}
	c, on := p.definitionCoefficient(t, fund)
	if !c.Equal(dec("0.4")) || (on != before.Format(time.DateOnly) && on != after.Format(time.DateOnly)) {
		t.Errorf("coefficient = %s changed on %s, want 0.4 changed today", c, on)
	}
	var (
		value, coefficient decimal.Decimal
		estimateBase       int64
	)
	if err := p.db.QueryRowContext(t.Context(), `SELECT value, estimate_base_id, estimate_coefficient FROM prices
		WHERE asset_definition_id = $1 AND priced_on = '2026-01-08'`, fund).Scan(&value, &estimateBase, &coefficient); err != nil {
		t.Fatal(err)
	}
	if !value.Equal(dec("1200")) || estimateBase != base || !coefficient.Equal(dec("0.5")) {
		t.Errorf("estimated price = %s from %d with %s, want 1200 from %d with 0.5", value, estimateBase, coefficient, base)
	}
}

func TestCoefficient_ApplyDateIsTodayInJapan(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXIDX", PriceSource, 0)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	id := p.insertMethodPrice(t, fund, "1999-12-31", "1000", "manual")

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC.
		time.Sleep(14*time.Hour + 59*time.Minute)
		if res := p.postCoefficient(id, "0.4"); res.StatusCode != http.StatusSeeOther {
			t.Fatalf("status at 14:59 UTC = %d, want %d", res.StatusCode, http.StatusSeeOther)
		}
		p.checkDefinitionCoefficient(t, fund, "0.4", "2000-01-01")

		time.Sleep(time.Minute)
		if res := p.postCoefficient(id, "0.3"); res.StatusCode != http.StatusSeeOther {
			t.Fatalf("status at 15:00 UTC = %d, want %d", res.StatusCode, http.StatusSeeOther)
		}
		p.checkDefinitionCoefficient(t, fund, "0.3", "2000-01-02")
	})
}

func TestCoefficient_NoPriceInYenAndWrongValue(t *testing.T) {
	p := newPricePages(t)
	yenBase := p.insertAsset(t, "Example Index", "EXIDX", PriceSource, 0)
	usdBase := p.insertUSDAsset(t, "Example US Index", "EXUS")
	noPrice := p.insertAsset(t, "Example Fund Without Price", "EXNP", PriceEstimate, yenBase)
	noRate := p.insertAsset(t, "Example Fund Without Rate", "EXNR", PriceEstimate, usdBase)
	// Only a price after the date of the manual price.
	p.insertPrice(t, yenBase, "2026-01-10", "2500", "JPY")
	p.insertPrice(t, usdBase, "2026-01-08", "100", "USD")

	for _, tc := range []struct {
		name    string
		id      int64
		message string
	}{
		{"no price", p.insertMethodPrice(t, noPrice, "2026-01-09", "1000", "manual"), "推定に使う資産の価格がありません。"},
		{"no rate", p.insertMethodPrice(t, noRate, "2026-01-09", "1000", "manual"), "為替がありません。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := p.show(t, coefficientPath(tc.id))
			if strings.Contains(body, "<form") || strings.Contains(body, "新しい係数を適用する") {
				t.Errorf("body = %q, want no form", body)
			}
			for _, want := range []string{"新しい係数を計算できません。", tc.message, "0.5（2026-01-05に更新）"} {
				if !strings.Contains(body, want) {
					t.Errorf("body = %q, want %q in it", body, want)
				}
			}
		})
	}

	id := p.manualPriceID(t, noPrice, "2026-01-09")
	for _, value := range []string{"0", "abc", "", "-0.4", "1e3"} {
		t.Run("value "+strconv.Quote(value), func(t *testing.T) {
			rec := p.post(coefficientPath(id), url.Values{FieldCoefficient: {value}})
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want %d:\n%s", rec.Code, http.StatusUnprocessableEntity, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), wrongCoefficient) {
				t.Errorf("body = %q, want %q in it", rec.Body, wrongCoefficient)
			}
			p.checkDefinitionCoefficient(t, noPrice, "0.5", "2026-01-05")
		})
	}
}

func TestCoefficient_NotFound(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXIDX", PriceSource, 0)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	manual := p.insertAsset(t, "Example Manual Fund", "EXMAN", PriceManual, 0)

	for _, tc := range []struct {
		name string
		path string
	}{
		{"unknown id", coefficientPath(999999)},
		{"automatic price", coefficientPath(p.insertMethodPrice(t, fund, "2026-01-08", "1000", "automatic"))},
		{"manual price of an asset that is not estimated", coefficientPath(p.insertMethodPrice(t, manual, "2026-01-09", "1000", "manual"))},
		{"id that is not a number", "/prices/abc/coefficient"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := p.get(tc.path); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want %d", tc.path, rec.Code, http.StatusNotFound)
			}
			for _, value := range []string{"0.4", "0"} {
				if rec := p.post(tc.path, url.Values{FieldCoefficient: {value}}); rec.Code != http.StatusNotFound {
					t.Errorf("POST %s with %q = %d, want %d", tc.path, value, rec.Code, http.StatusNotFound)
				}
			}
		})
	}
	p.checkDefinitionCoefficient(t, fund, "0.5", "2026-01-05")
}

func TestCoefficient_FixedBase(t *testing.T) {
	p := newPricePages(t)
	yenBase := p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	dollarBase := p.insertAsset(t, "Example Dollar", "USD", PriceFixed, 0)
	yenFund := p.insertAsset(t, "Example Yen Fund", "EXYF", PriceEstimate, yenBase)
	dollarFund := p.insertAsset(t, "Example Dollar Fund", "EXDF", PriceEstimate, dollarBase)
	p.insertRate(t, "USD", "2026-01-08", "150")
	p.insertRate(t, "USD", "2026-01-09", "160")
	p.insertRate(t, "USD", "2026-01-10", "170")

	t.Run("JPY", func(t *testing.T) {
		id := p.insertMethodPrice(t, yenFund, "2026-01-09", "1000", "manual")
		got := p.proposal(t, id)
		if !got.OK || !got.New.Equal(dec("1000")) || got.Rate != nil || got.BasePrice == nil || !got.BasePrice.On.IsZero() {
			t.Errorf("proposal = %+v, want 1000 from the price 1 without a date and a rate", got)
		}
		body := p.show(t, coefficientPath(id))
		for _, want := range []string{"固定　1 JPY", `<input type="hidden" name="coefficient" value="1000">`} {
			if !strings.Contains(body, want) {
				t.Errorf("body = %q, want %q in it", body, want)
			}
		}
	})

	t.Run("USD with a rate on the date", func(t *testing.T) {
		id := p.insertMethodPrice(t, dollarFund, "2026-01-09", "4000", "manual")
		got := p.proposal(t, id)
		// 4000 / (1 × 160)
		if !got.OK || !got.New.Equal(dec("25")) || got.Rate == nil || got.Rate.On.Format(time.DateOnly) != "2026-01-09" {
			t.Errorf("proposal = %+v, want 25 with the rate of 2026-01-09", got)
		}
		body := p.show(t, coefficientPath(id))
		for _, want := range []string{"固定　1 USD", "2026-01-09　160 JPY", `value="25"`} {
			if !strings.Contains(body, want) {
				t.Errorf("body = %q, want %q in it", body, want)
			}
		}
	})

	t.Run("USD without a rate", func(t *testing.T) {
		id := p.insertMethodPrice(t, dollarFund, "2026-01-07", "4000", "manual")
		body := p.show(t, coefficientPath(id))
		if strings.Contains(body, "<form") {
			t.Errorf("body = %q, want no form", body)
		}
		for _, want := range []string{"固定　1 USD", "為替がありません。"} {
			if !strings.Contains(body, want) {
				t.Errorf("body = %q, want %q in it", body, want)
			}
		}
	})
}

func TestCoefficient_RoundsToZero(t *testing.T) {
	p := newPricePages(t)
	base := p.insertAsset(t, "Example Index", "EXIDX", PriceSource, 0)
	fund := p.insertAsset(t, "Example Estimated Fund", "EXEST", PriceEstimate, base)
	p.insertPrice(t, base, "2026-01-09", "10000000000", "JPY")
	id := p.insertMethodPrice(t, fund, "2026-01-09", "0.00000001", "manual")

	if got := p.proposal(t, id); got.OK || !got.OutOfRange {
		t.Errorf("proposal = %+v, want a new coefficient out of range", got)
	}
	body := p.show(t, coefficientPath(id))
	if strings.Contains(body, "<form") {
		t.Errorf("body = %q, want no form", body)
	}
	if want := "0に丸められるか、100文字より長いので、適用できません。"; !strings.Contains(body, want) {
		t.Errorf("body = %q, want %q in it", body, want)
	}
}
