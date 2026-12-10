package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/BurntSushi/toml"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/importer"
	"github.com/mkuri/p-switch/internal/platform/pastproduct"
	"github.com/mkuri/p-switch/internal/price"
	"github.com/mkuri/p-switch/internal/valuation"
)

// errImportDetails means that import printed the details of its failure on
// standard output. The details can hold account names, codes, and figures,
// so the log on standard error gets only this error.
var errImportDetails = errors.New("import saved nothing; the details are on standard output")

// renameFile is the form of the file of -accounts: the table [accounts] maps
// each past name of an account to the display name of an account of
// p-switch.
type renameFile struct {
	Accounts map[string]string `toml:"accounts"`
}

// runImport imports the dump of the past product at dumpPath once, as the
// user of [database], and writes the report to stdout. accountsPath names
// the rename table, or is empty. A file that is no such dump, an invalid
// row, and unmatched names save nothing; their details go to stdout, and
// runImport returns errImportDetails. The signal SIGTERM or SIGINT stops the
// import, and the transaction saves nothing.
func runImport(ctx context.Context, cfg config.Config, accountsPath, dumpPath string, stdout io.Writer) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	renames, err := readRenames(accountsPath)
	if err != nil {
		return printDetails(stdout, err)
	}
	records, notImported, err := readDump(dumpPath)
	if err != nil {
		return printDetails(stdout, err)
	}
	db, err := database.Open(cfg.Database, pingLimit)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := ping(ctx, db, pingLimit); err != nil {
		return err
	}
	valuations := valuation.NewService(asset.NewService(asset.NewStore(db)), price.NewService(price.NewStore(db)))
	service := importer.NewService(db, valuations)

	res, err := service.Import(ctx, records, renames)
	if unmatched, ok := errors.AsType[*importer.UnmatchedError](err); ok {
		if err := importer.WriteUnmatched(stdout, unmatched.Unmatched); err != nil {
			return fmt.Errorf("write the unmatched names: %w", err)
		}
		return errImportDetails
	}
	if err != nil {
		return printDetails(stdout, err)
	}
	comparisons, err := service.CompareTotals(ctx, records.WeeklyTotals)
	if err != nil {
		fmt.Fprintf(stdout, "Import saved the records, but the comparison of the weekly totals failed: %v\n", err)
		return errors.New("import saved the records, but the comparison of the weekly totals failed; the details are on standard output")
	}
	if err := importer.WriteReport(stdout, res, notImported, comparisons); err != nil {
		return fmt.Errorf("write the report: %w", err)
	}
	slog.Info("import finished")
	return nil
}

// printDetails writes err to stdout and returns errImportDetails.
func printDetails(stdout io.Writer, err error) error {
	fmt.Fprintf(stdout, "Import saved nothing: %v\n", err)
	return errImportDetails
}

// readRenames reads the rename table from the TOML file at path. An empty
// path gives no table.
func readRenames(path string) (importer.RenameTable, error) {
	if path == "" {
		return nil, nil
	}
	var f renameFile
	md, err := toml.DecodeFile(path, &f)
	if err != nil {
		return nil, fmt.Errorf("read the file of -accounts %s: %w", path, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return nil, fmt.Errorf("the file of -accounts %s: unknown key %s, want only the table [accounts]", path, undecoded[0])
	}
	renames := make(importer.RenameTable, len(f.Accounts))
	for past, name := range f.Accounts {
		if name == "" {
			return nil, fmt.Errorf("the file of -accounts %s: the display name of %q is empty", path, past)
		}
		renames[past] = name
	}
	return renames, nil
}

// readDump reads the plain SQL dump of the past product at path, and turns
// its rows into the records of the import.
func readDump(path string) (importer.Records, importer.NotImported, error) {
	f, err := os.Open(path)
	if err != nil {
		return importer.Records{}, importer.NotImported{}, fmt.Errorf("open the dump: %w", err)
	}
	defer f.Close()
	dump, err := pastproduct.ReadCopy(f)
	if err != nil {
		return importer.Records{}, importer.NotImported{}, fmt.Errorf("read the dump %s: %w", path, err)
	}
	rows, err := pastproduct.ToRecords(dump)
	if err != nil {
		return importer.Records{}, importer.NotImported{}, fmt.Errorf("read the dump %s: %w", path, err)
	}
	var r importer.Records
	for _, q := range rows.Quantities {
		r.Quantities = append(r.Quantities, importer.QuantityRecord{Time: q.Time, Account: q.Account, Code: q.Code, Quantity: q.Quantity})
	}
	for _, p := range rows.Prices {
		r.Prices = append(r.Prices, importer.PriceRecord{Time: p.Time, Code: p.Code, Price: p.Price, BaseAsset: p.BaseAsset})
	}
	for _, rt := range rows.Rates {
		r.Rates = append(r.Rates, importer.Rate{Time: rt.Time, Rate: rt.Rate})
	}
	for _, w := range rows.WeeklyTotals {
		r.WeeklyTotals = append(r.WeeklyTotals, importer.WeeklyTotal{Date: w.Date, Total: w.Total})
	}
	return r, importer.NotImported{Fixed: rows.NotImportedFixed, Yen: rows.NotImportedYen}, nil
}
