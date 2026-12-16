package provider

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// emulateAccess takes AAA lists and the settings of lines as IOS does:
// one line per list and per setting, and none for a default.
func emulateAccess(f *fakeRouter) {
	defaults := []string{" login authentication default", " authorization exec default", " privilege level 1", " exec-timeout 10 0", " speed 9600"}
	settings := regexp.MustCompile(`^ (login authentication|authorization exec|privilege level|exec-timeout|transport input|speed|logging synchronous)`)
	list := regexp.MustCompile(`^aaa (authentication login|authorization exec) \S+`)
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		at := -1
		for _, line := range strings.Split(input, "\n") {
			plain, no := strings.CutPrefix(line, "no ")
			switch {
			case strings.HasPrefix(line, "line "):
				at = slices.Index(lines, line)
			case strings.HasPrefix(plain, "aaa "):
				head := list.FindString(plain)
				if head == "" {
					head = plain
				}
				lines = slices.DeleteFunc(lines, func(l string) bool { return l == head || strings.HasPrefix(l, head+" ") })
				if !no {
					lines = slices.Insert(lines, 1, plain+" ")
				}
			default:
				head := settings.FindString(" " + plain)
				for i := at + 1; strings.HasPrefix(lines[i], " "); i++ {
					if strings.HasPrefix(lines[i], head) {
						lines = slices.Delete(lines, i, i+1)
						break
					}
				}
				if !no && !slices.Contains(defaults, " "+line) {
					lines = slices.Insert(lines, at+1, " "+line)
				}
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}

// methods builds a map of method lists.
func methods(m map[string][]string) map[string]tftypes.Value {
	list := tftypes.List{ElementType: tftypes.String}
	out := map[string]tftypes.Value{}
	for name, ms := range m {
		var vals []tftypes.Value
		for _, v := range ms {
			vals = append(vals, tftypes.NewValue(tftypes.String, v))
		}
		out[name] = tftypes.NewValue(list, vals)
	}
	return out
}

func words(ws ...string) []tftypes.Value {
	var vals []tftypes.Value
	for _, w := range ws {
		vals = append(vals, tftypes.NewValue(tftypes.String, w))
	}
	return vals
}

// accessServer is a provider that can log in to cme00, over SSH or the
// console.
func accessServer(t *testing.T, f *fakeRouter, extra map[string]string) *testServer {
	t.Helper()
	emulateAccess(f)
	config := map[string]string{"host": "fake", "username": "maldridge", "password": "p"}
	if extra["serial_device"] != "" {
		delete(config, "host")
	}
	maps.Copy(config, extra)
	return newTestServerAs(t, f, config)
}

func TestAAAResource(t *testing.T) {
	const typ = "ios_aaa"
	f := cme00Router(t)
	ts := accessServer(t, f, nil)
	console, exec := methods(map[string][]string{"console": {"local"}}), methods(map[string][]string{"default": {"local", "none"}})
	wantAttrs(t, "imported", ts.read(typ, "anything"), map[string]any{"id": "aaa", "authentication_login": console, "authorization_exec": exec, "authorization_console": true})
	state := ts.apply(typ, nil, map[string]any{"authentication_login": console, "authorization_exec": exec, "authorization_console": true})
	wantSent(t, f)
	base := map[string]any{"authentication_login": console, "authorization_exec": exec, "authorization_console": true}

	more := methods(map[string][]string{"console": {"local"}, "ops": {"group tacacs+", "local"}})
	state = ts.apply(typ, state, overlaid(base, map[string]any{"authentication_login": more}))
	wantSent(t, f, "aaa authentication login ops group tacacs+ local")
	wantAttrs(t, "more", ts.refresh(typ, state), map[string]any{"authentication_login": more, "authorization_exec": exec, "authorization_console": true})
	f.config = nil
	state = ts.apply(typ, state, base)
	wantSent(t, f, "no aaa authentication login ops")

	f.config = nil
	for what, tc := range map[string]struct {
		config map[string]any
		text   string
	}{
		"a list in use":        {map[string]any{"authentication_login": methods(nil)}, `line con 0 uses the login list "console"`},
		"default to a server":  {map[string]any{"authentication_login": methods(map[string][]string{"console": {"local"}, "default": {"group tacacs+", "local"}})}, "could lock the provider out"},
		"privilege from a one": {map[string]any{"authorization_exec": methods(map[string][]string{"default": {"group tacacs+"}})}, "could lock the provider out"},
	} {
		_, diags := ts.tryApply(typ, state, overlaid(base, tc.config))
		wantError(t, what, diags, tc.text)
	}
	f.config = nil
	ts.apply(typ, state, nil)
	if len(f.config) != 1 || !strings.HasSuffix(f.config[0], "no aaa new-model") {
		t.Errorf("destroy sent %q", f.config)
	}

	// The console depends on what the terminals do not.
	f = cme00Router(t)
	ts = accessServer(t, f, map[string]string{"serial_device": "/dev/ttyS9"})
	_, diags := ts.tryApply(typ, nil, overlaid(base, map[string]any{"authorization_console": false}))
	wantError(t, "console without authorization", diags, "on line con 0: the provider would get privilege 1")
	wantSent(t, f)
	ts.apply(typ, nil, overlaid(base, map[string]any{"authentication_login": methods(map[string][]string{"console": {"local"}, "default": {"group tacacs+", "local"}})}))
	wantSent(t, f, "aaa authentication login default group tacacs+ local")
}

// Turning AAA on takes away what a line without it goes by.
func TestAAAResourceTurnOn(t *testing.T) {
	const typ = "ios_aaa"
	const config = "!\nusername maldridge privilege 15 password 0 x\nline con 0\nline vty 0 4\n login local\n transport input ssh\nend\n"
	f := &fakeRouter{shows: map[string]string{"show running-config": config}}
	ts := accessServer(t, f, nil)
	if got := ts.read(typ, "aaa"); got != nil {
		t.Errorf("AAA is off, read %v", got)
	}
	_, diags := ts.tryApply(typ, nil, map[string]any{})
	wantError(t, "no exec list", diags, "would get privilege 1")
	_, diags = ts.tryApply("ios_line", nil, map[string]any{"line": "con 0", "login_authentication": "x"})
	wantError(t, "a list without AAA", diags, "only with AAA")
	wantSent(t, f)
	exec := methods(map[string][]string{"default": {"local"}})
	state := ts.apply(typ, nil, map[string]any{"authorization_exec": exec})
	wantSent(t, f, "aaa new-model\naaa authorization exec default local")
	wantAttrs(t, "on", ts.refresh(typ, state), map[string]any{"authentication_login": methods(nil), "authorization_exec": exec, "authorization_console": false})
}

func TestLineResource(t *testing.T) {
	const typ = "ios_line"
	f := cme00Router(t)
	ts := accessServer(t, f, nil)
	wantAttrs(t, "console", ts.read(typ, "con 0"), map[string]any{"id": "con 0", "line": "con 0", "login_authentication": "console", "authorization_exec": "default",
		"privilege_level": 1, "exec_timeout": 600, "transport_input": nil, "speed": 115200, "logging_synchronous": false})
	wantAttrs(t, "terminals", ts.read(typ, "vty 0 4"), map[string]any{"login_authentication": "default", "privilege_level": 15, "transport_input": words("ssh"), "speed": nil})
	if got := ts.read(typ, "vty 5 15"); got != nil {
		t.Errorf("a line that is not there: %v", got)
	}
	for _, config := range []map[string]any{
		{"line": "con 0", "login_authentication": "console", "speed": 115200},
		{"line": "aux 0"},
	} {
		ts.apply(typ, nil, config)
	}
	vty := ts.apply(typ, nil, map[string]any{"line": "vty 0 4", "privilege_level": 15, "transport_input": words("ssh")})
	wantSent(t, f)

	// The exec list gives the user 15, whatever the line says.
	vty = ts.apply(typ, vty, map[string]any{"line": "vty 0 4", "privilege_level": 1, "exec_timeout": 90, "transport_input": words("telnet", "ssh"), "logging_synchronous": true})
	wantSent(t, f, "line vty 0 4\nno privilege level\nexec-timeout 1 30\ntransport input ssh telnet\nlogging synchronous")
	wantAttrs(t, "changed", ts.refresh(typ, vty), map[string]any{"privilege_level": 1, "exec_timeout": 90, "transport_input": words("ssh", "telnet"), "logging_synchronous": true})
	f.config = nil
	vty = ts.apply(typ, vty, map[string]any{"line": "vty 0 4", "transport_input": words("telnet", "ssh")})
	wantSent(t, f, "line vty 0 4\nno exec-timeout\nno logging synchronous")

	f.config = nil
	for what, tc := range map[string]struct {
		config map[string]any
		text   string
	}{
		"no SSH":        {map[string]any{"line": "vty 0 4", "transport_input": words("telnet")}, "SSH is not allowed in"},
		"a missing one": {map[string]any{"line": "vty 0 4", "login_authentication": "nope"}, `login list "nope", which would not exist`},
		"missing exec":  {map[string]any{"line": "con 0", "authorization_exec": "nope"}, `exec list "nope", which would not exist`},
		"another range": {map[string]any{"line": "vty 0 15"}, `has no line "vty 0 15"`},
	} {
		_, diags := ts.tryApply(typ, nil, tc.config)
		wantError(t, what, diags, tc.text)
	}
	f.config = nil
	ts.apply(typ, vty, nil)
	if len(f.config) != 1 || !strings.HasPrefix(f.config[0], "line vty 0 4\nno ") {
		t.Errorf("destroy sent %q", f.config)
	}
	f.config = nil
	// Over SSH the console's speed may change.
	ts.apply(typ, nil, map[string]any{"line": "con 0", "login_authentication": "console"})
	wantSent(t, f, "line con 0\nno speed")

	// Over the console it may not, but the terminals may be closed.
	f = cme00Router(t)
	ts = accessServer(t, f, map[string]string{"serial_device": "/dev/ttyS9"})
	_, diags := ts.tryApply(typ, nil, map[string]any{"line": "con 0", "speed": 9600})
	wantError(t, "speed on the console", diags, "change it over SSH")
	wantSent(t, f)
	ts.apply(typ, nil, map[string]any{"line": "vty 0 4", "privilege_level": 15, "transport_input": words("none")})
	wantSent(t, f, "line vty 0 4\ntransport input none")
}

func TestLineResourcePrivilege(t *testing.T) {
	for enable, refused := range map[string]bool{"": true, "e": false} {
		f := cme00Router(t)
		f.shows["show running-config"] = strings.Replace(f.shows["show running-config"], "aaa authorization exec default local none", "!", 1)
		extra := map[string]string{}
		if enable != "" {
			extra["enable_password"] = enable
		}
		ts := accessServer(t, f, extra)
		_, diags := ts.tryApply("ios_line", nil, map[string]any{"line": "vty 0 4", "privilege_level": 1, "transport_input": words("ssh")})
		if refused {
			wantError(t, "no enable password", diags, "has no enable_password")
			wantSent(t, f)
		} else {
			failOnDiags(t, "with an enable password", diags)
			wantSent(t, f, "line vty 0 4\nno privilege level")
		}
	}
}

func TestAccessValidation(t *testing.T) {
	ts := newTestServer(t, cme00Router(t))
	login := func(name string, ms ...string) map[string]any {
		return map[string]any{"authentication_login": methods(map[string][]string{name: ms})}
	}
	for name, tc := range map[string]struct {
		typ    string
		config map[string]any
		want   string
	}{
		"lists":           {"ios_aaa", login("default", "group tacacs+", "local", "enable", "none"), ""},
		"no lists":        {"ios_aaa", map[string]any{"authentication_login": methods(nil)}, ""},
		"no methods":      {"ios_aaa", login("default"), "has 0 methods"},
		"five methods":    {"ios_aaa", login("default", "local", "enable", "line", "krb5", "none"), "has 5 methods"},
		"unknown method":  {"ios_aaa", login("default", "tacacs+"), "must be \"group\" and a name"},
		"exec method":     {"ios_aaa", login("default", "if-authenticated"), "must be \"group\" and a name"},
		"group of two":    {"ios_aaa", login("default", "group a b"), "must be \"group\" and a name"},
		"line break":      {"ios_aaa", login("default", "group a\nend"), "must be \"group\" and a name"},
		"list name":       {"ios_aaa", login("a b", "local"), "must be one word"},
		"line":            {"ios_line", map[string]any{"line": "vty 0 4", "exec_timeout": 0, "transport_input": words("ssh", "telnet")}, ""},
		"console":         {"ios_line", map[string]any{"line": "con 0", "exec_timeout": 60, "speed": 115200}, ""},
		"short name":      {"ios_line", map[string]any{"line": "console 0"}, "must be con 0"},
		"short timeout":   {"ios_line", map[string]any{"line": "con 0", "exec_timeout": 59}, "must be 0 or from 60"},
		"privilege":       {"ios_line", map[string]any{"line": "con 0", "privilege_level": 16}, "must be from 0 to 15"},
		"odd speed":       {"ios_line", map[string]any{"line": "con 0", "speed": 9601}, "must be one of 300"},
		"terminal speed":  {"ios_line", map[string]any{"line": "vty 0 4", "speed": 9600}, "has no speed"},
		"console input":   {"ios_line", map[string]any{"line": "con 0", "transport_input": words("ssh")}, "nothing connects to the console"},
		"all and more":    {"ios_line", map[string]any{"line": "vty 0 4", "transport_input": words("all", "ssh")}, "on its own"},
		"no protocols":    {"ios_line", map[string]any{"line": "vty 0 4", "transport_input": words()}, "on its own"},
		"other protocols": {"ios_line", map[string]any{"line": "vty 0 4", "transport_input": words("rlogin")}, "on its own"},
	} {
		resp, err := ts.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
			TypeName: tc.typ, Config: ts.object(ts.resourceType(tc.typ), tc.config),
		})
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" {
			failOnDiags(t, name, resp.Diagnostics)
			continue
		}
		wantError(t, name, resp.Diagnostics, tc.want)
	}
}
