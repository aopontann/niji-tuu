# Muse 向け実践ユースケース別ワークフロー＆設定テンプレート

[GUIDE.md](../GUIDE.md) の実践ユースケース集です。Muse などのパーソナル AI エージェントで定期実行タスク（スケジュール実行）や常駐ルール（`AGENTS.md` / カスタムメモリ）と組み合わせて運用するための手順とテンプレートをまとめています。

> [!IMPORTANT]
> サーバー側キャッシュが **5分間** のため、定期監視タスクの実行間隔は **5分以上（推奨 5〜15分）** に設定してください。また、以下スクリプトは必要な `status` のみを並列取得して通信量を抑えています。

---

## ユースケース①：毎朝の配信スケジュール＆前日ハイライト通知（モーニングブリーフィング）

毎朝（例: `07:30 JST`）に定期実行し、**「朝の時点で配信中の枠」「今日〜翌朝05:00までの配信予定」「前日〜今朝の注目アーカイブ・新着動画」** を1通のダイジェストにまとめる手順です（`live`, `upcoming`, `ended`, `video` の4種別を取得）。

### 設計のポイント
- **「今日」の区切りを翌朝 `05:00 JST` までにする**: 深夜枠を取りこぼさないよう、`fetched_at` 〜翌朝 `05:00 JST` を「本日の予定」として抽出します。
- **長期フリーチャット枠の自動除外**: 翌朝 `05:00 JST` を上限にすることで、`upcoming` 末尾の数週間先の枠が自然に除外されます。
- **情報量のコントロール**: 全体の終了済み枠は再生数上位 Top 5 に絞り、推しライバー分は別途ピックアップします。

### 実行スクリプト（朝刊ダイジェスト抽出）

```bash
python3 - <<'EOF'
import concurrent.futures, gzip, json, re, urllib.request
from datetime import datetime, timezone, timedelta

URL = "https://mcp.niji-tuu.app/mcp"
UA = "niji-mcp/muse-morning-brief"
JST = timezone(timedelta(hours=9))

def fetch_status(status):
    payload = json.dumps({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {"name": "list-streams", "arguments": {"status": status}},
    }).encode("utf-8")
    req = urllib.request.Request(
        URL, data=payload, method="POST",
        headers={
            "User-Agent": UA,
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
            "Accept-Encoding": "gzip",
        },
    )
    with urllib.request.urlopen(req, timeout=20) as res:
        body = res.read()
        if res.headers.get("Content-Encoding", "").lower() == "gzip":
            body = gzip.decompress(body)
        rpc = json.loads(body)
    result = rpc["result"]
    if result.get("isError"):
        raise RuntimeError(result.get("content"))
    return status, (result.get("structuredContent") or json.loads(result["content"][0]["text"]))

def parse_jst(s):
    if not s:
        return None
    norm = re.sub(r"\.\d+(?=[+-]\d\d:\d\d|Z$)", "", s).replace("Z", "+00:00")
    return datetime.fromisoformat(norm).astimezone(JST)

def fmt_hm(s):
    dt = parse_jst(s)
    return dt.strftime("%H:%M") if dt else "-"

statuses = ["live", "upcoming", "ended", "video"]
with concurrent.futures.ThreadPoolExecutor(max_workers=len(statuses)) as ex:
    res = dict(ex.map(fetch_status, statuses))

now_jst = parse_jst(res["live"]["fetched_at"])
base_day = now_jst.date() if now_jst.hour >= 5 else (now_jst - timedelta(days=1)).date()
window_end = datetime(base_day.year, base_day.month, base_day.day, 5, 0, tzinfo=JST) + timedelta(days=1)

# 1. 現在配信中
lives = list(res["live"]["streams"])
lives.sort(key=lambda s: s["concurrent_viewers"] if s.get("concurrent_viewers") is not None else -1, reverse=True)

# 2. 本日〜翌朝05:00 JSTまでの配信予定
upcoming_today = []
for s in res["upcoming"]["streams"]:
    st = parse_jst(s.get("scheduled_start_time"))
    if st and now_jst - timedelta(minutes=30) <= st <= window_end:
        upcoming_today.append((st, s))

# 3. 直近24時間の注目アーカイブ・通常動画（再生数 Top 5）
archives = [
    s for s in (res["ended"]["streams"] + res["video"]["streams"])
    if s.get("view_count") is not None
]
archives.sort(key=lambda s: s["view_count"], reverse=True)

print(f"# にじさんじ朝刊ダイジェスト ({now_jst.strftime('%Y/%m/%d %H:%M')} JST時点)\n")

print(f"## 配信中 ({len(lives)}件)")
for s in lives:
    name = s.get("channel_name") or s["channel_id"]
    cv = f"{s['concurrent_viewers']:,}人" if s.get("concurrent_viewers") is not None else "非公開"
    print(f"- [{fmt_hm(s.get('actual_start_time'))}〜] {name} ({cv}) | {s['title']} {s['url']}")

print(f"\n## 本日〜翌05:00の配信予定 ({len(upcoming_today)}件)")
for st, s in upcoming_today:
    name = s.get("channel_name") or s["channel_id"]
    t_label = st.strftime("%H:%M") if st.date() == now_jst.date() else st.strftime("翌%H:%M")
    print(f"- [{t_label}] {name} | {s['title']} {s['url']}")

print("\n## 直近24時間の注目アーカイブ・動画 Top 5")
for s in archives[:5]:
    name = s.get("channel_name") or s["channel_id"]
    kind = "動画" if s["status"] == "video" else "配信アーカイブ"
    print(f"- [{kind} / {s['view_count']:,}回] {name} | {s['title']} {s['url']}")
EOF
```

