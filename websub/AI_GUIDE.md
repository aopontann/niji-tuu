---
name: nijisanji-streams
description: "にじさんじライバーの配信中・配信予定・直近24時間の配信後アーカイブおよび投稿動画・ショート情報をリアルタイムJSON (videos.json) から取得・検索・監視・要約するためのガイド。にじさんじの配信状況、毎朝のスケジュール通知、推しライバー専用の枠監視、指定キーワード（マイクラ等のゲーム名・企画名）の枠作成検知・開始N分前リマインド通知、大型企画の横断検索を行う際に使用する。"
version: "0.1.0"
---

# にじさんじ配信・動画データ (`videos.json`) AI活用ガイド

このドキュメントは、にじさんじの配信予定・配信中・配信後（および公開後1日以内の動画・ショート）をまとめた公開JSONデータを、**Muse** をはじめとするAIエージェントが正確かつ効率的に取得・解析・回答するためのリファレンスガイドです。

> [!TIP]
> 本ファイルは YAML フロントマターを備えているため、そのまま `SKILL.md`（またはエージェントの参照ドキュメント）として Muse・Claude Code・Antigravity・Cursor 等のスキルディレクトリに配置して利用できます。

---

## 1. データソース概要と基本ワークフロー

### エンドポイント仕様

| 項目 | 内容 |
| :--- | :--- |
| **URL** | `https://storage.googleapis.com/niji-tuu-streams/v1/videos.json` |
| **対応 `schemaVersion`** | `1` |
| **HTTPメソッド** | `GET`（認証不要・パブリックアクセス） |
| **Content-Type** | `application/json; charset=utf-8` |
| **更新頻度 / キャッシュ** | 数分間隔で自動更新（`Cache-Control: public, max-age=60`、`ETag` / `Last-Modified` 対応） |
| **データサイズ目安** | 約 250〜400 KB（常時 200〜350 件前後のレコードを収録） |

### AIエージェントの基本3ステップ

1. **一時取得・キャッシュ**: `videos.json` を `/tmp/niji_videos.json` 等に一度ダウンロードする（60秒以内の複数質問では再ダウンロードせずローカルファイルを再利用する）。
2. **ローカルでの絞り込みとJST変換**: スクリプト（`python3` または `jq`）を用いて、必要な `status`・期間・キーワードでフィルタリングし、日時を **UTC から JST（`UTC+9`）** に変換する。
3. **構造化して回答**: `generatedAt`（データ更新時刻）を基準として明記し、クリック可能な YouTube URL とともに簡潔に提示する。

> [!IMPORTANT]
> **コンテキストウィンドウ保護ルール**: `videos.json` は約 300 KB 超あり、各要素に最大500文字の `description` を含みます。生のJSON全文をそのままLLMのコンテキストに読み込まず、必ずスクリプト等で必要なレコード・フィールドのみを抽出してから読み取ってください。

---

## 2. 収録対象とデータ保持期間

### 収録対象チャンネル

- **にじさんじ（JP）** 所属ライバー
- **NIJISANJI EN**（および旧 NIJISANJI KR / ID 出身ライバー）
- **公式・ユニットチャンネル**（`にじさんじ`、`NIJISANJI EN`、`ROF-MAO`、`ChroNoiR`、`VOLTACTION`、`いずれ菖蒲か杜若`、`すぷれあ` など）

### `status`（種別・状態）と保持期間

`videos` 配列内の各アイテムは、以下の **5種類の `status`** のいずれかを持ちます。

| `status` | 意味 | 収録・保持条件 | 主な参照時刻フィールド |
| :--- | :--- | :--- | :--- |
| `"live"` | **配信中**（ライブ配信・プレミア公開中） | 現在配信中のすべての枠 | `actualStartAt`（開始時刻） |
| `"upcoming"` | **配信予定**（配信待機所・プレミア公開予定） | 公開されているすべての予定枠（※数週間〜数ヶ月先のフリーチャット枠等も含む） | `scheduledStartAt`（開始予定時刻） |
| `"ended"` | **配信終了**（配信後アーカイブ） | 配信終了時刻（`actualEndAt`）から **直近1日間（24時間）** | `actualStartAt` 〜 `actualEndAt` |
| `"video"` | **通常動画**（アップロード動画） | 公開時刻（`publishedAt`）から **直近1日間（24時間）** | `publishedAt`（公開時刻） |
| `"short"` | **ショート動画**（YouTube Shorts） | 公開時刻（`publishedAt`）から **直近1日間（24時間）** | `publishedAt`（公開時刻） |

---

## 3. JSONスキーマ定義

### ルートオブジェクト

```json
{
  "schemaVersion": 1,
  "generatedAt": "2026-12-19T09:47:42.134800749Z",
  "videos": [ ... ]
}
```

| フィールド | 型 | Null許容 | 説明 |
| :--- | :--- | :---: | :--- |
| `schemaVersion` | `integer` | No | スキーマバージョン（現在は `1`） |
| `generatedAt` | `string` | No | JSONスナップショット生成日時（UTC、RFC 3339 ナノ秒精度、末尾 `Z`） |
| `videos` | `array<object>` | No | 配信・動画オブジェクトの配列 |

### `videos[]` 要素のフィールド定義

| フィールド | 型 | Null許容 | 説明・仕様 |
| :--- | :--- | :---: | :--- |
| `videoId` | `string` | No | YouTube 動画ID（11文字、例: `"wOZyojRl910"`） |
| `channelId` | `string` | No | YouTube チャンネルID（`"UC..."` 形式） |
| `channelName` | `string` | No | 正規化済みのライバー名またはチャンネル名（例: `"不破湊"`, `"葛葉"`, `"Elira Pendora"`, `"ROF-MAO"`） |
| `title` | `string` | No | 配信・動画タイトル |
| `description` | `string` | No | 概要欄テキスト（**先頭から最大500文字**で切り詰め。空文字 `""` の場合あり） |
| `status` | `string` | No | `"live"` \| `"upcoming"` \| `"ended"` \| `"video"` \| `"short"` |
| `publishedAt` | `string` | No | YouTube上の公開日時（UTC、`YYYY-MM-DDTHH:MM:SSZ`）。**※ライブ配信では待機所作成日時やアーカイブ処理完了日時になるため注意** |
| `scheduledStartAt` | `string \| null` | Yes | 配信開始予定日時（UTC）。通常動画・ショート、および事前枠なしのゲリラ配信では `null` |
| `actualStartAt` | `string \| null` | Yes | 実際の配信開始日時（UTC）。`"live"` と `"ended"` で値が入る |
| `actualEndAt` | `string \| null` | Yes | 実際の配信終了日時（UTC）。`"ended"` のみ値が入る |
| `durationSeconds` | `integer \| null` | Yes | 動画・アーカイブの長さ（秒）。`"ended"`, `"video"`, `"short"` で値が入る |
| `viewCount` | `integer \| null` | Yes | 再生回数。`"upcoming"` やメンバー限定配信等では `null`（配信開始直後は `0` の場合あり） |
| `concurrentViewers` | `integer \| null` | Yes | 現在の同時接続視聴者数。`"live"` のみ値が入る（同接非公開枠・メン限枠では `null`） |

