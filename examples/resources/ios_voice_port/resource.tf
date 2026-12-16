# Lifting this phone calls 2500 at once.
resource "ios_voice_port" "lobby" {
  port            = "1/0/3"
  description     = "Lobby phone"
  connection_plar = "2500"

  # What the phone that is called sees.
  station_id_name   = "LOBBY"
  station_id_number = "2103"

  # Send this phone the caller's number and name.
  caller_id = true
}
