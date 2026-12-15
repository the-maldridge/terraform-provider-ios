package client

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// These tests log in over real SSH to an in-process server that stands
// in for IOS 15.1: an RSA host key, and client keys taken only with
// ssh-rsa (SHA-1) signatures. Behind it is a shell that answers like a
// privilege 15 login ("rtr1#"), enough for Open and Close.

// fakeIOS is the stand-in server.
type fakeIOS struct {
	addr       string
	knownHosts string
	// logins counts accepted logins, by method.
	logins chan string
	// shells receives each session's shell when it ends.
	shells chan *iosShell
}

// newRSAKey makes a 2048-bit RSA key.
func newRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// startFakeIOS serves until the test ends. It accepts the public key
// of allowed, and password if it is not empty.
func startFakeIOS(t *testing.T, allowed ssh.PublicKey, password string) *fakeIOS {
	t.Helper()
	hostKey, err := ssh.NewSignerFromKey(newRSAKey(t))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIOS{logins: make(chan string, 10), shells: make(chan *iosShell, 10)}
	cfg := &ssh.ServerConfig{
		// IOS 15.1 verifies RSA client keys with ssh-rsa only.
		PublicKeyAuthAlgorithms: []string{ssh.KeyAlgoRSA},
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if allowed != nil && bytes.Equal(key.Marshal(), allowed.Marshal()) {
				f.logins <- "publickey"
				return nil, nil
			}
			return nil, errRefused
		},
	}
	if password != "" {
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if string(pw) == password {
				f.logins <- "password"
				return nil, nil
			}
			return nil, errRefused
		}
	}
	cfg.AddHostKey(hostKey)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	f.addr = ln.Addr().String()

	host, port, _ := net.SplitHostPort(f.addr)
	f.knownHosts = filepath.Join(t.TempDir(), "known_hosts")
	line := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(host, port))}, hostKey.PublicKey())
	if err := os.WriteFile(f.knownHosts, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c, cfg)
		}
	}()
	return f
}

type refusedError struct{}

func (refusedError) Error() string { return "refused" }

var errRefused = refusedError{}

// serve runs one connection: a session channel whose shell is an
// iosShell, until it logs out.
func (f *fakeIOS) serve(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "session only")
			continue
		}
		ch, chReqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range chReqs {
				_ = r.Reply(r.Type == "pty-req" || r.Type == "shell", nil)
			}
		}()
		sh := &iosShell{host: "rtr1"}
		_, _ = ch.Write([]byte("\r\n" + sh.prompt()))
		in := bufio.NewReader(ch)
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				break
			}
			line = strings.TrimRight(line, "\r\n")
			out, done := sh.run(line)
			if done {
				_, _ = ch.Write([]byte(line + "\r\n"))
				break
			}
			_, _ = ch.Write([]byte(line + "\r\n" + out + sh.prompt()))
		}
		f.shells <- sh
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		_ = ch.Close()
		return
	}
}

// iosShell is a privilege 15 IOS exec, as far as the collector and
// the session code need one: configuration mode, contexts entered by
// their first word and left with "exit" or "end", the usual
// rejections, and a line of output for any other show. Every command
// it was given is kept in sent.
type iosShell struct {
	host string
	// stack holds the configuration contexts entered, innermost last;
	// nil is privileged exec.
	stack []string
	sent  []string
}

func (sh *iosShell) prompt() string {
	if len(sh.stack) == 0 {
		return sh.host + "#"
	}
	return sh.host + "(" + sh.stack[len(sh.stack)-1] + ")#"
}

// iosContexts are the contexts a configuration line enters, by its
// first words.
var iosContexts = []struct{ prefix, context string }{
	{"interface ", "config-if"},
	{"controller ", "config-controller"},
	{"voice-port ", "config-voiceport"},
	{"dial-peer voice ", "config-dial-peer"},
	{"ephone-dn ", "config-ephone-dn"},
	{"ephone ", "config-ephone"},
	{"telephony-service", "config-telephony"},
	{"voice service voip", "conf-voi-serv"},
	{"sip", "conf-serv-sip"},
}

const invalidInput = "            ^\r\n% Invalid input detected at '^' marker.\r\n\r\n"

// run answers one line, and reports whether it logged out.
func (sh *iosShell) run(line string) (string, bool) {
	sh.sent = append(sh.sent, line)
	switch {
	case line == "":
		return "", false
	case strings.Contains(line, "badcommand123"), strings.Contains(line, "9/9"):
		return invalidInput, false
	}
	if len(sh.stack) == 0 {
		switch {
		case line == "exit":
			return "", true
		case line == "configure terminal":
			sh.stack = []string{"config"}
			return "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", false
		case line == "show running-config interface":
			return "% Incomplete command.\r\n\r\n", false
		case line == "show c":
			return "% Ambiguous command:  \"show c\"\r\n", false
		case strings.HasPrefix(line, "show "):
			return "output of " + line + "\r\n", false
		}
		return "", false
	}
	switch line {
	case "end":
		sh.stack = nil
		return "", false
	case "exit":
		sh.stack = sh.stack[:len(sh.stack)-1]
		return "", false
	}
	for _, c := range iosContexts {
		if strings.HasPrefix(line, c.prefix) {
			sh.stack = append(sh.stack, c.context)
			break
		}
	}
	return "", false
}