### `status` 別の値有無マトリクス

`○` = 常に値あり / `△` = 条件により `null` あり / `—` = 常に `null`

| フィールド | `live` | `upcoming` | `ended` | `video` | `short` |
| :--- | :---: | :---: | :---: | :---: | :---: |
| `videoId` / `channelId` / `channelName` / `title` / `description` / `publishedAt` | ○ | ○ | ○ | ○ | ○ |
| `scheduledStartAt` | △ *(注1)* | ○ | △ *(注1)* | — | — |
| `actualStartAt` | ○ | — | ○ | — | — |
| `actualEndAt` | — | — | ○ | — | — |
| `durationSeconds` | — | — | ○ | ○ | ○ |
| `viewCount` | △ *(注2)* | — | △ *(注2)* | △ *(注2)* | △ *(注2)* |
| `concurrentViewers` | △ *(注2)* | — | — | — | — |

- *(注1)* 待機所を事前に作らず開始した**ゲリラ配信**では `scheduledStartAt` が `null` になります。
- *(注2)* **メンバー限定配信（メン限）**や統計情報非公開の枠では `viewCount` や `concurrentViewers` が `null` になります。

### `videos` 配列のデフォルト並び順

配列は以下の3ブロックの順で並んでいます。

1. **`"live"` ブロック**: `actualStartAt` の**降順**（配信開始が新しい順）
2. **`"upcoming"` ブロック**: `scheduledStartAt` の**昇順**（開始予定時刻が近い順）
3. **`"ended"` / `"video"` / `"short"` 混在ブロック**: 完了・公開時刻（`"ended"` は `actualEndAt`、`"video"` と `"short"` は `publishedAt`）の**降順**（直近に終了または公開された順）

### レコード実例

```json
[
  {
    "videoId": "wOZyojRl910",
    "channelId": "UC6wvdADTJ88OfIbJYIpAaDA",
    "channelName": "不破湊",
    "title": "【VCR STORY】生きる【不破湊/にじさんじ】",
    "description": "そうさ\n\n▼お借りした素敵なイラスト...",
    "status": "live",
    "publishedAt": "2026-12-19T09:25:27Z",
    "scheduledStartAt": "2026-12-19T09:30:00Z",
    "actualStartAt": "2026-12-19T09:30:38Z",
    "actualEndAt": null,
    "durationSeconds": null,
    "viewCount": 7453,
    "concurrentViewers": 4644
  },
  {
    "videoId": "1DS-Lw5XGjg",
    "channelId": "UClS6k3w1sPwlVFqK3-yID5A",
    "channelName": "Ryu Hari",
    "title": "[SANDCASTLE] 砂の城を作るゲーム？！【にじさんじ／リュハリ】",
    "description": "...",
    "status": "upcoming",
    "publishedAt": "2026-12-19T07:58:59Z",
    "scheduledStartAt": "2026-12-19T10:00:00Z",
    "actualStartAt": null,
    "actualEndAt": null,
    "durationSeconds": null,
    "viewCount": null,
    "concurrentViewers": null
  },
  {
    "videoId": "OCS3oMSIuGs",
    "channelId": "UCXW4MqCQn-jCaxlX-nn-BYg",
    "channelName": "長尾景",
    "title": "【怖がり】クソビビる後輩を見てワラウ長尾景【長尾景/小清水透/海瀬四葉/にじさんじ】",
    "description": "...",
    "status": "short",
    "publishedAt": "2026-12-19T09:18:16Z",
    "scheduledStartAt": null,
    "actualStartAt": null,
    "actualEndAt": null,
    "durationSeconds": 25,
    "viewCount": 4311,
    "concurrentViewers": null
  }
]
```

---

## 4. URL・サムネイルの組み立て規則

JSONには完全なURL文字列が含まれないため、`videoId` と `channelId` から以下の規則でURLを生成してください。

- **配信・通常動画の視聴URL**（`status` が `"live"`, `"upcoming"`, `"ended"`, `"video"`）:
  - 標準: `https://www.youtube.com/watch?v={videoId}`
  - 短縮: `https://youtu.be/{videoId}`
- **ショート動画の視聴URL**（`status` が `"short"`）:
  - `https://www.youtube.com/shorts/{videoId}`
- **YouTube チャンネルURL**:
  - `https://www.youtube.com/channel/{channelId}`
- **サムネイル画像URL**:
  - 標準画質（確実性高）: `https://i.ytimg.com/vi/{videoId}/hqdefault.jpg`
  - 高解像度（一部動画で404の場合あり）: `https://i.ytimg.com/vi/{videoId}/maxresdefault.jpg`

---

## 5. AI解析時の重要ルールと落とし穴（必読）

> [!WARNING]
> 以下の6点はAIが誤答しやすいポイントです。クエリ作成・回答生成時に必ず遵守してください。

### ① タイムゾーンはすべて UTC（`Z`）— 必ず JST（`+09:00`）に変換する
- すべての日時文字列は **UTC** です。たとえば `"2026-12-19T12:00:00Z"` は昼の12時ではなく **日本時間（JST）の同日 21:00** です。
- 「今日の配信」「20時からの枠」「深夜の配信」などを判定する際は、必ず **JST（UTC+9）** に変換してから日付・時刻比較を行ってください。

### ② ライブ配信の時刻判定に `publishedAt` を使わない
- YouTubeの仕様上、ライブ配信（`"upcoming"`, `"live"`, `"ended"`）の `publishedAt` は「待機所を作成した日時（数週間前のこともある）」または「配信終了後にアーカイブ処理が完了した日時」になります。
- **正しい参照先**:
  - `"upcoming"` → `scheduledStartAt`
  - `"live"` → `actualStartAt`
  - `"ended"` → `actualStartAt`（開始）〜 `actualEndAt`（終了）
  - `"video"` / `"short"` → `publishedAt`

