package provider

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// Config holds the validated provider configuration, shared with resources
// and data sources through their Configure calls.
type Config struct {
	// Host is the router's address for SSH; empty when SerialDevice is
	// set.
	Host string
	// SerialDevice is the serial port the router's console is on, used
	// instead of SSH; SerialBaud is its speed, 0 for the usual 9600.
	SerialDevice string
	SerialBaud   int

	Username string
	Password string
	// PrivateKeyFile is an unencrypted private key to log in with.
	PrivateKeyFile string
	// SSHAgent offers the keys of the SSH agent at SSH_AUTH_SOCK.
	SSHAgent bool
	// EnablePassword is the enable password (or secret), when the login
	// lands in user exec and the router asks for one; may be empty.
	EnablePassword string
	// LegacySSH allows the old key exchanges, ssh-rsa host keys and CBC
	// ciphers older IOS releases (15.1 on a 2811) need.
	LegacySSH bool
	// IdleTimeout is how long the SSH session stays open with nothing to
	// do; 0 closes it after every operation.
	IdleTimeout time.Duration
	// SaveConfig runs "write memory" after changes; see useRouter.
	SaveConfig bool

	// waiting counts operations waiting for routerMu, so the last of a
	// burst of changes knows it is last and saves. Used only through
	// sync/atomic (a plain int32, so tests may copy a Config).
	waiting int32

	// state holds the show cache and kept-open SSH session shared by every
	// resource and data source of this provider instance; see routerState.
	// Created on first use.
	state *routerState
	// dial opens a router session; nil means dialRouter. Tests replace it
	// with a fake router.
	dial func(context.Context, *Config) (routerClient, error)
}

var _ provider.ProviderWithActions = (*iosProvider)(nil)

type iosProvider struct {
	version string
	// dial, when set, replaces dialRouter for every session; tests use it
	// to serve the provider against a fake router.
	dial func(context.Context, *Config) (routerClient, error)
}

type providerModel struct {
	Host           types.String `tfsdk:"host"`
	Username       types.String `tfsdk:"username"`
	Password       types.String `tfsdk:"password"`
	PrivateKeyFile types.String `tfsdk:"private_key_file"`
	SSHAgent       types.Bool   `tfsdk:"ssh_agent"`
	EnablePassword types.String `tfsdk:"enable_password"`
	SerialDevice   types.String `tfsdk:"serial_device"`
	SerialBaud     types.Int64  `tfsdk:"serial_baud"`

	SessionIdleTimeout types.String `tfsdk:"session_idle_timeout"`
	SaveConfig         types.Bool   `tfsdk:"save_config"`
	LegacySSH          types.Bool   `tfsdk:"legacy_ssh"`
}

// New returns a constructor for the provider, as providerserver expects.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &iosProvider{version: version}
	}
}

func (p *iosProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "ios"
	resp.Version = p.version
}

