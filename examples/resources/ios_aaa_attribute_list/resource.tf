resource "ios_aaa_attribute_list" "host1" {
  name       = "host1"
  attributes = ["addr 192.0.2.9 service ppp protocol ip"]
}
