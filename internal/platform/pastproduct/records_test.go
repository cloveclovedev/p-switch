package pastproduct

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func null() sql.NullString { return sql.NullString{} }

func historyRow(tm, account, code string, quantity sql.NullString) Row {
	return Row{"time": value(tm), "account": value(account), "code": value(code), "quantity": quantity}
}

func priceRow(tm, symbol, price string, source sql.NullString) Row {
	return Row{"time": value(tm), "symbol": value(symbol), "price": value(price), "source": source}
}

func mustDecimal(t *testing.T, s string) decimal.Decimal {
	t.Helper()
	d, err := decimal.NewFromString(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestToRecordsReadsTheTestDump(t *testing.T) {
	d, err := ReadCopy(strings.NewReader(readTestDump(t)))
	if err != nil {
		t.Fatalf("ReadCopy: %v", err)
	}
	// Remove the row with the NULL quantity, which is an invalid row.
	d.AssetHistory = append(d.AssetHistory[:3:3], d.AssetHistory[4:]...)

	r, err := ToRecords(d)
	if err != nil {
		t.Fatalf("ToRecords: %v", err)
	}
	if len(r.Quantities) != 4 || len(r.Prices) != 6 || len(r.Rates) != 1 || len(r.WeeklyTotals) != 1 ||
		r.NotImportedFixed != 2 || r.NotImportedYen != 0 {
		t.Fatalf("quantities %d, prices %d, rates %d, weekly totals %d, not imported fixed %d, yen %d; want 4, 6, 1, 1, 2, 0",
			len(r.Quantities), len(r.Prices), len(r.Rates), len(r.WeeklyTotals), r.NotImportedFixed, r.NotImportedYen)
	}
	first := r.Quantities[0]
	if !first.Time.Equal(time.Date(2024, 1, 5, 14, 59, 0, 0, time.UTC)) || first.Account != "Example Bank" ||
		first.Code != "EXAMPLE-FUND" || !first.Quantity.Equal(mustDecimal(t, "12.5")) {
		t.Errorf("first quantity record = %+v", first)
	}
	if got := r.Prices[0]; got.Code != "XCOIN" || got.BaseAsset != "YCOIN" || got.Price.String() != "1234567.89" {
		t.Errorf("estimated price = %+v", got)
	}
	if got := r.Prices[5]; got.Price.String() != "0.30000000000000004" ||
		!got.Time.Equal(time.Date(2024, 1, 5, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("price with the offset +05:30 = %+v", got)
	}
	if got := r.WeeklyTotals[0]; !got.Date.Equal(time.Date(2024, 1, 7, 0, 0, 0, 0, time.UTC)) || got.Total.String() != "1000000" {
		t.Errorf("weekly total = %+v", got)
	}
}

func TestToRecordsGivesTheShortestDecimal(t *testing.T) {
	tests := map[string]string{
		"0.1":                 "0.1",
		"0.30000000000000004": "0.30000000000000004",
		"12.5":                "12.5",
		"13":                  "13",
		"-0.25":               "-0.25",
		"1e+21":               "1000000000000000000000",
		"1.5e-07":             "0.00000015",
	}
	for in, want := range tests {
		t.Run(in, func(t *testing.T) {
			r, err := ToRecords(Dump{AssetHistory: []Row{historyRow("2024-01-05 03:00:00+00", "Example Bank", "EXAMPLE-FUND", value(in))}})
			if err != nil {
				t.Fatalf("ToRecords: %v", err)
			}
			if got := r.Quantities[0].Quantity.String(); got != want {
				t.Errorf("quantity = %s, want %s", got, want)
			}
		})
	}
}

func TestToRecordsReadsTimes(t *testing.T) {
	want := time.Date(2024, 1, 5, 15, 0, 0, 0, time.UTC)
	tests := map[string]time.Time{
		"2024-01-05 15:00:00+00":           want,
		"2024-01-06 00:00:00+09":           want,
		"2024-01-05 20:30:00+05:30":        want,
		"2024-01-05 09:00:00-06":           want,
		"2024-01-05 15:00:00.25+00":        want.Add(250 * time.Millisecond),
		"2024-01-06 00:00:00.123456+09":    want.Add(123456 * time.Microsecond),
		"2024-01-05 15:19:01+00:19:01":     want,
		"2024-01-05 15:00:00.000001+00:00": want.Add(time.Microsecond),
	}
	for in, want := range tests {
		t.Run(in, func(t *testing.T) {
			r, err := ToRecords(Dump{AssetHistory: []Row{historyRow(in, "Example Bank", "EXAMPLE-FUND", value("1"))}})
			if err != nil {
				t.Fatalf("ToRecords: %v", err)
			}
			got := r.Quantities[0].Time
			if !got.Equal(want) || got.Location() != time.UTC {
				t.Errorf("time = %v, want %v in UTC", got, want)
			}
		})
	}
}

func TestToRecordsMapsTheSourceForms(t *testing.T) {
	const tm = "2024-01-05 15:00:00+00"
	tests := []struct {
		name  string
		row   Row
		price *PriceRecord
		rate  bool
		fixed int
		yen   int
	}{
		{name: "fixed", row: priceRow(tm, "EXAMPLE-FUND", "10234", value("fixed")), fixed: 1},
		{name: "symbol JPY", row: priceRow(tm, "JPY", "1", value("yfinance")), yen: 1},
		{name: "fixed JPY", row: priceRow(tm, "JPY", "1", value("fixed")), fixed: 1},
		{name: "symbol USD", row: priceRow(tm, "USD", "145.25", value("yfinance")), rate: true},
		{name: "proxy", row: priceRow(tm, "XCOIN", "1234.5", value("proxy_YCOIN")),
			price: &PriceRecord{Code: "XCOIN", Price: decimal.RequireFromString("1234.5"), BaseAsset: "YCOIN"}},
		{name: "proxy with a ticker", row: priceRow(tm, "EXAMPLE-FUND", "987.6", value("proxy_^EXMPL")),
			price: &PriceRecord{Code: "EXAMPLE-FUND", Price: decimal.RequireFromString("987.6"), BaseAsset: "^EXMPL"}},
		{name: "binance_jpy", row: priceRow(tm, "YCOIN", "2345678", value("binance_jpy")),
			price: &PriceRecord{Code: "YCOIN", Price: decimal.RequireFromString("2345678")}},
		{name: "binance_btc_derived", row: priceRow(tm, "ZCOIN", "3456.5", value("binance_btc_derived")),
			price: &PriceRecord{Code: "ZCOIN", Price: decimal.RequireFromString("3456.5")}},
		{name: "binance", row: priceRow(tm, "YCOIN", "2300000", value("binance")),
			price: &PriceRecord{Code: "YCOIN", Price: decimal.RequireFromString("2300000")}},
		{name: "yfinance", row: priceRow(tm, "EXAMPLE-ETF", "45678.9", value("yfinance")),
			price: &PriceRecord{Code: "EXAMPLE-ETF", Price: decimal.RequireFromString("45678.9")}},
		{name: "yfinance_usd_calc", row: priceRow(tm, "EXAMPLE-STOCK", "23456.75", value("yfinance_usd_calc")),
			price: &PriceRecord{Code: "EXAMPLE-STOCK", Price: decimal.RequireFromString("23456.75")}},
	}
	at := time.Date(2024, 1, 5, 15, 0, 0, 0, time.UTC)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := ToRecords(Dump{AssetPrices: []Row{tt.row}})
			if err != nil {
				t.Fatalf("ToRecords: %v", err)
			}
			if r.NotImportedFixed != tt.fixed || r.NotImportedYen != tt.yen {
				t.Errorf("not imported fixed %d, yen %d; want %d, %d", r.NotImportedFixed, r.NotImportedYen, tt.fixed, tt.yen)
			}
			if tt.rate {
				if len(r.Rates) != 1 || !r.Rates[0].Time.Equal(at) || r.Rates[0].Rate.String() != "145.25" {
					t.Errorf("rates = %+v, want one rate 145.25", r.Rates)
				}
			} else if len(r.Rates) != 0 {
				t.Errorf("rates = %+v, want none", r.Rates)
			}
			if tt.price == nil {
				if len(r.Prices) != 0 {
					t.Errorf("prices = %+v, want none", r.Prices)
				}
				return
			}
			if len(r.Prices) != 1 {
				t.Fatalf("prices = %+v, want one", r.Prices)
			}
			got := r.Prices[0]
			if !got.Time.Equal(at) || got.Code != tt.price.Code || !got.Price.Equal(tt.price.Price) || got.BaseAsset != tt.price.BaseAsset {
				t.Errorf("price = %+v, want %+v", got, *tt.price)
			}
		})
	}
}

