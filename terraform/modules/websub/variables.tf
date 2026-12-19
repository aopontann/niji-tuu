variable "project_id" {
  description = "Google Cloud project ID."
  type        = string
}

variable "project_number" {
  description = "Numeric Google Cloud project number used to construct the deterministic Cloud Run v2 URL."
  type        = string
}

variable "region" {
  description = "Google Cloud region for websub resources."
  type        = string
}

variable "service_name" {
  description = "Cloud Run service name and runtime Service Account ID."
  type        = string
  default     = "niji-tuu-websub"
}

variable "rss_bucket_name" {
  description = "GCS bucket name for storing and serving the public video JSON snapshot."
  type        = string
}

variable "admin_token" {
  description = "Bearer token configured on Cloud Scheduler HTTP jobs for /refresh and /subscribe."
  type        = string
  sensitive   = true
}

variable "initial_image" {
  description = "Initial placeholder container image for first-time Cloud Run service creation before ko deploy."
  type        = string
  default     = "us-docker.pkg.dev/cloudrun/container/hello"
}

variable "min_instance_count" {
  description = "Minimum number of Cloud Run container instances."
  type        = number
  default     = 0
}

variable "max_instance_count" {
  description = "Maximum number of Cloud Run container instances."
  type        = number
  default     = 2
}
