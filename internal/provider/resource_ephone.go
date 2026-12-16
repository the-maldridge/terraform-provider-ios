package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*ephoneResource)(nil)
	_ resource.ResourceWithImportState = (*ephoneResource)(nil)
)

type ephoneResource struct {
	cfg *Config
}

type ephoneModel struct {
	ID           types.String        `tfsdk:"id"`
	Tag          types.Int64         `tfsdk:"ephone_tag"`
	MAC          macValue            `tfsdk:"mac_address"`
	Type         types.String        `tfsdk:"type"`
	Buttons      []ephoneButtonModel `tfsdk:"buttons"`
	MaxCalls     types.Int64         `tfsdk:"max_calls_per_button"`
	SecurityMode types.String        `tfsdk:"device_security_mode"`
}

type ephoneButtonModel struct {
	Button types.Int64 `tfsdk:"button"`
	DNTag  types.Int64 `tfsdk:"dn_tag"`
}

// NewEphoneResource returns the ios_ephone resource.
func NewEphoneResource() resource.Resource {
	return &ephoneResource{}
}

func (r *ephoneResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ephone"
}

// securityModes are the values of device-security-mode.
var securityModes = []string{"none", "authenticated", "encrypted"}

func (r *ephoneResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a phone of CME (`ephone`). " +
			"Creating one that already exists adopts it and changes only what differs. " +
			"Settings this resource does not have are left as they are, but destroying it removes the whole ephone. " +
			"It changes only the router's configuration: a phone picks up a change when it is next reloaded.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The tag, as a string.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"ephone_tag": schema.Int64Attribute{
				Required: true,
				Description: "The tag, the number in `ephone 1`, up to the `max-ephones` of `telephony-service`. " +
					"Changing it replaces the ephone.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:    []validator.Int64{positive{}},
			},
			"mac_address": schema.StringAttribute{
				CustomType:  macType{},
				Required:    true,
				Description: "The phone's MAC address, in any usual notation, such as `00:11:22:33:aa:bb` or `0011.2233.AABB`.",
				Validators:  []validator.String{stringFunc{desc: "must be a MAC address", check: validateMAC}},
			},
			"type": schema.StringAttribute{
				Optional:    true,
				Description: "The phone model as the router prints it, such as `7911` or `CIPC`. Omit it for none. Phones with add-on modules are not supported.",
				Validators:  []validator.String{stringFunc{desc: "must be a phone model", check: validatePhoneType}},
			},
			"buttons": schema.SetNestedAttribute{
				Optional:    true,
				Description: "The extensions on the phone's line buttons. Omit it for none. Only ordinary lines (`1:7`) are supported, not overlay, silent or monitor buttons.",
				Validators:  []validator.Set{uniqueButtons{}},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"button": schema.Int64Attribute{
						Required:    true,
						Description: "The button, from 1 at the top.",
						Validators:  []validator.Int64{positive{}},
					},
					"dn_tag": schema.Int64Attribute{
						Required:    true,
						Description: "The tag of the ephone-dn on it: the `dn_tag` of an `ios_ephone_dn`.",
						Validators:  []validator.Int64{positive{}},
					},
				}},
			},
			"max_calls_per_button": schema.Int64Attribute{
				Optional:    true,
				Description: "How many calls one button takes at a time. Omit it for the router's default.",
				Validators:  []validator.Int64{positive{}},
			},
			"device_security_mode": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The security of the phone's signalling: `none`, `authenticated` or `encrypted`. Defaults to `none`.",
				Validators: []validator.String{stringFunc{desc: "must be none, authenticated or encrypted", check: func(s string) error {
					if !slices.Contains(securityModes, s) {
						return fmt.Errorf("%q must be none, authenticated or encrypted", s)
					}
					return nil
				}}},
				Default: stringdefault.StaticString("none"),
			},
		},
	}
}