### ③ `"upcoming"` の長期待機所（フリーチャット・告知枠）を除外する
- `"upcoming"` には、年末や数ヶ月先に設定された常設フリーチャット枠やボイス告知枠が含まれます。
- ユーザーから「これからの配信予定」「今日の予定」を聞かれた場合は、`scheduledStartAt` が **`generatedAt` から24時間（または48時間）以内**、あるいは **対象日のJST当日中** の枠に絞って提示してください。

### ④ `null` 値を前提にソート・集計する
- `concurrentViewers` や `viewCount` で降順ソートする際、メン限枠等の `null` が混在すると型エラーになることがあります。必ず `null` を `-1` または `0` にフォールバックしてソートし、表示時は `null` を `"非公開"` と表記してください。

### ⑤ `description` は最大500文字で切り詰められている
- `description` は冒頭500文字までの収録です。コラボ相手、ハッシュタグ（`#...`）、プレイ中のゲーム名などは冒頭に記載されることが多いため検索に有効ですが、500文字以降のクレジットやタイムスタンプ全文が必要な場合のみ YouTube 側を直接参照してください。

### ⑥ ライバー名・海外ライバー・コラボ枠の検索ノウハウ
- `channelName` は `"葛葉"` や `"不破湊"` のようにYouTubeチャンネル名の装飾（`【にじさんじ】` 等）を除いた綺麗な名前が入っています。
- 海外ライバー（EN / 旧KR・ID）は `channelName` が英語表記（例: `"Ryu Hari"`, `"Meloco Kyoran"`, `"Elira Pendora"`）ですが、`title` にはカタカナ名（例: `リュハリ`, `メロコ`）が含まれるケースが多くあります。
- 自枠以外のコラボ出演枠も拾うため、特定ライバーを探す際は **`channelName` だけでなく `title` と `description` も含めて部分一致検索** するのが確実です。

---

## 6. 実践スクリプト・クエリ集

シェル実行が可能なAIエージェント環境（Muse、Claude Code、Antigravity 等）では、`jq` が未インストールの環境でも確実に動作する **`curl` + `python3`（標準ライブラリのみ）** の利用を推奨します。

### ステップ1: JSONの取得（60秒キャッシュ対応）

同一ターンや短時間の連続質問で何度も通信しないよう、60秒以内ならローカルキャッシュを再利用する取得コマンドです。

```bash
python3 - <<'EOF'
import os, time, urllib.request

URL = "https://storage.googleapis.com/niji-tuu-streams/v1/videos.json"
CACHE = "/tmp/niji_videos.json"

if not os.path.exists(CACHE) or (time.time() - os.path.getmtime(CACHE)) > 60:
    req = urllib.request.Request(URL, headers={"User-Agent": "Mozilla/5.0 (AI-Agent-Guide/1.0)"})
    with urllib.request.urlopen(req, timeout=15) as res, open(CACHE, "wb") as f:
        f.write(res.read())
print("Ready:", CACHE)
EOF
```

### レシピA: 現在配信中の枠一覧（同接数順・JST変換済み）

```bash
python3 - <<'EOF'
import json
from datetime import datetime, timezone, timedelta

JST = timezone(timedelta(hours=9))

def parse_utc(s):
    if not s:
        return None
    # ナノ秒が含まれる generatedAt 等にも Python 3.9+ で安全に対応
    base = s.rstrip("Z").split(".")[0]
    return datetime.fromisoformat(base).replace(tzinfo=timezone.utc)

def fmt_jst(s, fmt="%m/%d %H:%M"):
    dt = parse_utc(s)
    return dt.astimezone(JST).strftime(fmt) if dt else "-"

with open("/tmp/niji_videos.json", encoding="utf-8") as f:
    data = json.load(f)

lives = [v for v in data["videos"] if v["status"] == "live"]
lives.sort(key=lambda v: v["concurrentViewers"] if v["concurrentViewers"] is not None else -1, reverse=True)

print(f"データ更新: {fmt_jst(data['generatedAt'], '%Y-%m-%d %H:%M')} JST / 配信中: {len(lives)}件\n")
for v in lives:
    cv = f"{v['concurrentViewers']:,}人" if v["concurrentViewers"] is not None else "非公開"
    url = f"https://www.youtube.com/watch?v={v['videoId']}"
    print(f"- [{fmt_jst(v['actualStartAt'])}〜] {v['channelName']} (同接: {cv})")
    print(f"  {v['title']}")
    print(f"  {url}")
EOF
```

### レシピB: 直近24時間以内の配信予定一覧（長期フリーチャット枠を除外）

```bash
python3 - <<'EOF'
import json
from datetime import datetime, timezone, timedelta

JST = timezone(timedelta(hours=9))

def parse_utc(s):
    if not s:
        return None
    base = s.rstrip("Z").split(".")[0]
    return datetime.fromisoformat(base).replace(tzinfo=timezone.utc)

with open("/tmp/niji_videos.json", encoding="utf-8") as f:
    data = json.load(f)

gen_dt = parse_utc(data["generatedAt"])
limit_dt = gen_dt + timedelta(hours=24)

upcoming = []
for v in data["videos"]:
    if v["status"] == "upcoming" and v["scheduledStartAt"]:
        st = parse_utc(v["scheduledStartAt"])
        if st and st <= limit_dt:
            upcoming.append((st, v))

upcoming.sort(key=lambda x: x[0])
print(f"今後24時間以内の配信予定: {len(upcoming)}件\n")
for st, v in upcoming:
    jst_str = st.astimezone(JST).strftime("%m/%d %H:%M")
    url = f"https://www.youtube.com/watch?v={v['videoId']}"
    print(f"- [{jst_str}予定] {v['channelName']} | {v['title']} ({url})")
EOF
```

### レシピC: ライバー名・ゲーム名・企画タグの横断検索

`channelName`・`title`・`description` を大文字小文字を区別せずに横断検索し、ステータスごとに適切な時刻・URL形式で出力します。

