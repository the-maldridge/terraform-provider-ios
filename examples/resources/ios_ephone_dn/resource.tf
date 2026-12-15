resource "ios_ephone_dn" "lobby" {
  dn_tag = 20
  number = "2100"
  label  = "Lobby"
  name   = "Lobby phone"
}

# A block of extensions, from tag 30 up.
resource "ios_ephone_dn" "office" {
  for_each = { for i, n in ["2001", "2002", "2003"] : n => 30 + i }
  dn_tag   = each.value
  number   = each.key
}
