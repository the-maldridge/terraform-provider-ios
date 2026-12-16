resource "ios_voice_translation_profile" "outside" {
  name   = "outside"
  called = ios_voice_translation_rule.outside.tag
}

resource "ios_dial_peer_pots" "outside" {
  tag                          = 9
  destination_pattern          = "9T"
  port                         = "0/0/0:23"
  forward_digits               = "all"
  translation_profile_outgoing = ios_voice_translation_profile.outside.name
}
