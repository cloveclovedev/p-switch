# 画面の見た目の設計

Status: Draft

すべての画面に共通の見た目を決める。テーマ（色、文字、余白、角の丸み）、共通の部品のクラス、ヘッダーとナビゲーションを、`internal/core/page/input.css`と`internal/core/page/layout.html`に置く。ダッシュボードの部分の並びも決める（「ダッシュボードの配置」）。

## 要件

- [資産状況の可視化](../../requirements/visualization/index.md)
  - `PSW-VISUALIZATION-009` 保存してあるデータだけで表示する
  - `PSW-VISUALIZATION-010` スマートフォンでの表示
  - `PSW-VISUALIZATION-002` 評価額の合計と差、`PSW-VISUALIZATION-005` 保有資産の一覧、`PSW-VISUALIZATION-006`、`007`、`011` 警告、`PSW-VISUALIZATION-008` 合計に入らない資産（並びだけ。内容は[評価額の設計](../valuation/index.md)）

## 全体像

[ソースコード全体構成](../../architecture/overview.md)の`internal/core/page`と「画面と静的ファイル」にあたる。

![すべての画面の見た目の出どころ](look.svg)

図の元ファイル: [look.puml](look.puml)

赤い箱が見た目を持つ2つのファイルとそのテストで、赤い矢印は、ブラウザがp-switchのほかのホストから何も読まないことを示す。イメージを作るときに、Tailwind CSSのスタンドアロンCLIが`input.css`とテンプレートのクラスを読み、`app.css`を作る。

## 決めたこと

### テーマは`input.css`の`@theme`に1か所で持つ

色、余白、角の丸み、文字の種類を`@theme`に置く。見た目を変えるときは、このブロックだけを変える。色は16進数で書き、テストが読めるようにする。

| 名前 | 値 | 使う場所 |
|---|---|---|
| `canvas` | `#f8fafc` | 画面の背景（白に近い色） |
| `surface` | `#ffffff` | ヘッダー、表、欄、カードの背景。主のボタンの文字 |
| `ink` | `#1f2937` | 本文の文字 |
| `muted` | `#4b5563` | 補足の文字、表の見出し |
| `line` | `#e5e7eb` | 区切りの線。枠の色の初期値 |
| `control` | `#6b7280` | 欄とボタンの枠 |
| `accent` / `accent-strong` | `#1d4ed8` / `#1e3a8a` | リンク、主のボタン、フォーカスの輪。`-strong`はホバー |
| `error` / `error-strong` / `error-soft` | `#b91c1c` / `#7f1d1d` / `#fef2f2` | エラー、削除のボタン、エラーの背景 |
| `warning` / `warning-soft` | `#92400e` / `#fffbeb` | 警告の帯の文字と背景 |
| `increase` / `decrease` | `#15803d` / `#be123c` | 増えた額と減った額 |

余白の単位は`--spacing: 0.25rem`、角の丸みは欄とボタンが`--radius-control`、カードと帯が`--radius-card`である。Tailwindの既定の色は`input.css`に残るが、今はどのテンプレートも使わない。

- 理由: 見た目の変更を1つのファイルで済ませる。16進数なら、テストが色の組のコントラストを計算できる。
- 採らなかった案: Tailwindの既定の色だけを使う案。値が`oklch()`で、テストで読みにくく、変えるときに全テンプレートを直すことになる。

### コントラストはWCAG 2.2のAAを満たし、テストが確かめる

`internal/core/page/theme_test.go`が`@theme`の色を読み、文字と背景の組が4.5:1以上、欄の枠とフォーカスの輪が背景に対して3:1以上であることを確かめる。リンク、ボタン、欄、`summary`には、`:focus-visible`で`accent`の2pxの輪を付ける。

### 文字はシステムのフォントで、ほかのホストから何も読まない

`--font-sans`は`system-ui`とOSの日本語のフォントの名前を並べる。Webフォントを使わない。`input.css`、`layout.html`、`internal/`のすべてのテンプレートは、`http:`、`https:`、`@font-face`を書かない。インラインのSVGの名前空間（`xmlns="http://www.w3.org/2000/svg"`）は読み込みでないので許す。テストがこれを確かめる（`PSW-VISUALIZATION-009`）。

日本語の文章の基本のルール（`text-autospace`、行の折り返しなど）は`@layer base`にそのまま残す。日本語と英数字のあいだに空白を打たない。

### 共通の部品のクラスは`@layer components`に`@apply`で持つ

長いクラスの並びを、部品ごとに1つのクラスにする。テンプレートは部品の名前を書く。要素に書いたユーティリティのクラスが、部品のクラスより優先する。

