variable "enable_secret_hash" {
  type        = string
  sensitive   = true
  description = "From: openssl passwd -1 -salt $(openssl rand -hex 2)"
}

resource "ios_enable_secret" "this" {
  secret_hash = var.enable_secret_hash
}
