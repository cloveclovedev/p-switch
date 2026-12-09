# インポートの設計

Status: Draft

過去のプロダクトのデータベースのダンプを読み、p-switchに1回だけ移す手順を決める。今は、ダンプから3つの表の行を読む`internal/platform/pastproduct`の`ReadCopy`を書く。読んだ値の型、取得元の値の意味、結び付け、保存、報告は、まだ書かない。`ReadCopy`を呼ぶコマンドもまだない。

## 要件

- [過去のプロダクトのデータのインポート](../../requirements/import/index.md)
  - `PSW-IMPORT-001` 保有記録と価格のインポート（ダンプから保有数量と価格の記録を読む部分）
  - `PSW-IMPORT-004` すべて保存するか、何も保存しないか（ダンプでないファイルを、行を返さずに断る部分）
  - `PSW-IMPORT-010` 個人の数字をリポジトリに入れない（テスト用のダンプの部分）

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/platform/pastproduct`にあたる。過去のプロダクトの表の名前と列の名前は、このパッケージの中で止める。

![インポートの流れ](import-flow.svg)

図の元ファイル: [import-flow.puml](import-flow.puml)

赤い箱が、この変更で加えた`ReadCopy`で、赤い矢印がダンプから行を読む流れである。値の型と取得元の値を読む部分と、インポートの機能のパッケージは、まだない。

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

### テスト

`internal/platform/pastproduct/testdata/dump.sql`は、過去のプロダクトのダンプと同じ形の、架空のダンプである。口座、コード、値はすべて架空である。チャンクの表と`INHERITS`、親の表とチャンクの両方の`COPY`のブロック、NULL、エスケープしたタブと`\`と改行、読み飛ばすほかの表、`pg_dump`の見出しを持つ。`copy_test.go`は、このファイルと、それを変えたファイルを読む。

- 親の表とチャンクの行が、親の表の行として返る
- NULLとエスケープした値が、元の値に戻る
- 断るファイルのそれぞれで、問題を書いたエラーになり、行が返らず、エラーに行の値がない
- 関数の本体の、`COPY`や`CREATE TABLE`で始まる行を読まない
