# video_relay

Cloud Scheduler が5分おきに OIDC で非公開の Cloud Run に `POST /sync` を送ります。TiDB の時刻が 12:05〜12:09 なら、`videos.created_at` が 12:00 以上 12:05 未満の動画 ID を取得します。

0件なら送信を省略します。1件以上なら両方の URL に `?v=id1,id2` を付けて並列に POST し、通信エラーや 429・5xx などは送信先ごとに最大2回再試行します。応答は件数と各送信先の成功有無を示す JSON です。DB エラーは 500、片方でも送信に失敗すると 502 を返します。

## 既知の制限

5分ごとのポーリングにより、登録から中継まで最大約5分の遅れが生じます。開始直前に登録されたプレミア公開や短時間で終了する動画は、既存の song・keyword の判定に間に合わないことがあります。

進捗を保存しないため、実行が抜けた区間や検索後にコミットされた行は取りこぼします。同じ区間での再実行や送信の再試行では重複することがあります。

## ローカル実行

Go 1.25.3 でこのディレクトリから実行します。`go run` の前に以下の環境変数を設定してください。

| 変数 | 値 |
| --- | --- |
| `DSN` | TiDB の MySQL DSN。ホスト名でサーバー証明書を検証し、TLS 1.2 以上で接続 |
| `SONG_TASK_URL` | `/song/check` まで含む URL |
| `DISCORD_TASK_URL` | `/keyword/check` まで含む URL |
| `PORT` | 既定値は 8080 |

```sh
go test -race ./...
go run .
```

別の端末で `curl localhost:8080/healthz` を実行できます。`curl -X POST localhost:8080/sync` は指定した送信先に実際に通知します。

区間の境界を確認する結合テストは、ローカル TiDB（127.0.0.1:4400、root、パスワードなし、test DB）を起動して `go test -tags integration ./...` で実行します。一時テーブルを使用します。

## デプロイ

1. [共通の GCP・GitHub 設定](../terraform/README.md)に加え、Secret Manager の既存の `DSN` に有効なバージョンがあることを確認し、GitHub Actions Secrets に `SONG_TASK_URL` と `DISCORD_TASK_URL` を登録します。
2. Actions の **Terraform** で plan を確認し、apply を実行します。初回の Terraform apply ではプレースホルダーイメージを使うため、切り替え前に実行できます。URL は sensitive 変数から Cloud Run の環境変数に設定され、Terraform の state にも保存されます。

### 初回の切り替え

1. `new_video` の通常・検索モード両方の Scheduler ジョブを一時停止し、実行中の旧版がすべて終了するまで待ちます。その後、直接送信を廃止した新版をデプロイします。
2. 旧版が最後に登録・直接送信した動画の5分区間が完全に終わり、**次の区間に入ってから** main で **Deploy Video Relay** を手動実行し、アプリイメージをデプロイします。
3. `new_video` 新版と `video_relay` の両方のデプロイが完了したら、停止した両ジョブを再開します。停止中は新規行が入らないため、切り替え中の取りこぼしは発生しません。

例えば旧版が 12:03 に登録・直接送信した場合、12:06 以降にアプリイメージをデプロイし、12:10 が初回実行なら、対象は 12:05 以上 12:10 未満の登録分だけです。12:03 の動画は再送されません。

以降のコード更新時も **Deploy Video Relay** を手動実行します。テスト後に ko でイメージをビルドし、Artifact Registry に push して `niji-tuu-video-relay` のイメージを更新します。
