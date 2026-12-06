package job

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/mkuri/p-switch/internal/core/config"
)

// closedStore returns a store whose every write fails at once, so that the
// tests with the fake clock need no database.
func closedStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("pgx", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return NewStore(db)
}

// captureLog returns a buffer that gets the log until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

func loadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func times(values ...string) []config.TimeOfDay {
	var out []config.TimeOfDay
	for _, v := range values {
		var t config.TimeOfDay
		t.Hour = int(v[0]-'0')*10 + int(v[1]-'0')
		t.Minute = int(v[3]-'0')*10 + int(v[4]-'0')
		out = append(out, t)
	}
	return out
}

func TestNext(t *testing.T) {
	tokyo := loadLocation(t, "Asia/Tokyo")
	newYork := loadLocation(t, "America/New_York")
	for _, tt := range []struct {
		name  string
		times []config.TimeOfDay
		loc   *time.Location
		after time.Time
		want  time.Time
	}{
		{"before the first time", times("06:00", "18:00"), tokyo,
			time.Date(2026, 1, 10, 5, 59, 0, 0, tokyo), time.Date(2026, 1, 10, 6, 0, 0, 0, tokyo)},
		{"at a set time, the next one", times("06:00", "18:00"), tokyo,
			time.Date(2026, 1, 10, 6, 0, 0, 0, tokyo), time.Date(2026, 1, 10, 18, 0, 0, 0, tokyo)},
		{"after the last time, the next day", times("18:00", "06:00"), tokyo,
			time.Date(2026, 1, 10, 18, 0, 1, 0, tokyo), time.Date(2026, 1, 11, 6, 0, 0, 0, tokyo)},
		{"in the time zone, not in UTC", times("08:00"), tokyo,
			time.Date(2026, 1, 9, 23, 30, 0, 0, time.UTC), time.Date(2026, 1, 11, 8, 0, 0, 0, tokyo)},
		{"at the end of a month", times("00:00"), tokyo,
			time.Date(2026, 1, 31, 12, 0, 0, 0, tokyo), time.Date(2026, 2, 1, 0, 0, 0, 0, tokyo)},
		{"across a change of daylight saving time", times("12:00"), newYork,
			time.Date(2026, 3, 7, 13, 0, 0, 0, newYork), time.Date(2026, 3, 8, 12, 0, 0, 0, newYork)},
		{"no times", nil, tokyo,
			time.Date(2026, 1, 10, 6, 0, 0, 0, tokyo), time.Time{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Next(tt.times, tt.loc, tt.after); !got.Equal(tt.want) {
				t.Errorf("Next = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPrevious(t *testing.T) {
	tokyo := loadLocation(t, "Asia/Tokyo")
	newYork := loadLocation(t, "America/New_York")
	for _, tt := range []struct {
		name  string
		times []config.TimeOfDay
		loc   *time.Location
		at    time.Time
		want  time.Time
	}{
		{"after the first time", times("06:00", "18:00"), tokyo,
			time.Date(2026, 1, 10, 6, 1, 0, 0, tokyo), time.Date(2026, 1, 10, 6, 0, 0, 0, tokyo)},
		{"at a set time, that one", times("06:00", "18:00"), tokyo,
			time.Date(2026, 1, 10, 18, 0, 0, 0, tokyo), time.Date(2026, 1, 10, 18, 0, 0, 0, tokyo)},
		{"before the first time, the day before", times("18:00", "06:00"), tokyo,
			time.Date(2026, 1, 10, 5, 59, 0, 0, tokyo), time.Date(2026, 1, 9, 18, 0, 0, 0, tokyo)},
		{"in the time zone, not in UTC", times("08:00"), tokyo,
			time.Date(2026, 1, 9, 23, 30, 0, 0, time.UTC), time.Date(2026, 1, 10, 8, 0, 0, 0, tokyo)},
		{"at the start of a month", times("23:00"), tokyo,
			time.Date(2026, 2, 1, 12, 0, 0, 0, tokyo), time.Date(2026, 1, 31, 23, 0, 0, 0, tokyo)},
		{"across a change of daylight saving time", times("12:00"), newYork,
			time.Date(2026, 3, 8, 11, 0, 0, 0, newYork), time.Date(2026, 3, 7, 12, 0, 0, 0, newYork)},
		{"no times", nil, tokyo,
			time.Date(2026, 1, 10, 6, 0, 0, 0, tokyo), time.Time{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := previous(tt.times, tt.loc, tt.at); !got.Equal(tt.want) {
				t.Errorf("previous = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMissed(t *testing.T) {
	tokyo := loadLocation(t, "Asia/Tokyo")
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, tokyo)
	setTime := time.Date(2026, 1, 10, 6, 0, 0, 0, tokyo)
	for _, tt := range []struct {
		name      string
		times     []config.TimeOfDay
		lastStart time.Time
		want      bool
	}{
		{"last run before the last set time", times("06:00", "18:00"), setTime.Add(-time.Second), true},
		{"last run days before", times("06:00", "18:00"), setTime.AddDate(0, 0, -3), true},
		{"last run at the last set time", times("06:00", "18:00"), setTime, false},
		{"last run after the last set time", times("06:00", "18:00"), setTime.Add(time.Hour), false},
		{"no run", times("06:00", "18:00"), time.Time{}, true},
		{"no times", nil, time.Time{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := missed(tt.times, tokyo, now, tt.lastStart)
			if ok != tt.want {
				t.Errorf("missed = %v, want %v", ok, tt.want)
			}
			if ok && !got.Equal(setTime) {
				t.Errorf("missed set time = %v, want %v", got, setTime)
			}
		})
	}
}

func TestRun_MissedJobRunsOnceAtTheStart(t *testing.T) {
	logged := captureLog(t)
	tokyo := loadLocation(t, "Asia/Tokyo")
	synctest.Test(t, func(t *testing.T) {
		// The fake clock starts at 2000-01-01 09:00 in Tokyo. The last run of
		// the job is at 1999-12-31 00:00, before three passed set times:
		// 12-31 06:00, 12-31 18:00, and 01-01 06:00.
		began := time.Now()
		var r recorder
		s := Schedule{Location: tokyo, Jobs: []Scheduled{
			{r.job("prices", nil), times("06:00", "18:00")},
		}}
		runFrom(t, s, map[string]time.Time{"prices": time.Date(1999, 12, 31, 0, 0, 0, 0, tokyo)}, 48*time.Hour)
		at := func(day, hour int) start { return start{"prices", time.Date(2000, 1, day, hour, 0, 0, 0, tokyo)} }
		checkStarts(t, r.got(), []start{{"prices", began}, at(1, 18), at(2, 6), at(2, 18), at(3, 6)})
	})
	if out := logged.String(); !strings.Contains(out, "job missed a set time, so it runs now job=prices set_time=2000-01-01T06:00:00.000+09:00") {
		t.Errorf("log does not hold the missed set time:\n%s", out)
	}
}

func TestRun_JobThatRanAfterItsLastSetTimeWaits(t *testing.T) {
	tokyo := loadLocation(t, "Asia/Tokyo")
	for _, tt := range []struct {
		name string
		work func(context.Context) error
	}{
		{"success", nil},
		{"failure", func(context.Context) error { return errors.New("made-up failure") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var r recorder
				s := Schedule{Location: tokyo, Jobs: []Scheduled{
					{r.job("prices", tt.work), times("06:00", "18:00")},
				}}
				// The last run started at the last set time, 06:00, and its
				// result is not in the records that loop gets.
				lastStart := time.Date(2000, 1, 1, 6, 0, 0, 0, tokyo)
				runFrom(t, s, map[string]time.Time{"prices": lastStart}, 24*time.Hour)
				at := func(day, hour int) start { return start{"prices", time.Date(2000, 1, day, hour, 0, 0, 0, tokyo)} }
				checkStarts(t, r.got(), []start{at(1, 18), at(2, 6)})
			})
		})
	}
}

func TestRun_JobWithNoRunRunsOnceAtTheStart(t *testing.T) {
	tokyo := loadLocation(t, "Asia/Tokyo")
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		var r recorder
		s := Schedule{Location: tokyo, Jobs: []Scheduled{
			{r.job("new-job", nil), times("06:00", "18:00")},
			{r.job("ran", nil), times("12:00")},
			{r.job("no-times", nil), nil},
		}}
		runFrom(t, s, map[string]time.Time{"ran": began}, 12*time.Hour)
		at := func(name string, hour int) start { return start{name, time.Date(2000, 1, 1, hour, 0, 0, 0, tokyo)} }
		checkStarts(t, r.got(), []start{{"new-job", began}, at("ran", 12), at("new-job", 18)})
	})
}

func TestRun_MissedJobsRunInListOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{
			{r.job("second-name", nil), times("12:00")},
			{r.job("first-name", nil), times("18:00")},
		}}
		runFrom(t, s, nil, time.Hour)
		checkStarts(t, r.got(), []start{{"second-name", began}, {"first-name", began}})
	})
}

func TestRun_FailsWhenTheRecordsCannotBeRead(t *testing.T) {
	var r recorder
	s := Schedule{Location: time.UTC, Jobs: []Scheduled{{r.job("never-runs", nil), times("00:00")}}}
	err := s.Run(t.Context(), closedStore(t))
	if err == nil || !strings.Contains(err.Error(), "read the last runs of the jobs") {
		t.Errorf("Run = %v, want an error of the read", err)
	}
	checkStarts(t, r.got(), nil)
}

// start is one start of a job.
type start struct {
	job string
	at  time.Time
}

// recorder records the starts of the jobs that it makes.
type recorder struct {
	mu     sync.Mutex
	starts []start
}

// job returns a job that records each start and then does work. A nil work
// succeeds at once.
func (r *recorder) job(name string, work func(context.Context) error) Job {
	return Job{Name: name, Run: func(ctx context.Context) error {
		r.mu.Lock()
		r.starts = append(r.starts, start{name, time.Now()})
		r.mu.Unlock()
		if work == nil {
			return nil
		}
		return work(ctx)
	}}
}

func (r *recorder) got() []start {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.starts)
}

