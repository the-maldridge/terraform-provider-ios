# A script that plays a file to the caller.
resource "ios_application_service" "greeting" {
  name = "greeting"
  url  = "flash:/apps/playback.tcl"
  params = {
    "playback-file" = "flash:/media/greeting.au"
  }
}

# One that speaks, with its prompts in English.
resource "ios_application_service" "menu" {
  name = "menu"
  url  = "flash:/apps/menu.tcl"
  paramspaces = {
    english = {
      index    = "1"
      location = "flash:/media/en/"
    }
  }
}

# The number that reaches it.
resource "ios_dial_peer_voip" "greeting" {
  tag                 = 2500
  destination_pattern = "2500"
  outbound_service    = ios_application_service.greeting.name
  session_target      = "loopback:rtp"
}