func (p *iosProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"host": schema.StringAttribute{
				Optional:    true,
				Description: "The hostname or IP address of the router to configure, over SSH. Set this or `serial_device`. May also be set with the IOS_HOST environment variable.",
			},
			"username": schema.StringAttribute{
				Optional:    true,
				Description: "The username used to authenticate to the router. May also be set with the IOS_USERNAME environment variable.",
			},
			"password": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "The password used to authenticate to the router. Needed unless `private_key_file` or `ssh_agent` is set; " +
					"with them it is tried after the keys. May also be set with the IOS_PASSWORD environment variable.",
			},
			"private_key_file": schema.StringAttribute{
				Optional: true,
				Description: "The path of an unencrypted private key to log in with, such as `~/.ssh/id_rsa` (a leading `~/` is the home directory). " +
					"IOS 15 takes RSA keys only, and signs with `ssh-rsa` (SHA-1), which the provider uses when the router does not say otherwise. " +
					"Keep an encrypted key in the SSH agent and set `ssh_agent` instead. May also be set with the IOS_PRIVATE_KEY_FILE environment variable.",
			},
			"ssh_agent": schema.BoolAttribute{
				Optional: true,
				Description: "Offer the keys of the SSH agent at `SSH_AUTH_SOCK`, after `private_key_file`. " +
					"The router counts every key it refuses against `ip ssh authentication-retries` and then hangs up, " +
					"so with many keys in the agent the right one may never be reached; `private_key_file` names one key. " +
					"Defaults to false. May also be set with the IOS_SSH_AGENT environment variable.",
			},
			"enable_password": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "The password \"enable\" asks for (the router's `enable secret` or `enable password`), when the login lands in user exec. " +
					"Not needed when the user logs in at privilege level 15. May also be set with the IOS_ENABLE_PASSWORD environment variable.",
			},
			"serial_device": schema.StringAttribute{
				Optional: true,
				Description: "The serial port the router's console is connected to, such as `/dev/ttyUSB0`, or better a name under `/dev/serial/by-id/` that stays the same. " +
					"The provider then works over the console instead of SSH, and logs in with `username` and `password`; keys are not used. " +
					"Conflicts with `host`. One of the two in the configuration wins over the other in the environment. " +
					"May also be set with the IOS_SERIAL_DEVICE environment variable.",
			},
			"serial_baud": schema.Int64Attribute{
				Optional: true,
				Description: "The speed of the console, always with 8 data bits, no parity and 1 stop bit. It must match `speed` under the router's `line con 0`. " +
					"Defaults to 9600. May also be set with the IOS_SERIAL_BAUD environment variable.",
				Validators: []validator.Int64{positive{}},
			},
			"session_idle_timeout": schema.StringAttribute{
				Optional: true,
				Description: "How long to keep the session to the router open with nothing to do, as a duration such as \"5s\" or \"1m\". " +
					"Terraform runs resource operations back to back, so keeping the session open lets them share one login; " +
					"a longer value holds one of the router's SSH sessions, or its console, for longer. \"0s\" logs in and out for every operation. " +
					"Defaults to \"5s\". May also be set with the IOS_SESSION_IDLE_TIMEOUT environment variable.",
				Validators: []validator.String{
					stringFunc{desc: "must be a non-negative duration such as \"5s\"", check: validateIdleTimeout},
				},
			},
			"legacy_ssh": schema.BoolAttribute{
				Optional: true,
				Description: "Allow the legacy SSH algorithms older IOS releases need and current clients disable: ssh-rsa (SHA-1) host keys, " +
					"SHA-1 key exchanges, CBC ciphers and SHA-1 MACs. Defaults to true, since IOS 15 offers nothing newer for host keys and key exchange; " +
					"set it to false for a router that supports current algorithms (such as IOS XE 16 and later). " +
					"May also be set with the IOS_LEGACY_SSH environment variable.",
			},
			"save_config": schema.BoolAttribute{
				Optional: true,
				Description: "Save the running config to the startup config (`write memory`) once the changes Terraform makes are done, " +
					"so they survive a reboot. The save runs when a change finishes and no other operation is waiting for the router, " +
					"so a batch of changes is saved once, at the end. Terraform starts a resource only after the resources it depends on " +
					"are done, so a configuration with dependencies may save more than once. A failed save fails the operation that ran it, " +
					"and the change is retried on the next apply. This saves the whole running config, including changes made outside Terraform. " +
					"Defaults to false: changes are made to the running config only. May also be set with the IOS_SAVE_CONFIG environment variable.",
			},
		},
	}
}

