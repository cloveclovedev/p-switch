package schema_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/mkuri/p-switch/internal/core/config"
	"github.com/mkuri/p-switch/internal/core/database"
	"github.com/mkuri/p-switch/internal/core/database/databasetest"
	"github.com/mkuri/p-switch/internal/core/database/schema"
)

// atlasImage is the only version of Atlas that the project runs. The last
// FROM line of Dockerfile.migrate names the same image with the same digest,
// and a test checks it.
const atlasImage = "arigaio/atlas:1.4.2-community@sha256:37e1d408c3e0606102bfb41cf5421b3c8d6a99a935100e879c6011dc67278723"

// pinned is the form of an image with a tag and a digest.
var pinned = regexp.MustCompile(`^[^@\s]+:[^@/:\s]+@sha256:[0-9a-f]{64}$`)

// timeout only bounds a test that would otherwise hang.
const timeout = 2 * time.Minute

// TestDockerfileMigrate_UsesAtlasImage keeps the local stack and the tests on
// one image of Atlas, by tag and digest. The image of Dockerfile.migrate is
// its last stage.
func TestDockerfileMigrate_UsesAtlasImage(t *testing.T) {
	data, err := os.ReadFile("../../../../Dockerfile.migrate")
	if err != nil {
		t.Fatal(err)
	}
	var images []string
	for line := range strings.Lines(string(data)) {
		if fields := strings.Fields(line); len(fields) > 0 && strings.EqualFold(fields[0], "FROM") {
			// The image is the first field after the flags. The fields after
			// the image stay, so that a stage name fails the test.
			i := 1
			for i < len(fields) && strings.HasPrefix(fields[i], "--") {
				i++
			}
			images = append(images, strings.Join(fields[i:], " "))
		}
	}
	// The stages before the last one build p-switch. The last stage is the
	// image, so it is Atlas, with no stage name.
	if len(images) == 0 || images[len(images)-1] != atlasImage {
		t.Errorf("FROM of Dockerfile.migrate = %q, want %q last", images, atlasImage)
	}
	if !pinned.MatchString(atlasImage) {
		t.Errorf("atlasImage = %q, want a tag and a digest", atlasImage)
	}
}

// TestMigrations_PassLint runs migrate lint on every migration file. Lint
// also fails when atlas.sum does not match the files.
func TestMigrations_PassLint(t *testing.T) {
	password := rand.Text()
	dev, db := databasetest.StartContainer(t, password)
	ip, err := dev.ContainerIP(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	devURL := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(db.User, password),
		Host:     net.JoinHostPort(ip, "5432"),
		Path:     "/" + db.Name,
		RawQuery: "sslmode=disable",
	}

	var files []testcontainers.ContainerFile
	migrations := 0
	entries, err := fs.ReadDir(schema.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		content, err := fs.ReadFile(schema.Migrations, path.Join("migrations", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, testcontainers.ContainerFile{
			Reader:            bytes.NewReader(content),
			ContainerFilePath: "/migrations/" + e.Name(),
			FileMode:          0o644,
		})
		if strings.HasSuffix(e.Name(), ".sql") {
			migrations++
		}
	}

	ctr, err := testcontainers.Run(t.Context(), atlasImage,
		testcontainers.WithEnv(map[string]string{"ATLAS_NO_UPDATE_NOTIFIER": "true"}),
		testcontainers.WithFiles(files...),
		testcontainers.WithCmd("migrate", "lint",
			"--dir", "file:///migrations",
			"--dev-url", devURL.String(),
			"--latest", strconv.Itoa(migrations),
		),
		testcontainers.WithWaitStrategy(wait.ForExit().WithExitTimeout(timeout)),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatal(err)
	}
	state, err := ctr.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	logs, err := ctr.Logs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	out, err := io.ReadAll(logs)
	if err != nil {
		t.Fatal(err)
	}
	if state.ExitCode != 0 {
		t.Errorf("migrate lint exit code = %d, want 0\n%s", state.ExitCode, out)
	}
}

// TestMigrations_GiveTheSchemaOfSchemaSQL compares the schema that the
// migrations give with the schema that schema.sql gives. Atlas Community
// drops some objects of schema.sql without a message, such as views.
func TestMigrations_GiveTheSchemaOfSchemaSQL(t *testing.T) {
	migrated, migratedDB := databasetest.StartContainer(t, rand.Text())
	databasetest.Migrate(t, migratedDB)
	declared, declaredDB := databasetest.StartContainer(t, rand.Text())
	databasetest.Exec(t, declaredDB, schema.SQL)

	got, want := dumpSchema(t, migrated, migratedDB), dumpSchema(t, declared, declaredDB)
	if got != want {
		t.Errorf("schema of the migrations differs from schema.sql\n--- migrations\n%s\n--- schema.sql\n%s", got, want)
	}
}

// dumpSchema returns the output of pg_dump --schema-only. pg_dump writes a
// random key in its lines \restrict and \unrestrict, so the key is fixed here
// to compare two dumps.
func dumpSchema(t *testing.T, ctr testcontainers.Container, db config.Database) string {
	t.Helper()
	code, out, err := ctr.Exec(t.Context(),
		[]string{"pg_dump", "--schema-only", "--restrict-key=sameschema", "--username=" + db.User, db.Name},
		tcexec.Multiplexed())
	if err != nil {
		t.Fatal(err)
	}
	dump, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatalf("pg_dump exit code = %d\n%s", code, dump)
	}
	return string(dump)
}

