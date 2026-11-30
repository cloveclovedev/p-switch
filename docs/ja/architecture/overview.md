# ソースコード全体構成

p-switchのコードの全体構成である。機能ごとの設計文書の全体構成は、このページを指す。

このページには、[技術要素](../requirements/technology.md)の「コードの構成の方針」で決まっている層と依存の向き、今あるパッケージを書く。まだないパッケージは、作るときに追記する。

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
| `internal/<機能>/` | 1つの機能。下の4つのファイルに分ける | なし |
| `internal/core/` | 機能をまたいで使う、提供元に依らないもの。設定、ログ、HTTPサーバ、データベースの接続、ジョブの実行など | なし |
| `internal/core/config` | 設定ファイル（TOML）の読み込みと検証。設定ファイルの中身が正しくなければ、ファイル名と問題をエラーで返す | なし |
| `internal/core/httpserver` | HTTPサーバの起動と停止。`context`が終わったら、新しい接続を断り、受け付けたリクエストの完了を待つ。上限の時間を過ぎたら、残りのリクエストを取り消して止まる | なし |
| `internal/core/health` | ヘルスチェックのハンドラー。`/livez`と`/readyz`を持つ。`/readyz`が使うPostgreSQLへの接続の確認は、関数で受け取り、`internal/core/database`を知らない | なし |
| `internal/core/database` | PostgreSQLの接続。パスワードをファイルから読み、pgxの`stdlib`ドライバーで`*sql.DB`を開く。開くだけでは接続しない | なし |
| `internal/core/database/databasetest` | テストだけが使う。Testcontainersで使い捨てのPostgreSQLを立てる | なし |
| `internal/platform/` | 機能をまたいで使う、提供元ごとのもの。Binanceなど | なし |

設定ファイルは`config/p-switch.toml`である。シークレットは書かない。`web`と`worker`は`-config`で指定されたファイルを読み、指定がなければ、作業ディレクトリから見た`config/p-switch.toml`を読む。

デプロイ先で変わる次の値だけ、環境変数で上書きする。PostgreSQLのパスワードそのものは、設定にも環境変数にも持たない。pgxはほかの`PG*`の環境変数（`PGSERVICE`、`PGOPTIONS`など）も読むので、p-switchのプロセスには渡さない。

| 環境変数 | 上書きする設定 |
|---|---|
| `P_SWITCH_DATABASE_HOST` | `[database]`の`host` |
| `P_SWITCH_DATABASE_PASSWORD_FILE` | `[database]`の`password_file` |

`web`は、起動するときにPostgreSQLへ接続しない。PostgreSQLがなくても起動し、`/livez`は成功を返す。パスワードファイルが読めなければ起動しない。`/readyz`は2秒以内にPostgreSQLへ接続できれば200を、できなければ503を返す。503の本文に原因は書かず、ログに残す。HTTPサーバが止まったあとに、データベースを閉じる。

`worker`は、今はジョブを持たない。起動したら10秒以内にPostgreSQLへ接続できることを確かめ、終了シグナルを待ち、接続を閉じて止まる。接続できなければ、0以外のコードで終わる。

機能のパッケージの中は、役割ごとのファイルに分ける。

| ファイル | 役割 |
|---|---|
| `domain.go` | 型と、外部に触れない計算の規則 |
| `service.go` | ユースケースの手順。規則を呼び、データベースと外部のサービスをつなぐ |
| `store.go` | PostgreSQLの読み書き。SQLはここだけに書く |
| `handler.go` | HTTPの受け口。入力を読み、`service.go`を呼び、画面を返す。`worker`だけが使う機能には置かない |

## 決まってから追記すること

次のことは、まだ決まっていないので、このページに書いていない。決まったときに、上の図と表に足す。

| 書くこと | 決まるとき |
|---|---|
| 機能のパッケージの名前と数 | 要件のカテゴリを決め、最初の設計文書を書くとき |
| `internal/core/`と`internal/platform/`の下の、まだないパッケージ | そのパッケージを最初に使う機能を書くとき |
| 各パッケージの設計文書へのリンク | 設計文書を書いたとき |
| スキーマとマイグレーション、テンプレート、静的ファイルを置くディレクトリ | そのファイルを最初に置くとき |
