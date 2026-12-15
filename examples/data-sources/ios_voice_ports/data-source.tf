data "ios_voice_ports" "all" {}

# The analog phone ports, without the virtual ports of ephone-dns.
output "fxs_ports" {
  value = [for p in data.ios_voice_ports.all.ports : p.port if startswith(p.signal_type, "fxs")]
}
