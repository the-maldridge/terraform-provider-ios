package provider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"golang.org/x/crypto/ssh"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// TestProvider serves the provider and fetches its schema, which makes
// the framework validate every resource and data source schema.
func TestProvider(t *testing.T) {
	server, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatalf("NewProtocol6WithError: %v", err)
	}
	resp, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatalf("GetProviderSchema: %v", err)
	}
	for _, d := range resp.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Errorf("schema error: %s: %s", d.Summary, d.Detail)
		}
	}
	wantResources := []string{"ios_aaa", "ios_access_list", "ios_bgp", "ios_dhcp_excluded_address", "ios_dhcp_pool", "ios_dns", "ios_spanning_tree_vlan", "ios_nat_inside_source", "ios_application_service", "ios_card_type", "ios_controller_t1", "ios_dial_peer_cor_custom", "ios_dial_peer_cor_list", "ios_voice_card", "ios_mgcp", "ios_frame_relay_interface", "ios_license_boot", "ios_dial_peer_data", "ios_ppp_interface", "ios_cem_interface", "ios_banner", "ios_voice_source_group", "ios_voice_vad_time", "ios_ip_local_pool", "ios_bba_group_pppoe", "ios_aaa_attribute_list", "ios_dial_peer_pots", "ios_dial_peer_voip", "ios_domain_name", "ios_enable_secret", "ios_ephone", "ios_ephone_dn", "ios_gw_accounting_file", "ios_hostname", "ios_interface", "ios_isdn_interface", "ios_isdn_switch_type", "ios_line", "ios_logging", "ios_management_services", "ios_network_clock", "ios_ntp", "ios_pki_token", "ios_rsa_key", "ios_scheduler", "ios_services", "ios_ssh_pubkey", "ios_static_route", "ios_telephony_service", "ios_tftp_server_file", "ios_user", "ios_voice_class_codec", "ios_voice_port", "ios_voice_rtp", "ios_voice_service_voip", "ios_voice_translation_profile", "ios_voice_translation_rule"}
	for _, name := range wantResources {
		s, ok := resp.ResourceSchemas[name]
		if !ok {
			t.Errorf("resource %s not registered", name)
			continue
		}
		if !hasAttr(s, "id") {
			t.Errorf("resource %s has no id attribute", name)
		}
	}
	for _, name := range []string{"ios_create_cnf_files", "ios_ephone_reload"} {
		if _, ok := resp.ActionSchemas[name]; !ok {
			t.Errorf("action %s not registered", name)
		}
	}
	for _, name := range []string{"ios_ephones", "ios_version", "ios_voice_ports"} {
		if _, ok := resp.DataSourceSchemas[name]; !ok {
			t.Errorf("data source %s not registered", name)
		}
	}
}

func hasAttr(s *tfprotov6.Schema, name string) bool {
	for _, a := range s.Block.Attributes {
		if a.Name == name {
			return true
		}
	}
	return false
}

func TestConfigValidate(t *testing.T) {
	tests := map[string]struct {
		cfg     Config
		wantErr bool
		errMsg  string
	}{
		"valid": {
			cfg:     Config{Host: "10.0.0.1", Username: "admin", Password: "secret"},
			wantErr: false,
		},
		"missing host": {
			cfg:     Config{Username: "admin", Password: "secret"},
			wantErr: true,
			errMsg:  "host must be set",
		},
		"missing username": {
			cfg:     Config{Host: "10.0.0.1", Password: "secret"},
			wantErr: true,
			errMsg:  "username must be set",
		},
		"no password, key or agent": {
			cfg:     Config{Host: "10.0.0.1", Username: "admin"},
			wantErr: true,
			errMsg:  "password, private_key_file or ssh_agent must be set",
		},
		"key instead of password": {
			cfg: Config{Host: "10.0.0.1", Username: "admin", PrivateKeyFile: "/k"},
		},
		"host and console": {
			cfg:     Config{Host: "10.0.0.1", SerialDevice: "/dev/ttyS0", Username: "admin", Password: "secret"},
			wantErr: true,
			errMsg:  "both set",
		},
		"console without a password": {
			cfg:     Config{SerialDevice: "/dev/ttyS0", Username: "admin"},
			wantErr: true,
			errMsg:  "password must be set",
		},
		"console": {
			cfg: Config{SerialDevice: "/dev/ttyS0", Username: "admin", Password: "secret"},
		},
		"agent instead of password": {
			cfg: Config{Host: "10.0.0.1", Username: "admin", SSHAgent: true},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := tc.cfg.validate()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tc.errMsg) {
					t.Fatalf("expected error containing %q, got %q", tc.errMsg, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
		})
	}
}

