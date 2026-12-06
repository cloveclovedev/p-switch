# 価格の設計

Status: Draft

資産と通貨の価格を保存するテーブルと、価格を出す画面と、価格を使う規則を決める。今は価格のテーブル`prices`とその制約と、資産ごとの価格の一覧を出し、価格を手動入力する画面と、価格を保存する規則と、ある日の円での価格の規則を書く。`worker`のジョブ`estimate-prices`が、推定した価格を毎日保存する。

## 要件

- [価格](../../requirements/price/index.md)
  - `PSW-PRICE-002` 価格の内容
  - `PSW-PRICE-003` 日ごとに1つの価格
  - `PSW-PRICE-006` ある日の円での価格
  - `PSW-PRICE-010` 価格の手動入力（価格の一覧の画面と、入力の部分。編集と削除はまだない）
  - `PSW-PRICE-011` 推定した価格

## 全体像

テーブルは[ソースコード全体構成](../../architecture/overview.md)の`internal/core/database/schema`にあたる。画面は`internal/price`にあたる。スキーマを1か所に置く理由とマイグレーションの作り方は、[口座と資産の定義の設計](../asset/index.md)の「スキーマはSQLで書き、マイグレーションはAtlasで作る」に書く。

![資産の定義と価格のテーブル](price-tables.svg)

図の元ファイル: [price-tables.puml](price-tables.puml)

赤い箱がこの変更で加えたテーブル`prices`である。白い箱は今あるテーブル`asset_definitions`で、価格に関わる列だけを出す。

## 決めたこと

### 価格の規則は、PostgreSQLの制約で守る

1行は、1つの対象の1つの日付の価格である（`PSW-PRICE-002`）。対象は資産の定義か、通貨である。通貨の価格は為替であり、同じテーブルに持つ。

| 列 | 型 | 制約 |
|---|---|---|
| `id` | `bigint` | `GENERATED ALWAYS AS IDENTITY`、主キー |
| `asset_definition_id` | `bigint`、`NULL`可 | 対象の資産の定義。`asset_definitions`の`id`（`prices_asset_definition_id_fkey`） |
| `target_currency` | `text`、`NULL`可 | 対象の通貨。`JPY`か`USD`（`prices_target_currency_check`） |
| `priced_on` | `date` | その価格の日。情報源が示す日付 |
| `value` | `numeric` | 0より大きい（`prices_value_positive`）、`NaN`と`Infinity`でない（`prices_value_finite`） |
| `currency` | `text` | 値の通貨。`JPY`か`USD`（`prices_currency_check`）。通貨の価格では`JPY`（`prices_rate_in_yen`） |
| `record_method` | `text` | `automatic`（自動取得）、`manual`（手動入力）、`import`（インポート）のどれか（`prices_record_method_check`） |
| `source` | `text`、`NULL`可 | 自動取得の情報源の名前。空でない（`prices_source_not_empty`）、前後に空白がない（`prices_source_trimmed`） |
| `estimate_base_id` | `bigint`、`NULL`可 | 推定に使った資産。`asset_definitions`の`id`（`prices_estimate_base_id_fkey`） |
| `estimate_coefficient` | `numeric`、`NULL`可 | 推定に使った係数。0より大きい（`prices_estimate_coefficient_positive`）、`NaN`と`Infinity`でない（`prices_estimate_coefficient_finite`） |
| `recorded_at` | `timestamptz` | p-switchが保存した時刻 |

行をまたがない規則は、次の`CHECK`で守る。

| 制約 | 規則 |
|---|---|
| `prices_target_items` | `asset_definition_id`と`target_currency`のちょうど1つに値がある |
| `prices_target_currency_other` | 通貨の価格では、`target_currency`と`currency`が違う |
| `prices_source_items` | 情報源を持つのは、記録方法が`automatic`の価格だけである |
| `prices_estimate_items` | `estimate_base_id`と`estimate_coefficient`は、両方に値があるか、両方が`NULL`である |
| `prices_estimate_target` | 推定に使った資産を持つのは、記録方法が`automatic`か`import`の資産の価格だけである。推定に使った資産は、対象の資産と違う |

