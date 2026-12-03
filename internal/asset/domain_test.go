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
