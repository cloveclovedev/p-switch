# ソースコード全体構成

p-switchのコードの全体構成である。機能ごとの設計文書の全体構成は、このページを指す。

このページには[技術要素](../requirements/technology.md)の「コードの構成の方針」で決まっている層と依存の向き、今あるパッケージを書く。まだないパッケージは作るときに追記する。

## 層と依存の向き

![層と依存の向き](overview.svg)

図の元ファイル: [overview.puml](overview.puml)

- 依存は、図の矢印の向きにだけ持つ。`internal/core/`と`internal/platform/`は、機能のパッケージを知らない
- バイナリは`cmd/p-switch`の1つで、プロセスをサブコマンドで選ぶ。サブコマンドは`web`と`worker`と`migrate`と`export`と`import`である
- `web`と`worker`は、同じイメージから起動する別のプロセスである。PostgreSQLを通してだけやりとりし、互いを直接呼ばない
- 機能のパッケージは、外部のサービス（暗号資産取引所、価格の情報源）を、自分の中に定義したインターフェースを通して呼ぶ。`internal/platform/`のパッケージがそれを実装し、`cmd/`でつなぐ
- 提供元の型は`internal/platform/`の中で止め、`domain.go`には持ち込まない

## パッケージ

| パッケージ | 役割 | 設計 |
|---|---|---|
| `cmd/p-switch` | サブコマンドで選んだプロセスの起動。`migrate`はAtlasを子のプロセスとして動かしてから、`p_switch_app`のパスワードを設定する。`export`はダンプを1回書く。`import`は、過去のプロダクトのダンプを`internal/platform/pastproduct`で読み、`internal/importer`で保存して週ごとの合計を比べ、報告を標準出力に書く。`worker`のジョブ`dump-database`は、毎日同じダンプを書く。`main.go`で依存を組み立て、引数で渡す。終了シグナルを受け取り、`context`で止める | なし |
| `internal/<機能>/` | 1つの機能。下のファイルに分ける | なし |
| `internal/asset` | 口座と資産の定義の画面。口座の一覧、登録、編集、使っていない状態にすること、使っている状態に戻すこと、削除と、資産の定義の一覧、登録、編集、削除のルートを自分でmuxに足す。表示用の名前の前後の空白を除き、空の名前、ほかの口座と同じ名前、一覧にない更新方法を断る。保有記録のある口座の削除を、理由を出して断る。資産の定義では、コードを大文字にし、ほかの定義と同じコード、一覧にない資産の種類、価格の取得方法に要る項目の欠けと、1以上の整数でない価格の単位数と、固定で1でない価格の単位数を断る。価格の取得方法が推定の資産では、0以下の係数と、その資産自身、推定の資産、知らない資産を推定に使うことを断る。ほかの資産の推定に使われている資産の定義を、推定に変えることと削除することを断る。保有記録か価格のある資産の定義と、保存済みの推定した価格が計算に使った資産として記録している資産の定義の削除を、理由を出して断る。手動入力の画面で、使っている手動入力の口座の一覧と、口座ごとにある日の保有数量を出し、変えた数量と足した資産の保有記録を1つのトランザクションでまとめて保存する。数でない数量、負の数量、未来の日付、知らない資産を断り、1つでも正しくない欄があれば何も保存しない。自動取得とインポートの保有記録を置き換えない。口座の保有記録の一覧を出し、手動入力の保有記録の数量を編集し、削除する。編集では、数でない数量と負の数量を断り、何も変えない。自動取得とインポートの保有記録の編集と削除は、何も変えずに409で断る。ある日のすべての口座と資産の保有数量を、数量0の行と使っていない口座の行も含めて、保有記録の日付とともに1つの問い合わせで読む。期間の毎日の同じ一覧を、期間の日数によらず1つの問い合わせで読む（`Service.HoldingsBetween`）。最も古い保有記録の日付を1つの問い合わせで読む（`Service.OldestHeldOn`）。保有記録のある口座ごとに、最も新しい保有記録の日付と使っているかを1つの問い合わせで読む（`Service.NewestRecords`） | [口座と資産の定義](../designs/asset/index.md) |
| `internal/monitor` | 実行の記録の画面。`GET /job-runs`のルートを自分でmuxに足す。`job_runs`から、ジョブごとに`started_at`が最も新しい実行を、ジョブの名前の順に出す。時刻は日本時間に直し、結果を`成功`か`失敗`で、失敗の理由をエスケープして出す。行がなければ、まだ実行の記録がないことを出す。設定を読まないので、実行のないジョブは出ない | [workerの共通の動作](../designs/worker/index.md) |
| `internal/price` | 価格の画面。`GET /prices`、`GET /assets/{id}/prices`、`POST /assets/{id}/prices`、`GET /prices/{id}/edit`、`POST /prices/{id}`、`GET /prices/{id}/delete`、`POST /prices/{id}/delete`、`GET /prices/{id}/coefficient`、`POST /prices/{id}/coefficient`のルートを自分でmuxに足す。価格の取得方法が固定でない資産の定義を登録した順に出し、資産ごとのすべての価格を新しい日付から出す。値と係数はすべての桁を出し、保存した時刻は日本時間に直す。知らない資産、正の整数でない`id`、価格の取得方法が固定の資産は404を返す。資産の価格の画面で、価格を手動入力して資産の定義の通貨で保存する。日付でない日付、未来の日付、数でない値、0以下の値を断り、何も保存しない。同じ日付の価格を置き換えるが、自動取得の保存では手動入力の価格を置き換えない。手動入力の価格だけ、値を編集し、確かめる画面を挟んで削除する。自動取得とインポートの価格は409を返して何も変えず、知らない価格、為替、価格の取得方法が固定の資産の価格は404を返す。価格の取得方法が推定の資産に価格を手動入力すると、係数の画面に移る。係数の画面は、手動入力の価格から新しい係数を出し、送られた係数と日本時間の今日を資産の定義に保存する。0以下の係数と数でない係数を断り、何も変えない。係数の画面は、価格の取得方法が推定の資産の手動入力の価格でなければ404を返す。ある日の円での価格を、1つの資産の定義（`Service.PriceInYen`）か、すべての資産の定義（`Service.PricesInYen`、資産の数によらず2つのSQL、使った価格の日付と推定した価格かを含む）について返す。期間の毎日のすべての資産の定義の円での価格（`Service.PricesInYenBetween`、日数と資産の数によらず2つのSQL、日ごとに`PricesInYen`と同じ値）も返す。価格の取得方法が推定の資産の定義ごとに、係数を最後に更新した日（`Service.Coefficients`、資産の数によらず1つのSQL）も返す。どれも引数の時刻を日本時間の日に直してから読む。`asset_definitions`を自分のSQLで読み、その`estimate_coefficient`と`estimate_coefficient_changed_on`だけを書く。`prices`を自分のSQLで読み書きし、`internal/asset`を知らない | [価格](../designs/price/index.md) |
| `internal/valuation` | 評価額。`service.go`の`On`が、日本時間の日に直した日付で、`internal/asset`の`Service.HoldingsOn`と`internal/price`の`Service.PricesInYen`を呼ぶ。`domain.go`が、数量0の組を除き、保有数量に円での価格を丸めずに掛け、評価額の合計を出す。円での価格のない組は、合計に入れず、合計に入らない資産として返す。使っていない口座の組も数える。その日以前に保有記録があるかも返す。`Today`は、今の時刻と、前日と1か月前（前の月の同じ日。ない日は末日）で`On`を呼び、今日の評価額と2つの差を返す。前の日以前に保有記録がない差は、出せないとする。`Today`は今日の配分も返す。`domain.go`の`allocate`が、資産、口座、資産の種類ごとに評価額を丸めずに足し、合計に対する割合を出して、評価額の大きい順に並べる。`Trend`は、今日で終わる1か月、1年、全期間の毎日の評価額の合計と、資産の種類ごとの内訳を返す。全期間は最も古い保有記録の日付から始まり、どの期間もその日より前から始まらない。週や月にまとめず、毎日1件を返す。`TrendUntil`は、渡した日で終わる同じ期間を返す。毎日の評価額は、`internal/asset`の`Service.HoldingsBetween`と`internal/price`の`Service.PricesInYenBetween`の結果に`valueOn`を当てて出すので、問い合わせは期間の長さによらず4つである。`store.go`と`handler.go`を持たず、ダッシュボードが`Today`と`TrendUntil`を呼ぶ | [評価額](../designs/valuation/index.md) |
| `internal/backup` | ダンプ。`service.go`の`Dump`が、`pg_dump -Fc --compress=0`を`[database]`のユーザーで子のプロセスとして動かし、受け渡し場所に`p-switch.dump.partial`を書いてから`p-switch.dump`に名前を変える。受け渡し場所のディレクトリにロックをかけ、ほかの実行が持っていれば失敗する。前の実行の`.partial`を先に消し、`.partial`をモード0600で作る。失敗したら自分の`.partial`を消して前のダンプを残す。パスワードは一時ディレクトリのパスファイルだけで渡し、実行の終わりに消す。`pg_dump`のパスは引数で受け取る。`internal/backup/backuptest`は、テストのためにコンテナの`pg_dump`を用意する。データベースに自分のSQLを持たないので、`store.go`を置かない | [デプロイ](../designs/deploy/index.md) |
| `internal/dashboard` | ダッシュボードの画面。`domain.go`、`service.go`、`handler.go`とテンプレートを持ち、`store.go`を持たない。`service.go`は`internal/asset`の`Service.NewestRecords`を1回呼び、`domain.go`が、使っている口座のうち、日本時間の今日から最も新しい保有記録の日付を引いた日数が設定の日数（`[dashboard]`）より大きい口座を警告にする。`service.go`は`internal/price`の`Service.NewestPrices`も1回呼び、`domain.go`が、今日保有している資産と、今日保有している資産の推定に使う資産のうち、最も新しい価格の日付が設定の日数より古い資産を警告にする。`service.go`は`internal/price`の`Service.Coefficients`も1回呼び、`domain.go`が、今日保有している推定の資産のうち、係数を最後に更新した日が設定の日数より古い資産を警告にする。今日保有している資産は`Service.Today`の結果から決める。警告があるときだけ、口座の名前と日付の警告、次に資産の名前とコードと価格の日付の警告、次に資産の名前とコードと係数の日付の警告の欄を最初に出す。`GET /`で`internal/valuation`の`Service.Today`を呼び、今日の評価額の合計を、1円未満を四捨五入し3桁ごとに区切った円で、警告の後に出す。前日と1か月前からの差を、1回だけ丸めた符号付きの円で、合計の横のカードに並べ、増えた差と減った差を色でも区別する。差を出せないときは、そのことを出す。合計に入らない資産があれば、そのことと一覧（口座、資産の名前、コード）を出す。保有記録がなければ、合計0円と、まだ保有記録がないことを出す。合計の後に、`GET /`のクエリパラメーター`period`（`1m`、`1y`、`all`。ないときと、空と、ほかの値は`1m`）で選んだ期間について、`internal/valuation`の`Service.TrendUntil`で今日の評価額と同じ日まで読んだ毎日の資産の種類ごとの評価額を、1回だけ円に丸めた整数でページの中のJSONに書き、`/static/trend-chart.js`が推移の図に描く。推移の欄には3つの期間のリンクを出し、今の期間のリンクに`aria-current="true"`を付ける。`period`は推移の欄だけを変える。期間に1日もなければ、推移の欄を出さない。その後に、資産、口座、資産の種類ごとの配分を3列の表で出す。評価額は円に、割合は小数第1位の`%`に、表示のときだけ丸める。合計に入る資産がなければ、表を出さない。その後に、今日の口座と資産の組を1行ずつ、口座、資産、数量、価格、評価額、保有記録の日付、価格の日付の表で出す。数量と価格はすべての桁を出し、推定した価格の行に`推定`の印を付ける。合計に入らない組は価格と評価額を空にし、固定の資産は価格の日付を空にする。この表は`<details>`の中に置き、最初は閉じる。狭い幅では見出しを隠し、行を縦に積む。評価額の計算はしない | [評価額](../designs/valuation/index.md)、[画面の見た目](../designs/ui/index.md) |
| `internal/importer` | 過去のプロダクトのデータのインポート。今は`domain.go`、`service.go`、`store.go`、`report.go`を持つ。`internal/platform/pastproduct`と同じ形の記録の型を自分で持つ。`plan`は、記録の時刻を日本時間の日付にし、同じ鍵と日付の記録のうち最も遅い時刻の記録を残して、負けた記録を数える。過去の口座の名前を、読み替えの表か同じ表示用の名前で口座に、コードと推定に使った資産のコードを同じコードの資産の定義に結び付ける。保有数量の記録に結び付かない口座かコードがあるか、2つの過去の口座の名前が1つの口座に結び付くときは、それらの一覧だけを返し、保存する行を返さない。結び付かない価格の記録と、推定に使った資産が自身である価格の記録は、理由とともに除く。`internal/asset`の口座と資産の定義の型を受け取る。`Service.Import`は、1つのトランザクションで口座と資産の定義を読んで`plan`を呼び、記録方法が`import`の保有記録と価格を消して、新しい保有記録、円の価格、米ドルの為替を記録方法`import`で入れる。同じ鍵の自動取得か手動入力の行は残し、過去の行を理由とともに返す。結び付かない名前か、どのエラーでも、何も保存せず何も消さない。保存した数、保存しなかった行、最も古い日付と最も新しい日付を返す。`Service.CompareTotals`は、インポートのあとに、過去のプロダクトの週ごとの合計と、同じ日付の`internal/valuation`の評価額の合計を比べ、円の差を日付の順に返す。何も保存しない。`report.go`は、`Service.Import`の結果と比較から、英語のプレーンテキストの報告を書く。結び付かない名前の一覧も書く。`store.go`は`accounts`、`asset_definitions`、`holding_records`、`prices`を自分のSQLで読み書きする。`cmd/p-switch`の`import`が呼ぶ | [インポート](../designs/import/index.md) |
| `internal/core/` | 機能をまたいで使う、提供元に依らないもの。設定、ログ、HTTPサーバ、データベースの接続、ジョブの実行など | なし |
| `internal/core/japantime` | 日本時間の日。日本時間のタイムゾーンを返す`Zone`と、時刻の日本時間の日をUTCの0時で返す`Day`と、日本時間の今日を返す`Today`を持つ。タイムゾーンはパッケージの外から置き換えられない。UTCの0時の時刻は、その日のままである。機能のパッケージは、タイムゾーンと日の計算を自分で持たずに、これを使う。提供元の日付の時間帯（`internal/platform/mufgfund`など）は、提供元のパッケージに置く | なし |
| `internal/core/config` | 設定ファイル（TOML）の読み込みと検証。設定ファイルの中身が正しくなければ、ファイル名と問題をエラーで返す | なし |
| `internal/core/httpserver` | HTTPサーバの起動と停止。`context`が終わったら新しい接続を断り、受け付けたリクエストの完了を待つ。上限の時間を過ぎたら、残りのリクエストを取り消して接続を閉じ、ハンドラーの終了を最大2秒待って止まる。それでも終わらないハンドラーがあれば、警告をログに残して止まる。`context`が終わる前にサーバが失敗したら、すぐに残りのリクエストを取り消して接続を閉じ、同じようにハンドラーの終了を待ってから、そのエラーを返す。`context`が終わるのと同時にサーバが失敗したら、通常どおり止まってから、サーバのエラーをログに残して返す | なし |
| `internal/core/health` | ヘルスチェックのハンドラー。`/livez`と`/readyz`を持つ。`/readyz`が使うPostgreSQLへの接続の確認を関数で受け取り、`internal/core/database`を知らない | なし |
| `internal/core/page` | 画面に共通のレイアウト。機能のテンプレートをレイアウトの中に描画する。描画に失敗したら、途中までの画面を返さずに500を返し、原因をログに残す。静的ファイルを`/static/`で返す。機能のパッケージを知らない | [画面の見た目](../designs/ui/index.md) |
| `internal/core/job` | ジョブの実行。ジョブは名前と`func(context.Context) error`である。ジョブの一覧を設定と照らし、一覧にないジョブの設定を断る。設定の時刻のないジョブは動かさず、ログに残す。設定のタイムゾーンで次の予定の時刻を求め、長くても1分の標準ライブラリのタイマーで待ち、ジョブを1つずつ動かす。開始と終了、失敗のエラーをログに残す。ジョブのpanicは失敗として扱う。ジョブが返るたびに、`store.go`で`job_runs`に1行を足す。足せなければログに残し、次のジョブを待つ。起動したときに`job_runs`を読み、止まっていた間のジョブを1回だけ動かす。`context`が終わったあとにエラーを返した実行は、止めた実行として行を足さない。ジョブ`daily-healthcheck`は、自分の最後に成功した実行のあとの失敗した実行と、最後の予定の時刻を逃したジョブを`job_runs`から探し、自分の定義したインターフェース`Pinger`で、Healthchecks.ioに成功か`/fail`のpingを送る | [workerの共通の動作](../designs/worker/index.md) |
| `internal/core/database` | PostgreSQLの接続。パスワードをファイルから読み、pgxの`stdlib`ドライバーで`*sql.DB`を開く。`OpenTraced`は同じ設定で、すべての問い合わせをpgxの`QueryTracer`に渡して開く。開くだけでは接続しない。1回の接続にかける時間の上限を引数で受け取る。ロールのパスワードを、ファイルから計算したSCRAM-SHA-256の検証子で設定する。ロールに、スキーマの`USAGE`とその表の`SELECT`を渡す | [デプロイ](../designs/deploy/index.md) |
| `internal/core/database/schema` | PostgreSQLのスキーマ。`schema.sql`を正とし、Atlasで作ったマイグレーションのファイルと`atlas.sum`を`migrations/`に置く。どちらも`embed`で持つ。Atlasが扱えないロールと権限は、手で書いたマイグレーションに置き、`schema.sql`にも同じ文を置く | [口座と資産の定義](../designs/asset/index.md)、[workerの共通の動作](../designs/worker/index.md)、[価格](../designs/price/index.md)、[デプロイ](../designs/deploy/index.md) |
| `internal/core/database/databasetest` | テストだけが使う。Testcontainersで使い捨てのPostgreSQLを立てる。コミットしたマイグレーションを適用したPostgreSQLも立てる。`web`と`worker`のデータベースのユーザーに作り物のパスワードを渡し、その接続の設定を返す | [デプロイ](../designs/deploy/index.md) |
| `internal/platform/` | 機能をまたいで使う、提供元ごとのもの。Binanceなど | なし |
| `internal/platform/healthchecks` | Healthchecks.ioのpingのクライアント。pingキーをファイルから読み、前後の空白と改行を除く。読めないファイル、空のファイル、中に空白を含むキーは、ファイル名を書いたエラーにする。`<ping_url>/<pingキー>/<slug>`と`/fail`に`POST`を1回だけ送り、長くても10秒で打ち切る。エラーと2xxでない状態コードはエラーにする。エラーの文にアドレスとpingキーを入れない。`internal/core/job`の`Pinger`を実装する | [workerの共通の動作](../designs/worker/index.md) |
| `internal/platform/mufgfund` | 三菱UFJアセットマネジメントのファンドAPIのクライアント。基のアドレスを引数に取り、キーを持たない。協会コードごとに`GET /fund_information_latest/association_fund_cd/{code}`を1回だけ送り、長くても10秒で打ち切る。一覧の最初の項目の`nav`を浮動小数点を通さずに十進数で読み、`base_date`（`YYYYMMDD`）を日本時間の日付にする。円でない通貨、200でないHTTPの状態コードと`result.status`、空の一覧、頼んだコードと違う`association_fund_cd`、ない`nav`（`null`とハイフンを含む）、日付でない`base_date`は、情報源とコードを書いたエラーにする。`Retry-After`が秒の429と503は、1時間までの`RetryAfter()`を持つエラーにする。`internal/price`の`Source`を、そのパッケージをインポートせずに実装する | [価格](../designs/price/index.md) |
| `internal/platform/pastproduct` | 過去のプロダクトのデータベースのダンプ（プレーンなSQLの`pg_dump`）の読み手。データベースなしに、`io.Reader`から`public.asset_history`、`public.asset_prices`、`public.portfolio_snapshots`の`COPY`のブロックの行を読み、列の名前から値のテキストへの対応で返す。文は`pg_dump`の見出しのあとだけ読む。`INHERITS`でチャンクの表の行を親の表の行にし、ほかの文とほかの表のブロックは読み飛ばす。カスタムの形式のダンプ、3つの表のどれかの`CREATE TABLE`がないファイル、3つの表の行を`INSERT`の文で持つファイル、圧縮したチャンクの行、要る列のないブロック、終わりの`\.`のないブロックは、行の値を書かないエラーにして、行を返さない。読んだ行を、数量の記録、円の価格の記録、米ドルの為替、週ごとの合計の4つの一覧にする。数は最も短い十進数に、時刻は協定世界時にし、取得元の値の形で価格の記録を分ける。浮動小数点数と過去のプロダクトの文字列は外に出さない。まだどのコマンドも呼ばない | [インポート](../designs/import/index.md) |
| `internal/platform/yahoofinance` | Yahoo Financeの非公式のチャートAPIのクライアント。基のアドレスを引数に取り、キーを持たない。上場している資産ごとに`GET /v8/finance/chart/{symbol}?interval=1d&range=5d`を、ブラウザの形の決まった`User-Agent`で1回だけ送り、長くても10秒で打ち切る。シンボルは、価格の通貨が`JPY`ならコードに`.T`を付け、`USD`ならコードのままにする。終値のある最も新しい日足の終値を浮動小数点を通さずに十進数で読み、その日足の日を取引所の時間帯の日付にする。為替では、円以外の通貨ごとにシンボル`<通貨>JPY=X`へ同じ`GET`を送り、応答の時間帯で呼んだ日より前の、終わった日足の終値を円での価格として読む。応答の通貨は`JPY`でなければならず、空の通貨と`JPY`はエラーにする。ほかの通貨、200でないHTTPの状態コード、本文のエラー、終値のある日足がないこと、価格の通貨と違う応答の通貨は、情報源とシンボルを書いたエラーにする。`Retry-After`が秒の429と503は、1時間までの`RetryAfter()`を持つエラーにする。`internal/price`の`Source`と`RateSource`を、そのパッケージをインポートせずに実装する。`cmd/p-switch`の`runWorker`だけがつなぐ | [価格](../designs/price/index.md) |

