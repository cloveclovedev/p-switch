package asset

import (
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/shopspring/decimal"
)

func TestAccountInput_TrimsEveryWhiteSpace(t *testing.T) {
	// The constraint accounts_name_trimmed refuses the same characters.
	var spaces strings.Builder
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if unicode.IsSpace(r) {
			spaces.WriteRune(r)
		}
	}
	a, errs := AccountInput{Name: spaces.String() + "Name" + spaces.String(), UpdateMethod: "manual"}.Account(7)
	if errs != nil {
		t.Fatalf("errors = %v, want none", errs)
	}
	if a != (Account{ID: 7, Name: "Name", UpdateMethod: UpdateManual, InUse: true}) {
		t.Errorf("account = %+v, want the trimmed name", a)
	}
}

func TestAccountInput_LimitsNameLength(t *testing.T) {
	// The limit counts characters, not bytes, and the trim comes first.
	name := " " + strings.Repeat("口", MaxNameLength) + " "
	if _, errs := (AccountInput{Name: name, UpdateMethod: "manual"}).Account(1); errs != nil {
		t.Errorf("errors = %v for %d characters, want none", errs, MaxNameLength)
	}
	if _, errs := (AccountInput{Name: name + "口", UpdateMethod: "manual"}).Account(1); errs[FieldName] == "" {
		t.Errorf("errors = %v for %d characters, want an error of the name", errs, MaxNameLength+1)
	}
}

func TestAssetInput_Definition(t *testing.T) {
	// The code turns only English letters to upper case, and the trim uses the
	// same characters as the account name.
	d, errs := AssetInput{
		Name: "　Name ", Code: " ab-c1　", Kind: "crypto", PriceMethod: "exchange",
		Currency: "EUR", Source: "unknown", UnitSize: " 10000 ",
	}.Definition()
	if errs != nil {
		t.Fatalf("errors = %v, want none", errs)
	}
	want := AssetDefinition{Name: "Name", Code: "AB-C1", Kind: KindCrypto, PriceMethod: PriceExchange, PriceUnitSize: 10000}
	if d != want {
		t.Errorf("definition = %+v, want %+v", d, want)
	}
}

func TestAssetInput_NamesEveryWrongField(t *testing.T) {
	_, errs := AssetInput{PriceMethod: "source"}.Definition()
	for _, field := range []string{FieldName, FieldCode, FieldKind, FieldCurrency, FieldSource, FieldUnitSize} {
		if errs[field] == "" {
			t.Errorf("errors = %v, want an error of %s", errs, field)
		}
	}
	if errs[FieldPriceMethod] != "" {
		t.Errorf("errors = %v, want no error of the method", errs)
	}
}

func TestAssetInput_Cash(t *testing.T) {
	// The fixed price keeps only the currency.
	d, errs := AssetInput{
		Name: "Cash", Code: " jpy ", Kind: "cash", PriceMethod: "fixed", Currency: "JPY", Source: "yahoo_finance", UnitSize: "1",
	}.Definition()
	if errs != nil {
		t.Fatalf("errors = %v, want none", errs)
	}
	want := AssetDefinition{Name: "Cash", Code: "JPY", Kind: KindCash, PriceMethod: PriceFixed, Currency: CurrencyJPY, PriceUnitSize: 1}
	if d != want {
		t.Errorf("definition = %+v, want %+v", d, want)
	}
}

