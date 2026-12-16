resource "ios_interface" "phones" {
  interface    = "FastEthernet0/1"
  description  = "Phones"
  ipv4_address = "192.0.2.1/24"
  shutdown     = false
}

# A loopback that is not there yet is created.
resource "ios_interface" "loopback" {
  interface    = "Loopback0"
  ipv4_address = "192.0.2.1/32"
}
