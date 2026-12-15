# terraform-provider-ios

A Terraform provider for Cisco IOS routers, driven over SSH with
[bowden](https://github.com/the-maldridge/bowden). Early development: there are no
resources yet. See `PLAN.md` for scope and `AGENTS.md` for contributor rules.

Data sources:

- `ios_ephones`: phones, their addresses and whether they are registered.
- `ios_version`: software release, model and serial number.
- `ios_voice_ports`: voice ports, their signalling type and state.
