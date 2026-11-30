// Package page renders the pages of the features inside one layout.
package page

import (
	"bytes"
	_ "embed"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
)

//go:embed layout.html
var layoutHTML string

var layout = template.Must(template.New("layout.html").Parse(layoutHTML))

// MustParse returns the template of one page: the layout with the template in
// the file name of fsys, which defines "content". It panics when the template
// is wrong, so call it when the process starts.
func MustParse(fsys fs.FS, name string) *template.Template {
	return template.Must(template.Must(layout.Clone()).ParseFS(fsys, name))
}

// Render answers with the page that t makes from data. It writes nothing
// before the page is complete, so that an error gives a clean 500. The log
// holds the cause of the error, and the response does not.
func Render(w http.ResponseWriter, t *template.Template, data any) {
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		slog.Error("render the page", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}