機能のパッケージの中は、役割ごとのファイルに分ける。

| ファイル、ディレクトリ | 役割 |
|---|---|
| `domain.go` | 型と、外部に触れない計算の規則 |
| `service.go` | ユースケースの手順。規則を呼び、データベースと外部のサービスをつなぐ |
| `store.go` | PostgreSQLの読み書き。SQLはここだけに書く |
| `handler.go` | HTTPの受け口。入力を読み、`service.go`を呼び、画面を返す。`worker`だけが使う機能には置かない |
| `templates/` | 画面のテンプレート。`handler.go`のコンストラクタが読み込む。画面を持たない機能には置かない |

## 設定

設定ファイルは`config/p-switch.toml`である。シークレットは書かない。`web`と`worker`は`-config`で指定されたファイルを読み、指定がなければ、作業ディレクトリから見た`config/p-switch.toml`を読む。

デプロイ先で変わる次の値だけを環境変数で上書きする。PostgreSQLのパスワードそのものは、設定にも環境変数にも持たない。pgxはほかの`PG*`の環境変数（`PGSERVICE`、`PGOPTIONS`など）も読むので、p-switchのプロセスには渡さない。

| 環境変数 | 上書きする設定 |
|---|---|
| `P_SWITCH_DATABASE_HOST` | `[database]`の`host` |
| `P_SWITCH_DATABASE_PASSWORD_FILE` | `[database]`の`password_file` |
| `P_SWITCH_HEALTHCHECKS_PING_KEY_FILE` | `[healthchecks]`の`ping_key_file` |
| `P_SWITCH_BACKUP_INBOX_DIR` | `[backup]`の`inbox_dir` |

