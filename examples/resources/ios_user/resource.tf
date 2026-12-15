variable "operator_secret_hash" {
  description = "Made with: openssl passwd -1 -salt \"$(openssl rand -hex 2)\""
  type        = string
  sensitive   = true
}

resource "ios_user" "operator" {
  name        = "operator"
  privilege   = 5
  secret_hash = var.operator_secret_hash
}
