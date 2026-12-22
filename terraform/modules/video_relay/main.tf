resource "google_service_account" "runner" {
  project    = var.project_id
  account_id = "niji-tuu-video-relay"
}

resource "google_service_account" "scheduler" {
  project    = var.project_id
  account_id = "niji-tuu-video-relay-scheduler"
}

resource "google_secret_manager_secret_iam_member" "dsn" {
  project   = var.project_id
  secret_id = "DSN"
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.runner.email}"
}

resource "google_cloud_run_v2_service" "relay" {
  project  = var.project_id
  location = var.region
  name     = "niji-tuu-video-relay"

  template {
    service_account = google_service_account.runner.email
    timeout         = "150s"

    containers {
      image = "us-docker.pkg.dev/cloudrun/container/hello"

      env {
        name = "DSN"
        value_source {
          secret_key_ref {
            secret  = "DSN"
            version = "latest"
          }
        }
      }

      env {
        name  = "SONG_TASK_URL"
        value = var.song_task_url
      }

      env {
        name  = "DISCORD_TASK_URL"
        value = var.discord_task_url
      }
    }
  }

  depends_on = [google_secret_manager_secret_iam_member.dsn]

  lifecycle {
    ignore_changes = [
      template[0].containers[0].image,
      client,
      client_version,
    ]
  }
}

resource "google_cloud_run_v2_service_iam_member" "invoker" {
  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.relay.name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.scheduler.email}"
}

resource "google_cloud_scheduler_job" "sync" {
  project          = var.project_id
  region           = var.region
  name             = "niji-tuu-video-relay-sync"
  schedule         = "*/5 * * * *"
  time_zone        = "Asia/Tokyo"
  attempt_deadline = "180s"

  http_target {
    http_method = "POST"
    uri         = "${google_cloud_run_v2_service.relay.uri}/sync"

    oidc_token {
      service_account_email = google_service_account.scheduler.email
      audience              = google_cloud_run_v2_service.relay.uri
    }
  }

  depends_on = [google_cloud_run_v2_service_iam_member.invoker]
}
