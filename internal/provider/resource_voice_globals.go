package provider

import (
	"context"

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
	_ resource.ResourceWithConfigure   = (*sourceGroupResource)(nil)
	_ resource.ResourceWithImportState = (*sourceGroupResource)(nil)
	_ resource.ResourceWithConfigure   = (*vadTimeResource)(nil)
	_ resource.ResourceWithImportState = (*vadTimeResource)(nil)
)

type sourceGroupResource struct{ cfg *Config }

type sourceGroupModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	AccessList  types.String `tfsdk:"access_list"`
	Translation types.String `tfsdk:"translation_profile_incoming"`
}

// NewVoiceSourceGroupResource returns the ios_voice_source_group resource.
func NewVoiceSourceGroupResource() resource.Resource { return &sourceGroupResource{} }

func (r *sourceGroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_source_group"
}

func (r *sourceGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	word := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Description: desc + " Omit it for none.", Validators: []validator.String{stringFunc{desc: "must be one word", check: validateWord}}}
	}
	resp.Schema = schema.Schema{
		Description: "Manages a source group (`voice source-group`): how calls from the hosts of an access list are treated. Settings it does not have are left as they are.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "The name.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name. Changing it replaces the group.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			"description":                  schema.StringAttribute{Optional: true, Description: "A description. Omit it for none.", Validators: []validator.String{stringFunc{desc: "must be plain text", check: validateText}}},
			"access_list":                  word("The `ios_access_list` whose hosts belong to the group (`access-list`)."),
			"translation_profile_incoming": word("The `ios_voice_translation_profile` applied to their calls (`translation-profile incoming`)."),
		},
	}
}

func (r *sourceGroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *sourceGroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *sourceGroupResource) converge(ctx context.Context, name string, build func(*client.VoiceSourceGroup) string) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "voice source-group "+name, func(cfg client.Lines) (string, error) {
			current, err := client.RunningVoiceSourceGroup(cfg, name)
			if err != nil {
				return "", err
			}
			return build(current), nil
		})
	})
}

// write is Create and Update.
func (r *sourceGroupResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m sourceGroupModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.VoiceSourceGroup{Name: m.Name.ValueString(), Description: m.Description.ValueString(), AccessList: m.AccessList.ValueString(), TranslationIncoming: m.Translation.ValueString()}
	err := r.converge(ctx, desired.Name, func(current *client.VoiceSourceGroup) string {
		return client.BuildVoiceSourceGroupConfig(current, desired)
	})
	if err != nil {
		diags.AddError("Error writing source group", err.Error())
		return diags
	}
	m.ID = m.Name
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *sourceGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *sourceGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *sourceGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var g *client.VoiceSourceGroup
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		g, err = client.RunningVoiceSourceGroup(cfg, id.ValueString())
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading source group", err.Error())
		return
	}
	if g == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &sourceGroupModel{
		ID: id, Name: id, Description: stringOrNull(g.Description), AccessList: stringOrNull(g.AccessList), Translation: stringOrNull(g.TranslationIncoming),
	})...)
}

func (r *sourceGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.converge(ctx, id.ValueString(), client.BuildVoiceSourceGroupDelete); err != nil {
		resp.Diagnostics.AddError("Error removing source group", err.Error())
	}
}

type vadTimeResource struct{ cfg *Config }

type vadTimeModel struct {
	ID           types.String `tfsdk:"id"`
	Milliseconds types.Int64  `tfsdk:"milliseconds"`
}

const vadTimeID = "vad-time"

// NewVoiceVADTimeResource returns the ios_voice_vad_time resource.
func NewVoiceVADTimeResource() resource.Resource { return &vadTimeResource{} }

func (r *vadTimeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_vad_time"
}

func (r *vadTimeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages how long silence lasts before voice activity detection stops sending (`voice vad-time`). There is one per router, and destroying it restores the router's default.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "Always `" + vadTimeID + "`.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"milliseconds": schema.Int64Attribute{
				Required:    true,
				Description: "The time, in milliseconds.",
				Validators:  []validator.Int64{positive{}},
			},
		},
	}
}

func (r *vadTimeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *vadTimeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *vadTimeResource) set(ctx context.Context, n int) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "voice vad-time", func(cfg client.Lines) (string, error) {
			current, err := client.RunningVoiceVADTime(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildVoiceVADTimeConfig(current, n), nil
		})
	})
}

// write is Create and Update.
func (r *vadTimeResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m vadTimeModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	if err := r.set(ctx, int(m.Milliseconds.ValueInt64())); err != nil {
		diags.AddError("Error writing vad-time", err.Error())
		return diags
	}
	m.ID = types.StringValue(vadTimeID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *vadTimeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *vadTimeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *vadTimeResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var n int
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		n, err = client.RunningVoiceVADTime(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading vad-time", err.Error())
		return
	}
	if n == 0 {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &vadTimeModel{ID: types.StringValue(vadTimeID), Milliseconds: types.Int64Value(int64(n))})...)
}

func (r *vadTimeResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.set(ctx, 0); err != nil {
		resp.Diagnostics.AddError("Error removing vad-time", err.Error())
	}
}
