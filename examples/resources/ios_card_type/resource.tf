# A T1 card in the first WIC slot. It may need a reload of the router
# before its controllers appear.
resource "ios_card_type" "wic0" {
  type    = "t1"
  slot    = 0
  subslot = 0
}
