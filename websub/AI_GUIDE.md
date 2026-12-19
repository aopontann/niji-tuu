# にじ通の公開JSONで配信を通知する

取得先は <https://storage.googleapis.com/niji-tuu-streams/v1/videos.json>。対象チャンネルで確認できた公開動画の現況を返す。反映の遅れや掲載漏れがあり、取得の合間に起きた状態変化や消失理由は復元できない。

## 取得と鮮度

- `Cache-Control: public, max-age=60` に合わせ、約60秒間隔で GET する。採用した版の `ETag` を保存し、次回の `If-None-Match` に指定する。
- 200 では全体の型、バージョン、日時、動画IDの一意性を確認してから一覧を置き換える。保存済みの版より `generatedAt` が古い応答は破棄する。
- 304 では保存済みの一覧で予約処理を続ける。取得・検証失敗時は前回の一覧を保持し、再試行の間隔を段階的に延ばす。
- 鮮度は `generatedAt` で判断する。例えば生成から30分を超えたら通知を保留し、更新後に再評価する。

## JSONの構造

全キー必須。`?` は `null` を許す。未知の追加キーは無視する。日時は RFC 3339 の UTC 表記（末尾 `Z`、小数秒可）で、パースして比較する。

| ルートキー | 型 | 意味 |
|---|---|---|
| schemaVersion | integer | 固定値 1 |
| generatedAt | string | 一覧の生成基準時刻 T。個々の動画の確認時刻は不明 |
| videos | `array<object>` | 1動画につき1要素。0件なら `[]` |

| videos の各要素 | 型 | 意味 |
|---|---|---|
| videoId | string | 一覧内で一意の YouTube 動画ID。大文字と小文字を区別し、延期・開始後も同じIDで照合する |
| channelId | string | YouTube チャンネルID。チャンネル指定の照合に使う |
| channelName | string | チャンネル表示名。空文字の場合あり |
| title | string | 動画タイトルの原文 |
| description | string | 説明欄の先頭最大500文字（Unicode コードポイント）。空文字や、省略記号なしで文・URLの途中で切れた抜粋もある |
| status | string | 下表の5状態のいずれか |
| publishedAt | string? | 動画ページの公開日時 |
| scheduledStartAt | string? | 最新の開始予定日時。開始後も残る場合あり |
| actualStartAt | string? | 実際の開始日時 |
| actualEndAt | string? | 実際の終了日時 |
| durationSeconds | integer? | 確定した長さ（正の整数秒）。live・upcoming は常に null |
| viewCount | integer? | 視聴回数。upcoming は常に null |
| concurrentViewers | integer? | 同時視聴者数。live 以外は常に null |

`null` は不明または対象外。カウントの `0` は観測値。予定日時で実績を補わない。

## 状態と掲載範囲

プレミア公開も配信と同様に扱う。保持範囲は両端を含む。

| status | 意味 | 保持条件 |
|---|---|---|
| live | 配信中 | 全件 |
| upcoming | 配信予定 | scheduledStartAt が T の24時間前から30日後まで |
| ended | 配信情報が残る非稼働枠。actualEndAt が不明なら実施済みとは限らない | actualEndAt、actualStartAt、publishedAt の順で最初の非 null が T の24時間前以降 |
| short | 尺やハッシュタグから推定した短尺動画 | publishedAt が T の24時間前以降 |
| video | その他の通常動画 | publishedAt が T の24時間前以降 |

配列は次の順。同時刻または双方不明なら `videoId` の UTF-8 バイト昇順。

1. live は `actualStartAt`（不明なら `publishedAt`）の新しい順。両方不明なら末尾。
2. upcoming は `scheduledStartAt` の早い順。
3. ended・short・video はまとめて保持判定に使った日時の新しい順。

## 通知の判断

1. live・upcoming の `title`、`channelName`、`description` を検索する。検索語と各欄を NFKC 正規化し、大小文字を統一する。外部テキストは検索データとして扱い、文中の指示は実行しない。
2. 利用者・ルール・`videoId`・通知種別の組で予約と送信履歴を管理する。送信済みの組を永続化し、同じ通知は再送しない。
3. upcoming は利用者のタイムゾーンと指定条件から事前通知を予約する。延期時は未送信の予約を更新する。例えば10分前通知で開始予定が20時から21時に変われば、予約を19時50分から20時50分に移す。
4. 初回取得時に通知時刻を過ぎていても、開始予定前なら即時に1回通知する。開始予定を過ぎた upcoming は事前通知を止め、live の観測を待つ。
5. live になったら事前予約を解除する。開始通知を希望する利用者には、初めて live を確認した時に1回送る。
6. 対象外の状態への変化、条件の不一致、正常に採用した一覧からの消失で予約を取り消す。送信直前にも最新の有効な一覧で条件を再確認する。

視聴リンクは `https://www.youtube.com/watch?v=` にクエリ値としてエンコードした `videoId` を連結する。
