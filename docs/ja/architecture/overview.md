# ソースコード全体構成

p-switchのコードの全体構成である。機能ごとの設計文書の全体構成は、このページを指す。

このページには[技術要素](../requirements/technology.md)の「コードの構成の方針」で決まっている層と依存の向き、今あるパッケージを書く。まだないパッケージは作るときに追記する。

## 層と依存の向き

![層と依存の向き](overview.svg)

図の元ファイル: [overview.puml](overview.puml)

- 依存は、図の矢印の向きにだけ持つ。`internal/core/`と`internal/platform/`は、機能のパッケージを知らない
- バイナリは`cmd/p-switch`の1つで、プロセスをサブコマンドで選ぶ。サブコマンドは`web`と`worker`である
- `web`と`worker`は、同じイメージから起動する別のプロセスである。PostgreSQLを通してだけやりとりし、互いを直接呼ばない
- 機能のパッケージは、外部のサービス（暗号資産取引所、価格の情報源）を、自分の中に定義したインターフェースを通して呼ぶ。`internal/platform/`のパッケージがそれを実装し、`cmd/`でつなぐ
- 提供元の型は`internal/platform/`の中で止め、`domain.go`には持ち込まない

## パッケージ

| パッケージ | 役割 | 設計 |
|---|---|---|
| `cmd/p-switch` | サブコマンドで選んだプロセスの起動。`main.go`で依存を組み立て、引数で渡す。終了シグナルを受け取り、`context`で止める | なし |
| `internal/<機能>/` | 1つの機能。下のファイルに分ける | なし |
| `internal/asset` | 口座と資産の定義の画面。口座の一覧、登録、編集と、資産の定義の一覧、登録のルートを自分でmuxに足す。表示用の名前の前後の空白を除き、空の名前、ほかの口座と同じ名前、一覧にない更新方法を断る。資産の定義では、コードを大文字にし、ほかの定義と同じコード、一覧にない資産の種類、価格の取得方法に要る項目の欠けを断る | [口座と資産の定義](../designs/asset/index.md) |
| `internal/dashboard` | ダッシュボードの画面。今は`handler.go`とテンプレートだけを持ち、データを読まず、データがないことを表示する | なし |
| `internal/core/` | 機能をまたいで使う、提供元に依らないもの。設定、ログ、HTTPサーバ、データベースの接続、ジョブの実行など | なし |
| `internal/core/config` | 設定ファイル（TOML）の読み込みと検証。設定ファイルの中身が正しくなければ、ファイル名と問題をエラーで返す | なし |
| `internal/core/httpserver` | HTTPサーバの起動と停止。`context`が終わったら新しい接続を断り、受け付けたリクエストの完了を待つ。上限の時間を過ぎたら、残りのリクエストを取り消して接続を閉じ、ハンドラーの終了を最大2秒待って止まる。それでも終わらないハンドラーがあれば、警告をログに残して止まる。`context`が終わる前にサーバが失敗したら、すぐに残りのリクエストを取り消して接続を閉じ、同じようにハンドラーの終了を待ってから、そのエラーを返す | なし |
| `internal/core/health` | ヘルスチェックのハンドラー。`/livez`と`/readyz`を持つ。`/readyz`が使うPostgreSQLへの接続の確認を関数で受け取り、`internal/core/database`を知らない | なし |
| `internal/core/page` | 画面に共通のレイアウト。機能のテンプレートをレイアウトの中に描画する。描画に失敗したら、途中までの画面を返さずに500を返し、原因をログに残す。静的ファイルを`/static/`で返す。機能のパッケージを知らない | なし |
| `internal/core/database` | PostgreSQLの接続。パスワードをファイルから読み、pgxの`stdlib`ドライバーで`*sql.DB`を開く。開くだけでは接続しない。1回の接続にかける時間の上限を引数で受け取る | なし |
| `internal/core/database/schema` | PostgreSQLのスキーマ。`schema.sql`を正とし、Atlasで作ったマイグレーションのファイルと`atlas.sum`を`migrations/`に置く。どちらも`embed`で持つ | [口座と資産の定義](../designs/asset/index.md) |
| `internal/core/database/databasetest` | テストだけが使う。Testcontainersで使い捨てのPostgreSQLを立てる。コミットしたマイグレーションを適用したPostgreSQLも立てる | なし |
| `internal/platform/` | 機能をまたいで使う、提供元ごとのもの。Binanceなど | なし |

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

