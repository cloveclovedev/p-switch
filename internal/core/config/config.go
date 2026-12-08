// Package config reads the settings that are not secret from a TOML file.
package config

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config holds the settings of p-switch.
type Config struct {
	HTTP         HTTP         `toml:"http"`
	Database     Database     `toml:"database"`
	Worker       Worker       `toml:"worker"`
	Healthchecks Healthchecks `toml:"healthchecks"`
	Migrate      Migrate      `toml:"migrate"`
	Backup       Backup       `toml:"backup"`
	Dashboard    Dashboard    `toml:"dashboard"`
}

// HTTP holds the settings of the HTTP server.
type HTTP struct {
	// Address is the address that the server listens on.
	Address string `toml:"address"`
}

// Database holds the settings of the connection to PostgreSQL. The password
// itself is never a setting.
type Database struct {
	Host    string `toml:"host"`
	Port    int    `toml:"port"`
	Name    string `toml:"name"`
	User    string `toml:"user"`
	SSLMode string `toml:"ssl_mode"`
	// PasswordFile is the path of the file that holds the password.
	PasswordFile string `toml:"password_file"`
}

// Worker holds the settings of the schedule of worker.
type Worker struct {
	// TimeZone is the IANA name of the time zone of the times of the jobs.
	TimeZone string `toml:"time_zone"`
	// Jobs holds the settings of each job by the name of the job.
	Jobs map[string]Job `toml:"jobs"`
	// Location is the checked TimeZone.
	Location *time.Location `toml:"-"`
}

// Job holds the settings of one job of worker.
type Job struct {
	// Times holds the times of day of the runs, as HH:MM in 24 hours.
	Times []string `toml:"times"`
	// TimesOfDay holds the checked Times in the same order.
	TimesOfDay []TimeOfDay `toml:"-"`
}

// TimeOfDay is a time of day in the time zone of worker.
type TimeOfDay struct {
	Hour   int
	Minute int
}

// Healthchecks holds the settings of the pings to Healthchecks.io. The ping key
// itself is never a setting.
type Healthchecks struct {
	// PingURL is the base address of the pings.
	PingURL string `toml:"ping_url"`
	// PingKeyFile is the path of the file that holds the ping key. Without it,
	// worker sends no ping.
	PingKeyFile string `toml:"ping_key_file"`
}

// Migrate holds the settings of the subcommand migrate. The passwords
// themselves are never a setting. The connection uses the host, port, name,
// and ssl_mode of Database. Only migrate reads this table, so Load does not
// require it; Validate checks it.
type Migrate struct {
	// User is the database user that owns the tables.
	User string `toml:"user"`
	// PasswordFile is the path of the file that holds the password of User.
	PasswordFile string `toml:"password_file"`
	// AppUser is the database user of web and worker. migrate sets its
	// password.
	AppUser string `toml:"app_user"`
	// AppPasswordFile is the path of the file that holds the password of
	// AppUser.
	AppPasswordFile string `toml:"app_password_file"`
}

// Backup holds the settings of the dump. Only export reads this table, so Load
// does not require it.
type Backup struct {
	// InboxDir is the directory that receives the dump. It has no default, so
	// that a dump is never written to a place that nobody set.
	InboxDir string `toml:"inbox_dir"`
}

// Dashboard holds the settings of the warnings of the dashboard. A missing key
// takes its default.
type Dashboard struct {
	// OldHoldingRecordDaysAutomatic and OldHoldingRecordDaysManual are the
	// days after which the newest holding record of an account of automatic
	// retrieval or of manual entry is old.
	OldHoldingRecordDaysAutomatic int `toml:"old_holding_record_days_automatic"`
	OldHoldingRecordDaysManual    int `toml:"old_holding_record_days_manual"`
	// OldPriceDays is the days after which the newest saved price of an
	// asset is old.
	OldPriceDays int `toml:"old_price_days"`
	// OldCoefficientDays is the days after which the date of the last change
	// of the coefficient of an estimated asset is old.
	OldCoefficientDays int `toml:"old_coefficient_days"`
}

