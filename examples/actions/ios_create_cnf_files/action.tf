# Runs when asked to:
#   terraform apply -invoke=action.ios_create_cnf_files.this
action "ios_create_cnf_files" "this" {}

resource "ios_ephone" "phone" {
  for_each = { 20 = "00:11:22:33:44:55", 21 = "00:11:22:33:44:66" }

  ephone_tag  = each.key
  mac_address = each.value
}

# Runs once, after all phones, whenever a phone comes, goes or gets another
# address. A trigger on the phones themselves would run it for each.
resource "terraform_data" "cnf_files" {
  input = { for tag, phone in ios_ephone.phone : tag => phone.mac_address }

  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.ios_create_cnf_files.this]
    }
  }
}
