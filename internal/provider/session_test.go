package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// fakeRouter is an in-memory router that serves canned show output and
// records what the provider asked of it. Each dial returns a new
// fakeConn, so tests can tell logins apart. The idle timer closes
// connections from its own goroutine, so fields are guarded by mu.
type fakeRouter struct {
	mu sync.Mutex

	shows   map[string]string
	showErr error
	// prompt is what a probe sees; "" means "rtr1#".
	prompt string
	// configErr, if set, fails the next SendConfig and is then cleared.
	configErr error
	// onConfig, if set, is called with each config sent (with mu held) so
	// a test can update shows to reflect the change.
	onConfig func(input string)
	// onConfigErr, if set, is called like onConfig and its error is
	// returned from SendConfig, like a line the router rejects.
	onConfigErr func(input string) error

	// reply is what the router says to every config.
	reply string

	// saveErr, if set, fails every Save.
	saveErr error

	dials         int
	closes        int
	saves         int
	probes        int
	useAfterClose int
	showLog       []string
	config        []string
	conns         []*fakeConn
}

// fakeConn is one SSH session to a fakeRouter.
type fakeConn struct {
	sw     *fakeRouter
	closed bool
	// dead makes every command fail, as after an idle disconnect.
	dead bool
}

func (f *fakeRouter) dial(context.Context, *Config) (routerClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dials++
	c := &fakeConn{sw: f}
	f.conns = append(f.conns, c)
	return c, nil
}

// use checks the connection may be used; callers hold sw.mu.
func (c *fakeConn) use() error {
	if c.closed {
		c.sw.useAfterClose++
		return errors.New("fake router: use of closed session")
	}
	if c.dead {
		return errors.New("fake router: connection reset")
	}
	return nil
}

func (c *fakeConn) Show(_ context.Context, command string) (string, error) {
	f := c.sw
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := c.use(); err != nil {
		return "", err
	}
	f.showLog = append(f.showLog, command)
	if f.showErr != nil {
		return "", f.showErr
	}
	out, ok := f.shows[command]
	if !ok {
		return "", errors.New("fake router: unexpected command " + command)
	}
	return out, nil
}

func (c *fakeConn) SendConfig(_ context.Context, input string) (string, error) {
	f := c.sw
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := c.use(); err != nil {
		return "", err
	}
	if err := f.configErr; err != nil {
		f.configErr = nil
		return "", err
	}
	f.config = append(f.config, input)
	if f.onConfig != nil {
		f.onConfig(input)
	}
	if f.onConfigErr != nil {
		return "", f.onConfigErr(input)
	}
	return f.reply, nil
}

func (c *fakeConn) Prompt(context.Context) (string, error) {
	f := c.sw
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probes++
	if err := c.use(); err != nil {
		return "", err
	}
	if f.prompt == "" {
		return "rtr1#", nil
	}
	return f.prompt, nil
}

func (c *fakeConn) Save(context.Context) error {
	f := c.sw
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := c.use(); err != nil {
		return err
	}
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saves++
	return nil
}

func (f *fakeRouter) saveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saves
}

func (c *fakeConn) Close(context.Context) error {
	f := c.sw
	f.mu.Lock()
	defer f.mu.Unlock()
	if !c.closed {
		c.closed = true
		f.closes++
	}
	return nil
}

func (f *fakeRouter) count(command string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.showLog {
		if c == command {
			n++
		}
	}
	return n
}

// stats returns dials, closes and probes.
func (f *fakeRouter) stats() (dials, closes, probes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials, f.closes, f.probes
}

func newFakeConfig(f *fakeRouter) *Config {
	return &Config{Host: "fake", Username: "u", Password: "p", IdleTimeout: defaultIdleTimeout, dial: f.dial}
}

// newFakeConfigIdle is newFakeConfig with a custom idle timeout.
func newFakeConfigIdle(f *fakeRouter, idle time.Duration) *Config {
	cfg := newFakeConfig(f)
	cfg.IdleTimeout = idle
	return cfg
}

// waitFor polls cond for up to two seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func sendConfig(cfg *Config, input string) error {
	ctx := context.Background()
	return useRouter(ctx, cfg, func(s *session) error { _, err := s.SendConfig(ctx, input); return err })
}

