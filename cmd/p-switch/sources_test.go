package main

import (
	"crypto/rand"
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

	err = price.NewService(price.NewStore(db)).RetrievePrices(t.Context(), priceSources(api.URL))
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
