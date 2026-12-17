resource "ios_static_route" "default" {
  prefix   = "0.0.0.0/0"
  next_hop = "192.0.2.1"
}

# A second way out, used while the first is gone.
resource "ios_static_route" "backup" {
  prefix   = "0.0.0.0/0"
  next_hop = "192.0.2.2"
  distance = 10
  name     = "backup"
}

# Out of an interface, with no next hop.
resource "ios_static_route" "lab" {
  prefix    = "198.51.100.0/24"
  interface = "Serial0/0/0:1"
}
