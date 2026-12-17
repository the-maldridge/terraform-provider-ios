resource "ios_rsa_key" "ssh" {
  label   = "rtr1"
  modulus = 2048
}

# Ties SSH to that key.
resource "ios_management_services" "this" {
  ssh_version          = 2
  ssh_rsa_keypair_name = ios_rsa_key.ssh.label
}

# For known_hosts.
output "ssh_host_key" {
  value = ios_rsa_key.ssh.public_key
}
