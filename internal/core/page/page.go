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

// MustParse returns the template of one page: the layout with the template in
// the file name of fsys, which defines "content". It panics when the layout or
// the template does not parse or "content" is missing, so call it when the
// process that shows the page starts. It does not find an error that appears
// only when the page is rendered, such as a missing field or an error of the
// HTML escaping.
func MustParse(fsys fs.FS, name string) *template.Template {
	// The template of a page file has the base name of the file, which holds
	// no slash, so the name of a page file never replaces the layout. A page
	// file that defines "page/layout" still can.
	layout := template.Must(template.New("page/layout").Parse(layoutHTML))
	t := template.Must(layout.ParseFS(fsys, name))
	if t.Lookup("content") == nil {
		panic("page: " + name + " does not define \"content\"")
	}
	return t
}

// Render answers with the page that t makes from data. It writes nothing
// before the page is complete, so that an error gives a clean 500. The log
// holds the cause of the error, and the response does not.
func Render(w http.ResponseWriter, t *template.Template, data any) {
	RenderStatus(w, t, http.StatusOK, data)
}

// RenderStatus is Render with the status code status, such as 422 for a form
// with wrong fields. An error still gives 500.
func RenderStatus(w http.ResponseWriter, t *template.Template, status int, data any) {
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		slog.Error("render the page", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}
