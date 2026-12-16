resource "ios_cem_interface" "line" {
  interface = "1/0/0" # made by a cem_groups entry of controller 1/0

  xconnect = {
    peer            = "192.0.2.1"
    vc_id           = 0
    local_ip        = "192.0.2.2"
    local_udp_port  = 15000
    remote_udp_port = 15000
  }
}
