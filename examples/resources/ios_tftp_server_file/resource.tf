# Firmware, under its own name.
resource "ios_tftp_server_file" "firmware" {
  file = "flash:term11.default.loads"
}

# A file in a folder on the router, under the name phones ask for.
resource "ios_tftp_server_file" "tones" {
  file  = "flash:/phones/g3-tones.xml"
  alias = "United_States/g3-tones.xml"
}

# Several at once.
resource "ios_tftp_server_file" "wallpaper" {
  for_each = toset(["List.xml", "logo.png", "logo-small.png"])
  file     = "flash:Desktops/95x34x1/${each.key}"
}