// startedAt returns the last starts for loop in which each job of s last
// started at the moment at.
func startedAt(s Schedule, at time.Time) map[string]time.Time {
	lastStarts := make(map[string]time.Time)
	for _, j := range s.Jobs {
		lastStarts[j.Job.Name] = at
	}
	return lastStarts
}

// runFor runs s for d of the fake clock, then stops it, and waits for the end.
// Each job last started at the start of the fake clock, so no job missed a
// set time.
func runFor(t *testing.T, s Schedule, d time.Duration) {
	t.Helper()
	runFrom(t, s, startedAt(s, time.Now()), d)
}

// runFrom runs the loop of s with lastStarts for d of the fake clock, then
// stops it, and waits for the end.
func runFrom(t *testing.T, s Schedule, lastStarts map[string]time.Time, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	store := closedStore(t)
	go func() {
		s.loop(ctx, store, lastStarts)
		close(done)
	}()
	time.Sleep(d)
	cancel()
	<-done
}

func checkStarts(t *testing.T, got, want []start) {
	t.Helper()
	if !slices.EqualFunc(got, want, func(a, b start) bool { return a.job == b.job && a.at.Equal(b.at) }) {
		t.Errorf("starts:\n%v\nwant:\n%v", got, want)
	}
}

func TestRun_TwoTimesOverThreeDays(t *testing.T) {
	tokyo := loadLocation(t, "Asia/Tokyo")
	synctest.Test(t, func(t *testing.T) {
		// The fake clock starts at 2000-01-01 00:00 UTC, which is 09:00 in Tokyo.
		var r recorder
		s := Schedule{Location: tokyo, Jobs: []Scheduled{
			{r.job("prices", nil), times("06:00", "18:00")},
		}}
		runFor(t, s, 72*time.Hour)
		at := func(day, hour int) start { return start{"prices", time.Date(2000, 1, day, hour, 0, 0, 0, tokyo)} }
		checkStarts(t, r.got(), []start{at(1, 18), at(2, 6), at(2, 18), at(3, 6), at(3, 18), at(4, 6)})
	})
}

