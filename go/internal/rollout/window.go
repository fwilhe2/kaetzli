package rollout

import (
	"fmt"
	"strings"
	"time"
)

// Window is the time of day in which machines may be restarted, in minutes since the host's
// midnight. One that ends before it starts goes past midnight.
type Window struct{ from, to int }

// ParseWindow reads 04:00-06:00.
func ParseWindow(s string) (Window, error) {
	from, to, _ := strings.Cut(s, "-")
	a, errA := time.Parse("15:04", from)
	b, errB := time.Parse("15:04", to)
	if errA != nil || errB != nil || a.Equal(b) {
		return Window{}, fmt.Errorf("not a window: %q (04:00-06:00)", s)
	}
	return Window{minutes(a), minutes(b)}, nil
}

func minutes(t time.Time) int { return t.Hour()*60 + t.Minute() }

// Contains says whether t, in its own time zone, is in the window.
func (w Window) Contains(t time.Time) bool {
	m := minutes(t)
	if w.from < w.to {
		return w.from <= m && m < w.to
	}
	return m >= w.from || m < w.to
}

// Hour and Minute are when it starts.
func (w Window) Hour() int   { return w.from / 60 }
func (w Window) Minute() int { return w.from % 60 }

func (w Window) String() string {
	return fmt.Sprintf("%02d:%02d-%02d:%02d", w.from/60, w.from%60, w.to/60, w.to%60)
}
