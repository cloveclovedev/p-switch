// Package page renders the pages of the features inside one layout, and serves
// the static files.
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

// The template of a page file has the base name of the file, which holds no
// slash, so no page file replaces the layout.
var layout = template.Must(template.New("page/layout").Parse(layoutHTML))

// MustParse returns the template of one page: the layout with the template in
// the file name of fsys, which defines "content". It panics when the template
// does not parse or "content" is missing, so call it when the process starts.
// It does not find an error that appears only when the page is rendered, such
// as a missing field or an error of the HTML escaping.
func MustParse(fsys fs.FS, name string) *template.Template {
	t := template.Must(template.Must(layout.Clone()).ParseFS(fsys, name))
	if t.Lookup("content") == nil {
		panic("page: " + name + " does not define \"content\"")
	}
	return t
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