func TestRun_JobsRunAtTheirOwnTimes(t *testing.T) {
	logged := captureLog(t)
	tokyo := loadLocation(t, "Asia/Tokyo")
	synctest.Test(t, func(t *testing.T) {
		var r recorder
		s := Schedule{Location: tokyo, Jobs: []Scheduled{
			{r.job("fails", func(context.Context) error { return errors.New("made-up failure") }), times("07:00", "19:00")},
			{r.job("succeeds", nil), times("12:00")},
		}}
		runFor(t, s, 48*time.Hour)
		at := func(name string, day, hour int) start {
			return start{name, time.Date(2000, 1, day, hour, 0, 0, 0, tokyo)}
		}
		checkStarts(t, r.got(), []start{
			at("succeeds", 1, 12), at("fails", 1, 19),
			at("fails", 2, 7), at("succeeds", 2, 12), at("fails", 2, 19),
			at("fails", 3, 7),
		})
	})
	out := logged.String()
	for _, want := range []string{
		"job started job=fails", "job failed job=fails error=\"made-up failure\"",
		"job started job=succeeds", "job ended job=succeeds",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log does not hold %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "job ended job=fails") {
		t.Errorf("log holds an end of success for the failed job:\n%s", out)
	}
}

func TestRun_FailedRecordDoesNotStopTheLoop(t *testing.T) {
	logged := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{
			{r.job("first", nil), times("01:00")},
			{r.job("second", nil), times("02:00")},
		}}
		runFor(t, s, 24*time.Hour)
		at := func(name string, hour int) start { return start{name, time.Date(2000, 1, 1, hour, 0, 0, 0, time.UTC)} }
		checkStarts(t, r.got(), []start{at("first", 1), at("second", 2)})
	})
	out := logged.String()
	for _, want := range []string{
		`job run not recorded job=first error="record the run of job \"first\": sql: database is closed"`,
		"job run not recorded job=second",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log does not hold %q:\n%s", want, out)
		}
	}
}

