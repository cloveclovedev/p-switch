// Package importer imports the holding records and the prices of the past
// product once.
package importer

import (
	"cmp"
	"slices"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/asset"
	"github.com/mkuri/p-switch/internal/core/japantime"
)

// QuantityRecord is the quantity of an asset in an account of the past
// product at a time. Account is the past name of the account, and Code is
// the code of the asset.
type QuantityRecord struct {
	Time     time.Time
	Account  string
	Code     string
	Quantity decimal.Decimal
}

// PriceRecord is one price in yen of one unit of an asset at a time.
// BaseAsset is the code of the asset that the past product estimated the
// price from, or empty when the price was not estimated.
type PriceRecord struct {
	Time      time.Time
	Code      string
	Price     decimal.Decimal
	BaseAsset string
}

// Rate is the rate of the US dollar in yen at a time.
type Rate struct {
	Time time.Time
	Rate decimal.Decimal
}

// WeeklyTotal is the total value in yen on a date of the past product. Date
// is the start of the date in UTC.
type WeeklyTotal struct {
	Date  time.Time
	Total decimal.Decimal
}

// TotalComparison compares a weekly total of the past product with the total
// of p-switch on the same date.
type TotalComparison struct {
	// Date is the date of the weekly total, at midnight in UTC.
	Date time.Time
	// Past is the total in yen of the past product.
	Past decimal.Decimal
	// Total is the total in yen of the valuation of p-switch on Date.
	Total decimal.Decimal
	// Difference is Total minus Past, without rounding.
	Difference decimal.Decimal
}

// Records holds the records of the past product.
type Records struct {
	Quantities   []QuantityRecord
	Prices       []PriceRecord
	Rates        []Rate
	WeeklyTotals []WeeklyTotal
}

// RenameTable maps the past name of an account to the display name of an
// account of p-switch.
type RenameTable map[string]string

// HoldingRow is a holding record to save: the quantity of an asset
// definition in an account on a date.
type HoldingRow struct {
	AccountID int64
	AssetID   int64
	// On is the date in Japan time, at midnight in UTC.
	On       time.Time
	Quantity decimal.Decimal
}

// PriceRow is a price in yen to save, for the price unit size of the asset
// definition. BaseID is the asset definition that the past product estimated
// the price from, or 0 when the price was not estimated.
type PriceRow struct {
	AssetID int64
	// On is the date in Japan time, at midnight in UTC.
	On     time.Time
	Price  decimal.Decimal
	BaseID int64
}

// RateRow is a rate of the US dollar in yen to save.
type RateRow struct {
	// On is the date in Japan time, at midnight in UTC.
	On   time.Time
	Rate decimal.Decimal
}

// SkipReason is the reason why a price record is not saved.
type SkipReason string

// The reasons why a price record is not saved.
const (
	// SkipUnmatchedCode means that no asset definition has the code.
	SkipUnmatchedCode SkipReason = "unmatched code"
	// SkipUnmatchedBaseAsset means that no asset definition has the code of
	// the base asset.
	SkipUnmatchedBaseAsset SkipReason = "unmatched base asset"
	// SkipBaseAssetItself means that the base asset is the asset of the
	// price itself.
	SkipBaseAssetItself SkipReason = "base asset is the asset itself"
)

// SkippedPrice is a price record that is not saved, with its reason.
type SkippedPrice struct {
	Record PriceRecord
	Reason SkipReason
}

// Unmatched lists what the quantity records hold and p-switch does not know.
// Each list is sorted and holds each name once.
type Unmatched struct {
	// Accounts are the past names of accounts that match no account.
	Accounts []string
	// SharedAccounts are the past names of accounts that match an account
	// that another past name also matches.
	SharedAccounts []string
	// Codes are the codes that match no asset definition.
	Codes []string
}

// Empty reports whether nothing is unmatched.
func (u Unmatched) Empty() bool {
	return len(u.Accounts) == 0 && len(u.SharedAccounts) == 0 && len(u.Codes) == 0
}

// Superseded counts the records that lost to a later record of the same key
// and date.
type Superseded struct {
	Quantities int
	Prices     int
	Rates      int
}

// Plan is the result of the rules of the import: the rows to save, the
// skipped price records, and the unmatched names. When Unmatched is not
// empty, the plan holds no rows to save.
type Plan struct {
	Holdings   []HoldingRow
	Prices     []PriceRow
	Rates      []RateRow
	Skipped    []SkippedPrice
	Unmatched  Unmatched
	Superseded Superseded
}