```bash
python3 - "VCR" <<'EOF'
import json, sys
from datetime import datetime, timezone, timedelta

keyword = sys.argv[1].lower()
JST = timezone(timedelta(hours=9))

def fmt_jst(s):
    if not s:
        return "-"
    base = s.rstrip("Z").split(".")[0]
    dt = datetime.fromisoformat(base).replace(tzinfo=timezone.utc)
    return dt.astimezone(JST).strftime("%m/%d %H:%M")

def fmt_dur(sec):
    if sec is None:
        return ""
    h, rem = divmod(sec, 3600)
    m, s = divmod(rem, 60)
    return f"{h}:{m:02d}:{s:02d}" if h else f"{m}:{s:02d}"

with open("/tmp/niji_videos.json", encoding="utf-8") as f:
    data = json.load(f)

hits = [
    v for v in data["videos"]
    if keyword in v["channelName"].lower()
    or keyword in v["title"].lower()
    or keyword in v["description"].lower()
]

print(f"「{sys.argv[1]}」の検索結果: {len(hits)}件\n")
for v in hits:
    st = v["status"]
    cv = f"{v['concurrentViewers']:,}人" if v["concurrentViewers"] is not None else "非公開"
    vc = f"{v['viewCount']:,}回" if v["viewCount"] is not None else "非公開"
    if st == "live":
        when = f"配信中 ({fmt_jst(v['actualStartAt'])}〜 / 同接:{cv})"
    elif st == "upcoming":
        when = f"配信予定 ({fmt_jst(v['scheduledStartAt'])}〜)"
    elif st == "ended":
        when = f"配信終了 ({fmt_jst(v['actualStartAt'])}〜{fmt_jst(v['actualEndAt'])} / {fmt_dur(v['durationSeconds'])} / {vc})"
    else:
        label = "ショート" if st == "short" else "動画"
        when = f"{label} ({fmt_jst(v['publishedAt'])}公開 / {fmt_dur(v['durationSeconds'])} / {vc})"

    url = (
        f"https://www.youtube.com/shorts/{v['videoId']}"
        if st == "short"
        else f"https://www.youtube.com/watch?v={v['videoId']}"
    )
    print(f"- [{when}] {v['channelName']} | {v['title']}\n  {url}")
EOF
```

### 参考: `jq` が利用可能な環境向けの軽量ワンライナー

`jq` の `fromdateiso8601` は小数秒（`generatedAt` のナノ秒）を受け付けないため、`sub("\\.[0-9]+Z$"; "Z")` で小数秒を除去してから変換します。

```bash
curl -s https://storage.googleapis.com/niji-tuu-streams/v1/videos.json | jq -r '
  def jst: if . == null then "-" else (sub("\\.[0-9]+Z$"; "Z") | fromdateiso8601 + 32400 | strftime("%m/%d %H:%M")) end;
  "更新: " + (.generatedAt | jst) + " JST",
  (.videos
    | map(select(.status == "live"))
    | sort_by(-(.concurrentViewers // -1))[]
    | "- [\(.actualStartAt | jst)〜] \(.channelName) (同接:\(.concurrentViewers // "非公開")) \(.title) https://youtu.be/\(.videoId)")
'
```

### シェル実行環境がないAI（Web Fetchのみ）での利用指針

コード実行ツールを持たず URL フェッチツールのみを持つAI環境では、以下の手順で処理してください。

1. `https://storage.googleapis.com/niji-tuu-streams/v1/videos.json` を取得する。
2. 配列先頭に `"live"`、続いて `"upcoming"` が並んでいる性質を利用し、現在の配信状況や直近の予定を調べる場合は**先頭ブロックを優先的に参照**する（ツール側で先頭テキストが切り詰められる場合でも `"live"` と直近の `"upcoming"` は先頭に含まれています）。
3. 時刻の末尾 `Z` を確認し、必ず **+9時間（日付またぎに注意：UTC `15:00Z` 以降は翌日の JST `00:00` 以降）** してユーザーへ案内する。

---

## 7. ユーザーへの回答フォーマット指針

AIがユーザーに結果を提示する際は、以下のルールを守ると視認性と信頼性が高まります。

1. **データ基準時刻の明示**: 冒頭または末尾に `generatedAt` をJSTに変換した時刻（例: `※2026/12/19 18:47 JST 時点のデータ`）を添える。
2. **ステータスに応じた情報整理**:
   - **配信中 (`live`)**: ライバー名、タイトル、開始時刻（JST）、同時接続数、視聴リンク
   - **配信予定 (`upcoming`)**: 開始予定時刻（JST）順のタイムテーブル形式、ライバー名、タイトル、待機所リンク
   - **配信後 (`ended`) / 動画 (`video`, `short`)**: ライバー名、タイトル、配信時間（`durationSeconds` を `X時間Y分` や `M分S秒` に変換）、再生回数、リンク
3. **データの保持範囲に関する補足**: 「2日前・先週の配信」などを聞かれた場合は、「このデータソース（`videos.json`）には配信終了後・動画公開後 **24時間以内** のデータのみが含まれるため、それ以前の過去アーカイブは含まれない」旨を正確に伝える。

---

## 8. Muse 向け実践ユースケース別ワークフロー

Muse などのパーソナルAIエージェントで定期実行タスク（スケジュール実行）や常駐ルール（`AGENTS.md` / カスタムメモリ）と組み合わせて運用するための実践手順です。

### ユースケース①：毎朝の配信スケジュール＆前日ハイライト通知（モーニングブリーフィング）

毎朝（例: `07:30 JST`）に定期実行し、**「朝の時点で配信中の枠」「今日〜翌朝05:00までの配信予定」「前日〜今朝の注目アーカイブ・新着動画」** を1通のダイジェストにまとめる手順です。

#### 設計のポイント
- **「今日」の区切りを翌朝 `05:00 JST` までにする**: VTuberの配信は `24:00`（`00:00 JST`）をまたぐ深夜枠が多いため、`00:00〜23:59` ではなく **実行時刻〜翌朝 `05:00 JST`** を「今日の予定」として抽出すると深夜枠を取りこぼしません。
- **長期フリーチャット枠の自動除外**: 翌朝 `05:00 JST` を上限にすることで、数ヶ月先の常設フリーチャット枠が自然に除外されます。
- **情報量のコントロール**: 全ライバーの終了済み枠は1日100件を超えるため、全体振り返りは「再生数上位 Top 5」等に絞り、登録済みの推しライバー分のみ全件リストアップすると読みやすくなります。

#### 実行スクリプト（朝刊ダイジェスト抽出）

