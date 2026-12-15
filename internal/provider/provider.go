package provider

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Config holds the validated provider configuration, shared with resources
// and data sources through their Configure calls.
type Config struct {
	Host     string
	Username string
	Password string
	// EnablePassword is the enable password (or secret), when the login
	// lands in user exec and the router asks for one; may be empty.
	EnablePassword string
	// LegacySSH allows the old key exchanges, ssh-rsa host keys and CBC
	// ciphers older IOS releases need.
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

var _ provider.Provider = (*iosProvider)(nil)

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
	EnablePassword types.String `tfsdk:"enable_password"`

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
				Description: "The hostname or IP address of the router to configure, over SSH. May also be set with the IOS_HOST environment variable.",
			},
			"username": schema.StringAttribute{
				Optional:    true,
				Description: "The username used to authenticate to the router. May also be set with the IOS_USERNAME environment variable.",
			},
			"password": schema.StringAttribute{
				Optional:    true,
				Sensitive:   true,
				Description: "The password used to authenticate to the router. May also be set with the IOS_PASSWORD environment variable.",
			},
			"enable_password": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				Description: "The password \"enable\" asks for (the router's `enable secret` or `enable password`), when the login lands in user exec. " +
					"Not needed when the user logs in at privilege level 15. May also be set with the IOS_ENABLE_PASSWORD environment variable.",
			},
			"session_idle_timeout": schema.StringAttribute{
				Optional: true,
				Description: "How long to keep the SSH session to the router open with nothing to do, as a duration such as \"5s\" or \"1m\". " +
					"Terraform runs resource operations back to back, so keeping the session open lets them share one login; " +
					"a longer value holds one of the router's SSH sessions for longer. \"0s\" logs in and out for every operation. " +
					"Defaults to \"5s\". May also be set with the IOS_SESSION_IDLE_TIMEOUT environment variable.",
				Validators: []validator.String{
					stringFunc{desc: "must be a non-negative duration such as \"5s\"", check: validateIdleTimeout},
				},
			},
			"legacy_ssh": schema.BoolAttribute{
				Optional: true,
				Description: "Allow the legacy SSH algorithms older IOS releases need and current clients disable: ssh-rsa (SHA-1) host keys, " +
					"SHA-1 key exchanges, CBC ciphers and SHA-1 MACs. Defaults to false. " +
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
		EnablePassword: value("enable_password", m.EnablePassword, "IOS_ENABLE_PASSWORD"),
		dial:           p.dial,
	}
	switch {
	case m.LegacySSH.IsUnknown():
		resp.Diagnostics.AddAttributeError(path.Root("legacy_ssh"), "Unknown provider configuration",
			"legacy_ssh is not known until apply. Set it statically or via the IOS_LEGACY_SSH environment variable.")
	case !m.LegacySSH.IsNull():
		cfg.LegacySSH = m.LegacySSH.ValueBool()
	case os.Getenv("IOS_LEGACY_SSH") != "":
		v, err := strconv.ParseBool(os.Getenv("IOS_LEGACY_SSH"))
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("legacy_ssh"), "Invalid provider configuration",
				fmt.Sprintf("IOS_LEGACY_SSH must be true or false, got %q", os.Getenv("IOS_LEGACY_SSH")))
		}
		cfg.LegacySSH = v
	}
	idle := value("session_idle_timeout", m.SessionIdleTimeout, "IOS_SESSION_IDLE_TIMEOUT")
	switch {
	case m.SaveConfig.IsUnknown():
		resp.Diagnostics.AddAttributeError(path.Root("save_config"), "Unknown provider configuration",
			"save_config is not known until apply. Set it statically or via the IOS_SAVE_CONFIG environment variable.")
	case !m.SaveConfig.IsNull():
		cfg.SaveConfig = m.SaveConfig.ValueBool()
	case os.Getenv("IOS_SAVE_CONFIG") != "":
		v, err := strconv.ParseBool(os.Getenv("IOS_SAVE_CONFIG"))
		if err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("save_config"), "Invalid provider configuration",
				fmt.Sprintf("IOS_SAVE_CONFIG must be true or false, got %q", os.Getenv("IOS_SAVE_CONFIG")))
		}
		cfg.SaveConfig = v
	}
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
	resp.ResourceData = cfg
	resp.DataSourceData = cfg
}

func (p *iosProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{}
}

func (p *iosProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{}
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
	case c.Host == "":
		return fmt.Errorf("host must be set in the provider configuration or via the IOS_HOST environment variable")
	case c.Username == "":
		return fmt.Errorf("username must be set in the provider configuration or via the IOS_USERNAME environment variable")
	case c.Password == "":
		return fmt.Errorf("password must be set in the provider configuration or via the IOS_PASSWORD environment variable")
	}
	return nil
}
