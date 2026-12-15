# terraform-provider-ios

A Terraform provider for Cisco IOS routers, driven over SSH with
[bowden](https://github.com/the-maldridge/bowden). Early development. See `PLAN.md` for scope and `AGENTS.md` for contributor rules.

Resources:

- `ios_ephone`: a phone, its MAC address, model and buttons.
- `ios_ephone_dn`: an extension of CME, its number and name.
- `ios_hostname`: the router's hostname.

Data sources:

- `ios_ephones`: phones, their addresses and whether they are registered.
- `ios_version`: software release, model and serial number.
- `ios_voice_ports`: voice ports, their signalling type and state.
