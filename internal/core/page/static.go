package page

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The image build writes static/app.css. A build without it has no CSS, and
// .gitkeep keeps the directory there.
//
//go:embed all:static
var static embed.FS

// Static answers the requests below /static/ with the embedded files.
func Static() http.Handler {
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // the path above is valid
	}
	return http.StripPrefix("/static/", serveFiles(files))
}

// serveFiles serves the files of fsys. It lists no directory and hides the
// files whose name starts with a dot.
func serveFiles(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		info, err := fs.Stat(fsys, name)
		if err != nil || info.IsDir() || strings.HasPrefix(path.Base(name), ".") {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, fsys, name)
	})
}
