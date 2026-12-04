# 口座と資産の定義の設計

Status: Draft

口座と資産の定義を保存するテーブルと、PostgreSQLのスキーマをマイグレーションで変える方法と、口座の画面を決める。今は口座のテーブル`accounts`、資産の定義のテーブル`asset_definitions`、保有記録のテーブル`holding_records`、口座を登録し、編集し、使っていない状態にし、削除する画面、資産の定義の一覧、登録、編集、削除の画面、推定の規則と、ある日の保有数量を出し、口座の保有記録をまとめて保存する手動入力の画面を書く。

## 要件

- [口座、資産の定義、保有記録](../../requirements/asset/index.md)
  - `PSW-ASSET-001` 口座の登録
  - `PSW-ASSET-002` 使わなくなった口座
  - `PSW-ASSET-003` 資産の定義の登録
  - `PSW-ASSET-004` 資産の定義を編集しても記録は残る
  - `PSW-ASSET-005` 保有記録の内容
  - `PSW-ASSET-006` 日ごとに1つの保有記録
  - `PSW-ASSET-007` ある日の保有数量
  - `PSW-ASSET-008` 持たなくなった資産
  - `PSW-ASSET-013` 保有記録の手動入力（日付の初期値と過去の日付）
  - `PSW-ASSET-014` 口座ごとの一括入力
  - `PSW-ASSET-015` 入力の検査（数でない数量、負の数量、未来の日付、一括入力で1つでも誤りがあれば何も保存しないこと）
  - `PSW-ASSET-016` 手動入力の訂正（同じ日付の手動入力の保有記録の置き換えと、自動取得とインポートの保有記録を置き換えないこと）
- [価格](../../requirements/price/index.md)
  - `PSW-PRICE-001` 価格の取得方法（`PSW-PRICE-001.1`から`PSW-PRICE-001.4`）
  - `PSW-PRICE-012` 推定の係数の更新
- [デプロイ](../../requirements/deploy/index.md)
  - `PSW-DEPLOY-002` マイグレーションを先に適用する

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/core/database/schema`と`internal/asset`にあたる。テーブルは機能をまたいで外部キーでつながるので、スキーマは機能のパッケージではなく1か所に置く。画面とSQLは機能のパッケージ`internal/asset`に置く。

![口座、資産の定義、保有記録のテーブル](asset-tables.svg)

図の元ファイル: [asset-tables.puml](asset-tables.puml)

赤い箱がこの変更で加えたテーブル`holding_records`である。白い箱は今あるテーブルである。

## 決めたこと

### スキーマはSQLで書き、マイグレーションはAtlasで作る

`internal/core/database/schema/schema.sql`を正とし、Atlasの`migrate diff`でマイグレーションのファイルを`migrations/`に作る。`migrations/`のファイルと`atlas.sum`をコミットする。`schema.sql`を変えたら、次のコマンドで新しいマイグレーションを作る。`<名前>`は変更を表す名前、`<開発用のURL>`は空のPostgreSQLである。

```sh
docker run --rm -e ATLAS_NO_UPDATE_NOTIFIER=true \
  -v "$PWD/internal/core/database/schema:/schema" arigaio/atlas:1.4.2-community \
  migrate diff <名前> --dir file:///schema/migrations --to file:///schema/schema.sql --dev-url <開発用のURL>
