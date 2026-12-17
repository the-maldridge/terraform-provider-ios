# Changelog

## Unreleased

- Provider scaffold: connection, session handling and the IOS platform, recorded on a Cisco 2811 running 15.1(4)M12a.
- Log in with an SSH key: `private_key_file` and `ssh_agent`; `password` is optional with either.
- `legacy_ssh` defaults to true, for IOS 15.
- `ios_version` data source.
- `ios_voice_ports` data source.
- `ios_ephones` data source.
- `ios_hostname` resource.
- `ios_ephone_dn` resource.
- `ios_ephone` resource.
- `ios_ephone_reload` action.
- `ios_dial_peer_pots` and `ios_dial_peer_voip` resources.
- `ios_voice_port` resource.
- `ios_card_type`, `ios_network_clock` and `ios_isdn_switch_type` resources.
- `ios_controller_t1` and `ios_isdn_interface` resources.
- `ios_application_service` resource.
- `ios_tftp_server_file` resource.
- `ios_telephony_service` resource.
- `ios_voice_service_voip` resource.
- `ios_interface`, `ios_static_route`, `ios_ntp` and `ios_domain_name` resources.
- `ios_user` and `ios_management_services` resources.
- `ios_logging` resource.
- `ios_ssh_pubkey` resource, which takes keys in OpenSSH format.
- Work over the router's serial console instead of SSH: `serial_device` and `serial_baud`.
- `ios_aaa` and `ios_line` resources, which refuse changes that would lock the provider out.
- `ios_services`, `ios_scheduler` and `ios_pki_token` resources.
- `ios_create_cnf_files` action.
- `ios_isdn_interface`: `protocol_emulate`, `calling_name`, `negotiate_bchan` and `description`.
- `ios_interface`: `ipv4_address = "dhcp"`.
- `ios_voice_translation_rule`, `ios_voice_translation_profile` and `ios_voice_class_codec` resources.
- `ios_dial_peer_pots` and `ios_dial_peer_voip`: `translation_profile_incoming`, `translation_profile_outgoing` and `huntstop`; `ios_dial_peer_voip`: `voice_class_codec`.
- `ios_voice_service_voip`: `fax_protocol`. `ios_voice_port`: `output_attenuation`.
- `ios_enable_secret` resource, which also removes a readable `enable password`.
- `ios_controller_t1` takes DS0 groups (`ds0_groups`) and `shutdown`.
- `ios_voice_port` takes `station_id_name`, `station_id_number` and `caller_id`.
- `ios_dial_peer_pots` and `ios_dial_peer_voip` take `incoming_called_number`.
- `ios_isdn_interface` takes `send_alerting`, `outgoing_display_ie`, `outgoing_connected_number` and `number_maps`.
- `ios_interface` creates and removes loopbacks, and takes `nat`.
- `ios_access_list`, `ios_nat_inside_source`, `ios_dhcp_pool`, `ios_dhcp_excluded_address` and `ios_bgp` resources.
- `ios_interface`: `ipv4_address` takes `unnumbered` and an interface.
- `ios_dns` and `ios_spanning_tree_vlan` resources.
- `ios_interface` takes `h323_source_address` and `portfast`.
- `ios_gw_accounting_file` and `ios_voice_rtp` resources.
- `ios_dial_peer_pots` takes `supplementary_service_pass_through`.
- `ios_services` takes `ip_source_route`. Left out or false, the line is
  removed.
- **Changed:** destroying a resource always removes what it manages.
  `ios_aaa` turns AAA off, `ios_line`, `ios_management_services` and
  `ios_services` remove their settings, `ios_controller_t1` removes
  `cablelength` and `shutdown`, and no destroy is refused to keep the
  provider from being locked out.
- **Changed:** a setting left out of a resource is removed from the router,
  where it used to stay as the router had it. After an import, write out
  every setting to keep, or the next apply removes it. `secret_hash` of
  `ios_user` is the exception: IOS cannot take a secret away alone.