## プロセスの動き

`web`は`/`でダッシュボードを返す。ダッシュボードはPostgreSQLに接続できなくても表示する。`/accounts`からの口座の画面は、PostgreSQLに読み書きする。PostgreSQLに接続できなければ500を返し、原因をログに残す。

`web`は、ほかのサイトの画面からブラウザが送った書き込みのリクエストを断り、403を返す。断ったリクエストは、どのルートにも届かず、データを変えない。`webHandler`が、すべてのルートを標準ライブラリの`http.CrossOriginProtection`で包む。

- `GET`、`HEAD`、`OPTIONS`は、ほかのサイトからでも通す。この3つのメソッドでデータを変えるルートは置かない
- `Sec-Fetch-Site`があれば、`same-origin`と`none`だけを通す。`same-site`も断るので、同じサイトの別のホスト（ホームサーバのほかのサービスなど）からの書き込みも断る
- `Sec-Fetch-Site`がなければ、`Origin`のホストとポートを`Host`と比べ、同じときだけ通す。どちらの見出しもないリクエストは、ブラウザ以外からのものとして通す
- ブラウザは`Sec-Fetch-Site`を安全なオリジン（HTTPSか`localhost`）にだけ送る。そのため、HTTPで受けるリバースプロキシは、ブラウザが送った`Host`をそのまま`web`に渡す。`Host`を書き換えると、p-switchの画面からの書き込みも403になる
- 信頼するオリジンと、確かめないパスは足さない

`web`は起動するときにPostgreSQLへ接続しない。PostgreSQLがなくても起動し、`/livez`は成功を返す。パスワードファイルが読めなければ起動しない。`/readyz`は2秒以内にPostgreSQLへ接続できれば200を、できなければ503を返す。503の本文に原因は書かず、ログに残す。接続元が先にリクエストを終えたときは、ログに残さない。データベースへの接続は同時に4つまで開き、1回の接続は2秒で打ち切る。応答しない接続が残っても、PostgreSQLが戻れば`/readyz`は回復する。HTTPサーバが止まったあとに、データベースを閉じる。

`worker`は今はジョブを持たない。起動したら10秒以内にPostgreSQLへ接続できることを確かめ、終了シグナルを待ち、接続を閉じて止まる。接続できなければ、0以外のコードで終わる。

## 画面と静的ファイル

画面のテンプレートは次の場所に置き、`embed`でバイナリに入れる。

| 場所 | 中身 |
|---|---|
| `internal/core/page/layout.html` | 画面に共通のレイアウト |
| `internal/<機能>/templates/` | 機能の画面のテンプレート。レイアウトの中に入る`content`を定義する |

静的ファイルは`internal/core/page/static/`に置き、`embed`でバイナリに入れる。`web`は`/static/`で返す。ディレクトリの一覧と、パスに`.`で始まる名前を含むファイルは返さない。応答には中身のハッシュの`ETag`と`Cache-Control: no-cache`を付け、ファイルが変わったかをブラウザに毎回確かめさせる。

gitに入れていないファイルがイメージに入らないように、`.dockerignore`で`static/`を除く。ここにファイルをコミットするときは、`.dockerignore`に例外を1行足す。例外がなければテストが失敗する。

| 場所 | 中身 |
|---|---|
| `internal/core/page/input.css` | CSSの元のファイル。Tailwind CSSのスタンドアロンCLIが`internal/`のテンプレートで使われているクラスを読み、`app.css`を作る。すべての画面に効く日本語の文章の基本のルールを`@layer base`に持つ |
| `internal/core/page/static/app.css` | 画面のCSS。イメージを作るときに生成し、gitには入れない。イメージの外で`app.css`を作らずにビルドすると、CSSのない画面になる |
| `internal/core/page/static/.gitkeep` | `app.css`がなくても`go build`が通るように置く |

## イメージ

アプリのイメージは`Dockerfile`で1つだけ作り、`web`と`worker`がサブコマンドを変えて使う。マイグレーションのイメージは`Dockerfile.migrate`で別に作る（「ローカルの構成」の`migrate`）。最後の段のイメージはAlpine Linuxで、`root`でないユーザーで動かす。設定ファイルは`-config`を指定しなくても見つかる場所に入れる。

