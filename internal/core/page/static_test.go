package page

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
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

// The chart libraries are the official files, unchanged. A new version changes
// a hash here and in the design document of the valuation.
var chartLibraries = []struct{ name, sha256 string }{
	{"d3.min.js", "912111098ea99503a6f4967361d2bbdc9dbf58cf9c678c8e27e5b02d1a07f0c1"},
	{"plot.umd.min.js", "0c1f1a0f0ea13cc8fc143bf014dd14ca90abb92d06f9e22a28bb76e42000d131"},
}

func TestStatic_ServesChartLibrariesUnchanged(t *testing.T) {
	for _, lib := range chartLibraries {
		t.Run(lib.name, func(t *testing.T) {
			data, err := fs.ReadFile(static, "static/"+lib.name)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(data)
			if got := hex.EncodeToString(sum[:]); got != lib.sha256 {
				t.Errorf("SHA-256 = %s, want %s", got, lib.sha256)
			}
			rec := get(Static(), "/static/"+lib.name)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if !bytes.Equal(rec.Body.Bytes(), data) {
				t.Errorf("body has %d bytes, want the %d bytes of the file", rec.Body.Len(), len(data))
			}
			// The type comes from the extension. A mime.types file of the
			// system can name either type, and browsers run both.
			contentType := rec.Header().Get("Content-Type")
			if mediaType, _, _ := mime.ParseMediaType(contentType); mediaType != "text/javascript" && mediaType != "application/javascript" {
				t.Errorf("Content-Type = %q, want a JavaScript type", contentType)
			}
		})
	}
}

func TestServeFiles(t *testing.T) {
	const css = ".p-4{padding:1rem}"
	withCSS := fstest.MapFS{
		".gitkeep":       {},
		"app.css":        {Data: []byte(css)},
		"sub/.hidden":    {Data: []byte("hidden")},
		".dir/x.css":     {Data: []byte(css)},
		"sub/.dir/x.css": {Data: []byte(css)},
		"sub/other.css":  {Data: []byte(css)},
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
		{"file in a hidden directory", withCSS, ".dir/x.css", http.StatusNotFound},
		{"file below a hidden directory", withCSS, "sub/.dir/x.css", http.StatusNotFound},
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

func TestServeFiles_Revalidates(t *testing.T) {
	handler := func(content string) http.Handler {
		return serveFiles(fstest.MapFS{"app.css": {Data: []byte(content)}})
	}
	request := func(h http.Handler, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.URL.Path = "app.css"
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	first := request(handler("old"), "")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" {
		t.Fatalf("status = %d, ETag = %q, want %d and an ETag", first.Code, etag, http.StatusOK)
	}
	same := request(handler("old"), etag)
	if same.Code != http.StatusNotModified || same.Body.Len() != 0 {
		t.Errorf("same content: status = %d, body = %q, want %d and no body", same.Code, same.Body, http.StatusNotModified)
	}
	changed := request(handler("new"), etag)
	if changed.Code != http.StatusOK || changed.Body.String() != "new" {
		t.Errorf("new content: status = %d, body = %q, want %d and the new content", changed.Code, changed.Body, http.StatusOK)
	}
	for _, rec := range []*httptest.ResponseRecorder{first, same, changed} {
		if got, want := rec.Header().Get("Cache-Control"), "no-cache"; got != want {
			t.Errorf("status %d: Cache-Control = %q, want %q", rec.Code, got, want)
		}
	}
}

// The last line of .dockerignore that matches a file wins. The test reads only
// the lines for static/, so it does not see a broader pattern, such as
// **/.gitkeep.
func TestDockerignore_KeepsCommittedStaticFiles(t *testing.T) {
	data, err := os.ReadFile("../../../.dockerignore")
	if err != nil {
		t.Fatal(err)
	}
	var rules []string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.TrimPrefix(line, "!"), "internal/core/page/static/") {
			rules = append(rules, line)
		}
	}
	const exclusion = "internal/core/page/static/*"
	if len(rules) == 0 || rules[0] != exclusion {
		t.Fatalf("lines of .dockerignore for static/ = %q, want %q first", rules, exclusion)
	}

	cmd := exec.Command("git", "ls-files", "-z", "--", "static")
	// A git hook sets variables such as GIT_DIR, which point git elsewhere.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "GIT_")
	})
	out, err := cmd.Output()
	if err != nil {
		t.Skipf("git lists no files: %v", err)
	}
	committed := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if !slices.Contains(committed, "static/.gitkeep") {
		t.Fatalf("committed files = %q, want static/.gitkeep in them", committed)
	}
	var want []string
	for _, name := range committed {
		want = append(want, "!internal/core/page/"+name)
	}
	slices.Sort(want)
	got := slices.Sorted(slices.Values(rules[1:]))
	if !slices.Equal(got, want) {
		t.Errorf("lines of .dockerignore after %q = %q, want one for each committed file: %q", exclusion, got, want)
	}
}

func TestRender_LinksTheCSS(t *testing.T) {
	body := render(`{{define "content"}}{{end}}`, nil).Body.String()
	if want := `<link rel="stylesheet" href="/static/app.css">`; !strings.Contains(body, want) {
		t.Errorf("body = %q, want %q in it", body, want)
	}
}
