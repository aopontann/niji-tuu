# 非公式 にじMCP 詳細リファレンス（接続設定・スキーマ・落とし穴・回答指針）

[GUIDE.md](../GUIDE.md) の詳細リファレンスです。MCP クライアント接続設定、両ツールの完全な入出力スキーマ、解析時の落とし穴、ユーザーへの回答フォーマット指針をまとめています。

---

## 1. サーバー仕様と接続設定

### エンドポイント仕様

| 項目 | 内容 |
| :--- | :--- |
| **サーバー名 / バージョン** | `非公式 にじMCP` / `0.1.2` |
| **エンドポイント URL** | `https://mcp.niji-tuu.app/mcp` |
| **トランスポート** | Streamable HTTP（`Stateless: true`、`JSONResponse: true`） |
| **認証** | 不要（パブリックアクセス） |
| **必須 HTTP ヘッダー** | `User-Agent: niji-mcp/<クライアント名や用途>`（**単一ヘッダー・前方一致・制御文字不可**） |
| **HTTP 直叩き時の追加ヘッダー** | `Content-Type: application/json`、`Accept: application/json, text/event-stream` |
| **応答の圧縮** | 転送量を抑えるため `Accept-Encoding: gzip` を推奨します。`Content-Encoding: gzip` の場合は展開してから JSON を解析してください。 |
| **提供ツール** | `list-streams`（`status` 必須）、`list-new-streams`（`since_minutes` 必須）。どちらも `additionalProperties: false` |
| **ツールアノテーション** | `readOnlyHint: true`、`idempotentHint: true`、`openWorldHint: false` |
| **サーバー側キャッシュ** | **5分間**（ツールごとに全 `status` 共通のスナップショットをインメモリ保持、`singleflight` による同時リクエスト集約） |
| **DB タイムアウト / エラー応答** | 10秒。取得失敗時はツールエラー `"配信・動画の取得に失敗しました"` を返却 |

### `User-Agent` 検証ルール（必読）

`/mcp` へのすべての HTTP リクエストは `User-Agent` が検証されます。条件を満たさない場合、MCP 処理に入る前に **HTTP `400 Bad Request`** と `{"error":"invalid_user_agent"}` が返ります。

- `User-Agent` ヘッダーは **ちょうど1つ** だけ送信すること（複数指定は不可）。
- 値が大文字小文字を区別して **`niji-mcp/` で始まる** こと（例: `niji-mcp/muse-0.1`、`niji-mcp/claude-code`、`niji-mcp/guide-0.1.0`）。
- 値に制御文字（タブ `\t`、改行 `\n`、DEL `\x7f` 等）を含めないこと。

### MCP クライアント接続設定例（汎用 Streamable HTTP）

Streamable HTTP に対応した MCP クライアント（Claude Code / Cursor / Antigravity / Muse 等）では、以下のような設定で登録します（クライアントによってキー名が `mcpServers` / `servers`、`type` が `"http"` / `"streamable-http"` 等と異なる場合があります）。

```json
{
  "mcpServers": {
    "niji-mcp": {
      "type": "http",
      "url": "https://mcp.niji-tuu.app/mcp",
      "headers": {
        "User-Agent": "niji-mcp/agent-0.1.0"
      }
    }
  }
}
```

---

## 2. 収録対象・データ保持期間・並び順

`list-streams` は、にじさんじ（JP / EN / 公式・ユニットチャンネル等）の公開配信・動画のうち、指定した `status` に一致するレコードを全件返却します（件数制限なし）。

| `status` | 意味 | 収録・保持条件（クエリ実行時点の UTC 基準） | デフォルト並び順（同値は `id` 昇順） | 主な時刻フィールド（すべて JST） |
| :--- | :--- | :--- | :--- | :--- |
| `"live"` | **配信中**（ライブ・プレミア公開中） | 現在配信中の **全件** | 開始時刻の **降順**（新しい順） | `actual_start_time` |
| `"upcoming"` | **配信予定**（待機所・プレミア予定） | `scheduled_start_time` が **24時間前〜30日後** | 開始予定時刻の **昇順**（近い順） | `scheduled_start_time` |
| `"ended"` | **配信終了**（配信後アーカイブ） | `COALESCE(actual_end_time, actual_start_time, published_at)` が **直近24時間以内** | 終了時刻の **降順**（新しい順） | `actual_start_time` 〜 `actual_end_time` |
| `"video"` | **通常動画**（アップロード動画） | `published_at` が **直近24時間以内** | 公開時刻の **降順**（新しい順） | `published_at` |
| `"short"` | **ショート動画**（YouTube Shorts） | `published_at` が **直近24時間以内** | 公開時刻の **降順**（新しい順） | `published_at` |