```bash
python3 - <<'EOF'
import json, urllib.request
from datetime import datetime, timezone, timedelta

URL = "https://storage.googleapis.com/niji-tuu-streams/v1/videos.json"
JST = timezone(timedelta(hours=9))

def parse_utc(s):
    if not s:
        return None
    return datetime.fromisoformat(s.rstrip("Z").split(".")[0]).replace(tzinfo=timezone.utc)

def fmt_jst(s, fmt="%H:%M"):
    dt = parse_utc(s)
    return dt.astimezone(JST).strftime(fmt) if dt else "-"

req = urllib.request.Request(URL, headers={"User-Agent": "Mozilla/5.0 (Muse-Morning-Brief/1.0)"})
with urllib.request.urlopen(req, timeout=15) as res:
    data = json.loads(res.read().decode("utf-8"))

now_jst = parse_utc(data["generatedAt"]).astimezone(JST)
# 翌朝 05:00 JST までを「本日分の予定」として扱う（早朝0〜4時台に実行した場合は当日の05:00＋24時間）
base_day = now_jst.date() if now_jst.hour >= 5 else (now_jst - timedelta(days=1)).date()
window_end = datetime(base_day.year, base_day.month, base_day.day, 5, 0, tzinfo=JST) + timedelta(days=1)

videos = data["videos"]

# 1. 現在配信中（朝活・深夜継続枠）
lives = [v for v in videos if v["status"] == "live"]
lives.sort(key=lambda v: v["concurrentViewers"] if v["concurrentViewers"] is not None else -1, reverse=True)

# 2. 本日〜翌朝05:00 JSTまでの配信予定
upcoming_today = []
for v in videos:
    if v["status"] == "upcoming" and v["scheduledStartAt"]:
        st_jst = parse_utc(v["scheduledStartAt"]).astimezone(JST)
        if st_jst <= window_end:
            upcoming_today.append((st_jst, v))
upcoming_today.sort(key=lambda x: x[0])

# 3. 直近24時間の注目アーカイブ・通常動画（再生数 Top 5）
archives = [v for v in videos if v["status"] in ("ended", "video") and v["viewCount"] is not None]
archives.sort(key=lambda v: v["viewCount"], reverse=True)

print(f"# にじさんじ朝刊ダイジェスト ({now_jst.strftime('%Y/%m/%d %H:%M')} JST時点)\n")

print(f"## 配信中 ({len(lives)}件)")
for v in lives:
    cv = f"{v['concurrentViewers']:,}人" if v["concurrentViewers"] is not None else "非公開"
    print(f"- [{fmt_jst(v['actualStartAt'])}〜] {v['channelName']} ({cv}) | {v['title']} https://youtu.be/{v['videoId']}")

print(f"\n## 本日〜翌05:00の配信予定 ({len(upcoming_today)}件)")
for st_jst, v in upcoming_today:
    t_label = st_jst.strftime("%H:%M") if st_jst.date() == now_jst.date() else st_jst.strftime("翌%H:%M")
    print(f"- [{t_label}] {v['channelName']} | {v['title']} https://youtu.be/{v['videoId']}")

print("\n## 直近24時間の注目アーカイブ・動画 Top 5")
for v in archives[:5]:
    kind = "動画" if v["status"] == "video" else "配信アーカイブ"
    print(f"- [{kind} / {v['viewCount']:,}回] {v['channelName']} | {v['title']} https://youtu.be/{v['videoId']}")
EOF
```

> [!TIP]
> **朝時点での注意**: にじさんじライバーの夜の配信待機所は、当日の昼〜夕方（12:00〜18:00 JST頃）に新しく立つケースが多くあります。朝の通知では「現時点で判明している予定枠」であることを一言添え、必要であれば夕方（例: `18:00 JST`）にもう一度夜の部のスケジュール通知を走らせる2部制が効果的です。

---

### ユースケース②：推しライバー専用の監視ルール（自枠・コラボ検知＆重複通知防止）

5〜15分間隔などの定期チェックで、登録した「推しライバー」の動き（新規待機所の作成、ゲリラ配信開始、予定時刻の変更、動画/ショート投稿、**他ライバー枠でのコラボ・言及**）だけを漏れなく・重複なく通知する手順です。

#### 推し監視の3つの重要ルール

1. **3段階マッチングで自枠もコラボも拾う**:
   - **自枠・所属ユニット枠**: `channelName` または `channelId` の完全一致（例: `"不破湊"`, `"ROF-MAO"`）。自枠を100%確実に検知できます。
   - **表記ゆれ・愛称・コラボ名キーワード**: `title` と `description` に対する部分一致（例: `"ふわっち"`, `"かなえぼし"`, 海外ライバーのカタカナ名 `"リュハリ"` など）。
   - **短名ライバーの一般語誤爆防止（正規表現）**: 「叶」「える」「杏」など1〜2文字の名前を単純部分一致させると、「夢が**叶**う」「見**える**」等の一般文に誤爆します。短い名前は `channelName` 完全一致に加え、他枠検索には括弧や区切り文字（`【.../叶】`、`×叶`、`#叶` 等）を伴う正規表現境界パターンを使用してください。
2. **状態ファイル（`oshi_state.json`）による差分検知と重複防止**:
   - `videoId` ごとに前回の `status` と `scheduledStartAt` をローカルJSONに保存し、以下の**状態遷移が起きた時だけ**通知します。
     - **新規枠検知**: 未記録の `videoId` が現れた時（待機所作成、ゲリラ開始、新着動画/ショート公開）
     - **配信開始検知**: `upcoming` → `live` に変化した時
     - **予定時刻変更検知**: `upcoming` のまま `scheduledStartAt` が変更（開始時間の繰り下げ・繰り上げ）された時
     - *(任意)* **配信終了検知**: `live` → `ended` に変化した時（不要なら通知対象から外す）
3. **初回実行時の大量通知（フラッド）防止**:
   - 状態ファイルがまだ存在しない初回実行時は、過去24時間の終了済み枠（`ended` / `video` / `short`）をすべて通知すると十数件の通知が一気に飛んでしまいます。初回のみ「現在 `live` または直近 `upcoming` の枠」だけを案内し、終了済み枠は状態ファイルへの記録（既読化）のみ行うのが安全です。

#### 実行スクリプト（差分監視・重複通知防止付き）

