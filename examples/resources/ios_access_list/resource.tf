# The hosts that may be translated.
resource "ios_access_list" "nat" {
  name    = "1"
  entries = ["permit 192.0.2.0 0.0.0.255"]
}

resource "ios_access_list" "web" {
  name = "WEB"
  type = "extended"
  entries = [
    "permit tcp any host 192.0.2.10 eq www",
    "deny ip any any",
  ]
}