`(asset_definition_id, priced_on)`と`(target_currency, priced_on)`は、それぞれ一意である（`prices_asset_definition_id_priced_on_key`、`prices_target_currency_priced_on_key`）。

- 理由: `PSW-PRICE-003`が、1つの対象に1つの日付の価格を1つだけ認める。一意の制約なら、同時に保存した2つの価格も断る。一意の制約は`NULL`を互いに違う値として扱うので、資産の価格と通貨の価格は、もう一方の制約にかからない。
- 理由: 対象を2つの列に分けると、資産の定義への外部キーを置ける。1つの`text`の列に資産のコードと通貨を混ぜると、外部キーを置けず、コードを変えると価格が資産から離れる。
- 理由: 値は[技術要素](../../requirements/technology.md)のとおり`NUMERIC`にし、桁数を決めない。小数点以下20桁の値もそのまま読み戻せる（`PSW-PRICE-002`）。係数も同じである。
- 理由: 保有記録の数量と同じく、`NaN`は`Infinity`より大きく並ぶので、`value < 'Infinity'`の1つの`CHECK`で両方を断る。`-Infinity`は0より大きいという制約が断る。
- 理由: 日付は[技術要素](../../requirements/technology.md)のとおり時刻ではなく`DATE`で持ち、保存した時刻は`TIMESTAMPTZ`で持つ。
- 理由: 推定した価格は、推定に使った資産と係数を持つ価格である（`PSW-PRICE-002`）。片方だけの価格は、推定した価格かどうかが決まらないので断る。
- 理由: 推定した価格は、`worker`が自動取得として保存するか（`PSW-PRICE-011`）、インポートで保存する（`PSW-IMPORT-012`）。手動入力の価格と通貨の価格は推定しない。推定に使う資産に資産自身を選ばないこと（`PSW-PRICE-001.4`）も、保存した価格で守る。
- 理由: 為替は円以外の通貨ごとに、円で持つ（`PSW-PRICE-005.3`）。通貨の価格の通貨を`JPY`に限ると、1つの日付に「米ドルの円での価格」と「円の米ドルでの価格」が並ばず、読むコードが2つの行から選ばずに済む。
- 理由: 情報源の名前は、コードが決まった名前と比べる。口座の名前と同じ空白の一覧で、前後の空白を断る。
- 理由: 係数も値と同じく、`estimate_coefficient < 'Infinity'`で`NaN`と`Infinity`を断る。
- 理由: 2つの外部キーは既定の`ON DELETE NO ACTION`なので、価格の対象か、推定に使った資産である資産の定義の削除を断る。`CASCADE`にすると、資産の定義を削除したときに過去の価格まで消えてしまう。
- 資産の定義の削除: 価格のある資産の定義と、過去の推定した価格で推定に使った資産の定義は、保有記録がなくても削除できない。`PSW-ASSET-004`は、保有記録のない資産の定義を削除できるとしており、この規則と合わない。`internal/asset`の削除の画面は、2つの外部キーの違反を1つのエラー`ErrHasPrices`に変え、削除できない理由を出す（[口座と資産の定義の設計](../asset/index.md)）。要件の文をどう変えるかはMaintainerが決める。
- インポートした推定した価格: `PSW-IMPORT-012`は、過去のデータに係数がないので、推定に使った資産だけを持つ推定した価格を保存する。`prices_estimate_items`は推定に使った資産だけの行を断るので、この規則と合わない。インポートを作る前に、制約と要件のどちらを変えるかをMaintainerが決める。
- 価格の通貨が資産の定義の価格の通貨と同じであること（資産の定義に価格の通貨がなければ円）は、テーブルでは確かめない。価格を保存するコードが、資産の定義から通貨を決めて守る。`CHECK`はほかの行を読めない。
- 理由: 推定した価格は、推定に使った資産と係数を自分の行に写して持つ。あとで資産の定義の推定に使う資産や係数を変えても、保存した価格の内容は変わらない。
- 通貨は、資産の定義の価格の通貨と同じく`JPY`と`USD`だけを認める。通貨を足すときは、`prices_target_currency_check`、`prices_currency_check`、`asset_definitions_price_currency_check`の3つの`CHECK`を同じマイグレーションで変える。
- 同じ日付の2回目の保存で前の価格を置き換えることと、手動入力の価格を自動取得で置き換えないこと（`PSW-PRICE-003`）は、「価格の保存は1つの関数で行い、手動入力の価格を自動取得で置き換えない」に書く。
- `estimate_base_id`から始まる索引は置かない。資産の定義を削除するときは表全体を読む。1人で使い、行は1日に資産と通貨の数だけ増えるので、10年でも数十万行ほどである。
- 採らなかった案: `record_method`をPostgreSQLの`ENUM`にする。口座の`update_method`と同じ理由で`CHECK`にする。
- 採らなかった案: 為替を別のテーブルに持つ。`PSW-PRICE-002`が為替を通貨の価格として同じ形で持つと決めている。

