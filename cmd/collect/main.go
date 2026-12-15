// Command collect records a session with a live Cisco IOS router as a
// test fixture: a bowden transcript of every byte in both directions,
// plus the output of each command as plain files for the parser tests.
//
// It runs client.Collect, the sequence the fixture replay tests replay,
// so a new recording replays without any test changes.
//
// It uses the same environment variables as the provider:
//
//	IOS_HOST, IOS_USERNAME, and IOS_PASSWORD, IOS_PRIVATE_KEY_FILE or
//	IOS_SSH_AGENT=true (keys are tried first)
//
// and, when the login lands in user exec, IOS_ENABLE_PASSWORD; and
// writes to IOS_OUT, which must be set: write outside the repository,
// review the capture, scrub it, then copy it into fixtures/.
//
// Optional:
//
//	IOS_PORT            SSH port (default 22)
//	IOS_TRANSPORT       "ssh" (default, the built-in client), "exec" (the
//	                    system ssh binary, with your ~/.ssh/config) or
//	                    "serial" (the console; IOS_HOST is then not used)
//	IOS_SERIAL_DEVICE   console port for "serial", such as /dev/ttyUSB0;
//	                    setting it implies IOS_TRANSPORT=serial. The
//	                    console needs IOS_PASSWORD: it logs in in-band
//	IOS_SERIAL_BAUD     console speed (default 9600; cme00 runs at 115200)
//	IOS_LEGACY_SSH      "false" turns off the legacy SSH algorithms
//	                    (ssh-rsa and friends), which are on by default
//	IOS_KNOWN_HOSTS     known_hosts file (default ~/.ssh/known_hosts)
//
// The configuration contexts to enter and leave, to record their
// prompts. Each must exist on the router, because IOS creates what it
// is asked to enter; unset ones are not visited:
//
//	IOS_COLLECT_INTERFACE           e.g. FastEthernet0/0
//	IOS_COLLECT_CONTROLLER          e.g. "T1 0/0/0"
//	IOS_COLLECT_VOICE_PORT          e.g. 1/0/0
//	IOS_COLLECT_DIAL_PEER           e.g. "7830 pots"
//	IOS_COLLECT_EPHONE_DN           e.g. 1
//	IOS_COLLECT_EPHONE              e.g. 1
//	IOS_COLLECT_TELEPHONY_SERVICE   "true" to enter telephony-service
//	IOS_COLLECT_VOICE_SERVICE_VOIP  "true" to enter voice service voip
//	                                and its sip
//
// The router is left as it was found: the collection only enters and
// leaves existing contexts, and saves nothing. See cmd/collect/README.md.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/the-maldridge/bowden/transcript"
	bexec "github.com/the-maldridge/bowden/transport/exec"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// timeout bounds the whole collection.
const timeout = 5 * time.Minute

