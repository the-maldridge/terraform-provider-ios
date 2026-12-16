# Calls to 24xx go to another system over SIP.
resource "ios_dial_peer_voip" "warehouse" {
  tag                 = 2400
  description         = "Warehouse"
  destination_pattern = "24.."
  session_protocol    = "sipv2"
  session_target      = "ipv4:192.0.2.10"
  codec               = "g711ulaw"
  vad                 = false
}

# A number answered by a TCL application on the router itself.
resource "ios_dial_peer_voip" "greeting" {
  tag                 = 2500
  destination_pattern = "2500"
  outbound_service    = "greeting"
  session_target      = "loopback:rtp"
}

# Incoming calls to 551 and 552 get their own codec.
resource "ios_dial_peer_voip" "inbound" {
  tag                    = 100
  incoming_called_number = "55[12]"
  codec                  = "g711alaw"
}
