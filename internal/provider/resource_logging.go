package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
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

var (
	_ resource.ResourceWithConfigure   = (*loggingResource)(nil)
	_ resource.ResourceWithImportState = (*loggingResource)(nil)
)

type loggingResource struct {
	cfg *Config
}

type loggingModel struct {
	ID             types.String                         `tfsdk:"id"`
	Discriminators map[string]loggingDiscriminatorModel `tfsdk:"discriminators"`
	Buffered       *loggingBufferModel                  `tfsdk:"buffered"`
	Persistent     *loggingFilesModel                   `tfsdk:"persistent"`
	Console        *loggingTargetModel                  `tfsdk:"console"`
	Monitor        *loggingTargetModel                  `tfsdk:"monitor"`
}

type loggingDiscriminatorModel struct {
	Severity    types.String `tfsdk:"severity"`
	Facility    types.String `tfsdk:"facility"`
	Mnemonics   types.String `tfsdk:"mnemonics"`
	MessageBody types.String `tfsdk:"message_body"`
}

type loggingBufferModel struct {
	Size          types.Int64  `tfsdk:"size"`
	Severity      types.String `tfsdk:"severity"`
	Discriminator types.String `tfsdk:"discriminator"`
}

type loggingFilesModel struct {
	URL      types.String `tfsdk:"url"`
	Size     types.Int64  `tfsdk:"size"`
	FileSize types.Int64  `tfsdk:"file_size"`
}

type loggingTargetModel struct {
	Severity      types.String `tfsdk:"severity"`
	Discriminator types.String `tfsdk:"discriminator"`
}

// loggingID is the id of the one ios_logging.
const loggingID = "logging"

var _ resource.ResourceWithValidateConfig = (*loggingResource)(nil)

// NewLoggingResource returns the ios_logging resource.
func NewLoggingResource() resource.Resource {
	return &loggingResource{}
}

func (r *loggingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_logging"
}

func (r *loggingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	rule := func(desc, example string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Description: desc + " `drops` or `includes`, and one word: `" + example + "`.",
			Validators:  []validator.String{stringFunc{desc: "must be drops or includes, and one word", check: validateDiscriminatorRule}},
		}
	}
	bytes := func(desc string) schema.Int64Attribute {
		return schema.Int64Attribute{Required: true, Description: desc, Validators: []validator.Int64{positive{}}}
	}
	severity := func(more string, values []string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional: true,
			Description: "The least serious severity to take: `" + strings.Join(client.LogSeverities, "`, `") + "`" + more + ". " +
				"Omit it for `debugging`, the default, which is everything.",
			Validators: []validator.String{stringFunc{desc: "must be a severity", check: func(s string) error {
				if !slices.Contains(values, s) {
					return fmt.Errorf("%q must be one of %s; omit it for debugging", s, strings.Join(values, ", "))
				}
				return nil
			}}},
		}
	}
	discriminator := func() schema.StringAttribute {
		return schema.StringAttribute{
			Optional:    true,
			Description: "The name of the filter to use, one of `discriminators`. Omit it for none.",
		}
	}
	target := func(desc string) schema.SingleNestedAttribute {
		return schema.SingleNestedAttribute{
			Optional:    true,
			Description: desc,
			Attributes: map[string]schema.Attribute{
				"severity":      severity(", or `off` for no messages", append(slices.Clone(client.LogSeverities), client.LoggingOff)),
				"discriminator": discriminator(),
			},
		}
	}
	resp.Schema = schema.Schema{
		Description: "Manages where the router's messages go (`logging`): its buffer, files, the console and the terminals of SSH sessions. " +
			"There is one per router, so declare this resource once. " +
			"**What it leaves out goes back to the default, also when it is created**; import it first to see the difference in a plan. " +
			"Syslog servers (`logging host`, `logging trap`) and other `logging` settings are left as they are. " +
			"Destroying it returns all the settings below to the default, which turns the buffer off.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "Always `" + loggingID + "`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"discriminators": schema.MapNestedAttribute{
				Optional:    true,
				Description: "Filters for messages (`logging discriminator`), by name: up to 8 letters and digits. Omit it for none.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"severity":     rule("The severities, from 0, the most serious, to 7.", "drops 3"),
					"facility":     rule("The facility: the `SYS` of `%SYS-5-CONFIG_I`.", "drops FAN"),
					"mnemonics":    rule("The mnemonic: the `CONFIG_I` of `%SYS-5-CONFIG_I`.", "includes CONFIG_I"),
					"message_body": rule("The text of the message.", "drops Ethernet"),
				}},
			},
			"buffered": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "The buffer in memory that `show logging` prints. Omit it for none. A change can empty it.",
				Attributes: map[string]schema.Attribute{
					"size":          bytes("The size in bytes."),
					"severity":      severity("", client.LogSeverities),
					"discriminator": discriminator(),
				},
			},
			"persistent": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Files that keep the messages of the buffer across reboots (`logging persistent`). Omit it for none.",
				Attributes: map[string]schema.Attribute{
					"url": schema.StringAttribute{
						Required:    true,
						Description: "The folder, such as `flash:/logs`.",
						Validators:  []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
					},
					"size":      bytes("The size of all the files together, in bytes."),
					"file_size": bytes("The size of one file, in bytes."),
				},
			},
			"console": target("What the console shows. Omit it for everything."),
			"monitor": target("What SSH sessions show after `terminal monitor`. Omit it for everything."),
		},
	}
}

func (r *loggingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.cfg = providerConfig(req.ProviderData, &resp.Diagnostics)
}

