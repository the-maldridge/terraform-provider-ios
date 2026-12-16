resource "ios_isdn_interface" "carrier" {
  interface   = "Serial${ios_controller_t1.carrier.controller}:23"
  switch_type = "primary-ni"
}

# A PBX on the other end: the router plays the carrier.
resource "ios_isdn_interface" "pbx" {
  interface        = "Serial0/1/0:23"
  description      = "PBX"
  switch_type      = "primary-ni"
  protocol_emulate = "network"
  calling_name     = true
  send_alerting    = true
  number_maps      = [".* plan isdn type national"]

  # A PBX that cannot take these.
  outgoing_display_ie       = false
  outgoing_connected_number = false
}