// The defaults of the settings of the dashboard.
const (
	defaultOldHoldingRecordDaysAutomatic = 2
	defaultOldHoldingRecordDaysManual    = 35
	defaultOldPriceDays                  = 7
	defaultOldCoefficientDays            = 365
)

// maxDashboardDays is the largest number of days of the settings of the
// dashboard, about 100 years. A larger number would overflow the date that
// adds the days.
const maxDashboardDays = 36500

// validate reports the first number of days of d that is negative or larger
// than maxDashboardDays.
func (d Dashboard) validate() error {
	for _, s := range []struct {
		key   string
		value int
	}{
		{"old_holding_record_days_automatic", d.OldHoldingRecordDaysAutomatic},
		{"old_holding_record_days_manual", d.OldHoldingRecordDaysManual},
		{"old_price_days", d.OldPriceDays},
		{"old_coefficient_days", d.OldCoefficientDays},
	} {
		if s.value < 0 || s.value > maxDashboardDays {
			return fmt.Errorf("dashboard.%s is %d, want 0 to %d", s.key, s.value, maxDashboardDays)
		}
	}
	return nil
}

// Validate reports the first empty setting of m, and an app_user that is the
// same as user.
func (m Migrate) Validate() error {
	for _, s := range []struct{ key, value string }{
		{"user", m.User},
		{"password_file", m.PasswordFile},
		{"app_user", m.AppUser},
		{"app_password_file", m.AppPasswordFile},
	} {
		if s.value == "" {
			return fmt.Errorf("migrate.%s is empty", s.key)
		}
	}
	// migrate would give the owner the password of app_password_file, and
	// Atlas could not log in at the next run.
	if m.AppUser == m.User {
		return fmt.Errorf("migrate.app_user is %q, the same as migrate.user, want another user", m.AppUser)
	}
	return nil
}

// The environment variables that override a setting, for the values that
// change by deployment.
const (
	envDatabaseHost            = "P_SWITCH_DATABASE_HOST"
	envDatabasePasswordFile    = "P_SWITCH_DATABASE_PASSWORD_FILE"
	envHealthchecksPingKeyFile = "P_SWITCH_HEALTHCHECKS_PING_KEY_FILE"
	envBackupInboxDir          = "P_SWITCH_BACKUP_INBOX_DIR"
)

// knownKeys holds the exact name of each table and key of Config, except the
// tables and keys below worker.jobs. isJobKey checks those.
var knownKeys = []string{
	"http", "http.address",
	"database", "database.host", "database.port", "database.name",
	"database.user", "database.ssl_mode", "database.password_file",
	"worker", "worker.time_zone", "worker.jobs",
	"healthchecks", "healthchecks.ping_url", "healthchecks.ping_key_file",
	"migrate", "migrate.user", "migrate.password_file",
	"migrate.app_user", "migrate.app_password_file",
	"backup", "backup.inbox_dir",
	"dashboard", "dashboard.old_holding_record_days_automatic",
	"dashboard.old_holding_record_days_manual", "dashboard.old_price_days",
	"dashboard.old_coefficient_days",
}

// isJobKey reports whether key is the table of a job or its times. The name of
// a job is free here, and validate checks it.
func isJobKey(key toml.Key) bool {
	if len(key) < 3 || key[0] != "worker" || key[1] != "jobs" {
		return false
	}
	return len(key) == 3 || len(key) == 4 && key[3] == "times"
}

var sslModes = []string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}

// Load reads the settings file at path, applies the overrides of the
// environment, and validates the result. Every error names path or the
// environment variable.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read the settings file: %w", err)
	}
	cfg, err := parse(string(data))
	if err != nil {
		return Config{}, fmt.Errorf("settings file %s: %w", path, err)
	}
	if err := cfg.override(); err != nil {
		return Config{}, err
	}
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("settings file %s: %w", path, err)
	}
	return cfg, nil
}

