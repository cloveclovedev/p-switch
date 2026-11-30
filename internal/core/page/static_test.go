package page

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestStatic_ListsNoDirectoryAndHidesGitkeep(t *testing.T) {
	if _, err := fs.Stat(static, "static/.gitkeep"); err != nil {
		t.Fatalf("a clone without app.css has nothing to embed: %v", err)
	}
	for _, target := range []string{"/static/", "/static/.", "/static/.gitkeep", "/static/missing.css"} {
		if rec := get(Static(), target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want %d", target, rec.Code, http.StatusNotFound)
		}
	}
}

func TestServeFiles(t *testing.T) {
	const css = ".p-4{padding:1rem}"
	withCSS := fstest.MapFS{
		".gitkeep":      {},
		"app.css":       {Data: []byte(css)},
		"sub/.hidden":   {Data: []byte("hidden")},
		"sub/other.css": {Data: []byte(css)},
	}
	withoutCSS := fstest.MapFS{".gitkeep": {}}
	tests := []struct {
		name string
		fsys fs.FS
		path string
		want int
	}{
		{"file", withCSS, "app.css", http.StatusOK},
		{"file in a directory", withCSS, "sub/other.css", http.StatusOK},
		{"top directory", withCSS, "", http.StatusNotFound},
		{"directory", withCSS, "sub", http.StatusNotFound},
		{"directory with a slash", withCSS, "sub/", http.StatusNotFound},
		{"gitkeep", withCSS, ".gitkeep", http.StatusNotFound},
		{"hidden file in a directory", withCSS, "sub/.hidden", http.StatusNotFound},
		{"path to the parent", withCSS, "sub/../app.css", http.StatusNotFound},
		{"no CSS was built", withoutCSS, "app.css", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.StripPrefix("/static/", serveFiles(tt.fsys))
			rec := get(h, "/static/"+tt.path)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
			if tt.want != http.StatusOK {
				return
			}
			if got, want := rec.Header().Get("Content-Type"), "text/css; charset=utf-8"; got != want {
				t.Errorf("Content-Type = %q, want %q", got, want)
			}
			if got := rec.Body.String(); got != css {
				t.Errorf("body = %q, want %q", got, css)
			}
		})
	}
}

func TestRender_LinksTheCSS(t *testing.T) {
	body := render(`{{define "content"}}{{end}}`, nil).Body.String()
	if want := `<link rel="stylesheet" href="/static/app.css">`; !strings.Contains(body, want) {
		t.Errorf("body = %q, want %q in it", body, want)
	}
}
