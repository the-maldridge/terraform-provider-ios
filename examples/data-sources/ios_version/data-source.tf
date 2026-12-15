data "ios_version" "this" {}

output "ios_release" {
  value = "${data.ios_version.this.model} runs ${data.ios_version.this.version}"
}
