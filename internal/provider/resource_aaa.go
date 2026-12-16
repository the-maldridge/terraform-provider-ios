package provider

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*aaaResource)(nil)
	_ resource.ResourceWithImportState = (*aaaResource)(nil)
)

type aaaResource struct {
	cfg *Config
}

type aaaModel struct {
	ID      types.String `tfsdk:"id"`
	Login   types.Map    `tfsdk:"authentication_login"`
	Exec    types.Map    `tfsdk:"authorization_exec"`
	Console types.Bool   `tfsdk:"authorization_console"`
	PPP     types.Map    `tfsdk:"authentication_ppp"`
	Network types.Map    `tfsdk:"authorization_network"`
}

// aaaID is the id of the one ios_aaa.
const aaaID = "aaa"

// methodsType is the type of a method list.
var methodsType = types.ListType{ElemType: types.StringType}

// lockoutText is what ios_aaa and ios_line say about the guard.
const lockoutText = "**The provider does not lock itself out**: before it sends a change it works out whether it could still log in and configure the router, " +
	"as the user and over the connection (SSH or console) it has now. If not, or if that would be up to a RADIUS or TACACS+ server, the change is an error and nothing is sent. " +
	"Changes to the other way in are not checked like that, so keep one that works while you change the other. " +
	"The check is off when the provider cannot tell how it gets in today, such as with a server already."

// NewAAAResource returns the ios_aaa resource.
func NewAAAResource() resource.Resource { return &aaaResource{} }

func (r *aaaResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_aaa"
}

func (r *aaaResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	lists := func(desc string, known []string) schema.MapAttribute {
		return schema.MapAttribute{
			ElementType: methodsType,
			Optional:    true,
			Computed:    true,
			Description: desc + " The key is the name of the list, `default` for the one that counts where no other is named. " +
				"The value is one to four methods, asked in order: the next one only when the one before gives no answer, not when it says no. " +
				"A method is `group` and a server group, such as `group tacacs+`, or one of `" + strings.Join(known, "`, `") + "`. " +
				"**A list that is not in the map is removed**, and leaving the attribute out removes them all.",
			Default:    mapdefault.StaticValue(types.MapValueMust(methodsType, map[string]attr.Value{})),
			Validators: []validator.Map{methodLists{known}},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages how the router decides who may log in, and with which privilege (`aaa new-model`). " +
			"There is one per router, so declare this resource once. Creating it turns AAA on. `ios_line` says which list a line uses. " +
			"Servers and their groups, accounting and the other kinds of lists are left as they are.\n\n" +
			lockoutText + "\n\n" +
			"A list a line uses cannot be removed: change the line first, in an apply of its own. " +
			"**Destroying the resource turns AAA off** (`no aaa new-model`), which removes every list. Lines then log in as their own settings say, which can lock you out.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + aaaID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"authentication_login":  lists("How users prove who they are (`aaa authentication login`). Without a `default` list the router asks its local users, and lets anyone in on the console.", client.LoginMethods),
			"authorization_exec":    lists("What users get once they are in (`aaa authorization exec`). Without one, the privilege of an `ios_user` does not count, only that of the line.", client.ExecMethods),
			"authentication_ppp":    lists("How callers prove who they are over PPP (`aaa authentication ppp`).", client.PPPMethods),
			"authorization_network": lists("What network services callers get, such as the address of their attribute list (`aaa authorization network`).", client.NetworkMethods),
			"authorization_console": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Whether `authorization_exec` counts on the console too (`aaa authorization console`). Defaults to false.",
				Default:     booldefault.StaticBool(false),
			},
		},
	}
}

