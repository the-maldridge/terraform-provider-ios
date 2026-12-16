resource "ios_interface" "wan" {
  interface = "GigabitEthernet0/0"
  nat       = "outside"
}

resource "ios_interface" "lan" {
  interface = "GigabitEthernet0/1"
  nat       = "inside"
}

resource "ios_nat_inside_source" "lan" {
  access_list = ios_access_list.nat.name
  interface   = ios_interface.wan.interface
  overload    = true
}
