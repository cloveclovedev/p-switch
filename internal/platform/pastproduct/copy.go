// Package pastproduct reads the database dump of the past product, a plain
// SQL pg_dump of PostgreSQL with TimescaleDB chunks, without a database.
package pastproduct

import (
	"bufio"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// The tables of the dump that the import reads.
const (
	assetHistory       = "public.asset_history"
	assetPrices        = "public.asset_prices"
	portfolioSnapshots = "public.portfolio_snapshots"
)

// neededColumns holds the columns that a COPY block of each table must have.
var neededColumns = map[string][]string{
	assetHistory:       {"time", "account", "code", "quantity"},
	assetPrices:        {"time", "symbol", "price", "source"},
	portfolioSnapshots: {"snapshot_date", "total_value"},
}

// tableOrder fixes the order of the checks, so that the same file always
// gives the same error.
var tableOrder = []string{assetHistory, assetPrices, portfolioSnapshots}

// customFormat is the start of a pg_dump file in the custom format.
const customFormat = "PGDMP"

// compressedChunk is the start of the name of a table that holds the rows of
// a compressed TimescaleDB chunk.
const compressedChunk = "_timescaledb_internal.compress_hyper_"

var (
	// header is the comment that pg_dump writes before each table and before
	// the data of each table. The reader takes a CREATE TABLE statement only
	// after a TABLE header, and a COPY or INSERT statement only after a TABLE
	// DATA header, so that a line inside a function body is not taken.
	header      = regexp.MustCompile(`^-- (?:Data for )?Name: [^;]*; Type: (TABLE|TABLE DATA);`)
	createTable = regexp.MustCompile(`^CREATE TABLE ([^\s(]+)`)
	insertInto  = regexp.MustCompile(`^INSERT INTO ([^\s(]+)`)
	inherits    = regexp.MustCompile(`INHERITS \(([^)]+)\)`)
	copyStart   = regexp.MustCompile(`^COPY ([^\s(]+) \((.*)\) FROM stdin;$`)
)

// Row is one row of a COPY block: the value of each column by name. A NULL
// value is not Valid.
type Row map[string]sql.NullString

// Dump holds the rows of the three tables of the past product. The rows of
// the chunks of a table are under the table.
type Dump struct {
	AssetHistory       []Row
	AssetPrices        []Row
	PortfolioSnapshots []Row
}

// ReadCopy reads a plain SQL dump from r and returns the rows of the COPY
// blocks of public.asset_history, public.asset_prices, and
// public.portfolio_snapshots, with the rows of their chunks. It reads a
// statement only after the header comment of pg_dump for the table or for its
// data, and ignores every other statement and every COPY block of another
// table. It refuses rows that it cannot read: INSERT statements of the three
// tables and rows of a compressed chunk. The errors name the problem and the
// line, and hold no value of a row.
func ReadCopy(r io.Reader) (Dump, error) {
	in := bufio.NewReader(r)
	if start, _ := in.Peek(len(customFormat)); string(start) == customFormat {
		return Dump{}, errors.New("the dump is in the custom format; give a plain SQL dump (pg_dump --format=plain)")
	}

	parent := map[string]string{}
	created := map[string]bool{}
	rows := map[string][]Row{}
	lineNo := 0
	var table string       // the table of the open CREATE TABLE statement
	var statement []string // the lines of the open CREATE TABLE statement
	var kind string        // the type of the last header: TABLE or TABLE DATA

	for {
		line, err := readLine(in)
		if err == io.EOF {
			break
		}
		if err != nil {
			return Dump{}, fmt.Errorf("read the dump at line %d: %w", lineNo+1, err)
		}
		lineNo++

		if table != "" {
			statement = append(statement, line)
			if strings.HasSuffix(line, ";") {
				if m := inherits.FindStringSubmatch(strings.Join(statement, "\n")); m != nil {
					parent[table] = tableName(m[1])
				}
				table, statement = "", nil
			}
			continue
		}
		if m := header.FindStringSubmatch(line); m != nil {
			kind = m[1]
			continue
		}
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		// The first statement after a header belongs to the header.
		after := kind
		kind = ""
		if after == "TABLE DATA" {
			if m := insertInto.FindStringSubmatch(line); m != nil {
				name := tableName(m[1])
				if _, wanted := neededColumns[rootTable(name, parent)]; wanted {
					return Dump{}, fmt.Errorf("the dump has INSERT statements for %s at line %d; give a dump with COPY blocks (pg_dump without --inserts)", name, lineNo)
				}
				continue
			}
		}
		if m := createTable.FindStringSubmatch(line); after == "TABLE" && m != nil {
			name := tableName(m[1])
			created[name] = true
			if strings.HasSuffix(line, ";") {
				if m := inherits.FindStringSubmatch(line); m != nil {
					parent[name] = tableName(m[1])
				}
				continue
			}
			table, statement = name, []string{line}
			continue
		}
		m := copyStart.FindStringSubmatch(line)
		if after != "TABLE DATA" || m == nil {
			continue
		}
		start := lineNo
		target := rootTable(tableName(m[1]), parent)
		columns := columnNames(m[2])
		_, wanted := neededColumns[target]
		compressed := strings.HasPrefix(tableName(m[1]), compressedChunk)
		if wanted {
			if missing := missingColumn(columns, neededColumns[target]); missing != "" {
				return Dump{}, fmt.Errorf("the COPY block of %s at line %d has no column %q", tableName(m[1]), start, missing)
			}
		}
		ended := false
		for {
			data, err := readLine(in)
			if err == io.EOF {
				break
			}
			if err != nil {
				return Dump{}, fmt.Errorf("read the dump at line %d: %w", lineNo+1, err)
			}
			lineNo++
			if data == `\.` {
				ended = true
				break
			}
			if compressed {
				return Dump{}, fmt.Errorf("the COPY block of %s at line %d holds rows of a compressed chunk; decompress every chunk before the dump", tableName(m[1]), start)
			}
			if !wanted {
				continue
			}
			row, err := decodeRow(data, columns)
			if err != nil {
				return Dump{}, fmt.Errorf("the COPY block of %s at line %d: %w", tableName(m[1]), lineNo, err)
			}
			rows[target] = append(rows[target], row)
		}
		if !ended {
			return Dump{}, fmt.Errorf(`the COPY block of %s at line %d has no end line \.`, tableName(m[1]), start)
		}
	}

	for _, name := range tableOrder {
		if !created[name] {
			return Dump{}, fmt.Errorf("the dump has no CREATE TABLE of %s; give a plain SQL dump with the schema (pg_dump without --data-only)", name)
		}
	}
	return Dump{
		AssetHistory:       rows[assetHistory],
		AssetPrices:        rows[assetPrices],
		PortfolioSnapshots: rows[portfolioSnapshots],
	}, nil
}

// readLine returns the next line without its line end. It returns io.EOF only
// when no text is left.
func readLine(in *bufio.Reader) (string, error) {
	line, err := in.ReadString('\n')
	if err == io.EOF && line != "" {
		err = nil
	}
	if err != nil {
		return "", err
	}
	line = strings.TrimSuffix(line, "\n")
	return strings.TrimSuffix(line, "\r"), nil
}

// rootTable follows the INHERITS clauses from a chunk to its table.
func rootTable(name string, parent map[string]string) string {
	seen := map[string]bool{}
	for !seen[name] {
		seen[name] = true
		p, ok := parent[name]
		if !ok {
			return name
		}
		name = p
	}
	return name
}

// tableName removes the double quotes of the parts of a table name, such as
// "public"."asset_history".
func tableName(s string) string {
	parts := strings.Split(strings.TrimSpace(s), ".")
	for i, p := range parts {
		parts[i] = unquote(p)
	}
	return strings.Join(parts, ".")
}

// columnNames splits the column list of a COPY statement.
func columnNames(s string) []string {
	parts := strings.Split(s, ",")
	for i, p := range parts {
		parts[i] = unquote(strings.TrimSpace(p))
	}
	return parts
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}

func missingColumn(columns, needed []string) string {
	have := map[string]bool{}
	for _, c := range columns {
		have[c] = true
	}
	for _, n := range needed {
		if !have[n] {
			return n
		}
	}
	return ""
}

// decodeRow splits one data line of the COPY text format at the tabs and
// decodes each field. The error holds no value of the row.
func decodeRow(line string, columns []string) (Row, error) {
	fields := strings.Split(line, "\t")
	if len(fields) != len(columns) {
		return nil, fmt.Errorf("the row has %d fields, want %d", len(fields), len(columns))
	}
	row := make(Row, len(columns))
	for i, f := range fields {
		if f == `\N` {
			row[columns[i]] = sql.NullString{}
			continue
		}
		row[columns[i]] = sql.NullString{String: unescape(f), Valid: true}
	}
	return row, nil
}

// unescape decodes the backslash sequences of the COPY text format: \b, \f,
// \n, \r, \t, \v, an octal value of one to three digits, \x with one or two
// hexadecimal digits, and a backslash before any other character, which
// stands for that character.
func unescape(f string) string {
	if !strings.Contains(f, `\`) {
		return f
	}
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		c := f[i]
		if c != '\\' || i+1 == len(f) {
			b.WriteByte(c)
			continue
		}
		i++
		switch c = f[i]; c {
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case 'x':
			v, n := 0, 0
			for n < 2 && i+1 < len(f) && isHex(f[i+1]) {
				i++
				v = v*16 + hexValue(f[i])
				n++
			}
			if n == 0 {
				b.WriteByte('x')
				continue
			}
			b.WriteByte(byte(v))
		case '0', '1', '2', '3', '4', '5', '6', '7':
			v := int(c - '0')
			for n := 1; n < 3 && i+1 < len(f) && f[i+1] >= '0' && f[i+1] <= '7'; n++ {
				i++
				v = v*8 + int(f[i]-'0')
			}
			b.WriteByte(byte(v))
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func hexValue(c byte) int {
	switch {
	case c >= 'a':
		return int(c-'a') + 10
	case c >= 'A':
		return int(c-'A') + 10
	}
	return int(c - '0')
}