// override replaces the settings that the environment holds.
func (c *Config) override() error {
	for _, o := range []struct {
		name  string
		value *string
	}{
		{envDatabaseHost, &c.Database.Host},
		{envDatabasePasswordFile, &c.Database.PasswordFile},
		{envHealthchecksPingKeyFile, &c.Healthchecks.PingKeyFile},
		{envBackupInboxDir, &c.Backup.InboxDir},
	} {
		value, ok := os.LookupEnv(o.name)
		if !ok {
			continue
		}
		if value == "" {
			return fmt.Errorf("environment variable %s is empty", o.name)
		}
		*o.value = value
	}
	return nil
}

func parse(data string) (Config, error) {
	// Decode keeps the value of a key that data does not hold.
	cfg := Config{Dashboard: Dashboard{
		OldHoldingRecordDaysAutomatic: defaultOldHoldingRecordDaysAutomatic,
		OldHoldingRecordDaysManual:    defaultOldHoldingRecordDaysManual,
		OldPriceDays:                  defaultOldPriceDays,
		OldCoefficientDays:            defaultOldCoefficientDays,
	}}
	meta, err := toml.Decode(data, &cfg)
	if err != nil {
		return Config{}, err
	}
	// meta.Undecoded is not enough: Decode also accepts a key that differs from
	// a known key only in case.
	var unknown []string
	for _, key := range meta.Keys() {
		if name := key.String(); !slices.Contains(knownKeys, name) && !isJobKey(key) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return Config{}, fmt.Errorf("unknown key: %s", strings.Join(unknown, ", "))
	}
	// Decode ignores a value of another type for a map. An implicit table has no
	// type.
	if t := meta.Type("worker", "jobs"); t != "" && t != "Hash" {
		return Config{}, errors.New("worker.jobs is not a table")
	}
	return cfg, nil
}

// validate checks the settings, and fills the checked values of Worker and of
// each Job.
func (c *Config) validate() error {
	if c.HTTP.Address == "" {
		return errors.New("http.address is empty")
	}
	_, port, err := net.SplitHostPort(c.HTTP.Address)
	if err != nil {
		return fmt.Errorf("http.address: %w", err)
	}
	if port == "" {
		return fmt.Errorf("http.address %q has no port", c.HTTP.Address)
	}
	if err := c.Database.validate(); err != nil {
		return err
	}
	if err := c.Worker.validate(); err != nil {
		return err
	}
	if err := c.Healthchecks.validate(); err != nil {
		return err
	}
	return c.Dashboard.validate()
}

func (d Database) validate() error {
	for _, s := range []struct{ key, value string }{
		{"host", d.Host},
		{"name", d.Name},
		{"user", d.User},
		{"password_file", d.PasswordFile},
	} {
		if s.value == "" {
			return fmt.Errorf("database.%s is empty", s.key)
		}
	}
	if d.Port < 1 || d.Port > 65535 {
		return fmt.Errorf("database.port is %d, want 1 to 65535", d.Port)
	}
	if !slices.Contains(sslModes, d.SSLMode) {
		return fmt.Errorf("database.ssl_mode is %q, want one of: %s", d.SSLMode, strings.Join(sslModes, ", "))
	}
	return nil
}

func (w *Worker) validate() error {
	switch w.TimeZone {
	case "":
		return errors.New("worker.time_zone is empty")
	case "Local":
		return errors.New(`worker.time_zone is "Local", want an IANA name such as "Asia/Tokyo"`)
	}
	location, err := time.LoadLocation(w.TimeZone)
	if err != nil {
		return fmt.Errorf("worker.time_zone: %w", err)
	}
	if !exactZoneName(w.TimeZone) {
		// The same text as the error of LoadLocation on Linux.
		return fmt.Errorf("worker.time_zone: unknown time zone %s", w.TimeZone)
	}
	w.Location = location
	names := slices.Sorted(maps.Keys(w.Jobs))
	for _, name := range names {
		job := w.Jobs[name]
		if err := job.validate(name); err != nil {
			return err
		}
		w.Jobs[name] = job
	}
	return nil
}