| クラス | 部品 |
|---|---|
| `data-table` | 表。見出しと行の区切り線 |
| `label` / `field` | 欄の名前と、入力の欄・選択の欄 |
| `button` / `button-primary` / `button-danger` | ボタン（普通、主、削除） |
| `link` | リンク。`a`の基本の見た目と同じ |
| `message` / `error` | お知らせとエラーの箱 |
| `warning-band` | 警告の帯 |
| `card` | カード |

表のクラスを`table`にしないのは、Tailwindのユーティリティ`table`（`display: table`）と重なるためである。

- 理由: 同じ並びを全画面のテンプレートに書くと、見た目を変えるときに全ファイルを直すことになる。CSSに置けば、`input.css`だけを直せば済む。
- 採らなかった案: 共通のテンプレート（`{{template "button"}}`など）に並びを置く案。部品ごとに引数の形を決める必要があり、フォームの属性を渡しにくい。

### ヘッダーはJavaScriptなしで折り返す

`layout.html`のヘッダーは、`p-switch`へのリンクと5つのリンク（口座、資産の定義、手動入力、価格、実行の記録）を`flex-wrap`で並べる。スマートフォンの幅では、リンクが次の行に折り返し、横にスクロールしない（`PSW-VISUALIZATION-010`）。本文は`max-w-6xl`で中央に置く。

- 採らなかった案: `<details>`のメニュー。リンクが5つで、折り返せば2行に収まる。

### ダッシュボードの配置

ダッシュボード（`internal/dashboard/templates/dashboard.html`）は、警告、合計と差、推移、配分、保有資産の一覧の順に並べる。Maintainerが読む順である。内容、要素のid、URL、文言は変えない。

![ダッシュボードの並び（コンピューターの幅とスマートフォンの幅）](dashboard-layout.svg)

図の元ファイル: [dashboard-layout.puml](dashboard-layout.puml)

赤い箱が、コンピューターの幅での`dashboard.html`の各部分である。右はスマートフォンの幅で、同じ順に縦に積む。

| 順 | 部分 | コンピューターの幅 | スマートフォンの幅 |
|---|---|---|---|
| 1 | 警告（`#warnings`） | `warning-band`の帯。警告があるときだけ | 同じ |
| 2 | 合計（`#total`）と2つの差 | 大きな数字のカードの横に、差の小さなカードを2つ（`md`以上）。差は`lg`以上で2列、`md`以上`lg`未満で縦に積む | 合計の下に差のカードを積む（`sm`以上では差が2列） |
| - | 合計に入らない資産（`#left-out`） | 合計のすぐ下の`message`の箱 | 同じ |
| 3 | 推移の図（`#trend-chart`） | 全幅のカードの中。期間のリンクはその上 | 同じ |
| 4 | 配分の3つの表 | 1つずつカードに入れ、3列に並べる（`lg`以上） | 縦に積む |
| 5 | 保有資産の一覧（`#holdings`） | 見出しの後の`<details>`の中。最初は閉じ、`summary`の「一覧を開く」で開く | 同じ |

- 差は、増えたら`increase`の色、減ったら`decrease`の色で出す。数字の符号（`+`、`-`）も残すので、色だけで区別しない。`change`の`Direction`が向きを持ち、`changeOf`が円に丸めた差の符号から決める。丸めて`0円`になる差と、出せない差には、向きの色を付けない。テストは`data-direction`の属性で向きを確かめる。
- 配分の表の評価額と、出せた差の金額は折り返さない（`whitespace-nowrap`）。狭い列では`円`や最後の桁だけが次の行に落ち、別の数字に見えるためである。差のカードが狭くなる`md`以上`lg`未満では、差のカードを縦に積む。
- `card`の枠と余白は`#trend-chart`の外側の要素に付け、`#trend-chart`には余白を付けない。`trend-chart.js`は`#trend-chart`の`clientWidth`を図の幅にし、`clientWidth`は余白を含むためである。
- 見出し「今日の保有資産」は`<details>`の前に置き、`summary`に入れない。`summary`はボタンとして読まれ、中の見出しをスクリーンリーダーが見出しとして扱わないことがあるためである。
- 理由: 警告は、どの数字を信じないかを先に伝える。毎日見る合計と差は、その次に大きく出す。保有資産の一覧は長く、毎日は読まないので、開いたときだけ出す。
- 採らなかった案: 保有資産の一覧を最初から開く。スマートフォンでは配分の後に長い一覧が続き、ページが長くなる。

スクリーンショット（`scripts/sample.sh`の作った値）は、`screenshots/dashboard-wide.png`（1280px）と`screenshots/dashboard-phone.png`（390px）である。あとの変更は、同じ名前のファイルを置き換える。

### ダークモードは今は持たない

画面は`color-scheme: light`を宣言し、明るいテーマだけを持つ。Maintainerが明るいテーマだけを選んだ。色を`@theme`の1か所に置いたので、あとでダークモードを足すときも、このブロックに値を足せば済む。
