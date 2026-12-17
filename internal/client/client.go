// Package client drives the CLI of routers running Cisco IOS through a
// bowden session.
//
// It is the one place the provider and the fixture collector open,
// drive and close sessions, and it replays recorded sessions
// (transcripts) in tests without a router.
package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/the-maldridge/bowden"
	"github.com/the-maldridge/bowden/channel"
	"github.com/the-maldridge/bowden/term"
	"github.com/the-maldridge/bowden/transcript"
	"github.com/the-maldridge/bowden/transport"
	bexec "github.com/the-maldridge/bowden/transport/exec"
	bserial "github.com/the-maldridge/bowden/transport/serial"
	bssh "github.com/the-maldridge/bowden/transport/ssh"
	"golang.org/x/crypto/ssh"
)

// Transports Config.Transport accepts.
const (
	// TransportSSH is the built-in SSH client (the default). It
	// authenticates at the protocol layer and checks the router's host
	// key against Config.KnownHosts.
	TransportSSH = "ssh"
	// TransportExec runs the system ssh binary, so it uses the caller's
	// ~/.ssh/config, keys and known_hosts. A program that uses it with a
	// password must call exec.AskpassMain first thing in main.
	TransportExec = "exec"
	// TransportSerial is the router's console port, at
	// Config.SerialDevice. The login happens in the session, at the
	// console's "Username:" prompt.
	TransportSerial = "serial"
)

// DefaultBaud is the IOS console speed out of the box, 9600 8N1. A
// router may be set faster with "speed" under "line con 0" (cme00 runs
// at 115200), so the speed is a setting.
const DefaultBaud = 9600

// Config holds everything needed to open a session to a router.
type Config struct {
	// Host is the router address.
	Host string
	// Port defaults to 22 when zero.
	Port int
	// Username and Password log in.
	Username string
	Password string
	// PrivateKeyFile is an unencrypted private key to log in with; "~/"
	// at its start is the home directory. An encrypted key belongs in
	// the SSH agent instead (Agent).
	PrivateKeyFile string
	// Agent offers the keys of the SSH agent at SSH_AUTH_SOCK.
	//
	// Keys are offered before the password, PrivateKeyFile first, then
	// the agent's in its order. IOS counts every refused key against
	// "ip ssh authentication-retries" (2 on cme00) and then hangs up,
	// so an agent holding many keys can use up the tries before the
	// right key, or the password, is reached.
	Agent bool
	// EnablePassword answers the prompt "enable" shows, when a login
	// lands in user exec and the router asks for one.
	EnablePassword string
	// Transport is TransportSSH (the default), TransportExec or
	// TransportSerial.
	Transport string
	// SerialDevice is the console's serial port for TransportSerial,
	// best given as a stable /dev/serial/by-id/... name.
	SerialDevice string
	// Baud is the console speed; 0 means DefaultBaud. The line is
	// always 8N1 without flow control.
	Baud int
	// KnownHosts is the known_hosts file the SSH transport checks the
	// host key against. Empty means ~/.ssh/known_hosts. The exec
	// transport uses ssh's own setting unless this is set.
	KnownHosts string
	// Legacy enables the key exchanges, host key types (ssh-rsa), ciphers
	// and MACs that current SSH clients disable but older IOS releases
	// still need. See the provider's legacy_ssh.
	Legacy bool
	// Record, when set, receives a transcript of the session: every byte
	// in both directions, the passwords excepted (SSH authenticates
	// before the shell starts; the console password and the enable
	// password are written as secrets, which the transcript does not
	// keep).
	Record io.Writer
	// RecordHeader is written at the top of the transcript.
	RecordHeader []transcript.Field
}

// Client is an open (or openable) session to a router.
type Client struct {
	dial  func(context.Context) (transport.Conn, error)
	cfg   Config
	conn  transport.Conn
	rec   *transcript.Recorder
	rp    *transcript.Replayer
	s     *bowden.Session
	label string

	// log tells of the log messages taken out, on a console.
	log *consoleLog
}

