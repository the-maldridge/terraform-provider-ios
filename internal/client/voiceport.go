package client

import (
	"errors"
	"slices"
	"strings"
)

// VoicePortStatus is one row of "show voice port summary": a port, or
// one channel of a PRI.
type VoicePortStatus struct {
	// Port is the voice port, "1/0/0" or "0/0/0:23".
	Port string
	// Channel is the CH column, "01"; "" for a port without channels,
	// where IOS prints "--".
	Channel string
	// SignalType is "fxs-ls", "isdn-voice", or "efxs" for the virtual
	// port of an ephone-dn.
	SignalType string
	// Admin is "up" or "down"; Oper is "up", "down" or "dorm".
	Admin, Oper string
	// InStatus and OutStatus are such as "on-hook" and "idle".
	InStatus, OutStatus string
}

// voicePortColumns are the header of "show voice port summary".
var voicePortColumns = []string{"PORT", "CH", "SIG-TYPE", "ADMIN", "OPER", "STATUS", "STATUS", "EC"}

// ParseShowVoicePortSummary parses "show voice port summary", keeping
// the router's order. The table is cut at the columns its "====" ruler
// marks, so an empty cell does not shift the ones after it. It ends at
// a blank line; a table of power failover ports follows.
func ParseShowVoicePortSummary(output string) ([]VoicePortStatus, error) {
	lines := strings.Split(strings.ReplaceAll(output, "\r", ""), "\n")
	head := slices.IndexFunc(lines, func(l string) bool { return slices.Equal(strings.Fields(l), voicePortColumns) })
	if head < 0 || head+1 == len(lines) {
		return nil, errors.New("ios: no port table in show voice port summary output")
	}
	ruler := strings.TrimSpace(lines[head+1])
	if strings.Trim(ruler, "= ") != "" || len(strings.Fields(ruler)) != len(voicePortColumns) {
		return nil, halfReadShow("show voice port summary", lines[head+1])
	}
	ports := []VoicePortStatus{}
	for _, line := range lines[head+2:] {
		if strings.TrimSpace(line) == "" {
			break
		}
		c, ok := cutColumns(line, ruler)
		// Every cell but the status ones always has a value.
		if !ok || slices.Contains(c[:5], "") {
			return nil, halfReadShow("show voice port summary", line)
		}
		p := VoicePortStatus{Port: c[0], Channel: c[1], SignalType: c[2], Admin: c[3], Oper: c[4], InStatus: c[5], OutStatus: c[6]}
		if strings.Trim(p.Channel, "-") == "" {
			p.Channel = ""
		}
		ports = append(ports, p)
	}
	return ports, nil
}

// cutColumns cuts line where ruler has its runs of "=", and trims the
// cells. It is false when a value runs over the gap between columns,
// since the cells are then not what the header says.
func cutColumns(line, ruler string) ([]string, bool) {
	var cells []string
	for start := 0; start < len(ruler); {
		end := len(ruler)
		if i := strings.IndexByte(ruler[start:], ' '); i >= 0 {
			end = start + i
		}
		cell := ""
		if start < len(line) {
			cell = line[start:min(end, len(line))]
		}
		if end < len(ruler) && end < len(line) && line[end] != ' ' {
			return nil, false
		}
		cells = append(cells, strings.TrimSpace(cell))
		start = end + 1
	}
	return cells, true
}
