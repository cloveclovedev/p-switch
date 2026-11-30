package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboard_ShowsThatThereIsNoData(t *testing.T) {
	rec := httptest.NewRecorder()
	NewHandler().Show(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got, want := rec.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	body := rec.Body.String()
	for _, want := range []string{"p-switch", "まだデータがありません。", "</html>"} {
		if !strings.Contains(body, want) {
			t.Errorf("body = %q, want %q in it", body, want)
		}
	}
}
