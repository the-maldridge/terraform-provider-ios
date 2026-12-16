package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*numberedBlockResource)(nil)
	_ resource.ResourceWithImportState = (*numberedBlockResource)(nil)
)

// numberedBlockResource is ios_voice_translation_rule and
// ios_voice_class_codec: a tag, and a map of entries by their number.
type numberedBlockResource struct {
	cfg   *Config
	block client.NumberedBlock
	// name is the type without the provider's prefix, and what the object
	// in messages.
	name, what string
	// entries is the name of the map.
	entries                                 string
	description, tagDescription, entriesDoc string
	check                                   numberedEntries
}

// NewVoiceTranslationRuleResource returns the ios_voice_translation_rule
// resource.
func NewVoiceTranslationRuleResource() resource.Resource {
	return &numberedBlockResource{
		block: client.TranslationRule, name: "voice_translation_rule", what: "voice translation rule", entries: "rules",
		description: "Manages a set of rules that rewrite phone numbers (`voice translation-rule`). " +
			"An `ios_voice_translation_profile` says which number of a call they are for, and a dial peer uses the profile. " +
			"Creating one that already exists adopts it and changes only what differs; rules it does not list are removed.",
		tagDescription: "The number of the set, the 5 in `voice translation-rule 5`.",
		entriesDoc: "The rules, by their number from 1 to 100. The router tries them in that order and takes the first that matches. " +
			"Each is written as IOS shows it: `/match/ /replacement/`, optionally followed by `type` and `plan`, or `reject /match/` to refuse the call. " +
			"In a Terraform string, a backslash is written twice: `\"/^9\\\\(.*\\\\)/ /\\\\1/\"`. A question mark cannot be used, since IOS takes it for a request for help.",
		check: numberedEntries{max: 100, desc: "must be rules such as \"/^9/ //\"", check: validateTranslationRule},
	}
}

// NewVoiceClassCodecResource returns the ios_voice_class_codec resource.
func NewVoiceClassCodecResource() resource.Resource {
	return &numberedBlockResource{
		block: client.CodecClass, name: "voice_class_codec", what: "voice class codec", entries: "preferences",
		description: "Manages a list of codecs that VoIP dial peers may use, the preferred one first (`voice class codec`). " +
			"A dial peer uses it with `voice_class_codec`. " +
			"Creating one that already exists adopts it and changes only what differs; codecs it does not list are removed.",
		tagDescription: "The number of the class, the 5 in `voice class codec 5`.",
		entriesDoc: "The codecs, by their preference from 1 to 24, 1 being the first choice. IOS 15.1 may take fewer. " +
			"Each is written as IOS shows it, such as `g711ulaw`, or `g729r8 bytes 40` for another payload size. " +
			"A size that is the codec's default is not shown, and must be left out.",
		check: numberedEntries{max: 24, desc: "must be codecs such as \"g711ulaw\"", check: validateCodecPreference},
	}
}

func (r *numberedBlockResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.name
}

func (r *numberedBlockResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: r.description,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The tag, as a string.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"tag": schema.Int64Attribute{
				Required:      true,
				Description:   r.tagDescription + " Changing it replaces the resource.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:    []validator.Int64{positive{}},
			},
			r.entries: schema.MapAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: r.entriesDoc,
				Validators:  []validator.Map{r.check},
			},
		},
	}
}

