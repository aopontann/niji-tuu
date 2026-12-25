# 非公式 にじMCP 利用ガイド（Muse・AIエージェント向け）

にじさんじの配信・動画を調べるときは、公開ツール `list-streams` を呼び出します。
「今ライブ中の人は？」なら `{"status":"live"}` を渡し、チャンネル名、タイトル、YouTube URL を返してください。

## 接続先

| 項目 | 値 |
| --- | --- |
| エンドポイント | `https://<cloud-run-service-url>/mcp` |
| Transport | Streamable HTTP（ステートレス、JSON 応答） |
| 認証 | 不要（公開 Cloud Run サービス） |
| 必須ヘッダー | `User-Agent: niji-mcp/<クライアント名>` |

リポジトリだけでは本番 URL を確定できません。対象環境の Terraform state を参照できる場合は、
`terraform/` ディレクトリで次のコマンドを実行します。

```sh
terraform output -raw mcp_service_uri
```

出力は `https://` を含むベース URI です。末尾に `/mcp` を付け、以下の例の URL 全体を置き換えてください。
state を参照できない場合は運用者に接続先を確認します。

すべてのリクエストで **User-Agent をちょうど1件**送信します。
大文字・小文字を区別して `niji-mcp/` で始め、タブなどの制御文字を含めないでください。
既定の User-Agent は上書きします。

## クライアント設定

### Muse アプリのカスタムコネクター

URL を置き換え、カスタムコネクターの作成時に次の依頼文を貼り付けます。

```text
にじさんじの配信・動画を検索する読み取り専用コネクターを作ってください。
接続先は https://<cloud-run-service-url>/mcp です。
Streamable HTTP で /mcp に POST する橋渡しクライアントを作成してください。認証は不要です。
毎回 User-Agent: niji-mcp/muse-app を1件だけ送信してください。
Content-Type: application/json と Accept: application/json, text/event-stream を指定してください。
JSON-RPC 2.0 の initialize で初期化し、以降は合意した MCP-Protocol-Version を送信してください。
notifications/initialized を通知し、tools/list で list-streams を確認してください。
tools/call で list-streams を呼び出し、任意の status（live, upcoming, ended, video, short）を渡してください。
指定がなければ arguments は {} とし、チャンネルや件数は取得後に絞り込んでください。
JSON-RPC の error と result.isError を確認して、取得失敗と0件を区別してください。
result.structuredContent.streams から該当する配信を抽出し、
チャンネル名、タイトル、JST の日時、YouTube URL を表示してください。
```

作成後に「今後1時間以内に始まる配信を開始予定順に教えて」と依頼し、時刻とリンクを確認します。

### Muse Code

`~/.config/muse/settings.json` の設定例です。既存の設定がある場合は `mcpServers` に `niji` を追加します。

```json
{
  "schema_version": 1,
  "mcpServers": {
    "niji": {
      "type": "streamable-http",
      "url": "https://<cloud-run-service-url>/mcp",
      "headers": { "User-Agent": "niji-mcp/muse-code" }
    }
  }
}
```

### Claude Code

プロジェクトのルートにある `.mcp.json` の設定例です。起動後に `/mcp` で接続状態を確認します。

```json
{
  "mcpServers": {
    "niji": {
      "type": "http",
      "url": "https://<cloud-run-service-url>/mcp",
      "headers": { "User-Agent": "niji-mcp/claude-code" }
    }
  }
}
```

### 汎用 MCP クライアント

設定画面で次の値を指定します。Transport の項目名やヘッダーの設定方法は製品によって異なります。

| 設定項目 | 入力例 |
| --- | --- |
| 名前 | `niji` |
| Transport | Streamable HTTP |
| URL | `https://<cloud-run-service-url>/mcp` |
| 認証方式 | None |
| カスタム HTTP ヘッダー | 名前 `User-Agent`、値 `niji-mcp/my-client` |

User-Agent を上書きできない場合は、ヘッダーを設定できる橋渡しクライアントを使います。

## JSON-RPC 2.0 で直接呼び出す

MCP クライアントが初期化を自動で行う場合は、この手順を省略できます。
手動で確認するときは、以下の JSON を順に1つずつ同じ URL に POST します。
共通の HTTP ヘッダーは次のとおりです。

```http
User-Agent: niji-mcp/my-client
Content-Type: application/json
Accept: application/json, text/event-stream
```

