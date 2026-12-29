package rollout

import (
	"testing"
	"time"
)

func TestAWindowIsTheHostsTimeOfDay(t *testing.T) {
	at := func(s string) time.Time {
		c, err := time.ParseInLocation("15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for _, c := range []struct {
		window, now string
		in          bool
	}{
		{"04:00-06:00", "03:59", false}, {"04:00-06:00", "04:00", true}, {"04:00-06:00", "05:59", true},
		{"04:00-06:00", "06:00", false}, {"23:30-01:00", "23:45", true}, {"23:30-01:00", "00:59", true},
		{"23:30-01:00", "01:00", false}, {"23:30-01:00", "12:00", false},
	} {
		w, err := ParseWindow(c.window)
		if err != nil {
			t.Fatal(err)
		}
		if w.Contains(at(c.now)) != c.in {
			t.Errorf("%s in %s: %v", c.now, c.window, !c.in)
		}
		if w.String() != c.window {
			t.Errorf("%s prints as %s", c.window, w)
		}
	}
	if w, _ := ParseWindow("04:05-06:00"); w.Hour() != 4 || w.Minute() != 5 {
		t.Errorf("starts %d:%d", w.Hour(), w.Minute())
	}
}

func TestWhatIsNoWindow(t *testing.T) {
	for _, s := range []string{"", "04:00", "4-6", "04:00-04:00", "24:00-01:00", "04:60-05:00", "04:00-05:00-06:00", "04:00 - 05:00"} {
		if _, err := ParseWindow(s); err == nil {
			t.Errorf("%q was taken", s)
		}
	}
}
