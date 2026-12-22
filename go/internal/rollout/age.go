package rollout

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

var ageRE = regexp.MustCompile(`^([0-9]{1,4})([dh])$`)

// ParseAge reads the age `kaetzli update --min-age` takes: 3d or 12h.
func ParseAge(s string) (time.Duration, error) {
	m := ageRE.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("not an age: %q (3d or 12h)", s)
	}
	n, _ := strconv.Atoi(m[1])
	unit := time.Hour
	if m[2] == "d" {
		unit = 24 * time.Hour
	}
	return time.Duration(n) * unit, nil
}

// NewestOlder is the newest of names, in any order, that is at least age old, or "". A
// snapshot's name is its commit's time in UTC, YYYYMMDD.HHMMSS-N, so names compare as
// times do.
func NewestOlder(names []string, now time.Time, age time.Duration) string {
	cutoff := now.UTC().Add(-age).Format("20060102.150405")
	best := ""
	for _, n := range names {
		if len(n) > len(cutoff) && n[:len(cutoff)] <= cutoff && n > best {
			best = n
		}
	}
	return best
}
