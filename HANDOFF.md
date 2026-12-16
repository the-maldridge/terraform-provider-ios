# Handoff: state of the work, and how to resume

Written 2026-12-15, when the work moved to another machine. Read this,
`AGENTS.md` and `PLAN.md`; delete this file when it stops being useful.
Everything the provider needs is committed here. What is *not* in this
repository is listed under "Bring along".

## Rules from the owner

`AGENTS.md` has the rules on hardware, secrets, git and releases. Beyond
those:

- Commit each finished piece without asking, in the format of the other
  providers (short imperative subject, changelog, docs and example in the
  same commit). That covers local commits and fast-forwarding `master`,
  not pushing, tagging or releasing.
- cme00 is a lab router without real traffic (as of 2026-12-15). Still say
  which commands a test sends, and ask. Each approval was for one test;
  none is open.
- Dial peers of the two kinds are separate resources, and reloading phones
  is an action. SSH keys are given in OpenSSH format.

## Bring along

- **Git settings do not travel with a clone.** Set them again:
  `git config merge.ff only`, `git config pull.ff only`, and put `/vendor/`
  and `/.scratch/` in `.git/info/exclude`.
- **`~/tftp/DLLSTXPO01T`**, the config of the second router. It holds
  secrets: copy it privately (mode 0600) and never commit it. The next
  task needs it.
- **`~/src/fleet_config/terraform/net-a/cme00`**, the workspace to model
  the next one on. It is **not committed** there, and
  `phones.auto.tfvars` is ignored by git, so it needs copying even after
  a commit.
- Nothing else. The raw captures in `/tmp/ios_cme00*` and
  `~/tftp/cme00-confg` hold secrets, and the scrubbed recording in
  `fixtures/ios_cme00/` replaces them.

## Setting up

Go as in `go.mod`, and Terraform 1.14 or later (1.17.2 was used).

```sh
make fmt vet test
make install
```

Then add this line to `dev_overrides` in `~/.terraformrc`, with the path
of that machine's Go binaries:

```hcl
"the-maldridge/ios" = "/home/USER/go/bin"
```

The provider is not in a registry, so skip `terraform init` in a workspace
that uses nothing else. `IOS_USERNAME` and `IOS_PASSWORD` come from the
environment.

## Where things stand

- All the resources in `README.md` are done and on `master`. `PLAN.md`
  section 3 says for each what ran on cme00, and lists what is still
  unproven as `VERIFY`.
- The cme00 workspace covers that whole router except the account's
  password. Its last read-only plan was 107 to import and nothing to
  change. It has never been applied. The provider has gained settings
  since (segment 27); cme00 has none of those lines, and the workspace
  still validates.
- The config of DLLSTXPO01T (2821, IOS 15.1) was imported offline, every
  object but the SSH keys, and applied back with nothing to send.
  **Nothing has ever connected to that router.**

## Next: a workspace for DLLSTXPO01T

Agreed as the next step: next to cme00's in
`~/src/fleet_config/terraform/net-a/`, written from the config file
without contacting the router. Leave it uncommitted for the owner to look
at, as cme00's was.

Follow cme00's layout: one file per subject (`router.tf`, `access.tf`,
`logging.tf`, `trunks.tf`, `voip.tf`, `ssh_keys.tf`), `imports.tf` with an
`import` block for each object, `save_config = false`. There are no
phones, so no `phones.tf` or `vars.tf`.

- The management interface gets its address from DHCP, so the config does
  not say which `host` to use. Ask.
- Set `protocol_emulate`, `calling_name` and `negotiate_bchan` on both
  PRIs. Changing the timeslots of a T1 makes its interface anew, and only
  what the workspace says comes back.
- Say in a comment at the top of `router.tf` what is not covered.
- The config has SSH keys as hashes only. `ios_ssh_pubkey` wants the keys.
  Both are the ones in the cme00 workspace's `ssh_keys.tf`.
- Write what the router has, so that the first plan changes nothing.
  Suggest improvements to the login and enable settings to the owner
  instead of slipping them in: read those sections of the config with
  care.
- `ios_enable_secret` would be a change, not an import, and needs a hash
  from the owner.
- Check it offline first. This is how the config was checked: a temporary
  test in `internal/provider` that serves the file through `fakeRouter`
  and `newTestServer`, calls `tryRead` for every object and `tryApply`
  with what came back, and looks at `f.config`, which must stay empty.
  Delete it afterwards. Then `terraform validate`.
- The first plan against the router only reads, and still needs the
  owner's permission.

## After that, when the owner says so

- Release preparation for v0.1.0 (segment 21): no push, no tag.
- The untested settings of segment 27 on a router.
- `ios_card_type` on hardware, which needs a reload.
- Logging hosts.
