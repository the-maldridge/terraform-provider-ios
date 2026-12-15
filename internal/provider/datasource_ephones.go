package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*ephonesDataSource)(nil)

type ephonesDataSource struct {
	cfg *Config
}

type ephonesModel struct {
	ID      types.String        `tfsdk:"id"`
	Ephones []ephoneStatusModel `tfsdk:"ephones"`
}

type ephoneStatusModel struct {
	Tag        types.Int64  `tfsdk:"ephone_tag"`
	MAC        types.String `tfsdk:"mac_address"`
	State      types.String `tfsdk:"state"`
	Registered types.Bool   `tfsdk:"registered"`
	IP         types.String `tfsdk:"ip_address"`
	PrimaryDN  types.Int64  `tfsdk:"primary_dn_tag"`
}

// NewEphonesDataSource returns the ios_ephones data source.
func NewEphonesDataSource() datasource.DataSource {
	return &ephonesDataSource{}
}

func (d *ephonesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ephones"
}

func (d *ephonesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, Description: desc}
	}
	resp.Schema = schema.Schema{
		Description: "Lists the phones of the router's CME and whether each is registered (`show ephone summary`). " +
			"The state is read when Terraform reads the data source and changes as phones come and go: " +
			"use it for reports and checks, not as a value a resource must keep.",
		Attributes: map[string]schema.Attribute{
			"id": str("Always `ephones`."),
			"ephones": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The phones in the router's order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"ephone_tag":     schema.Int64Attribute{Computed: true, Description: "The phone's tag, the number in `ephone 1`."},
					"mac_address":    str("The phone's MAC address as the router prints it, such as `0011.2233.AABB`."),
					"state":          str("The registration state as the router prints it: `REGISTERED`, `UNREGISTERED` or `DECEASED` (its connection was lost)."),
					"registered":     schema.BoolAttribute{Computed: true, Description: "Whether the phone is registered."},
					"ip_address":     str("The phone's last known IP address, which a `DECEASED` phone keeps; null when the router knows none."),
					"primary_dn_tag": schema.Int64Attribute{Computed: true, Description: "The tag of the phone's first ephone-dn; null for none."},
				}},
			},
		},
	}
}

func (d *ephonesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (d *ephonesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var phones []client.EphoneStatus
	err := useRouter(ctx, d.cfg, func(cl *session) error {
		output, err := cl.Show(ctx, "show ephone summary")
		if err != nil {
			return err
		}
		phones, err = client.ParseShowEphoneSummary(output)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading ephones", err.Error())
		return
	}
	m := ephonesModel{ID: types.StringValue("ephones"), Ephones: []ephoneStatusModel{}}
	for _, p := range phones {
		pm := ephoneStatusModel{
			Tag:        types.Int64Value(int64(p.Tag)),
			MAC:        types.StringValue(p.MAC),
			State:      types.StringValue(p.State),
			Registered: types.BoolValue(p.State == "REGISTERED"),
			IP:         stringOrNull(p.IP),
			PrimaryDN:  types.Int64Null(),
		}
		if p.PrimaryDN > 0 {
			pm.PrimaryDN = types.Int64Value(int64(p.PrimaryDN))
		}
		m.Ephones = append(m.Ephones, pm)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
