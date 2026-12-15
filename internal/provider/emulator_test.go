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
// Blocks are printed as IOS prints them, with two spaces before the tag.
func emulateBlocks(f *fakeRouter, keyword string) {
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
			case w[0] == keyword:
				in = w[1]
				if start, _ := block(in); start < 0 {
					lines = slices.Insert(lines, slices.Index(lines, "end"), keyword+"  "+strings.Join(w[1:], " "))
				}
			case w[0] == "no" && w[1] == keyword:
				start, end := block(w[2])
				lines = slices.Delete(lines, start, end)
			default:
				start, end := block(in)
				name := w[0]
				if name == "no" {
					name = w[1]
				}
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
				at := end
				for i := start + 1; i < end; i++ {
					if strings.Fields(lines[i])[0] == name {
						lines, at = slices.Delete(lines, i, i+1), i
						break
					}
				}
				if w[0] != "no" {
					lines = slices.Insert(lines, at, " "+line)
				}
			}
		}
		f.shows["show running-config"] = strings.Join(lines, "\n")
	}
}
