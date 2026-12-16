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
	lines := []string{gwAccountingLine}
	switch {
	case current != nil && *current == desired:
		return ""
	case desired.Primary != "":
		lines = append(lines, "primary ifs "+desired.Primary)
	case current != nil:
		lines = append(lines, "no primary")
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
