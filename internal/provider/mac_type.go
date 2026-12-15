package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// macType is a string holding a MAC address. Its values compare by
// address (semantic equality), so "00:11:22:33:aa:bb" in configuration
// and "0011.2233.AABB" read back from the router are the same: the
// framework then keeps the configured spelling in state.
type macType struct {
	basetypes.StringType
}

var _ basetypes.StringTypable = macType{}

func (t macType) Equal(o attr.Type) bool {
	_, ok := o.(macType)
	return ok
}

func (t macType) String() string { return "macType" }

func (t macType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return macValue{StringValue: in}, nil
}

func (t macType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	v, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	sv, ok := v.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", v)
	}
	return macValue{StringValue: sv}, nil
}

func (t macType) ValueType(context.Context) attr.Value { return macValue{} }

// macValue is a value of macType.
type macValue struct {
	basetypes.StringValue
}

var _ basetypes.StringValuableWithSemanticEquals = macValue{}

func (v macValue) Type(context.Context) attr.Type { return macType{} }

func (v macValue) Equal(o attr.Value) bool {
	other, ok := o.(macValue)
	return ok && v.StringValue.Equal(other.StringValue)
}

// StringSemanticEquals compares addresses. Values that are not MAC
// addresses fall back to exact comparison.
func (v macValue) StringSemanticEquals(_ context.Context, newValuable basetypes.StringValuable) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	nv, ok := newValuable.(macValue)
	if !ok {
		diags.AddError("Semantic equality check error",
			fmt.Sprintf("expected macValue, got %T; this is a bug in the provider", newValuable))
		return false, diags
	}
	a, errA := client.NormalizeMAC(v.ValueString())
	b, errB := client.NormalizeMAC(nv.ValueString())
	if errA != nil || errB != nil {
		return v.ValueString() == nv.ValueString(), diags
	}
	return a == b, diags
}

func validateMAC(s string) error {
	_, err := client.NormalizeMAC(s)
	return err
}
