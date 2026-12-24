locals {
  eventarc_count = var.new_video_eventarc == null ? 0 : 1
}

resource "google_project_service" "eventarc_test" {
  for_each = local.eventarc_count == 1 ? toset([
    "pubsub.googleapis.com",
    "eventarc.googleapis.com",
    "eventarcpublishing.googleapis.com",
    "logging.googleapis.com",
  ]) : toset([])

  project            = var.project_id
  service            = each.key
  disable_on_destroy = false
}

resource "google_pubsub_topic" "new_video_test" {
  count = local.eventarc_count

  project = var.project_id
  name    = "new-video-eventarc-test"

  depends_on = [google_project_service.eventarc_test]
}

resource "google_pubsub_topic_iam_member" "new_video_test" {
  count = local.eventarc_count

  project = var.project_id
  topic   = google_pubsub_topic.new_video_test[0].name
  role    = "roles/pubsub.publisher"
  member  = "serviceAccount:${var.new_video_eventarc.publisher_email}"
}

resource "google_service_account" "new_video_test" {
  for_each = local.eventarc_count == 1 ? toset(["trigger", "receiver"]) : toset([])

  project    = var.project_id
  account_id = "new-video-test-${each.key}"

  depends_on = [google_project_service.apis]
}

resource "google_cloud_run_v2_service" "new_video_test" {
  count = local.eventarc_count

  project             = var.project_id
  name                = "new-video-eventarc-test"
  location            = var.region
  ingress             = "INGRESS_TRAFFIC_INTERNAL_ONLY"
  deletion_protection = false

  template {
    service_account = google_service_account.new_video_test["receiver"].email

    containers {
      image = var.new_video_eventarc.receiver_image
    }
  }
}

resource "google_cloud_run_v2_service_iam_member" "new_video_test" {
  count = local.eventarc_count

  project  = var.project_id
  location = var.region
  name     = google_cloud_run_v2_service.new_video_test[0].name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.new_video_test["trigger"].email}"
}

resource "google_service_account_iam_member" "new_video_test_token" {
  count = local.eventarc_count

  service_account_id = google_service_account.new_video_test["trigger"].name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = "serviceAccount:service-${data.google_project.current.number}@gcp-sa-pubsub.iam.gserviceaccount.com"

  depends_on = [google_pubsub_topic.new_video_test]
}

resource "google_eventarc_trigger" "new_video_test" {
  count = local.eventarc_count

  project         = var.project_id
  name            = "new-video-eventarc-test"
  location        = var.region
  service_account = google_service_account.new_video_test["trigger"].email

  matching_criteria {
    attribute = "type"
    value     = "google.cloud.pubsub.topic.v1.messagePublished"
  }

  transport {
    pubsub {
      topic = google_pubsub_topic.new_video_test[0].id
    }
  }

  destination {
    cloud_run_service {
      service = google_cloud_run_v2_service.new_video_test[0].name
      region  = var.region
      path    = "/"
    }
  }

  depends_on = [
    google_cloud_run_v2_service_iam_member.new_video_test,
    google_service_account_iam_member.new_video_test_token,
  ]
}

resource "google_pubsub_topic" "new_video" {
  count = local.eventarc_count

  project = var.project_id
  name    = "new-video"

  depends_on = [google_project_service.eventarc_test]
}

resource "google_pubsub_topic_iam_member" "new_video" {
  count = local.eventarc_count

  project = var.project_id
  topic   = google_pubsub_topic.new_video[0].name
  role    = "roles/pubsub.publisher"
  member  = "serviceAccount:${var.new_video_eventarc.publisher_email}"
}

resource "google_service_account" "new_video_keyword" {
  count = local.eventarc_count

  project    = var.project_id
  account_id = "new-video-keyword-trigger"

  depends_on = [google_project_service.apis]
}

resource "google_cloud_run_v2_service_iam_member" "new_video_keyword" {
  count = local.eventarc_count

  project  = var.project_id
  location = var.region
  name     = var.new_video_eventarc.keyword_service_name
  role     = "roles/run.invoker"
  member   = "serviceAccount:${google_service_account.new_video_keyword[0].email}"
}

resource "google_service_account_iam_member" "new_video_keyword_token" {
  count = local.eventarc_count

  service_account_id = google_service_account.new_video_keyword[0].name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = "serviceAccount:service-${data.google_project.current.number}@gcp-sa-pubsub.iam.gserviceaccount.com"

  depends_on = [google_pubsub_topic.new_video]
}

resource "google_eventarc_trigger" "new_video_keyword" {
  count = local.eventarc_count

  project         = var.project_id
  name            = "new-video-keyword"
  location        = var.region
  service_account = google_service_account.new_video_keyword[0].email

  matching_criteria {
    attribute = "type"
    value     = "google.cloud.pubsub.topic.v1.messagePublished"
  }

  transport {
    pubsub {
      topic = google_pubsub_topic.new_video[0].id
    }
  }

  destination {
    cloud_run_service {
      service = var.new_video_eventarc.keyword_service_name
      region  = var.region
      path    = "/keyword/eventarc"
    }
  }

  depends_on = [
    google_cloud_run_v2_service_iam_member.new_video_keyword,
    google_service_account_iam_member.new_video_keyword_token,
  ]
}
