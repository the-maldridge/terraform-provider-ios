package client

import (
	"fmt"
	"slices"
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

// runningTFTPServerFiles returns all files the router serves, in order.
func runningTFTPServerFiles(cfg Lines) ([]TFTPServerFile, error) {
	found, err := cfg.Find("tftp-server")
	if err != nil {
		return nil, err
	}
	var out []TFTPServerFile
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
		out = append(out, f)
	}
	return out, nil
}

// findTFTPServerFile returns where the line for a file and alias is, -1 for nowhere.
func findTFTPServerFile(files []TFTPServerFile, file, alias string) int {
	return slices.IndexFunc(files, func(f TFTPServerFile) bool { return f.File == file && f.Alias == alias })
}

// RunningTFTPServerFile returns the line for a file and alias, or nil
// when there is none.
func RunningTFTPServerFile(cfg Lines, file, alias string) (*TFTPServerFile, error) {
	files, err := runningTFTPServerFiles(cfg)
	if err != nil {
		return nil, err
	}
	if i := findTFTPServerFile(files, file, alias); i >= 0 {
		return &files[i], nil
	}
	return nil, nil
}

// BuildTFTPServerFileConfig returns the configuration that makes the
// router serve desired; "" when there is nothing to change.
//
// To IOS a line without an alias is the same as the first line for that
// file, whatever its alias: adding either replaces the other, without a
// word. That would remove a line something else may manage, so it is an
// error here. Lines with different aliases get along.
func BuildTFTPServerFileConfig(cfg Lines, desired TFTPServerFile) (string, error) {
	files, err := runningTFTPServerFiles(cfg)
	if err != nil {
		return "", err
	}
	if i := findTFTPServerFile(files, desired.File, desired.Alias); i >= 0 {
		if files[i] == desired {
			return "", nil
		}
		return replaceTFTPServerFile(files, i, &desired)
	}
	for _, f := range files {
		if f.File == desired.File && (f.Alias == "") != (desired.Alias == "") {
			return "", fmt.Errorf("ios: the router has %q, which %q would replace: a file is served either without an alias or with one or more; to serve it under its own name as well, give it that name as an alias", f.line(), desired.line())
		}
	}
	return desired.line(), nil
}

// BuildTFTPServerFileDelete returns the configuration that stops serving
// a file under alias; "" when it is not served.
func BuildTFTPServerFileDelete(cfg Lines, file, alias string) (string, error) {
	files, err := runningTFTPServerFiles(cfg)
	if err != nil {
		return "", err
	}
	i := findTFTPServerFile(files, file, alias)
	if i < 0 {
		return "", nil
	}
	return replaceTFTPServerFile(files, i, nil)
}

// replaceTFTPServerFile returns the configuration that takes files[i]
// away and, unless it is nil, adds with.
//
// "no tftp-server FILE" removes the first line for the file, whatever
// alias it names. So the lines before files[i] go first, in order, and
// come back afterwards.
func replaceTFTPServerFile(files []TFTPServerFile, i int, with *TFTPServerFile) (string, error) {
	var remove, add []string
	plain, aliased := false, false // among the lines that stay
	for j, f := range files {
		if f.File != files[i].File {
			continue
		}
		if j <= i {
			remove = append(remove, "no "+f.line())
		}
		if j < i {
			add = append(add, f.line())
		}
		if j != i || with != nil {
			plain, aliased = plain || f.Alias == "", aliased || f.Alias != ""
		}
	}
	if with != nil {
		add = append(add, with.line())
	}
	if len(add) > 0 && plain && aliased {
		// Adding them back would replace one with another.
		return "", fmt.Errorf("ios: the router serves %s both with and without an alias, and cannot change one without the other; remove the line without the alias by hand", files[i].File)
	}
	return strings.Join(append(remove, add...), "\n"), nil
}
