provider "ios" {
  serial_device = "/dev/ttyUSB0"
  serial_baud   = 115200
  username      = var.router_user
  password      = var.router_pass
}