```bash
python3 - <<'EOF'
import json, os, re, time, urllib.request
from datetime import datetime, timezone, timedelta

URL = "https://storage.googleapis.com/niji-tuu-streams/v1/videos.json"
STATE_PATH = os.path.expanduser("~/.local/state/niji-tuu/oshi_state.json")
JST = timezone(timedelta(hours=9))

# ▼ ユーザーの推しライバーに合わせて編集するルール定義
OSHI_RULES = [
    {
        "label": "不破湊",
        "channels": ["不破湊", "ROF-MAO"],          # channelName または channelId 完全一致
        "keywords": ["不破湊", "ふわっち"],          # 他枠タイトル・概要欄の部分一致
        "patterns": [],                             # 短名誤爆防止用の正規表現（必要な場合のみ）
    },
    {
        "label": "叶",
        "channels": ["叶", "ChroNoiR"],
        "keywords": ["かなえ", "ChroNoiR", "くろのわ"],
        # 「叶う」「叶える」への誤爆を防ぎ、括弧・スラッシュ・スペース・ハッシュタグ等と隣接する「叶」のみ検知
        "patterns": [r"(?:^|[【\[／/・\s×@#])叶(?:$|[】\]／/・\s×様さんくん])"],
    },
]

NOTIFY_ON_ENDED = False  # 配信終了(live→ended)も通知したい場合は True に変更

def parse_utc(s):
    if not s:
        return None
    return datetime.fromisoformat(s.rstrip("Z").split(".")[0]).replace(tzinfo=timezone.utc)

def fmt_jst(s):
    dt = parse_utc(s)
    return dt.astimezone(JST).strftime("%m/%d %H:%M") if dt else "未定"

def match_rule(v, rule):
    if v["channelName"] in rule["channels"] or v["channelId"] in rule["channels"]:
        return "自枠/ユニット枠"
    text = f"{v['title']}\n{v['description']}"
    text_lower = text.lower()
    for kw in rule.get("keywords", []):
        if kw.lower() in text_lower:
            return f"コラボ/言及({kw})"
    for pat in rule.get("patterns", []):
        if re.search(pat, text):
            return "コラボ/言及"
    return None

req = urllib.request.Request(URL, headers={"User-Agent": "Mozilla/5.0 (Muse-Oshi-Monitor/1.0)"})
with urllib.request.urlopen(req, timeout=15) as res:
    data = json.loads(res.read().decode("utf-8"))

os.makedirs(os.path.dirname(STATE_PATH), exist_ok=True)
is_first_run = not os.path.exists(STATE_PATH)
prev_state = {}
if not is_first_run:
    with open(STATE_PATH, encoding="utf-8") as f:
        prev_state = json.load(f)

now_ts = int(time.time())
# 48時間以内に観測されたエントリは保持し、一時的な取得漏れによる再通知を防止しつつ古いIDを自動掃除
next_state = {
    vid: info for vid, info in prev_state.items()
    if now_ts - info.get("lastSeen", 0) < 172800
}

notifications = []
gen_dt = parse_utc(data["generatedAt"])

for v in data["videos"]:
    matched = []
    for rule in OSHI_RULES:
        reason = match_rule(v, rule)
        if reason:
            matched.append(f"{rule['label']}({reason})")
    if not matched:
        continue

    vid = v["videoId"]
    st = v["status"]
    sched = v["scheduledStartAt"]
    old = prev_state.get(vid)

    next_state[vid] = {
        "status": st,
        "scheduledStartAt": sched,
        "lastSeen": now_ts,
    }

    # 初回実行時は過去アーカイブの大量通知を抑止し、現在配信中または今後48時間以内の予定枠のみ通知
    if is_first_run:
        if st == "live":
            notifications.append(("配信中", matched, v))
        elif st == "upcoming" and sched and (parse_utc(sched) - gen_dt) <= timedelta(hours=48):
            notifications.append(("配信予定", matched, v))
        continue

    # 2回目以降の差分判定
    if old is None:
        label_map = {
            "live": "ゲリラ配信開始/新規配信中",
            "upcoming": "新規待機所作成",
            "video": "新着動画公開",
            "short": "新着ショート公開",
            "ended": "配信アーカイブ追加",
        }
        if st != "ended" or NOTIFY_ON_ENDED:
            notifications.append((label_map.get(st, st), matched, v))
    elif old["status"] != st:
        if st == "live":
            notifications.append(("配信開始", matched, v))
        elif st == "ended" and NOTIFY_ON_ENDED:
            notifications.append(("配信終了", matched, v))
    elif st == "upcoming" and old.get("scheduledStartAt") != sched:
        old_t = fmt_jst(old.get("scheduledStartAt"))
        new_t = fmt_jst(sched)
        notifications.append((f"予定時刻変更({old_t}→{new_t})", matched, v))

with open(STATE_PATH, "w", encoding="utf-8") as f:
    json.dump(next_state, f, ensure_ascii=False, indent=2)

if not notifications:
    print("NO_NEW_EVENTS")
else:
    for ev, matched, v in notifications:
        st = v["status"]
        url = f"https://www.youtube.com/shorts/{v['videoId']}" if st == "short" else f"https://youtu.be/{v['videoId']}"
        when = (
            f"{fmt_jst(v['actualStartAt'])}開始" if st == "live"
            else f"{fmt_jst(v['scheduledStartAt'])}予定" if st == "upcoming"
            else f"{fmt_jst(v['publishedAt'])}公開"
        )
        print(f"- 【{ev}】{', '.join(matched)} | {when}\n  {v['channelName']}: {v['title']}\n  {url}")
EOF
```

> [!IMPORTANT]
> **Muse の定期監視タスクでの通知制御**: スクリプトの出力が `NO_NEW_EVENTS` の場合は、ユーザーへ「変化ありませんでした」と毎回メッセージを送るのではなく、**通知をスキップ（サイレント終了）** するよう Muse の定期タスク指示に明記してください。

---

### ユースケース③：事前指定キーワードの配信枠検知＆開始N分前リマインド通知

事前に指定したゲーム名やジャンル（例：「マイクラ」「雑談」「歌枠」「APEX」など）に関連する配信について、**① 待機所（枠）が立ったタイミング（またはゲリラ配信が始まった瞬間）** や **② 配信開始の N分前（例：15分前）** に自動通知する手順です。

#### 設計の3つのポイント

1. **表記ゆれ（エイリアス）をセットで登録する**:
   - たとえばユーザーが「マイクラ」を指定した場合でも、実際の配信タイトルは `【Minecraft】` や `マインクラフト` と表記されるケースが多くあります。AI側で設定を作成する際は、**日本語略称・正式名称・英語表記を1つのキーワードグループ（例: `["マイクラ", "マインクラフト", "minecraft"]`）に展開** して検索することで取りこぼしを防げます。