> [!TIP]
> 夜の配信待機所は当日の昼〜夕方（12:00〜18:00 JST 頃）に新しく立つケースが多いため、朝刊では「現時点で判明している予定枠」であることを添え、必要に応じて夕方（例: `18:00 JST`）にも夜の部ダイジェストを流すと取りこぼしを防げます。

---

## ユースケース②：推しライバー専用の監視ルール（自枠・タイトル言及検知＆重複通知防止）

5〜15分間隔の定期チェックで、登録した「推しライバー」の動き（新規待機所作成、ゲリラ配信開始、予定時刻変更、動画/ショート投稿、**他ライバー枠タイトルでのコラボ言及**）を重複なく通知する手順です。

### 推し監視の重要ルール
1. **3段階マッチング（`channel_name` / `channel_id` と `title`）**:
   - **自枠・所属ユニット枠**: `channel_name`（キー省略に備え `.get()` で安全に比較）または `channel_id` の完全一致。可能なら `channel_id` も併記すると確実です。
   - **表記ゆれ・愛称・コラボ名**: `title` に対する大文字小文字無視の部分一致（※`description` は含まれないため、タイトル未記載のコラボは検知対象外です）。
   - **短名ライバーの誤爆防止**: 「叶」「える」等の1〜2文字の名前は、他枠タイトル検索時に括弧・区切り文字を伴う正規表現境界パターンを使用します。
2. **状態ファイル（`oshi_state.json`）による差分検知と重複防止**:
   - `id` ごとに前回の `status` と `scheduled_start_time` を保存し、新規枠・`upcoming→live`・予定時刻変更のみ通知します。
3. **初回実行時の大量通知防止**:
   - 初回のみ「現在 `live` または今後48時間以内の `upcoming`」だけを通知し、終了済み枠は既読化のみ行います。

### 実行スクリプト（差分監視・重複通知防止付き）

