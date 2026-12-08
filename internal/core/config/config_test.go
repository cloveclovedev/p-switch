package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestMain drops the overrides of the developer.
func TestMain(m *testing.M) {
	os.Unsetenv(envDatabaseHost)
	os.Unsetenv(envDatabasePasswordFile)
	os.Unsetenv(envHealthchecksPingKeyFile)
	os.Unsetenv(envBackupInboxDir)
	os.Exit(m.Run())
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const (
	httpTable     = "[http]\naddress = \"127.0.0.1:9000\"\n"
	databaseTable = `[database]
host = "db.example"
port = 5433
name = "test_name"
user = "test_user"
ssl_mode = "verify-full"
password_file = "/test/password"
`
	workerTable = "[worker]\ntime_zone = \"America/New_York\"\n"
	jobTables   = `[worker.jobs.test-job]
times = ["06:30", "18:05"]

[worker.jobs.other-job-2]
times = ["00:00"]
`
	healthchecksTable = `[healthchecks]
ping_url = "https://ping.example"
ping_key_file = "/test/ping_key"
`
	backupTable = "[backup]\ninbox_dir = \"/test/inbox\"\n"
	validTables = httpTable + databaseTable + workerTable
)

// wantConfig returns the settings of validTables.
func wantConfig() Config {
	return Config{
		HTTP: HTTP{Address: "127.0.0.1:9000"},
		Database: Database{
			Host: "db.example", Port: 5433, Name: "test_name", User: "test_user",
			SSLMode: "verify-full", PasswordFile: "/test/password",
		},
		Worker:    Worker{TimeZone: "America/New_York"},
		Dashboard: Dashboard{OldHoldingRecordDaysAutomatic: 2, OldHoldingRecordDaysManual: 35, OldPriceDays: 7, OldCoefficientDays: 365},
	}
}

// checkConfig compares the location of worker by its name, and the rest
// deeply.
func checkConfig(t *testing.T, got, want Config) {
	t.Helper()
	if got.Worker.Location == nil || got.Worker.Location.String() != want.Worker.TimeZone {
		t.Errorf("Worker.Location = %v, want %s", got.Worker.Location, want.Worker.TimeZone)
	}
	got.Worker.Location = nil
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoad_ReadsSettings(t *testing.T) {
	got, err := Load(writeFile(t, validTables))
	if err != nil {
		t.Fatal(err)
	}
	checkConfig(t, got, wantConfig())
}

func TestLoad_ReadsWorkerAndHealthchecks(t *testing.T) {
	got, err := Load(writeFile(t, validTables+jobTables+healthchecksTable))
	if err != nil {
		t.Fatal(err)
	}
	want := wantConfig()
	want.Worker.Jobs = map[string]Job{
		"test-job": {
			Times:      []string{"06:30", "18:05"},
			TimesOfDay: []TimeOfDay{{Hour: 6, Minute: 30}, {Hour: 18, Minute: 5}},
		},
		"other-job-2": {
			Times:      []string{"00:00"},
			TimesOfDay: []TimeOfDay{{Hour: 0, Minute: 0}},
		},
	}
	want.Healthchecks = Healthchecks{PingURL: "https://ping.example", PingKeyFile: "/test/ping_key"}
	checkConfig(t, got, want)
}

func TestLoad_AcceptsCommittedFile(t *testing.T) {
	got, err := Load("../../../config/p-switch.toml")
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		HTTP: HTTP{Address: ":8080"},
		Database: Database{
			Host: "postgres", Port: 5432, Name: "p_switch", User: "p_switch_app",
			SSLMode: "disable", PasswordFile: "/run/secrets/postgres_app_password",
		},
		Worker: Worker{TimeZone: "Asia/Tokyo", Jobs: map[string]Job{
			"dump-database":     {Times: []string{"02:30"}, TimesOfDay: []TimeOfDay{{Hour: 2, Minute: 30}}},
			"retrieve-prices":   {Times: []string{"06:15"}, TimesOfDay: []TimeOfDay{{Hour: 6, Minute: 15}}},
			"estimate-prices":   {Times: []string{"06:30"}, TimesOfDay: []TimeOfDay{{Hour: 6, Minute: 30}}},
			"daily-healthcheck": {Times: []string{"07:00"}, TimesOfDay: []TimeOfDay{{Hour: 7, Minute: 0}}},
		}},
		Healthchecks: Healthchecks{PingURL: "https://hc-ping.com"},
		Migrate: Migrate{
			User: "p_switch", PasswordFile: "/run/secrets/postgres_password",
			AppUser: "p_switch_app", AppPasswordFile: "/run/secrets/postgres_app_password",
		},
		Dashboard: Dashboard{OldHoldingRecordDaysAutomatic: 2, OldHoldingRecordDaysManual: 35, OldPriceDays: 7, OldCoefficientDays: 365},
	}
	checkConfig(t, got, want)
	if err := got.Migrate.Validate(); err != nil {
		t.Errorf("Migrate.Validate = %v, want nil", err)
	}
}

func TestLoad_EnvironmentOverridesSetting(t *testing.T) {
	for _, tt := range []struct {
		name, value, line string
		set               func(*Config)
	}{
		{"P_SWITCH_DATABASE_HOST", "other.example", "host = \"db.example\"\n", func(c *Config) { c.Database.Host = "other.example" }},
		{"P_SWITCH_DATABASE_PASSWORD_FILE", "/other/password", "password_file = \"/test/password\"\n", func(c *Config) { c.Database.PasswordFile = "/other/password" }},
		{"P_SWITCH_HEALTHCHECKS_PING_KEY_FILE", "/other/ping_key", "ping_key_file = \"/test/ping_key\"\n", func(c *Config) { c.Healthchecks.PingKeyFile = "/other/ping_key" }},
		{"P_SWITCH_BACKUP_INBOX_DIR", "/other/inbox", "inbox_dir = \"/test/inbox\"\n", func(c *Config) { c.Backup.InboxDir = "/other/inbox" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := validTables + healthchecksTable + backupTable
			path := writeFile(t, content)
			want := wantConfig()
			want.Healthchecks = Healthchecks{PingURL: "https://ping.example", PingKeyFile: "/test/ping_key"}
			want.Backup = Backup{InboxDir: "/test/inbox"}
			tt.set(&want)
			t.Setenv(tt.name, tt.value)
			got, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			checkConfig(t, got, want)

			absent := writeFile(t, strings.Replace(content, tt.line, "", 1))
			got, err = Load(absent)
			if err != nil {
				t.Fatalf("Load without the setting in the file = %v, want nil", err)
			}
			checkConfig(t, got, want)

			t.Setenv(tt.name, "")
			_, err = Load(path)
			checkError(t, err, tt.name, "is empty")
		})
	}
}

func TestLoad_IgnoresOtherEnvironment(t *testing.T) {
	for _, name := range []string{"PORT", "NAME", "USER", "SSL_MODE", "PASSWORD"} {
		t.Setenv("P_SWITCH_DATABASE_"+name, "other")
	}
	t.Setenv("P_SWITCH_HEALTHCHECKS_PING_URL", "https://other.example")
	t.Setenv("P_SWITCH_WORKER_TIME_ZONE", "UTC")
	got, err := Load(writeFile(t, validTables))
	if err != nil {
		t.Fatal(err)
	}
	checkConfig(t, got, wantConfig())
}

func TestLoad_RejectsWrongDatabase(t *testing.T) {
	for _, tt := range []struct {
		name, old, new, problem string
	}{
		{"empty host", `"db.example"`, `""`, "database.host is empty"},
		{"empty name", `"test_name"`, `""`, "database.name is empty"},
		{"empty user", `"test_user"`, `""`, "database.user is empty"},
		{"empty password file", `"/test/password"`, `""`, "database.password_file is empty"},
		{"port too small", "5433", "0", "database.port is 0"},
		{"port too large", "5433", "65536", "database.port is 65536"},
		{"unknown SSL mode", `"verify-full"`, `"on"`, `database.ssl_mode is "on"`},
		{"password as a setting", "password_file", "password", "unknown key: database.password"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, httpTable+strings.Replace(databaseTable, tt.old, tt.new, 1)+workerTable)
			_, err := Load(path)
			checkError(t, err, path, tt.problem)
		})
	}
	t.Run("no database table", func(t *testing.T) {
		path := writeFile(t, httpTable+workerTable)
		_, err := Load(path)
		checkError(t, err, path, "database.host is empty")
	})
}

