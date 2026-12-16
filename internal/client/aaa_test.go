package client

import (
	"reflect"
	"testing"
)

func lists(kv ...string) map[string][]string {
	m := map[string][]string{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i]] = append(m[kv[i]], kv[i+1])
	}
	return m
}

func TestRunningAAA(t *testing.T) {
	cme00 := AAA{NewModel: true, Login: lists("console", "local"), Exec: lists("default", "local", "default", "none"), PPP: lists(), Network: lists(), Console: true}
	if got, err := RunningAAA(cme00Config(t)); err != nil || !reflect.DeepEqual(got, cme00) {
		t.Errorf("cme00: %+v, %v", got, err)
	}
	if got, err := RunningAAA(parse(t, "no aaa new-model\n")); err != nil || got.NewModel || got.Console || len(got.Login)+len(got.Exec) > 0 {
		t.Errorf("off: %+v, %v", got, err)
	}
	got, err := RunningAAA(parse(t, "aaa new-model\naaa authentication login default group tacacs+ group lab local enable\naaa authentication ppp x local\naaa authorization exec ops if-authenticated \naaa authorization commands 15 default local\naaa accounting exec default none\n"))
	want := AAA{NewModel: true, Login: lists("default", "group tacacs+", "default", "group lab", "default", "local", "default", "enable"), Exec: lists("ops", "if-authenticated"), PPP: lists("x", "local"), Network: lists()}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("groups: %+v, %v", got, err)
	}
	for line, text := range map[string]string{
		"aaa": "cannot parse", "aaa new-mod": "cannot parse", "aaa authentication login": "cannot parse", "aaa authentication login x": "cannot parse",
		"aaa authentication login x group": "cannot parse", "aaa authorization exec x": "cannot parse", "aaa authorization": "cannot parse", "aaa authorization cons": "cannot parse",
		"aaa authentication login x loc": "more than this provider", "aaa authorization exec x line": "more than this provider",
		"aaa authentication login x local\naaa authentication login x none": "cannot parse",
	} {
		_, err := RunningAAA(parse(t, line+"\n"))
		wantErr(t, line, err, text)
	}
}

