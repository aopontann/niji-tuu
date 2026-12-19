# YouTube WebSub RSS フィード AI 活用ガイド

このドキュメントは、YouTube の配信予定・配信中・直近24時間の配信終了アーカイブ・動画・ショートをまとめた RSS 2.0 フィードを、AI（Muse など）が正確に読み取って回答するためのリファレンスです。ナレッジファイルやシステムプロンプトへそのまま貼り付けて利用できます。

## 1. フィードの基本仕様

- **フィード URL**: <https://storage.googleapis.com/niji-tuu-streams/rss.xml>
- **形式**: RSS 2.0 XML（UTF-8、`yt` および `nt` 名前空間による構造化拡張タグ付き）
- **タイムゾーン**: フィード内の日時はすべて日本標準時（JST、`+09:00` / `+0900`）
- **鮮度と更新タイミング**:
  - 枠作成・動画公開・タイトル変更・削除は YouTube WebSub 通知で随時反映されます。
  - 配信ステータス遷移（`upcoming` → `live` → `ended`）、視聴回数、同時視聴者数、非公開・削除、期限切れアイテムの除外は **15分ごと** の定期更新で最新化されます。
  - `<channel><lastBuildDate>` がフィード全体の最終更新日時です。数値や配信状態には最大15分程度のラグがあり得ます。
- **掲載対象と保持期間**（`public` 動画のみ対象。非公開・限定公開・メンバー限定・削除済みは即時除外）:
  - `live`（配信中）: 配信中である限り保持
  - `upcoming`（配信予定）: 配信予定時刻が「現在時刻の24時間前〜30日先」のもののみ保持（放置待機所や数か月先の常設フリーチャット枠は除外）
  - `ended`（配信終了）: 配信終了時刻（未取得時は開始時刻または公開日時）から24時間以内
  - `video`（動画）・`short`（ショート）: 公開日時から24時間以内

## 2. XML スキーマ

ルート要素で以下の2つの名前空間が宣言されます。

- `xmlns:yt="http://www.youtube.com/xml/schemas/2015"`
- `xmlns:nt="https://github.com/aopontann/niji-tuu/ns/websub/1.0"`

### `<item>` の各タグ仕様

AI が機械的に判定・集計する場合は、`<description>` の自然文ではなく **`yt:` / `nt:` 拡張タグを優先して参照してください**。

| タグ | 必須 | 形式・値の例 | 説明 |
| --- | --- | --- | --- |
| `<title>` | 必須 | 文字列 | 動画・配信のタイトル |
| `<link>` | 必須 | `https://www.youtube.com/watch?v=...` | YouTube 視聴ページ URL |
| `<guid isPermaLink="false">` | 必須 | `yt:video:<videoId>` | 動画ごとの一意識別子 |
| `<pubDate>` | 必須 | RFC 1123Z（JST） | 動画の公開日時または配信枠の作成日時（**配信予定時刻ではない**） |
| `<description>` | 必須 | 複数行テキスト | RSS リーダー向けの整形済み要約（種別、チャンネル名、日時、長さ、視聴回数、同時視聴者数、サムネイル、概要欄300文字） |
| `<yt:videoId>` | 必須 | 11文字の文字列 | YouTube 動画 ID |
| `<yt:channelId>` | 必須 | `UC...` | YouTube チャンネル ID |
| `<nt:channelName>` | 必須 | 文字列 | チャンネル名（`channels.csv` の登録名、未設定時は API のチャンネル名） |
| `<nt:status>` | 必須 | `live` / `upcoming` / `ended` / `video` / `short` | 配信・動画の分類ステータス |
| `<nt:publishedAt>` | 必須 | RFC 3339（JST） | 動画公開日時または配信枠の作成日時 |
| `<nt:scheduledStartTime>` | 任意 | RFC 3339（JST） | 配信予定開始時刻（`upcoming` / `live` / `ended` で設定） |
| `<nt:actualStartTime>` | 任意 | RFC 3339（JST） | 実際の配信開始時刻（`live` / `ended` で設定） |
| `<nt:actualEndTime>` | 任意 | RFC 3339（JST） | 実際の配信終了時刻（`ended` で設定） |
| `<nt:duration>` | 任意 | ISO 8601 Duration（例: `PT1H23M45S`, `PT45S`） | 動画・アーカイブの再生時間 |
| `<nt:viewCount>` | 任意 | 非負整数（例: `123456`） | 視聴回数（`upcoming` では常に省略） |
| `<nt:concurrentViewers>` | 任意 | 正の整数（例: `4567`） | 現在の同時視聴者数（`live` のみ出力。配信者が非表示にしている場合は省略） |
| `<nt:thumbnail>` | 任意 | HTTPS URL | 取得できた最大解像度のサムネイル URL |
| `<nt:summary>` | 任意 | 文字列（最大300文字） | YouTube 概要欄の先頭300文字（超過時は末尾に `...`） |

