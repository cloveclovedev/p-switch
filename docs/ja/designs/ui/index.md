# 画面の見た目の設計

Status: Draft

すべての画面に共通の見た目を決める。テーマ（色、文字、余白、角の丸み）、共通の部品のクラス、ヘッダーとナビゲーションを、`internal/core/page/input.css`と`internal/core/page/layout.html`に置く。

## 要件

- [資産状況の可視化](../../requirements/visualization/index.md)
  - `PSW-VISUALIZATION-009` 保存してあるデータだけで表示する
  - `PSW-VISUALIZATION-010` スマートフォンでの表示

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

余白の単位は`--spacing: 0.25rem`、角の丸みは欄とボタンが`--radius-control`、カードと帯が`--radius-card`である。Tailwindの既定の色も残す。今のテンプレートが`text-red-700`などを使うためである。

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

### ダークモードは今は持たない

画面は`color-scheme: light`を宣言し、明るいテーマだけを持つ。Maintainerが明るいテーマだけを選んだ。色を`@theme`の1か所に置いたので、あとでダークモードを足すときも、このブロックに値を足せば済む。