```bash
python3 - <<'EOF'
import concurrent.futures, gzip, json, os, re, time, urllib.request
from datetime import datetime, timezone, timedelta

URL = "https://mcp.niji-tuu.app/mcp"
UA = "niji-mcp/muse-oshi-monitor"
STATE_PATH = os.path.expanduser("~/.local/state/niji-mcp/oshi_state.json")
JST = timezone(timedelta(hours=9))

# ▼ ユーザーの推しライバーに合わせて編集するルール定義
OSHI_RULES = [
    {
        "label": "不破湊",
        "channels": ["不破湊", "ROF-MAO", "UC6wvdADTJ88OfIbJYIpAaDA"],
        "keywords": ["不破湊", "ふわっち"],
        "patterns": [],
    },
    {
        "label": "叶",
        "channels": ["叶", "ChroNoiR"],
        "keywords": ["かなえ", "ChroNoiR", "くろのわ"],
        "patterns": [r"(?:^|[【\[／/・\s×@#])叶(?:$|[】\]／/・\s×様さんくん])"],
    },
]

NOTIFY_ON_ENDED = False  # 配信終了(live→ended)も通知したい場合は True

def fetch_status(status):
    payload = json.dumps({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {"name": "list-streams", "arguments": {"status": status}},
    }).encode("utf-8")
    req = urllib.request.Request(
        URL, data=payload, method="POST",
        headers={
            "User-Agent": UA,
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
            "Accept-Encoding": "gzip",
        },
    )
    with urllib.request.urlopen(req, timeout=20) as res:
        body = res.read()
        if res.headers.get("Content-Encoding", "").lower() == "gzip":
            body = gzip.decompress(body)
        rpc = json.loads(body)
    result = rpc["result"]
    if result.get("isError"):
        raise RuntimeError(result.get("content"))
    return status, (result.get("structuredContent") or json.loads(result["content"][0]["text"]))

def parse_jst(s):
    if not s:
        return None
    norm = re.sub(r"\.\d+(?=[+-]\d\d:\d\d|Z$)", "", s).replace("Z", "+00:00")
    return datetime.fromisoformat(norm).astimezone(JST)

def fmt_jst(s):
    dt = parse_jst(s)
    return dt.strftime("%m/%d %H:%M") if dt else "未定"

def match_rule(s, rule):
    ch_name = s.get("channel_name") or ""
    if ch_name in rule["channels"] or s["channel_id"] in rule["channels"]:
        return "自枠/ユニット枠"
    title = s["title"]
    title_lower = title.lower()
    for kw in rule.get("keywords", []):
        if kw.lower() in title_lower:
            return f"コラボ/言及({kw})"
    for pat in rule.get("patterns", []):
        if re.search(pat, title):
            return "コラボ/言及"
    return None

statuses = ["live", "upcoming", "video", "short"] + (["ended"] if NOTIFY_ON_ENDED else [])
with concurrent.futures.ThreadPoolExecutor(max_workers=len(statuses)) as ex:
    res = dict(ex.map(fetch_status, statuses))

fetched_jst = parse_jst(res["live"]["fetched_at"])
streams = [s for st in statuses for s in res[st]["streams"]]

os.makedirs(os.path.dirname(STATE_PATH), exist_ok=True)
is_first_run = not os.path.exists(STATE_PATH)
prev_state = {}
if not is_first_run:
    with open(STATE_PATH, encoding="utf-8") as f:
        prev_state = json.load(f)

now_ts = int(time.time())
next_state = {
    vid: info for vid, info in prev_state.items()
    if now_ts - info.get("lastSeen", 0) < 172800
}

notifications = []
for s in streams:
    matched = []
    for rule in OSHI_RULES:
        reason = match_rule(s, rule)
        if reason:
            matched.append(f"{rule['label']}({reason})")
    if not matched:
        continue

    vid = s["id"]
    st = s["status"]
    sched = s.get("scheduled_start_time")
    old = prev_state.get(vid)

    next_state[vid] = {
        "status": st,
        "scheduledStartTime": sched,
        "lastSeen": now_ts,
    }

    if is_first_run:
        if st == "live":
            notifications.append(("配信中", matched, s))
        elif st == "upcoming" and sched and (parse_jst(sched) - fetched_jst) <= timedelta(hours=48):
            notifications.append(("配信予定", matched, s))
        continue

    if old is None:
        label_map = {
            "live": "ゲリラ配信開始/新規配信中",
            "upcoming": "新規待機所作成",
            "video": "新着動画公開",
            "short": "新着ショート公開",
            "ended": "配信アーカイブ追加",
        }
        if st != "ended" or NOTIFY_ON_ENDED:
            notifications.append((label_map.get(st, st), matched, s))
    elif old["status"] != st:
        if st == "live":
            notifications.append(("配信開始", matched, s))
        elif st == "ended" and NOTIFY_ON_ENDED:
            notifications.append(("配信終了", matched, s))
    elif st == "upcoming" and old.get("scheduledStartTime") != sched:
        notifications.append((f"予定時刻変更({fmt_jst(old.get('scheduledStartTime'))}→{fmt_jst(sched)})", matched, s))

with open(STATE_PATH, "w", encoding="utf-8") as f:
    json.dump(next_state, f, ensure_ascii=False, indent=2)

if not notifications:
    print("NO_NEW_EVENTS")
else:
    for ev, matched, s in notifications:
        st = s["status"]
        name = s.get("channel_name") or s["channel_id"]
        when = (
            f"{fmt_jst(s.get('actual_start_time'))}開始" if st == "live"
            else f"{fmt_jst(s.get('scheduled_start_time'))}予定" if st == "upcoming"
            else f"{fmt_jst(s.get('published_at'))}公開"
        )
        print(f"- 【{ev}】{', '.join(matched)} | {when}\n  {name}: {s['title']}\n  {s['url']}")
EOF
```