func TestSessionCachesShow(t *testing.T) {
	ctx := context.Background()
	f := &fakeRouter{shows: map[string]string{"show running-config": "cfg-1"}}
	cfg := newFakeConfig(f)

	for i := 0; i < 3; i++ {
		err := useRouter(ctx, cfg, func(s *session) error {
			out, err := s.Show(ctx, "show running-config")
			if err == nil && out != "cfg-1" {
				t.Fatalf("Show = %q, want cfg-1", out)
			}
			return err
		})
		if err != nil {
			t.Fatalf("useRouter: %v", err)
		}
	}
	if got := f.count("show running-config"); got != 1 {
		t.Fatalf("running-config fetched %d times, want 1", got)
	}
	if dials, _, probes := f.stats(); dials != 1 || probes != 0 {
		t.Fatalf("dials=%d probes=%d, want 1 and 0: cache hits must not touch the router", dials, probes)
	}
}

func TestSessionWriteInvalidatesCache(t *testing.T) {
	ctx := context.Background()
	f := &fakeRouter{shows: map[string]string{"show running-config": "before"}}
	cfg := newFakeConfig(f)

	err := useRouter(ctx, cfg, func(s *session) error {
		if _, err := s.Show(ctx, "show running-config"); err != nil {
			return err
		}
		f.shows["show running-config"] = "after"
		if _, err := s.SendConfig(ctx, "interface Loopback5"); err != nil {
			return err
		}
		// The read-back after a write must reach the router.
		out, err := s.Show(ctx, "show running-config")
		if err == nil && out != "after" {
			t.Fatalf("Show after SendConfig = %q, want fresh output", out)
		}
		return err
	})
	if err != nil {
		t.Fatalf("useRouter: %v", err)
	}
	if got := f.count("show running-config"); got != 2 {
		t.Fatalf("running-config fetched %d times, want 2", got)
	}
	if dials, _, _ := f.stats(); dials != 1 {
		t.Fatalf("dials = %d, want one session for the whole callback", dials)
	}
}

func TestSessionDoesNotCacheErrors(t *testing.T) {
	ctx := context.Background()
	f := &fakeRouter{showErr: errors.New("timeout")}
	cfg := newFakeConfig(f)
	show := func() error {
		return useRouter(ctx, cfg, func(s *session) error {
			_, err := s.Show(ctx, "show running-config")
			return err
		})
	}
	if err := show(); err == nil {
		t.Fatal("expected error")
	}
	f.showErr = nil
	f.shows = map[string]string{"show running-config": "ok"}
	if err := show(); err != nil {
		t.Fatalf("second show: %v", err)
	}
	if got := f.count("show running-config"); got != 2 {
		t.Fatalf("running-config fetched %d times, want 2 (errors must not be cached)", got)
	}
}

func TestSessionCachePerProviderInstance(t *testing.T) {
	ctx := context.Background()
	f := &fakeRouter{shows: map[string]string{"show running-config": "x"}}
	for _, cfg := range []*Config{newFakeConfig(f), newFakeConfig(f)} {
		if err := useRouter(ctx, cfg, func(s *session) error {
			_, err := s.Show(ctx, "show running-config")
			return err
		}); err != nil {
			t.Fatalf("useRouter: %v", err)
		}
	}
	if got := f.count("show running-config"); got != 2 {
		t.Fatalf("running-config fetched %d times, want 2 (one per provider instance)", got)
	}
}

// dynamicValue builds an object of typ with the given string attributes
// set and every other attribute null.
func dynamicValue(t *testing.T, typ tftypes.Type, set map[string]string) *tfprotov6.DynamicValue {
	t.Helper()
	obj, ok := typ.(tftypes.Object)
	if !ok {
		t.Fatalf("type %s is not an object", typ)
	}
	vals := make(map[string]tftypes.Value, len(obj.AttributeTypes))
	for name, at := range obj.AttributeTypes {
		if v, ok := set[name]; ok {
			vals[name] = tftypes.NewValue(at, v)
			continue
		}
		vals[name] = tftypes.NewValue(at, nil)
	}
	dv, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, vals))
	if err != nil {
		t.Fatal(err)
	}
	return &dv
}

