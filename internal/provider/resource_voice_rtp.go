package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*voiceRTPResource)(nil)
	_ resource.ResourceWithImportState = (*voiceRTPResource)(nil)
)

type voiceRTPResource struct {
	cfg *Config
}

type voiceRTPModel struct {
	ID       types.String `tfsdk:"id"`
	SendRecv types.Bool   `tfsdk:"send_recv"`
}

const voiceRTPID = "voice-rtp"

// NewVoiceRTPResource returns the ios_voice_rtp resource.
func NewVoiceRTPResource() resource.Resource {
	return &voiceRTPResource{}
}

func (r *voiceRTPResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_rtp"
}

func (r *voiceRTPResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages how the router sets up the audio of calls (`voice rtp`). There is one per router, and destroying it turns `send-recv` off.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `voice-rtp`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"send_recv": schema.BoolAttribute{
				Required:    true,
				Description: "Whether the audio path is opened in both directions from the start (`voice rtp send-recv`).",
			},
		},
	}
}

func (r *voiceRTPResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *voiceRTPResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *voiceRTPResource) set(ctx context.Context, desired bool) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "voice rtp", func(cfg client.Lines) (string, error) {
			current, err := client.RunningVoiceRTPSendRecv(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildVoiceRTPConfig(current, desired), nil
		})
	})
}

// write is Create and Update.
func (r *voiceRTPResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m voiceRTPModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	if err := r.set(ctx, m.SendRecv.ValueBool()); err != nil {
		diags.AddError("Error writing voice RTP settings", err.Error())
		return diags
	}
	m.ID = types.StringValue(voiceRTPID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *voiceRTPResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voiceRTPResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voiceRTPResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	on := false
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		on, err = client.RunningVoiceRTPSendRecv(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading voice RTP settings", err.Error())
		return
	}
	m := voiceRTPModel{ID: types.StringValue(voiceRTPID), SendRecv: types.BoolValue(on)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *voiceRTPResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.set(ctx, false); err != nil {
		resp.Diagnostics.AddError("Error removing voice RTP settings", err.Error())
	}
}
