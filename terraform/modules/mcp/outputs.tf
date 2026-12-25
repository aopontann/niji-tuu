output "service_name" {
  description = "Cloud Run v2 service name."
  value       = google_cloud_run_v2_service.mcp.name
}

output "service_uri" {
  description = "Cloud Run v2 service URI."
  value       = google_cloud_run_v2_service.mcp.uri
}
