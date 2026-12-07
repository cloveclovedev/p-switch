# workerの共通の動作の設計

Status: Draft

`worker`がすべてのジョブに共通して行うことを決める。今は、実行の記録を保存するテーブル`job_runs`、実行の記録の画面、予定の時刻にジョブを動かすこと、実行の記録を書くこと、止まっていた間のジョブ、ジョブの途中で終了の合図を受けたときの止まり方、Healthchecks.ioへの1日1回の通知を書く。

## 要件

- [workerの共通の動作](../../requirements/worker/index.md)
  - `PSW-WORKER-001` 予定の時刻にジョブを動かす
  - `PSW-WORKER-002` 止まっていた間のジョブを実行する
  - `PSW-WORKER-003` 実行の記録（テーブル、制約、記録を書くこと）
- [監視](../../requirements/monitor/index.md)
  - `PSW-MONITOR-001` 実行の記録を画面で見る
  - `PSW-MONITOR-002` ジョブの結果を知らせる
- [デプロイ](../../requirements/deploy/index.md)
  - `PSW-DEPLOY-003` 終了シグナルで止まる（`worker`のジョブの途中の部分）
- [セキュリティ](../../requirements/security/index.md)
  - `PSW-SECURITY-001` シークレットはファイルで受け取る（pingキーの部分）
  - `PSW-SECURITY-010` 外部に送る失敗の理由（`job_runs`の列`failure_reason_external`と、pingの本文の部分）

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/core/database/schema`にあたる。スキーマを1か所に置く理由とマイグレーションの作り方は、[口座と資産の定義の設計](../asset/index.md)の「スキーマはSQLで書き、マイグレーションはAtlasで作る」に書く。

![workerと実行の記録のテーブル](job-runs.svg)

図の元ファイル: [job-runs.puml](job-runs.puml)

赤い箱がこの変更で加えたテーブル`job_runs`である。

実行の記録の画面は、[ソースコード全体構成](../../architecture/overview.md)の`internal/monitor`にあたる。

![実行の記録の画面](job-runs-page.svg)

図の元ファイル: [job-runs-page.puml](job-runs-page.puml)

赤い箱が`internal/monitor`の画面である。

予定の時刻にジョブを動かすのは、[ソースコード全体構成](../../architecture/overview.md)の`internal/core/job`にあたる。`cmd/p-switch`がジョブの一覧と設定を渡す。

![予定の時刻にジョブを動かす流れ](schedule.svg)

図の元ファイル: [schedule.puml](schedule.puml)

図の箱は`internal/core/job`の待つ部分と動かす部分である。起動したときに`job_runs`を読み、止まっていた間のジョブを見つける部分も含む。赤い箱が、ジョブの途中で終了の合図を受けたときに止まる部分である。

Healthchecks.ioへの通知は、`internal/core/job`のジョブ`daily-healthcheck`と、`internal/platform/healthchecks`にあたる。

![daily-healthcheckが1日1回pingを送る流れ](healthcheck.svg)

図の元ファイル: [healthcheck.puml](healthcheck.puml)

赤い箱が、Healthchecks.ioに送るpingである。

## 決めたこと

### 1行は、終わった1回の実行を表す

`job_runs`の1行は、ジョブの終わった1回の実行である。動いている途中の実行には行がない。`worker`は実行が終わってから、開始時刻、終了時刻、結果をそろえて1行を足す。

- 理由: 行を足すのが終わってからなので、終了時刻と結果が欠けた行がない。そのため`failure_reason`と`failure_reason_external`のほかの列を`NOT NULL`にできる。
- 理由: 終了の合図で止めた実行は記録しない（[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)の制約）。途中の実行に行がなければ、止めたときに消す行も、半端な行も残らない。
- 止まったまま終わらない実行と、実行の途中で`worker`が落ちた実行にも行がない。実行の記録の画面は、その前に終わった実行を出す。止まったまま終わらないジョブがあると、`daily-healthcheck`が動かずpingが届かないので、Healthchecks.ioが期間と猶予の時間で見つける（`PSW-MONITOR-002`）。
- 採らなかった案: 開始したときに行を足し、終わったときに更新する。動いている途中の行が、終わった実行と区別できない状態で残る。止まっていた間のジョブを探すときに、その行を除く規則が要る。

### 実行の記録の規則も、PostgreSQLの制約で守る

`failure_reason`と`failure_reason_external`のほかの列は`NOT NULL`である。

| 列 | 型 | 制約 |
|---|---|---|
| `id` | `bigint` | `GENERATED ALWAYS AS IDENTITY`、主キー |
| `job_name` | `text` | 空でない（`job_runs_job_name_not_empty`） |
| `started_at` | `timestamptz` | 実行を始めた時刻。`infinity`と`-infinity`でない（`job_runs_times_finite`） |
| `ended_at` | `timestamptz` | 実行が終わった時刻。`started_at`より前でない（`job_runs_ended_at_not_before_started_at`）、`infinity`と`-infinity`でない（`job_runs_times_finite`） |
| `result` | `text` | `success`（成功）か`failure`（失敗）（`job_runs_result_check`） |
| `failure_reason` | `text` | 失敗の理由。`failure`のときだけ持つ（`job_runs_failure_reason_items`）。空でなく、`unicode.White_Space`の文字だけでもない（`job_runs_failure_reason_not_empty`） |
| `failure_reason_external` | `text` | 家庭のサーバーの外に送ってよい失敗の理由。`failure`のときだけ持てるが、`failure`でも`NULL`でよい（`job_runs_failure_reason_external_failure_only`）。空でなく、`unicode.White_Space`の文字だけでもない（`job_runs_failure_reason_external_not_empty`） |

`(job_name, started_at)`に索引`job_runs_job_name_started_at_idx`を置く。

- 理由: [技術要素](../../requirements/technology.md)が整合性をPostgreSQLの制約で守ると決めている。
- 理由: 時刻は[技術要素](../../requirements/technology.md)のとおり`TIMESTAMPTZ`で持つ。開始と終了が同じ時刻の実行は認める。時計の精度によっては、短いジョブの開始と終了が同じ値になる。
- `worker`は終了時刻を`startedAt.Add(time.Since(startedAt))`で決める。`time.Since`は単調な時計を使うので、実行の途中でNTPが時計を戻しても、終了時刻は開始時刻より前にならない。`time.Now()`で決めると、そのときに制約が記録を断り、終わった実行に行が残らない。
- 理由: `TIMESTAMPTZ`は`infinity`と`-infinity`も持てる。`started_at`が`infinity`の行は、索引の中でいつもそのジョブの最後の実行になり、画面にはない時刻が出る。Goの`time.Time`はこの値を持てないので、SQLを直接書いたときだけ入る。
- 理由: 成功には理由がなく、失敗には必ず理由がある。失敗の理由が空か空白だけだと、画面と通知で原因がわからない。空白の文字は、口座の名前の制約`accounts_name_trimmed`と同じ一覧で`btrim`に渡す。
- 理由: `failure_reason`は金額を含みうるので、そのままHealthchecks.ioに送らない（`PSW-SECURITY-010`）。`failure_reason_external`は外に送る安全な文を別に持つ列である。名前は外に出る文であることを示し、`failure_reason`の隣に並ぶ。列のコメント（`COMMENT ON COLUMN`）にも、外に出てよい文で、金額、数量、口座番号を含まないことを書く。理由を分けられない失敗もあるので、`failure`でも`NULL`を認める。空白の文字は`job_runs_failure_reason_not_empty`と同じ一覧で`btrim`に渡し、テストが2つの一覧を`accounts_name_trimmed`の一覧と同じに保つ。この列を書くのは`Store.Record`である（下の「ジョブが返ってから、`job_runs`に1行を足す」）。
- 理由: 索引は、ジョブごとに最後の実行を探す問い合わせのためである。止まっていた間のジョブを探す問い合わせ（下の「起動したときに、止まっていた間のジョブを1回だけ動かす」）が使える。実行の記録の画面の問い合わせには使えない（下の「実行の記録の画面は、ジョブごとに最後に始めた実行だけを出す」）。
- 採らなかった案: `job_name`を設定のジョブの一覧で`CHECK`する。ジョブを足すたびにマイグレーションが要る。知らないジョブの名前は設定の読み込みが断る。
- 採らなかった案: `result`をPostgreSQLの`ENUM`にする。口座の`update_method`と同じ理由で`CHECK`にする。

### 実行の記録の画面は、ジョブごとに最後に始めた実行だけを出す

`web`の`GET /job-runs`が、`job_runs`の行があるジョブごとに、`started_at`が最も新しい実行を1行ずつ出す。並びはジョブの名前の順である。共通のレイアウトのナビゲーションに`実行の記録`のリンクを置く。

| 列 | 中身 |
|---|---|
| ジョブ | `job_name` |
| 開始 | `started_at`を日本時間で、秒まで出す |
| 終了 | `ended_at`を日本時間で、秒まで出す |
| 結果 | `success`は`成功`、`failure`は`失敗` |
| 失敗の理由 | `failure_reason`。HTMLの文字はエスケープし、改行はそのまま出す |

- 理由: `PSW-MONITOR-001`が求めるのは、ジョブごとの最後の実行の時刻と結果、失敗の理由である。前の実行、絞り込み、画面からのジョブの開始は扱わない（[issue #97](https://github.com/cloveclovedev/p-switch/issues/97)）。
- 理由: 問い合わせは`DISTINCT ON (job_name)`と`ORDER BY job_name, started_at DESC, id DESC`の1つである。開始時刻が同じ2つの実行では、あとに保存した行を出す。
- この並びは昇順と降順が混ざるので、索引`job_runs_job_name_started_at_idx`では並びを得られない。PostgreSQLは画面を開くたびに`job_runs`のすべての行を読んで並べ替える。ジョブは1日に数回なので、行は少なく、今は索引を足さない。
- 理由: 時刻は[技術要素](../../requirements/technology.md)のとおり、画面に出すときに日本時間に直す。ジョブは数秒で終わることが多いので、開始と終了が区別できるように秒まで出す。
- 理由: 失敗の理由はジョブのエラーの文字列で、外部のサービスの応答を含むことがある。`html/template`がエスケープするので、画面にHTMLとして入らない。
- 画面は`job_runs`だけを読み、設定を読まない。そのため、まだ1回も実行していないジョブは画面に出ない。行がなければ「まだ実行の記録がありません。」と出す。
- 画面にhtmx、JavaScript、フォームはない。表は保有記録の一覧と同じクラスで、スマートフォンの幅では1行を縦に並べる。
- PostgreSQLに接続できなければ500を返し、原因をログに残す。ほかの画面と同じである。
- 採らなかった案: 設定のジョブの一覧も読み、実行のないジョブを「なし」として出す。`web`が`worker`の設定に依存する。実行していないジョブはHealthchecks.ioが見つける（`PSW-MONITOR-002`）。

### ジョブは名前と関数で、一覧は`cmd/p-switch`が持つ

ジョブは`job.Job`で、名前と`func(context.Context) error`を持つ。`cmd/p-switch`の`workerJobs`がジョブの一覧を持つ。`worker`は起動するときに、次のジョブをこの順に足す。

| ジョブ | すること | 設計 |
|---|---|---|
| `dump-database` | データベースのダンプを受け渡し場所に書く | [デプロイの設計](../deploy/index.md) |
| `retrieve-prices` | 価格の元から最新の価格を保存する | [価格の設計](../price/index.md) |
| `estimate-prices` | 今日の推定の価格を保存する | [価格の設計](../price/index.md) |
| `daily-healthcheck` | すべてのジョブの結果をHealthchecks.ioに送る。最後に置くので、同じ時刻のジョブの実行を見る | この設計 |

`retrieve-prices`と`estimate-prices`と`daily-healthcheck`は、照らしたあとに開くデータベースを使う。`dump-database`は`pg_dump`でデータベースを読む。

`worker`は起動するときに、`job.Plan`で一覧を設定の`[worker.jobs]`と照らす。

| 場合 | 動き |
|---|---|
| 設定のジョブが一覧にない | 設定ファイルとジョブの名前をエラーに書き、PostgreSQLに接続する前に、0以外のコードで終わる |
| 一覧のジョブが設定にない | そのジョブは動かさない。起動するときに、ジョブの名前をログに残す |
| 両方にある | 設定の時刻に動かす |

- 理由: 設定の打ち間違いで、ジョブが黙って動かないことを防ぐ（[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)の制約）。`config`は機能のジョブを知らないので、照らすのは`worker`の起動である。
- 理由: 設定にないジョブを止めておけるので、本物のジョブを足しても、設定を書くまでは外部のサービスに触れない。

### 次の予定の時刻まで、標準ライブラリのタイマーで待つ

`job.Next`は、ある時刻より後の最初の予定の時刻を返す、外部に触れない関数である。設定の`time_zone`の日付と時刻で、その日から2日先までの各時刻を`time.Date`で作り、最も早いものを選ぶ。予定の時刻と同じ時刻からは、次の予定の時刻を返す。

`Schedule.Run`は図のとおりに動く。

- 予定の時刻が最も早いジョブを選ぶ。同じ時刻のジョブは、一覧の順に動かす。
- `time.NewTimer`で待つ。1回のタイマーは長くても1分である。起きたら`time.Now()`を予定の時刻と比べ、早ければ待ち直す。待つたびに、デバッグのログ（`waiting for the set time`）にジョブの名前、予定の時刻、待つ時間を残す。
- ジョブは1つずつ動かす。ジョブを始める前の`time.Now()`を覚え、ジョブが終わったら、その時刻より後の最初の予定の時刻を次の予定にする。
- ジョブが動いている間に、ほかのジョブの予定の時刻が過ぎたら、そのジョブは今のジョブの直後に1回だけ動く。同じジョブの予定の時刻が過ぎたときも、直後に1回だけ動く。いくつ過ぎても1回である。
- ログに、ジョブの名前とともに、開始（`job started`）と、成功の終了（`job ended`）か失敗とそのエラー（`job failed`）を残す。失敗したジョブも、次の予定の時刻にまた動く。失敗で`worker`は止まらない。
- ジョブのpanicは`recover`で受け、失敗として扱う。ログの`job failed`に、`panic: `で始まるエラーとスタックを残し、スケジュールを続ける。
- ジョブが返ったら、`job_runs`に1行を足す（下の「ジョブが返ってから、`job_runs`に1行を足す」）。
- 終了の合図を受けたら、待つのをやめて返る。ジョブが動いていれば、ジョブの`context`が終わり、ジョブが返るのを待つ。その実行の扱いは、下の「ジョブの途中で終了の合図を受けたら、ジョブを`context`で止める」に書く。

- 理由: [技術要素](../../requirements/technology.md)のとおり、`worker`は1つだけ動き、ジョブは1日に数回なので、ジョブキューも外のcronも使わない。
- 理由: Goのタイマーは単調な時計で進む。単調な時計は、ホストのスリープの間は進まず、NTPなどで実時間の時計が進んでも追わない。予定の時刻までの全体を1つのタイマーで待つと、ジョブはその分だけ遅れて動く。1分ごとに起きて実時間の時計を確かめるので、遅れは長くても1分である。実時間の時計が戻ったときは、起きたときに確かめるので、早く動かない。
- 理由: `worker`のサービスの再起動は3回までである（下の「実行の途中で`worker`が落ちたジョブは、次の起動でまた動く」）。1つのジョブのpanicで`worker`が止まると、再起動のたびにほかのジョブの時刻もずれ、3回のあとはどのジョブも動かなくなる。ジョブが別のgoroutineで起こしたpanicは受けられない。
- 理由: 過ぎた予定の時刻ごとに動かすと、長いジョブのあとに同じジョブが続けて何度も動く。ジョブは2回動いても安全で（[技術要素](../../requirements/technology.md)）、1回で最新の状態になる。
- 理由: 時刻にはインターフェースを置かない（[技術要素](../../requirements/technology.md)）。テストは`testing/synctest`のフェイクの時計で3日を進め、各予定の時刻に1回だけ動くことを確かめる。フェイクの時計は実時間の時計とタイマーを分けられないので、1回の待ちが1分以下であることは、デバッグのログで確かめる。テストのタイムゾーンはUTCでない`Asia/Tokyo`である。
- 夏時間の切り替えで、ない時刻と2回ある時刻は、`time.Date`が選ぶ時刻に動く。`Asia/Tokyo`には夏時間がない。
- 起動した時刻ちょうどの予定は、`job.Next`では次の予定にならない。その予定は、止まっていた間のジョブ（下の「起動したときに、止まっていた間のジョブを1回だけ動かす」）として扱う。

### ジョブが返ってから、`job_runs`に1行を足す

`cmd/p-switch`の`worker`は、接続したデータベースの`job.Store`を`Schedule.Run`に渡す。`Schedule.Run`は、ジョブが返るたびに`Store.Record`で1行を足す。`INSERT`は1つで、トランザクションは使わない。

| 列 | 書く値 |
|---|---|
| `job_name` | ジョブの名前 |
| `started_at` | ジョブを呼ぶ前の`time.Now()` |
| `ended_at` | ジョブが返ったあとの`startedAt.Add(time.Since(startedAt))` |
| `result` | ジョブが`nil`を返したら`success`、エラーを返したかpanicしたら`failure` |
| `failure_reason` | `failure`のときだけ、エラーの文字列。panicは`panic: `で始まる。NULの文字と正しくないUTF-8は`U+FFFD`に置き換える |
| `failure_reason_external` | エラーの木にメソッド`FailureReasonExternal() string`を持つエラーがあれば、その最初のエラーの文。なければ`NULL`。NULの文字と正しくないUTF-8は`failure_reason`と同じに置き換える |

- 理由: 行を足すのはジョブが返ってからなので、動いている途中の実行には行がない（上の「1行は、終わった1回の実行を表す」）。
- エラーの文字列のNULの文字（`0x00`）と、UTF-8として正しくないバイト列は、それぞれ`U+FFFD`に置き換える。PostgreSQLの`text`は両方を断るので、そのままでは失敗した実行の行が残らない。外部のサービスの応答をそのまま含むエラーでも、行が残る。
- 置き換えたあとのエラーの文字列が空か、`unicode.White_Space`の文字だけのときは、`failure_reason`に`error with no text`を書く。制約`job_runs_failure_reason_not_empty`が空の理由を断り、失敗した実行の行が残らなくなるのを防ぐ。
- `internal/core/job`は`errors.As`でメソッド`FailureReasonExternal() string`を持つエラーを探す。ジョブはこのメソッドで、金額、数量、口座番号を含まない理由を渡す（`PSW-SECURITY-010`）。`internal/core/job`は機能のパッケージをインポートせずに、その文を受け取る。今このメソッドを持つのは、`retrieve-prices`のエラーだけである（[価格の設計](../price/index.md)）。
- `FailureReasonExternal`の文が空か、`unicode.White_Space`の文字だけのときは、`failure_reason_external`を`NULL`にする。制約`job_runs_failure_reason_external_not_empty`が断るためである。
- `INSERT`が失敗したら、ログの`job run not recorded`にジョブの名前とエラーを残し、次のジョブを待つ。記録の失敗で`worker`は止まらない。その実行の行は残らない。
- 1回の`INSERT`は長くても10秒で打ち切る。PostgreSQLが応答しなくても、次のジョブが待ち続けない。
- `INSERT`は、終了の合図で終わらない`context`で動く。合図のあとに返ったジョブの扱いは、下の「ジョブの途中で終了の合図を受けたら、ジョブを`context`で止める」に書く。
- 理由: テストは2つに分ける。行の中身は、Testcontainersの本物のPostgreSQLで、1回の実行と記録をする関数を呼んで確かめる。`testing/synctest`のフェイクの時計の中ではPostgreSQLにつなげないので、閉じたデータベースで`INSERT`を必ず失敗させ、次のジョブが動くことを確かめる。データベースにはインターフェースを置かない（[技術要素](../../requirements/technology.md)）。

### 起動したときに、止まっていた間のジョブを1回だけ動かす

`Schedule.Run`は、ジョブを待つ前に`Store.LastStarts`で`job_runs`を読む。問い合わせは`SELECT job_name, max(started_at) FROM job_runs GROUP BY job_name`の1つで、ジョブごとに最後に始めた実行の開始時刻を得る。

ジョブごとに、起動した時刻か、それより前の最後の予定の時刻を取る。その時刻か、それより後に始めた実行がなければ、ジョブはその予定を逃している。

| 場合 | 動き |
|---|---|
| 最後の実行が、最後の予定の時刻より前に始まった | 起動の直後に1回だけ動かす。逃した予定がいくつあっても1回である |
| 実行の記録がない | 起動の直後に1回だけ動かす |
| 最後の実行が、最後の予定の時刻か、それより後に始まった | 動かさない。結果が失敗でも同じである |
| 設定に時刻がない | 動かさない |
| `job_runs`を読めない | ジョブを動かさず、0以外のコードで終わる |

- 逃したジョブが複数あれば、一覧の順に1つずつ動かす。動かしたあとは、ほかのジョブと同じく、その時刻より後の最初の予定の時刻を待つ。
- 逃したジョブごとに、ログ（`job missed a set time, so it runs now`）にジョブの名前と逃した予定の時刻を残す。
- 読むのは長くても10秒で打ち切る。読んでいる間に終了の合図を受け、読むのが`context.Canceled`で失敗したら、ジョブを動かさず、0のコードで終わる。ほかのエラーは、合図を受けたあとでも、0以外のコードで終わる。
- 理由: 失敗した実行も実行として数える（[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)の制約）。そのため、結果を見ずに開始時刻だけを比べる。
- 理由: 過ぎた予定の時刻ごとに動かさないのは、上の「次の予定の時刻まで、標準ライブラリのタイマーで待つ」と同じ理由である。ジョブは1回で最新の状態になる。
- 理由: 記録のないジョブは、設定に足したばかりのジョブも含めて、一度も動いていない。起動したときに動かせば、次の予定の時刻を待たずに最初の結果がわかる。
- 理由: 記録を読めないまま動かすと、ジョブを逃したかがわからない。マイグレーションは`worker`より前に`migrate`のサービスが当てるので、`job_runs`がないのは誤った状態である。
- 理由: 規則は、予定の時刻、起動した時刻、最後の開始時刻から決まる、外部に触れない関数`missed`に置く。テストは`testing/synctest`のフェイクの時計で、記録を`Schedule.Run`の中の関数に直接渡す。Testcontainersの本物のPostgreSQLでは、古い行から1回動き、2回目の起動では動かないことを確かめる。
- 行は少ないので、問い合わせはすべての行を読んでもよい。索引`job_runs_job_name_started_at_idx`を使うかはPostgreSQLに任せる。

#### 実行の途中で`worker`が落ちたジョブは、次の起動でまた動く

- 実行の途中で`worker`のプロセスが終わると、行が残らない。たとえば、メモリが足りない、`os.Exit`、ジョブの別のgoroutineのpanicである。そのジョブは、次の起動の直後にまた動く。いつもプロセスを終わらせるジョブは、再起動のたびに動く。
- 理由: 1行は終わった1回の実行である、という規則（上の「1行は、終わった1回の実行を表す」、[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)）を守る。始めたときに行を足せば再実行を止められるが、半端な行が残る。

`compose.yaml`の`worker`のサービスは`restart: on-failure:3`を持つ。`worker`が0以外のコードで終わると、Dockerは`worker`をまた起動する。Dockerがまた起動するのは、最後に人がコンテナを起動したか、デプロイがコンテナを作り直したときから、合わせて3回までである。続けて落ちたかどうかと、1回の実行の長さは数えない（Docker 29.8.2で確かめた。11秒動いて0以外のコードで終わるコンテナは、3回また起動したあと止まった。`docker start`のあとは、またDockerが起動した。2026-12-06）。

| 場合 | 動き |
|---|---|
| 1回だけ落ちた（3回まで） | Dockerがまた起動し、落ちたジョブは止まっていた間のジョブとして1回動く。ほかのジョブも続けて動く |
| いつもプロセスを終わらせるジョブがある | 3回の起動のあと、`worker`は止まったままになる |
| 3回また起動したあとに、1回だけ落ちた | `worker`は止まったままになる。人が起動するか、デプロイがコンテナを作り直すまで止まる |
| `worker`が止まったまま | `daily-healthcheck`がpingを送らないので、Healthchecks.ioが1日のpingの欠けを知らせる |

- 理由: 一時の落ち方（メモリが足りないなど）は、3回までは人の手なしで直る。4回目からは、Healthchecks.ioのpingの欠けで人が気づき、`worker`を起動する。
- 理由: 上限がないと、いつも落ちるジョブが起動のたびに動き、落ち続ける。3回で止めれば、落ち続けることはない。
- 理由: 止まったことは、ほかの仕組みを足さずに、Healthchecks.ioのpingの欠けでわかる（下の「1日に1回、1つのチェックにすべてのジョブの結果を送る」）。
- Dockerは、デーモンが起動したときに`on-failure`のコンテナを起動しない（<https://docs.docker.com/engine/containers/start-containers-automatically/>、2026-12-06に確かめた）。ホストの再起動のあとのスタックの起動は、デプロイに任せる。

### ジョブの途中で終了の合図を受けたら、ジョブを`context`で止める

`worker`がSIGTERMかSIGINTを受けると、動いているジョブの`context`が終わる。ジョブは仕事をやめて返る。`worker`はジョブが返るのを待ってから、データベースを閉じ、0のコードで終わる。

| ジョブが返したもの | 動き |
|---|---|
| `context`が終わったあとのエラー | 止めた実行である。行を足さず、ログ（`job stopped, so its run is not recorded`）にジョブの名前とエラーを残す |
| `context`が終わったあとの`nil` | 仕事を終えた実行である。`success`の行を足す。`INSERT`は長くても5秒で打ち切る |
| panic | ほかのときと同じく失敗である。`failure`の行を足す |

- 合図のあとは、ほかのジョブを始めない。予定の時刻が過ぎたジョブがあっても始めない。
- 止めた実行には行がないので、次の起動では、そのジョブは止まっていた間のジョブとして1回だけ動く（上の「起動したときに、止まっていた間のジョブを1回だけ動かす」）。
- 実行の記録の`INSERT`は、いつも`context.WithoutCancel`で、終了の合図で終わらない`context`を使う。合図のあとの`INSERT`は長くても5秒、合図の前に始めた`INSERT`は長くても10秒である。
- `worker`は、ジョブが返るのを待つ時間の上限を持たない。上限は`compose.yaml`の`stop_grace_period`（15秒）である。それを過ぎるとDockerがプロセスを終わらせ、行は残らない。
- 理由: 終了の合図で止めた実行は記録せず、次の起動で動かす（[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)の制約、`PSW-DEPLOY-003`）。行を足さないので、半端な行も、消す行もない（上の「1行は、終わった1回の実行を表す」）。
- 理由: `context`が終わったあとのエラーは、止めたためか、ジョブ自身の失敗かを区別できない。どちらも次の起動でまた動かす。ジョブは2回動いても安全である（[技術要素](../../requirements/technology.md)）。
- 理由: 合図のあとに`nil`を返したジョブは、仕事を終えている。その行を残せば、次の起動で同じ仕事をくり返さない。ジョブと同じ`context`で`INSERT`すると、合図で必ず失敗する。
- 理由: 5秒は、ジョブが返るまでの時間と合わせて`stop_grace_period`に収めるためである。合図の前に始めた`INSERT`も、合図で行を失わない。
- 理由: 待つ時間の上限を`worker`が持つと、`stop_grace_period`と2か所で決めることになる。`context`に従わないジョブの上限は、まだ決めない（[issue #95](https://github.com/cloveclovedev/p-switch/issues/95)の範囲外）。
- 理由: テストは2つに分ける。`internal/core/job`では、`testing/synctest`のフェイクの時計で、止めた実行の扱いと、次のジョブが始まらないことを確かめる。Testcontainersの本物のPostgreSQLで、合図のあとの`nil`の行が残り、エラーの行が残らないことを確かめる。`cmd/p-switch`では、テストのバイナリが`main`の前にテストのジョブを一覧に足し、本物のSIGTERMを`worker`のプロセスに送る。

### 1日に1回、1つのチェックにすべてのジョブの結果を送る

ジョブ`daily-healthcheck`は、Healthchecks.ioのチェック`daily-healthcheck`に、1日に1回pingを送る。

| 見つけたもの | ping |
|---|---|
| なし | `POST <ping_url>/<pingキー>/daily-healthcheck` |
| 失敗した実行、または最後の予定の時刻を逃したジョブ | `POST <ping_url>/<pingキー>/daily-healthcheck/fail`。本文の1行に、ジョブと時刻と、実行にあれば`failure_reason_external`を1つずつ書く。`failure_reason_external`の中の改行は`; `に変える |

本文の1行は次のどれかである。

| 見つけたもの | 本文の1行 |
|---|---|
| `failure_reason_external`のある失敗した実行 | `failed: <ジョブ> at <時刻>: <failure_reason_external>` |
| `failure_reason_external`のない失敗した実行 | `failed: <ジョブ> at <時刻>` |
| 逃したジョブ | `missed: <ジョブ> at <予定の時刻>: no run since the set time` |

- 理由: `failure_reason`はエラーの文字列で、金額や数量を含みうる。Healthchecks.ioは外部のサービスなので、本文には`failure_reason`を入れない（`PSW-SECURITY-010`）。`Store.Failures`は`failure_reason`を読まないので、pingの本文に入る道がない。全体の理由は、実行の記録と画面`/job-runs`とログに残る。
- 理由: 外部に送れる理由のないジョブも、ジョブと時刻で失敗がわかる。利用者は画面`/job-runs`で全体の理由を見る。

- 読む範囲: `job_runs`の、自分の最後の成功した実行の開始より後に始めた実行である。自分の成功した実行がなければ、最近24時間である。成功した実行で知らせた失敗は、もう一度知らせない。自分の失敗した実行も、ほかのジョブの失敗と同じく本文の1行になる。
  - 理由: 自分の実行が失敗したとき（たとえば短いネットワークの障害でpingが届かなかったとき）、その前の失敗はどのpingにも入っていない。前の実行の開始から読むと、その失敗はHealthchecks.ioに届かず、利用者には「down」のあと「up」だけが見える。成功した実行から読めば、届かなかった失敗を次のpingで知らせる（[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)の制約「最後の成功から失敗した実行がない」）。
  - 採らなかった案: 自分の前の実行の開始から読む（[pull request #112](https://github.com/cloveclovedev/p-switch/pull/112)の実装）。上の理由で、pingが失敗した前の失敗を落とす。
- 逃したジョブ: 設定の各ジョブ（自分を除く）について、止まっていた間のジョブと同じ規則で、最後の予定の時刻のあとに始めた実行がないものである（上の「起動したときに、止まっていた間のジョブを1回だけ動かす」）。比べるのは、今の時刻ではなく、いま動いている自分の予定の時刻までの予定の時刻である。
  - 理由: 自分の予定の時刻より後の予定の時刻は、ほかのジョブの長い実行や、起動したときの実行の間に過ぎることがある。そのジョブは自分の後に順番を待っているだけで、逃していない。
- 順番: ジョブの一覧の最後に置く。同じ予定の時刻のジョブが先に動くので、その結果を見てからpingを送る。
- pingは1回だけ試し、長くても10秒で打ち切る。エラーか、2xxでない状態コードなら、`daily-healthcheck`の実行が失敗になり、`failure`の行が残る。くり返し送らない。
- `?create=1`は使わない。チェックは、Maintainerが1日の期間と猶予の時間で手で作る（[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)の制約）。
- pingキーはシークレットである。`healthchecks.ping_key_file`のファイルから、前後の空白と改行を除いて読む。読めないファイル、空のファイル、中に空白を含むキーは、ファイル名を書いたエラーで`worker`を起動のときに止める（`PSW-SECURITY-001`）。キーに空白があると、すべてのpingが404になるためである。設定のジョブの確認は、シークレットのファイルを読む前に行う。
- `net/http`のエラーはアドレスを含み、アドレスはpingキーを含む。そのエラーをそのままログにも`job_runs`にも残さない。アドレスを除いた原因だけを残し、その中のpingキーも隠す。
- `ping_key_file`がなければ、`daily-healthcheck`はpingを送らずに成功する。`worker`は起動するときに、そのことを1回ログに残す。ローカルの環境とテストは、Healthchecks.ioに届かない。
- 理由: Healthchecks.ioの無料のプランはチェックを20個までしか持てない。ジョブごとにチェックを作ると、ジョブが増えるたびに枠を使う。1つのチェックなら、ジョブを足しても枠は変わらない（[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)でMaintainerが決めた）。
- 理由: 1つのチェックでも、失敗と、動かなかったことの両方がわかる。失敗は`/fail`で、`worker`が止まったか`daily-healthcheck`が動かなかったことは、pingが届かないことで、Healthchecks.ioが知らせる。
- 採らなかった案: ジョブの実行ごとにpingを送る。チェックが1つだと、あとの成功が前の失敗を上書きして見えなくなる。
- 採らなかった案: `internal/core/job`が`internal/platform/healthchecks`を直接呼ぶ。`internal/core/job`は、使うメソッドだけを持つインターフェース`Pinger`を定義し、`cmd/p-switch`がクライアントをつなぐ（[ソースコード全体構成](../../architecture/overview.md)）。
- APIは[Healthchecks.ioのPinging API](https://healthchecks.io/docs/http_api/)で確かめた（2026-12-06）。