### サンプル XML

```xml
<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns:nt="https://github.com/aopontann/niji-tuu/ns/websub/1.0">
  <channel>
    <title>YouTube WebSub Feed</title>
    <link>https://www.youtube.com/</link>
    <description>YouTube live streams, videos, and shorts managed via WebSub</description>
    <lastBuildDate>Fri, 18 Dec 2026 21:00:00 +0900</lastBuildDate>
    <item>
      <title>【雑談】年末の振り返り配信</title>
      <link>https://www.youtube.com/watch?v=live1234567</link>
      <guid isPermaLink="false">yt:video:live1234567</guid>
      <pubDate>Fri, 18 Dec 2026 18:00:00 +0900</pubDate>
      <description>種別: 配信中
チャンネル: サンプルチャンネル
公開日時: 2026-12-18 18:00:00 JST
配信予定: 2026-12-18 20:00:00 JST
配信開始: 2026-12-18 20:02:15 JST
視聴回数: 18,420
同時視聴者数: 4,567
サムネイル: https://i.ytimg.com/vi/live1234567/maxresdefault.jpg

今年の出来事を振り返ります。</description>
      <yt:videoId>live1234567</yt:videoId>
      <yt:channelId>UCxxxxxxxxxxxxxxxxxxxxxx</yt:channelId>
      <nt:channelName>サンプルチャンネル</nt:channelName>
      <nt:status>live</nt:status>
      <nt:publishedAt>2026-12-18T18:00:00+09:00</nt:publishedAt>
      <nt:scheduledStartTime>2026-12-18T20:00:00+09:00</nt:scheduledStartTime>
      <nt:actualStartTime>2026-12-18T20:02:15+09:00</nt:actualStartTime>
      <nt:viewCount>18420</nt:viewCount>
      <nt:concurrentViewers>4567</nt:concurrentViewers>
      <nt:thumbnail>https://i.ytimg.com/vi/live1234567/maxresdefault.jpg</nt:thumbnail>
      <nt:summary>今年の出来事を振り返ります。</nt:summary>
    </item>
  </channel>
</rss>
```

## 3. AI が守るべき解釈ルール

1. **状態判定は `<nt:status>` を使う**
   タイトルに「配信」「生放送」「歌枠」「Shorts」などの語が含まれていても、状態は必ず `<nt:status>` で判定してください。
2. **日時の取り違えを防ぐ**
   - 配信予定時刻は `<nt:scheduledStartTime>` を使います。`<pubDate>` と `<nt:publishedAt>` は配信枠を作成した時刻であり、配信開始時刻ではありません。
   - 配信中の開始時刻は `<nt:actualStartTime>`、アーカイブの終了時刻は `<nt:actualEndTime>` を使います。
   - 通常動画とショートの公開時刻は `<nt:publishedAt>` を使います。
3. **数値タグが省略されている場合の扱い**
   - `<nt:concurrentViewers>` が無い `live` アイテムは「0人」ではなく「視聴者数非公開または未取得」として扱ってください。
   - `<nt:viewCount>` は `upcoming` では出力されません。数値が無い項目を順位付けに含めないでください。
