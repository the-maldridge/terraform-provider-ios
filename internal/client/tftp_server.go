package client

import (
	"fmt"
	"strings"
)

// TFTPServerFile is a "tftp-server" line: a file the router serves. The
// file and the alias together tell one from another.
type TFTPServerFile struct {
	// File is where the file is: "flash:term11.default.loads".
	File string
	// Alias is the name it is served under; "" for its own.
	Alias string
	// AccessList limits who may fetch it; "" for anyone.
	AccessList string
}

// ID is the file, and the alias when there is one, as in the config:
// "flash:a.xml alias b.xml".
func (f TFTPServerFile) ID() string {
	if f.Alias == "" {
		return f.File
	}
	return f.File + " alias " + f.Alias
}

func (f TFTPServerFile) line() string {
	s := "tftp-server " + f.ID()
	if f.AccessList != "" {
		s += " " + f.AccessList
	}
	return s
}

// ParseTFTPServerFileID reads what ID writes.
func ParseTFTPServerFileID(id string) (TFTPServerFile, error) {
	switch w := strings.Fields(id); {
	case len(w) == 1:
		return TFTPServerFile{File: w[0]}, nil
	case len(w) == 3 && w[1] == "alias":
		return TFTPServerFile{File: w[0], Alias: w[2]}, nil
	}
	return TFTPServerFile{}, fmt.Errorf("ios: id %q is not a file: want one such as %q or %q", id, "flash:a.xml", "flash:a.xml alias b.xml")
}

// RunningTFTPServerFile returns the line for a file and alias, or nil
// when there is none.
func RunningTFTPServerFile(cfg Lines, file, alias string) (*TFTPServerFile, error) {
	found, err := cfg.Find("tftp-server")
	if err != nil {
		return nil, err
	}
	var out *TFTPServerFile
	for _, l := range found {
		w := l.Fields()[1:]
		if len(w) == 0 {
			return nil, halfRead(l.Text)
		}
		f := TFTPServerFile{File: w[0]}
		w = w[1:]
		if len(w) > 0 && w[0] == "alias" {
			if len(w) == 1 {
				return nil, halfRead(l.Text)
			}
			f.Alias = w[1]
			w = w[2:]
		}
		if len(w) > 1 {
			return nil, halfRead(l.Text)
		}
		if len(w) == 1 {
			f.AccessList = w[0]
		}
		if f.File == file && f.Alias == alias {
			if out != nil {
				return nil, fmt.Errorf("ios: running config has two tftp-server lines for %q", f.ID())
			}
			out = &f
		}
	}
	return out, nil
}

// BuildTFTPServerFileConfig returns the configuration that takes a file
// from current to desired, nil being not served; "" when there is nothing
// to change.
func BuildTFTPServerFileConfig(current, desired *TFTPServerFile) string {
	if current != nil && desired != nil && *current == *desired {
		return ""
	}
	var lines []string
	if current != nil {
		lines = append(lines, "no "+current.line())
	}
	if desired != nil {
		lines = append(lines, desired.line())
	}
	return strings.Join(lines, "\n")
}