### 資産ごとの価格の一覧を画面に出す

`internal/price`の`handler.go`が、次のルートを足す。共通のレイアウトは、`GET /prices`へのリンクを`価格`として置く。価格の入力は「価格を手動入力する」に書く。あとで価格の編集と削除をこの画面に足す（`PSW-PRICE-010`）。

| ルート | 画面と動き |
|---|---|
| `GET /prices` | 価格の取得方法が固定でない資産の定義を、登録した順に並べる。表示用の名前、コード、価格の取得方法と、その資産の価格の一覧へのリンクを出す |
| `GET /assets/{id}/prices` | その資産のすべての価格を、新しい日付から並べる。日付、値、通貨、記録方法、情報源、推定した価格の推定に使った資産（表示用の名前とコード）と係数、保存した時刻（日本時間、分まで）を出す |

- 値と係数は、`Decimal.String`ですべての桁を出す。小数点以下20桁の値も丸めない（`PSW-PRICE-002`）。
- 価格のない資産では、まだ価格がないことを出す。
- 知らない`id`、正の整数でない`id`、価格の取得方法が固定の資産の`id`は404を返す。
- 為替は出さない。画面が出すのは資産の価格だけである。
- `store.go`は、`asset_definitions`と`prices`を自分のSQLで読む。`internal/asset`をimportしない。
- 理由: 価格の取得方法が固定の資産の価格は、いつも1である（`PSW-PRICE-006`）。価格を保存しないので、一覧にも出さない。
- 理由: 機能のパッケージは、互いを知らない（[ソースコード全体構成](../../architecture/overview.md)）。価格の取得方法と記録方法の画面の言葉は、`internal/asset`と同じ用語集の言葉を`domain.go`に持つ。
- 理由: 幅640 px未満の画面では、保有記録の一覧と同じく1行を積み重ねて出す。値と推定に使った資産は画面の幅いっぱいに出し、長い数字の途中でも折り返す。幅360 pxの画面でも横にスクロールしない。
- 採らなかった案: `GET /assets/{id}/prices`を資産の定義の画面と同じ`internal/asset`に置く。価格の入力、編集、削除と推定のジョブが価格の規則を持つので、価格を読む画面も`internal/price`に置く。

### 価格を手動入力する

`internal/price`の`handler.go`が、`GET /assets/{id}/prices`の画面に価格を入力するフォームを足し、次のルートを足す（`PSW-PRICE-010`）。

| ルート | 画面と動き |
|---|---|
| `GET /assets/{id}/prices` | 価格の一覧の上に、日付と値のフォームを出す。日付の既定は日本時間の今日で、選べる最後の日も今日である。値の通貨を出す |
| `POST /assets/{id}/prices` | 記録方法を`manual`、保存した時刻を今にして価格を保存し、303で`GET /assets/{id}/prices`に移る |

- 通貨は、資産の定義の価格の通貨である。価格の通貨がない資産の定義（価格の取得方法が暗号資産取引所か推定）では`JPY`にする。
- 誤った項目があれば、422を返し、誤った項目ごとに日本語で理由を出し、入力した値を残し、何も保存しない。誤りは次のとおりである。

