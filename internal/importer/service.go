package importer

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mkuri/p-switch/internal/valuation"
)

// Service saves the records of the past product in PostgreSQL, and compares
// the weekly totals of the past product with the valuation of p-switch.
type Service struct {
	store      *Store
	valuations *valuation.Service
}

// NewService returns a service that saves the records in db, and reads the
// totals of p-switch from valuations.
func NewService(db *sql.DB, valuations *valuation.Service) *Service {
	return &Service{store: NewStore(db), valuations: valuations}
}

// The reasons why a row of the plan is not saved, beside the reasons of the
// rules of the import.
const (
	// SkipAutomaticRecord means that an automatic row of the same key exists.
	SkipAutomaticRecord SkipReason = "automatic record exists"
	// SkipManualRecord means that a manual row of the same key exists.
	SkipManualRecord SkipReason = "manual record exists"
)

// ExistingHolding is a holding record of the plan that is not saved, because
// a row of the same account, asset, and date exists.
type ExistingHolding struct {
	Row    HoldingRow
	Reason SkipReason
}

// ExistingPrice is a price of the plan that is not saved, because a row of
// the same asset and date exists.
type ExistingPrice struct {
	Row    PriceRow
	Reason SkipReason
}

// ExistingRate is a rate of the plan that is not saved, because a rate of
// the US dollar on the same date exists.
type ExistingRate struct {
	Row    RateRow
	Reason SkipReason
}

// Result is what an import saved and skipped.
type Result struct {
	// Holdings, Prices, and Rates are the numbers of the saved holding
	// records, prices of assets, and rates of the US dollar.
	Holdings int
	Prices   int
	Rates    int
	// Skipped are the price records that match nothing, with their reasons.
	Skipped []SkippedPrice
	// ExistingHoldings, ExistingPrices, and ExistingRates are the rows that
	// an automatic or manual row of the same key keeps out.
	ExistingHoldings []ExistingHolding
	ExistingPrices   []ExistingPrice
	ExistingRates    []ExistingRate
	// Superseded counts the records that lost to a later record of the same
	// key and date.
	Superseded Superseded
	// Oldest and Newest are the oldest and the newest date of the saved rows,
	// at midnight in UTC. They are zero when nothing is saved.
	Oldest time.Time
	Newest time.Time
}

// UnmatchedError means that the quantity records hold names that p-switch
// does not know, so the import saved nothing.
type UnmatchedError struct {
	Unmatched Unmatched
}

func (e *UnmatchedError) Error() string {
	var parts []string
	if n := len(e.Unmatched.Accounts); n > 0 {
		parts = append(parts, fmt.Sprintf("%d unmatched accounts", n))
	}
	if n := len(e.Unmatched.SharedAccounts); n > 0 {
		parts = append(parts, fmt.Sprintf("%d accounts that share an account", n))
	}
	if n := len(e.Unmatched.Codes); n > 0 {
		parts = append(parts, fmt.Sprintf("%d unmatched codes", n))
	}
	return "import nothing: " + strings.Join(parts, ", ")
}

