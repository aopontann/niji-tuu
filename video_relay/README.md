# video_relay

Cloud Scheduler が5分おきに OIDC で非公開の Cloud Run に `POST /sync` を送ります。TiDB の時刻が 12:05〜12:09 なら、`videos.created_at` が 12:00 以上 12:05 未満の動画 ID を取得します。

0件なら送信を省略します。1件以上なら両方の URL に `?v=id1,id2` を付けて並列に POST し、通信エラーや 429・5xx などは送信先ごとに最大2回再試行します。応答は件数と各送信先の成功有無を示す JSON です。DB エラーは 500、片方でも送信に失敗すると 502 を返します。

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
2. Actions の **Terraform** で plan を確認し、apply を実行します。URL は sensitive 変数から Cloud Run の環境変数に設定され、Terraform の state にも保存されます。
3. new_video の通常・検索モードの定期実行を一時停止し、旧版の実行がすべて終了してから、この変更を含む新版をデプロイします。新版は DB への保存までを担当します。
4. 旧版が最後に直接送信した動画の登録区間が終了してから **Deploy Video Relay** を main で手動実行します。テスト後に ko でイメージをビルドし、Artifact Registry に push して `niji-tuu-video-relay` の初期イメージを更新します。以降もコードの更新時に手動実行します。
5. デプロイ完了後に new_video の定期実行を再開します。例えば旧版が 12:03 に登録・送信した場合は、12:05 の Scheduler 実行が終わってから中継を有効にすると、初回の 12:10 に 12:05 以降の登録分だけを送信できます。