```

- 理由: [技術要素](../../requirements/technology.md)が宣言的なスキーマ（SQL）からAtlasでマイグレーションを作ると決めている。Atlasは`arigaio/atlas:1.4.2-community`のイメージだけで、ログインせずに動かす。
- 理由: `schema.go`が`schema.sql`と`migrations/`を`embed`で持つので、テストはコミットしたファイルをそのまま使う。

### マイグレーションは2つのテストで確かめる

どちらも`go test ./...`で動き、`go check`のジョブがワークフローを変えずに動かす。

| テスト | 確かめること |
|---|---|
| `TestMigrations_PassLint` | Atlasのイメージで、すべてのマイグレーションのファイルに`migrate lint`を行い、成功する。`atlas.sum`がファイルと合わないときと、データを消す変更があるときに失敗する |
| `TestMigrations_GiveTheSchemaOfSchemaSQL` | 1つのPostgreSQLにマイグレーションを、別のPostgreSQLに`schema.sql`を適用し、`pg_dump --schema-only`の結果が同じである |

- 理由: Atlas Communityは`DEFERRABLE`やビューのような一部のものを、何も知らせずに落とす（1.4.2で確かめた）。2つ目のテストがそれを見つける。
- 理由: `pg_dump` 18は`\restrict`と`\unrestrict`の行に乱数の鍵を書く。2つ目のテストだけが`--restrict-key`で鍵を決める。バックアップは乱数の鍵のままにする。
- 意図してデータを消す変更には、その文の前の行に`-- atlas:nolint`とチェックの名前（例: `-- atlas:nolint DS103`）を書き、理由をコメントで添える。

### ローカルの構成では、サービス`migrate`がマイグレーションを適用する

ローカルの構成では、Composeのサービス`migrate`が`web`と`worker`より先にマイグレーションを適用する。`migrate`は`Dockerfile.migrate`で作るAtlasのイメージで、まだ適用していないマイグレーションを`migrate apply`で1回だけ適用して終わる。`web`と`worker`は、`migrate`が0で終わってから起動する。サービスと`scripts/up.sh`の手順は[ソースコード全体構成](../../architecture/overview.md)の「ローカルの構成」に書く。

### 口座の規則は、PostgreSQLの制約でも守る

| 列 | 型 | 制約 |
|---|---|---|
| `id` | `bigint` | `GENERATED ALWAYS AS IDENTITY`、主キー |
| `name` | `text` | 空でない（`accounts_name_not_empty`）、前後に`unicode.White_Space`の文字がない（`accounts_name_trimmed`）、一意（`accounts_name_key`） |
| `update_method` | `text` | `automatic`か`manual`（`accounts_update_method_check`） |
| `in_use` | `boolean` | 既定値は`true` |

- 理由: [技術要素](../../requirements/technology.md)が整合性をPostgreSQLの制約で守ると決めている。前後の空白を除くのはGoの役割である。制約は、Goの`strings.TrimSpace`が除く文字（`unicode.White_Space`）と同じ文字を`btrim`に一覧で渡し、それが前後にある名前を断る。一覧を書くので、結果はPostgreSQLのロケールに左右されない。制約とGoは同じ文字を断り、テストが一覧をGoと同じに保つ。
- 採らなかった案: `update_method`をPostgreSQLの`ENUM`にする。値を減らすときに型を作り直す必要がある。`CHECK`なら制約を入れ替えるだけで済む。

### 資産の定義の規則も、PostgreSQLの制約で守る

| 列 | 型 | 制約 |
|---|---|---|
| `id` | `bigint` | `GENERATED ALWAYS AS IDENTITY`、主キー。コードを変えても変わらない |
| `name` | `text` | 空でない（`asset_definitions_name_not_empty`）、前後に`unicode.White_Space`の文字がない（`asset_definitions_name_trimmed`） |
| `code` | `text` | 空でない（`asset_definitions_code_not_empty`）、`upper(btrim(code, <一覧>))`と等しい（`asset_definitions_code_normalized`）、一意（`asset_definitions_code_key`） |
| `kind` | `text` | `stock`、`bond`、`mixed`、`crypto`、`cash`、`other`のどれか（`asset_definitions_kind_check`） |
| `price_method` | `text` | `exchange`、`source`、`estimate`、`fixed`、`manual`のどれか（`asset_definitions_price_method_check`） |
| `price_currency` | `text` | `JPY`か`USD`（`asset_definitions_price_currency_check`） |
| `price_source` | `text` | `yahoo_finance`か`mufg_fund_api`（`asset_definitions_price_source_check`） |
| `estimate_base_id` | `bigint` | 自分自身でない（`asset_definitions_estimate_base_other`）、推定でない資産（`asset_definitions_estimate_base_fkey`） |
| `estimate_coefficient` | `numeric` | 0より大きい（`asset_definitions_estimate_coefficient_positive`） |
| `estimate_coefficient_changed_on` | `date` | 係数を最後に更新した日 |
| `is_estimate` | `boolean` | `price_method = 'estimate'`と等しい（`asset_definitions_is_estimate_check`）。外部キーのためだけの列 |
| `estimate_base_is_estimate` | `boolean` | 既定値は`false`、常に`false`（`asset_definitions_estimate_base_is_estimate_check`）。外部キーのためだけの列 |

`<一覧>`は、`accounts_name_trimmed`と同じ`unicode.White_Space`の文字の一覧である。価格の取得方法ごとの項目は次の3つの制約で守る。○は値が要る項目、空欄は`NULL`にする項目である。

| 価格の取得方法 | `price_currency` | `price_source` | `estimate_base_id`、`estimate_coefficient`、`estimate_coefficient_changed_on` |
|---|---|---|---|
| `exchange` | | | |
| `source` | ○ | ○ | |
| `estimate` | | | ○ |
| `fixed`、`manual` | ○ | | |
| 制約 | `asset_definitions_price_currency_items` | `asset_definitions_price_source_items` | `asset_definitions_estimate_items` |

現金の規則は2つの制約で守る。`asset_definitions_cash_fixed`は、資産の種類が`cash`のときだけ、価格の取得方法を`fixed`にする。`asset_definitions_cash_code`は、現金のコードを`price_currency`と同じにする。

- 理由: [技術要素](../../requirements/technology.md)が整合性をPostgreSQLの制約で守ると決めている。どの制約も`CHECK`か外部キーで書け、トリガーは要らない。
- 理由: 係数は[技術要素](../../requirements/technology.md)のとおり`NUMERIC`にし、桁数を決めない。小数点以下20桁の係数もそのまま読み戻せる。
- 採らなかった案: 価格の取得方法ごとに別のテーブルを作る。資産の定義の一覧と編集で、いつも結合が要る。

### 推定に使う資産は、複合の外部キーで守る

`(estimate_base_id, estimate_base_is_estimate)`から`(id, is_estimate)`への外部キーを置く。`is_estimate`は`price_method = 'estimate'`と等しく、`estimate_base_is_estimate`は常に`false`である。参照先は、`id`が推定に使う資産で、`is_estimate`が`false`の行に限られる。

| 守ること | 断る操作 |
|---|---|
| 推定に使う資産は推定の資産でない | 推定の資産を推定に使う行の追加と更新 |
| 推定に使われている資産は推定に変えられない（`PSW-PRICE-001.4`） | その資産の`is_estimate`を`true`にする更新。参照されている`(id, false)`が消えるので、外部キーが断る |
| 推定に使われている資産は削除できない（`PSW-ASSET-004`） | その資産の削除。外部キーの`ON DELETE NO ACTION`が断る |

- 理由: `CHECK`はほかの行を読めない。参照先の`is_estimate`まで外部キーに入れると、ほかの行の価格の取得方法についての規則を、トリガーなしで守れる。
- 理由: 外部キーは既定の`MATCH SIMPLE`なので、`estimate_base_id`が`NULL`の行は参照を確かめない。推定でない行は`estimate_base_id`を`NULL`にする。
- 採らなかった案: トリガーで推定に使う資産を確かめる。同時に動く2つのトランザクションが、互いの変更を見ずに規則を破ることがある。外部キーはそれを断る。

### 保有記録の規則も、PostgreSQLの制約で守る

保有記録は、口座が1つの資産をある日にどれだけ持っていたかを表す（`PSW-ASSET-005`）。すべての列が`NOT NULL`である。

| 列 | 型 | 制約 |
|---|---|---|
| `id` | `bigint` | `GENERATED ALWAYS AS IDENTITY`、主キー |
| `account_id` | `bigint` | `accounts`の`id`（`holding_records_account_id_fkey`） |
| `asset_definition_id` | `bigint` | `asset_definitions`の`id`（`holding_records_asset_definition_id_fkey`） |
| `held_on` | `date` | その数量を持っていた日。日本時間の日付 |
| `quantity` | `numeric` | 0以上（`holding_records_quantity_not_negative`）、`NaN`と`Infinity`でない（`holding_records_quantity_finite`） |
| `record_method` | `text` | `automatic`（自動取得）、`manual`（手動入力）、`import`（インポート）のどれか（`holding_records_record_method_check`） |
| `recorded_at` | `timestamptz` | p-switchが保存した時刻 |

`(account_id, asset_definition_id, held_on)`は一意である（`holding_records_account_id_asset_definition_id_held_on_key`）。

- 理由: `PSW-ASSET-006`が、1つの口座の1つの資産に1つの日付の保有記録を1つだけ認める。一意の制約なら、同時に保存した2つの保有記録も断る。
- 同じ日付の2回目の保存は前の保有記録を置き換える（`PSW-ASSET-006`）。保存は`INSERT ... ON CONFLICT (account_id, asset_definition_id, held_on) DO UPDATE`で書き、`quantity`と`recorded_at`を更新する。手動入力の保存は、`DO UPDATE`の`WHERE`で記録方法が`manual`の保有記録だけを置き換える。規則は「手動入力の画面は、口座ごとにある日の保有数量を出す」に書く。
- 理由: 数量は[技術要素](../../requirements/technology.md)のとおり`NUMERIC`にし、桁数を決めない。小数点以下20桁の数量もそのまま読み戻せる。
- 理由: PostgreSQLの`NUMERIC`は`NaN`と`Infinity`も持てる。`NaN`は`Infinity`より大きく並ぶので、`quantity < 'Infinity'`の1つの`CHECK`で両方を断る。`-Infinity`は0以上の制約が断る。
- 理由: 日付は[技術要素](../../requirements/technology.md)のとおり時刻ではなく`DATE`で持ち、保存した時刻は`TIMESTAMPTZ`で持つ。
- 理由: 2つの外部キーは既定の`ON DELETE NO ACTION`なので、保有記録のある口座と資産の定義の削除を断る（`PSW-ASSET-002`、`PSW-ASSET-004`）。`CASCADE`にすると、口座や資産の定義を削除したときに、過去の保有記録まで消えてしまう。
- 理由: 保有記録は資産の定義を`id`で参照する。コードを変えても`id`は変わらないので、保有記録は同じ資産に結びついたままである（`PSW-ASSET-004`）。
- 一意の制約の索引は`account_id`から始まるので、口座を削除するときに保有記録を探すのにも使える。
- `asset_definition_id`から始まる索引はまだ置かない。資産の定義を削除するときと、資産ごとにすべての口座を読む問い合わせでは、表全体を読む。1人で使い、行は1日に口座と資産の数だけ増えるので、10年でも数十万行ほどである。資産ごとの問い合わせを書くときに、要るかを確かめて索引を足す。
- 採らなかった案: `record_method`をPostgreSQLの`ENUM`にする。口座の`update_method`と同じ理由で`CHECK`にする。

### 口座の画面は、POSTのフォームで登録し、編集し、状態を変え、削除する

`internal/asset`の`handler.go`が次のルートを`web`のmuxに足す。`main.go`は`asset.NewHandler(db).Routes(mux)`を呼ぶだけで、ルートを知らない。

| ルート | 画面と動き |
|---|---|
| `GET /accounts` | 口座の一覧。表示用の名前、更新方法、使っているかどうかを、登録した順に並べる。行ごとに、状態を変えるボタンと、削除を確かめる画面へのリンクを置く |
| `GET /accounts/new` | 口座を登録するフォーム |
| `POST /accounts` | 口座を登録する |
| `GET /accounts/{id}/edit` | 口座を編集するフォーム。今の値が入っている |
| `POST /accounts/{id}` | 口座を編集する。`id`は変わらない |
| `POST /accounts/{id}/not-in-use` | 口座を使っていない状態にする。行は一覧に残る |
| `POST /accounts/{id}/in-use` | 口座を使っている状態に戻す |
| `GET /accounts/{id}/delete` | 口座の削除を確かめる画面。表示用の名前を出す。保有記録のある口座では、削除できない理由を出し、削除のフォームを置かない。何も削除しない |
| `POST /accounts/{id}/delete` | 口座を削除する。保有記録のある口座は削除せず、409で一覧と、断った口座の表示用の名前と、理由を返す |

- 保存、状態の変更、削除ができたら、303で`/accounts`に移る。
- 入力が正しくなければ、何も保存せずに422でフォームを返す。正しくない欄ごとに理由を日本語で出し、入力した値を残す。
- 知らない`id`と、正の整数でない`id`は404を返す。正しくない欄があっても404を返す。
- 使っているかどうかは列`in_use`に保存する。編集は`in_use`を変えない。
- 保有記録のある口座は削除できない（`PSW-ASSET-002`）。削除は外部キー`holding_records_account_id_fkey`が断り、`store.go`がその違反を専用のエラー`ErrHasRecords`に変え、画面が理由を出す。口座とその保有記録は残る。使わなくなった口座は、削除せずに使っていない状態にする。
- 状態の変更のボタンはそれぞれ1つのフォームである。一覧の削除はフォームではなく、削除を確かめる画面へのリンクである。押し間違えないように、削除のリンクは赤い枠と文字にし、状態のボタンから離す。
- 削除を確かめる画面は、削除するもの、`POST /accounts/{id}/delete`へ送る1つのフォーム、一覧に戻るリンクを出す。削除するのはこのPOSTだけである。
- 保有記録のある口座では、確かめる画面の見出しを「口座を削除できません」にし、削除できない理由を出す。保有記録は、`store.go`が`account_id`で探す。削除のフォームは置かず、一覧に戻るリンクだけを置く。画面を開いたあとに保有記録が増えても、POSTが409で断る。
- 理由: 一覧の1回のクリックで行が消えると、押し間違えただけでデータが消える。確かめる画面を挟めば、削除するものを読んでから決められる。
- 表示用の名前は`strings.TrimSpace`で前後の空白を除いてから、空でないこと、200文字以内であること、UTF-8として正しくNULの文字を含まないことを確かめる。200文字は一意の索引の1つの項目の上限（2704バイト）より十分に小さい。正しくないUTF-8とNULの文字はPostgreSQLが`text`に保存できないので、500ではなく422にする。更新方法は`automatic`（自動取得）か`manual`（手動入力）でなければならない。
- 表示用の名前の重複は`accounts_name_key`の一意の制約の違反で知る。`store.go`がそれを専用のエラーに変え、`service.go`が表示用の名前の欄のエラーにする。
- 画面はJavaScriptもhtmxも使わず、普通のフォームだけで動く。共通のレイアウトの見出しに`/accounts`へのリンクを置く。
- 理由: 先に同じ名前を`SELECT`で探すと、同時に保存した2つの口座が、どちらも重複を見逃す。一意の制約はそれも断る。
- 理由: 一覧の表では、表示用の名前の列だけが長い英単語の途中でも折り返す（`overflow-wrap: anywhere`）。幅360 pxの画面でも横にスクロールしない。
- 幅640 px未満の画面では、一覧の表の1行を積み重ねて出す。表示用の名前を1行目に画面の幅いっぱいに出し、ほかの項目を次の行に並べる。列の見出しは画面に出さず、スクリーンリーダーには残す。`display`を変えるとブラウザーによっては表の意味が消えるので、表の要素に`role`（`table`、`rowgroup`、`row`、`columnheader`、`cell`）を書く。
- 理由: 表の列のままだと、幅360 pxの画面で表示用の名前の列が3文字ほどの幅になる。積み重ねると、20文字ほどの名前が1行か2行で読める。JavaScriptは使わず、Tailwindの`max-sm:`だけで切り替える。
- 採らなかった案: 入力が正しくないときに200を返す。422なら、テストと`curl`が保存されなかったことを状態のコードで分かる。

### 資産の定義の画面は、5つの価格の取得方法で登録し、編集し、削除する

口座の画面と同じ`handler.go`が、次のルートを足す。共通のレイアウトの見出しに`/assets`へのリンクを置く。

| ルート | 画面と動き |
|---|---|
| `GET /assets` | 資産の定義の一覧。表示用の名前、コード、資産の種類、価格の取得方法とその項目を、登録した順に並べる。行ごとに、編集のリンクと、削除を確かめる画面へのリンクを置く |
| `GET /assets/new` | 資産の定義を登録するフォーム。推定に使う資産の一覧は、推定でない資産の定義である |
| `POST /assets` | 資産の定義を登録する |
| `GET /assets/{id}/edit` | 資産の定義を編集するフォーム。今の値が入っている。推定に使う資産の一覧から、その資産自身を除く |
| `POST /assets/{id}` | 資産の定義を編集する。コードを変えても同じ行を更新するので、`id`は変わらない |
| `GET /assets/{id}/delete` | 資産の定義の削除を確かめる画面。表示用の名前とコードを出す。推定に使われている資産の定義と、保有記録のある資産の定義では、削除できない理由を出し、削除のフォームを置かない。推定に使われているときは、推定に使っている資産も出す。何も削除しない |
| `POST /assets/{id}/delete` | 資産の定義を削除する。推定に使われている資産の定義と、保有記録のある資産の定義は削除せず、409で一覧と、断った資産の定義の表示用の名前とコードと、削除できないすべての理由を返す |

選べる価格の取得方法は暗号資産取引所、価格の情報源、推定、固定、手動入力の5つである。Yahoo Financeでのシンボルはまだない。

`domain.go`の1つの純粋な関数`AssetInput.Definition`が入力を確かめ、正しくない欄をすべて返す。

| 欄 | 規則 |
|---|---|
| 表示用の名前 | `strings.TrimSpace`で前後の空白を除き、空でなく、200文字以内で、UTF-8として正しくNULの文字を含まない |
| コード | `strings.TrimSpace`で前後の空白を除き、英小文字（`a`から`z`）だけを大文字にする。そのうえで表示用の名前と同じ3つの規則を確かめる。重複は保存する形のコードで確かめる。現金のコードは価格の通貨と同じでなければならない |
| 資産の種類 | 6つの資産の種類のどれか |
| 価格の取得方法 | 暗号資産取引所、価格の情報源、推定、固定、手動入力のどれか。固定は現金にだけ使い、現金は固定だけを使う |
| 価格の通貨 | 価格の情報源、固定、手動入力で要る。`JPY`か`USD` |
| 価格の情報源 | 価格の情報源で要る。`yahoo_finance`（Yahoo Finance）か`mufg_fund_api`（投信情報API） |
| 推定に使う資産 | 推定で要る。資産の定義の`id`（正の整数） |
| 係数 | 推定で要る。前後の空白を除き、100文字以内で、符号と数字と小数点だけで書いた（指数のない）0より大きい数 |

現金の3つの規則（`PSW-PRICE-001.3`）は、次の欄のエラーにする。

| 規則 | 破ったときにエラーにする欄 |
|---|---|
| 1. 固定は資産の種類が現金の資産にだけ使う | 価格の取得方法 |
| 2. 資産の種類が現金の資産は価格の取得方法を固定にする | 価格の取得方法 |
| 3. 資産の種類が現金の資産のコードは価格の通貨と同じにする | コード |

- 規則1と規則2は、資産の種類と価格の取得方法がどちらも一覧にあるときだけ確かめる。一覧にない値は、その欄だけをエラーにする。
- 規則3は、価格の取得方法が価格の通貨を持ち、コードと価格の通貨がどちらも正しいときに確かめる。価格の取得方法が固定でなくても確かめるので、現金の手動入力でコードが価格の通貨と違えば、価格の取得方法とコードの両方の欄をエラーにする。比べるのは、大文字にしたあとのコードである。`jpy`と`JPY`は同じとみなす。
- 理由: 規則1と規則2は、どちらも価格の取得方法の欄にする。資産の種類はユーザーが先に決めるもので、価格の取得方法はそれに合わせて選ぶものだからである。
- 理由: 同じ規則を`asset_definitions_cash_fixed`と`asset_definitions_cash_code`の制約も守る。Goで先に確かめるので、正しくない欄を名指しして422を返せる。
- フォームの資産の種類と価格の取得方法の欄に、現金と固定の規則を添える。
- 価格の取得方法が使わない項目は、送られても保存しない（`NULL`にする）。
- 入力が正しくなければ、何も保存せずに422でフォームを返す。正しくない欄ごとに理由を日本語で出し、入力した値を残す。保存と削除ができたら、303で`/assets`に移る。
- 編集は登録と同じ`AssetInput.Definition`で確かめる。価格の取得方法を変えたら、新しい価格の取得方法が使わない項目を`NULL`にする。
- コードの重複は`asset_definitions_code_key`の一意の制約の違反で知り、コードの欄のエラーにする。編集では、一意の制約が更新する行そのものを除いて比べるので、自分のコードのままの編集は保存できる。
- 知らない`id`と、正の整数でない`id`は404を返す。正しくない欄があっても404を返す。
- 保有記録のある資産の定義と、推定に使われている資産の定義は削除できない（`PSW-ASSET-004`）。削除はそれぞれ外部キー`holding_records_asset_definition_id_fkey`と`asset_definitions_estimate_base_fkey`が断る。`store.go`がその違反を専用のエラー`ErrHasRecords`と`ErrIsBase`に変え、画面が理由を出す。資産の定義とその保有記録は残る。
- 資産の定義の編集は同じ行を更新し、`id`を変えない。コードを変えても、保有記録は同じ資産の定義に結びついたままである（`PSW-ASSET-004`）。
- 一覧の削除は削除を確かめる画面へのリンクである。口座の画面と同じく、削除のリンクは赤い枠と文字にし、編集のリンクから離す。
- 削除を確かめる画面は口座の画面と1つのテンプレート`delete_confirm.html`を使う。テンプレートは、画面の見出し、削除するものの項目、POSTの送り先、戻る一覧、削除できない理由とその原因の行を受け取るので、ほかの削除にも使える。知らない`id`は404を返す。
- 推定に使われている資産の定義では、確かめる画面の見出しを「資産の定義を削除できません」にし、削除できない理由と、推定に使っている資産（表示用の名前とコード）を出す。推定に使っている資産は、`store.go`が`estimate_base_id`で探す。削除のフォームは置かず、一覧に戻るリンクだけを置く。画面を開いたあとに推定が変わっても、POSTが409で断る。
- 保有記録のある資産の定義でも、確かめる画面の見出しを「資産の定義を削除できません」にし、削除できない理由を出す。保有記録は、`store.go`が`asset_definition_id`で探す。推定にも使われているときは、2つの理由を両方出す。削除の前にすることを、1度で読めるようにするためである。
- 削除できない理由は、確かめる画面でも409の一覧でも、1つの理由を1つの段落にする。2つの手順が1つの長い文に読めないようにするためである。409の一覧は、先頭の段落で断った行の名前を出す。一覧の行のどれについての理由かが分かるようにするためである。
- 理由: 削除のボタンを押してから断られると、確かめる画面の言葉と結果が食い違う。削除できない行では、確かめる画面で先に理由を出す。
- 理由: 英小文字だけを大文字にするのは、要件が「英小文字を大文字にして」と決めているからである。PostgreSQLの`upper()`はロケールによって英字でない文字も変えるので、`asset_definitions_code_normalized`がコードを断ることがある。その違反もコードの欄のエラー（422）にする。
- 理由: JavaScriptを使わないので、フォームは価格の通貨と価格の情報源の欄をいつも出し、どの価格の取得方法で使うかを添える。
- 一覧は資産の種類、価格の取得方法、価格の情報源、価格の通貨を、フォームと同じ用語集の言葉（例: `日本円（JPY）`）で出す。推定の資産には推定に使う資産の表示用の名前とコード、係数を出す。
- 理由: 一覧の表では、表示用の名前とコードの列が長い英単語の途中でも折り返し、価格の取得方法の項目は改行して重ねる。幅360 pxの画面でも横にスクロールしない。
- 幅640 px未満の画面では、口座の一覧と同じく、一覧の表の1行を積み重ねて出す。

### 推定の規則は、サービスが1つのトランザクションで確かめる

推定に使う資産と係数の欄の形は`AssetInput.Definition`が確かめる。ほかの行を読む規則（`PSW-PRICE-001.4`）は、`service.go`が保存と同じトランザクションの中で確かめる。

| 規則 | 破ったときにエラーにする欄 |
|---|---|
| 1. 係数は0より大きい | 係数 |
| 2. 推定に使う資産は、その資産自身でも、推定の資産でもない。知らない`id`も断る | 推定に使う資産 |
| 3. ほかの資産の推定に使われている資産は、推定に変えられない | 価格の取得方法 |

- 編集では、編集する行を`FOR UPDATE`で、推定に使う資産の行を`FOR SHARE`でロックしてから確かめる。確かめたあとは、ほかのトランザクションがその行を変えられない。
- 確かめたあとでもPostgreSQLの制約（クラス23）が書き込みを断ったときと、同時に動くトランザクションのデッドロック（`40P01`）か直列化の失敗（`40001`）で止められたときは、500ではなく422でフォームを返し、フォーム全体のメッセージを出す。原因のPostgreSQLのエラーは`slog`でログに残す。
- `Store.InTx`が`fn`に渡すストアで`InTx`をもう一度呼ぶとエラーになる。外のトランザクションと別に書き込みが確定することはない。
- 係数を最後に更新した日（`estimate_coefficient_changed_on`）は、日本時間（UTC+9の固定のタイムゾーン）の今日の日付である。

| 操作 | 係数を最後に更新した日 |
|---|---|
| 推定で登録する | 今日にする |
| 編集で係数の値を変える | 今日にする。`1.5`と`1.50`は同じ値なので変えない |
| 編集で価格の取得方法を推定に変える | 今日にする |
| ほかの編集（名前、コード、推定に使う資産） | 変えない |
| 推定でない価格の取得方法に変える | `NULL`にする |

- 理由: 日本には夏時間がないので、固定のタイムゾーンで足りる。コンテナにタイムゾーンのデータベースが要らない。
- 理由: 係数は`shopspring/decimal`の`decimal.Decimal`で持つ。`database.Open`が接続ごとに`jackc/pgx-shopspring-decimal`の型を登録するので、`NUMERIC`を浮動小数点を通さずに読み書きする。
- テストは`testing/synctest`の時計で日を進め、日付が変わるかを確かめる。

ほかのサイトからの書き込みは、口座と資産の定義の画面に届く前に`web`が断る（`PSW-SECURITY-005`）。仕組みは[ソースコード全体構成](../../architecture/overview.md)の「プロセスの動き」に書く。

### 手動入力の画面は、口座ごとにある日の保有数量を出す

口座の画面と同じ`handler.go`が、次のルートを足す。共通のレイアウトの見出しに`/holdings`へのリンクを置く。保有記録の1件ずつの一覧、編集、削除は、まだない。

| ルート | 画面と動き |
|---|---|
| `GET /holdings` | 手動入力の画面。使っている口座のうち、更新方法が手動入力の口座を、登録した順に並べる。口座ごとに、その口座の保有数量の画面へのリンクを置く |
| `GET /accounts/{id}/holdings` | 1つの口座の保有数量の画面。画面の日付の保有数量を、資産ごとに資産の定義を登録した順に並べる。表示用の名前、コードと、保有数量の入った数量の欄を出す。その下に、資産を1つ足す欄を置く |
| `POST /accounts/{id}/holdings` | 変えた数量と足した資産の保有記録を、手動入力で1つのトランザクションで保存し、303でその日付の保有数量の画面（`?date=YYYY-MM-DD`）へ移る。正しくない入力は保存せず、422で画面を返す |

- ある日の保有数量は、口座と資産ごとに、その日以前で最も新しい`held_on`の保有記録の数量である（`PSW-ASSET-007`）。`store.go`が`DISTINCT ON (asset_definition_id)`と`ORDER BY asset_definition_id, held_on DESC`で1つの問い合わせにする。その日以前に保有記録のない資産は、一覧に出さない。
- 数量0の保有記録の日付以降、その資産は数量0で一覧に出る（`PSW-ASSET-008`）。
- 数量は`shopspring/decimal`の`decimal.Decimal`で読み、浮動小数点を使わない。`internal/core/database`が接続ごとに`jackc/pgx-shopspring-decimal`の型を登録する。画面は`Decimal.String`で出すので、小数点以下20桁の数量もすべての桁を出す。末尾の0は出さない。
- 画面の日付は、クエリの`date`（`YYYY-MM-DD`）で決める。`date`がないか空のときは、日本時間（`Asia/Tokyo`）の今日である（`PSW-ASSET-013`）。日付の欄は`GET`のフォームで、過去の日付を選べる。
- 日付でない文字と未来の日付は、422で画面を返し、日付の欄の理由を日本語で出し、入力した値を残す（`PSW-ASSET-015`）。表は出さない。PostgreSQLには0年がないので、`time.Parse`が読める`0000-01-01`も日付でない文字として扱う。
- 知らない`id`、正の整数でない`id`、使っていない口座、更新方法が自動取得の口座は404を返す（`PSW-ASSET-002`）。日付が正しくなくても404を返す。使っていない口座の保有記録は消さない。
- 理由: 日本は夏時間がないので、今日は`time.FixedZone`の+9時間で決める。`tzdata`がなくても動き、`testing/synctest`の時計で14:59 UTCと15:00 UTCの境を確かめられる。
- 理由: 表の資産の列と保有数量の列は、長い英単語と長い数字の途中でも折り返す。幅360 pxの画面でも横にスクロールしない。列が2つだけなので、口座の一覧のように行を積み重ねない。
- 画面はJavaScriptもhtmxも使わず、普通のフォームだけで動く。

保有記録を入力するフォームは、1つの口座の保有数量をまとめて保存する（`PSW-ASSET-014`）。表の資産ごとの数量の欄（`quantity-<資産の定義のid>`）と、資産を足す欄を1つのフォームに置き、1つのボタンで保存する。数量の欄の初期値は、画面の日付の保有数量である。資産を足す欄は、資産（すべての資産の定義の一覧）と数量の欄を持つ。1度に足せる資産は1つである。画面の日付を隠した欄`date`で送る（`PSW-ASSET-013`）。保存のボタンに、その日付を「2026-01-31の数量として保存する」の形で出す。日付の欄を変えただけでは保存の日付は変わらないので、ボタンで保存の日付を確かめられるようにする。資産の定義が1つもないときは、フォームの代わりに資産の定義を登録する画面へのリンクを出す。

- `domain.go`の純粋な関数`HoldingsInput.Records`が入力を確かめ、保存する保有記録を決める（`PSW-ASSET-015`）。表の資産の数量が画面の日付の保有数量と数として違うとき、その数量を変えたとみなす。`1.50`と`1.5`は同じである。変えた数量ごとに1つの保有記録を保存し、変えていない数量の保有記録は保存しない。
- 表の資産の数量が空なら、誤りにする。資産を足す欄は、資産と数量がどちらも空なら何も足さない。足す資産が表にあれば、資産の欄の誤りにする。足す資産は、すべての資産の定義のどれかである。日付は日本時間の今日より後でない。数量は0以上の10進数で、符号のない形か`+`と`-`の付いた形の数字と小数点だけを受け付ける。指数の形（`1e5`）と桁の区切り（`1,000`）は数でない。
- 数量は100文字までにする。PostgreSQLの`NUMERIC`は小数点以下16383桁までなので、制限がなければ、それより長い数量はPostgreSQLが断り、500になる。100文字なら、`NUMERIC`の範囲に十分収まる。
- 正しくない入力は422で画面を返す。保存していないことを画面の上に出し、正しくない欄ごとに理由を日本語で出し、入力した資産、日付、すべての数量を残す。表の資産の数量の誤りは、その資産の行の数量の欄に出す。何も保存しない。日付が正しくないときは、日付の欄に理由を出し、表は出さない。資産の値は前後の空白を除いてから、一覧の資産と比べる。
- `GET`の日付が正しくないときは、保存していないことを出さず、保存のフォームも出さない。その日付では保存できないからである。
- 保存は1つのトランザクション（`sql.Tx`）で行う。1つの欄が正しくないか、1つの保有記録を保存できなければ、どの保有記録も保存しない。何も変えずに保存すると、何も書かずに303で移る。表の資産と保有数量は、トランザクションの中で画面の日付について読み直す。口座を`FOR SHARE`で読み、保存が終わるまで、ほかの要求がその口座を使っていない状態にすることと、自動取得に変えることを待たせる。知らない口座、使っていない口座、更新方法が自動取得の口座は404を返す。欄が正しくなくても404を返す。
- 保有記録は記録方法`manual`と、保存した時刻`now()`で保存する（`PSW-ASSET-005`）。
- 同じ口座、資産、日付に手動入力の保有記録があれば、その数量と保存した時刻を置き換える（`PSW-ASSET-006`）。別の日付の保有記録は消さない。
- 同じ口座、資産、日付に自動取得かインポートの保有記録があれば、置き換えない（`PSW-ASSET-016`）。`DO UPDATE`の`WHERE holding_records.record_method = 'manual'`が行を返さないので、`store.go`が専用のエラー`errNotManual`を返し、その資産の数量の欄に理由を出す。
- 資産の定義を読んだあとにほかの要求がそれを削除すると、外部キー`holding_records_asset_definition_id_fkey`が保存を断る。画面は資産の欄に理由を出す。ほかの制約の違反と値の範囲の誤り（PostgreSQLのクラス22と23）も、500ではなく数量の欄の422にする。デッドロックと直列化の失敗は一時的なので、数量の欄ではなく画面の上に、もう一度保存するように出す。
- 理由: 置き換えるかどうかを`ON CONFLICT`の`WHERE`で決めると、読んでから書くまでの間にほかの要求が保有記録を変えても、1つの文で正しく決まる。

### テストのPostgreSQLにはマイグレーションを適用する

`databasetest.StartMigrated`は、PostgreSQLを立て、コミットしたマイグレーションのファイルを名前の順に適用する。

- 理由: データベースのテストは本物のマイグレーションで作ったスキーマを使う。
