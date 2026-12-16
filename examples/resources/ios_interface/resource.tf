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

# A VLAN interface that uses the loopback's address.
resource "ios_interface" "vlan1" {
  interface    = "Vlan1"
  ipv4_address = "unnumbered ${ios_interface.loopback.interface}"
}

# A switch port with one phone or computer on it.
resource "ios_interface" "desk" {
  interface = "FastEthernet2/0"
  portfast  = true
}

# H.323 calls are sent from the loopback's address.
resource "ios_interface" "voice_loopback" {
  interface           = "Loopback1"
  ipv4_address        = "192.0.2.2/32"
  h323_source_address = "192.0.2.2"
}
