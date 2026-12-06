# ドキュメントサイトの設計

Status: Approved

要件文書、設計文書、要件の進捗を載せたサイトを、どこでビルドし、どこから配り、誰が開けるかを決める。

## 要件

- [ドキュメントサイト](../../requirements/docs/index.md)
  - `PSW-DOCS-001` ドキュメントサイトはtailnetの中からだけ開く
  - `PSW-DOCS-002` ドキュメントサイトは自動で更新される

## 全体像

この設計は、[ソースコード全体構成](../../architecture/overview.md)のGoのパッケージにはあたらない。関わるのは、このリポジトリのGitHub Actionsのワークフローと、home-infraである。サイトのテンプレートは、ワークフローが`cumin-trace site`でcumin-traceのバイナリから`.cumin-trace/site/`に書き出す。

![ドキュメントサイトのビルドと配信](docs-site-flow.svg)

図の元ファイル: [docs-site-flow.puml](docs-site-flow.puml)

## 決めたこと

### ホームサーバのCaddyから、tailnetの中にだけ配る

サイトは、ホームサーバのCaddyが静的なファイルとして配る。開けるのは、tailnetの中の端末だけである。

- 理由: p-switchの画面と同じ「tailnetの中からだけ開く」に揃う。文書をホームサーバの外に置かず、新しく信頼する相手が増えない。home-infraのサイトが、同じAstro + Starlightのサイトを同じCaddyから配っていて、仕組みがすでにある。
- 採らなかった案: Cloudflare Workersの静的アセットとCloudflare Access。GitHub Actionsから直接デプロイでき、ホームサーバの側に置くものがないので、日々の管理はこちらが軽い。tailnetの外からも読める。採らなかったのは、文書がCloudflareに載ることと、アクセス制限の設定という別の管理の対象が増えることのためである。ホームサーバが長く止まるようになったら、この案を見直す。
- 採らなかった案: GitHub Pages。サイトを非公開で配れるのは、GitHub Enterprise Cloudを使う組織だけである（[GitHubの文書](https://docs.github.com/en/pages/getting-started-with-github-pages/changing-the-visibility-of-your-github-pages-site)）。

### ドキュメントサイトは、アプリとは別のホスト名にする

サイトは、p-switchの画面とは別のホスト名`docs.p-switch.home.mkuri.dev`で配る。画面のホスト名は`p-switch.home.mkuri.dev`を見込む。サイトの`base`は`/`のままにする。

- 理由: 画面より先に、文書だけを配り始められる。サイトのURLにパスの前置きが要らず、`.cumin-trace.toml`の設定が増えない。
- 理由: ホスト名の`home`は、ホームサーバで動いていることを示す。home-infraのほかのアプリ（`<アプリ>.home.mkuri.dev`）と同じ並びにする。
- 採らなかった案: 画面のホスト名の下の`/docs`。Caddyの1つのサイトの定義に、アプリへの受け渡しと静的なファイルの配信が混ざる。画面のルーティングが`/docs`を避ける必要も出る。

### ビルドはGitHub Actionsで行い、ホームサーバは出来上がったファイルを取るだけにする

今ある`cumin-trace site`のワークフローが、`main`へのpushのたびと1日に1回、サイトをビルドする。このワークフローに、ビルドしたファイルをアーティファクトとして置く手順を足す。ホームサーバは、最も新しい成功した実行のアーティファクトを取ってきて配る。

アーティファクトは`site`という名前で置き、7日で消えるようにする。ビルドは1日に1回なので、前のバージョンに戻すには1週間分で足りる。

- 理由: ワークフローは、すでに`cumin-trace trace`とビルドを行っている。ホームサーバにNode.js、`cumin-trace`、ビルド用のクローンを置かずに済み、ホームサーバで壊れるものが減る。
- 採らなかった案: home-infraのサイトと同じように、ホームサーバでビルドする。ホームサーバに、ビルド用のイメージ、クローン、issueを読むトークンが要る。home-infraのサイトは、GitHub Actionsのワークフローを持たないのでこの形にしている。p-switchは、ワークフローがすでにある。
- 採らなかった案: ビルドしたサイトをコンテナのイメージにして、GHCRに置く。進み具合を新しくするために毎日ビルドするので、ダイジェストで決めたイメージを毎日入れ替えることになる。

### 新しいバージョンへの切り替えは、home-infraのサイトと同じにする

ホームサーバは、取ってきたファイルを`releases/<時刻>-<コミット>/`に置き、入口のページがあることを確かめてから、`current`のシンボリックリンクを向け直す。途中で失敗したら、`current`は前のバージョンを指したままにする。

- 理由: home-infraのサイトで動いている形であり、同じスクリプトの作りを使い回せる。失敗しても、前のバージョンを配り続ける（PSW-DOCS-002）。

### このリポジトリとhome-infraの分担

| 持つもの | リポジトリ |
|---|---|
| ビルドのワークフロー、アーティファクト | p-switch |
| アーティファクトを取るスクリプトとタイマー、トークンの保管、Caddyのサイトの定義、DNSのレコード、失敗の知らせ | home-infra |

- 理由: リバースプロキシ、シークレットの届け方、監視はhome-infraが持つ、という[技術要素](../../requirements/technology.md)の分け方に合わせる。

## 未決事項

- アーティファクトを取るトークンの権限。fine-grainedのpersonal access tokenで、対象を`mkuri/p-switch`だけにし、Actionsの読み取りだけを付ければ足りる見込みである。[アーティファクトのAPIの文書](https://docs.github.com/en/rest/actions/artifacts)で読めたのは、classicのトークンには`repo`のスコープが要ることだけである。実装のときに確かめる
- ホームサーバが取りに行く間隔。home-infraのサイトと同じ1時間ごとを見込む
