package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = (*lineResource)(nil)
	_ resource.ResourceWithImportState    = (*lineResource)(nil)
	_ resource.ResourceWithValidateConfig = (*lineResource)(nil)
)

type lineResource struct {
	cfg *Config
}

type lineModel struct {
	ID          types.String `tfsdk:"id"`
	Line        types.String `tfsdk:"line"`
	Login       types.String `tfsdk:"login_authentication"`
	Exec        types.String `tfsdk:"authorization_exec"`
	Privilege   types.Int64  `tfsdk:"privilege_level"`
	ExecTimeout types.Int64  `tfsdk:"exec_timeout"`
	Input       types.Set    `tfsdk:"transport_input"`
	Speed       types.Int64  `tfsdk:"speed"`
	Synchronous types.Bool   `tfsdk:"logging_synchronous"`
	AutoPPP     types.Bool   `tfsdk:"autoselect_ppp"`
	AutoLogin   types.Bool   `tfsdk:"autoselect_during_login"`
	Modem       types.String `tfsdk:"modem"`
	LoginTime   types.Int64  `tfsdk:"login_timeout_response"`
}

// NewLineResource returns the ios_line resource.
func NewLineResource() resource.Resource { return &lineResource{} }

func (r *lineResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_line"
}

func (r *lineResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	number := func(desc string, v validator.Int64, def int64) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional:    true,
			Computed:    true,
			Description: desc,
			Default:     int64default.StaticInt64(def),
			Validators:  []validator.Int64{v},
		}
	}
	list := func(desc, name string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Computed:    true,
			Description: desc + " `default` is the list of lines that name none. Any other must exist in `" + name + "` of `ios_aaa`: refer to that resource with `depends_on`.",
			Default:     stringdefault.StaticString(client.DefaultList),
			Validators:  []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages the settings of a line: the console, the auxiliary port, async lines, or a range of the virtual terminals SSH sessions use. " +
			"The line must already be there, with the range as the running config has it. Creating this resource takes it over. " +
			"**A setting that is left out is removed from the line**, which then has the default of IOS. What this resource has no setting for, such as access classes and line passwords, stays.\n\n" +
			lockoutText + "\n\n" +
			"**Destroying it removes the settings below from the line**, which returns to the defaults of IOS. That can lock you out.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The name of the line.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"line": schema.StringAttribute{
				Required:      true,
				Description:   "The line as the running config names it: `con 0`, `aux 0`, or a range such as `vty 0 4`. Changing it leaves the old line as it is and takes over the new one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a line such as con 0, vty 0 4 or 4/0 4/23", check: validateLine}},
			},
			"login_authentication": list("The list that decides who may log in (`login authentication`).", "authentication_login"),
			"authorization_exec":   list("The list that decides the privilege of who logs in (`authorization exec`).", "authorization_exec"),
			"privilege_level": number("The privilege of who logs in, from 0 to 15, unless the `authorization_exec` list says otherwise (`privilege level`). "+
				"**With 15, everyone who gets in on the line can do everything.**", between{0, 15}, 1),
			"exec_timeout": number("After how many seconds without input a session ends (`exec-timeout`): at least 60, or 0 for never. The router's own default is 600.", execTimeout{}, client.DefaultExecTimeout),
			"transport_input": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,

				Description: "The protocols that may connect (`transport input`): `ssh`, `telnet`, or `all` or `none` on its own. Not for the console. Omit it to remove the line: what the router then does depends on the release.",

				Validators: []validator.Set{transports{}},
			},
			"speed": speedIfPresent(number("The speed of the console or auxiliary port in bit/s, such as 9600. Not for virtual terminals. "+
				"Over the console it cannot be changed, as the session would end; over SSH, remember to change the `serial_baud` of providers that use the console.", baudRate{}, client.DefaultBaud)),
			"autoselect_ppp": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether a caller that speaks PPP is recognised (`autoselect ppp`). Defaults to false.",
			},
			"autoselect_during_login": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Whether that happens while the login prompt is shown (`autoselect during-login`). Defaults to false.",
			},
			"modem": schema.StringAttribute{
				Optional:    true,
				Description: "How a modem line is used, as the config shows it after `modem`, such as `InOut` or `Dialin`. Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
			},
			"login_timeout_response": schema.Int64Attribute{
				Optional:    true,
				Description: "How many seconds a login may take to answer (`timeout login response`). Omit it for the router's default.",
				Validators:  []validator.Int64{positive{}},
			},
			"logging_synchronous": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Whether the prompt and what has been typed are shown again after a log message (`logging synchronous`). The provider does not need it.",
				Default:     booldefault.StaticBool(false),
			},
		},
	}
}