func TestAssetInput_RulesOfCash(t *testing.T) {
	cash := AssetInput{Name: "Cash", Code: "JPY", Kind: "cash", PriceMethod: "fixed", Currency: "JPY", UnitSize: "1"}
	tests := []struct {
		name  string
		in    AssetInput
		field string
	}{
		{"fixed with stock", AssetInput{Name: "Stock", Code: "JPY", Kind: "stock", PriceMethod: "fixed", Currency: "JPY", UnitSize: "1"}, FieldPriceMethod},
		{"fixed with other", AssetInput{Name: "Other", Code: "EX01", Kind: "other", PriceMethod: "fixed", Currency: "USD", UnitSize: "1"}, FieldPriceMethod},
		{"cash with exchange", AssetInput{Name: "Cash", Code: "JPY", Kind: "cash", PriceMethod: "exchange", UnitSize: "1"}, FieldPriceMethod},
		{"cash with source", AssetInput{Name: "Cash", Code: "JPY", Kind: "cash", PriceMethod: "source", Currency: "JPY", Source: "yahoo_finance", UnitSize: "1"}, FieldPriceMethod},
		{"cash with manual", AssetInput{Name: "Cash", Code: "JPY", Kind: "cash", PriceMethod: "manual", Currency: "JPY", UnitSize: "1"}, FieldPriceMethod},
		{"cash with USD code and JPY", AssetInput{Name: "Cash", Code: "USD", Kind: "cash", PriceMethod: "fixed", Currency: "JPY", UnitSize: "1"}, FieldCode},
		{"cash with another code", AssetInput{Name: "Cash", Code: "EUR", Kind: "cash", PriceMethod: "fixed", Currency: "USD", UnitSize: "1"}, FieldCode},
		{"fixed without currency", AssetInput{Name: "Cash", Code: "JPY", Kind: "cash", PriceMethod: "fixed", UnitSize: "1"}, FieldCurrency},
		{"fixed with EUR", AssetInput{Name: "Cash", Code: "EUR", Kind: "cash", PriceMethod: "fixed", Currency: "EUR", UnitSize: "1"}, FieldCurrency},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, errs := tt.in.Definition()
			if len(errs) != 1 || errs[tt.field] == "" {
				t.Errorf("errors = %v, want only an error of %s", errs, tt.field)
			}
		})
	}
	if _, errs := cash.Definition(); errs != nil {
		t.Errorf("errors = %v for %+v, want none", errs, cash)
	}
}

func TestAssetInput_CashCodeWithAnotherMethod(t *testing.T) {
	// Rule 3 does not wait for the method fixed, so the page names both fields.
	_, errs := AssetInput{Name: "Cash", Code: "USD", Kind: "cash", PriceMethod: "manual", Currency: "JPY", UnitSize: "1"}.Definition()
	if len(errs) != 2 || errs[FieldPriceMethod] == "" || errs[FieldCode] == "" {
		t.Errorf("errors = %v, want errors of the method and the code", errs)
	}
}

func TestAssetInput_RulesOfCashNeedARightKind(t *testing.T) {
	// A wrong kind names only the kind, not the method fixed.
	_, errs := AssetInput{Name: "Unknown", Code: "JPY", Kind: "commodity", PriceMethod: "fixed", Currency: "JPY", UnitSize: "1"}.Definition()
	if len(errs) != 1 || errs[FieldKind] == "" {
		t.Errorf("errors = %v, want only an error of the kind", errs)
	}
}

func TestAssetInput_UnitSize(t *testing.T) {
	stock := AssetInput{Name: "Stock", Code: "EX01", Kind: "stock", PriceMethod: "manual", Currency: "JPY"}
	for _, s := range []string{"1", "10000", " 10000 ", "0010", "0000010000",
		strings.Repeat("0", 100) + strings.Repeat("9", MaxUnitSizeDigits)} {
		in := stock
		in.UnitSize = s
		d, errs := in.Definition()
		if errs != nil {
			t.Errorf("errors = %v for %q, want none", errs, s)
			continue
		}
		if want, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); d.PriceUnitSize != want {
			t.Errorf("price unit size = %d for %q, want %d", d.PriceUnitSize, s, want)
		}
	}
	for _, s := range []string{"", " ", "0", "00", "-1", "+1", "1.5", "1e3", "1,000", "abc", "１００", "1 0",
		"1" + strings.Repeat("0", MaxUnitSizeDigits)} {
		in := stock
		in.UnitSize = s
		if _, errs := in.Definition(); len(errs) != 1 || errs[FieldUnitSize] == "" {
			t.Errorf("errors = %v for %q, want only an error of the price unit size", errs, s)
		}
	}
}