func TestLoad_RejectsWrongWorker(t *testing.T) {
	const base = httpTable + databaseTable
	job := func(times string) string {
		return workerTable + "[worker.jobs.test-job]\ntimes = " + times + "\n"
	}
	for _, tt := range []struct {
		name, content, problem string
	}{
		{"no worker table", "", "worker.time_zone is empty"},
		{"empty time zone", "[worker]\ntime_zone = \"\"\n", "worker.time_zone is empty"},
		{"local time zone", "[worker]\ntime_zone = \"Local\"\n", `worker.time_zone is "Local"`},
		{"unknown time zone", "[worker]\ntime_zone = \"Test/Nowhere\"\n", "worker.time_zone: unknown time zone Test/Nowhere"},
		{"time zone in lower case", "[worker]\ntime_zone = \"asia/tokyo\"\n", "worker.time_zone: unknown time zone asia/tokyo"},
		{"time zone with one part in lower case", "[worker]\ntime_zone = \"America/new_york\"\n", "worker.time_zone: unknown time zone America/new_york"},
		{"UTC in lower case", "[worker]\ntime_zone = \"utc\"\n", "worker.time_zone: unknown time zone utc"},
		{"unknown key", workerTable + "zone = \"UTC\"\n", "unknown key: worker.zone"},
		{"key in other case", "[worker]\nTime_zone = \"UTC\"\n", "unknown key: worker.Time_zone"},
		{"empty times", job("[]"), "worker.jobs.test-job.times is empty"},
		{"no times", workerTable + "[worker.jobs.test-job]\n", "worker.jobs.test-job.times is empty"},
		{"time with one digit", job(`["7:00"]`), `worker.jobs.test-job.times[0] is "7:00", want HH:MM`},
		{"hour too large", job(`["06:00", "24:00"]`), `worker.jobs.test-job.times[1] is "24:00"`},
		{"minute too large", job(`["06:60"]`), `worker.jobs.test-job.times[0] is "06:60"`},
		{"time with seconds", job(`["06:00:00"]`), `worker.jobs.test-job.times[0] is "06:00:00"`},
		{"time with a sign", job(`["+6:00"]`), `worker.jobs.test-job.times[0] is "+6:00"`},
		{"time in 12 hours", job(`["6:00 PM"]`), `worker.jobs.test-job.times[0] is "6:00 PM"`},
		{"same time twice", job(`["06:00", "18:00", "06:00"]`), `worker.jobs.test-job.times holds "06:00" twice`},
		{"times as a string", job(`"06:00"`), "worker.jobs.test-job.times"},
		{"job name in upper case", workerTable + "[worker.jobs.Test]\ntimes = [\"06:00\"]\n", `job name "Test"`},
		{"job name with an underscore", workerTable + "[worker.jobs.test_job]\ntimes = [\"06:00\"]\n", `job name "test_job"`},
		{"empty job name", workerTable + "[worker.jobs.\"\"]\ntimes = [\"06:00\"]\n", `job name ""`},
		{"unknown key of a job", job(`["06:00"]`) + "time = \"06:00\"\n", "unknown key: worker.jobs.test-job.time"},
		{"key of a job in other case", workerTable + "[worker.jobs.test-job]\nTimes = [\"06:00\"]\n", "unknown key: worker.jobs.test-job.Times"},
		{"table below a job", job(`["06:00"]`) + "[worker.jobs.test-job.times2]\n", "unknown key: worker.jobs.test-job.times2"},
		{"jobs in other case", workerTable + "[worker.Jobs.test-job]\ntimes = [\"06:00\"]\n", "unknown key: worker.Jobs"},
		{"jobs as a value", workerTable + "jobs = \"test-job\"\n", "worker.jobs is not a table"},
		{"jobs as an array of tables", workerTable + "[[worker.jobs]]\n", "worker.jobs is not a table"},
		{"job as a value", workerTable + "jobs.test-job = 1\n", "worker.jobs.test-job"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, base+tt.content)
			_, err := Load(path)
			checkError(t, err, path, tt.problem)
		})
	}
}

