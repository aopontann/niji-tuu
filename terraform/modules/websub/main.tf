locals {
  callback_url = "https://${var.service_name}-${var.project_number}.${var.region}.run.app/websub"
  secret_keys = toset([
    "youtube-api-key",
    "websub-secret",
    "admin-token",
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
    timeout         = "120s"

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
        name  = "GCS_OBJECT"
        value = "rss.xml"
      }

      env {
        name  = "WEBSUB_CALLBACK_URL"
        value = local.callback_url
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
    }
  }

  depends_on = [
    google_secret_manager_secret_version.initial_placeholder,
    google_secret_manager_secret_iam_member.runner_accessor,
    google_storage_bucket_iam_member.runner_object_admin,
  ]

  lifecycle {
    ignore_changes = [
      template[0].containers[0].image,
      client,
      client_version,
    ]
  }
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
  description      = "Refresh tracked YouTube video statuses in websub RSS feed every 15 minutes"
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
