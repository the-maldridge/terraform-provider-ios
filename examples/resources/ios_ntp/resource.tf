resource "ios_ntp" "this" {
  servers = ["pool.ntp.org", "192.0.2.123"]
}