func (r *lineResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *lineResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *lineResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m lineModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Line.IsUnknown() {
		return
	}
	kind, _, _ := strings.Cut(m.Line.ValueString(), " ")
	if kind == "vty" && !m.Speed.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("speed"), "Invalid setting", "a virtual terminal has no speed")
	}
	if kind == "con" && !m.Input.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("transport_input"), "Invalid setting", "nothing connects to the console over the network")
	}
}

func (r *lineResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *lineResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var lineNameRe = regexp.MustCompile(`^(con 0|aux 0|vty [0-9]{1,4}( [0-9]{1,4})?|\d+/\d+( \d+/\d+)?)$`)

func validateLine(s string) error {
	if !lineNameRe.MatchString(s) {
		return fmt.Errorf("%q must be con 0, aux 0, a range such as vty 0 4, or async lines such as 4/0 4/23", s)
	}
	return nil
}

// execTimeout accepts 0, or a time that is not so short that a session
// ends between two commands.
type execTimeout struct{}

// maxExecTimeout is 35791 minutes and 59 seconds, the most IOS takes.
const maxExecTimeout = 35791*60 + 59

func (execTimeout) Description(context.Context) string {
	return fmt.Sprintf("must be 0 or from 60 to %d", maxExecTimeout)
}

func (v execTimeout) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v execTimeout) ValidateInt64(ctx context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if n := req.ConfigValue.ValueInt64(); n != 0 && (n < 60 || n > maxExecTimeout) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s %s (got %d)", req.Path, v.Description(ctx), n))
	}
}

// baudRates are the console speeds of IOS routers.
var baudRates = []int64{300, 600, 1200, 2400, 4800, 9600, 14400, 19200, 28800, 38400, 57600, 115200}

type baudRate struct{}

func (baudRate) Description(context.Context) string {
	return "must be one of " + strings.Trim(fmt.Sprint(baudRates), "[]")
}

func (v baudRate) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v baudRate) ValidateInt64(ctx context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if n := req.ConfigValue.ValueInt64(); !slices.Contains(baudRates, n) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s %s (got %d)", req.Path, v.Description(ctx), n))
	}
}

// transports checks the protocols of "transport input".
type transports struct{}

func (transports) Description(context.Context) string {
	return "must be ssh, telnet or both, or all or none on its own"
}

func (v transports) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v transports) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	elems := req.ConfigValue.Elements()
	bad := len(elems) == 0
	for _, e := range elems {
		s, ok := e.(types.String)
		if !ok || s.IsUnknown() {
			continue
		}
		switch s.ValueString() {
		case "ssh", "telnet":
		case "all", "none":
			bad = bad || len(elems) > 1
		default:
			bad = true
		}
	}
	if bad {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s %s", req.Path, v.Description(ctx)))
	}
}

func lineState(ctx context.Context, l client.TTYLine, diags *diag.Diagnostics) lineModel {
	m := lineModel{
		ID:          types.StringValue(l.Name),
		Line:        types.StringValue(l.Name),
		Login:       types.StringValue(l.Login),
		Exec:        types.StringValue(l.Exec),
		Privilege:   types.Int64Value(int64(l.Privilege)),
		ExecTimeout: types.Int64Value(int64(l.ExecTimeout)),
		Input:       types.SetNull(types.StringType),
		Synchronous: types.BoolValue(l.Synchronous),
		AutoPPP:     types.BoolValue(l.AutoselectPPP),
		AutoLogin:   types.BoolValue(l.AutoselectLogin),
		Modem:       stringOrNull(l.Modem),
		LoginTime:   types.Int64Null(),
	}
	if l.LoginTimeout != 0 {
		m.LoginTime = types.Int64Value(int64(l.LoginTimeout))
	}
	if l.Input != nil {
		m.Input = setOfStrings(ctx, types.StringType, l.Input, diags)
	}
	if !l.IsVTY() {
		m.Speed = types.Int64Value(int64(l.Speed))
	}
	return m
}

