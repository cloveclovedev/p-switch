package importer

import (
	"reflect"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/asset"
)

func utc(y int, m time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, m, d, h, mi, s, 0, time.UTC)
}

func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func dec(t *testing.T, s string) decimal.Decimal {
	t.Helper()
	v, err := decimal.NewFromString(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

var (
	testAccounts = []asset.Account{
		{ID: 1, Name: "Example Bank", InUse: true},
		{ID: 2, Name: "Sample Broker", InUse: true},
		{ID: 3, Name: "Closed Wallet", InUse: false},
	}
	testDefinitions = []asset.AssetDefinition{
		{ID: 10, Code: "AAA", PriceUnitSize: 1},
		{ID: 11, Code: "BBB", PriceUnitSize: 1},
		{ID: 12, Code: "CCC", PriceUnitSize: 1},
	}
)

func TestPlanDate(t *testing.T) {
	r := Records{
		Quantities: []QuantityRecord{
			{Time: utc(2021, 3, 4, 14, 59, 59), Account: "Example Bank", Code: "AAA", Quantity: dec(t, "1")},
			{Time: utc(2021, 3, 4, 15, 0, 0), Account: "Example Bank", Code: "BBB", Quantity: dec(t, "2")},
		},
		Prices: []PriceRecord{
			{Time: utc(2021, 3, 4, 14, 59, 59), Code: "AAA", Price: dec(t, "100")},
			{Time: utc(2021, 3, 4, 15, 0, 0), Code: "BBB", Price: dec(t, "200")},
		},
		Rates: []Rate{
			{Time: utc(2021, 3, 4, 14, 59, 59), Rate: dec(t, "110.5")},
			{Time: utc(2021, 3, 4, 15, 0, 0), Rate: dec(t, "111.5")},
		},
	}
	p := plan(r, testAccounts, testDefinitions, nil)

	wantHoldings := []HoldingRow{
		{AccountID: 1, AssetID: 10, On: day(2021, 3, 4), Quantity: dec(t, "1")},
		{AccountID: 1, AssetID: 11, On: day(2021, 3, 5), Quantity: dec(t, "2")},
	}
	if !reflect.DeepEqual(p.Holdings, wantHoldings) {
		t.Errorf("Holdings = %+v, want %+v", p.Holdings, wantHoldings)
	}
	wantPrices := []PriceRow{
		{AssetID: 10, On: day(2021, 3, 4), Price: dec(t, "100")},
		{AssetID: 11, On: day(2021, 3, 5), Price: dec(t, "200")},
	}
	if !reflect.DeepEqual(p.Prices, wantPrices) {
		t.Errorf("Prices = %+v, want %+v", p.Prices, wantPrices)
	}
	wantRates := []RateRow{
		{On: day(2021, 3, 4), Rate: dec(t, "110.5")},
		{On: day(2021, 3, 5), Rate: dec(t, "111.5")},
	}
	if !reflect.DeepEqual(p.Rates, wantRates) {
		t.Errorf("Rates = %+v, want %+v", p.Rates, wantRates)
	}
	if p.Superseded != (Superseded{}) {
		t.Errorf("Superseded = %+v, want none", p.Superseded)
	}
}

func TestPlanLatestTimeWins(t *testing.T) {
	r := Records{
		Quantities: []QuantityRecord{
			// 2021-06-01 in Japan time: 15:00 UTC of the day before to 14:59:59 UTC.
			{Time: utc(2021, 6, 1, 10, 0, 0), Account: "Sample Broker", Code: "AAA", Quantity: dec(t, "5")},
			{Time: utc(2021, 5, 31, 15, 0, 0), Account: "Sample Broker", Code: "AAA", Quantity: dec(t, "3")},
			{Time: utc(2021, 6, 1, 14, 59, 59), Account: "Sample Broker", Code: "AAA", Quantity: dec(t, "7")},
			{Time: utc(2021, 6, 1, 15, 0, 0), Account: "Sample Broker", Code: "AAA", Quantity: dec(t, "9")},
		},
		Prices: []PriceRecord{
			{Time: utc(2021, 6, 1, 12, 0, 0), Code: "BBB", Price: dec(t, "250")},
			{Time: utc(2021, 6, 1, 1, 0, 0), Code: "BBB", Price: dec(t, "240")},
		},
		Rates: []Rate{
			{Time: utc(2021, 6, 1, 1, 0, 0), Rate: dec(t, "109")},
			{Time: utc(2021, 6, 1, 12, 0, 0), Rate: dec(t, "110")},
		},
	}
	p := plan(r, testAccounts, testDefinitions, nil)

	wantHoldings := []HoldingRow{
		{AccountID: 2, AssetID: 10, On: day(2021, 6, 1), Quantity: dec(t, "7")},
		{AccountID: 2, AssetID: 10, On: day(2021, 6, 2), Quantity: dec(t, "9")},
	}
	if !reflect.DeepEqual(p.Holdings, wantHoldings) {
		t.Errorf("Holdings = %+v, want %+v", p.Holdings, wantHoldings)
	}
	wantPrices := []PriceRow{{AssetID: 11, On: day(2021, 6, 1), Price: dec(t, "250")}}
	if !reflect.DeepEqual(p.Prices, wantPrices) {
		t.Errorf("Prices = %+v, want %+v", p.Prices, wantPrices)
	}
	wantRates := []RateRow{{On: day(2021, 6, 1), Rate: dec(t, "110")}}
	if !reflect.DeepEqual(p.Rates, wantRates) {
		t.Errorf("Rates = %+v, want %+v", p.Rates, wantRates)
	}
	if want := (Superseded{Quantities: 2, Prices: 1, Rates: 1}); p.Superseded != want {
		t.Errorf("Superseded = %+v, want %+v", p.Superseded, want)
	}
}

func TestPlanSameTimeKeepsLaterInList(t *testing.T) {
	at := utc(2021, 6, 1, 3, 0, 0)
	r := Records{Quantities: []QuantityRecord{
		{Time: at, Account: "Example Bank", Code: "AAA", Quantity: dec(t, "1")},
		{Time: at, Account: "Example Bank", Code: "AAA", Quantity: dec(t, "2")},
	}}
	p := plan(r, testAccounts, testDefinitions, nil)
	want := []HoldingRow{{AccountID: 1, AssetID: 10, On: day(2021, 6, 1), Quantity: dec(t, "2")}}
	if !reflect.DeepEqual(p.Holdings, want) {
		t.Errorf("Holdings = %+v, want %+v", p.Holdings, want)
	}
}

func TestPlanAccounts(t *testing.T) {
	at := utc(2021, 1, 1, 0, 0, 0)
	for _, tc := range []struct {
		name    string
		past    string
		renames RenameTable
		want    int64
	}{
		{"same name without a rename table", "Example Bank", nil, 1},
		{"renamed account", "Old Broker", RenameTable{"Old Broker": "Sample Broker"}, 2},
		{"rename table wins over the same name", "Example Bank", RenameTable{"Example Bank": "Sample Broker"}, 2},
		{"account not in use", "Closed Wallet", nil, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Records{Quantities: []QuantityRecord{{Time: at, Account: tc.past, Code: "AAA", Quantity: dec(t, "1")}}}
			p := plan(r, testAccounts, testDefinitions, tc.renames)
			if !p.Unmatched.Empty() {
				t.Fatalf("Unmatched = %+v, want none", p.Unmatched)
			}
			if len(p.Holdings) != 1 || p.Holdings[0].AccountID != tc.want {
				t.Errorf("Holdings = %+v, want one row of account %d", p.Holdings, tc.want)
			}
		})
	}
}

func TestPlanUnmatched(t *testing.T) {
	at := utc(2021, 1, 1, 0, 0, 0)
	q := func(account, code string) QuantityRecord {
		return QuantityRecord{Time: at, Account: account, Code: code, Quantity: dec(t, "1")}
	}
	for _, tc := range []struct {
		name    string
		records []QuantityRecord
		renames RenameTable
		want    Unmatched
	}{
		{
			name:    "unmatched code",
			records: []QuantityRecord{q("Example Bank", "AAA"), q("Example Bank", "ZZZ"), q("Sample Broker", "ZZZ")},
			want:    Unmatched{Codes: []string{"ZZZ"}},
		},
		{
			name:    "code that differs in case",
			records: []QuantityRecord{q("Example Bank", "aaa")},
			want:    Unmatched{Codes: []string{"aaa"}},
		},
		{
			name:    "unmatched accounts and codes, each once",
			records: []QuantityRecord{q("Nobody Bank", "YYY"), q("Nobody Bank", "XXX"), q("Other Bank", "YYY")},
			want:    Unmatched{Accounts: []string{"Nobody Bank", "Other Bank"}, Codes: []string{"XXX", "YYY"}},
		},
		{
			name:    "rename to a display name that no account has",
			records: []QuantityRecord{q("Example Bank", "AAA")},
			renames: RenameTable{"Example Bank": "Missing Bank"},
			want:    Unmatched{Accounts: []string{"Example Bank"}},
		},
		{
			name:    "two past accounts that match one account",
			records: []QuantityRecord{q("Example Bank", "AAA"), q("Old Bank", "BBB"), q("Sample Broker", "CCC")},
			renames: RenameTable{"Old Bank": "Example Bank"},
			want:    Unmatched{SharedAccounts: []string{"Example Bank", "Old Bank"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Records{
				Quantities: tc.records,
				Prices:     []PriceRecord{{Time: at, Code: "AAA", Price: dec(t, "100")}},
				Rates:      []Rate{{Time: at, Rate: dec(t, "110")}},
			}
			p := plan(r, testAccounts, testDefinitions, tc.renames)
			if !reflect.DeepEqual(p.Unmatched, tc.want) {
				t.Errorf("Unmatched = %+v, want %+v", p.Unmatched, tc.want)
			}
			if p.Holdings != nil || p.Prices != nil || p.Rates != nil || p.Skipped != nil {
				t.Errorf("plan = %+v, want no rows", p)
			}
		})
	}
}

func TestPlanSkippedPrices(t *testing.T) {
	at := utc(2021, 2, 1, 0, 0, 0)
	r := Records{
		Quantities: []QuantityRecord{{Time: at, Account: "Example Bank", Code: "AAA", Quantity: dec(t, "4")}},
		Prices: []PriceRecord{
			{Time: at, Code: "AAA", Price: dec(t, "100")},
			{Time: at, Code: "QQQ", Price: dec(t, "300")},
			{Time: at, Code: "BBB", Price: dec(t, "200"), BaseAsset: "CCC"},
			{Time: at, Code: "CCC", Price: dec(t, "150"), BaseAsset: "RRR"},
			{Time: at.AddDate(0, 0, 1), Code: "AAA", Price: dec(t, "110"), BaseAsset: "AAA"},
		},
	}
	p := plan(r, testAccounts, testDefinitions, nil)

	if !p.Unmatched.Empty() {
		t.Fatalf("Unmatched = %+v, want none", p.Unmatched)
	}
	wantSkipped := []SkippedPrice{
		{Record: r.Prices[3], Reason: SkipUnmatchedBaseAsset},
		{Record: r.Prices[1], Reason: SkipUnmatchedCode},
		{Record: r.Prices[4], Reason: SkipBaseAssetItself},
	}
	if !reflect.DeepEqual(p.Skipped, wantSkipped) {
		t.Errorf("Skipped = %+v, want %+v", p.Skipped, wantSkipped)
	}
	wantPrices := []PriceRow{
		{AssetID: 10, On: day(2021, 2, 1), Price: dec(t, "100")},
		{AssetID: 11, On: day(2021, 2, 1), Price: dec(t, "200"), BaseID: 12},
	}
	if !reflect.DeepEqual(p.Prices, wantPrices) {
		t.Errorf("Prices = %+v, want %+v", p.Prices, wantPrices)
	}
	wantHoldings := []HoldingRow{{AccountID: 1, AssetID: 10, On: day(2021, 2, 1), Quantity: dec(t, "4")}}
	if !reflect.DeepEqual(p.Holdings, wantHoldings) {
		t.Errorf("Holdings = %+v, want %+v", p.Holdings, wantHoldings)
	}
}

func TestPlanMultipliesPriceByUnitSize(t *testing.T) {
	definitions := []asset.AssetDefinition{
		{ID: 20, Code: "FUND", PriceUnitSize: 10000},
		{ID: 21, Code: "STOCK", PriceUnitSize: 1},
	}
	at := utc(2021, 2, 1, 0, 0, 0)
	for _, tc := range []struct {
		name   string
		record PriceRecord
		want   PriceRow
	}{
		{"size 10000", PriceRecord{Code: "FUND", Price: dec(t, "1.2345")}, PriceRow{AssetID: 20, Price: dec(t, "12345")}},
		{"size 1", PriceRecord{Code: "STOCK", Price: dec(t, "1.2345")}, PriceRow{AssetID: 21, Price: dec(t, "1.2345")}},
		{"every digit stays", PriceRecord{Code: "FUND", Price: dec(t, "0.30000000000000004")}, PriceRow{AssetID: 20, Price: dec(t, "3000.0000000000004")}},
		{"estimated price of size 10000", PriceRecord{Code: "FUND", Price: dec(t, "1.2345"), BaseAsset: "STOCK"}, PriceRow{AssetID: 20, Price: dec(t, "12345"), BaseID: 21}},
		{"the size of the base asset does not count", PriceRecord{Code: "STOCK", Price: dec(t, "1.2345"), BaseAsset: "FUND"}, PriceRow{AssetID: 21, Price: dec(t, "1.2345"), BaseID: 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.record.Time = at
			p := plan(Records{Prices: []PriceRecord{tc.record}}, testAccounts, definitions, nil)
			if len(p.Prices) != 1 {
				t.Fatalf("Prices = %+v, want one row", p.Prices)
			}
			got := p.Prices[0]
			if got.AssetID != tc.want.AssetID || got.BaseID != tc.want.BaseID || !got.Price.Equal(tc.want.Price) {
				t.Errorf("price row = %+v, want %+v", got, tc.want)
			}
		})
	}
}
