provider "ios" {
  host     = var.router_host
  username = var.router_user

  # Log in with a key from the SSH agent, or name one key with
  # private_key_file. The password, when set, is tried after the keys.
  ssh_agent = true
  password  = var.router_pass

  # Needed only when the login lands in user exec (below privilege 15).
  enable_password = var.router_enable_pass

  # Write the running config to NVRAM once changes are done.
  save_config = true
}
