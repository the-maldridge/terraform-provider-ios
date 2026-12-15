resource "ios_ephone" "lobby" {
  ephone_tag  = 20
  mac_address = "00:11:22:33:44:55"
  type        = "7911"
  buttons     = [{ button = 1, dn_tag = 20 }]

  # Reload the phone whenever Terraform changes it.
  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.ios_ephone_reload.lobby]
    }
  }
}

action "ios_ephone_reload" "lobby" {
  config {
    ephones = [20]
  }
}

# Runs only when asked to:
#   terraform apply -invoke=action.ios_ephone_reload.everyone
action "ios_ephone_reload" "everyone" {
  config {
    all  = true
    mode = "reset"
  }
}