func (p *iosProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var m providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// boolValue is value for a bool, with def when neither the
	// attribute nor the environment sets it.
	boolValue := func(attr string, v types.Bool, env string, def bool) bool {
		switch {
		case v.IsUnknown():
			resp.Diagnostics.AddAttributeError(path.Root(attr), "Unknown provider configuration",
				fmt.Sprintf("%s is not known until apply. Set it statically or via the %s environment variable.", attr, env))
		case !v.IsNull():
			return v.ValueBool()
		case os.Getenv(env) != "":
			b, err := strconv.ParseBool(os.Getenv(env))
			if err != nil {
				resp.Diagnostics.AddAttributeError(path.Root(attr), "Invalid provider configuration",
					fmt.Sprintf("%s must be true or false, got %q", env, os.Getenv(env)))
			}
			return b
		}
		return def
	}
	// value returns the configured value, falling back to the environment
	// when the attribute is not set in configuration.
	value := func(attr string, v types.String, env string) string {
		if v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(attr), "Unknown provider configuration",
				fmt.Sprintf("%s is not known until apply; the provider needs it to connect to the router. Set it statically or via the %s environment variable.", attr, env))
			return ""
		}
		if v.IsNull() {
			return os.Getenv(env)
		}
		return v.ValueString()
	}
	cfg := &Config{
		Host:           value("host", m.Host, "IOS_HOST"),
		Username:       value("username", m.Username, "IOS_USERNAME"),
		Password:       value("password", m.Password, "IOS_PASSWORD"),
		SerialDevice:   value("serial_device", m.SerialDevice, "IOS_SERIAL_DEVICE"),
		PrivateKeyFile: value("private_key_file", m.PrivateKeyFile, "IOS_PRIVATE_KEY_FILE"),
		EnablePassword: value("enable_password", m.EnablePassword, "IOS_ENABLE_PASSWORD"),
		dial:           p.dial,
	}
	cfg.LegacySSH = boolValue("legacy_ssh", m.LegacySSH, "IOS_LEGACY_SSH", true)
	cfg.SSHAgent = boolValue("ssh_agent", m.SSHAgent, "IOS_SSH_AGENT", false)
	// What the configuration names wins over the environment, so a
	// variable left over in the shell does not send changes to another
	// router. Both in the same place is for validate to refuse.
	switch hostSet, serialSet := m.Host.ValueString() != "", m.SerialDevice.ValueString() != ""; {
	case hostSet && !serialSet:
		cfg.SerialDevice = ""
	case serialSet && !hostSet:
		cfg.Host = ""
	}
	if cfg.SerialDevice != "" {
		// The console asks for a password, never for a key.
		cfg.PrivateKeyFile, cfg.SSHAgent = "", false
		cfg.SerialBaud = baud(m.SerialBaud, &resp.Diagnostics)
	}
	idle := value("session_idle_timeout", m.SessionIdleTimeout, "IOS_SESSION_IDLE_TIMEOUT")
	cfg.SaveConfig = boolValue("save_config", m.SaveConfig, "IOS_SAVE_CONFIG", false)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg.IdleTimeout = defaultIdleTimeout
	if idle != "" {
		// The validator covers configuration; this also covers the
		// environment variable.
		if err := validateIdleTimeout(idle); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("session_idle_timeout"), "Invalid provider configuration",
				fmt.Sprintf("session_idle_timeout (or IOS_SESSION_IDLE_TIMEOUT) %s", err))
			return
		}
		cfg.IdleTimeout, _ = time.ParseDuration(idle)
	}
	if err := cfg.validate(); err != nil {
		resp.Diagnostics.AddError("Invalid provider configuration", err.Error())
		return
	}
	// Check the key and the agent now, so a mistake fails the plan
	// instead of the first login.
	if cfg.PrivateKeyFile != "" {
		if _, err := client.LoadPrivateKey(cfg.PrivateKeyFile); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("private_key_file"), "Invalid provider configuration", err.Error())
			return
		}
	}
	if cfg.SSHAgent && os.Getenv("SSH_AUTH_SOCK") == "" {
		resp.Diagnostics.AddAttributeError(path.Root("ssh_agent"), "Invalid provider configuration",
			"ssh_agent is set, but SSH_AUTH_SOCK is not: no SSH agent is running for Terraform")
		return
	}
	resp.ResourceData = cfg
	resp.DataSourceData = cfg
	resp.ActionData = cfg
}

