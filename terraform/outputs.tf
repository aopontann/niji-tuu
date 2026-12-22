output "artifact_registry_repo_url" {
  description = "Artifact Registry Docker repository base URL."
  value       = "${var.region}-docker.pkg.dev/${var.project_id}/${google_artifact_registry_repository.containers.repository_id}"
}

output "websub_service_name" {
  description = "Deployed Cloud Run service name for websub."
  value       = module.websub.service_name
}

output "websub_service_uri" {
  description = "Cloud Run service base URI for websub."
  value       = module.websub.service_uri
}

output "websub_callback_url" {
  description = "Public WebSub callback URL configured on the service."
  value       = module.websub.callback_url
}

output "websub_videos_public_url" {
  description = "Public GCS URL for the v1 video snapshot."
  value       = "https://storage.googleapis.com/${module.websub.rss_bucket_name}/v1/videos.json"
}

output "websub_secret_ids" {
  description = "Secret Manager secret IDs used by websub."
  value       = module.websub.secret_ids
}

output "new_video" {
  description = "Publisher and subscriber environment settings."
  value = local.new_video_enabled ? {
    NEW_VIDEO_TOPIC         = google_pubsub_topic.new_video[0].id
    NEW_VIDEO_PUSH_EMAIL    = google_service_account.new_video_push[0].email
    NEW_VIDEO_PUSH_AUDIENCE = { for name, service in data.google_cloud_run_v2_service.subscriber : name => service.uri }
  } : null
}