### 1. 初期化する

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "initialize",
  "params": {
    "protocolVersion": "2025-06-18",
    "capabilities": {},
    "clientInfo": { "name": "my-client", "version": "1.0.0" }
  }
}
```

応答の `result.protocolVersion` がクライアントの対応範囲内か確認します。
以降のすべての POST に、その値をヘッダーとして追加します（例 `MCP-Protocol-Version: 2025-06-18`）。
セッション ID の保持は不要です。

### 2. 初期化完了を通知する

通知には `id` を付けません。成功時は HTTP 202 で、応答本文は空です。

```json
{"jsonrpc":"2.0","method":"notifications/initialized"}
```

### 3. ツールを確認する

```json
{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}
```

`result.tools` から `name` が `list-streams` の要素を探し、`inputSchema` と `outputSchema` を確認します。

### 4. 配信中の一覧を取得する

```json
{
  "jsonrpc": "2.0",
  "id": 3,
  "method": "tools/call",
  "params": {
    "name": "list-streams",
    "arguments": { "status": "live" }
  }
}
```

成功時は `result.structuredContent` を読みます。該当する配信がない場合の例です。

```json
{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"{\"streams\":[],\"count\":0}"}],"structuredContent":{"streams":[],"count":0}}}
```

## list-streams の入力と収録範囲

`arguments` はオブジェクトです。唯一の引数 `status` は省略可能な文字列です。
`{}` または `{"status":""}` で、以下の各期間に該当する全種別を取得できます。

| status | 内容 | サーバーの現在時刻を基準にした収録範囲 |
| --- | --- | --- |
| `live` | 配信中 | 全件 |
| `upcoming` | 配信予定 | 開始予定が24時間前から30日後まで（両端を含む） |
| `ended` | 終了済み | 終了、実開始、公開の順で最初に値がある時刻が24時間前以降 |
| `video` | 投稿動画 | 公開が24時間前以降 |
| `short` | ショート | 公開が24時間前以降 |

- `ended` の収録判定では開始予定時刻を使いません。判定に使える時刻がすべて欠けた場合は対象外です。
- チャンネル指定、件数制限、ページ分割の引数はありません。複数種別をまとめて調べる場合は `{}` で取得し、手元で絞ります。
- 期間外の履歴は取得できません。該当なしと答えるときは検索した期間を添えます。

### 並び順

次の式で最初に値がある時刻を選び、新しい順に返します。同時刻なら `id` の昇順です。

```sql
ORDER BY COALESCE(actual_end_time, actual_start_time, scheduled_start_time, published_at) DESC, id ASC
```

「次の3枠」なら `upcoming` を取得し、開始予定が現在以降のものを開始予定の昇順に並べ、先頭3件を返します。
開始予定を過ぎた枠も `upcoming` に含まれるため、配信中かどうかは `status` で判断します。

## 出力スキーマ

`result.structuredContent.streams` は配信・動画の配列、`count` はその要素数（整数）です。
各要素は次のフィールドを持ちます。`?` は値が `null` になり得ることを示します。

| フィールド | 型 | 意味 |
| --- | --- | --- |
| `id` | string | YouTube 動画 ID |
| `title` | string | タイトル |
| `status` | string | 入力と同じ5種別 |
| `url` | string | YouTube 視聴 URL |
| `channel_id` | string | YouTube チャンネル ID |
| `channel_name` | string? | チャンネル名 |
| `published_at`, `published_at_jst` | string? | 公開日時 |
| `scheduled_start_time`, `scheduled_start_time_jst` | string? | 開始予定日時 |
| `actual_start_time`, `actual_start_time_jst` | string? | 実際の開始日時 |
| `actual_end_time`, `actual_end_time_jst` | string? | 実際の終了日時 |
| `duration_seconds` | integer? | 長さ（秒） |
| `view_count` | integer? | 視聴回数 |
| `concurrent_viewers` | integer? | 同時視聴者数 |

日時は RFC 3339 です。通常の時刻は UTC（`Z`）、末尾が `_jst` の時刻は日本時間（`+09:00`）です。
たとえば `2026-12-25T15:30:00Z` と `2026-12-26T00:30:00+09:00` は同じ瞬間です。
「今日」の判定は日本時間の 0 時から翌日 0 時未満で行い、`_jst` にさらに9時間を足さないでください。
`null` は不明または未確定です。視聴回数が `null` なら「不明」と表示します。

## トラブルシューティング

HTTP ステータス、JSON-RPC の `error`、`result.isError` の順に確認します。
`isError: true` のときは `result.content` のテキストを読み、取得失敗を0件として扱わないでください。

| 症状 | 対処 |
| --- | --- |
| HTTP 400 で `{"error":"invalid_user_agent"}` | 実際に送った User-Agent の件数、接頭辞、制御文字を確認。既定値の追記やプロキシによる上書きも確認する |
| その他の HTTP 400 | JSON の構文、初期化で合意したプロトコルバージョン、HTTP ヘッダーを確認する |
| 「status は live / upcoming / ended / video / short のいずれかを指定してください」 | 小文字の文字列を1つ渡す。全種別は `arguments: {}` を使う |
| 「配信・動画の取得に失敗しました」 | 時間を空けて再試行する。続く場合は発生時刻と指定した status を運用者に伝える |

## videos.json との使い分け・利用マナー

- 必要な種別だけを取り出す場合や、JST 付きの時刻をそのまま表示する場合は MCP を使います。
- 概要欄（`description`）は MCP の出力に含まれません。概要欄の検索や定期監視には
  [videos.json](https://storage.googleapis.com/niji-tuu-streams/v1/videos.json) を GET し、
  [公開 JSON のガイド](../websub/AI_GUIDE.md) に従ってキャッシュと `generatedAt` を確認します。
- MCP サーバーの実装には固定のリクエスト数制限や応答キャッシュの設定がありません。
  同じ条件の結果はクライアント側で短時間（目安60秒）再利用し、回答には取得時刻を添えます。
- 連続ポーリングを避け、HTTP 429 や一時的な障害では再試行間隔を延ばします。`Retry-After` があれば従います。
- 結果が多いときは手元でチャンネル ID やタイトルを照合し、回答に必要な項目だけを AI に渡します。

## スキーマのバージョン運用と変更履歴

本ガイドでは `list-streams` の入出力仕様を **v1.0** として管理します。
応答にスキーマバージョン専用のフィールドはありません。接続時には `tools/list` で実際の仕様を確認します。
`initialize` の `protocolVersion`、サーバーの `serverInfo.version`、Muse Code の `schema_version` はそれぞれ独立しています。

- 互換性のある任意項目の追加ではマイナー番号を上げます。クライアントは未知の出力項目を読み飛ばします。
- フィールド削除、型変更、必須引数の追加などの破壊的変更ではメジャー番号を上げます。
- 仕様変更時はこのガイドの例と表を更新し、日付、バージョン、変更点、必要な移行手順を記録します。

| 日付 | スキーマ | 変更内容 |
| --- | --- | --- |
| 2026-12-25 | v1.0 | 初版。サーバー 0.1.0 の `list-streams` を記載 |