| `Dockerfile`の段 | 作るもの |
|---|---|
| `css` | `app.css`。決めたバージョンのTailwind CSSのスタンドアロンCLIを取得し、`amd64`と`arm64`のそれぞれのSHA-256を確かめてから使う。Node.jsは使わない |
| `build` | `app.css`を入れた静的リンクのバイナリ |
| 最後の段 | バイナリ、設定ファイル、`ca-certificates`、`tzdata`を持つイメージ |

## ローカルの構成

![ローカルの構成](local-stack.svg)

図の元ファイル: [local-stack.puml](local-stack.puml)

ローカルの構成は`compose.yaml`に書き、`scripts/up.sh`で起動する。`scripts/up.sh`は、PostgreSQLのパスワードがなければ乱数で作り、イメージを作る。次に`postgres`を起動し、`migrate`を単独で動かし、最後にすべてのサービスを起動する。`/readyz`が成功するまで30秒まで待って、ダッシュボードのアドレスを表示する。

| サービス | 中身 |
|---|---|
| `postgres` | `postgres:18`。データを名前付きボリュームに置く。ポートを公開しない |
| `migrate` | `Dockerfile.migrate`で作るAtlasのイメージ（`arigaio/atlas:1.4.2-community`）。`postgres`が正常になってから、まだ適用していないマイグレーションを`migrate apply`で1回だけ適用して終わる。イメージはマイグレーションのファイルと`atlas.hcl`を持つ |
| `web` | イメージを作り、`web`を動かす。`127.0.0.1`のポートだけを公開し、番号はDockerが選ぶ。`migrate`が0で終わってから起動する |
| `worker` | `web`と同じイメージで`worker`を動かす。`migrate`が0で終わってから起動する |

`migrate`が失敗したら、`scripts/up.sh`はエラーで終わる。止まっていた`web`と`worker`は起動しない。`migrate`はComposeが`web`と`worker`を作り直す前に動くので、動いていた`web`と`worker`は、イメージが変わっていても前のまま動き続ける。

複数のworktreeが互いに干渉しないように、Composeのプロジェクト名を`p-switch-<ブランチ名>`にし、`compose.yaml`にはプロジェクト、ネットワーク、ボリュームの名前を書かない。プロジェクト名は小文字にし、`a-z0-9-`以外の文字を`-`に置き換える。ブランチのないdetached HEADでは、ブランチ名の代わりに`detached-<worktreeのパスの短いハッシュ>`を使う。

`scripts/up.sh`は次のときに、何も変えずにエラーで止まる。

- 同じプロジェクト名のコンテナが別のディレクトリのものである
- パスワードのファイルがないのに、そのプロジェクトのボリュームがある

同じプロジェクト名になるブランチは、コンテナ、ボリューム、パスワードを共有する。大文字と小文字だけ、または`_`、`-`、`.`、`/`などの文字だけが違うブランチ名は、同じプロジェクト名になる。

パスワードは`.local/postgres-password`に置き、gitにもイメージにも入れない。Composeのシークレットとして4つのサービスに渡す。`migrate`は`atlas.hcl`の`file()`でシークレットのファイルを読み、`web`と`worker`と同じように末尾の改行を`chomp()`で除き、`urlescape()`で接続のURLに入れる。`urlescape()`は空白を`+`にするので、空白を含むパスワードでは接続できない。`scripts/up.sh`が作るパスワードは16進数である。パスワードを引数にも環境変数にも持たない。Linuxでは、マウントしたファイルの権限がホストとコンテナで同じになる。そのため、コンテナのユーザーが読めるようにファイルを`0644`にし、ホストのほかのユーザーから守るためにディレクトリを`0700`にする。

## 決まってから追記すること

次のことは、まだ決まっていないので、このページに書いていない。決まったときに、上の図と表に足す。

| 書くこと | 決まるとき |
|---|---|
| 機能のパッケージの名前と数 | 要件のカテゴリを決め、最初の設計文書を書くとき |
| `internal/core/`と`internal/platform/`の下の、まだないパッケージ | そのパッケージを最初に使う機能を書くとき |
| 各パッケージの設計文書へのリンク | 設計文書を書いたとき |
