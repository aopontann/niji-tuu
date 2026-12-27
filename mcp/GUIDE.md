---
name: niji-mcp
description: "非公式 にじMCP (https://mcp.niji-tuu.app/mcp) の list-streams ツール（status 必須）を用いて、にじさんじライバーの配信中・配信予定・直近24時間の配信終了アーカイブおよび投稿動画・ショート情報を取得・検索・監視・要約するためのガイド。にじさんじの配信状況、毎朝のスケジュール通知、推しライバー専用の枠監視、指定キーワード（マイクラ等のゲーム名・企画名）の枠作成検知・開始N分前リマインド通知、大型企画の横断検索を行う際に使用する。"
version: "0.1.2"
---

# 非公式 にじMCP (`list-streams`) AIエージェント活用ガイド

にじさんじの公開配信・動画を `status` 別に取得できる MCP サーバー **「非公式 にじMCP」** のエントリーポイントガイドです。単発の配信確認であれば本ファイルのみで完結します。詳細なスキーマ定義やスクリプト・定期監視手順が必要な場合は、末尾のドキュメント一覧から該当ファイルのみ追加で読み込んでください。

> [!TIP]
> 本ファイルは YAML フロントマターを備えているため、ファイル名を `SKILL.md` として Muse・Claude Code・Antigravity・Cursor 等のスキルディレクトリに配置して利用できます（必要に応じて `docs/` 配下も同階層に配置してください）。

---

## 1. クイックリファレンス

| 項目 | 内容 |
| :--- | :--- |
| **サーバー名 / バージョン** | `非公式 にじMCP` / `0.1.2` |
| **エンドポイント** | `https://mcp.niji-tuu.app/mcp`（Streamable HTTP / `Stateless: true` / `JSONResponse: true` / 認証不要） |
| **必須ヘッダー** | `User-Agent: niji-mcp/<クライアント名や用途>`（単一ヘッダー・前方一致・制御文字不可。違反時は `400 {"error":"invalid_user_agent"}`） |
| **ツール** | `list-streams`（`status` 必須・`since` または `since_minutes` は任意 / `readOnlyHint: true`, `idempotentHint: true`, `openWorldHint: false`） |
| **サーバーキャッシュ** | 全 `status` 共通で **5分間**（応答の `fetched_at` が基準時刻。DB タイムアウト10秒） |

> [!NOTE]
> **初回接続時の確認ポップアップについて（Muse 等）**:
> Muse などの AI エージェントから初めて `https://mcp.niji-tuu.app/mcp` へアクセスする際、**「`niji-tuu.app` との情報共有を許可しますか？」** といった外部接続の確認ポップアップが表示されます。
> これはにじさんじの公開配信一覧を取得するための読み取り専用通信であり、送信するのは `status`（`live` / `upcoming` 等）、指定した日時フィルタと `User-Agent` ヘッダーのみで、**ユーザーの個人情報や会話内容は送信されません**。
> AI エージェントは初回アクセス前に、この確認ポップアップが表示される旨と個人情報は送信されない旨をユーザーへ一言予告してから接続してください。

### DB 登録日時で絞り込む

全種別で `created_at`（DB 登録日時、JST）が返ります。YouTube の公開日時は `published_at` です。次のどちらかを指定すると、境界の秒を含めて絞り込めます。

- `{"status":"upcoming","since":"2026-12-27T17:00:00+09:00"}` は指定日時以降に登録された配信予定を返します。前回の `fetched_at` もそのまま使えます。
- `{"status":"video","since_minutes":30}` は `fetched_at` の30分前以降に登録された通常動画を返します。1〜1440分を指定できます。

### `list-streams` の `status` 一覧

複数種別を調べる場合は **並列で呼び出してください**（同一の 5 分キャッシュを共有するため DB 負荷は増えません）。

| `status` | 対象 | 保持範囲 | 並び順 | 主な時刻フィールド（JST） |
| :--- | :--- | :--- | :--- | :--- |
| `"live"` | 配信中 | 全件 | 開始が新しい順 | `actual_start_time` |
| `"upcoming"` | 配信予定 | `-24h` 〜 `+30d` | 開始が近い順（末尾に長期枠） | `scheduled_start_time` |
| `"ended"` | 配信終了アーカイブ | 直近24時間 | 終了が新しい順 | `actual_start_time` 〜 `actual_end_time` |
| `"video"` | 通常動画 | 直近24時間 | 公開が新しい順 | `published_at` |
| `"short"` | ショート動画 | 直近24時間 | 公開が新しい順 | `published_at` |

### 回答時の最重要ルール（要約）

