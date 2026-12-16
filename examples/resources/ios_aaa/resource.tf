resource "ios_aaa" "this" {
  authentication_login = {
    default = ["local"]
    console = ["local"]
  }

  # Gives users the privilege of their ios_user.
  authorization_exec = {
    default = ["local"]
  }
  authorization_console = true
}
