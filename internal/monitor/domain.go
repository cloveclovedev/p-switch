// Package monitor shows the records of the job runs of worker.
package monitor

import "time"

// japan is the time zone of Japan, which has no daylight saving time.
var japan = time.FixedZone("JST", 9*60*60)

// Result is the result of one run of a job.
type Result string

// The results of a run, as job_runs holds them.
const (
	ResultSuccess Result = "success"
	ResultFailure Result = "failure"
)

// Label is the name of r on a page.
func (r Result) Label() string {
	switch r {
	case ResultSuccess:
		return "成功"
	case ResultFailure:
		return "失敗"
	default:
		return string(r)
	}
}

// Run is one finished run of a job.
type Run struct {
	JobName   string
	StartedAt time.Time
	EndedAt   time.Time
	Result    Result
	// FailureReason is empty for a success.
	FailureReason string
}

// StartedAtJapan is the start time of r in Japan time, to the second.
func (r Run) StartedAtJapan() string {
	return r.StartedAt.In(japan).Format("2006-01-02 15:04:05")
}

// EndedAtJapan is the end time of r in Japan time, to the second.
func (r Run) EndedAtJapan() string {
	return r.EndedAt.In(japan).Format("2006-01-02 15:04:05")
}