func failOnDiags(t *testing.T, what string, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("%s: %s: %s", what, d.Summary, d.Detail)
		}
	}
}

func TestSessionReusedAcrossOperations(t *testing.T) {
	f := &fakeRouter{}
	cfg := newFakeConfig(f)
	for _, line := range []string{"interface Loopback5", "interface Loopback6", "interface Loopback7"} {
		if err := sendConfig(cfg, line); err != nil {
			t.Fatalf("SendConfig %q: %v", line, err)
		}
	}
	dials, closes, probes := f.stats()
	if dials != 1 || closes != 0 || probes != 2 {
		t.Fatalf("dials=%d closes=%d probes=%d, want 1 login kept open and probed before each reuse", dials, closes, probes)
	}
}

func TestSessionClosedAfterIdle(t *testing.T) {
	f := &fakeRouter{}
	cfg := newFakeConfigIdle(f, 20*time.Millisecond)
	if err := sendConfig(cfg, "interface Loopback5"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle close", func() bool { _, closes, _ := f.stats(); return closes == 1 })
	if err := sendConfig(cfg, "interface Loopback6"); err != nil {
		t.Fatal(err)
	}
	dials, _, probes := f.stats()
	if dials != 2 || probes != 0 {
		t.Fatalf("dials=%d probes=%d, want a fresh login after the idle close", dials, probes)
	}
	if f.useAfterClose != 0 {
		t.Fatalf("closed session used %d times", f.useAfterClose)
	}
}

func TestSessionIdleTimerResetByActivity(t *testing.T) {
	f := &fakeRouter{}
	cfg := newFakeConfigIdle(f, 200*time.Millisecond)
	for i := 0; i < 3; i++ {
		if err := sendConfig(cfg, "interface Loopback5"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(120 * time.Millisecond)
	}
	// 360ms have passed since the first operation, but never 200ms idle.
	if dials, closes, _ := f.stats(); dials != 1 || closes != 0 {
		t.Fatalf("dials=%d closes=%d, want the session kept open while busy", dials, closes)
	}
	waitFor(t, "idle close", func() bool { _, closes, _ := f.stats(); return closes == 1 })
}

func TestSessionDiscardedOnError(t *testing.T) {
	f := &fakeRouter{configErr: errors.New("timeout")}
	cfg := newFakeConfig(f)
	if err := sendConfig(cfg, "interface Loopback5"); err == nil {
		t.Fatal("expected error")
	}
	if _, closes, _ := f.stats(); closes != 1 {
		t.Fatalf("closes = %d, want the failed session closed at once", closes)
	}
	if err := sendConfig(cfg, "interface Loopback6"); err != nil {
		t.Fatal(err)
	}
	dials, _, probes := f.stats()
	if dials != 2 || probes != 0 {
		t.Fatalf("dials=%d probes=%d, want a fresh login, not reuse", dials, probes)
	}
}

func TestSessionFailureAfterProbeNotRetried(t *testing.T) {
	f := &fakeRouter{}
	cfg := newFakeConfig(f)
	if err := sendConfig(cfg, "interface Loopback5"); err != nil {
		t.Fatal(err)
	}
	// The session passes its probe, then the change itself fails: part of
	// it may have reached the router, so it must not be resent.
	f.mu.Lock()
	f.configErr = errors.New("connection reset mid-change")
	f.mu.Unlock()
	if err := sendConfig(cfg, "interface Loopback6"); err == nil {
		t.Fatal("expected error")
	}
	dials, closes, _ := f.stats()
	if dials != 1 || closes != 1 {
		t.Fatalf("dials=%d closes=%d, want no reconnect and the session discarded", dials, closes)
	}
	if len(f.config) != 1 {
		t.Fatalf("config sent %v, want only the first change", f.config)
	}
}

func TestSessionReconnectsWhenProbeFails(t *testing.T) {
	tests := map[string]func(f *fakeRouter){
		"dead connection":      func(f *fakeRouter) { f.conns[0].dead = true },
		"left in an interface": func(f *fakeRouter) { f.prompt = "rtr1(config-if)#" },
		"left in config":       func(f *fakeRouter) { f.prompt = "rtr1(config)#" },
		"unexpected prompt":    func(f *fakeRouter) { f.prompt = "Press any key to continue" },
	}
	for name, breakIt := range tests {
		t.Run(name, func(t *testing.T) {
			f := &fakeRouter{}
			cfg := newFakeConfig(f)
			if err := sendConfig(cfg, "interface Loopback5"); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			breakIt(f)
			f.mu.Unlock()
			if err := sendConfig(cfg, "interface Loopback6"); err != nil {
				t.Fatalf("SendConfig after reconnect: %v", err)
			}
			dials, closes, probes := f.stats()
			if dials != 2 || closes != 1 || probes != 1 {
				t.Fatalf("dials=%d closes=%d probes=%d, want the bad session closed and a fresh login", dials, closes, probes)
			}
			if len(f.config) != 2 || f.config[1] != "interface Loopback6" {
				t.Fatalf("config sent %v, want interface Loopback6 sent once on the new session", f.config)
			}
			if f.useAfterClose != 0 {
				t.Fatalf("closed session used %d times", f.useAfterClose)
			}
		})
	}
}

func TestSessionIdleTimeoutZeroClosesEachTime(t *testing.T) {
	f := &fakeRouter{}
	cfg := newFakeConfigIdle(f, 0)
	for _, line := range []string{"interface Loopback5", "interface Loopback6"} {
		if err := sendConfig(cfg, line); err != nil {
			t.Fatal(err)
		}
		if _, closes, _ := f.stats(); closes != f.dials {
			t.Fatalf("closes=%d dials=%d, want the session closed when the operation ends", closes, f.dials)
		}
	}
	dials, _, probes := f.stats()
	if dials != 2 || probes != 0 {
		t.Fatalf("dials=%d probes=%d, want a fresh login per operation", dials, probes)
	}
}

func TestValidateIdleTimeout(t *testing.T) {
	tests := map[string]struct {
		value   string
		wantErr bool
		errMsg  string
	}{
		"seconds":  {value: "5s"},
		"minutes":  {value: "1m30s"},
		"zero":     {value: "0s"},
		"bare 0":   {value: "0"},
		"no unit":  {value: "5", wantErr: true, errMsg: "not a duration"},
		"garbage":  {value: "soon", wantErr: true, errMsg: "not a duration"},
		"negative": {value: "-1s", wantErr: true, errMsg: "must not be negative"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			checkDiags(t, stringDiags(stringFunc{check: validateIdleTimeout}, "session_idle_timeout", tc.value), tc.wantErr, tc.errMsg)
		})
	}
}

// change sends one config line through useRouter.
func change(t *testing.T, cfg *Config, line string) error {
	t.Helper()
	return useRouter(context.Background(), cfg, func(s *session) error {
		_, err := s.SendConfig(context.Background(), line)
		return err
	})
}

func TestSaveConfigAfterChange(t *testing.T) {
	f := &fakeRouter{shows: map[string]string{"show running-config": "hostname rtr1\n"}}
	cfg := newFakeConfig(f)
	cfg.SaveConfig = true
	// Reads leave nothing to save.
	if err := useRouter(context.Background(), cfg, func(s *session) error {
		_, err := s.Show(context.Background(), "show running-config")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := f.saveCount(); n != 0 {
		t.Fatalf("a read saved %d times", n)
	}
	if err := change(t, cfg, "interface Loopback10"); err != nil {
		t.Fatal(err)
	}
	if n := f.saveCount(); n != 1 {
		t.Fatalf("saves after a change = %d, want 1", n)
	}
	// Saved: a later read does not save again.
	if err := useRouter(context.Background(), cfg, func(*session) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if n := f.saveCount(); n != 1 {
		t.Fatalf("saves = %d after a read, want still 1", n)
	}
}

func TestSaveConfigOffByDefault(t *testing.T) {
	f := &fakeRouter{}
	cfg := newFakeConfig(f)
	if err := change(t, cfg, "interface Loopback10"); err != nil {
		t.Fatal(err)
	}
	if n := f.saveCount(); n != 0 {
		t.Fatalf("saved %d times without save_config", n)
	}
}

func TestSaveConfigLastOfBurstSaves(t *testing.T) {
	// Three changes queue up behind one that holds the router: only the
	// last to run saves.
	f := &fakeRouter{}
	cfg := newFakeConfig(f)
	cfg.SaveConfig = true
	holding, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = useRouter(context.Background(), cfg, func(s *session) error {
			close(holding)
			<-release
			_, err := s.SendConfig(context.Background(), "interface Loopback1")
			return err
		})
	}()
	<-holding
	for i := 2; i <= 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := change(t, cfg, fmt.Sprintf("interface Loopback%d", i)); err != nil {
				t.Error(err)
			}
		}()
	}
	for atomic.LoadInt32(&cfg.waiting) != 3 {
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	if n := len(f.config); n != 4 {
		t.Fatalf("changes sent = %d, want 4", n)
	}
	if n := f.saveCount(); n != 1 {
		t.Fatalf("saves = %d, want 1", n)
	}
}

func TestSaveConfigFailureIsRetried(t *testing.T) {
	f := &fakeRouter{saveErr: errors.New("flash busy")}
	cfg := newFakeConfig(f)
	cfg.SaveConfig = true
	err := change(t, cfg, "interface Loopback10")
	if err == nil || !strings.Contains(err.Error(), "write memory") || !strings.Contains(err.Error(), "flash busy") {
		t.Fatalf("change = %v, want the save failure", err)
	}
	f.mu.Lock()
	f.saveErr = nil
	f.mu.Unlock()
	// The next operation, even a read, saves what is still unsaved.
	if err := useRouter(context.Background(), cfg, func(*session) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if n := f.saveCount(); n != 1 {
		t.Fatalf("saves = %d, want 1", n)
	}
}

func TestSaveConfigAfterFailedChange(t *testing.T) {
	// A change that fails may have reached the router in part, and its
	// session is discarded: the save runs on a fresh one.
	f := &fakeRouter{configErr: errors.New("% Invalid input detected at '^' marker.")}
	cfg := newFakeConfig(f)
	cfg.SaveConfig = true
	if err := change(t, cfg, "interface Loopback10"); err == nil {
		t.Fatal("change succeeded, want the router's rejection")
	}
	if n := f.saveCount(); n != 1 {
		t.Fatalf("saves = %d, want 1", n)
	}
	if dials, _, _ := f.stats(); dials != 2 {
		t.Fatalf("dials = %d, want 2 (the failed session is not reused)", dials)
	}
}

func TestRedactConfig(t *testing.T) {
	for in, want := range map[string]string{
		"interface GigabitEthernet0/1":                  "interface GigabitEthernet0/1",
		"enable secret 9 $9$abc$def":                    "enable secret 9 <redacted>",
		"enable password s3cret":                        "enable password <redacted>",
		"username bob privilege 15 secret 9 $9$x":       "username bob privilege 15 secret 9 <redacted>",
		"username bob password hunter2\nhostname rtr1":  "username bob password <redacted>\nhostname rtr1",
		"username bob privilege 0 password 0 two words": "username bob privilege 0 password 0 <redacted>",
		" key 7 151A0A0F":                               " key 7 <redacted>",
		"tacacs-server key s3cret":                      "tacacs-server key <redacted>",
		" key-string s3cret":                            " key-string <redacted>",
		"snmp-server community public RO":               "snmp-server community <redacted> RO",
		"crypto key generate rsa modulus 2048":          "crypto key generate rsa modulus 2048",
		"crypto isakmp key s3cret address 192.0.2.1":    "crypto isakmp key <redacted> address 192.0.2.1",
	} {
		if got := redactConfig(in); got != want {
			t.Errorf("redactConfig(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCloseSessions(t *testing.T) {
	f := &fakeRouter{shows: map[string]string{"show version": "v"}}
	cfg := newFakeConfigIdle(f, time.Hour)
	if err := useRouter(context.Background(), cfg, func(s *session) error {
		_, err := s.Show(context.Background(), "show version")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if f.closes != 0 {
		t.Fatalf("closed %d times before CloseSessions; the session should be kept open", f.closes)
	}
	CloseSessions()
	if f.closes != 1 || cfg.state.conn != nil {
		t.Fatalf("closes = %d, conn = %v; want the kept-open session closed", f.closes, cfg.state.conn)
	}
}