> [!IMPORTANT]
> **Muse の定期監視タスクでの通知制御**: スクリプトの出力が `NO_NEW_EVENTS` の場合は、ユーザーへ「変化ありませんでした」と送らず **通知をスキップ（サイレント終了）** するよう定期タスク指示に明記してください。

---

## ユースケース③：事前指定キーワードの配信枠検知＆開始N分前リマインド通知

事前に指定したゲーム名・ジャンル（例：「マイクラ」「歌枠」「雑談」「APEX」）を含む配信タイトルについて、**① 枠が立ったタイミング（またはゲリラ開始時）** と **② 配信開始の N分前（例：15分前）** に自動通知する手順です（対象となる `upcoming` と `live` のみ取得するため高速かつ軽量です）。

### 設計のポイント
- **表記ゆれ（エイリアス）をグループ化**: `["マイクラ", "マインクラフト", "minecraft"]` のように日本語略称・正式名称・英語表記をまとめて登録し、`title` に対して大文字小文字無視で照合します。
- **2段階フラグ管理（`keyword_state.json`）**: `notifiedCreated` と `notifiedReminder` を分けて保持し、開始直前に枠が立った場合はリマインド1回に一本化して二重通知を防ぎます。予定時刻変更時は `notifiedReminder` を自動リセットします。
- **対象を `upcoming`（7日以内）と `live` に限定**: 8〜30日先の常設フリーチャット枠等への誤反応を防ぎます。

### 実行スクリプト（枠作成検知 ＋ 開始N分前リマインド対応）

