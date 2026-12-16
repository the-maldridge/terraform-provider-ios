package provider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// routerMu serializes all router access. The router has only a few VTY
// lines (often five) for concurrent SSH sessions, and terraform runs resource
// operations in parallel, so at most one operation talks to the router at
// a time. It also guards every provider instance's routerState.
var routerMu sync.Mutex

const (
	// defaultIdleTimeout is how long an SSH session stays open with
	// nothing to do before it is closed, unless the provider's
	// session_idle_timeout says otherwise. Terraform issues a run's resource
	// operations back to back, so a short window lets them share one login
	// without holding one of the router's few VTY lines for long.
	defaultIdleTimeout = 5 * time.Second
	// probeTimeout bounds the liveness check made before an idle session
	// is reused.
	probeTimeout = 10 * time.Second
	// closeTimeout bounds closing a session. Closing uses its own context
	// because the request context may already be cancelled.
	closeTimeout = 10 * time.Second
)

// routerClient is the part of *client.Client the provider uses. It exists
// so tests can substitute a fake router.
type routerClient interface {
	Show(ctx context.Context, command string) (string, error)
	// SendConfig also returns what the router said to the lines.
	SendConfig(ctx context.Context, input string) (string, error)
	// Prompt returns the current prompt; used to check an idle session is
	// alive and back in privileged exec before reusing it.
	Prompt(ctx context.Context) (string, error)
	// Save writes the running config to the startup config.
	Save(ctx context.Context) error
	Close(ctx context.Context) error
}

// dialRouter builds and opens a session to the router in cfg. The context
// covers only the login; the session outlives it.
//
// The router's host key is checked against ~/.ssh/known_hosts, or the
// file IOS_KNOWN_HOSTS names.
func dialRouter(ctx context.Context, cfg *Config) (routerClient, error) {
	cl, err := client.New(clientConfig(cfg))
	if err != nil {
		return nil, err
	}
	if err := cl.Open(ctx); err != nil {
		_ = cl.Close(ctx)
		return nil, err
	}
	return cl, nil
}

func clientConfig(cfg *Config) client.Config {
	cc := client.Config{
		Host:           cfg.Host,
		Username:       cfg.Username,
		Password:       cfg.Password,
		PrivateKeyFile: cfg.PrivateKeyFile,
		Agent:          cfg.SSHAgent,
		EnablePassword: cfg.EnablePassword,
		Legacy:         cfg.LegacySSH,
		KnownHosts:     os.Getenv("IOS_KNOWN_HOSTS"),
		Transport:      client.TransportSSH,
	}
	if cfg.SerialDevice != "" {
		cc.Transport = client.TransportSerial
		cc.SerialDevice = cfg.SerialDevice
		cc.Baud = cfg.SerialBaud
	}
	return cc
}

// routerState is the per-provider-instance router state: the show cache
// and the SSH session kept open between operations. Terraform starts a
// provider instance per operation (plan, apply), so both live for one
// run. All fields are guarded by routerMu.
//
// Show cache: every resource's refresh shares one fetch of each show
// command (typically "show running-config"). It is cleared before every
// configuration change, so reads after a write (including the read-back
// that verifies a delete) see the router's real state. Changes made to
// the router outside this provider while it runs are not seen, as with
// any plan snapshot.
//
// Kept-open session: after an operation the session stays open for
// Config.IdleTimeout so the next operation can reuse it instead of logging in
// again. Three rules keep one operation's failure from affecting the next:
//   - any error from the router discards the session;
//   - before reuse, the session is probed: it must answer with a
//     privileged exec prompt, or it is closed and a fresh one opened. The
//     probe sends nothing that changes the router, so this is the only
//     point where reconnecting automatically is safe;
//   - a failure after the probe fails the operation; it is not retried,
//     because part of a change may already have reached the router.
type routerState struct {
	cache map[string]string
	// unsaved is set when a change is sent, and cleared when it is saved;
	// see Config.SaveConfig.
	unsaved bool

	conn      routerClient
	idleTimer *time.Timer
	idleGen   uint64
}

// states are the router states of every configured provider in this
// process, so CloseSessions can reach them. Guarded by routerMu.
var states []*routerState

// CloseSessions logs out of every session still kept open, and keeps
// none open from then on. The plugin's main calls it when Terraform
// stops the plugin, which happens before an idle timeout runs out, so
// the router's VTY line is given back at once rather than when the
// router notices the connection is gone.
func CloseSessions() {
	routerMu.Lock()
	defer routerMu.Unlock()
	for _, st := range states {
		st.idleGen++
		if st.idleTimer != nil {
			st.idleTimer.Stop()
			st.idleTimer = nil
		}
		st.closeConn()
	}
}

// closeConn closes and forgets the kept-open session, if any.
func (st *routerState) closeConn() {
	if st.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	_ = st.conn.Close(ctx)
	st.conn = nil
}

