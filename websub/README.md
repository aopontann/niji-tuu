# websub

YouTube の WebSub（PubSubHubbub）通知を受信し、配信中・配信予定・直近24時間の配信終了アーカイブ・動画・ショートを単一の JSON スナップショット にまとめて管理する独立 Go モジュールです。

## 特徴

- `channels.csv` に記載したチャンネルを購読し、WebSub 通知をリアルタイム受信
- YouTube Data API v3 で動画詳細を取得し、`live` / `upcoming` / `ended` / `video` / `short` に分類
- 保持期間ルール（配信中は常時、配信予定は `-24h` 〜 `+30d`、配信終了・動画・ショートは直近24時間）を自動適用
- 本番では WebSub 受信・定期更新・初期取り込みを Cloud Tasks に enqueue し、ワーカー側で JSON 更新を直列実行
- GCS の `GenerationMatch` 楽観ロック＋リトライで同時書き込み競合を防止、ローカル開発では一時ファイル経由の原子リネームで安全に更新
- 15分ごとの `/refresh` 呼び出しで配信ステータス遷移（`upcoming` → `live` → `ended`）や非公開・削除を反映

## 公開データと更新

ワーカーは YouTube API の取得成功後、登録チャンネルの公開動画を JSON の保持期間にかかわらず `streams` に保存します。日時は UTC です。照会した ID のうち公開動画として返らなかったものは削除します。DB 更新に失敗したタスクは JSON を更新せず失敗します。

正規 URL は <https://storage.googleapis.com/niji-tuu-streams/v1/videos.json>。`description` は先頭最大500文字で、`tags` は公開しません。全キー、保持条件、通知予約例は [AI 活用ガイド](AI_GUIDE.md) を参照してください。

- 初回は管理者が `POST /backfill` で全登録チャンネルの uploads 先頭1ページ（各最大50件）を探索します。再探索時は既掲載 ID も照会します。チャンネル変更や通知漏れへの対応時に手動で実行してください。
- `POST /refresh` は掲載 ID のみを照会します。WebSub は削除を含む通知対象 ID を再照会します。いずれも未初期化ならタスクが失敗し、Cloud Tasks が再試行します。RSS からの移行や復元は行いません。
- 取得 ID を重複排除して50件ずつ照会し、公開中の登録動画を保持条件で絞り込みます。uploads の探索で HTTP 404 かつ YouTube のエラー理由が `playlistNotFound` の場合だけ、チャンネル登録を維持して探索結果を0件とします。その他の 404、破損応答、タイムアウト、クォータ超過、途中バッチ失敗では全体の更新を中止し、前版を維持して再試行します。初回に探索 ID があるのに登録先の公開メタデータが全件欠ける場合も停止します。正常な空の一覧や全件期限外は `videos: []` として保存します。
- GCS の最新メタデータから固定した世代を読み、全体検証後に世代条件付きで保存します。初回は未作成が条件です。競合時は対象選定と API 照会からやり直します（最大8試行）。旧 v1 のタグと長い説明は次の更新時に自動移行します。移行後は変更のない通知で書き込みを省略し、refresh と backfill は成功ごとに生成日時を進めます。
- **復旧時の注意**　旧版は `tags` を必須とするため、移行後は旧版へ単純にロールバックできません。新形式を読める版で復旧してください。旧形式へ戻すには、保存データの再変換または YouTube からの再取得が必要です。
- Cloud Run は `application/json; charset=utf-8`、`public, max-age=60`、世代に `excerpt-` を付けた ETag を返します。`If-None-Match` 一致時は 304、未作成・読み取り失敗時は 503 と `no-store` を返します。ローカルの ETag は保存データのハッシュに同じ接頭辞を付けます。
- 本番の 202 はキューへの受付です。ワーカーログの `feed task completed` を種別ごとに監視し、refresh の成功が30分途絶えたら警告してください。切替前に全件探索時間を測り、Cloud Run・HTTP サーバー・Cloud Tasks のタイムアウトを確認してください。

## チャンネル設定 (`channels.csv`)

UTF-8 CSV 形式で購読対象チャンネルを記載します。

```csv
channel_id,name
UCxxxxxxxxxxxxxxxxxxxxxx,チャンネル名
```

## 環境変数

| 変数名 | 必須 | デフォルト | 説明 |
| --- | --- | --- | --- |
| `PORT` | - | `8080` | 待ち受けポート |
| `CHANNELS_CSV_PATH` | - | 空（バイナリ埋め込みの `channels.csv` を使用） | 外部 CSV で上書きしたい場合のパス |
| `YOUTUBE_API_KEY` | 必須 | - | YouTube Data API v3 の API キー |
| `DSN` | 必須 | - | `streams` 作成済みの MySQL / TiDB 接続文字列 |
| `DB_HOST` | 必須 | - | TLS 証明書の検証に使うホスト名（ポートなし） |
| `ADMIN_TOKEN` | 必須 | - | 管理エンドポイント (`/refresh`, `/subscribe`, `/backfill`) 用の認証トークン |
| `STORAGE_MODE` | - | `GCS_BUCKET` 指定時は `gcs`、未指定時は `file` | 保存先モード (`gcs` または `file`) |
| `GCS_BUCKET` | `gcs` 時必須 | - | JSON ファイルを保存する GCS バケット名 |
| `GCS_JSON_OBJECT` | `gcs` 時必須 | - | `v1/videos.json` 完全一致。Cloud Run では GCS モード必須 |
| `VIDEOS_FILE_PATH` | - | `videos.json` | ローカルの出力先 |
| `WEBSUB_CALLBACK_URL` | `/subscribe` 時必須 | - | WebSub ハブからコールバックを受ける公開 URL (例: `https://<service>/websub`) |
| `WEBSUB_SECRET` | 推奨 | - | `X-Hub-Signature` (HMAC-SHA1/SHA256) の検証シークレット |
| `WEBSUB_HUB_URL` | - | `https://pubsubhubbub.appspot.com/subscribe` | WebSub ハブの URL |
| `WEBSUB_LEASE_SECONDS` | - | `864000` | WebSub 購読のリース秒数（デフォルト10日） |
| `TASKS_MODE` | - | `inline` | JSON 更新タスクの実行方式 (`cloud_tasks` または `inline`)。`inline` はローカル開発向け |
| `TASKS_PROJECT_ID` | `cloud_tasks` 時必須 | - | Cloud Tasks queue の GCP プロジェクト ID |
| `TASKS_LOCATION` | `cloud_tasks` 時必須 | - | Cloud Tasks queue のリージョン |
| `TASKS_QUEUE` | `cloud_tasks` 時必須 | - | Cloud Tasks queue 名 |
| `TASKS_WORKER_URL` | `cloud_tasks` 時必須 | - | `/tasks/update` の完全 URL |
| `TASKS_OIDC_AUDIENCE` | `cloud_tasks` 時必須 | - | Cloud Tasks OIDC token の audience（通常は Cloud Run サービスのベース URL） |
| `TASKS_SERVICE_ACCOUNT` | `cloud_tasks` 時必須 | - | `/tasks/update` を呼び出す Cloud Tasks 用サービスアカウントのメールアドレス |

