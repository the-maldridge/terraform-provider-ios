resource "ios_logging" "this" {
  # Drops messages about the fans of severity 3.
  discriminators = {
    FAN = {
      severity  = "drops 3"
      facility  = "drops FAN"
      mnemonics = "drops FAN"
    }
  }

  buffered = {
    size          = 16384
    discriminator = "FAN"
  }

  # Keeps the messages of the buffer in files, across reboots.
  persistent = {
    url       = "flash:/logs"
    size      = 1048576
    file_size = 65536
  }

  # Messages on the console slow the router down.
  console = { severity = "critical" }
}
