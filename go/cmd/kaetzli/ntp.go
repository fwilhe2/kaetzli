package main

import (
	"regexp"
	"strings"
)

// The image has no time server of its own, and qemu's DHCP names none, so without one from
// here a guest's clock is set at boot and drifts from there, by hours when the host sleeps.
const defaultNTP = "time1.google.com time2.google.com time3.google.com time4.google.com"

// ntpCredential is lines for tmpfiles.d(5). It has a short name, as fw_cfg needs: a drop-in
// for timesyncd's unit by credential would be past qemu's 55 characters.
const ntpCredential = "tmpfiles.extra"

// A host name or an address: nothing tmpfiles.d or timesyncd.conf would read as more.
var ntpRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]*$`)

// parseNTP is --ntp's value as the machine remembers it: "default", or names and spaces.
func parseNTP(v string) string {
	names := strings.Split(v, ",")
	for _, n := range names {
		if !ntpRE.MatchString(n) {
			die("--ntp: '%s' is not a time server's name or address", n)
		}
	}
	return strings.Join(names, " ")
}

// withNTP adds the machine's time servers to a boot's credentials, joining the user's own
// tmpfiles.extra if there is one. As fallbacks, so that DHCP's and /etc's come first.
//
// The image orders timesyncd after systemd-tmpfiles-setup.service for this
// (packages/systemd/build.sh). An image from before that starts it too early to see the
// file, and has servers compiled in.
func withNTP(ntp string, creds []string) []string {
	switch ntp {
	case "none":
		return creds
	case "", "default":
		ntp = defaultNTP
	}
	line := `f+ /run/systemd/timesyncd.conf.d/10-launcher.conf 0644 - - - [Time]\nFallbackNTP=` + ntp + `\n`
	out := append([]string{}, creds...)
	for i, c := range out {
		if strings.HasPrefix(c, ntpCredential+"=") {
			out[i] = c + "\n" + line
			return out
		}
	}
	return append(out, ntpCredential+"="+line)
}