func TestAssetInput_UnitSizeOfFixed(t *testing.T) {
	cash := AssetInput{Name: "Cash", Code: "JPY", Kind: "cash", PriceMethod: "fixed", Currency: "JPY", UnitSize: "10000"}
	if _, errs := cash.Definition(); len(errs) != 1 || errs[FieldUnitSize] == "" {
		t.Errorf("errors = %v, want only an error of the price unit size", errs)
	}
	// Only the method fixed needs 1.
	for _, in := range []AssetInput{
		{Name: "Fund", Code: "EX01", Kind: "mixed", PriceMethod: "source", Currency: "JPY", Source: "mufg_fund_api", UnitSize: "10000"},
		{Name: "Coin", Code: "EX02", Kind: "crypto", PriceMethod: "exchange", UnitSize: "10000"},
	} {
		if _, errs := in.Definition(); errs != nil {
			t.Errorf("errors = %v for %+v, want none", errs, in)
		}
	}
}

func TestHoldingsInput_Records(t *testing.T) {
	on := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	assets := []AssetDefinition{{ID: 3}, {ID: 5}, {ID: 8}, {ID: 9}}
	held := []Holding{{AssetID: 3, Quantity: decimal.RequireFromString("1.5")}, {AssetID: 5, Quantity: decimal.RequireFromString("2")},
		{AssetID: 9, Quantity: decimal.RequireFromString("4")}}
	// The quantity held of 5 changed after the page showed 1. The page did
	// not list 9.
	shown := map[int64]string{3: "1.5", 5: "1"}
	in := HoldingsInput{Shown: shown, Quantities: map[int64]string{3: " 1.50 ", 5: "0"}, Asset: " 8 ", Quantity: " 0.000000000000000000001 "}
	records, errs := in.Records(7, on, held, assets)
	if errs != nil {
		t.Fatalf("errors = %v, want none", errs)
	}
	want := []HoldingRecord{
		{AccountID: 7, AssetID: 5, HeldOn: on, Quantity: decimal.Zero},
		{AccountID: 7, AssetID: 8, HeldOn: on, Quantity: decimal.RequireFromString("0.000000000000000000001")},
	}
	if len(records) != len(want) {
		t.Fatalf("records = %+v, want %+v", records, want)
	}
	for i, r := range records {
		w := want[i]
		if r.AccountID != w.AccountID || r.AssetID != w.AssetID || !r.HeldOn.Equal(w.HeldOn) || !r.Quantity.Equal(w.Quantity) {
			t.Errorf("record %d = %+v, want %+v", i, r, w)
		}
	}
	for _, q := range []string{"0", "-0", "+1.5", strings.Repeat("9", MaxQuantityLength)} {
		if _, errs := (HoldingsInput{Shown: shown, Quantities: map[int64]string{3: q, 5: "1"}}).Records(7, on, held, assets); errs != nil {
			t.Errorf("errors = %v for the quantity %q, want none", errs, q)
		}
	}

	// The page showed 1 for 5, so 1 is no change, though 2 is held now.
	if records, errs := (HoldingsInput{Shown: shown, Quantities: map[int64]string{3: "1.5", 5: "1.000"}}).Records(7, on, held, assets); errs != nil || len(records) != 0 {
		t.Errorf("records = %+v, errors = %v, want none for no change", records, errs)
	}

	_, errs = HoldingsInput{Shown: shown, Quantities: map[int64]string{3: "1,000"}, Asset: "5", Quantity: "-1"}.Records(7, on, held, assets)
	for _, field := range []string{QuantityField(3), QuantityField(5), FieldAsset, FieldQuantity} {
		if errs[field] == "" {
			t.Errorf("errors = %v, want an error of %s", errs, field)
		}
	}
	for _, asset := range []string{"4", "9"} {
		_, errs = HoldingsInput{Shown: shown, Quantities: map[int64]string{3: "1.5", 5: "1"}, Asset: asset, Quantity: "1"}.Records(7, on, held, assets)
		if len(errs) != 1 || errs[FieldAsset] == "" {
			t.Errorf("errors = %v for the asset %s, want only an error of the asset", errs, asset)
		}
	}
	_, errs = HoldingsInput{Shown: map[int64]string{4: "1", 3: "1,5"}, Quantities: map[int64]string{4: "2", 3: "2"}}.Records(7, on, held, assets)
	if len(errs) != 2 || errs[QuantityField(4)] == "" || errs[QuantityField(3)] == "" {
		t.Errorf("errors = %v, want errors of an unknown asset and a wrong shown quantity", errs)
	}
}

