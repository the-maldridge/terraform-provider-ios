resource "ios_telephony_service" "this" {
  max_ephones       = 24
  max_dn            = 48
  source_address    = "192.0.2.1"
  system_message    = "Example Corp"
  cnf_file_location = "flash:"
  cnf_file_type     = "perphone"
  max_conferences   = 4
  transfer_system   = "full-consult"
}

# Phones and extensions depend on it, so that Terraform creates them
# after it and destroys them before it.
resource "ios_ephone_dn" "reception" {
  dn_tag = 1
  number = "2100"

  depends_on = [ios_telephony_service.this]
}
