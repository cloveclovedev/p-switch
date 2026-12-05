package asset

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

// insertMethodRecord saves a holding record with the record method and the
// time of saving with SQL and returns its id.
func (p *accountPages) insertMethodRecord(t *testing.T, account, asset int64, heldOn, quantity, method string) int64 {
	t.Helper()
	var id int64
	err := p.db.QueryRowContext(t.Context(),
		`INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
		VALUES ($1, $2, $3, $4, $5, '2020-01-01T00:00:00Z') RETURNING id`, account, asset, heldOn, quantity, method).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// recordRow reads the holding record with id, or reports false when it is
// gone.
func (p *accountPages) recordRow(t *testing.T, id int64) (savedRecord, bool) {
	t.Helper()
	var (
		r      savedRecord
		heldOn time.Time
	)
	err := p.db.QueryRowContext(t.Context(),
		`SELECT account_id, asset_definition_id, held_on, quantity, record_method, recorded_at
		FROM holding_records WHERE id = $1`, id).
		Scan(&r.Account, &r.Asset, &heldOn, &r.Quantity, &r.Method, &r.RecordedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return savedRecord{}, false
	}
	if err != nil {
		t.Fatalf("read the holding record %d: %v", id, err)
	}
	r.HeldOn = heldOn.Format(time.DateOnly)
	return r, true
}

// recordListRow finds the date, the asset name, and the quantity of one row
// of the holding records of an account.
var recordListRow = regexp.MustCompile(`<td role="cell"[^>]*>(\d{4}-\d{2}-\d{2})</td><td role="cell"[^>]*>([^<]*)<br>.*?</td><td role="cell"[^>]*>([^<]*)</td>`)

// recordList returns the date, the asset name, and the quantity of each row
// of the holding records of the account, which must answer 200.
func (p *accountPages) recordList(t *testing.T, account int64) (rows []string, body string) {
	t.Helper()
	rec := p.get(t, recordsPath(account))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d:\n%s", recordsPath(account), rec.Code, http.StatusOK, rec.Body)
	}
	body = rec.Body.String()
	for _, m := range recordListRow.FindAllStringSubmatch(body, -1) {
		rows = append(rows, m[1]+" "+m[2]+" "+m[3])
	}
	return rows, body
}

// checkToRecords checks a 303 to the holding records of the account.
func checkToRecords(t *testing.T, rec interface {
	Result() *http.Response
}, account int64) {
	t.Helper()
	res := rec.Result()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != recordsPath(account) {
		t.Fatalf("status = %d, Location = %q, want %d to %s",
			res.StatusCode, res.Header.Get("Location"), http.StatusSeeOther, recordsPath(account))
	}
}

