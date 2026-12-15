resource "ios_interface" "phones" {
  interface    = "FastEthernet0/1"
  description  = "Phones"
  ipv4_address = "192.0.2.1/24"
  shutdown     = false
}
