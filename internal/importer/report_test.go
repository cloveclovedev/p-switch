package importer

import (
	"strings"
	"testing"
	"time"
)

func TestWriteReport(t *testing.T) {
	res := Result{
		Holdings: 2, Prices: 1, Rates: 1,
		Skipped: []SkippedPrice{{
			Record: PriceRecord{Time: time.Date(2024, 1, 5, 3, 0, 0, 0, time.UTC), Code: "AAA", BaseAsset: "ZZZ"},
			Reason: SkipUnmatchedBaseAsset,
		}},
		ExistingHoldings: []ExistingHolding{{Row: HoldingRow{AccountID: 3, AssetID: 4, On: day(2024, 1, 6)}, Reason: SkipManualRecord}},
		ExistingPrices:   []ExistingPrice{{Row: PriceRow{AssetID: 4, On: day(2024, 1, 7)}, Reason: SkipAutomaticRecord}},
		ExistingRates:    []ExistingRate{{Row: RateRow{On: day(2024, 1, 8)}, Reason: SkipAutomaticRecord}},
		Superseded:       Superseded{Quantities: 5, Prices: 6, Rates: 7},
		Oldest:           day(2024, 1, 5),
		Newest:           day(2024, 1, 9),
	}
	var b strings.Builder
	if err := WriteReport(&b, res, NotImported{Fixed: 8, Yen: 9}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  holding records: 2\n  prices of assets: 1\n  rates of the US dollar: 1\n",
		"  oldest date: 2024-01-05\n  newest date: 2024-01-09\n",
		"  price rows with a fixed source: 8\n  other price rows of the yen: 9\n",
		"same date replaced: 5\n", "same date replaced: 6\n", "same date replaced: 7\n",
		"    2024-01-05T12:00:00+09:00 AAA (base asset ZZZ): unmatched base asset\n",
		"  holding records that an existing row keeps out: 1\n    2024-01-06 account id 3, asset id 4: manual record exists\n",
		"  prices that an existing row keeps out: 1\n    2024-01-07 asset id 4: automatic record exists\n",
		"  rates that an existing row keeps out: 1\n    2024-01-08: automatic record exists\n",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("report = %q, want %q", b.String(), want)
		}
	}
}

func TestWriteReport_SkippedTimeInJapanTime(t *testing.T) {
	res := Result{Skipped: []SkippedPrice{{
		Record: PriceRecord{Time: time.Date(2024, 1, 5, 16, 0, 0, 0, time.UTC), Code: "AAA"},
		Reason: SkipUnmatchedCode,
	}}}
	var b strings.Builder
	if err := WriteReport(&b, res, NotImported{}); err != nil {
		t.Fatal(err)
	}
	if want := "    2024-01-06T01:00:00+09:00 AAA: unmatched code\n"; !strings.Contains(b.String(), want) {
		t.Errorf("report = %q, want %q", b.String(), want)
	}
}

func TestWriteComparisons(t *testing.T) {
	comparisons := []TotalComparison{
		{Date: day(2024, 1, 7), Past: dec(t, "100.5"), Total: dec(t, "90"), Difference: dec(t, "-10.5")},
		// The difference is rounded itself: 90 - 101 would give -11.
		{Date: day(2024, 1, 14), Past: dec(t, "100.5"), Total: dec(t, "90.4999999999999999999999999999"), Difference: dec(t, "-10.0000000000000000000000000001")},
		{Date: day(2024, 1, 21), Past: dec(t, "90.4"), Total: dec(t, "90"), Difference: dec(t, "-0.4")},
	}
	var b strings.Builder
	if err := WriteComparisons(&b, comparisons); err != nil {
		t.Fatal(err)
	}
	want := ": 3\n" +
		"  2024-01-07 past 101, p-switch 90, difference -11\n" +
		"  2024-01-14 past 101, p-switch 90, difference -10\n" +
		"  2024-01-21 past 90, p-switch 90, difference 0\n"
	if !strings.Contains(b.String(), want) {
		t.Errorf("comparisons = %q, want %q", b.String(), want)
	}
}

func TestWriteReport_NothingSaved(t *testing.T) {
	var b strings.Builder
	if err := WriteReport(&b, Result{}, NotImported{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "  dates: none\n") {
		t.Errorf("report = %q, want no dates", b.String())
	}
}

func TestWriteUnmatched(t *testing.T) {
	var b strings.Builder
	if err := WriteUnmatched(&b, Unmatched{SharedAccounts: []string{"Old Bank A", "Old Bank B"}, Codes: []string{"ZZZ"}}); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	if strings.Contains(got, "match no account") {
		t.Errorf("report = %q, want no heading of an empty list", got)
	}
	for _, want := range []string{"another past name also matches:\n  Old Bank A\n  Old Bank B\n", "asset definition):\n  ZZZ\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("report = %q, want %q", got, want)
		}
	}
}