// plan turns the records of the past product into the rows to save.
//
// The date of a record is its date in Japan time. Of several records of one
// key and date, the record of the latest time wins, and of two records of
// the same time, the later one in the list. The key is the past account and
// the code for quantities, the code for prices, and nothing more for rates.
//
// A past name of an account in renames matches the account with the given
// display name. Any other past name matches the account with the same
// display name. Accounts not in use match too. A code matches the asset
// definition with exactly the same code.
//
// The price of a row is the past price times the price unit size of the asset
// definition of the price, without rounding, also when the price is
// estimated. Quantities and rates stay as they are.
//
// A quantity record with an unmatched account or code, or with an account
// that another past name also matches, gives a plan with only the unmatched
// names. A price record whose code or base asset matches nothing, or whose
// base asset is the asset of the price itself, is skipped with its reason.
func plan(r Records, accounts []asset.Account, definitions []asset.AssetDefinition, renames RenameTable) Plan {
	var p Plan

	quantities := latest(r.Quantities, func(q QuantityRecord) quantityKey {
		return quantityKey{account: q.Account, code: q.Code, on: japantime.Day(q.Time)}
	}, func(q QuantityRecord) time.Time { return q.Time }, &p.Superseded.Quantities)
	prices := latest(r.Prices, func(pr PriceRecord) priceKey {
		return priceKey{code: pr.Code, on: japantime.Day(pr.Time)}
	}, func(pr PriceRecord) time.Time { return pr.Time }, &p.Superseded.Prices)
	rates := latest(r.Rates, func(rt Rate) time.Time {
		return japantime.Day(rt.Time)
	}, func(rt Rate) time.Time { return rt.Time }, &p.Superseded.Rates)

	accountIDs := matchAccounts(quantities, accounts, renames, &p.Unmatched)
	byCode := make(map[string]asset.AssetDefinition, len(definitions))
	for _, d := range definitions {
		byCode[d.Code] = d
	}

	unmatchedCodes := map[string]bool{}
	for _, q := range quantities {
		d, ok := byCode[q.Code]
		if !ok {
			unmatchedCodes[q.Code] = true
			continue
		}
		accountID, ok := accountIDs[q.Account]
		if !ok {
			continue
		}
		p.Holdings = append(p.Holdings, HoldingRow{AccountID: accountID, AssetID: d.ID, On: japantime.Day(q.Time), Quantity: q.Quantity})
	}
	p.Unmatched.Codes = sortedKeys(unmatchedCodes)
	if !p.Unmatched.Empty() {
		return Plan{Unmatched: p.Unmatched}
	}

	for _, pr := range prices {
		d, ok := byCode[pr.Code]
		if !ok {
			p.Skipped = append(p.Skipped, SkippedPrice{Record: pr, Reason: SkipUnmatchedCode})
			continue
		}
		var baseID int64
		if pr.BaseAsset != "" {
			base, ok := byCode[pr.BaseAsset]
			if !ok {
				p.Skipped = append(p.Skipped, SkippedPrice{Record: pr, Reason: SkipUnmatchedBaseAsset})
				continue
			}
			if base.ID == d.ID {
				p.Skipped = append(p.Skipped, SkippedPrice{Record: pr, Reason: SkipBaseAssetItself})
				continue
			}
			baseID = base.ID
		}
		value := pr.Price.Mul(decimal.NewFromInt(d.PriceUnitSize))
		p.Prices = append(p.Prices, PriceRow{AssetID: d.ID, On: japantime.Day(pr.Time), Price: value, BaseID: baseID})
	}
	for _, rt := range rates {
		p.Rates = append(p.Rates, RateRow{On: japantime.Day(rt.Time), Rate: rt.Rate})
	}

	slices.SortFunc(p.Holdings, func(a, b HoldingRow) int {
		return cmp.Or(a.On.Compare(b.On), cmp.Compare(a.AccountID, b.AccountID), cmp.Compare(a.AssetID, b.AssetID))
	})
	slices.SortFunc(p.Prices, func(a, b PriceRow) int {
		return cmp.Or(a.On.Compare(b.On), cmp.Compare(a.AssetID, b.AssetID))
	})
	slices.SortFunc(p.Rates, func(a, b RateRow) int { return a.On.Compare(b.On) })
	slices.SortStableFunc(p.Skipped, func(a, b SkippedPrice) int {
		return cmp.Or(a.Record.Time.Compare(b.Record.Time), cmp.Compare(a.Record.Code, b.Record.Code))
	})
	return p
}

type quantityKey struct {
	account string
	code    string
	on      time.Time
}

type priceKey struct {
	code string
	on   time.Time
}

// latest keeps, of the records of one key, the record of the latest time. Of
// two records of the same time, it keeps the later one in the list. It adds
// the number of the records that lost to superseded. The result is in the
// order of the first record of each key.
func latest[R any, K comparable](records []R, key func(R) K, at func(R) time.Time, superseded *int) []R {
	index := map[K]int{}
	var kept []R
	for _, r := range records {
		k := key(r)
		i, ok := index[k]
		if !ok {
			index[k] = len(kept)
			kept = append(kept, r)
			continue
		}
		*superseded++
		if !at(r).Before(at(kept[i])) {
			kept[i] = r
		}
	}
	return kept
}

// matchAccounts returns the id of the account of each past name of the
// quantity records that matches one account, and adds the other past names
// to u.
func matchAccounts(quantities []QuantityRecord, accounts []asset.Account, renames RenameTable, u *Unmatched) map[string]int64 {
	byName := make(map[string]int64, len(accounts))
	for _, a := range accounts {
		byName[a.Name] = a.ID
	}
	matched := map[string]int64{}
	pastNames := map[int64][]string{}
	unmatched := map[string]bool{}
	for _, q := range quantities {
		if _, seen := matched[q.Account]; seen || unmatched[q.Account] {
			continue
		}
		name := q.Account
		if renamed, ok := renames[q.Account]; ok {
			name = renamed
		}
		id, ok := byName[name]
		if !ok {
			unmatched[q.Account] = true
			continue
		}
		matched[q.Account] = id
		pastNames[id] = append(pastNames[id], q.Account)
	}
	shared := map[string]bool{}
	for _, names := range pastNames {
		if len(names) < 2 {
			continue
		}
		for _, n := range names {
			shared[n] = true
			delete(matched, n)
		}
	}
	u.Accounts = sortedKeys(unmatched)
	u.SharedAccounts = sortedKeys(shared)
	return matched
}

func sortedKeys(set map[string]bool) []string {
	var keys []string
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