func TestToRecordsRefusesInvalidRows(t *testing.T) {
	const tm = "2024-01-05 15:00:00+00"
	tests := []struct {
		name string
		dump Dump
		want string
	}{
		{"NULL source", Dump{AssetPrices: []Row{priceRow(tm, "XCOIN", "1", null())}},
			"public.asset_prices row (time 2024-01-05 15:00:00+00, symbol XCOIN): the source is NULL"},
		{"unknown source", Dump{AssetPrices: []Row{priceRow(tm, "XCOIN", "1", value("coingecko"))}},
			`public.asset_prices row (time 2024-01-05 15:00:00+00, symbol XCOIN): the source "coingecko" is not a known form`},
		{"proxy without a code", Dump{AssetPrices: []Row{priceRow(tm, "XCOIN", "1", value("proxy_"))}},
			`public.asset_prices row (time 2024-01-05 15:00:00+00, symbol XCOIN): the source "proxy_" is not a known form`},
		{"unknown source of the yen", Dump{AssetPrices: []Row{priceRow(tm, "JPY", "1", value("manual"))}},
			`public.asset_prices row (time 2024-01-05 15:00:00+00, symbol JPY): the source "manual" is not a known form`},
		{"NULL quantity", Dump{AssetHistory: []Row{historyRow(tm, "Example Bank", "EXAMPLE-FUND", null())}},
			"public.asset_history row (time 2024-01-05 15:00:00+00, account Example Bank, code EXAMPLE-FUND): the quantity is NULL"},
		{"quantity NaN", Dump{AssetHistory: []Row{historyRow(tm, "Example Bank", "EXAMPLE-FUND", value("NaN"))}},
			"public.asset_history row (time 2024-01-05 15:00:00+00, account Example Bank, code EXAMPLE-FUND): the quantity is no finite number"},
		{"quantity Infinity", Dump{AssetHistory: []Row{historyRow(tm, "Example Bank", "EXAMPLE-FUND", value("Infinity"))}},
			"public.asset_history row (time 2024-01-05 15:00:00+00, account Example Bank, code EXAMPLE-FUND): the quantity is no finite number"},
		{"quantity not a number", Dump{AssetHistory: []Row{historyRow(tm, "Example Bank", "EXAMPLE-FUND", value("12,5"))}},
			"public.asset_history row (time 2024-01-05 15:00:00+00, account Example Bank, code EXAMPLE-FUND): the quantity is no finite number"},
		{"quantity time does not parse", Dump{AssetHistory: []Row{historyRow("2024-01-05T15:00:00Z", "Example Bank", "EXAMPLE-FUND", value("1"))}},
			"public.asset_history row (time 2024-01-05T15:00:00Z, account Example Bank, code EXAMPLE-FUND): the time does not parse"},
		{"quantity time without offset", Dump{AssetHistory: []Row{historyRow("2024-01-05 15:00:00", "Example Bank", "EXAMPLE-FUND", value("1"))}},
			"public.asset_history row (time 2024-01-05 15:00:00, account Example Bank, code EXAMPLE-FUND): the time does not parse"},
		{"price -Infinity", Dump{AssetPrices: []Row{priceRow(tm, "XCOIN", "-Infinity", value("binance_jpy"))}},
			"public.asset_prices row (time 2024-01-05 15:00:00+00, symbol XCOIN): the price is no finite number"},
		{"price out of range", Dump{AssetPrices: []Row{priceRow(tm, "XCOIN", "1e999", value("binance_jpy"))}},
			"public.asset_prices row (time 2024-01-05 15:00:00+00, symbol XCOIN): the price is no finite number"},
		{"price time does not parse", Dump{AssetPrices: []Row{priceRow("infinity", "XCOIN", "1", value("binance_jpy"))}},
			"public.asset_prices row (time infinity, symbol XCOIN): the time does not parse"},
		{"NULL time", Dump{AssetHistory: []Row{{"time": null(), "account": value("Example Bank"), "code": value("EXAMPLE-FUND"), "quantity": value("1")}}},
			"public.asset_history row (time NULL, account Example Bank, code EXAMPLE-FUND): the time is NULL"},
		{"NULL account", Dump{AssetHistory: []Row{{"time": value(tm), "account": null(), "code": value("EXAMPLE-FUND"), "quantity": value("1")}}},
			"public.asset_history row (time 2024-01-05 15:00:00+00, account NULL, code EXAMPLE-FUND): the account is NULL"},
		{"NULL code", Dump{AssetHistory: []Row{{"time": value(tm), "account": value("Example Bank"), "code": null(), "quantity": value("1")}}},
			"public.asset_history row (time 2024-01-05 15:00:00+00, account Example Bank, code NULL): the code is NULL"},
		{"NULL symbol", Dump{AssetPrices: []Row{{"time": value(tm), "symbol": null(), "price": value("1"), "source": value("binance_jpy")}}},
			"public.asset_prices row (time 2024-01-05 15:00:00+00, symbol NULL): the symbol is NULL"},
		{"NULL price", Dump{AssetPrices: []Row{{"time": value(tm), "symbol": value("XCOIN"), "price": null(), "source": value("binance_jpy")}}},
			"public.asset_prices row (time 2024-01-05 15:00:00+00, symbol XCOIN): the price is NULL"},
		{"NULL snapshot date", Dump{PortfolioSnapshots: []Row{{"snapshot_date": null(), "total_value": value("1")}}},
			"public.portfolio_snapshots row (snapshot_date NULL): the snapshot_date is NULL"},
		{"NULL total", Dump{PortfolioSnapshots: []Row{{"snapshot_date": value("2024-01-07"), "total_value": null()}}},
			"public.portfolio_snapshots row (snapshot_date 2024-01-07): the total_value is NULL"},
		{"total NaN", Dump{PortfolioSnapshots: []Row{{"snapshot_date": value("2024-01-07"), "total_value": value("NaN")}}},
			"public.portfolio_snapshots row (snapshot_date 2024-01-07): the total_value is no finite number"},
		{"snapshot date does not parse", Dump{PortfolioSnapshots: []Row{{"snapshot_date": value("2024-01-32"), "total_value": value("1")}}},
			"public.portfolio_snapshots row (snapshot_date 2024-01-32): the snapshot_date is no date"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := ToRecords(tt.dump)
			if err == nil {
				t.Fatalf("ToRecords gave no error and %+v", r)
			}
			if err.Error() != tt.want {
				t.Errorf("error = %q\nwant    %q", err, tt.want)
			}
			if len(r.Quantities)+len(r.Prices)+len(r.Rates)+len(r.WeeklyTotals)+r.NotImportedFixed+r.NotImportedYen != 0 {
				t.Errorf("records = %+v, want none", r)
			}
		})
	}
}

func TestToRecordsGivesNoRecordsAfterAnInvalidRow(t *testing.T) {
	d, err := ReadCopy(strings.NewReader(readTestDump(t)))
	if err != nil {
		t.Fatalf("ReadCopy: %v", err)
	}
	r, err := ToRecords(d)
	want := "public.asset_history row (time 2024-01-07 03:00:00+00, account Example Exchange, code XCOIN): the quantity is NULL"
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
	if len(r.Quantities)+len(r.Prices)+len(r.Rates)+len(r.WeeklyTotals)+r.NotImportedFixed+r.NotImportedYen != 0 {
		t.Errorf("records = %+v, want none", r)
	}
}
