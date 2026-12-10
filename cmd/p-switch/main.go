// Command p-switch runs the processes of p-switch, one for each subcommand.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/backup"
	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/health"
	"github.com/mkuri/p-switch/internal/core/httpserver"
	"github.com/mkuri/p-switch/internal/core/job"
	"github.com/mkuri/p-switch/internal/core/page"
	"github.com/mkuri/p-switch/internal/dashboard"
	"github.com/mkuri/p-switch/internal/monitor"
	"github.com/mkuri/p-switch/internal/platform/healthchecks"
	"github.com/mkuri/p-switch/internal/platform/mufgfund"
	"github.com/mkuri/p-switch/internal/platform/yahoofinance"
	"github.com/mkuri/p-switch/internal/price"
	"github.com/mkuri/p-switch/internal/valuation"
)

const usage = `Usage: p-switch <subcommand> [flags]
       p-switch import [-config <path>] [-accounts <path>] <dump file>

Subcommands:
  web      serve the dashboard
  worker   connect to PostgreSQL and run each job at its set times
  migrate  apply the migrations with Atlas, then set the password of the
           database user of web and worker
  export   write one dump of the database into backup.inbox_dir
  import   import the plain SQL dump of the past product once, and print
           the report on standard output

Flags of each subcommand:
  -config <path>   the settings file (default "` + defaultConfig + `")

Flags of import:
  -accounts <path> the TOML file whose table [accounts] maps each past name
                   of an account to the display name of an account
`

const (
	// defaultConfig is relative to the working directory.
	defaultConfig = "config/p-switch.toml"
	// stopLimit is how long web waits for the open requests when it stops. Then
	// httpserver.Serve waits up to 2 seconds more for the cancelled ones. The
	// sum must stay below stop_grace_period of compose.yaml.
	stopLimit = 10 * time.Second
	// pingLimit limits the one ping of worker when it starts.
	pingLimit = 10 * time.Second
	// webConnections limits the open connections of web, so that many requests
	// leave connections of PostgreSQL to worker.
	webConnections = 4
	// webConnectLimit limits one connect of web, so that a server that stays
	// silent keeps no connection of the limit above.
	webConnectLimit = 2 * time.Second
)

// errUsage means that the arguments are wrong. The usage is already printed.
var errUsage = errors.New("wrong arguments")

func main() {
	err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, listenWeb)
	if err != nil && !errors.Is(err, errUsage) {
		slog.Error("p-switch failed", "error", err)
	}
	os.Exit(exitCode(err))
}

func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 2
	default:
		return 1
	}
}

func listenWeb(address string) (net.Listener, error) {
	return net.Listen("tcp", address)
}

// run starts the subcommand that args name, and returns when it ends. Only
// import writes to stdout.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, listen func(address string) (net.Listener, error)) error {
	if len(args) == 0 || !slices.Contains([]string{"web", "worker", "migrate", "export", "import"}, args[0]) {
		fmt.Fprint(stderr, usage)
		return errUsage
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	configPath := flags.String("config", defaultConfig, "")
	// Only import takes the rename table and one argument, the dump file.
	var accountsPath *string
	operands := 0
	if args[0] == "import" {
		accountsPath = flags.String("accounts", "", "")
		operands = 1
	}
	// Parse prints the problem and the usage when it fails.
	if err := flags.Parse(args[1:]); err != nil {
		return errUsage
	}
	if flags.NArg() != operands {
		flags.Usage()
		return errUsage
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	switch args[0] {
	case "worker":
		return runWorker(ctx, cfg, *configPath)
	case "migrate":
		return runMigrate(ctx, cfg, *configPath)
	case "export":
		return runExport(ctx, cfg, *configPath)
	case "import":
		return runImport(ctx, cfg, *accountsPath, flags.Arg(0), stdout)
	}
	ln, err := listen(cfg.HTTP.Address)
	if err != nil {
		return fmt.Errorf("listen on http.address of %s: %w", *configPath, err)
	}
	// The database does not connect yet, so web starts without PostgreSQL.
	db, err := openWebDatabase(cfg.Database, webConnectLimit)
	if err != nil {
		ln.Close()
		return err
	}
	err = web(ctx, ln, webHandler(db, cfg.Dashboard))
	if closeErr := db.Close(); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("close the database: %w", closeErr))
	}
	if err != nil {
		return err
	}
	slog.Info("web stopped")
	return nil
}

// openWebDatabase opens the database of web without a connection.
func openWebDatabase(cfg config.Database, connectLimit time.Duration) (*sql.DB, error) {
	db, err := database.Open(cfg, connectLimit)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(webConnections)
	return db, nil
}

