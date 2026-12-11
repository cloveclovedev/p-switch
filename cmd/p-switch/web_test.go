package main

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
)

// unreachableDatabase is a server that refuses every connection.
func unreachableDatabase(t *testing.T) config.Database {
	t.Helper()
	ln := listenLoopback(t)
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return config.Database{
		Host: "127.0.0.1", Port: port,
		Name: "p_switch", User: "p_switch", SSLMode: "disable",
		PasswordFile: databasetest.WritePasswordFile(t, rand.Text()),
	}
}

// startWeb starts web with db in its own process, and returns the URL of web.
func startWeb(t *testing.T, db config.Database) (p *process, url string) {
	t.Helper()
	p = startProcess(t, "web", writeDatabaseConfig(t, db))
	line := p.waitLine(t, "web started")
	_, address, ok := strings.Cut(line, "address=")
	if !ok {
		t.Fatalf("line = %q, want an address", line)
	}
	return p, "http://" + address
}

// checkHealth checks the responses of url to both health checks.
func checkHealth(t *testing.T, url string, ready bool) {
	t.Helper()
	wantStatus, wantBody := http.StatusOK, "ok\n"
	if !ready {
		wantStatus, wantBody = http.StatusServiceUnavailable, "not ready\n"
	}
	checkGet(t, url+"/livez", http.StatusOK, "ok\n")
	checkGet(t, url+"/readyz", wantStatus, wantBody)
}

func checkGet(t *testing.T, url string, wantStatus int, wantBody string) {
	t.Helper()
	resp, err := (&http.Client{Timeout: timeout}).Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != wantStatus || string(body) != wantBody {
		t.Errorf("GET %s = %d, %q, want %d, %q", url, resp.StatusCode, body, wantStatus, wantBody)
	}
}

// stopWeb stops p and returns its output.
func stopWeb(t *testing.T, p *process) string {
	t.Helper()
	p.signal(t, syscall.SIGTERM)
	code, output := p.end(t)
	if code != 0 || !strings.Contains(output, "web stopped") {
		t.Errorf("web ended with code %d, want 0 and a clean stop:\n%s", code, output)
	}
	return output
}

func TestWeb_ReportsIfPostgreSQLIsReachable(t *testing.T) {
	password := rand.Text()
	db, stopDatabase := databasetest.StartWithStop(t, password)

	p, url := startWeb(t, db)
	checkHealth(t, url, true)

	t.Run("wrong password", func(t *testing.T) {
		wrong := rand.Text()
		db := db
		db.PasswordFile = databasetest.WritePasswordFile(t, wrong)
		p, url := startWeb(t, db)
		checkHealth(t, url, false)
		output := stopWeb(t, p)
		if !strings.Contains(output, "password authentication failed") {
			t.Errorf("the output holds no cause:\n%s", output)
		}
		if strings.Contains(output, wrong) {
			t.Error("the output holds the password")
		}
	})

	stopDatabase()
	checkHealth(t, url, false)
	output := stopWeb(t, p)
	if !strings.Contains(output, "not ready") || !strings.Contains(output, "failed to connect") {
		t.Errorf("the output holds no cause:\n%s", output)
	}
	if strings.Contains(output, password) {
		t.Error("the output holds the password")
	}
}

func TestWeb_StartsWithoutPostgreSQL(t *testing.T) {
	p, url := startWeb(t, unreachableDatabase(t))
	checkHealth(t, url, false)
	// The dashboard reads the database, as the other pages do.
	checkGet(t, url+"/", http.StatusInternalServerError, "internal server error\n")
	checkGet(t, url+"/unknown", http.StatusNotFound, "404 page not found\n")
	stopWeb(t, p)
}

func TestWebRoutes_StaticFiles(t *testing.T) {
	mux := webRoutes(nil, config.Dashboard{})
	// The pattern does not depend on app.css, which a fresh clone lacks.
	_, pattern := mux.Handler(httptest.NewRequest(http.MethodGet, "/static/app.css", nil))
	if want := "GET /static/"; pattern != want {
		t.Errorf("pattern = %q, want %q", pattern, want)
	}
}