func TestLoad_RejectsWrongHealthchecks(t *testing.T) {
	for _, tt := range []struct {
		name, content, problem string
	}{
		{"key file without address", "[healthchecks]\nping_key_file = \"/test/ping_key\"\n", "healthchecks.ping_url is empty"},
		{"address with another scheme", "[healthchecks]\nping_url = \"ftp://ping.example\"\n", `healthchecks.ping_url is "ftp://ping.example"`},
		{"address with no scheme", "[healthchecks]\nping_url = \"ping.example\"\n", `healthchecks.ping_url is "ping.example"`},
		{"address with no host", "[healthchecks]\nping_url = \"https://\"\n", `healthchecks.ping_url is "https://"`},
		{"address that does not parse", "[healthchecks]\nping_url = \"https://ping.example:port\"\n", "healthchecks.ping_url: invalid port"},
		{"address with a port and no host name", "[healthchecks]\nping_url = \"https://:443\"\n", `healthchecks.ping_url is "https://:443"`},
		{"address with user information", "[healthchecks]\nping_url = \"https://test-user@ping.example\"\n", "healthchecks.ping_url holds user information"},
		{"address with a query", "[healthchecks]\nping_url = \"https://ping.example/?x=1\"\n", "want no query and no fragment"},
		{"address with an empty query", "[healthchecks]\nping_url = \"https://ping.example/?\"\n", "want no query and no fragment"},
		{"address with a fragment", "[healthchecks]\nping_url = \"https://ping.example/#f\"\n", "want no query and no fragment"},
		{"address with an empty fragment", "[healthchecks]\nping_url = \"https://ping.example/#\"\n", "want no query and no fragment"},
		{"unknown key", "[healthchecks]\nping_key = \"test\"\n", "unknown key: healthchecks.ping_key"},
		{"key in other case", "[healthchecks]\nPing_url = \"https://ping.example\"\n", "unknown key: healthchecks.Ping_url"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, validTables+tt.content)
			_, err := Load(path)
			checkError(t, err, path, tt.problem)
		})
	}
	t.Run("credential stays out of the error", func(t *testing.T) {
		for _, address := range []string{"https://test-user:test-secret@ping.example", "https://test-user:test-secret@ping.example:port"} {
			path := writeFile(t, validTables+"[healthchecks]\nping_url = \""+address+"\"\n")
			_, err := Load(path)
			checkError(t, err, path, "healthchecks.ping_url")
			if err != nil && strings.Contains(err.Error(), "test-secret") {
				t.Errorf("error = %q, want no credential", err)
			}
		}
	})
	t.Run("key file from the environment without address", func(t *testing.T) {
		path := writeFile(t, validTables)
		t.Setenv("P_SWITCH_HEALTHCHECKS_PING_KEY_FILE", "/other/ping_key")
		_, err := Load(path)
		checkError(t, err, path, "healthchecks.ping_url is empty")
	})
	t.Run("address without key file", func(t *testing.T) {
		got, err := Load(writeFile(t, validTables+"[healthchecks]\nping_url = \"http://ping.example/base\"\n"))
		if err != nil {
			t.Fatal(err)
		}
		want := wantConfig()
		want.Healthchecks.PingURL = "http://ping.example/base"
		checkConfig(t, got, want)
	})
}