> [!NOTE]
> - `"upcoming"` は開始予定時刻が近い順に並ぶため、数週間先の常設フリーチャット枠は配列の**末尾側**に配置されます（30日より先の枠はサーバー側 SQL で自動除外）。また、予定時刻を過ぎたまま開始されていない枠（最大24時間前まで）は先頭付近に含まれます。
> - `"ended"` の並び順基準時刻は `actual_end_time`（欠損時は `actual_start_time` → `published_at` にフォールバック）です。
> - 非公開・削除された動画は反映後に除外されます。

---

## 3. ツール入出力スキーマ定義

### 入力パラメータ（`list-streams`）

`status` のみ必須（`required: ["status"]`、`additionalProperties: false`）。省略・未知の値・余分なパラメータ（`limit` 等）を渡すとバリデーションエラー（`isError: true`）になります。

```json
{
  "status": "live"
}
```

| フィールド | 型 | 必須 | 許可値 |
| :--- | :--- | :---: | :--- |
| `status` | `string` | **Yes** | `"live"` \| `"upcoming"` \| `"ended"` \| `"video"` \| `"short"` |
| `since` | `string` | No | RFC 3339 形式の日時（例: `2026-12-27T08:00:00Z`、`2026-12-27T17:00:00.123456789+09:00`） |
| `since_minutes` | `integer` | No | `fetched_at` から遡る分数（1〜1440） |

全種別で、通常の取得範囲と並び順を保ち、DB 登録日時（`created_at`）が指定日時以降の項目を返します。`since_minutes` の基準は5分間共有するスナップショットの `fetched_at` です。どちらの指定でも境界の小数秒を切り捨て、同じ秒の登録を含めます。前回の `fetched_at` を次の `since` に渡す場合、重複は `id` で判定できます。

`since` と `since_minutes` の同時指定、空文字や不正な日時、範囲外の分数は `isError: true` になります。

### 入出力（`list-new-streams`）

新着動画・配信の定期チェックには `list-new-streams` を使ってください。次の例は直近15分に DB に登録された項目を取得します。

```json
{"since_minutes": 15}
```

入力は `since_minutes`（整数、1〜1440、必須）のみです（`additionalProperties: false`）。未指定、範囲外、`status` などの追加引数は `isError: true` になります。

出力は `list-streams` と同じ構造です。全 `status` を横断し、`fetched_at` の指定分前から小数秒を切り捨てた時刻以降に登録された項目を、境界秒も含めて `created_at` 降順（同値は `id` 昇順）で返します。セクション2の保持条件は適用されず、30日より先の配信予定や公開から24時間を過ぎた動画も対象です。

### 出力ルートオブジェクト（共通）

MCP ツール応答（`result.structuredContent`、および `result.content[0].text` 内の JSON 文字列）は以下の構造です。

```json
{
  "fetched_at": "2026-12-26T09:47:42.134800749+09:00",
  "count": 12,
  "streams": [ ... ]
}
```

| フィールド | 型 | 必須 | 説明 |
| :--- | :--- | :---: | :--- |
| `fetched_at` | `string` | Yes | スナップショット取得開始日時（**JST `+09:00`**、RFC 3339 形式・小数秒を含む場合あり） |
| `count` | `integer` | Yes | `streams` の件数（`len(streams)`） |
| `streams` | `array<object>` | Yes | 配信・動画オブジェクトの配列（0件時は `[]`） |

### `streams[]` 要素のフィールド定義

**値がない任意フィールドは `null` ではなく JSON キー自体が省略されます（`omitempty`）。** 一方、値が `0` の数値（例: 配信開始直後の `view_count: 0`）は省略されず `0` として出力されます。

| フィールド | 型 | 省略あり | 説明・仕様 |
| :--- | :--- | :---: | :--- |
| `id` | `string` | No | YouTube 動画ID（11文字、例: `"wOZyojRl910"`） |
| `title` | `string` | No | 配信・動画タイトル |
| `status` | `string` | No | `"live"` \| `"upcoming"` \| `"ended"` \| `"video"` \| `"short"` |
| `url` | `string` | No | 視聴URL（`"short"` は `https://www.youtube.com/shorts/{id}`、それ以外は `https://www.youtube.com/watch?v={id}`） |
| `channel_id` | `string` | No | YouTube チャンネルID（`"UC..."` 形式） |
| `channel_name` | `string` | **Yes** | `vtubers` テーブルから `LEFT JOIN` したライバー名・チャンネル名。未登録チャンネルの場合はキー省略 |
| `created_at` | `string` | No | DB 登録日時（JST `+09:00`、秒精度）。YouTube の公開日時は `published_at` |
| `published_at` | `string` | **Yes** | 公開日時（**JST `+09:00`**）。**`"video"` と `"short"` のみ出力**（`"live"` / `"upcoming"` / `"ended"` では常に省略） |
| `scheduled_start_time` | `string` | **Yes** | 配信開始予定日時（**JST `+09:00`**）。通常動画・ショート、および事前待機所なしのゲリラ配信では省略 |
| `actual_start_time` | `string` | **Yes** | 実際の配信開始日時（**JST `+09:00`**）。主に `"live"` と `"ended"` で出力 |
| `actual_end_time` | `string` | **Yes** | 実際の配信終了日時（**JST `+09:00`**）。主に `"ended"` で出力 |
| `duration_seconds` | `integer` | **Yes** | 動画・アーカイブの長さ（秒）。`"ended"`, `"video"`, `"short"` で出力 |
| `view_count` | `integer` | **Yes** | 再生回数。`"upcoming"` やメン限・統計非公開枠では省略（配信開始直後は `0` の場合あり） |
| `concurrent_viewers` | `integer` | **Yes** | 現在の同時接続視聴者数。`"live"` のみ出力（同接非公開枠・メン限枠では省略） |

