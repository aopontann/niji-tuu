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

output "new_video_eventarc_topic" {
  description = "NEW_VIDEO_TOPIC for the existing new_video service."
  value       = one(google_pubsub_topic.new_video[*].id)
}

output "new_video_eventarc_test_topic" {
  description = "NEW_VIDEO_TOPIC for delivery to the test receiver."
  value       = one(google_pubsub_topic.new_video_test[*].id)
}

output "mcp_service_name" {
  description = "Deployed Cloud Run service name for mcp."
  value       = module.mcp.service_name
}

output "mcp_service_uri" {
  description = "Cloud Run service base URI for mcp."
  value       = module.mcp.service_uri
}
