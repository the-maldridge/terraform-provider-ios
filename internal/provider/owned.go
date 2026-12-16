package provider

import (
	"context"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// A setting that is left out is removed from the router. For one that
// only some hardware has, such as the speed of a line, the plan modifiers
// here make the default the planned value where the router shows the
// setting, and leave it null where it does not. A new resource does not
// know which yet: its value stays unknown, and write decides.

type defaultStringIfPresent struct{ value string }

func (defaultStringIfPresent) Description(context.Context) string {
	return "takes the default when left out, where the router has the setting"
}

func (m defaultStringIfPresent) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m defaultStringIfPresent) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	switch {
	case !req.ConfigValue.IsNull() || req.State.Raw.IsNull():
	case req.StateValue.IsNull():
		resp.PlanValue = types.StringNull()
	default:
		resp.PlanValue = types.StringValue(m.value)
	}
}

type defaultInt64IfPresent struct{ value int64 }

func (defaultInt64IfPresent) Description(context.Context) string {
	return "takes the default when left out, where the router has the setting"
}

func (m defaultInt64IfPresent) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m defaultInt64IfPresent) PlanModifyInt64(_ context.Context, req planmodifier.Int64Request, resp *planmodifier.Int64Response) {
	switch {
	case !req.ConfigValue.IsNull() || req.State.Raw.IsNull():
	case req.StateValue.IsNull():
		resp.PlanValue = types.Int64Null()
	default:
		resp.PlanValue = types.Int64Value(m.value)
	}
}

// removeOnce wraps the build of a converge so that the lines starting
// with one of prefixes are sent one time only: for those, the router may
// show a default of its own again, which is not a failure.
func removeOnce(build func(client.Lines) (string, error), prefixes ...string) func(client.Lines) (string, error) {
	sent := map[string]bool{}
	return func(cfg client.Lines) (string, error) {
		change, err := build(cfg)
		if err != nil || change == "" {
			return change, err
		}
		lines := slices.DeleteFunc(strings.Split(change, "\n"), func(l string) bool {
			if !slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(l, p) }) {
				return false
			}
			again := sent[l]
			sent[l] = true
			return again
		})
		// A line that only enters a context changes nothing.
		if len(lines) == 1 && len(sent) > 0 {
			return "", nil
		}
		return strings.Join(lines, "\n"), nil
	}
}
