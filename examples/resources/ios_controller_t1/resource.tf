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

# A T1 to a channel bank: one DS0 group, and so one voice port, for each
# phone line.
resource "ios_controller_t1" "channel_bank" {
  controller   = "0/0/1"
  description  = "Channel bank"
  clock_source = "internal"

  ds0_groups = {
    for n in range(24) : n => {
      timeslots = tostring(n + 1)
      type      = "fxs-loop-start"
    }
  }
}

# The voice port of a group is the controller, ":" and the group number.
resource "ios_dial_peer_pots" "channel_bank_1" {
  tag                 = 9100
  destination_pattern = "2100"
  port                = "${ios_controller_t1.channel_bank.controller}:0"
}
