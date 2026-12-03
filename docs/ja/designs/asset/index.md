# 口座と資産の定義の設計

Status: Draft

口座と資産の定義を保存するテーブルと、PostgreSQLのスキーマをマイグレーションで変える方法を決める。今は口座のテーブル`accounts`だけを書く。資産の定義、画面、`store.go`は、作るときに追記する。

## 要件

- [口座、資産の定義、保有記録](../../requirements/asset/index.md)
  - `PSW-ASSET-001` 口座の登録
  - `PSW-ASSET-002` 使わなくなった口座
- [デプロイ](../../requirements/deploy/index.md)
  - `PSW-DEPLOY-002` マイグレーションを先に適用する

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/core/database/schema`にあたる。テーブルは機能をまたいで外部キーでつながるので、スキーマは機能のパッケージではなく1か所に置く。

![口座と資産の定義のテーブル](asset-tables.svg)

図の元ファイル: [asset-tables.puml](asset-tables.puml)

赤い箱が、今あるテーブル`accounts`である。灰色の箱は、まだないテーブルである。

## 決めたこと

### スキーマはSQLで書き、マイグレーションはAtlasで作る

`internal/core/database/schema/schema.sql`を正とし、Atlasの`migrate diff`でマイグレーションのファイルを`migrations/`に作る。`migrations/`のファイルと`atlas.sum`をコミットする。`schema.sql`を変えたら、次のコマンドで新しいマイグレーションを作る。`<名前>`は変更を表す名前、`<開発用のURL>`は空のPostgreSQLである。

```sh
docker run --rm -e ATLAS_NO_UPDATE_NOTIFIER=true \
  -v "$PWD/internal/core/database/schema:/schema" arigaio/atlas:1.4.2-community \
  migrate diff <名前> --dir file:///schema/migrations --to file:///schema/schema.sql --dev-url <開発用のURL>
```

- 理由: [技術要素](../../requirements/technology.md)が、宣言的なスキーマ（SQL）からAtlasでマイグレーションを作ると決めている。Atlasは`arigaio/atlas:1.4.2-community`のイメージだけで、ログインせずに動かす。
- 理由: `schema.go`が`schema.sql`と`migrations/`を`embed`で持つので、テストはコミットしたファイルをそのまま使う。

### マイグレーションは2つのテストで確かめる

どちらも`go test ./...`で動き、`go check`のジョブがワークフローを変えずに動かす。

| テスト | 確かめること |
|---|---|
| `TestMigrations_PassLint` | Atlasのイメージで、すべてのマイグレーションのファイルに`migrate lint`を行い、成功する。`atlas.sum`がファイルと合わないときと、データを消す変更があるときに失敗する |
| `TestMigrations_GiveTheSchemaOfSchemaSQL` | 1つのPostgreSQLにマイグレーションを、別のPostgreSQLに`schema.sql`を適用し、`pg_dump --schema-only`の結果が同じである |

- 理由: Atlas Communityは、`DEFERRABLE`やビューのような一部のものを、何も言わずに落とす（1.4.2で確かめた）。2つ目のテストが、それを見つける。
- 理由: `pg_dump` 18は、`\restrict`と`\unrestrict`の行に乱数の鍵を書く。2つ目のテストだけが`--restrict-key`で鍵を決める。バックアップは乱数の鍵のままにする。
- 意図してデータを消す変更には、その文の前の行に`-- atlas:nolint`とチェックの名前（例: `-- atlas:nolint DS103`）を書き、理由をコメントで添える。

### 口座の規則は、PostgreSQLの制約でも守る

| 列 | 型 | 制約 |
|---|---|---|
| `id` | `bigint` | `GENERATED ALWAYS AS IDENTITY`、主キー |
| `name` | `text` | 空でない（`accounts_name_not_empty`）、前後に`unicode.White_Space`の文字がない（`accounts_name_trimmed`）、一意（`accounts_name_key`） |
| `update_method` | `text` | `automatic`か`manual`（`accounts_update_method_check`） |
| `in_use` | `boolean` | 既定値は`true` |

- 理由: [技術要素](../../requirements/technology.md)が、整合性をPostgreSQLの制約で守ると決めている。前後の空白を除くのはGoの役割である。制約は、Goの`strings.TrimSpace`が除く文字（`unicode.White_Space`）と同じ文字を`btrim`に一覧で渡し、それが前後にある名前を断る。一覧を書くので、結果はPostgreSQLのロケールに左右されない。制約とGoは同じ文字を断り、テストが一覧をGoと同じに保つ。
- 採らなかった案: `update_method`をPostgreSQLの`ENUM`にする。値を減らすときに型を作り直す必要がある。`CHECK`なら制約を入れ替えるだけで済む。

### テストのPostgreSQLにはマイグレーションを適用する

`databasetest.StartMigrated`は、PostgreSQLを立て、コミットしたマイグレーションのファイルを名前の順に適用する。

- 理由: データベースのテストは、本物のマイグレーションで作ったスキーマを使う。

## 未決事項

- ローカルの構成でマイグレーションを適用するコンテナ。`PSW-DEPLOY-002`の実装のときに決める
