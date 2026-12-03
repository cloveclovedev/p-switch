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
	if a != (Account{ID: 7, Name: "Name", UpdateMethod: UpdateManual}) {
		t.Errorf("account = %+v, want the trimmed name", a)
	}
}