## エンドポイント

| メソッド & パス | 認証 | 説明 |
| --- | --- | --- |
| `GET /healthz` | なし | ヘルスチェック (`200 ok`) |
| `GET /v1/videos.json` / `HEAD /v1/videos.json` | なし | 最新の動画一覧。条件付き取得対応 |
| `GET /websub` | なし | WebSub 購読検証チャレンジ応答 (`channels.csv` に存在するチャンネルのみ許可) |
| `POST /websub` | `X-Hub-Signature` (`WEBSUB_SECRET` 設定時) | YouTube WebSub Atom 通知を受信し、JSON 更新タスクを enqueue (`202 Accepted`) |
| `POST /refresh` | `Authorization: Bearer <ADMIN_TOKEN>` または `X-Admin-Token` | 管理中の全動画ステータス再取得タスクを enqueue (`202 Accepted`) |
| `POST /subscribe` | 同上 | `channels.csv` の全チャンネルを WebSub ハブに購読申請。`?backfill=true` なら初期取り込みタスクも enqueue |
| `POST /backfill` | 同上 | 各チャンネルの最新動画取得タスクを enqueue (`202 Accepted`) |
| `POST /tasks/update` | Cloud Tasks OIDC token | enqueue された JSON 更新タスクを実行する内部ワーカー |

## ローカル開発

```bash
cd websub
export YOUTUBE_API_KEY="your-api-key"
export DSN="user:password@tcp(db.example.com:4000)/database"
export DB_HOST="db.example.com"
export ADMIN_TOKEN="dev-token"
export STORAGE_MODE="file"
export VIDEOS_FILE_PATH="./videos.json"
go run .
```

デフォルトの `TASKS_MODE=inline` では、ローカル開発用に enqueue せず同じプロセス内で処理します。

別ターミナルから動作確認:

```bash
curl -i http://localhost:8080/healthz
curl -X POST -H "Authorization: Bearer dev-token" http://localhost:8080/backfill
curl -i http://localhost:8080/v1/videos.json
curl -X POST -H "Authorization: Bearer dev-token" http://localhost:8080/refresh
```

テスト実行:

```bash
cd websub
go test -race -v ./...
```

## 本番デプロイ（Terraform + GitHub Actions）

本番環境の GCP リソース（Artifact Registry、GCS バケット、Secret Manager、Cloud Run、Cloud Tasks、Cloud Scheduler）は [`terraform/`](../terraform/README.md) でコード管理します。インフラ変更は先に `main` にマージし、自動 `plan` の確認と手動 `apply` が完了してからアプリ変更をマージします。

1. **初回ブートストラップとインフラ構築**: [`terraform/README.md`](../terraform/README.md) の手順に従い、WIF 設定・GitHub Variables/Secrets 登録・**Terraform** ワークフロー（`plan` → `apply`）・Secret Manager への実値登録を行います。
2. **アプリのビルド・デプロイ**: `websub/channels.csv` や本体コードの変更を `main` に push すると、GitHub Actions の **Deploy WebSub**（[`.github/workflows/deploy-websub.yml`](../.github/workflows/deploy-websub.yml)）が自動実行されます。`ko` でイメージがビルド・Artifact Registry へ push され、Cloud Run のコンテナイメージのみが更新されます。
3. **初回購読・チャンネル追加時**: 初回デプロイ直後（または即座に新規チャンネルを購読反映したい場合）は手動で1回実行します。

```bash
curl -fsS -X POST \
  -H "Authorization: Bearer <ADMIN_TOKEN>" \
  "https://<cloud-run-url>/subscribe?backfill=true"
```

## ローカルから手動で ko ビルドする場合（リファレンス）

`websub/channels.csv` は `//go:embed` でバイナリに埋め込まれ、`.ko.yaml` で `linux/amd64`・`gcr.io/distroless/static-debian12:nonroot` ベースのイメージをビルドします。

```bash
gcloud auth configure-docker asia-northeast1-docker.pkg.dev

cd websub
export KO_DOCKER_REPO="asia-northeast1-docker.pkg.dev/<PROJECT_ID>/<REPOSITORY>/niji-tuu-websub"
IMAGE="$(ko build --bare .)"
echo "${IMAGE}"

gcloud run services update niji-tuu-websub \
  --project "<PROJECT_ID>" \
  --region asia-northeast1 \
  --image "${IMAGE}"
```
