package monitor

import (
	"database/sql"
	"embed"
	"html/template"
	"log/slog"
	"net/http"

	"github.com/mkuri/p-switch/internal/core/page"
)

//go:embed templates
var templates embed.FS

// Handler answers the requests for the page of the run records.
type Handler struct {
	service *Service
	jobRuns *template.Template
}

// NewHandler parses the template of the page of the run records, which reads
// db. It panics when the template is wrong, so only the process that serves
// the page calls it.
func NewHandler(db *sql.DB) *Handler {
	return &Handler{
		service: NewService(NewStore(db)),
		jobRuns: page.MustParse(templates, "templates/job_runs.html"),
	}
}

// Routes adds the route of the page of the run records to mux.
func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /job-runs", h.JobRuns)
}

// jobRunsData is the data of the template of the run records.
type jobRunsData struct {
	Runs []Run
}

// JobRuns answers GET /job-runs with the last run of each job.
func (h *Handler) JobRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := h.service.LastRuns(r.Context())
	if err != nil {
		slog.Error("serve the page of the run records", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	page.Render(w, h.jobRuns, jobRunsData{Runs: runs})
}
