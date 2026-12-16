resource "ios_ppp_interface" "template" {
  interface                  = "Virtual-Template1"
  peer_default_address_pools = [ios_ip_local_pool.dial.name]
  authentication             = ["chap", "pap"]
  ipcp_dns                   = ["192.0.2.53"]
}
