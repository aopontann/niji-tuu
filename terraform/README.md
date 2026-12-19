# Terraform インフラ管理 (`niji-tuu`)

Google Cloud 上の共有基盤（API 有効化・Artifact Registry）とサービス別モジュール（現在は `websub`）を単一の GCS ステートで管理する Terraform 構成です。公開リポジトリにプロジェクト ID やバケット名をハードコードせず、GitHub Actions の Variables / Secrets から注入します。

## 1. ディレクトリ構成と責務分離

```text
terraform/
├── backend.tf              # GCS バックエンド定義（バケット名は init 時に注入）
├── main.tf                 # API 有効化、共有 Artifact Registry、各モジュールの呼び出し
├── outputs.tf              # ルート出力（Cloud Run URL、RSS 公開 URL、Secret ID 等）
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
| `RSS_BUCKET_NAME` | 必須 | - | `rss.xml` を公開配信するグローバル一意な GCS バケット名 |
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

   - 以降は Cloud Scheduler が15分ごとの `/refresh` と毎週日曜 04:00 (JST) の `/subscribe`（リース更新）を自動実行します。これらのエンドポイントは RSS 更新タスクを Cloud Tasks に enqueue し、queue が1秒1件・同時実行1件でワーカーを呼び出して `https://storage.googleapis.com/<RSS_BUCKET_NAME>/rss.xml` を更新します。

## 5. 変更時のデプロイ

PR のマージを含む `main` への push 時に、変更パスに応じて各ワークフローが独立して起動します。

| 変更パス | 自動実行 |
| --- | --- |
| `websub/` 配下の `.go`（`*_test.go` を除く）、直下の `go.mod`、`go.sum`、`.ko.yaml`、`channels.csv` | **Deploy WebSub** がテスト・ビルド後に Cloud Run を更新 |
| モジュールを含む `terraform/` 配下の `.tf`、`terraform/.terraform.lock.hcl` | **Terraform** が `plan` まで実行 |

インフラとアプリの変更は別々の PR に分けます。先にインフラをマージし、`plan` の結果を確認してから **Actions > Terraform > Run workflow** で `main` と `action: apply` を選択します。手動実行では改めて `plan` を作成して適用します。`apply` の成功後にアプリをマージしてください。

再デプロイする場合は **Actions > Deploy WebSub > Run workflow** で対象のブランチを選択します。

### RSS から動画 JSON への切り替え

1. 移行中は他のアプリ変更による自動デプロイの割り込みを防ぎ、先に Terraform の PR を `main` にマージします。`plan` でリソースの再作成がないことを確認し、上記の手順で手動で `apply` します。
2. **Deploy WebSub** はイメージのみを更新するため、アプリの PR をマージする前に、Cloud Run の稼働中のリビジョンで `GCS_JSON_OBJECT=v1/videos.json` を確認します。出力 `websub_videos_public_url` は公開予定の URL です。初回の backfill が成功すると JSON が公開されます。
3. Cloud Tasks キューの配信を一時停止し、実行中のタスクが終了してからアプリの PR をマージします。新版へのトラフィック移行後、`POST /backfill` の受付を確認して配信を再開します。
4. backfill と refresh のワーカーの成功と公開内容を検証するまで、既存の `rss.xml`、`GCS_OBJECT`、`websub_rss_public_url` を維持します。撤去は切り替え成功後に別途行います。
