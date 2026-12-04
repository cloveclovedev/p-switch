package asset

import (
	"crypto/rand"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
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

// listRow returns the row of the list that shows name, or "" when the list
// shows no such row.
func (p *accountPages) listRow(t *testing.T, name string) string {
	t.Helper()
	rec := p.get(t, "/accounts")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /accounts = %d, want %d", rec.Code, http.StatusOK)
	}
	for _, row := range strings.Split(rec.Body.String(), "<tr")[1:] {
		if strings.Contains(row, ">"+name+"<") {
			return row
		}
	}
	return ""
}

// act posts an empty form to path.
func (p *accountPages) act(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, req)
	return rec
}

// deleteForm finds a form that posts to a delete path.
var deleteForm = regexp.MustCompile(`<form[^>]*action="[^"]*/delete"`)

// checkDeleteLink checks that the list at listPath holds no form that deletes,
// and that row links to the confirmation page at confirmPath.
func (p *accountPages) checkDeleteLink(t *testing.T, listPath, row, confirmPath string) {
	t.Helper()
	if form := deleteForm.FindString(p.get(t, listPath).Body.String()); form != "" {
		t.Errorf("list %s holds %q, want no form that deletes", listPath, form)
	}
	if !strings.Contains(row, `href="`+confirmPath+`"`) {
		t.Errorf("row = %q, want the link to %s", row, confirmPath)
	}
}

// checkConfirmation checks the confirmation page at path: it shows each of
// wants, holds one form that posts to path, and links back to listPath with
// the text backLabel. The navigation of the layout also links to listPath, so
// the check includes the text.
func (p *accountPages) checkConfirmation(t *testing.T, path, listPath, backLabel string, wants ...string) {
	t.Helper()
	rec := p.get(t, path)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want %d", path, rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	wants = append(wants, `method="post" action="`+path+`"`, `href="`+listPath+`">`+backLabel+`</a>`)
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
	if n := strings.Count(body, "<form"); n != 1 {
		t.Errorf("body holds %d forms, want 1", n)
	}
}

func editPath(id int64) string { return "/accounts/" + strconv.FormatInt(id, 10) }

const (
	emptyName      = "表示用の名前を入力してください。"
	takenName      = "この表示用の名前は、ほかの口座が使っています。"
	wrongMethod    = "更新方法は自動取得か手動入力から選んでください。"
	longName       = "表示用の名前は200文字以内にしてください。"
	wrongCharacter = "表示用の名前に使えない文字があります。"
	stateInUse     = ">使っている</td>"
	stateNotInUse  = ">使っていない</td>"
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
		if got, want := p.rows(t), []Account{{ID: id, Name: "Sample Bank", UpdateMethod: UpdateAutomatic, InUse: true}}; !slices.Equal(got, want) {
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

	t.Run("not in use and in use again", func(t *testing.T) {
		id := p.register(t, "Retired Account", UpdateManual)
		if row := p.listRow(t, "Retired Account"); !strings.Contains(row, stateInUse) || !strings.Contains(row, `action="`+editPath(id)+`/not-in-use"`) {
			t.Errorf("row = %q, want the state in use and the form to mark it as not in use", row)
		}

		checkSaved(t, p.act(t, editPath(id)+"/not-in-use"))
		row := p.listRow(t, "Retired Account")
		if !strings.Contains(row, stateNotInUse) || !strings.Contains(row, `action="`+editPath(id)+`/in-use"`) {
			t.Errorf("row = %q, want the state not in use and the form to mark it as in use", row)
		}
		got, err := NewStore(p.db).Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if want := (Account{ID: id, Name: "Retired Account", UpdateMethod: UpdateManual}); got != want {
			t.Errorf("account = %v, want %v", got, want)
		}

		checkSaved(t, p.act(t, editPath(id)+"/in-use"))
		if row := p.listRow(t, "Retired Account"); !strings.Contains(row, stateInUse) {
			t.Errorf("row = %q, want the state in use", row)
		}
	})

	t.Run("edit keeps the state", func(t *testing.T) {
		id := p.register(t, "Paused Account", UpdateManual)
		checkSaved(t, p.act(t, editPath(id)+"/not-in-use"))
		checkSaved(t, p.post(t, editPath(id), "Paused Account 2", string(UpdateManual)))
		if row := p.listRow(t, "Paused Account 2"); !strings.Contains(row, stateNotInUse) {
			t.Errorf("row = %q, want the state not in use", row)
		}
	})

	t.Run("delete", func(t *testing.T) {
		kept := p.register(t, "Kept Account", UpdateManual)
		id := p.register(t, "Deleted Account", UpdateAutomatic)
		p.checkDeleteLink(t, "/accounts", p.listRow(t, "Deleted Account"), editPath(id)+"/delete")
		before := p.rows(t)

		p.checkConfirmation(t, editPath(id)+"/delete", "/accounts", "口座の一覧に戻る", "口座を削除する", ">Deleted Account<")
		if got := p.rows(t); !slices.Equal(got, before) {
			t.Errorf("rows after GET = %v, want %v", got, before)
		}

		checkSaved(t, p.act(t, editPath(id)+"/delete"))
		if row := p.listRow(t, "Deleted Account"); row != "" {
			t.Errorf("row = %q, want no row", row)
		}
		if _, err := NewStore(p.db).Get(t.Context(), id); err != ErrNotFound {
			t.Errorf("get the deleted account: error = %v, want %v", err, ErrNotFound)
		}
		want := slices.DeleteFunc(slices.Clone(before), func(a Account) bool { return a.ID == id })
		if got := p.rows(t); !slices.Equal(got, want) || !slices.ContainsFunc(got, func(a Account) bool { return a.ID == kept }) {
			t.Errorf("rows = %v, want %v", got, want)
		}
	})

	t.Run("unknown id", func(t *testing.T) {
		for _, path := range []string{"/accounts/999999/edit", "/accounts/abc/edit", "/accounts/0/edit",
			"/accounts/999999/delete", "/accounts/abc/delete", "/accounts/0/delete"} {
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
		for _, id := range []string{"999999", "abc", "0"} {
			for _, action := range []string{"not-in-use", "in-use", "delete"} {
				path := "/accounts/" + id + "/" + action
				if rec := p.act(t, path); rec.Code != http.StatusNotFound {
					t.Errorf("POST %s = %d, want %d", path, rec.Code, http.StatusNotFound)
				}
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