- `ios_controller_t1` takes any short `cablelength` up to 660 feet.
- `ios_voice_port` has `connection_trunk`.
- `ios_user` reads a user with an `aaa attribute list` line of its own.
- Voice translation profile names may hold `+`.
- Dial peers have `answer_address`, `corlist_incoming`, `corlist_outgoing`,
  `incoming_service` and `shutdown`; VoIP ones have `session_transport`.
- `ios_voice_port` has `translation_profile_incoming` and `_outgoing`,
  `vad`, `non_linear`, `comfort_noise`, `battery_reversal`,
  `playout_delay_mode`, `ring_frequency` and `call_disconnect_timeout`.
- **Changed:** a "service NAME" for incoming calls of a VoIP dial peer is
  removed when `incoming_service` is left out.
- New `ios_dial_peer_cor_custom` and `ios_dial_peer_cor_list`.
- `ios_line` takes async lines, such as `4/0 4/23`.
- `incoming_voice` of `ios_isdn_interface` can be `none`, for no such line.
- PPP and dial-up: new `ios_ppp_interface`, `ios_ip_local_pool`,
  `ios_bba_group_pppoe`, `ios_aaa_attribute_list` and
  `ios_dial_peer_data`.
- `ios_aaa` has `authentication_ppp` and `authorization_network`;
  `ios_user` has `aaa_attribute_list`; `ios_isdn_interface` has
  `ip_unnumbered`, `t310_timeout` and `integrate_calltype_all`;
  `ios_interface` has `dot1q_vlan`, `dot1q_native`, `pppoe_group` and
  `mtu`; `ios_line` has `autoselect_ppp`, `autoselect_during_login`,
  `modem` and `login_timeout_response`.
- **Changed:** those new settings are removed from the router when left
  out. Add the ones `terraform plan` shows before applying.
- New `ios_cem_interface`, `ios_voice_source_group` and
  `ios_voice_vad_time`.
- `ios_controller_t1` has `cem_groups`; `ios_bgp` has
  `aggregate_addresses`; `ios_ntp` has `update_calendar`;
  `ios_gw_accounting_file` has `cdr_format` and `cdr_flush_timer`;
  `ios_voice_service_voip` has `redirect_ip2ip`. These too are removed
  from the router when left out.
- New `ios_banner`.
- `ios_services` has `ip_cef`, `ipv6_cef`, `multilink_bundle_name` and
  `modem_country`. CEF defaults to on; a `modem country` line is removed
  when left out.
- `ios_bgp` neighbors have `activate`, true by default: a neighbor
  turned off with `no neighbor ... activate` now shows as a change.
- `ios_user` has `password`, for logins such as PPP CHAP. It is read
  from the router, type 7 included, and kept in the state readably.
- `ios_interface` has `media_type`, `ios_isdn_interface` `ipv4_address`
  and `ios_services` `ip_forward_protocol_nd` (on by default). The first
  two are removed from the router when left out.
- New `ios_voice_card` and `ios_mgcp`, which own every line under a
  `voice-card` and every `mgcp` line.
- `ios_static_route` has `interface`, for a route out of an interface,
  with or without `next_hop`.
- `ios_controller_t1` has `channel_groups`, and interface names may end
  in a group number, such as `Serial0/0/1:1`.
- **Changed:** channel groups are removed from the router when left out,
  with their serial interfaces. Add the ones `terraform plan` shows
  before applying.
- New `ios_frame_relay_interface` and `ios_license_boot`;
  `ios_services` has `frame_relay_switching`.
- **Changed:** `frame-relay switching` is removed from the router by
  `ios_services` when `frame_relay_switching` is left out.
- Fixed: `integrate_calltype_all` answers the router's `[confirm]`
  instead of waiting for it for ever, and `incoming_voice` defaults to
  `none` with it.
- New `ios_rsa_key`, and `ssh_rsa_keypair_name` on
  `ios_management_services`.
- **Changed:** `ip ssh rsa keypair-name` is removed from the router by
  `ios_management_services` when `ssh_rsa_keypair_name` is left out.
- Fixed: answering the question about NAT translations, when removing an
  `ios_nat_inside_source` in use, ended in a session error.