`worker`のスケジュール、Healthchecks.ioへの通知、ダンプ、ダッシュボードの警告の設定は次の表のとおりである。`worker`はスケジュールの設定を使う。通知の設定は、今はどのコードも使わない。`worker`は、設定のジョブの名前が自分の知っているジョブの一覧にあるかを、起動するときに確かめる。

| 設定 | 値 | 確かめること |
|---|---|---|
| `[worker]`の`time_zone` | ジョブの時刻のタイムゾーン。IANAの名前（`Asia/Tokyo`など） | 必須。空、`Local`、`time.LoadLocation`が読めない名前、大文字と小文字がゾーンのファイルの名前と違う名前（`asia/tokyo`など）はエラー |
| `[worker.jobs.<ジョブの名前>]`の`times` | ジョブを動かす時刻の一覧。24時間制の`HH:MM` | ジョブの名前は`a-z`、`0-9`、`-`だけ。空の一覧、形の違う時刻、同じ時刻の重なりはエラー |
| `[healthchecks]`の`ping_url` | 通知の送り先の基のアドレス | 省略できる。ホスト名を持つ`http`か`https`のアドレス。ユーザー情報、クエリ、フラグメントはエラー。`ping_key_file`があれば必須 |
| `[healthchecks]`の`ping_key_file` | pingキーを持つファイルのパス。pingキーそのものは設定に持たない | 省略できる。ないとき、`worker`は通知を送らない |
| `[backup]`の`inbox_dir` | ダンプを置く受け渡し場所のディレクトリ。既定の値はない | `export`とジョブ`dump-database`が使う。`config.Load`は省略を認め、ないとき`export`はエラーにし、`dump-database`は何も書かずに成功する |
| `[dashboard]`の`old_holding_record_days_automatic` | 自動取得の口座の最も新しい保有記録を古いとする日数。既定の値は2 | `web`のダッシュボードが使う。省略できる。0から36500まで。範囲の外はキーの名前を書いたエラー |
| `[dashboard]`の`old_holding_record_days_manual` | 手動入力の口座の最も新しい保有記録を古いとする日数。既定の値は35 | `web`のダッシュボードが使う。省略できる。0から36500まで。範囲の外はキーの名前を書いたエラー |
| `[dashboard]`の`old_price_days` | 資産の最も新しい価格を古いとする日数。既定の値は7 | `web`のダッシュボードが使う。省略できる。0から36500まで。範囲の外はキーの名前を書いたエラー |
| `[dashboard]`の`old_coefficient_days` | 推定の資産の係数を最後に更新した日を古いとする日数。既定の値は365 | `web`のダッシュボードが使う。省略できる。0から36500まで。範囲の外はキーの名前を書いたエラー |

