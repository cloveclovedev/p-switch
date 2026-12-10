package dashboard

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/mkuri/p-switch/internal/valuation"
)

// openTag returns the start tag of the element with the id in body.
func openTag(t *testing.T, body, id string) string {
	t.Helper()
	before, rest, ok := strings.Cut(body, ` id="`+id+`"`)
	if !ok {
		t.Fatalf("body = %q, want the element %s", body, id)
	}
	start := strings.LastIndex(before, "<")
	end, _, _ := strings.Cut(rest, ">")
	return before[start:] + ` id="` + id + `"` + end + ">"
}

func TestDashboard_LayoutOrder(t *testing.T) {
	p := newPeriodPage(t)
	account := p.insertAccount(t, "Example Broker")
	unpriced := p.insertAsset(t, "Example Unpriced Fund", "EXU")
	p.insertHolding(t, account, unpriced, "1999-12-20", "7")

	// Today is 2000-01-01. The holding record of 1998-06-01 is old, so the
	// page has a warning.
	body := p.showAt(t, 0)
	last := -1
	for _, id := range []string{
		"warnings", "total", "change-day-before", "change-month-before", "left-out",
		"trend-chart", "allocation-asset", "allocation-account", "allocation-kind", "holdings",
	} {
		i := strings.Index(body, ` id="`+id+`"`)
		if i < 0 {
			t.Fatalf("body = %q, want the element %s", body, id)
		}
		if i < last {
			t.Errorf("the element %s comes before the element before it in the list", id)
		}
		last = i
	}
}

func TestDashboard_HoldingsFolded(t *testing.T) {
	p := newPeriodPage(t)
	body := p.showAt(t, 0)
	before, _, ok := strings.Cut(body, ` id="holdings"`)
	if !ok {
		t.Fatalf("body = %q, want the holdings table", body)
	}
	start := strings.LastIndex(before, "<details")
	if start < 0 || strings.Contains(before[start:], "</details>") {
		t.Fatalf("body = %q, want the holdings table inside a details element", body)
	}
	tag, _, _ := strings.Cut(before[start:], ">")
	if strings.Contains(tag, "open") {
		t.Errorf("details = %q, want it closed at first", tag+">")
	}
}

func TestDashboard_ChangeDirection(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccount(t, "Example Bank")
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, account, fund, "1999-12-31", "2")
	p.insertPrice(t, fund, "1999-12-31", "100")
	p.insertPrice(t, fund, "2000-01-01", "150")

	for _, tc := range []struct {
		price, want string
		mark        string
	}{
		{"150", "+100円", "increase"},
		{"50", "-100円", "decrease"},
		{"100", "0円", ""},
	} {
		p.exec(t, `UPDATE prices SET value = $1 WHERE asset_definition_id = $2 AND priced_on = '2000-01-01'`, tc.price, fund)
		// Today is 2000-01-01. A month before, 1999-12-01, has no holding
		// record.
		body := p.showAt(t, 0)
		if got := shown(t, body, "change-day-before"); got != tc.want {
			t.Errorf("price %s: change-day-before = %q, want %q", tc.price, got, tc.want)
		}
		checkMark(t, openTag(t, body, "change-day-before"), tc.mark)
		if got := shown(t, body, "change-month-before"); got != notAvailable {
			t.Errorf("price %s: change-month-before = %q, want %q", tc.price, got, notAvailable)
		}
		checkMark(t, openTag(t, body, "change-month-before"), "")
	}
}

// checkMark checks that the start tag of a change carries the mark of the
// direction, increase or decrease, and no other mark. An empty direction
// wants neither mark.
func checkMark(t *testing.T, tag, direction string) {
	t.Helper()
	for _, d := range []string{"increase", "decrease"} {
		has := strings.Contains(tag, `data-direction="`+d+`"`) && strings.Contains(tag, "text-"+d)
		mentions := strings.Contains(tag, d)
		if d == direction && !has {
			t.Errorf("%s: want the mark %s", tag, d)
		}
		if d != direction && mentions {
			t.Errorf("%s: want no mark %s", tag, d)
		}
	}
}

func TestChangeOf(t *testing.T) {
	from := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		amount    string
		available bool
		want      change
	}{
		{"1234.5", true, change{From: "2000-01-01", Amount: "+1,235円", Available: true, Direction: "increase"}},
		{"-1234.5", true, change{From: "2000-01-01", Amount: "-1,235円", Available: true, Direction: "decrease"}},
		{"0", true, change{From: "2000-01-01", Amount: "0円", Available: true}},
		{"-0.4", true, change{From: "2000-01-01", Amount: "0円", Available: true}},
		{"0", false, change{From: "2000-01-01"}},
	} {
		c := valuation.Change{From: from, Amount: decimal.RequireFromString(tc.amount), Available: tc.available}
		if got := changeOf(c); got != tc.want {
			t.Errorf("changeOf(%s, available %t) = %+v, want %+v", tc.amount, tc.available, got, tc.want)
		}
	}
}