// Import saves the records of the past product in one transaction. It reads
// the accounts and the asset definitions, turns the records into rows with
// the rules of the import, removes the holding records and the prices with
// the record method import, and saves the new rows with the record method
// import.
//
// An automatic or manual row of the same key stays, and the row of the plan
// is in the result with its reason. The key is the account, the asset, and
// the date for a holding record, the asset and the date for a price, and the
// date for a rate of the US dollar.
//
// A price is saved in yen, the currency of the past records, also for an
// asset definition with another price currency. It is the past price times the
// price unit size that the asset definition has at the time of the import.
//
// When the quantity records hold unmatched names, Import returns an
// *UnmatchedError. On any error, Import saves nothing and removes nothing.
// Two imports at the same time run one after the other.
func (s *Service) Import(ctx context.Context, r Records, renames RenameTable) (Result, error) {
	var res Result
	err := s.store.InTx(ctx, func(st *Store) error {
		// Without the lock, a second import removes nothing after the
		// first one commits, and reads the new import rows as existing rows.
		if err := st.LockImport(ctx); err != nil {
			return err
		}
		accounts, err := st.LockAccounts(ctx)
		if err != nil {
			return err
		}
		definitions, err := st.LockDefinitions(ctx)
		if err != nil {
			return err
		}
		p := plan(r, accounts, definitions, renames)
		if !p.Unmatched.Empty() {
			return &UnmatchedError{Unmatched: p.Unmatched}
		}
		if err := st.DeleteImported(ctx); err != nil {
			return err
		}
		// Only automatic and manual rows remain after the removal.
		saved, err := st.existingRows(ctx)
		if err != nil {
			return err
		}
		res = Result{Skipped: p.Skipped, Superseded: p.Superseded}

		var holdings []HoldingRow
		for _, h := range p.Holdings {
			k := holdingKey{accountID: h.AccountID, assetID: h.AssetID, on: h.On.Format(time.DateOnly)}
			if method, ok := saved.Holdings[k]; ok {
				res.ExistingHoldings = append(res.ExistingHoldings, ExistingHolding{Row: h, Reason: existingReason(method)})
				continue
			}
			holdings = append(holdings, h)
			res.span(h.On)
		}
		var prices []PriceRow
		for _, pr := range p.Prices {
			k := savedPriceKey{assetID: pr.AssetID, on: pr.On.Format(time.DateOnly)}
			if method, ok := saved.Prices[k]; ok {
				res.ExistingPrices = append(res.ExistingPrices, ExistingPrice{Row: pr, Reason: existingReason(method)})
				continue
			}
			prices = append(prices, pr)
			res.span(pr.On)
		}
		var rates []RateRow
		for _, rt := range p.Rates {
			if method, ok := saved.Rates[rt.On.Format(time.DateOnly)]; ok {
				res.ExistingRates = append(res.ExistingRates, ExistingRate{Row: rt, Reason: existingReason(method)})
				continue
			}
			rates = append(rates, rt)
			res.span(rt.On)
		}

		if res.Holdings, err = st.InsertHoldings(ctx, holdings); err != nil {
			return err
		}
		if res.Prices, err = st.InsertPrices(ctx, prices); err != nil {
			return err
		}
		if res.Rates, err = st.InsertRates(ctx, rates); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return Result{}, fmt.Errorf("import the records of the past product: %w", err)
	}
	return res, nil
}

// CompareTotals compares each weekly total of the past product with the
// total of the valuation of p-switch on the same date, as
// valuation.Service.On gives it. Call it after Import, so that the
// valuation reads the imported rows. The difference is the total of p-switch
// minus the past total, without rounding. A date before the oldest holding
// record has the total 0. The comparisons are in the order of the date, and
// CompareTotals saves nothing. It sends the queries of On once for each
// weekly total.
func (s *Service) CompareTotals(ctx context.Context, totals []WeeklyTotal) ([]TotalComparison, error) {
	sorted := slices.SortedStableFunc(slices.Values(totals), func(a, b WeeklyTotal) int {
		return a.Date.Compare(b.Date)
	})
	comparisons := make([]TotalComparison, 0, len(sorted))
	for _, w := range sorted {
		v, err := s.valuations.On(ctx, w.Date)
		if err != nil {
			return nil, fmt.Errorf("compare the weekly total of %s: %w", w.Date.Format(time.DateOnly), err)
		}
		comparisons = append(comparisons, TotalComparison{
			Date:       w.Date,
			Past:       w.Total,
			Total:      v.Total,
			Difference: v.Total.Sub(w.Total),
		})
	}
	return comparisons, nil
}

// span widens the oldest and the newest date of r to on.
func (r *Result) span(on time.Time) {
	if r.Oldest.IsZero() || on.Before(r.Oldest) {
		r.Oldest = on
	}
	if on.After(r.Newest) {
		r.Newest = on
	}
}

// existingReason returns the reason why a row of the plan is not saved,
// when a row with the record method method has the same key.
func existingReason(method string) SkipReason {
	if method == "manual" {
		return SkipManualRecord
	}
	return SkipAutomaticRecord
}
