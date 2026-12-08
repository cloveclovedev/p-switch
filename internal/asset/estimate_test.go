package asset

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

const (
	wrongBase         = "推定に使う資産を一覧から選んでください。"
	selfBase          = "推定に使う資産に、その資産自身は選べません。"
	estimatedBase     = "価格の取得方法が推定の資産は、推定に使えません。"
	baseToEstimate    = "この資産はほかの資産の推定に使われているので、推定にできません。"
	emptyCoefficient  = "係数を入力してください。"
	wrongCoefficient  = "係数は半角の数字と小数点で入力してください。"
	notPositive       = "係数は0より大きい数にしてください。"
	baseNotDeleted    = "この資産の定義は、ほかの資産の推定に使われているので削除できません。"
	constraintRefused = "資産の定義の条件を満たさないので、保存できませんでした。"
)

// estimateForm returns a right form for an estimate from base, changed by the
// pairs of field name and value in changes.
func estimateForm(base int64, coefficient string, changes ...string) url.Values {
	form := assetForm(FieldPriceMethod, string(PriceEstimate), FieldCurrency, "",
		FieldBase, strconv.FormatInt(base, 10), FieldCoefficient, coefficient)
	for i := 0; i < len(changes); i += 2 {
		form.Set(changes[i], changes[i+1])
	}
	return form
}

// day returns the date y-m-d as the store reads it.
func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// checkEstimateRow checks the items of the estimate of d.
func checkEstimateRow(t *testing.T, d AssetDefinition, base int64, coefficient string, changedOn time.Time) {
	t.Helper()
	if d.PriceMethod != PriceEstimate || d.BaseID != base || d.Currency != "" || d.Source != "" {
		t.Errorf("row = %+v, want an estimate from %d without currency and source", d, base)
	}
	if want := decimal.RequireFromString(coefficient); !d.Coefficient.Equal(want) {
		t.Errorf("coefficient = %s, want %s", d.Coefficient, want)
	}
	if !d.CoefficientChangedOn.Equal(changedOn) {
		t.Errorf("date of the coefficient = %s, want %s", d.CoefficientChangedOn.Format(time.DateOnly), changedOn.Format(time.DateOnly))
	}
}

