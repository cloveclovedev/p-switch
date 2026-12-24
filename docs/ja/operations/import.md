# インポートの手順

過去のプロダクトのデータベースのダンプを、ホームサーバのp-switchに1回だけ移す手順を書く。要件は[過去のプロダクトのデータのインポート](../requirements/import/index.md)の`PSW-IMPORT-007`と`PSW-IMPORT-010`、設計は[インポートの設計](../designs/import/index.md)の「コマンドは手で1回動かす」と「報告は標準出力に英語で書く」にある。

次の5つの部分を、この順に行う。

1. 実行の前に、口座と資産の定義を登録し、読み替えの表を書く。
2. ダンプと読み替えの表を、ホームサーバに置く。
3. 動いているスタックの1回きりのコンテナで、`import`を動かす。
4. 報告を読む。結び付かないものの一覧が出たら、直してからもう一度動かす。
5. 必要なら2回目を動かし、終わったらファイルを消す。

この手順の名前、パス、値は、どれも作り物である。

## 1. 実行の前に

### 口座と資産の定義を登録する

インポートは、口座と資産の定義を作らない。ダッシュボードの画面で、先に登録する。

| 過去のデータ | 登録するもの | 結び付く条件 |
|---|---|---|
| 保有数量の記録の口座 | 口座 | 過去の口座の名前と同じ表示用の名前か、読み替えの表の値と同じ表示用の名前 |
| 保有数量の記録のコード | 資産の定義 | 過去のコードと同じコード |
| 推定した価格の、推定に使った資産のコード | 資産の定義 | 過去のコードと同じコード |

- 名前とコードは、大文字と小文字を区別して、そのまま比べる。
- 実行の前に、それぞれの資産の定義の価格の単位数を正しく入れる。日本の投資信託は10000である。インポートは、過去の1単位あたりの価格に、実行した時点の価格の単位数を掛けて保存する。実行のあとで価格の単位数を直したときは、3をもう一度動かす。
- 保有数量の記録に結び付かない口座かコードが1つでもあれば、何も保存しない。
- 価格の記録にだけあるコードが結び付かないときは、その価格だけを保存しない。
- 過去の口座の名前とコードが分からなければ、表なしで一度3を動かす。結び付かない名前が1つでもあれば、何も保存せずに、その一覧を出す。
- `import`には、保存せずに確かめるだけの動かし方がない。すべての名前が結び付けば、表なしの1回目でもすべての記録を保存する。

### 読み替えの表を書く

p-switchの口座の表示用の名前が、過去の口座の名前と違うときにだけ、読み替えの表を書く。TOMLのファイルで、表`[accounts]`のキーが過去の口座の名前、値がp-switchの口座の表示用の名前である。

```toml
[accounts]
"Old Example Bank" = "Example Bank"
"Sample Broker (old)" = "Sample Broker"
```

- ほかのキーと空の表示用の名前は断られる。
- 2つの過去の口座の名前を、1つの口座に結び付けることはできない。どちらも見出し`Accounts that match an account that another past name also matches`の一覧に出る。
- 読み替えの表は実際の口座の名前を持つ。リポジトリに置かず、ホームサーバにだけ置く。

## 2. ファイルを置く場所

ダンプと読み替えの表は、ホームサーバの作業用のディレクトリに置く。下の例では`/srv/example/import`である。

```sh
dir=/srv/example/import
mkdir -p "$dir"
chmod 0700 "$dir"
cp /path/to/finance.sql "$dir/dump.sql"
cp /path/to/accounts.toml "$dir/accounts.toml"
chmod 0644 "$dir/dump.sql" "$dir/accounts.toml"
```

- 受け渡し場所`${BACKUP_INBOX_DIR}`には置かない。home-infraのスナップショットに入り、`worker`からも見えるからである。
- 成果物のディレクトリ（`deploy/compose.yaml`のあるところ）にも置かない。デプロイが置き換えるからである。
- ディレクトリをモード0700にして、ホームサーバのほかのユーザーから隠す。
- ファイルはモード0644にする。コンテナはhome-infraが決めたユーザー（`APP_UID`と`APP_GID`）で動き、マウントしたファイルを読むからである。コンテナの中からは、ホストのディレクトリのモードは見えない。

## 3. 実行

home-infraのデプロイの手順と同じ変数とディレクトリで、`deploy/compose.yaml`を動かす。下の`compose`は、そのときの`docker compose`のコマンドである。`web`、`worker`、`postgres`のスタックが動いている間に行う。

```sh
dir=/srv/example/import

# 2つのファイルがあるときにだけ動かす。なければ、Dockerがそのパスにrootのディレクトリを作る
if test -f "$dir/dump.sql" && test -f "$dir/accounts.toml"; then
  compose run --rm --no-deps \
    --volume "$dir/dump.sql:/import/dump.sql:ro" \
    --volume "$dir/accounts.toml:/import/accounts.toml:ro" \
    worker import -accounts /import/accounts.toml /import/dump.sql
else
  echo "error: copy the files of step 2 first" >&2
fi
```

