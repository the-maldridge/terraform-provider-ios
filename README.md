# terraform-provider-ios

A Terraform provider for Cisco IOS routers, driven over SSH or
the serial console with [bowden](https://github.com/the-maldridge/bowden). Early development. See `PLAN.md` for scope and `AGENTS.md` for contributor rules.

Resources:

- `ios_aaa`: who may log in, and with which privilege.
- `ios_access_list`: a numbered or named IPv4 access list.
- `ios_bgp`: BGP for IPv4: neighbors, networks and redistribution.
- `ios_dhcp_excluded_address`: addresses the DHCP server does not hand out.
- `ios_dhcp_pool`: a network, or one client, the DHCP server serves.
- `ios_nat_inside_source`: source NAT to the address of an interface.
- `ios_application_service`: a script that handles calls, and its parameters.
- `ios_card_type`: whether a T1/E1 card runs as T1 or E1.
- `ios_controller_t1`: a T1 controller and the PRI or DS0 groups on it.
- `ios_dns`: the router's name servers and DNS server.
- `ios_dial_peer_cor_custom`, `ios_dial_peer_cor_list`: class of restriction, which calls a dial peer may make.
- `ios_frame_relay_interface`: frame relay on a serial interface, and the DLCIs it switches.
- `ios_license_boot`: which features IOS starts with.
- `ios_voice_card`, `ios_mgcp`: the settings of a voice card, and of MGCP, as configuration lines.
- `ios_aaa_attribute_list`: attributes of a caller, such as a fixed address.
- `ios_bba_group_pppoe`: which virtual template answers PPPoE callers.
- `ios_banner`: the text shown to those who connect or log in.
- `ios_cem_interface`: carries timeslots of a T1 over IP.
- `ios_voice_source_group`: how calls from the hosts of an access list are treated.
- `ios_voice_vad_time`: how long silence lasts before it is no longer sent.
- `ios_dial_peer_data`: a dial peer that takes data calls.
- `ios_ip_local_pool`: addresses handed to callers.
- `ios_ppp_interface`: PPP and dial-up settings of a D channel, virtual template or async group.
- `ios_dial_peer_pots`: a dial peer to a voice port, such as an analog phone or a PRI.
- `ios_dial_peer_voip`: a dial peer to another system over IP, or to an application.
- `ios_domain_name`: the router's domain name.
- `ios_enable_secret`: the secret that gets a login to privilege 15.
- `ios_ephone`: a phone, its MAC address, model and buttons.
- `ios_ephone_dn`: an extension of CME, its number, label and name.
- `ios_gw_accounting_file`: call records written to a file.
- `ios_hostname`: the router's hostname.
- `ios_interface`: the address, state, description and NAT side of an interface; creates loopbacks.
- `ios_isdn_interface`: the ISDN settings of a PRI.
- `ios_isdn_switch_type`: the default ISDN switch type.
- `ios_line`: the settings of the console or of the terminals SSH uses.
- `ios_logging`: where the router's messages go, and filters for them.
- `ios_management_services`: SSH settings, and the SCP and web servers.
- `ios_network_clock`: where the voice hardware takes its clock from.
- `ios_ntp`: the router's time servers.
- `ios_pki_token`: when the keys of a USB token that is taken out are forgotten.
- `ios_rsa_key`: RSA keys, such as the one SSH uses. Not yet tried on hardware.
- `ios_scheduler`: how the processor is divided between traffic and the rest.
- `ios_services`: password encryption, source routing and the time in front of messages.
- `ios_ssh_pubkey`: a user's SSH key, given in OpenSSH format.
- `ios_spanning_tree_vlan`: the spanning tree priority of a VLAN.
- `ios_static_route`: a static route, by next hop, interface or both.
- `ios_telephony_service`: the settings of CME, the phone system.
- `ios_tftp_server_file`: a file the router serves over TFTP.
- `ios_user`: a local user account.
- `ios_voice_class_codec`: a list of codecs for VoIP dial peers.
- `ios_voice_port`: the description, automatic number, volume and caller ID of a voice port.
- `ios_voice_rtp`: how the audio path of calls is opened.
- `ios_voice_service_voip`: who may place VoIP calls, which calls connect, how faxes are sent, and the interfaces SIP uses.
- `ios_voice_translation_profile`: which rules rewrite which number of a call.
- `ios_voice_translation_rule`: rules that rewrite phone numbers.

Actions (Terraform 1.14 or later):

- `ios_create_cnf_files`: write the configuration files phones load.
- `ios_ephone_reload`: restart or reset phones so they pick up changes.

Data sources:

- `ios_ephones`: phones, their addresses and whether they are registered.
- `ios_version`: software release, model and serial number.
- `ios_voice_ports`: voice ports, their signalling type and state.
