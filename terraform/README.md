# Terraform インフラ管理 (`niji-tuu`)

Google Cloud 上の共有基盤（API 有効化・Artifact Registry）と新着動画配信・`websub` モジュールを単一の GCS ステートで管理する Terraform 構成です。公開リポジトリにプロジェクト ID やバケット名をハードコードせず、GitHub Actions の Variables / Secrets から注入します。

## 1. ディレクトリ構成と責務分離

```text
terraform/
├── backend.tf              # GCS バックエンド定義（バケット名は init 時に注入）
├── main.tf                 # API 有効化、共有 Artifact Registry、各モジュールの呼び出し
├── new_video.tf            # 新着動画の Pub/Sub トピック、配信先、IAM（任意）
├── outputs.tf              # ルート出力（Cloud Run URL、動画 JSON 公開 URL、Secret ID 等）
├── providers.tf            # Google Cloud プロバイダ設定
├── variables.tf            # 入力変数とバリデーション
├── versions.tf             # Terraform >= 1.6.0 / hashicorp/google ~> 6.0
└── modules/
    └── websub/
        ├── main.tf         # GCS バケット、専用 SA、Secret Manager、Cloud Run v2、Cloud Tasks、Cloud Scheduler
        ├── outputs.tf
        ├── variables.tf
        └── versions.tf
```

- **Terraform (`.github/workflows/terraform.yml`)**: GCP リソース・IAM・Secret Manager の箱・Cloud Run 環境変数・Cloud Tasks queue・Cloud Scheduler を管理します。初回作成時は公式サンプルイメージ (`us-docker.pkg.dev/cloudrun/container/hello`) とダミーの初期 Secret バージョンを投入し、`lifecycle.ignore_changes` でコンテナイメージと Secret 値の変更を無視します。
- **アプリデプロイ (`.github/workflows/deploy-websub.yml`)**: `ko build` で Go バイナリ（`websub/channels.csv` 埋め込み）をコンテナ化して Artifact Registry へ push し、`gcloud run services update --image` で Cloud Run のイメージのみを更新します。

## 2. 初回のみの GCP ブートストラップ手順

ローカル端末の `gcloud` CLI で1回だけ実行します。以下の環境変数を自身の値に置き換えてください。

```bash
export PROJECT_ID="<YOUR_GCP_PROJECT_ID>"
export REGION="asia-northeast1"
export TFSTATE_BUCKET="<YOUR_UNIQUE_TFSTATE_BUCKET>"
export GITHUB_REPO="aopontann/niji-tuu"
export CI_SA_NAME="github-actions-deployer"
export WIF_POOL_ID="github-actions-pool"
export WIF_PROVIDER_ID="github-actions-provider"

gcloud config set project "${PROJECT_ID}"
```

### 2.1 ブートストラップ用 API の有効化

```bash
gcloud services enable \
  iam.googleapis.com \
  iamcredentials.googleapis.com \
  sts.googleapis.com \
  cloudresourcemanager.googleapis.com \
  serviceusage.googleapis.com \
  storage.googleapis.com
```

### 2.2 `tfstate` 用 GCS バケットの作成（非公開・バージョニング有効）

```bash
gcloud storage buckets create "gs://${TFSTATE_BUCKET}" \
  --project="${PROJECT_ID}" \
  --location="${REGION}" \
  --public-access-prevention \
  --uniform-bucket-level-access

gcloud storage buckets update "gs://${TFSTATE_BUCKET}" --versioning
```

### 2.3 CI 用サービスアカウントの作成と IAM ロール付与

```bash
gcloud iam service-accounts create "${CI_SA_NAME}" \
  --display-name="GitHub Actions Deployer"

CI_SA_EMAIL="${CI_SA_NAME}@${PROJECT_ID}.iam.gserviceaccount.com"

for ROLE in \
  roles/browser \
  roles/serviceusage.serviceUsageAdmin \
  roles/artifactregistry.admin \
  roles/storage.admin \
  roles/iam.serviceAccountAdmin \
  roles/iam.serviceAccountUser \
  roles/secretmanager.admin \
  roles/run.admin \
  roles/cloudtasks.queueAdmin \
  roles/cloudscheduler.admin; do
  gcloud projects add-iam-policy-binding "${PROJECT_ID}" \
    --member="serviceAccount:${CI_SA_EMAIL}" \
    --role="${ROLE}" \
    --condition=None
done
```

### 2.4 Workload Identity Pool / GitHub OIDC Provider の作成

