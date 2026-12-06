package price

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/platform/mufgfund"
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

func TestRetrievePrices_SavesTheNAVOfTheFundAPI(t *testing.T) {
	p := newPricePages(t)
	saved := p.insertSourced(t, "EXF00001", "mufg_fund_api", "JPY")
	failing := p.insertSourced(t, "EXF00002", "mufg_fund_api", "JPY")
	day := today().AddDate(0, 0, -1)
	api := fakeFundAPI(t, map[string]string{"EXF00001": "12345.678901234567890123"}, day.Format("20060102"))
	sources := map[string]Source{"mufg_fund_api": mufgfund.New(api.URL)}

	err := p.retrievePrices(t.Context(), sources)
	if err == nil || !strings.Contains(err.Error(), "EXF00002") || !strings.Contains(err.Error(), "result.status 404") {
		t.Errorf("RetrievePrices = %v, want an error that names EXF00002 and result.status 404", err)
	}

	p.checkPrices(t, saved, []savedPrice{{
		Asset: saved, PricedOn: day.Format(time.DateOnly), Value: dec("12345.678901234567890123"),
		Currency: "JPY", Method: "automatic", Source: "mufg_fund_api",
	}})
	p.checkPrices(t, failing, nil)
}
