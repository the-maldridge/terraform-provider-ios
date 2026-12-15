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
	_ resource.ResourceWithConfigure   = (*hostnameResource)(nil)
	_ resource.ResourceWithImportState = (*hostnameResource)(nil)
)

type hostnameResource struct {
	cfg *Config
}

type hostnameModel struct {
	ID       types.String `tfsdk:"id"`
	Hostname types.String `tfsdk:"hostname"`
}

// NewHostnameResource returns the ios_hostname resource.
func NewHostnameResource() resource.Resource {
	return &hostnameResource{}
}

func (r *hostnameResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_hostname"
}

func (r *hostnameResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the router's hostname. There is one per router, so declare this resource once. " +
			"Destroying it returns the router to its default name, `" + client.DefaultHostname + "`. " +
			"The name is part of the default name of the router's RSA keys, which SSH uses. " +
			"On IOS 15.1 SSH keeps working after a rename, but that has not been tested across a reload: " +
			"keep another way in, such as the console, when renaming a router you reach only over SSH.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The configured hostname.",
				// No UseStateForUnknown: the id changes with the value.
			},
			"hostname": schema.StringAttribute{
				Required: true,
				Description: "The hostname: up to 63 letters, digits and hyphens, starting with a letter and not ending with a hyphen. " +
					"The domain is set separately.",
				Validators: []validator.String{
					stringFunc{desc: "must be a valid hostname", check: validateHostname},
				},
			},
		},
	}
}

func (r *hostnameResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *hostnameResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

var hostnameRe = regexp.MustCompile(`^[A-Za-z]([A-Za-z0-9-]*[A-Za-z0-9])?$`)

// validateHostname checks a hostname against the rules Cisco documents
// (RFC 1035 labels). IOS takes some names outside them with a warning;
// they are refused here, also because the name is in every prompt, where
// a "(" or a space would stop the session from recognizing it.
func validateHostname(name string) error {
	if len(name) > 63 {
		return fmt.Errorf("must be 63 characters or fewer (got %d)", len(name))
	}
	if !hostnameRe.MatchString(name) {
		return fmt.Errorf("%q must start with a letter, end with a letter or digit, and contain only letters, digits and hyphens", name)
	}
	return nil
}

func readHostname(ctx context.Context, cl *session) (string, error) {
	cfg, err := cl.runningConfig(ctx)
	if err != nil {
		return "", err
	}
	return client.RunningHostname(cfg)
}

// setHostname makes the hostname name ("" for the default) and reads it
// back: IOS answers some names it does not take with no more than a
// warning.
func setHostname(ctx context.Context, cl *session, name string) error {
	current, err := readHostname(ctx, cl)
	if err != nil {
		return err
	}
	change := client.BuildHostnameConfig(current, name)
	if change == "" {
		return nil
	}
	if err := cl.SendConfig(ctx, change); err != nil {
		return err
	}
	got, err := readHostname(ctx, cl)
	if err != nil {
		return fmt.Errorf("reading the hostname back: %w", err)
	}
	if client.BuildHostnameConfig(got, name) != "" {
		return fmt.Errorf("ios: the hostname is %q after %q", got, change)
	}
	return nil
}

// write is Create and Update.
func (r *hostnameResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m hostnameModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return setHostname(ctx, cl, m.Hostname.ValueString())
	})
	if err != nil {
		diags.AddError("Error setting the hostname", err.Error())
		return diags
	}
	m.ID = m.Hostname
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *hostnameResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *hostnameResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *hostnameResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var name string
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		var err error
		name, err = readHostname(ctx, cl)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading the hostname", err.Error())
		return
	}
	if name == "" {
		resp.State.RemoveResource(ctx)
		return
	}
	m := hostnameModel{ID: types.StringValue(name), Hostname: types.StringValue(name)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *hostnameResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	err := useRouter(ctx, r.cfg, func(cl *session) error { return setHostname(ctx, cl, "") })
	if err != nil {
		resp.Diagnostics.AddError("Error removing the hostname", err.Error())
	}
}
