# workerの共通の動作の設計

Status: Draft

`worker`がすべてのジョブに共通して行うことを決める。今は、実行の記録を保存するテーブル`job_runs`を書く。記録を書くコードと読むコード、予定の時刻、止まっていた間のジョブ、終了の合図はまだ書かない。

## 要件

- [workerの共通の動作](../../requirements/worker/index.md)
  - `PSW-WORKER-003` 実行の記録（テーブルと制約）

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/core/database/schema`にあたる。スキーマを1か所に置く理由とマイグレーションの作り方は、[口座と資産の定義の設計](../asset/index.md)の「スキーマはSQLで書き、マイグレーションはAtlasで作る」に書く。

![workerと実行の記録のテーブル](job-runs.svg)

図の元ファイル: [job-runs.puml](job-runs.puml)

赤い箱がこの変更で加えたテーブル`job_runs`である。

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
- 理由: 索引は、ジョブごとに最後の実行を探す問い合わせのためである。止まっていた間のジョブを探すときと、実行の記録の画面で使う。
- 採らなかった案: `job_name`を設定のジョブの一覧で`CHECK`する。ジョブを足すたびにマイグレーションが要る。知らないジョブの名前は設定の読み込みが断る。
- 採らなかった案: `result`をPostgreSQLの`ENUM`にする。口座の`update_method`と同じ理由で`CHECK`にする。