// The package page checks every chart library. One file shows that web serves
// the committed files.
func TestWebRoutes_ServesCommittedStaticFile(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "internal", "core", "page", "static", "plot.umd.min.js"))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	webRoutes(nil, config.Dashboard{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/plot.umd.min.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.String() != string(want) {
		t.Errorf("body has %d bytes, want the %d bytes of the file", rec.Body.Len(), len(want))
	}
}

func TestWebRoutes_ServesTrendChart(t *testing.T) {
	rec := httptest.NewRecorder()
	webRoutes(nil, config.Dashboard{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/trend-chart.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "Plot.areaY") {
		t.Errorf("body = %q, want the script of the chart", rec.Body)
	}
}

func TestWebRoutes_ServesAllocationChart(t *testing.T) {
	rec := httptest.NewRecorder()
	webRoutes(nil, config.Dashboard{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/allocation-chart.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "Plot.barX") {
		t.Errorf("body = %q, want the script of the chart", rec.Body)
	}
}

func TestWebRoutes_AccountPages(t *testing.T) {
	mux := webRoutes(nil, config.Dashboard{})
	for _, route := range []struct{ method, path, want string }{
		{http.MethodGet, "/accounts", "GET /accounts"},
		{http.MethodGet, "/accounts/new", "GET /accounts/new"},
		{http.MethodPost, "/accounts", "POST /accounts"},
		{http.MethodGet, "/accounts/1/edit", "GET /accounts/{id}/edit"},
		{http.MethodPost, "/accounts/1", "POST /accounts/{id}"},
		{http.MethodGet, "/assets", "GET /assets"},
		{http.MethodGet, "/assets/new", "GET /assets/new"},
		{http.MethodPost, "/assets", "POST /assets"},
	} {
		_, pattern := mux.Handler(httptest.NewRequest(route.method, route.path, nil))
		if pattern != route.want {
			t.Errorf("%s %s: pattern = %q, want %q", route.method, route.path, pattern, route.want)
		}
	}
}

func TestWebRoutes_JobRunsPage(t *testing.T) {
	mux := webRoutes(nil, config.Dashboard{})
	_, pattern := mux.Handler(httptest.NewRequest(http.MethodGet, "/job-runs", nil))
	if want := "GET /job-runs"; pattern != want {
		t.Errorf("pattern = %q, want %q", pattern, want)
	}
}

func TestWebRoutes_PricePages(t *testing.T) {
	mux := webRoutes(nil, config.Dashboard{})
	for _, route := range []struct{ path, want string }{
		{"/prices", "GET /prices"},
		{"/assets/1/prices", "GET /assets/{id}/prices"},
	} {
		_, pattern := mux.Handler(httptest.NewRequest(http.MethodGet, route.path, nil))
		if pattern != route.want {
			t.Errorf("GET %s: pattern = %q, want %q", route.path, pattern, route.want)
		}
	}
}

// refusingTransport refuses every request and counts the requests.
type refusingTransport struct {
	n atomic.Int64
}

func (r *refusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	r.n.Add(1)
	return nil, errors.New("the test refuses every request")
}

func TestWebRoutes_DashboardReadsOnlySavedData(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	insertID := func(query string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(t.Context(), query, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	account := insertID(`INSERT INTO accounts (name, update_method, in_use)
		VALUES ('Example Bank', 'manual', true) RETURNING id`)
	fund := insertID(`INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, price_source, is_estimate)
		VALUES ('Example Fund', 'EXF00001', 'stock', 'source', 'JPY', 'mufg_fund_api', false) RETURNING id`)
	stock := insertID(`INSERT INTO asset_definitions
		(name, code, kind, price_method, price_currency, price_source, is_estimate)
		VALUES ('Example US Stock', 'EXUS', 'stock', 'source', 'USD', 'yahoo_finance', false) RETURNING id`)
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`INSERT INTO holding_records (account_id, asset_definition_id, held_on, quantity, record_method, recorded_at)
			VALUES ($1, $2, '2026-01-05', '2', 'manual', now()), ($1, $3, '2026-01-05', '3', 'manual', now())`,
			[]any{account, fund, stock}},
		{`INSERT INTO prices (asset_definition_id, priced_on, value, currency, record_method, recorded_at)
			VALUES ($1, '2026-01-05', '1000.25', 'JPY', 'manual', now()), ($2, '2026-01-05', '10', 'USD', 'manual', now())`,
			[]any{fund, stock}},
		{`INSERT INTO prices (target_currency, priced_on, value, currency, record_method, recorded_at)
			VALUES ('USD', '2026-01-05', '150.1', 'JPY', 'manual', now())`, nil},
	} {
		if _, err := db.ExecContext(t.Context(), statement.query, statement.args...); err != nil {
			t.Fatal(err)
		}
	}

	// The clients of the price sources use the default transport of the
	// process.
	transport := &refusingTransport{}
	saved := http.DefaultTransport
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = saved })
	if _, err := (&http.Client{}).Get("http://127.0.0.1:1/"); err == nil || transport.n.Load() != 1 {
		t.Fatalf("GET through the default transport = %v with %d requests, want a refusal and 1 request", err, transport.n.Load())
	}
	transport.n.Store(0)

	rec := httptest.NewRecorder()
	webRoutes(db, config.Dashboard{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	// 2 × 1000.25 + 3 × 10 × 150.1 = 6503.5
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ">6,504円<") {
		t.Errorf("GET / = %d, %q, want %d and the total 6,504円", rec.Code, rec.Body, http.StatusOK)
	}
	// The trend of the month reads the same saved data.
	if !strings.Contains(rec.Body.String(), `id="trend-data"`) {
		t.Errorf("GET / = %q, want the data of the trend", rec.Body)
	}
	if n := transport.n.Load(); n != 0 {
		t.Errorf("GET / sent %d HTTP requests, want 0", n)
	}
}

func TestWebHandler_RefusesWritesFromAnotherSite(t *testing.T) {
	db, err := database.Open(databasetest.StartMigrated(t, rand.Text()), timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := webHandler(db, config.Dashboard{})

	serve := func(t *testing.T, method string, header map[string]string, name string) *httptest.ResponseRecorder {
		t.Helper()
		form := url.Values{"name": {name}, "update_method": {"manual"}}
		req := httptest.NewRequest(method, "/accounts", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for key, value := range header {
			req.Header.Set(key, value)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	saved := func(t *testing.T, name string) bool {
		t.Helper()
		var n int
		err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM accounts WHERE name = $1", name).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n > 0
	}

	for _, tt := range []struct {
		name   string
		header map[string]string
	}{
		{"cross-site fetch", map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"origin of another host", map[string]string{"Origin": "https://other.example"}},
		{"same site", map[string]string{"Sec-Fetch-Site": "same-site"}},
		{"origin of another port", map[string]string{"Origin": "http://example.com:8080"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			account := "Other Site " + tt.name
			if rec := serve(t, http.MethodPost, tt.header, account); rec.Code != http.StatusForbidden {
				t.Errorf("POST /accounts = %d, want %d", rec.Code, http.StatusForbidden)
			}
			if saved(t, account) {
				t.Error("the account exists after the refused request")
			}
		})
	}

	for _, tt := range []struct {
		name   string
		header map[string]string
	}{
		{"same origin", map[string]string{"Sec-Fetch-Site": "same-origin"}},
		// httptest.NewRequest sets the host example.com.
		{"origin of the same host", map[string]string{"Origin": "http://example.com"}},
		{"no browser header", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			account := "Same Site " + tt.name
			rec := serve(t, http.MethodPost, tt.header, account)
			if rec.Code != http.StatusSeeOther {
				t.Errorf("POST /accounts = %d, want %d:\n%s", rec.Code, http.StatusSeeOther, rec.Body)
			}
			if !saved(t, account) {
				t.Error("the account does not exist")
			}
		})
	}

	t.Run("cross-site read", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/accounts", nil)
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET /accounts = %d, want %d", rec.Code, http.StatusOK)
		}
	})
}

func TestWebHandler_RefusesFraming(t *testing.T) {
	db, err := database.Open(unreachableDatabase(t), timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := webHandler(db, config.Dashboard{})

	for _, tt := range []struct {
		name       string
		method     string
		path       string
		header     map[string]string
		wantStatus int
		wantBody   string // empty: the body is not checked
	}{
		{"dashboard", http.MethodGet, "/", nil, http.StatusInternalServerError, "internal server error\n"},
		// The image build adds app.css, which a fresh clone lacks. The status
		// is 200 or 404, so only the headers are checked.
		{"static path", http.MethodGet, "/static/app.css", nil, 0, ""},
		{"liveness", http.MethodGet, "/livez", nil, http.StatusOK, "ok\n"},
		{"readiness", http.MethodGet, "/readyz", nil, http.StatusServiceUnavailable, "not ready\n"},
		{"unknown path", http.MethodGet, "/unknown", nil, http.StatusNotFound, "404 page not found\n"},
		{"write from another site", http.MethodPost, "/accounts",
			map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			for key, value := range tt.header {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if tt.wantStatus != 0 && rec.Code != tt.wantStatus {
				t.Errorf("%s %s = %d, want %d", tt.method, tt.path, rec.Code, tt.wantStatus)
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Errorf("%s %s body = %q, want %q", tt.method, tt.path, rec.Body, tt.wantBody)
			}
			for key, want := range map[string]string{
				"Content-Security-Policy": "frame-ancestors 'none'",
				"X-Frame-Options":         "DENY",
			} {
				if got := rec.Result().Header.Values(key); len(got) != 1 || got[0] != want {
					t.Errorf("%s %s: %s = %q, want %q", tt.method, tt.path, key, got, want)
				}
			}
		})
	}
}

func TestWeb_LimitsConnections(t *testing.T) {
	accepted := make(chan struct{}, 10)
	_, url := startWeb(t, silentDatabase(t, accepted))
	for range 6 {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
		}()
	}
	for range 4 {
		wait(t, accepted, "web did not connect")
	}
	select {
	case <-accepted:
		t.Error("web opened more than 4 connections")
	case <-time.After(200 * time.Millisecond):
	}
}

// recoveringDatabase is a server that accepts connections and stays silent.
// After answer, it forwards each new connection to target. Each accepted
// connection sends to accepted.
func recoveringDatabase(t *testing.T, target config.Database) (db config.Database, accepted <-chan struct{}, answer func()) {
	t.Helper()
	ln := listenLoopback(t)
	connections := make(chan struct{}, 100)
	var answers atomic.Bool
	address := net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			if answers.Load() {
				server, err := net.Dial("tcp", address)
				if err != nil {
					conn.Close()
					continue
				}
				defer server.Close()
				go io.Copy(server, conn)
				go io.Copy(conn, server)
			}
			connections <- struct{}{}
		}
	}()
	db = target
	db.Host, db.Port = "127.0.0.1", ln.Addr().(*net.TCPAddr).Port
	return db, connections, func() { answers.Store(true) }
}

func TestOpenWebDatabase_RecoversFromSilentServer(t *testing.T) {
	cfg, accepted, answer := recoveringDatabase(t, databasetest.Start(t, rand.Text()))
	db, err := openWebDatabase(cfg, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// The pings take every connection, and one more ping waits for a place.
	connecting, endConnecting := context.WithCancel(t.Context())
	defer endConnecting()
	var pings sync.WaitGroup
	for range webConnections {
		pings.Go(func() { db.PingContext(connecting) })
	}
	for range webConnections {
		wait(t, accepted, "a ping did not connect")
	}
	waiting, endWaiting := context.WithCancel(t.Context())
	defer endWaiting()
	pings.Go(func() { db.PingContext(waiting) })
	for deadline := time.Now().Add(timeout); db.Stats().WaitCount == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no ping waits for a place")
		}
	}
	// The pool connects for the waiting ping, without the context of a ping.
	endConnecting()
	wait(t, accepted, "the pool did not connect")
	endWaiting()
	pings.Wait()

	answer()
	for deadline := time.Now().Add(timeout); ; {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		err := db.PingContext(ctx)
		cancel()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("ping = %v after the server answers again, want nil", err)
		}
	}
}

