# Fixture collector (`cmd/collect`)

Records a session with a live Cisco IOS router, for the replay tests
and for writing parsers. **It talks to real hardware: run it only with
the owner's permission, against a router they name.**

Output:

- `session.transcript`: every byte in both directions, as a bowden
  transcript. `TestFixtureReplay` replays every one under `fixtures/`.
  Each section of the run is marked with an `N` event, and the header
  names the contexts visited (`@collect.*`), so the replay visits the
  same ones. Passwords never appear: SSH authenticates before the shell
  starts, and the console and enable passwords are written as secrets.
- `prompts.log`: the prompt of privileged exec, configuration mode and
  each context visited.
- `errors.log`: the router's answer to deliberately bad commands (the
  source of the platform's failure strings).
- `rejected.log`: show commands this router does not know, with what it
  said. Not a failure.
- `show_version.txt`, `running_config.cfg`, `shows/*.txt`: command output.
- `summary.txt`: run status and file listing.

The run is `client.Collect`. The session opens exactly as the provider
opens it, so the login (with `enable`, if the login lands in user
exec) and `terminal length 0` / `terminal width 511` are recorded.

## Usage

Over SSH:

```sh
export IOS_HOST=172.16.34.5
export IOS_USERNAME=...
export IOS_SSH_AGENT=true            # or IOS_PRIVATE_KEY_FILE=..., or IOS_PASSWORD=...
export IOS_OUT=/tmp/ios_cme00        # required; outside the repository

# The contexts to visit; each must exist (IOS creates what it is asked
# to enter). These exist on cme00:
export IOS_COLLECT_INTERFACE=FastEthernet0/0
export IOS_COLLECT_CONTROLLER="T1 0/0/0"
export IOS_COLLECT_VOICE_PORT=1/0/0
export IOS_COLLECT_DIAL_PEER="7830 pots"
export IOS_COLLECT_EPHONE_DN=1
export IOS_COLLECT_EPHONE=1
export IOS_COLLECT_TELEPHONY_SERVICE=true
export IOS_COLLECT_VOICE_SERVICE_VOIP=true

go run ./cmd/collect
```

Over the console instead, set the port and its speed in place of
`IOS_HOST`. The console logs in in-band, so it needs `IOS_PASSWORD`;
keys do not apply:

```sh
export IOS_SERIAL_DEVICE=/dev/serial/by-id/usb-FTDI_FT232R_USB_UART_A9C6DNWS-if00-port0
export IOS_SERIAL_BAUD=115200        # cme00's "line con 0" speed; IOS default 9600
export IOS_PASSWORD=...
```

The username is typed on the console, so it appears in the transcript
(and its `@username` header, which the replay needs). Close any
terminal program on the port first. IOS prints syslog messages on the
console as they happen; one landing mid-command shows in the recording.

The host key must already be in known_hosts
(`ssh-keyscan -t rsa <host> >> ~/.ssh/known_hosts`). Legacy SSH
algorithms (ssh-rsa, SHA-1 key exchanges, CBC ciphers) are on by
default, because IOS 15 needs them; `IOS_LEGACY_SSH=false` turns them
off.

## Scrubbing

Write outside the repository and review the output before copying it
to `fixtures/ios_<name>/` (`fixtures/ios_<name>_console/` for a console
recording). Replace every secret first, with `cmd/scrub` (never edit a
transcript by hand):

```sh
cat > /tmp/ios_cme00.pairs <<'PAIRS'
# OLD => NEW, one per line; same shape as the original.
<type 7 string> => 0000000000000000000000
<key-hash fingerprint> => 00000000000000000000000000000000
<chassis serial number> => FTX0000A000
PAIRS
go run ./cmd/scrub -pairs /tmp/ios_cme00.pairs /tmp/ios_cme00
```

Look for: type 7 strings (`password 7`, `key 7`), `secret` hashes,
`key-hash` fingerprints, SNMP communities, and serial numbers (`license
udi`, `show version`'s "Processor board ID", `show inventory`, `show
diag`). `TestFixturesHoldNoSecrets` fails on any hash, type 7 string,
key fingerprint or community left in `fixtures/`; it cannot know serial
numbers, so check those by eye.

## What it sends

Read-only `show` commands (see `collectShows` in
`internal/client/collect.go`), plus:

- `show badcommand123`, `show running-config interface`, `show c`,
  `show interfaces FastEthernet9/9`: rejected, to capture failure
  strings.
- `configure terminal`, then each context named above entered and left
  with `exit` (`voice service voip` and `sip`: two `exit`s), with no
  configuration lines; `badcommand123` and `interface FastEthernet9/9`,
  rejected; `end`.

The collector never runs `write memory` or `copy`, so unsaved changes
on the router stay unsaved. `TestCollect` checks the list above is all
it sends.
