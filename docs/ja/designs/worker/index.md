# workerの共通の動作の設計

Status: Draft

`worker`がすべてのジョブに共通して行うことを決める。今は、実行の記録を保存するテーブル`job_runs`、実行の記録の画面、予定の時刻にジョブを動かすこと、実行の記録を書くことを書く。止まっていた間のジョブ、ジョブの途中の終了の合図、Healthchecks.ioへの通知はまだ書かない。

## 要件

- [workerの共通の動作](../../requirements/worker/index.md)
  - `PSW-WORKER-001` 予定の時刻にジョブを動かす
  - `PSW-WORKER-003` 実行の記録（テーブル、制約、記録を書くこと）
- [監視](../../requirements/monitor/index.md)
  - `PSW-MONITOR-001` 実行の記録を画面で見る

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

図の箱は`internal/core/job`の待つ部分と動かす部分である。赤い箱が、この変更で加えた、ジョブが返ってから`job_runs`に1行を足す部分である。

## 決めたこと

### 1行は、終わった1回の実行を表す

`job_runs`の1行は、ジョブの終わった1回の実行である。動いている途中の実行には行がない。`worker`は実行が終わってから、開始時刻、終了時刻、結果をそろえて1行を足す。

- 理由: 行を足すのが終わってからなので、終了時刻と結果が欠けた行がない。そのため`failure_reason`のほかの列を`NOT NULL`にできる。
- 理由: 終了の合図で止めた実行は記録しない（[issue #89](https://github.com/cloveclovedev/p-switch/issues/89)の制約）。途中の実行に行がなければ、止めたときに消す行も、半端な行も残らない。
- 止まったまま終わらない実行と、実行の途中で`worker`が落ちた実行にも行がない。実行の記録の画面は、その前に終わった実行を出す。そのようなジョブは、Healthchecks.ioが`/start`のpingと猶予の時間で見つける（`PSW-MONITOR-002`）。
- 採らなかった案: 開始したときに行を足し、終わったときに更新する。動いている途中の行が、終わった実行と区別できない状態で残る。止まっていた間のジョブを探すときに、その行を除く規則が要る。

### 実行の記録の規則も、PostgreSQLの制約で守る

`failure_reason`のほかの列は`NOT NULL`である。

| 列 | 型 | 制約 |
|---|---|---|
| `id` | `bigint` | `GENERATED ALWAYS AS IDENTITY`、主キー |
| `job_name` | `text` | 空でない（`job_runs_job_name_not_empty`） |
| `started_at` | `timestamptz` | 実行を始めた時刻。`infinity`と`-infinity`でない（`job_runs_times_finite`） |
| `ended_at` | `timestamptz` | 実行が終わった時刻。`started_at`より前でない（`job_runs_ended_at_not_before_started_at`）、`infinity`と`-infinity`でない（`job_runs_times_finite`） |
| `result` | `text` | `success`（成功）か`failure`（失敗）（`job_runs_result_check`） |
| `failure_reason` | `text` | 失敗の理由。`failure`のときだけ持つ（`job_runs_failure_reason_items`）。空でなく、`unicode.White_Space`の文字だけでもない（`job_runs_failure_reason_not_empty`） |

`(job_name, started_at)`に索引`job_runs_job_name_started_at_idx`を置く。

- 理由: [技術要素](../../requirements/technology.md)が整合性をPostgreSQLの制約で守ると決めている。
- 理由: 時刻は[技術要素](../../requirements/technology.md)のとおり`TIMESTAMPTZ`で持つ。開始と終了が同じ時刻の実行は認める。時計の精度によっては、短いジョブの開始と終了が同じ値になる。
- `worker`は終了時刻を`startedAt.Add(time.Since(startedAt))`で決める。`time.Since`は単調な時計を使うので、実行の途中でNTPが時計を戻しても、終了時刻は開始時刻より前にならない。`time.Now()`で決めると、そのときに制約が記録を断り、終わった実行に行が残らない。
- 理由: `TIMESTAMPTZ`は`infinity`と`-infinity`も持てる。`started_at`が`infinity`の行は、索引の中でいつもそのジョブの最後の実行になり、画面にはない時刻が出る。Goの`time.Time`はこの値を持てないので、SQLを直接書いたときだけ入る。
- 理由: 成功には理由がなく、失敗には必ず理由がある。失敗の理由が空か空白だけだと、画面と通知で原因がわからない。空白の文字は、口座の名前の制約`accounts_name_trimmed`と同じ一覧で`btrim`に渡す。
- 理由: 索引は、ジョブごとに最後の実行を探す問い合わせのためである。止まっていた間のジョブを探すときに使う。実行の記録の画面の問い合わせには使えない（下の「実行の記録の画面は、ジョブごとに最後に始めた実行だけを出す」）。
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

ジョブは`job.Job`で、名前と`func(context.Context) error`を持つ。`cmd/p-switch`の`workerJobs`がジョブの一覧を返す。今は本物のジョブがないので、一覧は空である。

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
- 終了の合図を受けたら、待つのをやめて返る。ジョブが動いていれば、ジョブが返るのを待つ。ジョブの`context`も終わる。ジョブの途中で止めることと、その実行の扱いは、まだ決めない（`PSW-DEPLOY-003`）。

- 理由: [技術要素](../../requirements/technology.md)のとおり、`worker`は1つだけ動き、ジョブは1日に数回なので、ジョブキューも外のcronも使わない。
- 理由: Goのタイマーは単調な時計で進む。単調な時計は、ホストのスリープの間は進まず、NTPなどで実時間の時計が進んでも追わない。予定の時刻までの全体を1つのタイマーで待つと、ジョブはその分だけ遅れて動く。1分ごとに起きて実時間の時計を確かめるので、遅れは長くても1分である。実時間の時計が戻ったときは、起きたときに確かめるので、早く動かない。
- 理由: `worker`のサービスには再起動の設定がない。1つのジョブのpanicで`worker`が止まると、ほかのジョブも動かなくなる。ジョブが別のgoroutineで起こしたpanicは受けられない。
- 理由: 過ぎた予定の時刻ごとに動かすと、長いジョブのあとに同じジョブが続けて何度も動く。ジョブは2回動いても安全で（[技術要素](../../requirements/technology.md)）、1回で最新の状態になる。
- 理由: 時刻にはインターフェースを置かない（[技術要素](../../requirements/technology.md)）。テストは`testing/synctest`のフェイクの時計で3日を進め、各予定の時刻に1回だけ動くことを確かめる。フェイクの時計は実時間の時計とタイマーを分けられないので、1回の待ちが1分以下であることは、デバッグのログで確かめる。テストのタイムゾーンはUTCでない`Asia/Tokyo`である。
- 夏時間の切り替えで、ない時刻と2回ある時刻は、`time.Date`が選ぶ時刻に動く。`Asia/Tokyo`には夏時間がない。
- 採らなかった案: 起動した時刻ちょうどの予定も動かす。起動したときの扱いは、止まっていた間のジョブ（`PSW-WORKER-002`）で決める。

### ジョブが返ってから、`job_runs`に1行を足す

`cmd/p-switch`の`worker`は、接続したデータベースの`job.Store`を`Schedule.Run`に渡す。`Schedule.Run`は、ジョブが返るたびに`Store.Record`で1行を足す。`INSERT`は1つで、トランザクションは使わない。

| 列 | 書く値 |
|---|---|
| `job_name` | ジョブの名前 |
| `started_at` | ジョブを呼ぶ前の`time.Now()` |
| `ended_at` | ジョブが返ったあとの`startedAt.Add(time.Since(startedAt))` |
| `result` | ジョブが`nil`を返したら`success`、エラーを返したかpanicしたら`failure` |
| `failure_reason` | `failure`のときだけ、エラーの文字列。panicは`panic: `で始まる。NULの文字と正しくないUTF-8は`U+FFFD`に置き換える |

- 理由: 行を足すのはジョブが返ってからなので、動いている途中の実行には行がない（上の「1行は、終わった1回の実行を表す」）。
- エラーの文字列のNULの文字（`0x00`）と、UTF-8として正しくないバイト列は、それぞれ`U+FFFD`に置き換える。PostgreSQLの`text`は両方を断るので、そのままでは失敗した実行の行が残らない。外部のサービスの応答をそのまま含むエラーでも、行が残る。
- 置き換えたあとのエラーの文字列が空か、`unicode.White_Space`の文字だけのときは、`failure_reason`に`error with no text`を書く。制約`job_runs_failure_reason_not_empty`が空の理由を断り、失敗した実行の行が残らなくなるのを防ぐ。
- `INSERT`が失敗したら、ログの`job run not recorded`にジョブの名前とエラーを残し、次のジョブを待つ。記録の失敗で`worker`は止まらない。その実行の行は残らない。
- 1回の`INSERT`は長くても10秒で打ち切る。PostgreSQLが応答しなくても、次のジョブが待ち続けない。
- `INSERT`はジョブと同じ`context`で動く。ジョブの途中で終了の合図を受けると、`INSERT`は失敗し、行は残らない。この実行の扱いは、まだ決めない（`PSW-DEPLOY-003`）。
- 理由: テストは2つに分ける。行の中身は、Testcontainersの本物のPostgreSQLで、1回の実行と記録をする関数を呼んで確かめる。`testing/synctest`のフェイクの時計の中ではPostgreSQLにつなげないので、閉じたデータベースで`INSERT`を必ず失敗させ、次のジョブが動くことを確かめる。データベースにはインターフェースを置かない（[技術要素](../../requirements/technology.md)）。
