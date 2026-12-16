resource "ios_services" "this" {
  password_encryption = true
  timestamps_log      = "datetime msec"
  timestamps_debug    = "datetime msec"
}
