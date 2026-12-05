package monitor

import (
	"crypto/rand"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// jobRunsPage is the page of the run records on a migrated PostgreSQL.
type jobRunsPage struct {
	db  *sql.DB
	mux *http.ServeMux
}

func newJobRunsPage(t *testing.T) *jobRunsPage {
	t.Helper()
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mux := http.NewServeMux()
	NewHandler(db).Routes(mux)
	return &jobRunsPage{db: db, mux: mux}
}

// insert saves run with SQL. An empty reason is NULL.
func (p *jobRunsPage) insert(t *testing.T, run Run) {
	t.Helper()
	var reason any
	if run.FailureReason != "" {
		reason = run.FailureReason
	}
	_, err := p.db.ExecContext(t.Context(), `INSERT INTO job_runs
		(job_name, started_at, ended_at, result, failure_reason) VALUES ($1, $2, $3, $4, $5)`,
		run.JobName, run.StartedAt, run.EndedAt, run.Result, reason)
	if err != nil {
		t.Fatal(err)
	}
}

// show answers GET /job-runs, checks the status 200, and returns the body.
func (p *jobRunsPage) show(t *testing.T) string {
	t.Helper()
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/job-runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /job-runs = %d, want %d:\n%s", rec.Code, http.StatusOK, rec.Body)
	}
	if got, want := rec.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	return rec.Body.String()
}

var rowPattern = regexp.MustCompile(`(?s)<tr role="row" class="border-b max-sm:flex.*?</tr>`)
var tagPattern = regexp.MustCompile(`<[^>]*>`)

// rows returns the cells of each row of the table on body, without the tags.
// A row can have fewer cells than the table, so that a test reports it.
func rows(body string) [][]string {
	var rows [][]string
	for _, row := range rowPattern.FindAllString(body, -1) {
		// The cells end with </td>, and the end of the row follows them.
		parts := strings.Split(row, "</td>")
		var cells []string
		for _, cell := range parts[:len(parts)-1] {
			cells = append(cells, tagPattern.ReplaceAllString(cell, ""))
		}
		rows = append(rows, cells)
	}
	return rows
}

// at returns the time in UTC on 2026-03-10 at h:m:s.
func at(h, m, s int) time.Time {
	return time.Date(2026, 3, 10, h, m, s, 0, time.UTC)
}

func TestJobRunsPage_ShowsLastRunOfEachJob(t *testing.T) {
	p := newJobRunsPage(t)
	// The rows go in out of order, so that the order of id does not decide.
	for _, run := range []Run{
		{JobName: "example-prices", StartedAt: at(1, 0, 0), EndedAt: at(1, 0, 4), Result: ResultFailure, FailureReason: "example timeout"},
		{JobName: "example-prices", StartedAt: at(3, 0, 0), EndedAt: at(3, 0, 7), Result: ResultSuccess},
		{JobName: "example-balances", StartedAt: at(5, 15, 0), EndedAt: at(5, 15, 30), Result: ResultFailure, FailureReason: "example refused"},
		{JobName: "example-prices", StartedAt: at(2, 0, 0), EndedAt: at(2, 0, 2), Result: ResultFailure, FailureReason: "example old error"},
		{JobName: "example-balances", StartedAt: at(4, 15, 0), EndedAt: at(4, 15, 9), Result: ResultSuccess},
		{JobName: "example-balances", StartedAt: at(6, 15, 0), EndedAt: at(6, 15, 3), Result: ResultSuccess},
	} {
		p.insert(t, run)
	}

	got := rows(p.show(t))
	want := [][]string{
		{"example-balances", "2026-03-10 15:15:00", "2026-03-10 15:15:03", "成功", ""},
		{"example-prices", "2026-03-10 12:00:00", "2026-03-10 12:00:07", "成功", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	for i := range want {
		if !slices.Equal(got[i], want[i]) {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestJobRunsPage_SameStartShowsRunSavedLast(t *testing.T) {
	p := newJobRunsPage(t)
	p.insert(t, Run{JobName: "example-prices", StartedAt: at(1, 0, 0), EndedAt: at(1, 0, 1), Result: ResultSuccess})
	p.insert(t, Run{JobName: "example-prices", StartedAt: at(1, 0, 0), EndedAt: at(1, 0, 2),
		Result: ResultFailure, FailureReason: "example saved last"})

	got := rows(p.show(t))
	if len(got) != 1 || len(got[0]) != 5 || got[0][3] != "失敗" || got[0][4] != "example saved last" {
		t.Errorf("rows = %q, want one row of the run saved last", got)
	}
}

func TestJobRunsPage_ShowsReasonOfFailure(t *testing.T) {
	p := newJobRunsPage(t)
	p.insert(t, Run{JobName: "example-prices", StartedAt: at(1, 0, 0), EndedAt: at(1, 0, 1), Result: ResultSuccess})
	p.insert(t, Run{JobName: "example-prices", StartedAt: at(2, 0, 0), EndedAt: at(2, 0, 1),
		Result: ResultFailure, FailureReason: `example <script>alert("x")</script> & more`})

	body := p.show(t)
	if strings.Contains(body, "<script>") {
		t.Errorf("body = %q, want the reason escaped", body)
	}
	if want := "example &lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; more"; !strings.Contains(body, want) {
		t.Errorf("body = %q, want %q in it", body, want)
	}
	got := rows(body)
	if len(got) != 1 || len(got[0]) != 5 || got[0][3] != "失敗" {
		t.Errorf("rows = %q, want one row with the result 失敗", got)
	}
}

func TestJobRunsPage_TimesInJapan(t *testing.T) {
	p := newJobRunsPage(t)
	p.insert(t, Run{JobName: "example-prices", StartedAt: at(15, 30, 0), EndedAt: at(15, 31, 5), Result: ResultSuccess})

	got := rows(p.show(t))
	if len(got) != 1 || len(got[0]) != 5 || got[0][1] != "2026-03-11 00:30:00" || got[0][2] != "2026-03-11 00:31:05" {
		t.Errorf("rows = %q, want the start 2026-03-11 00:30:00 and the end 2026-03-11 00:31:05", got)
	}
}

func TestJobRunsPage_NoRunRecord(t *testing.T) {
	p := newJobRunsPage(t)
	body := p.show(t)
	if !strings.Contains(body, "まだ実行の記録がありません。") {
		t.Errorf("body = %q, want the sentence of no run record", body)
	}
	if strings.Contains(body, "<table") {
		t.Errorf("body = %q, want no table", body)
	}
}

func TestJobRunsPage_DatabaseError(t *testing.T) {
	p := newJobRunsPage(t)
	p.db.Close()
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/job-runs", nil))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "sql") {
		t.Errorf("GET /job-runs = %d, %q, want %d and no cause", rec.Code, rec.Body, http.StatusInternalServerError)
	}
}
