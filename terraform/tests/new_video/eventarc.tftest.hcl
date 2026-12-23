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
      length(google_pubsub_topic.new_video_test) == 0 &&
      length(google_service_account.new_video_test) == 0 &&
      length(google_cloud_run_v2_service.new_video_test) == 0 &&
      length(google_eventarc_trigger.new_video_test) == 0
    )
    error_message = "Default plan should exclude the Eventarc test."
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
    error_message = "Only the test service should receive Pub/Sub events."
  }
}