func TestRecordPages_ListNewestFirst(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	other := p.register(t, "Other Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	p.insertMethodRecord(t, account, fund, "2020-01-10", "1.5", "manual")
	p.insertMethodRecord(t, account, coin, "2020-03-10", "0.25", "automatic")
	p.insertMethodRecord(t, account, fund, "2020-02-10", "2", "import")
	// A record of another account stays off the list.
	p.insertMethodRecord(t, other, fund, "2020-05-01", "100", "manual")

	want := []string{"2020-03-10 Coin B 0.25", "2020-02-10 Fund A 2", "2020-01-10 Fund A 1.5"}
	check := func(t *testing.T) {
		t.Helper()
		rows, body := p.recordList(t, account)
		if strings.Join(rows, "|") != strings.Join(want, "|") {
			t.Errorf("rows = %q, want %q", rows, want)
		}
		for _, s := range []string{"自動取得", "インポート", "手動入力", "2020-01-01 09:00"} {
			if !strings.Contains(body, s) {
				t.Errorf("list = %q, want %q in it", body, s)
			}
		}
	}
	check(t)

	// An account not in use keeps its list.
	checkSaved(t, p.act(t, "/accounts/"+idText(account)+"/not-in-use"))
	check(t)

	if row := p.listRow(t, "Example Bank"); !strings.Contains(row, `href="`+recordsPath(account)+`"`) {
		t.Errorf("account row = %q, want the link to %s", row, recordsPath(account))
	}
	checkSaved(t, p.act(t, "/accounts/"+idText(account)+"/in-use"))
	if body := p.get(t, holdingsPath(account)).Body.String(); !strings.Contains(body, `href="`+recordsPath(account)+`"`) {
		t.Errorf("holdings = %q, want the link to %s", body, recordsPath(account))
	}
	if rec := p.get(t, recordsPath(999999)); rec.Code != http.StatusNotFound {
		t.Errorf("GET records of an unknown account = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestRecordPages_EditQuantity(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	id := p.insertMethodRecord(t, account, fund, "2020-01-10", "1.5", "manual")
	before, _ := p.recordRow(t, id)

	rows, body := p.recordList(t, account)
	if len(rows) != 1 || !strings.Contains(body, `href="/records/`+idText(id)+`/edit"`) {
		t.Errorf("list = %q, want the edit link of the record %d", body, id)
	}
	form := p.get(t, recordAction(id)+"/edit")
	for _, want := range []string{`method="post" action="` + recordAction(id) + `"`, `value="1.5"`, "Example Bank", "Fund A", "2020-01-10"} {
		if form.Code != http.StatusOK || !strings.Contains(form.Body.String(), want) {
			t.Errorf("GET edit = %d %q, want %q in it", form.Code, form.Body, want)
		}
	}

	checkToRecords(t, p.postAssetTo(t, recordAction(id), url.Values{FieldQuantity: {"7.125"}}), account)
	got, ok := p.recordRow(t, id)
	if !ok || !got.Quantity.Equal(decimal.RequireFromString("7.125")) || !got.RecordedAt.After(before.RecordedAt) ||
		got.HeldOn != before.HeldOn || got.Asset != before.Asset || got.Account != before.Account || got.Method != "manual" {
		t.Errorf("record = %+v, want the quantity 7.125, a newer time of saving, and the rest of %+v", got, before)
	}
}

func TestRecordPages_WrongQuantityAndUnknownID(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	id := p.insertMethodRecord(t, account, fund, "2020-01-10", "1.5", "manual")
	before, _ := p.recordRow(t, id)

	for _, tc := range []struct{ quantity, message string }{
		{"abc", "数量は半角の数字と小数点で入力してください。"},
		{"-1", "数量は0以上の数にしてください。"},
	} {
		rec := p.postAssetTo(t, recordAction(id), url.Values{FieldQuantity: {tc.quantity}})
		checkAssetRefused(t, rec, tc.message, `id="quantity-error"`, `value="`+tc.quantity+`"`)
		if got, _ := p.recordRow(t, id); !got.equal(before) {
			t.Errorf("record = %+v, want %+v", got, before)
		}
	}

	for _, path := range []string{"/records/999999/edit", "/records/999999/delete", "/records/x/edit"} {
		if rec := p.get(t, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, http.StatusNotFound)
		}
	}
	for _, path := range []string{"/records/999999", "/records/999999/delete", "/records/0"} {
		if rec := p.postAssetTo(t, path, url.Values{FieldQuantity: {"1"}}); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want %d", path, rec.Code, http.StatusNotFound)
		}
	}
	if got, _ := p.recordRow(t, id); !got.equal(before) {
		t.Errorf("record = %+v, want %+v", got, before)
	}
}

func TestRecordPages_Delete(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	id := p.insertMethodRecord(t, account, fund, "2020-01-10", "1.5", "manual")
	keep := p.insertMethodRecord(t, account, fund, "2020-02-10", "3", "manual")

	_, body := p.recordList(t, account)
	if form := deleteForm.FindString(body); form != "" {
		t.Errorf("list holds %q, want no form that deletes", form)
	}
	if !strings.Contains(body, `href="/records/`+idText(id)+`/delete"`) {
		t.Errorf("list = %q, want the delete link of the record %d", body, id)
	}
	p.checkConfirmation(t, recordAction(id)+"/delete", recordsPath(account), recordsBackLabel,
		"Example Bank", "Fund A（FA01）", "2020-01-10", "1.5")
	if _, ok := p.recordRow(t, id); !ok {
		t.Fatalf("GET delete removed the record %d", id)
	}

	checkToRecords(t, p.act(t, recordAction(id)+"/delete"), account)
	if _, ok := p.recordRow(t, id); ok {
		t.Errorf("record %d stays after the delete", id)
	}
	if _, ok := p.recordRow(t, keep); !ok {
		t.Errorf("record %d is gone, want it to stay", keep)
	}
}

func TestRecordPages_OtherRecordMethods(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Auto Exchange", UpdateAutomatic)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	for i, method := range []string{"automatic", "import"} {
		t.Run(method, func(t *testing.T) {
			id := p.insertMethodRecord(t, account, fund, "2020-0"+idText(int64(i+1))+"-01", "7", method)
			before, _ := p.recordRow(t, id)

			_, body := p.recordList(t, account)
			for _, link := range []string{`href="/records/` + idText(id) + `/edit"`, `href="/records/` + idText(id) + `/delete"`} {
				if strings.Contains(body, link) {
					t.Errorf("list = %q, want no %s", body, link)
				}
			}
			for _, path := range []string{recordAction(id) + "/edit", recordAction(id) + "/delete"} {
				rec := p.get(t, path)
				body := rec.Body.String()
				if rec.Code != http.StatusConflict || !strings.Contains(body, notManualMessage) ||
					!strings.Contains(body, "Fund A（FA01）") || strings.Contains(body, "<form") {
					t.Errorf("GET %s = %d %q, want %d with the record, the reason, and no form", path, rec.Code, body, http.StatusConflict)
				}
			}
			// A wrong quantity also answers 409.
			for _, quantity := range []string{"8", "-1"} {
				rec := p.postAssetTo(t, recordAction(id), url.Values{FieldQuantity: {quantity}})
				if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), notManualMessage) {
					t.Errorf("POST edit %q = %d %q, want %d with the reason", quantity, rec.Code, rec.Body, http.StatusConflict)
				}
			}
			p.checkConflict(t, recordAction(id)+"/delete", notManualMessage)
			if got, ok := p.recordRow(t, id); !ok || !got.equal(before) {
				t.Errorf("record = %+v, want %+v", got, before)
			}
		})
	}
}

