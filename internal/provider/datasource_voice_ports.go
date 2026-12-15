package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*voicePortsDataSource)(nil)

type voicePortsDataSource struct {
	cfg *Config
}

type voicePortsModel struct {
	ID    types.String           `tfsdk:"id"`
	Ports []voicePortStatusModel `tfsdk:"ports"`
}

type voicePortStatusModel struct {
	Port       types.String `tfsdk:"port"`
	Channel    types.String `tfsdk:"channel"`
	SignalType types.String `tfsdk:"signal_type"`
	AdminState types.String `tfsdk:"admin_state"`
	OperState  types.String `tfsdk:"oper_state"`
	InStatus   types.String `tfsdk:"in_status"`
	OutStatus  types.String `tfsdk:"out_status"`
}

// NewVoicePortsDataSource returns the ios_voice_ports data source.
func NewVoicePortsDataSource() datasource.DataSource {
	return &voicePortsDataSource{}
}

func (d *voicePortsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_voice_ports"
}

func (d *voicePortsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: desc}
	}
	resp.Schema = schema.Schema{
		Description: "Lists the router's voice ports and their state (`show voice port summary`). " +
			"The state is read when Terraform reads the data source and changes with every call: " +
			"use it for reports and conditions, not as a value a resource must keep.",
		Attributes: map[string]schema.Attribute{
			"id": str("Always `voice_ports`."),
			"ports": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The voice ports in the router's order. A PRI has one entry per channel, all with the same port.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"port":        str("The voice port, such as `1/0/0` or `0/0/0:23`."),
					"channel":     str("The channel as the router prints it, such as `01`; null for a port without channels."),
					"signal_type": str("The signalling type: `fxs-ls` for an analog phone port, `isdn-voice` for a PRI channel, `efxs` for the virtual port of an ephone-dn, ..."),
					"admin_state": str("`up`, or `down` when the port is shut down."),
					"oper_state":  str("The operational state: `up`, `down` or `dorm` (dormant, as an idle analog port is)."),
					"in_status":   str("The state of the port's input side, such as `on-hook`; null when the router prints none."),
					"out_status":  str("The state of the port's output side, such as `idle`; null when the router prints none."),
				}},
			},
		},
	}
}

func (d *voicePortsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (d *voicePortsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var ports []client.VoicePortStatus
	err := useRouter(ctx, d.cfg, func(cl *session) error {
		output, err := cl.Show(ctx, "show voice port summary")
		if err != nil {
			return err
		}
		ports, err = client.ParseShowVoicePortSummary(output)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading voice ports", err.Error())
		return
	}
	m := voicePortsModel{ID: types.StringValue("voice_ports"), Ports: []voicePortStatusModel{}}
	for _, p := range ports {
		m.Ports = append(m.Ports, voicePortStatusModel{
			Port:       types.StringValue(p.Port),
			Channel:    stringOrNull(p.Channel),
			SignalType: types.StringValue(p.SignalType),
			AdminState: types.StringValue(p.Admin),
			OperState:  types.StringValue(p.Oper),
			InStatus:   stringOrNull(p.InStatus),
			OutStatus:  stringOrNull(p.OutStatus),
		})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
