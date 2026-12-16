package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// providerConfig extracts the provider configuration handed to a
// resource or data source Configure call. It returns nil, without error,
// while the provider itself is not yet configured (data == nil), which
// the framework does during validation.
func providerConfig(data any, diags *diag.Diagnostics) *Config {
	if data == nil {
		return nil
	}
	cfg, ok := data.(*Config)
	if !ok {
		diags.AddError("Unexpected provider data",
			fmt.Sprintf("expected *provider.Config, got %T; this is a bug in the provider", data))
		return nil
	}
	return cfg
}

// stringFunc adapts a plain func(string) error check into a framework
// string validator, so validation logic stays testable as ordinary
// functions.
type stringFunc struct {
	desc  string
	check func(string) error
}

var _ validator.String = stringFunc{}

func (v stringFunc) Description(context.Context) string         { return v.desc }
func (v stringFunc) MarkdownDescription(context.Context) string { return v.desc }

func (v stringFunc) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if err := v.check(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s %s", req.Path, err))
	}
}

// positive is an int64 validator for tags, which count from 1.
type positive struct{}

var _ validator.Int64 = positive{}

func (positive) Description(context.Context) string         { return "must be 1 or more" }
func (positive) MarkdownDescription(context.Context) string { return "must be 1 or more" }

func (positive) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if n := req.ConfigValue.ValueInt64(); n < 1 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s must be 1 or more (got %d)", req.Path, n))
	}
}

// notNegative rejects a number below 0.
type notNegative struct{}

var _ validator.Int64 = notNegative{}

func (notNegative) Description(context.Context) string         { return "must be 0 or more" }
func (notNegative) MarkdownDescription(context.Context) string { return "must be 0 or more" }

func (notNegative) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	// A null or unknown value reads as 0.
	if n := req.ConfigValue.ValueInt64(); n < 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", fmt.Sprintf("%s must be 0 or more (got %d)", req.Path, n))
	}
}

// stringOrNull is null for "", which parsers use for a value the router
// did not print.
func stringOrNull(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

// boolOrNil is nil for a setting the configuration leaves to the router.
func boolOrNil(b types.Bool) *bool {
	if b.IsNull() || b.IsUnknown() {
		return nil
	}
	return b.ValueBoolPointer()
}

// setOfStrings converts a slice to a types.Set whose elements are of
// elemType (types.StringType or a string-based custom type). A nil slice
// becomes an empty (not null) set.
func setOfStrings(ctx context.Context, elemType attr.Type, vals []string, diags *diag.Diagnostics) types.Set {
	if vals == nil {
		vals = []string{}
	}
	s, d := types.SetValueFrom(ctx, elemType, vals)
	diags.Append(d...)
	return s
}

// setKnown reports whether s and every element of it are known. A set
// can be known while an element is not, as in "[ios_foo.x.id]"
// before that resource exists; ElementsAs fails on such a set.
func setKnown(s types.Set) bool {
	if s.IsUnknown() {
		return false
	}
	for _, e := range s.Elements() {
		if e.IsUnknown() {
			return false
		}
	}
	return true
}

// stringsFromSet converts a types.Set of strings to a slice. Null sets
// and sets not fully known (see setKnown) yield an empty slice.
func stringsFromSet(ctx context.Context, s types.Set, diags *diag.Diagnostics) []string {
	out := []string{}
	if s.IsNull() || !setKnown(s) {
		return out
	}
	diags.Append(s.ElementsAs(ctx, &out, false)...)
	return out
}

// tfsdkGetter is satisfied by tfsdk.Plan, tfsdk.State and tfsdk.Config,
// so Create and Update can share one write path.
type tfsdkGetter interface {
	Get(ctx context.Context, target any) diag.Diagnostics
}

// tfsdkSetter is satisfied by *tfsdk.State.
type tfsdkSetter interface {
	Set(ctx context.Context, val any) diag.Diagnostics
}

// tfsdkPlan and tfsdkState are for resources that handle attributes by
// name.
type tfsdkPlan interface {
	GetAttribute(ctx context.Context, p path.Path, target any) diag.Diagnostics
}

type tfsdkState interface {
	SetAttribute(ctx context.Context, p path.Path, val any) diag.Diagnostics
}
