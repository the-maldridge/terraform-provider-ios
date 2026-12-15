package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/the-maldridge/bowden"
	"github.com/the-maldridge/bowden/transcript"
)

// CollectOptions names the configuration contexts the collection enters
// and leaves, to record their prompts. Each must already exist on the
// router: IOS creates what it is asked to enter ("ephone-dn 5",
// "telephony-service", "interface Loopback1"), so an empty field is
// skipped rather than given a default that might not exist.
type CollectOptions struct {
	// Interface is an interface, such as "FastEthernet0/0".
	Interface string
	// Controller is a controller, such as "T1 0/0/0".
	Controller string
	// VoicePort is a voice port, such as "1/0/0".
	VoicePort string
	// DialPeer is a dial peer's tag and type, such as "7830 pots".
	DialPeer string
	// EphoneDN and Ephone are tags, such as "1".
	EphoneDN string
	Ephone   string
	// TelephonyService enters "telephony-service" (CME).
	TelephonyService bool
	// VoiceServiceVoIP enters "voice service voip" and its "sip".
	VoiceServiceVoIP bool
}

// contexts are the configuration lines that enter each context o names,
// with the depth each one reaches, in the order they are visited.
func (o CollectOptions) contexts() [][]string {
	var out [][]string
	add := func(lines ...string) { out = append(out, lines) }
	if o.Interface != "" {
		add("interface " + o.Interface)
	}
	if o.Controller != "" {
		add("controller " + o.Controller)
	}
	if o.VoicePort != "" {
		add("voice-port " + o.VoicePort)
	}
	if o.DialPeer != "" {
		add("dial-peer voice " + o.DialPeer)
	}
	if o.EphoneDN != "" {
		add("ephone-dn " + o.EphoneDN)
	}
	if o.Ephone != "" {
		add("ephone " + o.Ephone)
	}
	if o.TelephonyService {
		add("telephony-service")
	}
	if o.VoiceServiceVoIP {
		add("voice service voip", "sip")
	}
	return out
}

// collectFields ties each option to its transcript header key, so a
// recording names the contexts it visited and its replay visits the
// same ones.
func (o *CollectOptions) collectFields() []struct {
	key string
	s   *string
	b   *bool
} {
	type f = struct {
		key string
		s   *string
		b   *bool
	}
	return []f{
		{key: "collect.interface", s: &o.Interface},
		{key: "collect.controller", s: &o.Controller},
		{key: "collect.voice-port", s: &o.VoicePort},
		{key: "collect.dial-peer", s: &o.DialPeer},
		{key: "collect.ephone-dn", s: &o.EphoneDN},
		{key: "collect.ephone", s: &o.Ephone},
		{key: "collect.telephony-service", b: &o.TelephonyService},
		{key: "collect.voice-service-voip", b: &o.VoiceServiceVoIP},
	}
}

// Header returns the transcript header fields recording o; options
// left empty are left out.
func (o CollectOptions) Header() []transcript.Field {
	var out []transcript.Field
	for _, f := range o.collectFields() {
		switch {
		case f.s != nil && *f.s != "":
			out = append(out, transcript.Field{Key: f.key, Value: *f.s})
		case f.b != nil && *f.b:
			out = append(out, transcript.Field{Key: f.key, Value: "true"})
		}
	}
	return out
}

// CollectOptionsFromFixture reads the options a recording was made
// with from its header.
func CollectOptionsFromFixture(path string) (CollectOptions, error) {
	var o CollectOptions
	f, err := os.Open(path)
	if err != nil {
		return o, fmt.Errorf("ios: reading fixture: %w", err)
	}
	defer f.Close()
	tr, err := transcript.Decode(f)
	if err != nil {
		return o, fmt.Errorf("ios: reading fixture %s: %w", path, err)
	}
	for _, field := range o.collectFields() {
		v, ok := tr.Get(field.key)
		switch {
		case !ok:
		case field.s != nil:
			*field.s = v
		default:
			*field.b = v == "true"
		}
	}
	return o, nil
}