func TestLoad_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.toml")
	_, err := Load(path)
	checkError(t, err, path, "no such file")
}

func TestLoad_RejectsWrongContent(t *testing.T) {
	const valid = "[http]\naddress = \":8080\"\n"
	for _, tt := range []struct {
		name, content, problem string
	}{
		{"invalid TOML", "[http\naddress = \":8080\"\n", "toml: line 2"},
		{"wrong type", "[http]\naddress = 8080\n", "http.address"},
		{"unknown key", valid + "port = 8080\n", "unknown key: http.port"},
		{"unknown table", valid + "[unknown]\n", "unknown key: unknown"},
		{"table in other case", "[HTTP]\naddress = \":8080\"\n", "unknown key: HTTP, HTTP.address"},
		{"key in other case", "[http]\nAddress = \":8080\"\n", "unknown key: http.Address"},
		{"table in both cases", valid + "[HTTP]\naddress = \":8081\"\n", "unknown key: HTTP, HTTP.address"},
		{"key in both cases", valid + "Address = \":8081\"\n", "unknown key: http.Address"},
		{"key with a letter that folds to ASCII", "[http]\n\"addre\u017fs\" = \":8080\"\n", "unknown key: http."},
		{"empty address", "[http]\naddress = \"\"\n", "http.address is empty"},
		{"address with no port", "[http]\naddress = \"localhost\"\n", "http.address: address localhost: missing port"},
		{"address with an empty port", "[http]\naddress = \":\"\n", "http.address \":\" has no port"},
		{"no address", "[http]\n", "http.address is empty"},
		{"empty file", "", "http.address is empty"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeFile(t, tt.content)
			_, err := Load(path)
			checkError(t, err, path, tt.problem)
		})
	}
}