func TestBuildAAAConfig(t *testing.T) {
	now := AAA{NewModel: true, Login: lists("console", "local", "old", "none"), Exec: lists("default", "local")}
	for name, tc := range map[string]struct {
		current AAA
		desired AAASettings
		want    string
	}{
		"nothing asked": {now, AAASettings{}, ""},
		"same":          {now, AAASettings{Login: now.Login, Exec: now.Exec, Console: ptr(false)}, ""},
		"turned on": {AAA{}, AAASettings{Login: lists("default", "local"), Exec: lists("default", "local", "default", "none"), Console: ptr(true)},
			"aaa new-model\naaa authentication login default local\naaa authorization exec default local none\naaa authorization console"},
		"on alone": {AAA{}, AAASettings{}, "aaa new-model"},
		"replaced": {now, AAASettings{Login: lists("console", "group tacacs+", "console", "local", "new", "local")},
			"aaa authentication login console group tacacs+ local\naaa authentication login new local\nno aaa authentication login old"},
		"order counts": {AAA{NewModel: true, Exec: lists("default", "local", "default", "none")}, AAASettings{Exec: lists("default", "none", "default", "local")}, "aaa authorization exec default none local"},
		"none left":    {now, AAASettings{Exec: lists(), Console: ptr(true)}, "aaa authorization console\nno aaa authorization exec default"},
	} {
		if got := BuildAAAConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestRunningTTYLines(t *testing.T) {
	got, err := RunningTTYLines(cme00Config(t))
	want := []TTYLine{
		{Name: "con 0", Login: "console", Exec: "default", Privilege: 1, ExecTimeout: 600, Speed: 115200},
		{Name: "aux 0", Login: "default", Exec: "default", Privilege: 1, ExecTimeout: 600, Speed: 9600},
		{Name: "vty 0 4", Login: "default", Exec: "default", Privilege: 15, ExecTimeout: 600, Input: []string{"ssh"}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("cme00: %+v, %v", got, err)
	}
	for body, want := range map[string]TTYLine{
		" authorization exec ops\n exec-timeout 5 30\n transport input telnet ssh\n logging synchronous\n access-class 10 in\n": {Login: "default", Exec: "ops", Privilege: 1, ExecTimeout: 330, Input: []string{"ssh", "telnet"}, Synchronous: true},
		" login local\n exec-timeout 0 0\n": {Login: "default", Exec: "default", PlainLogin: "local", Privilege: 1},
		" password 7 0000\n login\n":        {Login: "default", Exec: "default", PlainLogin: "line", Privilege: 1, ExecTimeout: 600},
	} {
		want.Name = "vty 5 15"
		if got, err := RunningTTYLines(parse(t, "line vty 5 15\n"+body)); err != nil || !reflect.DeepEqual(got, []TTYLine{want}) {
			t.Errorf("%q: %+v, %v, want %+v", body, got, err, want)
		}
	}
	for config, text := range map[string]string{
		"line": "cannot parse", "line vty 0 4\n login authentication": "cannot parse", "line vty 0 4\n login auth": "cannot parse", "line vty 0 4\n privilege": "cannot parse",
		"line vty 0 4\n privilege level": "cannot parse", "line vty 0 4\n privilege level x": "cannot parse", "line vty 0 4\n exec-timeout 5": "cannot parse",
		"line vty 0 4\n transport input": "cannot parse", "line con 0\n speed": "cannot parse", "line con 0\n logging": "cannot parse",
		"line con 0\n logging synchronous level all": "more than this provider",
	} {
		_, err := RunningTTYLines(parse(t, config+"\n"))
		wantErr(t, config, err, text)
	}
	_, err = FindTTYLine(want, "vty 0 15")
	wantErr(t, "another range", err, `it has "con 0", "aux 0", "vty 0 4"`)
}

func TestBuildTTYLineConfig(t *testing.T) {
	now := TTYLine{Name: "vty 0 4", Login: "default", Exec: "default", Privilege: 15, ExecTimeout: 600, Input: []string{"ssh"}}
	for name, tc := range map[string]struct {
		desired TTYSettings
		want    string
	}{
		"nothing asked": {TTYSettings{}, ""},
		"same":          {TTYSettings{Login: "default", Exec: "default", Privilege: ptr(15), ExecTimeout: ptr(600), Input: []string{"ssh"}, Synchronous: ptr(false)}, ""},
		"all": {TTYSettings{Login: "vty", Exec: "ops", Privilege: ptr(1), ExecTimeout: ptr(330), Input: []string{"telnet", "ssh"}, Synchronous: ptr(true)},
			"line vty 0 4\nlogin authentication vty\nauthorization exec ops\nno privilege level\nexec-timeout 5 30\ntransport input ssh telnet\nlogging synchronous"},
		"never ends": {TTYSettings{ExecTimeout: ptr(0)}, "line vty 0 4\nexec-timeout 0 0"},
	} {
		if got := BuildTTYLineConfig(now, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	console := TTYLine{Name: "con 0", Login: "console", Speed: 115200, Synchronous: true}
	if got, want := BuildTTYLineConfig(console, TTYSettings{Login: "default", Speed: ptr(9600), Synchronous: ptr(false)}), "line con 0\nno login authentication\nno speed\nno logging synchronous"; got != want {
		t.Errorf("console: got %q, want %q", got, want)
	}
}

func TestAccess(t *testing.T) {
	const (
		user  = "username Bob privilege 15 password 0 x\n"
		vty   = "line vty 0 4\n transport input ssh\n"
		con   = "line con 0\n"
		exec  = "aaa authorization exec default local\n"
		model = "aaa new-model\n"
	)
	for name, tc := range map[string]struct {
		config  string
		console bool
		enable  bool
		want    string // "" for a way in
	}{
		"local user":                       {config: model + exec + user + vty},
		"without exec authorization":       {config: model + user + vty, want: "privilege 1"},
		"the same, with enable":            {config: model + user + vty, enable: true},
		"the same, with a line at 15":      {config: model + user + vty + " privilege level 15\n"},
		"no such user":                     {config: model + exec + vty, want: "no user"},
		"user at privilege 1":              {config: model + exec + "username bob password 0 x\n" + vty, want: "privilege 1"},
		"exec list none":                   {config: model + "aaa authorization exec default none\n" + user + vty, want: "privilege 1"},
		"exec list without authentication": {config: model + "aaa authorization exec default if-authenticated\n" + user + vty + " privilege level 15\n"},
		"exec from a server":               {config: model + "aaa authorization exec default group tacacs+ local\n" + user + vty, want: "cannot tell"},
		"login from a server":              {config: model + exec + "aaa authentication login default group tacacs+ local\n" + user + vty, want: "cannot tell"},
		"login with the line password":     {config: model + exec + "aaa authentication login default line\n" + user + vty, want: "cannot tell"},
		"login list missing":               {config: model + exec + user + vty + " login authentication x\n", want: "login list x does not exist"},
		"exec list missing":                {config: model + exec + user + vty + " authorization exec x\n", want: "exec list x does not exist"},
		"telnet only":                      {config: model + exec + user + "line vty 0 4\n transport input telnet\n", want: "SSH is not allowed"},
		"nothing let in":                   {config: model + exec + user + "line vty 0 4\n transport input none\n", want: "SSH is not allowed"},
		"all let in":                       {config: model + exec + user + "line vty 0 4\n transport input all\n"},
		"second range without SSH":         {config: model + exec + user + vty + "line vty 5 15\n transport input none\n", want: "on line vty 5 15: SSH"},
		"no lines":                         {config: model + exec + user, want: "no line"},
		"a closed console is no matter":    {config: model + exec + user + vty + con + " login authentication x\n"},
		"without AAA":                      {config: user + vty + " login local\n"},
		"without AAA, no user asked":       {config: user + vty + " login\n", want: "privilege 1"},
		"console, nothing set":             {config: con, console: true, want: "privilege 1"},
		"console, default lets all in":     {config: model + con + " privilege level 15\n", console: true},
		"console, exec does not count":     {config: model + exec + user + con, console: true, want: "privilege 1"},
		"console, exec counts":             {config: model + exec + "aaa authorization console\n" + user + con, console: true},
		"console, closed terminals":        {config: model + exec + "aaa authorization console\n" + user + con + "line vty 0 4\n transport input none\n", console: true},
	} {
		a, err := RunningAccess(parse(t, tc.config), "bob", tc.console, tc.enable)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if err := a.Check(); tc.want != "" {
			wantErr(t, name, err, tc.want)
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, console := range []bool{false, true} {
		a, err := RunningAccess(cme00Config(t), "maldridge", console, false)
		if err == nil {
			err = a.Check()
		}
		if err != nil {
			t.Errorf("cme00, console %v: %v", console, err)
		}
	}

	good, _ := RunningAccess(parse(t, model+exec+user+vty), "bob", false, false)
	bad, _ := RunningAccess(parse(t, model+vty), "bob", false, false)
	wantErr(t, "locked out", CheckChange(good, bad), "nothing was sent")
	if CheckChange(good, good) != nil || CheckChange(bad, bad) != nil || CheckChange(bad, good) != nil {
		t.Error("a harmless change is refused")
	}
	if err := CheckLists(AAA{}, []TTYLine{{Login: "x"}}); err != nil {
		t.Errorf("without AAA: %v", err)
	}
}