func (r *loggingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *loggingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

func (r *loggingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.Append(r.write(ctx, req.Plan, &resp.State)...)
}

var (
	discriminatorNameRe = regexp.MustCompile(`^[A-Za-z0-9]{1,8}$`)
	discriminatorRuleRe = regexp.MustCompile(`^(drops|includes) [!-~]+$`)
)

func validateDiscriminatorRule(s string) error {
	if !discriminatorRuleRe.MatchString(s) || strings.Contains(s, "?") {
		return fmt.Errorf("%q must be \"drops\" or \"includes\" and one word", s)
	}
	return nil
}

// client returns what m asks for.
func (m loggingModel) client() (client.Logging, error) {
	l := client.Logging{Discriminators: map[string]client.LogDiscriminator{}}
	if m.Discriminators != nil && len(m.Discriminators) == 0 {
		return l, errors.New("discriminators is empty; omit it instead")
	}
	for name, d := range m.Discriminators {
		if !discriminatorNameRe.MatchString(name) {
			return l, fmt.Errorf("%q must be up to 8 letters and digits to name a discriminator", name)
		}
		c := client.LogDiscriminator{Severity: d.Severity.ValueString(), Facility: d.Facility.ValueString(),
			Mnemonics: d.Mnemonics.ValueString(), MessageBody: d.MessageBody.ValueString()}
		if c == (client.LogDiscriminator{}) {
			return l, fmt.Errorf("discriminator %s has nothing to filter by", name)
		}
		l.Discriminators[name] = c
	}
	if b := m.Buffered; b != nil {
		l.Buffered = &client.LogBuffer{Size: int(b.Size.ValueInt64()),
			LogTarget: client.LogTarget{Severity: b.Severity.ValueString(), Discriminator: b.Discriminator.ValueString()}}
	}
	if p := m.Persistent; p != nil {
		l.Persistent = &client.LogFiles{URL: p.URL.ValueString(), Size: int(p.Size.ValueInt64()), FileSize: int(p.FileSize.ValueInt64())}
	}
	for _, t := range []struct {
		name string
		from *loggingTargetModel
		to   *client.LogTarget
	}{{"console", m.Console, &l.Console}, {"monitor", m.Monitor, &l.Monitor}} {
		if t.from == nil {
			continue
		}
		*t.to = client.LogTarget{Severity: t.from.Severity.ValueString(), Discriminator: t.from.Discriminator.ValueString()}
		if *t.to == (client.LogTarget{}) {
			return l, fmt.Errorf("%s is empty; omit it instead", t.name)
		}
	}
	return l, l.Check()
}

// loggingState is the other way around.
func loggingState(l client.Logging) loggingModel {
	m := loggingModel{ID: types.StringValue(loggingID)}
	for name, d := range l.Discriminators {
		if m.Discriminators == nil {
			m.Discriminators = map[string]loggingDiscriminatorModel{}
		}
		m.Discriminators[name] = loggingDiscriminatorModel{Severity: stringOrNull(d.Severity), Facility: stringOrNull(d.Facility),
			Mnemonics: stringOrNull(d.Mnemonics), MessageBody: stringOrNull(d.MessageBody)}
	}
	if b := l.Buffered; b != nil {
		m.Buffered = &loggingBufferModel{Size: types.Int64Value(int64(b.Size)), Severity: stringOrNull(b.Severity), Discriminator: stringOrNull(b.Discriminator)}
	}
	if p := l.Persistent; p != nil {
		m.Persistent = &loggingFilesModel{URL: types.StringValue(p.URL), Size: types.Int64Value(int64(p.Size)), FileSize: types.Int64Value(int64(p.FileSize))}
	}
	target := func(t client.LogTarget) *loggingTargetModel {
		if t == (client.LogTarget{}) {
			return nil
		}
		return &loggingTargetModel{Severity: stringOrNull(t.Severity), Discriminator: stringOrNull(t.Discriminator)}
	}
	m.Console, m.Monitor = target(l.Console), target(l.Monitor)
	return m
}

// ValidateConfig checks what takes more than one attribute to see.
func (r *loggingResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if !req.Config.Raw.IsFullyKnown() {
		return // Checked again by write.
	}
	var m loggingModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := m.client(); err != nil {
		resp.Diagnostics.AddError("Invalid logging settings", err.Error())
	}
}

func (r *loggingResource) set(ctx context.Context, desired client.Logging) error {
	return useRouter(ctx, r.cfg, func(cl *session) error {
		return cl.converge(ctx, "logging", func(cfg client.Lines) (string, error) {
			current, err := client.RunningLogging(cfg)
			if err != nil {
				return "", err
			}
			return client.BuildLoggingConfig(current, desired), nil
		})
	})
}

// write is Create and Update.
func (r *loggingResource) write(ctx context.Context, plan tfsdkGetter, state tfsdkSetter) (diags diag.Diagnostics) {
	var m loggingModel
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return diags
	}
	desired, err := m.client()
	if err == nil {
		err = r.set(ctx, desired)
	}
	if err != nil {
		diags.AddError("Error writing the logging settings", err.Error())
		return diags
	}
	m.ID = types.StringValue(loggingID)
	diags.Append(state.Set(ctx, &m)...)
	return diags
}

// Read never removes the resource: the defaults are settings too.
func (r *loggingResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	var l client.Logging
	err := useRouter(ctx, r.cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		l, err = client.RunningLogging(cfg)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Error reading the logging settings", err.Error())
		return
	}
	m := loggingState(l)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *loggingResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if err := r.set(ctx, client.Logging{}); err != nil {
		resp.Diagnostics.AddError("Error clearing the logging settings", err.Error())
	}
}
