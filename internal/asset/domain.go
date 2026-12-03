// Package asset registers, edits, marks, and deletes the accounts.
package asset

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// UpdateMethod says how the holding records of an account become new.
type UpdateMethod string

// The update methods of an account.
const (
	UpdateAutomatic UpdateMethod = "automatic"
	UpdateManual    UpdateMethod = "manual"
)

// UpdateMethods lists the update methods in the order of the pages.
var UpdateMethods = []UpdateMethod{UpdateAutomatic, UpdateManual}

// Label is the word of the glossary for m.
func (m UpdateMethod) Label() string {
	switch m {
	case UpdateAutomatic:
		return "自動取得"
	case UpdateManual:
		return "手動入力"
	default:
		return string(m)
	}
}

// Account is one account.
type Account struct {
	ID           int64
	Name         string
	UpdateMethod UpdateMethod
	// InUse is false when the user marked the account as not in use.
	InUse bool
}

// The names of the fields of an account form.
const (
	FieldName         = "name"
	FieldUpdateMethod = "update_method"
)

// MaxNameLength is the most characters of a display name. It keeps the entry
// of the unique index of the name far below the limit of PostgreSQL.
const MaxNameLength = 200

// FieldErrors maps the name of a wrong field to its message for the user.
type FieldErrors map[string]string

// ErrNotFound means that no account has the id.
var ErrNotFound = errors.New("asset: account not found")

// errNameTaken means that another account has the display name.
var errNameTaken = errors.New("asset: display name taken")

// AccountInput is an account as the user entered it.
type AccountInput struct {
	Name         string
	UpdateMethod string
}

// Account returns the account that in describes, with id. The display name
// loses its surrounding spaces. InUse is true, as for a new account; an edit
// keeps the saved state. Every wrong field has an entry in the errors.
func (in AccountInput) Account(id int64) (Account, FieldErrors) {
	errs := FieldErrors{}
	a := Account{ID: id, Name: strings.TrimSpace(in.Name), UpdateMethod: UpdateMethod(in.UpdateMethod), InUse: true}
	switch {
	case a.Name == "":
		errs[FieldName] = "表示用の名前を入力してください。"
	case !utf8.ValidString(a.Name) || strings.ContainsRune(a.Name, 0):
		// PostgreSQL refuses text with these bytes.
		errs[FieldName] = "表示用の名前に使えない文字があります。"
	case utf8.RuneCountInString(a.Name) > MaxNameLength:
		errs[FieldName] = "表示用の名前は200文字以内にしてください。"
	}
	if a.UpdateMethod != UpdateAutomatic && a.UpdateMethod != UpdateManual {
		errs[FieldUpdateMethod] = "更新方法は自動取得か手動入力から選んでください。"
	}
	if len(errs) > 0 {
		return Account{}, errs
	}
	return a, nil
}
