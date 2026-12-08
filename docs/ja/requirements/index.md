# 要求と要件

<!-- このプロダクトの名前を入れ、このページが要求と要件をまとめたものであることを1文で書く。 -->

## 全体

- [要求仕様書](overview.md): 解決したい課題、目的、指標、登場人物、範囲外、フェーズ
- [技術要素](technology.md): 使う技術と、選んだ理由
- [用語集](glossary.md): 語の意味と、使わない言い方
- [バックログ](backlog.md): 今のバージョンには入れないが、あとで取り入れたいこと
- [ソースコード全体構成](../architecture/overview.md): パッケージと、その役割と設計

## カテゴリごとの要件

IDの接頭辞は `PSW` である。カテゴリごとにディレクトリを分け、要件のページ (`index.md`) と図を置く。

<!-- カテゴリを足すときは、.cumin-trace.toml の areas に略号を足し、この表に1行を足す。 -->

| カテゴリ | ページ | 内容 |
|---|---|---|
| `ASSET` | [口座、資産の定義、保有記録](asset/index.md) | 口座と資産の定義の登録。暗号資産取引所からの自動取得と手動入力 |
| `PRICE` | [価格](price/index.md) | 価格の自動取得と、価格のない日の扱い |
| `VISUALIZATION` | [資産状況の可視化](visualization/index.md) | 評価額の合計、配分、推移を見せるダッシュボード |
| `VALUATION` | [評価額](valuation/index.md) | 評価額の計算、価格のない資産の扱い、過去の日の評価額 |
| `IMPORT` | [過去のプロダクトのデータのインポート](import/index.md) | 過去の保有記録と価格を1回だけ移す |
| `DEPLOY` | [デプロイ](deploy/index.md) | イメージの作成、マイグレーション、プロセスの止め方、ローカルの環境 |
| `SECURITY` | [セキュリティ](security/index.md) | シークレットの渡し方、APIキーの権限、画面を開ける範囲、ローカルと本番の分離 |
| `DOCS` | [ドキュメントサイト](docs/index.md) | ドキュメントサイトの配信 |
| `WORKER` | [workerの共通の動作](worker/index.md) | ジョブを動かす時刻、止まっていた間のジョブの扱い、実行の記録 |
| `MONITOR` | [監視](monitor/index.md) | 実行の記録の画面、ジョブの結果の通知、ヘルスチェック |
| `BACKUP` | [バックアップと復元](backup/index.md) | 毎日のダンプ、復元、失ってよいデータの量 |
| `DEVELOPMENT` | [development環境](development/index.md) | 開発の機械で動かす環境で使うもの。見本のデータ |
