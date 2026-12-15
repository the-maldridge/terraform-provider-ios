package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/the-maldridge/bowden/transcript"
)

func TestScrub(t *testing.T) {
	dir := t.TempDir()
	pairs := []pair{
		{[]byte("0822455D0A16"), []byte("000000000000")},
		{[]byte("FTX1234ABCD"), []byte("FTX0000A000")},
	}

	cfg := filepath.Join(dir, "running_config.cfg")
	if err := os.WriteFile(cfg, []byte("username bob privilege 15 password 7 0822455D0A16\nlicense udi pid CISCO2811 sn FTX1234ABCD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scrubFile(cfg, pairs); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(cfg)
	if want := "username bob privilege 15 password 7 000000000000\nlicense udi pid CISCO2811 sn FTX0000A000\n"; string(b) != want {
		t.Errorf("scrubbed file = %q, want %q", b, want)
	}

	// The secret arrives one character per read, as on a console, and
	// the command that asked for it must stay as written.
	tpath := filepath.Join(dir, "session.transcript")
	f, _ := os.Create(tpath)
	enc, err := transcript.NewEncoder(f, []transcript.Field{{Key: "device", Value: "sn FTX1234ABCD"}})
	if err != nil {
		t.Fatal(err)
	}
	events := []transcript.Event{{Kind: transcript.Write, Data: []byte("show running-config\r")}}
	for _, c := range "password 7 0822455D0A16\r\ncme00#" {
		events = append(events, transcript.Event{Kind: transcript.Read, Data: []byte(string(c))})
	}
	events = append(events, transcript.Event{Kind: transcript.Write, Data: []byte("show 0822455D0A16\r")})
	for _, e := range events {
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	if err := scrubTranscript(tpath, pairs); err != nil {
		t.Fatal(err)
	}
	f, _ = os.Open(tpath)
	tr, err := transcript.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := tr.Get("device"); v != "sn FTX0000A000" {
		t.Errorf("header device = %q", v)
	}
	var reads, writes strings.Builder
	for _, e := range tr.Events {
		switch e.Kind {
		case transcript.Read:
			reads.Write(e.Data)
		case transcript.Write:
			writes.Write(e.Data)
		}
	}
	if want := "password 7 000000000000\r\ncme00#"; reads.String() != want {
		t.Errorf("reads = %q, want %q", reads.String(), want)
	}
	if want := "show running-config\rshow 0822455D0A16\r"; writes.String() != want {
		t.Errorf("writes = %q, want %q (writes are never changed)", writes.String(), want)
	}
}

func TestReadPairs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pairs")
	if err := os.WriteFile(path, []byte("# secrets\n\nabc => xyz\na=b => c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readPairs(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || string(got[1].old) != "a=b" || string(got[1].new) != "c" {
		t.Errorf("readPairs = %q", got)
	}
	if err := os.WriteFile(path, []byte("no arrow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readPairs(path); err == nil {
		t.Error("readPairs took a line without \" => \"")
	}
}