func checkError(t *testing.T, err error, path, problem string) {
	t.Helper()
	if err == nil {
		t.Fatal("Load = nil error, want an error")
	}
	for _, want := range []string{path, problem} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to contain %q", err, want)
		}
	}
}

func TestLoad_ReadsMigrate(t *testing.T) {
	got, err := Load(writeFile(t, validTables+`[migrate]
user = "test_owner"
password_file = "/test/owner_password"
app_user = "test_app"
app_password_file = "/test/app_password"
`))
	if err != nil {
		t.Fatal(err)
	}
	want := wantConfig()
	want.Migrate = Migrate{
		User: "test_owner", PasswordFile: "/test/owner_password",
		AppUser: "test_app", AppPasswordFile: "/test/app_password",
	}
	checkConfig(t, got, want)
}

func TestLoad_ReadsBackup(t *testing.T) {
	got, err := Load(writeFile(t, validTables+backupTable))
	if err != nil {
		t.Fatal(err)
	}
	want := wantConfig()
	want.Backup = Backup{InboxDir: "/test/inbox"}
	checkConfig(t, got, want)
}

func TestLoad_BackupHasNoDefault(t *testing.T) {
	got, err := Load(writeFile(t, validTables))
	if err != nil {
		t.Fatal(err)
	}
	if got.Backup.InboxDir != "" {
		t.Errorf("Backup.InboxDir = %q, want empty", got.Backup.InboxDir)
	}
}

func TestMigrateValidate_RejectsEmptySetting(t *testing.T) {
	full := Migrate{User: "o", PasswordFile: "/o", AppUser: "a", AppPasswordFile: "/a"}
	tests := []struct {
		key    string
		change func(*Migrate)
	}{
		{"user", func(m *Migrate) { m.User = "" }},
		{"password_file", func(m *Migrate) { m.PasswordFile = "" }},
		{"app_user", func(m *Migrate) { m.AppUser = "" }},
		{"app_password_file", func(m *Migrate) { m.AppPasswordFile = "" }},
	}
	for _, tt := range tests {
		m := full
		tt.change(&m)
		err := m.Validate()
		if err == nil || err.Error() != "migrate."+tt.key+" is empty" {
			t.Errorf("Validate without %s = %v, want \"migrate.%s is empty\"", tt.key, err, tt.key)
		}
	}
}

