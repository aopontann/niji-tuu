locals {
  service_host             = "${var.service_name}-${var.project_number}.${var.region}.run.app"
  service_base_url         = "https://${local.service_host}"
  callback_url             = "${local.service_base_url}/websub"
  worker_url               = "${local.service_base_url}/tasks/update"
  tasks_invoker_account_id = "${substr(var.service_name, 0, 15)}-tasks-${substr(sha256(var.service_name), 0, 8)}"
  secret_keys = toset([
    "youtube-api-key",
    "websub-secret",
    "admin-token",
    "dsn",
    "db-host",
  ])
}

resource "google_storage_bucket" "rss" {
  project                     = var.project_id
  name                        = var.rss_bucket_name
  location                    = var.region
  uniform_bucket_level_access = true
  public_access_prevention    = "inherited"
}

resource "google_storage_bucket_iam_member" "public_read" {
  bucket = google_storage_bucket.rss.name
  role   = "roles/storage.objectViewer"
  member = "allUsers"
}

resource "google_service_account" "runner" {
  project      = var.project_id
  account_id   = var.service_name
  display_name = "${var.service_name} Cloud Run runtime"
}

resource "google_storage_bucket_iam_member" "runner_object_admin" {
  bucket = google_storage_bucket.rss.name
  role   = "roles/storage.objectAdmin"
  member = "serviceAccount:${google_service_account.runner.email}"
}

resource "google_service_account" "tasks_invoker" {
  project      = var.project_id
  account_id   = local.tasks_invoker_account_id
  display_name = "${var.service_name} Cloud Tasks invoker"
}

resource "google_secret_manager_secret" "secrets" {
  for_each = local.secret_keys

  project   = var.project_id
  secret_id = "${var.service_name}-${each.key}"

  replication {
    auto {}
  }
}

resource "google_secret_manager_secret_version" "initial_placeholder" {
  for_each = local.secret_keys

  secret      = google_secret_manager_secret.secrets[each.key].id
  secret_data = "INITIAL_PLACEHOLDER_UPDATE_IN_GCP_CONSOLE"

  lifecycle {
    ignore_changes = [
      secret_data,
      enabled,
    ]
  }
}

resource "google_secret_manager_secret_iam_member" "runner_accessor" {
  for_each = local.secret_keys

  project   = var.project_id
  secret_id = google_secret_manager_secret.secrets[each.key].secret_id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.runner.email}"
}

resource "google_cloud_run_v2_service" "websub" {
  project  = var.project_id
  name     = var.service_name
  location = var.region
  ingress  = "INGRESS_TRAFFIC_ALL"

  template {
    service_account = google_service_account.runner.email
    timeout         = "300s"

    scaling {
      min_instance_count = var.min_instance_count
      max_instance_count = var.max_instance_count
    }

    containers {
      image = var.initial_image

      ports {
        container_port = 8080
      }

      env {
        name  = "STORAGE_MODE"
        value = "gcs"
      }

      env {
        name  = "GCS_BUCKET"
        value = google_storage_bucket.rss.name
      }

      env {
        name  = "GCS_JSON_OBJECT"
        value = "v1/videos.json"
      }

      env {
        name  = "WEBSUB_CALLBACK_URL"
        value = local.callback_url
      }

      env {
        name  = "TASKS_MODE"
        value = "cloud_tasks"
      }

      env {
        name  = "TASKS_PROJECT_ID"
        value = var.project_id
      }

      env {
        name  = "TASKS_LOCATION"
        value = var.region
      }

      env {
        name  = "TASKS_QUEUE"
        value = google_cloud_tasks_queue.feed_updates.name
      }

      env {
        name  = "TASKS_WORKER_URL"
        value = local.worker_url
      }

      env {
        name  = "TASKS_OIDC_AUDIENCE"
        value = local.service_base_url
      }

      env {
        name  = "TASKS_SERVICE_ACCOUNT"
        value = google_service_account.tasks_invoker.email
      }

      env {
        name = "YOUTUBE_API_KEY"
        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.secrets["youtube-api-key"].secret_id
            version = "latest"
          }
        }
      }

      env {
        name = "WEBSUB_SECRET"
        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.secrets["websub-secret"].secret_id
            version = "latest"
          }
        }
      }

      env {
        name = "ADMIN_TOKEN"
        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.secrets["admin-token"].secret_id
            version = "latest"
          }
        }
      }

      env {
        name = "DSN"
        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.secrets["dsn"].secret_id
            version = "latest"
          }
        }
      }

      env {
        name = "DB_HOST"
        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.secrets["db-host"].secret_id
            version = "latest"
          }
        }
      }
    }
  }

  depends_on = [
    google_secret_manager_secret_version.initial_placeholder,
    google_secret_manager_secret_iam_member.runner_accessor,
    google_storage_bucket_iam_member.runner_object_admin,
    google_cloud_tasks_queue_iam_member.runner_enqueuer,
    google_service_account_iam_member.runner_act_as_tasks_invoker,
  ]

  lifecycle {
    ignore_changes = [
      template[0].containers[0].image,
      client,
      client_version,
    ]
  }
}

