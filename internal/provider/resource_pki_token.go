package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*pkiTokenResource)(nil)
	_ resource.ResourceWithImportState = (*pkiTokenResource)(nil)
)

type pkiTokenResource struct {
	cfg *Config
}

type pkiTokenModel struct {
	ID      types.String `tfsdk:"id"`
	Token   types.String `tfsdk:"token"`
	Removal types.Int64  `tfsdk:"removal_timeout"`
}

// NewPKITokenResource returns the ios_pki_token resource.
func NewPKITokenResource() resource.Resource { return &pkiTokenResource{} }

func (r *pkiTokenResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_pki_token"
}

func (r *pkiTokenResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages what happens to the keys of a USB token that is taken out of the router (`crypto pki token ... removal timeout`). " +
			"Other settings of the token, such as its PIN, are left as they are. Destroying it removes the setting. " +
			"IOS 15 routers without any token often have this for `default`, with 0.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The name of the token.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"token": schema.StringAttribute{
				Required:      true,
				Description:   "The token, such as `usbtoken0`, or `default` for all that have no setting of their own. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be the name of a token", check: validateToken}},
			},
			"removal_timeout": schema.Int64Attribute{
				Required:    true,
				Description: "After how many seconds without the token the router forgets the keys on it, from 0 to 480. Tunnels that use them end.",
				Validators:  []validator.Int64{between{0, 480}},
			},
		},
	}
}

func (r *pkiTokenResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *pkiTokenResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *pkiTokenResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *pkiTokenResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var tokenRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9:/_.-]{0,63}$`)

func validateToken(s string) error {
	if !tokenRe.MatchString(s) {
		return fmt.Errorf("%q must be the name of a token, such as usbtoken0 or default", s)
	}
	return nil
}

// set gives a token its removal timeout; nil removes it.
func (r *pkiTokenResource) set(ctx context.Context, token string, desired *int) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "token "+token, func(cfg client.Lines) (string, error) {
			current, err := client.RunningTokenRemoval(cfg, token)
			if err != nil {
				return "", err
			}
			return client.BuildTokenRemovalConfig(token, current, desired), nil
		})
	})
}

// write is Create and Update.
func (r *pkiTokenResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m pkiTokenModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	n := int(m.Removal.ValueInt64())
	if err := r.set(ctx, m.Token.ValueString(), &n); err != nil {
		diags.AddError("Error writing token", err.Error())
		return diags
	}
	m.ID = m.Token
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *pkiTokenResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var removal *int
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		removal, err = client.RunningTokenRemoval(cfg, id.ValueString())
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading token", err.Error())
		return
	}
	if removal == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := pkiTokenModel{ID: id, Token: id, Removal: types.Int64Value(int64(*removal))}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *pkiTokenResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.set(ctx, id.ValueString(), nil); err != nil {
		resp.Diagnostics.AddError("Error removing token setting", err.Error())
	}
}
