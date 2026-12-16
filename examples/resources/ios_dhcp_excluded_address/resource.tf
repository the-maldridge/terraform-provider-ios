resource "ios_dhcp_excluded_address" "static_hosts" {
  low  = "192.0.2.1"
  high = "192.0.2.100"
}