- `worker`のイメージ、ユーザー、設定で、1回きりのコンテナを作る。`worker`と同じく`p_switch_app`で接続し、読み取り専用のルートファイルシステムで動く。
- `--no-deps`は、動いている`postgres`をそのまま使う。
- 2つのファイルは、末尾の`:ro`で読み取り専用でマウントする。
- `--rm`は、終わったコンテナを消す。
- ファイルがなければ、`compose run`を動かさずに`error: copy the files of step 2 first`と出す。2のコピーを確かめる。`docker compose run`の`--volume`は、ないファイルの代わりにホストにディレクトリを作るからである。
- 読み替えの表がなければ、`test -f "$dir/accounts.toml"`と、2つ目の`--volume`と、`-accounts /import/accounts.toml`を除く。
- このコマンドは、`scripts/check-deploy.sh`が架空のダンプで動かすものと同じ形である。

## 4. 報告を読む

報告は、標準出力に英語で出る。報告は実際の数字を持つ。端末で読むだけにして、ファイルに書かない。`>`や`tee`で写さず、どこにも貼らない。標準エラーのログには、口座の名前、コード、数字は出ない。

### 保存できたとき

終了コードは0である。次は作り物の報告である。

```text
Import finished.

Saved:
  holding records: 120
  prices of assets: 96
  rates of the US dollar: 48
  oldest date: 2024-01-06
  newest date: 2025-12-27

Not saved:
  price rows with a fixed source: 10
  other price rows of the yen: 0
  quantity records that a later record of the same date replaced: 2
  price records that a later record of the same date replaced: 1
  rate records that a later record of the same date replaced: 0
  skipped price records: 1
    2024-03-02T09:00:00+09:00 ZZZ: unmatched code
  holding records that an existing row keeps out: 1
    2025-12-27 account id 2, asset id 3: manual record exists
  prices that an existing row keeps out: 0
  rates that an existing row keeps out: 0

Weekly totals (difference = total of p-switch - past total, in yen): 2
  2025-12-20 past 1000000, p-switch 1000000, difference 0
  2025-12-27 past 1200000, p-switch 1199500, difference -500
```

| 部分 | 読み方 |
|---|---|
| `Saved` | 保存した保有記録、資産の価格、米ドルの為替の数と、最も古い日付と最も新しい日付 |
| `Not saved` | 保存しなかった行と、その理由。`unmatched code`の価格を残したいときは、そのコードの資産の定義を登録して、もう一度動かす |
| `Weekly totals` | 過去のプロダクトの週ごとの合計と、p-switchの合計と、その差（円） |

- `manual record exists`と`automatic record exists`は、p-switchにすでにある行を残したことを示す。直すことはない。
- `Weekly totals`の合計と差は、それぞれ1円単位に四捨五入してある。このため、差は、出ている2つの合計の差と1円ずれることがある。
- `Weekly totals`の差が大きい日は、その日の保有記録か価格が足りないかもしれない。比較は保存しない。

### 結び付かないものの一覧が出たとき

何も保存せず、終了コードは1である。次は作り物の一覧である。

```text
Import saved nothing: the quantity records hold names that p-switch does not know.

Accounts that match no account (add the account, or a line to the file of -accounts):
  Old Sample Card

Codes that match no asset definition (add the asset definition):
  YYY
```

| 見出し | すること |
|---|---|
| `Accounts that match no account` | その名前の口座を登録するか、読み替えの表に1行足す |
| `Accounts that match an account that another past name also matches` | 読み替えの表で、それぞれの過去の名前を別の口座に結び付ける |
| `Codes that match no asset definition` | そのコードの資産の定義を登録する |

直したら、3をもう一度動かす。

### ほかのエラーのとき

- ダンプでないファイル、正しくない行、読み替えの表の誤りは、詳しい内容を標準出力に出し、何も保存せず、終了コード1で終わる。内容を直して、3をもう一度動かす。
- 保存のエラーでは`Import failed; run it again. The details: ...`と出て、`...`のところに詳しい内容が続く。そのまま3をもう一度動かす。`worker`が同じ日の価格を同時に保存したときも、このエラーになる。
- 週ごとの合計の比較が失敗すると、`Saved`と`Not saved`のあとに`the comparison of the weekly totals failed`と出て、終了コード1で終わる。記録は保存してある。3をもう一度動かすと、同じ記録を入れ直してから比べる。
- データベースにつながらないときは、標準エラーにだけエラーが出る。スタックが動いていることを確かめて、3をもう一度動かす。

## 5. 2回目の実行とファイルの削除

### 2回目の実行

3のコマンドを、そのままもう一度動かす。たとえば、資産の定義を足したあとである。

- 2回目は、記録方法が`import`の保有記録と価格を消してから、入れ直す。ダンプ、口座、資産の定義、ほかの行が1回目と同じなら、結果も1回目と同じになる。
- 資産の定義を足したり、間に`worker`が価格を保存したりすると、報告の数は変わる。たとえば、`unmatched code`だった価格が保存され、`worker`が保存した日の価格は`prices that an existing row keeps out`に移る。
- 自動取得と手動入力の行は変わらない。

### ファイルを消す

インポートが終わったら、ダンプと読み替えの表を消す。どちらも実際の数字と名前を持つ。

```sh
dir=/srv/example/import
rm -f "$dir/dump.sql" "$dir/accounts.toml"
rmdir "$dir"
```

- `rm -f`は、読み替えの表を書かなかったときにも失敗しない。
- ダンプを写したほかの場所（開発の機械、ダウンロードのディレクトリ）からも消す。
- 報告を写したものがあれば、それも消す。
