# workerの共通の動作の設計

Status: Draft

`worker`がすべてのジョブに共通して行うことを決める。今は、実行の記録を保存するテーブル`job_runs`と、実行の記録の画面を書く。記録を書くコード、予定の時刻、止まっていた間のジョブ、終了の合図はまだ書かない。

## 要件

- [workerの共通の動作](../../requirements/worker/index.md)
  - `PSW-WORKER-003` 実行の記録（テーブルと制約）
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
