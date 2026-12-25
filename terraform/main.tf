locals {
  required_apis = toset([
    "artifactregistry.googleapis.com",
    "cloudscheduler.googleapis.com",
    "cloudtasks.googleapis.com",
    "iam.googleapis.com",
    "run.googleapis.com",
    "secretmanager.googleapis.com",
    "storage.googleapis.com",
  ])
}

resource "google_project_service" "apis" {
  for_each = local.required_apis

  project            = var.project_id
  service            = each.value
  disable_on_destroy = false
}

data "google_project" "current" {
  project_id = var.project_id

  depends_on = [google_project_service.apis]
}

resource "google_artifact_registry_repository" "containers" {
  project       = var.project_id
  location      = var.region
  repository_id = var.artifact_registry_repository_id
  description   = "Container images for niji-tuu services"
  format        = "DOCKER"

  depends_on = [google_project_service.apis]
}

module "websub" {
  source = "./modules/websub"

  project_id      = var.project_id
  project_number  = data.google_project.current.number
  region          = var.region
  service_name    = var.websub_service_name
  rss_bucket_name = var.rss_bucket_name
  admin_token     = var.admin_token

  depends_on = [
    google_project_service.apis,
    google_artifact_registry_repository.containers,
  ]
}

module "mcp" {
  source = "./modules/mcp"

  project_id        = var.project_id
  region            = var.region
  service_name      = var.mcp_service_name
  dsn_secret_id     = module.websub.secret_ids["dsn"]
  db_host_secret_id = module.websub.secret_ids["db-host"]

  depends_on = [module.websub]
}