// session is one locked unit of router access. It connects only when a
// command misses the cache, so a refresh served entirely from the cache
// never touches the router.
type session struct {
	cfg    *Config
	st     *routerState
	dial   func(context.Context, *Config) (routerClient, error)
	cl     routerClient
	broken bool
}

// probe reports whether an idle session can be reused: it must answer
// with a privileged exec prompt ("rtr1#"). A configuration-mode prompt
// ("rtr1(config)#", "rtr1(config-if)#") means an earlier operation left it
// mid-change, so it is not reused. Hostnames cannot contain "(".
func probe(ctx context.Context, cl routerClient) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	prompt, err := cl.Prompt(ctx)
	if err != nil {
		return err
	}
	prompt = strings.TrimSpace(prompt)
	if !strings.HasSuffix(prompt, "#") || strings.Contains(prompt, "(") {
		return fmt.Errorf("session is not at a privileged exec prompt (got %q)", prompt)
	}
	return nil
}

func (s *session) conn(ctx context.Context) (routerClient, error) {
	if s.cl != nil {
		return s.cl, nil
	}
	if s.st.conn != nil {
		err := probe(ctx, s.st.conn)
		if err == nil {
			tflog.Debug(ctx, "ios: reusing open router session")
			s.cl = s.st.conn
			return s.cl, nil
		}
		// Nothing has been sent on this session in this operation, so
		// replacing it is safe.
		tflog.Debug(ctx, "ios: open router session failed its check; reconnecting", map[string]any{"error": err.Error()})
		s.st.closeConn()
	}
	cl, err := s.dial(ctx, s.cfg)
	if err != nil {
		return nil, err
	}
	s.st.conn = cl
	s.cl = cl
	return cl, nil
}

// fail marks the session broken when err is non-nil, so useRouter
// discards it instead of keeping it open, and returns err.
func (s *session) fail(err error) error {
	if err != nil {
		s.broken = true
	}
	return err
}

// Show runs a show command, serving it from the cache when possible.
// Failed commands are not cached.
func (s *session) Show(ctx context.Context, command string) (string, error) {
	if out, ok := s.st.cache[command]; ok {
		tflog.Debug(ctx, "ios: show cache hit", map[string]any{"command": command})
		return out, nil
	}
	cl, err := s.conn(ctx)
	if err != nil {
		return "", err
	}
	out, err := cl.Show(ctx, command)
	if err != nil {
		return "", s.fail(err)
	}
	if s.st.cache == nil {
		s.st.cache = make(map[string]string)
	}
	s.st.cache[command] = out
	return out, nil
}

// runningConfig is the parsed running config, from the cache when
// possible. A config cut short is an error.
func (s *session) runningConfig(ctx context.Context) (client.Lines, error) {
	out, err := s.Show(ctx, "show running-config")
	if err != nil {
		return nil, err
	}
	return client.ParseRunningConfig(out)
}

// invalidate drops every cached show output. It runs before a change is
// sent, so even a change that fails part way leaves no stale output.
func (s *session) invalidate() {
	s.st.cache = nil
}

// SendConfig sends configuration to the router, and returns what the
// router said to it. Resources use converge instead.
func (s *session) SendConfig(ctx context.Context, input string) (string, error) {
	s.invalidate()
	s.st.unsaved = true
	cl, err := s.conn(ctx)
	if err != nil {
		return "", err
	}
	tflog.Debug(ctx, "ios: sending config", map[string]any{"config": redactConfig(input)})
	said, err := cl.SendConfig(ctx, input)
	if err != nil {
		// It quotes the line that was refused.
		err = redactedError{err}
	}
	if err == nil && said != "" {
		tflog.Info(ctx, "ios: the router answered a change", map[string]any{"answer": said})
	}
	return said, s.fail(err)
}

// converge is how a resource changes the router. build compares the
// running config with what the resource wants and returns the lines
// that make up the difference, "" for none. converge sends them, reads
// the config back and asks build again: anything still missing means
// the router did not take the change, whatever it answered, and is an
// error. what names the object for that error.
func (s *session) converge(ctx context.Context, what string, build func(client.Lines) (string, error)) error {
	_, err := s.convergeSaid(ctx, what, build)
	return err
}

// convergeSaid is converge for a change whose answer the user should
// see: it returns what the router said to a change it took.
func (s *session) convergeSaid(ctx context.Context, what string, build func(client.Lines) (string, error)) (string, error) {
	cfg, err := s.runningConfig(ctx)
	if err != nil {
		return "", err
	}
	change, err := build(cfg)
	if err != nil || change == "" {
		return "", err
	}
	said, err := s.SendConfig(ctx, change)
	if err != nil {
		return "", err
	}
	if cfg, err = s.runningConfig(ctx); err != nil {
		return "", fmt.Errorf("reading %s back: %w", what, err)
	}
	rest, err := build(cfg)
	if err != nil {
		return "", fmt.Errorf("reading %s back: %w", what, err)
	}
	if rest == "" {
		return said, nil
	}
	if said == "" {
		said = "nothing"
	}
	return "", fmt.Errorf("ios: the router did not take the change to %s; still to do: %q; it answered: %s", what, redactConfig(rest), said)
}

