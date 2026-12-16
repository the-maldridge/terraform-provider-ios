package provider

import (
	"context"
	"fmt"
	"net/netip"
	"strconv"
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

// An object with a name and a set of values: ios_ip_local_pool,
// ios_aaa_attribute_list and ios_bba_group_pppoe.

var (
	_ resource.ResourceWithConfigure   = (*namedSetResource)(nil)
	_ resource.ResourceWithImportState = (*namedSetResource)(nil)
)

type namedSet struct {
	typeName, description string
	// attribute holds the values: a set of strings that pass check, or,
	// with number set, one optional number.
	attribute, attributeDescription string
	number                          bool
	check                           func(string) error

	read  func(client.Lines, string) ([]string, error)
	build func(name string, current, desired []string) string
	drop  func(name string, current []string) string
}

type namedSetResource struct {
	cfg *Config
	set namedSet
}

// NewIPLocalPoolResource returns the ios_ip_local_pool resource.
func NewIPLocalPoolResource() resource.Resource {
	return &namedSetResource{set: namedSet{
		typeName: "_ip_local_pool",
		description: "Manages a pool of addresses handed to callers (`ip local pool`), by name. " +
			"An interface takes it with `peer_default_address_pools` of `ios_ppp_interface`. " +
			"**The resource owns the pool**: ranges it does not list are removed. A pool that is part of a group is an error.",
		attribute:            "ranges",
		attributeDescription: "The ranges, each the first and last address with a space between, such as `192.0.2.10 192.0.2.20`, or one address.",
		check:                validatePoolRange,
		read:                 client.RunningIPLocalPool,
		build:                client.BuildIPLocalPoolConfig,
		drop:                 client.BuildIPLocalPoolDelete,
	}}
}

// NewAAAAttributeListResource returns the ios_aaa_attribute_list
// resource.
func NewAAAAttributeListResource() resource.Resource {
	return &namedSetResource{set: namedSet{
		typeName: "_aaa_attribute_list",
		description: "Manages a list of attributes for a caller (`aaa attribute list`), such as a fixed address. " +
			"An `ios_user` takes it with `aaa_attribute_list`. **The resource owns the list**: attributes it does not have are removed.",
		attribute:            "attributes",
		attributeDescription: "Each as the running config shows it after `attribute type`, such as `addr 192.0.2.9 service ppp protocol ip`.",
		check:                validateText,
		read:                 client.RunningAAAAttributeList,
		build:                client.BuildAAAAttributeListConfig,
		drop:                 client.BuildAAAAttributeListDelete,
	}}
}

// NewBBAGroupResource returns the ios_bba_group_pppoe resource.
func NewBBAGroupResource() resource.Resource {
	return &namedSetResource{set: namedSet{
		typeName: "_bba_group_pppoe",
		description: "Manages a PPPoE group (`bba-group pppoe`): which virtual template answers PPPoE callers. " +
			"A subinterface takes it with `pppoe_group` of `ios_interface`. Its other settings are left as they are.",
		attribute:            "virtual_template",
		attributeDescription: "The number of the `Virtual-Template` interface. Omit it for none.",
		number:               true,
		read:                 client.RunningBBAGroup,
		build:                client.BuildBBAGroupConfig,
		drop:                 client.BuildBBAGroupDelete,
	}}
}

// validatePoolRange takes what the router prints for a range.
func validatePoolRange(s string) error {
	f := strings.Split(s, " ")
	for _, a := range f {
		if p, err := netip.ParseAddr(a); err != nil || !p.Is4() || len(f) > 2 {
			return fmt.Errorf("%q must be one IPv4 address, or the first and the last with one space between", s)
		}
	}
	return nil
}

func (r *namedSetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.set.typeName
}

func (r *namedSetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	var values schema.Attribute = schema.SetAttribute{
		ElementType: types.StringType,
		Required:    true,
		Description: r.set.attributeDescription,
		Validators:  []validator.Set{stringSetOf{desc: "valid", check: r.set.check}},
	}
	if r.set.number {
		values = schema.Int64Attribute{Optional: true, Description: r.set.attributeDescription, Validators: []validator.Int64{positive{}}}
	}
	resp.Schema = schema.Schema{
		Description: r.set.description,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The name.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:      true,
				Description:   "The name. Changing it replaces the object.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			r.set.attribute: values,
		},
	}
}

func (r *namedSetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *namedSetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *namedSetResource) converge(ctx context.Context, name string, build func(current []string) string) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, strings.TrimPrefix(r.set.typeName, "_")+" "+name, func(cfg client.Lines) (string, error) {
			current, err := r.set.read(cfg, name)
			if err != nil {
				return "", err
			}
			return build(current), nil
		})
	})
}

// write is Create and Update.
func (r *namedSetResource) write(ctx context.Context, plan tfsdkPlan, state tfsdkState) (diags diag.Diagnostics) {
	var (
		name    types.String
		desired = []string{}
	)
	diags.Append(plan.GetAttribute(ctx, path.Root("name"), &name)...)
	var set types.Set
	var number types.Int64
	if r.set.number {
		diags.Append(plan.GetAttribute(ctx, path.Root(r.set.attribute), &number)...)
		if !number.IsNull() {
			desired = []string{strconv.FormatInt(number.ValueInt64(), 10)}
		}
	} else {
		diags.Append(plan.GetAttribute(ctx, path.Root(r.set.attribute), &set)...)
		desired = stringsFromSet(ctx, set, &diags)
	}
	if diags.HasError() {
		return diags
	}
	n := name.ValueString()
	if err := r.converge(ctx, n, func(current []string) string { return r.set.build(n, current, desired) }); err != nil {
		diags.AddError("Error writing "+strings.TrimPrefix(r.set.typeName, "_"), err.Error())
		return diags
	}
	diags.Append(state.SetAttribute(ctx, path.Root("id"), name)...)
	diags.Append(state.SetAttribute(ctx, path.Root("name"), name)...)
	if r.set.number {
		diags.Append(state.SetAttribute(ctx, path.Root(r.set.attribute), number)...)
	} else {
		diags.Append(state.SetAttribute(ctx, path.Root(r.set.attribute), set)...)
	}
	return diags
}

func (r *namedSetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *namedSetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *namedSetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var values []string
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		values, err = r.set.read(cfg, id.ValueString())
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading "+strings.TrimPrefix(r.set.typeName, "_"), err.Error())
		return
	}
	if values == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), id)...)
	if !r.set.number {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.set.attribute), setOfStrings(ctx, types.StringType, values, &resp.Diagnostics))...)
		return
	}
	number := types.Int64Null()
	if len(values) > 0 {
		n, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil {
			resp.Diagnostics.AddError("Error reading "+strings.TrimPrefix(r.set.typeName, "_"), "ios: not a number: "+values[0])
			return
		}
		number = types.Int64Value(n)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(r.set.attribute), number)...)
}

func (r *namedSetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := id.ValueString()
	if err := r.converge(ctx, name, func(current []string) string { return r.set.drop(name, current) }); err != nil {
		resp.Diagnostics.AddError("Error removing "+strings.TrimPrefix(r.set.typeName, "_"), err.Error())
	}
}
