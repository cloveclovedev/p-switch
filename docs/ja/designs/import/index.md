# インポートの設計

Status: Draft

過去のプロダクトのデータベースのダンプを読み、p-switchに1回だけ移す手順を決める。今は、`internal/platform/pastproduct`の2つの関数を書く。`ReadCopy`はダンプから3つの表の行を読み、`ToRecords`はその行を型のある記録にする。日本時間の日付、結び付け、保存、報告は、まだ書かない。この2つの関数を呼ぶコマンドもまだない。

## 要件

- [過去のプロダクトのデータのインポート](../../requirements/import/index.md)
  - `PSW-IMPORT-001` 保有記録と価格のインポート（ダンプから保有数量と価格の記録を読み、数量、価格、為替の記録にする部分）
  - `PSW-IMPORT-003` 数値の変換
  - `PSW-IMPORT-012` 推定した価格のインポート（取得元の値から推定に使った資産を読む部分）
  - `PSW-IMPORT-004` すべて保存するか、何も保存しないか（ダンプでないファイルと正しくない行を、記録を返さずに断る部分）
  - `PSW-IMPORT-010` 個人の数字をリポジトリに入れない（テスト用のダンプの部分）

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/platform/pastproduct`にあたる。過去のプロダクトの表の名前と列の名前は、このパッケージの中で止める。

![インポートの流れ](import-flow.svg)

図の元ファイル: [import-flow.puml](import-flow.puml)

赤い箱が、この変更で加えた`ToRecords`で、赤い矢印が行を型のある記録にする流れである。インポートの機能のパッケージは、まだない。

## 決めたこと

### ダンプは、データベースなしにGoで読む

過去のプロダクトのダンプは、PostgreSQL 17とTimescaleDBの、プレーンなSQLの`pg_dump`である。インポートは、ダンプをデータベースに戻さず、TimescaleDBも使わずに、Goで読む。行は`COPY ... FROM stdin;`のブロックにテキストの形式で入っている。`ReadCopy`は、`io.Reader`からダンプを1行ずつ読み、次の3つの表の行を返す。

| 表 | 要る列 |
|---|---|
| `public.asset_history` | `time`、`account`、`code`、`quantity` |
| `public.asset_prices` | `time`、`symbol`、`price`、`source` |
| `public.portfolio_snapshots` | `snapshot_date`、`total_value` |

1つの行は、列の名前から値への対応（`Row`）である。値は`sql.NullString`のテキストで、NULLは`Valid`が偽である。要る列のほかの列（`note`、配分のJSONの列）も、名前で返す。

### チャンクの行は、`INHERITS`で親の表の行にする

TimescaleDBは、行の多くを`_timescaledb_internal._hyper_1_1_chunk`のようなチャンクの表に持つ。チャンクの表は`CREATE TABLE ... INHERITS (public.asset_history);`で作られる。`ReadCopy`は、`CREATE TABLE`の文の`INHERITS`から、チャンクの表とその親の表の対応を覚える。チャンクの`COPY`のブロックの行は、親の表の行として返す。親の表の`COPY`のブロックの行も同じ表の行として返す。`pg_dump`は表を作る文をすべてのデータの前に書くので、`COPY`のブロックを読むときには、対応はもうわかっている。

表の名前は、二重引用符を外して比べる。`"public"."asset_history"`は`public.asset_history`と同じである。

### `COPY`のテキストの形式を読む

[COPYのテキストの形式](https://www.postgresql.org/docs/17/sql-copy.html)（PostgreSQL 17の文書の「Text Format」）に従う。

- 列の名前は、`COPY`の文の列の一覧から取る。
- 1行が1つの行で、列はタブで分かれる。値の中のタブは`\t`と書かれるので、タブで分けてから値を戻す。
- 値がちょうど`\N`のとき、NULLである。
- `\b`、`\f`、`\n`、`\r`、`\t`、`\v`、`\`と1から3桁の8進数、`\x`と1から2桁の16進数を、その文字に戻す。ほかの文字の前の`\`は、その文字を表す。
- `\.`だけの行で、ブロックが終わる。

ほかの表の`COPY`のブロックと、ほかの文は読み飛ばす。

### 文は、`pg_dump`の見出しのあとだけ読む

`pg_dump`は、表を作る文の前に`-- Name: ...; Type: TABLE;`の見出しを、表のデータの前に`-- Data for Name: ...; Type: TABLE DATA;`の見出しを書く。`ReadCopy`は、`CREATE TABLE`の文を`TABLE`の見出しのすぐあとの文だけで、`COPY`と`INSERT`の文を`TABLE DATA`の見出しのすぐあとの文だけで読む。関数の本体の行は、行の頭から書かれることがあり、`COPY`や`CREATE TABLE`で始まることもある。見出しのあとだけ読むので、そのような行を表の文と取り違えない。

### ダンプでないファイルは、行を返さずに断る

次のファイルは、問題を書いたエラーにして、行を1つも返さない。`ReadCopy`が読めない形の行を持つファイルも断り、行が0のまま成功したように見せない。エラーは表の名前、列の名前、行の番号だけを書き、行の値を書かない。過去のデータの口座や数量が、ログや画面に出ないようにするためである。

| ファイル | エラーが書くこと |
|---|---|
| カスタムの形式のダンプ（`PGDMP`で始まる） | カスタムの形式であることと、プレーンなSQLのダンプを渡すこと |
| 3つの表のどれかの`CREATE TABLE`がないファイル（`--data-only`のダンプを含む） | ない`CREATE TABLE`の表の名前と、スキーマを含むダンプを渡すこと |
| 3つの表かそのチャンクの行を`INSERT`の文で持つダンプ（`--inserts`のダンプ） | 表の名前と行の番号と、`COPY`のブロックのダンプを渡すこと |
| 圧縮したチャンク（`_timescaledb_internal.compress_hyper_`で始まる表）の行を持つ`COPY`のブロック | ブロックの表と行の番号と、チャンクの圧縮を戻してからダンプすること |
| 要る列のない`COPY`のブロック | ブロックの表と行の番号と、ない列の名前 |
| 終わりの`\.`のない`COPY`のブロック | ブロックの表と、ブロックが始まる行の番号 |
| 列の数が`COPY`の文の列の一覧と違う行 | ブロックの表と行の番号と、列の数 |

### 行は、型のある4つの一覧にする

`ToRecords`は、`ReadCopy`の行を次の4つの一覧にする。型は、Goの標準の型と`decimal.Decimal`だけを持つ。過去のプロダクトの表と文字列は、このパッケージの外に出さない。

| 一覧 | 元の表 | 値 |
|---|---|---|
| `Quantities`（数量の記録） | `asset_history` | 時刻、口座、コード、数量 |
| `Prices`（価格の記録） | `asset_prices` | 時刻、コード、円の価格、推定に使った資産（推定でなければ空） |
| `Rates`（為替） | `asset_prices` | 時刻、米ドルの円での値段 |
| `WeeklyTotals`（週ごとの合計） | `portfolio_snapshots` | 日付、円の評価額の合計 |

インポートしない価格の行の数は、理由ごとに数える。後の報告が理由を書けるようにするためである（`PSW-IMPORT-008`）。`NotImportedFixed`は`source`が`fixed`の行（`symbol`が`JPY`の行も含む）を、`NotImportedYen`はほかの`symbol`が`JPY`の行を数える。

### 数は、最も短い十進数にする

`double precision`のテキストを`strconv.ParseFloat`で`float64`として読み、`strconv.FormatFloat(v, 'g', -1, 64)`で、同じ`float64`に読み戻せる最も短い表記にして、`decimal.Decimal`にする。`0.1`は`0.1`になり、`0.30000000000000004`はすべての桁を保つ。浮動小数点数はパッケージの外に出さない。

### 時刻は、どの時差のテキストも読む

`timestamptz`のテキストは、`+09`、`+05:30`、`+00:19:01`のような時差を持つ。秒の小数があってもなくても読む。時刻は協定世界時にして返す。`snapshot_date`は日付として読み、協定世界時のその日の始まりにする。日本時間の日付は、ここでは決めない。

### 取得元の値の対応

過去のプロダクトの`asset_prices.price`は、すべて円の値段である。`ToRecords`は、`asset_prices`の1つの行を、上の行から順に次の表で扱う。

| 記録 | 結果 |
|---|---|
| `source`がNULL、または下の7つの形のどれでもない | エラーにして、記録を返さない |
| `source`が`fixed` | インポートせず、`NotImportedFixed`で数える |
| `symbol`が`JPY` | インポートせず、`NotImportedYen`で数える |
| `symbol`が`USD` | 米ドルの円での為替 |
| `proxy_<code>` | 円の価格で、推定に使った資産は`<code>` |
| `binance_jpy`、`binance_btc_derived`、`binance`、`yfinance`、`yfinance_usd_calc` | 円の価格で、推定に使った資産はない |

Maintainerが、過去のプロダクト（`mkuri/finance`）のコードと、この対応を照らし合わせた。それぞれの形の値段は次のとおりである。

- `proxy_<code>`: `<code>`の米ドルの値段に、米ドルの為替と比率を掛けた値段。比率は過去のプロダクトの設定だけが持つので、インポートしない。`<code>`はYahoo Financeのティッカーである。
- `yfinance_usd_calc`: 米ドルの値段に、米ドルの為替を掛けた値段。
- `binance`、`binance_jpy`: BinanceのJPYとの組の値段。`binance`は、価格を集める部分の最初の版の名前である。
- `binance_btc_derived`: BTCとの組の値段に、BTCの円の値段を掛けた値段。
- `yfinance`で`symbol`が`USD`: 米ドルの円での為替。`fixed`で`symbol`が`JPY`: いつも1。

### 正しくない行は、行を名前で示すエラーにする

次の行は、エラーにして、記録を1つも返さない（`PSW-IMPORT-004`）。エラーは、表と時刻と、口座とコード、または`symbol`で行を示す。`portfolio_snapshots`の行は`snapshot_date`で示す。数量、価格、合計の値はエラーに書かない。

- NULLの数量、価格、合計
- 有限の数でない値（`NaN`、`Infinity`、数として読めないテキスト、`float64`に入らない値）
- 読めない時刻と日付
- NULLまたは知らない形の`source`

### テスト

`internal/platform/pastproduct/testdata/dump.sql`は、過去のプロダクトのダンプと同じ形の、架空のダンプである。口座、コード、値はすべて架空である。チャンクの表と`INHERITS`、親の表とチャンクの両方の`COPY`のブロック、NULL、エスケープしたタブと`\`と改行、読み飛ばすほかの表、`pg_dump`の見出しを持つ。価格の行は、7つの形の`source`と、`USD`と`JPY`の`symbol`と、時差の違う時刻を持つ。`copy_test.go`は、このファイルと、それを変えたファイルを読む。

- 親の表とチャンクの行が、親の表の行として返る
- NULLとエスケープした値が、元の値に戻る
- 断るファイルのそれぞれで、問題を書いたエラーになり、行が返らず、エラーに行の値がない
- 関数の本体の、`COPY`や`CREATE TABLE`で始まる行を読まない

`records_test.go`は、架空の値の行で次を確かめる。

- `0.1`が`0.1`になり、`0.30000000000000004`がすべての桁を保つ
- どの時差の時刻も、秒の小数があってもなくても、協定世界時の同じ時刻になる
- 取得元の値の対応の表のそれぞれの行と、知らない形が、表のとおりの結果になる
- 正しくない行のそれぞれ（NULLの時刻、口座、コード、`symbol`、`source`、数量、価格、`snapshot_date`、合計を含む）で、行を示すエラーになり、記録が返らない
- テスト用のダンプの行が、4つの一覧になる
