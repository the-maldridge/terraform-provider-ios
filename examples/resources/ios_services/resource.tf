resource "ios_services" "this" {
  password_encryption = true
  ip_source_route     = false
  timestamps_log      = "datetime msec"
  timestamps_debug    = "datetime msec"
}