### `status` 別のフィールド出力マトリクス

`○` = 原則出力 / `△` = 条件によりキー省略あり / `—` = 常時省略

| フィールド | `live` | `upcoming` | `ended` | `video` | `short` |
| :--- | :---: | :---: | :---: | :---: | :---: |
| `id` / `title` / `status` / `created_at` / `url` / `channel_id` | ○ | ○ | ○ | ○ | ○ |
| `channel_name` | △ *(注1)* | △ *(注1)* | △ *(注1)* | △ *(注1)* | △ *(注1)* |
| `published_at` | — | — | — | ○ | ○ |
| `scheduled_start_time` | △ *(注2)* | ○ | △ *(注2)* | — | — |
| `actual_start_time` | ○ | — | ○ | — | — |
| `actual_end_time` | — | — | △ *(注3)* | — | — |
| `duration_seconds` | — | — | ○ | ○ | ○ |
| `view_count` | △ *(注4)* | — | △ *(注4)* | △ *(注4)* | △ *(注4)* |
| `concurrent_viewers` | △ *(注4)* | — | — | — | — |

- *(注1)* `streams LEFT JOIN vtubers` のため、未登録チャンネルでは `channel_name` キーが省略されます。
- *(注2)* 待機所を事前に作らず開始した**ゲリラ配信**では `scheduled_start_time` が省略されます。
- *(注3)* 終了直後の反映タイミング等により `actual_end_time` が一時的に省略される場合があります。
- *(注4)* **メンバー限定配信（メン限）**や統計情報非公開の枠では `view_count` や `concurrent_viewers` が省略されます。

### レコード実例

```json
{
  "fetched_at": "2026-12-19T18:47:42+09:00",
  "count": 2,
  "streams": [
    {
      "id": "wOZyojRl910",
      "title": "【VCR STORY】生きる【不破湊/にじさんじ】",
      "status": "live",
      "created_at": "2026-12-19T17:00:00+09:00",
      "scheduled_start_time": "2026-12-19T18:30:00+09:00",
      "actual_start_time": "2026-12-19T18:30:38+09:00",
      "view_count": 7453,
      "concurrent_viewers": 4644,
      "url": "https://www.youtube.com/watch?v=wOZyojRl910",
      "channel_id": "UC6wvdADTJ88OfIbJYIpAaDA",
      "channel_name": "不破湊"
    },
    {
      "id": "OCS3oMSIuGs",
      "title": "【怖がり】クソビビる後輩を見てワラウ長尾景【長尾景/小清水透/海瀬四葉/にじさんじ】",
      "status": "short",
      "created_at": "2026-12-19T18:19:00+09:00",
      "published_at": "2026-12-19T18:18:16+09:00",
      "duration_seconds": 25,
      "view_count": 4311,
      "url": "https://www.youtube.com/shorts/OCS3oMSIuGs",
      "channel_id": "UCXW4MqCQn-jCaxlX-nn-BYg",
      "channel_name": "長尾景"
    }
  ]
}
```
*(※上記は形式例です。実際の `list-streams` 応答では指定した単一 `status` の要素のみが返ります。)*

### 補助 URL（チャンネル・サムネイル）

視聴 URL は `url` フィールドにそのまま入っています（`"short"` も `/shorts/{id}` 済み）。必要に応じて `id` / `channel_id` から以下も組み立てられます。

- **YouTube チャンネルURL**: `https://www.youtube.com/channel/{channel_id}`
- **サムネイル画像URL**: `https://i.ytimg.com/vi/{id}/hqdefault.jpg`

---

## 4. AI解析時の重要ルールと落とし穴（必読）

> [!WARNING]
> 以下の7点は AI が誤答・エラーを起こしやすいポイントです。回答生成やスクリプト作成時に必ず遵守してください。

