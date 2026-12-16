resource "ios_voice_class_codec" "trunk" {
  tag = 5
  preferences = {
    1 = "g711ulaw"
    2 = "g729r8"
  }
}

resource "ios_dial_peer_voip" "branch" {
  tag                 = 2600
  destination_pattern = "26.."
  session_target      = "ipv4:192.0.2.20"
  voice_class_codec   = ios_voice_class_codec.trunk.tag
}