func TestAccounts_RefusesWrongRows(t *testing.T) {
	cfg := databasetest.StartMigrated(t, rand.Text())
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()

	const insert = `INSERT INTO accounts (name, update_method) VALUES ($1, $2)`
	for _, row := range [][2]string{{"Example Bank", "manual"}, {"Example Exchange", "automatic"}} {
		if _, err := db.ExecContext(ctx, insert, row[0], row[1]); err != nil {
			t.Fatalf("insert %q = %v, want nil", row, err)
		}
	}
	var inUse bool
	if err := db.QueryRowContext(ctx, `SELECT in_use FROM accounts WHERE name = 'Example Bank'`).Scan(&inUse); err != nil {
		t.Fatal(err)
	}
	if !inUse {
		t.Error("in_use = false, want the default true")
	}

	for _, tt := range []struct {
		name, account, method, code, constraint string
	}{
		{"same name", "Example Bank", "automatic", "23505", "accounts_name_key"},
		{"empty name", "", "manual", "23514", "accounts_name_not_empty"},
		{"leading space", " Example Card", "manual", "23514", "accounts_name_trimmed"},
		{"trailing space", "Example Card ", "manual", "23514", "accounts_name_trimmed"},
		{"other update method", "Example Card", "monthly", "23514", "accounts_update_method_check"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, insert, tt.account, tt.method)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code || pgErr.ConstraintName != tt.constraint {
				t.Errorf("insert = %v, want the error %s of %s", err, tt.code, tt.constraint)
			}
		})
	}
}

// TestAccounts_RefusesWhiteSpaceThatGoTrims keeps the characters of the
// constraint equal to unicode.White_Space, which strings.TrimSpace removes:
// the constraint refuses each of them, and no other code point.
func TestAccounts_RefusesWhiteSpaceThatGoTrims(t *testing.T) {
	cfg := databasetest.StartMigrated(t, rand.Text())
	db, err := database.Open(cfg, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()

	const insert = `INSERT INTO accounts (name, update_method) VALUES ($1, 'manual')`
	refused := func(name string) {
		t.Helper()
		_, err := db.ExecContext(ctx, insert, name)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "accounts_name_trimmed" {
			t.Errorf("insert %+q = %v, want the error 23514 of accounts_name_trimmed", name, err)
		}
	}
	spaces := 0
	for _, r16 := range unicode.White_Space.R16 {
		for r := rune(r16.Lo); r <= rune(r16.Hi); r += rune(r16.Stride) {
			refused(string(r) + "Example Bank")
			refused("Example Bank" + string(r))
			spaces++
		}
	}
	for _, r32 := range unicode.White_Space.R32 {
		for r := rune(r32.Lo); r <= rune(r32.Hi); r += rune(r32.Stride) {
			refused(string(r) + "Example Bank")
			refused("Example Bank" + string(r))
			spaces++
		}
	}
	if spaces == 0 {
		t.Fatal("unicode.White_Space has no character")
	}
	refused("\u3000")

	// The other direction: PostgreSQL evaluates the expression of the
	// constraint on a name of each code point, and refuses only white space.
	var expr string
	if err := db.QueryRowContext(ctx, `SELECT pg_get_expr(conbin, conrelid) FROM pg_constraint
		WHERE conname = 'accounts_name_trimmed'`).Scan(&expr); err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(ctx, `SELECT c FROM (
		SELECT c, chr(c) AS name FROM generate_series(1, 1114111) AS c
		WHERE c NOT BETWEEN 55296 AND 57343
	) AS accounts WHERE NOT (`+expr+`) ORDER BY c`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []rune
	for rows.Next() {
		var c rune
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		got = append(got, c)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var want []rune
	for r := rune(1); r <= unicode.MaxRune; r++ {
		if unicode.Is(unicode.White_Space, r) {
			want = append(want, r)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("code points that the constraint refuses = %U, want %U", got, want)
	}
}
