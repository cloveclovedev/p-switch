package main

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/price"
)

// fakeFundAPI is a fake fund API of Mitsubishi UFJ Asset Management. It
// answers the latest NAV of each code of navs on the day on, as YYYYMMDD, and
// result.status 404 for any other code.
func fakeFundAPI(t *testing.T, navs map[string]string, on string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := strings.TrimPrefix(r.URL.Path, "/fund_information_latest/association_fund_cd/")
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		nav, ok := navs[code]
		if !ok {
			_, _ = w.Write([]byte(`{"result":{"status":404},"errors":{"count":1},"datasets":null}`))
			return
		}
		_, _ = w.Write([]byte(`{"result":{"status":200},"datasets":[{"association_fund_cd":"` + code +
			`","base_date":"` + on + `","nav":` + nav + `}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPriceSources_SaveTheNAVOfTheFundAPI(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	insert := func(code string) int64 {
		t.Helper()
		var id int64
		err := db.QueryRowContext(t.Context(), `INSERT INTO asset_definitions
			(name, code, kind, price_method, price_currency, price_source, is_estimate)
			VALUES ($1, $2, 'stock', 'source', 'JPY', 'mufg_fund_api', false) RETURNING id`,
			"Example "+code, code).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	saved := insert("EXF00001")
	failing := insert("EXF00002")
	// The day before today in Japan time is never after today.
	day := time.Now().In(time.FixedZone("JST", 9*60*60)).AddDate(0, 0, -1)
	api := fakeFundAPI(t, map[string]string{"EXF00001": "12345.678901234567890123"}, day.Format("20060102"))

	err = price.NewService(price.NewStore(db)).RetrievePrices(t.Context(), priceSources(api.URL, ""), rateSource(""))
	if err == nil || !strings.Contains(err.Error(), "EXF00002") || !strings.Contains(err.Error(), "result.status 404") {
		t.Errorf("RetrievePrices = %v, want an error that names EXF00002 and result.status 404", err)
	}

	type row struct{ day, value, currency, method, source string }
	rows := func(asset int64) []row {
		t.Helper()
		r, err := db.QueryContext(t.Context(), `SELECT priced_on::text, value::text, currency,
			record_method, coalesce(source, '') FROM prices WHERE asset_definition_id = $1`, asset)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		var got []row
		for r.Next() {
			var g row
			if err := r.Scan(&g.day, &g.value, &g.currency, &g.method, &g.source); err != nil {
				t.Fatal(err)
			}
			got = append(got, g)
		}
		if err := r.Err(); err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := row{day.Format(time.DateOnly), "12345.678901234567890123", "JPY", "automatic", "mufg_fund_api"}
	if got := rows(saved); len(got) != 1 || got[0] != want {
		t.Errorf("prices of EXF00001 = %v, want [%v]", got, want)
	}
	if got := rows(failing); len(got) != 0 {
		t.Errorf("prices of EXF00002 = %v, want none", got)
	}
}

// fakeChartAPI is a fake chart API of Yahoo Finance. It answers the chart of
// each symbol of closes with one daily bar at 09:00 in Tokyo on the day on,
// in yen, and the status 404 with an error for any other symbol.
func fakeChartAPI(t *testing.T, closes map[string]string, on time.Time) *httptest.Server {
	t.Helper()
	tokyo := time.FixedZone("JST", 9*60*60)
	y, m, d := on.Date()
	bar := time.Date(y, m, d, 9, 0, 0, 0, tokyo).Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		symbol := strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/")
		w.Header().Set("Content-Type", "application/json;charset=utf-8")
		closeValue, ok := closes[symbol]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"chart":{"result":null,"error":{"code":"Not Found","description":"made-up"}}}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"chart":{"result":[{"meta":{"currency":"JPY","symbol":%q,`+
			`"exchangeTimezoneName":"Asia/Tokyo"},"timestamp":[%d],`+
			`"indicators":{"quote":[{"close":[%s]}]}}],"error":null}}`, symbol, bar, closeValue)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPriceSources_SaveTheCloseOfYahooFinance(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	var id int64
	err = db.QueryRowContext(t.Context(), `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, price_source, is_estimate)
		VALUES ('Example ETF', '9999', 'stock', 'source', 'JPY', 'yahoo_finance', false) RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	// The day before today in Japan time is never after today.
	day := time.Now().In(time.FixedZone("JST", 9*60*60)).AddDate(0, 0, -1)
	api := fakeChartAPI(t, map[string]string{"9999.T": "1234.5678901234567890123"}, day)

	err = price.NewService(price.NewStore(db)).RetrievePrices(t.Context(), priceSources("", api.URL), rateSource(api.URL))
	if err != nil {
		t.Fatalf("RetrievePrices = %v, want nil", err)
	}

	var got [5]string
	err = db.QueryRowContext(t.Context(), `SELECT priced_on::text, value::text, currency,
		record_method, coalesce(source, '') FROM prices WHERE asset_definition_id = $1`, id).
		Scan(&got[0], &got[1], &got[2], &got[3], &got[4])
	if err != nil {
		t.Fatal(err)
	}
	want := [5]string{day.Format(time.DateOnly), "1234.5678901234567890123", "JPY", "automatic", "yahoo_finance"}
	if got != want {
		t.Errorf("price of 9999 = %v, want %v", got, want)
	}
}

func TestRateSource_SavesTheRateOfYahooFinance(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	_, err = db.ExecContext(t.Context(), `INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, is_estimate)
		VALUES ('Example US Stock', 'EXUS', 'stock', 'manual', 'USD', false)`)
	if err != nil {
		t.Fatal(err)
	}
	// The day before today in Japan time is never after today.
	day := time.Now().In(time.FixedZone("JST", 9*60*60)).AddDate(0, 0, -1)
	api := fakeChartAPI(t, map[string]string{"USDJPY=X": "150.1234567890123456789"}, day)

	err = price.NewService(price.NewStore(db)).RetrievePrices(t.Context(), priceSources("", api.URL), rateSource(api.URL))
	if err != nil {
		t.Fatalf("RetrievePrices = %v, want nil", err)
	}

	var got [5]string
	err = db.QueryRowContext(t.Context(), `SELECT priced_on::text, value::text, currency,
		record_method, coalesce(source, '') FROM prices WHERE target_currency = 'USD'`).
		Scan(&got[0], &got[1], &got[2], &got[3], &got[4])
	if err != nil {
		t.Fatal(err)
	}
	want := [5]string{day.Format(time.DateOnly), "150.1234567890123456789", "JPY", "automatic", "yahoo_finance"}
	if got != want {
		t.Errorf("rate of USD = %v, want %v", got, want)
	}
}
