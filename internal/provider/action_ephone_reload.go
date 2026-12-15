package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var (
	_ action.ActionWithConfigure      = (*ephoneReloadAction)(nil)
	_ action.ActionWithValidateConfig = (*ephoneReloadAction)(nil)
)

type ephoneReloadAction struct {
	cfg *Config
}

type ephoneReloadModel struct {
	Ephones  types.Set    `tfsdk:"ephones"`
	All      types.Bool   `tfsdk:"all"`
	Mode     types.String `tfsdk:"mode"`
	CnfFiles types.Bool   `tfsdk:"create_cnf_files"`
}

// NewEphoneReloadAction returns the ios_ephone_reload action.
func NewEphoneReloadAction() action.Action {
	return &ephoneReloadAction{}
}

func (a *ephoneReloadAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ephone_reload"
}

func (a *ephoneReloadAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reloads phones of CME, so they pick up changes to their `ios_ephone` and `ios_ephone_dn`. " +
			"It writes the phones' configuration files again, then restarts or resets each phone. " +
			"A phone is out of service while it reloads. " +
			"The action finishes when the router has told the phones to reload; it does not wait for them to register again. " +
			"Needs Terraform 1.14 or later.",
		Attributes: map[string]schema.Attribute{
			"ephones": schema.SetAttribute{
				ElementType: types.Int64Type,
				Optional:    true,
				Description: "The tags of the phones to reload: the `ephone_tag` of each `ios_ephone`. Set either this or all. " +
					"A phone that does not exist is an error, and then none is reloaded.",
			},
			"all": schema.BoolAttribute{
				Optional:    true,
				Description: "Set to true to reload every phone the router has, including those Terraform does not manage.",
			},
			"mode": schema.StringAttribute{
				Optional: true,
				Description: "`restart` (the default) makes a phone read its configuration again, which takes a few seconds. " +
					"`reset` reboots it, which takes about a minute and is needed for new firmware or network settings.",
				Validators: []validator.String{stringFunc{desc: "must be restart or reset", check: func(s string) error {
					if s != client.ReloadRestart && s != client.ReloadReset {
						return fmt.Errorf("%q must be restart or reset", s)
					}
					return nil
				}}},
			},
			"create_cnf_files": schema.BoolAttribute{
				Optional:    true,
				Description: "Whether to write the phones' configuration files again first (`create cnf-files`). Defaults to true; without it a phone may reload its old configuration.",
			},
		},
	}
}

func (a *ephoneReloadAction) Configure(_ context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	a.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig wants the phones named one way. Reloading every phone
// must be asked for: it must not follow from a list left out or empty.
func (a *ephoneReloadAction) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var m ephoneReloadModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.Ephones.IsUnknown() || m.All.IsUnknown() {
		return
	}
	switch {
	case m.All.ValueBool() && !m.Ephones.IsNull():
		resp.Diagnostics.AddAttributeError(path.Root("all"), "Invalid configuration", "set either ephones or all, not both")
	case !m.All.ValueBool() && m.Ephones.IsNull():
		resp.Diagnostics.AddError("Invalid configuration", "set ephones to the tags of the phones to reload, or all to true")
	case !m.Ephones.IsNull() && len(m.Ephones.Elements()) == 0:
		resp.Diagnostics.AddAttributeError(path.Root("ephones"), "Invalid configuration", "ephones must not be empty")
	}
}

func (a *ephoneReloadAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var m ephoneReloadModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	var tags []int
	if !m.Ephones.IsNull() {
		resp.Diagnostics.Append(m.Ephones.ElementsAs(ctx, &tags, false)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	mode := client.ReloadRestart
	if !m.Mode.IsNull() {
		mode = m.Mode.ValueString()
	}
	progress := func(format string, args ...any) {
		resp.SendProgress(action.InvokeProgressEvent{Message: fmt.Sprintf(format, args...)})
	}
	err := useRouter(ctx, a.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		have, err := client.RunningEphoneTags(cfg)
		if err != nil {
			return err
		}
		if m.All.ValueBool() {
			tags = have
		}
		slices.Sort(tags)
		// Check them all before sending anything: entering an ephone
		// that does not exist would create it.
		var missing []string
		for _, tag := range tags {
			if !slices.Contains(have, tag) {
				missing = append(missing, fmt.Sprint(tag))
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("ios: no such ephone: %s; no phone was reloaded", strings.Join(missing, ", "))
		}
		if m.CnfFiles.IsNull() || m.CnfFiles.ValueBool() {
			progress("writing the phones' configuration files")
			said, err := cl.SendConfig(ctx, client.BuildCnfFiles)
			if err != nil {
				return err
			}
			if said != "" {
				progress("the router answered: %s", said)
			}
		}
		for i, tag := range tags {
			said, err := cl.SendConfig(ctx, client.BuildEphoneReload(tag, mode))
			if err != nil {
				return fmt.Errorf("ephone %d, after %d of %d phones: %w", tag, i, len(tags), err)
			}
			if said != "" {
				said = "; the router answered: " + said
			}
			progress("sent %s to ephone %d%s", mode, tag, said)
		}
		return nil
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reloading phones", err.Error())
	}
}
