# 復元の手順

ダンプ`p-switch.dump`から、空のPostgreSQLにp-switchのデータを戻す手順を書く。要件は[バックアップと復元](../requirements/backup/index.md)の`PSW-BACKUP-002`、設計は[デプロイの設計](../designs/deploy/index.md)の「復元は空のPostgreSQLに、表を持つ`p_switch`で行う」にある。

## 3つの場合

| 場合 | ダンプ | 戻す先 |
|---|---|---|
| 1. ホームサーバのデータベースを失った | 受け渡し場所の`p-switch.dump`か、home-infraのスナップショットの中の`p-switch.dump` | ホームサーバの空のPostgreSQL |
| 2. 開発の機械で確かめる | ホームサーバから写した`p-switch.dump` | ローカルの構成の空のPostgreSQL |
| 3. 前のバージョンに戻す（スキーマが前のバージョンと両立しない） | `releases/<version>/pre-deploy/`の`p-switch.dump` | ホームサーバの空のPostgreSQL |

どの場合も、次の5つの手順をこの順に行う。

1. 空の`postgres`を起動する。
2. ロール`p_switch_app`をパスワードなしで作る。
3. 表を持つ`p_switch`として、`pg_restore --no-owner --exit-on-error --single-transaction`で戻す。
4. `migrate`を動かす。新しく当てるマイグレーションはなく、`p_switch_app`のパスワードを設定する。
5. `web`と`worker`を起動する。

- 2が要る理由: ダンプは`p_switch_app`への`GRANT`を持つ。ロールはサーバー全体のものでダンプに入らないので、先に作る。
- `--no-owner`の理由: 表の持ち主を、戻すユーザー`p_switch`にする。
- `--single-transaction`の理由: 失敗したら何も戻さずに止まる。もう一度1からやり直せる。
- 2と3のコマンドは、テスト`internal/backup/restore_test.go`が使い捨てのPostgreSQLで動かすものと同じである。

## 注意

- `worker`の毎日のジョブと`export`は、受け渡し場所の`p-switch.dump`を置き換える。そのため、ホームサーバでは最初に`worker`を止め、戻すダンプを受け渡し場所の外に写す。手順は、その写しを戻す。
- 1は今のデータベースのボリュームを消す。今のデータベースのダンプも残したいときは、戻すダンプを写したあとで`export`を動かし、そのダンプも受け渡し場所の外に写す。
- 受け渡し場所のダンプはモード0600である。読めるユーザーで読む。
- ダンプにはp-switchのデータがすべて入る。写したダンプは、使い終えたら消す。

## 場合1: ホームサーバで、受け渡し場所かスナップショットから戻す

home-infraのデプロイの手順と同じ変数とディレクトリで、`deploy/compose.yaml`を動かす。下の`compose`は、そのときの`docker compose`のコマンドである。`source`は戻すダンプのパス、`dump`は受け渡し場所の外の写しのパスで、例は作り物である。

```sh
source=/srv/example/backup-inbox/p-switch.dump
dump=/srv/example/restore/p-switch.dump

# 0. workerを止め、戻すダンプを受け渡し場所の外に写す
compose stop worker
cp "$source" "$dump"

# 1. 空のpostgresを起動する
compose down --volumes
compose up --detach --wait postgres

# 2. p_switch_appをパスワードなしで作る
compose exec -T postgres psql --username=p_switch --dbname=p_switch --set=ON_ERROR_STOP=1 --command='CREATE ROLE p_switch_app LOGIN'

# 3. p_switchとして戻す
compose exec -T postgres pg_restore --no-owner --exit-on-error --single-transaction --username=p_switch --dbname=p_switch < "$dump"

# 4. migrateを動かす
compose --profile ops run --rm migrate

# 5. webとworkerを起動する
compose up --detach --wait
```

スナップショットから戻すときは、home-infraの手順でスナップショットの中の`p-switch.dump`を取り出し、そのパスを`source`にする。

## 場合2: 開発の機械で、ローカルの構成に戻す

リポジトリのいちばん上で動かす。`project`は、`scripts/up.sh`が表示したプロジェクトの名前である。`scripts/up.sh`を一度動かし、イメージとパスワードのファイルを作っておく。ローカルの構成のデータは消える。

```sh
project=p-switch-example
dump=/tmp/example/p-switch.dump
compose() { docker compose --project-name "$project" --file compose.yaml "$@"; }

# 1. 空のpostgresを起動する
compose down --volumes
compose up --detach --wait postgres

# 2. p_switch_appをパスワードなしで作る
compose exec -T postgres psql --username=p_switch --dbname=p_switch --set=ON_ERROR_STOP=1 --command='CREATE ROLE p_switch_app LOGIN'

# 3. p_switchとして戻す
compose exec -T postgres pg_restore --no-owner --exit-on-error --single-transaction --username=p_switch --dbname=p_switch < "$dump"

# 4と5. migrateを動かしてから、webとworkerを起動する
scripts/up.sh
```

`scripts/up.sh`が表示したダッシュボードのアドレスを開き、戻したデータが見えることを確かめる。

## 場合3: 前のバージョンに戻す

新しいバージョンのマイグレーションが、前のバージョンの`web`と`worker`と両立しないときに使う。両立するなら、データベースはそのままで、前のバージョンのイメージに戻すだけでよい（`PSW-DEPLOY-005`）。

1. home-infraのデプロイの手順で、`P_SWITCH_IMAGE`と`P_SWITCH_MIGRATE_IMAGE`を前のバージョンのイメージにする。
2. `source`を、新しいバージョンのデプロイの直前に取った`releases/<version>/pre-deploy/p-switch.dump`にする。`<version>`は新しいバージョンである。
3. 場合1の0から5を、前のバージョンのイメージで行う。4の`migrate`は前のバージョンのもので、ダンプと同じマイグレーションまでを持つ。

- デプロイのあとに入れたデータは戻らない。必要なら、0のあとで新しいバージョンの`export`でダンプを取り、受け渡し場所の外に写しておく。