func main() {
	// With the exec transport, ssh runs this binary again to ask for the
	// password; this answers it and exits.
	bexec.AskpassMain()

	cfg := client.Config{
		Host:           os.Getenv("IOS_HOST"),
		Username:       os.Getenv("IOS_USERNAME"),
		Password:       os.Getenv("IOS_PASSWORD"),
		PrivateKeyFile: os.Getenv("IOS_PRIVATE_KEY_FILE"),
		Agent:          envBool("IOS_SSH_AGENT", false),
		EnablePassword: os.Getenv("IOS_ENABLE_PASSWORD"),
		Transport:      envOr("IOS_TRANSPORT", client.TransportSSH),
		KnownHosts:     os.Getenv("IOS_KNOWN_HOSTS"),
		Legacy:         envBool("IOS_LEGACY_SSH", true),
		SerialDevice:   os.Getenv("IOS_SERIAL_DEVICE"),
	}
	if cfg.SerialDevice != "" {
		cfg.Transport = client.TransportSerial
	}
	if b := os.Getenv("IOS_SERIAL_BAUD"); b != "" {
		n, err := strconv.Atoi(b)
		if err != nil {
			fatal("IOS_SERIAL_BAUD", err)
		}
		cfg.Baud = n
	}
	if p := os.Getenv("IOS_PORT"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			fatal("IOS_PORT", err)
		}
		cfg.Port = n
	}
	console := cfg.Transport == client.TransportSerial
	// device names the router end in the transcript and messages.
	device, deviceEnv := cfg.Host, "IOS_HOST"
	if console {
		device, deviceEnv = cfg.SerialDevice, "IOS_SERIAL_DEVICE"
	}
	out := os.Getenv("IOS_OUT")
	required := map[string]string{deviceEnv: device, "IOS_USERNAME": cfg.Username, "IOS_OUT": out}
	switch {
	case console:
		// The console has no keys: the password is typed in-band.
		required["IOS_PASSWORD"] = cfg.Password
	case cfg.Password == "" && cfg.PrivateKeyFile == "" && !cfg.Agent:
		fatal("missing environment", fmt.Errorf("IOS_PASSWORD, IOS_PRIVATE_KEY_FILE or IOS_SSH_AGENT must be set"))
	}
	for name, v := range required {
		if v == "" {
			fatal("missing environment", fmt.Errorf("%s must be set", name))
		}
	}
	opts := client.CollectOptions{
		Interface:        os.Getenv("IOS_COLLECT_INTERFACE"),
		Controller:       os.Getenv("IOS_COLLECT_CONTROLLER"),
		VoicePort:        os.Getenv("IOS_COLLECT_VOICE_PORT"),
		DialPeer:         os.Getenv("IOS_COLLECT_DIAL_PEER"),
		EphoneDN:         os.Getenv("IOS_COLLECT_EPHONE_DN"),
		Ephone:           os.Getenv("IOS_COLLECT_EPHONE"),
		TelephonyService: envBool("IOS_COLLECT_TELEPHONY_SERVICE", false),
		VoiceServiceVoIP: envBool("IOS_COLLECT_VOICE_SERVICE_VOIP", false),
	}
	if err := os.MkdirAll(filepath.Join(out, "shows"), 0o755); err != nil {
		fatal("creating output directory", err)
	}

	// The transcript is written as the session runs, so a failed run
	// still shows exactly what the router sent last.
	recPath := filepath.Join(out, "session.transcript")
	rec, err := os.Create(recPath)
	if err != nil {
		fatal("creating transcript", err)
	}
	defer rec.Close()
	cfg.Record = rec
	cfg.RecordHeader = []transcript.Field{
		{Key: "platform", Value: "cisco_ios"},
		{Key: "device", Value: device},
		{Key: "transport", Value: cfg.Transport},
		{Key: "source", Value: "cmd/collect"},
		{Key: "recorded", Value: time.Now().UTC().Format(time.RFC3339)},
	}
	if console {
		// The console login types the username in the session; a
		// replay needs it to match the recorded write.
		cfg.RecordHeader = append(cfg.RecordHeader, transcript.Field{Key: "username", Value: cfg.Username})
	}
	cfg.RecordHeader = append(cfg.RecordHeader, opts.Header()...)

	cl, err := client.New(cfg)
	if err != nil {
		fatal("configuring", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := cl.Open(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "hint: %s ends where the login stopped\n", recPath)
		fatal("opening session to "+device, err)
	}
	got := client.Collect(ctx, cl, opts)
	if err := cl.Close(ctx); err != nil {
		got.Errors = append(got.Errors, err)
	}

	files := make([]string, 0, len(got.Files))
	for name, content := range got.Files {
		if err := os.WriteFile(filepath.Join(out, name), []byte(content), 0o644); err != nil {
			fatal("writing "+name, err)
		}
		files = append(files, name)
	}
	sort.Strings(files)

	var b strings.Builder
	b.WriteString("collector run summary\n=====================\n")
	if len(got.Errors) == 0 {
		b.WriteString("status: ok\n")
	} else {
		b.WriteString("status: FAILED\n")
		for _, err := range got.Errors {
			fmt.Fprintf(&b, "  %v\n", err)
		}
	}
	b.WriteString("\nfiles captured:\n  session.transcript\n")
	for _, f := range files {
		b.WriteString("  " + f + "\n")
	}
	if err := os.WriteFile(filepath.Join(out, "summary.txt"), []byte(b.String()), 0o644); err != nil {
		fatal("writing summary", err)
	}
	if len(got.Errors) > 0 {
		for _, err := range got.Errors {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
		}
		fmt.Fprintf(os.Stderr, "the recording is in %s; sections are marked with N events\n", recPath)
		os.Exit(1)
	}
	fmt.Printf("fixtures written to %s\n", out)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// envBool reads a true/false variable, def when unset.
func envBool(k string, def bool) bool {
	v := os.Getenv(k)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		fatal(k, fmt.Errorf("must be true or false, got %q", v))
	}
	return b
}

func fatal(step string, err error) {
	fmt.Fprintf(os.Stderr, "fatal: %s: %v\n", step, err)
	os.Exit(1)
}