func TestRun_SameTimeInListOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{
			{r.job("second-name", nil), times("10:00")},
			{r.job("first-name", nil), times("10:00")},
		}}
		runFor(t, s, 24*time.Hour)
		at := time.Date(2000, 1, 1, 10, 0, 0, 0, time.UTC)
		checkStarts(t, r.got(), []start{{"second-name", at}, {"first-name", at}})
	})
}

func TestRun_SetTimesDuringARunStartTheJobOnce(t *testing.T) {
	tokyo := loadLocation(t, "Asia/Tokyo")
	threeHours := func(context.Context) error {
		time.Sleep(3 * time.Hour)
		return nil
	}
	at := func(name string, hour int) start { return start{name, time.Date(2000, 1, 1, hour, 0, 0, 0, tokyo)} }

	t.Run("another job", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var r recorder
			s := Schedule{Location: tokyo, Jobs: []Scheduled{
				{r.job("long", threeHours), times("10:00")},
				{r.job("short", nil), times("11:00", "12:00")},
			}}
			runFor(t, s, 24*time.Hour)
			checkStarts(t, r.got(), []start{at("long", 10), at("short", 13)})
		})
	})
	t.Run("the same job", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var r recorder
			s := Schedule{Location: tokyo, Jobs: []Scheduled{
				{r.job("long", threeHours), times("10:00", "11:00", "12:00")},
			}}
			runFor(t, s, 24*time.Hour)
			checkStarts(t, r.got(), []start{at("long", 10), at("long", 13)})
		})
	})
}

func TestRun_StopsAfterTheRunningJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{
			{r.job("stops-worker", func(context.Context) error {
				cancel()
				time.Sleep(time.Minute)
				return nil
			}), times("01:00")},
			{r.job("never-runs", nil), times("01:00")},
		}}
		s.loop(ctx, closedStore(t), startedAt(s, time.Now()))
		if got, want := time.Now(), time.Date(2000, 1, 1, 1, 1, 0, 0, time.UTC); !got.Equal(want) {
			t.Errorf("loop returned at %v, want %v, after the running job", got, want)
		}
		checkStarts(t, r.got(), []start{{"stops-worker", time.Date(2000, 1, 1, 1, 0, 0, 0, time.UTC)}})
	})
}

