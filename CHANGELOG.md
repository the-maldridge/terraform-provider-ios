# Changelog

## v0.1.0

The first release. This is early development: reading and importing have
been used on several routers, but most changes to a router have only been
tested against recordings and made-up output, and rebuilding a blank
router has been tried once, on a 3825. Read every plan before applying
it.

How it behaves:

- A resource owns the settings it has. **A setting left out of the
  configuration is removed from the router**, and destroying a resource
  removes what it manages, including what could lock the provider out.
  After an import, write out every setting to keep.
- It works over SSH or, with `serial_device`, the serial console. Old SSH
  algorithms are allowed by default (`legacy_ssh`), for IOS 15.
- Actions need Terraform 1.14 or later.

Resources:

- System: `ios_hostname`, `ios_domain_name`, `ios_dns`, `ios_ntp`,
  `ios_logging`, `ios_scheduler`, `ios_services`, `ios_banner`,
  `ios_license_boot`, `ios_pki_token`, `ios_rsa_key`,
  `ios_management_services`, `ios_tftp_server_file`.
- Access: `ios_aaa`, `ios_aaa_attribute_list`, `ios_user`,
  `ios_enable_secret`, `ios_ssh_pubkey`, `ios_line`.
- Network: `ios_interface`, `ios_static_route`, `ios_access_list`,
  `ios_nat_inside_source`, `ios_dhcp_pool`, `ios_dhcp_excluded_address`,
  `ios_bgp`, `ios_spanning_tree_vlan`.
- T1, serial and dial-up: `ios_card_type`, `ios_network_clock`,
  `ios_controller_t1`, `ios_isdn_switch_type`, `ios_isdn_interface`,
  `ios_ppp_interface`, `ios_ip_local_pool`, `ios_bba_group_pppoe`,
  `ios_frame_relay_interface`, `ios_cem_interface`.
- Voice: `ios_voice_port`, `ios_voice_card`, `ios_mgcp`,
  `ios_voice_class_codec`, `ios_voice_service_voip`, `ios_voice_rtp`,
  `ios_voice_vad_time`, `ios_voice_source_group`,
  `ios_voice_translation_rule`, `ios_voice_translation_profile`,
  `ios_dial_peer_pots`, `ios_dial_peer_voip`, `ios_dial_peer_data`,
  `ios_dial_peer_cor_custom`, `ios_dial_peer_cor_list`,
  `ios_application_service`, `ios_gw_accounting_file`.
- Phones: `ios_telephony_service`, `ios_ephone_dn`, `ios_ephone`.

Data sources: `ios_version`, `ios_voice_ports`, `ios_ephones`.

Actions: `ios_create_cnf_files`, `ios_ephone_reload`.
