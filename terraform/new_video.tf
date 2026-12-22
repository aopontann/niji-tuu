locals {
  new_video_enabled = var.new_video != null
  subscribers       = local.new_video_enabled ? var.new_video.subscribers : {}
}

resource "google_project_service" "pubsub" {
  count = local.new_video_enabled ? 1 : 0

  project            = var.project_id
  service            = "pubsub.googleapis.com"
  disable_on_destroy = false
}

resource "google_pubsub_topic" "new_video" {
  count = local.new_video_enabled ? 1 : 0

  project = var.project_id
  name    = "new-video"

  depends_on = [google_project_service.pubsub]
}

resource "google_pubsub_topic_iam_member" "publisher" {
  count = local.new_video_enabled ? 1 : 0

  project = var.project_id
  topic   = google_pubsub_topic.new_video[0].name
  role    = "roles/pubsub.publisher"
  member  = "serviceAccount:${var.new_video.publisher_email}"
}

resource "google_service_account" "new_video_push" {
  count = local.new_video_enabled ? 1 : 0

  project      = var.project_id
  account_id   = "new-video-push"
  display_name = "New video Pub/Sub push"

  depends_on = [google_project_service.apis]
}

resource "google_service_account_iam_member" "pubsub_token_creator" {
  count = local.new_video_enabled ? 1 : 0

  service_account_id = google_service_account.new_video_push[0].name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = "serviceAccount:service-${data.google_project.current.number}@gcp-sa-pubsub.iam.gserviceaccount.com"

  depends_on = [google_pubsub_topic.new_video]
}

data "google_cloud_run_v2_service" "subscriber" {
  for_each = local.subscribers

  project  = var.project_id
  location = var.region
  name     = each.key
}

resource "google_cloud_run_v2_service_iam_member" "new_video_invoker" {
  for_each = data.google_cloud_run_v2_service.subscriber

  project  = var.project_id
  location = var.region
  name     = each.value.name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.new_video_push[0].email}"
}

resource "google_pubsub_subscription" "new_video" {
  for_each = data.google_cloud_run_v2_service.subscriber

  project              = var.project_id
  name                 = "new-video-${each.key}"
  topic                = google_pubsub_topic.new_video[0].id
  ack_deadline_seconds = 300

  expiration_policy {
    ttl = ""
  }

  push_config {
    push_endpoint = "${each.value.uri}${local.subscribers[each.key]}"

    oidc_token {
      service_account_email = google_service_account.new_video_push[0].email
      audience              = each.value.uri
    }

    no_wrapper {
      write_metadata = false
    }
  }

  depends_on = [
    google_cloud_run_v2_service_iam_member.new_video_invoker,
    google_service_account_iam_member.pubsub_token_creator,
  ]
}