`[worker.jobs]`の下には、ジョブの表と、その`times`だけを置ける。ほかのキーは、知らないキーとしてエラーにする。`config.Load`は、確かめたタイムゾーンを`*time.Location`で、各時刻を時と分で返す。

## プロセスの動き

`web`は`/`でダッシュボードを返す。ダッシュボードはPostgreSQLに接続できなくても表示する。`/accounts`からの口座の画面、`/assets`からの資産の定義の画面、`/holdings`からの手動入力の画面、`/records`からの保有記録の編集と削除の画面は、PostgreSQLに読み書きする。`/prices`と`/assets/{id}/prices`の価格の画面と、`/prices/{id}`からの価格の編集と削除の画面と、`/prices/{id}/coefficient`の係数の画面は、PostgreSQLに読み書きする。`/job-runs`の実行の記録の画面は、PostgreSQLを読む。PostgreSQLに接続できなければ500を返し、原因をログに残す。

`web`は、ほかのサイトの画面からブラウザが送った書き込みのリクエストを断り、403を返す。断ったリクエストはどのルートにも届かず、データを変えない。`webHandler`がすべてのルートを標準ライブラリの`http.CrossOriginProtection`で包む。

- `GET`、`HEAD`、`OPTIONS`は、ほかのサイトからでも通す。この3つのメソッドでデータを変えるルートは置かない
- `Sec-Fetch-Site`があれば、`same-origin`と`none`だけを通す。`same-site`も断るので、同じサイトの別のホスト（ホームサーバのほかのサービスなど）からの書き込みも断る
- `Sec-Fetch-Site`がなければ、`Origin`のホストとポートを`Host`と比べ、同じときだけ通す。どちらの見出しもないリクエストは、ブラウザ以外からのものとして通す
- ブラウザは`Sec-Fetch-Site`を安全なオリジン（HTTPSか`localhost`）にだけ送る。そのため、HTTPで受けるリバースプロキシは、ブラウザが送った`Host`をそのまま`web`に渡す。`Host`を書き換えると、p-switchの画面からの書き込みも403になる
- 信頼するオリジンと、確かめないパスは足さない