func (p *iosProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewAAAResource,
		NewAccessListResource,
		NewBGPResource,
		NewDHCPExcludedResource,
		NewDHCPPoolResource,
		NewDNSResource,
		NewSpanningTreeVLANResource,
		NewNATSourceResource,
		NewApplicationServiceResource,
		NewCardTypeResource,
		NewControllerT1Resource,
		NewDialPeerCorCustomResource,
		NewDialPeerCorListResource,
		NewVoiceCardResource,
		NewMGCPResource,
		NewFrameRelayInterfaceResource,
		NewLicenseBootResource,
		NewDialPeerDataResource,
		NewDialPeerPOTSResource,
		NewPPPInterfaceResource,
		NewCEMInterfaceResource,
		NewBannerResource,
		NewVoiceSourceGroupResource,
		NewVoiceVADTimeResource,
		NewIPLocalPoolResource,
		NewBBAGroupResource,
		NewAAAAttributeListResource,
		NewDialPeerVoIPResource,
		NewDomainNameResource,
		NewEnableSecretResource,
		NewEphoneDNResource,
		NewEphoneResource,
		NewGWAccountingFileResource,
		NewHostnameResource,
		NewInterfaceResource,
		NewISDNInterfaceResource,
		NewISDNSwitchTypeResource,
		NewLineResource,
		NewLoggingResource,
		NewManagementServicesResource,
		NewNetworkClockResource,
		NewNTPResource,
		NewRSAKeyResource,
		NewPKITokenResource,
		NewSchedulerResource,
		NewServicesResource,
		NewSSHPubkeyResource,
		NewStaticRouteResource,
		NewTelephonyServiceResource,
		NewTFTPServerFileResource,
		NewUserResource,
		NewVoiceClassCodecResource,
		NewVoicePortResource,
		NewVoiceRTPResource,
		NewVoiceServiceVoIPResource,
		NewVoiceTranslationProfileResource,
		NewVoiceTranslationRuleResource,
	}
}

func (p *iosProvider) Actions(context.Context) []func() action.Action {
	return []func() action.Action{
		NewCreateCnfFilesAction,
		NewEphoneReloadAction,
	}
}

func (p *iosProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewEphonesDataSource,
		NewVersionDataSource,
		NewVoicePortsDataSource,
	}
}

// baud is the console speed from the configuration or the environment, 0
// when neither sets it.
func baud(v types.Int64, diags *diag.Diagnostics) int {
	const env = "IOS_SERIAL_BAUD"
	if v.IsUnknown() {
		diags.AddAttributeError(path.Root("serial_baud"), "Unknown provider configuration",
			"serial_baud is not known until apply. Set it statically or via the "+env+" environment variable.")
		return 0
	}
	if !v.IsNull() {
		return int(v.ValueInt64())
	}
	s := os.Getenv(env)
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		diags.AddAttributeError(path.Root("serial_baud"), "Invalid provider configuration",
			fmt.Sprintf("%s must be a speed such as 9600, got %q", env, s))
	}
	return n
}

// validateIdleTimeout checks a session idle timeout: a Go duration
// string that is not negative.
func validateIdleTimeout(s string) error {
	d, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("%q is not a duration such as \"5s\" or \"1m\"", s)
	}
	if d < 0 {
		return fmt.Errorf("%q must not be negative", s)
	}
	return nil
}

func (c *Config) validate() error {
	switch {
	case c.Host != "" && c.SerialDevice != "":
		return fmt.Errorf("host and serial_device (or IOS_HOST and IOS_SERIAL_DEVICE) are both set; set the one to connect with")
	case c.Host == "" && c.SerialDevice == "":
		return fmt.Errorf("host must be set in the provider configuration or via the IOS_HOST environment variable, or serial_device (IOS_SERIAL_DEVICE) to use the console")
	case c.Username == "":
		return fmt.Errorf("username must be set in the provider configuration or via the IOS_USERNAME environment variable")
	case c.Password == "" && c.SerialDevice != "":
		return fmt.Errorf("password must be set in the provider configuration or via the IOS_PASSWORD environment variable: the console does not take SSH keys")
	case c.Password == "" && c.PrivateKeyFile == "" && !c.SSHAgent:
		return fmt.Errorf("password, private_key_file or ssh_agent must be set in the provider configuration, or via the IOS_PASSWORD, IOS_PRIVATE_KEY_FILE or IOS_SSH_AGENT environment variable")
	}
	return nil
}
