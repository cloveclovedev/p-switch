# デプロイの設計

Status: Draft

p-switchをホームサーバで動かすための決めごとを書く。今は、PostgreSQLの2つのデータベースのユーザーと、マイグレーションのレビューで確かめることを書く。

## 要件

- [セキュリティ](../../requirements/security/index.md)
  - `PSW-SECURITY-007` 表を変えられないデータベースのユーザーでつなぐ（データベースのユーザーと権限の部分）
- [デプロイ](../../requirements/deploy/index.md)
  - `PSW-DEPLOY-005` 前のバージョンと両立するマイグレーション

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/core/database/schema`にあたる。スキーマを1か所に置く理由とマイグレーションの作り方は、[口座と資産の定義の設計](../asset/index.md)の「スキーマはSQLで書き、マイグレーションはAtlasで作る」に書く。

![PostgreSQLの2つのデータベースのユーザー](database-users.svg)

図の元ファイル: [database-users.puml](database-users.puml)

赤い箱が、表の行だけを読み書きできるデータベースのユーザー`p_switch_app`である。`web`と`worker`は、今はまだ`p_switch`でつなぐ。`p_switch_app`でつなぐのは、あとのissueで行う。

## 決めたこと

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
- マイグレーションはパスワードを持たない。パスワードを決めるのは、あとのissueのデプロイの手順である。パスワードのないロールは、パスワードで認証する接続ではつなげない。
- テストでは、`databasetest.AppUser`が作り物のパスワードを渡し、そのユーザーの接続の設定を返す。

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

## 未決事項

- `p_switch_app`のパスワードを、新しいデータベースと既にあるローカルのボリュームでどう設定するか。あとのissueで決める。
