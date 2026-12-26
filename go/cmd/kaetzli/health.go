package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// unhealthy is a machine that came up, but whose --health command never passed.
type unhealthy struct{ why string }

func (u unhealthy) Error() string { return "the health check did not pass " + u.why }

// healthy runs the machine's health check in the guest, as root, until it exits 0 or limit
// is over (0: until ctx is). An image counts as good only once it has.
func healthy(ctx context.Context, dir, check string, limit time.Duration) error {
	if check == "" {
		return nil
	}
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	last := "no answer"
	for {
		var out bytes.Buffer
		c := sshTo(dir, "root", check)
		cmd := exec.CommandContext(ctx, c.Path, c.Args[1:]...) // no stdin: it is the console's
		cmd.Stdout, cmd.Stderr = &out, &out
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		if err == nil {
			return nil
		}
		if ctx.Err() == nil { // else it was cut short, and what it said before counts
			last = err.Error()
			if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); lines[len(lines)-1] != "" {
				last += ": " + lines[len(lines)-1]
			}
		}
		select {
		case <-ctx.Done():
			return unhealthy{fmt.Sprintf("within %s (%s)", limit, last)}
		case <-time.After(time.Second):
		}
	}
}