2. **「枠が立ったとき」と「開始N分前」の2段階フラグ管理**:
   - 状態ファイル（`keyword_state.json`）で `videoId` ごとに `notifiedCreated`（枠作成通知済み）と `notifiedReminder`（開始前リマインド済み）を分けて記録します。
   - これにより、「枠が立った時だけ通知」「開始15分前だけ通知」「枠が立った時と開始15分前の両方通知」を自由に選べます。
   - **重複通知の自動抑止**: 配信開始の10分前に急遽待機所が立った場合など、枠作成検知とN分前ウィンドウが同時に重なった場合は「開始◯分前」の通知1回にまとめて二重通知を防ぎます。また、`scheduledStartAt`（開始予定時刻）が延期・変更された場合は `notifiedReminder` を自動リセットし、変更後の時刻のN分前に改めてリマインドします。
3. **対象は `upcoming` と `live` のみに絞る**:
   - 「これから見られる配信・今やっている配信」を通知するため、終了済みアーカイブ（`ended`）やショート動画（`short`）は除外し、さらに数ヶ月先のフリーチャット枠に反応しないよう `scheduledStartAt` が今後7日以内の枠に限定します。

#### 実行スクリプト（枠作成検知 ＋ 開始N分前リマインド対応）

5分おき等の定期タスクで実行するスクリプトです。`KEYWORD_RULES` の `notify_on_created` と `remind_minutes_before` で通知タイミングを制御できます。

```bash
python3 - <<'EOF'
import json, os, time, urllib.request
from datetime import datetime, timezone, timedelta

URL = "https://storage.googleapis.com/niji-tuu-streams/v1/videos.json"
STATE_PATH = os.path.expanduser("~/.local/state/niji-tuu/keyword_state.json")
JST = timezone(timedelta(hours=9))

# ▼ 事前指定キーワードの設定例
# - notify_on_created: True にすると枠が立った時点（またはゲリラ開始時）に通知
# - remind_minutes_before: 整数 N（例: 15）にすると開始N分前以内に入った時点で通知（不要なら None）
KEYWORD_RULES = [
    {
        "name": "マイクラ",
        "keywords": ["マイクラ", "マインクラフト", "minecraft"],
        "notify_on_created": True,
        "remind_minutes_before": 15,
    },
]

MAX_UPCOMING_DAYS = 7  # 常設フリーチャット枠などを除外するため7日先までに限定

def parse_utc(s):
    if not s:
        return None
    return datetime.fromisoformat(s.rstrip("Z").split(".")[0]).replace(tzinfo=timezone.utc)

def fmt_jst(s):
    dt = parse_utc(s)
    return dt.astimezone(JST).strftime("%m/%d %H:%M") if dt else "未定"

req = urllib.request.Request(URL, headers={"User-Agent": "Mozilla/5.0 (Muse-Keyword-Monitor/1.0)"})
with urllib.request.urlopen(req, timeout=15) as res:
    data = json.loads(res.read().decode("utf-8"))

os.makedirs(os.path.dirname(STATE_PATH), exist_ok=True)
prev_state = {}
if os.path.exists(STATE_PATH):
    with open(STATE_PATH, encoding="utf-8") as f:
        prev_state = json.load(f)

now_utc = datetime.now(timezone.utc)
now_ts = int(time.time())
# 48時間以内に観測された状態を保持し、古いエントリは自動削除
next_state = {
    k: info for k, info in prev_state.items()
    if now_ts - info.get("lastSeen", 0) < 172800
}

notifications = []

for v in data["videos"]:
    st = v["status"]
    if st not in ("upcoming", "live"):
        continue

    sched_dt = parse_utc(v["scheduledStartAt"])
    if st == "upcoming" and sched_dt and (sched_dt - now_utc) > timedelta(days=MAX_UPCOMING_DAYS):
        continue

    text_lower = f"{v['title']}\n{v['description']}".lower()

    for rule in KEYWORD_RULES:
        matched_kw = next((kw for kw in rule["keywords"] if kw.lower() in text_lower), None)
        if not matched_kw:
            continue

        state_key = f"{rule['name']}::{v['videoId']}"
        rec = prev_state.get(state_key, {
            "notifiedCreated": False,
            "notifiedReminder": False,
            "scheduledStartAt": v["scheduledStartAt"],
        })

        # 開始予定時刻が変更された場合は開始前リマインドを再送できるようリセット
        if rec.get("scheduledStartAt") != v["scheduledStartAt"]:
            rec["notifiedReminder"] = False
            rec["scheduledStartAt"] = v["scheduledStartAt"]

        remind_min = rule.get("remind_minutes_before")
        in_remind_window = False
        mins_left = None
        if remind_min is not None and st == "upcoming" and sched_dt:
            mins_left = int((sched_dt - now_utc).total_seconds() // 60)
            # 定期実行のタイミング誤差を考慮し、予定時刻の5分過ぎ〜N分前を判定窓とする
            if -5 <= mins_left <= remind_min:
                in_remind_window = True

        # ① 開始N分前リマインド（枠作成と同時にN分前以内だった場合もこちらに一本化して二重通知を防止）
        if in_remind_window and not rec["notifiedReminder"]:
            timing = f"まもなく開始（あと約{max(mins_left, 0)}分）" if mins_left >= 0 else "開始予定時刻"
            notifications.append((f"{rule['name']}：{timing}", v))
            rec["notifiedReminder"] = True
            rec["notifiedCreated"] = True
        # ② 枠が立ったとき（または事前枠なしで配信中になったゲリラ枠）の通知
        elif rule.get("notify_on_created") and not rec["notifiedCreated"]:
            ev = "新規配信枠が立ちました" if st == "upcoming" else "配信中（ゲリラ/開始済み）"
            notifications.append((f"{rule['name']}：{ev}", v))
            rec["notifiedCreated"] = True
            if st == "live":
                rec["notifiedReminder"] = True

        rec["lastSeen"] = now_ts
        next_state[state_key] = rec

with open(STATE_PATH, "w", encoding="utf-8") as f:
    json.dump(next_state, f, ensure_ascii=False, indent=2)

if not notifications:
    print("NO_NEW_EVENTS")
else:
    for header, v in notifications:
        when = (
            f"{fmt_jst(v['scheduledStartAt'])}開始予定"
            if v["status"] == "upcoming"
            else f"{fmt_jst(v['actualStartAt'])}〜配信中"
        )
        print(f"- 【{header}】{when}\n  {v['channelName']}: {v['title']}\n  https://youtu.be/{v['videoId']}")
EOF
```

