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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*voiceCardResource)(nil)
	_ resource.ResourceWithImportState = (*voiceCardResource)(nil)
)

type voiceCardResource struct {
	cfg *Config
}

type voiceCardModel struct {
	ID       types.String `tfsdk:"id"`
	Slot     types.String `tfsdk:"slot"`
	Settings types.Set    `tfsdk:"settings"`
}

// NewVoiceCardResource returns the ios_voice_card resource.
func NewVoiceCardResource() resource.Resource { return &voiceCardResource{} }

func (r *voiceCardResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_card"
}

// configLines is a set of configuration lines of one context.
type configLines struct{}

var _ validator.Set = configLines{}

func (configLines) Description(context.Context) string {
	return "each must be one configuration line, as the router shows it"
}

func (v configLines) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (configLines) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	for _, v := range req.ConfigValue.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsUnknown() {
			continue
		}
		if err := validateConfigLine(s.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid line", err.Error())
		}
	}
}

// validateConfigLine takes a line as it is read back: with single
// spaces, and none that would leave the context it is sent in.
func validateConfigLine(s string) error {
	if err := validateText(s); err != nil {
		return err
	}
	f := strings.Fields(s)
	if len(f) == 0 || strings.Join(f, " ") != s || strings.HasPrefix(s, "!") || f[0] == "exit" || f[0] == "end" || s == "no" {
		return fmt.Errorf("%q must be one configuration line, with single spaces, and not exit or end", s)
	}
	return nil
}

// linesAttribute is an optional set of lines; left out, it is empty.
func linesAttribute(desc string) schema.SetAttribute {
	return schema.SetAttribute{
		ElementType: types.StringType,
		Optional:    true,
		Computed:    true,
		Default:     setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
		Description: desc,
		Validators:  []validator.Set{configLines{}},
	}
}

var voiceCardSlotRe = regexp.MustCompile(`^\d+(/\d+)?$`)

func validateVoiceCardSlot(s string) error {
	if !voiceCardSlotRe.MatchString(s) {
		return fmt.Errorf("%q must be a slot, such as 0", s)
	}
	return nil
}

func (r *voiceCardResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the settings of a voice card (`voice-card`), whose DSPs serve the slot. " +
			"**The resource owns every line under the card**: one it does not list is removed, and destroying it removes them all. " +
			"The card itself stays.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The slot.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"slot": schema.StringAttribute{
				Required:      true,
				Description:   "The slot, as in `voice-card 0`. Changing it clears the old card and takes over the new one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a slot", check: validateVoiceCardSlot}},
			},
			"settings": linesAttribute("The lines under the card, each as the router shows it, such as `dsp services dspfarm` or `codec complexity high`. " +
				"A line the router does not show once set, such as one that states a default, fails the apply."),
		},
	}
}

func (r *voiceCardResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *voiceCardResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *voiceCardResource) converge(ctx context.Context, slot string, desired []string) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "voice-card "+slot, func(cfg client.Lines) (string, error) {
			current, err := client.RunningVoiceCard(cfg, slot)
			if err != nil {
				return "", err
			}
			if current == nil && len(desired) > 0 {
				// Entering it makes the block, if there is such a card.
				current = []string{}
			}
			return client.BuildVoiceCardConfig(slot, current, desired), nil
		})
	})
}

func (r *voiceCardResource) read(ctx context.Context, slot string) (lines []string, err error) {
	err = useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		lines, err = client.RunningVoiceCard(cfg, slot)
		return err
	})
	return lines, err
}

// write is Create and Update.
func (r *voiceCardResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m voiceCardModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	slot := m.Slot.ValueString()
	desired := stringsFromSet(ctx, m.Settings, &diags)
	slices.Sort(desired)
	err := r.converge(ctx, slot, desired)
	if err == nil {
		var now []string
		if now, err = r.read(ctx, slot); err == nil && now == nil {
			err = errors.New("ios: the router has no voice-card " + slot)
		}
	}
	if err != nil {
		diags.AddError("Error writing voice card", err.Error())
		return diags
	}
	m.ID = m.Slot
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *voiceCardResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voiceCardResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *voiceCardResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An import takes the id as the user typed it.
	err := validateVoiceCardSlot(id.ValueString())
	var lines []string
	if err == nil {
		lines, err = r.read(ctx, id.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading voice card", err.Error())
		return
	}
	if lines == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	set := setOfStrings(ctx, types.StringType, lines, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &voiceCardModel{ID: id, Slot: id, Settings: set})...)
}

func (r *voiceCardResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.converge(ctx, id.ValueString(), nil); err != nil {
		resp.Diagnostics.AddError("Error clearing voice card", err.Error())
	}
}
