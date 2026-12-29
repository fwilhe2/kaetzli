package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fwilhe2/kaetzli/go/internal/cluster"
)

// rootShell is a login shell in which kubectl works where there is a kubeconfig, unless root
// has made one of its own, as kubeadm says to.
const rootShell = "[ -e ~/.kube/config ] || [ ! -e /etc/kubernetes/admin.conf ] || " +
	"export KUBECONFIG=/etc/kubernetes/admin.conf; exec bash -l"

// clusterShell is a root shell on a node, or a command there: [NAME] [NODE [COMMAND...]]. What is
// neither a cluster nor a node is refused, not run: a typo would be root's command.
func clusterShell(args []string) {
	name, node := defaultCluster, ""
	if len(args) > 0 {
		var c config
		if _, ok := readSpecOf(args[0]); ok {
			name, args = args[0], args[1:]
		} else if nameRE.MatchString(args[0]) && readJSON(filepath.Join(machineDir(args[0]), "config.json"), &c) == nil && c.Cluster != nil {
			name = c.Cluster.Cluster // a machine's whole name says which
		} else if _, ok := readSpec(defaultCluster); !ok {
			die("no cluster '%s' (kaetzli cluster list)", args[0])
		}
	}
	s := mustCluster(name)
	nodes := append(cluster.Members(name, s.Workers), cluster.RouterNode(name))
	if len(args) > 0 {
		node, args = args[0], args[1:]
	}
	var short []string
	machine := ""
	for _, n := range nodes {
		role := strings.TrimPrefix(n.Name, name+"-")
		short = append(short, role)
		if node == n.Name || node == role || n.Role == cluster.Control && (node == "" || node == "control") {
			machine = n.Name
		}
	}
	if machine == "" {
		die("cluster '%s' has no node '%s': %s", name, node, strings.Join(short, ", "))
	}
	if !isRunning(machine) {
		die("'%s' is not running (kaetzli cluster up %s)", machine, name)
	}
	cmd := sshTo(machineDir(machine), "root", args...)
	if len(args) == 0 {
		cmd = sshTo(machineDir(machine), "root", rootShell)
		if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
			cmd.Args = slices.Insert(cmd.Args, 3, "-t") // after -F and its file
		}
	}
	if err := cmd.Run(); err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) {
			os.Exit(e.ExitCode())
		}
		die("ssh: %v", err)
	}
}

// readSpecOf is readSpec for a word that may not be a cluster's name at all.
func readSpecOf(word string) (spec, bool) {
	if !clusterRE.MatchString(word) {
		return spec{}, false
	}
	return readSpec(word)
}
