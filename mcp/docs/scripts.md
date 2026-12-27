# 非公式 にじMCP 実践スクリプト・クエリ集（HTTP JSON-RPC 直接呼び出し）

[GUIDE.md](../GUIDE.md) の補助ドキュメントです。シェル実行が可能な AI エージェント環境（Muse、Claude Code、Antigravity 等）で、`jq` 未インストール環境でも動作する **`python3`（標準ライブラリのみ）** または `curl` + `jq` を使って `/mcp` に直接 JSON-RPC `tools/call` を送信・絞り込みするためのレシピ集です。

> [!NOTE]
> `非公式 にじMCP` は `Stateless: true` / `JSONResponse: true` で動作するため、事前の `initialize` なしで `tools/call` を単発 POST できます。ただし **`User-Agent: niji-mcp/...`** と **`Accept: application/json, text/event-stream`** の両ヘッダーが必須です。

---

## ステップ1: 必要な `status` の取得（5分ローカルキャッシュ対応）

複数 `status` を並列取得して `/tmp/niji_mcp_cache.json` にまとめて保存します。サーバー側キャッシュ（5分間）に合わせ、300秒以内はローカルキャッシュを再利用します。

```bash
python3 - <<'EOF'
import concurrent.futures, gzip, json, os, time, urllib.request

URL = "https://mcp.niji-tuu.app/mcp"
CACHE = "/tmp/niji_mcp_cache.json"
UA = "niji-mcp/guide-0.1.0"
STATUSES = ["live", "upcoming", "ended", "video", "short"]

def fetch_status(status):
    payload = json.dumps({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {"name": "list-streams", "arguments": {"status": status}},
    }).encode("utf-8")
    req = urllib.request.Request(
        URL,
        data=payload,
        method="POST",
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
    if "error" in rpc:
        raise RuntimeError(f"MCP RPC error ({status}): {rpc['error']}")
    result = rpc.get("result") or {}
    if result.get("isError"):
        raise RuntimeError(f"MCP tool error ({status}): {result.get('content')}")
    return status, (result.get("structuredContent") or json.loads(result["content"][0]["text"]))

if not os.path.exists(CACHE) or (time.time() - os.path.getmtime(CACHE)) > 300:
    with concurrent.futures.ThreadPoolExecutor(max_workers=len(STATUSES)) as ex:
        results = dict(ex.map(fetch_status, STATUSES))
    data = {
        "fetched_at": results["live"]["fetched_at"],
        "by_status": {st: results[st]["streams"] for st in STATUSES},
    }
    with open(CACHE, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False)

print("Ready:", CACHE)
EOF
```

---

## レシピA: 現在配信中の枠一覧（同接数順・JST表示）

```bash
python3 - <<'EOF'
import json, re
from datetime import datetime, timezone, timedelta

JST = timezone(timedelta(hours=9))

def parse_jst(s):
    if not s:
        return None
    # Python 3.9/3.10 でもナノ秒付き RFC 3339 を安全に解析
    norm = re.sub(r"\.\d+(?=[+-]\d\d:\d\d|Z$)", "", s).replace("Z", "+00:00")
    return datetime.fromisoformat(norm).astimezone(JST)

def fmt_jst(s, fmt="%m/%d %H:%M"):
    dt = parse_jst(s)
    return dt.strftime(fmt) if dt else "-"

with open("/tmp/niji_mcp_cache.json", encoding="utf-8") as f:
    data = json.load(f)

lives = list(data["by_status"]["live"])
lives.sort(key=lambda s: s["concurrent_viewers"] if s.get("concurrent_viewers") is not None else -1, reverse=True)

print(f"取得時刻: {fmt_jst(data['fetched_at'], '%Y-%m-%d %H:%M')} JST / 配信中: {len(lives)}件\n")
for s in lives:
    name = s.get("channel_name") or s["channel_id"]
    cv = f"{s['concurrent_viewers']:,}人" if s.get("concurrent_viewers") is not None else "非公開"
    print(f"- [{fmt_jst(s.get('actual_start_time'))}〜] {name} (同接: {cv})")
    print(f"  {s['title']}")
    print(f"  {s['url']}")
EOF
```

---

## レシピB: 今後24時間以内の配信予定一覧（開始予定時刻の昇順）

