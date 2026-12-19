output "service_name" {
  description = "Cloud Run v2 service name."
  value       = google_cloud_run_v2_service.websub.name
}

output "service_uri" {
  description = "Cloud Run v2 service URI."
  value       = google_cloud_run_v2_service.websub.uri
}

output "callback_url" {
  description = "Public WebSub callback URL."
  value       = local.callback_url
}

output "rss_bucket_name" {
  description = "GCS bucket name hosting the public video JSON snapshot."
  value       = google_storage_bucket.rss.name
}

output "secret_ids" {
  description = "Map of logical secret key to Secret Manager secret ID."
  value = {
    for k, s in google_secret_manager_secret.secrets : k => s.secret_id
  }
}
