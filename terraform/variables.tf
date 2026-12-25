variable "project_id" {
  description = "Google Cloud project ID."
  type        = string

  validation {
    condition     = length(trimspace(var.project_id)) > 0
    error_message = "project_id must not be empty."
  }
}

variable "region" {
  description = "Default Google Cloud region for resources."
  type        = string
  default     = "asia-northeast1"

  validation {
    condition     = length(trimspace(var.region)) > 0
    error_message = "region must not be empty."
  }
}

variable "artifact_registry_repository_id" {
  description = "Artifact Registry Docker repository ID shared across services."
  type        = string
  default     = "niji-tuu"

  validation {
    condition     = length(trimspace(var.artifact_registry_repository_id)) > 0
    error_message = "artifact_registry_repository_id must not be empty."
  }
}

variable "rss_bucket_name" {
  description = "Globally unique GCS bucket name for publishing the public video JSON snapshot."
  type        = string

  validation {
    condition     = length(trimspace(var.rss_bucket_name)) > 0
    error_message = "rss_bucket_name must not be empty."
  }
}

variable "websub_service_name" {
  description = "Name used for the websub Cloud Run service and runtime Service Account ID (6-30 chars)."
  type        = string
  default     = "niji-tuu-websub"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$", var.websub_service_name))
    error_message = "websub_service_name must be 6-30 characters, start with a lowercase letter, end with a lowercase letter or digit, and contain only lowercase letters, digits, or hyphens."
  }
}

variable "admin_token" {
  description = "Bearer token sent by Cloud Scheduler to websub admin endpoints (/refresh, /subscribe)."
  type        = string
  sensitive   = true

  validation {
    condition     = length(trimspace(var.admin_token)) > 0
    error_message = "admin_token must not be empty."
  }
}

variable "new_video_eventarc" {
  description = "Enable new-video delivery to keyword and the separate Eventarc test receiver."
  type = object({
    publisher_email      = string
    receiver_image       = string
    keyword_service_name = optional(string, "keyword")
  })
  default = null

  validation {
    condition = var.new_video_eventarc == null ? true : (
      endswith(var.new_video_eventarc.publisher_email, ".gserviceaccount.com") &&
      length(trimspace(var.new_video_eventarc.receiver_image)) > 0 &&
      length(trimspace(var.new_video_eventarc.keyword_service_name)) > 0
    )
    error_message = "Set the publisher service account email, receiver image URI and a non-empty keyword service name."
  }
}

variable "mcp_service_name" {
  description = "Name used for the mcp Cloud Run service and runtime Service Account ID (6-30 chars)."
  type        = string
  default     = "niji-tuu-mcp"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$", var.mcp_service_name))
    error_message = "mcp_service_name must be 6-30 characters, start with a lowercase letter, end with a lowercase letter or digit, and contain only lowercase letters, digits, or hyphens."
  }
}
