# デプロイの設計

Status: Draft

p-switchをホームサーバで動かすための決めごとを書く。今は、本番のComposeファイルと、PostgreSQLの2つのデータベースのユーザーと、`p_switch_app`のパスワードの設定と、マイグレーションのレビューで確かめることと、ダンプの取り方と、復元の仕方と、毎日のダンプで失うデータの最大を書く。

## 要件

- [セキュリティ](../../requirements/security/index.md)
  - `PSW-SECURITY-001` シークレットはファイルで受け取る（本番のComposeファイルとイメージの部分）
  - `PSW-SECURITY-002` tailnetの中からだけ開く（本番のComposeファイルの部分）
  - `PSW-SECURITY-006` コンテナの権限を絞る
  - `PSW-SECURITY-007` 表を変えられないデータベースのユーザーでつなぐ（データベースのユーザーと権限、`web`と`worker`の接続の部分）
- [デプロイ](../../requirements/deploy/index.md)
  - `PSW-DEPLOY-001` イメージはCIで作る（本番のComposeファイルの部分）
  - `PSW-DEPLOY-002` マイグレーションを先に適用する（本番のComposeファイルの`migrate`の部分）
  - `PSW-DEPLOY-005` 前のバージョンと両立するマイグレーション
  - `PSW-DEPLOY-006` home-infraが決めたユーザーで動く