```bash
python3 - <<'EOF'
import concurrent.futures, gzip, json, os, re, time, urllib.request
from datetime import datetime, timezone, timedelta

URL = "https://mcp.niji-tuu.app/mcp"
UA = "niji-mcp/muse-keyword-monitor"
STATE_PATH = os.path.expanduser("~/.local/state/niji-mcp/keyword_state.json")
JST = timezone(timedelta(hours=9))

KEYWORD_RULES = [
    {
        "name": "マイクラ",
        "keywords": ["マイクラ", "マインクラフト", "minecraft"],
        "notify_on_created": True,
        "remind_minutes_before": 15,
    },
]

MAX_UPCOMING_DAYS = 7

def fetch_status(status):
    payload = json.dumps({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {"name": "list-streams", "arguments": {"status": status}},
    }).encode("utf-8")
    req = urllib.request.Request(
        URL, data=payload, method="POST",
        headers={
            "User-Agent": UA,
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
            "Accept-Encoding": "gzip",
        },
    )
    with urllib.request.urlopen(req, timeout=20) as res:
        body = res.read()
        if res.headers.get("Content-Encoding", "").lower() == "gzip":
            body = gzip.decompress(body)
        rpc = json.loads(body)
    result = rpc["result"]
    if result.get("isError"):
        raise RuntimeError(result.get("content"))
    return status, (result.get("structuredContent") or json.loads(result["content"][0]["text"]))

def parse_jst(s):
    if not s:
        return None
    norm = re.sub(r"\.\d+(?=[+-]\d\d:\d\d|Z$)", "", s).replace("Z", "+00:00")
    return datetime.fromisoformat(norm).astimezone(JST)

def fmt_jst(s):
    dt = parse_jst(s)
    return dt.strftime("%m/%d %H:%M") if dt else "未定"

with concurrent.futures.ThreadPoolExecutor(max_workers=2) as ex:
    res = dict(ex.map(fetch_status, ["upcoming", "live"]))

streams = res["upcoming"]["streams"] + res["live"]["streams"]
os.makedirs(os.path.dirname(STATE_PATH), exist_ok=True)
prev_state = {}
if os.path.exists(STATE_PATH):
    with open(STATE_PATH, encoding="utf-8") as f:
        prev_state = json.load(f)

now_jst = datetime.now(JST)
now_ts = int(time.time())
next_state = {
    k: info for k, info in prev_state.items()
    if now_ts - info.get("lastSeen", 0) < 172800
}

notifications = []
for s in streams:
    st = s["status"]
    sched_str = s.get("scheduled_start_time")
    sched_dt = parse_jst(sched_str)
    if st == "upcoming" and sched_dt and (sched_dt - now_jst) > timedelta(days=MAX_UPCOMING_DAYS):
        continue

    title_lower = s["title"].lower()
    for rule in KEYWORD_RULES:
        if not any(kw.lower() in title_lower for kw in rule["keywords"]):
            continue

        state_key = f"{rule['name']}::{s['id']}"
        rec = prev_state.get(state_key, {
            "notifiedCreated": False,
            "notifiedReminder": False,
            "scheduledStartTime": sched_str,
        })

        if rec.get("scheduledStartTime") != sched_str:
            rec["notifiedReminder"] = False
            rec["scheduledStartTime"] = sched_str

        remind_min = rule.get("remind_minutes_before")
        in_remind_window = False
        mins_left = None
        if remind_min is not None and st == "upcoming" and sched_dt:
            mins_left = int((sched_dt - now_jst).total_seconds() // 60)
            if -5 <= mins_left <= remind_min:
                in_remind_window = True

        if in_remind_window and not rec["notifiedReminder"]:
            timing = f"まもなく開始（あと約{max(mins_left, 0)}分）" if mins_left >= 0 else "開始予定時刻"
            notifications.append((f"{rule['name']}：{timing}", s))
            rec["notifiedReminder"] = True
            rec["notifiedCreated"] = True
        elif rule.get("notify_on_created") and not rec["notifiedCreated"]:
            ev = "新規配信枠が立ちました" if st == "upcoming" else "配信中（ゲリラ/開始済み）"
            notifications.append((f"{rule['name']}：{ev}", s))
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
    for header, s in notifications:
        name = s.get("channel_name") or s["channel_id"]
        when = (
            f"{fmt_jst(s.get('scheduled_start_time'))}開始予定"
            if s["status"] == "upcoming"
            else f"{fmt_jst(s.get('actual_start_time'))}〜配信中"
        )
        print(f"- 【{header}】{when}\n  {name}: {s['title']}\n  {s['url']}")
EOF
```

---

## ユースケース④：大型企画・箱イベント・大会の横断トラッキング

VCR（GTA / Rust 等）、にじさんじ甲子園、大型マイクラ鯖、APEX 大会、ライブ同時視聴などの期間中に参加枠を一括で把握する手順です。

1. **必要な `status` を並列取得し、複数キーワードの OR 検索でタイトル表記ゆれを吸収**:
   - `live`・`upcoming`・（必要に応じて `video` / `short`）を並列で `list-streams` 呼び出しします。
   - 企画名と公式ハッシュタグ候補（例: `VCR STORY`, `#VCRSTORY`, `GTA`）を小文字化して `title` に対して OR 検索します（概要欄のみにタグがある枠は拾えない点に留意）。
