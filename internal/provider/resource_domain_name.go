package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*domainNameResource)(nil)
	_ resource.ResourceWithImportState = (*domainNameResource)(nil)
)

type domainNameResource struct {
	cfg *Config
}

type domainNameModel struct {
	ID         types.String `tfsdk:"id"`
	DomainName types.String `tfsdk:"domain_name"`
}

// NewDomainNameResource returns the ios_domain_name resource.
func NewDomainNameResource() resource.Resource {
	return &domainNameResource{}
}

func (r *domainNameResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain_name"
}

func (r *domainNameResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the router's domain name (`ip domain name`). There is one per router, so declare this resource once. " +
			"The name is part of the default name of the router's RSA keys, which SSH uses. A change has not been tried against a router: " +
			"keep another way in, such as the console, when changing it on a router you reach only over SSH. " +
			"For the same reason **destroying this resource leaves the domain name on the router**, with a warning.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The domain name.",
				// No UseStateForUnknown: the id changes with the value.
			},
			"domain_name": schema.StringAttribute{
				Required:    true,
				Description: "The domain, such as `example.net`.",
				Validators:  []validator.String{stringFunc{desc: "must be a domain name", check: validateDomainName}},
			},
		},
	}
}

func (r *domainNameResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *domainNameResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *domainNameResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *domainNameResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var domainNameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)

func validateDomainName(s string) error {
	if len(s) > 253 || !domainNameRe.MatchString(s) {
		return fmt.Errorf("%q must be a domain name, such as example.net", s)
	}
	return nil
}

// write is Create and Update.
func (r *domainNameResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m domainNameModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "the domain name", func(cfg client.Lines) (string, error) {
			current, err := client.RunningDomainName(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildDomainNameConfig(current, m.DomainName.ValueString()), nil
		})
	})
	if err != nil {
		diags.AddError("Error setting the domain name", err.Error())
		return diags
	}
	m.ID = m.DomainName
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *domainNameResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	name := ""
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		name, err = client.RunningDomainName(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading the domain name", err.Error())
		return
	}
	if name == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	m := domainNameModel{ID: types.StringValue(name), DomainName: types.StringValue(name)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// Delete leaves the name where it is: without it SSH, the way in, may
// lose its keys.
func (r *domainNameResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The domain name stays on the router",
		"Terraform no longer manages it, but it was not removed: the router's SSH keys are named after it. To remove it, use \"no ip domain name\" on the router.")
}
