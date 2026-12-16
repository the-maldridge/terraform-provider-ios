resource "ios_voice_translation_rule" "outside" {
  tag = 5
  rules = {
    # Drop the 9 dialled for an outside line.
    1 = "/^9\\(.*\\)/ /\\1/"
    2 = "reject /^900/"
  }
}
