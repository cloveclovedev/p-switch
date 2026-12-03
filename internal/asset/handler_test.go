package asset

import (
	"crypto/rand"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// accountPages serves the account pages on a migrated PostgreSQL.
type accountPages struct {
	db  *sql.DB
	mux *http.ServeMux
}

func newAccountPages(t *testing.T) *accountPages {
	t.Helper()
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mux := http.NewServeMux()
	NewHandler(db).Routes(mux)
	return &accountPages{db: db, mux: mux}
}

func (p *accountPages) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func (p *accountPages) post(t *testing.T, path, name, method string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{FieldName: {name}, FieldUpdateMethod: {method}}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, req)
	return rec
}

// rows returns every account in the order of id.
func (p *accountPages) rows(t *testing.T) []Account {
	t.Helper()
	accounts, err := NewStore(p.db).List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return accounts
}

// register saves an account through the page and returns its id.
func (p *accountPages) register(t *testing.T, name string, method UpdateMethod) int64 {
	t.Helper()
	checkSaved(t, p.post(t, "/accounts", name, string(method)))
	rows := p.rows(t)
	return rows[len(rows)-1].ID
}

func checkSaved(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/accounts" {
		t.Fatalf("status = %d, Location = %q, want %d to /accounts:\n%s",
			rec.Code, rec.Header().Get("Location"), http.StatusSeeOther, rec.Body)
	}
}

// checkRefused checks a 422 page that names the field with message and keeps
// the entered name.
func checkRefused(t *testing.T, rec *httptest.ResponseRecorder, message, enteredName string) {
	t.Helper()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
	body := rec.Body.String()
	for _, want := range []string{message, `value="` + enteredName + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
}

func editPath(id int64) string { return "/accounts/" + strconv.FormatInt(id, 10) }

const (
	emptyName      = "表示用の名前を入力してください。"
	takenName      = "この表示用の名前は、ほかの口座が使っています。"
	wrongMethod    = "更新方法は自動取得か手動入力から選んでください。"
	longName       = "表示用の名前は200文字以内にしてください。"
	wrongCharacter = "表示用の名前に使えない文字があります。"
)

func TestAccountPages(t *testing.T) {
	p := newAccountPages(t)

	t.Run("register and edit", func(t *testing.T) {
		id := p.register(t, "Example Securities", UpdateManual)
		if body := p.get(t, "/accounts").Body.String(); !strings.Contains(body, "Example Securities") || !strings.Contains(body, "手動入力") {
			t.Errorf("list = %q, want the new account", body)
		}
		edit := p.get(t, editPath(id)+"/edit")
		if edit.Code != http.StatusOK || !strings.Contains(edit.Body.String(), `value="Example Securities"`) {
			t.Errorf("edit page = %d, %q, want the saved values", edit.Code, edit.Body)
		}

		checkSaved(t, p.post(t, editPath(id), "Sample Bank", string(UpdateAutomatic)))
		list := p.get(t, "/accounts")
		if body := list.Body.String(); list.Code != http.StatusOK || !strings.Contains(body, "Sample Bank") || strings.Contains(body, "Example Securities") {
			t.Errorf("list = %d, %q, want only the new name", list.Code, body)
		}
		if got, want := p.rows(t), []Account{{ID: id, Name: "Sample Bank", UpdateMethod: UpdateAutomatic}}; !slices.Equal(got, want) {
			t.Errorf("rows = %v, want %v", got, want)
		}
	})

	t.Run("name of another account", func(t *testing.T) {
		p.register(t, "Taken Name", UpdateManual)
		other := p.register(t, "Other Name", UpdateManual)
		before := p.rows(t)

		checkRefused(t, p.post(t, "/accounts", "Taken Name", string(UpdateAutomatic)), takenName, "Taken Name")
		checkRefused(t, p.post(t, editPath(other), "Taken Name", string(UpdateAutomatic)), takenName, "Taken Name")
		// The name equals the other one after the trim.
		checkRefused(t, p.post(t, "/accounts", "　Taken Name ", string(UpdateManual)), takenName, "　Taken Name ")
		if got := p.rows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("wrong fields", func(t *testing.T) {
		id := p.register(t, "Unchanged", UpdateManual)
		before := p.rows(t)
		tests := []struct {
			name, entered, method, message string
		}{
			{"empty name", "", string(UpdateManual), emptyName},
			{"only spaces", " \t　 ", string(UpdateManual), emptyName},
			{"another method", "New Name", "import", wrongMethod},
			{"no method", "New Name", "", wrongMethod},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				checkRefused(t, p.post(t, "/accounts", tt.entered, tt.method), tt.message, tt.entered)
				checkRefused(t, p.post(t, editPath(id), tt.entered, tt.method), tt.message, tt.entered)
			})
		}
		rec := p.post(t, "/accounts", "", "import")
		checkRefused(t, rec, emptyName, "")
		if !strings.Contains(rec.Body.String(), wrongMethod) {
			t.Errorf("body = %q, want both wrong fields", rec.Body)
		}
		if got := p.rows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})

	t.Run("names that PostgreSQL refuses", func(t *testing.T) {
		id := p.register(t, "Kept Name", UpdateManual)
		before := p.rows(t)
		tests := []struct {
			name, entered, message string
		}{
			{"too long", strings.Repeat("口", MaxNameLength+1), longName},
			{"NUL byte", "A\x00B", wrongCharacter},
			{"invalid UTF-8", "A\xffB", wrongCharacter},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				for _, path := range []string{"/accounts", editPath(id)} {
					rec := p.post(t, path, tt.entered, string(UpdateManual))
					if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), tt.message) {
						t.Errorf("POST %s = %d, %q, want %d and %q", path, rec.Code, rec.Body, http.StatusUnprocessableEntity, tt.message)
					}
				}
			})
		}
		// The longest name fits the unique index.
		p.register(t, strings.Repeat("口", MaxNameLength), UpdateManual)
		if got := p.rows(t); len(got) != len(before)+1 || !slices.Equal(got[:len(before)], before) {
			t.Errorf("rows = %v, want %v and the longest name", got, before)
		}
	})

	t.Run("surrounding spaces", func(t *testing.T) {
		id := p.register(t, " 　Trimmed Name\t", UpdateAutomatic)
		got, err := NewStore(p.db).Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != "Trimmed Name" {
			t.Errorf("name = %q, want %q", got.Name, "Trimmed Name")
		}
	})

	t.Run("unknown id", func(t *testing.T) {
		for _, path := range []string{"/accounts/999999/edit", "/accounts/abc/edit", "/accounts/0/edit"} {
			if rec := p.get(t, path); rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want %d", path, rec.Code, http.StatusNotFound)
			}
		}
		before := p.rows(t)
		for _, method := range []string{string(UpdateManual), "import"} {
			if rec := p.post(t, "/accounts/999999", "Unknown", method); rec.Code != http.StatusNotFound {
				t.Errorf("POST with %q = %d, want %d", method, rec.Code, http.StatusNotFound)
			}
		}
		if got := p.rows(t); !slices.Equal(got, before) {
			t.Errorf("rows = %v, want %v", got, before)
		}
	})
}

func TestAccountPages_NewFormIsEmpty(t *testing.T) {
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	NewHandler(nil).Routes(mux)
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/accounts/new", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	for _, want := range []string{"口座を登録する", "表示用の名前", "更新方法", "自動取得", "手動入力", `action="/accounts"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
	if strings.Contains(body, "checked") {
		t.Errorf("body = %q, want no chosen update method", body)
	}
}
