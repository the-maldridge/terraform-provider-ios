resource "ios_line" "console" {
  line                 = "con 0"
  login_authentication = "console"
  logging_synchronous  = true

  # The list has to exist first.
  depends_on = [ios_aaa.this]
}

resource "ios_line" "terminals" {
  line            = "vty 0 4"
  exec_timeout    = 1800
  transport_input = ["ssh"]
}
