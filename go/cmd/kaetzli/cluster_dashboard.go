package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fwilhe2/kaetzli/go/internal/cluster"
)

// dashboardPort is where the tunnel is on this host, or the next free one. Headlamp's own.
const dashboardPort = 4466

// clusterDashboard installs Headlamp, which the cluster then keeps (applyDashboard), and
// holds a tunnel to it until Ctrl-C. Headlamp has no rights of its own: it passes on the token
// the user logs in with, which is an admin's and good for 8 hours.
func clusterDashboard(args []string) {
	name, rest := clusterArg(args)
	remove := len(rest) == 1 && rest[0] == "--remove"
	if !remove {
		noMore(rest)
	}
	s := mustCluster(name)
	if s.Bare {
		die("cluster '%s' was not made by this launcher (--bare), which cannot install into it", name)
	}
	lockCluster(name)
	s = mustCluster(name) // another command may have changed it until now
	control := cluster.ControlNode(name).Name
	for _, m := range []string{cluster.RouterNode(name).Name, control} {
		if !isRunning(m) {
			die("'%s' is not running: kaetzli cluster up%s", m, clusterHint(name))
		}
	}
	if remove {
		mustKube(name, "delete --ignore-not-found namespace/"+cluster.DashboardNamespace+" clusterrolebinding/"+cluster.DashboardBinding)
		s.Dashboard = false
		s.save(name)
		say("removed the dashboard of cluster '%s'", name)
		return
	}
	installed := s.Dashboard
	s.Dashboard = true
	s.applyDashboard(name)
	if !installed {
		s.save(name)
		say("installing the dashboard; from now on `kaetzli cluster up` and `update` keep it current")
	}
	unlock() // the tunnel may be open for hours

	const in = "-n " + cluster.DashboardNamespace + " "
	mustKube(name, in+"rollout status --timeout=600s deployment/headlamp")
	ip := mustKube(name, in+"get service headlamp -o jsonpath='{.spec.clusterIP}'")
	token := mustKube(name, in+"create token admin --duration=8h")
	port := dashboardPort
	for bindable("tcp", "127.0.0.1", port) != nil {
		port++
	}
	at := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	must(tunnel(control, at, net.JoinHostPort(ip, "80"), func() {
		url := "http://" + at
		fmt.Printf("dashboard    %s\ntoken        %s\n", url, token)
		openBrowser(url)
		say("log in with the token, which is good for 8 hours; Ctrl-C closes the tunnel, and the dashboard stays")
	}))
}

// applyDashboard applies the dashboard's manifest, this launcher's version, where there is one.
func (s spec) applyDashboard(name string) {
	if s.Dashboard {
		must(guest(cluster.ControlNode(name).Name, kubectlRoot+"apply -f -", bytes.NewReader(cluster.Dashboard), nil))
	}
}

// tunnel forwards an address of this host's to one a machine can reach, calls open once that
// answers HTTP, and returns when a signal ends it, or with why it ended.
func tunnel(machine, from, to string, open func()) error {
	c := sshTo(machineDir(machine), "root")
	// Before the destination, the last argument.
	c.Args = slices.Insert(c.Args, len(c.Args)-1, "-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=15", "-N", "-L", from+":"+to)
	var stderr bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = nil, nil, &stderr
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	if err := c.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- c.Wait() }()
	over := func(err error) error {
		// Ctrl-C goes to ssh as well, which may be the first to end.
		select {
		case <-signals:
			return nil
		case <-time.After(200 * time.Millisecond):
		}
		return fmt.Errorf("the tunnel to %s closed: %v\n%s", machine, err, strings.TrimSpace(stderr.String()))
	}
	stop := func() {
		_ = c.Process.Kill()
		<-ended
	}

	client := http.Client{Timeout: 3 * time.Second}
	until := time.Now().Add(startTimeout())
	for {
		r, err := client.Get("http://" + from)
		if err == nil {
			r.Body.Close()
			break
		}
		if time.Now().After(until) {
			stop()
			return errors.Join(fmt.Errorf("nothing answers through the tunnel to %s", machine), err)
		}
		select {
		case <-signals:
			stop()
			return nil
		case err := <-ended:
			return over(err)
		case <-time.After(200 * time.Millisecond):
		}
	}
	open()
	select {
	case <-signals:
		stop()
		return nil
	case err := <-ended:
		return over(err)
	}
}

// openBrowser opens a URL if this host has a way to. In a session of its own: Ctrl-C here is
// not for a browser this started.
func openBrowser(url string) {
	if opener() == "" {
		return
	}
	c := exec.Command(opener(), url)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	_ = c.Start()
}
