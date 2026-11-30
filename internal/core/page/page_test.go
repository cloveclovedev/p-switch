package page

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func render(content string, data any) *httptest.ResponseRecorder {
	fsys := fstest.MapFS{"templates/test.html": {Data: []byte(content)}}
	rec := httptest.NewRecorder()
	Render(rec, MustParse(fsys, "templates/test.html"), data)
	return rec
}

func TestRender_PutsContentInLayout(t *testing.T) {
	// Each page has its own copy of the layout.
	for _, text := range []string{"first", "second"} {
		rec := render(`{{define "content"}}<p>{{.}}</p>{{end}}`, text+" <b>")
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		if got, want := rec.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
			t.Errorf("Content-Type = %q, want %q", got, want)
		}
		body := rec.Body.String()
		for _, want := range []string{"<!doctype html>", "<p>" + text + " &lt;b&gt;</p>", "</html>"} {
			if !strings.Contains(body, want) {
				t.Errorf("body = %q, want %q in it", body, want)
			}
		}
	}
}

func TestRender_ErrorGivesNoPartialPage(t *testing.T) {
	tests := []struct {
		name, content, cause string
	}{
		{"error in the content", `{{define "content"}}<p>start</p>{{.Missing}}{{end}}`, "Missing"},
		{"no content", `{{define "other"}}{{end}}`, "content"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logged bytes.Buffer
			old := log.Writer()
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(old) })

			rec := render(tt.content, struct{}{})
			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
			}
			if got, want := rec.Header().Get("Content-Type"), "text/plain; charset=utf-8"; got != want {
				t.Errorf("Content-Type = %q, want %q", got, want)
			}
			if got, want := rec.Body.String(), "internal server error\n"; got != want {
				t.Errorf("body = %q, want %q", got, want)
			}
			if !strings.Contains(logged.String(), tt.cause) {
				t.Errorf("log = %q, want the cause %q", &logged, tt.cause)
			}
		})
	}
}
