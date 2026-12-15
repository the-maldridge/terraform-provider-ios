package provider

import (
	"context"
	"fmt"
	"regexp"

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
	_ resource.ResourceWithConfigure   = (*tftpServerFileResource)(nil)
	_ resource.ResourceWithImportState = (*tftpServerFileResource)(nil)
)

type tftpServerFileResource struct {
	cfg *Config
}

type tftpServerFileModel struct {
	ID         types.String `tfsdk:"id"`
	File       types.String `tfsdk:"file"`
	Alias      types.String `tfsdk:"alias"`
	AccessList types.String `tfsdk:"access_list"`
}

// NewTFTPServerFileResource returns the ios_tftp_server_file resource.
func NewTFTPServerFileResource() resource.Resource {
	return &tftpServerFileResource{}
}

func (r *tftpServerFileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tftp_server_file"
}

func (r *tftpServerFileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	word := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Description: desc,
			Validators:  []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
		}
	}
	alias := word("The name to serve it under, such as `United_States/g3-tones.xml`. Omit it for the file's own name. Changing it replaces the resource.")
	alias.PlanModifiers = []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "Manages a file the router serves over TFTP (`tftp-server`), such as a phone's firmware, ring tones or wallpaper. " +
			"The file must already be on the router: this manages only the configuration, and passes on the router's warning when there is no such file. " +
			"A file can be served under several aliases, but not both with and without one, since the router would replace one with the other. " +
			"To serve it under its own name as well, give it that name as an alias. " +
			"Anyone who can reach the router can fetch it, unless `access_list` says otherwise. " +
			"Creating one that already exists adopts it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "The file, followed by ` alias ` and the alias when there is one.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"file": schema.StringAttribute{
				Required:      true,
				Description:   "The file, with its file system, such as `flash:term11.default.loads`. Changing it replaces the resource.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringFunc{desc: "must be a file on the router", check: validateLocalFile}},
			},
			"alias":       alias,
			"access_list": word("The number or name of the access list of those who may fetch it. Omit it for anyone."),
		},
	}
}

func (r *tftpServerFileResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *tftpServerFileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

var localFileRe = regexp.MustCompile(`^[a-z][a-z0-9]*:\S+$`)

func validateLocalFile(s string) error {
	if err := validateWord(s); err != nil {
		return err
	}
	if !localFileRe.MatchString(s) {
		return fmt.Errorf("%q must start with a file system, as in flash:term11.default.loads", s)
	}
	return nil
}

// write is Create and Update.
func (r *tftpServerFileResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m tftpServerFileModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	f := client.TFTPServerFile{File: m.File.ValueString(), Alias: m.Alias.ValueString(), AccessList: m.AccessList.ValueString()}
	said := ""
	err := useRouter(ctx, r.cfg, func(cl *session) (err error) {
		said, err = cl.convergeSaid(ctx, "tftp-server "+f.ID(), func(cfg client.Lines) (string, error) {
			return client.BuildTFTPServerFileConfig(cfg, f)
		})
		return err
	})
	if err != nil {
		diags.AddError("Error writing TFTP server file", err.Error())
		return diags
	}
	if said != "" {
		// "Warning: flash:a.xml does not exist.  Command retained."
		diags.AddWarning("The router's answer to tftp-server", said)
	}
	m.ID = types.StringValue(f.ID())
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

func (r *tftpServerFileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *tftpServerFileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *tftpServerFileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var f *client.TFTPServerFile
	want, err := client.ParseTFTPServerFileID(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			cfg, err := cl.runningConfig(ctx)
			if err != nil {
				return err
			}
			f, err = client.RunningTFTPServerFile(cfg, want.File, want.Alias)
			return err
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading TFTP server file", err.Error())
		return
	}
	if f == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	m := tftpServerFileModel{ID: types.StringValue(f.ID()), File: types.StringValue(f.File), Alias: stringOrNull(f.Alias), AccessList: stringOrNull(f.AccessList)}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *tftpServerFileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	f, err := client.ParseTFTPServerFileID(id.ValueString())
	if err == nil {
		err = useRouter(ctx, r.cfg, func(cl *session) error {
			return cl.converge(ctx, "tftp-server "+f.ID(), func(cfg client.Lines) (string, error) {
				return client.BuildTFTPServerFileDelete(cfg, f.File, f.Alias)
			})
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error removing TFTP server file", err.Error())
	}
}
