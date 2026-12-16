package provider

import (
	"context"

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
	_ resource.ResourceWithConfigure   = (*corResource)(nil)
	_ resource.ResourceWithImportState = (*corResource)(nil)
)

// corCustomID is the id of the one set of names a router has.
const corCustomID = "cor-custom"

// corResource is ios_dial_peer_cor_custom, or with list set
// ios_dial_peer_cor_list.
type corResource struct {
	cfg  *Config
	list bool
}

type corCustomModel struct {
	ID    types.String `tfsdk:"id"`
	Names types.Set    `tfsdk:"names"`
}

type corListModel struct {
	ID      types.String `tfsdk:"id"`
	Name    types.String `tfsdk:"name"`
	Members types.Set    `tfsdk:"members"`
}

// NewDialPeerCorCustomResource returns the ios_dial_peer_cor_custom
// resource.
func NewDialPeerCorCustomResource() resource.Resource { return &corResource{} }

// NewDialPeerCorListResource returns the ios_dial_peer_cor_list resource.
func NewDialPeerCorListResource() resource.Resource { return &corResource{list: true} }

func (r *corResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dial_peer_cor_custom"
	if r.list {
		resp.TypeName = req.ProviderTypeName + "_dial_peer_cor_list"
	}
}

// corWords is a set of one-word names.
type corWords struct{}

var _ validator.Set = corWords{}

func (corWords) Description(context.Context) string         { return "must be a set of words" }
func (corWords) MarkdownDescription(context.Context) string { return "must be a set of words" }

func (corWords) ValidateSet(ctx context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for _, v := range req.ConfigValue.Elements() {
		s, ok := v.(types.String)
		if !ok || s.IsUnknown() {
			continue
		}
		if err := validateWord(s.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", err.Error())
		}
	}
}

func (r *corResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	id := schema.StringAttribute{
		Computed:      true,
		Description:   "`" + corCustomID + "`, since a router has one set of names.",
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	if !r.list {
		resp.Schema = schema.Schema{
			Description: "Manages the class of restriction names (`dial-peer cor custom`), which `ios_dial_peer_cor_list` picks from. " +
				"A router has one set of them: **this resource owns it all**, so names it does not list are removed, and destroying it removes every name.",
			Attributes: map[string]schema.Attribute{
				"id": id,
				"names": schema.SetAttribute{
					ElementType: types.StringType,
					Required:    true,
					Description: "The names. The router may refuse to remove one that a list still has.",
					Validators:  []validator.Set{corWords{}},
				},
			},
		}
		return
	}
	id.Description = "The name."
	resp.Schema = schema.Schema{
		Description: "Manages a class of restriction list (`dial-peer cor list`). A dial peer takes one with `corlist_incoming` or `corlist_outgoing`: " +
			"a call may use an outgoing dial peer when the list of its incoming one has every member of the outgoing one's. " +
			"Creating one that already exists adopts it and changes only what differs.",
		Attributes: map[string]schema.Attribute{
			"id": id,
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name. Changing it replaces the list.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			"members": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Default:     setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
				Description: "The names in the list, from `ios_dial_peer_cor_custom`. A list may be empty, which is the default.",
				Validators:  []validator.Set{corWords{}},
			},
		},
	}
}

func (r *corResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *corResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !r.list && req.ID != corCustomID {
		resp.Diagnostics.AddError("Invalid import id", "The id must be \""+corCustomID+"\".")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// names reads what the resource has on the router; nil when the block is
// not there. name is that of a list.
func (r *corResource) names(cfg client.Lines, name string) ([]string, error) {
	if r.list {
		return client.RunningCorList(cfg, name)
	}
	return client.RunningCorCustom(cfg)
}

// converge takes the block to what build asks for.
func (r *corResource) converge(ctx context.Context, name string, build func(current []string) string) error {
	what := "dial-peer cor custom"
	if r.list {
		what = "dial-peer cor list " + name
	}
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, what, func(cfg client.Lines) (string, error) {
			current, err := r.names(cfg, name)
			if err != nil {
				return "", err
			}
			return build(current), nil
		})
	})
}

// write is Create and Update.
func (r *corResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var (
		name  string
		set   types.Set
		model any
	)
	if r.list {
		var m corListModel
		diags.Append(plan.Get(ctx, &m)...)
		m.ID = m.Name
		name, set, model = m.Name.ValueString(), m.Members, &m
	} else {
		var m corCustomModel
		diags.Append(plan.Get(ctx, &m)...)
		m.ID = types.StringValue(corCustomID)
		set, model = m.Names, &m
	}
	if diags.HasError() {
		return diags
	}
	desired := stringsFromSet(ctx, set, &diags)
	err := r.converge(ctx, name, func(current []string) string {
		if r.list {
			return client.BuildCorListConfig(name, current, desired)
		}
		return client.BuildCorCustomConfig(current, desired)
	})
	if err != nil {
		diags.AddError("Error writing class of restriction", err.Error())
		return diags
	}
	diags.Append(state.Set(ctx, model)...)
	return diags
}

func (r *corResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *corResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *corResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var names []string
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		names, err = r.names(cfg, id.ValueString())
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading class of restriction", err.Error())
		return
	}
	if names == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	set := setOfStrings(ctx, types.StringType, names, &resp.Diagnostics)
	if r.list {
		resp.Diagnostics.Append(resp.State.Set(ctx, &corListModel{ID: id, Name: id, Members: set})...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &corCustomModel{ID: id, Names: set})...)
}

func (r *corResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := id.ValueString()
	err := r.converge(ctx, name, func(current []string) string {
		if r.list {
			return client.BuildCorListDelete(name, current)
		}
		return client.BuildCorCustomDelete(current)
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing class of restriction", err.Error())
	}
}