func (r *aaaResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *aaaResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *aaaResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *aaaResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

// maxMethods is how many methods IOS takes in a list.
const maxMethods = 4

// methodLists checks a map of method lists.
type methodLists struct{ known []string }

func (methodLists) Description(context.Context) string {
	return "must be method lists by name"
}

func (v methodLists) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v methodLists) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for name, value := range req.ConfigValue.Elements() {
		at := req.Path.AtMapKey(name)
		if err := validateWord(name); err != nil {
			resp.Diagnostics.AddAttributeError(at, "Invalid list name", err.Error())
		}
		list, ok := value.(types.List)
		if !ok || list.IsUnknown() {
			continue
		}
		if n := len(list.Elements()); n < 1 || n > maxMethods {
			resp.Diagnostics.AddAttributeError(at, "Invalid list", fmt.Sprintf("list %q has %d methods, want 1 to %d", name, n, maxMethods))
		}
		for _, e := range list.Elements() {
			s, ok := e.(types.String)
			if !ok || s.IsUnknown() {
				continue
			}
			if err := v.check(s.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(at, "Invalid method", err.Error())
			}
		}
	}
}

func (v methodLists) check(method string) error {
	if group, ok := strings.CutPrefix(method, "group "); ok && validateWord(group) == nil {
		return nil
	}
	if !slices.Contains(v.known, method) {
		return fmt.Errorf("%q must be \"group\" and a name, or one of %s", method, strings.Join(v.known, ", "))
	}
	return nil
}

// access is how the provider gets into the router as it is configured.
func (c *Config) access(cfg client.Lines) (client.Access, error) {
	return client.RunningAccess(cfg, c.Username, c.SerialDevice != "", c.EnablePassword != "")
}

// listsFrom is a map of method lists, nil for one the configuration
// leaves to the router.
func listsFrom(ctx context.Context, m types.Map, diags *diag.Diagnostics) map[string][]string {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	lists := map[string][]string{}
	diags.Append(m.ElementsAs(ctx, &lists, false)...)
	return lists
}

func listsValue(lists map[string][]string) types.Map {
	elems := map[string]attr.Value{}
	for _, name := range slices.Collect(maps.Keys(lists)) {
		var methods []attr.Value
		for _, m := range lists[name] {
			methods = append(methods, types.StringValue(m))
		}
		elems[name] = types.ListValueMust(types.StringType, methods)
	}
	return types.MapValueMust(methodsType, elems)
}

// read returns nil when AAA is off.
func (r *aaaResource) read(ctx context.Context) (*aaaModel, error) {
	var a client.AAA
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		a, err = client.RunningAAA(cfg)
		return err
	})
	if err != nil || !a.NewModel {
		return nil, err
	}
	return &aaaModel{ID: types.StringValue(aaaID), Login: listsValue(a.Login), Exec: listsValue(a.Exec), Console: types.BoolValue(a.Console),
		PPP: listsValue(a.PPP), Network: listsValue(a.Network)}, nil
}

// write is Create and Update.
func (r *aaaResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m aaaModel
	diags.Append(plan.Get(ctx, &m)...)
	desired := client.AAASettings{Login: listsFrom(ctx, m.Login, &diags), Exec: listsFrom(ctx, m.Exec, &diags),
		PPP: listsFrom(ctx, m.PPP, &diags), Network: listsFrom(ctx, m.Network, &diags)}
	if diags.HasError() {
		return diags
	}
	if !m.Console.IsNull() && !m.Console.IsUnknown() {
		desired.Console = m.Console.ValueBoolPointer()
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "AAA", func(cfg client.Lines) (string, error) {
			before, err := r.cfg.access(cfg)
			if err != nil {
				return "", err
			}
			change := client.BuildAAAConfig(before.AAA, desired)
			if change == "" {
				return "", nil
			}
			after := before
			after.AAA = before.AAA.With(desired)
			if err := client.CheckLists(after.AAA, after.Lines); err != nil {
				return "", err
			}
			return change, client.CheckChange(before, after)
		})
	})
	if err != nil {
		diags.AddError("Error writing AAA", err.Error())
		return diags
	}
	got, err := r.read(ctx)
	if err == nil && got == nil {
		err = errors.New("ios: AAA is off after the change")
	}
	if err != nil {
		diags.AddError("Error reading AAA", err.Error())
		return diags
	}
	diags.Append(state.Set(ctx, got)...)
	return diags
}

func (r *aaaResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	m, err := r.read(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error reading AAA", err.Error())
		return
	}
	if m == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete turns AAA off.
func (r *aaaResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "AAA", func(cfg client.Lines) (string, error) {
			current, err := client.RunningAAA(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildAAADelete(current), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error turning AAA off", err.Error())
	}
}
