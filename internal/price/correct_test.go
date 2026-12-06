package price

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// insertMethodPrice saves a price of the asset with the record method and an old
// time of saving with SQL, and returns its id.
func (p *pricePages) insertMethodPrice(t *testing.T, asset int64, pricedOn, value, method string) int64 {
	t.Helper()
	var id int64
	err := p.db.QueryRowContext(t.Context(),
		`INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
		VALUES ($1, $2, $3, 'JPY', $4, '2020-01-01T00:00:00Z') RETURNING id`, asset, pricedOn, value, method).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// priceRow reads the price with id, or reports false when it is gone.
func (p *pricePages) priceRow(t *testing.T, id int64) (savedPrice, bool) {
	t.Helper()
	var (
		s        savedPrice
		asset    sql.NullInt64
		pricedOn time.Time
	)
	err := p.db.QueryRowContext(t.Context(),
		`SELECT asset_definition_id, priced_on, value, currency, record_method, coalesce(source, ''),
		coalesce(estimate_base_id, 0), recorded_at FROM prices WHERE id = $1`, id).
		Scan(&asset, &pricedOn, &s.Value, &s.Currency, &s.Method, &s.Source, &s.Base, &s.RecordedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return savedPrice{}, false
	}
	if err != nil {
		t.Fatalf("read the price %d: %v", id, err)
	}
	s.Asset = asset.Int64
	s.PricedOn = pricedOn.Format(time.DateOnly)
	return s, true
}

// checkPriceRow checks that the price with id still equals want.
func (p *pricePages) checkPriceRow(t *testing.T, id int64, want savedPrice) {
	t.Helper()
	if got, ok := p.priceRow(t, id); !ok || !got.equal(want) {
		t.Errorf("price %d = %v (%v), want %v", id, got, ok, want)
	}
}

// postRaw answers POST path with the raw body and returns the response.
func (p *pricePages) postRaw(path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, req)
	return rec
}

func priceAction(id int64) string {
	return "/prices/" + strconv.FormatInt(id, 10)
}

// priceDeleteForm finds a form that deletes.
var priceDeleteForm = regexp.MustCompile(`<form[^>]*action="[^"]*/delete"`)

func TestPriceCorrection_EditValue(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	id := p.insertMethodPrice(t, asset, "2026-02-02", "100.5", "manual")
	before, _ := p.priceRow(t, id)

	if body := p.show(t, pricesPath(asset)); !strings.Contains(body, `href="`+priceAction(id)+`/edit"`) {
		t.Errorf("list = %q, want the edit link of the price %d", body, id)
	}
	form := p.show(t, priceAction(id)+"/edit")
	for _, want := range []string{`method="post" action="` + priceAction(id) + `"`, `value="100.5"`,
		"Example Fund（<code>EXF</code>）", "2026-02-02", "値（JPY）", `href="` + pricesPath(asset) + `">価格の一覧に戻る</a>`} {
		if !strings.Contains(form, want) {
			t.Errorf("GET edit = %q, want %q in it", form, want)
		}
	}

	checkEntered(t, p.post(priceAction(id), url.Values{FieldValue: {" 123.45678901234567890123 "}}), asset)
	got, ok := p.priceRow(t, id)
	if !ok || got.Value.String() != "123.45678901234567890123" || !got.RecordedAt.After(before.RecordedAt) ||
		got.PricedOn != before.PricedOn || got.Asset != before.Asset || got.Currency != before.Currency || got.Method != "manual" {
		t.Errorf("price = %+v, want the new value, a newer time of saving, and the rest of %+v", got, before)
	}
}

func TestPriceCorrection_WrongValueAndUnknownID(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	id := p.insertMethodPrice(t, asset, "2026-02-02", "100", "manual")
	before, _ := p.priceRow(t, id)

	for _, tc := range []struct{ value, message string }{
		{"abc", wrongValue},
		{"0", notPositive},
		{"-1", notPositive},
		{"", emptyValue},
	} {
		rec := p.post(priceAction(id), url.Values{FieldValue: {tc.value}})
		checkRefused(t, rec, tc.message, `id="value-error"`, `value="`+tc.value+`"`, "Example Fund", "2026-02-02")
		p.checkPriceRow(t, id, before)
	}

	// A rate of a currency is no price of an asset.
	var rate int64
	if err := p.db.QueryRowContext(t.Context(), `INSERT INTO prices (target_currency, priced_on, value, currency,
		record_method, recorded_at) VALUES ('USD', '2026-02-02', 150, 'JPY', 'manual', now()) RETURNING id`).Scan(&rate); err != nil {
		t.Fatal(err)
	}
	// The price pages treat an asset with the price method fixed as unknown.
	fixed := p.insertAsset(t, "Example Yen", "JPY", PriceFixed, 0)
	fixedPrice := p.insertMethodPrice(t, fixed, "2026-02-02", "1", "manual")
	fixedBefore, _ := p.priceRow(t, fixedPrice)
	for _, base := range []string{priceAction(id + 1000), priceAction(rate), priceAction(fixedPrice), "/prices/0", "/prices/x"} {
		for _, path := range []string{base + "/edit", base + "/delete"} {
			if rec := p.get(path); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want %d", path, rec.Code, http.StatusNotFound)
			}
		}
		for _, path := range []string{base, base + "/delete"} {
			if rec := p.post(path, url.Values{FieldValue: {"1"}}); rec.Code != http.StatusNotFound {
				t.Errorf("POST %s = %d, want %d", path, rec.Code, http.StatusNotFound)
			}
		}
	}
	// The price comes first (404), then the body (400).
	for _, tc := range []struct {
		path string
		want int
	}{
		{priceAction(id + 1000), http.StatusNotFound},
		{priceAction(fixedPrice), http.StatusNotFound},
		{priceAction(id), http.StatusBadRequest},
	} {
		if rec := p.postRaw(tc.path, "value=%zz"); rec.Code != tc.want {
			t.Errorf("POST %s with an unreadable body = %d, want %d", tc.path, rec.Code, tc.want)
		}
	}
	p.checkPriceRow(t, id, before)
	p.checkPriceRow(t, fixedPrice, fixedBefore)
	var n int
	if err := p.db.QueryRowContext(t.Context(), `SELECT count(*) FROM prices WHERE id = $1 AND value = 150`, rate).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("rate %d changed, want it to stay", rate)
	}
}