// writeKeyFile writes k unencrypted in OpenSSH format.
func writeKeyFile(t *testing.T, k *rsa.PrivateKey) string {
	t.Helper()
	block, err := ssh.MarshalPrivateKey(k, "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "id_rsa")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// startAgent serves an agent holding keys on a socket, and points
// SSH_AUTH_SOCK at it.
func startAgent(t *testing.T, keys ...*rsa.PrivateKey) {
	t.Helper()
	ring := agent.NewKeyring()
	for _, k := range keys {
		if err := ring.Add(agent.AddedKey{PrivateKey: k}); err != nil {
			t.Fatal(err)
		}
	}
	// A short path: unix socket paths are limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "ag")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = agent.ServeAgent(ring, c); _ = c.Close() }()
		}
	}()
	t.Setenv("SSH_AUTH_SOCK", sock)
}

// login opens and closes a session to f with cfg's credentials, and
// returns how the server let it in.
func login(t *testing.T, f *fakeIOS, cfg Config) (string, error) {
	t.Helper()
	host, port, _ := net.SplitHostPort(f.addr)
	cfg.Host = host
	cfg.Port, _ = strconv.Atoi(port)
	cfg.Username = "admin"
	cfg.KnownHosts = f.knownHosts
	cfg.Legacy = true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl, err := New(cfg)
	if err != nil {
		return "", err
	}
	if err := cl.Open(ctx); err != nil {
		_ = cl.Close(ctx)
		return "", err
	}
	if err := cl.Close(ctx); err != nil {
		return "", err
	}
	select {
	case how := <-f.logins:
		return how, nil
	default:
		t.Fatal("logged in, but the server saw no login")
		return "", nil
	}
}

func TestSSHPrivateKeyFile(t *testing.T) {
	k := newRSAKey(t)
	pub, _ := ssh.NewPublicKey(&k.PublicKey)
	f := startFakeIOS(t, pub, "")
	how, err := login(t, f, Config{PrivateKeyFile: writeKeyFile(t, k)})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if how != "publickey" {
		t.Fatalf("logged in by %s, want publickey", how)
	}
}

func TestSSHAgent(t *testing.T) {
	k := newRSAKey(t)
	pub, _ := ssh.NewPublicKey(&k.PublicKey)
	f := startFakeIOS(t, pub, "")
	// A refused key first, as an agent often holds: within the
	// router's two tries, the right one still gets through.
	startAgent(t, newRSAKey(t), k)
	how, err := login(t, f, Config{Agent: true})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if how != "publickey" {
		t.Fatalf("logged in by %s, want publickey", how)
	}
}

func TestSSHPasswordAfterRefusedKey(t *testing.T) {
	// The router does not know the key; the password still works.
	f := startFakeIOS(t, nil, "hunter2")
	how, err := login(t, f, Config{PrivateKeyFile: writeKeyFile(t, newRSAKey(t)), Password: "hunter2"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if how != "password" {
		t.Fatalf("logged in by %s, want password", how)
	}
}

func TestSSHKeyRefused(t *testing.T) {
	f := startFakeIOS(t, nil, "")
	if _, err := login(t, f, Config{PrivateKeyFile: writeKeyFile(t, newRSAKey(t))}); err == nil {
		t.Fatal("login with an unknown key succeeded")
	}
}

func TestLoadPrivateKey(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	k := newRSAKey(t)
	block, _ := ssh.MarshalPrivateKey(k, "")
	if err := os.WriteFile(filepath.Join(dir, "id_rsa"), pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	enc, _ := ssh.MarshalPrivateKeyWithPassphrase(k, "", []byte("pw"))
	if err := os.WriteFile(filepath.Join(dir, "id_enc"), pem.EncodeToMemory(enc), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPrivateKey("~/id_rsa"); err != nil {
		t.Errorf("LoadPrivateKey(~/id_rsa): %v", err)
	}
	if _, err := LoadPrivateKey("~/id_enc"); err == nil || !strings.Contains(err.Error(), "ssh_agent") {
		t.Errorf("LoadPrivateKey of an encrypted key = %v, want a pointer to ssh_agent", err)
	}
	if _, err := LoadPrivateKey("~/missing"); err == nil {
		t.Error("LoadPrivateKey of a missing file succeeded")
	}
}

func TestExecOptions(t *testing.T) {
	t.Setenv("HOME", "/home/op")
	got := execOptions(Config{PrivateKeyFile: "~/.ssh/id_rsa"})
	if len(got) != 1 || got[0] != "IdentityFile=/home/op/.ssh/id_rsa" {
		t.Errorf("execOptions = %v, want only the identity file", got)
	}
	if got := execOptions(Config{Legacy: true}); len(got) == 0 {
		t.Error("execOptions with Legacy has no legacy settings")
	}
}
