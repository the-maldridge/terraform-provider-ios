package client

import (
	"reflect"
	"testing"
)

func TestRunningLogging(t *testing.T) {
	fan := LogTarget{Discriminator: "FAN"}
	cme00 := Logging{
		Discriminators: map[string]LogDiscriminator{"FAN": {Severity: "drops 3", Facility: "drops FAN", Mnemonics: "drops FAN"}},
		Buffered:       &LogBuffer{Size: 10000, LogTarget: fan},
		Persistent:     &LogFiles{URL: "flash:/coldline-logs", Size: 104857600, FileSize: 104857600},
		Console:        fan, Monitor: fan,
	}
	got, err := RunningLogging(cme00Config(t))
	if err != nil || !reflect.DeepEqual(got, cme00) {
		t.Errorf("cme00: %+v, %v", got, err)
	}
	// From nothing, cme00 would be sent what it prints.
	if got, want := BuildLoggingConfig(Logging{}, cme00), "logging discriminator FAN severity drops 3 facility drops FAN mnemonics drops FAN\n"+
		"logging buffered discriminator FAN 10000\nlogging persistent url flash:/coldline-logs size 104857600 filesize 104857600\n"+
		"logging console discriminator FAN\nlogging monitor discriminator FAN"; got != want {
		t.Errorf("would send %q, want %q", got, want)
	}
	none := Logging{Discriminators: map[string]LogDiscriminator{}}
	if got, err := RunningLogging(parse(t, "no logging buffered\nlogging trap debugging\nlogging 192.0.2.1\nlogging host 192.0.2.2\n")); err != nil || !reflect.DeepEqual(got, none) {
		t.Errorf("none: %+v, %v", got, err)
	}
	got, err = RunningLogging(parse(t, "logging discriminator A msg-body includes x\nlogging buffered 8192 warnings\nno logging console\nlogging monitor debugging\n"))
	if want := (Logging{Discriminators: map[string]LogDiscriminator{"A": {MessageBody: "includes x"}},
		Buffered: &LogBuffer{Size: 8192, LogTarget: LogTarget{Severity: "warnings"}}, Console: LogTarget{Severity: LoggingOff}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	if got, err := RunningLogging(parse(t, "logging buffered\n")); err != nil || got.Buffered == nil || got.Buffered.Size != 4096 {
		t.Errorf("no size: %+v, %v", got, err)
	}
	for line, text := range map[string]string{
		"logging": "cannot parse", "logging buff": "cannot parse", "logging discriminator A": "cannot parse", "no logging cons": "cannot parse",
		"logging discriminator A severity drops": "cannot parse", "logging discriminator A severity 3 facility": "cannot parse",
		"logging discriminator A severity drops 3 facility": "cannot parse", "logging discriminator A rate-limit 5 x": "more than",
		"logging discriminator A severity drops 3 rate-limit 5": "more than",
		"logging buffered discriminator":                        "cannot parse", "logging console discriminator": "cannot parse",
		"logging buffered xml 5": "more than", "logging console guaranteed": "more than", "logging monitor 5": "more than",
		"logging persistent": "cannot parse", "logging persistent url": "cannot parse", "logging persistent url a size": "cannot parse",
		"logging persistent url a size x": "cannot parse", "logging persistent size 5": "cannot parse",
		"logging persistent url a batch 5": "more than", "logging persistent url a immediate": "more than",
	} {
		_, err := RunningLogging(parse(t, line+"\n"))
		wantErr(t, line, err, text)
	}
}

func TestBuildLoggingConfig(t *testing.T) {
	a, b := LogDiscriminator{Severity: "drops 3"}, LogDiscriminator{Facility: "includes SYS", MessageBody: "drops x"}
	full := Logging{
		Discriminators: map[string]LogDiscriminator{"A": a},
		Buffered:       &LogBuffer{Size: 8192, LogTarget: LogTarget{Discriminator: "A"}},
		Persistent:     &LogFiles{"flash:/l", 2, 1},
		Console:        LogTarget{Discriminator: "A"},
	}
	for name, tc := range map[string]struct {
		current, desired Logging
		want             string
	}{
		"unchanged": {full, full, ""},
		"cleared":   {full, Logging{}, "no logging persistent\nno logging buffered\nno logging console\nlogging console\nno logging discriminator A"},
		"renamed": {full, Logging{Discriminators: map[string]LogDiscriminator{"B": b}, Buffered: &LogBuffer{8192, LogTarget{Discriminator: "B"}},
			Persistent: full.Persistent, Console: LogTarget{Discriminator: "B"}},
			"logging discriminator B facility includes SYS msg-body drops x\nlogging buffered discriminator B 8192\nlogging console discriminator B\nno logging discriminator A"},
		"changed filter": {full, Logging{Discriminators: map[string]LogDiscriminator{"A": b}, Buffered: full.Buffered, Persistent: full.Persistent, Console: full.Console},
			"logging discriminator A facility includes SYS msg-body drops x"},
		"severities": {Logging{Monitor: LogTarget{Severity: LoggingOff}}, Logging{Buffered: &LogBuffer{4096, LogTarget{Severity: "errors"}}, Console: LogTarget{Severity: LoggingOff}},
			"logging buffered 4096 errors\nno logging console\nlogging monitor"},
		"no filter": {full, Logging{Discriminators: full.Discriminators, Buffered: &LogBuffer{Size: 8192}, Persistent: full.Persistent, Console: full.Console},
			"no logging buffered\nlogging buffered 8192"},
	} {
		if got := BuildLoggingConfig(tc.current, tc.desired); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if err := full.Check(); err != nil {
		t.Error(err)
	}
	wantErr(t, "missing", Logging{Monitor: LogTarget{Discriminator: "A"}}.Check(), "no discriminator A")
	wantErr(t, "missing", Logging{Buffered: full.Buffered}.Check(), "no discriminator A")
	wantErr(t, "off", Logging{Discriminators: full.Discriminators, Console: LogTarget{"off", "A"}}.Check(), "does not go with")
}