// secretArg matches a secret argument in a config line, with the
// optional encryption type before it: "enable secret 9 $9$...",
// "username bob privilege 15 password 7 0822...", "key 7 1511...",
// "key-string ...", "pre-shared-key ...", and "snmp-server community
// NAME RO". "crypto key generate" and "crypto key zeroize" hold no
// secret, so "key" right after "crypto" is left alone (Go regexps have
// no look-behind; redactConfig checks the prefix itself).
var secretArg = regexp.MustCompile(`(?m)(^|\s)(crypto\s+)?((?:password|secret|key|key-string|pre-shared-key|snmp-server\s+community)\s+(?:[0-9]\s+)?)\S+`)

// userPassword matches the password of a user, which runs to the end of
// the line and may hold spaces.
var userPassword = regexp.MustCompile(`(?m)(\busername\s+\S+\s+(?:privilege\s+\d+\s+)?password\s+(?:[0-9]\s+)?)[^\n]+`)

// redactConfig returns config input fit for a log: passwords, secrets,
// keys and SNMP community strings, hashed or not, are replaced.
func redactConfig(input string) string {
	input = userPassword.ReplaceAllString(input, "${1}<redacted>")
	return secretArg.ReplaceAllStringFunc(input, func(m string) string {
		sm := secretArg.FindStringSubmatch(m)
		if sm[2] != "" && strings.HasPrefix(sm[3], "key") && !strings.HasPrefix(sm[3], "key-") {
			return m
		}
		return sm[1] + sm[2] + sm[3] + "<redacted>"
	})
}

// redactedError is an error whose text has been through redactConfig.
type redactedError struct{ error }

func (e redactedError) Error() string { return redactConfig(e.error.Error()) }
func (e redactedError) Unwrap() error { return e.error }

// save writes the running config to the startup config. A session
// broken by fn is replaced first: the changes it made are on the router
// either way, and saving does not depend on how they went.
func (s *session) save(ctx context.Context) error {
	if s.broken {
		s.st.closeConn()
		s.cl, s.broken = nil, false
	}
	cl, err := s.conn(ctx)
	if err != nil {
		return err
	}
	if err := s.fail(cl.Save(ctx)); err != nil {
		return err
	}
	s.st.unsaved = false
	tflog.Debug(ctx, "ios: saved the running config")
	return nil
}

// useRouter runs fn with exclusive access to the router. It reuses the
// session kept open by an earlier operation or opens one if fn needs it.
// Afterwards the session is discarded if any router command failed, and
// otherwise kept open until the idle timeout. It returns fn's error.
//
// With Config.SaveConfig, the running config is saved after fn when
// changes are unsaved and no other operation of this provider is waiting
// for the router. Terraform never says which operation is its last, so
// the last of a burst saves: an operation that finds others queued
// leaves the save to them. An operation that was not itself a change
// can be the one that saves. Changes still count when fn failed, since
// part of them may have reached the router. A failed save is returned
// with fn's error, and unsaved stays set, so the next operation retries.
func useRouter(ctx context.Context, cfg *Config, fn func(*session) error) error {
	if cfg == nil {
		return fmt.Errorf("ios: provider is not configured")
	}
	atomic.AddInt32(&cfg.waiting, 1)
	routerMu.Lock()
	atomic.AddInt32(&cfg.waiting, -1)
	defer routerMu.Unlock()

	if cfg.state == nil {
		cfg.state = &routerState{}
		states = append(states, cfg.state)
	}
	st := cfg.state
	// Cancel any pending idle close: bumping the generation makes a timer
	// that already fired (and is waiting for routerMu) do nothing.
	st.idleGen++
	if st.idleTimer != nil {
		st.idleTimer.Stop()
		st.idleTimer = nil
	}

	dial := cfg.dial
	if dial == nil {
		dial = dialRouter
	}
	s := &session{cfg: cfg, st: st, dial: dial}
	err := fn(s)
	if cfg.SaveConfig && st.unsaved && atomic.LoadInt32(&cfg.waiting) == 0 {
		if serr := s.save(ctx); serr != nil {
			err = errors.Join(err, fmt.Errorf("ios: the router was changed, but saving the running config (write memory) failed: %w", serr))
		}
	}

	if s.broken {
		tflog.Debug(ctx, "ios: closing router session after an error")
		st.closeConn()
	}
	if cfg.IdleTimeout <= 0 {
		// Keeping the session open is disabled.
		st.closeConn()
	}
	if st.conn != nil {
		gen := st.idleGen
		st.idleTimer = time.AfterFunc(cfg.IdleTimeout, func() {
			routerMu.Lock()
			defer routerMu.Unlock()
			if st.idleGen != gen {
				return
			}
			st.closeConn()
			st.idleTimer = nil
		})
	}
	return err
}
