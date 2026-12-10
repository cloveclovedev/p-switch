// Package sample tests the sample data of the development environment in
// sample.sql, and the project name that scripts/lib/stack.sh gives to the
// local stack. The file sample.sql is read from the disk, so that no binary
// embeds it.
package sample

import (
	"crypto/rand"
	"database/sql"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/japantime"
)

// root is the root of the repository, relative to this directory.
const root = "../.."

// file is the sample data, relative to this directory.
const file = "sample.sql"

// readSample returns the content of the sample data file.
func readSample(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// withToday returns the sample data with the session setting sample.today set
// to today before it.
func withToday(sample, today string) string {
	return "SET sample.today = '" + today + "';\n" + sample
}

// start returns the settings of the user that owns the tables, on a new
// PostgreSQL with the migrations, and an open database for queries.
func start(t *testing.T) (config.Database, *sql.DB) {
	t.Helper()
	cfg := databasetest.StartMigratedOwner(t, rand.Text())
	db, err := database.Open(cfg, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return cfg, db
}

// tables are the queries of dump, one for each table. $1 is today. Each query
// names an account or an asset by its name or code, and a date by its offset
// from today, so that two loads on different days give the same rows.
var tables = map[string]string{
	"accounts": `SELECT name, update_method, in_use FROM accounts`,
	"asset_definitions": `SELECT a.name, a.code, a.kind, a.price_method, a.price_currency, a.price_source,
		b.code AS base, a.estimate_coefficient, $1::date - a.estimate_coefficient_changed_on AS changed,
		a.is_estimate, a.estimate_base_is_estimate, a.price_unit_size
		FROM asset_definitions a LEFT JOIN asset_definitions b ON b.id = a.estimate_base_id`,
	"holding_records": `SELECT ac.name, ad.code, $1::date - h.held_on AS held, h.quantity, h.record_method,
		h.recorded_at - ($1::date::timestamp AT TIME ZONE 'Asia/Tokyo') AS recorded
		FROM holding_records h JOIN accounts ac ON ac.id = h.account_id
		JOIN asset_definitions ad ON ad.id = h.asset_definition_id`,
	"prices": `SELECT ad.code, p.target_currency, $1::date - p.priced_on AS priced, p.value, p.currency,
		p.record_method, p.source, b.code AS base, p.estimate_coefficient,
		p.recorded_at - ($1::date::timestamp AT TIME ZONE 'Asia/Tokyo') AS recorded
		FROM prices p LEFT JOIN asset_definitions ad ON ad.id = p.asset_definition_id
		LEFT JOIN asset_definitions b ON b.id = p.estimate_base_id`,
	"job_runs": `SELECT job_name, result FROM job_runs`,
}

// dump returns every row of each table of tables as text, sorted, by the
// name of the table, with the dates as offsets from today.
func dump(t *testing.T, db *sql.DB, today string) map[string][]string {
	t.Helper()
	out := make(map[string][]string, len(tables))
	for name, query := range tables {
		rows, err := db.QueryContext(t.Context(), `SELECT r::text FROM (`+query+`) AS r ORDER BY 1`, todayArg(query, today)...)
		if err != nil {
			t.Fatalf("dump %s: %v", name, err)
		}
		lines := []string{}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		out[name] = lines
	}
	return out
}

// checkSameDump fails the test when got and want differ in a table.
func checkSameDump(t *testing.T, got, want map[string][]string) {
	t.Helper()
	for name := range tables {
		if len(got[name]) != len(want[name]) {
			t.Errorf("%s: %d rows, want %d", name, len(got[name]), len(want[name]))
			continue
		}
		for i := range want[name] {
			if got[name][i] != want[name][i] {
				t.Errorf("%s row %d = %s, want %s", name, i, got[name][i], want[name][i])
				break
			}
		}
	}
}

// todayArg returns today as the argument of query when query has the
// parameter $1, and no argument otherwise.
func todayArg(query, today string) []any {
	if strings.Contains(query, "$1") {
		return []any{today}
	}
	return nil
}

// queryOne returns the single value of query with the arguments args.
func queryOne[T any](t *testing.T, db *sql.DB, query string, args ...any) T {
	t.Helper()
	var v T
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func TestSample_TwoDaysGiveSameRowsWithDatesMoved(t *testing.T) {
	cfg, db := start(t)
	sample := readSample(t)

	const first, second = "2025-03-01", "2026-07-15"
	databasetest.Exec(t, cfg, withToday(sample, first))
	want := dump(t, db, first)
	databasetest.Exec(t, cfg, withToday(sample, second))
	got := dump(t, db, second)

	for _, name := range []string{"accounts", "asset_definitions", "holding_records", "prices"} {
		if len(want[name]) == 0 {
			t.Errorf("%s has no row after the load", name)
		}
	}
	checkSameDump(t, got, want)
	if newest := queryOne[time.Time](t, db, `SELECT max(priced_on) FROM prices`); newest.Format(time.DateOnly) != second {
		t.Errorf("newest price on %s, want %s", newest.Format(time.DateOnly), second)
	}
}

func TestSample_RemovesEarlierRowsAndUsesTodayInJapan(t *testing.T) {
	cfg, db := start(t)
	databasetest.Exec(t, cfg, `
		INSERT INTO accounts (name, update_method) VALUES ('earlier account', 'manual');
		INSERT INTO asset_definitions (name, code, kind, price_method, price_currency, is_estimate)
			VALUES ('earlier asset', 'EARLIER', 'stock', 'manual', 'JPY', false);
		INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
			SELECT ac.id, ad.id, '2020-01-01', 1, 'manual', now() FROM accounts ac, asset_definitions ad;
		INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
			SELECT id, '2020-01-01', 1, 'JPY', 'manual', now() FROM asset_definitions;
		INSERT INTO job_runs (job_name, started_at, ended_at, result) VALUES ('earlier job', now(), now(), 'success');`)

	before := japantime.Today()
	databasetest.Exec(t, cfg, readSample(t))
	after := japantime.Today()

	for name, query := range map[string]string{
		"accounts":          `SELECT count(*) FROM accounts WHERE name = 'earlier account'`,
		"asset_definitions": `SELECT count(*) FROM asset_definitions WHERE code = 'EARLIER'`,
		"holding_records":   `SELECT count(*) FROM holding_records WHERE held_on = '2020-01-01'`,
		"prices":            `SELECT count(*) FROM prices WHERE priced_on = '2020-01-01'`,
		"job_runs":          `SELECT count(*) FROM job_runs`,
	} {
		if n := queryOne[int](t, db, query); n != 0 {
			t.Errorf("%s: %d earlier rows after the load, want 0", name, n)
		}
	}
	newest := queryOne[time.Time](t, db, `SELECT max(priced_on) FROM prices`)
	if !newest.Equal(before) && !newest.Equal(after) {
		t.Errorf("newest price on %s, want today in Japan %s", newest.Format(time.DateOnly), after.Format(time.DateOnly))
	}
}

func TestSample_FailureInTheTransactionKeepsTheRows(t *testing.T) {
	cfg, db := start(t)
	sample := readSample(t)
	databasetest.Exec(t, cfg, withToday(sample, "2025-03-01"))
	want := dump(t, db, "2025-03-01")

	err := databasetest.ExecError(t, cfg, withToday(sample, "2026-07-15")+"\nSELECT 1 / 0;\n")
	if err == nil {
		t.Fatal("the load with a failing statement = nil, want an error")
	}
	checkSameDump(t, dump(t, db, "2025-03-01"), want)
}

// held is a query of the assets that are held today: the newest holding
// record of the asset in an account in use has a quantity above 0.
const held = `(SELECT asset_definition_id FROM (
		SELECT DISTINCT ON (h.account_id, h.asset_definition_id) h.asset_definition_id, h.quantity
		FROM holding_records h JOIN accounts ac ON ac.id = h.account_id WHERE ac.in_use
		ORDER BY h.account_id, h.asset_definition_id, h.held_on DESC) AS newest WHERE quantity > 0)`

// newestHolding is the date of the newest holding record of the account ac.
const newestHolding = `(SELECT max(held_on) FROM holding_records h WHERE h.account_id = ac.id)`

// contents are the items of the sample data. Each query returns true when
// the data holds the item. $1 is today. The days of the warnings are their
// default days: 2 and 35 for the holding records of an automatic and a
// manual account, 7 for a price, and 365 for a coefficient.
var contents = []struct{ item, query string }{
	{"exactly one manual account in use whose newest holding record is older than 35 days", `SELECT count(*) = 1
		FROM accounts ac WHERE ac.update_method = 'manual' AND ac.in_use AND ` + newestHolding + ` < $1::date - 35`},
	{"no automatic account in use whose newest holding record is older than 2 days", `SELECT NOT EXISTS (SELECT FROM accounts ac
		WHERE ac.update_method = 'automatic' AND ac.in_use AND ` + newestHolding + ` < $1::date - 2)`},
	{"exactly one held asset, not fixed, whose newest price is older than 7 days", `SELECT count(*) = 1
		FROM asset_definitions a WHERE a.price_method <> 'fixed' AND a.id IN ` + held + `
		AND (SELECT max(priced_on) FROM prices p WHERE p.asset_definition_id = a.id) < $1::date - 7`},
	{"exactly one held estimated asset whose coefficient is older than 365 days", `SELECT count(*) = 1
		FROM asset_definitions a WHERE a.price_method = 'estimate' AND a.id IN ` + held + `
		AND a.estimate_coefficient_changed_on < $1::date - 365`},
	{"an account of each update method with a recent holding record", `SELECT count(DISTINCT ac.update_method) = 2
		FROM accounts ac WHERE ac.in_use
		AND ` + newestHolding + ` >= $1::date - CASE ac.update_method WHEN 'automatic' THEN 2 ELSE 35 END`},
	{"an asset with a price of today", `SELECT EXISTS (SELECT FROM prices
		WHERE asset_definition_id IS NOT NULL AND priced_on = $1::date)`},
	{"at least three accounts", `SELECT count(*) >= 3 FROM accounts`},
	{"both update methods", `SELECT count(DISTINCT update_method) = 2 FROM accounts`},
	{"an asset in two accounts", `SELECT EXISTS (SELECT FROM holding_records
		GROUP BY asset_definition_id HAVING count(DISTINCT account_id) >= 2)`},
	{"every asset type", `SELECT count(DISTINCT kind) = 6 FROM asset_definitions`},
	{"a price in USD", `SELECT EXISTS (SELECT FROM prices WHERE asset_definition_id IS NOT NULL AND currency = 'USD')`},
	{"the rate of USD on each day of a price in USD", `SELECT NOT EXISTS (SELECT FROM prices p
		WHERE p.asset_definition_id IS NOT NULL AND p.currency = 'USD' AND NOT EXISTS (
		SELECT FROM prices r WHERE r.target_currency = 'USD' AND r.priced_on = p.priced_on))`},
	{"cash in JPY and USD", `SELECT count(*) = 2 FROM asset_definitions
		WHERE kind = 'cash' AND price_currency IN ('JPY', 'USD')`},
	{"a fund with the price unit size 10000", `SELECT EXISTS (SELECT FROM asset_definitions WHERE price_unit_size = 10000)`},
	{"an estimated asset with estimated prices", `SELECT EXISTS (SELECT FROM prices p
		JOIN asset_definitions a ON a.id = p.asset_definition_id
		WHERE a.price_method = 'estimate' AND p.estimate_base_id = a.estimate_base_id
		AND p.estimate_coefficient IS NOT NULL)`},
	// The job of the estimated prices multiplies the price of the base
	// asset, times its rate when it is not in JPY, divided by its price unit
	// size, by the coefficient, without rounding.
	{"estimated prices computed as the job does", `SELECT count(*) > 0 AND bool_and(p.value =
		b.value * coalesce(r.value, 1) / base.price_unit_size * p.estimate_coefficient)
		FROM prices p
		JOIN asset_definitions base ON base.id = p.estimate_base_id
		JOIN prices b ON b.asset_definition_id = base.id AND b.priced_on = p.priced_on
		LEFT JOIN prices r ON r.target_currency = b.currency AND r.priced_on = p.priced_on`},
	{"the estimated prices of today have the coefficient of the definition", `SELECT bool_and(p.estimate_coefficient = a.estimate_coefficient)
		FROM prices p JOIN asset_definitions a ON a.id = p.asset_definition_id
		WHERE a.price_method = 'estimate' AND p.priced_on >= a.estimate_coefficient_changed_on`},
	{"an asset that is held and has no price", `SELECT EXISTS (SELECT FROM asset_definitions a
		WHERE a.price_method <> 'fixed'
		AND EXISTS (SELECT FROM holding_records h WHERE h.asset_definition_id = a.id)
		AND NOT EXISTS (SELECT FROM prices p WHERE p.asset_definition_id = a.id))`},
	{"a rate for each of 400 days up to today", `SELECT count(DISTINCT priced_on) >= 400 AND max(priced_on) = $1::date
		AND min(priced_on) <= $1::date - 399
		FROM prices WHERE target_currency = 'USD'`},
	{"a daily price for 400 days for each type other than cash and other", `SELECT count(DISTINCT kind) = 4 FROM (
		SELECT a.kind FROM prices p JOIN asset_definitions a ON a.id = p.asset_definition_id
		WHERE p.priced_on > $1::date - 400 AND p.priced_on <= $1::date
		GROUP BY a.id, a.kind HAVING count(DISTINCT p.priced_on) = 400) AS daily
		WHERE kind NOT IN ('cash', 'other')`},
	{"monthly holding records over 13 months", `SELECT max(held_on) - min(held_on) >= 13 * 28
		AND count(DISTINCT date_trunc('month', held_on)) >= 13 FROM holding_records`},
	{"no source or exchange", `SELECT NOT EXISTS (SELECT FROM asset_definitions
		WHERE price_method IN ('source', 'exchange') OR price_source IS NOT NULL)`},
	{"manual prices and rates, automatic estimated prices", `SELECT bool_and(record_method =
		CASE WHEN estimate_base_id IS NULL THEN 'manual' ELSE 'automatic' END) FROM prices`},
	{"no source of a price", `SELECT NOT EXISTS (SELECT FROM prices WHERE source IS NOT NULL)`},
	{"no run record", `SELECT NOT EXISTS (SELECT FROM job_runs)`},
	{"names start with 見本", `SELECT bool_and(name LIKE '見本%') FROM (
		SELECT name FROM accounts UNION ALL SELECT name FROM asset_definitions) AS n`},
	{"recorded_at from the date of the row", `SELECT bool_and(recorded_at = (day::timestamp AT TIME ZONE 'Asia/Tokyo')) FROM (
		SELECT held_on AS day, recorded_at FROM holding_records
		UNION ALL SELECT priced_on, recorded_at FROM prices) AS r`},
	{"no date after today", `SELECT NOT EXISTS (SELECT FROM holding_records WHERE held_on > $1::date)
		AND NOT EXISTS (SELECT FROM prices WHERE priced_on > $1::date)`},
}

func TestSample_HoldsEveryItem(t *testing.T) {
	cfg, db := start(t)
	const today = "2026-07-15"
	databasetest.Exec(t, cfg, withToday(readSample(t), today))
	for _, c := range contents {
		if !queryOne[bool](t, db, c.query, todayArg(c.query, today)...) {
			t.Errorf("the sample data lacks: %s", c.item)
		}
	}
}

// embeds reports whether the //go:embed line of a Go file in the directory
// dir embeds the file target. A pattern embeds the file when it matches the
// file or a directory above it.
func embeds(line, dir, target string) bool {
	absDir, err1 := filepath.Abs(dir)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absDir, absTarget)
	if err != nil || strings.HasPrefix(rel, "..") {
		return false
	}
	rel = filepath.ToSlash(rel)
	for _, p := range strings.Fields(strings.TrimPrefix(line, "//go:embed")) {
		p = strings.TrimPrefix(strings.Trim(p, "\"`"), "all:")
		for prefix := rel; ; {
			if ok, _ := path.Match(p, prefix); ok {
				return true
			}
			i := strings.LastIndex(prefix, "/")
			if i < 0 {
				break
			}
			prefix = prefix[:i]
		}
	}
	return false
}

// isDockerfile reports whether a file with the name name is a Dockerfile.
func isDockerfile(name string) bool {
	name = strings.ToLower(name)
	for _, base := range []string{"dockerfile", "containerfile"} {
		if name == base || strings.HasPrefix(name, base+".") || strings.HasSuffix(name, "."+base) {
			return true
		}
	}
	return false
}

// copiedSources returns the sources of each COPY and ADD instruction of a
// Dockerfile, without the flags and the destination. It joins a line that
// ends with \ to the next line, and reads the JSON form.
func copiedSources(dockerfile string) [][]string {
	var out [][]string
	joined := strings.ReplaceAll(strings.ReplaceAll(dockerfile, "\r\n", "\n"), "\\\n", " ")
	for line := range strings.Lines(joined) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !slices.Contains([]string{"COPY", "ADD"}, strings.ToUpper(fields[0])) {
			continue
		}
		var args []string
		for _, f := range fields[1:] {
			if !strings.HasPrefix(f, "--") {
				args = append(args, f)
			}
		}
		if len(args) > 0 && strings.HasPrefix(args[0], "[") {
			args = strings.Fields(strings.NewReplacer("[", " ", "]", " ", `"`, " ", ",", " ").Replace(strings.Join(args, " ")))
		}
		if len(args) > 1 {
			out = append(out, args[:len(args)-1])
		}
	}
	return out
}

// copiesScripts reports whether the source src of a COPY or an ADD copies
// scripts/. The source . copies the whole context, with scripts/.
func copiesScripts(src string) bool {
	return src == "." || src == "./" || strings.HasPrefix(strings.TrimPrefix(src, "./"), "scripts")
}

func TestSample_GuardsFindEveryForm(t *testing.T) {
	for _, c := range []struct {
		line, dir string
		want      bool
	}{
		{"//go:embed sample.sql", ".", true},
		{"//go:embed *.sql", ".", true},
		{"//go:embed all:scripts", root, true},
		{"//go:embed \"scripts/sample\"", root, true},
		{"//go:embed templates", root, false},
		{"//go:embed sample.sql", root, false},
	} {
		if got := embeds(c.line, c.dir, file); got != c.want {
			t.Errorf("embeds(%q, %q) = %t, want %t", c.line, c.dir, got, c.want)
		}
	}
	for _, name := range []string{"Dockerfile", "Dockerfile.migrate", "Containerfile", "app.Dockerfile"} {
		if !isDockerfile(name) {
			t.Errorf("isDockerfile(%q) = false, want true", name)
		}
	}
	for _, c := range []struct {
		dockerfile string
		want       bool
	}{
		{"COPY scripts/ /dst\n", true},
		{"COPY --chmod=0644 . /app\n", true},
		{"COPY cmd/ \\\n  scripts/ /dst\n", true},
		{`COPY ["scripts/", "/dst"]` + "\n", true},
		{"COPY\nCOPY cmd/ cmd/\nADD --from=build /p /usr/local/bin/p\n", false},
	} {
		got := false
		for _, sources := range copiedSources(c.dockerfile) {
			got = got || slices.ContainsFunc(sources, copiesScripts)
		}
		if got != c.want {
			t.Errorf("copies scripts/ in %q = %t, want %t", c.dockerfile, got, c.want)
		}
	}
}

func TestSample_NoGoFileEmbedsTheFile(t *testing.T) {
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(b)) {
			if strings.HasPrefix(line, "//go:embed") && embeds(line, filepath.Dir(path), file) {
				t.Errorf("%s embeds %s: %s", path, file, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSample_NoDockerfileCopiesScripts(t *testing.T) {
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !isDockerfile(d.Name()) {
			return nil
		}
		found = append(found, path)
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, sources := range copiedSources(string(b)) {
			if slices.ContainsFunc(sources, copiesScripts) {
				t.Errorf("%s copies scripts/: COPY %s", path, strings.Join(sources, " "))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) == 0 {
		t.Fatal("no Dockerfile found")
	}
}

// truncated returns the tables of the TRUNCATE of the sample data, sorted.
func truncated(sample string) []string {
	for line := range strings.Lines(sample) {
		rest, ok := strings.CutPrefix(line, "TRUNCATE ")
		if !ok {
			continue
		}
		rest, _, _ = strings.Cut(rest, " RESTART")
		rest = strings.TrimSuffix(strings.TrimSpace(rest), ";")
		var names []string
		for name := range strings.SplitSeq(rest, ",") {
			names = append(names, strings.TrimSpace(name))
		}
		slices.Sort(names)
		return names
	}
	return nil
}

// counted returns the tables whose rows the command scripts/sample.sh counts,
// sorted. Each count is a line "SELECT '<table>', count(*) FROM <table>".
func counted(command string) []string {
	var names []string
	for line := range strings.Lines(command) {
		_, rest, ok := strings.Cut(line, "count(*) FROM ")
		if !ok {
			continue
		}
		names = append(names, strings.Trim(strings.TrimSpace(rest), `"`))
	}
	slices.Sort(names)
	return names
}

func TestSample_CommandCountsEveryTableOfTheFile(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "scripts", "sample.sh"))
	if err != nil {
		t.Fatal(err)
	}
	want := truncated(readSample(t))
	if len(want) == 0 {
		t.Fatalf("%s has no TRUNCATE", file)
	}
	if got := counted(string(b)); !slices.Equal(got, want) {
		t.Errorf("scripts/sample.sh counts the rows of %q, want the tables of the TRUNCATE of %s: %q", got, file, want)
	}
}
