# Lifting this phone calls 2500 at once.
resource "ios_voice_port" "lobby" {
  port            = "1/0/3"
  description     = "Lobby phone"
  connection_plar = "2500"
}