```bash
gcloud iam workload-identity-pools create "${WIF_POOL_ID}" \
  --location="global" \
  --display-name="GitHub Actions Pool"

gcloud iam workload-identity-pools providers create-oidc "${WIF_PROVIDER_ID}" \
  --location="global" \
  --workload-identity-pool="${WIF_POOL_ID}" \
  --display-name="GitHub Actions OIDC Provider" \
  --issuer-uri="https://token.actions.githubusercontent.com" \
  --attribute-mapping="google.subject=assertion.sub,attribute.repository=assertion.repository,attribute.actor=assertion.actor" \
  --attribute-condition="assertion.repository == '${GITHUB_REPO}'"

PROJECT_NUMBER="$(gcloud projects describe "${PROJECT_ID}" --format='value(projectNumber)')"

gcloud iam service-accounts add-iam-policy-binding "${CI_SA_EMAIL}" \
  --role="roles/iam.workloadIdentityUser" \
  --member="principalSet://iam.googleapis.com/projects/${PROJECT_NUMBER}/locations/global/workloadIdentityPools/${WIF_POOL_ID}/attribute.repository/${GITHUB_REPO}"

# GitHub Variables の WIF_PROVIDER に設定する完全リソース名を表示
gcloud iam workload-identity-pools providers describe "${WIF_PROVIDER_ID}" \
  --location="global" \
  --workload-identity-pool="${WIF_POOL_ID}" \
  --format="value(name)"
```

## 3. GitHub Variables / Secrets の設定

GitHub リポジトリの **Settings > Secrets and variables > Actions** に以下を登録します。

### Variables

| 名前 | 必須 | デフォルト | 設定例・説明 |
| --- | --- | --- | --- |
| `GCP_PROJECT_ID` | 必須 | - | GCP プロジェクト ID |
| `TFSTATE_BUCKET` | 必須 | - | 2.2 で作成した `tfstate` 用 GCS バケット名 |
| `WIF_PROVIDER` | 必須 | - | `projects/<PROJECT_NUMBER>/locations/global/workloadIdentityPools/github-actions-pool/providers/github-actions-provider` |
| `WIF_SERVICE_ACCOUNT` | 必須 | - | `github-actions-deployer@<PROJECT_ID>.iam.gserviceaccount.com` |
| `RSS_BUCKET_NAME` | 必須 | - | 動画一覧 `v1/videos.json` を公開配信するグローバル一意な GCS バケット名 |
| `GCP_REGION` | 任意 | `asia-northeast1` | デプロイ先リージョン |
| `ARTIFACT_REGISTRY_REPO` | 任意 | `niji-tuu` | Artifact Registry リポジトリ ID |
| `WEBSUB_SERVICE_NAME` | 任意 | `niji-tuu-websub` | Cloud Run サービス名および実行用 SA ID（6〜30文字） |

### Secrets

| 名前 | 必須 | 説明 |
| --- | --- | --- |
| `ADMIN_TOKEN` | 必須 | Cloud Scheduler から `/refresh`・`/subscribe` へ送信する Bearer トークン（ランダムな長い文字列を生成して設定） |

## 4. 初回デプロイ手順

既存環境に Cloud Tasks を追加する場合は、`apply` 前に CI 用サービスアカウントへ `roles/cloudtasks.queueAdmin` を1回付与してください。このロールは task の作成・実行・削除権限を含みません。ただし queue 管理権限には purge も含まれます。厳密な最小権限にする場合は、`cloudtasks.queues.create`、`delete`、`get`、`update`、`getIamPolicy`、`setIamPolicy` だけを持つカスタムロールを使用してください。

```bash
gcloud projects add-iam-policy-binding "${PROJECT_ID}" \
  --member="serviceAccount:${CI_SA_EMAIL}" \
  --role="roles/cloudtasks.queueAdmin" \
  --condition=None
```

1. **インフラ作成 (`Terraform` ワークフロー)**
   - GitHub の **Actions > Terraform > Run workflow** から `action: plan` を実行し、作成対象リソースを確認します。
   - 問題なければ再度 **Run workflow** から `action: apply` を実行します。
2. **Secret Manager に本番シークレット値を登録**
   - Terraform により以下の3つの Secret がプレースホルダ値で作成されます。GCP コンソールまたは `gcloud secrets versions add` で実値を登録してください（`niji-tuu-websub` は `WEBSUB_SERVICE_NAME` の値に準じます）。
   - `niji-tuu-websub-youtube-api-key`: YouTube Data API v3 の API キー
   - `niji-tuu-websub-websub-secret`: WebSub HMAC 署名検証用のランダム文字列
   - `niji-tuu-websub-admin-token`: GitHub Secrets の `ADMIN_TOKEN` と**同一の値**

   ```bash
   printf '%s' '<YOUTUBE_API_KEY>' | gcloud secrets versions add niji-tuu-websub-youtube-api-key --data-file=-
   printf '%s' '<WEBSUB_HMAC_SECRET>' | gcloud secrets versions add niji-tuu-websub-websub-secret --data-file=-
   printf '%s' '<ADMIN_TOKEN>' | gcloud secrets versions add niji-tuu-websub-admin-token --data-file=-
   ```

