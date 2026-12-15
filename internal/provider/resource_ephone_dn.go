package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*ephoneDNResource)(nil)
	_ resource.ResourceWithImportState = (*ephoneDNResource)(nil)
)

type ephoneDNResource struct {
	cfg *Config
}

type ephoneDNModel struct {
	ID     types.String `tfsdk:"id"`
	Tag    types.Int64  `tfsdk:"dn_tag"`
	Number types.String `tfsdk:"number"`
	Label  types.String `tfsdk:"label"`
	Name   types.String `tfsdk:"name"`
}

// NewEphoneDNResource returns the ios_ephone_dn resource.
func NewEphoneDNResource() resource.Resource {
	return &ephoneDNResource{}
}

func (r *ephoneDNResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ephone_dn"
}

func (r *ephoneDNResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages an extension of CME (`ephone-dn`). " +
			"Creating one that already exists adopts it and changes only what differs. " +
			"Settings this resource does not have, such as `call-forward`, are left as they are, but destroying it removes the whole ephone-dn. " +
			"The router also takes a removed ephone-dn off the buttons of any phone that has it. " +
			"A phone may need a reload, with the `ios_ephone_reload` action, before its own screen shows a changed number or label.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The tag, as a string.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"dn_tag": schema.Int64Attribute{
				Required: true,
				Description: "The tag, the number in `ephone-dn 1`, up to the `max-dn` of `telephony-service`. " +
					"Phone buttons refer to it. Changing it replaces the extension.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:    []validator.Int64{positive{}},
			},
			"number": schema.StringAttribute{
				Required:    true,
				Description: "The number to dial for this extension, such as `7800`. A string, so leading zeros count.",
				Validators: []validator.String{
					stringFunc{desc: "must be a phone number", check: validateDNNumber},
				},
			},
			"label": schema.StringAttribute{
				Optional:    true,
				Description: "The text a phone shows beside the line button instead of the number. Omit it for none.",
				Validators: []validator.String{
					stringFunc{desc: "must be plain text", check: validateText},
				},
			},
			"name": schema.StringAttribute{
				Optional:    true,
				Description: "The name other phones show as the caller ID. The phone itself shows the number, or the label, on its own screen. Omit it for none.",
				Validators: []validator.String{
					stringFunc{desc: "must be plain text", check: validateText},
				},
			},
		},
	}
}

func (r *ephoneDNResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *ephoneDNResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// dnNumberRe is what an ephone-dn number may hold: digits, the A-D of
// intercom numbers, "*", "#", and "." for any digit, after a "+".
var dnNumberRe = regexp.MustCompile(`^\+?[0-9A-D*#.]{1,32}$`)

func validateDNNumber(s string) error {
	if !dnNumberRe.MatchString(s) {
		return fmt.Errorf("%q must be 1 to 32 digits, A-D, *, # or ., with an optional + first", s)
	}
	return nil
}

// validateText checks text that ends a config line. A "?" asks IOS for
// help instead of being taken, control characters end or edit the line,
// and spaces at the ends are lost.
func validateText(s string) error {
	switch {
	case s == "":
		return fmt.Errorf("must not be empty; omit it instead")
	case strings.TrimSpace(s) != s:
		return fmt.Errorf("%q must not start or end with a space", s)
	}
	for _, c := range s {
		if c < ' ' || c > '~' || c == '?' {
			return fmt.Errorf("%q must hold only printable ASCII characters, and no question mark", s)
		}
	}
	return nil
}

// tagFromID reads the tag a resource's id holds. An import takes the id
// as the user typed it.
func tagFromID(id types.String) (int, error) {
	tag, err := strconv.Atoi(id.ValueString())
	if err != nil || tag < 1 {
		return 0, fmt.Errorf("id %q is not a tag: want a number from 1", id.ValueString())
	}
	return tag, nil
}

// write is Create and Update. A create that failed half way leaves an
// ephone-dn the next apply adopts.
func (r *ephoneDNResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m ephoneDNModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.EphoneDN{Tag: int(m.Tag.ValueInt64()), Number: m.Number.ValueString(), Label: m.Label.ValueString(), Name: m.Name.ValueString()}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, fmt.Sprintf("ephone-dn %d", desired.Tag), func(cfg client.Lines) (string, error) {
			current, err := client.RunningEphoneDN(cfg, desired.Tag)
			if err != nil {
				return "", err
			}
			return client.BuildEphoneDNConfig(current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing ephone-dn", err.Error())
		return diags
	}
	m.ID = types.StringValue(strconv.Itoa(desired.Tag))
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *ephoneDNResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *ephoneDNResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *ephoneDNResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ephoneDNModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var dn *client.EphoneDN
	tag, err := tagFromID(m.ID)
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			dn, err = client.RunningEphoneDN(cfg, tag)
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading ephone-dn", err.Error())
		return
	}
	if dn == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m = ephoneDNModel{
		ID:     types.StringValue(strconv.Itoa(tag)),
		Tag:    types.Int64Value(int64(tag)),
		Number: stringOrNull(dn.Number),
		Label:  stringOrNull(dn.Label),
		Name:   stringOrNull(dn.Name),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *ephoneDNResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ephoneDNModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tag, err := tagFromID(m.ID)
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			return cl.converge(ctx, fmt.Sprintf("ephone-dn %d", tag), func(cfg client.Lines) (string, error) {
				return client.BuildBlockDelete(cfg, "ephone-dn", tag)
			})
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing ephone-dn", err.Error())
	}
}
