resource "ios_dns" "main" {
  name_servers = ["198.51.100.53"]
  server       = true
}