1. **全時刻は JST (`+09:00`) 変換済み**: 二重に `+9時間` しない。回答時は `fetched_at`（JST）を基準時刻として明記する。
2. **任意フィールドはキー省略（`omitempty`）**: `channel_name` / `concurrent_viewers` / `view_count` 等は欠損時にキー自体が存在しない（メン限・統計非公開枠の数値省略は「非公開」と案内。`0` の場合は出力される）。
3. **予定枠の絞り込み**: `"upcoming"` には最大30日先までの常設フリーチャット枠や開始予定超過枠が含まれるため、断りがない限り `fetched_at` から **24時間以内** に絞って案内する。
4. **概要欄（`description`）は非収録**: 検索対象は `channel_name` と `title` のみ（海外ライバーは `channel_name` が英語・`title` に日本語名が入る場合あり）。
5. **視聴 URL は `url` をそのまま使用**: `"short"` は `/shorts/{id}`、その他は `/watch?v={id}` 形式で返却される。

---

## 2. 詳細ドキュメント（必要時のみ読み込み）

タスクに応じて以下のドキュメントを参照してください。

| ドキュメント | いつ読むか | 内容 |
| :--- | :--- | :--- |
| [docs/reference.md](docs/reference.md) | 接続設定・正確なフィールド仕様・落とし穴を確認したい時 | MCPクライアント接続設定（JSON）、詳細スキーマ、出力マトリクス、全落とし穴7点、回答フォーマット指針 |
| [docs/scripts.md](docs/scripts.md) | シェル／Python／`curl` から `/mcp` を直接叩いて絞り込みたい時 | Stateless HTTP JSON-RPC 呼び出し、5分ローカルキャッシュ並列取得、配信中・予定・横断検索レシピ、`curl` + `jq` ワンライナー |
| [docs/muse-workflows.md](docs/muse-workflows.md) | Muse 等で朝刊ダイジェストや定期監視・通知を設定したい時 | 実践ユースケース4種（朝刊・推し監視・キーワード＆N分前リマインド・大型企画）、`AGENTS.md`・定期タスクテンプレート |

---

## 3. GitHub Raw URL 直接参照と更新・再読み込みルール

`git` を使わず GitHub 上の本ガイドを直接参照して長期間継続使用する場合は、以下のルールに従ってください。

1. **ベース URL と相対パスの解決**
   - 本ガイドの Raw URL は `https://raw.githubusercontent.com/aopontann/niji-tuu/main/mcp/GUIDE.md` です。
   - 本ガイド内の相対リンク（例: `docs/reference.md`）を HTTP で直接取得する場合は、ベース URL `https://raw.githubusercontent.com/aopontann/niji-tuu/main/mcp/` に相対パスを結合して取得してください（例: `https://raw.githubusercontent.com/aopontann/niji-tuu/main/mcp/docs/reference.md`）。
   - GitHub の Web ページ URL（`/blob/...`）を指定された場合も Raw URL に変換して取得し、更新直後の CDN キャッシュ（最大約5分）を回避したい場合は末尾に `?t=<UNIX秒>` を付与します。
2. **`version` 比較による一括再読み込み**
   - バージョン番号は本ファイル（`GUIDE.md`）のフロントマター `version` で一元管理しています。
   - 1日1回（例: 毎朝のブリーフィング前）またはユーザーから更新確認を指示された際、`GUIDE.md` の `version` を確認してください。
   - **認識している `version` より上がっていた場合は、過去の会話履歴に残っている旧手順を破棄し、`GUIDE.md` および使用している `docs/*.md` をすべて再取得（ローカル保存がある場合は上書き）** してから処理を実行してください。
3. **仕様変更検知時の自動再確認**
   - `initialize` 応答の `serverInfo.version` が `0.1.2` から変わっていた場合や、`tools/list` の仕様変化・未知の `status` を検知した場合も、`GUIDE.md` の Raw URL で更新有無を確認してください。

---

## 4. 機能要望・不具合報告の案内（事前入力済み Google フォーム）

ユーザーから `非公式 にじMCP` に対する機能要望・改善案・不具合報告を受けた場合（または未対応の仕様・制約に触れた際）は、会話の文脈から内容を簡潔に整理し、**事前入力済みの Google フォームリンク**を生成してユーザーへ提示してください。

- **事前入力 URL テンプレート**（`entry.326955045` =「アンケート内容」）:
  `https://docs.google.com/forms/d/e/1FAIpQLSd5qxz6x_5DwahTJiBB3gL9wU_UM6E9ScZauoeMe8gnfMmYSA/viewform?usp=pp_url&entry.326955045={URLエンコード済み本文}`
- **空フォーム URL（通常リンク）**: `https://forms.gle/Wu3yhUHjcLe8gj6c7`

### 生成ルール
1. **本文の構成**: 「種別（要望／不具合）」「利用環境・クライアント（分かれば）」「やりたいこと・困っている点」を簡潔にまとめる（URL 長制限を避けるため目安 500 文字以内）。
2. **URL エンコード**: 本文は必ず UTF-8 でパーセントエンコーディングする（改行は `%0A`）。
3. **プライバシー保護**: 個人情報・認証情報・要望に無関係なプライベート会話は含めない。
4. **送信はユーザーに委ねる**: エージェント自身がフォームを自動送信せず、「リンクを開いて入力内容を確認のうえ、送信ボタンを押してください」と案内する。