func TestConfigureSerial(t *testing.T) {
	const dev = "/dev/ttyS9"
	tests := map[string]struct {
		set       map[string]any
		env       map[string]string
		host, dev string
		baud      int
		wantErr   string
	}{
		"attributes":                {set: map[string]any{"host": nil, "serial_device": dev, "serial_baud": 115200}, dev: dev, baud: 115200},
		"default speed":             {set: map[string]any{"host": nil, "serial_device": dev}, dev: dev},
		"environment":               {set: map[string]any{"host": nil}, env: map[string]string{"IOS_SERIAL_DEVICE": dev, "IOS_SERIAL_BAUD": "19200"}, dev: dev, baud: 19200},
		"speed attribute wins":      {set: map[string]any{"host": nil, "serial_device": dev, "serial_baud": 9600}, env: map[string]string{"IOS_SERIAL_BAUD": "19200"}, dev: dev, baud: 9600},
		"host beats environment":    {env: map[string]string{"IOS_SERIAL_DEVICE": dev, "IOS_SERIAL_BAUD": "fast"}, host: "h"},
		"console beats environment": {set: map[string]any{"host": nil, "serial_device": dev}, env: map[string]string{"IOS_HOST": "other"}, dev: dev},
		"both attributes":           {set: map[string]any{"serial_device": dev}, wantErr: "both set"},
		"both in the environment":   {set: map[string]any{"host": nil}, env: map[string]string{"IOS_HOST": "h", "IOS_SERIAL_DEVICE": dev}, wantErr: "both set"},
		"bad speed":                 {set: map[string]any{"host": nil, "serial_device": dev}, env: map[string]string{"IOS_SERIAL_BAUD": "fast"}, wantErr: "must be a speed"},
		"keys are left out":         {set: map[string]any{"host": nil, "serial_device": dev, "private_key_file": "/nonexistent", "ssh_agent": true}, dev: dev},
		"no password":               {set: map[string]any{"host": nil, "serial_device": dev, "password": nil, "ssh_agent": true}, wantErr: "does not take SSH keys"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			for _, e := range []string{"IOS_HOST", "IOS_PASSWORD", "IOS_SERIAL_DEVICE", "IOS_SERIAL_BAUD", "SSH_AUTH_SOCK"} {
				t.Setenv(e, tc.env[e])
			}
			cfg := configured(t, configure(t, tc.set), tc.wantErr)
			if tc.wantErr != "" {
				return
			}
			if cfg.Host != tc.host || cfg.SerialDevice != tc.dev || cfg.SerialBaud != tc.baud {
				t.Errorf("host %q, device %q, baud %d", cfg.Host, cfg.SerialDevice, cfg.SerialBaud)
			}
			if tc.dev != "" && (cfg.PrivateKeyFile != "" || cfg.SSHAgent) {
				t.Error("keys kept for the console")
			}
			cc := clientConfig(cfg)
			want := client.TransportSSH
			if tc.dev != "" {
				want = client.TransportSerial
			}
			if cc.Transport != want || cc.SerialDevice != tc.dev || cc.Baud != tc.baud || cc.Password != "p" {
				t.Errorf("client config: transport %q, device %q, baud %d", cc.Transport, cc.SerialDevice, cc.Baud)
			}
		})
	}
}

// configure runs the provider's Configure with set as its configuration;
// every attribute set leaves out is null. Host, username and password
// default to placeholders unless set names them (a nil value: null).
func configure(t *testing.T, set map[string]any) provider.ConfigureResponse {
	t.Helper()
	ctx := context.Background()
	p := &iosProvider{}
	var sresp provider.SchemaResponse
	p.Schema(ctx, provider.SchemaRequest{}, &sresp)
	typ := sresp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	given := map[string]any{"host": "h", "username": "u", "password": "p"}
	for k, v := range set {
		given[k] = v
	}
	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		v, ok := given[name]
		if !ok {
			v = nil
		}
		vals[name] = tftypes.NewValue(at, v)
	}
	req := provider.ConfigureRequest{Config: tfsdk.Config{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, vals)}}
	var resp provider.ConfigureResponse
	p.Configure(ctx, req, &resp)
	return resp
}

// configured checks resp has no error, or an error containing wantErr,
// and returns the configuration it made (nil after an error).
func configured(t *testing.T, resp provider.ConfigureResponse, wantErr string) *Config {
	t.Helper()
	if wantErr != "" {
		if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), wantErr) {
			t.Fatalf("diagnostics = %v, want error containing %q", resp.Diagnostics, wantErr)
		}
		return nil
	}
	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", resp.Diagnostics)
	}
	return resp.ResourceData.(*Config)
}

func TestConfigureIdleTimeout(t *testing.T) {
	tests := map[string]struct {
		config  any
		env     string
		want    time.Duration
		wantErr string
	}{
		"default":             {want: defaultIdleTimeout},
		"configured":          {config: "30s", want: 30 * time.Second},
		"disabled":            {config: "0s", want: 0},
		"from env":            {env: "1m", want: time.Minute},
		"config beats env":    {config: "2s", env: "1m", want: 2 * time.Second},
		"invalid env":         {env: "soon", wantErr: "not a duration"},
		"negative env":        {env: "-5s", wantErr: "must not be negative"},
		"empty env = default": {env: "", want: defaultIdleTimeout},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("IOS_SESSION_IDLE_TIMEOUT", tc.env)
			cfg := configured(t, configure(t, map[string]any{"session_idle_timeout": tc.config}), tc.wantErr)
			if cfg != nil && cfg.IdleTimeout != tc.want {
				t.Fatalf("IdleTimeout = %v, want %v", cfg.IdleTimeout, tc.want)
			}
		})
	}
}

