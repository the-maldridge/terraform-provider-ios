resource "ios_management_services" "this" {
  ssh_version                = 2
  ssh_timeout                = 60
  ssh_authentication_retries = 2
  scp_server                 = true
  http_server                = false
  https_server               = false
}
