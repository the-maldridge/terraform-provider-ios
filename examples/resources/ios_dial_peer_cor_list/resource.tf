resource "ios_dial_peer_cor_list" "staff" {
  name    = "staff"
  members = ["internal", "external"]

  depends_on = [ios_dial_peer_cor_custom.this]
}
