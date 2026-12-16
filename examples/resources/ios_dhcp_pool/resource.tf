resource "ios_dhcp_pool" "lan" {
  name            = "lan"
  network         = "192.0.2.0/24"
  default_routers = ["192.0.2.1"]
  dns_servers     = ["192.0.2.1"]
  domain_name     = "example.net"
}

# One address for one client.
resource "ios_dhcp_pool" "printer" {
  name              = "printer"
  host              = "192.0.2.5/24"
  client_identifier = "0100.1122.3344.55"
}