func (r *numberedBlockResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *numberedBlockResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

var (
	translationRuleRe = regexp.MustCompile(`^(reject /[^/\s]*/|/[^/\s]*/ /[^/\s]*/)( type \S+( \S+)?)?( plan \S+( \S+)?)?$`)
	codecRe           = regexp.MustCompile(`^[a-z][a-z0-9-]*( (bytes|mode) \d+)?$`)
)

func validateTranslationRule(s string) error {
	if err := validateText(s); err != nil {
		return err
	}
	if !translationRuleRe.MatchString(s) {
		return fmt.Errorf("%q must be written as \"/match/ /replacement/\" or \"reject /match/\"", s)
	}
	return nil
}

func validateCodecPreference(s string) error {
	if !codecRe.MatchString(s) {
		return fmt.Errorf("%q must be a codec, such as \"g711ulaw\" or \"g729r8 bytes 40\"", s)
	}
	return nil
}

// numberedEntries checks a map of entries by number. An empty one is an
// error: there would be nothing to see of it but an empty block.
type numberedEntries struct {
	max   int
	desc  string
	check func(string) error
}

var _ validator.Map = numberedEntries{}

func (v numberedEntries) Description(context.Context) string         { return v.desc }
func (v numberedEntries) MarkdownDescription(context.Context) string { return v.desc }

func (v numberedEntries) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	entries := req.ConfigValue.Elements()
	if len(entries) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s must have at least one entry", req.Path))
	}
	for k, e := range entries {
		if n, err := strconv.Atoi(k); err != nil || strconv.Itoa(n) != k || n < 1 || n > v.max {
			resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(k), "Invalid value", fmt.Sprintf("the key %q must be a number from 1 to %d", k, v.max))
		}
		s, ok := e.(basetypes.StringValue)
		switch {
		case !ok || s.IsUnknown():
		case s.IsNull():
			resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(k), "Invalid value", fmt.Sprintf("entry %s must not be null", k))
		default:
			if err := v.check(s.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(k), "Invalid value", err.Error())
			}
		}
	}
}

func (r *numberedBlockResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *numberedBlockResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// write is Create and Update. A create that failed half way leaves a
// block the next apply adopts.
func (r *numberedBlockResource) write(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State) (diags diag.Diagnostics) {
	var tag types.Int64
	var entries map[string]string
	diags.Append(plan.GetAttribute(ctx, path.Root("tag"), &tag)...)
	diags.Append(plan.GetAttribute(ctx, path.Root(r.entries), &entries)...)
	if diags.HasError() {
		return diags
	}
	id := strconv.FormatInt(tag.ValueInt64(), 10)
	if err := writeBlock(ctx, r.cfg, r.block, r.what, id, func(map[string]string) map[string]string { return entries }); err != nil {
		diags.AddError("Error writing "+r.what, err.Error())
		return diags
	}
	diags.Append(r.set(ctx, state, id, tag, entries)...)
	return diags
}

func (r *numberedBlockResource) set(ctx context.Context, state *tfsdk.State, id string, tag types.Int64, entries map[string]string) (diags diag.Diagnostics) {
	values := make(map[string]attr.Value, len(entries))
	for k, v := range entries {
		values[k] = types.StringValue(v)
	}
	diags.Append(state.SetAttribute(ctx, path.Root("id"), id)...)
	diags.Append(state.SetAttribute(ctx, path.Root("tag"), tag)...)
	diags.Append(state.SetAttribute(ctx, path.Root(r.entries), types.MapValueMust(types.StringType, values))...)
	return diags
}

func (r *numberedBlockResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tag, err := tagFromID(id)
	var entries map[string]string
	if err == nil {
		entries, err = readBlock(ctx, r.cfg, r.block, strconv.Itoa(tag))
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading "+r.what, err.Error())
		return
	}
	if entries == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(r.set(ctx, &resp.State, strconv.Itoa(tag), types.Int64Value(int64(tag)), entries)...)
}

func (r *numberedBlockResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteBlock(ctx, r.cfg, r.block, r.what, id.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error removing "+r.what, err.Error())
	}
}

// What these and ios_voice_translation_profile share.

// writeBlock creates or changes a block. desired makes its entries from
// those it has, nil for a new one.
func writeBlock(ctx context.Context, cfg *Config, b client.NumberedBlock, what, id string, desired func(map[string]string) map[string]string) error {
	return useRouter(ctx, cfg, func(cl *session) error {
		return cl.converge(ctx, what+" "+id, func(cfg client.Lines) (string, error) {
			current, err := b.Running(cfg, id)
			if err != nil {
				return "", err
			}
			return b.Build(id, current, desired(current)), nil
		})
	})
}

// readBlock returns nil when there is no such block.
func readBlock(ctx context.Context, cfg *Config, b client.NumberedBlock, id string) (entries map[string]string, err error) {
	err = useRouter(ctx, cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		entries, err = b.Running(cfg, id)
		return err
	})
	return entries, err
}

func deleteBlock(ctx context.Context, cfg *Config, b client.NumberedBlock, what, id string) error {
	return useRouter(ctx, cfg, func(cl *session) error {
		return cl.converge(ctx, what+" "+id, func(cfg client.Lines) (string, error) {
			return b.BuildDelete(cfg, id)
		})
	})
}
