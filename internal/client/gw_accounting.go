package client

import (
	"fmt"
	"strings"
)

// GWAccountingFile is "gw-accounting file": call records written to a
// file.
type GWAccountingFile struct {
	// Primary is the URL of "primary ifs", "flash:cdr/rec"; "" for none.
	Primary string
	// CDRFormat is "cdr-format" and FlushTimer the minutes of "maximum
	// cdrflush-timer"; "" for the router's own.
	CDRFormat, FlushTimer string
}

const (
	gwAccountingLine = "gw-accounting file"
	voiceRTPLine     = "voice rtp send-recv"
)

// RunningGWAccountingFile returns the settings, or nil when the router
// does not write call records to a file. A primary location of another
// kind, such as FTP, is an error.
func RunningGWAccountingFile(cfg Lines) (*GWAccountingFile, error) {
	block, err := cfg.One(gwAccountingLine)
	if err != nil || block == nil {
		return nil, err
	}
	g := &GWAccountingFile{}
	for _, s := range []struct {
		keyword string
		value   *string
	}{{"cdr-format", &g.CDRFormat}, {"maximum cdrflush-timer", &g.FlushTimer}} {
		l, err := block.Children.One(s.keyword)
		if err != nil {
			return nil, err
		}
		if l != nil {
			f, n := l.Fields(), len(strings.Fields(s.keyword))
			if len(f) != n+1 {
				return nil, halfRead(l.Text)
			}
			*s.value = f[n]
		}
	}
	l, err := block.Children.One("primary")
	if err != nil || l == nil {
		return g, err
	}
	f := l.Fields()
	if len(f) < 3 {
		return nil, halfRead(l.Text)
	}
	// Not quoted: an FTP location holds a password.
	if f[1] != "ifs" || len(f) != 3 {
		return nil, fmt.Errorf("ios: gw-accounting file has a primary location other than a plain \"ifs\", which this provider does not support")
	}
	g.Primary = f[2]
	return g, nil
}

// BuildGWAccountingFileConfig returns the configuration that takes the
// settings from current (nil: off) to desired; "" when there is nothing
// to change.
func BuildGWAccountingFileConfig(current *GWAccountingFile, desired GWAccountingFile) string {
	if current != nil && *current == desired {
		return ""
	}
	lines := []string{gwAccountingLine}
	have := GWAccountingFile{}
	if current != nil {
		have = *current
	}
	for _, l := range []struct{ keyword, from, to string }{
		{"primary ifs", have.Primary, desired.Primary},
		{"maximum cdrflush-timer", have.FlushTimer, desired.FlushTimer},
		{"cdr-format", have.CDRFormat, desired.CDRFormat},
	} {
		switch {
		case l.from == l.to:
		case l.to != "":
			lines = append(lines, l.keyword+" "+l.to)
		case l.keyword == "primary ifs":
			lines = append(lines, "no primary")
		default:
			lines = append(lines, "no "+l.keyword)
		}
	}
	return strings.Join(lines, "\n")
}

// BuildGWAccountingFileDelete returns the configuration that stops the
// records; "" when they are off.
func BuildGWAccountingFileDelete(current *GWAccountingFile) string {
	if current == nil {
		return ""
	}
	return "no " + gwAccountingLine
}

// RunningVoiceRTPSendRecv reports whether "voice rtp send-recv" is on.
func RunningVoiceRTPSendRecv(cfg Lines) (bool, error) {
	l, err := cfg.One(voiceRTPLine)
	return l != nil, err
}

// BuildVoiceRTPConfig returns the configuration that takes the setting
// from current to desired; "" when there is nothing to change.
func BuildVoiceRTPConfig(current, desired bool) string {
	switch {
	case current == desired:
		return ""
	case desired:
		return voiceRTPLine
	}
	return "no " + voiceRTPLine
}
