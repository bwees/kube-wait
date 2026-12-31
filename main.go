package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/pflag"

	"github.com/bwees/kube-wait/internal/hook"
	"github.com/bwees/kube-wait/internal/kube"
	"github.com/bwees/kube-wait/internal/wait"
)

const (
	exitReady    = 0
	exitFailed   = 1
	exitError    = 2
	exitNotReady = 3

	defaultIdle = 60 * time.Second
	// The Bash tool of Claude Code stops a command after 120 seconds and drops the report.
	defaultTimeout = 100 * time.Second
)

const hookCommand = "hook"

const usage = `kube-wait waits for Kubernetes resources and stops on the first real problem.

  kube-wait [ssh-host] [-n namespace] <kind/name>...
  kube-wait eridani -n immich hr/immich
  kube-wait eridani -n immich --reconcile ks/immich
  kube-wait hook

Without an SSH host, it runs kubectl on this machine.
"kube-wait hook" is a PreToolUse hook for Claude Code, Codex and Antigravity. It denies commands that can block after a failure.

It follows Flux objects and workloads to their pods. It prints one line for each change.
When the resources are not ready, it prints warning events, logs, and the open problems.

Exit codes
  0  ready
  1  failed, and the failure stayed for 10 seconds
  2  bad arguments, or no access to the cluster
  3  not ready: no change for --idle, or the --timeout ended

Flags
`

var (
	validHost      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]*$`)
	validNamespace = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	validTarget    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*/[a-z0-9][a-z0-9.:-]*$`)
)

func main() { os.Exit(run()) }

func run() int {
	if len(os.Args) == 2 && os.Args[1] == hookCommand {
		if err := hook.Run(os.Stdin, os.Stdout); err != nil {
			return fail(err)
		}
		return exitReady
	}
	flags := pflag.NewFlagSet("kube-wait", pflag.ContinueOnError)
	flags.Usage = func() { fmt.Print(usage, flags.FlagUsages()) }
	namespace := flags.StringP("namespace", "n", "default", "namespace of the resources")
	kubectl := flags.String("kubectl", "kubectl", "kubectl command, for example 'sudo -n k3s kubectl' or 'kubectl --context eridani'")
	reconcile := flags.Bool("reconcile", false, "sync the Flux sources and the resources first")
	idle := flags.Duration("idle", defaultIdle, "stop after this time without a change")
	timeout := flags.Duration("timeout", defaultTimeout, "stop after this time")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, pflag.ErrHelp) {
			return exitReady
		}
		return fail(err)
	}
	host, targets := "", flags.Args()
	if len(targets) > 0 && !strings.Contains(targets[0], "/") {
		host, targets = targets[0], targets[1:]
	}
	if len(targets) == 0 {
		fmt.Fprint(os.Stderr, usage, flags.FlagUsages())
		return exitError
	}
	if err := validate(host, *namespace, targets); err != nil {
		return fail(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	connect := func(namespace string) wait.Cluster {
		return kube.Client{Host: host, Kubectl: *kubectl, Namespace: namespace}
	}
	waiter := wait.Waiter{
		Cluster: connect(*namespace),
		Output:  os.Stdout,
		Idle:    *idle,
		Timeout: *timeout,
	}
	var outcome wait.Outcome
	var err error
	if *reconcile {
		outcome, err = waiter.Reconcile(ctx, connect, targets)
	} else {
		outcome, err = waiter.Run(ctx, targets)
	}
	if err != nil {
		return fail(err)
	}
	switch outcome {
	case wait.Ready:
		return exitReady
	case wait.Failed:
		return exitFailed
	}
	return exitNotReady
}

func validate(host, namespace string, targets []string) error {
	if host != "" && !validHost.MatchString(host) {
		return fmt.Errorf("bad host %q", host)
	}
	if !validNamespace.MatchString(namespace) {
		return fmt.Errorf("bad namespace %q", namespace)
	}
	for _, target := range targets {
		if !validTarget.MatchString(target) {
			return fmt.Errorf("bad resource %q, use kind/name", target)
		}
	}
	return nil
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "kube-wait:", err)
	return exitError
}
