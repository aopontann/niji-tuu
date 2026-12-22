mock_provider "google" {
  mock_data "google_cloud_run_v2_service" {
    defaults = {
      uri = "https://subscriber.run.app"
    }
  }
}
variables {
  project_id      = "example-project"
  rss_bucket_name = "example-bucket"
  admin_token     = "mock"
}
run "disabled" {
  command = plan
  assert {
    condition     = length(google_pubsub_topic.new_video) == 0 && length(google_pubsub_subscription.new_video) == 0
    error_message = "not disabled"
  }
}
run "enabled" {
  command = plan
  variables {
    new_video = {
      publisher_email = "check@example.iam.gserviceaccount.com"
      subscribers = {
        song    = "/song/pubsub"
        keyword = "/keyword/pubsub"
      }
    }
  }
  assert {
    condition     = length(google_pubsub_subscription.new_video) == 2 && length(google_cloud_run_v2_service_iam_member.new_video_invoker) == 2 && length(google_pubsub_topic.new_video) == 1
    error_message = "wrong resource count"
  }
  assert {
    condition = alltrue([
      for name, sub in google_pubsub_subscription.new_video :
      sub.push_config[0].no_wrapper[0].write_metadata == false &&
      sub.push_config[0].push_endpoint == "https://subscriber.run.app/${name}/pubsub" &&
      sub.push_config[0].oidc_token[0].audience == "https://subscriber.run.app"
    ])
    error_message = "wrong push configuration"
  }
}
