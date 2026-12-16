package provider

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// emulateBlocks makes f apply config to its running config the way IOS
// does for blocks one level deep whose header is keyword and a tag:
// entering one creates it, a setting replaces the one with the same
// first word, and "no" removes a setting or, at the top, a block. A
// "button" line is merged with the buttons the block has.
// Blocks are printed as IOS prints them: an ephone has two spaces before
// its tag, a "dial-peer voice" and a "voice-port" one.
//
// "session target" and "session protocol" are settings of their own, as
// are the entries of translation rules, profiles and codec classes, and
// "vad" is on unless "no vad" is printed. "no forward-digits" does not
// remove the setting but makes it 0, as cme00 does; "default" removes it.
// A service is removed without its name: "no service out-bound", or "no
// service" for the one for incoming calls.
func emulateBlocks(f *fakeRouter, keyword string) {
	kw := strings.Fields(keyword)
	gap := "  "
	if len(kw) > 1 || keyword == "voice-port" {
		gap = " "
	}
	enters := func(w []string) bool { return len(w) > len(kw) && slices.Equal(w[:len(kw)], kw) }
	// setting names what a line sets, without a "no" or "default".
	setting := func(w []string) string {
		if w[0] == "no" || w[0] == "default" {
			w = w[1:]
		}
		if slices.Contains([]string{"session", "rule", "translate", "translation-profile", "station-id"}, w[0]) {
			return w[0] + " " + w[1]
		}
		if w[0] == "codec" && len(w) > 2 && w[1] == "preference" {
			return strings.Join(w[:3], " ")
		}
		if w[0] == "service" && w[len(w)-1] == "out-bound" {
			return "service out-bound"
		}
		return w[0]
	}
	f.onConfig = func(input string) {
		lines := strings.Split(f.shows["show running-config"], "\n")
		// block returns where the block with tag is; its end is the
		// first line that is not indented.
		block := func(tag string) (start, end int) {
			re := regexp.MustCompile("^" + keyword + " +" + regexp.QuoteMeta(tag) + "( |$)")
			start = slices.IndexFunc(lines, re.MatchString)
			if start < 0 {
				return -1, -1
			}
			for end = start + 1; strings.HasPrefix(lines[end], " "); end++ {
			}
			return start, end
		}
		in := ""
		for _, line := range strings.Split(input, "\n") {
			w := strings.Fields(line)
			switch {
			case enters(w):
				in = w[len(kw)]
				if start, _ := block(in); start < 0 {
					lines = slices.Insert(lines, slices.Index(lines, "end"), keyword+gap+strings.Join(w[len(kw):], " "))
				}
			case w[0] == "no" && enters(w[1:]):
				start, end := block(w[1+len(kw)])
				lines = slices.Delete(lines, start, end)
			case w[0] == "no" && w[1] == "service" && len(w) > 2 && line != "no service out-bound":
				// Refused.
			default:
				start, end := block(in)
				name := setting(w)
				if name == "button" {
					// One line holds them all: rebuild it.
					buttons := map[string]string{}
					for _, l := range lines[start+1 : end] {
						if bf := strings.Fields(l); bf[0] == name {
							for _, b := range bf[1:] {
								n, _, _ := strings.Cut(b, ":")
								buttons[n] = b
							}
						}
					}
					for _, b := range w[slices.Index(w, name)+1:] {
						n, _, _ := strings.Cut(b, ":")
						if w[0] == "no" {
							delete(buttons, n)
						} else {
							buttons[n] = b
						}
					}
					if w[0] != "no" || len(buttons) > 0 {
						w = []string{name}
						line = "button  " + strings.Join(slices.Sorted(maps.Values(buttons)), " ")
					}
				}
				if strings.HasPrefix(name, "codec preference") && w[0] != "no" &&
					slices.ContainsFunc(lines[start+1:end], func(l string) bool { return strings.HasSuffix(l, " "+strings.Join(w[3:], " ")) }) {
					continue // Refused: the class has that codec already.
				}
				at := end
				for i := start + 1; i < end; i++ {
					if setting(strings.Fields(lines[i])) == name {
						lines, at = slices.Delete(lines, i, i+1), i
						break
					}
				}
				if name == "forward-digits" && w[0] == "no" {
					w, line = []string{name}, "forward-digits 0"
				}
				// These are on by default, and only their "no" form is shown.
				onByDefault := slices.Contains([]string{"vad", "non-linear", "comfort-noise", "battery-reversal"}, name)
				if w[0] != "default" && (w[0] != "no") != onByDefault {
					lines = slices.Insert(lines, at, " "+line)
				}
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}
