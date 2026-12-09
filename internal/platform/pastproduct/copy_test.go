package pastproduct

import (
	"database/sql"
	"os"
	"strings"
	"testing"
)

func readTestDump(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/dump.sql")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func value(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

func TestReadCopyPutsChunkRowsUnderTheirTable(t *testing.T) {
	d, err := ReadCopy(strings.NewReader(readTestDump(t)))
	if err != nil {
		t.Fatalf("ReadCopy: %v", err)
	}
	if got := len(d.AssetHistory); got != 5 {
		t.Fatalf("asset_history rows = %d, want 5 (4 of the chunk, 1 of the table)", got)
	}
	if got := len(d.AssetPrices); got != 3 {
		t.Fatalf("asset_prices rows = %d, want 3 (all of the chunk)", got)
	}
	if got := len(d.PortfolioSnapshots); got != 1 {
		t.Fatalf("portfolio_snapshots rows = %d, want 1", got)
	}
	first := d.AssetHistory[0]
	if first["time"] != value("2024-01-05 14:59:00+00") || first["account"] != value("Example Bank") ||
		first["code"] != value("EXAMPLE-FUND") || first["quantity"] != value("12.5") {
		t.Errorf("first chunk row = %v", first)
	}
	if got := d.AssetHistory[4]["note"]; got != value("first") {
		t.Errorf("row of the parent table: note = %v, want first", got)
	}
	if got := d.AssetPrices[1]["source"]; got != value("proxy_YCOIN") {
		t.Errorf("source = %v, want proxy_YCOIN", got)
	}
	if got := d.PortfolioSnapshots[0]["asset_allocation_json"]; got != value(`{"fund": 0.6, "crypto": 0.4}`) {
		t.Errorf("asset_allocation_json = %v", got)
	}
}

func TestReadCopyDecodesNullAndEscapes(t *testing.T) {
	d, err := ReadCopy(strings.NewReader(readTestDump(t)))
	if err != nil {
		t.Fatalf("ReadCopy: %v", err)
	}
	tests := []struct {
		name   string
		row    int
		column string
		want   sql.NullString
	}{
		{"NULL note", 0, "note", sql.NullString{}},
		{"NULL quantity", 3, "quantity", sql.NullString{}},
		{"escaped tab", 1, "note", value("tab\there")},
		{"escaped backslash", 2, "note", value(`back\slash`)},
		{"escaped newline", 3, "note", value("line\nbreak")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := d.AssetHistory[tt.row][tt.column]; got != tt.want {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestUnescape(t *testing.T) {
	tests := map[string]string{
		`plain`:      "plain",
		`a\bb`:       "a\bb",
		`a\fb`:       "a\fb",
		`a\rb`:       "a\rb",
		`a\vb`:       "a\vb",
		`\101\x42`:   "AB",
		`\x4`:        "\x04",
		`\xg`:        "xg",
		`\.`:         ".",
		`\N in text`: "N in text",
		`end\`:       `end\`,
	}
	for in, want := range tests {
		if got := unescape(in); got != want {
			t.Errorf("unescape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadCopyAcceptsQuotedNames(t *testing.T) {
	dump := strings.Join([]string{
		`-- Name: asset_history; Type: TABLE; Schema: public; Owner: finance`,
		`CREATE TABLE "public"."asset_history" ("time" text);`,
		`-- Name: asset_prices; Type: TABLE; Schema: public; Owner: finance`,
		`CREATE TABLE public.asset_prices ("time" text);`,
		`-- Name: portfolio_snapshots; Type: TABLE; Schema: public; Owner: finance`,
		`CREATE TABLE public.portfolio_snapshots (snapshot_date date);`,
		`-- Name: _hyper_1_9_chunk; Type: TABLE; Schema: _timescaledb_internal; Owner: finance`,
		`CREATE TABLE "_timescaledb_internal"."_hyper_1_9_chunk" () INHERITS ("public"."asset_history");`,
		`-- Data for Name: _hyper_1_9_chunk; Type: TABLE DATA; Schema: _timescaledb_internal; Owner: finance`,
		`COPY "_timescaledb_internal"."_hyper_1_9_chunk" ("time", "account", "code", "quantity") FROM stdin;`,
		"2024-01-05 00:00:00+00\tExample Bank\tEXAMPLE-FUND\t1",
		`\.`,
		"",
	}, "\n")
	d, err := ReadCopy(strings.NewReader(dump))
	if err != nil {
		t.Fatalf("ReadCopy: %v", err)
	}
	if len(d.AssetHistory) != 1 || d.AssetHistory[0]["account"] != value("Example Bank") {
		t.Errorf("asset_history = %v", d.AssetHistory)
	}
}

func TestReadCopyRefusesOtherFiles(t *testing.T) {
	good := readTestDump(t)
	tests := []struct {
		name string
		dump string
		want string
	}{
		{
			name: "custom format",
			dump: "PGDMP\x01\x0e\x00binary",
			want: "custom format",
		},
		{
			name: "no asset_prices table",
			dump: strings.Replace(good, "CREATE TABLE public.asset_prices (", "CREATE TABLE public.other_prices (", 1),
			want: "no CREATE TABLE of public.asset_prices",
		},
		{
			name: "empty file",
			dump: "",
			want: "no CREATE TABLE of public.asset_history",
		},
		{
			name: "data-only dump",
			dump: good[strings.Index(good, "--\n-- Data for Name: hypertable;"):],
			want: "no CREATE TABLE of public.asset_history; give a plain SQL dump with the schema (pg_dump without --data-only)",
		},
		{
			name: "rows as INSERT statements",
			dump: strings.Replace(good,
				`COPY public.asset_history ("time", account, code, quantity, note) FROM stdin;`+"\n"+
					"2023-12-28 03:00:00+00\tExample Bank\tEXAMPLE-FUND\t10\tfirst\n\\.",
				`INSERT INTO public.asset_history VALUES ('2023-12-28 03:00:00+00', 'Example Bank', 'EXAMPLE-FUND', 10, 'first');`, 1),
			want: "INSERT statements for public.asset_history at line",
		},
		{
			name: "rows of a compressed chunk",
			dump: strings.Replace(good,
				"-- Data for Name: cash_flow_inputs; Type: TABLE DATA; Schema: public; Owner: finance\n",
				"-- Data for Name: compress_hyper_3_4_chunk; Type: TABLE DATA; Schema: _timescaledb_internal; Owner: finance\n"+
					"--\n\n"+
					"COPY _timescaledb_internal.compress_hyper_3_4_chunk (_ts_meta_count, account) FROM stdin;\n"+
					"1000\tBAAAAA==\n"+
					"\\.\n\n"+
					"-- Data for Name: cash_flow_inputs; Type: TABLE DATA; Schema: public; Owner: finance\n", 1),
			want: "compress_hyper_3_4_chunk at line",
		},
		{
			name: "block without a needed column",
			dump: strings.Replace(good,
				`COPY _timescaledb_internal._hyper_2_2_chunk ("time", symbol, price, source) FROM stdin;`+"\n"+
					"2024-01-05 15:00:00+00\tEXAMPLE-FUND\t10234\tfixed",
				`COPY _timescaledb_internal._hyper_2_2_chunk ("time", symbol, source) FROM stdin;`+"\n"+
					"2024-01-05 15:00:00+00\tEXAMPLE-FUND\tfixed", 1),
			want: `has no column "price"`,
		},
		{
			name: "block without its end",
			dump: good[:strings.Index(good, "2024-01-05 15:00:00+00\tUSDJPY")],
			want: `_hyper_2_2_chunk at line 104 has no end line \.`,
		},
		{
			name: "row with a missing field",
			dump: strings.Replace(good, "\tline\\nbreak\n", "\n", 1),
			want: "the row has 4 fields, want 5",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := ReadCopy(strings.NewReader(tt.dump))
			if err == nil {
				t.Fatal("ReadCopy returned no error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
			if d.AssetHistory != nil || d.AssetPrices != nil || d.PortfolioSnapshots != nil {
				t.Errorf("ReadCopy returned rows with the error: %v", d)
			}
			for _, v := range []string{"Example Bank", "Example Exchange", "EXAMPLE-FUND", "XCOIN", "12.5", "10234", "1000000"} {
				if strings.Contains(err.Error(), v) {
					t.Errorf("error %q holds the value %q of a row", err, v)
				}
			}
		})
	}
}

// functionBody is a function of a dump whose body has lines that look like the
// statements of the tables.
const functionBody = `--
-- Name: copy_rows(); Type: FUNCTION; Schema: public; Owner: finance
--

CREATE FUNCTION public.copy_rows() RETURNS void
    LANGUAGE plpgsql
    AS $$
BEGIN
EXECUTE '
CREATE TABLE public.asset_prices (
COPY public.asset_history ("time", account, code, quantity, note) FROM stdin;
';
END;
$$;

`

func TestReadCopyIgnoresLinesOfAFunctionBody(t *testing.T) {
	good := readTestDump(t)
	at := strings.Index(good, "--\n-- Name: asset_history; Type: TABLE;")

	d, err := ReadCopy(strings.NewReader(good[:at] + functionBody + good[at:]))
	if err != nil {
		t.Fatalf("ReadCopy: %v", err)
	}
	if got := len(d.AssetHistory); got != 5 {
		t.Errorf("asset_history rows = %d, want 5", got)
	}

	noPrices := strings.Replace(good, "CREATE TABLE public.asset_prices (", "CREATE TABLE public.other_prices (", 1)
	_, err = ReadCopy(strings.NewReader(noPrices[:at] + functionBody + noPrices[at:]))
	if err == nil || !strings.Contains(err.Error(), "no CREATE TABLE of public.asset_prices") {
		t.Errorf("error = %v, want the missing CREATE TABLE of public.asset_prices", err)
	}
}
