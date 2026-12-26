package wait

import (
	"context"
	"io"
	"maps"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/bwees/kube-wait/internal/health"
)

type Outcome string

const (
	Ready    Outcome = "ready"
	Failed   Outcome = "failed"
	NoChange Outcome = "no change"
	Timeout  Outcome = "timeout"
)

const (
	pollInterval = 3 * time.Second
	failureHold  = 10 * time.Second

	kindKustomization = "Kustomization"
	helmReleases      = "helmreleases.helm.toolkit.fluxcd.io"
	workloads         = "deployments.apps,replicasets.apps,statefulsets.apps,daemonsets.apps,jobs.batch,pods"
)

type Cluster interface {
	Get(ctx context.Context, resources ...string) ([]*unstructured.Unstructured, error)
	Events(ctx context.Context) ([]corev1.Event, error)
	Logs(ctx context.Context, pod, container string, previous bool, lines int) (string, error)
	Annotate(ctx context.Context, resource, key, value string) error
}

type Waiter struct {
	Cluster Cluster
	Output  io.Writer
	Idle    time.Duration
	Timeout time.Duration
}

func (w Waiter) Run(ctx context.Context, targets []string) (Outcome, error) {
	start := time.Now()
	outcome, err := w.watch(ctx, targets)
	w.printResult(outcome, start)
	return outcome, err
}

func (w Waiter) watch(ctx context.Context, targets []string) (Outcome, error) {
	limited, cancel := context.WithTimeout(ctx, w.Timeout)
	defer cancel()

	start := time.Now()
	lastChange := start
	var failedSince time.Time
	var shown map[string]string

	snapshot, err := w.snapshot(limited, targets)
	if err != nil {
		return "", err
	}
	for {
		current := lines(snapshot, err)
		if !maps.Equal(shown, current) {
			w.printChanges(time.Since(start), shown, current)
			shown = current
			lastChange = time.Now()
		}
		switch {
		case err != nil:
		case snapshot.Has(health.Failed):
			if failedSince.IsZero() {
				failedSince = time.Now()
			}
			if time.Since(failedSince) >= failureHold {
				return w.stop(ctx, Failed, snapshot), nil
			}
		case !snapshot.Has(health.Waiting):
			return Ready, nil
		default:
			failedSince = time.Time{}
		}
		if time.Since(lastChange) >= w.Idle {
			return w.stop(ctx, NoChange, snapshot), nil
		}
		select {
		case <-limited.Done():
			return w.stop(ctx, Timeout, snapshot), ctx.Err()
		case <-time.After(pollInterval):
		}
		next, nextErr := w.snapshot(limited, targets)
		if limited.Err() != nil {
			return w.stop(ctx, Timeout, snapshot), ctx.Err()
		}
		err = nextErr
		if err == nil {
			snapshot = next
		}
	}
}

func (w Waiter) snapshot(ctx context.Context, names []string) (health.Snapshot, error) {
	targets, err := w.Cluster.Get(ctx, names...)
	if err != nil {
		return health.Snapshot{}, err
	}
	kinds := workloads
	for _, target := range targets {
		if target.GetKind() == kindKustomization {
			kinds = helmReleases + "," + workloads
		}
	}
	objects, err := w.Cluster.Get(ctx, kinds)
	if err != nil {
		return health.Snapshot{}, err
	}
	return health.Evaluate(len(names), targets, objects), nil
}
