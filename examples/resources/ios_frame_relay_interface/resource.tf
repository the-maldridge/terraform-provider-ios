# Switches DLCI 102, coming in here, to DLCI 201 on the other circuit.
resource "ios_frame_relay_interface" "a" {
  interface = "Serial0/1/2:1"
  intf_type = "dce"

  routes = {
    "102" = { interface = "Serial0/1/3:1", dlci = 201 }
  }
}
