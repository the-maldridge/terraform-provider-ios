# An analog phone.
resource "ios_dial_peer_pots" "workshop" {
  tag                 = 2150
  description         = "Workshop phone"
  destination_pattern = "2150"
  port                = "1/0/0"
}

# Everything else goes out of the PRI, with all its digits.
resource "ios_dial_peer_pots" "trunk" {
  tag                 = 9000
  destination_pattern = ".T"
  port                = "0/0/0:23"
  direct_inward_dial  = true
  forward_digits      = "all"
}