- [バックアップと復元](../../requirements/backup/index.md)
  - `PSW-BACKUP-001` 毎日のダンプ（ダンプを書く処理と、デプロイの直前の`p-switch export`と、毎日のジョブ`dump-database`の部分）
  - `PSW-BACKUP-002` 復元できる
  - `PSW-BACKUP-003` 失うデータは最大1日分

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/core/database/schema`にあたる。スキーマを1か所に置く理由とマイグレーションの作り方は、[口座と資産の定義の設計](../asset/index.md)の「スキーマはSQLで書き、マイグレーションはAtlasで作る」に書く。

![PostgreSQLの2つのデータベースのユーザー](database-users.svg)

図の元ファイル: [database-users.puml](database-users.puml)

赤い箱が、表の行だけを読み書きできるデータベースのユーザー`p_switch_app`である。`web`と`worker`は`p_switch_app`でつなぎ、`migrate`だけが`p_switch`でつなぐ。

## 決めたこと

### 本番のComposeファイルは`deploy/compose.yaml`に置き、home-infraの決まりに従う

![本番のComposeファイル](production-compose.svg)

図の元ファイル: [production-compose.puml](production-compose.puml)

赤い箱が、`deploy/compose.yaml`が書くComposeのプロジェクトである。home-infraのデプロイの手順が、成果物の中のこのファイルで動かす。ローカルの構成の`compose.yaml`は、`PSW-DEPLOY-004`のために残す。

| サービス | イメージ | プロファイル | シークレット | 受け渡し場所 |
|---|---|---|---|---|
| `postgres` | `postgres:18`をタグとダイジェストで | なし | `postgres_password` | なし |
| `migrate` | `${P_SWITCH_MIGRATE_IMAGE}` | `ops` | `postgres_password`、`postgres_app_password` | なし |
| `web` | `${P_SWITCH_IMAGE}` | なし | `postgres_app_password` | なし |
| `worker` | `${P_SWITCH_IMAGE}` | なし | `postgres_app_password`、`healthchecks_ping_key` | `/backup-inbox` |
| `export` | `${P_SWITCH_IMAGE}` | `ops` | `postgres_app_password` | `/backup-inbox` |

- 変数はhome-infraが決める。`P_SWITCH_IMAGE`と`P_SWITCH_MIGRATE_IMAGE`（CIが作ったイメージ）、`APP_UID`と`APP_GID`、`APP_SECRETS_DIR`、`BACKUP_INBOX_DIR`、`WEB_CGROUP_PARENT`である。`WEB_CGROUP_PARENT`のほかは、なければComposeがエラーで止まる（`${...:?}`）。
- p-switchのイメージは`pull_policy: never`で、レジストリから取らない。すべてのサービスに`cgroup_parent: ${WEB_CGROUP_PARENT:-}`を付ける。
- プロジェクト、ネットワーク、ボリュームの名前を書かない。ホストのポートを開かない。`web`だけが外部のネットワーク`edge`に別名`p-switch-web`で入り、8080で待つ。PostgreSQLはプロジェクトの既定のネットワークにだけいる。
- `migrate`と`export`はプロファイル`ops`に入れ、`docker compose up`では起動しない。home-infraが`docker compose --profile ops run --rm migrate`と`export`を動かす。初めてのデプロイではスタックが動いていないので、`migrate`は`postgres`が正常になるまで待つ。`web`と`worker`は`migrate`を待たない。`ops`のサービスに依存すると、プロファイルなしの`up`が動かないからである。
- `web`、`worker`、`migrate`、`export`は`user: "${APP_UID}:${APP_GID}"`、`read_only: true`、`cap_drop: [ALL]`、`security_opt: [no-new-privileges:true]`で動き、`/tmp`だけを`tmpfs`にする。`postgres`には`user:`を付けない。
- 受け渡し場所`${BACKUP_INBOX_DIR}`は、`worker`と`export`だけに`/backup-inbox`としてマウントし、`P_SWITCH_BACKUP_INBOX_DIR`で渡す。`worker`は`P_SWITCH_HEALTHCHECKS_PING_KEY_FILE`でping keyのファイルを受け取る。
- `stop_grace_period`と、`worker`の`restart: on-failure:3`は、ローカルの構成に合わせる。本番では、`postgres`と`web`に`restart: unless-stopped`を足す。ローカルの構成の`postgres`と`web`には`restart`がない。
- 受け渡し場所は長い書き方でマウントし、`create_host_path: false`にする。ディレクトリがなければ、Dockerが`root`のディレクトリを作らずに、起動が失敗する。
- イメージは、どのUIDとGIDでも動く。ホームディレクトリを使わず、書くのは`/tmp`の`tmpfs`と受け渡し場所だけである。`Dockerfile.migrate`は、設定ファイルをビルドの段でモード0644にしてから足す。Atlasのイメージにはシェルがなく、`COPY --chmod`はディレクトリ`config`のモードも0644にして、`root`でないユーザーが開けなくなるからである。
- 理由: home-infraの[個人のプロダクトのデプロイ](https://github.com/mkuri/home-infra/blob/main/docs/designs/host/app-deployment.md)の決まりに合わせる。
- `scripts/check-deploy.sh`が、開発の機械でこのファイルを確かめる。2つのイメージを作り、作り物のシークレット、一時的な受け渡し場所、どのイメージも知らないUIDとGIDで動かす。`migrate`を動かし、スタックを起動し、ネットワーク`edge`から`p-switch-web:8080`の`/readyz`を読む。最初の`dump-database`の成功と`export`のダンプを確かめ、作ったものをすべて消す。確認のスタックは外に出られない。`edge`と既定のネットワークを`internal`にするので、作り物のping keyでpingを送らない。

### データベースのユーザーは、表を持つ`p_switch`と、行だけを扱う`p_switch_app`の2つにする

| データベースのユーザー | 使うもの | 権限 |
|---|---|---|
| `p_switch` | `migrate` | PostgreSQLのイメージが作るユーザー。表とシーケンスを持ち、作り変える |
| `p_switch_app` | `web`、`worker` | `LOGIN`。スーパーユーザーでなく、`CREATEDB`と`CREATEROLE`を持たない。スキーマ`public`の`USAGE`、すべての表の`SELECT`、`INSERT`、`UPDATE`、`DELETE`、すべてのシーケンスの`USAGE`と`SELECT`だけを持つ。表を持たない |

- 理由: `PSW-SECURITY-007`のとおり、`web`が壊れても表を消せないようにする。表を持たないユーザーは、`DROP TABLE`と`ALTER TABLE`を断られる。PostgreSQL 15からは、スキーマ`public`の`CREATE`を全員が持たないので、`CREATE TABLE`も断られる。
- `TRUNCATE`、`REFERENCES`、`TRIGGER`は渡さない。行の読み書きに要らない。
- 一時的な表（`CREATE TEMP TABLE`）は作れるままにする。PostgreSQLは、データベースの`TEMPORARY`を初めから全員に渡している。一時的な表は1つの接続の中だけにあり、p-switchの表を変えない。
- 採らなかった案: `web`と`worker`に別々のユーザーを作る。どちらも同じ表の行を読み書きするので、分けても権限は同じになる。

### ロールと権限は、手で書いたマイグレーションで作る

マイグレーション`*_app_user.sql`が、ロール`p_switch_app`を作り、権限を渡す。`schema.sql`の最後にも同じ文を置く。

- 理由: Atlas Community Editionは、ロールと権限を読まずに捨てる。`atlas migrate diff`では作れないので、`atlas migrate new`で空のファイルを作って手で書き、`atlas migrate hash`で`atlas.sum`を更新した。
- 理由: スキーマが同じことを確かめるテストは、`pg_dump --schema-only`の出力を比べる。その出力には権限が出るので、`schema.sql`にも同じ文が要る。`atlas migrate diff`は、`schema.sql`のこの部分を無視する。
- ロールはデータベースではなくサーバー全体のものなので、ロールがなければ作る（`DO`の中の`IF NOT EXISTS`）。同じサーバーの別のデータベースに同じマイグレーションを当てても、失敗しない。
- そのあとの`ALTER ROLE`が、ロールの属性（`LOGIN`、`NOSUPERUSER`、`NOCREATEDB`、`NOCREATEROLE`）を決め直す。前からあったロールがほかの属性を持っていても、マイグレーションのあとは設計のとおりになる。`ALTER ROLE`と`GRANT`は、何度当てても同じ結果になる。
- マイグレーションはパスワードを持たない。パスワードは、マイグレーションのあとに`migrate`が設定する（次の節）。パスワードのないロールは、パスワードで認証する接続ではつなげない。
- テストでは、`databasetest.AppUser`が作り物のパスワードを渡し、そのユーザーの接続の設定を返す。

### `web`と`worker`は`p_switch_app`でつなぎ、そのパスワードだけを受け取る

`config/p-switch.toml`の`[database]`は、ユーザー`p_switch_app`と、ファイル`/run/secrets/postgres_app_password`を指す。`[migrate]`の`app_user`と`app_password_file`と同じである。

| シークレット | 受け取るサービス |
|---|---|
| `postgres_password`（`p_switch`のパスワード） | `postgres`、`migrate` |
| `postgres_app_password`（`p_switch_app`のパスワード） | `migrate`、`web`、`worker`、`export` |

- 理由: `PSW-SECURITY-007`のとおり、表を作り変えるユーザーは`migrate`だけが使う。`web`と`worker`が`p_switch`のパスワードを持たなければ、表を消すことはできない。
- テストが、コミットした設定ファイルのユーザーでつなぎ、`DROP TABLE`が断られることを確かめる。
- テストでは、`databasetest.StartMigrated`が`p_switch_app`の設定を返す。機能のデータベースのテストは、`web`と`worker`と同じ権限で動く。表を変えるテストは、`databasetest.StartMigratedOwner`で表を持つユーザーの設定を名前で求める。
- 既にあるボリュームでも、手順は変わらない。`migrate`が毎回`p_switch_app`のパスワードを設定してから、`web`と`worker`が起動する。

### `p_switch_app`のパスワードは、`migrate`が毎回シークレットのファイルから設定する

`migrate`サービスのエントリーポイントは`p-switch migrate`である。次の3つを順に行い、1つが失敗したら、残りを行わずに0以外のコードで終わる。

1. `atlas migrate apply --env local`を子のプロセスとして動かす。Atlasは`atlas.hcl`の環境で、表を持つ`p_switch`としてつなぐ。
2. `p_switch`としてつなぎ、`p_switch_app`のパスワードを`/run/secrets/postgres_app_password`のファイルから設定する。
3. `p_switch_app`に、スキーマ`atlas_schema_revisions`の`USAGE`と、その表の`SELECT`を渡す。`p_switch_app`のダンプにも、当てたマイグレーションの記録が入る。

設定は`config/p-switch.toml`の`[migrate]`にある（`user`、`password_file`、`app_user`、`app_password_file`）。接続先は`[database]`のホスト、ポート、データベース名、`ssl_mode`を使う。`app_user`が`user`と同じならエラーにする。表を持つユーザーのパスワードが変わり、次の`migrate`でAtlasがつなげなくなるからである。

Atlasは`atlas.hcl`の接続先を使い、2と3は設定ファイルの接続先を使う。テストが、`atlas.hcl`のユーザー、ホスト、ポート、データベース名、パスワードのファイルを、コミットした設定ファイルと比べる。`atlas.hcl`がAtlasの記録のスキーマを変えていないことも確かめる。

| 場合 | `p_switch_app`がパスワードを得る流れ |
|---|---|
| 新しいデータベース | 1でマイグレーション`*_app_user.sql`がパスワードのないロールを作り、2でファイルのパスワードが付く |
| 既にあるボリューム | 1は当てていないマイグレーションだけを当てる。2がファイルのパスワードで、前のパスワードを置き換える |

- 理由: パスワードをマイグレーションに書くと、gitとデータベースの記録に残る。`migrate`は表を持つユーザーを使う唯一のサービスで、どちらの場合も必ず動くので、毎回設定する。ファイルを変えて`migrate`を動かせば、パスワードが変わる。
- 2の文は`ALTER ROLE p_switch_app PASSWORD '<検証子>'`である。検証子は、プロセスが`crypto/pbkdf2`で計算したSCRAM-SHA-256の形（`SCRAM-SHA-256$4096:<ソルト>$<StoredKey>:<ServerKey>`）で、ソルトは毎回乱数で作る。PostgreSQLはこの形の値をそのまま保存する。パスワードそのものは、文にも、ログにも、引数にも、環境変数にも入らない。
- PostgreSQLはパスワードをSASLprepで正規化する。ASCIIのパスワードは変わらないので、検証子は印字できるASCIIのパスワードだけを受け付け、ほかの文字はエラーにする。`scripts/up.sh`が作るパスワードは16進数である。
- ローカルの構成では、`scripts/up.sh`が`.local/postgres-app-password`を最初のパスワードと同じように乱数で作る。このファイルは既にあるボリュームでもなくしてよい。次の`migrate`が新しいファイルのパスワードを設定する。`web`と`worker`はパスワードを起動したときにだけ読むので、ファイルを新しく作ったとき、`scripts/up.sh`は最後に`web`と`worker`を作り直して起動し直す。
- Atlasのイメージ（`arigaio/atlas`）にはシェルがなく、Atlasは`/atlas`にある。`Dockerfile.migrate`は、ビルドの段で作った`p-switch`のバイナリと設定ファイルをAtlasのイメージに足す。イメージはパスワードを持たず、Composeが実行時にシークレットをマウントする。
- 採らなかった案: パスワードを`psql`の`\password`や平文の`ALTER ROLE ... PASSWORD '<パスワード>'`で設定する。平文の文は、PostgreSQLのログや`pg_stat_activity`にパスワードを残しうる。

### あとから作る表にも、同じ権限が付く

`ALTER DEFAULT PRIVILEGES IN SCHEMA public`で、表とシーケンスに同じ権限を渡す。ロールの名前は書かない。

- 理由: ロールの名前を書かないと、この文を実行したユーザー、つまりマイグレーションのユーザーが、あとで作る表とシーケンスに付く。あとのマイグレーションが`GRANT`を忘れても、`p_switch_app`は新しい表を使える。
- 採らなかった案: マイグレーションのたびに`GRANT ... ON ALL TABLES`を書く。書き忘れると、デプロイしたあとで`web`が新しい表を読めない。

### マイグレーションのレビューでは、前のバージョンと両立するかを確かめる

マイグレーションのレビューでは、`PSW-DEPLOY-005`のとおり、次を確かめる。

- 前のバージョンの`web`と`worker`が使う表と列を消していない。
- 前のバージョンの`web`と`worker`が使う表と列の名前を変えていない。
- 前のバージョンの`web`と`worker`のデータベースのユーザーから、権限を取り上げていない。

表や列を消すことと名前を変えることは、それを使うバージョンがなくなってから、別のマイグレーションで行う。

- 理由: デプロイの手順は、マイグレーションを先に当ててから`web`と`worker`を入れ替える。そのあいだと、前のバージョンに戻したときに、前のバージョンが新しいスキーマで動く必要がある。
- 権限を取り上げると、前のバージョンは表があっても読めない。そのため、権限も表と列と同じに扱う。

### ダンプは`p-switch export`と毎日のジョブが同じ1つの関数で書く

![1回のダンプの流れ](dump.svg)

図の元ファイル: [dump.puml](dump.puml)

赤い箱が、書き終えたダンプを受け渡し場所に現す名前の変更である。`internal/backup`の`Dump`が1回のダンプを書く。`p-switch export`は`Dump`を1回呼び、成功すれば0、失敗すれば1で終わる。デプロイの直前のダンプは`p-switch export`で取る。毎日のジョブも同じ`Dump`を呼ぶ。

- `pg_dump -Fc --compress=0`を、`[database]`のユーザー（`p_switch_app`）で動かす。ユーザーは`--username`で渡す。名前のないUIDで動くコンテナには、既定のユーザーがないからである。
- 受け渡し場所は`[backup]`の`inbox_dir`で、既定の値はない。`P_SWITCH_BACKUP_INBOX_DIR`が上書きする。設定がなければ、`p-switch export`は`backup.inbox_dir`を名指しして失敗し、どこにも書かない。毎日のジョブの動きは、次の節に書く。
- `pg_dump`は受け渡し場所に`p-switch.dump.partial`を書き、成功したら同じディレクトリで`p-switch.dump`に名前を変える。同じファイルシステムの中の名前の変更なので、`p-switch.dump`は前のダンプか、書き終えたダンプのどちらかである。home-infraは`*.partial`をスナップショットに入れない。
- 始める前に、前の実行が残した`.partial`を消す。失敗した実行は自分の`.partial`を消し、前の`p-switch.dump`をそのまま残す。
- 1回の実行は、受け渡し場所のディレクトリそのものに排他のロック（`flock`）をかけ、待たずに取る。ほかの実行がロックを持っていれば、何も書かずに失敗する。`p-switch export`と毎日のジョブが重なっても、書きかけの`.partial`が`p-switch.dump`にならない。ロックはファイルを足さないので、受け渡し場所にはダンプだけが残る。
- `.partial`は`pg_dump`の前にモード0600で作る。`pg_dump`はファイルを切り詰めてもモードを変えないので、`p-switch.dump`もほかのユーザーには読めない。
- `pg_dump`の1回の接続は10秒まで（`PGCONNECT_TIMEOUT`）とする。答えないホストで、実行が止まり続けないためである。
- `ssl_mode`が`verify-full`なら、`PGSSLROOTCERT=system`でシステムのルート証明書を使う。pgxと同じ証明書で確かめるためである。libpqの既定（`~/.postgresql/root.crt`）はホームディレクトリが要る。libpqは`system`を`verify-full`でしか認めないので、`verify-ca`ではダンプを始めずに失敗する（[libpqの接続の設定](https://www.postgresql.org/docs/18/libpq-connect.html#LIBPQ-CONNECT-SSLROOTCERT)）。
- パスワードは、新しい一時ディレクトリに書いたパスファイル（`PGPASSFILE`、モード0600）だけで`pg_dump`に渡す。引数にも`PGPASSWORD`にも入れない。`pg_dump`に渡す環境変数はこの節に書いたものだけで、p-switchのプロセスの環境変数は渡さない。一時ディレクトリは実行の終わりに消す。
- `Dockerfile`の最後の段に、PostgreSQLのクライアントのメジャーバージョン18（Alpineの`postgresql18-client`）を足す。`pg_dump`のメジャーバージョンはサーバ（`postgres:18`）より古くてはならない。
- ダンプが書くのは、受け渡し場所と一時ディレクトリだけである。本番のComposeファイルでは、一時ディレクトリは`tmpfs`の`/tmp`になる。
- テストは、`postgres:18`のイメージの`pg_dump`と`pg_restore`をコンテナで動かす。そのコンテナは読み取り専用のファイルシステムで、テストのUIDで動く。`internal/backup/backuptest`がその`pg_dump`を用意し、`internal/backup`と`cmd/p-switch`のテストが使う。`pg_dump`のパスは`cmd/p-switch`が`Dump`に渡す。
- 理由: 実装が1つなら、デプロイの直前のダンプと毎日のダンプは同じ形になる（`PSW-BACKUP-001`の2つめの`test`）。
- 採らなかった案: `pg_dump`の出力をp-switchのプロセスで受けてファイルに書く。`--file`で`pg_dump`が直接書くほうが、コードが短い。

### 毎日のジョブ`dump-database`は02:30に動き、10分で打ち切る

`worker`のジョブ`dump-database`が、`Dump`を1日に1回呼ぶ。ジョブの一覧と待ち方は[workerの共通の動作の設計](../worker/index.md)に書く。

| 項目 | 決めたこと |
|---|---|
| 予定の時刻 | `config/p-switch.toml`の`[worker.jobs.dump-database]`で`02:30`（`Asia/Tokyo`） |
| 一覧の中の位置 | 一覧の最初。同じ時に始まるジョブ（`worker`の起動のときの、止まっていた間のジョブなど）の中では、価格のジョブより前に動く。前に始まったジョブがまだ動いていれば、ダンプはその終わりを待つ |
| 結果の通知 | 07:00の`daily-healthcheck`が、02:30の実行の結果を送る |
| 1回の上限 | 10分。上限を過ぎた実行は失敗になり、`Dump`が`.partial`を消す |
| `backup.inbox_dir`がない | 何も書かずに成功する。`worker`は起動するときに、そのことを1回ログに残す |
| 失敗 | `job_runs`に`failure`の行が残る。`daily-healthcheck`が`/fail`のpingで知らせる |

- 02:45より前に終わる理由: 02:30に始めた実行は、上限の10分で02:40に止まる。`pg_dump`は終了の合図（`SIGTERM`）のあと、長くても5秒で止められる。`job_runs`への記録も10秒までである。すべて足しても02:41より前に終わり、02:45に間に合う。home-infraのスナップショットの03:00までは、19分より多く残る。
- リポジトリの設定では、02:30から06:15までほかのジョブがない。ほかのジョブが`dump-database`を待たせることはない。
- `backup.inbox_dir`がないときに成功にする理由: テストとローカルの環境に受け渡し場所はない。失敗にすると、`daily-healthcheck`が毎日失敗を知らせてしまう。ほかの場所には書かない。
- 新しいHealthchecks.ioのチェックは足さない。`daily-healthcheck`が、失敗した実行と逃した予定の時刻の両方を知らせる。
- `worker`が02:30に止まっていたら、起動したときに止まっていた間のジョブとして1回動く。ダンプが26時間より古くなれば、home-infraのスナップショットが失敗して知らせる。

### 復元は空のPostgreSQLに、表を持つ`p_switch`で行う

手順は[復元の手順](../../operations/restore.md)に書く。受け渡し場所かスナップショットから戻す場合、開発の機械に戻す場合、前のバージョンに戻す場合のどれも、次の順に行う。

1. 空の`postgres`を起動する。
2. ロール`p_switch_app`をパスワードなしで作る（`CREATE ROLE p_switch_app LOGIN`）。
3. `p_switch`として、`pg_restore --no-owner --exit-on-error --single-transaction`で戻す。
4. `migrate`を動かす。新しく当てるマイグレーションはなく、`p_switch_app`のパスワードを設定する。
5. `web`と`worker`を起動する。

- 2が要る理由: ダンプは`p_switch_app`への`GRANT`と、`p_switch`のあとから作る表への`ALTER DEFAULT PRIVILEGES`を持つ。ロールはサーバー全体のものでダンプに入らないので、戻す前に作る。パスワードは4で`migrate`が付ける。
- `--no-owner`の理由: 表の持ち主を、戻すユーザー`p_switch`にする。ダンプの中の持ち主の名前に頼らない。
- `--single-transaction`の理由: 途中で失敗したら何も残らず、1からやり直せる。
- 2と3は`postgres`のコンテナの中で動かす。コンテナの中のソケットの接続はパスワードが要らないので、手順はパスワードのファイルを読まない。
- ダンプはAtlasの記録（スキーマ`atlas_schema_revisions`）も持つ。そのため、4の`migrate`は当てたマイグレーションを当て直さない。
- `internal/backup`のテストが、すべての表とAtlasの記録の表に作り物の行を入れてダンプを取り、使い捨てのPostgreSQLに2と3で戻す。システムのスキーマのほかのすべての表の行と値、すべてのシーケンスの値が同じであることを確かめる。`p_switch_app`があとから作った表も読み書きでき、戻したあとも`p_switch_app`でダンプを取れることも確かめる。手順の文書の場合1と2が同じコマンドを持つことも確かめる。
- ホームサーバでは、最初に`worker`を止め、戻すダンプを受け渡し場所の外に写す。`worker`の毎日のジョブと`export`が、受け渡し場所の`p-switch.dump`を置き換えるからである。

### 失うデータの最大（`PSW-BACKUP-003`の分析）

![02:30のダンプと03:00のスナップショット](backup-timeline.svg)

図の元ファイル: [backup-timeline.puml](backup-timeline.puml)

赤い箱が、データベースだけが持つ行の期間である。`pg_dump`は始めた時点のデータを書くので、ダンプは02:30のデータを持つ。

| 失ったもの | 復元に使うもの | 失うデータの最大 |
|---|---|---|
| データベースだけ | 受け渡し場所の`p-switch.dump` | 最後のダンプの02:30から失った時点まで。ダンプの間隔が1日なので、1日 |
| データベースと受け渡し場所（03:00から翌日の02:30まで） | home-infraのスナップショット | 同じ日の02:30のダンプを持つので、1日 |
| データベースと受け渡し場所（02:30から03:00まで） | 前の日のスナップショット | 前の日の02:30から失った時点まで。1日と30分 |

- ダンプもスナップショットも1日に1回なので、失うデータはふつう1日分である。
- 最後の行だけ、02:30のダンプがスナップショットに入る前の30分のぶん、1日を超える。この30分は、ダンプの時刻とスナップショットの時刻の差である。
- 失敗したダンプは、前の`p-switch.dump`を残す。そのため、失うデータは失敗した日の数だけ1日ずつ増える。`daily-healthcheck`とhome-infraの26時間の確認が、その日のうちに知らせる。
- Maintainerは、この分析をそのまま認めた（プルリクエスト#185）。失うデータはふつう1日で、02:30から03:00までにデータベースと受け渡し場所を両方失うときは1日と30分である。

## 未決事項

なし
