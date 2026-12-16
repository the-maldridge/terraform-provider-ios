resource "ios_bgp" "main" {
  as_number = 64500
  keepalive = 15
  hold_time = 30

  neighbors = {
    "198.51.100.1" = { remote_as = 64501, next_hop_self = true }
    "198.51.100.2" = { remote_as = 64500, description = "Core" }
  }

  networks     = ["0.0.0.0/0", "192.0.2.0/24"]
  redistribute = ["connected"]
}
