resource "ios_controller_t1" "carrier" {
  controller          = "0/0/0"
  description         = "Carrier PRI"
  cablelength         = "short 110"
  pri_group_timeslots = "1-8,24"
}

# The PRI's voice port is the controller and ":23". Writing it this way
# makes Terraform create and remove things in the right order.
resource "ios_dial_peer_pots" "carrier" {
  tag                 = 9000
  destination_pattern = ".T"
  port                = "${ios_controller_t1.carrier.controller}:23"
  direct_inward_dial  = true
  forward_digits      = "all"
}