// New builds an unopened client for a live router.
func New(cfg Config) (*Client, error) {
	if cfg.Port == 0 {
		cfg.Port = 22
	}
	var d transport.Dialer
	switch cfg.Transport {
	case TransportSSH, "":
		kh := cfg.KnownHosts
		if kh == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("ios: finding known_hosts: %w", err)
			}
			kh = filepath.Join(home, ".ssh", "known_hosts")
		}
		var signers []ssh.Signer
		if cfg.PrivateKeyFile != "" {
			signer, err := LoadPrivateKey(cfg.PrivateKeyFile)
			if err != nil {
				return nil, err
			}
			signers = append(signers, signer)
		}
		d = bssh.Config{
			Addr:       net.JoinHostPort(strings.Trim(cfg.Host, "[]"), strconv.Itoa(cfg.Port)),
			User:       cfg.Username,
			Password:   cfg.Password,
			Signers:    signers,
			Agent:      cfg.Agent,
			KnownHosts: kh,
			Legacy:     cfg.Legacy,
		}
	case TransportSerial:
		if cfg.SerialDevice == "" {
			return nil, errors.New("ios: the serial transport needs a serial device")
		}
		if cfg.Baud == 0 {
			cfg.Baud = DefaultBaud
		}
		// Not HangupOnClose: one program at a time types on a console,
		// and dropping DTR resets some adapters.
		sd := bserial.Config{Device: cfg.SerialDevice, Baud: cfg.Baud}
		return &Client{dial: sd.Dial, cfg: cfg, label: cfg.SerialDevice}, nil
	case TransportExec:
		d = bexec.Config{
			Host:       cfg.Host,
			Port:       cfg.Port,
			User:       cfg.Username,
			Password:   cfg.Password,
			KnownHosts: cfg.KnownHosts,
			Options:    execOptions(cfg),
		}
	default:
		return nil, fmt.Errorf("ios: unknown transport %q (expected %q, %q or %q)", cfg.Transport, TransportSSH, TransportExec, TransportSerial)
	}
	return &Client{dial: d.Dial, cfg: cfg, label: cfg.Host}, nil
}

// NewFromFixture builds a client that replays the transcript at path
// instead of connecting to a router. Chunking decides how recorded reads
// are delivered: tests run all three, so a session must not depend on
// how output happens to split. Done reports whether the replay was used
// up.
func NewFromFixture(path string, chunking transcript.Chunking) (*Client, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("ios: reading fixture: %w", err)
	}
	defer f.Close()
	tr, err := transcript.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("ios: reading fixture %s: %w", path, err)
	}
	return newReplay(tr, chunking, path), nil
}

func newReplay(tr *transcript.Transcript, chunking transcript.Chunking, label string) *Client {
	rp := transcript.NewReplayer(tr, transcript.ReplayOptions{Chunking: chunking})
	// A console recording logs in inside the session, so the replay
	// needs the transport and the username it typed (the password is a
	// secret write, matched whatever it is).
	cfg := Config{}
	cfg.Transport, _ = tr.Get("transport")
	cfg.Username, _ = tr.Get("username")
	return &Client{
		dial:  func(context.Context) (transport.Conn, error) { return rp, nil },
		cfg:   cfg,
		rp:    rp,
		label: label,
	}
}

// console reports whether the session runs over the serial console.
func (cl *Client) console() bool { return cl.cfg.Transport == TransportSerial }

// newline is what ends a line: the console takes "\r", as a terminal's
// Enter key sends; SSH "\n".
func (cl *Client) newline() string {
	if cl.console() {
		return consoleNewline
	}
	return "\n"
}

// platform is the IOS platform for this client's transport.
func (cl *Client) platform() *bowden.Platform {
	p := platform(cl.cfg.EnablePassword)
	if cl.console() {
		p.Newline = consoleNewline
		p.OnOpen = func(ctx context.Context, s *bowden.Session) error {
			loggedIn := false
			err := consoleOnOpen(cl.cfg.Username, cl.cfg.Password, func() { loggedIn = true })(ctx, s)
			if err != nil && loggedIn {
				// bowden closes the port when this returns, so a
				// login that went no further (a refused enable) has
				// to be undone here.
				abandonConsole(ctx, cl.conn)
			}
			return err
		}
		p.Normalizer = func() term.Normalizer { return newConsoleLines(cl.log) }
		p.OnClose = consoleOnClose
	}
	return p
}

// Time limits on the console. SSH notices a router that is gone; a
// serial line only goes quiet, and Terraform's requests carry no
// deadline of their own.
const (
	consoleLoginTime = time.Minute
	// A command may print a whole configuration at 9600 baud, a
	// kilobyte a second.
	consoleCommandTime = 5 * time.Minute
)

