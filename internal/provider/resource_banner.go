package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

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
	_ resource.ResourceWithConfigure   = (*bannerResource)(nil)
	_ resource.ResourceWithImportState = (*bannerResource)(nil)
)

type bannerResource struct{ cfg *Config }

type bannerModel struct {
	ID   types.String `tfsdk:"id"`
	Kind types.String `tfsdk:"kind"`
	Text types.String `tfsdk:"text"`
}

// NewBannerResource returns the ios_banner resource.
func NewBannerResource() resource.Resource { return &bannerResource{} }

func (r *bannerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_banner"
}

func validateBannerKind(s string) error {
	if !slices.Contains(client.BannerKinds, s) {
		return fmt.Errorf("%q must be one of %s", s, strings.Join(client.BannerKinds, ", "))
	}
	return nil
}

// bannerLine is the longest line that can be typed: the terminal's width
// less some room.
const bannerLine = 500

func validateBannerText(s string) error {
	if !strings.HasSuffix(s, "\n") {
		return fmt.Errorf("the text must end with a newline, as a heredoc does")
	}
	for _, line := range strings.Split(s, "\n") {
		if len(line) > bannerLine {
			return fmt.Errorf("a line is longer than %d bytes", bannerLine)
		}
		if strings.ContainsFunc(line, func(c rune) bool { return !unicode.IsPrint(c) || c > unicode.MaxASCII }) {
			return fmt.Errorf("the text must be printable ASCII; a tab cannot be typed into the router")
		}
		if strings.Contains(line, "^C") {
			return fmt.Errorf("the text cannot hold \"^C\", which ends a banner in the running config")
		}
	}
	return nil
}

func (r *bannerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a banner (`banner`): text the router shows those who connect or log in. " +
			"A login banner is shown to anyone who can reach the router, so keep passwords out of it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, Description: "The kind.", PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"kind": schema.StringAttribute{
				Required:      true,
				Description:   "Which banner: `exec`, `incoming`, `login` or `motd`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a kind of banner", check: validateBannerKind}},
			},
			"text": schema.StringAttribute{
				Required:    true,
				Description: "The text, ending with a newline, as a heredoc does. Printable ASCII only.",
				Validators:  []validator.String{stringFunc{desc: "must be banner text", check: validateBannerText}},
			},
		},
	}
}

func (r *bannerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *bannerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *bannerResource) set(ctx context.Context, kind, text string) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "banner "+kind, func(cfg client.Lines) (string, error) {
			current, err := client.RunningBanner(cfg, kind)
			if err != nil {
				return "", err
			}
			return client.BuildBannerConfig(kind, current, text), nil
		})
	})
}

// write is Create and Update.
func (r *bannerResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m bannerModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	if err := r.set(ctx, m.Kind.ValueString(), m.Text.ValueString()); err != nil {
		diags.AddError("Error writing banner", err.Error())
		return diags
	}
	m.ID = m.Kind
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *bannerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *bannerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *bannerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var text string
	err := validateBannerKind(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			text, err = client.RunningBanner(cfg, id.ValueString())
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading banner", err.Error())
		return
	}
	if text == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &bannerModel{ID: id, Kind: id, Text: types.StringValue(text)})...)
}

func (r *bannerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.set(ctx, id.ValueString(), ""); err != nil {
		resp.Diagnostics.AddError("Error removing banner", err.Error())
	}
}