| 項目 | 誤り |
|---|---|
| 日付 | 空、`2026-01-31`の形の日付でない、日本時間の今日より後 |
| 値 | 空、符号と数字と小数点だけの十進数でない（`1e3`、`1,000`、`.5`、全角の数字）、0以下、100文字より長い |

- 確かめる順は、資産（404）、本文（400）、欄（422）である。[口座と資産の定義の設計](../asset/index.md)の保有記録の手動入力と同じ順にする。知らない`id`と、価格の取得方法が固定の資産の`id`は、本文が読めなくても、誤った項目があっても404を返す。読めない本文は400を返す。
- 保存は1つのトランザクションで行う。資産の定義を`FOR SHARE`で読んでロックし、価格の取得方法と通貨が保存の終わりまで変わらないようにする。
- 理由: 値の検査は、保有記録の数量の手動入力（[口座と資産の定義の設計](../asset/index.md)）と同じ規則と文言にする。違いは、価格が0より大きいこと（`PSW-PRICE-002`）である。100文字の上限は、値を`NUMERIC`の範囲より十分に小さく保つ。
- 理由: 日付の今日は、保有記録と同じく日本時間で決める。UTCの15:00に日付が変わる。
- 理由: 日付は空を誤りにする。フォームはいつも今日を既定に入れて送るので、空の日付は利用者が消したときだけである。

### 価格の保存は1つの関数で行い、手動入力の価格を自動取得で置き換えない

`store.go`の`Save`が、すべての記録方法の価格を保存する。`INSERT ... ON CONFLICT (asset_definition_id, priced_on) DO UPDATE`で、同じ資産と日付の価格があれば、値、通貨、記録方法、情報源、推定に使った資産と係数、保存した時刻をすべて置き換える（`PSW-PRICE-003`）。

| 今の価格 | `automatic`の保存 | `manual`の保存 |
|---|---|---|
| なし | 保存する | 保存する |
| `automatic`か`import` | 置き換える | 置き換える |
| `manual` | 何も変えない | 置き換える |

- 例外は1つだけである。`DO UPDATE`の`WHERE excluded.record_method <> 'automatic' OR prices.record_method <> 'manual'`が、`automatic`の保存で`manual`の価格を残す（`PSW-PRICE-010`）。
- 理由: 規則を1つのSQL文に置くと、同時に動いた手動入力と自動取得も、一意の制約と行のロックで正しく並ぶ。読んでから書く2つの文では、間に入った保存を見落とす。
- `import`の保存は、今は`manual`と同じく前の価格を置き換える。インポートを作るときに、インポートが手動入力の価格を置き換えるかを決める。
- `Save`は、価格を書いたかどうかを返す。書かないのは、`automatic`の保存が`manual`の価格を残したときだけである。ジョブは、手動入力の価格が残した数を数えたり、ログに残したりできる。
- `automatic`の保存を呼ぶのは、推定のジョブ（下の「推定した価格は、ジョブ`estimate-prices`が1日1回保存する」）と、あとで作る自動取得のジョブである。
- 画面は、1つのリクエストで日本時間の今日を1回だけ決め、日付の検査とフォームの最後の日に同じ日を使う。日付が変わる時刻のリクエストでも、断った日付をフォームが選ばせない。

### ある日の円での価格は、サービスのメソッドが出す

`internal/price`の`Service.PriceInYen`が、資産の定義と日付から、その日の円での価格と、円での価格があるかどうかを返す（`PSW-PRICE-006`）。推定のジョブと係数の画面が呼び、あとで評価額も呼ぶ。今は画面に出さない。

| 資産の価格 | 為替 | 円での価格 |
|---|---|---|
| その日以前で最も新しい`JPY`の価格 | 使わない | その価格 |
| その日以前で最も新しい`JPY`以外の価格 | その日以前で最も新しい、その通貨の為替 | 価格と為替の積 |
| 価格の取得方法が固定の資産の価格1（価格の通貨で） | 価格の通貨が`JPY`以外なら、上と同じ為替 | 1か、為替そのもの |
| その日以前に価格がない | なし | なし |
| `JPY`以外の価格で、その日以前に為替がない | なし | なし |

