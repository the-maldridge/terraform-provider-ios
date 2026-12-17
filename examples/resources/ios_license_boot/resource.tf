resource "ios_license_boot" "this" {
  accept_end_user_agreement = true
  lines                     = ["module c2900 technology-package uck9"]
}