func TestWeb_RejectsPasswordFile(t *testing.T) {
	db := unreachableDatabase(t)
	db.PasswordFile = filepath.Join(t.TempDir(), "missing")
	code, output := startProcess(t, "web", writeDatabaseConfig(t, db)).end(t)
	if code != 1 || !strings.Contains(output, db.PasswordFile) {
		t.Errorf("web ended with code %d, want 1 and an error that names %s:\n%s", code, db.PasswordFile, output)
	}
}

func TestRun_WebClosesDatabase(t *testing.T) {
	cfg := databasetest.Start(t, rand.Text())
	ln := listenLoopback(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	path := writeDatabaseConfig(t, cfg)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"web", "-config", path}, io.Discard, io.Discard, func(string) (net.Listener, error) { return ln, nil })
	}()
	checkHealth(t, "http://"+ln.Addr().String(), true)
	stop()
	if err := wait(t, done, "web did not return"); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}

	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// One connection, so that the query does not count another one of its own.
	db.SetMaxOpenConns(1)
	var open int
	// PostgreSQL ends a session shortly after the client closes it.
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()`).Scan(&open)
		if err != nil {
			t.Fatal(err)
		}
		if open == 0 {
			return
		}
	}
	t.Errorf("open connections of web = %d, want 0", open)
}

func TestCommittedSettings_WebAndWorkerCannotDropTable(t *testing.T) {
	// The test checks the committed file, without the override of the shell.
	// t.Setenv restores the variable when the test ends.
	t.Setenv("P_SWITCH_DATABASE_PASSWORD_FILE", "")
	os.Unsetenv("P_SWITCH_DATABASE_PASSWORD_FILE")
	cfg, err := config.Load("../../" + defaultConfig)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.User != cfg.Migrate.AppUser || cfg.Database.PasswordFile != cfg.Migrate.AppPasswordFile {
		t.Errorf("database user and password file = %q, %q, want the app user of migrate, %q, %q",
			cfg.Database.User, cfg.Database.PasswordFile, cfg.Migrate.AppUser, cfg.Migrate.AppPasswordFile)
	}

	// The test connects as the user of the committed settings, with the
	// password that the test gives the database user of web and worker.
	settings := databasetest.StartMigrated(t, rand.Text())
	settings.User = cfg.Database.User
	db, err := database.Open(settings, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(t.Context(), `DROP TABLE accounts`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("DROP TABLE accounts = %v, want the error 42501 (insufficient privilege)", err)
	}
}