func TestRecordPages_StaleHoldingsPageAfterDelete(t *testing.T) {
	p := newAccountPages(t)
	account := p.register(t, "Example Bank", UpdateManual)
	fund := p.registerAsset(t, assetForm(FieldName, "Fund A", FieldCode, "FA01"))
	coin := p.registerAsset(t, assetForm(FieldName, "Coin B", FieldCode, "CB01"))
	last := p.insertMethodRecord(t, account, fund, "2020-01-10", "5", "manual")
	p.insertMethodRecord(t, account, coin, "2020-01-10", "1", "manual")
	// The holdings page in another tab still lists Fund A after the delete.
	checkToRecords(t, p.act(t, recordAction(last)+"/delete"), account)
	shown := map[int64]string{fund: "5", coin: "1"}

	rec := p.saveShown(t, account, "2020-01-10", shown, map[int64]string{fund: "abc", coin: "2"}, "", "")
	checkAssetRefused(t, rec, "数量は半角の数字と小数点で入力してください。",
		`id="`+QuantityField(fund)+`-error"`, `id="`+QuantityField(fund)+`" name="`+QuantityField(fund)+`" type="text" inputmode="decimal" value="abc"`,
		`value="2"`, "Fund A")
	if got := p.holdings(t, holdingsPath(account)+"?date=2020-01-10"); len(got) != 1 || got["Coin B"] != "1" {
		t.Errorf("holdings = %v, want only Coin B with 1", got)
	}

	// With the asset definition gone too, an unchanged quantity saves the rest.
	checkAssetSaved(t, p.act(t, assetPath(fund)+"/delete"))
	checkEntered(t, p.saveShown(t, account, "2020-01-10", shown, map[int64]string{fund: "5", coin: "2"}, "", ""), account, "2020-01-10")
	p.checkHoldings(t, holdingsPath(account)+"?date=2020-01-10", map[string]string{"Coin B": "2"})

	// A changed quantity of the gone asset shows its error on top of the form.
	rec = p.saveShown(t, account, "2020-01-10", shown, map[int64]string{fund: "6", coin: "2"}, "", "")
	checkAssetRefused(t, rec, `role="alert">`+staleRowMessage)
	if n := len(p.records(t, account)); n != 1 {
		t.Errorf("records = %d, want 1", n)
	}
}
