package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/the-maldridge/terraform-provider-ios/internal/client"
)

// What ios_dial_peer_pots and ios_dial_peer_voip share.

// dialPeerAttributes are the attributes both kinds have.
func dialPeerAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:      true,
			Description:   "The tag, as a string.",
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
		"tag": schema.Int64Attribute{
			Required: true,
			Description: "The tag, the number in `dial-peer voice 1`. POTS and VoIP dial peers share one range of tags, " +
				"and the router gives its ephone-dns tags from 20001. Changing it replaces the dial peer.",
			PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			Validators:    []validator.Int64{positive{}},
		},
		"description": schema.StringAttribute{
			Optional:    true,
			Description: "A description. Omit it for none.",
			Validators:  []validator.String{stringFunc{desc: "must be plain text", check: validateText}},
		},
		"destination_pattern": schema.StringAttribute{
			Optional: true,
			Description: "The numbers this dial peer takes: digits, with `.` for any digit, `[2-5]` for a choice, and `T` at the end for any more digits. " +
				"Omit it for a dial peer that only takes incoming calls.",
			Validators: []validator.String{stringFunc{desc: "must be a destination pattern", check: validatePattern}},
		},
		"incoming_called_number": schema.StringAttribute{
			Optional: true,
			Description: "The called numbers whose incoming calls this dial peer takes (`incoming called-number`), written like `destination_pattern`. " +
				"Omit it for none.",
			Validators: []validator.String{stringFunc{desc: "must be a destination pattern", check: validatePattern}},
		},
		"answer_address": schema.StringAttribute{
			Optional: true,
			Description: "The calling numbers whose incoming calls this dial peer takes (`answer-address`), written like `destination_pattern`. " +
				"Omit it for none.",
			Validators: []validator.String{stringFunc{desc: "must be a destination pattern", check: validatePattern}},
		},
		"corlist_incoming": schema.StringAttribute{
			Optional: true,
			Description: "The `dial-peer cor list` that says what a call coming in here may reach. The router must have the list; this provider cannot make one. " +
				"Omit it for none.",
			Validators: []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
		},
		"corlist_outgoing": schema.StringAttribute{
			Optional: true,
			Description: "The `dial-peer cor list` that says what a call must be allowed to reach to go out here. The router must have the list. " +
				"Omit it for none.",
			Validators: []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
		},
		"incoming_service": schema.StringAttribute{
			Optional: true,
			Description: "The application that handles calls coming in to this dial peer (`service NAME`). The router takes any name, so check the spelling. " +
				"Omit it for none.",
			Validators: []validator.String{stringFunc{desc: "must be one word", check: validateWord}},
		},
		"shutdown": schema.BoolAttribute{
			Optional:    true,
			Computed:    true,
			Default:     booldefault.StaticBool(false),
			Description: "Whether the dial peer is taken out of use. Defaults to false.",
		},
		"translation_profile_incoming": schema.StringAttribute{
			Optional:    true,
			Description: "The name of an `ios_voice_translation_profile` for calls that come in here. Omit it for none.",
			Validators:  []validator.String{stringFunc{desc: "must be a profile name", check: validateProfileName}},
		},
		"translation_profile_outgoing": schema.StringAttribute{
			Optional:    true,
			Description: "The name of an `ios_voice_translation_profile` for calls that go out here. Omit it for none.",
			Validators:  []validator.String{stringFunc{desc: "must be a profile name", check: validateProfileName}},
		},
		"huntstop": schema.BoolAttribute{
			Optional:    true,
			Computed:    true,
			Default:     booldefault.StaticBool(false),
			Description: "Whether the router stops looking for another dial peer when a call cannot go out here. Defaults to false, as on the router.",
		},
	}
}

// patternRe is what a destination-pattern may hold, as Cisco documents
// it, without "?": IOS takes that for a request for help.
var patternRe = regexp.MustCompile(`^\+?[0-9A-D*#.,^$%+()\[\]-]*T?$`)

func validatePattern(s string) error {
	if s == "" || !patternRe.MatchString(s) {
		return fmt.Errorf("%q must hold only digits, A-D and * # . , ^ $ %% + ( ) [ ] -, with an optional T at the end", s)
	}
	return nil
}

// validateWord checks a value that is one word of a config line.
func validateWord(s string) error {
	if err := validateText(s); err != nil {
		return err
	}
	if regexp.MustCompile(`\s`).MatchString(s) {
		return fmt.Errorf("%q must be one word", s)
	}
	return nil
}

// writeDialPeer creates or changes a dial peer.
func writeDialPeer(ctx context.Context, cfg *Config, desired client.DialPeer) error {
	return useRouter(ctx, cfg, func(cl *session) error {
		return cl.converge(ctx, fmt.Sprintf("dial-peer %d", desired.Tag), func(cfg client.Lines) (string, error) {
			current, err := client.RunningDialPeer(cfg, desired.Tag)
			if err != nil {
				return "", err
			}
			return client.BuildDialPeerConfig(current, desired)
		})
	})
}

// readDialPeer returns the dial peer whose tag id holds, nil when there
// is none of that kind.
func readDialPeer(ctx context.Context, cfg *Config, id types.String, kind string) (*client.DialPeer, error) {
	tag, err := tagFromID(id)
	if err != nil {
		return nil, err
	}
	var p *client.DialPeer
	err = useRouter(ctx, cfg, func(cl *session) error {
		cfg, err := cl.runningConfig(ctx)
		if err != nil {
			return err
		}
		p, err = client.RunningDialPeer(cfg, tag)
		return err
	})
	if err != nil || p == nil || p.Kind != kind {
		return nil, err
	}
	return p, nil
}

func deleteDialPeer(ctx context.Context, cfg *Config, id types.String, kind string) error {
	tag, err := tagFromID(id)
	if err != nil {
		return err
	}
	return useRouter(ctx, cfg, func(cl *session) error {
		return cl.converge(ctx, fmt.Sprintf("dial-peer %d", tag), func(cfg client.Lines) (string, error) {
			return client.BuildDialPeerDelete(cfg, tag, kind)
		})
	})
}

func dialPeerID(tag int) types.String { return types.StringValue(strconv.Itoa(tag)) }
