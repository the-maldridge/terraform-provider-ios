package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var _ action.ActionWithConfigure = (*createCnfFilesAction)(nil)

type createCnfFilesAction struct {
	cfg *Config
}

// NewCreateCnfFilesAction returns the ios_create_cnf_files action.
func NewCreateCnfFilesAction() action.Action { return &createCnfFilesAction{} }

func (a *createCnfFilesAction) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_create_cnf_files"
}

func (a *createCnfFilesAction) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Writes the configuration files CME has for its phones (`create cnf-files` in `telephony-service`). " +
			"A phone reads its file when it starts: on a new router, run this once the phones are configured. " +
			"It does not touch phones that are running; `ios_ephone_reload` writes the files too, and then reloads phones. " +
			"The action finishes when the router has taken the command. " +
			"Needs Terraform 1.14 or later.",
	}
}

func (a *createCnfFilesAction) Configure(_ context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	a.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (a *createCnfFilesAction) Invoke(ctx context.Context, _ action.InvokeRequest, resp *action.InvokeResponse) {
	err := useRouter(ctx, a.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		if err := client.CheckTelephonyService(cfg); err != nil {
			return err
		}
		said, err := cl.SendConfig(ctx, client.BuildCnfFiles)
		if err != nil {
			return err
		}
		if said != "" {
			said = "; the router answered: " + said
		}
		resp.SendProgress(action.InvokeProgressEvent{Message: "wrote the phones' configuration files" + said})
		return nil
	})
	if err != nil {
		resp.Diagnostics.AddError("Error writing the phones' configuration files", err.Error())
	}
}
