resource "ios_isdn_interface" "carrier" {
  interface   = "Serial${ios_controller_t1.carrier.controller}:23"
  switch_type = "primary-ni"
}
