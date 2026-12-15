// Command scrub replaces secrets in a collector capture before it is
// committed as a fixture:
//
//	go run ./cmd/scrub -pairs FILE DIR
//
// FILE holds one replacement per line, "OLD => NEW"; blank lines and
// lines starting with "#" are skipped. The secrets are read from a file
// rather than the command line so they stay out of shell history.
//
// Every file under DIR is rewritten in place. Plain files get each OLD
// replaced with NEW. A bowden transcript (*.transcript) is decoded and
// re-encoded: the replacements apply to header values and to what the
// router sent (read events), even where a secret is split across reads,
// as it is on the console, where every character arrives on its own.
// What was written to the router is left alone, so the recording still
// replays; a secret the session typed (a password) is already a secret
// event and holds no text.
//
// Replace with text of the same shape where a parser will read it: a
// type 7 string with hex digits, a hash with a hash.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/the-maldridge/bowden/transcript"
)

func main() {
	pairsFile := flag.String("pairs", "", "file of `OLD => NEW` lines")
	flag.Parse()
	if *pairsFile == "" || flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: scrub -pairs FILE DIR")
		os.Exit(2)
	}
	pairs, err := readPairs(*pairsFile)
	check(err)
	check(filepath.WalkDir(flag.Arg(0), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(path, ".transcript") {
			return scrubTranscript(path, pairs)
		}
		return scrubFile(path, pairs)
	}))
}

type pair struct{ old, new []byte }

func readPairs(path string) ([]pair, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []pair
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		o, nw, ok := strings.Cut(line, " => ")
		if !ok || o == "" {
			return nil, fmt.Errorf("%s:%d: want \"OLD => NEW\"", path, n)
		}
		out = append(out, pair{[]byte(o), []byte(nw)})
	}
	return out, sc.Err()
}

// replace applies every pair to b, left to right, earlier pairs first
// at each position.
func replace(b []byte, pairs []pair) []byte {
	out, _ := replaceOwned(b, nil, pairs)
	return out
}

// replaceOwned is replace for a stream whose bytes belong to events:
// owner[i] names the event byte i came from (nil: one event). It
// returns the new bytes of each event; an event whose bytes all went
// to a replacement started elsewhere ends up empty.
func replaceOwned(stream []byte, owner []int, pairs []pair) ([]byte, [][]byte) {
	n := 1
	if owner != nil && len(owner) > 0 {
		n = owner[len(owner)-1] + 1
	}
	data := make([][]byte, n)
	who := func(i int) int {
		if owner == nil {
			return 0
		}
		return owner[i]
	}
	for i := 0; i < len(stream); {
		matched := false
		for _, p := range pairs {
			if bytes.HasPrefix(stream[i:], p.old) {
				data[who(i)] = append(data[who(i)], p.new...)
				i += len(p.old)
				matched = true
				break
			}
		}
		if !matched {
			data[who(i)] = append(data[who(i)], stream[i])
			i++
		}
	}
	return bytes.Join(data, nil), data
}

func scrubFile(path string, pairs []pair) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, replace(b, pairs), 0o644)
}

func scrubTranscript(path string, pairs []pair) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	tr, err := transcript.Decode(in)
	in.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for i := range tr.Header {
		tr.Header[i].Value = string(replace([]byte(tr.Header[i].Value), pairs))
	}
	// Runs of consecutive read events are one stream; between them a
	// write or note may change what the router says, so a secret is
	// never matched across one.
	var out, run []transcript.Event
	flush := func() {
		if len(run) == 0 {
			return
		}
		var stream []byte
		var owner []int
		for k, e := range run {
			stream = append(stream, e.Data...)
			for range e.Data {
				owner = append(owner, k)
			}
		}
		_, data := replaceOwned(stream, owner, pairs)
		for k, e := range run {
			if k >= len(data) || len(data[k]) == 0 {
				continue // swallowed by a replacement
			}
			e.Data = data[k]
			out = append(out, e)
		}
		run = nil
	}
	for _, e := range tr.Events {
		if e.Kind == transcript.Read {
			run = append(run, e)
			continue
		}
		flush()
		out = append(out, e)
	}
	flush()

	var buf bytes.Buffer
	enc, err := transcript.NewEncoder(&buf, tr.Header)
	if err != nil {
		return err
	}
	for _, e := range out {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
