resource "ios_ephone_dn" "lobby" {
  dn_tag = 20
  number = "2100"
  name   = "Lobby"
}

resource "ios_ephone" "lobby" {
  ephone_tag  = 20
  mac_address = "00:11:22:33:44:55"
  type        = "7911"

  # Refer to the extension's resource, so Terraform creates it before the
  # phone and removes it after.
  buttons = [
    { button = 1, dn_tag = ios_ephone_dn.lobby.dn_tag },
  ]
}
