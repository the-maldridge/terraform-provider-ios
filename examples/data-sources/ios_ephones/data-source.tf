data "ios_ephones" "all" {}

output "phones_missing" {
  value = [for p in data.ios_ephones.all.ephones : p.mac_address if !p.registered]
}