func TestMigrateValidate_RejectsAppUserSameAsUser(t *testing.T) {
	m := Migrate{User: "test_owner", PasswordFile: "/o", AppUser: "test_owner", AppPasswordFile: "/a"}
	err := m.Validate()
	if err == nil || !strings.Contains(err.Error(), "the same as migrate.user") {
		t.Errorf("Validate = %v, want an error on the same user", err)
	}
}

func TestLoad_ReadsDashboard(t *testing.T) {
	for _, tc := range []struct {
		name, table       string
		automatic, manual int
	}{
		{"no table", "", 2, 35},
		{"empty table", "[dashboard]\n", 2, 35},
		{"automatic only", "[dashboard]\nold_holding_record_days_automatic = 5\n", 5, 35},
		{"manual only", "[dashboard]\nold_holding_record_days_manual = 10\n", 2, 10},
		{"both", "[dashboard]\nold_holding_record_days_automatic = 0\nold_holding_record_days_manual = 400\n", 0, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Load(writeFile(t, validTables+tc.table))
			if err != nil {
				t.Fatal(err)
			}
			want := wantConfig()
			want.Dashboard = Dashboard{OldHoldingRecordDaysAutomatic: tc.automatic, OldHoldingRecordDaysManual: tc.manual, OldPriceDays: 7, OldCoefficientDays: 365}
			checkConfig(t, got, want)
		})
	}
}

func TestLoad_RejectsDashboardDaysOutOfRange(t *testing.T) {
	for _, key := range []string{"old_holding_record_days_automatic", "old_holding_record_days_manual", "old_price_days", "old_coefficient_days"} {
		for _, value := range []string{"-1", "36501", "9223372036854775807"} {
			t.Run(key+"="+value, func(t *testing.T) {
				path := writeFile(t, validTables+"[dashboard]\n"+key+" = "+value+"\n")
				_, err := Load(path)
				if err == nil || !strings.Contains(err.Error(), "dashboard."+key) || !strings.Contains(err.Error(), path) {
					t.Errorf("Load = %v, want an error that names dashboard.%s and %s", err, key, path)
				}
			})
		}
	}
}

func TestLoad_AcceptsLargestDashboardDays(t *testing.T) {
	got, err := Load(writeFile(t, validTables+"[dashboard]\nold_holding_record_days_automatic = 36500\nold_holding_record_days_manual = 36500\nold_price_days = 36500\nold_coefficient_days = 36500\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Dashboard{OldHoldingRecordDaysAutomatic: 36500, OldHoldingRecordDaysManual: 36500, OldPriceDays: 36500, OldCoefficientDays: 36500}); got.Dashboard != want {
		t.Errorf("Dashboard = %+v, want %+v", got.Dashboard, want)
	}
}

func TestLoad_ReadsOldPriceDays(t *testing.T) {
	for _, tc := range []struct {
		name, table string
		want        int
	}{
		{"no table", "", 7},
		{"missing key", "[dashboard]\nold_holding_record_days_manual = 10\n", 7},
		{"zero", "[dashboard]\nold_price_days = 0\n", 0},
		{"other value", "[dashboard]\nold_price_days = 30\n", 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Load(writeFile(t, validTables+tc.table))
			if err != nil {
				t.Fatal(err)
			}
			if got.Dashboard.OldPriceDays != tc.want {
				t.Errorf("OldPriceDays = %d, want %d", got.Dashboard.OldPriceDays, tc.want)
			}
		})
	}
}

func TestLoad_ReadsOldCoefficientDays(t *testing.T) {
	for _, tc := range []struct {
		name, table string
		want        int
	}{
		{"no table", "", 365},
		{"missing key", "[dashboard]\nold_price_days = 10\n", 365},
		{"zero", "[dashboard]\nold_coefficient_days = 0\n", 0},
		{"other value", "[dashboard]\nold_coefficient_days = 30\n", 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Load(writeFile(t, validTables+tc.table))
			if err != nil {
				t.Fatal(err)
			}
			if got.Dashboard.OldCoefficientDays != tc.want {
				t.Errorf("OldCoefficientDays = %d, want %d", got.Dashboard.OldCoefficientDays, tc.want)
			}
		})
	}
}
