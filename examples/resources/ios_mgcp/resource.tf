resource "ios_mgcp" "this" {
  settings = ["mgcp", "mgcp call-agent 192.0.2.1"]
}