// write is Create and Update.
func (r *lineResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m lineModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	// A value that is not known is one the configuration leaves to the
	// router: nil.
	number := func(v types.Int64) *int {
		if v.IsNull() || v.IsUnknown() {
			return nil
		}
		n := int(v.ValueInt64())
		return &n
	}
	name := m.Line.ValueString()
	desired := client.TTYSettings{
		Login: m.Login.ValueString(), Exec: m.Exec.ValueString(),
		Privilege: number(m.Privilege), ExecTimeout: number(m.ExecTimeout), Speed: number(m.Speed),
	}
	if !m.Input.IsNull() && setKnown(m.Input) {
		desired.Input = stringsFromSet(ctx, m.Input, &diags)
	}
	if !m.Synchronous.IsNull() && !m.Synchronous.IsUnknown() {
		desired.Synchronous = m.Synchronous.ValueBoolPointer()
	}
	modem, timeout := m.Modem.ValueString(), int(m.LoginTime.ValueInt64())
	desired.Modem, desired.LoginTimeout = &modem, &timeout
	desired.AutoselectPPP, desired.AutoselectLogin = m.AutoPPP.ValueBoolPointer(), m.AutoLogin.ValueBoolPointer()
	var got client.TTYLine
	removed := false
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "line "+name, func(cfg client.Lines) (string, error) {
			before, err := r.cfg.access(cfg)
			if err != nil {
				return "", err
			}
			if got, err = client.FindTTYLine(before.Lines, name); err != nil {
				return "", err
			}
			settings := desired
			if m.Speed.IsUnknown() && !got.IsVTY() {
				n := client.DefaultBaud
				settings.Speed = &n
			}
			// Removed one time: the router may show a default again.
			if settings.NoInput = m.Input.IsNull() && got.Input != nil && !removed; settings.NoInput {
				removed = true
			}
			change := client.BuildTTYLineConfig(got, settings)
			if change == "" {
				return "", nil
			}
			want := got.With(settings)
			if !before.AAA.NewModel && (want.Login != got.Login || want.Exec != got.Exec) {
				return "", errors.New("ios: a line has lists only with AAA, which is off; ios_aaa turns it on")
			}
			if want.Speed != got.Speed && before.Console && got.IsConsole() {
				return "", errors.New("ios: the provider is on the console, and changing its speed would end the session; change it over SSH")
			}
			after := before.WithLine(want)
			if err := client.CheckLists(after.AAA, []client.TTYLine{want}); err != nil {
				return "", err
			}
			return change, client.CheckChange(before, after)
		})
	})
	if err != nil {
		diags.AddError("Error writing line", err.Error())
		return diags
	}
	// The last thing converge did was to find the line as it is now.
	planned := m.Input
	m = lineState(ctx, got, &diags)
	if planned.IsNull() {
		m.Input = planned
	}
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *lineResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var lines []client.TTYLine
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		lines, err = client.RunningTTYLines(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading line", err.Error())
		return
	}
	l, err := client.FindTTYLine(lines, id.ValueString())
	if err != nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := lineState(ctx, l, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete removes the settings of the line; the line itself stays.
func (r *lineResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A router may show a default "transport input" again, so the lines
	// are removed once and not until nothing is left.
	sent := false
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "line "+id.ValueString(), func(cfg client.Lines) (string, error) {
			if sent {
				return "", nil
			}
			all, err := client.RunningTTYLines(cfg)
			if err != nil {
				return "", err
			}
			current, err := client.FindTTYLine(all, id.ValueString())
			if err != nil {
				return "", err
			}
			sent = true
			return client.BuildTTYLineDelete(current), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing line settings", err.Error())
	}
}

// speedIfPresent makes the speed the default when left out, on a line
// that has one.
func speedIfPresent(a schema.Int64Attribute) schema.Int64Attribute {
	a.Default = nil
	a.PlanModifiers = []planmodifier.Int64{defaultInt64IfPresent{client.DefaultBaud}}
	return a
}