// limit bounds an operation on the console; over SSH it does nothing.
func (cl *Client) limit(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if !cl.console() {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// Open connects, logs in and gets the session to a privileged exec
// prompt with paging and line wrapping off (see onOpen).
func (cl *Client) Open(ctx context.Context) error {
	ctx, cancel := cl.limit(ctx, consoleLoginTime)
	defer cancel()
	conn, err := cl.dial(ctx)
	if err != nil {
		return fmt.Errorf("ios: connecting to %s: %w", cl.label, err)
	}
	if cl.cfg.Record != nil {
		enc, err := transcript.NewEncoder(cl.cfg.Record, cl.cfg.RecordHeader)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("ios: starting the transcript: %w", err)
		}
		cl.rec = transcript.NewRecorder(conn, enc)
		conn = cl.rec
	}
	if cl.console() {
		cl.log = &consoleLog{}
		conn = &consoleConn{Conn: conn, log: cl.log}
	}
	cl.conn = conn
	s, err := bowden.Open(ctx, conn, cl.platform(), bowden.Options{})
	if err != nil {
		return fmt.Errorf("ios: opening session to %s: %w", cl.label, err)
	}
	cl.s = s
	return nil
}

// Close logs out and closes the connection.
func (cl *Client) Close(ctx context.Context) error {
	if cl.s == nil {
		if cl.conn != nil {
			return cl.conn.Close()
		}
		return nil
	}
	if cl.console() && cl.s.Err() != nil {
		// bowden does not log out of a failed session. Over SSH the
		// connection ends it; a console would stay logged in, at
		// privileged exec, for whoever uses it next.
		abandonConsole(ctx, cl.conn)
	}
	err := cl.s.Close(ctx)
	if cl.rec != nil {
		err = errors.Join(err, cl.rec.Err())
	}
	if err != nil {
		return fmt.Errorf("ios: closing session: %w", err)
	}
	return nil
}

// Done reports whether a replayed session used up its recording: every
// recorded write was made and all recorded output read. It is nil for a
// live session.
func (cl *Client) Done() error {
	if cl.rp == nil {
		return nil
	}
	return cl.rp.Done()
}

// Note marks a section in the recording of a session, if it is being
// recorded.
func (cl *Client) Note(text string) {
	if cl.rec != nil {
		cl.rec.Note(text)
	}
}

// Send sends one command in mode and returns its output. A command the
// router rejects (see failures) returns its output and a
// *bowden.RejectedError.
func (cl *Client) Send(ctx context.Context, mode, input string) (string, error) {
	if cl.s == nil {
		return "", errors.New("ios: session is not open")
	}
	ctx, cancel := cl.limit(ctx, consoleCommandTime)
	defer cancel()
	r, err := cl.s.Send(ctx, mode, input)
	out := ""
	if r != nil {
		out = r.Output
	}
	if err != nil {
		return out, fmt.Errorf("ios: sending %q: %w", input, err)
	}
	return out, nil
}

// consoleShowTries is how often Show asks on a console whose log messages
// keep landing in the output.
const consoleShowTries = 5

// Show runs a show command in privileged exec and returns its output. On
// the console it asks again when a log message came in the middle: a line
// may be missing then, and a missing line of the configuration reads as
// something that is not there.
func (cl *Client) Show(ctx context.Context, command string) (string, error) {
	if cl.log == nil {
		return cl.Send(ctx, ModePrivileged, command)
	}
	for range consoleShowTries {
		cl.log.reset()
		out, err := cl.Send(ctx, ModePrivileged, command)
		if err != nil || !cl.log.took() {
			return out, err
		}
	}
	return "", fmt.Errorf("ios: log messages on the console came in the middle of %q %d times in a row; show fewer there, such as with \"logging console errors\" or \"no logging console\"", command, consoleShowTries)
}

// Save writes the running config to the startup config ("write memory",
// which answers "Building configuration..." and "[OK]" and asks
// nothing, unlike "copy running-config startup-config").
func (cl *Client) Save(ctx context.Context) error {
	_, err := cl.Send(ctx, ModePrivileged, "write memory")
	return err
}

// Enter moves the session to mode.
func (cl *Client) Enter(ctx context.Context, mode string) error {
	if cl.s == nil {
		return errors.New("ios: session is not open")
	}
	if err := cl.s.Enter(ctx, mode); err != nil {
		return fmt.Errorf("ios: entering %s: %w", mode, err)
	}
	return nil
}

// Prompt sends an empty line and returns the prompt that answers it,
// without trailing spaces. The provider checks it before reusing an
// idle session. A line that is not a known prompt is an error.
func (cl *Client) Prompt(ctx context.Context) (string, error) {
	if cl.s == nil {
		return "", errors.New("ios: session is not open")
	}
	ctx, cancel := cl.limit(ctx, consoleCommandTime)
	defer cancel()
	cl.s.Channel().Discard()
	if err := cl.s.Channel().Write(ctx, []byte(cl.newline())); err != nil {
		return "", fmt.Errorf("ios: probing: %w", err)
	}
	r, err := cl.s.WaitPrompt(ctx)
	if err != nil {
		return "", fmt.Errorf("ios: probing: %w", err)
	}
	return r.Prompt, nil
}

// SendConfig sends configuration in configuration mode and returns to
// privileged exec. It is the unit of every resource change.
//
// input may span lines: IOS takes configuration one line at a time and
// prints a prompt after each, so each line is sent on its own, without
// the indentation running-config uses. A line that enters a context
// ("interface GigabitEthernet0/1", "router ospf 1") stays in
// configuration mode, whose prompt covers every context.
//
// It returns what the router said to the lines, "" when it took them
// silently as it usually does: IOS refuses some settings in plain words
// that are not in failures.
//
// Returning to privileged exec is best effort: the change has been
// applied by then and must not be reported as failed. A session left elsewhere fails the provider's probe and is
// replaced.
func (cl *Client) SendConfig(ctx context.Context, input string) (string, error) {
	if cl.s == nil {
		return "", errors.New("ios: session is not open")
	}
	if m := bannerChange.FindStringSubmatch(input); m != nil {
		ctx, cancel := cl.limit(ctx, consoleCommandTime)
		defer cancel()
		if err := cl.sendBanner(ctx, m[1], m[2]); err != nil {
			return "", fmt.Errorf("ios: sending banner: %w", err)
		}
		_ = cl.s.Enter(ctx, ModePrivileged)
		return "", nil
	}
	var lines []string
	for _, line := range strings.Split(input, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return "", errors.New("ios: sending config: empty input")
	}
	ctx, cancel := cl.limit(ctx, consoleCommandTime)
	defer cancel()
	var results []*bowden.Result
	var err error
	for _, line := range lines {
		var r *bowden.Result
		if r, err = cl.s.Dialog(ctx, ModeConfig, line, cl.questions(line)...); r != nil {
			results = append(results, r)
		}
		if err != nil {
			break
		}
	}
	if err != nil {
		var rejected *bowden.RejectedError
		if errors.As(err, &rejected) && len(results) > 0 {
			// The last result is the rejected line's; err quotes it.
			results = results[:len(results)-1]
		}
		if said := answers(results); said != "" {
			// A line that enters a context can be refused in words that
			// are not in failures; the next line then fails in the wrong
			// context, and only the earlier answer says why.
			return said, fmt.Errorf("ios: sending config: %w (before that, the router said: %s)", err, said)
		}
		return "", fmt.Errorf("ios: sending config: %w", err)
	}
	_ = cl.s.Enter(ctx, ModePrivileged)
	return answers(results), nil
}

// A typed answer is sent Raw: bowden would otherwise swallow its echo
// with the newline, leaving the next prompt on the question's line.

// confirm is how IOS ends a question that Enter says yes to.
var confirm = channel.Contains(`\[confirm\]`)

// questions are the answers to what the router may ask about a line of
// configuration. Only a line known to be asked about has any: agreeing
// to a question nobody expected could do harm.
func (cl *Client) questions(line string) []channel.Step {
	if strings.HasPrefix(line, "no username ") {
		// "This operation will remove all username related
		// configurations with same name.", "Do you want to continue?
		// [confirm]". One key answers it. VERIFY: from Cisco
		// documentation; cme00 removes a user without asking.
		return []channel.Step{{Name: "remove the user", When: confirm, Send: cl.newline(), Raw: true}}
	}
	if line == integrateLine {
		// Recorded on a 3825, IOS 15.0(1)M4: '%% This will enable the
		// interface to "integrated service" mode', '%% Command "isdn
		// incoming-voice voice" will be removed', "%% You may want to
		// shutdown the interface first. [confirm]". Turning it off
		// asks nothing.
		return []channel.Step{{Name: "integrate call types", When: confirm, Send: cl.newline(), Raw: true}}
	}
	if strings.HasPrefix(line, zeroizeRSAPrefix) {
		// Recorded on a 3825, IOS 15.0(1)M4: "% Keys to be removed
		// are named named 'NAME'.", "% All router certs issued using
		// these keys will also be removed.", "Do you really want to
		// remove these keys? [yes/no]: ".
		return []channel.Step{{Name: "remove the key", When: zeroizeKeys, Send: "yes" + cl.newline(), Raw: true}}
	}
	if strings.HasPrefix(line, generateRSAPrefix) {
		// Over a key of the same name a 3825 on IOS 15.0(1)M4 asks
		// nothing: "% You already have RSA keys defined named NAME.",
		// "% They will be replaced.". Other releases are documented to
		// ask "Do you really want to replace them? [yes/no]: "
		// (VERIFY). The provider only makes a key over another when
		// that is what it is doing, so the answer is yes.
		return []channel.Step{{Name: "replace the key", When: replaceKeys, Send: "yes" + cl.newline(), Raw: true}}
	}
	if strings.HasPrefix(line, "no ip nat inside source ") {
		// "Dynamic mapping in use, do you want to delete all entries?
		// [no]:". Without the translations gone the rule stays. VERIFY:
		// from Cisco documentation.
		return []channel.Step{{Name: "drop the translations", When: translations, Send: "yes" + cl.newline(), Raw: true}}
	}
	return nil
}

// What IOS asks about RSA keys.
var (
	zeroizeKeys = channel.Contains(`remove these keys\? \[yes/no\]:`)
	replaceKeys = channel.Contains(`replace them\? \[yes/no\]:`)
)

// translations is what IOS asks before it removes a NAT rule in use.
var translations = channel.Contains(`delete all entries\? \[no\]:`)

// answers joins what the router said to each line, on one line for a
// message. The lines themselves are left out: they may hold secrets.
func answers(results []*bowden.Result) string {
	var said []string
	for _, r := range results {
		if out := strings.Join(strings.Fields(r.Output), " "); out != "" {
			said = append(said, out)
		}
	}
	return strings.Join(said, "; ")
}

// execOptions are the ssh -o settings for cfg. ssh uses the agent and
// its own keys by itself; a private key file is added to them. Agent
// cannot turn the agent off there: ssh_config decides.
func execOptions(cfg Config) []string {
	opts := legacyOptions(cfg.Legacy)
	if cfg.PrivateKeyFile != "" {
		opts = append(opts, "IdentityFile="+expandHome(cfg.PrivateKeyFile))
	}
	return opts
}

// LoadPrivateKey reads and parses the unencrypted private key at path
// ("~/" at its start is the home directory). The provider calls it when
// configured, so a bad key fails there rather than at the first login.
func LoadPrivateKey(path string) (ssh.Signer, error) {
	pem, err := os.ReadFile(expandHome(path))
	if err != nil {
		return nil, fmt.Errorf("ios: reading the private key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(pem)
	if _, ok := err.(*ssh.PassphraseMissingError); ok {
		return nil, fmt.Errorf("ios: the private key %s is encrypted: add it to the SSH agent and use ssh_agent instead", path)
	}
	if err != nil {
		return nil, fmt.Errorf("ios: parsing the private key %s: %w", path, err)
	}
	return signer, nil
}

// expandHome replaces a leading "~/" with the home directory, as a
// shell would; Terraform passes paths through as written.
func expandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

// legacyOptions are the ssh -o settings that match bowden's Legacy mode
// for the exec transport.
// VERIFY against the router: which of these it needs.
func legacyOptions(legacy bool) []string {
	if !legacy {
		return nil
	}
	return []string{
		"KexAlgorithms=+diffie-hellman-group14-sha1,diffie-hellman-group1-sha1",
		"HostKeyAlgorithms=+ssh-rsa",
		"PubkeyAcceptedAlgorithms=+ssh-rsa",
		"Ciphers=+aes128-cbc,aes192-cbc,aes256-cbc,3des-cbc",
		"MACs=+hmac-sha1",
	}
}
