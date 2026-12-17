# Implementation plan: terraform-provider-ios

A Terraform provider (`registry.terraform.io/the-maldridge/ios`, resource
prefix `ios_`) for Cisco IOS routers, a sibling of
`terraform-provider-aoss` and `terraform-provider-fastiron`. This plan
records only what differs from them; `AGENTS.md` covers the shared
architecture.

## Status

Scaffold done: provider configuration, session handling (lock, show
cache, kept-open session, `save_config`), the IOS bowden platform and
synthetic replay tests. No resources.

The target is `cme00`: a Cisco 2811 on IOS 15.1 running Communications
Manager Express (CME), a voice router with a T1 PRI, twelve FXS ports
and about fifteen SCCP phones. Its running config was supplied as
`~/tftp/cme00-confg` (2026-12-14). It holds a type 7 password
(reversible), SSH key hashes and the chassis serial number, so it is
**never committed**; fixtures made from it must scrub them.

## 1. What is in cme00, and where it goes

Most of this router is telephony, and that is what changes day to day
(phones, extensions, dial plan, IVR apps), so the CME resources are the
point of the provider. The generic IOS resources come first only
because they are small and prove the stack.

### Generic IOS

| Config | Resource / data source | Notes |
|---|---|---|
| `version 15.1` | data source `ios_version` | `show version`: release, model (CISCO2811), uptime. |
| `hostname cme00` | `ios_hostname` | Singleton. Changes the prompt mid-session: prompts are matched by shape, so the platform takes the new one. |
| `ip domain name ...` | `ios_domain_name` | Singleton. Destroy removes it: existing SSH keys do not depend on it (owner, 2026-12-15). |
| `interface FastEthernet0/0` / `0/1` | `ios_interface` | Adopts an existing interface: `description`, `ipv4_address` (CIDR, written as address + mask), `shutdown`, `duplex`, `speed`. Destroy resets to defaults. `Serial0/0/0:23` is created by the PRI and is out of scope. |
| `ip route 0.0.0.0 0.0.0.0 172.16.34.1` | `ios_static_route` | One per route: prefix, next hop, optional distance/name. |
| `ntp server pool.ntp.org` | `ios_ntp` | Singleton: `servers` set. Add `clock timezone`/`summer-time` when needed. |
| `username NAME privilege 15 password 7 ...` | `ios_user` | `name`, `privilege`, sensitive `secret_hash`. Write `username X privilege N secret 5 <md5-crypt>` (15.1 takes type 5; 8/9 came in 15.3, VERIFY). `password` is written only where asked for (owner, 2026-12-16), since PPP CHAP needs it; it is as good as cleartext, also as type 7, which the provider turns back to compare. Refuse to remove the provider's own user or lower its privilege. |
| `ip ssh time-out`, `authentication-retries`, `version 2`, `ip scp server enable`, `no ip http server`, `no ip http secure-server` | `ios_management_services` | Singleton, as in fastiron. Never sends anything that turns SSH off. |
| `service password-encryption`, `service timestamps log`/`debug`, `ip source-route` | `ios_services` | Singleton. It owns `ip source-route`: left out, false or destroyed, the line goes. Destroy removes the `service` lines too. VERIFY that source routing is off when no line shows it. |
| `scheduler allocate 20000 1000` | `ios_scheduler` | Singleton. Destroy turns it off; the line is what the router came with. |
| `crypto pki token default removal timeout 0` | `ios_pki_token` | One per token; only this setting. |
| `ip ssh pubkey-chain` / `username` / `key-hash` | `ios_ssh_pubkey` | Per user, per key. Wrong keys lock the owner out of key login, not password login. |

### CME / voice