### ① `list-streams` では `status` を必ず指定し、必要な種別だけ取得する（複数種別は並列呼び出し）
- `status` なしや余分な引数（`limit` 等）はエラーになります。
- 「今の配信」だけなら `{"status": "live"}` だけで十分です。複数種別が必要な場合は並列で呼び出してください（サーバー側で同一の 5 分キャッシュが共有されます）。

### ② 全時刻はすでに JST (`+09:00`) — 二重に +9 時間しない
- `fetched_at` を含むすべての日時フィールドはサーバー側で **JST (`+09:00`)** に変換済みです。UTC と誤認してさらに +9 時間しないでください。
- `"live"` / `"upcoming"` / `"ended"` では `published_at` が省略されているため、各ステータスの本来の時刻フィールド（`actual_start_time` / `scheduled_start_time` / `actual_end_time`）をそのまま参照します。

### ③ `list-streams` の `"upcoming"` 末尾の長期フリーチャット枠・先頭の開始超過枠を適切に扱う
- `"upcoming"` は **24時間前〜30日後** の枠が開始予定時刻の昇順で返ります。
- 「今日の予定」「これからの配信予定」を聞かれた場合は、`fetched_at` を基準に **今後24時間（または翌朝 05:00 JST）以内** に絞り、末尾の数週間先のフリーチャット枠を除外してください。また、`scheduled_start_time < fetched_at` の枠は「開始予定超過（待機中）」として区別するか除外してください。

### ④ 任意フィールドは「キー省略（`omitempty`）」前提で参照する
- `channel_name`、`concurrent_viewers`、`view_count`、`scheduled_start_time`、`actual_end_time` 等は値がない場合に **キー自体が存在しません**。
- Python では `s["view_count"]` ではなく必ず **`s.get("view_count")`** を使い、`None` 判定（`is not None`）で `0` と省略を区別してください。同接数・再生数ソート時は欠損を `-1` 等にフォールバックし、表示時は `"非公開"`（またはメン限等）と案内してください。

### ⑤ `description`（概要欄）は含まれない
- `list-streams` の応答には **概要欄（`description`）が含まれません**。
- ライバー名・ゲーム名・企画名の検索対象は **`channel_name` と `title` のみ** です。タイトルに書かれず概要欄だけに書かれているコラボ相手やハッシュタグは検知できないため、必要に応じてその旨を補足してください。

### ⑥ サーバーキャッシュは最大5分間（`fetched_at` を基準にする）
- ツールごとに独立した全種別共通のスナップショットが **最大5分間** キャッシュされます。
- 新着動画・配信の定期チェックには **`list-new-streams`** を使ってください。`list-streams` を `status` ごとにポーリングする必要はありません。
- 回答時は応答の `fetched_at` をそのまま基準時刻として明記し、定期監視の間隔は **5分以上（推奨5〜15分）** に設定してください。

### ⑦ 海外ライバー・コラボ枠の検索ノウハウ
- 海外ライバー（EN / 旧 KR・ID）は `channel_name` が英語表記（例: `"Ryu Hari"`, `"Elira Pendora"`）でも、`title` に日本語・カタカナ名（例: `リュハリ`）が入る場合があります。
- 自枠以外のコラボ枠も拾うため、特定ライバーを探す際は **`channel_name` と `title` の両方を大文字小文字を区別せず検索** してください。

---

## 5. ユーザーへの回答フォーマット指針

AI がユーザーに結果を提示する際は、以下のルールを守ると視認性と信頼性が高まります。

1. **データ基準時刻の明示**: 応答の `fetched_at` を冒頭または末尾に添える（例: `※2026/12/26 18:00 JST 時点のデータ（最大5分キャッシュ）`）。
2. **ステータスに応じた情報整理**:
   - **配信中 (`live`)**: ライバー名（`channel_name` 省略時は `channel_id` やタイトルから補足）、タイトル、開始時刻（`actual_start_time`）、同時接続数（省略時は「非公開」）、`url`
   - **配信予定 (`upcoming`)**: 開始予定時刻（`scheduled_start_time`）の昇順タイムテーブル形式、ライバー名、タイトル、`url`
   - **配信後 (`ended`) / 動画 (`video`, `short`)**: ライバー名、タイトル、配信時間（`duration_seconds` を `X時間Y分` や `M分S秒` に変換）、再生回数、`url`
3. **データの保持範囲・制約に関する補足**:
   - 「2日前・先週の配信」を聞かれた場合は、「`list-streams` では配信終了後・動画公開後 **24時間以内** のデータのみ取得できる」旨を正確に伝える。
   - コラボ検索等でヒットしない場合、「概要欄（`description`）は取得対象外で、`channel_name` と `title` のみが検索対象である」旨を補足する。
