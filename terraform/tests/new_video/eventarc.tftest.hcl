mock_provider "google" {}

variables {
  project_id      = "example-project"
  rss_bucket_name = "example-bucket"
  admin_token     = "mock"
}

run "disabled" {
  command = plan

  assert {
    condition = (
      length(google_project_service.eventarc_test) == 0 &&
      length(google_pubsub_topic.new_video) == 0 &&
      length(google_pubsub_topic_iam_member.new_video) == 0 &&
      length(google_service_account.new_video_keyword) == 0 &&
      length(google_cloud_run_v2_service_iam_member.new_video_keyword) == 0 &&
      length(google_service_account_iam_member.new_video_keyword_token) == 0 &&
      length(google_eventarc_trigger.new_video_keyword) == 0 &&
      output.new_video_eventarc_topic == null &&
      output.new_video_eventarc_test_topic == null &&
      length(google_pubsub_topic.new_video_test) == 0 &&
      length(google_service_account.new_video_test) == 0 &&
      length(google_cloud_run_v2_service.new_video_test) == 0 &&
      length(google_eventarc_trigger.new_video_test) == 0
    )
    error_message = "Default plan should exclude both Eventarc routes."
  }
}

run "enabled" {
  command = plan

  variables {
    new_video_eventarc = {
      publisher_email = "check@example.iam.gserviceaccount.com"
      receiver_image  = "example.invalid/receiver:v1"
    }
  }

  assert {
    condition = (
      one(google_pubsub_topic.new_video_test).name == "new-video-eventarc-test" &&
      one(google_pubsub_topic_iam_member.new_video_test).member == "serviceAccount:check@example.iam.gserviceaccount.com" &&
      one(google_cloud_run_v2_service.new_video_test).ingress == "INGRESS_TRAFFIC_INTERNAL_ONLY" &&
      one(google_cloud_run_v2_service.new_video_test).template[0].containers[0].image == var.new_video_eventarc.receiver_image &&
      one(google_cloud_run_v2_service_iam_member.new_video_test).role == "roles/run.invoker"
    )
    error_message = "Expected one topic, publisher and private test service."
  }

  assert {
    condition = (
      one(one(google_eventarc_trigger.new_video_test).matching_criteria).value == "google.cloud.pubsub.topic.v1.messagePublished" &&
      one(google_eventarc_trigger.new_video_test).destination[0].cloud_run_service[0].service == "new-video-eventarc-test"
    )
    error_message = "The test trigger should still target the test receiver."
  }

  assert {
    condition = (
      one(google_pubsub_topic.new_video).name == "new-video" &&
      one(google_pubsub_topic_iam_member.new_video).topic == "new-video" &&
      one(google_pubsub_topic_iam_member.new_video).role == "roles/pubsub.publisher" &&
      one(google_pubsub_topic_iam_member.new_video).member == "serviceAccount:check@example.iam.gserviceaccount.com" &&
      one(google_cloud_run_v2_service_iam_member.new_video_keyword).name == "keyword" &&
      one(google_cloud_run_v2_service_iam_member.new_video_keyword).role == "roles/run.invoker" &&
      one(google_service_account_iam_member.new_video_keyword_token).role == "roles/iam.serviceAccountTokenCreator"
    )
    error_message = "Expected publisher access to new-video and trigger access to keyword."
  }

  assert {
    condition = (
      one(one(google_eventarc_trigger.new_video_keyword).matching_criteria).value == "google.cloud.pubsub.topic.v1.messagePublished" &&
      one(google_eventarc_trigger.new_video_keyword).destination[0].cloud_run_service[0].service == "keyword" &&
      one(google_eventarc_trigger.new_video_keyword).destination[0].cloud_run_service[0].path == "/keyword/eventarc"
    )
    error_message = "Expected delivery to the keyword Eventarc endpoint."
  }
}
