package price

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestPriceMethod_Label(t *testing.T) {
	for _, tt := range []struct {
		method PriceMethod
		want   string
	}{
		{PriceExchange, "暗号資産取引所"},
		{PriceSource, "価格の情報源"},
		{PriceEstimate, "推定"},
		{PriceFixed, "固定"},
		{PriceManual, "手動入力"},
		{PriceMethod("unknown"), "unknown"},
	} {
		if got := tt.method.Label(); got != tt.want {
			t.Errorf("PriceMethod(%q).Label() = %q, want %q", tt.method, got, tt.want)
		}
	}
}

func TestRecordMethod_Label(t *testing.T) {
	for _, tt := range []struct {
		method RecordMethod
		want   string
	}{
		{RecordAutomatic, "自動取得"},
		{RecordManual, "手動入力"},
		{RecordImport, "インポート"},
		{RecordMethod("unknown"), "unknown"},
	} {
		if got := tt.method.Label(); got != tt.want {
			t.Errorf("RecordMethod(%q).Label() = %q, want %q", tt.method, got, tt.want)
		}
	}
}

func TestInYen_DividesByUnitSize(t *testing.T) {
	rate := decimal.NewNullDecimal(decimal.RequireFromString("150"))
	for _, tc := range []struct {
		name     string
		price    Quote
		rate     decimal.NullDecimal
		unitSize int64
		want     string
	}{
		{"yen with the size 10000", Quote{decimal.RequireFromString("12345"), "JPY"}, decimal.NullDecimal{}, 10000, "1.2345"},
		{"dollar with the size 10000", Quote{decimal.RequireFromString("3"), "USD"}, rate, 10000, "0.045"},
		{"every digit with the size 1", Quote{decimal.RequireFromString("1.23456789012345678901"), "JPY"}, decimal.NullDecimal{}, 1,
			"1.23456789012345678901"},
		{"exact quotient with the size 10000", Quote{decimal.RequireFromString("1.23456789012345678901"), "JPY"}, decimal.NullDecimal{}, 10000,
			"0.000123456789012345678901"},
		{"quotient that does not end", Quote{decimal.RequireFromString("10"), "JPY"}, decimal.NullDecimal{}, 3, "3.3333333333333333"},
		{"rounded half up", Quote{decimal.RequireFromString("20"), "JPY"}, decimal.NullDecimal{}, 3, "6.6666666666666667"},
		{"common factor ends the quotient", Quote{decimal.RequireFromString("9"), "JPY"}, decimal.NullDecimal{}, 6, "1.5"},
	} {
		got, ok := InYen(tc.price, tc.rate, tc.unitSize)
		if !ok || got.String() != tc.want {
			t.Errorf("%s: InYen = %s, %v, want %s, true", tc.name, got, ok, tc.want)
		}
	}
}

func TestInYen_QuotientThatRoundsToZero(t *testing.T) {
	rate := decimal.NewNullDecimal(decimal.RequireFromString("0.1"))
	for _, tc := range []struct {
		name  string
		price Quote
		rate  decimal.NullDecimal
	}{
		{"yen", Quote{decimal.RequireFromString("0.00000000000000001"), "JPY"}, decimal.NullDecimal{}},
		{"dollar", Quote{decimal.RequireFromString("0.0000000000000001"), "USD"}, rate},
	} {
		if got, ok := InYen(tc.price, tc.rate, 3); ok {
			t.Errorf("%s: InYen = %s, true, want no price in yen", tc.name, got)
		}
	}
}
