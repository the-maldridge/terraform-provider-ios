package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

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
	_ resource.ResourceWithConfigure   = (*accessListResource)(nil)
	_ resource.ResourceWithImportState = (*accessListResource)(nil)
)

type accessListResource struct {
	cfg *Config
}

type accessListModel struct {
	ID      types.String `tfsdk:"id"`
	Name    types.String `tfsdk:"name"`
	Type    types.String `tfsdk:"type"`
	Entries []string     `tfsdk:"entries"`
}

// NewAccessListResource returns the ios_access_list resource.
func NewAccessListResource() resource.Resource {
	return &accessListResource{}
}

func (r *accessListResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_access_list"
}

func (r *accessListResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	kind := choice("`standard`, which looks at the source only, or `extended`. A number says which, so it can be omitted for a numbered list; a named list needs it.",
		client.StandardList, client.ExtendedList)
	kind.PlanModifiers = append(kind.PlanModifiers, stringplanmodifier.RequiresReplaceIfConfigured())
	resp.Schema = schema.Schema{
		Description: "Manages an IPv4 access list: a numbered one (`access-list`) or a named one (`ip access-list`). " +
			"The resource owns the whole list, and destroying it removes the list.\n\n" +
			"Entries added at the end are just added. **Any other change removes the list and writes it again**, so it is briefly incomplete. " +
			"For that reason a list that filters an interface (`ip access-group`) or a line (`access-class`) can only be added to, and cannot be destroyed: " +
			"a list half written could cut the provider off.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The name or number.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The number (1-99 and 1300-1999 standard, 100-199 and 2000-2699 extended) or the name. Changing it replaces the list.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a list name or number", check: validateAccessListName}},
			},
			"type": kind,
			"entries": schema.ListAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "The entries in order, each as IOS shows it, such as `permit 192.0.2.0 0.0.0.255`, `deny ip any any` or `remark Lab`. " +
					"Extra spaces the router shows are left out. IOS rewrites some forms, such as a port number to its name, " +
					"and can move the host entries of a standard list; write them as it shows them, or the apply fails.",
				Validators: []validator.List{entryList{}},
			},
		},
	}
}

var accessListNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func validateAccessListName(s string) error {
	if !accessListNameRe.MatchString(s) {
		return fmt.Errorf("%q must be a number, or a name of letters, digits, _ . and -", s)
	}
	if client.Numbered(s) {
		_, err := client.NumberedListType(s)
		return err
	}
	return nil
}

func validateAccessEntry(s string) error {
	if err := validateText(s); err != nil {
		return err
	}
	switch word, rest, _ := strings.Cut(s, " "); {
	case word != "permit" && word != "deny" && word != "remark", rest == "":
		return fmt.Errorf("%q must start with permit, deny or remark, and say what", s)
	case word != "remark" && s != strings.Join(strings.Fields(s), " "):
		return fmt.Errorf("%q must have one space between words", s)
	}
	return nil
}

// entryList checks the entries of an access list.
type entryList struct{}

func (entryList) Description(context.Context) string {
	return "one or more permit, deny or remark entries"
}

func (v entryList) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (entryList) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if !req.ConfigValue.IsUnknown() && len(req.ConfigValue.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Empty access list", "a list needs at least one entry")
	}
	for i, e := range req.ConfigValue.Elements() {
		if s, ok := e.(types.String); ok && !s.IsUnknown() {
			if err := validateAccessEntry(s.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Invalid entry", err.Error())
			}
		}
	}
}

func (r *accessListResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *accessListResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// write is Create and Update.
func (r *accessListResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m accessListModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.AccessList{Name: m.Name.ValueString(), Type: m.Type.ValueString(), Entries: m.Entries}
	if client.Numbered(desired.Name) {
		kind, err := client.NumberedListType(desired.Name)
		if err == nil && desired.Type != "" && desired.Type != kind {
			err = fmt.Errorf("ios: access list %s is %s, not %s", desired.Name, kind, desired.Type)
		}
		if err != nil {
			diags.AddError("Error writing access list", err.Error())
			return diags
		}
		desired.Type = kind
	} else if desired.Type == "" {
		diags.AddError("Error writing access list", "ios: a named access list needs a type")
		return diags
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "access list "+desired.Name, func(cfg client.Lines) (string, error) {
			return client.BuildAccessListConfig(cfg, desired)
		})
	})
	if err != nil {
		diags.AddError("Error writing access list", err.Error())
		return diags
	}
	m.ID, m.Type = m.Name, types.StringValue(desired.Type)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *accessListResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *accessListResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *accessListResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var a *client.AccessList
	err := validateAccessListName(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			a, err = client.RunningAccessList(cfg, id.ValueString())
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading access list", err.Error())
		return
	}
	if a == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := accessListModel{ID: id, Name: id, Type: types.StringValue(a.Type), Entries: a.Entries}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *accessListResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "access list "+id.ValueString(), func(cfg client.Lines) (string, error) {
			return client.BuildAccessListDelete(cfg, id.ValueString())
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error removing access list", err.Error())
	}
}
