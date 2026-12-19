# websub

YouTube の WebSub（PubSubHubbub）通知を受信し、配信中・配信予定・直近24時間の配信終了アーカイブ・動画・ショートを単一の RSS 2.0 XML にまとめて管理する独立 Go モジュールです。

## 特徴

- `channels.csv` に記載したチャンネルを購読し、WebSub 通知をリアルタイム受信
- YouTube Data API v3 で動画詳細を取得し、`live` / `upcoming` / `ended` / `video` / `short` に分類
- 保持期間ルール（配信中は常時、配信予定は `-24h` 〜 `+30d`、配信終了・動画・ショートは直近24時間）を自動適用
- 本番では WebSub 受信・定期更新・初期取り込みを Cloud Tasks に enqueue し、ワーカー側で RSS 更新を直列実行
- GCS の `GenerationMatch` 楽観ロック＋リトライで同時書き込み競合を防止、ローカル開発では一時ファイル経由の原子リネームで安全に更新
- 15分ごとの `/refresh` 呼び出しで配信ステータス遷移（`upcoming` → `live` → `ended`）や非公開・削除を反映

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
| `ADMIN_TOKEN` | 必須 | - | 管理エンドポイント (`/refresh`, `/subscribe`, `/backfill`) 用の認証トークン |
| `STORAGE_MODE` | - | `GCS_BUCKET` 指定時は `gcs`、未指定時は `file` | 保存先モード (`gcs` または `file`) |
| `GCS_BUCKET` | `gcs` 時必須 | - | RSS ファイルを保存する GCS バケット名 |
| `GCS_OBJECT` | - | `rss.xml` | GCS 上のオブジェクト名 |
| `GCS_CACHE_CONTROL` | - | `public, max-age=60` | GCS オブジェクトの `Cache-Control` ヘッダー |
| `RSS_FILE_PATH` | - | `rss.xml` | `file` モード時の出力先ファイルパス |
| `WEBSUB_CALLBACK_URL` | `/subscribe` 時必須 | - | WebSub ハブからコールバックを受ける公開 URL (例: `https://<service>/websub`) |
| `WEBSUB_SECRET` | 推奨 | - | `X-Hub-Signature` (HMAC-SHA1/SHA256) の検証シークレット |
| `WEBSUB_HUB_URL` | - | `https://pubsubhubbub.appspot.com/subscribe` | WebSub ハブの URL |
| `WEBSUB_LEASE_SECONDS` | - | `864000` | WebSub 購読のリース秒数（デフォルト10日） |
| `TASKS_MODE` | - | `inline` | RSS 更新タスクの実行方式 (`cloud_tasks` または `inline`)。`inline` はローカル開発向け |
| `TASKS_PROJECT_ID` | `cloud_tasks` 時必須 | - | Cloud Tasks queue の GCP プロジェクト ID |
| `TASKS_LOCATION` | `cloud_tasks` 時必須 | - | Cloud Tasks queue のリージョン |
| `TASKS_QUEUE` | `cloud_tasks` 時必須 | - | Cloud Tasks queue 名 |
| `TASKS_WORKER_URL` | `cloud_tasks` 時必須 | - | `/tasks/update` の完全 URL |
| `TASKS_OIDC_AUDIENCE` | `cloud_tasks` 時必須 | - | Cloud Tasks OIDC token の audience（通常は Cloud Run サービスのベース URL） |
| `TASKS_SERVICE_ACCOUNT` | `cloud_tasks` 時必須 | - | `/tasks/update` を呼び出す Cloud Tasks 用サービスアカウントのメールアドレス |
| `FEED_TITLE` | - | `YouTube WebSub Feed` | RSS `<title>` |
| `FEED_LINK` | - | `https://www.youtube.com/` | RSS `<link>` |
| `FEED_DESCRIPTION` | - | `YouTube live streams, videos, and shorts managed via WebSub` | RSS `<description>` |

## エンドポイント

| メソッド & パス | 認証 | 説明 |
| --- | --- | --- |
| `GET /healthz` | なし | ヘルスチェック (`200 ok`) |
| `GET /rss.xml` | なし | 現在の RSS 2.0 XML を返却 (`application/rss+xml; charset=utf-8`) |
| `GET /websub` | なし | WebSub 購読検証チャレンジ応答 (`channels.csv` に存在するチャンネルのみ許可) |
| `POST /websub` | `X-Hub-Signature` (`WEBSUB_SECRET` 設定時) | YouTube WebSub Atom 通知を受信し、RSS 更新タスクを enqueue (`202 Accepted`) |
| `POST /refresh` | `Authorization: Bearer <ADMIN_TOKEN>` または `X-Admin-Token` | 管理中の全動画ステータス再取得タスクを enqueue (`202 Accepted`) |
| `POST /subscribe` | 同上 | `channels.csv` の全チャンネルを WebSub ハブに購読申請。`?backfill=true` なら初期取り込みタスクも enqueue |
| `POST /backfill` | 同上 | 各チャンネルの最新動画取得タスクを enqueue (`202 Accepted`) |
| `POST /tasks/update` | Cloud Tasks OIDC token | enqueue された RSS 更新タスクを実行する内部ワーカー |

## ローカル開発

```bash
cd websub
export YOUTUBE_API_KEY="your-api-key"
export ADMIN_TOKEN="dev-token"
export STORAGE_MODE="file"
export RSS_FILE_PATH="./rss.xml"
go run .
```

デフォルトの `TASKS_MODE=inline` では、ローカル開発用に enqueue せず同じプロセス内で処理します。

別ターミナルから動作確認:

```bash
curl -i http://localhost:8080/healthz
curl -i http://localhost:8080/rss.xml
curl -X POST -H "Authorization: Bearer dev-token" http://localhost:8080/backfill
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
