package importer

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mkuri/p-switch/internal/core/japantime"
)

// NotImported counts the price records that the adapter of the dump does not
// turn into records, by their reason.
type NotImported struct {
	// Fixed counts the price rows with a fixed source, the yen included.
	Fixed int
	// Yen counts the other price rows of the yen.
	Yen int
}

// WriteReport writes the report of an import to w as plain English text: the
// saved counts, the oldest and the newest date, and each row that was not
// saved with its reason. A holding or a price that an existing row keeps out
// names its account and asset by id. The time of a skipped price record is
// in Japan time, the time zone of the dates.
func WriteReport(w io.Writer, res Result, notImported NotImported) error {
	var b strings.Builder
	b.WriteString("Import finished.\n\nSaved:\n")
	fmt.Fprintf(&b, "  holding records: %d\n", res.Holdings)
	fmt.Fprintf(&b, "  prices of assets: %d\n", res.Prices)
	fmt.Fprintf(&b, "  rates of the US dollar: %d\n", res.Rates)
	if res.Oldest.IsZero() {
		b.WriteString("  dates: none\n")
	} else {
		fmt.Fprintf(&b, "  oldest date: %s\n", reportDate(res.Oldest))
		fmt.Fprintf(&b, "  newest date: %s\n", reportDate(res.Newest))
	}

	b.WriteString("\nNot saved:\n")
	fmt.Fprintf(&b, "  price rows with a fixed source: %d\n", notImported.Fixed)
	fmt.Fprintf(&b, "  other price rows of the yen: %d\n", notImported.Yen)
	fmt.Fprintf(&b, "  quantity records that a later record of the same date replaced: %d\n", res.Superseded.Quantities)
	fmt.Fprintf(&b, "  price records that a later record of the same date replaced: %d\n", res.Superseded.Prices)
	fmt.Fprintf(&b, "  rate records that a later record of the same date replaced: %d\n", res.Superseded.Rates)
	fmt.Fprintf(&b, "  skipped price records: %d\n", len(res.Skipped))
	for _, s := range res.Skipped {
		r := s.Record
		if r.BaseAsset == "" {
			fmt.Fprintf(&b, "    %s %s: %s\n", r.Time.In(japantime.Zone()).Format(time.RFC3339), r.Code, s.Reason)
		} else {
			fmt.Fprintf(&b, "    %s %s (base asset %s): %s\n", r.Time.In(japantime.Zone()).Format(time.RFC3339), r.Code, r.BaseAsset, s.Reason)
		}
	}
	fmt.Fprintf(&b, "  holding records that an existing row keeps out: %d\n", len(res.ExistingHoldings))
	for _, e := range res.ExistingHoldings {
		fmt.Fprintf(&b, "    %s account id %d, asset id %d: %s\n", reportDate(e.Row.On), e.Row.AccountID, e.Row.AssetID, e.Reason)
	}
	fmt.Fprintf(&b, "  prices that an existing row keeps out: %d\n", len(res.ExistingPrices))
	for _, e := range res.ExistingPrices {
		fmt.Fprintf(&b, "    %s asset id %d: %s\n", reportDate(e.Row.On), e.Row.AssetID, e.Reason)
	}
	fmt.Fprintf(&b, "  rates that an existing row keeps out: %d\n", len(res.ExistingRates))
	for _, e := range res.ExistingRates {
		fmt.Fprintf(&b, "    %s: %s\n", reportDate(e.Row.On), e.Reason)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// WriteComparisons writes the comparison of each weekly total to w as plain
// English text: the date, the past total, the total of p-switch, and the
// difference, each rounded to whole yen, half away from zero. It rounds the
// difference itself, not the difference of the two rounded totals.
func WriteComparisons(w io.Writer, comparisons []TotalComparison) error {
	var b strings.Builder
	fmt.Fprintf(&b, "\nWeekly totals (difference = total of p-switch - past total, in yen): %d\n", len(comparisons))
	for _, c := range comparisons {
		fmt.Fprintf(&b, "  %s past %s, p-switch %s, difference %s\n", reportDate(c.Date), c.Past.Round(0), c.Total.Round(0), c.Difference.Round(0))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// WriteUnmatched writes the names of u to w as plain English text, each list
// under its own heading.
func WriteUnmatched(w io.Writer, u Unmatched) error {
	var b strings.Builder
	b.WriteString("Import saved nothing: the quantity records hold names that p-switch does not know.\n")
	for _, list := range []struct {
		heading string
		names   []string
	}{
		{"Accounts that match no account (add the account, or a line to the file of -accounts):", u.Accounts},
		{"Accounts that match an account that another past name also matches:", u.SharedAccounts},
		{"Codes that match no asset definition (add the asset definition):", u.Codes},
	} {
		if len(list.names) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s\n", list.heading)
		for _, n := range list.names {
			fmt.Fprintf(&b, "  %s\n", n)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func reportDate(t time.Time) string {
	return t.UTC().Format(time.DateOnly)
}
