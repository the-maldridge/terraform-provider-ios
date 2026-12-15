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
	_ resource.ResourceWithConfigure   = (*cardTypeResource)(nil)
	_ resource.ResourceWithImportState = (*cardTypeResource)(nil)
)

type cardTypeResource struct {
	cfg *Config
}

type cardTypeModel struct {
	ID      types.String `tfsdk:"id"`
	Type    types.String `tfsdk:"type"`
	Slot    types.Int64  `tfsdk:"slot"`
	Subslot types.Int64  `tfsdk:"subslot"`
}

// NewCardTypeResource returns the ios_card_type resource.
func NewCardTypeResource() resource.Resource {
	return &cardTypeResource{}
}

func (r *cardTypeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_card_type"
}

func (r *cardTypeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages whether a T1/E1 card runs as T1 or E1 (`card type`). Without it the card has no controllers. " +
			"**The router may need a reload for a change to take effect**, and changing or removing the type takes the controllers of the card, and any trunk on them, away. " +
			"The provider never reloads the router: it warns when it has changed the type. " +
			"Creating one that the router already has adopts it and sends nothing.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The slot and subslot, such as `0/0`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"type": schema.StringAttribute{
				Required:    true,
				Description: "`t1` or `e1`.",
				Validators: []validator.String{stringFunc{desc: "must be t1 or e1", check: func(s string) error {
					if s != "t1" && s != "e1" {
						return fmt.Errorf("%q must be t1 or e1", s)
					}
					return nil
				}}},
			},
			"slot": schema.Int64Attribute{
				Required:      true,
				Description:   "The slot, `0` for the WIC slots of the router itself. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:    []validator.Int64{notNegative{}},
			},
			"subslot": schema.Int64Attribute{
				Optional:      true,
				Description:   "The subslot, which is the WIC number in slot 0. Omit it for a card that fills a slot. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:    []validator.Int64{notNegative{}},
			},
		},
	}
}

func (r *cardTypeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *cardTypeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *cardTypeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *cardTypeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var cardSlotRe = regexp.MustCompile(`^\d+(/\d+)?$`)

// setCardType makes the type of the card in slot kind, "" for none. It
// returns a warning when that changed anything.
func (r *cardTypeResource) setCardType(ctx context.Context, slot client.CardSlot, kind string) (diags diag.Diagnostics) {
	changed := false
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the type of card "+string(slot), func(cfg client.Lines) (string, error) {
			current, err := client.RunningCardType(cfg, slot)
			if err != nil {
				return "", err
			}
			change := client.BuildCardTypeConfig(slot, current, kind)
			changed = changed || change != ""
			return change, nil
		})
	})
	if err != nil {
		diags.AddError("Error setting the card type", err.Error())
	} else if changed {
		diags.AddWarning("The router may need a reload",
			fmt.Sprintf("The type of card %s was changed. The change may take effect only after the router is reloaded, which this provider never does. Save the configuration first.", slot))
	}
	return diags
}

// write is Create and Update.
func (r *cardTypeResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m cardTypeModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	id := strconv.FormatInt(m.Slot.ValueInt64(), 10)
	if !m.Subslot.IsNull() {
		id += "/" + strconv.FormatInt(m.Subslot.ValueInt64(), 10)
	}
	diags.Append(r.setCardType(ctx, client.CardSlot(id), m.Type.ValueString())...)
	if diags.HasError() {
		return diags
	}
	m.ID = types.StringValue(id)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *cardTypeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// An import takes the id as the user typed it.
	if !cardSlotRe.MatchString(id.ValueString()) {
		resp.Diagnostics.AddError("Error reading the card type", fmt.Sprintf("id %q is not a slot: want one such as 0/0 or 1", id.ValueString()))
		return
	}
	m := cardTypeModel{ID: id, Subslot: types.Int64Null()}
	slot, subslot, both := strings.Cut(id.ValueString(), "/")
	n, err := strconv.ParseInt(slot, 10, 64)
	m.Slot = types.Int64Value(n)
	if err == nil && both {
		n, err = strconv.ParseInt(subslot, 10, 64)
		m.Subslot = types.Int64Value(n)
	}
	kind := ""
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			kind, err = client.RunningCardType(cfg, client.CardSlot(id.ValueString()))
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading the card type", err.Error())
		return
	}
	if kind == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	m.Type = types.StringValue(kind)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *cardTypeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.setCardType(ctx, client.CardSlot(id.ValueString()), "")...)
}
