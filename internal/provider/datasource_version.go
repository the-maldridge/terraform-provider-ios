package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*versionDataSource)(nil)

type versionDataSource struct {
	cfg *Config
}

type versionModel struct {
	ID             types.String `tfsdk:"id"`
	Version        types.String `tfsdk:"version"`
	Image          types.String `tfsdk:"image"`
	BuildDate      types.String `tfsdk:"build_date"`
	BootROM        types.String `tfsdk:"boot_rom"`
	SystemImage    types.String `tfsdk:"system_image"`
	Model          types.String `tfsdk:"model"`
	Serial         types.String `tfsdk:"serial"`
	ConfigRegister types.String `tfsdk:"config_register"`
	Uptime         types.String `tfsdk:"uptime"`
	RestartedAt    types.String `tfsdk:"restarted_at"`
}

// NewVersionDataSource returns the ios_version data source.
func NewVersionDataSource() datasource.DataSource {
	return &versionDataSource{}
}

func (d *versionDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_version"
}

func (d *versionDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computed := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: desc}
	}
	resp.Schema = schema.Schema{
		Description: "Provides the software version and hardware identity the router reports in `show version`. " +
			"A value the router does not report is null.",
		Attributes: map[string]schema.Attribute{
			"id":              computed("The software version; identical to version."),
			"version":         computed("The software release, such as `15.1(4)M12a`."),
			"image":           computed("The platform and feature set of the image, such as `C2800NM-ADVENTERPRISEK9_IVS-M`."),
			"build_date":      computed("When the running image was compiled, such as `Tue 04-Oct-16 03:37`."),
			"boot_rom":        computed("The bootstrap (ROM monitor) version, such as `12.4(13r)T`."),
			"system_image":    computed("The file the router booted from, such as `flash:c2800nm-adventerprisek9_ivs-mz.151-4.M12a.bin`."),
			"model":           computed("The product ID, such as `CISCO2811`; on releases that print no license UDI, the short name, such as `2811`."),
			"serial":          computed("The chassis serial number."),
			"config_register": computed("The configuration register in use, such as `0x2102`."),
			"uptime":          computed("The time since the last restart as the router prints it, such as `31 minutes`. It changes between reads; prefer restarted_at in outputs."),
			"restarted_at":    computed("When the router last restarted, such as `02:25:59 UTC Tue Dec 15 2026`; null when its clock was not set."),
		},
	}
}

func (d *versionDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (d *versionDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var ver client.Version
	err := useRouter(ctx, d.cfg, func(cl *session) error {
		output, err := cl.Show(ctx, "show version")
		if err != nil {
			return err
		}
		ver, err = client.ParseVersion(output)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading router version", err.Error())
		return
	}
	m := versionModel{
		ID:             types.StringValue(ver.Version),
		Version:        types.StringValue(ver.Version),
		Image:          stringOrNull(ver.Image),
		BuildDate:      stringOrNull(ver.BuildDate),
		BootROM:        stringOrNull(ver.BootROM),
		SystemImage:    stringOrNull(ver.SystemImage),
		Model:          stringOrNull(ver.Model),
		Serial:         stringOrNull(ver.Serial),
		ConfigRegister: stringOrNull(ver.ConfigRegister),
		Uptime:         stringOrNull(ver.Uptime),
		RestartedAt:    stringOrNull(ver.RestartedAt),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