func TestAssetPages_Estimate(t *testing.T) {
	p := newAccountPages(t)
	base := p.registerAsset(t, assetForm(FieldName, "Base Stock", FieldCode, "BS01", FieldKind, string(KindStock),
		FieldPriceMethod, string(PriceSource), FieldCurrency, string(CurrencyUSD), FieldSource, string(SourceYahooFinance)))

	t.Run("register", func(t *testing.T) {
		const coefficient = "0.12345678901234567891"
		before := time.Now().In(japantime.Zone())
		id := p.registerAsset(t, estimateForm(base, " "+coefficient+" ", FieldName, "Estimated Fund", FieldCode, "EF01"))
		after := time.Now().In(japantime.Zone())

		got := p.assetRow(t, id)
		changedOn := day(before.Date())
		if !got.CoefficientChangedOn.Equal(changedOn) {
			changedOn = day(after.Date())
		}
		checkEstimateRow(t, got, base, coefficient, changedOn)
		var saved string
		if err := p.db.QueryRowContext(t.Context(),
			`SELECT estimate_coefficient::text FROM asset_definitions WHERE id = $1`, id).Scan(&saved); err != nil {
			t.Fatal(err)
		}
		if saved != coefficient {
			t.Errorf("saved coefficient = %s, want %s", saved, coefficient)
		}
		row := p.assetListRow(t, "Estimated Fund")
		for _, want := range []string{"推定", "Base Stock（<code>BS01</code>）", coefficient} {
			if !strings.Contains(row, want) {
				t.Errorf("row = %q, want %q in it", row, want)
			}
		}

		edit := p.get(t, assetPath(id)+"/edit")
		for _, want := range []string{`value="estimate" checked`, `value="` + strconv.FormatInt(base, 10) + `" selected`, `value="` + coefficient + `"`} {
			if !strings.Contains(edit.Body.String(), want) {
				t.Errorf("edit page = %q, want %q in it", edit.Body, want)
			}
		}
		// The form offers neither the asset itself nor an estimated asset as base.
		if strings.Contains(edit.Body.String(), "Estimated Fund（EF01）") {
			t.Errorf("edit page = %q, want no option for the asset itself", edit.Body)
		}
		if strings.Contains(p.get(t, "/assets/new").Body.String(), "Estimated Fund（EF01）") {
			t.Error("new form offers an estimated asset as base")
		}
	})

	t.Run("wrong base or coefficient", func(t *testing.T) {
		before := p.assetRows(t)
		tests := []struct {
			name    string
			form    url.Values
			message string
		}{
			{"missing base", estimateForm(base, "1", FieldBase, ""), wrongBase},
			{"text as base", estimateForm(base, "1", FieldBase, "abc"), wrongBase},
			{"unknown base", estimateForm(base, "1", FieldBase, "999999"), wrongBase},
			{"missing coefficient", estimateForm(base, ""), emptyCoefficient},
			{"coefficient of only spaces", estimateForm(base, "  "), emptyCoefficient},
			{"coefficient 0", estimateForm(base, "0"), notPositive},
			{"coefficient 0.000", estimateForm(base, "0.000"), notPositive},
			{"negative coefficient", estimateForm(base, "-0.5"), notPositive},
			{"text as coefficient", estimateForm(base, "abc"), wrongCoefficient},
			{"coefficient with exponent", estimateForm(base, "1e3"), wrongCoefficient},
			{"coefficient with comma", estimateForm(base, "1,5"), wrongCoefficient},
			{"full-width digits", estimateForm(base, strings.Repeat("１", 40)), wrongCoefficient},
			{"long coefficient", estimateForm(base, "0."+strings.Repeat("1", MaxCoefficientLength)), "係数は100文字以内にしてください。"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				checkAssetRefused(t, p.postAsset(t, tt.form), tt.message, `value="estimate" checked`)
			})
		}
		checkAssetRefused(t, p.postAsset(t, estimateForm(base, "", FieldBase, "")), wrongBase, emptyCoefficient,
			`id="estimate_base-error"`, `id="estimate_coefficient-error"`)
		if got := p.assetRows(t); !slices.EqualFunc(got, before, sameAsset) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("asset itself or an estimated asset as base", func(t *testing.T) {
		id := p.registerAsset(t, estimateForm(base, "2", FieldName, "First Estimate", FieldCode, "FE01"))
		other := p.registerAsset(t, assetForm(FieldName, "Plain Fund", FieldCode, "PF01"))
		before := p.assetRows(t)

		checkAssetRefused(t, p.postAsset(t, estimateForm(id, "2", FieldName, "Second Estimate", FieldCode, "SE01")), estimatedBase)
		checkAssetRefused(t, p.postAssetTo(t, assetPath(id), estimateForm(id, "2", FieldName, "First Estimate", FieldCode, "FE01")), selfBase)
		checkAssetRefused(t, p.postAssetTo(t, assetPath(other), estimateForm(other, "2", FieldName, "Plain Fund", FieldCode, "PF01")), selfBase)
		checkAssetRefused(t, p.postAssetTo(t, assetPath(other), estimateForm(id, "2", FieldName, "Plain Fund", FieldCode, "PF01")), estimatedBase)
		if got := p.assetRows(t); !slices.EqualFunc(got, before, sameAsset) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("a base cannot become an estimate", func(t *testing.T) {
		other := p.registerAsset(t, assetForm(FieldName, "Other Base", FieldCode, "OB01"))
		before := p.assetRows(t)
		checkAssetRefused(t, p.postAssetTo(t, assetPath(base), estimateForm(other, "3", FieldName, "Base Stock", FieldCode, "BS01")),
			baseToEstimate, `id="price_method-error"`)
		if got := p.assetRows(t); !slices.EqualFunc(got, before, sameAsset) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("delete of a base", func(t *testing.T) {
		target := p.registerAsset(t, assetForm(FieldName, "Deleted Base", FieldCode, "DB01"))
		user := p.registerAsset(t, estimateForm(target, "4", FieldName, "Base User", FieldCode, "BU01"))
		other := p.registerAsset(t, estimateForm(target, "2", FieldName, "Second User", FieldCode, "BU02"))
		before := p.assetRows(t)

		// The confirmation page says why and names the estimates, with no
		// form that deletes.
		page := p.get(t, assetPath(target)+"/delete")
		body := page.Body.String()
		if page.Code != http.StatusOK {
			t.Errorf("GET confirmation = %d, want %d", page.Code, http.StatusOK)
		}
		for _, want := range []string{"<h1>資産の定義を削除できません</h1>", baseNotDeleted, ">Deleted Base<", "Base User（BU01）", "Second User（BU02）",
			`href="/assets">資産の定義の一覧に戻る</a>`} {
			if !strings.Contains(body, want) {
				t.Errorf("confirmation = %q, want %q in it", body, want)
			}
		}
		if strings.Contains(body, "<form") {
			t.Errorf("confirmation = %q, want no form", body)
		}

		rec := p.act(t, assetPath(target)+"/delete")
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), baseNotDeleted) || !strings.Contains(rec.Body.String(), "Deleted Base") {
			t.Errorf("status = %d, body = %q, want %d with the reason and the list", rec.Code, rec.Body, http.StatusConflict)
		}
		if got := p.assetRows(t); !slices.EqualFunc(got, before, sameAsset) {
			t.Errorf("rows = %v, want %v", got, before)
		}

		checkAssetSaved(t, p.postAssetTo(t, assetPath(user), assetForm(FieldName, "Base User", FieldCode, "BU01")))
		if got := p.assetRow(t, user); got.BaseID != 0 || !got.Coefficient.IsZero() || !got.CoefficientChangedOn.IsZero() {
			t.Errorf("row = %+v, want no item of the estimate", got)
		}
		checkAssetSaved(t, p.postAssetTo(t, assetPath(other), assetForm(FieldName, "Second User", FieldCode, "BU02")))
		p.checkConfirmation(t, assetPath(target)+"/delete", "/assets", "資産の定義の一覧に戻る", ">Deleted Base<", "<code>DB01</code>")
		checkAssetSaved(t, p.act(t, assetPath(target)+"/delete"))
		if _, err := NewStore(p.db).GetAsset(t.Context(), target); !errors.Is(err, ErrNotFound) {
			t.Errorf("get the deleted base: error = %v, want %v", err, ErrNotFound)
		}
	})

	t.Run("broken constraint", func(t *testing.T) {
		// The service checks the rules first; the constraint of PostgreSQL
		// refuses a write that skips the checks.
		_, err := NewStore(p.db).CreateAsset(t.Context(), AssetDefinition{
			Name: "Zero Fund", Code: "ZF01", Kind: KindMixed, PriceMethod: PriceEstimate,
			BaseID: base, Coefficient: decimal.Zero, CoefficientChangedOn: day(2000, time.January, 1), PriceUnitSize: 1,
		})
		if !errors.Is(err, errConstraint) {
			t.Fatalf("error = %v, want %v", err, errConstraint)
		}
		errs, err := assetError(err)
		if err != nil || errs[FieldForm] == "" {
			t.Errorf("assetError = %v, %v, want a message for the form", errs, err)
		}
	})

	t.Run("no transaction in a transaction", func(t *testing.T) {
		ran := false
		err := NewStore(p.db).InTx(t.Context(), func(st *Store) error {
			return st.InTx(t.Context(), func(*Store) error {
				ran = true
				return nil
			})
		})
		if !errors.Is(err, errNestedTx) || ran {
			t.Errorf("error = %v, ran = %v, want %v and no run", err, ran, errNestedTx)
		}
	})

	t.Run("date of the coefficient", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// The clock of the bubble starts at 2000-01-01 09:00 in Japan.
			first, second := day(2000, time.January, 1), day(2000, time.January, 2)
			id := p.registerAsset(t, estimateForm(base, "1.5", FieldName, "Dated Fund", FieldCode, "DF01"))
			checkEstimateRow(t, p.assetRow(t, id), base, "1.5", first)

			time.Sleep(24 * time.Hour)
			checkAssetSaved(t, p.postAssetTo(t, assetPath(id), estimateForm(base, "1.50", FieldName, "Renamed Fund", FieldCode, "DF01")))
			checkEstimateRow(t, p.assetRow(t, id), base, "1.5", first)
			checkAssetSaved(t, p.postAssetTo(t, assetPath(id), estimateForm(base, "1.6", FieldName, "Renamed Fund", FieldCode, "DF01")))
			checkEstimateRow(t, p.assetRow(t, id), base, "1.6", second)

			// A change of the method to estimate also sets the date.
			time.Sleep(24 * time.Hour)
			checkAssetSaved(t, p.postAssetTo(t, assetPath(id), assetForm(FieldName, "Renamed Fund", FieldCode, "DF01")))
			checkAssetSaved(t, p.postAssetTo(t, assetPath(id), estimateForm(base, "1.6", FieldName, "Renamed Fund", FieldCode, "DF01")))
			checkEstimateRow(t, p.assetRow(t, id), base, "1.6", day(2000, time.January, 3))
		})
	})
}

// sameAsset compares two asset definitions, with the coefficients by value.
func sameAsset(a, b AssetDefinition) bool {
	ca, cb := a.Coefficient, b.Coefficient
	a.Coefficient, b.Coefficient = decimal.Decimal{}, decimal.Decimal{}
	return a == b && ca.Equal(cb)
}

func TestConflictError(t *testing.T) {
	for _, code := range []string{"40P01", "40001"} {
		err := conflictError(fmt.Errorf("lock the base: %w", &pgconn.PgError{Code: code}))
		if !errors.Is(err, errConflict) {
			t.Errorf("code %s: error = %v, want %v", code, err, errConflict)
		}
		if errs, err := assetError(err); err != nil || errs[FieldForm] == "" {
			t.Errorf("code %s: assetError = %v, %v, want a message for the form", code, errs, err)
		}
	}
	other := &pgconn.PgError{Code: "57014"}
	if err := conflictError(other); errors.Is(err, errConflict) {
		t.Errorf("error = %v, want no %v", err, errConflict)
	}
}