`web`のハンドラーが書くすべての応答は、ほかのサイトの画面の中での表示を断る2つのヘッダー、`Content-Security-Policy: frame-ancestors 'none'`と`X-Frame-Options: DENY`を持つ。画面、`/static/`、`/livez`、`/readyz`、404、ほかのサイトからの書き込みへの403のどれも同じである。`webHandler`が、`http.CrossOriginProtection`の外側でこの2つを付ける。ハンドラーに届く前に`http.Server`が自ら返すエラー（形の壊れたリクエストへの400、大きすぎるヘッダーへの431など）は、2つのヘッダーを持たない。

`web`は起動するときにPostgreSQLへ接続しない。PostgreSQLがなくても起動し、`/livez`は成功を返す。パスワードファイルが読めなければ起動しない。`/readyz`は2秒以内にPostgreSQLへ接続できれば200を、できなければ503を返す。503の本文に原因は書かず、ログに残す。接続元が先にリクエストを終えたときは、ログに残さない。データベースへの接続は同時に4つまで開き、1回の接続は2秒で打ち切る。応答しない接続が残っても、PostgreSQLが戻れば`/readyz`は回復する。HTTPサーバが止まったあとに、データベースを閉じる。

`worker`は起動したら、設定のジョブを`cmd/p-switch`のジョブの一覧と照らす。一覧にないジョブが設定にあれば、設定ファイルとジョブの名前をエラーに書き、0以外のコードで終わる。次に10秒以内にPostgreSQLへ接続できることを確かめる。接続できなければ、0以外のコードで終わる。接続できたら、`job_runs`を読み、止まっていた間のジョブを1回だけ動かす。そのあとは、終了シグナルを受けるまで、各ジョブを設定の時刻に1つずつ動かし、実行ごとに`job_runs`に1行を足す（[workerの共通の動作](../designs/worker/index.md)）。`job_runs`を読めなければ、0以外のコードで終わる。ジョブは、価格の情報源から価格を保存する`retrieve-prices`と、推定した価格を保存する`estimate-prices`（どちらも`internal/price`、[価格の設計](../designs/price/index.md)）と、Healthchecks.ioに結果を送る`daily-healthcheck`（`internal/core/job`）である。`retrieve-prices`は、情報源`mufg_fund_api`（`internal/platform/mufgfund`）から投資信託の基準価額を、情報源`yahoo_finance`（`internal/platform/yahoofinance`）から上場している資産の終値と円での為替を読む。終了シグナルを受けたら、動いているジョブの`context`を終わらせ、ジョブが返るのを待つ。`context`が終わったあとにエラーを返したジョブの行は足さず、次の起動でまた動かす。ほかのジョブは始めず、接続を閉じて0のコードで止まる。