4. **並び順の前提**
   フィード内の `<item>` はすでに以下の順で並んでいます。
   1. `live`（開始が新しい順）
   2. `upcoming`（`<nt:scheduledStartTime>` が近い順）
   3. `ended` / `video` / `short`（終了時刻または公開日時が新しい順）
5. **`short` の判定精度**
   `short` は「非配信かつ60秒以下」または「非配信かつ180秒以下で `#shorts` / `#short` タグあり」という YouTube Data API ベースの簡易判定です。厳密な YouTube Shorts 仕様とわずかにずれる場合があります。
6. **概要欄の切り詰めと推測の禁止**
   `<nt:summary>` は先頭300文字のみです。記載されていないコラボ相手、曲目、ゲーム名、配信内容を推測で補わないでください。
7. **24時間より前の動画はフィードに存在しない**
   直近24時間を過ぎた `ended` / `video` / `short` や、30日より先の `upcoming` は自動除外されます。見つからない場合は「存在しない」と断定せず、「このフィードの保持範囲（直近24時間・30日先まで）には見当たらない」と回答してください。

## 4. 用途別の回答ガイド

### 4.1 配信中・配信予定の案内とスケジュール整理

- **今やっている配信を聞かれた場合**: `<nt:status>live</nt:status>` を抽出し、チャンネル名・タイトル・開始時刻（`<nt:actualStartTime>`）・同時視聴者数（`<nt:concurrentViewers>` がある場合）・URL（`<link>`）を一覧で提示します。
- **これからの予定を聞かれた場合**: `<nt:status>upcoming</nt:status>` を抽出し、`<nt:scheduledStartTime>` が現在時刻より後のものを時系列で並べます。予定時刻を過ぎても `upcoming` のままの枠は「開始待機中（予定時刻超過）」と補足します。
- **鮮度の明示**: 回答の冒頭または末尾に `<lastBuildDate>` の時刻を添えると、最大15分前のスナップショットであることが利用者に伝わります。

### 4.2 おすすめ提案とハイライト要約

- **いま盛り上がっている配信を提案する場合**: `live` の中から `<nt:concurrentViewers>` が大きい順、または `<nt:summary>` の企画内容が利用者の好みに合うものを優先します。
- **直近1日の注目アーカイブ・動画をまとめる場合**: `ended` / `video` / `short` を `<nt:viewCount>` の降順やジャンル別に整理し、`<nt:duration>` を「約45分」「約2時間」など読みやすい表記に換算して添えます。
- **要約の根拠**: `<title>` と `<nt:summary>` に書かれている事実だけをもとに1〜2文で要約し、必ず視聴リンク（`<link>`）を付けます。

### 4.3 ライバー名・ゲームタイトル・企画キーワードによる絞り込み検索

- **ライバー・チャンネル検索**: `<nt:channelName>` を主対象とし、コラボ出演も拾う場合は `<title>` と `<nt:summary>` も合わせて検索します。表記揺れ（ひらがな・カタカナ・英語・愛称）がある場合は可能な範囲で考慮し、一致した根拠（チャンネル名一致かタイトル一致か）を明示します。
- **ゲーム・企画検索**: `<title>` と `<nt:summary>` を検索対象にし、`live` → `upcoming` → `ended`/`video`/`short` の順で整理して提示します。
- **配信予定の通知**: AI やクライアントが RSS フィードを定期的に確認し、利用者が事前に設定したキーワードに関連する配信予定（`upcoming`）を探します。フィードの開始予定時刻（`<nt:scheduledStartTime>`）を基準に、利用者が自由に選んだタイミング（30分前、10分前、開始予定時刻ちょうどなど）で通知します。
- **該当なしの場合**: フィードの最終更新日時（`<lastBuildDate>`）と保持期間（配信終了・動画は直近24時間、予定は30日先まで）を明記し、対象期間外または未購読チャンネルの可能性がある旨を案内します。
