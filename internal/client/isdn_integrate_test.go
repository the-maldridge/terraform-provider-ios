package client

import (
	"context"
	"testing"
)

// The question is the text a 3825 on IOS 15.0(1)M4 printed; the session
// around it is SYNTHETIC.
func TestSendConfigIntegrateCalltype(t *testing.T) {
	const ask = "%% This will enable the interface to \"integrated service\" mode \r\n" +
		"%% Command \"isdn incoming-voice voice\" will be removed \r\n" +
		"%% You may want to shutdown the interface first. [confirm]"
	synthetic(t, "", join(
		loginPrivileged(),
		cmd("configure terminal", "Enter configuration commands, one per line.  End with CNTL/Z.\r\n", "rtr1(config)#"),
		cmd("interface Serial0/3/1:23", "", "rtr1(config-if)#"),
		cmd("isdn integrate calltype all", ask, ""),
		cmd("", "", "rtr1(config-if)#"),
		cmd("end", "", "rtr1#"),
		logout(),
	), func(t *testing.T, ctx context.Context, cl *Client) {
		if _, err := cl.SendConfig(ctx, "interface Serial0/3/1:23\nisdn integrate calltype all"); err != nil {
			t.Fatal(err)
		}
		closeUsed(t, ctx, cl)
	})
}

func TestBuildISDNIntegrate(t *testing.T) {
	const name = "Serial1/0:23"
	voice := ISDNInterface{Interface: name, IncomingVoice: "voice"}
	for what, tc := range map[string]struct {
		current, desired ISDNInterface
		want             string
	}{
		// IOS removes the voice line itself.
		"on":          {voice, ISDNInterface{Interface: name, IntegrateCalltype: true}, "isdn integrate calltype all"},
		"on, modem":   {voice, ISDNInterface{Interface: name, IntegrateCalltype: true, IncomingVoice: "modem"}, "isdn integrate calltype all\nisdn incoming-voice modem"},
		"off, voice":  {ISDNInterface{Interface: name, IntegrateCalltype: true}, voice, "no isdn integrate calltype all\nisdn incoming-voice voice"},
		"from modem":  {ISDNInterface{Interface: name, IncomingVoice: "modem"}, ISDNInterface{Interface: name, IntegrateCalltype: true}, "isdn integrate calltype all\nno isdn incoming-voice modem"},
		"already on":  {ISDNInterface{Interface: name, IntegrateCalltype: true}, ISDNInterface{Interface: name, IntegrateCalltype: true}, ""},
		"voice to no": {voice, ISDNInterface{Interface: name}, "no isdn incoming-voice voice"},
	} {
		want := tc.want
		if want != "" {
			want = "interface " + name + "\n" + want
		}
		if got := BuildISDNInterfaceConfig(tc.current, tc.desired); got != want {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
	}
}
