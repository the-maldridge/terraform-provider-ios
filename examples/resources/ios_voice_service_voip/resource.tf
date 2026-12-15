resource "ios_voice_service_voip" "this" {
  # The only systems that may place calls through this router.
  trusted_addresses = [
    "192.0.2.10",
    "198.51.100.0/24",
  ]

  allow_connections = [
    "h323 to sip",
    "sip to h323",
    "sip to sip",
  ]

  bind_control_interface = "FastEthernet0/0"
  bind_media_interface   = "FastEthernet0/0"
}