2. **「今見るべき枠」と「予定・切り抜き」を分けて提示**:
   - **`live`**: `concurrent_viewers` 降順で並べ、同時稼働中の視点数と盛り上がっている枠を提示する。
   - **`upcoming`**: サーバー側で `scheduled_start_time` 昇順になっているためそのまま直近枠を並べ、次にどのライバーが合流・開始するかを提示する。
   - **`video` / `short`**: 直近24時間の公式切り抜き・ダイジェストを別枠でまとめる。

---

## Muse への登録用プロンプト・ルール設定テンプレート

Muse の常駐設定ファイル（`AGENTS.md` 等）やスケジュールタスクにそのまま貼り付けて使える設定文の例です。

### ① `AGENTS.md`（常駐メモリへの推し設定＆ガイド紐付け例）

```markdown
## にじさんじ配信チェック設定（非公式 にじMCP）
- にじさんじの配信・動画情報を調べる際は `niji-mcp` ガイド（`https://raw.githubusercontent.com/aopontann/niji-tuu/main/mcp/GUIDE.md`、詳細・監視手順は同階層 `docs/` 配下）を参照し、MCP サーバー `https://mcp.niji-tuu.app/mcp` の `list-streams` ツール（`status` 必須・複数種別は並列呼び出し、`User-Agent: niji-mcp/...` 必須）からデータを取得すること。
- 継続セッション中も過去の会話履歴の記憶だけで判断せず、1日1回（または私から更新・再読込を指示した時）に上記 `GUIDE.md` の Raw URL へ直接アクセスして先頭の `version` を確認し、記憶しているバージョンより上がっていた場合は古い記憶を破棄して `GUIDE.md` および利用中の `docs/*.md` をすべて読み直すこと（ローカルにキャッシュしている場合は上書き保存すること）。
- 返却時刻はすべて JST（`+09:00`）であり、`fetched_at` を基準時刻として明記すること。配信予定（`upcoming`）は断りがない限り今後24時間以内の枠に絞ること。
- 私の推しライバーは以下の通り。スケジュール確認時は全体の注目枠に加えて、推しライバーの自枠・ユニット枠・他枠タイトル言及を最優先でピックアップすること：
  - 不破湊（ユニット: ROF-MAO / 愛称: ふわっち）
  - 叶（ユニット: ChroNoiR / コラボ名: くろのわ 等）
```

### ② Muse 定期タスク指示文の例（毎朝のスケジュール通知）

```markdown
毎朝 07:30 に `niji-mcp` の `docs/muse-workflows.md` にある「ユースケース①（モーニングブリーフィング）」の手順を実行してください。
1. `list-streams`（`live`, `upcoming`, `ended`, `video`）から現在配信中の枠、本日〜翌朝05:00 JSTまでの配信予定、直近24時間の注目アーカイブTop 5を取得する。
2. 私の推しライバーに関連する枠（自枠・タイトル言及）がある場合は冒頭でハイライトする。
3. タイムテーブル形式で簡潔にまとめて通知する。
```

### ③ Muse 定期タスク指示文の例（推しライバーの差分監視）

```markdown
10分おきに `niji-mcp` の `docs/muse-workflows.md` にある「ユースケース②（推しライバー専用監視）」スクリプトを実行してください。
- 出力が `NO_NEW_EVENTS` の場合は何も通知せず静かに終了してください。
- 新規待機所、配信開始（ゲリラ含む）、開始予定時刻の変更、新着動画・ショート、他枠コラボ（タイトル言及）が検知された場合のみ、イベント種別・開始時刻(JST)・タイトル・YouTubeリンクを即座に通知してください。
```

### ④ Muse 定期タスク指示文の例（キーワード配信監視・開始前リマインド）

```markdown
5分おきに `niji-mcp` の `docs/muse-workflows.md` にある「ユースケース③（事前指定キーワードの配信枠検知＆開始N分前リマインド通知）」を実行してください。
- 監視キーワードは「マイクラ」（表記ゆれとして `マイクラ`, `マインクラフト`, `minecraft` を含む）とし、新しく配信枠が立った時と、配信開始15分前の両方で通知してください。
- 出力が `NO_NEW_EVENTS` の場合は何も通知せず静かに終了してください。
```