func TestRun_StoppedRunIsNotRecorded(t *testing.T) {
	logged := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{
			{r.job("stopped", func(ctx context.Context) error {
				time.Sleep(time.Minute)
				cancel()
				<-ctx.Done()
				return fmt.Errorf("made-up work: %w", ctx.Err())
			}), times("01:00")},
			{r.job("never-runs", nil), times("01:00")},
		}}
		s.loop(ctx, closedStore(t), startedAt(s, time.Now()))
		checkStarts(t, r.got(), []start{{"stopped", time.Date(2000, 1, 1, 1, 0, 0, 0, time.UTC)}})
	})
	out := logged.String()
	if want := `job stopped, so its run is not recorded job=stopped error="made-up work: context canceled"`; !strings.Contains(out, want) {
		t.Errorf("log does not hold %q:\n%s", want, out)
	}
	// The closed store fails every write, so a write of the run would log it.
	for _, unwanted := range []string{"job run not recorded", "job failed", "job ended"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("log holds %q for the stopped run:\n%s", unwanted, out)
		}
	}
}

func TestRun_RunThatSucceedsAfterTheStopIsRecorded(t *testing.T) {
	logged := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{
			{r.job("finishes", func(ctx context.Context) error {
				cancel()
				<-ctx.Done()
				return nil
			}), times("01:00")},
			{r.job("never-runs", nil), times("01:00")},
		}}
		s.loop(ctx, closedStore(t), startedAt(s, time.Now()))
		checkStarts(t, r.got(), []start{{"finishes", time.Date(2000, 1, 1, 1, 0, 0, 0, time.UTC)}})
	})
	out := logged.String()
	// The closed store fails the write, so the log shows that worker tried it.
	for _, want := range []string{"job ended job=finishes", `job run not recorded job=finishes error="record the run of job \"finishes\": sql: database is closed"`} {
		if !strings.Contains(out, want) {
			t.Errorf("log does not hold %q:\n%s", want, out)
		}
	}
}

func TestRecordContext(t *testing.T) {
	t.Run("before the stop", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			recordCtx, recordCancel := recordContext(ctx)
			defer recordCancel()
			cancel()
			if _, ok := recordCtx.Deadline(); ok || recordCtx.Err() != nil {
				t.Errorf("record context: deadline %v, error %v, want no deadline and no end after the stop", ok, recordCtx.Err())
			}
		})
	})
	t.Run("after the stop", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			recordCtx, recordCancel := recordContext(ctx)
			defer recordCancel()
			if recordCtx.Err() != nil {
				t.Fatalf("record context ended: %v", recordCtx.Err())
			}
			if deadline, ok := recordCtx.Deadline(); !ok || !deadline.Equal(time.Now().Add(5*time.Second)) {
				t.Errorf("record context deadline = %v, %v, want 5 seconds from now", deadline, ok)
			}
		})
	})
}

func TestRun_WaitsAtMostAMinuteAtATime(t *testing.T) {
	var buf bytes.Buffer
	// slog.SetDefault also changes the output and the flags of the log package.
	old, oldWriter, oldFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(old)
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
	})
	setTime := time.Date(2000, 1, 1, 3, 0, 0, 0, time.UTC)
	synctest.Test(t, func(t *testing.T) {
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{{r.job("three-hours-later", nil), times("03:00")}}}
		runFor(t, s, 4*time.Hour)
		checkStarts(t, r.got(), []start{{"three-hours-later", setTime}})
	})
	// One timer for the whole gap would fire late by the time that the host
	// sleeps, so each wait is at most one minute.
	waits := 0
	for line := range bytes.Lines(buf.Bytes()) {
		var entry struct {
			Msg     string        `json:"msg"`
			SetTime time.Time     `json:"set_time"`
			Wait    time.Duration `json:"wait"`
		}
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatal(err)
		}
		if entry.Msg != "waiting for the set time" || !entry.SetTime.Equal(setTime) {
			continue
		}
		waits++
		if entry.Wait <= 0 || entry.Wait > time.Minute {
			t.Errorf("a wait of %v, want at most one minute", entry.Wait)
		}
	}
	if want := 3 * 60; waits != want {
		t.Errorf("%d waits, want %d of one minute each", waits, want)
	}
}