resource "google_cloud_tasks_queue" "feed_updates" {
  project  = var.project_id
  name     = "${var.service_name}-feed-updates"
  location = var.region

  rate_limits {
    max_concurrent_dispatches = 1
    max_dispatches_per_second = 1
  }

  retry_config {
    max_attempts  = 10
    min_backoff   = "10s"
    max_backoff   = "300s"
    max_doublings = 5
  }

  http_target {
    http_method = "POST"

    uri_override {
      scheme = "HTTPS"
      host   = local.service_host

      path_override {
        path = "/tasks/update"
      }

      uri_override_enforce_mode = "ALWAYS"
    }

    oidc_token {
      service_account_email = google_service_account.tasks_invoker.email
      audience              = local.service_base_url
    }
  }
}

resource "google_cloud_tasks_queue_iam_member" "runner_enqueuer" {
  project  = var.project_id
  location = var.region
  name     = google_cloud_tasks_queue.feed_updates.name
  role     = "roles/cloudtasks.enqueuer"
  member   = "serviceAccount:${google_service_account.runner.email}"
}

resource "google_service_account_iam_member" "runner_act_as_tasks_invoker" {
  service_account_id = google_service_account.tasks_invoker.name
  role               = "roles/iam.serviceAccountUser"
  member             = "serviceAccount:${google_service_account.runner.email}"
}

resource "google_cloud_run_v2_service_iam_member" "tasks_invoker" {
  project  = google_cloud_run_v2_service.websub.project
  location = google_cloud_run_v2_service.websub.location
  name     = google_cloud_run_v2_service.websub.name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.tasks_invoker.email}"
}

resource "google_cloud_run_v2_service_iam_member" "public_invoker" {
  project  = google_cloud_run_v2_service.websub.project
  location = google_cloud_run_v2_service.websub.location
  name     = google_cloud_run_v2_service.websub.name
  role     = "roles/run.invoker"
  member   = "allUsers"
}

resource "google_cloud_scheduler_job" "refresh" {
  project          = var.project_id
  name             = "${var.service_name}-refresh"
  region           = var.region
  description      = "Refresh tracked YouTube video statuses in the public video JSON snapshot every 15 minutes"
  schedule         = "*/15 * * * *"
  time_zone        = "Asia/Tokyo"
  attempt_deadline = "120s"

  http_target {
    http_method = "POST"
    uri         = "${google_cloud_run_v2_service.websub.uri}/refresh"
    headers = {
      "Authorization" = "Bearer ${var.admin_token}"
    }
  }
}

resource "google_cloud_scheduler_job" "subscribe" {
  project          = var.project_id
  name             = "${var.service_name}-subscribe"
  region           = var.region
  description      = "Renew YouTube WebSub hub subscriptions weekly"
  schedule         = "0 4 * * 0"
  time_zone        = "Asia/Tokyo"
  attempt_deadline = "180s"

  http_target {
    http_method = "POST"
    uri         = "${google_cloud_run_v2_service.websub.uri}/subscribe"
    headers = {
      "Authorization" = "Bearer ${var.admin_token}"
    }
  }
}