// zoneDirs holds the directories of the zone files that time.LoadLocation
// reads on Unix, in its order.
var zoneDirs = []string{"/usr/share/zoneinfo", "/usr/share/lib/zoneinfo", "/usr/lib/locale/TZ", "/etc/zoneinfo"}

// exactZoneName reports whether name matches the name of its zone file in
// case. A file system that ignores case, such as the one of macOS, opens
// "asia/tokyo", but Linux refuses it. The data that the time package holds
// itself compares names exactly, so a name outside zoneDirs is exact.
func exactZoneName(name string) bool {
	if name == "UTC" {
		// LoadLocation knows UTC without a file.
		return true
	}
	for _, dir := range zoneDirs {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			continue
		}
		for _, part := range strings.Split(name, "/") {
			entries, err := os.ReadDir(dir)
			if err != nil || !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == part }) {
				return false
			}
			dir = filepath.Join(dir, part)
		}
		return true
	}
	return true
}

func (j *Job) validate(name string) error {
	if !validJobName(name) {
		return fmt.Errorf("worker.jobs: job name %q, want only a-z, 0-9, and -", name)
	}
	key := "worker.jobs." + name + ".times"
	if len(j.Times) == 0 {
		return fmt.Errorf("%s is empty", key)
	}
	j.TimesOfDay = make([]TimeOfDay, 0, len(j.Times))
	for i, value := range j.Times {
		t, ok := parseTimeOfDay(value)
		if !ok {
			return fmt.Errorf("%s[%d] is %q, want HH:MM in 24 hours", key, i, value)
		}
		if slices.Contains(j.TimesOfDay, t) {
			return fmt.Errorf("%s holds %q twice", key, value)
		}
		j.TimesOfDay = append(j.TimesOfDay, t)
	}
	return nil
}

func validJobName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if !('a' <= r && r <= 'z' || '0' <= r && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// parseTimeOfDay reads value as HH:MM in 24 hours, with two digits each.
func parseTimeOfDay(value string) (TimeOfDay, bool) {
	hh, mm, ok := strings.Cut(value, ":")
	if !ok || len(hh) != 2 || len(mm) != 2 {
		return TimeOfDay{}, false
	}
	hour, hourOK := parseDigits(hh)
	minute, minuteOK := parseDigits(mm)
	if !hourOK || !minuteOK || hour > 23 || minute > 59 {
		return TimeOfDay{}, false
	}
	return TimeOfDay{Hour: hour, Minute: minute}, true
}

// parseDigits reads s as a number of ASCII digits only. strconv.Atoi alone
// also accepts a sign.
func parseDigits(s string) (int, bool) {
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

func (h Healthchecks) validate() error {
	if h.PingURL == "" {
		if h.PingKeyFile != "" {
			return errors.New("healthchecks.ping_url is empty, want it with healthchecks.ping_key_file")
		}
		return nil
	}
	u, err := url.Parse(h.PingURL)
	if err != nil {
		// The error of Parse repeats the address, which can hold a credential.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("healthchecks.ping_url: %w", err)
	}
	if u.User != nil {
		// The value is not in the error, because it holds a credential.
		return errors.New("healthchecks.ping_url holds user information, want no credential in the settings file")
	}
	if u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return fmt.Errorf("healthchecks.ping_url is %q, want an http or https address", h.PingURL)
	}
	// The ping key and the slug follow the base address, so a query or a
	// fragment would hold them.
	if strings.ContainsAny(h.PingURL, "?#") {
		return fmt.Errorf("healthchecks.ping_url is %q, want no query and no fragment", h.PingURL)
	}
	return nil
}
