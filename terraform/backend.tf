terraform {
  backend "gcs" {
    prefix = "niji-tuu/prod"
  }
}
