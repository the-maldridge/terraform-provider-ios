package client

import (
	"strconv"
	"strings"
)

// VoiceSourceGroup is a "voice source-group": how calls from the hosts of
// an access list are treated.
type VoiceSourceGroup struct {
	Name, Description string
	// AccessList is the number or name of "access-list", and
	// TranslationIncoming the profile of "translation-profile incoming";
	// "" for none.
	AccessList, TranslationIncoming string
}

const sourceGroup = "voice source-group"

var sourceGroupSettings = []struct {
	keyword string
	value   func(*VoiceSourceGroup) *string
}{
	{"description", func(g *VoiceSourceGroup) *string { return &g.Description }},
	{"access-list", func(g *VoiceSourceGroup) *string { return &g.AccessList }},
	{"translation-profile incoming", func(g *VoiceSourceGroup) *string { return &g.TranslationIncoming }},
}

// RunningVoiceSourceGroup returns the group, or nil.
func RunningVoiceSourceGroup(cfg Lines, name string) (*VoiceSourceGroup, error) {
	block, err := cfg.One(sourceGroup, name)
	if err != nil || block == nil {
		return nil, err
	}
	g := &VoiceSourceGroup{Name: name}
	for _, s := range sourceGroupSettings {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			if *s.value(g) = l.After(len(strings.Fields(s.keyword))); *s.value(g) == "" {
				return nil, halfRead(l.Text)
			}
		}
	}
	return g, nil
}

// BuildVoiceSourceGroupConfig returns the configuration that takes the
// group from current (nil: it is not there) to desired.
func BuildVoiceSourceGroupConfig(current *VoiceSourceGroup, desired VoiceSourceGroup) string {
	create := current == nil
	if create {
		current = &VoiceSourceGroup{}
	}
	var lines []string
	for _, s := range sourceGroupSettings {
		switch from, to := *s.value(current), *s.value(&desired); {
		case from == to:
		case to == "":
			lines = append(lines, "no "+s.keyword)
		default:
			lines = append(lines, s.keyword+" "+to)
		}
	}
	if len(lines) == 0 && !create {
		return ""
	}
	return strings.Join(append([]string{sourceGroup + " " + desired.Name}, lines...), "\n")
}

// BuildVoiceSourceGroupDelete removes the group; "" when there is none.
func BuildVoiceSourceGroupDelete(current *VoiceSourceGroup) string {
	if current == nil {
		return ""
	}
	return "no " + sourceGroup + " " + current.Name
}

const vadTime = "voice vad-time"

// RunningVoiceVADTime returns the milliseconds of "voice vad-time", 0
// without the line.
func RunningVoiceVADTime(cfg Lines) (int, error) {
	l, err := cfg.One(vadTime)
	if err != nil || l == nil {
		return 0, err
	}
	f := l.Fields()
	if len(f) != 3 {
		return 0, halfRead(l.Text)
	}
	n, err := strconv.Atoi(f[2])
	if err != nil || n < 1 {
		return 0, halfRead(l.Text)
	}
	return n, nil
}

// BuildVoiceVADTimeConfig takes the time from current to desired, where 0
// is the router's own.
func BuildVoiceVADTimeConfig(current, desired int) string {
	switch {
	case current == desired:
		return ""
	case desired == 0:
		return "no " + vadTime
	}
	return vadTime + " " + strconv.Itoa(desired)
}