```bash
python3 - <<'EOF'
import json, re
from datetime import datetime, timezone, timedelta

JST = timezone(timedelta(hours=9))

def parse_jst(s):
    if not s:
        return None
    norm = re.sub(r"\.\d+(?=[+-]\d\d:\d\d|Z$)", "", s).replace("Z", "+00:00")
    return datetime.fromisoformat(norm).astimezone(JST)

with open("/tmp/niji_mcp_cache.json", encoding="utf-8") as f:
    data = json.load(f)

fetched_jst = parse_jst(data["fetched_at"])
limit_jst = fetched_jst + timedelta(hours=24)

upcoming = []
for s in data["by_status"]["upcoming"]:
    st = parse_jst(s.get("scheduled_start_time"))
    if st and fetched_jst - timedelta(minutes=30) <= st <= limit_jst:
        upcoming.append((st, s))

upcoming.sort(key=lambda x: x[0])
print(f"今後24時間以内の配信予定: {len(upcoming)}件（{fetched_jst.strftime('%Y-%m-%d %H:%M')} JST時点）\n")
for st, s in upcoming:
    name = s.get("channel_name") or s["channel_id"]
    label = st.strftime("%m/%d %H:%M")
    suffix = "（開始予定超過）" if st < fetched_jst else ""
    print(f"- [{label}予定{suffix}] {name} | {s['title']} ({s['url']})")
EOF
```

---

## レシピC: ライバー名・ゲーム名・企画名の横断検索（全 `status`・`channel_name` + `title`）

```bash
python3 - "マイクラ" <<'EOF'
import json, re, sys
from datetime import datetime, timezone, timedelta

keyword = sys.argv[1].lower()
JST = timezone(timedelta(hours=9))

def fmt_jst(s):
    if not s:
        return "-"
    norm = re.sub(r"\.\d+(?=[+-]\d\d:\d\d|Z$)", "", s).replace("Z", "+00:00")
    return datetime.fromisoformat(norm).astimezone(JST).strftime("%m/%d %H:%M")

def fmt_dur(sec):
    if sec is None:
        return ""
    h, rem = divmod(sec, 3600)
    m, s = divmod(rem, 60)
    return f"{h}:{m:02d}:{s:02d}" if h else f"{m}:{s:02d}"

with open("/tmp/niji_mcp_cache.json", encoding="utf-8") as f:
    data = json.load(f)

all_streams = [
    s
    for st in ("live", "upcoming", "ended", "video", "short")
    for s in data["by_status"].get(st, [])
]

hits = [
    s for s in all_streams
    if keyword in (s.get("channel_name") or "").lower()
    or keyword in s["title"].lower()
]

print(f"「{sys.argv[1]}」の検索結果: {len(hits)}件\n")
for s in hits:
    st = s["status"]
    name = s.get("channel_name") or s["channel_id"]
    cv = f"{s['concurrent_viewers']:,}人" if s.get("concurrent_viewers") is not None else "非公開"
    vc = f"{s['view_count']:,}回" if s.get("view_count") is not None else "非公開"
    dur = fmt_dur(s.get("duration_seconds"))
    if st == "live":
        when = f"配信中 ({fmt_jst(s.get('actual_start_time'))}〜 / 同接:{cv})"
    elif st == "upcoming":
        when = f"配信予定 ({fmt_jst(s.get('scheduled_start_time'))}〜)"
    elif st == "ended":
        when = f"配信終了 ({fmt_jst(s.get('actual_start_time'))}〜{fmt_jst(s.get('actual_end_time'))} / {dur} / {vc})"
    else:
        label = "ショート" if st == "short" else "動画"
        when = f"{label} ({fmt_jst(s.get('published_at'))}公開 / {dur} / {vc})"

    print(f"- [{when}] {name} | {s['title']}\n  {s['url']}")
EOF
```

---

## 参考: `curl` + `jq` が利用可能な環境向けの軽量ワンライナー（配信中一覧）

```bash
curl --compressed -fsS -X POST https://mcp.niji-tuu.app/mcp \
  -H 'User-Agent: niji-mcp/curl-0.1.0' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list-streams","arguments":{"status":"live"}}}' \
| jq -r '
  (.result.structuredContent // (.result.content[0].text | fromjson)) as $d
  | "取得: \($d.fetched_at[0:16] | gsub("T"; " ")) JST / 配信中: \($d.count)件",
    ($d.streams
      | sort_by(-(.concurrent_viewers // -1))[]
      | "- [\(.actual_start_time[5:16] // "-")〜] \(.channel_name // .channel_id) (同接:\(.concurrent_viewers // "非公開")) \(.title) \(.url)")
'
```
