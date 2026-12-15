# The router takes its clock from the first T1, and from its own
# oscillator when that line is down.
resource "ios_network_clock" "this" {
  participate = ["wic 0"]
  select = [
    { priority = 1, controller = "T1 0/0/0" },
  ]
}
