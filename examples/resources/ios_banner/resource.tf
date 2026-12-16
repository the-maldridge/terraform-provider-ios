resource "ios_banner" "motd" {
  kind = "motd"
  text = <<EOT
Authorized use only.
EOT
}