3. **購読チャンネル設定の更新**
   - `websub/channels.csv` に購読対象の `channel_id,name` を追記し、変更を `main` にマージします。
4. **アプリケーションのビルドとデプロイ (`Deploy WebSub` ワークフロー)**
   - **Actions > Deploy WebSub** で自動デプロイの成功を確認します。CSV などに変更がない場合は **Run workflow** から `main` を選んで実行します。
   - Secret Manager の最新値を読み込んだ新しい Cloud Run リビジョンが起動します。
5. **初回購読と初期動画バックフィルの実行（初回のみ1回）**
   - Terraform outputs に出力された `websub_service_uri` に対して `/subscribe?backfill=true` を1回呼び出します。

   ```bash
   curl -fsS -X POST \
     -H "Authorization: Bearer <ADMIN_TOKEN>" \
     "https://<WEBSUB_SERVICE_URI>/subscribe?backfill=true"
   ```

   - 初期取り込みは非同期です。ワーカーログで backfill の `feed task completed` を確認し、Terraform 出力 `websub_videos_public_url`（`https://storage.googleapis.com/<RSS_BUCKET_NAME>/v1/videos.json`）で動画一覧を確認します。
   - Cloud Scheduler は15分ごとに `/refresh` を呼び出します。Cloud Tasks 経由でワーカーが掲載中の動画の状態を再取得し、公開 JSON を更新します。
   - 毎週日曜 04:00 (JST) には Cloud Scheduler が `/subscribe` を呼び出し、WebSub の購読リースを更新します。

## 5. 変更時のデプロイ

PR のマージを含む `main` への push 時に、変更パスに応じて各ワークフローが独立して起動します。

| 変更パス | 自動実行 |
| --- | --- |
| `websub/` 配下の `.go`（`*_test.go` を除く）、直下の `go.mod`、`go.sum`、`.ko.yaml`、`channels.csv` | **Deploy WebSub** がテスト・ビルド後に Cloud Run を更新 |
| モジュールを含む `terraform/` 配下の `.tf`、`terraform/.terraform.lock.hcl` | **Terraform** が `plan` まで実行 |

インフラとアプリの変更は別々の PR に分けます。先にインフラをマージし、`plan` の結果を確認してから **Actions > Terraform > Run workflow** で `main` と `action: apply` を選択します。手動実行では改めて `plan` を作成して適用します。`apply` の成功後にアプリをマージしてください。

再デプロイする場合は **Actions > Deploy WebSub > Run workflow** で対象のブランチを選択します。

## 新着動画の Pub/Sub 配信（任意）

1. Terraform 実行用 SA に上記の権限に加えて Pub/Sub 管理権限（例 `roles/pubsub.admin`）を付与します。GitHub Actions の Repository variable `NEW_VIDEO` に次の JSON を設定します。ローカルでは同じ値を `TF_VAR_new_video` に設定します。

   ```json
   {
     "publisher_email": "new-video@example-project.iam.gserviceaccount.com",
     "subscribers": {
       "song": "/song/pubsub",
       "keyword": "/keyword/pubsub"
     }
   }
   ```

   `publisher_email` は新着チェックを実行する Cloud Run の実行 SA、`subscribers` のキーは同じプロジェクト・リージョン内の既存 Cloud Run サービス名です。実環境の値に置き換えてください。未設定時は配信リソースが削除対象になるため、有効化後は毎回同じ設定を渡します。
2. plan を確認して apply し、`terraform output -json new_video` で設定値を取得します。Terraform は既存 Cloud Run の URI を参照し、専用の push SA に起動権限を付与します。
3. 先に song と keyword をデプロイします。両方に `NEW_VIDEO_PUSH_EMAIL` と、各サービスに対応する `NEW_VIDEO_PUSH_AUDIENCE`（パスなしの URI）を設定します。専用 POST ルートは Google の ID トークンの署名・期限・発行元・宛先・確認済みメールを検証します。従来の `/song/check` と `/keyword/check` も利用できます。
4. 最後に new_video に `NEW_VIDEO_TOPIC`（`projects/.../topics/new-video`）を設定してデプロイします。通常・検索とも DB 保存後に `{"video_ids":["id1","id2"]}` を一括発行します。配信先を増やすときは同じ認証と JSON 本文（ラッパーなし）に対応するサービスを用意し、`subscribers` に追加して apply します。

発行失敗はログに記録し、アプリから再送しません。認証済みの受信処理はエラー時も動画 ID とエラーを記録して 204 を返します。失敗分は自動復旧されず、通信障害等で Pub/Sub が再配信した場合は重複処理される可能性があります。

Terraform 1.7 以降では `terraform test -test-directory=tests/new_video` で、Google Cloud に接続せず配信の有効・無効と送信先の設定を確認できます。