- 資産の価格は、`prices`の`asset_definition_id`がその資産で、`priced_on`がその日以前の行のうち、最も新しい日付の行である。為替は、`target_currency`が価格の通貨で、`priced_on`がその日以前の行のうち、最も新しい日付の行である。為替の`currency`はいつも`JPY`である（`prices_rate_in_yen`）。
- 価格と為替は、それぞれの最も新しい行を使う。2つの日付は違ってよい。休みの日には、前の営業日の価格と為替を使う。
- 価格がないことと為替がないことは、エラーではない。呼ぶ側が、円での価格がないことを扱う。知らない`id`は`ErrNotFound`を返す。
- 積は`Decimal.Mul`で求め、丸めない。小数点以下の桁の多い2つの値の積も、すべての桁を持つ。
- 理由: 規則は、価格と為替を受け取る`domain.go`の純粋な関数`InYen`と、固定の資産の価格を決める`assetOn.Price`に置く。データベースなしでテストでき、`store.go`は最も新しい行を読むだけになる。
- 理由: 価格の取得方法が固定の資産は価格を保存しない（`PSW-PRICE-006`）。`store.go`は資産の定義と最も新しい価格を1つのSQLで読み、固定の資産では価格の行がなくても資産の定義の価格の通貨を返す。
- 理由: 最も新しい行は、保有記録と同じく`priced_on <= 日付`を`priced_on`の降順で並べて読む。`(asset_definition_id, priced_on)`と`(target_currency, priced_on)`の一意の制約の索引を使える。

### 推定した価格は、ジョブ`estimate-prices`が1日1回保存する

`cmd/p-switch`の`worker`のジョブ`estimate-prices`が、`internal/price`の`Service.SaveEstimates`を呼ぶ（`PSW-PRICE-011`）。時刻は設定の`[worker.jobs.estimate-prices]`の`times`で、今は`06:30`（日本時間）である。`daily-healthcheck`（`07:00`）より前なので、その日のpingが実行の結果を含む。

1回の実行は、日本時間の今日を1回だけ決め、価格の取得方法が推定の資産の定義ごとに、次のとおり保存する。

| 項目 | 値 |
|---|---|
| 日付 | 日本時間の今日 |
| 値 | 推定に使う資産の、今日の円での価格（上の「ある日の円での価格は、サービスのメソッドが出す」）と、係数の積 |
| 通貨 | `JPY` |
| 記録方法 | `automatic` |
| 情報源 | なし |
| 推定に使った資産と係数 | 実行のときの資産の定義の、推定に使う資産と係数 |

- 推定に使う資産に今日の円での価格がなければ、その資産の価格は保存しない。ログ（`no estimated price: the base asset has no price in yen`）に資産の定義と日付を残し、ほかの資産を続ける。実行は成功である。
- 保存は上の`Save`で行う。今日の手動入力の価格は残り、2回目の実行は1回目の`automatic`の価格を置き換えて、行を増やさない。ジョブは2回動いても安全である。
- 1回の実行は、すべての価格を1つのトランザクションで、ジョブの`context`で保存する。資産の定義は`FOR SHARE`で読み、実行の間の変更を待たせる。終了の合図で`context`が終わると、コミットせず、`context`のエラーを返す。半端な価格は残らない。
- 過去の日の価格は保存しない。止まっていた間の日を埋めない。
- 積は`Decimal.Mul`で求め、丸めない。
- 理由: 規則は、資産の定義を受け取る`domain.go`の`estimate.Price`と、円での価格を出す`PriceInYen`と同じ関数に置く。ジョブの一覧は`cmd/p-switch`が持つ（[workerの共通の動作の設計](../worker/index.md)）。データベースを使うジョブなので、`daily-healthcheck`と同じく`runWorker`が一覧に足す。
- 理由: テストは`testing/synctest`のフェイクの時計で、15:00 UTCの前後で日付が変わることを確かめる。為替はテストがSQLで入れる。為替の自動取得はまだない。
