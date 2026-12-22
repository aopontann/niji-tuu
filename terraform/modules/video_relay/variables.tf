variable "project_id" {
  type = string
}

variable "region" {
  type = string
}

variable "song_task_url" {
  description = "Full URL of the song check endpoint."
  type        = string
  sensitive   = true
}

variable "discord_task_url" {
  description = "Full URL of the keyword check endpoint."
  type        = string
  sensitive   = true
}