## 画面と静的ファイル

画面のテンプレートは次の場所に置き、`embed`でバイナリに入れる。

| 場所 | 中身 |
|---|---|
| `internal/core/page/layout.html` | 画面に共通のレイアウト。ヘッダーと5つのリンクを持ち、スマートフォンの幅ではJavaScriptなしで折り返す（[画面の見た目の設計](../designs/ui/index.md)） |
| `internal/<機能>/templates/` | 機能の画面のテンプレート。レイアウトの中に入る`content`を定義する |

静的ファイルは`internal/core/page/static/`に置き、`embed`でバイナリに入れる。`web`は`/static/`で返す。ディレクトリの一覧と、パスに`.`で始まる名前を含むファイルは返さない。応答には中身のハッシュの`ETag`と`Cache-Control: no-cache`を付け、ファイルが変わったかをブラウザに毎回確かめさせる。

gitに入れていないファイルがイメージに入らないように、`.dockerignore`で`static/`を除く。ここにファイルをコミットするときは、`.dockerignore`に例外を1行足す。例外がなければテストが失敗する。

| 場所 | 中身 |
|---|---|
| `internal/core/page/input.css` | CSSの元のファイル。Tailwind CSSのスタンドアロンCLIが`internal/`のテンプレートで使われているクラスを読み、`app.css`を作る。テーマの色、余白、角の丸み、文字を`@theme`に、すべての画面に効く日本語の文章の基本のルールと明るいテーマの基本の見た目を`@layer base`に、共通の部品のクラスを`@layer components`に持つ（[画面の見た目の設計](../designs/ui/index.md)） |
| `internal/core/page/static/app.css` | 画面のCSS。イメージを作るときに生成し、gitには入れない。イメージの外で`app.css`を作らずにビルドすると、CSSのない画面になる |
| `internal/core/page/static/.gitkeep` | `app.css`がなくても`go build`が通るように置く |
| `internal/core/page/static/d3.min.js` | D3の公式のファイル。Observable Plotが使う。変えずに置き、テストがSHA-256を確かめる。バージョンとURLは[評価額の設計](../designs/valuation/index.md)の「図のライブラリ」にある |
| `internal/core/page/static/plot.umd.min.js` | Observable PlotのUMDの公式のファイル。推移の図と配分の棒グラフに使う。変えずに置き、テストがSHA-256を確かめる。バージョンとURLは[評価額の設計](../designs/valuation/index.md)の「図のライブラリ」にある |
| `internal/core/page/static/LICENSE-d3` | D3のライセンスの全文。npmのパッケージの`LICENSE`のまま |
| `internal/core/page/static/LICENSE-plot` | Observable Plotのライセンスの全文。npmのパッケージの`LICENSE`のまま |
| `internal/core/page/static/allocation-chart.js` | ダッシュボードの配分の棒を描くスクリプト。配分の3つの切り口のそれぞれで、ページの中のJSON（`#allocation-asset-data`など）を読み、Observable Plotで、項目ごとの区切りに分かれた100%積み上げの横棒を1本、図の欄の幅で描く。割合は計算しない。ビルドせずにそのまま置く。決まりは[評価額の設計](../designs/valuation/index.md)の「配分の表示」にある |
| `internal/core/page/static/trend-chart.js` | ダッシュボードの推移の図を描くスクリプト。ページの中のJSON（`#trend-data`）を読み、Observable Plotで資産の種類ごとに積み上げた面グラフを、図の欄の幅で描く。ビルドせずにそのまま置く。データの流れは[評価額の設計](../designs/valuation/index.md)の「推移の図」にある |