func (r *ephoneResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *ephoneResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

var phoneTypeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

func validatePhoneType(s string) error {
	if !phoneTypeRe.MatchString(s) {
		return fmt.Errorf("%q must be one word of letters, digits and hyphens, such as 7911", s)
	}
	return nil
}

// uniqueButtons rejects an empty set, which would read back as null,
// and one that gives a button two extensions.
type uniqueButtons struct{}

var _ validator.Set = uniqueButtons{}

func (uniqueButtons) Description(context.Context) string {
	return "must not be empty, and must list each button once"
}

func (v uniqueButtons) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (uniqueButtons) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if len(req.ConfigValue.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", "buttons must not be empty; omit it instead")
		return
	}
	seen := map[int64]bool{}
	for _, e := range req.ConfigValue.Elements() {
		o, ok := e.(basetypes.ObjectValue)
		if !ok {
			continue
		}
		b, ok := o.Attributes()["button"].(basetypes.Int64Value)
		if !ok || b.IsNull() || b.IsUnknown() {
			continue
		}
		if n := b.ValueInt64(); seen[n] {
			resp.Diagnostics.AddAttributeError(req.Path, "Duplicate button", fmt.Sprintf("button %d is listed twice", n))
		} else {
			seen[n] = true
		}
	}
}

// ephoneState is the state of an ephone read from the router.
func ephoneState(e client.Ephone) ephoneModel {
	m := ephoneModel{
		ID:           types.StringValue(strconv.Itoa(e.Tag)),
		Tag:          types.Int64Value(int64(e.Tag)),
		MAC:          macValue{StringValue: stringOrNull(e.MAC)},
		Type:         stringOrNull(e.Type),
		MaxCalls:     types.Int64Null(),
		SecurityMode: stringOrNull(e.SecurityMode),
	}
	if e.MaxCallsPerButton > 0 {
		m.MaxCalls = types.Int64Value(int64(e.MaxCallsPerButton))
	}
	for _, n := range slices.Sorted(maps.Keys(e.Buttons)) {
		m.Buttons = append(m.Buttons, ephoneButtonModel{
			Button: types.Int64Value(int64(n)), DNTag: types.Int64Value(int64(e.Buttons[n])),
		})
	}
	return m
}

// write is Create and Update. A create that failed half way leaves an
// ephone the next apply adopts.
func (r *ephoneResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m ephoneModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	mac, err := client.NormalizeMAC(m.MAC.ValueString())
	if err != nil {
		diags.AddAttributeError(path.Root("mac_address"), "Invalid value", err.Error())
		return diags
	}
	desired := client.Ephone{
		Tag:               int(m.Tag.ValueInt64()),
		MAC:               mac,
		Type:              m.Type.ValueString(),
		Buttons:           map[int]int{},
		MaxCallsPerButton: int(m.MaxCalls.ValueInt64()),
		SecurityMode:      m.SecurityMode.ValueString(),
	}
	for _, b := range m.Buttons {
		desired.Buttons[int(b.Button.ValueInt64())] = int(b.DNTag.ValueInt64())
	}
	err = useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, fmt.Sprintf("ephone %d", desired.Tag), func(cfg client.Lines) (string, error) {
			current, err := client.RunningEphone(cfg, desired.Tag)
			if err != nil {
				return "", err
			}
			if current != nil {
				// What the router has, for a mode the plan left open.
				m.SecurityMode = stringOrNull(current.SecurityMode)
			}
			return client.BuildEphoneConfig(current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing ephone", err.Error())
		return diags
	}
	m.ID = types.StringValue(strconv.Itoa(desired.Tag))
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *ephoneResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *ephoneResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *ephoneResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var e *client.Ephone
	tag, err := tagFromID(id)
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			e, err = client.RunningEphone(cfg, tag)
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading ephone", err.Error())
		return
	}
	if e == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := ephoneState(*e)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ephoneResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tag, err := tagFromID(id)
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			return cl.converge(ctx, fmt.Sprintf("ephone %d", tag), func(cfg client.Lines) (string, error) {
				return client.BuildBlockDelete(cfg, "ephone", tag)
			})
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing ephone", err.Error())
	}
}
