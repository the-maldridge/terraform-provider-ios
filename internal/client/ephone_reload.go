package client

import (
	"errors"
	"fmt"
	"strconv"
)

// The ways to reload a phone. ReloadRestart reads its configuration
// again; ReloadReset reboots it, which also gets it a new address and
// firmware.
const (
	ReloadRestart = "restart"
	ReloadReset   = "reset"
)

// BuildCnfFiles is the configuration that writes the phones'
// configuration files again, for them to fetch when they reload.
const BuildCnfFiles = "telephony-service\ncreate cnf-files"

// RunningEphoneTags returns the tags of every ephone, in the router's
// order. It is an error when there is no telephony-service: entering it
// would turn CME on.
func RunningEphoneTags(cfg Lines) ([]int, error) {
	service, err := cfg.One("telephony-service")
	if err != nil {
		return nil, err
	}
	if service == nil {
		return nil, errors.New("ios: the router has no telephony-service, so no phones to reload")
	}
	lines, err := cfg.Find("ephone")
	if err != nil {
		return nil, err
	}
	var tags []int
	for _, l := range lines {
		f := l.Fields()
		if len(f) < 2 {
			return nil, halfRead(l.Text)
		}
		tag, err := strconv.Atoi(f[1])
		if err != nil {
			return nil, halfRead(l.Text)
		}
		tags = append(tags, tag)
	}
	return tags, nil
}

// BuildEphoneReload returns the lines that reload a phone. The phone
// must exist: entering an ephone creates it.
func BuildEphoneReload(tag int, mode string) string {
	return fmt.Sprintf("ephone %d\n%s", tag, mode)
}