| Config | Resource / data source | Notes |
|---|---|---|
| `ephone-dn  N` + `number`, `name` | `ios_ephone_dn` | `dn_tag`, `number`, `name`, later `label`, `call-forward`, `dual-line`. Note the **two spaces** after `ephone-dn`: parse by fields, never by fixed text. |
| `ephone  N` + `mac-address`, `type`, `button  1:N`, `max-calls-per-button`, `device-security-mode` | `ios_ephone` | `ephone_tag`, `mac_address` (normalized to `xxxx.xxxx.xxxx`), `type`, `buttons` (list of `{button, dn_tag}`; references `ios_ephone_dn`), `max_calls_per_button`, `device_security_mode`. Changes only the config: a phone picks it up when reloaded by the `ios_ephone_reload` action (see below), never as a side effect of the resource. |
| `dial-peer voice N pots` + `destination-pattern`, `port`, `forward-digits`, `direct-inward-dial` | `ios_dial_peer_pots` | Distinct from the VoIP resource (owner's choice, 2026-12-14). `tag` is the identity (RequiresReplace). `port` names a voice port: an FXS port (`1/0/N`) or the PRI's (`0/0/0:23`). |
| `dial-peer voice N voip` + `destination-pattern`, `session target`, `session protocol`, `codec`, `vad`, `service ... out-bound`, `description` | `ios_dial_peer_voip` | Includes the IVR peers (`session target loopback:rtp` + `service`) and the SIP paging peer. |
| `application` / `service NAME URL` + `param`, `paramspace` | `ios_application_service` | `name`, `url`, `params` map, `paramspaces` (map of maps: language -> index/location). The TCL scripts and audio themselves are files on flash: out of scope (`ip scp server` is how they get there). |
| `voice-port 1/0/N` + `connection plar N` | `ios_voice_port` | Adopts a hardware port (like `fastiron_interface`): `connection_plar`, `description`, `station-id name`/`number`, `caller-id enable`, later `shutdown`. Destroy clears them. |
| `tftp-server flash:FILE [alias NAME]` | `ios_tftp_server_file` | One per file and alias: `file`, `alias`, `access_list`. Phone firmware and the desktops list depend on these. |
| `telephony-service` | `ios_telephony_service` | Singleton: `max_ephones`, `max_dn`, `source_address`/`source_port`, `system_message`, `cnf_file_location`, `cnf_file_type`, `time_zone`, `max_conferences`/`conference_gain`, `transfer_system`. The `create cnf-files version-stamp` line is written by the router: ignore it. |
| `voice service voip` | `ios_voice_service_voip` | Singleton: `trusted_addresses` set, `allow_connections` set (`sip to sip`, ...), SIP `bind_control_interface`, `bind_media_interface`. |
| | data source `ios_ephones` | `show ephone summary`: tag, MAC, IP, registration state, primary DN, so configurations can check phones. |
| | data source `ios_voice_ports` | `show voice port summary`: port, type (FXS/PRI), state. |

### Voice hardware, controllers and trunks

These are managed, not skipped (owner's decision, 2026-12-14): without
them the T1 controllers, the PRI and its voice port do not exist or do
not clock, so a router rebuilt from Terraform would have no trunk. They
form a dependency chain, which the resources express by reference so
Terraform orders them:
`card type` -> `controller T1` -> `pri-group` -> `interface
Serial0/0/0:23` and `voice-port 0/0/0:23` -> `ios_dial_peer_pots`
`port`. `network-clock-select` refers to a controller, and the global
`isdn switch-type` is the default for the D channel.

| Config | Resource | Notes |
|---|---|---|
| `card type t1 0 0` | `ios_card_type` | Per slot/subslot: `type` (`t1`/`e1`), `slot`, `subslot`. **Takes effect only after a reload**, and changing it removes the controllers: warn on create and change, RequiresReplace on slot. Destroy is `no card type ...`, also needing a reload. |
| `network-clock-participate wic 0`, `network-clock-select 8 T1 0/0/1` | `ios_network_clock` | Singleton: `participate` set (`wic 0`, later `slot N`), `select` list of `{priority, controller}`. Clocking the PRI from the wrong source slips frames, so plan output must show both. |
| `voice-card 0`, `voice-card 1` | `ios_voice_card` | Per card: adopts the DSP card (the line exists only while the hardware does). Settings such as `dspfarm` and `codec complexity` later; for now it exists so the cards are owned and their sub-settings have a home. Destroy clears settings, never the card. |
| `isdn switch-type primary-ni` (global) | `ios_isdn_switch_type` | Singleton: `switch_type`. |
| `controller T1 0/0/0`, `0/0/1` + `cablelength`, `pri-group timeslots`, `description`, later `framing`, `linecode`, `clock source` | `ios_controller_t1` | Adopts a controller that `card type` made: `controller`, `description`, `cablelength` (`short 110`, `long 0db`, ...; destroy removes one other than `long 0db`, VERIFY that IOS then shows that), `pri_group_timeslots` (`1-4,24`), plus framing/linecode/clock source when the router shows their defaults. Adding `pri-group` creates `Serial0/0/0:23` and `voice-port 0/0/0:23`; removing it destroys both, so it is an error while a dial peer uses the voice port (segment 13). `ds0-group N timeslots ... type ...` (`ds0_groups`) makes `voice-port 0/0/0:N` and is handled the same way; `shutdown` too. Recorded on a 3825, 15.0(1)M4, with the controller shut down: groups are made, changed and removed, and one made again is not left shut down; destroy leaves `cablelength long 0db`. A group made again has lost its voice port's settings until the next apply. |
| `interface Serial0/0/0:23` + `isdn switch-type`, `isdn incoming-voice voice`, `encapsulation hdlc`, `no ip address`, `no cdp enable` | `ios_isdn_interface` | Adopts the D-channel interface: `switch_type`, `incoming_voice`, `cdp`, `isdn protocol-emulate`, `isdn send-alerting`, `isdn outgoing` (`display-ie`, `ie connected-number`), `isdn map address`. VERIFY on hardware: that both information elements are sent by default with every switch type, and that maps are kept in the order entered. Depends on the controller's `pri_group_timeslots`. |
| `voice-port 0/0/0:23` | `ios_voice_port` | The same resource as the FXS ports. |

Changing any of these drops calls on the trunk; changing `card type`
needs a reload. Hardware tests are done at a quiet time, with the
owner's permission. A reload is never sent by the provider.

### Routing and services

For the second routers, which are not only voice routers. None of this
is on cme00, so none of it has run on a router.

| Config | Resource | Notes |
|---|---|---|
| `interface LoopbackN`, `ip nat inside`/`outside` | `ios_interface` | A missing loopback is created, and destroy removes a loopback. `ip unnumbered` is `ipv4_address = "unnumbered Loopback0"`. VERIFY that IOS takes it over a fixed address, and `ip address` over it. |
| `access-list N ...`, `ip access-list standard`/`extended NAME` | `ios_access_list` | One resource per list. Appends are sent alone, other changes rewrite the list; one used by `ip access-group` or `access-class` is only appended to. VERIFY: whether IOS reorders host entries of standard lists. |
| `ip nat inside source list N interface X [overload]` | `ios_nat_inside_source` | Static rules and pools are not supported. VERIFY: the question asked when a rule in use is removed, which the client answers "yes". |
| `ip dhcp excluded-address`, `ip dhcp pool` | `ios_dhcp_excluded_address`, `ios_dhcp_pool` | `option` and the like are left alone. |
| `ip name-server`, `ip dns server` | `ios_dns` | Singleton. |
| `spanning-tree vlan N priority` | `ios_spanning_tree_vlan` | One per VLAN; the router prints lists of VLANs. |
| `h323-gateway voip bind srcaddr`, `spanning-tree portfast` | `ios_interface` | `h323_source_address`, `portfast`. |
| `gw-accounting file`, `primary ifs` | `ios_gw_accounting_file` | Singleton. FTP locations are not supported. VERIFY `no primary`. |
| `voice rtp send-recv` | `ios_voice_rtp` | Singleton. VERIFY that off is shown by no line. |
| `supplementary-service pass-through` | `ios_dial_peer_pots` | `supplementary_service_pass_through`. |
| `router bgp N` | `ios_bgp` | IPv4 unicast. Read from `router bgp` and `address-family ipv4`; written the same way; 15.0(1)M4 then prints the family for a new BGP. |

### Recognised and left alone

Parsers must recognise these and skip them, not reject them:
`boot-*-marker`,
`dot11 syslog`, `ip cef`, `no ipv6 cef`,
`multilink bundle-name`, `license udi`,
`redundancy`, `ip forward-protocol nd`, `control-plane`,
`mgcp profile default`, `sip-ua`, `gatekeeper`,
`aaa session-id common`, the `logging` lines and the `!` comment
header (which changes with every save: `! Last configuration change at
...`, `! No configuration change since last restart`). Any of these may
become a resource later; skipping one must never hide a line the
provider manages.

### Left-out settings

A setting left out is removed (owner, 2026-12-16). VERIFY on hardware:
what IOS shows after `no transport input`, `no max-conferences`,
`no time-zone`, `no cnf-file` and `no cablelength`; that `no` is taken
for each setting a resource removes; and `no ip ssh ...` for defaults.

### Voice port trunks

Recorded on a 3825 (a DS0 voice port, controller shut down): `connection
trunk` is set, changed and removed without shutting the port. VERIFY:
whether it takes effect on a live port.

### Dial peer and voice port settings

Read from a 15.1 config; writing them is untested. Recorded on a 3825, 15.0(1)M4: `no
service` removes only the service for incoming calls; on a DS0 voice
port `no ring frequency` leaves no line and `battery-reversal` is on by
default. VERIFY: the same on analog ports.

### PPP and dial-up

Read from a 15.1 config; writing them is untested. VERIFY: whether
`no username NAME aaa attribute list L` removes only the list or the
whole user (the provider refuses to send it); Recorded on a 3825: IOS takes
`ip unnumbered` and `encapsulation ppp` on a D channel, `no
encapsulation ppp` returns it to HDLC, and a change of encapsulation
turns CDP back on, so the provider sends `no cdp enable` again.

Recorded on a 3825, IOS 15.0(1)M4, with the controller shut: `isdn
integrate calltype all` asks `[confirm]` and removes `isdn
incoming-voice voice`; `no` asks nothing and puts it back; while it is
on, `voice` is refused with `% ERROR: Input CLI is NOT accepted ...` and
`modem` is taken. VERIFY the same on a running D channel, and on the
3845.

### CEM, source groups and other globals

Read from a 15.1 config; writing them is untested. VERIFY: what IOS asks
before removing a `cem-group`; that `no xconnect` leaves the interface
usable for a new one; whether `no aggregate-address A M` removes the
line whatever its options; whether IOS shows `maximum cdrflush-timer`
when it is at its default, which would make a `Default` needed.

### Banners

Verified on sneakynet-tandem (15.0) over SSH, 2026-12-16: a login banner
was created, replaced and removed; IOS echoes each line while it reads
the text, an empty one included; blank lines, indentation, "!" and "end"
lines read back as typed. A typed "?" is dropped unless control-V comes
first, which the echo does not show.

VERIFY: that control-C gives up on a banner half typed; typing one over
the console.

### BGP activation and user passwords

Recorded on a 3825, 15.0(1)M4: `neighbor A activate` under
`address-family ipv4` brings out the family for a new BGP, though the
router would activate the neighbor anyway.

VERIFY on hardware: that `username N password 0 P` replaces a password, and what
length IOS allows.

### Media type, D channel address, voice cards and MGCP

VERIFY on hardware:

- that `no media-type` puts a port back on RJ45;
- that IOS shows `no ip forward-protocol nd` when it is off;
- that `no X` undoes each `voice-card` and `mgcp` line, and that none
  of them comes back as a default of its own. A voice card's codec
  complexity may only change with its voice ports shut down or gone.

### Static routes by interface

VERIFY on hardware that giving a route again with another distance or
name replaces its line, as it does for one with only a next hop.

### Channel groups

Recorded on a 3825: `no channel-group` needs nothing done to its serial
interface first, and the interface of a new group is there at once.
VERIFY that it comes up, which needs a line.

### Frame relay and license boot

Recorded on a 3825, 15.0(1)M4: `frame-relay intf-type dce` and routes are
taken, and `no frame-relay intf-type` needs the side named.

VERIFY on hardware:

- that `no encapsulation` puts a serial interface back on HDLC, and that
  `frame-relay switching` cannot go while an interface is the DCE side;
- that a route may name an interface that has no frame relay yet;
- that no `license boot` line asks anything once the agreement is
  accepted, and that a removed one leaves the configuration before a
  reload.

### RSA keys

Recorded on a 3825, IOS 15.0(1)M4, over SSH: the listing; generating (no
question, `[OK]` within seconds for 1024 and 2048 bits); generating over a
key of the same name, which replaces it without asking; the zeroize
question; and that the SSH session and new logins were unaffected by a
second key being made and removed. A 3845 on 15.1(4)M12a and a 2921 on
15.7(3)M8 do the same (their zeroize question says "named" once). VERIFY:
the "replace them? [yes/no]:" question other releases are documented to
ask; a session that survives
zeroizing the only key; the console; and `ip ssh rsa keypair-name`.

### Lockout risk

| Config | Resource | Notes |
|---|---|---|
| `aaa new-model`, `aaa authentication login`, `aaa authorization exec`, `aaa authorization console` | `ios_aaa` | Singleton, with the lists as maps, so that all of it can be ordered and checked at once. |
| `line con 0`, `line aux 0`, `line vty 0 4` | `ios_line` | Adopts a line: lists, `privilege level`, `exec-timeout`, `transport input`, `speed`, `logging synchronous`. Line passwords and access classes are left alone. |

A mistake there cuts off the provider's own access. Both work out from
the running config whether the provider could still log in at privilege
15 after a create or update (`internal/client/access.go`). Destroying
them removes their settings without that check (owner, 2026-12-16).
Test changes for one way in over the other.

### Actions

Operations that are not configuration are Terraform actions
(`terraform-plugin-framework` `action` package; Terraform 1.14+), never
side effects of a resource (owner's decision, 2026-12-14):

| Action | Sends | Notes |
|---|---|---|
| `ios_create_cnf_files` | `create cnf-files` in `telephony-service` | No settings. Refuses when there is no `telephony-service`, since entering it turns CME on. |
| `ios_ephone_reload` | `create cnf-files` in `telephony-service`, then `restart` (or `reset`) in each `ephone` | `ephones` (set of tags) or `all = true`, which goes through every ephone of the running config, `mode` (`restart`/`reset`), `create_cnf_files` (default true). Triggered by `action_trigger` in the lifecycle of `ios_ephone`/`ios_ephone_dn`, or run with `terraform apply -invoke`. Holds the router lock like any operation. |

Later candidates: `ios_save_config` (`write memory` on demand) and
clearing a stuck ISDN call. Never a reload.

## 2. IOS differences that shape the code

What cme00's config settles, then what remains to **VERIFY** against
the router (with permission).

Settled by the config:

- **SSH**: IOS 15.1 on a 2811 offers SHA-1 key exchange and `ssh-rsa`
  host keys only. `legacy_ssh` must be on for it: change the default to
  true, as fastiron does, since the IOS routers this provider targets
  are this old.
- **Login lands at `#`**: `line vty 0 4` has `privilege level 15` and
  there is no `enable secret`, so `enable` is never sent to cme00. The
  enable path stays, tested by synthetic transcripts only.
- **Key login**: the owner's user has `ip ssh pubkey-chain` keys.
  bowden's SSH transport takes signers and the SSH agent, so add
  provider settings `ssh_agent` (bool) and `private_key_file`, and make
  `password` optional when one is set (done). x/crypto (v0.59,
  `pickSignatureAlgorithm`) signs with the key's own format, `ssh-rsa`,
  when the server sends no `server-sig-algs`, as 15.1 does not. VERIFY
  on cme00, and that its `authentication-retries 2` counts each refused
  agent key.
- **`service password-encryption`**: every `password` argument prints
  as type 7. Resources write `secret` hashes only.
- **Irregular spacing**: `ephone-dn  1`, `button  1:1`, `sip-ua `,
  `aaa authorization exec default local none `. Parse by whitespace
  fields; trim trailing spaces.
- **Nesting is two levels deep** (`voice service voip` > `sip` >
  `bind ...`; `application` > `service` > `param`;
  `ip ssh pubkey-chain` > `username` > `key-hash`). The block parser
  tracks depth by indentation, and builders must re-enter every
  parent context, since `end` leaves them all.

Settled by the recording (`fixtures/ios_cme00/`, 2026-12-15,
15.1(4)M12a over SSH with a password; the running config was unchanged
by it, bar its "Last configuration change" comment):

- **Prompts**: `cme00#`, `cme00(config)#`, `(config-if)`,
  `(config-controller)`, `(config-voiceport)`, `(config-dial-peer)`,
  `(config-ephone-dn)`, `(config-ephone)`, `(config-telephony)`,
  `(conf-voi-serv)`, `(conf-serv-sip)`. No trailing space. One `exit`
  leaves each.
- **Terminal**: `terminal length 0` and `terminal width 511` are taken
  silently, and long lines arrive whole.
- **Failures**: `% Invalid input detected at '^' marker.` (after a line
  holding the `^`), `% Incomplete command.`, `% Ambiguous command:`.
- **Shows**: every command in `collectShows` exists. `show
  running-config` starts with `Building configuration...` and `Current
  configuration : N bytes`. `show ephone registered` with no phones
  says `No ephone in specified type/condition.`
- **T1 defaults** (not printed in the config): framing ESF, line code
  B8ZS, clock source line.

When recorded, cme00 was on the bench: up 31 minutes, both T1s down
(loss of signal) and no phone registered. `network-clock-select` names
T1 0/0/1, not 0/0/0, which has the PRI; with both down it runs on the
backplane clock.

**Console syslog** (solved, segment 24). IOS prints syslog
messages on the console as `\r\n` + message, straight after the prompt,
without a line break after it and without drawing the prompt again, and
seconds late: the messages from leaving configuration mode arrived after
`show inventory`. The prompt was then not the last line and the command
waited for its deadline. `terminal no monitor` does not cover the
console. The client now cuts the messages out of the stream
(`console_log.go`), which needs no change to the router; `logging
synchronous` on `line con 0` works too. A message in the middle of a
command's output can take part of a line with it, so `Show` sends the
command again.

VERIFY:

- **Failures**: collect the other CME ones (a duplicate MAC,
  `max-ephones` exceeded).
- **Confirmations**: whether any command the provider sends asks
  `[confirm]`; none has so far. Any that do need a bowden `Dialog` step.
- **Making phone changes take effect**: changing an `ephone` or
  `ephone-dn` does nothing until the phone reloads its config:
  `create cnf-files` in `telephony-service` (with `cnf-file perphone`),
  then `restart` (soft) or `reset` (hard) in the `ephone`. That is the
  `ios_ephone_reload` action's job. Which changes need a reset is still to VERIFY; see
  segment 9.
- **Voice hardware**: whether
  what `card type` prints when it needs a reload; whether
  `network-clock-select` takes effect at once.
- **Ordering**: a DN a button uses must be freed before it is removed.
  Terraform updates or destroys the ephone before destroying the DN it
  depends on; check this with a plan that moves a button and deletes
  the old DN in one apply.
- **Save**: `write memory` works on cme00 (2026-12-15, through
  `client.Save`); VERIFY `save_config` through Terraform.

## 3. Segments (one feature branch each)

0. `scaffold`: done.
1. `plan`: this section 1 (done).
2. `scaffold-fixups`: done. `legacy_ssh` defaults to true;
   `ssh_agent` and `private_key_file`; `password` optional with either.
   Tested against an in-process SSH server that takes only `ssh-rsa`
   client signatures. Password login works on cme00; key login is not
   tried there yet.
3. `collector`: done over SSH (`Collect`, `cmd/collect`, `cmd/scrub`,
   `fixtures/ios_cme00/`). The console is not recorded as a
   fixture. `Collect` (read-only, never
   `write memory`). Show commands: `show version`, `show running-config`,
   `show ip interface brief`, `show ip route`, `show ephone registered`,
   `show ephone`, `show voice port summary`, `show dial-peer voice
   summary`, `show controllers T1`, `show isdn status`,
   `show network-clocks`, `show voice dsp`, `show diag` (card types), `show telephony-service`, `show call application voice
   summary`, `show ntp associations`, `show users`. **Hardware step**,
   with permission: record cme00, review outside the repo, scrub
   (type 7, key hashes, serial number), commit as `fixtures/ios_cme00/`.
4. `config-parser`: done. `ParseRunningConfig` (`runningconfig.go`)
   reads the config into a tree that resources search with `Find` and
   `One`. It keeps every line; `TestRunningConfigLinesAccountedFor`
   holds the managed and left-alone lists and fails on a line in
   neither. Banners are handled but cme00 has none (VERIFY).
5. `data-version`: done, `ios_version`.
6. `hostname`: `ios_hostname` done. Run on cme00 through Terraform on
   2026-12-14 (adopt, rename, destroy, restore): the session follows the
   new prompt, and new SSH logins keep working with the same host key
   under the new name and after `no hostname`. VERIFY: whether `no
   hostname` leaves a `hostname Router` line or none (both are handled);
   SSH after a rename, a save and a reload; how a long name is cut short
   in the prompts.
7. `ephone-dn`: `ios_ephone_dn` done. Run on cme00 through Terraform on
   2026-12-14 (adopt, create, renumber, remove the name, destroy):
   `number X` replaces a number, a name with spaces is printed
   unquoted, and `no ephone-dn N` asks nothing. A tag over `max-dn`
   creates nothing and stays at `(config)#`, so the next line is the one
   rejected; the router says `dn 43 exceeds max-dn 42`, now in
   `failures`. Removing a DN a button uses is silent and takes it off
   the button; the next plan of the phone shows that.
8. `ephone`: `ios_ephone` done. Buttons are a set of `{button,
   dn_tag}`, ordinary lines only. Run on cme00 through Terraform on
   2026-12-14 with a made-up phone (create, add and swap buttons, new
   MAC address, destroy): `no button 1:20 2:21` and several buttons on
   one line are taken, `mac-address` replaces the old one, a new phone
   gets `device-security-mode none`, and `no ephone N` asks nothing.
   `button 3:41` without that DN is ignored with `dn 41 does not
   exist`, which the read-back turns into an error.
9. `action-ephone-reload`: `ios_ephone_reload` done. Run on cme00
   through Terraform on 2026-12-14 against ephone 7 (a 7911), by a
   trigger and by `-invoke`: `restart` took it out of service for about
   4 seconds and `reset` for about 47. The router answers `Creating CNF
   files...`, `restarting FCFB.FB10.BEC9` and `resetting ...`; the
   running config does not change. An ephone-dn's `name` is the caller
   ID other phones show; ephone 7's own screen kept showing the number
   after a restart. Its `label` does replace the number there, and a
   `restart` is enough for that. VERIFY: that a restart is enough for a
   changed number or button; a phone that is not registered, or
   in a call; `all`.
10. `dial-peer`: `ios_dial_peer_pots` and `ios_dial_peer_voip`. Both
    kinds share one range of tags: a tag of the other kind is an error,
    never changed or removed. Run on cme00 through Terraform on
    2026-12-15 (adopt four real ones, create, change, strip, destroy):
    `port`, `destination-pattern`, `session target` and `service`
    replace the old value; every setting goes with `no` and its whole
    line but two. `no forward-digits all` leaves `forward-digits 0`, so
    the default is set with `default forward-digits`. The service goes
    with `no service out-bound`, without its name; `no service` is for
    the one for incoming calls. An unknown `service` is taken without a
    word. `no dial-peer voice N pots` asks nothing.
    Later: `preference`, `incoming called-number`, `dtmf-relay`,
    `service` for incoming calls, `codec ... bytes`.
11. `voice-port`: `ios_voice_port` (FXS and PRI ports). Run on cme00
    through Terraform on 2026-12-15 (adopt 1/0/11 and the PRI's port;
    set, change, strip and destroy on 1/0/5): `description` and
    `connection plar` replace the old value, `no description` and `no
    connection plar N` remove them, nothing asks for confirmation. `show
    voice port 1/0/5` has the new mode and number at once, without
    `shutdown` and `no shutdown`; no phone was lifted to hear it. A port
    that is not there is an error before anything is sent. Later:
    `shutdown`, `caller-id`, `cptone`.
12. `voice-hardware`: `ios_card_type`, `ios_network_clock` and
    `ios_isdn_switch_type` written and tested offline. `ios_voice_card`
    waits until it has a setting to manage, such as `dspfarm`.
    `participate` is required, so that nobody drops a PRI's card off the
    clock by leaving it out. `ios_network_clock` ran on cme00 through
    Terraform on 2026-12-15: `no network-clock-select 8 T1 0/0/1`
    leaves `Backplane` as the only source in `show network-clocks`, and
    asks nothing. The owner wanted that kept (the line was left from
    testing a reference clock), so cme00 now differs from the fixture
    there. Setting a source and changing `participate` were not run.
    `ios_isdn_switch_type` ran there the same day (adopt, change,
    destroy): a new type replaces the old one, the PRI's own setting on
    its interface stays, and `no isdn switch-type` warns that it "will
    take full effect upon reload". VERIFY, only with a reload allowed,
    what `card type` and `no card type` answer, when the running config
    shows them, and whether either asks `[confirm]`.
13. `t1`: `ios_controller_t1` and `ios_isdn_interface`. Run on cme00
    through Terraform on 2026-12-15: 0/0/0 and its PRI adopted, and a
    trunk with its voice port and a dial peer made, changed and
    destroyed on 0/0/1. What the router does:
    - `framing esf`, `linecode b8zs` and `clock source line` are the
      defaults and not printed; `framing sf` is printed `SF`. `no
      cablelength` leaves `cablelength long 0db`.
    - `pri-group timeslots 1-2` makes `Serial0/0/1:23` (with the global
      switch type) and `voice-port 0/0/1:23`. Timeslot 24 is added by
      itself, and `5-3` is taken as `3,5`.
    - A second `pri-group` is refused: remove the first one first.
    - `no pri-group` is refused until `shutdown` in the voice port, dial
      peers or not. It then takes `port 0/0/1:23` off the dial peers
      without a word. The provider refuses to remove a PRI in use, and
      gives dial peers their port back when only the timeslots change.
    - Settings of the interface and the voice port do not survive that;
      the next apply restores them.
    - `no isdn switch-type X` in the interface returns the global one.
    Nothing asks for confirmation. VERIFY with a line that is up: that
    calls pass with `clock source internal`. Later: `channel-group`,
    `isdn protocol-emulate`, `isdn send-alerting`, `clock source line
    primary`.
14. `application`: `ios_application_service`. Run on cme00 on
    2026-12-15 (three real ones adopted, a temporary one created and
    removed through Terraform):
    - `service NAME URL` is refused with `% Invalid input` for a service
      that exists, even with the same URL. `no service NAME URL` and
      `service NAME URL` in one go gives it another script.
    - `no param` and `no paramspace` take the whole line.
    - A missing script is taken without a word. `param` may warn that
      the parameter "has not been registered"; it is set all the same.
    - Removing a service leaves `service NAME out-bound` in dial peers.
    - `service NAME` alone enters one that exists. Changing parameters,
      changing the script and removing parameters all work that way
      through Terraform, with clean plans after each.
15. `tftp-server`: `ios_tftp_server_file`. Run on cme00 through Terraform
    on 2026-12-15: two real lines adopted, and lines for files that do
    not exist made, changed and destroyed. What the router does:
    - A line without an alias matches the first line for the file,
      whatever its alias: adding one replaces the other, without a
      word. The provider refuses to mix them. Different aliases get along, and
      the file's own name will do as an alias.
    - One alias for two files is refused ("already being used").
    - A missing file is taken with a warning, which the provider passes
      on. `flash:a` and `flash:/a` are two files.
    - `no tftp-server FILE alias X` removes the first line for the file,
      whatever alias it names. To remove another, the provider removes
      the lines before it as well and puts them back.
16. `telephony-service`: `ios_telephony_service`. Run on cme00 through
    Terraform on 2026-12-15: adopted, and `system message`, `time-zone`,
    `max-conferences ... gain` and `transfer-system` changed and put
    back. Each replaces the old value without a word. A setting left out
    of the configuration is never touched, so there is no way to remove
    one. A limit below a tag in use, and a destroy while there are
    ephones or ephone-dns, are refused before anything is sent.
    Not tried, since the phones depend on it: `max-ephones`, `max-dn`,
    `ip source-address`, `cnf-file`, and `no telephony-service`, which
    needs a router without phones (VERIFY whether it asks `[confirm]`).
    Later: `moh`, `voicemail`, `dialplan-pattern`, `web admin`, `date-format`.
17. `voice-service-voip`: `ios_voice_service_voip`. Run on cme00 through
    Terraform on 2026-12-15: adopted, and one host added to the trusted
    list and removed again; nothing asks for confirmation.
    VERIFY: how a trusted network is printed (`ipv4 A MASK` is from
    Cisco documentation), removing the last entry of the list,
    `allow-connections`, changing and removing a `bind`, and so the
    destroy. Later: `ip address trusted authenticate`, `fax protocol`,
    `sip` > `registrar server`.
18. `data-voice-ports`: done, `ios_voice_ports`. `data-ephones`:
    done, `ios_ephones`, from `show ephone summary`. All three data
    sources were read from cme00 through Terraform on 2026-12-14, with
    ephone 7 (a 7911) registered and then unplugged (`DECEASED`).
19. `interface`, `static-route`, `ntp`, `domain-name`: the generic
    resources. Run on cme00 through Terraform on 2026-12-15: the existing
    settings adopted; a route added, given a distance and a name, put
    back and removed (a line for the same network and next hop replaces
    the one before, name included); an NTP server added and removed; the
    description, address, speed and duplex of FastEthernet0/1 set and,
    by a destroy, cleared, all while it was shut down.
    `ios_interface` refuses to remove, change or shut down the address
    the provider connects to. That is tested offline only, on purpose.
    The domain name was changed, removed and put back the same day, with
    a new SSH login after each step.
    VERIFY: `no shutdown`, an NTP server by name,
    speed and duplex on a port with a link, `none` and the destroy on an
    interface with secondary addresses.
20. `user`, `management-services`: `ios_user` and
    `ios_management_services`. Run on cme00 through Terraform on
    2026-12-15: a user added with a type 5 secret (salt of four
    characters), its privilege changed with a line of its own (the secret
    stays) and the user removed; the SSH time-out changed and put back.
    cme00 removes a user without asking; the client answers the
    `[confirm]` other releases are said to show, offline only.
    `ios_user` refuses to remove or lower the provider's own account,
    tested offline only, on purpose.
    VERIFY: changing a secret, type 8 and 9 hashes, other salt lengths,
    a secret for a user with a password (refused here, unsent), the other
    management settings and the defaults of the SSH ones.
21. `release-prep`: README, examples, `make docs`, CHANGELOG `v0.1.0`.
22. `logging`: `ios_logging`, one resource so that a discriminator is made
    before what uses it and removed after. Run on cme00 through Terraform
    on 2026-12-15: adopted; a discriminator made, its severity changed
    (the new line replaces the old value) and removed; the monitor moved
    to it and back, turned off and on again.
    VERIFY: whether a discriminator sent again without one of its parts
    loses that part, and changing one that is in use; whether `logging
    buffered N` keeps an earlier discriminator (the provider sends the
    `no` first); any change to the buffer, the files and the console;
    what a default `logging buffered` prints. Later: `logging host`,
    `logging trap`, `service timestamps`.
23. `ssh-pubkey`: `ios_ssh_pubkey`, one resource per key. A key is given in
    OpenSSH format and sent as `key-hash ssh-rsa` and the MD5 of the key
    blob in capitals. Run on cme00 through Terraform on 2026-12-16 (UTC):
    two keys added to a temporary user and removed, and a login with one
    of them and no password. `end` is enough to keep a key.
    The router keeps an empty `username` in the chain after the last key
    goes, and after the account goes. `no username` in the chain removes
    it, but the provider never sends that: outside the chain it removes
    the account.
    VERIFY: a key for a user that does not exist, more than two keys for
    a user, and whether the keys of a removed account stay and work
    again when it is made anew.

24. `serial`: `serial_device` and `serial_baud`, the provider over the
    console. Log messages are cut out of the stream, every wait has a
    limit (a serial line does not say that the router is gone), and a
    session that fails after the login is logged out. Tested offline:
    the two recordings from cme00 that stopped at a message now read on.
    Tested on cme00 at 115200 baud (2026-12-15): a plan, and a
    description set and removed through Terraform, after which the
    running config was as before. The message from leaving configuration
    mode comes some seconds later, in the middle of a later `show
    running-config`, which was sent again and then read whole.
    VERIFY: a message in the middle of a command's echo, a refused
    `enable`, and a console at 9600 baud.

25. `aaa-lines`: `ios_aaa` and `ios_line`. Run on cme00 through Terraform
    on 2026-12-16 (UTC): two lists added and removed, and `line vty 0 4`
    set to use them from the console, with an SSH login at 15 all along;
    `exec-timeout` and `logging synchronous` of `line con 0` from SSH. The
    running config was as before afterwards. `no aaa authentication login
    NAME` and `no aaa authorization exec NAME` need no methods, and
    defaults disappear from the running config. With a `local` exec list
    the user's privilege counts, not the line's `privilege level 1`.
    VERIFY: that sending a list again replaces it, the order IOS shows
    protocols of `transport input` in, and turning `aaa new-model` on.
    The other rules in `access.go` are from Cisco documentation.

26. `services`: `ios_services`, `ios_scheduler`, `ios_pki_token` and the
    `ios_create_cnf_files` action. Run on cme00 through Terraform on
    2026-12-16 (UTC): debug time stamps changed, turned off and put back;
    the token timeout changed, removed and put back; the scheduler line
    removed and put back; the action run once. The running config was as
    before afterwards. A new `service timestamps` line replaces the old
    one; off shows as `no service timestamps debug uptime`. `no scheduler
    allocate` shows as just that: it is off, not a default. cme00 refuses
    `scheduler allocate 4000 1000`: its `?` gives 20000 to 60000 and 1000
    to 8000, narrower than Cisco documentation, so the provider checks
    the widest range and leaves the rest to the router.
    VERIFY: changing the scheduler values, the range of the token
    timeout, which is from Cisco documentation, and turning `service
    password-encryption` off.

27. `second-router`: what the config of another router, a 2821 with two
    PRIs towards PBXes, needed. Its whole config was imported offline
    and applied back without a change.
    - `ios_voice_translation_rule`, `ios_voice_translation_profile` and
      `ios_voice_class_codec`, the same code underneath. Run on cme00
      through Terraform on 2026-12-16 (UTC), with nothing using them:
      made, changed and removed, and the running config was as before. A
      `rule` line replaces the one with its number, `no rule N` needs no
      more, and two codecs swap places when both go first. Nothing is
      answered.
    - `ios_isdn_interface`: `protocol_emulate`, `calling_name`,
      `negotiate_bchan`, `description`. `ios_interface`: an address from
      DHCP, which the guard looks up in `show ip interface brief`.
      `ios_voice_service_voip`: `fax_protocol`. `ios_voice_port`:
      `output_attenuation`. Dial peers: translation profiles, `huntstop`
      and `voice_class_codec`. `ios_enable_secret`. Tested offline only.
    VERIFY: all of those on a router. In particular whether `isdn
    protocol-emulate` needs the interface shut down, that a fixed address
    replaces `ip address dhcp`, whether a dial peer takes a codec class
    while it has a codec, and what removing a rule, profile or class in
    use answers.
    Recorded on a 3825, 15.0(1)M4: removing any of the three in use is
    taken without a word. A codec class goes from the dial peers that
    name it too; references to a rule or profile stay behind.

## 4. Hardware requests

Each is a request to the owner, never run unprompted:

1. Record an SSH session: login, `enable`, pager, prompts (read-only).
2. Run the collector's show commands (read-only).
3. Anything that changes config, stating the exact commands first.