// Collection is what Collect captured: files by path relative to the
// fixture directory, and the error of each section that failed.
type Collection struct {
	Files  map[string]string
	Errors []error
}

// collectShows are the show commands Collect captures, by file name
// under shows/. A router that does not know one (no CME, no T1 card)
// is not a failed collection: see show.
var collectShows = [][2]string{
	{"show_clock", "show clock"},
	{"show_users", "show users"},
	{"show_inventory", "show inventory"},
	{"show_diag", "show diag"},
	{"show_ip_interface_brief", "show ip interface brief"},
	{"show_interfaces", "show interfaces"},
	{"show_ip_route", "show ip route"},
	{"show_ip_ssh", "show ip ssh"},
	{"show_ntp_associations", "show ntp associations"},
	{"show_controllers_t1", "show controllers T1"},
	{"show_isdn_status", "show isdn status"},
	{"show_network_clocks", "show network-clocks"},
	{"show_voice_dsp", "show voice dsp"},
	{"show_voice_port_summary", "show voice port summary"},
	{"show_dial_peer_voice_summary", "show dial-peer voice summary"},
	{"show_call_application_voice_summary", "show call application voice summary"},
	{"show_telephony_service", "show telephony-service"},
	{"show_telephony_service_tftp_bindings", "show telephony-service tftp-bindings"},
	{"show_ephone_dn_summary", "show ephone-dn summary"},
	{"show_ephone_summary", "show ephone summary"},
	{"show_ephone_registered", "show ephone registered"},
}

// Collect runs the fixture collection on an open session: the sequence
// cmd/collect records and the fixture replay tests replay. Sharing it
// keeps the two in step; any change here needs the fixtures
// re-captured.
//
// Each section is marked with a note in the recording, so a replay that
// goes wrong names the section. A failed section is recorded and the
// next one runs, unless the session itself has failed.
//
// Each section probes the prompt where it starts and ends, to check the
// session is where it should be. The probes are part of the recording,
// so removing one means re-capturing.
//
// The router is left as found: contexts are only entered and left, the
// rejected commands change nothing, and nothing is saved ("write
// memory" would also save whatever else is unsaved on the router).
func Collect(ctx context.Context, cl *Client, o CollectOptions) Collection {
	c := &collection{ctx: ctx, cl: cl, Collection: Collection{Files: map[string]string{}}}
	for _, s := range []struct {
		name string
		run  func() error
	}{
		{"version", func() error { return c.show("show_version.txt", "show version") }},
		{"modes", func() error { return c.modes(o) }},
		{"error_strings", c.errorStrings},
		{"running_config", func() error { return c.show("running_config.cfg", "show running-config") }},
		{"shows", func() error {
			var errs []error
			for _, s := range collectShows {
				errs = append(errs, c.show("shows/"+s[0]+".txt", s[1]))
			}
			return errors.Join(errs...)
		}},
	} {
		cl.Note("section " + s.name)
		if err := s.run(); err != nil {
			c.Errors = append(c.Errors, fmt.Errorf("%s: %w", s.name, err))
		}
		if err := cl.s.Err(); err != nil {
			c.Errors = append(c.Errors, fmt.Errorf("session failed during %s, stopping: %w", s.name, err))
			break
		}
	}
	return c.Collection
}

type collection struct {
	Collection
	rejected strings.Builder
	ctx      context.Context
	cl       *Client
}

func (c *collection) show(file, cmd string) error {
	out, err := c.cl.Show(c.ctx, cmd)
	var rej *bowden.RejectedError
	if errors.As(err, &rej) && strings.HasPrefix(file, "shows/") {
		// This router does not know the command (no CME, no T1 card,
		// another release's spelling). Keep what it said, in
		// rejected.log, so the spelling can be fixed from the
		// recording; it does not fail the collection.
		c.rejected.WriteString("=== " + cmd + " ===\n" + out + "\n")
		c.Files["rejected.log"] = c.rejected.String()
		return nil
	}
	if err != nil {
		return err
	}
	c.Files[file] = out
	return nil
}

