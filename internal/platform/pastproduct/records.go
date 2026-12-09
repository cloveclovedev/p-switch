package pastproduct

import (
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// The forms of asset_prices.source of the past product.
const (
	sourceFixed             = "fixed"
	sourceProxyPrefix       = "proxy_"
	sourceBinance           = "binance"
	sourceBinanceJPY        = "binance_jpy"
	sourceBinanceBTCDerived = "binance_btc_derived"
	sourceYFinance          = "yfinance"
	sourceYFinanceUSDCalc   = "yfinance_usd_calc"
)

// The symbols of asset_prices that are not prices of an asset.
const (
	symbolYen       = "JPY"
	symbolUSDollar  = "USD"
	snapshotDateFmt = "2006-01-02"
)

// timeLayouts are the forms of timestamptz text: the offset in hours, in
// hours and minutes, or in hours, minutes, and seconds. time.Parse accepts
// fractions of a second after the seconds in each layout.
var timeLayouts = []string{
	"2006-01-02 15:04:05-07",
	"2006-01-02 15:04:05-07:00",
	"2006-01-02 15:04:05-07:00:00",
}

// QuantityRecord is one row of asset_history: the quantity of an asset in an
// account at a time.
type QuantityRecord struct {
	Time     time.Time
	Account  string
	Code     string
	Quantity decimal.Decimal
}

// PriceRecord is one price in yen of an asset at a time. BaseAsset is the
// code of the asset that the past product estimated the price from, or empty
// when the price was not estimated.
type PriceRecord struct {
	Time      time.Time
	Code      string
	Price     decimal.Decimal
	BaseAsset string
}

// Rate is the rate of the US dollar in yen at a time.
type Rate struct {
	Time time.Time
	Rate decimal.Decimal
}

// WeeklyTotal is one row of portfolio_snapshots: the total value in yen on a
// date. Date is the start of the date in UTC.
type WeeklyTotal struct {
	Date  time.Time
	Total decimal.Decimal
}

// Records holds the rows of the dump as typed records. NotImportedFixed
// counts the price rows with a fixed source, the yen included, and
// NotImportedYen counts the other price rows of the yen. Neither is imported.
type Records struct {
	Quantities       []QuantityRecord
	Prices           []PriceRecord
	Rates            []Rate
	WeeklyTotals     []WeeklyTotal
	NotImportedFixed int
	NotImportedYen   int
}

// ToRecords turns the rows of the dump into typed records. Numbers become the
// shortest decimal that reads back as the same float64, and times are in UTC.
// An invalid row or an unknown form of source gives an error that names the
// row, and no records.
func ToRecords(d Dump) (Records, error) {
	var r Records
	for _, row := range d.AssetHistory {
		q, err := quantityRecord(row)
		if err != nil {
			return Records{}, err
		}
		r.Quantities = append(r.Quantities, q)
	}
	for _, row := range d.AssetPrices {
		if err := r.addPrice(row); err != nil {
			return Records{}, err
		}
	}
	for _, row := range d.PortfolioSnapshots {
		w, err := weeklyTotal(row)
		if err != nil {
			return Records{}, err
		}
		r.WeeklyTotals = append(r.WeeklyTotals, w)
	}
	return r, nil
}

func quantityRecord(row Row) (QuantityRecord, error) {
	fail := func(problem string) error {
		return fmt.Errorf("%s row (time %s, account %s, code %s): %s",
			assetHistory, text(row["time"]), text(row["account"]), text(row["code"]), problem)
	}
	t, err := parseTime(row["time"])
	if err != nil {
		return QuantityRecord{}, fail(err.Error())
	}
	if !row["account"].Valid {
		return QuantityRecord{}, fail("the account is NULL")
	}
	if !row["code"].Valid {
		return QuantityRecord{}, fail("the code is NULL")
	}
	q, err := parseNumber(row["quantity"], "quantity")
	if err != nil {
		return QuantityRecord{}, fail(err.Error())
	}
	return QuantityRecord{Time: t, Account: row["account"].String, Code: row["code"].String, Quantity: q}, nil
}

// addPrice maps one row of asset_prices by its source and symbol.
func (r *Records) addPrice(row Row) error {
	fail := func(problem string) error {
		return fmt.Errorf("%s row (time %s, symbol %s): %s",
			assetPrices, text(row["time"]), text(row["symbol"]), problem)
	}
	t, err := parseTime(row["time"])
	if err != nil {
		return fail(err.Error())
	}
	if !row["symbol"].Valid {
		return fail("the symbol is NULL")
	}
	symbol := row["symbol"].String
	source := row["source"]
	if !source.Valid {
		return fail("the source is NULL")
	}
	base, known := baseAsset(source.String)
	if !known {
		return fail(fmt.Sprintf("the source %q is not a known form", source.String))
	}
	price, err := parseNumber(row["price"], "price")
	if err != nil {
		return fail(err.Error())
	}
	switch {
	case source.String == sourceFixed:
		r.NotImportedFixed++
	case symbol == symbolYen:
		r.NotImportedYen++
	case symbol == symbolUSDollar:
		r.Rates = append(r.Rates, Rate{Time: t, Rate: price})
	default:
		r.Prices = append(r.Prices, PriceRecord{Time: t, Code: symbol, Price: price, BaseAsset: base})
	}
	return nil
}

// baseAsset returns the code of the base asset of an estimated price, and
// whether the source is one of the known forms.
func baseAsset(source string) (string, bool) {
	switch source {
	case sourceFixed, sourceBinance, sourceBinanceJPY, sourceBinanceBTCDerived, sourceYFinance, sourceYFinanceUSDCalc:
		return "", true
	}
	if code, ok := strings.CutPrefix(source, sourceProxyPrefix); ok && code != "" {
		return code, true
	}
	return "", false
}

func weeklyTotal(row Row) (WeeklyTotal, error) {
	fail := func(problem string) error {
		return fmt.Errorf("%s row (snapshot_date %s): %s", portfolioSnapshots, text(row["snapshot_date"]), problem)
	}
	date := row["snapshot_date"]
	if !date.Valid {
		return WeeklyTotal{}, fail("the snapshot_date is NULL")
	}
	d, err := time.Parse(snapshotDateFmt, date.String)
	if err != nil {
		return WeeklyTotal{}, fail("the snapshot_date is no date")
	}
	total, err := parseNumber(row["total_value"], "total_value")
	if err != nil {
		return WeeklyTotal{}, fail(err.Error())
	}
	return WeeklyTotal{Date: d, Total: total}, nil
}

// parseTime reads timestamptz text with any offset and returns the time in
// UTC.
func parseTime(v sql.NullString) (time.Time, error) {
	if !v.Valid {
		return time.Time{}, fmt.Errorf("the time is NULL")
	}
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, v.String); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("the time does not parse")
}

// parseNumber reads double precision text as a float64 and returns the
// shortest decimal that reads back as the same float64. The error names the
// column and holds no value.
func parseNumber(v sql.NullString, column string) (decimal.Decimal, error) {
	if !v.Valid {
		return decimal.Decimal{}, fmt.Errorf("the %s is NULL", column)
	}
	f, err := strconv.ParseFloat(v.String, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return decimal.Decimal{}, fmt.Errorf("the %s is no finite number", column)
	}
	d, err := decimal.NewFromString(strconv.FormatFloat(f, 'g', -1, 64))
	if err != nil {
		return decimal.Decimal{}, fmt.Errorf("the %s is no finite number", column)
	}
	return d, nil
}

// text returns the text of a value for an error, or NULL.
func text(v sql.NullString) string {
	if !v.Valid {
		return "NULL"
	}
	return v.String
}
