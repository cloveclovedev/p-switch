package page

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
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

// serveFiles serves the files of fsys. It lists no directory and hides every
// path with a segment that starts with a dot. It reads every file once for the
// entity tags, and panics when a file is not readable.
func serveFiles(fsys fs.FS) http.Handler {
	etags := make(map[string]string)
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		etags[name] = fmt.Sprintf(`"%x"`, sha256.Sum256(data))
		return nil
	})
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		etag, ok := etags[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		// Embedded files have no modification time, so the browser revalidates
		// with the entity tag.
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, fsys, name)
	})
}
