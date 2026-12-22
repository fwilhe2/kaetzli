package rollout

import (
	"testing"
	"time"
)

var now = time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)

func TestParseAge(t *testing.T) {
	for s, want := range map[string]time.Duration{"3d": 72 * time.Hour, "12h": 12 * time.Hour, "0d": 0} {
		if got, err := ParseAge(s); err != nil || got != want {
			t.Errorf("ParseAge(%q) = %v, %v", s, got, err)
		}
	}
	for _, bad := range []string{"", "3", "d", "-1d", "3w", "1.5d", "3d "} {
		if _, err := ParseAge(bad); err == nil {
			t.Errorf("ParseAge(%q) was accepted", bad)
		}
	}
}

func TestNewestOlderIsTheNewestPastTheAge(t *testing.T) {
	names := []string{"20261105.120000-1", "20261107.110000-4", "20261106.120000-3", "20261106.115959-2"}
	for age, want := range map[time.Duration]string{
		0:              "20261107.110000-4",
		24 * time.Hour: "20261106.120000-3", // exactly that old counts
		25 * time.Hour: "20261105.120000-1",
		72 * time.Hour: "",
	} {
		if got := NewestOlder(names, now, age); got != want {
			t.Errorf("at least %v old: %q, want %q", age, got, want)
		}
	}
}