func TestRun_PanicIsAFailure(t *testing.T) {
	logged := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{
			{r.job("panics", func(context.Context) error { panic("made-up panic") }), times("07:00", "19:00")},
			{r.job("succeeds", nil), times("12:00")},
		}}
		runFor(t, s, 24*time.Hour)
		at := func(name string, hour int) start { return start{name, time.Date(2000, 1, 1, hour, 0, 0, 0, time.UTC)} }
		checkStarts(t, r.got(), []start{at("panics", 7), at("succeeds", 12), at("panics", 19)})
	})
	out := logged.String()
	for _, want := range []string{`job failed job=panics error="panic: made-up panic" stack=`, "job ended job=succeeds"} {
		if !strings.Contains(out, want) {
			t.Errorf("log does not hold %q:\n%s", want, out)
		}
	}
}

func TestCall_PanicKeepsAnError(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value any
		want  string
	}{
		{"error", context.DeadlineExceeded, "panic: context deadline exceeded"},
		{"text", "made-up panic", "panic: made-up panic"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stack, err := call(t.Context(), Job{Name: "panics", Run: func(context.Context) error { panic(tt.value) }})
			if stack == nil || err == nil || err.Error() != tt.want {
				t.Fatalf("call = %d bytes of stack, %v, want a stack and %q", len(stack), err, tt.want)
			}
			if e, ok := tt.value.(error); ok && !errors.Is(err, e) {
				t.Errorf("errors.Is(%v, %v) = false, want true", err, e)
			}
		})
	}
}

func TestRun_NoJobWaitsForTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runFor(t, Schedule{Location: time.UTC}, 24*time.Hour)
	})
}

func TestRun_JobWithNoTimesNeverRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r recorder
		s := Schedule{Location: time.UTC, Jobs: []Scheduled{
			{r.job("no-times", nil), nil},
			{r.job("daily", nil), times("10:00")},
		}}
		runFor(t, s, 24*time.Hour)
		checkStarts(t, r.got(), []start{{"daily", time.Date(2000, 1, 1, 10, 0, 0, 0, time.UTC)}})
	})
}

func TestPlan(t *testing.T) {
	tokyo := loadLocation(t, "Asia/Tokyo")
	noop := func(context.Context) error { return nil }
	jobs := []Job{{"b-job", noop}, {"a-job", noop}, {"no-times", noop}}

	t.Run("matches the list with the settings", func(t *testing.T) {
		logged := captureLog(t)
		s, err := Plan(jobs, config.Worker{Location: tokyo, Jobs: map[string]config.Job{
			"a-job": {TimesOfDay: times("06:00")},
			"b-job": {TimesOfDay: times("07:00", "08:00")},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if s.Location != tokyo {
			t.Errorf("Location = %v, want %v", s.Location, tokyo)
		}
		var names []string
		for _, j := range s.Jobs {
			names = append(names, j.Job.Name)
		}
		if want := []string{"b-job", "a-job"}; !slices.Equal(names, want) {
			t.Errorf("jobs = %v, want %v in the order of the list", names, want)
		}
		if got, want := s.Jobs[0].Times, times("07:00", "08:00"); !slices.Equal(got, want) {
			t.Errorf("times of b-job = %v, want %v", got, want)
		}
		if out := logged.String(); !strings.Contains(out, "does not run job=no-times") {
			t.Errorf("log = %q, want the job with no times", out)
		}
	})
	t.Run("unknown job", func(t *testing.T) {
		_, err := Plan(jobs, config.Worker{Location: tokyo, Jobs: map[string]config.Job{
			"a-job":   {TimesOfDay: times("06:00")},
			"made-up": {TimesOfDay: times("06:00")},
		}})
		if err == nil || !strings.Contains(err.Error(), `"made-up"`) {
			t.Errorf("Plan = %v, want an error that names the job", err)
		}
	})
	t.Run("empty list and no job in the settings", func(t *testing.T) {
		s, err := Plan(nil, config.Worker{Location: tokyo})
		if err != nil || len(s.Jobs) != 0 {
			t.Errorf("Plan = %v, %v, want no job and no error", s, err)
		}
	})
}
