package asset

import (
	"strings"
	"testing"
	"unicode"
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
		Currency: "EUR", Source: "unknown",
	}.Definition()
	if errs != nil {
		t.Fatalf("errors = %v, want none", errs)
	}
	want := AssetDefinition{Name: "Name", Code: "AB-C1", Kind: KindCrypto, PriceMethod: PriceExchange}
	if d != want {
		t.Errorf("definition = %+v, want %+v", d, want)
	}
}

func TestAssetInput_NamesEveryWrongField(t *testing.T) {
	_, errs := AssetInput{PriceMethod: "source"}.Definition()
	for _, field := range []string{FieldName, FieldCode, FieldKind, FieldCurrency, FieldSource} {
		if errs[field] == "" {
			t.Errorf("errors = %v, want an error of %s", errs, field)
		}
	}
	if errs[FieldPriceMethod] != "" {
		t.Errorf("errors = %v, want no error of the method", errs)
	}
}

func TestAssetInput_CashWithAnyMethod(t *testing.T) {
	// Cash needs the fixed price, so the kind is wrong also with another
	// wrong method, and Definition names both fields at once.
	_, errs := AssetInput{Name: "Cash", Code: "JPY", Kind: "cash", PriceMethod: "fixed", Currency: "JPY"}.Definition()
	if errs[FieldKind] == "" || errs[FieldPriceMethod] == "" {
		t.Errorf("errors = %v, want errors of the kind and the method", errs)
	}
}