// probe reads a fresh prompt and checks it belongs to mode.
func (c *collection) probe(mode string) (string, error) {
	p, err := c.cl.Prompt(c.ctx)
	if err != nil {
		return "", err
	}
	if got := c.cl.s.Mode(); got != mode {
		return p, fmt.Errorf("prompt %q is %s, want %s", p, got, mode)
	}
	return p, nil
}

// modes records the prompt of privileged exec, configuration mode and
// each context o names in prompts.log. Each context is entered from
// "(config)" and left with one "exit" per line that entered it.
func (c *collection) modes(o CollectOptions) error {
	var b strings.Builder
	defer func() { c.Files["prompts.log"] = b.String() }()
	p, err := c.probe(ModePrivileged)
	if err != nil {
		return err
	}
	fmt.Fprintf(&b, "%s: %q\n", ModePrivileged, p)
	if err := c.cl.Enter(c.ctx, ModeConfig); err != nil {
		return err
	}
	if p, err = c.probe(ModeConfig); err != nil {
		return err
	}
	fmt.Fprintf(&b, "%s: %q\n", ModeConfig, p)
	for _, lines := range o.contexts() {
		for _, line := range lines {
			if _, err := c.cl.Send(c.ctx, ModeConfig, line); err != nil {
				return err
			}
			if p, err = c.probe(ModeConfig); err != nil {
				return err
			}
			fmt.Fprintf(&b, "%s: %q\n", line, p)
		}
		for range lines {
			if _, err := c.cl.Send(c.ctx, ModeConfig, "exit"); err != nil {
				return err
			}
		}
		if p, err = c.probe(ModeConfig); err != nil {
			return err
		}
		if !strings.HasSuffix(p, "(config)#") {
			return fmt.Errorf("leaving %q ended at %q, not (config)", lines[0], p)
		}
	}
	return c.cl.Enter(c.ctx, ModePrivileged)
}

// errorStrings captures the router's rejections in errors.log. Each
// command must be rejected: one that is accepted means a failure string
// is missing from the platform, or the router changed. None of them
// can change anything if accepted: they name commands, interfaces and
// tags that cannot exist.
func (c *collection) errorStrings() error {
	var b strings.Builder
	var errs []error
	reject := func(mode, label, cmd string) {
		out, err := c.cl.Send(c.ctx, mode, cmd)
		var rej *bowden.RejectedError
		switch {
		case errors.As(err, &rej):
		case err != nil:
			errs = append(errs, err)
		default:
			errs = append(errs, fmt.Errorf("%q was not rejected: %q", cmd, out))
		}
		fmt.Fprintf(&b, "=== %s ===\n%s\n", label, out)
	}
	defer func() { c.Files["errors.log"] = b.String() }()
	reject(ModePrivileged, "unknown_command", "show badcommand123")
	reject(ModePrivileged, "incomplete_command", "show running-config interface")
	reject(ModePrivileged, "ambiguous_command", "show c")
	reject(ModePrivileged, "bad_interface", "show interfaces FastEthernet9/9")
	if _, err := c.probe(ModePrivileged); err != nil {
		return errors.Join(append(errs, err)...)
	}
	if err := c.cl.Enter(c.ctx, ModeConfig); err != nil {
		return errors.Join(append(errs, err)...)
	}
	reject(ModeConfig, "config_unknown_command", "badcommand123")
	reject(ModeConfig, "config_unknown_interface", "interface FastEthernet9/9")
	if _, err := c.probe(ModeConfig); err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, c.cl.Enter(c.ctx, ModePrivileged))
	return errors.Join(errs...)
}
