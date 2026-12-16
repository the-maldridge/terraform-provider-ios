package provider

import (
	"context"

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
	_ resource.ResourceWithConfigure   = (*gwAccountingFileResource)(nil)
	_ resource.ResourceWithImportState = (*gwAccountingFileResource)(nil)
)

type gwAccountingFileResource struct {
	cfg *Config
}

type gwAccountingFileModel struct {
	ID         types.String `tfsdk:"id"`
	Primary    types.String `tfsdk:"primary_ifs"`
	CDRFormat  types.String `tfsdk:"cdr_format"`
	FlushTimer types.Int64  `tfsdk:"cdr_flush_timer"`
}

const gwAccountingFileID = "gw-accounting-file"

// NewGWAccountingFileResource returns the ios_gw_accounting_file resource.
func NewGWAccountingFileResource() resource.Resource {
	return &gwAccountingFileResource{}
}

func (r *gwAccountingFileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gw_accounting_file"
}

func (r *gwAccountingFileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the writing of call records to a file (`gw-accounting file`). There is one per router, and destroying it stops the records. " +
			"Settings this resource does not have are left as they are.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `gw-accounting-file`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"cdr_format": schema.StringAttribute{
				Optional:    true,
				Description: "The format of the records (`cdr-format`), such as `compact`. Omit it for the router's default.",
				Validators:  []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
			},
			"cdr_flush_timer": schema.Int64Attribute{
				Optional:    true,
				Description: "After how many minutes records are written out (`maximum cdrflush-timer`). Omit it for the router's default.",
				Validators:  []validator.Int64{positive{}},
			},
			"primary_ifs": schema.StringAttribute{
				Optional:    true,
				Description: "Where on the router's file systems the records go (`primary ifs`), such as `flash:cdr/rec`. Omit it for none.",
				Validators:  []validator.String{stringFunc{desc: "must be a file on a file system", check: validateLocalFile}},
			},
		},
	}
}

func (r *gwAccountingFileResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *gwAccountingFileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// write is Create and Update.
func (r *gwAccountingFileResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m gwAccountingFileModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired := client.GWAccountingFile{Primary: m.Primary.ValueString(), CDRFormat: m.CDRFormat.ValueString(), FlushTimer: numberText(m.FlushTimer)}
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "gw-accounting file", func(cfg client.Lines) (string, error) {
			current, err := client.RunningGWAccountingFile(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildGWAccountingFileConfig(current, desired), nil
		})
	})
	if err != nil {
		diags.AddError("Error writing call record settings", err.Error())
		return diags
	}
	m.ID = types.StringValue(gwAccountingFileID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *gwAccountingFileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *gwAccountingFileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *gwAccountingFileResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var g *client.GWAccountingFile
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		g, err = client.RunningGWAccountingFile(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading call record settings", err.Error())
		return
	}
	if g == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := gwAccountingFileModel{ID: types.StringValue(gwAccountingFileID), Primary: stringOrNull(g.Primary), CDRFormat: stringOrNull(g.CDRFormat), FlushTimer: numberOrNull(g.FlushTimer)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *gwAccountingFileResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "gw-accounting file", func(cfg client.Lines) (string, error) {
			current, err := client.RunningGWAccountingFile(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildGWAccountingFileDelete(current), nil
		})
	})
	if err != nil {
		resp.Diagnostics.AddError("Error stopping call records", err.Error())
	}
}