---

### ユースケース④：大型企画・箱イベント・大会の横断トラッキング

VCR（GTA / Rust 等）、にじさんじ甲子園、大型マイクラ鯖、APEX大会、ライブ同時視聴（`#にじきみ` 等）などの期間中に、参加枠を一括で把握する手順です。

1. **複数キーワードの OR 検索で漏れを防ぐ**:
   - 同じ企画でもライバーによってタイトル表記が揺れます（例: `VCR STORY`, `#VCRSTORY`, `#vcrstory`, `GTA` など）。企画名＋公式ハッシュタグを小文字化して OR 条件で `title` / `description` から抽出します。
2. **「今見るべき枠」と「切り抜き・振り返り」を分けて提示する**:
   - **`live`**: `concurrentViewers` 降順で並べ、現在どの視点が盛り上がっているか・何視点が同時稼働中かを提示する。
   - **`upcoming`**: `scheduledStartAt` 昇順で並べ、次にどのライバーが合流・開始するかを提示する。
   - **`video` / `short`**: 直近24時間に投稿された公式切り抜きやダイジェスト動画を別枠でまとめると、長時間配信を追えないユーザーに喜ばれます。

---

### Muse への登録用プロンプト・ルール設定テンプレート

Muse の常駐設定ファイル（`AGENTS.md` 等）やスケジュールタスクにそのまま貼り付けて使える設定文の例です。

#### ① `AGENTS.md`（常駐メモリへの推し設定＆スキル紐付け例）

```markdown
## にじさんじ配信チェック設定
- にじさんじの配信・動画情報を調べる際は `nijisanji-streams` ガイド（`<GitHubのRaw URL: https://raw.githubusercontent.com/ユーザー名/リポジトリ名/main/SKILL.md>`）を参照し、`https://storage.googleapis.com/niji-tuu-streams/v1/videos.json` からデータを取得すること。
- 継続セッション中も過去の会話履歴の記憶だけで判断せず、1日1回（または私から更新・再読込を指示した時）に上記 GitHub URL へ直接アクセスして先頭の `version` を確認し、記憶しているバージョンより上がっていた場合は古い記憶を破棄して最新全文を読み直すこと（ローカルにキャッシュしている場合は上書き保存すること）。
- 時刻はすべて JST（日本時間）で案内し、配信予定は断りがない限り今後24時間以内の枠に絞ること（長期フリーチャット枠は除外）。
- 私の推しライバーは以下の通り。スケジュール確認時は全体の注目枠に加えて、推しライバーの自枠・ユニット枠・他枠コラボ言及を最優先でピックアップすること：
  - 不破湊（ユニット: ROF-MAO / 愛称: ふわっち）
  - 叶（ユニット: ChroNoiR / コラボ名: くろのわ、かなえぼし 等）
```

#### ② Muse 定期タスク指示文の例（毎朝のスケジュール通知）

```markdown
毎朝 07:30 に `nijisanji-streams` スキルの「ユースケース①（モーニングブリーフィング）」の手順を実行してください。
1. 現在配信中の枠、本日〜翌朝05:00 JSTまでの配信予定、直近24時間の注目アーカイブTop 5を取得する。
2. 私の推しライバーに関連する枠（自枠・コラボ）がある場合は冒頭でハイライトする。
3. タイムテーブル形式で簡潔にまとめて通知する。
```

#### ③ Muse 定期タスク指示文の例（推しライバーの差分監視）

```markdown
10分おきに `nijisanji-streams` スキルの「ユースケース②（推しライバー専用監視）」スクリプトを実行してください。
- 出力が `NO_NEW_EVENTS` の場合は何も通知せず静かに終了してください。
- 新規待機所、配信開始（ゲリラ含む）、開始予定時刻の変更、新着動画・ショート、他枠コラボが検知された場合のみ、イベント種別・開始時刻(JST)・タイトル・YouTubeリンクを即座に通知してください。
```

#### ④ Muse 定期タスク指示文の例（キーワード配信監視・開始前リマインド）

```markdown
5分おきに `nijisanji-streams` スキルの「ユースケース③（事前指定キーワードの配信枠検知＆開始N分前リマインド通知）」を実行してください。
- 監視キーワードは「マイクラ」（表記ゆれとして `マイクラ`, `マインクラフト`, `minecraft` を含む）とし、新しく配信枠が立った時と、配信開始15分前の両方で通知してください。
- 出力が `NO_NEW_EVENTS` の場合は何も通知せず静かに終了してください。
```

---

## 9. GitHubリポジトリURL直接参照・継続セッション時の更新と再読み込みルール

`git` コマンドを使わず、GitHub リポジトリ上のガイドURLを Muse から直接参照して長期間継続使用する場合は、フロントマターの `version` を基準に以下のルールで最新化を行います。

1. **Raw URL での直接取得（`git` 不要・HTMLノイズ回避）**
   - GitHub 上のファイルを参照する際は、通常のWebページURL（`https://github.com/<owner>/<repo>/blob/...`）ではなく、プレーンなマークダウンのみを返す **Raw URL（`https://raw.githubusercontent.com/<owner>/<repo>/<branch>/...`）** に HTTP（Web Fetch / `urllib` / `curl`）で直接アクセスする（通常URLを指定された場合も Raw URL に変換して取得すること）。
   - ※GitHub の Raw URL には最大約5分間のCDNキャッシュがあるため、GitHub 上で更新した直後に強制再取得する場合は URL 末尾に `?t=<現在時刻のUNIX秒>` を付与してキャッシュを回避する。
2. **`version` 比較と継続チャットにおける古い記憶の破棄（重要）**
   - 1日1回（例：毎朝のブリーフィング実行前）またはユーザーから「ガイドを読み直して」「更新を確認して」と指示された際、リポジトリ上の最新ファイル先頭にあるフロントマターの `version` を確認する。
   - **セッション内で認識している `version`（またはローカル保存ファイルの `version`）より上がっていた場合は、過去の会話履歴に残っている旧バージョンの手順を破棄して最新全文を読み直し**（ローカルにファイルを保存している場合は上書き保存し）、新しい手順に従って処理を実行すること。
3. **スキーマ不一致時の自動再確認**
   - `videos.json` の `schemaVersion` が本ガイド記載の対応バージョン（`1`）と異なっていた場合や、未知の `status` を検知した場合も、同様に GitHub リポジトリ上の最新ガイドへ直接アクセスして更新の有無を確認すること。
