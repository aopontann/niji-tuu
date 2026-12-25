variable "project_id" {
  description = "Google Cloud project ID."
  type        = string
}

variable "region" {
  description = "Google Cloud region for MCP resources."
  type        = string
}

variable "service_name" {
  description = "Cloud Run service name and runtime Service Account ID."
  type        = string
}

variable "dsn_secret_id" {
  description = "Secret ID for the DSN shared with websub."
  type        = string
}

variable "db_host_secret_id" {
  description = "Secret ID for the database host shared with websub."
  type        = string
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
