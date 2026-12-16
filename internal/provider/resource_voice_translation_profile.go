package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"strconv"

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
	_ resource.ResourceWithConfigure   = (*voiceTranslationProfileResource)(nil)
	_ resource.ResourceWithImportState = (*voiceTranslationProfileResource)(nil)
)

type voiceTranslationProfileResource struct {
	cfg *Config
}

type voiceTranslationProfileModel struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	Called         types.Int64  `tfsdk:"called"`
	Calling        types.Int64  `tfsdk:"calling"`
	RedirectCalled types.Int64  `tfsdk:"redirect_called"`
	RedirectTarget types.Int64  `tfsdk:"redirect_target"`
}

// rules are the attributes by the keyword IOS has for them.
func (m *voiceTranslationProfileModel) rules() map[string]*types.Int64 {
	return map[string]*types.Int64{
		"called": &m.Called, "calling": &m.Calling, "redirect-called": &m.RedirectCalled, "redirect-target": &m.RedirectTarget,
	}
}

// NewVoiceTranslationProfileResource returns the
// ios_voice_translation_profile resource.
func NewVoiceTranslationProfileResource() resource.Resource {
	return &voiceTranslationProfileResource{}
}

func (r *voiceTranslationProfileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_translation_profile"
}

func (r *voiceTranslationProfileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	rule := func(what string) schema.Int64Attribute {
		return schema.Int64Attribute{
			Optional:    true,
			Description: "The `tag` of the `ios_voice_translation_rule` for " + what + ". Omit it to leave that number as it is.",
			Validators:  []validator.Int64{positive{}},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages a translation profile (`voice translation-profile`): which rules rewrite which number of a call. " +
			"Dial peers use it by name. " +
			"Creating one that already exists adopts it and changes only what differs.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The name.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name: up to 31 letters, digits, `_`, `.`, `+` or `-`. Changing it replaces the profile.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a profile name", check: validateProfileName}},
			},
			"called":          rule("the number that was called"),
			"calling":         rule("the number of the caller"),
			"redirect_called": rule("the number that redirected the call"),
			"redirect_target": rule("the number the call was redirected to"),
		},
	}
}

func (r *voiceTranslationProfileResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *voiceTranslationProfileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

var profileNameRe = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,31}$`)

func validateProfileName(s string) error {
	if !profileNameRe.MatchString(s) {
		return fmt.Errorf("%q must be 1 to 31 letters, digits, '_', '.', '+' or '-'", s)
	}
	return nil
}

func (r *voiceTranslationProfileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voiceTranslationProfileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// write is Create and Update.
func (r *voiceTranslationProfileResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m voiceTranslationProfileModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	err := writeBlock(ctx, r.cfg, client.TranslationProfile, "voice translation profile", m.Name.ValueString(), func(current map[string]string) map[string]string {
		// A kind of number this resource does not have, such as
		// "callback-number", is left as it is.
		desired := map[string]string{}
		maps.Copy(desired, current)
		for k, v := range m.rules() {
			if v.IsNull() {
				delete(desired, k)
			} else {
				desired[k] = strconv.FormatInt(v.ValueInt64(), 10)
			}
		}
		return desired
	})
	if err != nil {
		diags.AddError("Error writing voice translation profile", err.Error())
		return diags
	}
	m.ID = m.Name
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *voiceTranslationProfileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An import takes the id as the user typed it.
	err := validateProfileName(id.ValueString())
	var rules map[string]string
	if err == nil {
		rules, err = readBlock(ctx, r.cfg, client.TranslationProfile, id.ValueString())
	}
	m := voiceTranslationProfileModel{ID: id, Name: id}
	for k, v := range m.rules() {
		*v = types.Int64Null()
		if err == nil && rules[k] != "" {
			var n int64
			if n, err = strconv.ParseInt(rules[k], 10, 64); err != nil {
				err = fmt.Errorf("ios: voice translation-profile %s has %q for the %s number, which is not a rule", id.ValueString(), rules[k], k)
			}
			*v = types.Int64Value(n)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading voice translation profile", err.Error())
		return
	}
	if rules == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *voiceTranslationProfileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteBlock(ctx, r.cfg, client.TranslationProfile, "voice translation profile", id.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error removing voice translation profile", err.Error())
	}
}