## イメージ

アプリのイメージは`Dockerfile`で1つだけ作り、`web`と`worker`がサブコマンドを変えて使う。マイグレーションのイメージは`Dockerfile.migrate`で別に作る（「ローカルの構成」の`migrate`）。最後の段のイメージはAlpine Linuxで、`root`でないユーザーで動かす。設定ファイルは`-config`を指定しなくても見つかる場所に入れる。

リポジトリのすべてのDockerfile（いまは`Dockerfile`、`Dockerfile.migrate`、`tools/plantuml/Dockerfile`）のすべての`FROM`は、ベースイメージをタグとダイジェストで指定する（`<イメージ>:<タグ>@sha256:<ダイジェスト>`）。ダイジェストはイメージインデックスのものにし、`amd64`と`arm64`のどちらでもビルドできるようにする。ビルドに使うイメージはダイジェストで決まり、タグは読む人と更新する人のために残す。

テストは、`Dockerfile`または`Dockerfile.*`という名前のファイルをリポジトリから探し、タグかダイジェストのない`FROM`があると失敗する。イメージを`ARG`で渡す`FROM`と、次の行に続く`FROM`も失敗にする。同じファイルの前の段を指す`FROM`は対象にしない。テストが確かめるのはタグとダイジェストの形だけで、ダイジェストがイメージインデックスのものかどうかは確かめない。ダイジェストを変えるときは、`docker buildx imagetools inspect <イメージ>:<タグ>`の`Digest`を使い、`MediaType`がイメージインデックスで、`linux/amd64`と`linux/arm64`があることを確かめる。

| `Dockerfile`の段 | 作るもの |
|---|---|
| `css` | `app.css`。決めたバージョンのTailwind CSSのスタンドアロンCLIを取得し、`amd64`と`arm64`のそれぞれのSHA-256を確かめてから使う。Node.jsは使わない |
| `build` | `app.css`を入れた静的リンクのバイナリ |
| 最後の段 | バイナリ、設定ファイル、`ca-certificates`、`tzdata`を持つイメージ |

## ローカルの構成

![ローカルの構成](local-stack.svg)

図の元ファイル: [local-stack.puml](local-stack.puml)

ローカルの構成は`compose.yaml`に書き、`scripts/up.sh`で起動する。`scripts/up.sh`は、PostgreSQLの2つのパスワード（`p_switch`と`p_switch_app`）のファイルがなければ乱数で作り、イメージを作る。次に`postgres`を起動し、`migrate`を単独で動かし、最後にすべてのサービスを起動する。`p_switch_app`のパスワードのファイルを新しく作ったときは、`web`と`worker`を作り直して、新しいパスワードで起動し直す。`/readyz`が成功するまで30秒まで待って、ダッシュボードのアドレスを表示する。

| サービス | 中身 |
|---|---|
| `postgres` | `postgres:18`。データを名前付きボリュームに置く。ポートを公開しない |
| `migrate` | `Dockerfile.migrate`で作るAtlasのイメージ（`arigaio/atlas:1.4.2-community`）に`p-switch`を足したもの。エントリーポイントは`p-switch migrate`である。`postgres`が正常になってから、まだ適用していないマイグレーションを`atlas migrate apply`で1回だけ適用し、`p_switch_app`のパスワードを設定して終わる（[デプロイの設計](../designs/deploy/index.md)）。イメージはマイグレーションのファイル、`atlas.hcl`、設定ファイルを持つ |
| `web` | イメージを作り、`web`を動かす。`127.0.0.1`のポートだけを公開し、番号はDockerが選ぶ。`migrate`が0で終わってから起動する |
| `worker` | `web`と同じイメージで`worker`を動かす。`migrate`が0で終わってから起動する |