func TestPriceCorrection_Delete(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Fund", "EXF", PriceManual, 0)
	other := p.insertAsset(t, "Example Other Fund", "EXO", PriceManual, 0)
	id := p.insertMethodPrice(t, asset, "2026-02-02", "100.25", "manual")
	keep := p.insertMethodPrice(t, asset, "2026-02-03", "101", "manual")
	keepOther := p.insertMethodPrice(t, other, "2026-02-02", "7", "manual")
	kept, _ := p.priceRow(t, keep)
	keptOther, _ := p.priceRow(t, keepOther)

	body := p.show(t, pricesPath(asset))
	if form := priceDeleteForm.FindString(body); form != "" {
		t.Errorf("list holds %q, want no form that deletes", form)
	}
	if !strings.Contains(body, `href="`+priceAction(id)+`/delete"`) {
		t.Errorf("list = %q, want the delete link of the price %d", body, id)
	}

	path := priceAction(id) + "/delete"
	confirm := p.show(t, path)
	for _, want := range []string{"<h1>価格を削除する</h1>", "Example Fund（<code>EXF</code>）", "2026-02-02", "100.25", "JPY",
		`method="post" action="` + path + `"`, `href="` + pricesPath(asset) + `">価格の一覧に戻る</a>`} {
		if !strings.Contains(confirm, want) {
			t.Errorf("confirmation = %q, want %q in it", confirm, want)
		}
	}
	if n := strings.Count(confirm, "<form"); n != 1 {
		t.Errorf("confirmation holds %d forms, want 1", n)
	}
	if _, ok := p.priceRow(t, id); !ok {
		t.Fatalf("GET delete removed the price %d", id)
	}

	checkEntered(t, p.post(path, nil), asset)
	if _, ok := p.priceRow(t, id); ok {
		t.Errorf("price %d stays after the delete", id)
	}
	p.checkPriceRow(t, keep, kept)
	p.checkPriceRow(t, keepOther, keptOther)
}

func TestPriceCorrection_OtherRecordMethods(t *testing.T) {
	p := newPricePages(t)
	asset := p.insertAsset(t, "Example Fund", "EXF", PriceSource, 0)
	for i, method := range []string{"automatic", "import"} {
		t.Run(method, func(t *testing.T) {
			id := p.insertMethodPrice(t, asset, "2026-02-0"+strconv.Itoa(i+1), "7", method)
			before, _ := p.priceRow(t, id)

			body := p.show(t, pricesPath(asset))
			for _, link := range []string{`href="` + priceAction(id) + `/edit"`, `href="` + priceAction(id) + `/delete"`} {
				if strings.Contains(body, link) {
					t.Errorf("list = %q, want no %s", body, link)
				}
			}
			for _, path := range []string{priceAction(id) + "/edit", priceAction(id) + "/delete"} {
				rec := p.get(path)
				body := rec.Body.String()
				if rec.Code != http.StatusConflict || !strings.Contains(body, notManualMessage) ||
					!strings.Contains(body, "Example Fund（<code>EXF</code>）") || strings.Contains(body, "<form") {
					t.Errorf("GET %s = %d %q, want %d with the price, the reason, and no form", path, rec.Code, body, http.StatusConflict)
				}
			}
			// A wrong value also answers 409.
			for _, value := range []string{"8", "-1"} {
				rec := p.post(priceAction(id), url.Values{FieldValue: {value}})
				if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), notManualMessage) {
					t.Errorf("POST edit %q = %d %q, want %d with the reason", value, rec.Code, rec.Body, http.StatusConflict)
				}
			}
			if rec := p.postRaw(priceAction(id), "value=%zz"); rec.Code != http.StatusConflict {
				t.Errorf("POST edit with an unreadable body = %d, want %d", rec.Code, http.StatusConflict)
			}
			rec := p.post(priceAction(id)+"/delete", nil)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), notManualMessage) {
				t.Errorf("POST delete = %d %q, want %d with the reason", rec.Code, rec.Body, http.StatusConflict)
			}
			p.checkPriceRow(t, id, before)
		})
	}
}
