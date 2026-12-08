package dashboard

import (
	"fmt"
	"html"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mkuri/p-switch/internal/asset"
)

const warningsHeading = "警告"

// insertAccountWith saves an account in use with the update method and
// returns its id.
func (p *dashboardPage) insertAccountWith(t *testing.T, name string, method asset.UpdateMethod) int64 {
	t.Helper()
	return p.insertID(t, `INSERT INTO accounts (name, update_method, in_use)
		VALUES ($1, $2, true) RETURNING id`, name, method)
}

// setInUse marks the account as in use or not in use.
func (p *dashboardPage) setInUse(t *testing.T, account int64, inUse bool) {
	t.Helper()
	p.exec(t, `UPDATE accounts SET in_use = $2 WHERE id = $1`, account, inUse)
}

// daysBefore returns the day n days before 2000-01-01, the first day of the
// clock of a synctest bubble, as YYYY-MM-DD.
func daysBefore(n int) string {
	return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -n).Format(time.DateOnly)
}

// warnings returns the text of each warning in body, unescaped as a browser
// shows it. It returns nil when body has no warnings section.
func warnings(t *testing.T, body string) []string {
	t.Helper()
	_, rest, ok := strings.Cut(body, `<section id="warnings"`)
	if !ok {
		if strings.Contains(body, `id="warnings"`) || strings.Contains(body, ">"+warningsHeading+"<") {
			t.Errorf("body = %q, want the warnings in a section, or no warnings", body)
		}
		return nil
	}
	section, _, _ := strings.Cut(rest, "</section>")
	var items []string
	for _, li := range strings.Split(section, "<li")[1:] {
		_, li, _ = strings.Cut(li, ">")
		li, _, _ = strings.Cut(li, "</li>")
		items = append(items, html.UnescapeString(untag(li)))
	}
	return items
}

// warning is the text of the warning on an account whose newest holding
// record is on heldOn.
func warning(account, heldOn string) string {
	return account + "（最も新しい保有記録 " + heldOn + "）"
}

func checkWarnings(t *testing.T, body string, want ...string) {
	t.Helper()
	if got := warnings(t, body); !slices.Equal(got, want) {
		t.Errorf("warnings = %q, want %q", got, want)
	}
}

func TestWarnings_DaysOfUpdateMethod(t *testing.T) {
	p := newDashboardPage(t)
	fund := p.insertAsset(t, "Example Fund", "EXF")
	for _, a := range []struct {
		name   string
		method asset.UpdateMethod
		days   int
	}{
		{"Manual Bank 35", asset.UpdateManual, 35},
		{"Manual Bank 36", asset.UpdateManual, 36},
		{"Sample Exchange 2", asset.UpdateAutomatic, 2},
		{"Sample Exchange 3", asset.UpdateAutomatic, 3},
	} {
		account := p.insertAccountWith(t, a.name, a.method)
		// Only the newest holding record counts.
		p.insertHolding(t, account, fund, daysBefore(a.days+10), "1")
		p.insertHolding(t, account, fund, daysBefore(a.days), "1")
	}
	// Today is 2000-01-01.
	checkWarnings(t, p.showAt(t, 0),
		warning("Manual Bank 36", "1999-11-26"),
		warning("Sample Exchange 3", "1999-12-29"))
}

func TestWarnings_TodayInJapanTime(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccountWith(t, "Example Bank", asset.UpdateManual)
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, account, fund, daysBefore(35), "1")

	synctest.Test(t, func(t *testing.T) {
		// The clock of the bubble starts at 2000-01-01 00:00 UTC.
		time.Sleep(14*time.Hour + 59*time.Minute)
		checkWarnings(t, p.show(t))

		// 15:00 UTC is 00:00 of 2000-01-02 in Japan, 36 days after the record.
		time.Sleep(time.Minute)
		checkWarnings(t, p.show(t), warning("Example Bank", "1999-11-27"))
	})
}

func TestWarnings_DaysOfSettings(t *testing.T) {
	p := newDashboardPageWith(t, Days{Automatic: 0, Manual: 10, Price: 7, Coefficient: 365})
	fund := p.insertAsset(t, "Example Fund", "EXF")
	for _, a := range []struct {
		name   string
		method asset.UpdateMethod
		days   int
	}{
		{"Manual Bank 10", asset.UpdateManual, 10},
		{"Manual Bank 11", asset.UpdateManual, 11},
		{"Sample Exchange 0", asset.UpdateAutomatic, 0},
		{"Sample Exchange 1", asset.UpdateAutomatic, 1},
	} {
		account := p.insertAccountWith(t, a.name, a.method)
		p.insertHolding(t, account, fund, daysBefore(a.days), "1")
	}
	checkWarnings(t, p.showAt(t, 0),
		warning("Manual Bank 11", "1999-12-21"),
		warning("Sample Exchange 1", "1999-12-31"))
}

func TestWarnings_NoSectionWithoutWarning(t *testing.T) {
	p := newDashboardPage(t)
	// An account without a holding record gets no warning.
	p.insertAccountWith(t, "Empty Bank", asset.UpdateManual)
	body := p.showAt(t, 0)
	if strings.Contains(body, `id="warnings"`) || strings.Contains(body, warningsHeading) {
		t.Errorf("body = %q, want no warnings section", body)
	}
}

func TestWarnings_NotInUse(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccountWith(t, "Old Bank", asset.UpdateManual)
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, account, fund, daysBefore(100), "1")
	want := warning("Old Bank", "1999-09-23")
	checkWarnings(t, p.showAt(t, 0), want)

	p.setInUse(t, account, false)
	checkWarnings(t, p.showAt(t, 0))

	p.setInUse(t, account, true)
	checkWarnings(t, p.showAt(t, 0), want)
}

func TestWarnings_WarningsBeforeTotal(t *testing.T) {
	p := newDashboardPage(t)
	account := p.insertAccountWith(t, "Old Bank", asset.UpdateManual)
	fund := p.insertAsset(t, "Example Fund", "EXF")
	p.insertHolding(t, account, fund, daysBefore(100), "1")
	body := p.showAt(t, 0)
	w, total := strings.Index(body, `id="warnings"`), strings.Index(body, `id="total"`)
	if w < 0 || total < 0 || w > total {
		t.Errorf("body = %q, want the warnings before the total", body)
	}
}

func TestWarnings_OneQueryForAnyNumber(t *testing.T) {
	p := newDashboardPage(t)
	// added returns the statements of a page view minus those of the
	// valuation of today alone.
	added := func() int64 {
		t.Helper()
		before := p.statements.Count()
		if _, err := p.valuations.Today(t.Context()); err != nil {
			t.Fatal(err)
		}
		valuation := p.statements.Count() - before
		before = p.statements.Count()
		p.show(t)
		return p.statements.Count() - before - valuation
	}
	// One statement reads the holding records, one the prices, and one the
	// coefficients.
	if n := added(); n != 3 {
		t.Errorf("the warnings added %d statements for no account, want 3", n)
	}
	fund := p.insertAsset(t, "Example Fund", "EXF")
	for i := range 4 {
		account := p.insertAccountWith(t, fmt.Sprintf("Old Bank %d", i), asset.UpdateManual)
		p.insertHolding(t, account, fund, "1999-01-01", "1")
	}
	body := p.show(t)
	if n := len(warnings(t, body)); n != 4 {
		t.Fatalf("warnings = %d, want 4", n)
	}
	if n := added(); n != 3 {
		t.Errorf("the warnings added %d statements for 4 accounts, want 3", n)
	}
}