// web serves handler until ctx ends or the process gets SIGTERM or SIGINT.
func web(ctx context.Context, ln net.Listener, handler http.Handler) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	slog.Info("web started", "address", ln.Addr().String())
	return httpserver.Serve(ctx, ln, handler, stopLimit)
}

// webHandler answers the requests of web. It refuses a write request that a
// page of another site sends from the browser, before any route sees it.
// Every response, the refusals included, forbids other sites to frame it.
func webHandler(db *sql.DB, settings config.Dashboard) http.Handler {
	return refuseFraming(http.NewCrossOriginProtection().Handler(webRoutes(db, settings)))
}

// refuseFraming sets the headers that forbid the browser to show the
// responses of next in a frame of any page.
func refuseFraming(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", "frame-ancestors 'none'")
		header.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// webRoutes holds the routes of web. The pages read and write db, and /readyz
// pings it. The dashboard takes the days of its warnings from settings.
func webRoutes(db *sql.DB, settings config.Dashboard) *http.ServeMux {
	mux := http.NewServeMux()
	accounts := asset.NewService(asset.NewStore(db))
	prices := price.NewService(price.NewStore(db))
	valuations := valuation.NewService(accounts, prices)
	warnings := dashboard.NewService(accounts, prices, dashboard.Days{
		Automatic:   settings.OldHoldingRecordDaysAutomatic,
		Manual:      settings.OldHoldingRecordDaysManual,
		Price:       settings.OldPriceDays,
		Coefficient: settings.OldCoefficientDays,
	})
	mux.HandleFunc("GET /{$}", dashboard.NewHandler(valuations, warnings).Show)
	asset.NewHandler(db).Routes(mux)
	monitor.NewHandler(db).Routes(mux)
	price.NewHandler(db).Routes(mux)
	mux.Handle("GET /static/", page.Static())
	mux.HandleFunc("GET /livez", health.Livez)
	mux.HandleFunc("GET /readyz", health.Readyz(db.PingContext))
	return mux
}

// workerJobs is the list of the jobs that worker knows, before the jobs that
// read the database, which runWorker adds. The settings give each job its
// times. The test binary adds its own jobs before it runs main.
var workerJobs []job.Job

// retrievePricesName is the name of the job that saves the latest prices of
// the assets with the price method source.
const retrievePricesName = "retrieve-prices"

// mufgFundURL is the base address of the fund API of Mitsubishi UFJ Asset
// Management.
const mufgFundURL = "https://developer.am.mufg.jp"

// yahooFinanceURL is the base address of the chart API of Yahoo Finance.
const yahooFinanceURL = "https://query1.finance.yahoo.com"

// priceSources returns the price sources of retrieve-prices by the names of
// the asset definitions. mufgFundURL is the base address of the fund API of
// Mitsubishi UFJ Asset Management, and yahooFinanceURL is the base address
// of the chart API of Yahoo Finance. Only runWorker calls Yahoo Finance,
// through the job retrieve-prices.
func priceSources(mufgFundURL, yahooFinanceURL string) map[string]price.Source {
	return map[string]price.Source{
		string(asset.SourceMUFGFundAPI):  mufgfund.New(mufgFundURL),
		string(asset.SourceYahooFinance): yahoofinance.New(yahooFinanceURL),
	}
}

// rateSource returns the source of the rates of retrieve-prices: the chart
// API of Yahoo Finance at the base address yahooFinanceURL, with the name of
// the source yahoo_finance. Only runWorker calls Yahoo Finance, through the
// job retrieve-prices.
func rateSource(yahooFinanceURL string) price.Rates {
	return price.Rates{Name: string(asset.SourceYahooFinance), Source: yahoofinance.New(yahooFinanceURL)}
}

// estimatePricesName is the name of the job that saves the estimated prices of
// today.
const estimatePricesName = "estimate-prices"

// dumpDatabaseName is the name of the job that writes the daily dump of the
// database into backup.inbox_dir.
const dumpDatabaseName = "dump-database"

// dumpLimit limits one run of dump-database. A run from the set time 02:30
// of the committed settings ends by 02:40, and pg_dump then has the stop
// limit of internal/backup to end. So the dump is ready before 02:45, well
// before the snapshot of home-infra at 03:00.
const dumpLimit = 10 * time.Minute

// jobList returns the list of the jobs of worker: workerJobs, then the jobs of
// p-switch with the given work. dump-database comes first, so that among the
// jobs with the same start, such as the missed runs at the start of worker, it
// runs before the price jobs. retrieve-prices comes before
// estimate-prices, so that an estimate of the same set time can use a
// retrieved price. daily-healthcheck is the last job, so that the jobs with
// the same set time run before it and it sees their runs.
func jobList(dump, retrieve, estimate, healthcheck func(context.Context) error) []job.Job {
	return append(slices.Clone(workerJobs),
		job.Job{Name: dumpDatabaseName, Run: dump},
		job.Job{Name: retrievePricesName, Run: retrieve},
		job.Job{Name: estimatePricesName, Run: estimate},
		job.Job{Name: job.DailyHealthcheckName, Run: healthcheck},
	)
}

// runWorker matches the jobs with the settings, reads the secret files of
// cfg, and then runs worker. Every error of the settings names configPath, and
// comes before the read of a secret file. Every error of a secret file names
// the file.
func runWorker(ctx context.Context, cfg config.Config, configPath string) error {
	// The jobs retrieve-prices, estimate-prices, and daily-healthcheck read
	// the database, which opens only after the match. prices and healthcheck
	// hold their work by then.
	var prices *price.Service
	var healthcheck job.Job
	sources := priceSources(mufgFundURL, yahooFinanceURL)
	rates := rateSource(yahooFinanceURL)
	jobs := jobList(
		dumpDatabase(pgDumpCommand, cfg.Database, cfg.Backup.InboxDir, dumpLimit),
		func(ctx context.Context) error { return prices.RetrievePrices(ctx, sources, rates) },
		func(ctx context.Context) error { return prices.SaveEstimates(ctx) },
		func(ctx context.Context) error { return healthcheck.Run(ctx) },
	)
	schedule, err := job.Plan(jobs, cfg.Worker)
	if err != nil {
		return fmt.Errorf("settings file %s: %w", configPath, err)
	}
	if cfg.Backup.InboxDir == "" && slices.ContainsFunc(schedule.Jobs, func(j job.Scheduled) bool {
		return j.Job.Name == dumpDatabaseName
	}) {
		slog.Info("backup.inbox_dir is not set, so dump-database writes no dump")
	}
	pinger, err := newPinger(cfg.Healthchecks)
	if err != nil {
		return err
	}
	db, err := database.Open(cfg.Database, pingLimit)
	if err != nil {
		return err
	}
	prices = price.NewService(price.NewStore(db))
	healthcheck = job.DailyHealthcheck(job.NewStore(db), cfg.Worker, pinger)
	return worker(ctx, db, cfg.Database.Host, pingLimit, schedule)
}

// dumpDatabase returns the work of the job dump-database. The work runs the
// pg_dump at the path pgDump, and writes one dump of db into the directory
// inbox, within limit. A run over limit fails, and leaves no .partial. Without
// inbox, the work writes nothing and succeeds.
func dumpDatabase(pgDump string, db config.Database, inbox string, limit time.Duration) func(context.Context) error {
	return func(ctx context.Context) error {
		if inbox == "" {
			return nil
		}
		limitCtx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		err := backup.Dump(limitCtx, pgDump, db, inbox)
		if err != nil && ctx.Err() == nil && errors.Is(limitCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("the dump ran over its limit of %v: %w", limit, err)
		}
		return err
	}
}

// newPinger returns the client of Healthchecks.io. Without
// healthchecks.ping_key_file, it logs that worker sends no ping, and returns a
// nil Pinger.
func newPinger(cfg config.Healthchecks) (job.Pinger, error) {
	if cfg.PingKeyFile == "" {
		slog.Info("healthchecks.ping_key_file is not set, so worker sends no ping to Healthchecks.io")
		return nil, nil
	}
	client, err := healthchecks.New(cfg)
	if err != nil {
		return nil, err
	}
	return client, nil
}

// worker connects to PostgreSQL through db and runs the jobs of schedule until
// ctx ends or the process gets SIGTERM or SIGINT. It records each run in
// PostgreSQL, and closes db when it returns. The signal also ends the context
// of a running job, and worker waits until the job returns, with no limit of
// its own. It fails when PostgreSQL does not answer within limit, and when it
// cannot read the run records at the start.
func worker(ctx context.Context, db *sql.DB, host string, limit time.Duration, schedule job.Schedule) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := ping(ctx, db, limit); err != nil {
		db.Close()
		if ctx.Err() != nil {
			// The signal cancelled the ping, so this is a clean stop.
			slog.Info("worker stopped before it reached PostgreSQL", "error", err)
			return nil
		}
		return err
	}
	slog.Info("worker started", "database_host", host)
	if err := schedule.Run(ctx, job.NewStore(db)); err != nil {
		db.Close()
		if errors.Is(err, context.Canceled) {
			// The signal cancelled the read of the run records, so this is a
			// clean stop. Any other error, such as a missing table, is a
			// failure also when the signal came during the read.
			slog.Info("worker stopped before it read the run records", "error", err)
			return nil
		}
		return err
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("close the database: %w", err)
	}
	slog.Info("worker stopped")
	return nil
}

func ping(ctx context.Context, db *sql.DB, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping PostgreSQL: %w", err)
	}
	return nil
}