`migrate`が失敗したら、`scripts/up.sh`はエラーで終わる。止まっていた`web`と`worker`は起動しない。`migrate`はComposeが`web`と`worker`を作り直す前に動くので、動いていた`web`と`worker`は、イメージが変わっていても前のまま動き続ける。

複数のworktreeが互いに干渉しないように、Composeのプロジェクト名を`p-switch-<ブランチ名>`にし、`compose.yaml`にはプロジェクト、ネットワーク、ボリュームの名前を書かない。プロジェクト名は小文字にし、`a-z0-9-`以外の文字を`-`に置き換える。ブランチのないdetached HEADでは、ブランチ名の代わりに`detached-<worktreeのパスの短いハッシュ>`を使う。プロジェクト名の計算、コンテナの持ち主のディレクトリの確認、`compose.yaml`を使う関数`compose`は、共有のファイル`scripts/lib/stack.sh`にまとめる。`scripts/up.sh`と`scripts/sample.sh`はこのファイルを`.`で読む。

`scripts/up.sh`は次のときに、何も変えずにエラーで止まる。

- 同じプロジェクト名のコンテナが別のディレクトリのものである
- `p_switch`のパスワードのファイルがないのに、そのプロジェクトのボリュームがある（`p_switch_app`のパスワードは`migrate`が毎回設定するので、ファイルを作り直してよい）

同じプロジェクト名になるブランチは、コンテナ、ボリューム、パスワードを共有する。大文字と小文字だけ、または`_`、`-`、`.`、`/`などの文字だけが違うブランチ名は、同じプロジェクト名になる。

データベースのユーザーは2つある。表を持つ`p_switch`は`migrate`だけが使い（ローカルでは見本のデータを入れる`scripts/sample.sh`も、`postgres`のコンテナの中から使う）、`web`と`worker`は行だけを扱う`p_switch_app`でつなぐ（[デプロイの設計](../designs/deploy/index.md)）。`p_switch`のパスワードは`.local/postgres-password`に置き、シークレット`postgres_password`として`postgres`と`migrate`だけに渡す。`p_switch_app`のパスワードは`.local/postgres-app-password`に置き、シークレット`postgres_app_password`として`migrate`、`web`、`worker`に渡す。どちらのファイルも、gitにもイメージにも入れない。`migrate`は`atlas.hcl`の`file()`でシークレットのファイルを読み、`web`と`worker`と同じように末尾の改行を`chomp()`で除き、`urlescape()`で接続のURLに入れる。`urlescape()`は空白を`+`にするので、空白を含むパスワードでは接続できない。`scripts/up.sh`が作るパスワードは16進数である。パスワードを引数にも環境変数にも持たない。Linuxでは、マウントしたファイルの権限がホストとコンテナで同じになる。そのため、コンテナのユーザーが読めるようにファイルを`0644`にし、ホストのほかのユーザーから守るためにディレクトリを`0700`にする。

`scripts/sample/`は、development環境の見本のデータを持つ。`sample.sql`は、p-switchの表のすべての行を消して見本のデータを入れるSQLで、動かす側が1つのトランザクションで`p_switch`として動かす。`sample_test.go`は、このファイルをディスクから読んで2回入れるテストである。ファイルはどのバイナリにも`embed`せず、どのイメージにもコピーしない。

`scripts/sample.sh`は、動いているローカルの構成の`postgres`に見本のデータを入れるコマンドである。`scripts/lib/stack.sh`を`.`で読み、`compose.yaml`だけを使う。`postgres`のコンテナの中で`psql`を`p_switch`として1つのトランザクションで動かし、各表の入れる前とあとの行の数を表示する。`postgres`が動いていなければ、`scripts/up.sh`を先に動かすように表示して止まり、コンテナを起動しない。`scripts/up.sh`は見本のデータを入れない（[development環境の設計](../designs/development/index.md)）。

## 本番の構成

本番の構成は`deploy/compose.yaml`に書く。home-infraのデプロイの手順が、成果物の中のこのファイルで動かす（[デプロイの設計](../designs/deploy/index.md)）。サービスは`postgres`、`migrate`、`web`、`worker`、`export`で、`migrate`と`export`はプロファイル`ops`に入る。p-switchのイメージ、UIDとGID、シークレットのディレクトリ、受け渡し場所は、home-infraが変数で渡す。

`scripts/check-deploy.sh`が、開発の機械でこのファイルを確かめる。2つのイメージを作り、作り物のシークレットとどのイメージも知らないUIDとGIDで、`migrate`、スタックの起動、`/readyz`、最初の`dump-database`、`export`を順に確かめる。そのあと、架空の口座と資産の定義を入れ、架空のダンプを読み取り専用でマウントした`worker`の1回きりのコンテナで`import`を動かす。最後に、作ったコンテナ、ネットワーク、ボリューム、イメージ、一時ディレクトリを消す。

## 決まってから追記すること

次のことは、まだ決まっていないので、このページに書いていない。決まったときに、上の図と表に足す。

| 書くこと | 決まるとき |
|---|---|
| 機能のパッケージの名前と数 | 要件のカテゴリを決め、最初の設計文書を書くとき |
| `internal/core/`と`internal/platform/`の下の、まだないパッケージ | そのパッケージを最初に使う機能を書くとき |
| 各パッケージの設計文書へのリンク | 設計文書を書いたとき |