// TestConfigureBools covers the boolean settings, which share one
// config-or-environment rule but not their defaults.
func TestConfigureBools(t *testing.T) {
	settings := []struct {
		attr, env string
		def       bool
		get       func(*Config) bool
	}{
		{"save_config", "IOS_SAVE_CONFIG", false, func(c *Config) bool { return c.SaveConfig }},
		{"legacy_ssh", "IOS_LEGACY_SSH", true, func(c *Config) bool { return c.LegacySSH }},
		{"ssh_agent", "IOS_SSH_AGENT", false, func(c *Config) bool { return c.SSHAgent }},
	}
	tests := map[string]struct {
		config  any
		env     string
		want    func(def bool) bool
		wantErr string
	}{
		"default":           {want: func(def bool) bool { return def }},
		"configured true":   {config: true, want: func(bool) bool { return true }},
		"configured false":  {config: false, want: func(bool) bool { return false }},
		"from env true":     {env: "true", want: func(bool) bool { return true }},
		"from env false":    {env: "false", want: func(bool) bool { return false }},
		"config beats env":  {config: false, env: "true", want: func(bool) bool { return false }},
		"invalid env":       {env: "sometimes", wantErr: "must be true or false"},
		"empty env default": {env: "", want: func(def bool) bool { return def }},
	}
	t.Setenv("SSH_AUTH_SOCK", "/nonexistent/agent.sock")
	for _, st := range settings {
		for name, tc := range tests {
			t.Run(st.attr+"/"+name, func(t *testing.T) {
				t.Setenv(st.env, tc.env)
				cfg := configured(t, configure(t, map[string]any{st.attr: tc.config}), tc.wantErr)
				if cfg != nil {
					if got, want := st.get(cfg), tc.want(st.def); got != want {
						t.Fatalf("%s = %v, want %v", st.attr, got, want)
					}
				}
			})
		}
	}
}

func TestConfigureKeys(t *testing.T) {
	dir := t.TempDir()
	key := writeKey(t, dir, "id_rsa", "")
	encrypted := writeKey(t, dir, "id_rsa_enc", "hunter2")
	garbage := filepath.Join(dir, "garbage")
	if err := os.WriteFile(garbage, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)

	tests := map[string]struct {
		set     map[string]any
		env     map[string]string
		wantErr string
		check   func(t *testing.T, c *Config)
	}{
		"key without password": {
			set: map[string]any{"password": nil, "private_key_file": key},
			check: func(t *testing.T, c *Config) {
				if c.PrivateKeyFile != key || c.Password != "" {
					t.Fatalf("PrivateKeyFile = %q, Password = %q", c.PrivateKeyFile, c.Password)
				}
			},
		},
		"key under home": {
			set: map[string]any{"private_key_file": "~/id_rsa"},
		},
		"key from env": {
			set: map[string]any{"password": nil},
			env: map[string]string{"IOS_PRIVATE_KEY_FILE": key},
			check: func(t *testing.T, c *Config) {
				if c.PrivateKeyFile != key {
					t.Fatalf("PrivateKeyFile = %q, want %q", c.PrivateKeyFile, key)
				}
			},
		},
		"missing key": {
			set:     map[string]any{"private_key_file": filepath.Join(dir, "nope")},
			wantErr: "reading the private key",
		},
		"encrypted key": {
			set:     map[string]any{"private_key_file": encrypted},
			wantErr: "use ssh_agent instead",
		},
		"not a key": {
			set:     map[string]any{"private_key_file": garbage},
			wantErr: "parsing the private key",
		},
		"agent without password": {
			set: map[string]any{"password": nil, "ssh_agent": true},
			env: map[string]string{"SSH_AUTH_SOCK": filepath.Join(dir, "agent.sock")},
		},
		"agent not running": {
			set:     map[string]any{"ssh_agent": true},
			env:     map[string]string{"SSH_AUTH_SOCK": ""},
			wantErr: "SSH_AUTH_SOCK is not",
		},
		"no way to log in": {
			set:     map[string]any{"password": nil},
			wantErr: "password, private_key_file or ssh_agent must be set",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("IOS_PASSWORD", "")
			t.Setenv("IOS_PRIVATE_KEY_FILE", "")
			t.Setenv("IOS_SSH_AGENT", "")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg := configured(t, configure(t, tc.set), tc.wantErr)
			if cfg != nil && tc.check != nil {
				tc.check(t, cfg)
			}
		})
	}
}

// writeKey writes a new 2048-bit RSA key (IOS 15 takes RSA only) in
// OpenSSH format to dir/name, encrypted when passphrase is set, and
// returns its path.
func writeKey(t *testing.T, dir, name, passphrase string) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(k, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(k, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
