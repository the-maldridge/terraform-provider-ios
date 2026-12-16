resource "ios_ip_local_pool" "dial" {
  name   = "DIAL"
  ranges = ["192.0.2.10 192.0.2.20"]
}