func TestHoldingsByDay(t *testing.T) {
	d := func(s string) time.Time {
		on, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	record := func(account, asset int64, heldOn, quantity string) DayHolding {
		return DayHolding{AccountID: account, AssetID: asset, HeldOn: d(heldOn), Quantity: decimal.RequireFromString(quantity)}
	}
	// The records of three account and asset runs, in the order of the store.
	records := []DayHolding{
		// A run with a record before from and records inside the period.
		record(1, 1, "2020-01-01", "1"),
		record(1, 1, "2020-01-03", "2"),
		record(1, 1, "2020-01-05", "0"),
		// A run that starts inside the period.
		record(1, 2, "2020-01-04", "3"),
		// A run of a second account with the same asset, on from.
		record(2, 1, "2020-01-02", "4"),
	}
	// held is "account/asset=quantity@date" for each holding of a day.
	held := func(holdings []DayHolding) string {
		var parts []string
		for _, h := range holdings {
			parts = append(parts, strconv.FormatInt(h.AccountID, 10)+"/"+strconv.FormatInt(h.AssetID, 10)+
				"="+h.Quantity.String()+"@"+h.HeldOn.Format(time.DateOnly))
		}
		return strings.Join(parts, " ")
	}
	for _, tc := range []struct {
		name     string
		from, to string
		records  []DayHolding
		want     []string
	}{
		{"every run", "2020-01-02", "2020-01-06", records, []string{
			"1/1=1@2020-01-01 2/1=4@2020-01-02",
			"1/1=2@2020-01-03 2/1=4@2020-01-02",
			"1/1=2@2020-01-03 1/2=3@2020-01-04 2/1=4@2020-01-02",
			"1/1=0@2020-01-05 1/2=3@2020-01-04 2/1=4@2020-01-02",
			"1/1=0@2020-01-05 1/2=3@2020-01-04 2/1=4@2020-01-02",
		}},
		{"from equal to to", "2020-01-04", "2020-01-04", records, []string{
			"1/1=2@2020-01-03 1/2=3@2020-01-04 2/1=4@2020-01-02",
		}},
		{"days before every record", "2019-12-30", "2019-12-31", records, []string{"", ""}},
		{"from after to", "2020-01-05", "2020-01-04", records, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			days := holdingsByDay(d(tc.from), d(tc.to), tc.records)
			if len(days) != len(tc.want) {
				t.Fatalf("holdingsByDay gave %d days, want %d", len(days), len(tc.want))
			}
			for i, w := range tc.want {
				if on := d(tc.from).AddDate(0, 0, i); !days[i].On.Equal(on) {
					t.Errorf("day %d is %v, want %v", i, days[i].On, on)
				}
				if got := held(days[i].Holdings); got != w {
					t.Errorf("holdings of %s = %q, want %q", days[i].On.Format(time.DateOnly), got, w)
				}
			}
		})
	}
}
