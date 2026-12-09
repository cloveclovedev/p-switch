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
		for _, want := range []string{"<!doctype html>", `<a class="link" href="/accounts">口座</a>`, `<a class="link" href="/assets">資産の定義</a>`, `<a class="link" href="/holdings">手動入力</a>`, `<a class="link" href="/prices">価格</a>`, `<a class="link" href="/job-runs">実行の記録</a>`, "<p>" + text + " &lt;b&gt;</p>", "</html>"} {
			if !strings.Contains(body, want) {
				t.Errorf("body = %q, want %q in it", body, want)
			}
		}
	}
}

func TestRenderStatus_AnswersWithStatus(t *testing.T) {
	fsys := fstest.MapFS{"templates/test.html": {Data: []byte(`{{define "content"}}<p>{{.}}</p>{{end}}`)}}
	rec := httptest.NewRecorder()
	RenderStatus(rec, MustParse(fsys, "templates/test.html"), http.StatusUnprocessableEntity, "wrong")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
	if got, want := rec.Header().Get("Content-Type"), "text/html; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if !strings.Contains(rec.Body.String(), "<p>wrong</p>") {
		t.Errorf("body = %q, want the page", rec.Body.String())
	}
}

func TestRender_ErrorGivesNoPartialPage(t *testing.T) {
	var logged bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(old) })

	rec := render(`{{define "content"}}<p>start</p>{{.Missing}}{{end}}`, struct{}{})
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if got, want := rec.Header().Get("Content-Type"), "text/plain; charset=utf-8"; got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if got, want := rec.Body.String(), "internal server error\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if !strings.Contains(logged.String(), "Missing") {
		t.Errorf("log = %q, want the cause", &logged)
	}
}

func TestMustParse_PanicsOnWrongTemplate(t *testing.T) {
	tests := []struct {
		name, content string
	}{
		{"syntax error", `{{define "content"}}`},
		{"no content", `{{define "other"}}{{end}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("MustParse did not panic")
				}
			}()
			MustParse(fstest.MapFS{"test.html": {Data: []byte(tt.content)}}, "test.html")
		})
	}
}

func TestMustParse_PanicsOnWrongLayout(t *testing.T) {
	old := layoutHTML
	t.Cleanup(func() { layoutHTML = old })
	layoutHTML = "{{if}}"

	defer func() {
		got := recover()
		if err, ok := got.(error); !ok || !strings.Contains(err.Error(), "page/layout") {
			t.Errorf("panic = %v, want the error of the layout", got)
		}
	}()
	MustParse(fstest.MapFS{"test.html": {Data: []byte(`{{define "content"}}{{end}}`)}}, "test.html")
}

func TestMustParse_PageFileDoesNotReplaceLayout(t *testing.T) {
	fsys := fstest.MapFS{"templates/layout.html": {Data: []byte(`outside{{define "content"}}inside{{end}}`)}}
	rec := httptest.NewRecorder()
	Render(rec, MustParse(fsys, "templates/layout.html"), nil)
	body := rec.Body.String()
	if !strings.Contains(body, "<!doctype html>") || !strings.Contains(body, "inside") || strings.Contains(body, "outside") {
		t.Errorf("body = %q, want the layout with the content", body)
	}
}
